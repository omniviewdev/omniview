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

// fakeWatch is a watch that the relay started on a provider: the function it was given to say that the resource changed, and
// whether it was stopped.
type fakeWatch struct {
	uri     string
	updated func()
	stopped chan struct{}
	stop    sync.Once
}

func newFakeWatch(uri string, updated func()) *fakeWatch {
	return &fakeWatch{uri: uri, updated: updated, stopped: make(chan struct{})}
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
}

func newWatchedResources(specs ...ResourceSpec) *watchedResources {
	return &watchedResources{fakeResources: newFakeResources(specs...), started: make(chan *fakeWatch, 1024)}
}

func (f *watchedResources) Watch(uri string, updated func()) func() {
	f.calls.Add(1)
	f.check()
	if f.watchHook != nil {
		f.watchHook(uri, updated)
	}
	w := newFakeWatch(uri, updated)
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
	}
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
	for session := range f.relay.server.Sessions() {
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
	// err, when set, is what the watch answers instead of starting.
	err error
	// cancelPanics makes the function that stops the watch panic after it records the stop.
	cancelPanics bool
	begun        chan struct{}
	stopped      chan struct{}
	stop         sync.Once
}

func newRecordedWatch(uri string) *recordedWatch {
	return &recordedWatch{uri: uri, begun: make(chan struct{}), stopped: make(chan struct{})}
}

func (r *recordedWatch) start(_ context.Context, updated func()) (func(), error) {
	r.updated = updated
	close(r.begun)
	if r.block != nil {
		<-r.block
	}
	if r.err != nil {
		return nil, r.err
	}
	return func() {
		r.stop.Do(func() { close(r.stopped) })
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

// tableFixture is the table of subscriptions on a clock that a test moves, with a send that records the URI it was asked for.
type tableFixture struct {
	table  *subscriptions
	clock  *fakeClock
	sent   chan string
	faults chan error
}

// newTableFixture builds a table. onSend, when set, runs in each send before it is recorded.
func newTableFixture(t *testing.T, onSend func(uri string)) *tableFixture {
	t.Helper()
	f := &tableFixture{clock: newFakeClock(), sent: make(chan string, 4096), faults: make(chan error, 16)}
	f.table = newSubscriptions(f.clock, func(uri string) {
		if onSend != nil {
			onSend(uri)
		}
		f.sent <- uri
	}, func(err error) { f.faults <- err })
	t.Cleanup(func() {
		f.table.close()
		f.table.cancelling.Wait()
	})
	return f
}

func (f *tableFixture) session(t *testing.T) *tableSession {
	t.Helper()
	ctx, end := context.WithCancel(context.Background())
	t.Cleanup(end)
	return &tableSession{server: new(mcp.ServerSession), owner: &authoritySession{id: "table-session", epoch: 0, ctx: ctx, cancel: end}, end: end}
}

// subscribe subscribes the session to uri with a watch that the test can look at, and answers it with what the table said.
func (f *tableFixture) subscribe(t *testing.T, s *tableSession, uri string) (*recordedWatch, bool, error) {
	t.Helper()
	watch := newRecordedWatch(uri)
	added, err := f.table.subscribe(t.Context(), s.server, s.owner, uri, watch.start)
	return watch, added, err
}

// next waits for a send, and answers the URI of it.
func (f *tableFixture) next(t *testing.T) string {
	t.Helper()
	select {
	case uri := <-f.sent:
		return uri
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

// held says how many subscriptions, URIs and sessions the table holds.
func (f *tableFixture) held() (int, int, int) {
	f.table.mu.Lock()
	defer f.table.mu.Unlock()
	return f.table.total, len(f.table.byURI), len(f.table.bySession)
}
