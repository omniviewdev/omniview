package plugin

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/credential/protocol"
)

// The engine that revokes. A lease of an issuer that declares explicit revocation lives upstream until the issuer is told to end it, so
// once the host stops using such a lease (the lease cache retires it, and says why) the host owes the issuer a revocation, and keeps
// asking until the issuer says that the lease is ended, says that it cannot end it, or the lease ends of itself. What the host owes is
// written down before the lease is served (credential_lease_journal.go): the engine works from what it is told when a lease is retired,
// and from the journal after a restart, and it settles each entry in the journal with where the revocation came to.
//
// One lease is one item. An item is tried by a goroutine of its own, never two at once, with at most revokePerIssuer for one issuer
// plugin and revokeInFlight in all, so that an issuer that hangs cannot take all of them. An attempt is bounded by revokeAttemptTimeout
// on the engine's clock, and asks the issuer with a fresh operation ID each time (an operation ID is never reused, so that an issuer that
// remembers them cannot mistake one attempt for another). What the issuer answers is classified, never by its text:
//
//	revoked                                              the lease is ended: revoked
//	unknown, unimplemented, not found, no longer explicit the issuer cannot say: unknown, because the issuer cannot
//	active, unavailable, any failure that may end        asked again after a wait that grows (revokeDelay): owed, unreachable
//	a person is needed (the login is rejected)           owed, sign-in; replacing the login wakes it
//	access is to be granted                              owed, access
//	failed precondition, a credential is required        owed, not now
//	invalid argument, data loss                          refused: asked again twice, then failed, because the issuer refused
//
// A revocation is never given up for how long it takes, only for how long the lease can live: the last instant that it can be alive at the
// service, as far as the host knows (notAfter in the journal), ends the attempts, and the entry is failed because the lease ended of itself
// before it could be revoked. What waits for something other than time waits for it: an issuer whose plugin is not running (a bind wakes
// it), a login that was rejected (replacing it wakes it), a store that is locked (read again every revokeStoreRetry).
//
// What a lease is revoked by. The revocation handle that the issuer stated with the lease (credential.revocation-handle.v1), and nothing
// else of what the issuer gave: the private state that renews a lease may hold the credential itself, so the host never writes it down,
// keeps it in the lease cache for the renewal alone, and never gives it to the engine. A lease whose issuer stated it unrevocable, or
// stated nothing to revoke it by, is no duty. An entry of the journal that the bind of the issuer's plugin cannot address now (the plugin
// was replaced by a build that does not agree to the handle, so that only the state could name the lease, which the host never kept) is
// settled as one that the issuer cannot end, and the issuer is not called (ask).
//
// Nothing here is in a log, an error or an event but fixed words and plugin IDs: the handle, the revocation handle and the IDs of the
// logins of a lease are what the issuer gave, and are secret wherever they are.

const (
	// revokeAttemptTimeout is how long one call to an issuer may take, on the engine's clock.
	revokeAttemptTimeout = 30 * time.Second
	// revokePerIssuer is the most revocations under way for one issuer plugin, and revokeInFlight for all of them.
	revokePerIssuer = 2
	revokeInFlight  = 4
	// revokeRefusedTries is how many times an issuer may refuse a revocation as invalid before the host stops asking.
	revokeRefusedTries = 3
	// revokeMargin is how long after the last instant that a lease can live the host goes on trying to revoke it, for a clock that is
	// not the issuer's.
	revokeMargin = 5 * time.Minute
	// revokeStoreRetry is how long the engine waits before it reads a store that it could not read again.
	revokeStoreRetry = time.Minute
	// revokeReplaceGrace is how long a lease that was replaced is left alone, for the connections that still read it to move to the
	// lease that took its place.
	revokeReplaceGrace = 30 * time.Second
	// revokeUnknownEvery is the least time between two records that an issue of a recipe ended in a way that may have made a lease.
	revokeUnknownEvery = 10 * time.Minute
	// revokeRecordTimeout is how long the engine waits for a write of its own to the journal: the record of an issue that may have made a lease,
	// and the verdict of an attempt. A writer that holds the gate of the writes does not hold the issue, or a worker of the engine, for as long
	// as it holds the gate: a record that could not be made is given up, and a verdict is kept and written again.
	revokeRecordTimeout = 5 * time.Second
	// revokeItemCap is how many leases the engine holds before it leaves out one that the journal does not hold: the slack for the leases that
	// could not be written down. A lease that the journal holds is bounded by the journal's own cap (journalLiveCap), and is never left out
	// for want of a place.
	revokeItemCap = 2 * journalLiveCap
	// The waits between two attempts, for the first five, and revokeBackoffLong from then on.
	revokeBackoffOne   = 2 * time.Second
	revokeBackoffTwo   = 10 * time.Second
	revokeBackoffThree = 30 * time.Second
	revokeBackoffFour  = 2 * time.Minute
	revokeBackoffFive  = 5 * time.Minute
	revokeBackoffLong  = 10 * time.Minute
	// revokeJitterCenter and revokeJitterWidth make the factor that a wait is multiplied by: one, a fifth either way.
	revokeJitterCenter = 0.5
	revokeJitterWidth  = 0.4
	// The time that the host gives the revocations that are due before it goes on with what would make them impossible: the shutdown
	// of the host, the stop of the issuer's plugin, the delete of a login that a revocation signs in with, and the reset of the store.
	revokeShutdownBudget  = 3 * time.Second
	revokeUninstallBudget = 10 * time.Second
	revokeDeleteBudget    = 10 * time.Second
	revokeResetBudget     = 15 * time.Second
	// revokeOperationBytes is the size of the random part of the operation ID of an attempt.
	revokeOperationBytes = 16
	// revokeUnitShift and revokeUnitScale make a number in [0, 1) of 53 random bits.
	revokeUnitShift = 11
	revokeUnitScale = 1 << 53
	// revokeUnitBytes is the size of the random word that revokeUnit reads.
	revokeUnitBytes = 8
)

// revokeDelay is how long to wait after the attempts-th attempt that did not end the matter: 2 s, 10 s, 30 s, 2 min, 5 min, then 10 min.
func revokeDelay(attempts int) time.Duration {
	switch {
	case attempts <= 0:
		return 0
	case attempts == 1:
		return revokeBackoffOne
	case attempts == 2: //nolint:mnd // The second attempt.
		return revokeBackoffTwo
	case attempts == 3: //nolint:mnd // The third attempt.
		return revokeBackoffThree
	case attempts == 4: //nolint:mnd // The fourth attempt.
		return revokeBackoffFour
	case attempts == 5: //nolint:mnd // The fifth attempt.
		return revokeBackoffFive
	}
	return revokeBackoffLong
}

// revokeClock is the time of the engine: the wall clock, and in a test a clock that moves when the test says so.
type revokeClock interface {
	Now() time.Time
	AfterFunc(d time.Duration, f func()) revokeTimer
}

// revokeTimer is a call that was put off by a revokeClock.
type revokeTimer interface{ Stop() bool }

// wallRevokeClock is the clock of the host.
type wallRevokeClock struct{}

func (wallRevokeClock) Now() time.Time { return time.Now() }

func (wallRevokeClock) AfterFunc(d time.Duration, f func()) revokeTimer { return time.AfterFunc(d, f) }

// newRevokeOperation is the operation ID of an attempt that no other attempt has had.
func newRevokeOperation() string {
	var raw [revokeOperationBytes]byte
	_, _ = rand.Read(raw[:]) // Read never returns an error and always fills the slice.
	return hex.EncodeToString(raw[:])
}

// revokeUnit is a uniformly random number in [0, 1).
func revokeUnit() float64 {
	var raw [revokeUnitBytes]byte
	_, _ = rand.Read(raw[:]) // Read never returns an error and always fills the slice.
	return float64(binary.BigEndian.Uint64(raw[:])>>revokeUnitShift) / revokeUnitScale
}

// revokeVerdict is where an attempt left a lease: the state that its entry is to be in, and why. A state that is live (owed) says that the
// revocation goes on.
type revokeVerdict struct {
	state  leaseState
	reason leaseReason
	// counted says that the issuer was asked, which the entry counts.
	counted bool
	// park says that the revocation waits for a wake, with no timer: it is owed and nothing that time brings changes it.
	park bool
	// every, when it is not zero, is how long to wait in place of the growing wait.
	every time.Duration
	// refused says that the issuer refused the revocation as invalid, which is held against it revokeRefusedTries times.
	refused bool
	// drop says that there is nothing to record: the entry is gone, or someone else settled it.
	drop bool
}

// ended is a verdict that settles the entry.
func ended(state leaseState, reason leaseReason) revokeVerdict {
	return revokeVerdict{state: state, reason: reason, counted: false, park: false, every: 0, refused: false, drop: false}
}

// retry is a verdict that leaves the revocation owed, for the reason.
func retry(reason leaseReason) revokeVerdict { return ended(leaseOwed, reason) }

// dropped is a verdict that records nothing.
func dropped() revokeVerdict {
	v := ended(leaseOwed, reasonNone)
	v.drop = true
	return v
}

// asked says that the issuer was asked.
func (v revokeVerdict) asked() revokeVerdict {
	v.counted = true
	return v
}

// waiting says that the revocation waits for a wake.
func (v revokeVerdict) waiting() revokeVerdict {
	v.park = true
	return v
}

// after says how long to wait before the next attempt.
func (v revokeVerdict) after(wait time.Duration) revokeVerdict {
	v.every = wait
	return v
}

// refusal says that the issuer refused the revocation as invalid.
func (v revokeVerdict) refusal() revokeVerdict {
	v.refused = true
	return v
}

// revokeItem is one lease that the engine owes a revocation for. The fields that are not guarded by revoker.mu are the goroutine's that
// is trying the item while it flies, and nobody's else; inputs is read by the barriers while the item flies, so the goroutine writes it under
// the lock.
type revokeItem struct {
	// protectedValue makes every rendering of the item a fixed word: it holds what the issuer gave.
	protectedValue
	operation, issuerPlugin, issuer, consumer string
	recipe                                    credentialhost.CredentialID
	// inputs is the logins that the issuer signs in with to revoke, by the name of its input, when they are known: an item that came
	// from the journal's list does not know them until it is read.
	inputs map[string]credentialhost.CredentialID
	cause  credentialhost.RetireCause
	ended  time.Time
	// expiry is when the lease ends of itself, when it is known, and notAfter the last instant that it can be alive.
	expiry, notAfter time.Time
	// secret is what the lease cache retired the lease with, held until the journal has it: the item reads the journal after that.
	secret *journalSecret
	// listed says that the journal's list showed the entry, so that an entry that cannot be read whole is an entry that this host
	// cannot work from.
	listed bool
	// inputsKnown says that inputs is what the lease was made with: an item that came from a retirement knows it (a lease that reads no
	// login has none), and one that came from the journal's list does not until it is read. An item whose logins are not known may read any.
	inputsKnown bool
	// woken says that a wake came while an attempt for the item was under way, which may have found nothing to ask (the issuer's plugin
	// was not bound yet): if the attempt ends by waiting for a wake, it goes again once.
	woken bool
	// replaced says that a login that the item reads was replaced while an attempt for it was under way. The attempt may end by saying that a
	// login needs a person, the one that it read, which is not the login now: the item then goes again at once.
	replaced bool
	// late is the revocation handle that a renewal answered with after the lease was retired, which the next attempt asks with in place of the
	// one that the retirement had, and handleSeq counts such answers: an attempt that began under an earlier count asked with a handle that
	// is not the lease's now, and what the issuer said of it settles nothing.
	late      []byte
	handleSeq uint64
	// journaled says that the journal holds the lease live, which bounds it: the cap of the engine is for the leases that it does not hold.
	journaled bool
	// done is the verdict of an item that needs no call (a lease that ended of itself).
	done *revokeVerdict
	// pending is a verdict that was reached and whose record in the journal is owed.
	pending *revokeVerdict
	// tries counts the attempts that did not end the matter, which the wait grows with, and refused those that the issuer refused.
	tries, refused int
	reason         leaseReason
	nextAt         time.Time
	parked         bool
	flying         bool
	cancel         context.CancelFunc
	// gone says that the item was dropped by forgetIssuer while an attempt for it was under way: the attempt's end drops it and records
	// nothing.
	gone bool
}

// wipe overwrites what the item holds of the issuer's.
func (it *revokeItem) wipe() {
	it.secret.wipe()
	it.secret = nil
	clear(it.late)
	it.late = nil
}

// revokeInfo is what a barrier can ask of a lease that is owed.
type revokeInfo struct {
	operation, issuerPlugin, issuer, consumer string
	recipe                                    credentialhost.CredentialID
	// inputs is the logins of the lease when they are known (inputsKnown), and nil when it reads none or they are not known.
	inputs []credentialhost.CredentialID
	// inputsKnown says that inputs is complete, so that a lease that reads no login is told from one whose logins are not known yet.
	inputsKnown bool
	reason      leaseReason
}

// renewal is what the engine knows of the renewals of one lease that is served. The cache retires the lease with the expiry that it holds and
// with the revocation handle, which are the lease's only when every renewal that was made is one that the cache took.
type renewal struct {
	// protectedValue makes every rendering of it a fixed word: it holds the revocation handle that the issuer gave.
	protectedValue
	// bound is the last instant that the lease can be alive when a renewal was asked and has not answered well: the renewal may have made
	// the lease live longer, and its answer been lost. It is the zero time when no renewal waits for an answer.
	bound time.Time
	// answered is the expiry that the last renewal that answered well gave. The cache holds it once it has taken the answer, and does not
	// when the lease ended while the renewal was under way, or the cache refused the answer. It is the zero time when none answered.
	answered time.Time
	// handle is the revocation handle that came back with that answer, and none when the issuer stated the lease unrevocable in it: the
	// engine's own copy, because a cache that does not take the answer wipes its copy, and the handle that the lease is retired with is
	// then the one that the issuer gave before.
	handle []byte
}

// untaken says whether the last renewal that answered well is one that the cache did not take, by the expiry that it held when it retired the
// lease: it holds the expiry that the answer gave once it has taken it.
func (rn renewal) untaken(held time.Time) bool {
	return !rn.answered.IsZero() && !held.Equal(rn.answered)
}

// mayHaveRun says whether a renewal may have made the lease live past the expiry that the cache held when it retired the lease: one whose
// answer is not known, or one that answered and that the cache did not take.
func (rn renewal) mayHaveRun(held time.Time) bool {
	return !rn.bound.IsZero() || rn.untaken(held)
}

// wipe overwrites the revocation handle that the last renewal came back with.
func (rn renewal) wipe() { clear(rn.handle) }

// revoker is the engine.
type revoker struct {
	journal   *leaseJournal
	processOf func(pluginID string) (credentialProcess, bool)
	source    func() credentialhost.LeaseSource
	logger    logging.Logger
	clock     revokeClock
	// unit is a random number in [0, 1), which a test fixes.
	unit func() float64

	ctx    context.Context //nolint:containedctx // The engine's life: every attempt is made under it, and close ends it.
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu     sync.Mutex
	closed bool
	items  map[string]*revokeItem
	// serving is the operations of the leases that this run wrote down as served, which a load leaves alone.
	serving  map[string]struct{}
	flying   int
	byIssuer map[string]int
	timer    revokeTimer
	armed    time.Time
	// changed is closed, and replaced, whenever an item is added, settled or moved.
	changed chan struct{}
	// started says that start was called, and recovered that the journal was recovered once.
	started, recovered bool
	loadTimer          revokeTimer
	// unknown is when an issue of each recipe was last recorded as one that may have made a lease.
	unknown map[credentialhost.CredentialID]time.Time
	// renewals is what the engine knows of the renewals of the leases that are served, by the operation of the issue that made the lease: the
	// expiry that the cache holds is not the end of a lease whose renewal may have made it live longer.
	renewals map[string]renewal
	// refused is the operations of the retirements that were under way when the records of their issuer's plugin were erased (forgetIssuer):
	// the cache cannot take such a call back, and it is refused when it comes, so that the lease is nobody's to revoke, a plugin that was
	// installed under the same ID since included. An operation is taken out when its call comes.
	refused map[string]struct{}
	// observer is told the operation of a lease whose entry may have changed, with no lock held, once the change is made.
	observer func(operation string)
}

func newRevoker(
	journal *leaseJournal, processOf func(pluginID string) (credentialProcess, bool), source func() credentialhost.LeaseSource,
	logger logging.Logger, clock revokeClock,
) *revoker {
	ctx, cancel := context.WithCancel(context.Background())
	return &revoker{
		journal: journal, processOf: processOf, source: source, logger: logger, clock: clock, unit: revokeUnit, ctx: ctx, cancel: cancel,
		wg: sync.WaitGroup{}, mu: sync.Mutex{}, closed: false, items: make(map[string]*revokeItem), serving: make(map[string]struct{}),
		flying: 0, byIssuer: make(map[string]int), timer: nil, armed: time.Time{}, changed: make(chan struct{}), started: false,
		recovered: false, loadTimer: nil, unknown: make(map[credentialhost.CredentialID]time.Time), renewals: make(map[string]renewal),
		refused: make(map[string]struct{}), observer: nil,
	}
}

// agrees says whether the plugin and the host agreed on the feature when the plugin's bind was made.
func (p credentialProcess) agrees(feature protocol.Feature) bool {
	return slices.Contains(p.agreed, feature)
}

// boundOf is the last instant that a lease can be alive, as far as the host knows: its expiry when that is known, and the longest that
// the host serves a lease for when it is not, and the margin after it.
func boundOf(expiry, from time.Time) time.Time {
	if expiry.IsZero() {
		expiry = from.Add(credentialhost.MaxLeaseTTL)
	}
	return expiry.Add(revokeMargin)
}

// noteServing says that the lease of the operation is about to be written down as served, which a load leaves alone.
func (r *revoker) noteServing(operation string) {
	r.mu.Lock()
	r.serving[operation] = struct{}{}
	r.mu.Unlock()
}

// unnoteServing says that it was not.
func (r *revoker) unnoteServing(operation string) {
	r.mu.Lock()
	delete(r.serving, operation)
	r.mu.Unlock()
}

// isServing says whether the lease of the operation is one that this run serves.
func (r *revoker) isServing(operation string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, serving := r.serving[operation]
	return serving
}

// retired is what the lease cache says when a lease of an issuer that revokes is not used any more. It copies what it needs and
// returns: nothing that the engine does for the lease is waited for. A lease that came with no revocation handle is no duty (it was
// recorded as one that the issuer cannot end when it was issued), unless a renewal that the cache did not take gave it one.
func (r *revoker) retired(call credentialhost.RetireCall) {
	if r.owe(call) {
		r.tell(call.Operation)
	}
}

// owe puts the lease that the cache retired among the leases that are owed a revocation, and says whether it is one. The lease stops being
// served and is owed in one step under the lock, so that a load that runs between the two does not take it for one that a run that ended left,
// which would give it a cause, a revision and a grace that are not its own.
func (r *revoker) owe(call credentialhost.RetireCall) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.clock.Now()
	_, journaled := r.serving[call.Operation]
	delete(r.serving, call.Operation)
	renewals := r.renewals[call.Operation]
	delete(r.renewals, call.Operation)
	defer renewals.wipe()
	if _, refused := r.refused[call.Operation]; refused {
		// The records of the lease's issuer were erased while this retirement was under way: nobody is left to revoke the lease.
		delete(r.refused, call.Operation)
		return false
	}
	// The cache retires a lease with what it holds, which is not what the issuer stated last when a renewal answered and the cache did not
	// take the answer: the revocation handle that the answer came back with is then the one that finds the lease, and none says that the
	// issuer stated the lease unrevocable in it.
	handle := call.RevocationHandle
	if renewals.untaken(call.Expiry) {
		handle = renewals.handle
	}
	if len(handle) == 0 {
		return false
	}
	// A renewal may have made the lease live longer than the expiry that the cache holds: its answer was lost, or the cache did not take it
	// (the lease ended while the renewal was under way, or the answer was refused). That expiry is then not the end of the lease.
	renewalMayHaveRun := renewals.mayHaveRun(call.Expiry)
	it := &revokeItem{
		protectedValue: protectedValue{}, operation: call.Operation, issuerPlugin: call.Recipe.Issuer.Plugin, issuer: call.Recipe.Issuer.Issuer, consumer: call.Consumer,
		recipe: call.Credential, inputs: maps.Clone(call.Recipe.Inputs), inputsKnown: true, woken: false, replaced: false, cause: call.Cause, ended: now.UTC(), expiry: call.Expiry,
		notAfter: later(boundOf(later(call.Expiry, renewals.answered), now), renewals.bound), listed: false, done: nil, pending: nil, tries: 0, refused: 0, reason: reasonNone, nextAt: now,
		parked: false, flying: false, cancel: nil, journaled: journaled, gone: false,
		secret: &journalSecret{
			protectedValue: protectedValue{}, handle: bytes.Clone(call.Handle), revision: max(call.Revision, 1), revocation: bytes.Clone(handle),
			inputs: maps.Clone(call.Recipe.Inputs),
		},
	}
	grace := now.Add(revokeReplaceGrace)
	switch {
	case !renewalMayHaveRun && (call.Cause == credentialhost.CauseExpired || (!call.Expiry.IsZero() && !now.Before(call.Expiry))):
		// The lease ended of itself: there is nothing to revoke. Not where a renewal may have made it live longer than the expiry that the
		// cache holds, which is then not the end of the lease.
		it.done = &revokeVerdict{state: leaseNotNeeded, reason: reasonNone, counted: false, park: false, every: 0, refused: false, drop: false}
	case !renewalMayHaveRun && call.Cause == credentialhost.CauseReplaced && !call.Expiry.IsZero() && !call.Expiry.After(grace):
		// A lease that is replaced is left alone for the grace, and one that ends within it is left to: not one that a renewal may have made
		// live longer, which is left alone for the grace and asked then.
		it.done = &revokeVerdict{state: leaseNotNeeded, reason: reasonNone, counted: false, park: false, every: 0, refused: false, drop: false}
	case call.Cause == credentialhost.CauseReplaced:
		it.nextAt = grace
	}
	r.addLocked(it)
	return true
}

// observe sets the function that is told of each lease whose entry may have changed. It is set before the engine has anything to tell.
func (r *revoker) observe(observer func(operation string)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.observer = observer
}

// tell tells the observer that the entry of the lease may have changed.
func (r *revoker) tell(operation string) {
	r.mu.Lock()
	observer := r.observer
	r.mu.Unlock()
	if observer != nil {
		observer(operation)
	}
}

// addLocked puts the item in the engine, and wakes it. The engine's lock is held. The cap is for the leases that the journal does not hold:
// one that it holds is bounded by the journal's own cap, and is never left out for want of a place.
func (r *revoker) addLocked(it *revokeItem) {
	if r.closed || (len(r.items) >= revokeItemCap && !it.journaled) {
		if !r.closed {
			r.logger.Warnw(r.ctx, "the engine that revokes holds as many leases as it can: one that is not written down is given up", "pluginID", it.issuerPlugin)
		}
		it.wipe()
		return
	}
	if _, held := r.items[it.operation]; held {
		it.wipe()
		return
	}
	r.items[it.operation] = it
	r.changedLocked()
	r.kickLocked()
}

// changedLocked tells whoever waits for a change.
func (r *revoker) changedLocked() {
	close(r.changed)
	r.changed = make(chan struct{})
}

// kick starts the items that are due.
func (r *revoker) kick() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.kickLocked()
}

// kickLocked starts every item that is due and that the caps admit, and arms the timer for the next that is not due yet.
func (r *revoker) kickLocked() {
	if r.closed {
		return
	}
	now := r.clock.Now()
	var next time.Time
	items := slices.Collect(maps.Values(r.items))
	slices.SortFunc(items, func(a, b *revokeItem) int {
		if c := a.nextAt.Compare(b.nextAt); c != 0 {
			return c
		}
		return strings.Compare(a.operation, b.operation)
	})
	for _, it := range items {
		if it.flying {
			continue
		}
		due := it.nextAt
		if it.parked {
			// A lease that waits for a wake is not waited for past the last instant that it can be alive: the attempt that falls there settles
			// it, with no call, and frees its place.
			if it.notAfter.IsZero() {
				continue
			}
			due = it.notAfter
		}
		if due.After(now) {
			if next.IsZero() || due.Before(next) {
				next = due
			}
			continue
		}
		if r.flying >= revokeInFlight || r.byIssuer[it.issuerPlugin] >= revokePerIssuer {
			continue
		}
		r.startLocked(it)
	}
	r.armLocked(next, now)
}

// armLocked has the clock call kick at the instant, when it is not the instant that it is armed for.
func (r *revoker) armLocked(next, now time.Time) {
	if next.IsZero() {
		if r.timer != nil {
			r.timer.Stop()
			r.timer, r.armed = nil, time.Time{}
		}
		return
	}
	if r.timer != nil && r.armed.Equal(next) {
		return
	}
	if r.timer != nil {
		r.timer.Stop()
	}
	r.armed = next
	r.timer = r.clock.AfterFunc(next.Sub(now), r.kick)
}

// startLocked has a goroutine try the item.
func (r *revoker) startLocked(it *revokeItem) {
	ctx, cancel := context.WithCancel(r.ctx)
	it.flying, it.cancel = true, cancel
	r.flying++
	r.byIssuer[it.issuerPlugin]++
	r.wg.Add(1)
	go r.run(ctx, it)
}

// run tries the item once, records where it came to, and says so.
func (r *revoker) run(ctx context.Context, it *revokeItem) {
	defer r.wg.Done()
	defer it.cancel()
	var verdict revokeVerdict
	stale := false
	seq := r.adoptLate(it)
	if it.pending != nil {
		verdict = *it.pending
	} else {
		verdict = r.guarded(ctx, it)
		if verdict.counted && r.lateSeq(it) != seq {
			// A renewal answered after the lease was retired, and its handle came while this attempt was under way: what the issuer said of the
			// handle that the attempt asked with settles nothing now. The item goes round again with the handle that the lease has, and at once:
			// the answer that is dropped was not the issuer's last word on the lease, so that no wait of a failure is owed, and a barrier that
			// waits for the lease (the delete of a login that it signs in with) is not ended by a retry that would meet a login that is gone.
			verdict, stale = retry(reasonNotNow), true
		}
	}
	if verdict.refused {
		it.refused++
		if it.refused >= revokeRefusedTries {
			verdict = ended(leaseFailed, reasonRefused).asked()
		} else {
			verdict = retry(reasonNotNow).asked()
		}
	}
	if ctx.Err() != nil {
		// The engine was closed while the issuer was asked: whatever the issuer answered is not recorded, and the entry stays owed.
		r.finish(it, verdict, time.Time{}, recordedNone, ctx.Err())
		return
	}
	next := r.next(it, verdict)
	if stale {
		next = r.clock.Now()
	}
	recording, stop := r.within(ctx, revokeRecordTimeout)
	outcome, err := r.record(recording, it, verdict, next)
	stop()
	r.finish(it, verdict, next, outcome, err)
	r.tell(it.operation)
}

// guarded is attempt for an attempt that may panic: a defect of the host or of the SDK is not the end of the engine, and leaves the
// lease owed, with a fixed word in the log and nothing of what was raised.
func (r *revoker) guarded(ctx context.Context, it *revokeItem) revokeVerdict {
	verdict := retry(reasonUnreachable).asked() // What is left of an attempt that panicked.
	func() {
		defer func() {
			if recover() != nil {
				r.logger.Warnw(ctx, "the engine that revokes recovered from a panic and will ask again", "pluginID", it.issuerPlugin, "reason", "panic")
			}
		}()
		verdict = r.attempt(ctx, it)
	}()
	return verdict
}

// next is when the item is tried again after the verdict, and the zero time for one that waits for a wake or is settled. A retry never
// comes after the last instant that the lease can be alive: the attempt that falls there settles it.
func (r *revoker) next(it *revokeItem, v revokeVerdict) time.Time {
	if !v.state.live() || v.park {
		return time.Time{}
	}
	now := r.clock.Now()
	wait := v.every
	if wait == 0 {
		wait = time.Duration(float64(revokeDelay(it.tries+1)) * (1 + revokeJitterWidth*(r.unit()-revokeJitterCenter)))
	}
	next := now.Add(wait)
	if next.After(it.notAfter) {
		next = it.notAfter
	}
	if next.Before(now) {
		next = now
	}
	return next
}

// attempt is one try to revoke the lease: what is owed, what the issuer is asked with, the answer and where it leaves the lease.
func (r *revoker) attempt(ctx context.Context, it *revokeItem) revokeVerdict {
	if it.done != nil {
		return *it.done
	}
	if !r.clock.Now().Before(it.notAfter) {
		return ended(leaseFailed, reasonExpiredFirst)
	}
	secret, verdict, proceed := r.secretOf(ctx, it)
	if !proceed {
		return verdict
	}
	if r.heldSecret(it) == nil {
		defer secret.wipe()
	}
	return r.ask(ctx, it, secret)
}

// storeVerdict is the verdict for a store that could not be read or written.
func storeVerdict() revokeVerdict { return retry(reasonStoreLocked).after(revokeStoreRetry) }

// secretOf is what the lease is revoked by: what the cache retired it with, until the journal has that, and the journal's entry after
// it. It answers a verdict, and false, when there is nothing to revoke by.
func (r *revoker) secretOf(ctx context.Context, it *revokeItem) (*journalSecret, revokeVerdict, bool) {
	if held := r.heldSecret(it); held != nil {
		return held, dropped(), true
	}
	entry, err := r.journal.read(ctx, it.operation)
	switch {
	case err == nil:
	case errors.Is(err, errLeaseNotJournaled) && it.listed:
		// The entry is the journal's, and what it holds cannot be read by this host: nothing can be tried, which is said once.
		written, stop := r.within(ctx, revokeRecordTimeout)
		_, aerr := r.abandoned(written, it)
		stop()
		if aerr == nil {
			return nil, dropped(), false
		}
		return nil, storeVerdict(), false
	case errors.Is(err, errLeaseNotJournaled):
		return nil, dropped(), false
	default:
		return nil, storeVerdict(), false
	}
	if !entry.state.live() {
		return nil, dropped(), false
	}
	// The barriers and the replacement of a login read the logins from the item as they go through the engine's items, which they do with
	// the engine's lock held: the attempt that learns them writes them under it.
	r.mu.Lock()
	it.notAfter = entry.notAfter
	it.inputs, it.inputsKnown = maps.Clone(entry.secret.inputs), true
	r.mu.Unlock()
	return entry.secret, dropped(), true
}

// within is a context that ends when the parent does, and when the engine's clock says that d has passed.
func (r *revoker) within(parent context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	timer := r.clock.AfterFunc(d, cancel)
	return ctx, func() {
		timer.Stop()
		cancel()
	}
}

// ask is the call to the issuer, with the checks that come before it.
func (r *revoker) ask(ctx context.Context, it *revokeItem, secret *journalSecret) revokeVerdict {
	process, bound := r.processOf(it.issuerPlugin)
	if !bound || process.issuer == nil || (len(secret.inputs) != 0 && process.credentials == nil) {
		if it.cause == credentialhost.CauseIssuerRemoved {
			// The plugin was removed and its process is gone: nobody is left to ask, and the lease is given up, so that what the issuer
			// gave is not kept for a plugin installed under its ID later.
			return ended(leaseFailed, reasonIssuerRemoved)
		}
		return retry(reasonPluginNotRunning).waiting()
	}
	declared, ok := issuerDeclared(process.declarations, it.issuer)
	if !ok || declared.Revocation != credential.Explicit || !declared.Revokes || !process.agrees(protocol.FeatureRevocationHandle) ||
		(len(secret.inputs) != 0 && !process.agrees(protocol.FeatureLeaseInputs)) {
		// The issuer does not revoke now, or the bind cannot name the lease: the plugin was replaced by a build that does not agree to the
		// revocation handle, which is all that the host kept of the lease (a bind that agreed refuses a call that names it by its state).
		return ended(leaseUnknown, reasonIssuerCannot)
	}
	operation, verdict, proceed := r.begin(ctx, it, process, secret.inputs)
	if !proceed {
		return verdict
	}
	var sources []credential.SourceRef
	if operation != nil {
		defer operation.End()
		sources = operation.Sources()
	}
	if !r.clock.Now().Before(it.notAfter) {
		// Reading the login took until the lease could no longer be alive: the issuer is not asked for what it may have ended itself.
		return ended(leaseFailed, reasonExpiredFirst)
	}
	callCtx, cancel := r.within(ctx, revokeAttemptTimeout)
	defer cancel()
	observed, err := process.issuer.Revoke(callCtx, credential.LeaseOperation{
		IssuerID: declared.ID, OperationID: newRevokeOperation(), LeaseHandle: secret.handle, IssuerPrivateState: nil,
		RevocationHandle: secret.revocation, PendingHandle: nil, Revision: secret.revision, Silent: true, MaxTTL: 0, Inputs: sources,
		ProtectedPromptAnswer: nil,
	})
	return r.classify(callCtx, operation, observed, err)
}

// begin reads the logins that the issuer signs in with, as the issuer is served them, with no cap on how long they have to live: a login
// that is about to end is as good as any for a revocation that takes a moment. It answers the operation that holds the references, and a
// verdict and false for a login that cannot be had.
func (r *revoker) begin(
	ctx context.Context, it *revokeItem, process credentialProcess, inputs map[string]credentialhost.CredentialID,
) (*credentialhost.Operation, revokeVerdict, bool) {
	if len(inputs) == 0 {
		return nil, dropped(), true
	}
	source := r.source()
	if source == nil {
		return nil, retry(reasonUnreachable), false
	}
	for _, name := range slices.Sorted(maps.Keys(inputs)) {
		who := credentialhost.Requester{
			Plugin: it.issuerPlugin, Connection: "", Slot: name, Revision: 0, Bind: process.credentials.ID(), Target: nil, Input: true,
		}
		lease, err := source.Lease(ctx, who, inputs[name])
		if err != nil {
			var failure *credentialhost.InputError
			if errors.As(inputFailure(name, err), &failure) && failure.Failure == credentialhost.InputGone {
				return nil, ended(leaseFailed, reasonLoginDeleted), false
			}
			if errors.As(inputFailure(name, err), &failure) && failure.Failure == credentialhost.InputSignIn {
				return nil, retry(reasonSignIn), false
			}
			return nil, retry(reasonUnreachable), false
		}
		source.Release(lease)
	}
	operation, err := process.credentials.BeginOperation(inputs)
	if err != nil {
		// The bind of the issuer ended meanwhile: the next bind wakes the lease.
		return nil, retry(reasonPluginNotRunning).waiting(), false
	}
	return operation, dropped(), true
}

// classify is where the issuer's answer leaves the lease, by the class of the answer and never by its text.
func (r *revoker) classify(ctx context.Context, operation *credentialhost.Operation, observed credential.Observation, err error) revokeVerdict {
	if err == nil {
		switch observed.Outcome {
		case credential.ObservationRevoked:
			return ended(leaseRevoked, reasonNone).asked()
		case credential.ObservationUnknown:
			return ended(leaseUnknown, reasonIssuerCannot).asked()
		case credential.ObservationActive, credential.ObservationUnavailable:
			// The lease is not known to be ended.
		}
		return retry(reasonUnreachable).asked()
	}
	switch {
	case errors.Is(err, credential.ErrInteractionRequired):
		var failure *credential.FailureError
		if operation != nil && errors.As(err, &failure) && failure.Slot != "" {
			_ = operation.Reject(ctx, failure.Slot) // Whether the source acts on it is the source's: the lease is owed either way.
		}
		return retry(reasonSignIn).asked()
	case errors.Is(err, credential.ErrAccessRequired):
		return retry(reasonAccess).asked()
	case errors.Is(err, credential.ErrCredentialRequired):
		return retry(reasonNotNow).asked()
	}
	code := status.Code(err)
	if code == codes.InvalidArgument || code == codes.DataLoss {
		return retry(reasonNotNow).asked().refusal()
	}
	if code == codes.FailedPrecondition {
		return retry(reasonNotNow).asked()
	}
	if code == codes.Unimplemented || code == codes.NotFound {
		return ended(leaseUnknown, reasonIssuerCannot).asked()
	}
	// Unavailable, a deadline, an internal error, an aborted call, an unknown one: the issuer may be asked again.
	return retry(reasonUnreachable).asked()
}

// recordOutcome says what became of the write of a verdict.
type recordOutcome int

const (
	// recordedNone: nothing was written, and nothing was to be.
	recordedNone recordOutcome = iota
	// recordedEntry: the entry has the verdict.
	recordedEntry
	// recordedLoose: the lease has no entry (it could not be written down), so the verdict is held in memory only.
	recordedLoose
	// recordedGone: the entry is gone or settled by someone else, so that the item is no longer owed.
	recordedGone
)

// record writes the verdict in the entry of the lease.
func (r *revoker) record(ctx context.Context, it *revokeItem, v revokeVerdict, next time.Time) (recordOutcome, error) {
	// A handle that a late renewal answer gave while the attempt was under way goes into the journal's entry with the verdict, in place of the one
	// that the attempt asked with: the item's secret is what the entry is given.
	r.adoptLate(it)
	if v.drop {
		return recordedGone, nil
	}
	now := r.clock.Now().UTC()
	err := r.journal.update(ctx, it.operation, func(e *journalEntry) error {
		if it.secret != nil && e.secret != nil {
			e.secret.wipe()
			e.secret.handle, e.secret.revision, e.secret.revocation = bytes.Clone(it.secret.handle), it.secret.revision, bytes.Clone(it.secret.revocation)
		}
		if e.cause == "" {
			e.cause, e.ended = it.cause, it.ended
		}
		if v.counted {
			e.attempts = min(e.attempts+1, maxJournalAttempts)
			e.last = now
		}
		if !v.state.live() {
			e.settle(v.state, v.reason, now)
			return nil
		}
		e.state, e.reason, e.next = leaseOwed, v.reason, next.UTC()
		if next.IsZero() {
			e.next = time.Time{}
		}
		return nil
	})
	switch {
	case err == nil:
		return recordedEntry, nil
	case errors.Is(err, errLeaseSettled) && it.secret != nil && v.state.live():
		// The entry was settled when the lease was issued with nothing to revoke it by (the issuer could not end it), and the lease has a
		// revocation handle now: a renewal stated one, and the journal could not take the entry back then (renewed: it was full, or the
		// store could not be written). The lease is still owed, from what the cache retired it with.
		return recordedLoose, nil
	case errors.Is(err, errLeaseSettled):
		return recordedGone, nil
	case errors.Is(err, errLeaseNotJournaled) && it.secret != nil:
		return recordedLoose, nil
	case errors.Is(err, errLeaseNotJournaled) && it.listed:
		// The entry is the journal's and holds what this host cannot read (a layout that it does not read, or damage), so the verdict
		// cannot be written in it: it is settled as one that nothing can be tried for, which erases what it holds, whatever the attempt
		// came to.
		return r.abandoned(ctx, it)
	case errors.Is(err, errLeaseNotJournaled):
		return recordedGone, nil
	}
	return recordedNone, err
}

// abandoned settles the entry of a listed lease whose secret this host cannot read as one that nothing can be tried for (abandon), which
// erases the secret, and says where that leaves the item: gone from the engine, or tried again when the store cannot be written.
func (r *revoker) abandoned(ctx context.Context, it *revokeItem) (recordOutcome, error) {
	err := r.journal.abandon(ctx, it.operation)
	if err == nil || errors.Is(err, errLeaseSettled) || errors.Is(err, errLeaseNotJournaled) {
		return recordedGone, nil
	}
	return recordedNone, err
}

// finish says where an attempt left the item: a lease that is settled leaves the engine, one that is owed is put off or parked, and one
// whose verdict could not be written is kept with the verdict until it can.
func (r *revoker) finish(it *revokeItem, v revokeVerdict, next time.Time, outcome recordOutcome, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	it.flying, it.cancel = false, nil
	woken, replaced := it.woken, it.replaced
	it.woken, it.replaced = false, false
	r.flying--
	if r.byIssuer[it.issuerPlugin]--; r.byIssuer[it.issuerPlugin] <= 0 {
		delete(r.byIssuer, it.issuerPlugin)
	}
	now := r.clock.Now()
	switch {
	case r.closed:
		// Closed: what is held is dropped with the engine, and the journal still holds the lease.
	case it.gone:
		// The issuer was removed while the attempt was under way: nothing of it is recorded or kept.
		delete(r.items, it.operation)
		it.wipe()
	case err != nil:
		if v.counted || !v.state.live() {
			// The attempt came to something that the journal is to have: it is kept, and the issuer is not asked again for it.
			kept := v
			it.pending = &kept
		}
		it.reason, it.nextAt, it.parked = reasonStoreLocked, now.Add(revokeStoreRetry), false
		r.logger.Warnw(r.ctx, "a revocation could not be written down and will be again", "pluginID", it.issuerPlugin, "reason", string(reasonStoreLocked))
	case outcome == recordedGone || !v.state.live():
		delete(r.items, it.operation)
		it.wipe()
	default:
		it.pending = nil
		it.tries++
		it.reason, it.nextAt, it.parked = v.reason, next, v.park
		if woken && it.parked {
			// A wake came while the attempt was under way and it found nothing to ask: what it waited for may have come, so it goes again.
			it.parked, it.nextAt = false, now
		}
		if replaced && v.reason == reasonSignIn {
			// A login that the item reads was replaced while the attempt was under way, and the attempt ends by saying that a login needs a
			// person: the one that it read, which is not the login now. The item goes again at once, and not after the wait of a refusal.
			it.parked, it.nextAt = false, now
		}
		if it.nextAt.IsZero() && !it.parked {
			it.nextAt = now
		}
		if outcome == recordedEntry && it.secret != nil {
			// The journal has the latest of what the issuer gave: the item reads it from there from now on.
			it.wipe()
		}
	}
	r.changedLocked()
	r.kickLocked()
}

// wake makes the items that match due at once. An item that is under way is left to finish.
func (r *revoker) wake(match func(*revokeItem) bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.clock.Now()
	for _, it := range r.items {
		switch {
		case !match(it):
		case it.flying:
			// An attempt that is under way is left to finish, and goes again if it ends by waiting for what the wake is about.
			it.woken = true
		default:
			it.nextAt, it.parked = now, false
		}
	}
	r.kickLocked()
}

// wakeIssuer is a bind of the plugin: what waited for its issuer can be asked now. A lease that is left alone for the replacement grace is
// not: the grace is the lease's own wait, and a bind does not end it.
func (r *revoker) wakeIssuer(pluginID string) {
	r.wake(func(it *revokeItem) bool {
		return it.issuerPlugin == pluginID && (it.flying || it.parked || it.reason != reasonNone)
	})
}

// wakeLogin is the replacement of a login: what waited for a person to sign in can be asked now. A lease whose logins are not known is woken
// as well, which costs it one attempt. An attempt that is under way may be ending by saying that a login needs a person, which is the login
// that was replaced if it read it: that is remembered (replaced), and the lease goes again at once when the attempt says so.
func (r *revoker) wakeLogin(id credentialhost.CredentialID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.clock.Now()
	for _, it := range r.items {
		if it.inputsKnown && !slices.Contains(slices.Collect(maps.Values(it.inputs)), id) {
			continue
		}
		switch {
		case it.flying:
			it.replaced = true
		case it.reason == reasonSignIn:
			it.nextAt, it.parked = now, false
		}
	}
	r.kickLocked()
}

// start recovers the journal and loads what it owes, and tries again every revokeStoreRetry while the store cannot be read. It returns
// at once.
func (r *revoker) start() {
	r.mu.Lock()
	if r.started || r.closed {
		r.mu.Unlock()
		return
	}
	r.started = true
	r.wg.Add(1)
	r.mu.Unlock()
	go func() {
		defer r.wg.Done()
		r.loadOnce()
	}()
}

// loadOnce loads the journal, and puts off another try when the store cannot be read.
func (r *revoker) loadOnce() {
	if err := r.load(r.ctx); err != nil && r.ctx.Err() == nil {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.closed {
			return
		}
		r.loadTimer = r.clock.AfterFunc(revokeStoreRetry, func() {
			r.mu.Lock()
			if r.closed {
				r.mu.Unlock()
				return
			}
			r.wg.Add(1)
			r.mu.Unlock()
			defer r.wg.Done()
			r.loadOnce()
		})
	}
}

// load makes owed what the journal holds as served by a run that ended, and takes every live entry that the engine does not hold yet.
func (r *revoker) load(ctx context.Context) error {
	r.mu.Lock()
	recovered := r.recovered
	r.mu.Unlock()
	if !recovered {
		if _, err := r.journal.recover(ctx, r.isServing); err != nil {
			return err
		}
		r.mu.Lock()
		r.recovered = true
		r.mu.Unlock()
	}
	entries, err := r.journal.list(ctx)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.clock.Now()
	for _, entry := range entries {
		if !entry.state.live() {
			continue
		}
		if _, serving := r.serving[entry.operation]; serving && entry.state == leaseServing {
			continue
		}
		if _, held := r.items[entry.operation]; held {
			continue
		}
		r.items[entry.operation] = &revokeItem{
			protectedValue: protectedValue{}, operation: entry.operation, issuerPlugin: entry.issuerPlugin, issuer: entry.issuer, consumer: entry.consumer, recipe: entry.recipe,
			inputs: nil, inputsKnown: false, woken: false, replaced: false, cause: entry.cause, ended: entry.ended, expiry: time.Time{}, notAfter: entry.notAfter, secret: nil, listed: true,
			done: nil, pending: nil, tries: 0, refused: 0, reason: entry.reason, nextAt: later(now, entry.next), parked: false, flying: false,
			cancel: nil, journaled: true, gone: false,
		}
	}
	r.changedLocked()
	r.kickLocked()
	return nil
}

// later is the later of the two instants.
func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// owedAt says whether a barrier, or the drain of the host, waits for the item at the instant: it is under way, or it is due and waits for
// nothing but a place among the attempts that are made. A lease that waits for something that time does not bring (its issuer does not
// run, a person is to sign in) is not owed, and neither is one that was put off to a later time (the wait that an answer of the issuer
// planned, the retry of a verdict that could not be written, the grace of a replacement): it is left to the engine and the journal. The
// engine's lock is held.
func (it *revokeItem) owedAt(now time.Time) bool {
	return it.flying || (!it.parked && !it.nextAt.After(now))
}

// settle waits until no lease that matches is owed (owedAt), or the context ends. What a barrier asks first makes the leases that it asks for
// due (wake), so that each is tried once now, and what is put off after that is not waited for: the caller gives the wait the end that it
// can bear.
func (r *revoker) settle(ctx context.Context, match func(revokeInfo) bool) {
	for {
		r.mu.Lock()
		now := r.clock.Now()
		owed := false
		for _, it := range r.items {
			if it.owedAt(now) && match(it.info()) {
				owed = true
				break
			}
		}
		changed := r.changed
		r.mu.Unlock()
		if !owed {
			return
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return
		}
	}
}

// info is what a barrier is told of the item.
func (it *revokeItem) info() revokeInfo {
	var inputs []credentialhost.CredentialID
	if it.inputs != nil {
		inputs = slices.Sorted(maps.Values(it.inputs))
	}
	return revokeInfo{
		operation: it.operation, issuerPlugin: it.issuerPlugin, issuer: it.issuer, consumer: it.consumer, recipe: it.recipe, inputs: inputs,
		inputsKnown: it.inputsKnown, reason: it.reason,
	}
}

// mayRecordUnknown says whether an issue of the recipe that ended in a way that may have made a lease is to be recorded: one for each
// recipe in revokeUnknownEvery, so that an issuer that fails over and over does not fill the history.
func (r *revoker) mayRecordUnknown(recipe credentialhost.CredentialID) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.clock.Now()
	if last, recorded := r.unknown[recipe]; recorded && now.Sub(last) < revokeUnknownEvery {
		return false
	}
	for id, at := range r.unknown {
		if now.Sub(at) >= revokeUnknownEvery {
			delete(r.unknown, id)
		}
	}
	r.unknown[recipe] = now
	return true
}

// releaseUnknown gives back the place that mayRecordUnknown took for the recipe, when the record could not be written: the next issue that
// ends the same way is recorded when the store can be.
func (r *revoker) releaseUnknown(recipe credentialhost.CredentialID) {
	r.mu.Lock()
	delete(r.unknown, recipe)
	r.mu.Unlock()
}

// noteRaised says that a renewal of the lease was asked, which may make it live until the instant: until the renewal answers well
// (noteRenewed), the expiry that the cache holds is not the end of the lease.
func (r *revoker) noteRaised(operation string, bound time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	noted := r.renewals[operation]
	noted.bound = later(noted.bound, bound)
	r.renewals[operation] = noted
}

// noteRenewed says that the renewal answered well, with the expiry and the revocation handle that the issuer gave (none when it stated the
// lease unrevocable): what it made of the lease is known, and it is for the cache to take. The cache holds that expiry once it has taken the
// answer, and a lease that it retires with another is one whose renewal it did not take (retired). A lease that was retired meanwhile is not
// noted again, which is what false says: the answer is then late (lateHandle).
func (r *revoker) noteRenewed(operation string, answered time.Time, handle []byte) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	noted, held := r.renewals[operation]
	if !held {
		return false
	}
	noted.wipe()
	r.renewals[operation] = renewal{protectedValue: protectedValue{}, bound: time.Time{}, answered: answered, handle: bytes.Clone(handle)}
	return true
}

// lateHandle gives the item that owes the lease the revocation handle that a renewal answered with after the lease was retired, for the next
// attempt, and says whether such an item took it: an item that ended (the lease was revoked by the handle that the retirement had, and the
// answer came after) does not.
func (r *revoker) lateHandle(operation string, handle []byte) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	it, held := r.items[operation]
	if !held || it.gone || it.done != nil {
		return false
	}
	clear(it.late)
	it.late = bytes.Clone(handle)
	it.handleSeq++
	return true
}

// adoptLate makes the handle that a late answer gave the one that the attempt that begins asks with, and returns the count of late answers
// that the attempt is under. The journal's own entry, which an attempt reads when the item holds no secret, has the handle already.
func (r *revoker) adoptLate(it *revokeItem) uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if it.late != nil {
		if held := it.secret; held != nil {
			it.secret = &journalSecret{protectedValue: protectedValue{}, handle: held.handle, revision: held.revision, revocation: it.late, inputs: held.inputs}
		} else {
			clear(it.late)
		}
		it.late = nil
	}
	return it.handleSeq
}

// lateSeq is the count of the late answers that the item has had.
func (r *revoker) lateSeq(it *revokeItem) uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return it.handleSeq
}

// heldSecret is what the item holds of the lease's secret: what the cache retired it with, or the handle that a late answer gave.
func (r *revoker) heldSecret(it *revokeItem) *journalSecret {
	r.mu.Lock()
	defer r.mu.Unlock()
	return it.secret
}

// hasRoom says whether the engine can hold one more lease. A lease that an issuer makes when it cannot is one that nothing could revoke if it
// could not be written down.
func (r *revoker) hasRoom() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.items) < revokeItemCap
}

// close ends the engine: the attempts that are under way are ended, and what is held is dropped, which the journal still holds.
func (r *revoker) close() {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	if r.timer != nil {
		r.timer.Stop()
	}
	if r.loadTimer != nil {
		r.loadTimer.Stop()
	}
	r.cancel()
	r.mu.Unlock()
	r.wg.Wait()
	r.mu.Lock()
	for _, it := range r.items {
		it.wipe()
	}
	clear(r.items)
	for _, rn := range r.renewals {
		rn.wipe()
	}
	clear(r.renewals)
	clear(r.refused)
	r.changedLocked()
	r.mu.Unlock()
}

// wipeIssued overwrites what an issue that is not served holds of the issuer's.
func wipeIssued(issued credentialhost.Issued) {
	for _, value := range issued.Material {
		clear(value)
	}
	clear(issued.State)
	clear(issued.RevocationHandle)
}

// leaseEntry is the entry of a lease that an issue of the call made, written down as served, or as one that the issuer cannot end.
func (b issuedBackend) leaseEntry(call credentialhost.IssueCall, issued credentialhost.Issued, now time.Time) *journalEntry {
	expiry, finite := issued.Expiry.ExpiresAt()
	if !finite {
		expiry = time.Time{}
	}
	return &journalEntry{
		protectedValue: protectedValue{}, operation: call.Operation, state: leaseServing, cause: "", reason: reasonNone,
		issuerPlugin: call.Recipe.Issuer.Plugin, issuer: call.Recipe.Issuer.Issuer, consumer: call.Consumer, recipe: call.Credential,
		typeID: call.Recipe.Type, label: call.Recipe.Label, created: now.UTC(), ended: time.Time{},
		notAfter: boundOf(later(expiry, now.Add(call.MaxTTL)), now).UTC(), last: time.Time{}, next: time.Time{}, settled: time.Time{}, attempts: 0,
		secret: &journalSecret{
			protectedValue: protectedValue{}, handle: bytes.Clone(call.Handle), revision: 1, revocation: bytes.Clone(issued.RevocationHandle),
			inputs: maps.Clone(call.Recipe.Inputs),
		},
	}
}

// noted writes the lease that an issuer made down before the cache serves it. A lease that came with no revocation handle is not a duty:
// it is recorded as one that the issuer cannot end (the issuer stated it unrevocable, or stated nothing to revoke it by), and served. A
// lease that cannot be written down is not served: it is revoked at once from what the host holds, and the issue is answered as a failure
// that may end. The private state that came with the lease is not written, and not given to the engine: the cache keeps it for the renewal.
func (b issuedBackend) noted(ctx context.Context, call credentialhost.IssueCall, issued credentialhost.Issued) (credentialhost.Issued, error) {
	now := b.revoker.clock.Now()
	entry := b.leaseEntry(call, issued, now)
	defer entry.wipe()
	if len(issued.RevocationHandle) == 0 {
		entry.secret.wipe()
		entry.secret = nil
		entry.settle(leaseUnknown, withoutHandle(issued), now)
		_ = b.journal.create(ctx, entry) // A history that cannot be written is no reason to refuse a lease that is made.
		b.revoker.tell(call.Operation)
		return issued, nil
	}
	b.revoker.noteServing(call.Operation)
	if err := b.journal.create(ctx, entry); err != nil {
		b.revoker.unnoteServing(call.Operation)
		expiry, finite := issued.Expiry.ExpiresAt()
		if !finite {
			expiry = time.Time{}
		}
		b.logger.Warnw(ctx, "a lease could not be written down and is revoked at once", "pluginID", call.Recipe.Issuer.Plugin, "reason", "journal")
		b.revoker.retired(credentialhost.RetireCall{
			Recipe: call.Recipe, Consumer: call.Consumer, Credential: call.Credential, Operation: call.Operation,
			Cause: credentialhost.CauseDiscarded, Handle: call.Handle, Revision: 0, Expiry: expiry, RevocationHandle: issued.RevocationHandle,
			Unrevocable: false,
		})
		wipeIssued(issued)
		return credentialhost.Issued{}, credentialhost.ErrUnavailable
	}
	b.revoker.tell(call.Operation)
	return issued, nil
}

// mayHaveMade records an issue that the issuer was asked and that ended in a way that may have made a lease that the host never learned
// of (a deadline, a lost connection, an answer that the SDK refused), as one that it cannot revoke: there is no revocation handle to
// revoke it by, and the history says that there may be a lease. It is recorded once for each recipe in revokeUnknownEvery.
func (b issuedBackend) mayHaveMade(call credentialhost.IssueCall, err error) {
	if !errors.Is(err, credentialhost.ErrUnavailable) && !errors.Is(err, credentialhost.ErrPermanent) {
		return
	}
	if !b.revoker.mayRecordUnknown(call.Credential) {
		return
	}
	now := b.revoker.clock.Now()
	var none credentialhost.Issued
	entry := b.leaseEntry(call, none, now)
	entry.secret.wipe()
	entry.secret = nil
	entry.settle(leaseUnknown, reasonAttemptUnknown, now)
	// The attempt's context has ended, and the record is made under one of its own: it ends after revokeRecordTimeout, and when the engine
	// does. A writer that holds the gate of the writes does not hold the issue, or the end of the cache that waits for it, for longer. A
	// record that could not be made does not hold the next one back.
	ctx, cancel := b.revoker.within(b.revoker.ctx, revokeRecordTimeout)
	defer cancel()
	if written := b.journal.create(ctx, entry); written != nil {
		b.revoker.releaseUnknown(call.Credential)
	}
	b.revoker.tell(call.Operation)
}

// raise lets the journal's last instant for the lease grow before a renewal asks the issuer for a longer life, so that no attempt to
// revoke gives up on a lease that the renewal made live longer. A lease that is not written down is left as it is; one that cannot be
// reached refuses the renewal.
func (b issuedBackend) raise(ctx context.Context, call credentialhost.RenewCall) error {
	bound := b.revoker.clock.Now().Add(call.MaxTTL + revokeMargin).UTC()
	err := b.journal.update(ctx, call.IssueOperation, func(e *journalEntry) error {
		if !bound.After(e.notAfter) {
			return errLeaseUnchanged
		}
		e.notAfter = bound
		return nil
	})
	if errors.Is(err, errLeaseNotJournaled) || errors.Is(err, errLeaseSettled) {
		err = nil
	}
	if err == nil {
		// The renewal is about to be asked: until it answers well, the cache's expiry is not the end of the lease.
		b.revoker.noteRaised(call.IssueOperation, bound)
	}
	return err
}

// withoutHandle is why a lease that has no revocation handle has nothing to revoke it by: the issuer stated it unrevocable, which it says
// of a lease that nothing ends before it expires, or it stated nothing, which the SDK refuses of an issuer that revokes and a test may not.
func withoutHandle(issued credentialhost.Issued) leaseReason {
	if issued.Unrevocable {
		return reasonIssuerCannot
	}
	return reasonNoState
}

// renewed keeps the revocation handle that a renewal came back with, which is what the issuer needs to find the lease now (the statement of
// a renewal replaces the earlier one), and says what the renewal gave (noteRenewed). It is best effort: the lease cache retires the lease
// with the latest handle, which is what the engine revokes by first, and the engine revokes by its own copy of it when the cache did not
// take the answer. A renewal that states the lease unrevocable ends the duty to revoke it: its entry is settled, with no handle. A lease
// that has no live entry, and that the renewal gave a handle, is written down as one that can be revoked (takeBack). The private state that
// came back is the cache's, for the next renewal, and is written nowhere.
func (b issuedBackend) renewed(ctx context.Context, call credentialhost.RenewCall, issued credentialhost.Issued) {
	retiredMeanwhile := false
	if answered, finite := issued.Expiry.ExpiresAt(); finite {
		retiredMeanwhile = !b.revoker.noteRenewed(call.IssueOperation, answered, issued.RevocationHandle)
	}
	err := b.journal.update(ctx, call.IssueOperation, func(e *journalEntry) error {
		if len(issued.RevocationHandle) == 0 {
			e.settle(leaseUnknown, withoutHandle(issued), b.revoker.clock.Now())
			return nil
		}
		if bytes.Equal(e.secret.revocation, issued.RevocationHandle) {
			return errLeaseUnchanged
		}
		clear(e.secret.revocation)
		e.secret.revocation = bytes.Clone(issued.RevocationHandle)
		return nil
	})
	switch {
	case err == nil && len(issued.RevocationHandle) == 0:
		b.revoker.tell(call.IssueOperation) // The lease is no duty now.
	case len(issued.RevocationHandle) != 0 && (errors.Is(err, errLeaseSettled) || errors.Is(err, errLeaseNotJournaled)):
		if err = b.takeBack(ctx, call, issued); err == nil {
			b.revoker.tell(call.IssueOperation) // The entry was history, or there was none, and the lease is served now.
		}
	}
	if retiredMeanwhile && len(issued.RevocationHandle) != 0 {
		b.lateAnswer(call, issued)
	}
	if err != nil && !errors.Is(err, errLeaseNotJournaled) && !errors.Is(err, errLeaseSettled) {
		b.logger.Warnw(ctx, "the revocation handle of a renewed lease could not be written down", "pluginID", call.Recipe.Issuer.Plugin, "reason", "journal")
	}
}

// lateAnswer is what a renewal that answered after the lease was retired comes to: the handle that it gave is the one that finds the lease now,
// and the lease that it made may live on. The item that owes the lease asks with it from its next attempt on (and an attempt that is under way
// settles nothing), and a lease that no item owes any more, since it was revoked by the handle that the retirement had, is owed again from
// memory: the journal settled it.
func (b issuedBackend) lateAnswer(call credentialhost.RenewCall, issued credentialhost.Issued) {
	if b.revoker.lateHandle(call.IssueOperation, issued.RevocationHandle) {
		return
	}
	expiry, finite := issued.Expiry.ExpiresAt()
	if !finite {
		expiry = time.Time{}
	}
	b.revoker.retired(credentialhost.RetireCall{
		Recipe: call.Recipe, Consumer: call.Consumer, Credential: call.Credential, Operation: call.IssueOperation, Cause: credentialhost.CauseDiscarded,
		Handle: call.Handle, Revision: call.Revision, Expiry: expiry, RevocationHandle: issued.RevocationHandle, Unrevocable: false,
	})
}

// takeBack writes a lease down as one that is served, when the journal holds no live entry for it and a renewal gave it a revocation handle:
// its entry was settled because the issuer gave nothing to revoke it by, or there is none (the history of such a lease could not be written
// when it was made, or was pruned since). The lease can be revoked now, and a host that is restarted before the cache retires it revokes it
// from the journal. It is the engine's as any lease that was written down as served is. An entry that is settled for another reason stays
// as it is.
func (b issuedBackend) takeBack(ctx context.Context, call credentialhost.RenewCall, issued credentialhost.Issued) error {
	issue := credentialhost.IssueCall{
		Recipe: call.Recipe, Consumer: call.Consumer, Credential: call.Credential, Operation: call.IssueOperation, MaxTTL: call.MaxTTL, Handle: call.Handle,
	}
	entry := b.leaseEntry(issue, issued, b.revoker.clock.Now())
	defer entry.wipe()
	b.revoker.noteServing(call.IssueOperation)
	err := b.journal.takeBack(ctx, call.IssueOperation, entry.secret, entry.notAfter)
	if errors.Is(err, errLeaseNotJournaled) {
		err = b.journal.create(ctx, entry)
	}
	if err != nil {
		b.revoker.unnoteServing(call.IssueOperation)
	}
	return err
}

// agreesLeaseInputs says whether the plugin and the host agreed that a revocation is given the logins that the issuer signs in with.
func (p credentialProcess) agreesLeaseInputs() bool { return p.agrees(protocol.FeatureLeaseInputs) }

// Close ends the lease cache of the recipes and then the engine that revokes: the leases that the cache retires as it closes are
// handed to the engine, which is closed with what it holds still in the journal.
func (s *IssuedCredentials) Close() {
	s.cache.Close()
	s.revoker.close()
}

// StartRevocations has the engine load what the journal owes, which a run that ended left, and work on it. It returns at once.
func (s *IssuedCredentials) StartRevocations() { s.revoker.start() }

// WakeIssuer says that the plugin's issuer runs: a revocation that waited for it is asked now.
func (s *IssuedCredentials) WakeIssuer(pluginID string) { s.revoker.wakeIssuer(pluginID) }

// Drain closes the lease cache, letting the issues that are under way land, and waits until ctx ends for the revocations that are due.
func (s *IssuedCredentials) Drain(ctx context.Context) {
	s.cache.CloseWithin(ctx)
	s.revoker.drain(ctx)
}

// settleIssuer asks, now, for the revocations that the plugin's issuer is owed, and waits for them until the uninstall budget ends.
func (s *IssuedCredentials) settleIssuer(ctx context.Context, pluginID string) {
	ctx, cancel := context.WithTimeout(ctx, revokeUninstallBudget)
	defer cancel()
	// Every lease of the issuer is asked for, the ones that are left alone for a grace too: after the plugin stops nobody can revoke them.
	s.revoker.wake(func(it *revokeItem) bool { return it.issuerPlugin == pluginID })
	s.revoker.settle(ctx, func(info revokeInfo) bool { return info.issuerPlugin == pluginID })
}

// drainIssuer is settleIssuer for the removal of the plugin. The plugin's issuers are fenced first: from then on nothing is issued or renewed
// for them, and a caller that reads its credential again, which the retirement that follows tells it to do, is answered unavailable and not
// given a lease that nobody would revoke (fence). The leases that the issuers made and that are still served are then retired, for the
// removal, so that the issuer is asked to revoke them too while it runs, and the issuer is given the budget for all of it. A lease that a
// caller still holds a copy of is retired when the last copy is given back, and an issue that was under way lands, and what it made is
// retired, when it returns: the revocation of either is queued then, which is waited for (AwaitRetired) before the revocations are, since
// one that is queued after the plugin stopped has nobody to ask. What is left when the budget ends is given up when the plugin's records
// are erased (forgetPlugin).
func (s *IssuedCredentials) drainIssuer(ctx context.Context, pluginID string) {
	ctx, cancel := context.WithTimeout(ctx, revokeUninstallBudget)
	defer cancel()
	s.fence(pluginID)
	s.retireIssuer(pluginID)
	s.cache.AwaitRetired(ctx, func(recipe credentialhost.Recipe) bool { return recipe.Issuer.Plugin == pluginID })
	s.settleIssuer(ctx, pluginID)
}

// forgetIssuer drops every lease that the engine holds for the plugin's issuer, for the removal of the plugin that is done: nobody can
// revoke them any more, the journal's entries of the issuer are settled as failed with no secret (settleJournalIn), and what the engine
// holds of what the issuer gave is wiped, so that a plugin installed under the same ID is never given it. An attempt that is under way is
// cancelled and records nothing. A retirement of the plugin's issuers that is under way (underWay, which the cache names: LeaseCache.Abandon)
// and that the engine does not hold yet is refused when it comes: the engine's lock orders it against this call, so that the lease is dropped
// with the others here, or refused there.
func (r *revoker) forgetIssuer(pluginID string, underWay []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, operation := range underWay {
		if _, held := r.items[operation]; !held {
			r.refused[operation] = struct{}{}
		}
	}
	for operation, it := range r.items {
		switch {
		case it.issuerPlugin != pluginID:
		case it.flying:
			it.gone = true
			it.cancel()
		default:
			delete(r.items, operation)
			it.wipe()
		}
	}
	r.changedLocked()
}

// settleLogin is what the delete of a credential waits for before it is made. The leases that were made with the credential as the login that
// an issuer signs in with are revoked while it still exists, and not after, when no issuer could sign in to revoke them. It does, in this
// order:
//
//  1. Closes the recipes that read the credential (closeInput): none is issued or renewed from now on, so that what follows retires and waits
//     for all that they will have made, and a consumer that reads again, which the retirement tells it to do, is answered unavailable and is
//     not given a lease that nothing could revoke once the login is gone.
//  2. Has the cache end the leases of the entries that read it (InputGone), as it does when the credential is gone: they are retired for the
//     delete, so that the engine owes each of them, and an issue that is under way lands as a lease that nobody wanted, and is retired.
//  3. Waits for the retirements that wait for a copy of a lease that a caller holds, or for an issue that is under way (AwaitRetired).
//  4. Asks now for every revocation that signs in with the credential, the ones that were owed before included, and waits for them (settle).
//
// The wait is the delete budget on the engine's clock, shared by the steps, and each lease is asked once: a lease that is put off after that
// (its issuer cannot be reached) is not waited for, and ends as a lease that could not be revoked because the login was deleted, which is what
// the journal says of it (failed, login-deleted), with the instant that it can be valid until. A lease whose first answer settled nothing, since a
// renewal that was under way gave a new revocation handle meanwhile, is asked again at once and within the same wait (run).
//
// It returns the function that ends it, which the delete calls once it is over and says whether the credential was deleted: the recipes are
// opened, and, for a delete that did not happen, the entries that were parked for the credential are made again (InputRestored): the person's
// credential is there, and the leases that were made with it were ended and revoked.
func (s *IssuedCredentials) settleLogin(ctx context.Context, id credentialhost.CredentialID) func(deleted bool) {
	open := s.closeInput(id)
	ctx, cancel := s.revoker.within(ctx, revokeDeleteBudget)
	defer cancel()
	s.cache.InputGone(id)
	s.cache.AwaitRetired(ctx, func(recipe credentialhost.Recipe) bool { return recipe.Reads(id) })
	// A lease reads the login when it was made with it, or when what it was made with is not known yet.
	uses := func(info revokeInfo) bool { return !info.inputsKnown || slices.Contains(info.inputs, id) }
	s.revoker.wake(func(it *revokeItem) bool { return uses(it.info()) })
	s.revoker.settle(ctx, uses)
	return func(deleted bool) {
		open()
		if !deleted {
			s.cache.InputRestored(id)
		}
	}
}

// settleAll is what the reset of the store waits for before it begins. Every lease that a recipe made is revoked while the logins that the
// issuers sign in with, and the journal that records the leases, still exist: it closes every recipe (closeAll), has the cache end them all
// (forgetAll: each lease is retired for the reset, an issue that is under way lands as a lease that nobody wanted, and a consumer that reads
// again is answered unavailable), waits for the retirements that wait (AwaitRetired), and asks now for every revocation that is owed, and
// waits for them (settle), within the reset budget on the engine's clock. Each lease is asked once, as for a delete (settleLogin). It
// returns the function that opens the recipes again, which the reset calls once it is over, whatever came of it.
func (s *IssuedCredentials) settleAll(ctx context.Context) func() {
	open := s.closeAll()
	ctx, cancel := s.revoker.within(ctx, revokeResetBudget)
	defer cancel()
	s.forgetAll()
	s.cache.AwaitRetired(ctx, func(credentialhost.Recipe) bool { return true })
	s.revoker.wake(func(*revokeItem) bool { return true })
	s.revoker.settle(ctx, func(revokeInfo) bool { return true })
	return open
}

// leaseTally is a number of leases and the latest instant that one of them can be valid at its service, and the zero time when none is known.
type leaseTally struct {
	count int
	until time.Time
}

// add counts a lease that can be valid until the instant, and the zero time for one whose last instant is not known.
func (t *leaseTally) add(notAfter time.Time) {
	t.count++
	t.until = later(t.until, notAfter)
}

// merge counts the leases of the other tally as well.
func (t *leaseTally) merge(other leaseTally) {
	t.count += other.count
	t.until = later(t.until, other.until)
}

// unconfirmed says what the erase of the store takes with it that the journal that records it is in (CredentialRecords.resetReading). The first tally
// is the leases that the host owes a revocation of and could not confirm revoked: the ones that the engine still owes, and those that the cache
// has not told the engine of yet. The second is the leases that the engine has given up on, or that the issuer states that it cannot revoke,
// and whose record is owed: no duty is lost with them, since nobody was to revoke them, and the reset says them apart.
func (s *IssuedCredentials) unconfirmed() (leaseTally, leaseTally) {
	owed, gaveUp := s.revoker.unconfirmed()
	pending, pendingUntil := s.cache.Pending(func(credentialhost.Recipe) bool { return true })
	owed.count += pending
	if !pendingUntil.IsZero() {
		// As for a lease that the engine owes (boundOf), the margin that the host goes on trying for is counted after the instant that the cache holds.
		owed.until = later(owed.until, pendingUntil.Add(revokeMargin))
	}
	return owed, gaveUp
}

// unconfirmed tallies the items that the engine holds, as the issued credentials' unconfirmed says them: the leases that it still owes a
// revocation of, and those that it gave up on, whose record is owed. A lease whose revocation was answered and whose record is owed, one that
// ended of itself, one past its last instant, and one that was dropped with its issuer, is none of them.
func (r *revoker) unconfirmed() (leaseTally, leaseTally) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.clock.Now()
	var owed, gaveUp leaseTally
	for _, it := range r.items {
		if it.gone || (!it.notAfter.IsZero() && !it.notAfter.After(now)) {
			continue
		}
		verdict := it.pending
		if verdict == nil {
			verdict = it.done
		}
		switch {
		case verdict == nil || verdict.state.live():
			owed.add(it.notAfter)
		case verdict.state == leaseUnknown || verdict.state == leaseFailed:
			gaveUp.add(it.notAfter)
		}
	}
	return owed, gaveUp
}

// givenUpIn tallies the leases that the host's records, as the store listed them, hold in the journal as ones that could not be revoked and
// will not be (the issuer states that it cannot revoke them, or the host gave up on them), and that can still be valid. They are history that
// the erase of the store takes with it, and the reset says them apart from the revocations that it lost. A store that could not be listed
// gave no records, and tells none.
func (s *IssuedCredentials) givenUpIn(host []credentialstore.Summary) leaseTally {
	var tally leaseTally
	now := s.revoker.clock.Now()
	for _, entry := range journalEntriesOf(host) {
		if (entry.state == leaseUnknown || entry.state == leaseFailed) && (entry.notAfter.IsZero() || entry.notAfter.After(now)) {
			tally.add(entry.notAfter)
		}
	}
	return tally
}

// settleRevocations is settleIssuer for the plugin manager: the plugin's issuer is asked for what it is owed before the plugin stops. A
// plugin that is about to be removed (removing) is asked for what it made and still serves as well (drainIssuer).
func (pm *pluginManager) settleRevocations(pluginID string, removing bool) {
	pm.credentialBinds.mu.Lock()
	issued := pm.credentialBinds.issued
	pm.credentialBinds.mu.Unlock()
	switch {
	case issued == nil:
	case removing:
		issued.drainIssuer(context.Background(), pluginID)
	default:
		issued.settleIssuer(context.Background(), pluginID)
	}
}

// drain waits until nothing is under way and nothing that is not parked is due (owedAt), or ctx ends: what is put off to a later time is
// left to the journal.
func (r *revoker) drain(ctx context.Context) {
	for {
		r.mu.Lock()
		busy := false
		now := r.clock.Now()
		for _, it := range r.items {
			if it.owedAt(now) {
				busy = true
				break
			}
		}
		changed := r.changed
		r.mu.Unlock()
		if !busy {
			return
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return
		}
	}
}

// declaresRevoking says whether the plugin declares an issuer that revokes its leases, whose leases the journal may hold from a run that ended.
func declaresRevoking(inventory credential.Inventory) bool {
	return slices.ContainsFunc(inventory.Issuers, func(declared credential.IssuerDeclaration) bool {
		return declared.Revocation == credential.Explicit
	})
}
