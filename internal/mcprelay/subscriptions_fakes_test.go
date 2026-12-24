package mcprelay

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

// eventTimeout is how long a test waits for something that must happen. It decides no outcome but a hang.
const eventTimeout = 10 * time.Second

// fakeClock is a clock that moves when a test says so. Its timers run from Advance, in the order of their instants, each with
// the clock at its own instant, and with none of the clock's locks held.
type fakeClock struct {
	mu      sync.Mutex
	now     time.Time
	timers  []*fakeTimer
	started int
}

type fakeTimer struct {
	at      time.Time
	f       func()
	stopped bool
	fired   bool
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, time.December, 15, 9, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) AfterFunc(d time.Duration, f func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	timer := &fakeTimer{at: c.now.Add(d), f: f}
	c.timers = append(c.timers, timer)
	c.started++
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		if timer.stopped || timer.fired {
			return false
		}
		timer.stopped = true
		return true
	}
}

// Advance moves the clock by d and runs the timers that came due.
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	target := c.now.Add(d)
	c.mu.Unlock()
	for {
		c.mu.Lock()
		var next *fakeTimer
		for _, timer := range c.timers {
			if !timer.stopped && !timer.fired && !timer.at.After(target) && (next == nil || timer.at.Before(next.at)) {
				next = timer
			}
		}
		if next == nil {
			c.now = target
			c.mu.Unlock()
			return
		}
		next.fired = true
		if next.at.After(c.now) {
			c.now = next.at
		}
		c.mu.Unlock()
		next.f()
	}
}

// Armed is how many timers are neither run nor stopped.
func (c *fakeClock) Armed() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	armed := 0
	for _, timer := range c.timers {
		if !timer.stopped && !timer.fired {
			armed++
		}
	}
	return armed
}

// Started is how many timers the code has ever armed.
func (c *fakeClock) Started() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.started
}

// Expire makes the nth timer that was armed expire with its function not run yet, as a timer of the runtime does between the
// instant it fires and the goroutine of its function taking the lock that it needs: the clock moves to the instant of the timer,
// the timer can no longer be stopped, and the function that it answers runs it when the test says.
func (c *fakeClock) Expire(n int) func() {
	c.mu.Lock()
	defer c.mu.Unlock()
	timer := c.timers[n]
	timer.fired = true
	if timer.at.After(c.now) {
		c.now = timer.at
	}
	return timer.f
}

// revocableContext is a context that says that it was cancelled before it tells those that wait for it, as the context of an
// authority session does in the moment between its cancel and the goroutine that gives up its subscriptions.
type revocableContext struct {
	context.Context
	revoked atomic.Bool
	done    chan struct{}
	once    sync.Once
}

func newRevocableContext() *revocableContext {
	return &revocableContext{Context: context.Background(), done: make(chan struct{})}
}

func (c *revocableContext) Err() error {
	if c.revoked.Load() {
		return context.Canceled
	}
	return nil
}

func (c *revocableContext) Done() <-chan struct{} { return c.done }

// revoke makes Err answer that the context was cancelled; announce tells those that wait for it.
func (c *revocableContext) revoke() { c.revoked.Store(true) }

func (c *revocableContext) announce() {
	c.revoke()
	c.once.Do(func() { close(c.done) })
}

// fakeWatch is a watch that the relay started on a provider: the bound read and the function it was given to say that the resource
// changed, and whether it was stopped.
type fakeWatch struct {
	uri     string
	call    BoundRead
	updated func()
	stopped chan struct{}
	stop    sync.Once
}

func newFakeWatch(uri string, call BoundRead, updated func()) *fakeWatch {
	return &fakeWatch{uri: uri, call: call, updated: updated, stopped: make(chan struct{})}
}

// wait returns once the relay stopped the watch.
func (w *fakeWatch) wait(t *testing.T) {
	t.Helper()
	select {
	case <-w.stopped:
	case <-time.After(eventTimeout):
		t.Fatalf("the watch of %s was never stopped", w.uri)
	}
}

func (w *fakeWatch) isStopped() bool {
	select {
	case <-w.stopped:
		return true
	default:
		return false
	}
}

// watchedResources is a resource provider that can watch what it serves. It keeps every watch that the relay starts.
type watchedResources struct {
	*fakeResources
	watchMu sync.Mutex
	watches []*fakeWatch
	started chan *fakeWatch
	// watchHook, when set, runs inside Watch before the watch is recorded, with the function that says the resource changed: a
	// test blocks, panics or says a change there.
	watchHook func(uri string, updated func())
	// cancelHook, when set, runs inside the function that Watch answers, after the stop is recorded.
	cancelHook func(uri string)
	// refuse, when set, decides whether Watch refuses a subscription, with the bound read that it is given, as a provider that serves
	// the content of a plugin through an entry of the host's does.
	refuse func(call BoundRead, uri string) error
}

func newWatchedResources(specs ...ResourceSpec) *watchedResources {
	return &watchedResources{fakeResources: newFakeResources(specs...), started: make(chan *fakeWatch, 4096)}
}

func (f *watchedResources) Watch(call BoundRead, uri string, updated func()) (func(), error) {
	f.calls.Add(1)
	f.check()
	if f.watchHook != nil {
		f.watchHook(uri, updated)
	}
	if f.refuse != nil {
		if err := f.refuse(call, uri); err != nil {
			return nil, err
		}
	}
	w := newFakeWatch(uri, call, updated)
	f.watchMu.Lock()
	f.watches = append(f.watches, w)
	f.watchMu.Unlock()
	f.started <- w
	return func() {
		f.check()
		w.stop.Do(func() { close(w.stopped) })
		if f.cancelHook != nil {
			f.cancelHook(uri)
		}
	}, nil
}

// next waits for the relay to start a watch, and answers it.
func (f *watchedResources) next(t *testing.T) *fakeWatch {
	t.Helper()
	select {
	case w := <-f.started:
		return w
	case <-time.After(eventTimeout):
		t.Fatal("the relay started no watch")
		return nil
	}
}

// none says that the relay started no watch that next did not answer.
func (f *watchedResources) none(t *testing.T) {
	t.Helper()
	select {
	case w := <-f.started:
		t.Fatalf("the relay started a watch of %s", w.uri)
	default:
	}
}

// liveWatches is how many watches the relay holds on the provider.
func (f *watchedResources) liveWatches() int {
	f.watchMu.Lock()
	defer f.watchMu.Unlock()
	return len(slices.DeleteFunc(slices.Clone(f.watches), func(w *fakeWatch) bool { return w.isStopped() }))
}

// touch says, for every watch of uri that the relay did not stop, that the resource changed.
func (f *watchedResources) touch(uri string) {
	f.watchMu.Lock()
	var calls []func()
	for _, w := range f.watches {
		if w.uri == uri && !w.isStopped() {
			calls = append(calls, w.updated)
		}
	}
	f.watchMu.Unlock()
	for _, updated := range calls {
		updated()
	}
}

// subscriptionsFixture is a relay that serves the fixture providers with a resource provider that can watch, on a clock that
// moves when the test says so.
type subscriptionsFixture struct {
	*providersFixture
	clock   *fakeClock
	watched *watchedResources
	markers atomic.Int32
}

func newSubscriptionsFixture(t *testing.T, mutate ...func(*Options)) *subscriptionsFixture {
	t.Helper()
	f := &subscriptionsFixture{clock: newFakeClock(), watched: newWatchedResources(fixtureResources()...)}
	f.providersFixture = newProvidersFixture(t, func(o *Options) {
		o.Clock = f.clock
		o.Resources = []ResourceProvider{f.watched}
		for _, change := range mutate {
			change(o)
		}
	})
	f.watched.relay.Store(f.relay)
	t.Cleanup(func() {
		require.Zero(t, f.watched.held.Load(), "the relay called a resource watcher with its lock held")
	})
	return f
}

// watchingClient is a client that keeps the notifications of changed resources, and the markers that settled sends.
type watchingClient struct {
	*mcp.ClientSession
	updated chan *mcp.ResourceUpdatedNotificationParams
	logged  chan string
}

// connectWatching connects a client that asks for protocol version (empty: the newest that both sides speak).
func (f *subscriptionsFixture) connectWatching(t *testing.T, version string) *watchingClient {
	t.Helper()
	c := &watchingClient{updated: make(chan *mcp.ResourceUpdatedNotificationParams, 1024), logged: make(chan string, 1024)}
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, &mcp.ClientOptions{
		ResourceUpdatedHandler: func(_ context.Context, req *mcp.ResourceUpdatedNotificationRequest) { c.updated <- req.Params },
		//nolint:staticcheck // The marker that settles the sends is a logging notification: the one a server sends a client on the stream of the others with no subscription.
		LoggingMessageHandler: func(_ context.Context, req *mcp.LoggingMessageRequest) { c.logged <- fmt.Sprint(req.Params.Data) },
	})
	ctx, cancel := context.WithTimeout(t.Context(), eventTimeout)
	defer cancel()
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   f.url,
		HTTPClient: &http.Client{Transport: bearerTransport{token: f.token}},
	}, &mcp.ClientSessionOptions{ProtocolVersion: version})
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })
	c.ClientSession = session
	require.NoError(t, session.SetLoggingLevel(ctx, &mcp.SetLoggingLevelParams{Level: "debug"})) //nolint:staticcheck // See the marker below.
	return c
}

// hold admits the subscription of a session to uri as the relay does, and records it, with its watch started. The server does not
// hold it yet.
func (f *subscriptionsFixture) hold(t *testing.T, session *mcp.ServerSession, owner *authoritySession, uri string) *subscription {
	t.Helper()
	var call BoundRead
	sub, _, err := f.relay.holdSubscription(t.Context(), call, session, owner, uri)
	require.NoError(t, err)
	return sub
}

func (c *watchingClient) subscribe(t *testing.T, uri string) {
	t.Helper()
	require.NoError(t, c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: uri}))
}

// expect waits for the next notification and checks that it names uri and holds nothing else.
func (c *watchingClient) expect(t *testing.T, uri string) {
	t.Helper()
	select {
	case params := <-c.updated:
		require.Equal(t, uri, params.URI)
		require.Empty(t, params.Meta, "a notification of a changed resource holds nothing but its URI")
	case <-time.After(eventTimeout):
		t.Fatalf("the client was not told that %s changed", uri)
	}
}

// none says that the client holds no notification that expect did not take.
func (c *watchingClient) none(t *testing.T) {
	t.Helper()
	select {
	case params := <-c.updated:
		t.Fatalf("the client was told that %s changed", params.URI)
	default:
	}
}

// settled waits until the notifications that the relay started have reached the client, and checks that it holds none that
// the test did not expect. The marker follows them on the stream they use, so that when the client has the marker it has them.
func (f *subscriptionsFixture) settled(t *testing.T, c *watchingClient) {
	t.Helper()
	f.relay.subs.sends.Wait()
	var server *mcp.ServerSession
	for _, session := range f.relay.gens.allSessions() {
		if session.ID() == c.ID() {
			server = session
		}
	}
	require.NotNil(t, server, "the relay holds no session of the client")
	marker := fmt.Sprintf("marker-%d", f.markers.Add(1))
	require.NoError(t, server.Log(context.Background(), &mcp.LoggingMessageParams{Level: "info", Data: marker})) //nolint:staticcheck // See connectWatching.
	for {
		select {
		case got := <-c.logged:
			if got == marker {
				return
			}
		case <-time.After(eventTimeout):
			t.Fatal("the client never got the marker that follows the notifications")
		}
	}
}

// quiet is settled and none: the client was told nothing that the test did not expect.
func (f *subscriptionsFixture) quiet(t *testing.T, c *watchingClient) {
	t.Helper()
	f.settled(t, c)
	c.none(t)
}

// waitIdle waits until no goroutine runs a provider's code for the table: every watch that was started or stopped has returned.
func waitIdle(t *testing.T, table *subscriptions) {
	t.Helper()
	table.mu.Lock()
	idle := table.idleLocked()
	table.mu.Unlock()
	select {
	case <-idle:
	case <-time.After(eventTimeout):
		t.Fatal("a call of a provider's code never returned")
	}
}

// tableSession is a session of a test of the table: the key that the server knows it by and the authority's session, which ends
// when the test says so.
type tableSession struct {
	server *mcp.ServerSession
	owner  *authoritySession
	end    context.CancelFunc
}

// recordedWatch is the watch of a test of the table: what the table gave it, and what became of it.
type recordedWatch struct {
	uri     string
	updated func()
	// block, when set, holds the watch until it is closed.
	block chan struct{}
	// panics makes the watch panic once it is released. nudges is how many times it says that the resource changed before it
	// returns.
	panics bool
	nudges int
	// cancelBlock holds the function that stops the watch, after it records the stop, until it is closed; cancelPanics makes it
	// panic.
	cancelBlock  chan struct{}
	cancelPanics bool
	// refuses is what the watch answers, once released, in place of a function that stops it.
	refuses error
	begun   chan struct{}
	stopped chan struct{}
	stop    sync.Once
}

func newRecordedWatch(uri string) *recordedWatch {
	return &recordedWatch{uri: uri, begun: make(chan struct{}), stopped: make(chan struct{})}
}

func (r *recordedWatch) start(updated func()) (func(), error) {
	r.updated = updated
	close(r.begun)
	for range r.nudges {
		updated()
	}
	if r.block != nil {
		<-r.block
	}
	if r.panics {
		panic("the watch panicked")
	}
	if r.refuses != nil {
		return nil, r.refuses
	}
	return func() {
		r.stop.Do(func() { close(r.stopped) })
		if r.cancelBlock != nil {
			<-r.cancelBlock
		}
		if r.cancelPanics {
			panic("the watch could not be stopped")
		}
	}, nil
}

func (r *recordedWatch) isStopped() bool {
	select {
	case <-r.stopped:
		return true
	default:
		return false
	}
}

func (r *recordedWatch) wasStarted() bool {
	select {
	case <-r.begun:
		return true
	default:
		return false
	}
}

func (r *recordedWatch) waitStopped(t *testing.T) {
	t.Helper()
	select {
	case <-r.stopped:
	case <-time.After(eventTimeout):
		t.Fatalf("the watch of %s was never stopped", r.uri)
	}
}

// testSource is the entry that serves the URIs of a test of the table.
func testSource() source { return source{provider: 0, entry: "omniview://context/test", plugin: ""} }

// tableFixture is the table of subscriptions on a clock that a test moves, with a send that records the key it was asked for.
type tableFixture struct {
	table     *subscriptions
	clock     *fakeClock
	sent      chan string
	faults    chan error
	abandoned chan int
	// readmits holds the subscriptions that the table handed over to be admitted again, and have not been answered. Each holds a
	// place for the call of a watch until it is answered ([subscriptions.restart] or [subscriptions.refuse]); closing says that the
	// test is over, and the hand-overs are refused at once.
	mu       sync.Mutex
	readmits chan *subscription
	closing  bool
	// policy is the revision of the policy that the subscriptions that the test records are admitted under; revision is the revision
	// of the policy now, which the table asks.
	policy   uint64
	revision atomic.Uint64
}

// newTableFixture builds a table. onSend, when set, runs in each send before it is recorded.
func newTableFixture(t *testing.T, onSend func(key string)) *tableFixture {
	t.Helper()
	f := &tableFixture{clock: newFakeClock(), sent: make(chan string, 8192), faults: make(chan error, 16), abandoned: make(chan int, 4), readmits: make(chan *subscription, 1024)}
	f.table = newSubscriptions(f.clock, func(key string) {
		if onSend != nil {
			onSend(key)
		}
		f.sent <- key
	}, func(err error) { f.faults <- err }, func(calls int) { f.abandoned <- calls }, f.handOver, f.revision.Load)
	t.Cleanup(func() {
		f.answerHandovers()
		f.table.close()
	})
	return f
}

// handOver is what the table runs for a subscription that is to be admitted again: the test takes it with nextReadmission.
func (f *tableFixture) handOver(sub *subscription) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closing {
		f.table.refuse(sub)
		return
	}
	f.readmits <- sub
}

// answerHandovers refuses the subscriptions that the table handed over and the test did not answer, so that the places that they
// hold are given back, and the table's close does not wait for them.
func (f *tableFixture) answerHandovers() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closing = true
	for {
		select {
		case sub := <-f.readmits:
			f.table.refuse(sub)
		default:
			return
		}
	}
}

func (f *tableFixture) session(t *testing.T) *tableSession {
	t.Helper()
	ctx, end := context.WithCancel(context.Background())
	t.Cleanup(end)
	return &tableSession{server: new(mcp.ServerSession), owner: &authoritySession{id: "table-session", epoch: 0, ctx: ctx, cancel: end}, end: end}
}

// hold asks for the subscription of s to uri, served by src, as the relay does: it records it, then starts the watch or waits
// for the start of the one that the session holds. The server does not hold it yet.
func (f *tableFixture) hold(t *testing.T, s *tableSession, uri string, src source, watch *recordedWatch) (*subscription, bool, error) {
	t.Helper()
	sub, created, err := f.table.reserve(s.server, s.owner, uri, src, f.policy)
	if err != nil {
		return nil, false, err
	}
	if !created {
		return sub, false, f.table.await(t.Context(), sub)
	}
	return sub, true, f.table.start(t.Context(), sub, watch.start)
}

// subscribe holds a subscription that starts, and says that the server holds it: what the SDK does once the handler returns.
func (f *tableFixture) subscribe(t *testing.T, s *tableSession, uri string) (*recordedWatch, *subscription) {
	t.Helper()
	watch := newRecordedWatch(uri)
	sub, _, err := f.hold(t, s, uri, testSource(), watch)
	require.NoError(t, err)
	f.table.establish(sub)
	return watch, sub
}

// nextReadmission waits for the table to hand over a subscription to be admitted again, as it does for the relay.
func (f *tableFixture) nextReadmission(t *testing.T) *subscription {
	t.Helper()
	select {
	case sub := <-f.readmits:
		return sub
	case <-time.After(eventTimeout):
		t.Fatal("the table handed over no subscription to be admitted again")
		return nil
	}
}

// stick starts the watch of a subscription of s to uri on a provider that does not return until block is closed, and gives the
// request up once the provider was called: the call of the provider's watch is outstanding and holds nothing else.
func (f *tableFixture) stick(t *testing.T, s *tableSession, uri string, block chan struct{}) *recordedWatch {
	t.Helper()
	watch := newRecordedWatch(uri)
	watch.block = block
	sub, created, err := f.table.reserve(s.server, s.owner, uri, testSource(), f.policy)
	require.NoError(t, err)
	require.True(t, created)
	ctx, cancel := context.WithCancel(t.Context())
	var startErr error
	var done sync.WaitGroup
	done.Go(func() { startErr = f.table.start(ctx, sub, watch.start) })
	<-watch.begun
	cancel()
	done.Wait()
	require.ErrorIs(t, startErr, context.Canceled)
	return watch
}

// leave gives up the subscription of s to uri as a request to unsubscribe does, and answers what the request does once the server
// has forgotten what the session held under the key.
func (f *tableFixture) leave(s *tableSession, uri string) func() {
	scope := new(forgetScope)
	f.table.leave(s.server, uri, scope)
	return func() { f.table.forgotten(scope) }
}

// next waits for a send, and answers the key of the subscription that it is for once the send has ended: what the table decides
// when a send ends, with a change that came meanwhile, is decided by then.
func (f *tableFixture) next(t *testing.T) string {
	t.Helper()
	select {
	case key := <-f.sent:
		f.table.sends.Wait()
		return key
	case <-time.After(eventTimeout):
		t.Fatal("nothing was sent")
		return ""
	}
}

// sentCount waits for the sends that run to end, and says how many there are that next did not take.
func (f *tableFixture) sentCount() int {
	f.table.sends.Wait()
	return len(f.sent)
}

// held says how many subscriptions, keys and sessions the table holds.
func (f *tableFixture) held() (int, int, int) {
	f.table.mu.Lock()
	defer f.table.mu.Unlock()
	return f.table.total, len(f.table.byKey), len(f.table.bySession)
}
