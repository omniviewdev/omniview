package plugin

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/credential/protocol"
)

// The engine that revokes, over a real store and a scripted issuer, on a clock that moves when a test says so: a lease is issued through the
// backend of the recipes and retired as the lease cache retires it, and what the engine asks of the issuer, when and with what, and where
// the entry of the journal stands afterwards, are what is read. What the cache says when (the causes) is tested with the cache; what a
// real issuer process answers is tested in credential_revoke_child_test.go.

const (
	revokeIssuerName = "vault"
	// revokeCanary is text that an issuer says or holds and that must reach no log, error or rendering.
	revokeCanary = "REVOKE-CANARY-4d2a91"
	// revokeStatePrefix begins the private state that the scripted issuer returns with every lease, which renews it and may hold the credential
	// itself: the host holds it in memory for a renewal, and it is in no record, no file, no call to revoke and no log.
	revokeStatePrefix = "RENEWAL-STATE-5e71c3-"
)

// fakeRevokeClock is the engine's clock, which moves when a test says so and runs the calls that fall due.
type fakeRevokeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*fakeRevokeTimer
	// changed is closed, and replaced, whenever a call is put off.
	changed chan struct{}
}

type fakeRevokeTimer struct {
	clock *fakeRevokeClock
	at    time.Time
	call  func()
	done  bool
}

func newFakeRevokeClock() *fakeRevokeClock {
	return newFakeRevokeClockAt(time.Date(2030, time.March, 1, 12, 0, 0, 0, time.UTC))
}

// newFakeRevokeClockAt is a clock that starts at the instant, which a test whose issuer makes leases by the wall clock sets to now.
func newFakeRevokeClockAt(start time.Time) *fakeRevokeClock {
	return &fakeRevokeClock{mu: sync.Mutex{}, now: start.UTC().Round(0), timers: nil, changed: make(chan struct{})}
}

func (c *fakeRevokeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeRevokeClock) AfterFunc(d time.Duration, f func()) revokeTimer {
	c.mu.Lock()
	defer c.mu.Unlock()
	timer := &fakeRevokeTimer{clock: c, at: c.now.Add(d), call: f, done: false}
	c.timers = append(c.timers, timer)
	close(c.changed)
	c.changed = make(chan struct{})
	return timer
}

func (t *fakeRevokeTimer) Stop() bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	was := !t.done
	t.done = true
	return was
}

// Advance moves the clock, and runs the calls that fall due, the earliest first.
func (c *fakeRevokeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
	for {
		c.mu.Lock()
		var next *fakeRevokeTimer
		for _, timer := range c.timers {
			if !timer.done && !timer.at.After(c.now) && (next == nil || timer.at.Before(next.at)) {
				next = timer
			}
		}
		if next != nil {
			next.done = true
		}
		c.mu.Unlock()
		if next == nil {
			return
		}
		next.call()
	}
}

// awaitDue waits until the clock holds n calls that have not run, were not stopped and are due at the instant, as it does once the engine has put
// off a call that long, and fails with what it was that the engine did not do.
func awaitDue(t *testing.T, clock *fakeRevokeClock, at time.Time, n int, what string) {
	t.Helper()
	backstop := time.After(30 * time.Second) // No verdict depends on it.
	for {
		clock.mu.Lock()
		held := 0
		for _, timer := range clock.timers {
			if !timer.done && timer.at.Equal(at) {
				held++
			}
		}
		changed := clock.changed
		clock.mu.Unlock()
		if held >= n {
			return
		}
		select {
		case <-changed:
		case <-backstop:
			require.FailNow(t, what)
		}
	}
}

// downStore is the store of the records with two faults that a test switches on: it fails every call (down), and it refuses a new
// lease record as the store does when it holds as many records as it can (full).
type downStore struct {
	*credentialstore.Store
	down, full atomic.Bool
}

var errStoreDown = errors.New("the store is down")

func (s *downStore) Put(ctx context.Context, record credentialstore.Record) error {
	if s.down.Load() {
		return errStoreDown
	}
	if s.full.Load() && strings.HasPrefix(record.ID, journalIDPrefix) {
		summaries, err := s.Store.List(ctx, "", "")
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(summaries, func(summary credentialstore.Summary) bool { return summary.ID == record.ID }) {
			return credentialstore.ErrStoreFull
		}
	}
	return s.Store.Put(ctx, record)
}

func (s *downStore) Get(ctx context.Context, id string) (credentialstore.Record, error) {
	if s.down.Load() {
		return credentialstore.Record{}, errStoreDown
	}
	return s.Store.Get(ctx, id)
}

func (s *downStore) List(ctx context.Context, owner string, kind credentialstore.Kind) ([]credentialstore.Summary, error) {
	if s.down.Load() {
		return nil, errStoreDown
	}
	return s.Store.List(ctx, owner, kind)
}

func (s *downStore) ListWithDamaged(ctx context.Context, owner string, kind credentialstore.Kind) ([]credentialstore.Summary, error) {
	if s.down.Load() {
		return nil, errStoreDown
	}
	return s.Store.ListWithDamaged(ctx, owner, kind)
}

// revokeCall is a revocation that the issuer was asked for: when, and what it was given, which is copied because the engine wipes what it
// holds when the call returns.
type revokeCall struct {
	at time.Time
	op credential.LeaseOperation
}

// revokeRig is a host with an issuer that revokes its leases.
type revokeRig struct {
	*issuedFixture
	clock  *fakeRevokeClock
	store  *downStore
	issuer string
	// backend is the backend of the recipes, over the journal and the engine of the fixture's recipes.
	backend issuedBackend
	recipe  credentialhost.Recipe
	id      credentialhost.CredentialID

	mu      sync.Mutex
	calls   []revokeCall
	answer  func(call revokeCall) (credential.Observation, error)
	onIssue func(credential.IssueRequest) (credential.IssueResult, error)
	onRenew func(credential.LeaseOperation) (credential.IssueResult, error)
}

func revoked() (credential.Observation, error) {
	return credential.Observation{Outcome: credential.ObservationRevoked, ObservedAt: time.Now()}, nil
}

func newRevokeRig(t *testing.T) *revokeRig {
	t.Helper()
	return newRevokeRigOver(t, newIssuedFixture(t), revokeIssuerName, nil)
}

// newRevokeRigOver makes the issuer of the fixture one that revokes, and puts a fake clock in the engine.
func newRevokeRigOver(t *testing.T, f *issuedFixture, issuer string, inputs map[string]credentialhost.CredentialID) *revokeRig {
	t.Helper()
	rig := &revokeRig{issuedFixture: f, clock: newFakeRevokeClock(), issuer: issuer, answer: func(revokeCall) (credential.Observation, error) { return revoked() }}
	rig.store = &downStore{Store: f.store}
	f.through(func(*credentialstore.Store) recordStore { return rig.store })
	f.rebuild()
	f.client.issue = rig.issue
	f.client.renew = rig.renew
	f.client.revoke = rig.revoke
	rig.bindExplicit(issuerOne)
	in := NewIssuedCredential{IssuerPlugin: issuerOne, Issuer: issuer, Candidate: "ttl60s", Label: "the vault", Inputs: inputs}
	rig.id = f.create(in)
	rig.recipe = credentialhost.Recipe{
		Issuer: credential.IssuerRef{Plugin: issuerOne, Issuer: issuer}, Type: credential.TypeBearer, Candidate: "ttl60s", Inputs: inputs,
		Revocation: credential.Explicit, Label: "the vault",
	}
	rig.attach()
	return rig
}

// attach puts the fake clock in the engine and the journal of the fixture's current recipes, and makes the backend over them, as the host makes it.
func (rig *revokeRig) attach() {
	f := rig.issuedFixture
	f.issued.revoker.clock = rig.clock
	f.issued.revoker.unit = func() float64 { return 0.5 }
	f.issued.journal.now = rig.clock.Now
	rig.backend = f.issued.backendOver(func() credentialhost.LeaseSource {
		if f.source != nil {
			return f.source()
		}
		return &credentialRouter{stored: f.stored, issued: f.issued.Cache(), pins: nil}
	})
}

// bindExplicit binds the plugin as one whose issuer revokes: it keeps the inputs that its bind has.
func (rig *revokeRig) bindExplicit(plugin string) {
	process, bound := rig.processOf(plugin)
	if !bound || len(process.declarations.Issuers) == 0 {
		process = rig.issuerProcess(rig.issuer, credential.TypeBearer)
	}
	declared := process.declarations.Issuers[0]
	declared.ID, declared.Revocation, declared.Revokes = rig.issuer, credential.Explicit, true
	process.declarations.Issuers = []credential.IssuerDeclaration{declared}
	process.agreed = []protocol.Feature{protocol.FeatureLeaseInputs, protocol.FeatureRevocationHandle}
	rig.bindProcess(plugin, process)
}

func (rig *revokeRig) issue(request credential.IssueRequest) (credential.IssueResult, error) {
	rig.mu.Lock()
	script := rig.onIssue
	rig.mu.Unlock()
	if script != nil {
		return script(request)
	}
	lease := credential.Issued(credential.Material{"token": []byte("token-" + request.OperationID)}, credential.Until(rig.clock.Now().Add(time.Hour)))
	lease.RevocationHandle = []byte("handle-of-" + request.OperationID)
	// What renews the lease is the issuer's alone: the host holds it in memory for a renewal, and gives it to nothing else.
	lease.IssuerPrivateState = []byte(revokeStatePrefix + request.OperationID)
	return lease, nil
}

func (rig *revokeRig) renew(operation credential.LeaseOperation) (credential.IssueResult, error) {
	rig.mu.Lock()
	script := rig.onRenew
	rig.mu.Unlock()
	if script != nil {
		return script(operation)
	}
	return nil, errors.New("not scripted")
}

func (rig *revokeRig) revoke(operation credential.LeaseOperation) (credential.Observation, error) {
	call := revokeCall{at: rig.clock.Now(), op: operation}
	call.op.LeaseHandle = bytes.Clone(operation.LeaseHandle)
	call.op.IssuerPrivateState = bytes.Clone(operation.IssuerPrivateState)
	call.op.RevocationHandle = bytes.Clone(operation.RevocationHandle)
	rig.mu.Lock()
	rig.calls = append(rig.calls, call)
	answer := rig.answer
	rig.mu.Unlock()
	return answer(call)
}

// logText is what the host logged, as one text.
func (rig *revokeRig) logText() string { return strings.Join(rig.logs.rendered(), "\n") }

func (rig *revokeRig) revokeCalls() []revokeCall {
	rig.mu.Lock()
	defer rig.mu.Unlock()
	return append([]revokeCall(nil), rig.calls...)
}

func (rig *revokeRig) answering(answer func(revokeCall) (credential.Observation, error)) {
	rig.mu.Lock()
	defer rig.mu.Unlock()
	rig.answer = answer
}

// issueCall is the call that the lease cache makes for the n-th lease.
func (rig *revokeRig) issueCall(n int) credentialhost.IssueCall {
	return credentialhost.IssueCall{
		Recipe: rig.recipe, Consumer: issuedConsumer, Credential: rig.id, Operation: fmt.Sprintf("issue-%d", n), MaxTTL: time.Hour,
		Handle: bytes.Repeat([]byte{byte(n)}, storedHandleBytes),
	}
}

// lease makes the n-th lease through the backend, as the cache does, and requires that it is made.
func (rig *revokeRig) lease(n int) (credentialhost.IssueCall, credentialhost.Issued) {
	rig.t.Helper()
	call := rig.issueCall(n)
	issued, err := rig.backend.Issue(rig.t.Context(), call)
	require.NoError(rig.t, err)
	return call, issued
}

// retire is what the cache says when it stops using the lease.
func (rig *revokeRig) retire(call credentialhost.IssueCall, issued credentialhost.Issued, cause credentialhost.RetireCause) {
	expiry, _ := issued.Expiry.ExpiresAt()
	rig.backend.Retire(credentialhost.RetireCall{
		Recipe: call.Recipe, Consumer: call.Consumer, Credential: call.Credential, Operation: call.Operation, Cause: cause, Handle: call.Handle,
		Revision: 3, Expiry: expiry, RevocationHandle: issued.RevocationHandle, Unrevocable: issued.Unrevocable,
	})
}

// entry is the journal's entry for the issue, whole.
func (rig *revokeRig) entry(call credentialhost.IssueCall) *journalEntry {
	rig.t.Helper()
	entry, err := rig.issued.journal.read(rig.t.Context(), call.Operation)
	require.NoError(rig.t, err)
	rig.t.Cleanup(entry.wipe)
	return entry
}

// quiet waits until the engine has nothing under way and nothing due at the fake clock's now.
func (rig *revokeRig) quiet() {
	rig.t.Helper()
	awaitQuiet(rig.t, rig.issued.revoker, rig.clock)
}

// awaitQuiet is quiet for an engine.
func awaitQuiet(t *testing.T, r *revoker, clock *fakeRevokeClock) {
	t.Helper()
	backstop := time.After(30 * time.Second) // No verdict depends on it.
	for {
		r.mu.Lock()
		busy := r.flying > 0
		now := clock.Now()
		for _, it := range r.items {
			// A lease that waits for a wake is due at the last instant that it can be alive, to be settled.
			if !it.flying && ((!it.parked && !it.nextAt.After(now)) || (it.parked && !it.notAfter.IsZero() && !it.notAfter.After(now))) {
				busy = true
			}
		}
		changed := r.changed
		r.mu.Unlock()
		if !busy {
			return
		}
		select {
		case <-changed:
		case <-backstop:
			require.FailNow(t, "the engine did not become quiet")
		}
	}
}

// revokeAndSettle issues a lease, retires it, and waits for the engine.
func (rig *revokeRig) revokeAndSettle(n int, cause credentialhost.RetireCause) (credentialhost.IssueCall, credentialhost.Issued) {
	rig.t.Helper()
	call, issued := rig.lease(n)
	rig.retire(call, issued, cause)
	rig.quiet()
	return call, issued
}

func outcomeOf(outcome credential.ObservationOutcome) func(revokeCall) (credential.Observation, error) {
	return func(revokeCall) (credential.Observation, error) {
		return credential.Observation{Outcome: outcome, ObservedAt: time.Now()}, nil
	}
}

func failing(err error) func(revokeCall) (credential.Observation, error) {
	return func(revokeCall) (credential.Observation, error) { return credential.Observation{}, err }
}

// A lease of an issuer that revokes is written down before it is served, with the revocation handle that the issuer stated for it, and when
// the cache retires it the issuer is asked to revoke it, with a fresh operation ID and the handle that the entry holds and no private state,
// and the entry says that it is revoked, with nothing of the issuer's left in it.
func TestALeaseOfAnIssuerThatRevokesIsWrittenDownBeforeItIsServedAndRevokedWhenItIsRetired(t *testing.T) {
	rig := newRevokeRig(t)

	call, issued := rig.lease(1)

	entry := rig.entry(call)
	require.Equal(t, leaseServing, entry.state)
	require.Equal(t, call.Handle, entry.secret.handle)
	require.Equal(t, issued.RevocationHandle, entry.secret.revocation)
	require.EqualValues(t, 1, entry.secret.revision)
	require.Equal(t, issuerOne, entry.issuerPlugin)
	require.Equal(t, issuedConsumer, entry.consumer)
	require.Equal(t, rig.id, entry.recipe)
	require.Empty(t, rig.revokeCalls(), "nothing is asked while the lease is served")

	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	rig.quiet()

	calls := rig.revokeCalls()
	require.Len(t, calls, 1)
	require.Equal(t, call.Handle, calls[0].op.LeaseHandle)
	require.Equal(t, issued.RevocationHandle, calls[0].op.RevocationHandle)
	require.Empty(t, calls[0].op.IssuerPrivateState, "the state that renews the lease is never what names it to be revoked")
	require.EqualValues(t, 3, calls[0].op.Revision, "the revision that the lease was served at")
	require.True(t, calls[0].op.Silent)
	require.Equal(t, rig.issuer, calls[0].op.IssuerID)
	require.NotEmpty(t, calls[0].op.OperationID)
	require.NotEqual(t, call.Operation, calls[0].op.OperationID, "an operation is not the one that made the lease")
	settled := rig.entry(call)
	require.Equal(t, leaseRevoked, settled.state)
	require.Equal(t, credentialhost.CauseWithdrawn, settled.cause)
	require.Equal(t, 1, settled.attempts)
	require.Nil(t, settled.secret, "nothing of what the issuer gave is kept")
	require.Equal(t, rig.clock.Now(), settled.settled)
}

// Every attempt has an operation ID that no other has had.
func TestEveryAttemptToRevokeHasAnOperationNoOtherHad(t *testing.T) {
	rig := newRevokeRig(t)
	rig.answering(failing(status.Error(codes.Unavailable, "")))
	call, issued := rig.lease(1)
	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	rig.quiet()
	for range 3 {
		rig.clock.Advance(10 * time.Minute)
		rig.quiet()
	}

	seen := map[string]bool{call.Operation: true}
	for _, attempt := range rig.revokeCalls() {
		require.False(t, seen[attempt.op.OperationID], "an operation ID was used twice")
		seen[attempt.op.OperationID] = true
	}
	require.GreaterOrEqual(t, len(rig.revokeCalls()), 4)
}

// What the issuer answers decides where the lease stands, by its class and never by its text.
func TestTheAnswerOfAnIssuerToARevocationDecidesWhereTheLeaseStands(t *testing.T) {
	type row struct {
		name   string
		answer func(revokeCall) (credential.Observation, error)
		state  leaseState
		reason leaseReason
	}
	rows := []row{
		{"revoked", outcomeOf(credential.ObservationRevoked), leaseRevoked, reasonNone},
		{"unknown", outcomeOf(credential.ObservationUnknown), leaseUnknown, reasonIssuerCannot},
		{"still active", outcomeOf(credential.ObservationActive), leaseOwed, reasonUnreachable},
		{"unavailable", outcomeOf(credential.ObservationUnavailable), leaseOwed, reasonUnreachable},
		{"a person is needed", failing(&credential.FailureError{Kind: credential.ErrInteractionRequired, Slot: "", SuggestedIssuer: nil}), leaseOwed, reasonSignIn},
		{"access is to be granted", failing(&credential.FailureError{Kind: credential.ErrAccessRequired, Slot: "", SuggestedIssuer: nil}), leaseOwed, reasonAccess},
		{"a credential is required", failing(credential.ErrCredentialRequired), leaseOwed, reasonNotNow},
		{"failed precondition", failing(status.Error(codes.FailedPrecondition, "")), leaseOwed, reasonNotNow},
		{"unimplemented", failing(status.Error(codes.Unimplemented, "")), leaseUnknown, reasonIssuerCannot},
		{"not found", failing(status.Error(codes.NotFound, "")), leaseUnknown, reasonIssuerCannot},
	}
	for _, code := range []codes.Code{
		codes.Unavailable, codes.DeadlineExceeded, codes.Internal, codes.ResourceExhausted, codes.Aborted, codes.Unknown, codes.Canceled,
	} {
		rows = append(rows, row{"gRPC " + code.String(), failing(status.Error(code, revokeCanary)), leaseOwed, reasonUnreachable})
	}
	rows = append(rows, row{"a plain error", failing(errors.New(revokeCanary)), leaseOwed, reasonUnreachable})
	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			rig := newRevokeRig(t)
			rig.answering(tc.answer)

			call, _ := rig.revokeAndSettle(1, credentialhost.CauseWithdrawn)

			entry := rig.entry(call)
			require.Equal(t, tc.state, entry.state)
			require.Equal(t, tc.reason, entry.reason)
			require.Equal(t, 1, entry.attempts)
			require.Equal(t, rig.clock.Now(), entry.last)
			if tc.state.live() {
				require.NotNil(t, entry.secret, "what is owed is still revoked by it")
				require.True(t, entry.next.After(rig.clock.Now()), "and is tried again later")
				require.Equal(t, credentialhost.CauseWithdrawn, entry.cause)
			} else {
				require.Nil(t, entry.secret)
				require.True(t, entry.next.IsZero())
			}
			require.NotContains(t, rig.logText(), revokeCanary)
		})
	}
}

// An issuer that refuses a revocation as invalid is asked three times, and then the host stops.
func TestAnIssuerThatRefusesARevocationIsAskedThreeTimesAndThenTheHostStops(t *testing.T) {
	for _, code := range []codes.Code{codes.InvalidArgument, codes.DataLoss} {
		t.Run(code.String(), func(t *testing.T) {
			rig := newRevokeRig(t)
			rig.answering(failing(status.Error(code, "")))
			call, issued := rig.lease(1)
			rig.retire(call, issued, credentialhost.CauseWithdrawn)
			rig.quiet()
			require.Equal(t, leaseOwed, rig.entry(call).state)
			require.Equal(t, reasonNotNow, rig.entry(call).reason)
			rig.clock.Advance(2 * time.Second)
			rig.quiet()
			require.Equal(t, leaseOwed, rig.entry(call).state, "twice is not enough to stop")
			rig.clock.Advance(10 * time.Second)
			rig.quiet()

			entry := rig.entry(call)
			require.Equal(t, leaseFailed, entry.state)
			require.Equal(t, reasonRefused, entry.reason)
			require.Equal(t, 3, entry.attempts)
			require.Len(t, rig.revokeCalls(), 3)
			rig.clock.Advance(time.Hour)
			rig.quiet()
			require.Len(t, rig.revokeCalls(), 3, "and asks no more")
		})
	}
}

// The wait between two attempts grows, 2 s, 10 s, 30 s, 2 min, 5 min, then 10 min, on the engine's clock, and the last instant that the
// lease can be alive ends the attempts: the entry is failed because the lease ended of itself, and the issuer is not asked again.
func TestTheWaitBetweenAttemptsGrowsAndTheLastInstantOfTheLeaseEndsThem(t *testing.T) {
	rig := newRevokeRig(t)
	rig.answering(failing(status.Error(codes.Unavailable, "")))
	call, issued := rig.lease(1)
	start := rig.clock.Now()
	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	rig.quiet()

	waits := []time.Duration{
		2 * time.Second, 10 * time.Second, 30 * time.Second, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 10 * time.Minute,
	}
	for i, wait := range waits {
		entry := rig.entry(call)
		require.Equal(t, leaseOwed, entry.state)
		require.Equal(t, i+1, entry.attempts)
		require.Equal(t, entry.last.Add(wait), entry.next, "after attempt %d", i+1)
		rig.clock.Advance(wait)
		rig.quiet()
	}
	bound := rig.entry(call).notAfter
	require.Equal(t, start.Add(time.Hour+revokeMargin), bound, "an hour, the cap, and the margin")
	for rig.entry(call).state.live() {
		next := rig.entry(call).next
		require.False(t, next.After(bound), "no attempt is planned after the last instant")
		require.True(t, next.After(rig.clock.Now()), "an entry that is owed makes progress: its next attempt is planned after now")
		rig.clock.Advance(next.Sub(rig.clock.Now()))
		rig.quiet()
	}

	entry := rig.entry(call)
	require.Equal(t, leaseFailed, entry.state)
	require.Equal(t, reasonExpiredFirst, entry.reason)
	require.Equal(t, bound, entry.settled)
	for _, attempt := range rig.revokeCalls() {
		require.True(t, attempt.at.Before(bound), "the issuer is not asked at the last instant or after it")
	}
}

// An issuer whose plugin does not run is waited for, with no timer: its bind wakes the lease, which is then revoked.
func TestAnIssuerThatDoesNotRunIsWaitedForUntilItsBind(t *testing.T) {
	rig := newRevokeRig(t)
	call, issued := rig.lease(1)
	rig.unbind(issuerOne)
	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	rig.quiet()

	entry := rig.entry(call)
	require.Equal(t, leaseOwed, entry.state)
	require.Equal(t, reasonPluginNotRunning, entry.reason)
	require.True(t, entry.next.IsZero(), "nothing that time brings changes it")
	rig.clock.Advance(30 * time.Minute)
	rig.quiet()
	require.Empty(t, rig.revokeCalls())

	rig.bindExplicit(issuerOne)
	rig.issued.WakeIssuer(issuerOne)
	rig.quiet()

	require.Len(t, rig.revokeCalls(), 1)
	require.Equal(t, leaseRevoked, rig.entry(call).state)
}

// An issuer that no longer declares that it revokes is not asked: the host says that the issuer cannot end the lease.
func TestAnIssuerThatNoLongerRevokesIsNotAsked(t *testing.T) {
	rig := newRevokeRig(t)
	call, issued := rig.lease(1)
	process := rig.issuerProcess(rig.issuer, credential.TypeBearer)
	rig.bindProcess(issuerOne, process)
	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	rig.quiet()

	entry := rig.entry(call)
	require.Equal(t, leaseUnknown, entry.state)
	require.Equal(t, reasonIssuerCannot, entry.reason)
	require.Empty(t, rig.revokeCalls())
}

// A lease that ended of itself is not revoked, and one that is replaced is left alone for a grace, unless it ends within it.
func TestALeaseThatEndedOfItselfIsNotRevokedAndAReplacedOneIsLeftAloneForAGrace(t *testing.T) {
	t.Run("expired", func(t *testing.T) {
		rig := newRevokeRig(t)
		call, _ := rig.revokeAndSettle(1, credentialhost.CauseExpired)
		require.Equal(t, leaseNotNeeded, rig.entry(call).state)
		require.Empty(t, rig.revokeCalls())
	})
	t.Run("already past its expiry", func(t *testing.T) {
		rig := newRevokeRig(t)
		call, issued := rig.lease(1)
		rig.clock.Advance(2 * time.Hour)
		rig.retire(call, issued, credentialhost.CauseWithdrawn)
		rig.quiet()
		require.Equal(t, leaseNotNeeded, rig.entry(call).state)
		require.Empty(t, rig.revokeCalls())
	})
	t.Run("replaced", func(t *testing.T) {
		rig := newRevokeRig(t)
		call, issued := rig.lease(1)
		rig.retire(call, issued, credentialhost.CauseReplaced)
		rig.quiet()
		require.Empty(t, rig.revokeCalls(), "the connections that read it are moving")
		rig.clock.Advance(revokeReplaceGrace - time.Second)
		rig.quiet()
		require.Empty(t, rig.revokeCalls())
		rig.clock.Advance(time.Second)
		rig.quiet()
		require.Len(t, rig.revokeCalls(), 1)
		require.Equal(t, leaseRevoked, rig.entry(call).state)
	})
	t.Run("replaced and ending within the grace", func(t *testing.T) {
		rig := newRevokeRig(t)
		call, issued := rig.lease(1)
		rig.clock.Advance(time.Hour - 10*time.Second)
		rig.retire(call, issued, credentialhost.CauseReplaced)
		rig.quiet()
		require.Equal(t, leaseNotNeeded, rig.entry(call).state)
		require.Empty(t, rig.revokeCalls())
	})
}

// A lease whose issuer stated nothing to revoke it by (no revocation handle, and not that the lease is unrevocable) has nothing to revoke it
// by: it is served, and the history says that the issuer gave nothing to end it by. The SDK refuses such a lease of an issuer that revokes, so
// that this is what the host does with one that no peer admitted. The private state that comes with it is no handle: it is not what a
// revocation names a lease by, and the host never writes it down.
func TestALeaseWithNoRevocationHandleIsServedAndRecordedAsOneThatTheIssuerGaveNothingToEndBy(t *testing.T) {
	rig := newRevokeRig(t)
	rig.onIssue = func(request credential.IssueRequest) (credential.IssueResult, error) {
		lease := credential.Issued(credential.Material{"token": []byte("t")}, credential.Until(rig.clock.Now().Add(time.Hour)))
		lease.IssuerPrivateState = []byte(revokeStatePrefix + request.OperationID)
		return lease, nil
	}

	call, issued := rig.revokeAndSettle(1, credentialhost.CauseWithdrawn)

	require.NotEmpty(t, issued.Material, "it is served")
	entry := rig.entry(call)
	require.Equal(t, leaseUnknown, entry.state)
	require.Equal(t, reasonNoState, entry.reason)
	require.Empty(t, rig.revokeCalls())
}

// An issue that ends in a way that may have made a lease that the host never learned of is recorded, at most once for each recipe in ten
// minutes.
func TestAnIssueThatMayHaveMadeALeaseIsRecordedOnceInTenMinutes(t *testing.T) {
	rig := newRevokeRig(t)
	rig.onIssue = func(credential.IssueRequest) (credential.IssueResult, error) {
		return nil, status.Error(codes.DeadlineExceeded, "")
	}
	attempt := func(n int) {
		_, err := rig.backend.Issue(t.Context(), rig.issueCall(n))
		require.ErrorIs(t, err, credentialhost.ErrUnavailable)
	}
	history := func() []*journalEntry {
		entries, err := rig.issued.journal.list(t.Context())
		require.NoError(t, err)
		return entries
	}

	attempt(1)
	require.Len(t, history(), 1)
	require.Equal(t, leaseUnknown, history()[0].state)
	require.Equal(t, reasonAttemptUnknown, history()[0].reason)
	attempt(2)
	require.Len(t, history(), 1, "an issuer that fails over and over does not fill the history")
	rig.clock.Advance(revokeUnknownEvery)
	attempt(3)
	require.Len(t, history(), 2)

	rig.onIssue = func(credential.IssueRequest) (credential.IssueResult, error) {
		return nil, &credential.FailureError{Kind: credential.ErrInteractionRequired, Slot: "", SuggestedIssuer: nil}
	}
	rig.clock.Advance(revokeUnknownEvery)
	_, err := rig.backend.Issue(t.Context(), rig.issueCall(4))
	require.ErrorIs(t, err, credentialhost.ErrSignInRequired)
	require.Len(t, history(), 2, "an issuer that refused to make one made none")
}

// A lease that cannot be written down is not served: it is revoked at once from what the host holds, and the issue is a failure that may
// end.
func TestALeaseThatCannotBeWrittenDownIsNotServedAndIsRevokedAtOnce(t *testing.T) {
	rig := newRevokeRig(t)
	rig.store.full.Store(true)
	call := rig.issueCall(1)

	issued, err := rig.backend.Issue(t.Context(), call)

	require.ErrorIs(t, err, credentialhost.ErrUnavailable)
	require.Empty(t, issued.Material)
	rig.quiet()
	calls := rig.revokeCalls()
	require.Len(t, calls, 1, "the issuer is asked to end what it made")
	require.Equal(t, call.Handle, calls[0].op.LeaseHandle)
	require.Equal(t, "handle-of-"+call.Operation, string(calls[0].op.RevocationHandle))
	require.Empty(t, calls[0].op.IssuerPrivateState, "and no state that renews it")
	entries, listErr := rig.issued.journal.list(t.Context())
	require.NoError(t, listErr)
	require.Empty(t, entries, "and there is no entry")
	rig.issued.revoker.mu.Lock()
	held := len(rig.issued.revoker.items)
	rig.issued.revoker.mu.Unlock()
	require.Zero(t, held, "nothing is held once it is revoked")
}

// A renewal grows the journal's last instant for the lease before the issuer is asked, is given the private state of the lease and no
// handle, and keeps the revocation handle that it came back with, which replaces the one before. A renewal that cannot be written down is
// not asked.
func TestARenewalGrowsTheLastInstantBeforeItIsAskedAndKeepsTheNewRevocationHandle(t *testing.T) {
	rig := newRevokeRig(t)
	call, issued := rig.lease(1)
	before := rig.entry(call).notAfter
	rig.onRenew = func(operation credential.LeaseOperation) (credential.IssueResult, error) {
		require.True(t, rig.entry(call).notAfter.After(before), "the instant grew before the issuer was asked")
		require.Equal(t, issued.State, operation.IssuerPrivateState, "a renewal is given the state that renews the lease")
		require.Empty(t, operation.RevocationHandle, "and never a handle")
		lease := credential.Issued(credential.Material{"token": []byte("again")}, credential.Until(rig.clock.Now().Add(2*time.Hour)))
		lease.RevocationHandle = []byte("handle-after-the-renewal")
		lease.IssuerPrivateState = []byte("state-after-the-renewal")
		return lease, nil
	}
	renewal := credentialhost.RenewCall{
		Recipe: call.Recipe, Operation: "renew-1", IssueOperation: call.Operation, MaxTTL: 2 * time.Hour, Handle: call.Handle, Revision: 1,
		State: issued.State,
	}

	renewed, err := rig.backend.Renew(t.Context(), renewal)

	require.NoError(t, err)
	require.Equal(t, []byte("handle-after-the-renewal"), renewed.RevocationHandle)
	require.Equal(t, []byte("state-after-the-renewal"), renewed.State, "the cache keeps the state for the next renewal")
	entry := rig.entry(call)
	require.Equal(t, rig.clock.Now().Add(2*time.Hour+revokeMargin), entry.notAfter)
	require.Equal(t, []byte("handle-after-the-renewal"), entry.secret.revocation, "the handle is replaced at the renewal")

	rig.store.down.Store(true)
	_, err = rig.backend.Renew(t.Context(), renewal)
	require.ErrorIs(t, err, credentialhost.ErrUnavailable, "with nothing to revoke it by, it is not renewed")
}

// A verdict that cannot be written is kept, and written when the store can be: the issuer is not asked again for it.
func TestAVerdictThatCannotBeWrittenIsKeptAndTheIssuerIsNotAskedAgain(t *testing.T) {
	rig := newRevokeRig(t)
	call, issued := rig.lease(1)
	rig.store.down.Store(true)
	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	rig.quiet()
	require.Len(t, rig.revokeCalls(), 1, "the issuer is asked from what the cache retired the lease with")
	require.Contains(t, rig.logText(), "could not be written down")

	rig.store.down.Store(false)
	rig.clock.Advance(revokeStoreRetry)
	rig.quiet()

	require.Len(t, rig.revokeCalls(), 1)
	require.Equal(t, leaseRevoked, rig.entry(call).state)
}

// A store that cannot be read does not lose the lease: it is asked for when it can be.
func TestALeaseThatTheStoreCannotBeReadForIsRevokedWhenItCanBe(t *testing.T) {
	rig := newRevokeRig(t)
	rig.answering(failing(status.Error(codes.Unavailable, "")))
	call, issued := rig.lease(1)
	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	rig.quiet()
	require.Len(t, rig.revokeCalls(), 1)
	rig.answering(func(revokeCall) (credential.Observation, error) { return revoked() })

	rig.store.down.Store(true)
	rig.clock.Advance(2 * time.Second)
	rig.quiet()
	require.Len(t, rig.revokeCalls(), 1, "the entry cannot be read, so nothing is asked")
	rig.store.down.Store(false)
	rig.clock.Advance(revokeStoreRetry)
	rig.quiet()

	require.Len(t, rig.revokeCalls(), 2)
	require.Equal(t, leaseRevoked, rig.entry(call).state)
}

// A panic in an attempt is contained: the lease stays owed, the log says so with fixed words, and the engine goes on.
func TestAPanicWhileRevokingIsContainedAndTheEngineGoesOn(t *testing.T) {
	rig := newRevokeRig(t)
	var first sync.Once
	rig.answering(func(revokeCall) (credential.Observation, error) {
		panicked := false
		first.Do(func() { panicked = true })
		if panicked {
			panic(revokeCanary)
		}
		return revoked()
	})
	call, issued := rig.lease(1)
	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	rig.quiet()

	entry := rig.entry(call)
	require.Equal(t, leaseOwed, entry.state)
	require.Equal(t, reasonUnreachable, entry.reason)
	require.Contains(t, rig.logText(), "recovered from a panic")
	require.NotContains(t, rig.logText(), revokeCanary)

	other, otherIssued := rig.revokeAndSettle(2, credentialhost.CauseWithdrawn)
	_ = otherIssued
	require.Equal(t, leaseRevoked, rig.entry(other).state)
}

// What an issuer gave is in the sealed entry and in the call to the issuer (the revocation handle), or in memory for a renewal (the private
// state), and in no log, error or rendering of the engine's.
func TestWhatAnIssuerGaveReachesNoLogErrorOrRendering(t *testing.T) {
	rig := newRevokeRig(t)
	rig.onIssue = func(credential.IssueRequest) (credential.IssueResult, error) {
		lease := credential.Issued(credential.Material{"token": []byte("t-" + revokeCanary)}, credential.Until(rig.clock.Now().Add(time.Hour)))
		lease.RevocationHandle = []byte("handle-" + revokeCanary)
		lease.IssuerPrivateState = []byte("state-" + revokeCanary)
		return lease, nil
	}
	rig.answering(failing(errors.New("the issuer said " + revokeCanary)))
	call, issued := rig.lease(1)
	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	rig.quiet()
	rig.store.down.Store(true)
	rig.clock.Advance(2 * time.Second)
	rig.quiet()
	rig.store.down.Store(false)

	r := rig.issued.revoker
	r.mu.Lock()
	rendered := fmt.Sprintf("%v %+v %#v", r.items, r.items[call.Operation], r.items[call.Operation])
	r.mu.Unlock()
	entry := rig.entry(call)
	rendered += fmt.Sprintf("%v %+v %#v %v %+v", entry, entry, entry, entry.secret, entry.secret)
	for _, secret := range []string{revokeCanary, hex.EncodeToString(call.Handle), string(call.Handle)} {
		require.NotContains(t, rendered, secret)
		require.NotContains(t, rig.logText(), secret)
	}
}

// Leases that are asked for at once are asked for by at most two for one issuer plugin and four in all, and never two at once for one lease.
func TestRevocationsAreCappedForAnIssuerAndInAll(t *testing.T) {
	rig := newRevokeRig(t)
	plugins := []string{issuerOne, issuerTwo, "issuer-three"}
	for _, plugin := range plugins {
		rig.bindExplicit(plugin)
	}
	var (
		mu      sync.Mutex
		current int
		perMax  = map[string]int{}
		perNow  = map[string]int{}
		total   int
	)
	entered, release := make(chan string, 16), make(chan struct{})
	// The callbacks wait for the release: a test that fails before it lets them go, so that the fixture's cleanup does not wait for them.
	var releaseOnce sync.Once
	letGo := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(letGo)
	rig.answering(func(call revokeCall) (credential.Observation, error) {
		plugin := strings.SplitN(string(call.op.RevocationHandle), "|", 2)[0]
		mu.Lock()
		current++
		perNow[plugin]++
		total = max(total, current)
		perMax[plugin] = max(perMax[plugin], perNow[plugin])
		mu.Unlock()
		entered <- plugin
		<-release
		mu.Lock()
		current--
		perNow[plugin]--
		mu.Unlock()
		return revoked()
	})
	n := 0
	var calls []credentialhost.IssueCall
	for _, plugin := range plugins {
		for range 3 {
			n++
			recipe := rig.recipe
			recipe.Issuer.Plugin = plugin
			rig.onIssue = func(request credential.IssueRequest) (credential.IssueResult, error) {
				lease := credential.Issued(credential.Material{"token": []byte("t")}, credential.Until(rig.clock.Now().Add(time.Hour)))
				lease.RevocationHandle = []byte(plugin + "|" + request.OperationID)
				return lease, nil
			}
			call := rig.issueCall(n)
			call.Recipe = recipe
			issued, err := rig.backend.Issue(t.Context(), call)
			require.NoError(t, err)
			calls = append(calls, call)
			expiry, _ := issued.Expiry.ExpiresAt()
			rig.backend.Retire(credentialhost.RetireCall{
				Recipe: recipe, Consumer: call.Consumer, Credential: call.Credential, Operation: call.Operation, Cause: credentialhost.CauseWithdrawn,
				Handle: call.Handle, Revision: 2, Expiry: expiry, RevocationHandle: issued.RevocationHandle,
			})
		}
	}
	for range revokeInFlight {
		select {
		case <-entered:
		case <-time.After(30 * time.Second): // No verdict depends on it.
			require.FailNow(t, "four revocations were not under way")
		}
	}
	r := rig.issued.revoker
	r.mu.Lock()
	flying, byIssuer := r.flying, maps.Clone(r.byIssuer)
	r.mu.Unlock()
	require.Equal(t, revokeInFlight, flying)
	for plugin, count := range byIssuer {
		require.LessOrEqual(t, count, revokePerIssuer, plugin)
	}
	for _, plugin := range plugins {
		rig.issued.WakeIssuer(plugin) // A wake never starts a second attempt of a lease that is under way.
	}
	r.mu.Lock()
	flying = r.flying
	r.mu.Unlock()
	require.Equal(t, revokeInFlight, flying)

	letGo()
	rig.quiet()

	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, revokeInFlight, total)
	for plugin, most := range perMax {
		require.LessOrEqual(t, most, revokePerIssuer, plugin)
	}
	for _, call := range calls {
		require.Equal(t, leaseRevoked, rig.entry(call).state)
	}
	require.Len(t, rig.revokeCalls(), len(calls), "each lease was asked for once")
}

// A restarted host finds the leases that were served as owed for the restart, and revokes them from the journal alone; a lease that this run
// serves is left alone.
func TestARestartedHostRevokesWhatTheJournalHoldsAndLeavesWhatItServes(t *testing.T) {
	rig := newRevokeRig(t)
	left, leftIssued := rig.lease(1)
	served, _ := rig.lease(2)
	second := newRevoker(rig.issued.journal, rig.processOf, rig.backend.source, rig.records.logger, rig.clock)
	second.unit = func() float64 { return 0.5 }
	t.Cleanup(second.close)
	second.noteServing(served.Operation)

	require.NoError(t, second.load(t.Context()))
	awaitQuiet(t, second, rig.clock)

	entry := rig.entry(left)
	require.Equal(t, leaseRevoked, entry.state)
	require.Equal(t, causeRestart, entry.cause)
	calls := rig.revokeCalls()
	require.Len(t, calls, 1)
	require.Equal(t, left.Handle, calls[0].op.LeaseHandle, "from what the journal holds")
	require.Equal(t, leftIssued.RevocationHandle, calls[0].op.RevocationHandle)
	require.Equal(t, leaseServing, rig.entry(served).state, "a lease that this run serves is not touched")
}

// A barrier returns when the leases that it waits for are settled, or when its caller gives up. A lease that is under way is one that it waits
// for, and one that it does not match is not.
func TestTheBarrierReturnsWhenTheLeasesAreSettledOrTheCallerGivesUp(t *testing.T) {
	rig := newRevokeRig(t)
	entered := make(chan struct{}, 2)
	gates := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
	opened := [2]func(){sync.OnceFunc(func() { close(gates[0]) }), sync.OnceFunc(func() { close(gates[1]) })}
	t.Cleanup(func() { opened[0](); opened[1]() }) // A test that fails before it opens them does not leave the issuer's calls hanging.
	var asked atomic.Int32
	rig.answering(func(revokeCall) (credential.Observation, error) {
		gate := gates[asked.Add(1)-1]
		entered <- struct{}{}
		<-gate
		return revoked()
	})
	mine := func(info revokeInfo) bool { return info.recipe == rig.id }
	other := func(revokeInfo) bool { return false }
	held := func() int {
		rig.issued.revoker.mu.Lock()
		defer rig.issued.revoker.mu.Unlock()
		return len(rig.issued.revoker.items)
	}
	awaitEntered := func(what string) {
		select {
		case <-entered:
		case <-time.After(30 * time.Second): // No verdict depends on it.
			require.FailNow(t, what)
		}
	}

	call, issued := rig.lease(1)
	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	awaitEntered("the issuer was not asked to revoke the first lease")
	rig.issued.revoker.settle(t.Context(), other) // A barrier that matches nothing returns, though a lease is under way.
	waited := make(chan struct{})
	go func() {
		rig.issued.revoker.settle(t.Context(), mine)
		close(waited)
	}()
	opened[0]() // The issuer answers.
	select {
	case <-waited:
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, "the barrier did not return when the lease was settled")
	}
	require.Equal(t, leaseRevoked, rig.entry(call).state)

	second, secondIssued := rig.lease(2)
	rig.retire(second, secondIssued, credentialhost.CauseWithdrawn)
	awaitEntered("the issuer was not asked to revoke the second lease")
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		rig.issued.revoker.settle(ctx, mine)
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, "the barrier did not return when its caller gave up")
	}
	require.Equal(t, 1, held(), "what it waited for is still under way")
	opened[1]()
	rig.quiet()
	require.Equal(t, leaseRevoked, rig.entry(second).state)
}

// Closing the engine ends an attempt that is under way and records nothing of it: the lease stays as the journal has it.
func TestClosingTheEngineEndsAnAttemptAndRecordsNothingOfIt(t *testing.T) {
	rig := newRevokeRig(t)
	entered := make(chan struct{})
	// The issuer's call ends when the engine does: it is told by its context, which a plugin's client honours.
	ended := make(chan struct{})
	rig.client.mu.Lock()
	rig.client.revokeWith = func(ctx context.Context, _ credential.LeaseOperation) (credential.Observation, error) {
		close(entered)
		select {
		case <-ctx.Done():
			close(ended)
			return credential.Observation{}, ctx.Err()
		case <-time.After(30 * time.Second): // No verdict depends on it: a call that the engine did not end is the failure.
			return revoked()
		}
	}
	rig.client.mu.Unlock()
	call, issued := rig.lease(1)
	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	select {
	case <-entered:
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, "the engine did not ask the issuer to revoke the lease")
	}

	rig.issued.revoker.close()

	select {
	case <-ended:
	default:
		require.FailNow(t, "the context that the issuer was called with was not ended with the engine")
	}

	require.Equal(t, leaseServing, rig.entry(call).state, "what was owed is still in the journal as it was")
}

// shortLogin is a lease source whose logins have five seconds left, as a login does that is about to end.
type shortLogin struct{ credentialhost.LeaseSource }

func (s shortLogin) Lease(ctx context.Context, who credentialhost.Requester, id credentialhost.CredentialID) (credential.Lease, error) {
	lease, err := s.LeaseSource.Lease(ctx, who, id)
	if err == nil {
		lease.Expiry = credential.Until(time.Now().Add(5 * time.Second))
	}
	return lease, err
}

// newLoginRig is a host whose issuer revokes with a login that a person entered, which the issuer reads through the operation.
func newLoginRig(t *testing.T) (*revokeRig, *chainedFixture, credentialhost.CredentialID) {
	t.Helper()
	cf := newChainedFixture(t)
	parent := cf.parent("the-login")
	rig := newRevokeRigOver(t, cf.issuedFixture, "k8s", map[string]credentialhost.CredentialID{"session": parent})
	return rig, cf, parent
}

// readsLogin makes the issuer read its input as an issuer does, and say what it read in the answer of the test.
func (rig *revokeRig) readsLogin(cf *chainedFixture, answer func(login string) (credential.Observation, error)) {
	rig.readsLoginFor(cf, func(_ revokeCall, login string) (credential.Observation, error) { return answer(login) })
}

// readsLoginFor is readsLogin for a test whose answer is of the call as well: the handle that the issuer is asked with, say.
func (rig *revokeRig) readsLoginFor(cf *chainedFixture, answer func(call revokeCall, login string) (credential.Observation, error)) {
	rig.answering(func(call revokeCall) (credential.Observation, error) {
		if len(call.op.Inputs) != 1 || call.op.Inputs[0].Slot != "session" {
			return credential.Observation{}, errors.New("not the input that the issuer declares")
		}
		lease, err := cf.generation.Get(context.Background(), call.op.Inputs[0].Ref, nil)
		if err != nil {
			return credential.Observation{}, err
		}
		login := string(lease.Material["token"])
		cf.generation.ReleaseLease(lease)
		return answer(call, login)
	})
}

// The issuer is served the login that the recipe names while it revokes, whatever life the login has left: a revocation takes a moment, and
// a login that is about to end is as good as any for it.
func TestARevocationIsGivenTheLoginOfTheRecipeWhateverLifeItHasLeft(t *testing.T) {
	rig, cf, _ := newLoginRig(t)
	call, issued := rig.lease(1)
	var read string
	rig.readsLogin(cf, func(login string) (credential.Observation, error) {
		read = login
		return revoked()
	})
	cf.source = func() credentialhost.LeaseSource { return shortLogin{LeaseSource: cf.spy} }

	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	rig.quiet()

	require.Equal(t, "the-login", read)
	require.Equal(t, leaseRevoked, rig.entry(call).state)
	require.Len(t, rig.revokeCalls(), 1)
}

// A login that the service rejects leaves the lease owed for a person to sign in again, and the issuer is not asked meanwhile; replacing
// the login wakes the revocation at once.
func TestALoginThatIsRejectedLeavesTheLeaseOwedUntilItIsReplaced(t *testing.T) {
	rig, cf, parent := newLoginRig(t)
	call, issued := rig.lease(1)
	rig.readsLogin(cf, func(string) (credential.Observation, error) {
		return credential.Observation{}, &credential.FailureError{Kind: credential.ErrInteractionRequired, Slot: "session", SuggestedIssuer: nil}
	})
	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	rig.quiet()
	entry := rig.entry(call)
	require.Equal(t, leaseOwed, entry.state)
	require.Equal(t, reasonSignIn, entry.reason)
	require.Len(t, rig.revokeCalls(), 1)

	rig.clock.Advance(2 * time.Second)
	rig.quiet()
	require.Len(t, rig.revokeCalls(), 1, "a login that needs a person is not read for the issuer")
	require.Equal(t, reasonSignIn, rig.entry(call).reason)

	var read string
	rig.readsLogin(cf, func(login string) (credential.Observation, error) {
		read = login
		return revoked()
	})
	_, err := cf.stored.Replace(t.Context(), parent, credential.Material{"token": []byte("the-new-login")})
	require.NoError(t, err)
	rig.quiet()

	require.Equal(t, "the-new-login", read, "without the clock moving")
	require.Equal(t, leaseRevoked, rig.entry(call).state)
	require.Len(t, rig.revokeCalls(), 2)
}

// A login that was deleted cannot be read: the issuer is not asked, and the lease is failed because the login is gone.
func TestALoginThatWasDeletedFailsTheLeaseWithoutAskingTheIssuer(t *testing.T) {
	rig, cf, parent := newLoginRig(t)
	call, issued := rig.lease(1)
	require.NoError(t, cf.stored.Delete(t.Context(), parent))

	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	rig.quiet()

	entry := rig.entry(call)
	require.Equal(t, leaseFailed, entry.state)
	require.Equal(t, reasonLoginDeleted, entry.reason)
	require.Empty(t, rig.revokeCalls())
}

// Every way that the host ends a lease that it holds tells the engine why, so that the entry says so: a deleted recipe, an issuer's plugin
// that was uninstalled, a consumer's plugin that was, and a reset of the store.
func TestEveryWayThatTheHostEndsALeaseTellsTheEngineWhy(t *testing.T) {
	rows := []struct {
		name  string
		end   func(t *testing.T, rig *revokeRig)
		cause credentialhost.RetireCause
	}{
		{"the recipe is deleted", func(t *testing.T, rig *revokeRig) { require.NoError(t, rig.issued.Delete(t.Context(), rig.id)) }, credentialhost.CauseRecipeDeleted},
		// The uninstall asks the issuer to revoke what it serves while it runs (the cache retires the leases for the removal); what the erase of its
		// records finds after that is dropped with the issuer (forgetPlugin, below).
		{"the issuer's plugin is uninstalled", func(_ *testing.T, rig *revokeRig) { rig.issued.retireIssuer(issuerOne) }, credentialhost.CauseIssuerRemoved},
		{"the consumer's plugin is uninstalled", func(_ *testing.T, rig *revokeRig) { rig.issued.forgetPlugin(issuedConsumer) }, credentialhost.CauseConsumerRemoved},
		{"the store is reset", func(_ *testing.T, rig *revokeRig) { rig.issued.forgetAll() }, credentialhost.CauseStoreReset},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			rig := newRevokeRig(t)
			// The cache reads the wall clock: the leases that the issuer makes, and the engine's clock, are by it.
			rig.clock = newFakeRevokeClockAt(time.Now())
			rig.attach()
			rig.onIssue = func(request credential.IssueRequest) (credential.IssueResult, error) {
				lease := credential.Issued(credential.Material{"token": []byte("token-" + request.OperationID)}, credential.Until(time.Now().Add(time.Hour)))
				lease.RevocationHandle = []byte("handle-of-" + request.OperationID)
				return lease, nil
			}
			rig.answering(failing(status.Error(codes.Unavailable, "")))
			lease, err := rig.issued.Cache().Lease(t.Context(), who(issuedConsumer), rig.id)
			require.NoError(t, err)
			rig.issued.Cache().Release(lease)

			row.end(t, rig)
			rig.quiet()

			entries, err := rig.issued.journal.list(t.Context())
			require.NoError(t, err)
			require.Len(t, entries, 1)
			require.Equal(t, leaseOwed, entries[0].state)
			require.Equal(t, row.cause, entries[0].cause)
			require.Len(t, rig.revokeCalls(), 1, "and the issuer was asked, whoever ended it")
		})
	}
}

// An attempt that works from what the journal holds learns the logins that the issuer signs in with while it is under way. The barriers of a
// delete and of a reset, and the replacement of a login, read them from the item as they go through the engine's items, so the attempt
// writes them under the engine's lock. Nothing orders the two but that lock, so the test lets them meet over and over; the race detector
// says when they do unguarded.
func TestAnAttemptThatLearnsTheLoginsOfALeaseDoesNotRaceWithTheBarriers(t *testing.T) {
	rig, _, parent := newLoginRig(t)
	gaveUp, giveUp := context.WithCancel(t.Context())
	giveUp()
	for round := 1; round <= 40; round++ {
		call, _ := rig.lease(round)
		// The host that made the lease is gone: the one that starts owes it, and works from the journal alone.
		second := newRevoker(rig.issued.journal, rig.processOf, rig.backend.source, rig.records.logger, rig.clock)
		second.unit = func() float64 { return 0.5 }
		require.NoError(t, second.load(t.Context()))
		stalled := false
		backstop := time.After(30 * time.Second) // No verdict depends on it.
		for !stalled {
			// What a delete of the login asks of the items while the attempt is under way: one look at each, and the caller has given up.
			second.settle(gaveUp, func(info revokeInfo) bool { return !info.inputsKnown || slices.Contains(info.inputs, parent) })
			second.mu.Lock()
			busy := second.flying > 0
			for _, it := range second.items {
				busy = busy || !it.nextAt.After(rig.clock.Now())
			}
			second.mu.Unlock()
			if !busy {
				break
			}
			select {
			case <-backstop:
				stalled = true // The engine is closed below, so that nothing is left running, and then the round fails.
			default:
			}
		}
		second.close()

		require.False(t, stalled, "the attempt did not end in round %d", round)
		require.Equal(t, leaseRevoked, rig.entry(call).state)
	}
}

// The host ends its leases while the issuers still run: the cache is closed, the issues that are under way land and the revocations that
// are due are made, and Drain returns when they are, or when the budget ends.
func TestDrainMakesTheRevocationsThatAreDueAndLetsAnIssueThatIsUnderWayLandAndBeRevoked(t *testing.T) {
	rig := newRevokeRig(t)
	rig.clock = newFakeRevokeClockAt(time.Now()) // The cache reads the wall clock, and so does the lease that it is given.
	rig.attach()
	left, leftIssued := rig.lease(1)
	entered, gate := make(chan struct{}), make(chan struct{})
	rig.onIssue = func(request credential.IssueRequest) (credential.IssueResult, error) {
		close(entered)
		<-gate
		lease := credential.Issued(credential.Material{"token": []byte("late")}, credential.Until(time.Now().Add(time.Hour)))
		lease.RevocationHandle = []byte("handle-of-" + request.OperationID)
		return lease, nil
	}
	leased := make(chan error, 1)
	go func() {
		_, err := rig.issued.Cache().Lease(t.Context(), who(issuedConsumer), rig.id)
		leased <- err
	}()
	<-entered
	// The cache is closed when its subscribers are told that the credential is gone: the issue is let land after that, and not before.
	var closedOnce sync.Once
	closed := make(chan struct{})
	_, unsubscribe, err := rig.issued.Cache().Subscribe(t.Context(), who(issuedConsumer), rig.id, func(next credential.Replacement) {
		if next.Status == credential.StatusUnbound {
			closedOnce.Do(func() { close(closed) })
		}
	})
	require.NoError(t, err)
	defer unsubscribe()
	rig.retire(left, leftIssued, credentialhost.CauseShutdown)
	drained := make(chan struct{})
	go func() {
		rig.issued.Drain(t.Context())
		close(drained)
	}()
	select {
	case <-closed:
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, "the drain did not close the cache")
	}

	close(gate)
	select {
	case <-drained:
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, "the drain did not return")
	}

	require.Error(t, <-leased, "the lease that landed after the cache closed is not served")
	require.Equal(t, leaseRevoked, rig.entry(left).state)
	requests := rig.client.asked()
	require.Len(t, requests, 2, "the issue of the first lease, and the one that landed after the cache closed")
	landed, err := rig.issued.journal.read(t.Context(), requests[1].OperationID)
	require.NoError(t, err)
	require.Equal(t, leaseRevoked, landed.state, "and was revoked: the issuer was asked to end what it made")
	require.Len(t, rig.revokeCalls(), 2)
	_, err = rig.issued.Cache().Lease(t.Context(), who(issuedConsumer), rig.id)
	require.ErrorIs(t, err, credentialhost.ErrUnavailable, "and the cache is closed")
}

// A login is not deleted before the revocation that signs in with it has been made: the delete waits for it.
func TestADeleteOfALoginWaitsForTheRevocationThatSignsInWithIt(t *testing.T) {
	rig, cf, parent := newLoginRig(t)
	call, issued := rig.lease(1)
	entered, release := make(chan struct{}), make(chan struct{})
	var read string
	rig.readsLogin(cf, func(login string) (credential.Observation, error) {
		close(entered)
		<-release
		read = login
		return revoked()
	})
	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	<-entered
	deleted := make(chan error, 1)
	go func() { deleted <- cf.stored.Delete(t.Context(), parent) }()
	close(release)

	select {
	case err := <-deleted:
		require.NoError(t, err)
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, "the delete did not return")
	}

	require.Equal(t, leaseRevoked, rig.entry(call).state)
	require.Equal(t, "the-login", read)
	_, err := cf.stored.Info(t.Context(), parent)
	require.ErrorIs(t, err, ErrCredentialNotFound, "and then it is gone")
}

// settleIssuer asks, now, for what the issuer is owed, whatever the wait that the engine had planned, and does not wait for a lease that
// is parked.
func TestSettleIssuerAsksNowAndDoesNotWaitForWhatIsParked(t *testing.T) {
	rig := newRevokeRig(t)
	rig.answering(failing(status.Error(codes.Unavailable, "")))
	owed, owedIssued := rig.lease(1)
	rig.retire(owed, owedIssued, credentialhost.CauseWithdrawn)
	rig.quiet()
	require.Len(t, rig.revokeCalls(), 1)
	rig.bindExplicit(issuerTwo)
	parkedCall := rig.issueCall(2)
	parkedCall.Recipe.Issuer.Plugin = issuerTwo
	parkedIssued, err := rig.backend.Issue(t.Context(), parkedCall)
	require.NoError(t, err)
	rig.unbind(issuerTwo)
	expiry, _ := parkedIssued.Expiry.ExpiresAt()
	rig.backend.Retire(credentialhost.RetireCall{
		Recipe: parkedCall.Recipe, Consumer: parkedCall.Consumer, Credential: parkedCall.Credential, Operation: parkedCall.Operation,
		Cause: credentialhost.CauseWithdrawn, Handle: parkedCall.Handle, Revision: 2, Expiry: expiry, RevocationHandle: parkedIssued.RevocationHandle,
	})
	rig.quiet()
	rig.answering(func(revokeCall) (credential.Observation, error) { return revoked() })

	rig.issued.settleIssuer(t.Context(), issuerTwo)
	require.Len(t, rig.revokeCalls(), 1, "a lease that is parked is not waited for, and its issuer was not asked")
	rig.issued.settleIssuer(t.Context(), issuerOne)

	require.Equal(t, leaseRevoked, rig.entry(owed).state, "the issuer was asked again at once: the clock did not move")
	require.Len(t, rig.revokeCalls(), 2)
}

// settleAll asks, now, for everything that is owed.
func TestSettleAllAsksNowForEverythingThatIsOwed(t *testing.T) {
	rig := newRevokeRig(t)
	rig.answering(failing(status.Error(codes.Unavailable, "")))
	var calls []credentialhost.IssueCall
	for n := 1; n <= 3; n++ {
		call, issued := rig.lease(n)
		rig.retire(call, issued, credentialhost.CauseWithdrawn)
		calls = append(calls, call)
	}
	rig.quiet()
	rig.answering(func(revokeCall) (credential.Observation, error) { return revoked() })

	rig.issued.settleAll(t.Context())

	for _, call := range calls {
		require.Equal(t, leaseRevoked, rig.entry(call).state)
	}
}

// A lease that the cache retires for the removal of an issuer that runs is revoked as any other is; one that it retires after the plugin is
// gone has nobody to ask, and is given up at once, as failed because its issuer was removed, with no call and nothing kept of what the
// issuer gave.
func TestALeaseRetiredForTheRemovalOfAnIssuerIsRevokedWhileItRunsAndGivenUpWhenItDoesNot(t *testing.T) {
	rig := newRevokeRig(t)
	running, runningIssued := rig.lease(1)
	rig.retire(running, runningIssued, credentialhost.CauseIssuerRemoved)
	rig.quiet()
	require.Equal(t, leaseRevoked, rig.entry(running).state)
	require.Len(t, rig.revokeCalls(), 1, "the issuer ran, and was asked")

	gone, goneIssued := rig.lease(2)
	rig.unbind(issuerOne)
	rig.retire(gone, goneIssued, credentialhost.CauseIssuerRemoved)
	rig.quiet()

	entry := rig.entry(gone)
	require.Equal(t, leaseFailed, entry.state)
	require.Equal(t, reasonIssuerRemoved, entry.reason)
	require.Len(t, rig.revokeCalls(), 1, "nobody was asked for the lease of the plugin that was gone")
	rig.issued.revoker.mu.Lock()
	defer rig.issued.revoker.mu.Unlock()
	require.Empty(t, rig.issued.revoker.items, "and the engine holds nothing of it")
}

// The engine holds nothing for an issuer that was removed, so a plugin installed under its ID is never asked to revoke what the first one
// made: what was owed for it, and what an attempt that was under way would have recorded, is dropped, and the namesake's bind wakes nothing.
func TestTheEngineHoldsNothingForAnIssuerThatWasRemovedSoANamesakeIsNeverAskedForWhatItMade(t *testing.T) {
	rig := newRevokeRig(t)
	rig.answering(failing(status.Error(codes.Unavailable, "")))
	owed, owedIssued := rig.lease(1)
	rig.retire(owed, owedIssued, credentialhost.CauseWithdrawn)
	rig.quiet()
	require.Len(t, rig.revokeCalls(), 1)
	require.Equal(t, leaseOwed, rig.entry(owed).state)

	rig.issued.revoker.forgetIssuer(issuerOne, []string{owed.Operation}) // Its retirement came before the erase: the engine holds it, and drops it.
	rig.unbind(issuerOne)
	rig.bindExplicit(issuerOne) // A plugin of the same ID, installed after it, and bound.
	rig.answering(func(revokeCall) (credential.Observation, error) { return revoked() })
	rig.issued.revoker.wakeIssuer(issuerOne)
	rig.quiet()

	require.Len(t, rig.revokeCalls(), 1, "the namesake was not asked to revoke the lease of the plugin that was removed")
	rig.issued.revoker.mu.Lock()
	defer rig.issued.revoker.mu.Unlock()
	require.Empty(t, rig.issued.revoker.items)
	require.Empty(t, rig.issued.revoker.refused, "and a retirement that the engine held is not one that it refuses when it comes")
}

// A barrier of an issuer does not wait for a lease whose issuer is not running: it is owed for as long as that lasts, which the caller
// cannot bear to wait for, and the barrier returns with it still owed.
func TestTheBarrierOfAnIssuerDoesNotWaitForALeaseWhoseIssuerDoesNotRun(t *testing.T) {
	rig := newRevokeRig(t)
	call, issued := rig.lease(1)
	rig.unbind(issuerOne)
	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	rig.quiet()

	done := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		rig.issued.settleIssuer(ctx, issuerOne)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second): // Its own budget is ten seconds, which a barrier that waits for what is parked takes whole; no verdict depends on this.
		cancel()
		<-done
		require.FailNow(t, "the barrier waited for a lease whose issuer is not running")
	}

	require.Equal(t, leaseOwed, rig.entry(call).state, "it is still owed")
	require.Empty(t, rig.revokeCalls())
}

// A barrier of a login does not wait for a lease that is known to read no login: it is owed for as long as its issuer cannot be reached, and a
// delete of a login that it does not read has no reason to wait for it.
func TestTheBarrierOfALoginDoesNotWaitForALeaseThatReadsNoLogin(t *testing.T) {
	rig := newRevokeRig(t)
	rig.answering(failing(status.Error(codes.Unavailable, "")))
	call, issued := rig.lease(1)
	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	rig.quiet()
	require.Len(t, rig.revokeCalls(), 1)

	done := make(chan struct{})
	go func() {
		rig.issued.settleLogin(t.Context(), "a-login-that-the-lease-does-not-read")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second): // Its own budget is ten seconds; no verdict depends on this.
		require.FailNow(t, "the barrier waited for a lease that reads no login")
	}

	require.Len(t, rig.revokeCalls(), 1, "and it asked for nothing: the login is not the lease's")
}

// A barrier of an issuer asks for every lease that the issuer made, the one that is left alone for the replacement grace too: after the plugin
// stops nobody can revoke it, so the grace is not waited for.
func TestTheBarrierOfAnIssuerAsksForALeaseThatIsLeftAloneForTheGrace(t *testing.T) {
	rig := newRevokeRig(t)
	call, issued := rig.lease(1)
	rig.retire(call, issued, credentialhost.CauseReplaced)
	rig.quiet()
	require.Empty(t, rig.revokeCalls(), "a replaced lease is left alone for the grace")

	rig.issued.settleIssuer(t.Context(), issuerOne) // The plugin is about to stop.

	require.Len(t, rig.revokeCalls(), 1)
	require.Equal(t, leaseRevoked, rig.entry(call).state)
}

// The erase of the records of an issuer's plugin calls the hook that makes the host forget it. A lease that is held in memory only (its entry
// could not be written) is dropped by it with what the issuer gave, so that a plugin installed under the same ID is never asked to revoke it.
func TestTheEraseOfAnIssuersRecordsDropsWhatTheEngineHoldsOfItInMemory(t *testing.T) {
	rig := newRevokeRig(t)
	rig.store.down.Store(true) // The journal cannot be written: the lease is held in memory only.
	rig.answering(failing(status.Error(codes.Unavailable, "")))
	_, err := rig.backend.Issue(t.Context(), rig.issueCall(1))
	require.ErrorIs(t, err, credentialhost.ErrUnavailable, "a lease that cannot be written down is not served")
	rig.quiet()
	require.Len(t, rig.revokeCalls(), 1)
	r := rig.issued.revoker
	r.mu.Lock()
	held := len(r.items)
	r.mu.Unlock()
	require.Equal(t, 1, held, "the lease is held in memory, with what the issuer gave")

	rig.records.erased(issuerOne) // What the erase of the plugin's records calls.

	r.mu.Lock()
	defer r.mu.Unlock()
	require.Empty(t, r.items, "nothing of what the issuer gave is left for a plugin installed under its ID")
}

// The same hook ends an attempt that is under way, which records nothing of what the issuer answers: the entry stays as it was.
func TestTheEraseOfAnIssuersRecordsEndsAnAttemptThatIsUnderWayAndRecordsNothingOfIt(t *testing.T) {
	rig := newRevokeRig(t)
	entered := make(chan struct{})
	rig.client.mu.Lock()
	rig.client.revokeWith = func(ctx context.Context, _ credential.LeaseOperation) (credential.Observation, error) {
		close(entered)
		select {
		case <-ctx.Done():
			return credential.Observation{}, ctx.Err()
		case <-time.After(30 * time.Second): // No verdict depends on it: a call that the hook did not end is the failure.
			return revoked()
		}
	}
	rig.client.mu.Unlock()
	call, issued := rig.lease(1)
	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	<-entered

	rig.records.erased(issuerOne)
	rig.quiet()

	r := rig.issued.revoker
	r.mu.Lock()
	held := len(r.items)
	r.mu.Unlock()
	require.Zero(t, held, "the attempt that was under way is ended and dropped")
	require.Equal(t, leaseServing, rig.entry(call).state, "and nothing of it was recorded")
}

// A barrier waits for a lease that is under way, or that is due and waits for nothing but a place among the attempts: not for one that waits for
// something that time does not bring, or that was put off to a later time.
func TestALeaseIsOwedToABarrierWhenItIsUnderWayOrDueAndNotParked(t *testing.T) {
	now := time.Date(2030, time.March, 1, 12, 0, 0, 0, time.UTC)
	for name, row := range map[string]struct {
		item revokeItem
		owed bool
	}{
		"under way":                          {revokeItem{flying: true, nextAt: now.Add(time.Hour)}, true},
		"under way, and parked":              {revokeItem{flying: true, parked: true}, true},
		"due now":                            {revokeItem{nextAt: now}, true},
		"overdue":                            {revokeItem{nextAt: now.Add(-time.Minute)}, true},
		"put off to a later time":            {revokeItem{nextAt: now.Add(time.Nanosecond)}, false},
		"parked":                             {revokeItem{parked: true}, false},
		"parked, and its instant has come":   {revokeItem{parked: true, nextAt: now.Add(-time.Minute)}, false},
		"due, with no instant planned":       {revokeItem{}, true},
		"put off to a later time and parked": {revokeItem{parked: true, nextAt: now.Add(time.Hour)}, false},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, row.owed, row.item.owedAt(now))
		})
	}
}

// A barrier asks for what it matches once, now, and does not wait for what is put off after that: the retry that the answer of an issuer planned,
// and the retry of a verdict that could not be written, are left to the engine and the journal, as at the end of the host. The caller is not made
// to wait the whole of its budget for a lease that no wait of the barrier can settle.
func TestABarrierDoesNotWaitForALeaseThatWasPutOffToALaterTime(t *testing.T) {
	barriers := map[string]func(ctx context.Context, rig *revokeRig){
		"of an issuer": func(ctx context.Context, rig *revokeRig) { rig.issued.settleIssuer(ctx, issuerOne) },
		"of a reset":   func(ctx context.Context, rig *revokeRig) { rig.issued.settleAll(ctx) },
	}
	causes := map[string]func(rig *revokeRig){
		"the issuer cannot be reached":  func(rig *revokeRig) { rig.answering(failing(status.Error(codes.Unavailable, ""))) },
		"the verdict cannot be written": func(rig *revokeRig) { rig.store.down.Store(true) },
	}
	for barrierName, barrier := range barriers {
		for causeName, cause := range causes {
			t.Run(barrierName+" and "+causeName, func(t *testing.T) {
				rig := newRevokeRig(t)
				call, issued := rig.lease(1)
				cause(rig)
				rig.retire(call, issued, credentialhost.CauseWithdrawn)
				rig.quiet()
				asked := len(rig.revokeCalls())
				require.Equal(t, 1, asked, "the lease was tried, and put off")

				done := make(chan struct{})
				go func() {
					barrier(t.Context(), rig)
					close(done)
				}()
				select {
				case <-done:
				case <-time.After(5 * time.Second): // The budget of a barrier is ten seconds or more, which one that waits for what is put off takes whole; no verdict depends on this.
					require.FailNow(t, "the barrier waited for a lease that was put off to a later time")
				}

				rig.issued.revoker.mu.Lock()
				defer rig.issued.revoker.mu.Unlock()
				require.Len(t, rig.issued.revoker.items, 1, "and the lease is still owed")
			})
		}
	}
}

// issuingRig is a host whose issuer makes a lease of an hour for each issue: the cache reads the wall clock, and the lease that the issuer
// makes and the clock of the engine are by it.
func issuingRig(t *testing.T) *revokeRig {
	t.Helper()
	rig := newRevokeRig(t)
	rig.clock = newFakeRevokeClockAt(time.Now())
	rig.attach()
	rig.onIssue = func(request credential.IssueRequest) (credential.IssueResult, error) {
		lease := credential.Issued(credential.Material{"token": []byte("token-" + request.OperationID)}, credential.Until(time.Now().Add(time.Hour)))
		lease.RevocationHandle = []byte("handle-of-" + request.OperationID)
		return lease, nil
	}
	return rig
}

// heldLease is a host whose issuer made a lease that a caller holds a copy of.
func heldLease(t *testing.T) (*revokeRig, credential.Lease) {
	t.Helper()
	rig := issuingRig(t)
	held, err := rig.issued.Cache().Lease(t.Context(), who(issuedConsumer), rig.id)
	require.NoError(t, err)
	return rig, held
}

// The removal of an issuer's plugin has the leases that it made revoked before the plugin stops, those that a caller still holds a copy of too:
// the cache retires such a lease when the last copy is given back, and the removal waits for that, within its budget, and then for the revocation.
func TestAnUninstallWaitsForTheLeaseThatACallerHoldsACopyOfAndHasItRevokedBeforeTheIssuerStops(t *testing.T) {
	rig, held := heldLease(t)
	entered, gate := make(chan struct{}, 1), make(chan struct{})
	opened := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(opened)
	rig.answering(func(revokeCall) (credential.Observation, error) {
		entered <- struct{}{}
		<-gate
		return revoked()
	})
	var closedOnce sync.Once
	ended := make(chan struct{})
	_, unsubscribe, err := rig.issued.Cache().Subscribe(t.Context(), who(issuedConsumer), rig.id, func(next credential.Replacement) {
		if next.Status == credential.StatusUnbound {
			closedOnce.Do(func() { close(ended) })
		}
	})
	require.NoError(t, err)
	defer unsubscribe()

	drained := make(chan struct{})
	go func() {
		rig.issued.drainIssuer(t.Context(), issuerOne)
		close(drained)
	}()
	select {
	case <-ended:
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, "the removal did not end the lease")
	}
	require.Empty(t, rig.revokeCalls(), "a copy is out: the lease is retired when it is given back")

	rig.issued.Cache().Release(held)
	select {
	case <-entered:
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, "the issuer was not asked to revoke the lease when the copy was given back")
	}
	select {
	case <-drained:
		require.FailNow(t, "the removal went on before the issuer had revoked the lease")
	default:
	}
	opened()

	select {
	case <-drained:
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, "the removal did not return")
	}
	require.Len(t, rig.revokeCalls(), 1, "the issuer revoked the lease before the removal returned, which is before the plugin stops")
	operation := rig.client.asked()[0].OperationID
	entry, err := rig.issued.journal.read(t.Context(), operation)
	require.NoError(t, err)
	require.Equal(t, leaseRevoked, entry.state)
	require.Equal(t, credentialhost.CauseIssuerRemoved, entry.cause)
}

// A copy that a caller gives back after the removal of the issuer's plugin is done, because the removal could not wait for it, tells nobody: the
// lease that it holds is given up with the plugin's records, and no plugin is asked to revoke it, a stopped one or one that was installed under the
// same ID after it.
func TestACopyThatIsGivenBackAfterTheIssuerWasRemovedTellsNobodyToRevokeTheLease(t *testing.T) {
	for name, namesake := range map[string]bool{"the plugin is not bound": false, "a plugin of the same ID is bound": true} {
		t.Run(name, func(t *testing.T) {
			rig, held := heldLease(t)
			rig.issued.retireIssuer(issuerOne) // The removal ends the lease, and the copy that is out keeps it from being retired.
			rig.unbind(issuerOne)              // The plugin stops.
			rig.issued.forgetPlugin(issuerOne) // Its records are erased.
			if namesake {
				rig.bindExplicit(issuerOne) // A plugin of the same ID is installed after it, and bound.
			}

			rig.issued.Cache().Release(held)
			rig.quiet()

			require.Empty(t, rig.revokeCalls(), "nobody was asked to revoke the lease of the plugin that was removed")
			rig.issued.revoker.mu.Lock()
			defer rig.issued.revoker.mu.Unlock()
			require.Empty(t, rig.issued.revoker.items, "and the engine holds nothing of it")
		})
	}
}

// pausedRetire is the backend of a cache whose Retire waits, before it tells the engine, until the test lets it go: the call that the cache
// makes when the last copy of a lease is given back, held up on its way.
type pausedRetire struct {
	issuedBackend
	entered chan struct{}
	proceed chan struct{}
	once    sync.Once
}

func (p *pausedRetire) Retire(call credentialhost.RetireCall) {
	p.once.Do(func() { close(p.entered) })
	<-p.proceed
	p.issuedBackend.Retire(call)
}

// A retirement that is under way when the records of the issuer's plugin are erased cannot be taken back by the cache: the last copy was given
// back, and the call to the engine is held up until after the removal is done, and a plugin of the same ID has been installed and bound. The
// engine refuses it when it comes, and no plugin is asked to revoke the lease.
func TestARetirementThatIsUnderWayWhenTheIssuerIsErasedIsRefusedWhenItComesAndNoPluginIsAskedForTheLease(t *testing.T) {
	for name, namesake := range map[string]bool{"the plugin is not bound": false, "a plugin of the same ID is bound": true} {
		t.Run(name, func(t *testing.T) {
			rig := newRevokeRig(t)
			rig.clock = newFakeRevokeClockAt(time.Now())
			rig.attach()
			rig.onIssue = func(request credential.IssueRequest) (credential.IssueResult, error) {
				lease := credential.Issued(credential.Material{"token": []byte("token-" + request.OperationID)}, credential.Until(time.Now().Add(time.Hour)))
				lease.RevocationHandle = []byte("handle-of-" + request.OperationID)
				return lease, nil
			}
			paused := &pausedRetire{issuedBackend: rig.backend, entered: make(chan struct{}), proceed: make(chan struct{})}
			rig.issued.cache.Close()
			rig.issued.cache = credentialhost.NewLeaseCache(paused, issuedBook{issued: rig.issued})
			release := sync.OnceFunc(func() { close(paused.proceed) })
			t.Cleanup(release)
			held, err := rig.issued.Cache().Lease(t.Context(), who(issuedConsumer), rig.id)
			require.NoError(t, err)

			rig.issued.retireIssuer(issuerOne) // The removal ends the lease, and the copy that is out keeps it from being retired.
			given := make(chan struct{})
			go func() {
				rig.issued.Cache().Release(held)
				close(given)
			}()
			select {
			case <-paused.entered: // The last copy is given back, and the call to the engine is held up.
			case <-time.After(30 * time.Second): // No verdict depends on it.
				require.FailNow(t, "the lease was not retired when the copy was given back")
			}
			rig.issued.drainIssuer(canceled(t), issuerOne) // The budget of the removal is over, and the retirement is not.
			rig.unbind(issuerOne)                          // The plugin stops.
			rig.issued.forgetPlugin(issuerOne)             // Its records are erased.
			if namesake {
				rig.bindExplicit(issuerOne) // A plugin of the same ID is installed after it, and bound.
			}

			release() // The retirement goes on.
			select {
			case <-given:
			case <-time.After(30 * time.Second): // No verdict depends on it.
				require.FailNow(t, "the copy was not given back")
			}
			rig.quiet()

			require.Empty(t, rig.revokeCalls(), "nobody was asked to revoke the lease of the plugin that was removed")
			rig.issued.revoker.mu.Lock()
			defer rig.issued.revoker.mu.Unlock()
			require.Empty(t, rig.issued.revoker.items, "and the engine holds nothing of it")
			require.Empty(t, rig.issued.revoker.refused, "nor remembers that it refused it")
		})
	}
}

// canceled is a context that has ended.
func canceled(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	return ctx
}

// The removal of an issuer's plugin fences its issuers before it does anything else: a caller that reads its credential again while the
// removal waits, which the removal's own retirement tells it to do, is answered unavailable, and is not given a lease that nobody would have
// revoked before the plugin stops. An issue that was under way is not ended, and is waited for: what it made is revoked like the rest.
func TestAnUninstallFencesTheIssuerSoThatNothingNewIsMadeAndWaitsForTheIssueThatIsUnderWayAndHasItRevoked(t *testing.T) {
	rig := issuingRig(t)
	issue := rig.onIssue
	entered, proceed := make(chan struct{}, 4), make(chan struct{})
	release := sync.OnceFunc(func() { close(proceed) })
	t.Cleanup(release)
	rig.onIssue = func(request credential.IssueRequest) (credential.IssueResult, error) {
		entered <- struct{}{}
		<-proceed
		return issue(request)
	}
	reads := make(chan error, 1)
	go func() {
		lease, err := rig.issued.Cache().Lease(t.Context(), who(issuedConsumer), rig.id)
		if err == nil {
			rig.issued.Cache().Release(lease)
		}
		reads <- err
	}()
	select {
	case <-entered: // The issue is under way, at the issuer.
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, "the issuer was not asked for the lease")
	}

	drained := make(chan struct{})
	go func() {
		rig.issued.drainIssuer(t.Context(), issuerOne)
		close(drained)
	}()
	select {
	case err := <-reads:
		require.ErrorIs(t, err, credentialhost.ErrUnavailable, "the caller that waited for the issue is not given another")
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, "the caller that waited for the issue was not answered")
	}
	waitsInside(t, "(*LeaseCache).AwaitRetired", "select") // The removal waits for the issue that is under way.
	_, err := rig.issued.Cache().Lease(t.Context(), who(issuedConsumer), rig.id)
	require.ErrorIs(t, err, credentialhost.ErrUnavailable, "a caller that reads again while the removal waits is refused")
	require.Empty(t, entered, "and the issuer is not asked for another lease")
	_, _, err = rig.issued.Cache().Subscribe(t.Context(), who(issuedConsumer), rig.id, func(credential.Replacement) {})
	require.ErrorIs(t, err, credentialhost.ErrUnavailable, "nor is an entry made for the recipe, which a subscription would make")
	select {
	case <-drained:
		require.FailNow(t, "the removal went on before the issue under way had landed")
	default:
	}

	release()
	select {
	case <-drained:
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, "the removal did not return")
	}
	require.Len(t, rig.client.asked(), 1, "the issuer was asked for one lease")
	require.Len(t, rig.revokeCalls(), 1, "and to revoke it, before the removal returned, which is before the plugin stops")
	entry, err := rig.issued.journal.read(t.Context(), rig.client.asked()[0].OperationID)
	require.NoError(t, err)
	require.Equal(t, leaseRevoked, entry.state)
	require.Equal(t, credentialhost.CauseDiscarded, entry.cause, "as a lease that landed when nobody wanted it")
}

// pausedIssue is the backend of a cache whose Issue waits, before it asks the issuer, until the test lets it go: an attempt that was started
// and has not reached the issuer.
type pausedIssue struct {
	issuedBackend
	entered chan struct{}
	proceed chan struct{}
	once    sync.Once
}

func (p *pausedIssue) Issue(ctx context.Context, call credentialhost.IssueCall) (credentialhost.Issued, error) {
	p.once.Do(func() { close(p.entered) })
	<-p.proceed
	return p.issuedBackend.Issue(ctx, call)
}

// An issue that was started before the removal fenced the issuer, and that reaches the backend after, is refused there: the issuer is not asked
// for a lease that the removal would have to find, and the removal still waits for the attempt and finds nothing to revoke.
func TestAnIssueThatHasNotReachedTheIssuerWhenItsPluginIsFencedIsNeverMade(t *testing.T) {
	rig := issuingRig(t)
	paused := &pausedIssue{issuedBackend: rig.backend, entered: make(chan struct{}), proceed: make(chan struct{})}
	release := sync.OnceFunc(func() { close(paused.proceed) })
	t.Cleanup(release)
	rig.issued.cache.Close()
	rig.issued.cache = credentialhost.NewLeaseCache(paused, issuedBook{issued: rig.issued})
	reads := make(chan error, 1)
	go func() {
		_, err := rig.issued.Cache().Lease(t.Context(), who(issuedConsumer), rig.id)
		reads <- err
	}()
	select {
	case <-paused.entered: // The attempt is started, and has not asked the issuer.
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, "the attempt did not reach the backend")
	}

	drained := make(chan struct{})
	go func() {
		rig.issued.drainIssuer(t.Context(), issuerOne)
		close(drained)
	}()
	select {
	case err := <-reads:
		require.ErrorIs(t, err, credentialhost.ErrUnavailable)
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, "the caller that waited for the issue was not answered")
	}
	waitsInside(t, "(*LeaseCache).AwaitRetired", "select") // The removal waits for the attempt.

	release()
	select {
	case <-drained:
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, "the removal did not return")
	}
	require.Empty(t, rig.client.asked(), "the issuer was never asked for a lease")
	require.Empty(t, rig.revokeCalls(), "and has nothing to revoke")
}

// The fence of a removal holds the bind that is being removed, and nothing that comes after it: a plugin that is bound again (a reload) and a
// plugin installed under the same ID once the records of the first were erased are not held by it, though the second is no different from the
// first as far as its bind can tell.
func TestTheFenceOfARemovalHoldsTheBindThatIsRemovedAndNotWhatComesAfterIt(t *testing.T) {
	for name, tc := range map[string]struct {
		generation string
		after      func(rig *revokeRig)
	}{
		"the plugin is bound again": {
			generation: "the bind that is removed",
			after: func(rig *revokeRig) {
				process, _ := rig.processOf(issuerOne)
				process.generation = "the bind that follows"
				rig.bindProcess(issuerOne, process)
			},
		},
		"its records are erased and a plugin of the same ID is bound": {
			generation: "",
			after: func(rig *revokeRig) {
				rig.unbind(issuerOne)
				rig.issued.forgetPlugin(issuerOne)
				rig.bindExplicit(issuerOne)
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			rig := issuingRig(t)
			process, _ := rig.processOf(issuerOne)
			process.generation = tc.generation
			rig.bindProcess(issuerOne, process)
			rig.issued.fence(issuerOne)
			_, err := rig.issued.Cache().Lease(t.Context(), who(issuedConsumer), rig.id)
			require.ErrorIs(t, err, credentialhost.ErrUnavailable, "the bind that is removed makes nothing")

			tc.after(rig)

			held, err := rig.issued.Cache().Lease(t.Context(), who(issuedConsumer), rig.id)
			require.NoError(t, err, "and what comes after it is not held")
			rig.issued.Cache().Release(held)
		})
	}
}

// A reload and a disable retire nothing: what is served stays for the plugin that comes back, and what is made while they ask for what is owed
// is served like the rest. They do not fence the issuer.
func TestAReloadAndADisableDoNotFenceTheIssuer(t *testing.T) {
	rig := issuingRig(t)

	rig.issued.settleIssuer(t.Context(), issuerOne)

	held, err := rig.issued.Cache().Lease(t.Context(), who(issuedConsumer), rig.id)
	require.NoError(t, err)
	rig.issued.Cache().Release(held)
}

// An issuer is served by what it declares and by what its bind agreed to: one whose leases end of themselves; one that revokes, when it
// implements the revocation, its bind agreed to name a lease by the revocation handle that the issuer states (which keeps the private state that
// renews a lease out of the journal: an issuer that revokes is served on no other bind) and, where it takes inputs, agreed to be given them
// for it; and none that asks a person, or that also verifies.
func TestAnIssuerIsServedByWhatItDeclaresAndByWhatItsBindAgreedTo(t *testing.T) {
	slot := []credential.Slot{{Name: "session", Accepts: []string{credential.TypeBearer}}}
	handled := credentialProcess{agreed: []protocol.Feature{protocol.FeatureRevocationHandle}}
	agreed := credentialProcess{agreed: []protocol.Feature{protocol.FeatureLeaseInputs, protocol.FeatureRevocationHandle}}
	inputsOnly := credentialProcess{agreed: []protocol.Feature{protocol.FeatureLeaseInputs}}
	var bare credentialProcess
	revokes := credential.IssuerDeclaration{Revocation: credential.Explicit, Revokes: true}
	rows := []struct {
		name     string
		process  credentialProcess
		declared credential.IssuerDeclaration
		want     IssuerReason
	}{
		{"ends of itself", bare, credential.IssuerDeclaration{Revocation: credential.TTLBound}, IssuerReasonNone},
		{"revokes, and the bind agreed to the handle", handled, revokes, IssuerReasonNone},
		{"revokes, and the bind did not agree to the handle", bare, revokes, IssuerReasonRevokes},
		{"revokes, and the bind agreed to the inputs of a revocation and not to the handle", inputsOnly, revokes, IssuerReasonRevokes},
		{"declares that it revokes and does not implement it", handled, credential.IssuerDeclaration{Revocation: credential.Explicit}, IssuerReasonRevokes},
		{"revokes with an input, and the bind agreed", agreed, credential.IssuerDeclaration{Revocation: credential.Explicit, Revokes: true, Requires: slot}, IssuerReasonNone},
		{"revokes with an input, and the bind agreed to the handle and not to the inputs", handled, credential.IssuerDeclaration{Revocation: credential.Explicit, Revokes: true, Requires: slot}, IssuerReasonRevokes},
		{"revokes with an input, and the bind did not agree", bare, credential.IssuerDeclaration{Revocation: credential.Explicit, Revokes: true, Requires: slot}, IssuerReasonRevokes},
		{"also verifies", agreed, credential.IssuerDeclaration{Revocation: credential.Verified, Revokes: true, Observes: true}, IssuerReasonRevokes},
		{"asks a person", agreed, credential.IssuerDeclaration{Revocation: credential.TTLBound, Interaction: []credential.PromptKind{credential.KindDeviceCode}}, IssuerReasonAsksAPerson},
	}
	for _, row := range rows {
		require.Equal(t, row.want, row.process.unservedReason(row.declared), row.name)
	}
}
