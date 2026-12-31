package resource

import (
	"context"
	"encoding/json"
	"io/fs"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/runs"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

const (
	createPlugin = "p1"
	createType   = "widget"
	createConn   = "local"
	createSecret = "hunter2-hunter2"
	pressOne     = "press-aaaaaaaaaaaaaaaaaaaaaaaa"
	pressTwo     = "press-bbbbbbbbbbbbbbbbbbbbbbbb"
	eventually   = 10 * time.Second
	often        = 2 * time.Millisecond
)

// createClock stands still until a test moves it.
type createClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*createTimer
	fired  int // Timers whose function has not returned yet.
}

type createTimer struct {
	d  time.Duration
	at time.Time
	f  func()
}

func (c *createClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *createClock) AfterFunc(d time.Duration, f func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	timer := &createTimer{d: d, at: c.now.Add(d), f: f}
	c.timers = append(c.timers, timer)
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		before := len(c.timers)
		c.timers = slices.DeleteFunc(c.timers, func(one *createTimer) bool { return one == timer })
		return len(c.timers) < before
	}
}

// looking says that a look is on its way, or that a timer went off and can still decide one. A look has its limit of 35 s from the moment that it is decided
// until the one that follows it is planned, so none is missed.
func (c *createClock) looking() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.fired > 0 || slices.ContainsFunc(c.timers, func(one *createTimer) bool { return one.d == 35*time.Second })
}

// passes lets the time of a timer go by, once it is set: one that is set later would wait for ever.
func (r *createRig) passes(d time.Duration) {
	r.t.Helper()
	require.Eventually(r.t, func() bool {
		r.clock.mu.Lock()
		defer r.clock.mu.Unlock()
		return slices.ContainsFunc(r.clock.timers, func(one *createTimer) bool { return one.d == d })
	}, eventually, often, "no timer of %s", d)
	r.clock.advance(d)
}

// still waits for the looks that are on their way.
func (r *createRig) still() {
	r.t.Helper()
	require.Eventually(r.t, func() bool { return !r.clock.looking() }, eventually, often)
}

// next is how long it is until the first timer is due.
func (c *createClock) next() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	first := time.Hour
	for _, one := range c.timers {
		first = min(first, max(one.at.Sub(c.now), time.Millisecond))
	}
	return first
}

func (c *createClock) advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	var due []*createTimer
	c.timers = slices.DeleteFunc(c.timers, func(one *createTimer) bool {
		if one.at.After(c.now) {
			return false
		}
		due = append(due, one)
		return true
	})
	c.fired += len(due)
	c.mu.Unlock()
	for _, one := range due {
		go func() {
			defer func() { c.mu.Lock(); c.fired--; c.mu.Unlock() }()
			one.f()
		}()
	}
}

type createClient struct{}

// createPlug is a plugin of the real SDK, whose backend is this struct. It outlives a restart of the host, as a backend does.
type createPlug struct {
	mu       sync.Mutex
	writes   bool
	facts    resourcev2.CreateFacts
	noReach  bool
	place    string
	placeErr error
	target   string
	hint     string
	dryRun   func(resourcev2.MutationRequest) (resourcev2.Record, error)
	exists   bool
	schemas  string // How it answers for the schema of its type: with none where this is empty, or a constant below.
	byName   bool   // Its lists can be asked for one name.
	listed   []types.Connection
	mutate   func(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error)
	create   func(context.Context, resourcev2.WriteRequest) (resourcev2.RunReport, error)
	observe  func(resourcev2.RunRef) (resourcev2.RunReport, error)
	sent     int
	looks    int
	// reads runs at each read of the catalog, where a test sets it.
	reads  func()
	starts int
	// check answers each check of the connection, where a test sets it.
	check func() error
}

func (p *createPlug) set(change func(*createPlug)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	change(p)
}

func (p *createPlug) count(of func(*createPlug) int) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return of(p)
}

func (p *createPlug) sends() int { return p.count(func(p *createPlug) int { return p.sent }) }
func (p *createPlug) seen() int  { return p.count(func(p *createPlug) int { return p.looks }) }

func (p *createPlug) connections() []types.Connection {
	p.mu.Lock()
	defer p.mu.Unlock()
	listed := slices.Clone(p.listed)
	for i := range listed {
		listed[i].Target = p.target
	}
	return listed
}

func (p *createPlug) checked() error {
	p.mu.Lock()
	check := p.check
	p.mu.Unlock()
	if check == nil {
		return nil
	}
	return check()
}

func createdRecord(address resourcev2.ResourceAddress) resourcev2.Record {
	record := canonicalTestRecord(address.Provider, address.Authority, address.Type, address.ID)
	record.Reference.Address = address
	return record
}

// listsByName has the lists of a type take one name, as those of many plugins do.
func listsByName(typ *resourcev2.ResourceType) {
	typ.QueryDimensions = append(typ.QueryDimensions, resourcev2.Dimension{Name: "name", SelectsID: true})
	for i := range typ.Capabilities {
		typ.Capabilities[i].Scope = append(slices.Clone(typ.Capabilities[i].Scope), resourcev2.ScopeConstraint{Dimension: "name", Match: resourcev2.ScopeAny})
	}
}

// describe is what a test has the plugin say of its type. The caller holds the lock.
func (p *createPlug) describe(typ *resourcev2.ResourceType) {
	if p.byName {
		listsByName(typ)
	}
	if p.hint != "" {
		typ.NativeAuthorityHint = &resourcev2.NativeAuthorityHint{Scheme: "test", ID: p.hint, Continuity: resourcev2.ContinuityConnectionLocal}
	}
}

// serve is a new process of the plugin.
func (p *createPlug) serve(t *testing.T) resourcev2.Provider {
	t.Helper()
	p.mu.Lock()
	writes, facts, noReach, dry := p.writes, p.facts, p.noReach, p.dryRun
	p.mu.Unlock()
	registration := resourcev2.Registration[createClient]{
		Type: createType,
		Get: func(_ context.Context, _ *createClient, in resourcev2.GetRequest) (resourcev2.Record, error) {
			p.mu.Lock()
			defer p.mu.Unlock()
			if !p.exists {
				return resourcev2.Record{}, resourcev2.NewError("NOT_FOUND", "None.")
			}
			return createdRecord(in.Reference.Address), nil
		},
		Mutate: func(ctx context.Context, _ *createClient, in resourcev2.MutationRequest) (resourcev2.Record, error) {
			p.mu.Lock()
			p.sent++
			answer := p.mutate
			p.mu.Unlock()
			if answer != nil {
				return answer(ctx, in)
			}
			return createdRecord(in.Reference.Address), nil
		},
	}
	if dry != nil {
		registration.MutateDryRun = func(_ context.Context, _ *createClient, in resourcev2.MutationRequest) (resourcev2.Record, error) {
			return dry(in)
		}
	}
	if writes {
		registration.CreateFacts = facts
		registration.Create = func(ctx context.Context, _ *createClient, in resourcev2.WriteRequest) (resourcev2.RunReport, error) {
			p.mu.Lock()
			p.sent++
			answer := p.create
			p.mu.Unlock()
			if answer != nil {
				return answer(ctx, in)
			}
			return resourcev2.Stored(createdRecord(resourcev2.ResourceAddress{ID: "made"})), nil
		}
		if !noReach {
			registration.ObserveRun = func(_ context.Context, _ *createClient, ref resourcev2.RunRef) (resourcev2.RunReport, error) {
				p.mu.Lock()
				p.looks++
				answer := p.observe
				p.mu.Unlock()
				if answer != nil {
					return answer(ref)
				}
				return resourcev2.CannotTell(), nil
			}
		}
	}
	lifecycle := &resourcev2.Lifecycle[createClient]{
		LoadConnections: func(context.Context) ([]types.Connection, error) { return p.connections(), nil },
		CreateClient: func(context.Context, types.Connection) (*createClient, error) {
			p.set(func(p *createPlug) { p.starts++ })
			return &createClient{}, nil
		},
		DestroyClient: func(context.Context, *createClient) error { return nil },
		CheckConnection: func(_ context.Context, connection types.Connection, _ *createClient) (types.ConnectionStatus, error) {
			if err := p.checked(); err != nil {
				return types.ConnectionStatus{}, err
			}
			return types.ConnectionStatus{Connection: &connection, Status: types.ConnectionStatusConnected}, nil
		},
	}
	if !noReach {
		lifecycle.Reached = func(context.Context, *createClient) (string, error) {
			p.mu.Lock()
			defer p.mu.Unlock()
			return p.place, p.placeErr
		}
	}
	anywhere := resourcev2.QueryScope{{Dimension: "area", Match: resourcev2.ScopeAny}}
	provider, err := resourcev2.NewController(resourcev2.Config[createClient]{
		Catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			p.mu.Lock()
			reads := p.reads
			p.mu.Unlock()
			if reads != nil {
				reads()
			}
			catalog := canonicalTestCatalog(createPlugin, createType)
			typ := &catalog.Types[0]
			typ.DisplayName, typ.DefaultRepresentation = "Widget", "native"
			typ.IdentityDimensions, typ.QueryDimensions = []resourcev2.Dimension{{Name: "area"}}, []resourcev2.Dimension{{Name: "area"}}
			typ.Capabilities = []resourcev2.Capability{{Operation: resourcev2.OperationGet, Scope: anywhere}, {Operation: resourcev2.OperationCreate, Scope: anywhere, DryRun: dry != nil}}
			p.mu.Lock()
			defer p.mu.Unlock()
			p.describe(typ)
			return catalog, nil
		},
		Lifecycle: lifecycle, Registrations: []resourcev2.Registration[createClient]{registration},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = provider.Close() })
	var served resourcev2.Provider = unschemed{Controller: provider, fails: p.schemas == schemasFail}
	if p.schemas == schemasNotResolved {
		served = provider
	}
	client := setupGRPCProvider(t, served)
	client.Announce(resourcev2.FeatureConnectionTarget) // As the host's client does (replylimit).
	return client
}

const (
	// schemasNotResolved is a plugin that states that it resolves no schema, as most do.
	schemasNotResolved = "not resolved"
	// schemasFail is a plugin that resolves schemas, and cannot now.
	schemasFail = "fail"
)

// unschemed is a plugin that says of its types that they have no schema.
type unschemed struct {
	*resourcev2.Controller[createClient]

	fails bool
}

func (u unschemed) Features(ctx context.Context) (resourcev2.FeatureSet, error) {
	features, err := u.Controller.Features(ctx)
	features.Traits = append(slices.Clone(features.Traits), resourcev2.FeatureSchemaResolver)
	return features, err
}

func (u unschemed) ResolveSchema(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
	if u.fails {
		return resourcev2.SchemaBinding{}, resourcev2.NewError("UNAVAILABLE", "no schema now")
	}
	return resourcev2.SchemaBinding{State: "absent"}, nil
}

// createRig is a host with one plugin over gRPC. reboot is another process of the host on the same state folder.
type createRig struct {
	broken   bool // The folder of the runs is damaged.
	t        *testing.T
	state    *appstate.Service
	clock    *createClock
	plug     *createPlug
	logs     *logtest.RecordingSink
	ctrl     *controller
	files    *runs.Store
	activity *hostactivity.Service
	service  *actions.Service
	window   context.Context
	backend  plugintypes.PluginBackend
	stop     func()

	mu     sync.Mutex
	asked  []access.Confirmation
	events []actions.RunsChanged
	// answer is the person: nil says yes.
	answer func(context.Context, access.Confirmation) (bool, error)
}

func newCreateRig(t *testing.T, change ...func(*createPlug)) *createRig {
	t.Helper()
	plug := &createPlug{
		place: "account-1", listed: []types.Connection{{ID: createConn}},
		facts: resourcev2.CreateFacts{Naming: resourcev2.NamedByEither, Overwrites: resourcev2.No, AnswersOnce: resourcev2.No, Effects: resourcev2.NoEffects()},
	}
	for _, one := range change {
		one(plug)
	}
	r := &createRig{t: t, state: appstate.NewTestService(t), clock: &createClock{now: time.Now()}, plug: plug, logs: &logtest.RecordingSink{}}
	r.boot()
	r.connect()
	t.Cleanup(func() { r.shut() })
	return r
}

func byWrites(p *createPlug) { p.writes = true }

func (r *createRig) boot() {
	r.t.Helper()
	ctrl, _ := newTestControllerWithEmitter(r.t)
	ctrl.pluginStoreFn = r.state.PluginStore
	ctrl.logger = logging.New(logging.Config{Backend: logging.NewSinkBackend(r.logs), Level: logging.NewLevelController(logging.LevelDebug)})
	ctrl.SetRunClock(r.clock)
	ctrl.SetPluginNames(func(string) string { return "Widgets" })
	files, err := runs.Open(r.state.RootDir())
	require.Equal(r.t, r.broken, err != nil, "%v", err)
	activity, err := hostactivity.NewService(r.state.RootDir(), nil, hostactivity.WithFollowedRuns(func(id string) bool {
		return slices.ContainsFunc(files.Runs(""), func(f runs.File) bool { return f.Open && hostactivity.RunRowID(f.RunID) == id })
	}))
	require.NoError(r.t, err)
	ctrl.SetRecorder(actions.NewRecorder(activity, nil, nil))
	ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(ctx context.Context, question access.Confirmation) (bool, error) {
		r.mu.Lock()
		r.asked = append(r.asked, question)
		answer := r.answer
		r.mu.Unlock()
		if answer == nil {
			return true, nil
		}
		return answer(ctx, question)
	})))
	stopRuns := ctrl.FollowRuns(files, activity, func(_ string, data any) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if changed, ok := data.(actions.RunsChanged); ok {
			r.events = append(r.events, changed)
		}
	})
	windows, window := newActionTestWindows(r.t.Context(), r.t, nil)
	r.ctrl, r.files, r.activity, r.window = ctrl, files, activity, window(1)
	r.service = actions.NewService(ctrl, windows, nil, actions.NewHostCatalog())
	r.start()
	r.stop = func() {
		stopRuns()
		_ = ctrl.OnPluginShutdown(createPlugin, defaultMeta())
		require.NoError(r.t, activity.Shutdown())
	}
}

// start starts the plugin, and no connection.
func (r *createRig) start() {
	r.t.Helper()
	r.backend = plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": r.plug.serve(r.t)}})
	require.NoError(r.t, r.ctrl.OnPluginStart(createPlugin, defaultMeta(), r.backend))
	_, err := r.ctrl.LoadConnections(testInvocationContext(), createPlugin)
	require.NoError(r.t, err)
}

func (r *createRig) connect() {
	r.t.Helper()
	_, err := r.ctrl.StartConnection(testInvocationContext(), createPlugin, createConn)
	require.NoError(r.t, err)
}

func (r *createRig) shut() {
	if r.stop != nil {
		r.stop()
		r.stop = nil
	}
}

// reboot is a quit and a start of the host, with the connection stopped.
func (r *createRig) reboot() {
	r.t.Helper()
	r.shut()
	r.boot()
}

// replug is a new process of the plugin in the same host.
func (r *createRig) replug() {
	r.t.Helper()
	require.NoError(r.t, r.ctrl.OnPluginShutdown(createPlugin, defaultMeta()))
	r.start()
}

func (r *createRig) questions() []access.Confirmation {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.asked)
}

func (r *createRig) question() access.Confirmation {
	r.t.Helper()
	asked := r.questions()
	require.NotEmpty(r.t, asked)
	return asked[len(asked)-1]
}

func (r *createRig) person(answer func(context.Context, access.Confirmation) (bool, error)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.answer = answer
}

type createCall map[string]any

// call is a create as a page sends it.
func (r *createRig) call(press, name string, change ...func(createCall)) createCall {
	r.t.Helper()
	target := admittedReadTarget(r.t, r.ctrl, createPlugin, createConn, createType).Target
	call := createCall{
		"press": press, "route": map[string]any{"connection": createConn},
		"target": resourcev2.TypeActionTarget{
			Provider: target.Provider, Authority: target.Authority, Type: createType,
			Scope: resourcev2.QueryScope{{Dimension: "area", Match: resourcev2.ScopeOneOf, Values: &[]string{"north"}}},
		},
		"object": resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
			"size": {Kind: "string", String: "large-size"}, "password": {Kind: "string", String: createSecret},
		}},
	}
	if name != "" {
		call["name"] = name
	}
	for _, one := range change {
		one(call)
	}
	return call
}

func (r *createRig) lane(lane string, in any) (actions.RunResult, error) {
	encoded, err := json.Marshal(in)
	if err != nil {
		return actions.RunResult{}, err
	}
	return r.service.Run(r.window, createPlugin, lane, string(encoded))
}

func (r *createRig) create(call createCall) actions.CreateAnswer {
	r.t.Helper()
	result, err := r.lane("create", call)
	require.NoError(r.t, err)
	require.NotNil(r.t, result.Create)
	return *result.Create
}

// made is a create that has a run.
func (r *createRig) made(call createCall) runs.View {
	r.t.Helper()
	answer := r.create(call)
	require.Equal(r.t, "run", answer.Status, "%+v", answer)
	return *answer.Run
}

func (r *createRig) run(id string) runs.View {
	r.t.Helper()
	result, err := r.lane("runs", map[string]any{"run": id})
	require.NoError(r.t, err)
	require.Len(r.t, result.Runs, 1)
	return result.Runs[0].Run
}

func (r *createRig) do(id, do string) runs.View {
	r.t.Helper()
	result, err := r.lane("run-do", map[string]any{"run": id, "do": do})
	require.NoError(r.t, err)
	require.Len(r.t, result.Runs, 1)
	return result.Runs[0].Run
}

func (r *createRig) file(id string) runs.File {
	r.t.Helper()
	f, ok := r.files.Run(id)
	require.True(r.t, ok)
	return f
}

// becomes waits until the file of a run is as a test wants it.
func (r *createRig) becomes(id string, is func(runs.File) bool) runs.File {
	r.t.Helper()
	require.Eventually(r.t, func() bool { f, ok := r.files.Run(id); return ok && is(f) }, eventually, often, "%+v", r.file(id))
	return r.file(id)
}

// saved is what lies on the disk, by name.
func (r *createRig) saved() map[string]string {
	r.t.Helper()
	out := map[string]string{}
	root := filepath.Join(r.state.Root(), "runs")
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil //nolint:nilerr // There is no folder before the first run.
		}
		within, relErr := filepath.Rel(r.state.Root(), path)
		require.NoError(r.t, relErr)
		raw, readErr := r.state.RootDir().ReadFile(within)
		require.NoError(r.t, readErr)
		out[path] = string(raw)
		return nil
	})
	require.NoError(r.t, err)
	return out
}

// row is the row of a run in the activity.
func (r *createRig) row(id string) (hostactivity.Record, bool) {
	for _, record := range r.activity.Snapshot().Records {
		if record.ID == hostactivity.RunRowID(id) {
			return record, true
		}
	}
	return hostactivity.Record{}, false
}

func declined(context.Context, access.Confirmation) (bool, error) { return false, nil }

// heldPlugin blocks what calls it until the test lets go, and says that it was reached.
type heldPlugin struct{ reached, free chan struct{} }

func holdPlugin(t *testing.T) *heldPlugin {
	t.Helper()
	h := &heldPlugin{reached: make(chan struct{}, 16), free: make(chan struct{})}
	t.Cleanup(h.release)
	return h
}

func (h *heldPlugin) wait() { h.reached <- struct{}{}; <-h.free }

// firstLook waits until the first look is held. It begins with the answer to the page, so no time has to go by.
func (h *heldPlugin) firstLook(t *testing.T) {
	t.Helper()
	select {
	case <-h.reached:
	case <-time.After(eventually):
		t.Fatal("the first look did not come")
	}
}

func (h *heldPlugin) release() {
	select {
	case <-h.free:
	default:
		close(h.free)
	}
}
