package hostgraph_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/hostgraph"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// guard is how long a test waits for something the host does before it fails. It decides no outcome: every wait below ends on an event, and this ends a test that no
// event will end.
const guard = time.Minute

// call is one frame the host queued, as the sink was given it.
type call struct {
	kind       string
	population graphhistory.Population
	complete   bool
	reason     graphhistory.ResetReason
	upserts    []graphhistory.Upsert
	spec       graphhistory.EnvironmentSpec
}

// recordingSink is the reference history that says what it was given, and fails what a test tells it to.
type recordingSink struct {
	*graphhistorytest.Reference
	mu    sync.Mutex
	calls []call
	// events receives the frames that end a listing or an observation, so that a test waits for the host and never for a clock.
	events chan call
	fail   func(kind string) error
	// flush, when set, stands for the wait of a history for everything it holds to be written.
	flush func(ctx context.Context) error
}

func (s *recordingSink) Flush(ctx context.Context) error {
	s.mu.Lock()
	flush := s.flush
	s.mu.Unlock()
	if flush != nil {
		return flush(ctx)
	}
	return s.Reference.Flush(ctx)
}

func newRecordingSink() *recordingSink {
	return &recordingSink{Reference: graphhistorytest.NewReference(), events: make(chan call, 256)}
}

func (s *recordingSink) note(c call) error {
	s.mu.Lock()
	s.calls = append(s.calls, c)
	fail := s.fail
	s.mu.Unlock()
	if fail != nil {
		return fail(c.kind)
	}
	return nil
}

// emit says that a frame that ends a listing or an observation was given and has been taken, so that what a test reads after it is what the history holds.
func (s *recordingSink) emit(c call) {
	s.events <- c
}

func (s *recordingSink) EnsureEnvironment(ctx context.Context, spec graphhistory.EnvironmentSpec) (graphhistory.Environment, error) {
	if err := s.note(call{kind: "ensure", spec: spec}); err != nil {
		return "", err
	}
	return s.Reference.EnsureEnvironment(ctx, spec)
}

// errDropped is what a test fails a frame with that the sink takes and never applies, as a history does that only queues a frame and refuses it later.
var errDropped = errors.New("taken and not applied")

func taken(err error) error {
	if errors.Is(err, errDropped) {
		return nil
	}
	return err
}

func (s *recordingSink) BeginSnapshot(population graphhistory.Population) error {
	if err := s.note(call{kind: "begin", population: population}); err != nil {
		return taken(err)
	}
	return s.Reference.BeginSnapshot(population)
}

func (s *recordingSink) SnapshotPart(population graphhistory.Population, upserts []graphhistory.Upsert) error {
	// The sink owns what it is given, and may repair it in place: the test keeps its own copy of what it was told.
	told := slices.Clone(upserts)
	for i := range told {
		told[i].Keys = slices.Clone(told[i].Keys)
	}
	if err := s.note(call{kind: "part", population: population, upserts: told}); err != nil {
		return taken(err)
	}
	return s.Reference.SnapshotPart(population, upserts)
}

func (s *recordingSink) EndSnapshot(population graphhistory.Population, complete bool) error {
	told := call{kind: "end", population: population, complete: complete}
	defer s.emit(told)
	if err := s.note(told); err != nil {
		return taken(err)
	}
	return s.Reference.EndSnapshot(population, complete)
}

func (s *recordingSink) Reset(population graphhistory.Population, reason graphhistory.ResetReason) error {
	told := call{kind: "reset", population: population, reason: reason}
	defer s.emit(told)
	if err := s.note(told); err != nil {
		return err
	}
	return s.Reference.Reset(population, reason)
}

func (s *recordingSink) of(kind string) []call {
	s.mu.Lock()
	defer s.mu.Unlock()
	var found []call
	for _, c := range s.calls {
		if c.kind == kind {
			found = append(found, c)
		}
	}
	return found
}

func (s *recordingSink) told() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

// next waits for the next frame that ends a listing or an observation.
func (s *recordingSink) next(t *testing.T) call {
	t.Helper()
	select {
	case c := <-s.events:
		return c
	case <-time.After(guard):
		require.FailNow(t, "the host queued no frame that ends a listing or an observation")
		return call{}
	}
}

// gate is what the host says of the history around the writers: the switches the test sets, the waits the host starts, and the calls it made. Each call that a test needs
// to wait for sends a value, so that the test waits for the host.
type gate struct {
	mu       sync.Mutex
	active   bool
	clearing bool
	capErr   error
	capped   []graphhistory.Environment
	failed   []error
	waits    []time.Duration
	waiting  []chan time.Time
	passes   chan struct{}
	asked    chan struct{}
	started  chan struct{}
	ended    chan struct{}
	// observing receives each time the host says that what it observes changed. now is the clock of the host, which a test moves. history is what the host reads back what an earlier
	// run left through.
	observing chan struct{}
	// keysChanged counts the times the host said that its nodes hold other keys.
	keysChanged atomic.Int32
	now         time.Time
	history     finder
	// reading runs inside each call that reads back what the history holds, with no lock held.
	reading func()
}

// Holds reads one population back through the read of the history, as the ingest does.
func (g *gate) Holds(ctx context.Context, population graphhistory.Population, fence graphhistory.Instant) (bool, bool, error) {
	if g.history == nil {
		return true, false, nil
	}
	result, err := g.history.Find(ctx, graphhistory.FindQuery{
		Environment: population.Environment, Type: population.Type, Scope: population.Scope, Limit: 1, Allow: []graphhistory.Population{population},
	})
	if err != nil {
		return false, false, err
	}
	settled, err := result.Settled.Micros()
	if err != nil {
		return false, false, err
	}
	at, err := fence.Micros()
	return settled >= at, len(result.Matches) > 0, err
}

// finder is the read of the history that the host reads back what an earlier run left through.
type finder interface {
	Find(ctx context.Context, query graphhistory.FindQuery) (graphhistory.FindResult, error)
}

func newGate() *gate {
	return &gate{
		active: true, passes: make(chan struct{}, 256), asked: make(chan struct{}, 256), started: make(chan struct{}, 256), ended: make(chan struct{}, 256),
		observing: make(chan struct{}, 256), now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC),
	}
}

func (g *gate) Now() time.Time {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.now
}

// advance moves the clock of the host.
func (g *gate) advance(by time.Duration) {
	g.mu.Lock()
	g.now = g.now.Add(by)
	g.mu.Unlock()
}

func (g *gate) Observing() { g.observing <- struct{}{} }

func (g *gate) KeysChanged() { g.keysChanged.Add(1) }

// Live reads the scopes of a type that the history holds a live resource of, as the ingest does: through the read of the history, a page at a time.
func (g *gate) Live(ctx context.Context, environment graphhistory.Environment, typ string) ([]string, error) {
	g.mu.Lock()
	reading := g.reading
	g.mu.Unlock()
	if reading != nil {
		reading()
	}
	if g.history == nil {
		return nil, nil
	}
	query := graphhistory.FindQuery{
		Environment: environment, Type: typ, Limit: graphhistory.MaxFindResults,
		Allow: []graphhistory.Population{{Environment: environment, Type: typ, Scope: ""}},
	}
	var scopes []string
	for {
		result, err := g.history.Find(ctx, query)
		if errors.Is(err, graphhistory.ErrNotFound) {
			return scopes, nil
		}
		if err != nil {
			return nil, err
		}
		for _, match := range result.Matches {
			scopes = append(scopes, match.Ref.Scope)
		}
		if result.Next == "" {
			return scopes, nil
		}
		query.Cursor = result.Next
	}
}

func (g *gate) Active() bool {
	g.passes <- struct{}{}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.active
}

func (g *gate) Clearing(graphhistory.Environment) bool {
	g.mu.Lock()
	clearing := g.clearing
	g.mu.Unlock()
	g.asked <- struct{}{}
	return clearing
}

func (g *gate) Capped(_ context.Context, environment graphhistory.Environment) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.capped = append(g.capped, environment)
	err := g.capErr
	g.capErr = nil
	return err
}

// failCap makes the history answer err to the next cap it is given: the history does not hold the environment while it is being cleared.
func (g *gate) failCap(err error) {
	g.mu.Lock()
	g.capErr = err
	g.mu.Unlock()
}

func (g *gate) After(delay time.Duration) <-chan time.Time {
	g.mu.Lock()
	wait := make(chan time.Time, 1)
	g.waits, g.waiting = append(g.waits, delay), append(g.waiting, wait)
	g.mu.Unlock()
	g.started <- struct{}{}
	return wait
}

func (g *gate) Failed(err error) {
	g.mu.Lock()
	g.failed = append(g.failed, err)
	g.mu.Unlock()
	g.ended <- struct{}{}
}

func (g *gate) set(active, clearing bool) {
	g.mu.Lock()
	g.active, g.clearing = active, clearing
	g.mu.Unlock()
}

// fire ends every wait the host started.
func (g *gate) fire() {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, wait := range g.waiting {
		wait <- time.Time{}
	}
	g.waiting = nil
}

func (g *gate) delays() []time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.waits)
}

func (g *gate) environments() []graphhistory.Environment {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.capped)
}

func receive(t *testing.T, events <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-events:
	case <-time.After(guard):
		require.FailNow(t, "the host did not "+what)
	}
}

// pass waits for a pass of the host to begin: the one before it has ended.
func (g *gate) pass(t *testing.T) { receive(t, g.passes, "begin a pass") }

// clearingAsked waits for a pass of the host to ask whether the history is being cleared, which it asks before it writes anything.
func (g *gate) clearingAsked(t *testing.T) {
	receive(t, g.asked, "ask whether the history is being cleared")
}

// waitStarted waits for the host to start a wait before it tries again.
func (g *gate) waitStarted(t *testing.T) { receive(t, g.started, "start a wait") }

// testWriter is a writer the test fills.
type testWriter struct {
	name        string
	sensitivity hostgraph.Sensitivity
	mu          sync.Mutex
	listings    []hostgraph.Listing
	err         error
	topics      []string
	remembered  [][]string
}

// asked lists the topics the host asked the writer for, in order.
func (w *testWriter) asked() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.topics)
}

func (w *testWriter) Name() string                       { return w.name }
func (w *testWriter) Sensitivity() hostgraph.Sensitivity { return w.sensitivity }

// Remembers notes what the host said the history held from the runs before.
func (w *testWriter) Remembers(scopes []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.remembered = append(w.remembered, slices.Clone(scopes))
}

func (w *testWriter) Lists(_ context.Context, topic string) ([]hostgraph.Listing, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.topics = append(w.topics, topic)
	if w.err != nil {
		return nil, w.err
	}
	// The host takes the members over, so what it is given is a copy.
	listings := make([]hostgraph.Listing, len(w.listings))
	for i, listing := range w.listings {
		listings[i] = hostgraph.Listing{Scope: listing.Scope, Members: slices.Clone(listing.Members), Fate: listing.Fate, Owner: listing.Owner}
	}
	return listings, nil
}

func (w *testWriter) set(listings ...hostgraph.Listing) {
	w.mu.Lock()
	w.listings, w.err = listings, nil
	w.mu.Unlock()
}

func (w *testWriter) failWith(err error) {
	w.mu.Lock()
	w.err = err
	w.mu.Unlock()
}

func gadget(name string) graphhistory.Upsert {
	return graphhistory.Upsert{Name: name, Labels: map[string]string{"colour": "red"}, Attributes: []byte(`{"size":3}`)}
}

func scopeOf(plugin string) string {
	return graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: "plugin", Value: plugin}})
}

// rig is a host over the reference history, running.
type rig struct {
	sink   *recordingSink
	gate   *gate
	host   *hostgraph.Host
	writer *testWriter
	cancel context.CancelFunc
	done   chan struct{}
}

func newRig(t *testing.T, sensitivity hostgraph.Sensitivity) *rig {
	t.Helper()
	sink, gate := newRecordingSink(), newGate()
	own := &testWriter{name: "omniview/gadget", sensitivity: sensitivity}
	host, err := hostgraph.New(sink, gate, logging.NewNop(), own)
	require.NoError(t, err)
	return &rig{sink: sink, gate: gate, host: host, writer: own, cancel: func() {}, done: make(chan struct{})}
}

// start runs the host, and returns when it has begun its first pass.
func (r *rig) start(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	go func() {
		defer close(r.done)
		r.host.Run(ctx)
	}()
	t.Cleanup(r.stop)
	r.gate.pass(t)
}

// stop ends the host, and returns when it has reset what it wrote.
func (r *rig) stop() {
	r.cancel()
	<-r.done
}

// settle returns when the host is idle: it has ended the pass it was in and waits to be woken. A request to stop what it wrote into an environment that is not its own
// is served by the host only between two passes, and changes nothing. It may be served before a wake that waits beside it, so the host is asked until none waits.
func (r *rig) settle() {
	for {
		woken := r.host.Woken()
		r.host.Stop(context.Background(), "an environment that is not the host's")
		if !woken && !r.host.Woken() {
			return
		}
	}
}

// names lists the names of the resources of a population that are live in the history now.
func (r *rig) names(t *testing.T, scope string) []string {
	t.Helper()
	environment := r.host.Environment()
	require.NotEmpty(t, environment, "the host has named no environment")
	result, err := r.sink.Find(context.Background(), graphhistory.FindQuery{
		Environment: environment, Type: "omniview/gadget", Scope: scope,
		Allow: []graphhistory.Population{{Environment: environment, Type: "omniview/gadget", Scope: scope}},
	})
	require.NoError(t, err)
	names := make([]string, 0, len(result.Matches))
	for _, match := range result.Matches {
		names = append(names, match.Ref.Name)
	}
	return names
}

// whileEnding runs ask once, inside the next call that ends a snapshot: after the listing is queued and before the host has noted that it was.
func (s *recordingSink) whileEnding(ask func()) {
	var once sync.Once
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fail = func(kind string) error {
		if kind == "end" {
			once.Do(ask)
		}
		return nil
	}
}

// What the history asks while a listing is being written is asked of that listing too: the host writes it again.
func TestHostWriterListsAgainWhatTheHistoryAsksForWhileTheListingIsBeingWritten(t *testing.T) {
	acme := scopeOf("acme")
	for name, ask := range map[string]func(*rig){
		"the population": func(r *rig) {
			r.host.Relist(graphhistory.Population{Environment: r.host.Environment(), Type: "omniview/gadget", Scope: acme})
		},
		"the whole type": func(r *rig) {
			r.host.Relist(graphhistory.Population{Environment: r.host.Environment(), Type: "omniview/gadget", Scope: ""})
		},
		"a forgotten environment": func(r *rig) { r.host.Forget() },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, hostgraph.Recorded)
			r.writer.set(hostgraph.Listing{Scope: acme, Members: []graphhistory.Upsert{gadget("one")}})
			r.sink.whileEnding(func() { ask(r) })
			r.start(t)
			r.sink.next(t)

			assert.Equal(t, "end", r.sink.next(t).kind)
			r.settle()
			_, observed := r.host.Observed()
			assert.Len(t, observed, 1)
		})
	}
}

// A closing that the history asks for again while it is being written is still owed.
func TestHostWriterClosesAgainWhatTheHistoryAsksForWhileTheClosingIsBeingWritten(t *testing.T) {
	acme := scopeOf("acme")
	r := newRig(t, hostgraph.Recorded)
	r.writer.set(hostgraph.Listing{Scope: acme, Members: []graphhistory.Upsert{gadget("one")}})
	r.start(t)
	listed := r.sink.next(t)
	r.settle()

	r.sink.whileEnding(func() {
		r.writer.set()
		r.host.Relist(listed.population)
	})
	r.writer.set(hostgraph.Listing{Scope: acme, Fate: hostgraph.Ended})
	r.host.Wake()
	assert.Equal(t, "end", r.sink.next(t).kind)
	assert.Equal(t, "reset", r.sink.next(t).kind)

	assert.Equal(t, listed, r.sink.next(t), "the closing is written again")
}

// atEnd runs run inside the nth call that ends a snapshot from now on: after that listing is queued and before the host has noted that it was.
func (s *recordingSink) atEnd(nth int, run func()) {
	var ends int
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fail = func(kind string) error {
		if kind == "end" {
			if ends++; ends == nth {
				run()
			}
		}
		return nil
	}
}

// written waits for the next n frames that end a listing.
func (r *rig) written(t *testing.T, n int) {
	t.Helper()
	for n > 0 {
		if r.sink.next(t).kind == "end" {
			n--
		}
	}
}

// heldBack waits until the host starts a wait, and fails if it writes another listing first.
func (r *rig) heldBack(t *testing.T) {
	t.Helper()
	for {
		select {
		case <-r.gate.started:
			return
		case c := <-r.sink.events:
			require.NotEqual(t, "end", c.kind, "written again at once")
		case <-time.After(guard):
			require.FailNow(t, "the host neither waited nor wrote")
		}
	}
}

// fireUntilWritten ends every wait the host has started and starts, until it writes a listing.
func (r *rig) fireUntilWritten(t *testing.T) {
	t.Helper()
	for {
		r.gate.fire()
		select {
		case <-r.gate.started:
		case c := <-r.sink.events:
			if c.kind == "end" {
				return
			}
		case <-time.After(guard):
			require.FailNow(t, "the host wrote nothing when its wait ended")
		}
	}
}

// A closing that is owed comes before what replaces it, whenever the history asks for the population: what is listed again is never closed after it is written.
func TestHostClosesWhatItOwesBeforeItPublishesWhatReplacesIt(t *testing.T) {
	acme := scopeOf("acme")
	for name, nth := range map[string]int{"asked while the owed closing is written": 1, "asked while the replacement is written": 2} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, hostgraph.Recorded)
			r.writer.set(hostgraph.Listing{Scope: acme, Members: []graphhistory.Upsert{gadget("one")}})
			r.start(t)
			r.written(t, 1)
			r.settle()

			var once sync.Once
			r.sink.fail = func(kind string) error {
				var err error
				if kind == "begin" {
					once.Do(func() { err = graphhistory.ErrRelist })
				}
				return err
			}
			r.writer.set(hostgraph.Listing{Scope: acme, Fate: hostgraph.Ended})
			r.host.Wake()
			r.gate.waitStarted(t)

			// The scope comes back while its closing is still owed.
			r.writer.set(hostgraph.Listing{Scope: acme, Members: []graphhistory.Upsert{gadget("two")}})
			population := listedPopulation(r)
			r.sink.atEnd(nth, func() { r.host.Relist(population) })
			r.gate.fire()
			r.written(t, 3)
			r.settle()

			assert.Equal(t, []string{"two"}, r.names(t, acme))
			_, observed := r.host.Observed()
			assert.Len(t, observed, 1)
		})
	}
}

// What a pass writes after the history forgot the environment is in no history: the pass ends there, and every population is written into the environment as it is named again.
func TestHostEndsThePassWhoseEnvironmentTheHistoryForgot(t *testing.T) {
	acme, other := scopeOf("acme"), scopeOf("other")
	for name, c := range map[string]struct{ nth, writes int }{"while the first listing is written": {1, 3}, "while the last is": {2, 4}} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, hostgraph.Recorded)
			r.writer.set(
				hostgraph.Listing{Scope: acme, Members: []graphhistory.Upsert{gadget("one")}},
				hostgraph.Listing{Scope: other, Members: []graphhistory.Upsert{gadget("two")}},
			)
			r.sink.atEnd(c.nth, func() { r.host.Forget() })
			r.start(t)
			r.written(t, c.writes)
			r.settle()

			var since []string
			r.sink.mu.Lock()
			for _, told := range r.sink.calls {
				switch told.kind {
				case "ensure":
					since = nil
				case "end":
					since = append(since, told.population.Scope)
				}
			}
			r.sink.mu.Unlock()
			assert.ElementsMatch(t, []string{acme, other}, since, "what is written since the environment was last named")
		})
	}
}

// A handle the history forgot while the host was still naming the environment is no handle: the environment is named again.
func TestHostNamesAgainTheEnvironmentTheHistoryForgotWhileItWasNamed(t *testing.T) {
	r := newRig(t, hostgraph.Recorded)
	r.writer.set(hostgraph.Listing{Scope: scopeOf("acme"), Members: []graphhistory.Upsert{gadget("one")}})
	var once sync.Once
	r.sink.fail = func(kind string) error {
		if kind == "ensure" {
			once.Do(r.host.Forget)
		}
		return nil
	}
	r.start(t)
	r.written(t, 1)
	r.settle()

	assert.Len(t, r.sink.of("ensure"), 2)
}

// Forgetting the environment while the host reads back what the history holds ends the pass before it takes what waits to be listed: the next one lists it.
func TestHostListsEverythingAfterTheHistoryForgotTheEnvironmentWhileItWasReadBack(t *testing.T) {
	r := newRig(t, hostgraph.Recorded)
	r.writer.set(hostgraph.Listing{Scope: scopeOf("acme"), Members: []graphhistory.Upsert{gadget("one")}})
	var once sync.Once
	r.gate.reading = func() { once.Do(r.host.Forget) }
	r.start(t)
	r.gate.pass(t)
	r.settle()

	assert.Len(t, r.sink.of("end"), 1)
}

// A request that may be taken up only after a wait holds its population back until it is taken up, though the wait ends while a pass runs: the population is written once.
func TestHostWritesOnceWhatItHeldBackWhenTheWaitEndsWhileAPassRuns(t *testing.T) {
	acme, other := scopeOf("acme"), scopeOf("other")
	r := newRig(t, hostgraph.Recorded)
	listings := func(member string) []hostgraph.Listing {
		return []hostgraph.Listing{
			{Scope: other, Members: []graphhistory.Upsert{gadget(member)}},
			{Scope: acme, Members: []graphhistory.Upsert{gadget("one")}},
		}
	}
	r.writer.set(listings("two")...)
	r.start(t)
	r.written(t, 2)
	r.settle()
	population := listedPopulation(r)
	r.host.Relist(population)
	r.written(t, 1)
	r.settle()
	r.host.Relist(population)
	r.settle()

	var once sync.Once
	r.sink.atEnd(1, func() { once.Do(func() { r.gate.advance(hostgraph.RetryAfter) }) })
	before := len(r.sink.of("end"))
	r.writer.set(listings("three")...)
	r.host.Wake()
	r.written(t, 2)
	r.settle()
	for len(r.gate.passes) > 0 {
		<-r.gate.passes
	}
	r.host.Wake()
	r.gate.pass(t)
	r.settle()

	var written []string
	for _, end := range r.sink.of("end")[before:] {
		written = append(written, end.population.Scope)
	}
	assert.Equal(t, []string{other, acme}, written)
}

// A closing that the history refuses after it took it, with the listing that replaced it, stays owed: what comes back under the name is another connection, and begins when the
// one before it has ended.
func TestHostClosesWhatCameBackBeforeItPublishesItWhenTheClosingWasNotApplied(t *testing.T) {
	for name, again := range map[string]func(t *testing.T, r *connectionRig){
		"the history asks": func(t *testing.T, r *connectionRig) {
			t.Helper()
			for len(r.gate.passes) > 0 {
				<-r.gate.passes
			}
			r.host.Relist(graphhistory.Population{Environment: r.host.Environment(), Type: hostgraph.ConnectionType, Scope: hostgraph.ConnectionScope("p1", "a")})
			r.gate.pass(t)
			r.settle()
		},
		"the history says nothing": func(t *testing.T, r *connectionRig) {
			t.Helper()
			require.NotEmpty(t, r.gate.delays(), "the host waits to try again")
			for len(r.gate.passes) > 0 {
				<-r.gate.passes
			}
			r.gate.fire()
			r.gate.pass(t)
			r.settle()
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newConnectionRig(t)
			r.installed.set("p1")
			listed := hostgraph.PluginConnections{Plugin: "p1", Connections: []hostgraph.Connection{{ID: "a", Name: "Alpha"}}}
			r.source.set(listed)
			r.start(t)
			r.written(t, 1)
			r.settle()

			r.sink.mu.Lock()
			r.sink.fail = func(kind string) error {
				if kind == "begin" || kind == "part" || kind == "end" {
					return errDropped
				}
				return nil
			}
			r.sink.mu.Unlock()
			// The plugin was uninstalled and installed again before the writer was told.
			r.source.set(hostgraph.PluginConnections{Plugin: "p1", Removed: true}, listed)
			for len(r.gate.passes) > 0 {
				<-r.gate.passes
			}
			r.host.WakeTopic("p1")
			r.gate.pass(t)
			r.settle()
			r.source.set(listed)

			r.sink.mu.Lock()
			r.sink.fail = nil
			r.sink.mu.Unlock()
			again(t, r)

			assert.Equal(t, []string{hostgraph.ConnectionScope("p1", "a") + " p1/a"}, r.live(t))
			assertEndedAndBeganAgain(t, r)
		})
	}
}

// assertEndedAndBeganAgain says that the history holds of the connection a of p1 one that ended and another, live, after it.
func assertEndedAndBeganAgain(t *testing.T, r *connectionRig) {
	t.Helper()
	environment := r.host.Environment()
	history, err := r.sink.History(context.Background(), graphhistory.HistoryQuery{
		Node:  graphhistory.Ref{Environment: environment, Type: hostgraph.ConnectionType, Scope: scope("p1", "a"), Name: "p1/a"},
		Allow: []graphhistory.Population{{Environment: environment, Type: hostgraph.ConnectionType}},
	})
	require.NoError(t, err)
	require.Len(t, history.Versions, 2, "the connection before it ended, and another began")
	assert.NotEmpty(t, history.Versions[1].To)
	assert.Empty(t, history.Versions[0].To)
}

// The writer of a history is shared, and may never have nothing left to write while other sources are busy: the host waits for none of that. It publishes what came back.
func TestHostDoesNotWaitForAHistoryThatIsNeverIdle(t *testing.T) {
	r := newConnectionRig(t)
	r.installed.set("p1")
	listed := hostgraph.PluginConnections{Plugin: "p1", Connections: []hostgraph.Connection{{ID: "a", Name: "Alpha"}}}
	r.source.set(listed)
	r.start(t)
	r.written(t, 1)
	r.settle()
	waited := make(chan struct{}, 16)
	r.sink.mu.Lock()
	r.sink.flush = func(ctx context.Context) error {
		waited <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}
	r.sink.mu.Unlock()

	r.source.set(hostgraph.PluginConnections{Plugin: "p1", Removed: true}, listed)
	r.host.WakeTopic("p1")

	for ended := 0; ended < 2; {
		select {
		case c := <-r.sink.events:
			if c.kind == "end" {
				ended++
			}
		case <-waited:
			require.FailNow(t, "the host waits for everything the history holds to be written")
		case <-time.After(guard):
			require.FailNow(t, "the host did not publish what came back")
		}
	}
	r.settle()
	assertEndedAndBeganAgain(t, r)
}

// A closing the history has not committed yet stays owed: the host goes on with everything else, does not write the closing again, and publishes what came back once the history
// says it committed it, or after a wait.
func TestHostPublishesWhatCameBackOnceTheHistoryAnsweredItsClosing(t *testing.T) {
	for name, test := range map[string]struct{ heldFromTheStart, told bool }{
		"the closing waits":                        {heldFromTheStart: false, told: false},
		"the listing before the closing waits too": {heldFromTheStart: true, told: false},
		"the history says that it committed":       {heldFromTheStart: false, told: true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newConnectionRig(t)
			r.installed.set("p1", "p2")
			listed := hostgraph.PluginConnections{Plugin: "p1", Connections: []hostgraph.Connection{{ID: "a", Name: "Alpha"}}}
			r.start(t)
			r.settle()
			population := graphhistory.Population{Environment: r.host.Environment(), Type: hostgraph.ConnectionType, Scope: scope("p1", "a")}
			var release func()
			if test.heldFromTheStart {
				release = r.sink.Hold(population)
			}
			r.source.set(listed)
			r.host.Wake()
			r.written(t, 1)
			r.settle()
			if !test.heldFromTheStart {
				release = r.sink.Hold(population)
			}

			other := hostgraph.PluginConnections{Plugin: "p2", Connections: []hostgraph.Connection{{ID: "b", Name: "Beta"}}}
			r.source.set(hostgraph.PluginConnections{Plugin: "p1", Removed: true}, listed, other)
			r.host.Wake()
			r.written(t, 2)
			r.settle()
			// The writer is told of a removal once.
			r.source.set(listed, other)
			if test.told {
				r.sink.SetEventHandler(r.host.Committed)
			}
			release()
			if !test.told {
				r.gate.fire()
			}
			r.written(t, 1)
			r.settle()

			var ended []string
			for _, c := range r.sink.of("end") {
				ended = append(ended, c.population.Scope)
			}
			assert.Equal(t, []string{scope("p1", "a"), scope("p1", "a"), scope("p2", "b"), scope("p1", "a")}, ended, "listed, closed once, and listed again after")
			assertEndedAndBeganAgain(t, r)
		})
	}
}

// A closing that stays owed holds back its own scope and no other.
func TestHostPublishesOtherScopesWhileAClosingIsOwed(t *testing.T) {
	acme, other := scopeOf("acme"), scopeOf("other")
	r := newRig(t, hostgraph.Recorded)
	r.writer.set(hostgraph.Listing{Scope: acme, Members: []graphhistory.Upsert{gadget("one")}})
	r.start(t)
	r.written(t, 1)
	r.settle()

	var asking atomic.Bool
	asking.Store(true)
	closing := listedPopulation(r)
	r.sink.mu.Lock()
	r.sink.fail = func(kind string) error {
		if kind == "end" && asking.Load() {
			r.host.Relist(closing)
		}
		return nil
	}
	r.sink.mu.Unlock()
	r.writer.set(hostgraph.Listing{Scope: acme, Fate: hostgraph.Ended})
	r.host.Wake()
	r.written(t, 2)
	r.settle()
	asking.Store(false)

	r.writer.set(hostgraph.Listing{Scope: other, Members: []graphhistory.Upsert{gadget("two")}})
	r.host.Wake()
	r.written(t, 1)
	r.settle()
	assert.Equal(t, []string{"two"}, r.names(t, other))
}

// A history that only queues a closing can refuse it later and ask for the population: the writer has forgotten the scope by then, and the host reads back what the history
// still holds.
func TestHostClosesAgainWhatTheHistoryRefusedAfterItTookTheClosing(t *testing.T) {
	for name, scope := range map[string]string{"asked for the population": hostgraph.ConnectionScope("p1", "a"), "asked for the whole type": ""} {
		t.Run(name, func(t *testing.T) {
			r := newConnectionRig(t)
			r.installed.set("p1")
			r.source.set(hostgraph.PluginConnections{Plugin: "p1", Connections: []hostgraph.Connection{{ID: "a", Name: "Alpha"}}})
			r.start(t)
			r.written(t, 1)
			r.settle()

			r.sink.mu.Lock()
			r.sink.fail = func(kind string) error {
				if kind == "begin" || kind == "part" || kind == "end" {
					return errDropped
				}
				return nil
			}
			r.sink.mu.Unlock()
			r.source.set(hostgraph.PluginConnections{Plugin: "p1"})
			r.host.WakeTopic("p1")
			r.written(t, 1)
			r.settle()
			require.Len(t, r.live(t), 1, "the closing was taken and not applied")

			r.sink.mu.Lock()
			r.sink.fail = nil
			r.sink.mu.Unlock()
			for len(r.gate.passes) > 0 {
				<-r.gate.passes
			}
			r.host.Relist(graphhistory.Population{Environment: r.host.Environment(), Type: hostgraph.ConnectionType, Scope: scope})
			r.gate.pass(t)
			r.settle()

			assert.Empty(t, r.live(t))
		})
	}
}

// What the history asks is answered at once, and the same again no sooner than a wait after it: a history that asks again for every write does not have the host write without end.
func TestHostWaitsBeforeItAnswersTheSameRequestAgain(t *testing.T) {
	acme := scopeOf("acme")
	ask := func(r *rig) {
		r.host.Relist(graphhistory.Population{Environment: r.host.Environment(), Type: "omniview/gadget", Scope: acme})
	}
	listing := hostgraph.Listing{Scope: acme, Members: []graphhistory.Upsert{gadget("one")}}
	whileWritten := func(t *testing.T, r *rig, asking *atomic.Bool) {
		t.Helper()
		r.sink.mu.Lock()
		r.sink.fail = func(kind string) error {
			if kind == "end" && asking.Load() {
				ask(r)
			}
			return nil
		}
		r.sink.mu.Unlock()
	}
	for name, run := range map[string]func(t *testing.T, r *rig, asking *atomic.Bool){
		"asked while each listing is written": func(t *testing.T, r *rig, asking *atomic.Bool) {
			t.Helper()
			whileWritten(t, r, asking)
			r.start(t)
			r.written(t, 2)
		},
		"asked while each closing is written": func(t *testing.T, r *rig, asking *atomic.Bool) {
			t.Helper()
			r.start(t)
			r.written(t, 1)
			r.settle()
			whileWritten(t, r, asking)
			r.writer.set(hostgraph.Listing{Scope: acme, Fate: hostgraph.Ended})
			r.host.Wake()
			r.written(t, 2)
		},
		"asked after each listing is written": func(t *testing.T, r *rig, _ *atomic.Bool) {
			t.Helper()
			r.start(t)
			r.written(t, 1)
			r.settle()
			ask(r)
			r.written(t, 1)
			r.settle()
			ask(r)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, hostgraph.Recorded)
			r.writer.set(listing)
			var asking atomic.Bool
			asking.Store(true)
			defer func() {
				asking.Store(false)
				// A host that fails this test may have more to tell than anything waits for: it is read until the host has ended.
				go func() {
					for {
						select {
						case <-r.sink.events:
						case <-r.done:
							return
						}
					}
				}()
			}()
			run(t, r, &asking)

			r.heldBack(t)
			for _, delay := range r.gate.delays() {
				assert.Equal(t, hostgraph.RetryAfter, delay)
			}

			asking.Store(false)
			r.gate.advance(hostgraph.RetryAfter)
			r.fireUntilWritten(t)
		})
	}
}

// A population that the history did not ask for before is answered at once, whatever it asked for before it.
func TestHostAnswersARequestForAnotherPopulationAtOnce(t *testing.T) {
	r := newRig(t, hostgraph.Recorded)
	r.writer.set(
		hostgraph.Listing{Scope: scopeOf("acme"), Members: []graphhistory.Upsert{gadget("one")}},
		hostgraph.Listing{Scope: scopeOf("other"), Members: []graphhistory.Upsert{gadget("two")}},
	)
	r.start(t)
	r.written(t, 2)
	r.settle()

	for _, scope := range []string{scopeOf("acme"), scopeOf("other")} {
		r.host.Relist(graphhistory.Population{Environment: r.host.Environment(), Type: "omniview/gadget", Scope: scope})
		r.written(t, 1)
		r.settle()
	}
	assert.Empty(t, r.gate.delays())
}

func TestHostEnvironmentIsNamedOnceGivenItsCapAndKept(t *testing.T) {
	r := newRig(t, hostgraph.Recorded)
	r.writer.set(hostgraph.Listing{Scope: scopeOf("acme"), Members: []graphhistory.Upsert{gadget("one")}})
	r.start(t)
	r.sink.next(t)

	environments := r.sink.of("ensure")
	require.Len(t, environments, 1)
	assert.Equal(t, graphhistory.EnvironmentSpec{
		Fingerprints: []graphhistory.Fingerprint{{Scheme: "omniview", Value: "host", Strong: true, Exclusive: true}},
		DisplayName:  "Omniview",
	}, environments[0].spec, "one strong, exclusive fingerprint that is the host's and no plugin's")
	assert.Equal(t, []graphhistory.Environment{r.host.Environment()}, r.gate.environments(), "the environment is given its size cap before anything is written into it")

	r.writer.set(hostgraph.Listing{Scope: scopeOf("acme"), Members: []graphhistory.Upsert{gadget("one"), gadget("two")}})
	r.host.Wake()
	r.sink.next(t)

	assert.Len(t, r.sink.of("ensure"), 1, "the history is asked for the environment once, and the handle is kept")
	assert.Len(t, r.gate.environments(), 1, "and so is the cap")

	// The host ends, and a host that starts again over the same history is given the environment the history kept.
	r.stop()
	again := newRecordingSink()
	again.Reference = r.sink.Reference
	restarted, err := hostgraph.New(again, newGate(), logging.NewNop(), r.writer)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		restarted.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	again.next(t)
	assert.NotEmpty(t, restarted.Environment())
	assert.Equal(t, r.host.Environment(), restarted.Environment(), "the same one, with the same handle")
	assert.Equal(t, environments[0].spec, again.of("ensure")[0].spec, "named as it was named before")
}

func TestHostWriterIsStoppedAndResumedWithTheHistory(t *testing.T) {
	r := newRig(t, hostgraph.Recorded)
	r.gate.set(false, false)
	r.writer.set(hostgraph.Listing{Scope: scopeOf("acme"), Members: []graphhistory.Upsert{gadget("one")}})
	r.start(t)
	r.host.Wake()
	r.gate.pass(t)

	assert.Zero(t, r.sink.told(), "a history that is off is not asked for anything: no environment, no frame")
	assert.Empty(t, r.host.Environment())

	r.gate.set(true, false)
	r.host.Wake()
	listed := r.sink.next(t)
	r.settle()
	assert.Equal(t, call{kind: "end", population: graphhistory.Population{Environment: r.host.Environment(), Type: "omniview/gadget", Scope: scopeOf("acme")}, complete: true}, listed)
	environment, observed := r.host.Observed()
	assert.Equal(t, r.host.Environment(), environment)
	assert.Equal(t, []hostgraph.Observed{{Type: "omniview/gadget", Scopes: []string{scopeOf("acme")}}}, observed)
	assert.Equal(t, []string{"one"}, r.names(t, scopeOf("acme")))

	r.gate.set(false, false)
	r.host.Wake()
	stopped := r.sink.next(t)
	assert.Equal(t, call{kind: "reset", population: listed.population, reason: graphhistory.ResetStopped}, stopped, "what the host wrote is closed as stopped")
	_, observed = r.host.Observed()
	assert.Empty(t, observed, "a host that is stopped observes nothing")
	assert.Equal(t, []string{"one"}, r.names(t, scopeOf("acme")), "and what it recorded stays as it was last seen")

	r.gate.set(true, false)
	r.host.Wake()
	r.sink.next(t)
	r.settle()
	_, observed = r.host.Observed()
	assert.Len(t, observed, 1, "it lists again when the history is turned on again")
	assert.Len(t, r.sink.of("ensure"), 1, "and does not ask for the environment again")
}

func TestHostWriterDoesNotWriteWhileTheHistoryIsBeingClearedAndRecordsAgainWhenItHasBeen(t *testing.T) {
	r := newRig(t, hostgraph.Recorded)
	r.writer.set(hostgraph.Listing{Scope: scopeOf("acme"), Members: []graphhistory.Upsert{gadget("one"), gadget("two")}})
	r.start(t)
	listed := r.sink.next(t)
	environment := listed.population.Environment
	r.gate.clearingAsked(t)

	// A clearing begins: the history is closed to the writers, and the writers that record into it end before the first step.
	r.gate.set(true, true)
	r.host.Stop(context.Background(), environment)
	stopped := r.sink.next(t)
	require.Equal(t, "reset", stopped.kind)
	assert.Equal(t, graphhistory.ResetStopped, stopped.reason)
	_, observed := r.host.Observed()
	assert.Empty(t, observed)

	r.writer.set(hostgraph.Listing{Scope: scopeOf("acme"), Members: []graphhistory.Upsert{gadget("one"), gadget("two"), gadget("three")}})
	r.host.Wake()
	r.gate.clearingAsked(t)
	r.host.Wake()
	r.gate.clearingAsked(t)
	assert.Len(t, r.sink.of("end"), 1, "no listing is written while the history is being cleared")

	cleared, err := r.sink.Clear(context.Background(), graphhistory.ClearRequest{Environment: environment, MaxRows: graphhistory.DefaultClearRows})
	require.NoError(t, err)
	for cleared.More {
		cleared, err = r.sink.Clear(context.Background(), graphhistory.ClearRequest{Environment: environment, Before: cleared.Before, MaxRows: graphhistory.DefaultClearRows})
		require.NoError(t, err)
	}
	assert.Empty(t, r.names(t, scopeOf("acme")), "the clearing removed what the host had recorded")

	r.gate.set(true, false)
	r.host.Wake()
	r.sink.next(t)

	assert.ElementsMatch(t, []string{"one", "two", "three"}, r.names(t, scopeOf("acme")), "the host records again, from what its writers list now")
	assert.Len(t, r.sink.of("ensure"), 1, "in the environment it has: a clearing leaves the environment and its handle")
}

func TestHostWriterTakesAStopForAnEnvironmentThatIsNotItsOwnForNothing(t *testing.T) {
	r := newRig(t, hostgraph.Recorded)
	r.writer.set(hostgraph.Listing{Scope: scopeOf("acme"), Members: []graphhistory.Upsert{gadget("one")}})
	r.start(t)
	r.sink.next(t)

	r.settle()
	r.host.Stop(context.Background(), "some-other-environment")

	_, observed := r.host.Observed()
	assert.Len(t, observed, 1, "a clearing of another environment does not stop the host")
	assert.Empty(t, r.sink.of("reset"))
}

func TestHostWriterSaysWhatItHoldsOfEachScopeByItsFate(t *testing.T) {
	r := newRig(t, hostgraph.Recorded)
	acme, widgets := scopeOf("acme"), scopeOf("widgets")
	r.writer.set(
		hostgraph.Listing{Scope: acme, Members: []graphhistory.Upsert{gadget("one"), gadget("two")}},
		hostgraph.Listing{Scope: widgets, Members: []graphhistory.Upsert{gadget("three")}},
	)
	r.start(t)
	r.sink.next(t)
	r.sink.next(t)
	r.settle()
	environment, observed := r.host.Observed()
	assert.Equal(t, []hostgraph.Observed{{Type: "omniview/gadget", Scopes: []string{acme, widgets}}}, observed)
	population := func(scope string) graphhistory.Population {
		return graphhistory.Population{Environment: environment, Type: "omniview/gadget", Scope: scope}
	}

	// The writer cannot say what one scope holds: the host claims nothing of it, and closes none of what it recorded.
	r.writer.set(
		hostgraph.Listing{Scope: acme, Fate: hostgraph.Unvouched},
		hostgraph.Listing{Scope: widgets, Members: []graphhistory.Upsert{gadget("three"), gadget("four")}},
	)
	r.host.Wake()
	assert.Equal(t, call{kind: "reset", population: population(acme), reason: graphhistory.ResetStopped}, r.sink.next(t))
	assert.Equal(t, population(widgets), r.sink.next(t).population)
	r.settle()
	assert.Equal(t, []string{"one", "two"}, r.names(t, acme), "what was recorded of a scope that is not vouched for stays as it was last seen")
	assert.ElementsMatch(t, []string{"three", "four"}, r.names(t, widgets))
	_, observed = r.host.Observed()
	assert.Equal(t, []hostgraph.Observed{{Type: "omniview/gadget", Scopes: []string{widgets}}}, observed, "and nobody reads it: the host observes it no more")

	// A scope that is over has every member closed, and is observed no more.
	r.writer.set(hostgraph.Listing{Scope: widgets, Fate: hostgraph.Ended}, hostgraph.Listing{Scope: acme, Members: []graphhistory.Upsert{gadget("one")}})
	r.host.Wake()
	assert.Equal(t, call{kind: "end", population: population(widgets), complete: true}, r.sink.next(t), "a complete listing of nothing closes what the scope held")
	assert.Equal(t, call{kind: "reset", population: population(widgets), reason: graphhistory.ResetStopped}, r.sink.next(t))
	r.sink.next(t)
	r.settle()
	assert.Empty(t, r.names(t, widgets), "every member of the scope that ended is closed")
	assert.Equal(t, []string{"one"}, r.names(t, acme), "a complete listing closes the members it leaves out")
	_, observed = r.host.Observed()
	assert.Equal(t, []hostgraph.Observed{{Type: "omniview/gadget", Scopes: []string{acme}}}, observed)
}

func TestHostWriterAsksForTheTopicAWakeNamesAndForTheWholeOnlyWhenNothingNamesOne(t *testing.T) {
	r := newRig(t, hostgraph.Recorded)
	r.writer.set(hostgraph.Listing{Scope: scopeOf("acme"), Members: []graphhistory.Upsert{gadget("one")}})
	r.start(t)
	r.sink.next(t)
	r.settle()
	assert.Equal(t, []string{""}, r.writer.asked(), "the first pass lists the whole")

	r.writer.set(hostgraph.Listing{Scope: scopeOf("acme"), Members: []graphhistory.Upsert{gadget("two")}})
	r.host.WakeTopic("acme")
	r.sink.next(t)
	r.settle()
	assert.Equal(t, []string{"", "acme"}, r.writer.asked(), "a wake that names a topic asks for that topic, and for no other")

	r.writer.set(hostgraph.Listing{Scope: scopeOf("acme"), Members: []graphhistory.Upsert{gadget("three")}})
	r.host.Wake()
	r.sink.next(t)
	r.settle()
	assert.Equal(t, []string{"", "acme", ""}, r.writer.asked(), "a wake that names none asks for the whole")
}

func TestHostWriterWritesNothingIntoAnEnvironmentThatCouldNotBeGivenItsCapAndNamesItAgain(t *testing.T) {
	r := newRig(t, hostgraph.Recorded)
	r.gate.failCap(graphhistory.ErrNotFound)
	r.writer.set(hostgraph.Listing{Scope: scopeOf("acme"), Members: []graphhistory.Upsert{gadget("one")}})
	r.start(t)

	r.gate.waitStarted(t)
	assert.Empty(t, r.sink.of("begin"), "a history that does not hold the environment when its cap is given is written nothing: a clearing that ends before the next look finds no cap")
	assert.Empty(t, r.host.Environment(), "the handle is forgotten")
	assert.Equal(t, []time.Duration{hostgraph.RetryAfter}, r.gate.delays())

	r.gate.fire()
	r.sink.next(t)
	assert.Len(t, r.sink.of("ensure"), 2, "the environment is named again")
	assert.Len(t, r.gate.environments(), 2, "and given its cap before anything is written into it")
	assert.Equal(t, []string{"one"}, r.names(t, scopeOf("acme")))
}

func TestHostWriterRecordsAListingAsACompleteSnapshotInPartsOfABoundedSize(t *testing.T) {
	r := newRig(t, hostgraph.Recorded)
	members := make([]graphhistory.Upsert, 1100)
	for i := range members {
		members[i] = gadget(fmt.Sprintf("gadget-%04d", i))
	}
	r.writer.set(hostgraph.Listing{Scope: scopeOf("acme"), Members: members})
	r.start(t)

	end := r.sink.next(t)

	assert.True(t, end.complete, "the list is what the host sees of the population: a complete snapshot")
	parts := r.sink.of("part")
	require.Len(t, parts, 3)
	assert.Equal(t, []int{512, 512, 76}, []int{len(parts[0].upserts), len(parts[1].upserts), len(parts[2].upserts)})
	for _, part := range parts {
		assert.Equal(t, scopeOf("acme"), part.upserts[0].Scope, "the host sets the scope of each member to the scope of its listing")
	}
}

func TestHostWriterRecordsNoLabelAndNoAttributeOfASensitiveWriterWhateverItGives(t *testing.T) {
	r := newRig(t, hostgraph.Sensitive)
	secret := gadget("one")
	secret.WithheldLabels = []string{"token"}
	secret.Keys = []graphhistory.Key{{Kind: "acme.serial", Value: "k-1"}}
	r.writer.set(hostgraph.Listing{Scope: scopeOf("acme"), Members: []graphhistory.Upsert{secret}})
	r.start(t)
	r.sink.next(t)

	told := r.sink.of("part")
	require.Len(t, told, 1)
	member := told[0].upserts[0]
	assert.Empty(t, member.Labels)
	assert.Empty(t, member.WithheldLabels)
	assert.Empty(t, member.Attributes)
	assert.Equal(t, []graphhistory.Key{{Kind: "acme.serial", Value: "k-1"}}, member.Keys, "the identity and the keys of a sensitive member are recorded")
	assert.Equal(t, []string{"one"}, r.names(t, scopeOf("acme")))
}

func TestHostWriterLeavesOutAMemberTheHistoryCannotHoldAndRecordsTheOthers(t *testing.T) {
	r := newRig(t, hostgraph.Recorded)
	tooLong := gadget(strings.Repeat("x", graphhistory.MaxNameBytes+1))
	r.writer.set(
		hostgraph.Listing{Scope: scopeOf("acme"), Members: []graphhistory.Upsert{gadget("one"), tooLong, gadget("one"), gadget("two")}},
		hostgraph.Listing{Scope: "not a scope key", Members: []graphhistory.Upsert{gadget("lost")}},
		hostgraph.Listing{Scope: scopeOf("acme"), Members: []graphhistory.Upsert{gadget("again")}},
	)
	r.start(t)
	r.sink.next(t)
	r.settle()

	assert.Equal(t, []string{"one", "two"}, r.names(t, scopeOf("acme")), "a member that is too long, one that is named twice, and listings of a scope that is not one are left out")
	assert.Len(t, r.sink.of("end"), 1, "and no listing of the scope that is not one is claimed")
	assert.Equal(t, hostgraph.Marks{OverCap: 0, Withheld: 0, Invalid: 4}, r.host.Marks(), "what the history cannot hold is counted, and never named")
}

func TestHostWriterListsAgainWhenTheHistoryAsksForItAndWhenItForgetsTheEnvironment(t *testing.T) {
	r := newRig(t, hostgraph.Recorded)
	r.writer.set(hostgraph.Listing{Scope: scopeOf("acme"), Members: []graphhistory.Upsert{gadget("one")}})
	r.start(t)
	listed := r.sink.next(t)

	assert.True(t, r.host.Covers(listed.population), "the populations of the writers are the host's")
	assert.False(t, r.host.Covers(graphhistory.Population{Environment: "an-environment-that-is-not-the-hosts", Type: "omniview/gadget", Scope: ""}))
	assert.False(t, r.host.Covers(graphhistory.Population{Environment: listed.population.Environment, Type: "widgets", Scope: ""}), "and so are no other types of its environment")

	r.host.Relist(listed.population)
	r.sink.next(t)
	assert.Len(t, r.sink.of("end"), 2, "a population the history asks for is listed again")

	r.host.Forget()
	r.sink.next(t)
	assert.Len(t, r.sink.of("ensure"), 2, "an environment the history forgot is asked for again")
	assert.Len(t, r.sink.of("end"), 3, "and every population is listed again")
	assert.Len(t, r.gate.environments(), 2, "and given its cap")
}

func TestHostWriterTriesAgainAfterAWaitWhatTheHistoryRefusedAndNeverTakesAFailedListForAnEmptyOne(t *testing.T) {
	r := newRig(t, hostgraph.Recorded)
	r.writer.set(hostgraph.Listing{Scope: scopeOf("acme"), Members: []graphhistory.Upsert{gadget("one")}})
	var once sync.Once
	r.sink.fail = func(kind string) error {
		if kind == "begin" {
			var err error
			once.Do(func() { err = graphhistory.ErrRelist })
			return err
		}
		return nil
	}
	r.start(t)

	failed := r.sink.next(t)
	assert.Equal(t, "reset", failed.kind, "a listing that failed is an open listing: the host says it lost its place")
	assert.Equal(t, graphhistory.ResetContinuityLost, failed.reason)
	r.gate.waitStarted(t)
	assert.Equal(t, []time.Duration{hostgraph.RetryAfter}, r.gate.delays(), "the host waits, and does not retry at once")
	assert.Empty(t, r.sink.of("end"))

	r.gate.fire()
	r.sink.next(t)
	assert.Equal(t, []string{"one"}, r.names(t, scopeOf("acme")))

	// A writer that cannot say what it lists is no empty list: nothing is recorded, and nothing the history holds is closed.
	r.writer.failWith(errors.New("not known"))
	r.host.Wake()
	lost := r.sink.next(t)
	assert.Equal(t, call{kind: "reset", population: listedPopulation(r), reason: graphhistory.ResetContinuityLost}, lost, "the host does not know what it observes any more")
	r.gate.waitStarted(t)
	assert.Len(t, r.sink.of("end"), 1, "no listing is written for a writer that failed")
	assert.Equal(t, []string{"one"}, r.names(t, scopeOf("acme")), "and nothing that was recorded is closed")
}

// A scope that a writer ends is withdrawn before the scopes it lists in its place are published, whatever order it names them in: the host never says that it observes both, so
// that what a bound allows is never exceeded, not for a moment.
func TestHostWithdrawsWhatAWriterEndsBeforeItPublishesWhatItListsInItsPlace(t *testing.T) {
	r := newRig(t, hostgraph.Recorded)
	r.writer.set(hostgraph.Listing{Scope: scopeOf("old"), Members: []graphhistory.Upsert{gadget("one")}})
	r.start(t)
	r.sink.next(t)
	r.settle()

	r.writer.set(
		hostgraph.Listing{Scope: scopeOf("new"), Members: []graphhistory.Upsert{gadget("two")}, Fate: hostgraph.Listed},
		hostgraph.Listing{Scope: scopeOf("old"), Members: nil, Fate: hostgraph.Ended},
	)
	r.host.Wake()
	for range 3 {
		r.sink.next(t)
	}
	r.settle()

	var order []string
	r.sink.mu.Lock()
	for _, told := range r.sink.calls {
		if told.kind == "reset" || told.kind == "begin" {
			order = append(order, told.kind+" "+told.population.Scope)
		}
	}
	r.sink.mu.Unlock()
	withdrawn, published := slices.Index(order, "reset "+scopeOf("old")), slices.Index(order, "begin "+scopeOf("new"))
	require.GreaterOrEqual(t, withdrawn, 0)
	require.GreaterOrEqual(t, published, 0)
	assert.Less(t, withdrawn, published, "the scope that ended is no longer observed when the scope that replaces it is first written")
	assert.Equal(t, []string{"two"}, r.names(t, scopeOf("new")))
}

func listedPopulation(r *rig) graphhistory.Population {
	return graphhistory.Population{Environment: r.host.Environment(), Type: "omniview/gadget", Scope: scopeOf("acme")}
}

// recoloured is a gadget of another colour, which is another version of it.
func recoloured(name, colour string) graphhistory.Upsert {
	member := gadget(name)
	member.Labels = map[string]string{"colour": colour}
	return member
}

// A listing that holds what the history was last given is no write and no version, and nothing waits meanwhile; one that holds something else is written.
func TestHostDoesNotWriteAgainWhatTheHistoryWasLastGiven(t *testing.T) {
	r := newRig(t, hostgraph.Recorded)
	r.writer.set(hostgraph.Listing{Scope: scopeOf("acme"), Members: []graphhistory.Upsert{gadget("one")}, Owner: "acme"})
	r.start(t)
	r.sink.next(t)
	r.settle()
	writes := len(r.sink.of("begin"))

	r.host.Wake()
	r.gate.pass(t)
	r.settle()

	assert.Len(t, r.sink.of("begin"), writes, "the same listing again is no write")
	assert.Empty(t, r.gate.delays(), "and nothing is waiting for anything")

	r.writer.set(hostgraph.Listing{Scope: scopeOf("acme"), Members: []graphhistory.Upsert{recoloured("one", "blue")}, Owner: "acme"})
	r.host.Wake()
	r.sink.next(t)
	r.settle()
	assert.Len(t, r.sink.of("begin"), writes+1, "a listing that holds something else is")

	// What the history asks to be listed again is listed again, whatever it was last given.
	r.host.Relist(listedPopulation(r))
	r.sink.next(t)
	r.settle()
	assert.Len(t, r.sink.of("begin"), writes+2)
}

// One owner's updates are bounded in an interval, so that its churn does not age out the history of the others in the cap they share: the first listing of a scope is no update,
// the updates beyond the bound wait for the interval of the owner to end and the latest of them is written then, and nothing runs while nothing waits.
func TestHostWritesAtMostSoManyUpdatesOfOneOwnerInAnIntervalAndTheRestWhenItHasEnded(t *testing.T) {
	r := newRig(t, hostgraph.Recorded)
	many := func(colour string) []hostgraph.Listing {
		listings := make([]hostgraph.Listing, hostgraph.ChangesPerInterval+1)
		for i := range listings {
			listings[i] = hostgraph.Listing{
				Scope: scopeOf(fmt.Sprintf("s%03d", i)), Members: []graphhistory.Upsert{recoloured(fmt.Sprintf("g%03d", i), colour)}, Owner: "acme",
			}
		}
		return listings
	}
	r.writer.set(many("red")...)
	r.start(t)
	for range hostgraph.ChangesPerInterval + 1 {
		r.sink.next(t)
	}
	r.settle()
	require.Len(t, r.sink.of("begin"), hostgraph.ChangesPerInterval+1, "a scope that is new is written at once, whatever its owner has done")
	assert.Empty(t, r.gate.delays())

	r.writer.set(many("blue")...)
	r.host.Wake()
	for range hostgraph.ChangesPerInterval {
		r.sink.next(t)
	}
	r.gate.waitStarted(t)
	r.settle()
	assert.Len(t, r.sink.of("begin"), 2*hostgraph.ChangesPerInterval+1, "one update more than the interval allows waits")
	assert.Equal(t, []time.Duration{hostgraph.ChangeInterval}, r.gate.delays(), "and the host waits for the interval of its owner to end, and for nothing else")

	r.gate.advance(hostgraph.ChangeInterval)
	r.gate.fire()
	r.sink.next(t)
	r.settle()
	assert.Len(t, r.sink.of("begin"), 2*hostgraph.ChangesPerInterval+2, "it is written when the interval has ended")
	assert.Equal(t, []string{"g128"}, r.names(t, scopeOf("s128")))
	assert.Len(t, r.gate.delays(), 1, "and nothing waits any more")
}

// The gate is told once for what a pass changed in what the host observes, and not when a pass changed nothing.
func TestHostTellsTheGateOnceForWhatAPassChangedInWhatItObserves(t *testing.T) {
	r := newRig(t, hostgraph.Recorded)
	listed := func(scopes ...string) []hostgraph.Listing {
		listings := make([]hostgraph.Listing, len(scopes))
		for i, scope := range scopes {
			listings[i] = hostgraph.Listing{Scope: scopeOf(scope), Members: []graphhistory.Upsert{gadget(scope)}}
		}
		return listings
	}
	told := func() int {
		n := len(r.gate.observing)
		for range n {
			<-r.gate.observing
		}
		return n
	}
	r.writer.set(listed("a", "b", "c")...)
	r.start(t)
	for range 3 {
		r.sink.next(t)
	}
	r.settle()
	assert.Equal(t, 1, told(), "three populations that a pass wrote are one change")

	r.host.Wake()
	r.gate.pass(t)
	r.settle()
	assert.Zero(t, told(), "a pass that changed nothing says nothing")

	r.writer.set(append(listed("a", "c"), hostgraph.Listing{Scope: scopeOf("b"), Fate: hostgraph.Ended})...)
	r.host.Wake()
	for range 2 {
		r.sink.next(t)
	}
	r.settle()
	assert.Equal(t, 1, told(), "a population that ends is a change")

	r.host.Stop(context.Background(), r.host.Environment())
	r.settle()
	assert.Equal(t, 1, told(), "and so is the host stopping what it observes")
}

func TestHostWriterEndsWhenTheHistoryCannotBeUsedAnyMore(t *testing.T) {
	r := newRig(t, hostgraph.Recorded)
	r.sink.fail = func(kind string) error {
		if kind == "ensure" {
			return graphhistory.ErrUnavailable
		}
		return nil
	}
	r.start(t)
	receive(t, r.gate.ended, "say that the history cannot be used")

	r.gate.mu.Lock()
	defer r.gate.mu.Unlock()
	require.Len(t, r.gate.failed, 1)
	require.ErrorIs(t, r.gate.failed[0], graphhistory.ErrUnavailable)
	assert.Empty(t, r.gate.waits, "a history that is gone is not tried again")
}

func TestHostWriterResetsWhatItWroteWhenItEnds(t *testing.T) {
	r := newRig(t, hostgraph.Recorded)
	r.writer.set(hostgraph.Listing{Scope: scopeOf("acme"), Members: []graphhistory.Upsert{gadget("one")}})
	r.start(t)
	listed := r.sink.next(t)

	r.stop()

	stopped := r.sink.next(t)
	assert.Equal(t, call{kind: "reset", population: listed.population, reason: graphhistory.ResetStopped}, stopped)
	r.host.Stop(context.Background(), listed.population.Environment)
}

func TestNewRefusesWritersThatCannotBeWrittenTogether(t *testing.T) {
	for name, writers := range map[string][]hostgraph.Writer{
		"a name that is no host name":    {&testWriter{name: "widgets/gadget", sensitivity: hostgraph.Recorded}},
		"a name that is only the prefix": {&testWriter{name: "omniview/", sensitivity: hostgraph.Recorded}},
		"no sensitivity":                 {&testWriter{name: "omniview/gadget"}},
		"two writers of one type": {
			&testWriter{name: "omniview/gadget", sensitivity: hostgraph.Recorded}, &testWriter{name: "omniview/gadget", sensitivity: hostgraph.Sensitive},
		},
	} {
		_, err := hostgraph.New(newRecordingSink(), newGate(), logging.NewNop(), writers...)
		assert.Error(t, err, name)
	}
}
