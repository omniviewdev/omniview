package signalbind_test

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/omniview/backend/pkg/checks/signalbind"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
)

const (
	plugin  = "fixture-plugin"
	widgets = "widgets"
	gadgets = "gadgets"
	usage   = "cpu.usage"
	busy    = plugin + "/widget.busy"
	quarter = 15 * time.Minute
)

// sample is what the fake hub says of one subject.
type sample struct {
	value float64
	// slope is added for each point of a window.
	slope float64
	// missing are the places of the grid of a window that have no value. A negative one counts from the end.
	missing []int
	status  signals.Status
	// age is how old the sample of a current read is.
	age time.Duration
	// series is how many more series the answer holds for the subject.
	series int
	cut    []signals.Cause
}

// call is one call that the fake hub received.
type call struct {
	kind       string
	connection string
	ids        []string
	at         time.Time
	query      hubsignals.QueryRequest
	mode       hubsignals.ReadMode
	current    func() error
	background bool
	host       bool
}

// fakeHub answers the three calls of the hub from what a test set.
type fakeHub struct {
	mu          sync.Mutex
	descriptors []signals.Descriptor
	provider    access.Key
	claim       signals.Status
	catalogErr  error
	readErr     func(ids []string) error
	sample      func(connection, id string) sample
	held        chan struct{}
	calls       []call
	// providers serve a signal from another connection than provider, and delay is how long a read of values takes.
	providers map[string]access.Key
	// alternatives are other connections that claim a signal, which a catalog does not select.
	alternatives map[string]access.Key
	delay        time.Duration
	failures     []hubsignals.CatalogFailure
	// live changes what the catalog of the live claims says, and not that of a type.
	live     func(*hubsignals.Catalog)
	refuses  func(connection string) error
	sessions []*fakeSession
	openErr  error
	// stuck keeps every Open from returning while its session is held.
	stuck     bool
	inflight  map[string]int
	most      int
	mostOfOne int
}

func newFakeHub() *fakeHub {
	h := new(fakeHub)
	h.descriptors = []signals.Descriptor{descriptor(usage, unit.Ratio, 0)}
	h.claim = signals.StatusOK
	h.sample = func(string, string) sample { return sample{value: 0.5} }
	h.inflight = make(map[string]int)
	return h
}

func descriptor(id string, of unit.ID, interval time.Duration) signals.Descriptor {
	var d signals.Descriptor
	d.ID, d.Kind, d.Unit, d.MinInterval = id, signals.KindSeries, of, interval
	return d
}

func (h *fakeHub) set(change func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	change()
}

// hold makes every call that comes after it wait for the release or for its context.
func (h *fakeHub) hold() func() {
	held := make(chan struct{})
	h.set(func() { h.held = held })
	return sync.OnceFunc(func() {
		h.set(func() {
			if h.held == held {
				h.held = nil
			}
		})
		close(held)
	})
}

// enter logs a call and waits for the gate.
func (h *fakeHub) enter(ctx context.Context, c call) (func(), error) {
	h.mu.Lock()
	h.calls = append(h.calls, c)
	total := 1
	for _, n := range h.inflight {
		total += n
	}
	h.inflight[c.connection]++
	h.most, h.mostOfOne = max(h.most, total), max(h.mostOfOne, h.inflight[c.connection])
	held, delay := h.held, h.delay
	h.mu.Unlock()
	leave := func() { h.set(func() { h.inflight[c.connection]-- }) }
	if delay > 0 && c.kind != "catalog" {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return leave, context.Cause(ctx)
		}
	}
	if held == nil {
		return leave, nil
	}
	select {
	case <-held:
		return leave, nil
	case <-ctx.Done():
		return leave, context.Cause(ctx)
	}
}

func callOf(kind string, caller invocation.Principal, subjects []signals.QuerySubject) call {
	ids := make([]string, len(subjects))
	for i := range subjects {
		// The subject of a whole connection names no object.
		if reference := subjects[i].Subject.Reference; reference != nil {
			ids[i] = reference.Address.ID
		}
	}
	return call{
		kind: kind, connection: subjects[0].Subject.Route.Connection, ids: ids, at: time.Now(),
		host: caller.Kind() == invocation.KindHost,
	}
}

func (h *fakeHub) Catalog(ctx context.Context, caller invocation.Principal, request hubsignals.CatalogRequest) (hubsignals.Catalog, error) {
	c := callOf("catalog", caller, []signals.QuerySubject{request.Subject})
	c.current = request.Current
	leave, err := h.enter(ctx, c)
	defer leave()
	h.mu.Lock()
	defer h.mu.Unlock()
	var out hubsignals.Catalog
	if err != nil {
		return out, err
	}
	if h.catalogErr != nil {
		return out, h.catalogErr
	}
	if h.refuses != nil {
		if err = h.refuses(c.connection); err != nil {
			return out, err
		}
	}
	out.Failures = h.failures
	provider := h.provider
	if provider == (access.Key{}) {
		provider = access.Key{Plugin: request.Subject.PluginID, Connection: request.Subject.Subject.Route.Connection}
	}
	for _, d := range h.descriptors {
		from := provider
		if other, ok := h.providers[d.ID]; ok {
			from = other
		}
		choice := hubsignals.Choice{Selected: hubsignals.Claim{Descriptor: d, Provider: from, Status: h.claim}}
		if other, ok := h.alternatives[d.ID]; ok {
			choice.Alternatives = []hubsignals.Claim{{Descriptor: d, Provider: other, Status: h.claim}}
		}
		out.Descriptors = append(out.Descriptors, choice)
	}
	if h.live != nil && request.Live {
		h.live(&out)
	}
	return out, nil
}

func (h *fakeHub) Query(ctx context.Context, caller invocation.Principal, request hubsignals.QueryRequest) (hubsignals.Answer, error) {
	c := callOf("current", caller, request.Subjects)
	c.query, c.background = request, request.Background
	leave, err := h.enter(ctx, c)
	defer leave()
	var out hubsignals.Answer
	if err != nil {
		return out, err
	}
	if err = h.refusal(c.ids); err != nil {
		return out, err
	}
	at := request.Window.Current.At
	for i := range request.Subjects {
		s := h.sampleOf(c.connection, c.ids[i])
		if s.status != "" {
			out.NoData = append(out.NoData, hubsignals.NoData{Frame: len(out.Frames), Subject: i, Signal: 0})
			out.Frames = append(out.Frames, signals.NoData(signals.KindNumeric, s.status, "hostile provider text"))
			continue
		}
		for range s.series + 1 {
			frame := hubtest.NumericFrame(hubtest.Source(plugin), usage, request.Subjects[i:i+1], []float64{s.value}, at-s.age.Microseconds())
			frame.Meta.Truncated = signals.Cut(s.cut...)
			frame.Meta.Subjects[0].AddressKey = addressKey(request.Subjects[i])
			out.Frames = append(out.Frames, frame)
		}
	}
	return out, nil
}

func (h *fakeHub) Read(ctx context.Context, caller invocation.Principal, request hubsignals.ReadRequest) (hubsignals.ReadAnswer, error) {
	c := callOf("window", caller, request.Subjects)
	c.query, c.mode, c.background = request.QueryRequest, request.Mode, request.Background
	leave, err := h.enter(ctx, c)
	defer leave()
	var out hubsignals.ReadAnswer
	if err != nil {
		return out, err
	}
	if err = h.refusal(c.ids); err != nil {
		return out, err
	}
	grid := request.Window.Range
	for i := range request.Subjects {
		s := h.sampleOf(c.connection, c.ids[i])
		if s.status != "" {
			out.NoData = append(out.NoData, hubsignals.NoData{Frame: len(out.Frames), Subject: i, Signal: 0})
			out.Frames = append(out.Frames, signals.NoData(signals.KindSeries, s.status, "hostile provider text"))
			continue
		}
		for range s.series + 1 {
			out.Summaries = append(out.Summaries, summary(s, request.Subjects[i], grid))
		}
	}
	return out, nil
}

func summary(s sample, subject signals.QuerySubject, grid *signals.Window) hubsignals.Summary {
	var out hubsignals.Summary
	var entry signals.SubjectEntry
	entry.PluginID, entry.Subject, entry.AddressKey = subject.PluginID, subject.Subject, addressKey(subject)
	out.Meta.Subjects = []signals.SubjectEntry{entry}
	out.Meta.Status = signals.StatusOK
	out.Meta.Truncated = signals.Cut(s.cut...)
	points := int((grid.To-grid.From)/grid.Step) + 1
	gone := make(map[int]bool, len(s.missing))
	for _, i := range s.missing {
		gone[(i+points)%points] = true
	}
	out.Rows = points
	sum, n := 0.0, 0
	for i := range points {
		if gone[i] {
			out.Gaps++
			continue
		}
		v, t := s.value+s.slope*float64(i), grid.From+int64(i)*grid.Step
		if n == 0 {
			out.First, out.FirstAt, out.Min, out.Max = v, t, v, v
		}
		out.Last, out.LastAt, out.Min, out.Max = v, t, math.Min(out.Min, v), math.Max(out.Max, v)
		sum, n = sum+v, n+1
	}
	if n > 0 {
		out.Mean = sum / float64(n)
	}
	return out
}

func addressKey(subject signals.QuerySubject) string {
	key, err := resourcev2.AddressKey(subject.Subject.Reference.Address)
	if err != nil {
		panic(err)
	}
	return key
}

func (h *fakeHub) refusal(ids []string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.readErr == nil {
		return nil
	}
	return h.readErr(ids)
}

func (h *fakeHub) sampleOf(connection, id string) sample {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sample(connection, id)
}

func (h *fakeHub) log() []call {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.calls)
}

// reads are the calls that read values, in the order they came.
func (h *fakeHub) reads() []call {
	return slices.DeleteFunc(h.log(), func(c call) bool { return c.kind != "current" && c.kind != "window" })
}

func (h *fakeHub) forget() { h.set(func() { h.calls = nil }) }

// fakeHost says which connections there are.
type fakeHost struct {
	mu      sync.Mutex
	routes  map[string]signalbind.Route
	off     map[access.Key]bool
	silent  map[string]bool
	retired map[string]bool
	// generation is moved to replace a population.
	generation map[string]int
	// routing is called once, inside the next Route.
	routing func()
}

func (h *fakeHost) Route(connection string) (signalbind.Route, bool) {
	h.mu.Lock()
	route, ok := h.routes[connection]
	routing := h.routing
	h.routing = nil
	h.mu.Unlock()
	if routing != nil {
		routing()
	}
	return route, ok
}

func (h *fakeHost) Connected(key access.Key) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.off[key]
}

func (h *fakeHost) Serves(pluginID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.silent[pluginID]
}

func (h *fakeHost) Population(connection, typ string) func() error {
	key := connection + "/" + typ
	h.mu.Lock()
	defer h.mu.Unlock()
	taken := h.generation[key]
	return func() error {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.generation[key] != taken || h.retired[key] {
			return context.Canceled
		}
		return nil
	}
}

func (h *fakeHost) set(change func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	change()
}

// stubEngine says what the checks read, and records what it is asked to judge again.
type stubEngine struct {
	mu       sync.Mutex
	reads    map[string][]checks.Read
	rejudged map[string][]string
}

func (e *stubEngine) Reads(connection string) []checks.Read {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.reads[connection])
}

func (e *stubEngine) Rejudge(connection string, ids []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.rejudged[connection] = append(e.rejudged[connection], ids...)
}

// taken returns what was judged again since the last call.
func (e *stubEngine) taken(connection string) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	ids := e.rejudged[connection]
	delete(e.rejudged, connection)
	return ids
}

// metric is one read of the signal by a check: its current value for a window of zero, and an aggregate of the window otherwise.
func metric(id, typ, signal string, aggregate check.Aggregate, window time.Duration) checks.Read {
	declared := &check.Metric{Signal: signal, Aggregate: aggregate, Window: ""}
	if window > 0 {
		declared.Window = window.String()
	}
	return checks.Read{Check: id, Type: typ, Name: "cpu", Binding: check.Binding{Metric: declared}, Window: window}
}

// listing is told of a listing of subjects.
type listing func(connection, typ string) error

// listed gives the subjects of memports the authority that an object of a host has, which the hub asks of a subject.
type listed struct {
	*memports.Inputs
	// listing is told of each listing before it is made, and fails it.
	listing *atomic.Pointer[listing]
}

func (l listed) Subjects(ctx context.Context, connection checks.Connection, typ string, visit func([]checks.Subject) bool) error {
	if l.listing != nil {
		if told := l.listing.Load(); told != nil {
			if err := (*told)(connection.ID, typ); err != nil {
				return err
			}
		}
	}
	return l.Inputs.Subjects(ctx, connection, typ, func(batch []checks.Subject) bool {
		out := slices.Clone(batch)
		for i := range out {
			out[i].Reference.Address.Authority = "authority-of-" + connection.ID
		}
		return visit(out)
	})
}

// world is a binder over the fakes. It lives in a synctest bubble, so its clock is the bubble's.
type world struct {
	t      *testing.T
	hub    *fakeHub
	host   *fakeHost
	inputs *memports.Inputs
	engine *stubEngine
	saved  []hubsignals.Binding
	// worded counts how often the binder said that the reasons of a connection changed.
	worded atomic.Int32
	binder *signalbind.Binder
	// listing is called at each listing of subjects, and fails it.
	listing atomic.Pointer[listing]
}

func (w *world) onListing(told listing) { w.listing.Store(&told) }

type savedBindings struct{ w *world }

func (s savedBindings) Bindings(subject access.Key) []hubsignals.Binding {
	return slices.DeleteFunc(slices.Clone(s.w.saved), func(b hubsignals.Binding) bool { return b.Subject != subject })
}

func newWorld(t *testing.T) *world {
	t.Helper()
	return worldOver(t, nil)
}

// worldOver is a world whose binder reads from hub, and from the fake of the world for a nil one.
func worldOver(t *testing.T, hub signalbind.Hub) *world {
	t.Helper()
	w := worldUnstarted(t, hub)
	w.binder.Start(w.engine)
	return w
}

// worldUnstarted is worldOver whose binder has no engine yet, so it reads nothing until Start.
func worldUnstarted(t *testing.T, hub signalbind.Hub) *world {
	t.Helper()
	w := &world{
		t: t, hub: newFakeHub(), inputs: memports.NewInputs(),
		host:   &fakeHost{routes: map[string]signalbind.Route{}, off: map[access.Key]bool{}, silent: map[string]bool{}, retired: map[string]bool{}, generation: map[string]int{}},
		engine: &stubEngine{reads: map[string][]checks.Read{}, rejudged: map[string][]string{}},
	}
	if hub == nil {
		hub = w.hub
	}
	w.binder = signalbind.New(t.Context(), signalbind.Config{
		Hub: hub, Inputs: listed{Inputs: w.inputs, listing: &w.listing}, Clock: checks.SystemClock(), Host: w.host, Saved: savedBindings{w: w},
		Worded: func(string) { w.worded.Add(1) },
	})
	t.Cleanup(func() {
		w.binder.Close()
		if violations := w.inputs.Violations(); len(violations) > 0 {
			t.Errorf("the binder changed what the adapter lent it: %v", violations)
		}
	})
	return w
}

func inWorld(t *testing.T, body func(t *testing.T, w *world)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) { body(t, newWorld(t)) })
}

func engineID(connection string) string { return "engine-" + connection }

// connect gives the host a connection with the objects, and the checks their reads, and tells the binder.
func (w *world) connect(connection string, reads []checks.Read, keys ...string) checks.Connection {
	w.t.Helper()
	c := checks.Connection{ID: engineID(connection), Provider: plugin}
	w.host.set(func() {
		w.host.routes[c.ID] = signalbind.Route{Connection: c, Key: access.Key{Plugin: plugin, Connection: connection}}
	})
	types := map[string]bool{}
	for _, read := range reads {
		types[read.Type] = true
	}
	for typ := range types {
		objects := make([]memports.Object, len(keys))
		for i, key := range keys {
			objects[i] = memports.Object{Key: key, Durable: true}
		}
		w.inputs.Put(c, typ, objects...)
	}
	w.change(c.ID, reads)
	return c
}

// change sets the reads of a connection and tells the binder, as the engine does.
func (w *world) change(id string, reads []checks.Read) {
	w.engine.mu.Lock()
	w.engine.reads[id] = reads
	w.engine.mu.Unlock()
	w.binder.Changed(id)
}

// pass lets the time of the bubble move on and waits until nothing runs.
func pass(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

func subjectOf(c checks.Connection, typ, key string) *checks.Subject {
	return &checks.Subject{
		Connection: c.ID, Provider: c.Provider, Type: typ, Key: key, Durable: true,
		Reference: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: c.Provider, Type: typ, ID: key}},
	}
}

func bindingRequest(read checks.Read) eval.BindingRequest {
	return eval.BindingRequest{Check: read.Check, Name: read.Name, Binding: read.Binding, Window: read.Window, Now: time.Now()}
}

// ask is what the binder answers for the read of one object now.
func (w *world) ask(c checks.Connection, key string, read checks.Read) eval.BindingValue {
	w.t.Helper()
	value, err := w.binder.Binding(w.t.Context(), subjectOf(c, read.Type, key), bindingRequest(read))
	if err != nil {
		w.t.Fatal(err)
	}
	return value
}

func (w *world) wantValue(c checks.Connection, key string, read checks.Read, want float64) {
	w.t.Helper()
	got := w.ask(c, key, read)
	if got.Reason != "" || got.Metric == nil || math.Abs(got.Metric.Value-want) > 1e-9 {
		w.t.Fatalf("%s of %s = %+v reason %q, want %v", read.Binding.Metric.Aggregate, key, got.Metric, got.Reason, want)
	}
}

func (w *world) wantReason(c checks.Connection, key string, read checks.Read, want check.Reason) {
	w.t.Helper()
	got := w.ask(c, key, read)
	if got.Reason != want || got.Metric != nil {
		w.t.Fatalf("%s of %s = %+v reason %q, want reason %q", read.Binding.Metric.Aggregate, key, got.Metric, got.Reason, want)
	}
}

// reasons are the reasons of the sources of a connection with the number of subjects of each, as map[reason:subjects].
func (w *world) reasons(c checks.Connection) string {
	out := make(map[signalbind.Reason]int)
	for _, s := range w.binder.Sources(c.ID) {
		out[s.Reason] += s.Subjects
	}
	return fmt.Sprint(out)
}
