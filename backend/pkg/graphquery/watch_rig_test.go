package graphquery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// The rig of the tests of the watches: a hub over the reference history, a reach the test scripts, a clock the test steps and a log of the nudges the host would send.

// fakeClock is a clock that a test steps. Its timers are the ones the registry arms, and a test counts them.
type fakeClock struct {
	mu     sync.Mutex
	armedC *sync.Cond
	now    time.Time
	timers []*fakeTimer
}

type fakeTimer struct {
	clock *fakeClock
	at    time.Time
	call  func()
	armed bool
}

func newFakeClock() *fakeClock {
	clock := &fakeClock{now: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)}
	clock.armedC = sync.NewCond(&clock.mu)
	return clock
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) AfterFunc(d time.Duration, f func()) Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	timer := &fakeTimer{clock: c, at: c.now.Add(d), call: f, armed: true}
	c.timers = append(c.timers, timer)
	c.armedC.Broadcast()
	return timer
}

func (t *fakeTimer) Stop() bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	was := t.armed
	t.armed = false
	t.clock.timers = slices.DeleteFunc(t.clock.timers, func(other *fakeTimer) bool { return other == t })
	return was
}

// Advance moves the clock on, and calls the timers that fall due, in the order of their times.
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	var due []*fakeTimer
	kept := c.timers[:0]
	for _, timer := range c.timers {
		if timer.armed && !timer.at.After(c.now) {
			timer.armed = false
			due = append(due, timer)
		} else {
			kept = append(kept, timer)
		}
	}
	c.timers = kept
	c.mu.Unlock()
	sort.SliceStable(due, func(i, j int) bool { return due[i].at.Before(due[j].at) })
	for _, timer := range due {
		timer.call()
	}
}

// armed is how many timers wait for their time.
func (c *fakeClock) armed() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.timers)
}

// waitArmed blocks until at least n timers are armed: the call that arms them runs on a goroutine of its own.
func (c *fakeClock) waitArmed(n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for len(c.timers) < n {
		c.armedC.Wait()
	}
}

// nudgeLog keeps the nudges the registry sent, and when, by the clock of the test.
type nudgeLog struct {
	mu    sync.Mutex
	cond  *sync.Cond
	clock Clock
	// settle lets the nudges that the registry has handed to its owners be told before the log is read: a rig whose pump a test steps sets it, and a rig with a pump of its own
	// leaves it, and a test waits for the nudge it expects.
	settle func()
	sent   []Nudge
	at     []time.Time
	// owner is the owner each nudge was told to.
	owner []string
}

// flush tells the nudges that were handed on, if the rig can.
func (l *nudgeLog) flush() {
	if l.settle != nil {
		l.settle()
	}
}

func newNudgeLog(clock Clock) *nudgeLog {
	log := &nudgeLog{clock: clock}
	log.cond = sync.NewCond(&log.mu)
	return log
}

func (l *nudgeLog) add(owner string, nudge Nudge) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sent = append(l.sent, nudge)
	l.at = append(l.at, l.clock.Now())
	l.owner = append(l.owner, owner)
	l.cond.Broadcast()
}

// ownersOf lists the owners the nudges of a token were told to.
func (l *nudgeLog) ownersOf(token string) []string {
	l.flush()
	l.mu.Lock()
	defer l.mu.Unlock()
	var owners []string
	for i, nudge := range l.sent {
		if nudge.Token == token {
			owners = append(owners, l.owner[i])
		}
	}
	return owners
}

func (l *nudgeLog) count() int {
	l.flush()
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.sent)
}

// wait blocks until n nudges were sent: a nudge is sent on a goroutine of its owner's.
func (l *nudgeLog) wait(n int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for len(l.sent) < n {
		l.cond.Wait()
	}
}

// of lists the nudges of a token.
func (l *nudgeLog) of(token string) []Nudge {
	l.flush()
	l.mu.Lock()
	defer l.mu.Unlock()
	var mine []Nudge
	for _, nudge := range l.sent {
		if nudge.Token == token {
			mine = append(mine, nudge)
		}
	}
	return mine
}

// timesOf lists when the nudges of a token were sent.
func (l *nudgeLog) timesOf(token string) []time.Time {
	l.flush()
	l.mu.Lock()
	defer l.mu.Unlock()
	var times []time.Time
	for i, nudge := range l.sent {
		if nudge.Token == token {
			times = append(times, l.at[i])
		}
	}
	return times
}

func (l *nudgeLog) all() []Nudge {
	l.flush()
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.sent)
}

// scriptedSources is a host whose connections a test changes while watches follow them.
type scriptedSources struct {
	mu          sync.Mutex
	connections map[access.Key]accesstest.Connection
	stalled     map[access.Key]bool
	// observed runs after the host has taken its snapshot, before it answers the call.
	observed func(access.Key)
}

func newScriptedSources() *scriptedSources {
	return &scriptedSources{connections: make(map[access.Key]accesstest.Connection)}
}

func (s *scriptedSources) set(connection accesstest.Connection) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.connections[connection.Key] = connection
}

func (s *scriptedSources) remove(key access.Key) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.connections, key)
}

func (s *scriptedSources) Connected() []access.Key {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys := make([]access.Key, 0, len(s.connections))
	for key := range s.connections {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b access.Key) int {
		if a.Plugin != b.Plugin {
			return compareText(a.Plugin, b.Plugin)
		}
		return compareText(a.Connection, b.Connection)
	})
	return keys
}

func compareText(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// stall makes the host not answer what a connection observes until the call that asks ends, or answer again when it is false.
func (s *scriptedSources) stall(key access.Key, stalled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stalled == nil {
		s.stalled = make(map[access.Key]bool)
	}
	s.stalled[key] = stalled
}

func (s *scriptedSources) Observe(ctx context.Context, plugin, connection string) (access.Observation, error) {
	key := access.Key{Plugin: plugin, Connection: connection}
	s.mu.Lock()
	held, open := s.connections[key]
	stalled, observed := s.stalled[key], s.observed
	s.mu.Unlock()
	if observed != nil {
		observed(key)
	}
	if stalled {
		<-ctx.Done()
		return access.Observation{}, ctx.Err()
	}
	if !open {
		return access.Observation{}, access.ErrNotConnected
	}
	return access.Observation{Provider: held.Provider, Types: held.Observed, Unobserved: held.Unobserved}, nil
}

// feedReader counts what the hub reads of the history, by read.
type feedReader struct {
	Reader
	mu      sync.Mutex
	counts  map[string]int
	settled func(graphhistory.Instant) graphhistory.Instant
	failure error
}

// fail makes the feeds answer with an error, and none when it is nil.
func (r *feedReader) fail(err error) {
	r.mu.Lock()
	r.failure = err
	r.mu.Unlock()
}

func (r *feedReader) failing() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.failure
}

func (r *feedReader) count(name string) {
	r.mu.Lock()
	r.counts[name]++
	r.mu.Unlock()
}

func (r *feedReader) calls(name string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.counts[name]
}

func (r *feedReader) Changes(ctx context.Context, query graphhistory.ChangesQuery) (graphhistory.ChangesResult, error) {
	r.count("Changes")
	if err := r.failing(); err != nil {
		return graphhistory.ChangesResult{}, err
	}
	return r.Reader.Changes(ctx, query)
}

func (r *feedReader) PopulationChanges(ctx context.Context, query graphhistory.PopulationChangesQuery) (graphhistory.ChangesResult, error) {
	r.count("PopulationChanges")
	if err := r.failing(); err != nil {
		return graphhistory.ChangesResult{}, err
	}
	out, err := r.Reader.PopulationChanges(ctx, query)
	if r.settled != nil {
		out.Settled = r.settled(out.Settled)
	}
	return out, err
}

func (r *feedReader) PopulationActionRuns(ctx context.Context, query graphhistory.PopulationActionRunsQuery) (graphhistory.PopulationActionRunsResult, error) {
	r.count("PopulationActionRuns")
	return r.Reader.PopulationActionRuns(ctx, query)
}

// The names of the rig.
const (
	rigPlugin     = "kubernetes"
	rigConnection = "c1"
	rigOther      = "other"
	rigOtherConn  = "c2"
	rigNamespace  = "default"
)

// rigHub is the hub of a test with the host's inputs of its registry, which [New] returns with it: a test says of both what it says of the hub.
type rigHub struct {
	*Hub
	*Upkeep
}

// watchRig is a hub over the reference, with a connection of the plugin kubernetes that observes pods and nodes of one environment, and a connection of another plugin that observes
// nodes of another.
type watchRig struct {
	t       testing.TB
	ref     *graphhistorytest.Reference
	clock   *fakeClock
	sources *scriptedSources
	windows *accesstest.Windows
	reader  *feedReader
	gate    *scriptedGate
	failed  *recordedFailures
	hub     *rigHub
	log     *nudgeLog
	env     graphhistory.Environment
	other   graphhistory.Environment
}

// newWatchRig builds the rig. A rig that is manual has no pump goroutine: the test calls step.
func newWatchRig(t testing.TB, manual bool) *watchRig {
	t.Helper()
	return newWatchRigWith(t, manual, nil)
}

// newWatchRigWith is the rig of a hub that follows the sources of what the history does not record through ticks, when it has any.
func newWatchRigWith(t testing.TB, manual bool, ticks Ticks) *watchRig {
	t.Helper()
	ctx := context.Background()
	ref := graphhistorytest.NewReference()
	env, err := ref.EnsureEnvironment(ctx, graphhistory.EnvironmentSpec{
		Fingerprints: []graphhistory.Fingerprint{{Scheme: "test.target", Value: "env-one", Strong: true, Exclusive: false}}, DisplayName: "one",
	})
	require.NoError(t, err)
	other, err := ref.EnsureEnvironment(ctx, graphhistory.EnvironmentSpec{
		Fingerprints: []graphhistory.Fingerprint{{Scheme: "test.target", Value: "env-two", Strong: true, Exclusive: false}}, DisplayName: "two",
	})
	require.NoError(t, err)
	clock := newFakeClock()
	r := &watchRig{
		t: t, ref: ref, clock: clock, sources: newScriptedSources(), gate: &scriptedGate{}, failed: &recordedFailures{}, log: newNudgeLog(clock), env: env, other: other,
	}
	r.reader = &feedReader{Reader: ref, counts: make(map[string]int)}
	r.sources.set(accesstest.Observing(rigPlugin, rigConnection, env, "pods", "nodes"))
	r.sources.set(accesstest.Observing(rigOther, rigOtherConn, other, "nodes"))
	hub, upkeep := New(Config{
		Reader: r.reader, Policy: access.New(r.sources), Admit: func(context.Context, string, access.Location) error { return nil }, Gate: r.gate,
		Depth: func() int { return 2 }, Report: r.failed, Clock: clock, Nudge: r.log.add, Ticks: ticks,
	})
	if ticks != nil {
		r.windows = accesstest.NewWindows()
		hub.policy = access.New(r.sources, access.WithWindows(r.windows), access.WithHostWindows(stateHostWindow{native: r.windows.Principal()}))
		hub.wholePopulation = func(context.Context, string, access.Location) bool { return true }
	}
	r.hub = &rigHub{Hub: hub, Upkeep: upkeep}
	r.hub.watches.manual = manual
	if manual {
		r.log.settle = r.hub.watches.senders.Wait
	}
	ref.SetEventHandler(r.hub.Committed)
	t.Cleanup(func() {
		r.hub.Close()
		require.NoError(t, ref.Close(ctx))
	})
	return r
}

func (r *watchRig) pods() graphhistory.Population {
	return graphhistory.Population{Environment: r.env, Type: "pods", Scope: ""}
}

func (r *watchRig) nodes() graphhistory.Population {
	return graphhistory.Population{Environment: r.env, Type: "nodes", Scope: ""}
}

func (r *watchRig) foreignNodes() graphhistory.Population {
	return graphhistory.Population{Environment: r.other, Type: "nodes", Scope: ""}
}

// scopeOf issues the scope of a caller of a kind: the plugin of a plugin, the session of an agent.
func scopeOf(kind invocation.Kind, plugin string) *invocation.Scope {
	switch kind {
	case invocation.KindPlugin:
		return invocation.ForPlugin(plugin)
	case invocation.KindAgent:
		return invocation.ForAgent(plugin)
	case invocation.KindHost, invocation.KindWindow, invocation.KindPluginUI:
	case invocation.KindAutomation:
		panic("an automation is made by its grant: see watchRig.automation")
	}
	return invocation.NewScope(kind)
}

// principal makes a caller of a kind with its own call context, as the boundary admits it.
func (r *watchRig) principal(kind invocation.Kind, plugin string) (invocation.Principal, context.Context) {
	r.t.Helper()
	return r.admitted(scopeOf(kind, plugin))
}

// automation makes the caller that the standing grant of one connection starts, with its own call context.
func (r *watchRig) automation(id, plugin, connection string) (invocation.Principal, context.Context) {
	r.t.Helper()
	return r.admitted(invocation.ForAutomation(invocation.NewGrantHandle(id, plugin, connection)))
}

// admitted gives the principal of a scope the call context that the boundary admits it with.
func (r *watchRig) admitted(scope *invocation.Scope) (invocation.Principal, context.Context) {
	r.t.Helper()
	allowAll := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
	ctx, err := invocation.NewBoundary(allowAll).Admit(linkContext(r.t.Context(), scope), OperationWatch, invocation.Target{
		Provider: rigPlugin, Connection: rigConnection, ResourceType: "", Object: "", Action: "", Scope: nil,
	})
	require.NoError(r.t, err)
	return scope.Principal(), ctx
}

func (r *watchRig) window() (invocation.Principal, context.Context) {
	if r.windows != nil {
		transport := r.windows.Authenticate(r.t.Context())
		_, scope, err := r.windows.AdmitCaller(transport)
		require.NoError(r.t, err)
		ctx, err := invocation.NewBoundary(nil).Admit(scope.Context(transport), OperationWatch, invocation.Target{})
		require.NoError(r.t, err)
		return scope.Principal(), ctx
	}
	return r.principal(invocation.KindWindow, "")
}

// listPods lists the pods of a namespace, completely, to the reference.
func (r *watchRig) listPods(names ...string) {
	r.t.Helper()
	upserts := make([]graphhistory.Upsert, len(names))
	for i, name := range names {
		upserts[i] = upsertOf(namespaceDefault, name, "1", "uid-"+name)
	}
	require.NoError(r.t, r.ref.BeginSnapshot(r.pods()))
	require.NoError(r.t, r.ref.SnapshotPart(r.pods(), upserts))
	require.NoError(r.t, r.ref.EndSnapshot(r.pods(), true))
}

// updatePod gives a pod a new revision.
func (r *watchRig) updatePod(name, revision string) {
	r.t.Helper()
	r.ref.Pass()
	require.NoError(r.t, r.ref.Update(r.pods(), []graphhistory.Upsert{upsertOf(namespaceDefault, name, revision, "uid-"+name)}, nil))
}

// settle waits until the history has told the hub of every commit it announced.
func (r *watchRig) settle() {
	r.t.Helper()
	require.True(r.t, r.ref.Drain(time.Minute), "the history told the hub of every commit")
}

// step lets the pump do what is due, for a rig that has no pump of its own, and tells the nudges it handed on: a nudge is told by a goroutine of its owner's, and the log stamps it
// with the time of the clock when it is told, which is the time of the step because the test does not move the clock meanwhile. The reaches that the turn started to compute are
// computed by workers off the pump: the step waits for them and takes another turn, which applies them, until nothing is computed or waits.
func (r *watchRig) step() {
	r.t.Helper()
	registry := r.hub.watches
	for {
		registry.step(context.Background())
		registry.workers.Wait()
		registry.mu.Lock()
		// Every worker returns an answer, including on failure. A dirty entry alone may be waiting for its retry time.
		again := len(registry.reached) > 0
		registry.mu.Unlock()
		if !again {
			break
		}
	}
	r.log.flush()
}

// advance moves the clock, and lets the pump do what is due.
func (r *watchRig) advance(d time.Duration) {
	r.t.Helper()
	r.clock.Advance(d)
	r.step()
}

// positionOfCursor opens a cursor of a watch: two cursors of one position are not the same text, as each is sealed with a nonce of its own.
func (r *watchRig) positionOfCursor(principal invocation.Principal, watched Watch, cursor string) watchPosition {
	r.t.Helper()
	r.hub.watches.mu.Lock()
	w := r.hub.watches.tokens[watched.Token]
	changes, targets := &w.entry.changes, w.entry.targets
	r.hub.watches.mu.Unlock()
	position, err := r.hub.watchCall(principal, changes, targets).openPosition(cursor)
	require.NoError(r.t, err)
	return position
}

// cursorAfter makes the cursor of a window that begins after an instant, for a watch and the reach it was taken under.
func (r *watchRig) cursorAfter(principal invocation.Principal, watched Watch, after graphhistory.Instant) string {
	r.t.Helper()
	r.hub.watches.mu.Lock()
	w := r.hub.watches.tokens[watched.Token]
	changes, targets, base := &w.entry.changes, w.entry.targets, w.base
	r.hub.watches.mu.Unlock()
	position := positionAfter(after, base)
	return r.hub.watchCall(principal, changes, targets).sealPosition(&position)
}

// watchConnection takes a watch of the connection of the rig. The tests name a caller by its principal and its call context, in that order.
//
//nolint:revive // The principal and the context of a caller go together, as every test names them.
func (r *watchRig) watchConnection(principal invocation.Principal, ctx context.Context, load string) Watch {
	r.t.Helper()
	watched, err := r.hub.Watch(ctx, principal, WatchRequest{
		Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: nil}}, Root: nil}, State: nil,
		Notify: true, Load: load, Replaces: "", Cursor: "",
	}, DetailTrimmed)
	require.NoError(r.t, err)
	return watched
}

// next reads a watch without waiting.
//
//nolint:revive // The principal and the context of a caller go together, as every test names them.
func (r *watchRig) next(principal invocation.Principal, ctx context.Context, watched Watch, cursor string) Delta {
	r.t.Helper()
	delta, err := r.hub.Next(ctx, principal, watched.Token, cursor, 0, DetailFull)
	require.NoError(r.t, err)
	return delta
}

// changedNames lists the names of the resources that a delta says changed, in order, with the kind of each change.
func changedNames(delta Delta) []string {
	names := make([]string, 0, len(delta.Nodes))
	for _, change := range delta.Nodes {
		names = append(names, fmt.Sprintf("%s %s", change.Kind, change.Resource.Reference.Address.ID))
	}
	return names
}

// jsonOf is what a window would be sent.
func jsonOf(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	require.NoError(t, err)
	return string(encoded)
}

// invariants checks the registry against what it promises: every list agrees with every other, and every bound holds. A test calls it after what it does.
func (r *registry) invariants() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if got := int(r.listening.Load()); got != len(r.tokens) {
		return fmt.Errorf("listening %d but %d tokens", got, len(r.tokens))
	}
	if err := r.ownersInvariantLocked(); err != nil {
		return err
	}
	if err := r.agentsInvariantLocked(); err != nil {
		return err
	}
	if err := r.entriesInvariantLocked(); err != nil {
		return err
	}
	if len(r.retired) > MaxRetiredOwners {
		return fmt.Errorf("a list is over its bound: %d retired", len(r.retired))
	}
	if err := r.budgetsInvariantLocked(); err != nil {
		return err
	}
	if err := r.outboxInvariantLocked(); err != nil {
		return err
	}
	for _, w := range r.stateAll {
		if !w.live || w.state == nil || !w.state.global {
			return errors.New("a global state watch is not held")
		}
	}
	return nil
}

// budgetsInvariantLocked checks the count of the watches of each kind against the watches that are held and against the budget of the kind.
func (r *registry) budgetsInvariantLocked() error {
	counted := make(map[invocation.Kind]int)
	for _, w := range r.tokens {
		counted[w.principal.Kind()]++
	}
	for kind, held := range r.held {
		if held != counted[kind] {
			return fmt.Errorf("%d watches of the kind %s are counted, but %d are held", held, kind, counted[kind])
		}
		if held > WatchBudget(kind) {
			return fmt.Errorf("%d watches of the kind %s, over the budget of %d", held, kind, WatchBudget(kind))
		}
	}
	return nil
}

// ownersInvariantLocked checks the watches of each owner against its limit and against the tokens.
func (r *registry) ownersInvariantLocked() error {
	counted := 0
	for owner, held := range r.owners {
		counted += len(held.watches)
		if len(held.watches) == 0 {
			return fmt.Errorf("owner %s has an empty list", owner)
		}
		if limit := WatchLimit(held.watches[0].principal.Kind()); len(held.watches) > limit {
			return fmt.Errorf("owner %s holds %d watches, over %d", owner, len(held.watches), limit)
		}
		for _, w := range held.watches {
			if !w.live || r.tokens[w.token] != w || w.owner != owner {
				return fmt.Errorf("watch %s of owner %s is not held", w.token, owner)
			}
		}
	}
	if counted != len(r.tokens) {
		return fmt.Errorf("%d watches listed by owners but %d tokens", counted, len(r.tokens))
	}
	return nil
}

// agentsInvariantLocked checks the records of the sessions of agents: a session has one while it holds watches or reservations (an owner record) or a wait, and has none when it holds nothing.
func (r *registry) agentsInvariantLocked() error {
	for holder, session := range r.agents {
		if r.owners[holder] == nil && session.waits == 0 {
			return fmt.Errorf("session %s has a record and holds nothing", holder)
		}
	}
	for owner, held := range r.owners {
		if len(held.watches) > 0 && held.watches[0].principal.Kind() == invocation.KindAgent && r.agents[owner] == nil {
			return fmt.Errorf("session %s holds watches and has no record", owner)
		}
	}
	return nil
}

// outboxInvariantLocked checks what waits to be told: one nudge for each token of each owner, the tokens listed once, and the count of the ends of watches of each owner, which is
// within its bound.
func (r *registry) outboxInvariantLocked() error {
	for owner, box := range r.outboxes {
		ended := 0
		if len(box.tokens) != len(box.nudges) {
			return fmt.Errorf("owner %s lists %d tokens for %d nudges", owner, len(box.tokens), len(box.nudges))
		}
		if !box.sending {
			return fmt.Errorf("owner %s has nudges waiting and nobody to tell them", owner)
		}
		for _, token := range box.tokens {
			nudge, found := box.nudges[token]
			if !found || nudge.Token != token {
				return fmt.Errorf("owner %s lists a token that has no nudge", owner)
			}
			if nudge.Ended != "" {
				ended++
			}
		}
		if ended != box.ended || ended > maxEndedPending {
			return fmt.Errorf("owner %s has %d ended watches waiting to be told, and counts %d", owner, ended, box.ended)
		}
	}
	return nil
}

// entriesInvariantLocked checks the entries against the index, and the index against the entries.
func (r *registry) entriesInvariantLocked() error {
	for key, e := range r.entries {
		if err := r.entryInvariantLocked(key, e); err != nil {
			return err
		}
	}
	if err := r.typesInvariantLocked(); err != nil {
		return err
	}
	for environment, list := range r.envs {
		if slices.ContainsFunc(list, func(e *entry) bool { return !e.live || !readsEnvironment(e, environment) }) {
			return fmt.Errorf("environment %s holds an entry that does not read it", environment)
		}
	}
	for key, index := range r.conns {
		if len(index.entries) == 0 && len(index.state) == 0 {
			return fmt.Errorf("connection %v has an empty index", key)
		}
		if slices.ContainsFunc(index.entries, func(e *entry) bool { return !e.live }) {
			return fmt.Errorf("connection %v holds an entry that is gone", key)
		}
	}
	if slices.ContainsFunc(r.every, func(e *entry) bool { return !e.live || len(e.targets) != 0 }) {
		return errors.New("the entries that name no connection hold one that does")
	}
	following := 0
	for _, e := range r.entries {
		if e.linking {
			following++
			if !slices.Contains(r.linking, e) {
				return errors.New("an entry that follows links is not on the list of them")
			}
		}
	}
	if len(r.linking) != following || int(r.linkers.Load()) != following {
		return fmt.Errorf("%d entries follow links, the list holds %d and the count says %d", following, len(r.linking), r.linkers.Load())
	}
	return nil
}

// typesInvariantLocked checks that the index of populations holds only live entries that read what it holds them by.
func (r *registry) typesInvariantLocked() error {
	for key, index := range r.types {
		for _, list := range append([][]*entry{index.every}, mapsValues(index.scoped)...) {
			if slices.ContainsFunc(list, func(e *entry) bool { return !e.live || !readsType(e, key) }) {
				return fmt.Errorf("index %v holds an entry that does not read it", key)
			}
		}
	}
	return nil
}

func readsType(e *entry, key typeKey) bool {
	return slices.ContainsFunc(e.reach.Allow(), func(p graphhistory.Population) bool { return p.Environment == key.environment && p.Type == key.typ })
}

func readsEnvironment(e *entry, environment graphhistory.Environment) bool {
	return slices.ContainsFunc(e.reach.Allow(), func(p graphhistory.Population) bool { return p.Environment == environment })
}

// entryInvariantLocked checks one entry: that it is held, that its watches are, and that the index holds it by every population of its reach.
func (r *registry) entryInvariantLocked(key string, e *entry) error {
	if !e.live || e.key != key || len(e.watches) == 0 {
		return fmt.Errorf("entry is not held: live %v, watches %d", e.live, len(e.watches))
	}
	if slices.ContainsFunc(e.watches, func(w *watch) bool { return !w.live || w.entry != e || r.tokens[w.token] != w }) {
		return errors.New("a watch of an entry is not held")
	}
	if len(e.linkMarks) > access.MaxConnections+1 || (len(e.linkMarks) > 0) != slices.Contains(r.linkPending, e) {
		return fmt.Errorf("an entry holds %d changes of the live index, and is pending: %v", len(e.linkMarks), slices.Contains(r.linkPending, e))
	}
	for _, population := range e.reach.Allow() {
		index := r.types[typeKey{environment: population.Environment, typ: population.Type}]
		if index == nil {
			return fmt.Errorf("population %v is not in the index", population)
		}
		held := index.every
		if population.Scope != "" {
			held = index.scoped[population.Scope]
		}
		if !slices.Contains(held, e) || !slices.Contains(r.envs[population.Environment], e) {
			return fmt.Errorf("entry is not indexed by %v", population)
		}
	}
	return nil
}

func mapsValues[K comparable, V any](m map[K]V) []V {
	values := make([]V, 0, len(m))
	for _, value := range m {
		values = append(values, value)
	}
	return values
}
