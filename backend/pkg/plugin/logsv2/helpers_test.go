package logsv2

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	logging "github.com/omniviewdev/plugin-sdk/log"
	logrecord "github.com/omniviewdev/plugin-sdk/log/logtest"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
)

// These tests stand a plugin in with a fake provider of the SDK's Provider interface: what its calls answer and what its stream sends are what a test writes, so that the order in which a frame and a reply
// reach the host is the test's. The wire the window sees is read back into structs written here, from the documented shape (doc.go), and never into the types of the code under test.

const (
	testPlugin     = "logs-plugin"
	testConnection = "route"
	// awaitLimit bounds a wait for something that must happen. It is a failure bound and never an outcome: the tests that depend on time move a fake clock.
	awaitLimit = 10 * time.Second
	// sdkCloseWait is how long the SDK's manager waits for the goroutines of a session before its CloseSession returns.
	sdkCloseWait = 10 * time.Second
)

// windowRecorder is the controller's emitter in a test: it keeps what the window would receive, in order.
type windowRecorder struct {
	mu      sync.Mutex
	events  []emitted
	changed chan struct{}
	// gate, when set, is waited on by every Emit: a window that does not take what it is sent.
	gate chan struct{}
	// waiting is how many Emit calls are waiting on the gate.
	waiting int
}

type emitted struct {
	topic   string
	payload string
}

func newWindowRecorder() *windowRecorder { return &windowRecorder{changed: make(chan struct{})} }

func (w *windowRecorder) Emit(topic string, data ...any) {
	w.mu.Lock()
	gate := w.gate
	if gate != nil {
		w.waiting++
		close(w.changed)
		w.changed = make(chan struct{})
	}
	w.mu.Unlock()
	if gate != nil {
		<-gate
		w.mu.Lock()
		w.waiting--
		w.mu.Unlock()
	}
	payload := ""
	if len(data) == 1 {
		payload, _ = data[0].(string)
	}
	w.mu.Lock()
	w.events = append(w.events, emitted{topic: topic, payload: payload})
	close(w.changed)
	w.changed = make(chan struct{})
	w.mu.Unlock()
}

// holdBack makes every Emit wait for the returned release: the window stops taking events.
func (w *windowRecorder) holdBack() func() {
	gate := make(chan struct{})
	w.mu.Lock()
	w.gate = gate
	w.mu.Unlock()
	var once sync.Once
	return func() { once.Do(func() { close(gate) }) }
}

// awaitHeld returns once n Emit calls are waiting for the window to take them.
func (w *windowRecorder) awaitHeld(t *testing.T, n int) {
	t.Helper()
	deadline := time.NewTimer(awaitLimit)
	defer deadline.Stop()
	for {
		w.mu.Lock()
		held, changed := w.waiting, w.changed
		w.mu.Unlock()
		if held == n {
			return
		}
		select {
		case <-changed:
		case <-deadline.C:
			t.Fatalf("timed out waiting for %d emits held back; %d are", n, held)
		}
	}
}

func (w *windowRecorder) all() []emitted {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.events)
}

// await returns the events once done holds for them, and fails the test when it does not within awaitLimit.
func (w *windowRecorder) await(t *testing.T, what string, done func([]emitted) bool) []emitted {
	t.Helper()
	deadline := time.NewTimer(awaitLimit)
	defer deadline.Stop()
	for {
		w.mu.Lock()
		events := slices.Clone(w.events)
		changed := w.changed
		w.mu.Unlock()
		if done(events) {
			return events
		}
		select {
		case <-changed:
		case <-deadline.C:
			t.Fatalf("timed out waiting for %s; the window got %d events: %s", what, len(events), describe(events))
		}
	}
}

func describe(events []emitted) string {
	var b strings.Builder
	for _, e := range events {
		fmt.Fprintf(&b, "\n  %s %s", e.topic, e.payload)
	}
	return b.String()
}

// The wire the window reads (doc.go), as a test decodes it.
type wireEntry struct {
	N      uint32            `json:"n"`
	Origin uint32            `json:"origin"`
	ID     string            `json:"id"`
	Label  string            `json:"label"`
	Labels map[string]string `json:"labels"`
	Replay bool              `json:"replay"`
}

type wireLine struct {
	N      uint32 `json:"n"`
	TS     int64  `json:"ts"`
	Text   string `json:"text"`
	Level  int    `json:"level"`
	Origin int    `json:"origin"`
	Replay bool   `json:"replay"`
}

type wireLines struct {
	Seq     uint64         `json:"seq"`
	Sources []wireEntry    `json:"sources"`
	Lines   []wireLine     `json:"lines"`
	Dropped map[string]int `json:"dropped"`
}

// linesTopic and eventTopic are the names the window listens on for a session.
func linesTopic(session string) string { return "core/logs2/lines/" + session }
func eventTopic(session string) string { return "core/logs2/event/" + session }

// linesOf decodes the lines payloads of one session, in the order they were emitted.
func linesOf(t *testing.T, events []emitted, session string) []wireLines {
	t.Helper()
	var out []wireLines
	for _, e := range events {
		if e.topic != linesTopic(session) {
			continue
		}
		var payload wireLines
		require.NoError(t, json.Unmarshal([]byte(e.payload), &payload), e.payload)
		out = append(out, payload)
	}
	return out
}

// textsOf is the text of every line of the payloads, in order.
func textsOf(payloads []wireLines) []string {
	var texts []string
	for _, p := range payloads {
		for _, l := range p.Lines {
			texts = append(texts, l.Text)
		}
	}
	return texts
}

// kindsOf is, for the events of one session in order, "lines" for a lines payload and the "type" of an event.
func kindsOf(t *testing.T, events []emitted, session string) []string {
	t.Helper()
	var kinds []string
	for _, e := range events {
		switch e.topic {
		case linesTopic(session):
			kinds = append(kinds, "lines")
		case eventTopic(session):
			var event struct {
				Type string `json:"type"`
			}
			require.NoError(t, json.Unmarshal([]byte(e.payload), &event), e.payload)
			kinds = append(kinds, event.Type)
		}
	}
	return kinds
}

// fakeClock moves only when a test moves it. A timer's function runs in the goroutine of Advance, with no lock of the clock held.
type fakeClock struct {
	mu      sync.Mutex
	now     time.Time
	timers  []*fakeTimer
	changed chan struct{}
}

type fakeTimer struct {
	clock *fakeClock
	at    time.Time
	f     func()
	live  bool
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2030, time.January, 1, 0, 0, 0, 0, time.UTC), changed: make(chan struct{})}
}

func (c *fakeClock) AfterFunc(d time.Duration, f func()) timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &fakeTimer{clock: c, at: c.now.Add(d), f: f, live: true}
	c.timers = append(c.timers, t)
	close(c.changed)
	c.changed = make(chan struct{})
	return t
}

func (t *fakeTimer) Stop() bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	was := t.live
	t.live = false
	return was
}

// Advance moves the clock by d and runs the function of every timer that falls due, in the order of their instants.
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	target := c.now.Add(d)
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

// awaitTimers returns once n timers are pending: the code under test arms them in a goroutine of its own.
func (c *fakeClock) awaitTimers(t *testing.T, n int) {
	t.Helper()
	deadline := time.NewTimer(awaitLimit)
	defer deadline.Stop()
	for {
		c.mu.Lock()
		changed := c.changed
		c.mu.Unlock()
		if c.pending() == n {
			return
		}
		select {
		case <-changed:
		case <-deadline.C:
			t.Fatalf("timed out waiting for %d pending timers; there are %d", n, c.pending())
		}
	}
}

// providerCall is a call the fake provider received.
type providerCall struct {
	name       string
	session    string
	connection string
	ctx        context.Context
	// ctxErr is the error of the call's context when the call was made: the context of a call that is over has been cancelled by whoever made it.
	ctxErr error
	arg    any
}

// fakeProvider is a plugin of contract v2. Every call answers what its hook says, or a plain default; its stream is written by the test.
type fakeProvider struct {
	t testing.TB

	mu           sync.Mutex
	resources    []sdklogs.ResourceInfo
	resourcesErr error
	calls        []providerCall

	// create, closeSession and the like replace the default answer of a call.
	// sourcePage, when set, is what ListSources answers.
	sourcePage   *sdklogs.SourcePage
	create       func(pc *sdktypes.PluginContext, opts sdklogs.CreateSessionOptions) (*sdklogs.Session, error)
	closeSession func(pc *sdktypes.PluginContext, id string) error
	sessions     map[string]*sdklogs.Session
	// strictClose makes the close of a session that the plugin does not hold fail with NOT_FOUND, as the SDK's manager does.
	strictClose bool

	streamErr error
	// streamCalls counts every call of Stream, the refused ones included.
	streamCalls int
	streamCtx   context.Context
	in          <-chan sdklogs.StreamInput
	out         chan sdklogs.StreamOutput
	closeOut    *sync.Once
	opened      int
}

func newFakeProvider(t testing.TB) *fakeProvider {
	return &fakeProvider{t: t, sessions: map[string]*sdklogs.Session{}}
}

func (p *fakeProvider) record(ctx context.Context, name, session string, pc *sdktypes.PluginContext, arg any) {
	connection := ""
	if pc != nil && pc.Connection != nil {
		connection = pc.Connection.ID
	}
	p.mu.Lock()
	p.calls = append(p.calls, providerCall{name: name, session: session, connection: connection, ctx: ctx, ctxErr: ctx.Err(), arg: arg})
	p.mu.Unlock()
}

func pluginContext(pc *sdktypes.PluginContext) context.Context {
	if pc == nil || pc.Context == nil {
		return context.Background()
	}
	return pc.Context
}

// callsOf is the calls of one name, in order.
func (p *fakeProvider) callsOf(name string) []providerCall {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []providerCall
	for _, c := range p.calls {
		if c.name == name {
			out = append(out, c)
		}
	}
	return out
}

func (p *fakeProvider) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.calls)
}

func (p *fakeProvider) GetSupportedResources(pc *sdktypes.PluginContext) ([]sdklogs.ResourceInfo, error) {
	p.record(pluginContext(pc), "GetSupportedResources", "", pc, nil)
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.resources), p.resourcesErr
}

func (p *fakeProvider) CreateSession(pc *sdktypes.PluginContext, opts sdklogs.CreateSessionOptions) (*sdklogs.Session, error) {
	p.record(pluginContext(pc), "CreateSession", opts.SessionID, pc, opts)
	p.mu.Lock()
	hook := p.create
	p.mu.Unlock()
	if hook != nil {
		return hook(pc, opts)
	}
	return p.register(opts), nil
}

// register makes the session of a creation at the plugin: it holds it from then on, and answers its snapshot.
func (p *fakeProvider) register(opts sdklogs.CreateSessionOptions) *sdklogs.Session {
	session := &sdklogs.Session{
		ID: opts.SessionID, Options: opts.Options, Status: sdklogs.SessionActive, ReplayMarkers: opts.Options.ReplayMarkers,
		CreatedAt: time.Date(2030, time.January, 1, 0, 0, 0, 0, time.UTC),
	}
	p.mu.Lock()
	p.sessions[opts.SessionID] = session
	p.mu.Unlock()
	return session
}

// holds says whether the plugin holds the session: whether it is running there.
func (p *fakeProvider) holds(sessionID string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, ok := p.sessions[sessionID]
	return ok
}

func (p *fakeProvider) UpdateSelection(
	pc *sdktypes.PluginContext, sessionID string, selection sdklogs.SourceSelection, limit int32,
) (sdklogs.SelectionResult, error) {
	p.record(pluginContext(pc), "UpdateSelection", sessionID, pc, selection)
	return sdklogs.SelectionResult{Revision: 7, Limit: limit}, nil
}

func (p *fakeProvider) ListSources(pc *sdktypes.PluginContext, sessionID string, req sdklogs.ListSourcesRequest) (*sdklogs.SourcePage, error) {
	p.record(pluginContext(pc), "ListSources", sessionID, pc, req)
	p.mu.Lock()
	page := p.sourcePage
	p.mu.Unlock()
	if page != nil {
		return page, nil
	}
	return &sdklogs.SourcePage{Next: "after:" + req.Cursor, Revision: 3}, nil
}

func (p *fakeProvider) ListFacetValues(
	pc *sdktypes.PluginContext, sessionID string, req sdklogs.FacetValuesRequest,
) (*sdklogs.FacetValuePage, error) {
	p.record(pluginContext(pc), "ListFacetValues", sessionID, pc, req)
	return &sdklogs.FacetValuePage{Next: "after:" + req.Cursor}, nil
}

func (p *fakeProvider) GetSession(pc *sdktypes.PluginContext, sessionID string) (*sdklogs.Session, error) {
	p.record(pluginContext(pc), "GetSession", sessionID, pc, nil)
	p.mu.Lock()
	defer p.mu.Unlock()
	session, ok := p.sessions[sessionID]
	if !ok {
		return nil, resourcev2.NewError("NOT_FOUND", "Log session was not found.")
	}
	return session, nil
}

func (p *fakeProvider) ListSessions(pc *sdktypes.PluginContext) ([]*sdklogs.Session, error) {
	p.record(pluginContext(pc), "ListSessions", "", pc, nil)
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []*sdklogs.Session
	for _, id := range sortedKeys(p.sessions) {
		out = append(out, p.sessions[id])
	}
	return out, nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func (p *fakeProvider) CloseSession(pc *sdktypes.PluginContext, sessionID string) error {
	p.record(pluginContext(pc), "CloseSession", sessionID, pc, nil)
	p.mu.Lock()
	hook := p.closeSession
	_, held := p.sessions[sessionID]
	delete(p.sessions, sessionID)
	strict := p.strictClose
	p.mu.Unlock()
	if hook != nil {
		return hook(pc, sessionID)
	}
	if strict && !held {
		return resourcev2.NewError("NOT_FOUND", "Log session was not found.")
	}
	return nil
}

// Stream is the provider's one stream: a second one while the first is open is refused, as the SDK's manager refuses it.
func (p *fakeProvider) Stream(ctx context.Context, in <-chan sdklogs.StreamInput) (<-chan sdklogs.StreamOutput, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.streamCalls++
	if p.streamErr != nil {
		return nil, p.streamErr
	}
	if p.streamCtx != nil && p.streamCtx.Err() == nil {
		return nil, resourcev2.NewError("CONFLICT", "A log stream is already open: the sessions of a plugin share one.")
	}
	out := make(chan sdklogs.StreamOutput)
	closeOut := new(sync.Once)
	p.streamCtx, p.in, p.out, p.closeOut = ctx, in, out, closeOut
	p.opened++
	// A client closes its output when the context of its stream ends.
	go func() {
		<-ctx.Done()
		closeOut.Do(func() { close(out) })
	}()
	return out, nil
}

// send hands a frame to the host and returns once the host has taken it.
func (p *fakeProvider) send(o sdklogs.StreamOutput) {
	p.t.Helper()
	p.mu.Lock()
	out, ctx := p.out, p.streamCtx
	p.mu.Unlock()
	if out == nil {
		p.t.Fatalf("the plugin has no open stream")
	}
	deadline := time.NewTimer(awaitLimit)
	defer deadline.Stop()
	select {
	case out <- o:
	case <-ctx.Done():
		p.t.Fatalf("the host ended the stream before it took the frame")
	case <-deadline.C:
		p.t.Fatalf("the host did not take the frame")
	}
}

// settle returns once the host has handled every frame sent before it: a frame that carries nothing is taken only when the host is done with the one before.
func (p *fakeProvider) settle() {
	p.t.Helper()
	p.send(sdklogs.StreamOutput{})
}

// breakStream is what a client does when its stream breaks while its context lives: the last message carries the error, and the output closes after it.
func (p *fakeProvider) breakStream(err error) {
	p.t.Helper()
	p.send(sdklogs.StreamOutput{Err: err})
	p.endStream()
}

// endStream closes the output with no error, as a client does for a stream the server ended cleanly.
func (p *fakeProvider) endStream() {
	p.mu.Lock()
	out, closeOut := p.out, p.closeOut
	p.mu.Unlock()
	closeOut.Do(func() { close(out) })
}

func (p *fakeProvider) streamsOpened() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.opened
}

// streamEnded reports whether the context of the open stream has ended, and whether its input has closed.
func (p *fakeProvider) streamEnded() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.streamCtx != nil && p.streamCtx.Err() != nil
}

// streamAttempts is how many times the host asked the provider for its stream, the refused ones included.
func (p *fakeProvider) streamAttempts() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.streamCalls
}

// inputClosed reports whether the host closed the input of the open stream.
func (p *fakeProvider) inputClosed() bool {
	p.mu.Lock()
	in := p.in
	p.mu.Unlock()
	select {
	case _, open := <-in:
		return !open
	default:
		return false
	}
}

// fakeConnections is the host's connection reader: every connection exists, and each lookup is written down.
type fakeConnections struct {
	mu      sync.Mutex
	looked  []string
	missing map[string]bool
}

func (f *fakeConnections) GetConnection(_ context.Context, pluginID, connectionID string) (sdktypes.Connection, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.looked = append(f.looked, pluginID+"/"+connectionID)
	if f.missing[connectionID] {
		return sdktypes.Connection{}, resourcev2.NewError("NOT_FOUND", "Connection was not found.")
	}
	return sdktypes.Connection{ID: connectionID}, nil
}

// frontWindow is a window of the application as Wails gives it to a call: it has a number, and it runs the callbacks of its closing event when it closes. The host's realm admits it and hears of it closing.
type frontWindow struct {
	application.Window
	id      uint
	mu      sync.Mutex
	closing []func(*application.WindowEvent)
}

func newFrontWindow(id uint) *frontWindow { return &frontWindow{id: id} }

func (w *frontWindow) ID() uint { return w.id }

func (w *frontWindow) OnWindowEvent(_ events.WindowEventType, callback func(*application.WindowEvent)) func() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closing = append(w.closing, callback)
	return func() {}
}

// close is the window closing: the realm retires it, and tells everything that holds something for it.
func (w *frontWindow) close() {
	w.mu.Lock()
	callbacks := slices.Clone(w.closing)
	w.mu.Unlock()
	for _, callback := range callbacks {
		callback(nil)
	}
}

// calling is the context of a call that the window makes, as the binding gives it to a service.
func (w *frontWindow) calling(ctx context.Context) context.Context {
	return context.WithValue(ctx, application.WindowKey, w)
}

// host is a controller that serves one plugin, with the fakes that stand around it.
type host struct {
	t        *testing.T
	ctrl     *controller
	window   *windowRecorder
	clock    *fakeClock
	provider *fakeProvider
	conns    *fakeConnections
	logged   *logrecord.RecordingSink
	// realm issues the windows of the host; front is the window whose calls the tests make, unless they name another.
	realm *invocation.WindowRealm
	front *frontWindow
}

func newHost(t *testing.T) *host {
	t.Helper()
	h := &host{
		t: t, window: newWindowRecorder(), clock: newFakeClock(), provider: newFakeProvider(t), conns: &fakeConnections{},
		logged: &logrecord.RecordingSink{}, realm: invocation.NewWindowRealm(nil), front: newFrontWindow(1),
	}
	logger := logging.New(logging.Config{Backend: logging.NewSinkBackend(h.logged)})
	ctrl, ok := NewController(logger, h.conns).(*controller)
	require.True(t, ok, "NewController returns the controller")
	ctrl.emitter = h.window
	ctrl.clock = h.clock
	ctrl.ctx = t.Context()
	h.ctrl = ctrl
	t.Cleanup(func() {
		// A test may have held the window back: release it so that nothing waits on it as the controller stops.
		h.window.holdBack()()
		_ = ctrl.ServiceShutdown()
	})
	return h
}

// ctx is the context of a call that the front window makes.
func (h *host) ctx() context.Context { return h.front.calling(h.t.Context()) }

// backendWithout is the backend of a plugin that serves a capability other than the one asked for.
func backendWithout(capability capability.Capability) plugintypes.PluginBackend {
	other := "not-" + capability.String()
	return plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{other: struct{}{}}})
}

func backendOf(provider any) plugintypes.PluginBackend {
	return plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{sdklogs.PluginID: provider}})
}

// backendOfBoth is the backend of a plugin that serves contract v1 beside contract v2.
func backendOfBoth(provider any) plugintypes.PluginBackend {
	return plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{
		Providers: map[string]interface{}{capability.Log.String(): struct{}{}, sdklogs.PluginID: provider},
	})
}

// startPlugin starts the plugin of the host.
func (h *host) startPlugin() {
	h.t.Helper()
	require.NoError(h.t, h.ctrl.OnPluginStart(testPlugin, config.PluginMeta{ID: testPlugin}, backendOf(h.provider)))
}

// startOther starts another plugin of contract v2 and returns its provider.
func (h *host) startOther(id string) *fakeProvider {
	h.t.Helper()
	provider := newFakeProvider(h.t)
	require.NoError(h.t, h.ctrl.OnPluginStart(id, config.PluginMeta{ID: id}, backendOf(provider)))
	return provider
}

// createIn opens a session of the plugin on a connection the way the front window does, and returns its ID.
func (h *host) createIn(pluginID, connectionID string) string {
	h.t.Helper()
	return h.createFor(h.front, pluginID, connectionID)
}

// createFor opens a session of the plugin on a connection for a window, and returns its ID.
func (h *host) createFor(window *frontWindow, pluginID, connectionID string) string {
	h.t.Helper()
	id := uuid.NewString()
	session, err := h.ctrl.CreateSession(window.calling(h.t.Context()), pluginID, connectionID, sdklogs.CreateSessionOptions{
		SessionID: id,
		Origins:   []sdklogs.SourceOrigin{{ResourceKey: "workload", ResourceID: "w1"}},
		Selection: sdklogs.DefaultSelection(),
		Options:   sdklogs.LogSessionOptions{Follow: true},
	})
	require.NoError(h.t, err)
	require.Equal(h.t, id, session.ID)
	return id
}

// create opens a session of the plugin of the host on its connection.
func (h *host) create() string { h.t.Helper(); return h.createIn(testPlugin, testConnection) }

// indexed reports whether the controller's index holds the session.
func (h *host) indexed(id string) bool {
	h.ctrl.mu.RLock()
	defer h.ctrl.mu.RUnlock()
	_, ok := h.ctrl.sessions[id]
	return ok
}

// A few frames, as the SDK's manager sends them.

func entry(n uint32, id string, replay bool) sdklogs.SourceEntry {
	return sdklogs.SourceEntry{
		N: n, Ref: sdklogs.SourceRef{ID: id}, Label: id + " (label)", Labels: map[string]string{"pod": id, "container": "main"}, Replay: replay,
	}
}

func line(n uint32, text string) sdklogs.LogLine {
	return sdklogs.LogLine{
		N: n, TimestampMicros: 1_764_000_000_000_000 + int64(n), Content: []byte(text),
		Level: sdklogs.LogLevelInfo, Origin: sdklogs.LogLineOriginCurrent,
	}
}

func batchOf(session string, entries []sdklogs.SourceEntry, lines ...sdklogs.LogLine) sdklogs.StreamOutput {
	return sdklogs.StreamOutput{SessionID: session, Batch: &sdklogs.LogLineBatch{Sources: entries, Lines: lines}}
}

func eventOf(session string, event sdklogs.Event) sdklogs.StreamOutput {
	return sdklogs.StreamOutput{SessionID: session, Event: &event}
}
