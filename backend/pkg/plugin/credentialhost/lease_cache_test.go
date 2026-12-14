package credentialhost

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The tests of the lease cache run on a clock that moves when the test says so, against a backend that does what a script
// says, so that what is decided by time is decided by the instants the tests choose and nothing waits for the wall clock.
// What an attempt does at the backend is told by events (a gate that parks it, a rendezvous of callers), and the time that
// a test gives to wait for one is only the backstop that fails it.

// fakeClock is a clock that moves only when a test moves it.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*fakeTimer
	// onRead runs once, after the next time the clock is read.
	onRead func()
}

type fakeTimer struct {
	clock *fakeClock
	at    time.Time
	f     func()
	live  bool
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2030, time.January, 1, 0, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	now, hook := c.now, c.onRead
	c.onRead = nil
	c.mu.Unlock()
	if hook != nil {
		hook()
	}
	return now
}

// afterNextRead makes f run once, after the next time the clock is read: that read returns the time as it was before f.
func (c *fakeClock) afterNextRead(f func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onRead = f
}

func (c *fakeClock) AfterFunc(d time.Duration, f func()) timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &fakeTimer{clock: c, at: c.now.Add(d), f: f, live: true}
	c.timers = append(c.timers, t)
	return t
}

func (t *fakeTimer) Stop() bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	was := t.live
	t.live = false
	return was
}

// Advance moves the clock forward by d. The function of every timer that falls due runs, in the order of their instants and
// one at a time, to its end, in the caller's goroutine and with no lock of the clock held; a timer that one of them arms and
// that falls due within d runs as well. What a function leaves to another goroutine (an attempt) is not waited for.
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	target := c.now.Add(d)
	c.timers = slices.DeleteFunc(c.timers, func(t *fakeTimer) bool { return !t.live })
	c.mu.Unlock()
	for {
		c.mu.Lock()
		var next *fakeTimer
		for _, t := range c.timers {
			if t.live && !t.at.After(target) && (next == nil || t.at.Before(next.at)) {
				next = t
			}
		}
		if next == nil {
			c.now = target
			c.mu.Unlock()
			return
		}
		next.live = false
		if next.at.After(c.now) {
			c.now = next.at
		}
		f := next.f
		c.mu.Unlock()
		f()
	}
}

// skip moves the clock forward by d and runs no timer: it is the clock of a machine that was busy while the timers fell due.
func (c *fakeClock) skip(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// pending is how many timers have neither run nor been stopped.
func (c *fakeClock) pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, t := range c.timers {
		if t.live {
			n++
		}
	}
	return n
}

// issuerStep is what the scripted backend does for one call: it parks in a gate until the test opens it (or its context ends,
// unless it is deaf to that), answers an error, or returns the lease that it made after shape has changed it.
type issuerStep struct {
	hold  *gate
	deaf  bool
	err   error
	shape func(*Issued)
}

// issuerCall is one call that reached the scripted backend.
type issuerCall struct {
	renew     bool
	operation string
	recipe    Recipe
	maxTTL    time.Duration
	revision  uint64
	handle    []byte
	state     string
	ctx       context.Context
	// given is the very slice that an issue was given as its handle, to see that the cache wipes it when the call returns.
	given []byte
	// consumer and credential are whom an issue or a renewal says the lease is for and of which recipe, and issueOperation the issue that a
	// renewal says made the lease that it extends.
	consumer       string
	credential     CredentialID
	issueOperation string
}

// madeLease is the bytes of a lease that the backend returned, the very slices, which the cache wipes.
type madeLease struct {
	token      []byte
	state      []byte
	revocation []byte
}

// retiredLease is what the backend was told of a lease that was retired.
type retiredLease struct {
	recipe   Recipe
	revision uint64
	// served says that the lease was served: it was told of at a revision.
	served bool
	digest [sha256.Size]byte
	// revocation is the revocation handle that Retire was given, and unrevocable the statement that the lease is unrevocable.
	revocation  string
	unrevocable bool
	expiry      time.Time
	// consumer, credential, operation and cause are whom the lease was made for, by which issue, and why it ended.
	consumer   string
	credential CredentialID
	operation  string
	cause      RetireCause
	// handle is the very slice that Retire was given, to see that the cache wipes it when Retire returns, and seen what it said when it
	// was called.
	handle []byte
	seen   []byte
}

// scriptedIssuer is a backend that returns a lease of ttl, whose token and state say which one it is, unless its script says
// otherwise for that call, or it fails every call that the script has no step for.
type scriptedIssuer struct {
	mu        sync.Mutex
	clock     clock
	ttl       time.Duration
	renewable bool
	prefix    string
	fail      error
	steps     []issuerStep
	calls     []issuerCall
	made      []madeLease
	retired   []retiredLease
	// onRetire runs in Retire, after the call was noted.
	onRetire func()
}

func newScriptedIssuer(clk clock) *scriptedIssuer {
	return &scriptedIssuer{clock: clk, ttl: 100 * time.Second, prefix: "tok"}
}

// script adds what the next calls do, one step for each call.
func (s *scriptedIssuer) script(steps ...issuerStep) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.steps = append(s.steps, steps...)
}

// failWith makes every call that the script has no step for fail with err, and nil makes them succeed.
func (s *scriptedIssuer) failWith(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fail = err
}

func (s *scriptedIssuer) Issue(ctx context.Context, call IssueCall) (Issued, error) {
	return s.answer(ctx, issuerCall{
		operation: call.Operation, recipe: call.Recipe, maxTTL: call.MaxTTL, ctx: ctx, handle: append([]byte(nil), call.Handle...),
		given: call.Handle, consumer: call.Consumer, credential: call.Credential,
	})
}

func (s *scriptedIssuer) Renew(ctx context.Context, call RenewCall) (Issued, error) {
	return s.answer(ctx, issuerCall{
		renew: true, operation: call.Operation, recipe: call.Recipe, maxTTL: call.MaxTTL, ctx: ctx, consumer: call.Consumer, credential: call.Credential,
		revision: call.Revision, handle: append([]byte(nil), call.Handle...), state: string(call.State), issueOperation: call.IssueOperation,
	})
}

func (s *scriptedIssuer) answer(ctx context.Context, call issuerCall) (Issued, error) {
	s.mu.Lock()
	var step issuerStep
	switch {
	case len(s.steps) > 0:
		step, s.steps = s.steps[0], s.steps[1:]
	case s.fail != nil:
		step.err = s.fail
	}
	s.calls = append(s.calls, call)
	s.mu.Unlock()
	if step.hold != nil {
		step.hold.entered <- struct{}{}
		if step.deaf {
			<-step.hold.release
		} else {
			select {
			case <-step.hold.release:
			case <-ctx.Done():
				return Issued{}, ctx.Err()
			}
		}
	}
	if step.err != nil {
		return Issued{}, step.err
	}
	s.mu.Lock()
	serial := len(s.made) + 1
	made := madeLease{
		token: fmt.Appendf(nil, "%s-%d", s.prefix, serial), state: fmt.Appendf(nil, "state-%d", serial),
		revocation: fmt.Appendf(nil, "revocation-%d", serial),
	}
	s.made = append(s.made, made)
	ttl, renewable := s.ttl, s.renewable
	s.mu.Unlock()
	issued := Issued{
		Type: call.recipe.Type, Material: credential.Material{"token": made.token},
		Expiry: credential.Until(s.clock.Now().Add(ttl)), Renewable: renewable, State: made.state, RevocationHandle: made.revocation,
	}
	if step.shape != nil {
		step.shape(&issued)
	}
	return issued, nil
}

func (s *scriptedIssuer) Retire(call RetireCall) {
	s.mu.Lock()
	retired := retiredLease{
		recipe: call.Recipe, revision: call.Revision, served: call.Revision != 0, revocation: string(call.RevocationHandle),
		unrevocable: call.Unrevocable, expiry: call.Expiry,
		consumer: call.Consumer, credential: call.Credential, operation: call.Operation, cause: call.Cause, handle: call.Handle,
		seen: append([]byte(nil), call.Handle...),
	}
	if len(call.Handle) > 0 {
		retired.digest = sha256.Sum256(call.Handle)
	}
	s.retired = append(s.retired, retired)
	hook := s.onRetire
	s.mu.Unlock()
	if hook != nil {
		hook()
	}
}

var _ IssuerBackend = (*scriptedIssuer)(nil)

// calledIssue is how many of the calls that reached the backend were issues.
func (s *scriptedIssuer) calledIssue() int { return s.called(false) }

func (s *scriptedIssuer) called(renew bool) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, call := range s.calls {
		if call.renew == renew {
			n++
		}
	}
	return n
}

func (s *scriptedIssuer) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

func (s *scriptedIssuer) call(n int) issuerCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[n]
}

// lease is the bytes of the lease that the backend returned nth, counting from zero.
func (s *scriptedIssuer) lease(n int) madeLease {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.made[n]
}

func (s *scriptedIssuer) leasesMade() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.made)
}

func (s *scriptedIssuer) retiredLeases() []retiredLease {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]retiredLease(nil), s.retired...)
}

// fakeRecipes is a recipe book of the recipes that a test adds.
type fakeRecipes struct {
	mu      sync.Mutex
	recipes map[entryKey]Recipe
	asked   int
	err     error
	meet    *rendezvous
	// held parks each caller, once it has read its answer, until the test opens the gate: what it read can be changed meanwhile.
	held *gate
}

func (r *fakeRecipes) add(plugin string, id CredentialID, recipe Recipe) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.recipes[entryKey{plugin: plugin, id: id}] = recipe
}

// remove deletes a recipe: the callers that read it before keep what they read.
func (r *fakeRecipes) remove(plugin string, id CredentialID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.recipes, entryKey{plugin: plugin, id: id})
}

func (r *fakeRecipes) Recipe(ctx context.Context, who Requester, id CredentialID) (Recipe, error) {
	r.mu.Lock()
	r.asked++
	recipe, ok := r.recipes[entryKey{plugin: who.Plugin, id: id}]
	err, meet, held := r.err, r.meet, r.held
	r.mu.Unlock()
	if held != nil {
		held.pass()
	}
	if meet != nil {
		if meetErr := meet.arrive(ctx); meetErr != nil {
			return Recipe{}, meetErr
		}
	}
	if err != nil {
		return Recipe{}, err
	}
	if !ok {
		return Recipe{}, ErrNotConfigured
	}
	return recipe, nil
}

func (r *fakeRecipes) timesAsked() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.asked
}

var _ RecipeBook = (*fakeRecipes)(nil)

// rendezvous holds each caller that arrives until n have: it makes callers that are about to find the same recipe cold
// all be past the point where they found it so, before any of them goes on.
type rendezvous struct {
	mu      sync.Mutex
	need    int
	arrived int
	all     chan struct{}
}

func newRendezvous(n int) *rendezvous { return &rendezvous{need: n, all: make(chan struct{})} }

func (m *rendezvous) arrive(ctx context.Context) error {
	m.mu.Lock()
	m.arrived++
	if m.arrived == m.need {
		close(m.all)
	}
	m.mu.Unlock()
	select {
	case <-m.all:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// watcher is a subscriber that keeps what it was told, in order.
type watcher struct {
	events chan credential.Replacement
}

func newWatcher() *watcher { return &watcher{events: make(chan credential.Replacement, 4096)} }

// notify is the function that the cache calls: it never blocks.
func (w *watcher) notify(next credential.Replacement) {
	select {
	case w.events <- next:
	default:
		panic("the watcher's buffer is full")
	}
}

// next is the next notification, which the test arranged for.
func (w *watcher) next(t *testing.T) credential.Replacement {
	t.Helper()
	return await(t, w.events, "a notification")
}

// told is everything the watcher has been told and has not taken yet.
func (w *watcher) told() []credential.Replacement {
	var all []credential.Replacement
	for {
		select {
		case next := <-w.events:
			all = append(all, next)
		default:
			return all
		}
	}
}

// statuses is the statuses of replacements, in order.
func statuses(replacements []credential.Replacement) []credential.ReplacementStatus {
	var all []credential.ReplacementStatus
	for _, r := range replacements {
		all = append(all, r.Status)
	}
	return all
}

const testRecipeID CredentialID = "issue-1"

// cacheRig is a cache over a scripted backend and a recipe book, on a clock of its own, with one recipe of the plugin
// under test.
type cacheRig struct {
	t       *testing.T
	clock   *fakeClock
	issuer  *scriptedIssuer
	recipes *fakeRecipes
	cache   *LeaseCache
	who     Requester
	id      CredentialID
}

// testRecipe is the recipe that the rig's backend issues.
func testRecipe() Recipe {
	return Recipe{Issuer: credential.IssuerRef{Plugin: "issuer-plugin", Issuer: "issuer"}, Type: testType, Candidate: "candidate-a"}
}

// newCacheRig makes the rig. The jitter of the cache is the middle of its range, so that the instants that follow from it
// are the middle of what the doc says, and a test that is about the range sets it.
func newCacheRig(t *testing.T) *cacheRig {
	t.Helper()
	clock := newFakeClock()
	issuer := newScriptedIssuer(clock)
	recipes := &fakeRecipes{recipes: make(map[entryKey]Recipe)}
	recipes.add(testPlugin, testRecipeID, testRecipe())
	cache := newLeaseCache(issuer, recipes, clock)
	cache.jitter = func() float64 { return 0.5 }
	t.Cleanup(cache.Close)
	return &cacheRig{
		t: t, clock: clock, issuer: issuer, recipes: recipes, cache: cache,
		who: Requester{Plugin: testPlugin, Connection: "conn", Slot: "api"}, id: testRecipeID,
	}
}

// lease asks for the recipe's lease and requires it to be served.
func (r *cacheRig) lease() credential.Lease {
	r.t.Helper()
	lease, err := r.cache.Lease(r.t.Context(), r.who, r.id)
	require.NoError(r.t, err)
	return lease
}

// settle waits until every attempt that was started has landed.
func (r *cacheRig) settle() { r.cache.flying.Wait() }

// step moves the clock by d and waits for the attempts that the timers that fell due started.
func (r *cacheRig) step(d time.Duration) {
	r.clock.Advance(d)
	r.settle()
}

// running reports whether an attempt is in progress for the recipe.
func (r *cacheRig) running() bool {
	r.cache.mu.Lock()
	defer r.cache.mu.Unlock()
	e := r.cache.entries[entryKey{plugin: r.who.Plugin, id: r.id}]
	return e != nil && e.flight != nil
}

// subscribe subscribes a watcher to the recipe.
func (r *cacheRig) subscribe() (*watcher, credential.Replacement, func()) {
	r.t.Helper()
	w := newWatcher()
	snapshot, cancel, err := r.cache.Subscribe(r.t.Context(), r.who, r.id, w.notify)
	require.NoError(r.t, err)
	return w, snapshot, cancel
}

// current is what the cache says is the current lease of the recipe.
func (r *cacheRig) current() (LeaseIdentity, bool) {
	return r.cache.Current(r.t.Context(), r.who, r.id)
}

// reject reports that the target rejected the lease, as the registry does.
func (r *cacheRig) reject(lease credential.Lease) {
	r.t.Helper()
	require.NoError(r.t, r.cache.Reject(r.t.Context(), r.who, r.id, lease.Handle, lease.Revision))
}

// withEntry reads the entry of the rig's recipe under the cache's lock.
func (r *cacheRig) withEntry(read func(e *entry)) {
	r.cache.mu.Lock()
	defer r.cache.mu.Unlock()
	read(r.cache.entries[entryKey{plugin: r.who.Plugin, id: r.id}])
}

// longLivedRecipe is the recipe of leases that last a day.
func longLivedRecipe() Recipe {
	recipe := testRecipe()
	recipe.MaxTTL = MaxLeaseTTL
	return recipe
}

// longLived makes the leases of the rig last a day, so that no renewal falls within the hours that a test moves the clock by.
func (r *cacheRig) longLived() {
	r.recipes.add(r.who.Plugin, r.id, longLivedRecipe())
	r.issuer.ttl = MaxLeaseTTL
}

// entryCount is how many entries the cache has.
func (c *LeaseCache) entryCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

func token(lease credential.Lease) string { return string(lease.Material["token"]) }

func TestLeaseCacheConcurrentLeasesOnAColdRecipeMakeOneIssue(t *testing.T) {
	const callers = 12
	rig := newCacheRig(t)
	rig.recipes.meet = newRendezvous(callers)
	parked := newGate()
	rig.issuer.script(issuerStep{hold: parked})
	defer parked.open()
	type answer struct {
		lease credential.Lease
		err   error
	}
	answers := make(chan answer, callers)
	for range callers {
		go func() {
			lease, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
			answers <- answer{lease, err}
		}()
	}
	awaitSignal(t, parked.entered, "the one issue reaches the backend, with every caller past the recipe book")
	parked.open()

	var leases []credential.Lease
	for range callers {
		got := await(t, answers, "a caller's lease")
		require.NoError(t, got.err)
		leases = append(leases, got.lease)
	}

	require.Equal(t, 1, rig.issuer.callCount(), "N callers of a cold recipe make one issue")
	master := rig.issuer.lease(0)
	copies := map[*byte]bool{&master.token[0]: true}
	for _, lease := range leases {
		require.Equal(t, "tok-1", token(lease))
		require.Equal(t, leases[0].Handle, lease.Handle)
		require.Equal(t, leases[0].Revision, lease.Revision)
		require.False(t, copies[&lease.Material["token"][0]], "every caller has a copy of its own, and none is the cache's")
		copies[&lease.Material["token"][0]] = true
	}
	for _, lease := range leases {
		rig.cache.Release(lease)
	}
	require.Equal(t, "tok-1", string(master.token), "what the cache keeps is not what a copy's release wipes")
	require.Equal(t, "tok-1", token(rig.lease()), "and the lease that landed serves the next call, with no second issue")
	require.Equal(t, 1, rig.issuer.callCount())
}

func TestLeaseCacheACallerWhoseContextEndsLeavesTheAttemptRunning(t *testing.T) {
	rig := newCacheRig(t)
	parked := newGate()
	rig.issuer.script(issuerStep{hold: parked})
	defer parked.open()
	ctx, cancel := context.WithCancel(t.Context())
	answer := make(chan error, 1)
	go func() {
		_, err := rig.cache.Lease(ctx, rig.who, rig.id)
		answer <- err
	}()
	awaitSignal(t, parked.entered, "the issue is in the backend")

	cancel()

	require.ErrorIs(t, await(t, answer, "the caller whose context ended"), context.Canceled)
	require.NoError(t, rig.issuer.call(0).ctx.Err(), "the attempt does not run under the caller's context, and was not ended with it")
	require.True(t, rig.running())
	parked.open()
	rig.settle()
	require.Equal(t, "tok-1", token(rig.lease()), "the lease that landed serves the next call")
	require.Equal(t, 1, rig.issuer.callCount(), "and nothing was issued again")
}

func TestLeaseCacheAnAttemptEndsAtItsOwnDeadlineOnTheCachesClock(t *testing.T) {
	rig := newCacheRig(t)
	parked := newGate() // never opened: the call returns when its context ends
	rig.issuer.script(issuerStep{hold: parked})
	answer := make(chan error, 1)
	go func() {
		_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
		answer <- err
	}()
	awaitSignal(t, parked.entered, "the issue is in the backend")

	rig.clock.Advance(attemptTimeout - time.Millisecond)
	require.NoError(t, rig.issuer.call(0).ctx.Err(), "before the deadline the attempt runs")
	rig.clock.Advance(time.Millisecond)

	err := await(t, answer, "the caller that waited for the attempt")
	require.ErrorIs(t, err, ErrUnavailable, "an attempt that ran out of time is a transient failure of the credential")
	require.NotErrorIs(t, err, context.DeadlineExceeded, "the caller's own context did not end")
	require.Error(t, rig.issuer.call(0).ctx.Err())
	rig.settle()
	require.False(t, rig.running())
}

func TestLeaseCacheEveryAttemptHasAFreshOperationID(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.renewable = true
	rig.issuer.script(issuerStep{err: errors.New(canarySource)})

	_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
	require.ErrorIs(t, err, ErrUnavailable)
	rig.step(2 * time.Second) // the retry: an issue
	rig.cache.Release(rig.lease())
	rig.step(70 * time.Second) // the renewal
	rig.issuer.script(issuerStep{err: errors.New(canarySource)})
	rig.step(70 * time.Second) // a renewal that fails
	rig.step(2 * time.Second)  // and the issue that follows it
	rig.cache.Release(rig.lease())

	var operations []string
	for n := range rig.issuer.callCount() {
		operations = append(operations, rig.issuer.call(n).operation)
	}
	require.Len(t, operations, 5, "an issue that failed, the retry, a renewal, a renewal that failed and the issue after it")
	seen := map[string]bool{}
	for _, operation := range operations {
		require.NotEmpty(t, operation)
		require.LessOrEqual(t, len(operation), 128, "an operation ID is at most 128 bytes")
		require.False(t, seen[operation], "an operation ID is never used for two attempts")
		seen[operation] = true
	}
}

func TestLeaseCacheEveryConnectionAndSlotOfAPluginSharesTheLeaseAndNoOtherPluginIsServedIt(t *testing.T) {
	rig := newCacheRig(t)
	other := Requester{Plugin: "another-plugin", Connection: "conn", Slot: "api"}
	rig.recipes.add(other.Plugin, rig.id, testRecipe())

	first := rig.lease()
	second, err := rig.cache.Lease(t.Context(), Requester{Plugin: testPlugin, Connection: "conn-2", Slot: "other-slot"}, rig.id)
	require.NoError(t, err)
	foreign, err := rig.cache.Lease(t.Context(), other, rig.id)
	require.NoError(t, err)
	_, err = rig.cache.Lease(t.Context(), Requester{Plugin: "a-stranger", Connection: "conn", Slot: "api"}, rig.id)

	require.Equal(t, 2, rig.issuer.callCount(), "one issue for the plugin and one for the other plugin")
	require.Equal(t, first.Handle, second.Handle, "the connections and slots of one plugin share one lease")
	require.Equal(t, first.Revision, second.Revision)
	require.Equal(t, "tok-1", token(second))
	require.NotEqual(t, first.Handle, foreign.Handle, "a plugin is never served the lease of another")
	require.Equal(t, "tok-2", token(foreign))
	require.ErrorIs(t, err, ErrNotConfigured, "a plugin that has no such recipe is not served the one that another has")
}

func TestLeaseCacheACopyIsWipedByItsReleaseAloneAndAReleaseCountsOnce(t *testing.T) {
	rig := newCacheRig(t)
	first, second, third := rig.lease(), rig.lease(), rig.lease()
	master := rig.issuer.lease(0)
	rig.reject(first) // the lease ends, with three copies out: it is retired when the last is given back
	rig.settle()

	rig.cache.Release(first)
	require.True(t, wiped(first.Material["token"]) && wiped(first.Handle), "a copy is wiped by its release")
	require.Equal(t, "tok-1", token(second), "and the others are not")
	require.Equal(t, "tok-1", token(third))
	rig.cache.Release(first)
	rig.cache.Release(second)
	require.Empty(t, rig.issuer.retiredLeases(), "a copy given back twice counts once: a copy is still out")
	require.True(t, wiped(master.token), "the lease the cache kept was wiped when it ended, though copies were out")

	rig.cache.Release(third)

	retired := rig.issuer.retiredLeases()
	require.Len(t, retired, 1, "the lease is retired once, when the last copy is given back")
	require.True(t, retired[0].served)
	require.Equal(t, "revocation-1", retired[0].revocation, "with the revocation handle that the issuer gave it")
	require.True(t, wiped(rig.issuer.lease(0).state) && wiped(rig.issuer.lease(0).revocation), "and what is left of it is wiped after it was retired")
	require.True(t, wiped(retired[0].handle) && len(retired[0].handle) == leaseHandleBytes, "as is its handle")
}

func TestLeaseCacheALeaseThatIsNotTheCachesIsWipedAndCountsForNothing(t *testing.T) {
	rig := newCacheRig(t)
	served := rig.lease()
	foreign := credential.Lease{Handle: []byte("not-a-handle-of-the-cache"), Material: credential.Material{"token": []byte("foreign")}}
	secret := foreign.Material["token"]

	rig.cache.Release(foreign)
	rig.cache.Release(credential.Lease{})

	require.True(t, wiped(secret))
	require.Equal(t, "tok-1", token(served))
	rig.cache.Release(served)
	require.Equal(t, "tok-1", token(rig.lease()), "the lease the cache keeps is untouched")
}

func TestLeaseCacheALeaseThatIsStillLiveIsNotServedAfterItsExpiryWhateverTheTimersDid(t *testing.T) {
	rig := newCacheRig(t)
	rig.cache.Release(rig.lease())

	rig.clock.skip(100 * time.Second) // the lease is over; the timers have not run

	_, ok := rig.current()
	require.False(t, ok, "a lease that is over is not the current one")
	require.Equal(t, "tok-2", token(rig.lease()), "and is not served: a new one is made")
}

// An issuer is not trusted with what it returns: a lease is refused and delivered to nobody when its expiry is not an instant,
// it has too little or too much life left, its type is not the recipe's, or it has no material. What was refused is wiped and
// retired at once, and the failure is the transient one.
func TestLeaseCacheALeaseThatTheIssuerShouldNotHaveMadeIsRefusedAndDeliveredToNobody(t *testing.T) {
	at := func(life time.Duration) func(*fakeClock, *Issued) {
		return func(clock *fakeClock, i *Issued) { i.Expiry = credential.Until(clock.Now().Add(life)) }
	}
	for name, tc := range map[string]struct {
		shape func(*fakeClock, *Issued)
		// token is whether what the backend returns still carries the token that it made, which the cache then wipes.
		token bool
	}{
		"a static expiry":                 {func(_ *fakeClock, i *Issued) { i.Expiry = credential.Static() }, true},
		"an expiry that is not known":     {func(_ *fakeClock, i *Issued) { i.Expiry = credential.UnknownUntilRejected() }, true},
		"an expiry that is not set":       {func(_ *fakeClock, i *Issued) { i.Expiry = credential.Expiry{} }, true},
		"an expiry that has passed":       {at(-time.Second), true},
		"no life left":                    {at(0), true},
		"less life than a lease needs":    {at(minLeaseLife - time.Millisecond), true},
		"more life than the default cap":  {at(DefaultLeaseTTL + time.Second), true},
		"a type that is not the recipe's": {func(_ *fakeClock, i *Issued) { i.Type = "another.type/v1" }, true},
		"no type":                         {func(_ *fakeClock, i *Issued) { i.Type = "" }, true},
		"no material":                     {func(_ *fakeClock, i *Issued) { i.Material = nil }, false},
		"material with no field":          {func(_ *fakeClock, i *Issued) { i.Material = credential.Material{} }, false},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newCacheRig(t)
			watch, _, cancel := rig.subscribe()
			defer cancel()
			rig.issuer.script(issuerStep{shape: func(i *Issued) { tc.shape(rig.clock, i) }})

			_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)

			require.ErrorIs(t, err, ErrUnavailable)
			rig.settle()
			_, current := rig.current()
			require.False(t, current, "nothing was installed")
			require.Empty(t, watch.told(), "and nobody was told of a lease")
			if tc.token {
				require.True(t, wiped(rig.issuer.lease(0).token), "what was refused is wiped")
			}
			retired := rig.issuer.retiredLeases()
			require.Len(t, retired, 1, "and retired, once")
			require.False(t, retired[0].served, "as a lease that was never served")
			require.Equal(t, "revocation-1", retired[0].revocation)
		})
	}
}

func TestLeaseCacheALeaseOfExactlyTheLimitsIsServed(t *testing.T) {
	for name, life := range map[string]time.Duration{
		"the least life a lease may have": minLeaseLife,
		"the most it may have":            DefaultLeaseTTL,
	} {
		t.Run(name, func(t *testing.T) {
			rig := newCacheRig(t)
			rig.issuer.ttl = life
			require.Equal(t, "tok-1", token(rig.lease()))
		})
	}
}

func TestLeaseCacheTheCapOfALeaseIsTheRecipesWithinTheBoundsAndEveryCallCarriesIt(t *testing.T) {
	for name, tc := range map[string]struct {
		asked, cap time.Duration
	}{
		"nothing asked is the default":     {0, DefaultLeaseTTL},
		"less than the default is kept":    {10 * time.Minute, 10 * time.Minute},
		"more than the default is kept":    {6 * time.Hour, 6 * time.Hour},
		"more than the most is the most":   {48 * time.Hour, MaxLeaseTTL},
		"a negative cap is none asked for": {-time.Hour, DefaultLeaseTTL},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newCacheRig(t)
			recipe := testRecipe()
			recipe.MaxTTL = tc.asked
			rig.recipes.add(testPlugin, rig.id, recipe)
			rig.issuer.ttl = tc.cap
			rig.issuer.renewable = true

			held := rig.lease() // a copy that is out keeps the entry from being idle for the hours that the lease lives
			defer rig.cache.Release(held)
			rig.step(tc.cap * 3 / 4)

			require.Equal(t, tc.cap, rig.issuer.call(0).maxTTL, "the issue carries the cap")
			require.Equal(t, tc.cap, rig.issuer.call(1).maxTTL, "and so does the renewal")
			require.Positive(t, rig.issuer.call(0).maxTTL)
		})
	}
	t.Run("a lease beyond the most a recipe could ask for is refused", func(t *testing.T) {
		rig := newCacheRig(t)
		recipe := testRecipe()
		recipe.MaxTTL = 48 * time.Hour
		rig.recipes.add(testPlugin, rig.id, recipe)
		rig.issuer.ttl = MaxLeaseTTL + time.Second

		_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)

		require.ErrorIs(t, err, ErrUnavailable)
	})
}

func TestLeaseCacheTheRecipeBookIsAskedOnceForAnEntryAndItsFailuresAreClasses(t *testing.T) {
	rig := newCacheRig(t)
	rig.cache.Release(rig.lease())
	rig.cache.Release(rig.lease())
	_, _, cancel := rig.subscribe()
	cancel()
	require.Equal(t, 1, rig.recipes.timesAsked(), "the recipe of an entry is kept, and the hot path does not ask for it")

	for name, tc := range map[string]struct{ asked, answered error }{
		"no such recipe":       {ErrNotConfigured, ErrNotConfigured},
		"a store to sign in":   {ErrSignInRequired, ErrSignInRequired},
		"any other failure":    {errors.New(canarySource), ErrUnavailable},
		"a wrapped class":      {fmt.Errorf("%w: %s", ErrNotConfigured, canarySource), ErrNotConfigured},
		"a text and a context": {fmt.Errorf("%s: %w", canarySource, context.DeadlineExceeded), ErrUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			fresh := newCacheRig(t)
			fresh.recipes.err = tc.asked

			_, err := fresh.cache.Lease(t.Context(), fresh.who, fresh.id)
			_, _, subscribeErr := fresh.cache.Subscribe(t.Context(), fresh.who, fresh.id, newWatcher().notify)

			require.ErrorIs(t, err, tc.answered)
			require.Equal(t, tc.answered, err, "the class, and nothing of what the book said")
			require.Equal(t, tc.answered, subscribeErr)
			require.Zero(t, fresh.issuer.callCount())
		})
	}
	t.Run("a context that ended keeps its class", func(t *testing.T) {
		fresh := newCacheRig(t)
		ctx, cancelCtx := context.WithCancel(t.Context())
		cancelCtx()
		fresh.recipes.err = errors.New(canarySource)

		_, err := fresh.cache.Lease(ctx, fresh.who, fresh.id)
		_, _, subscribeErr := fresh.cache.Subscribe(ctx, fresh.who, fresh.id, newWatcher().notify)

		require.ErrorIs(t, err, context.Canceled)
		require.ErrorIs(t, subscribeErr, context.Canceled)
	})
}
