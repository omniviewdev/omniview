package toolcatalog

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

const (
	fixturePlugin = "fixture-plugin"
	otherPlugin   = "other-plugin"
)

// fakeSource is a source that a test changes between builds, and can hold in its inventory read.
type fakeSource struct {
	mu        sync.Mutex
	plugins   map[string]string
	inventory Inventory
	// actions are the actions of a plugin by route: actions[plugin][connection].
	actions map[string]map[string][]sdkaction.Descriptor
	allowed map[string]bool
	// hold, when set, keeps every inventory read until it is closed; entered is told of each read that is held.
	hold    chan struct{}
	entered chan struct{}

	inventoryReads int
	routes         []string
	// onActions, when set, is called at the start of each read of actions.
	onActions func(plugin, connection string)

	// The resource reads (fill_test.go). types and typeActions are keyed by plugin/connection and plugin/connection/type.
	types       map[string]ResourceTypes
	typeActions map[string][]sdkaction.Descriptor
	// onTypes and onTypeActions, when set, are called in each read, after it is counted: a failure is what they answer.
	onTypes       func(ctx context.Context, route string) error
	confirms      []string
	stamp         int // what the lists are read under
	onConfirm     func(ctx context.Context, route string) error
	onTypeActions func(ctx context.Context, route, typ string) error
	typeReads     []string // the routes whose types were read
	actionReads   []string // plugin/connection/type of each read of actions of a type
}

func newFakeSource() *fakeSource {
	return &fakeSource{
		plugins:   map[string]string{},
		inventory: Inventory{Configured: map[string][]string{}, Connected: map[string][]string{}, Complete: true},
		actions:   map[string]map[string][]sdkaction.Descriptor{},
		allowed:   map[string]bool{},
		entered:   make(chan struct{}, 1),
	}
}

// add declares actions of a plugin with one connected connection, c1: the connection actions on c1 and the others on no route.
func (s *fakeSource) add(plugin string, actions ...sdkaction.Descriptor) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.plugins[plugin] = plugin
	s.inventory.Configured[plugin] = []string{"c1"}
	s.inventory.Connected[plugin] = []string{"c1"}
	routes := map[string][]sdkaction.Descriptor{}
	for _, d := range actions {
		route := ""
		if d.Scope == sdkaction.ScopeConnection {
			route = "c1"
		}
		routes[route] = append(routes[route], d)
	}
	s.actions[plugin] = routes
}

func (s *fakeSource) Plugins(context.Context) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.plugins), nil
}

func (s *fakeSource) Inventory(context.Context) Inventory {
	s.mu.Lock()
	s.inventoryReads++
	hold := s.hold
	s.mu.Unlock()
	if hold != nil {
		select {
		case s.entered <- struct{}{}:
		default:
		}
		<-hold
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inventory
}

func (s *fakeSource) Actions(_ context.Context, plugin, connection string) ([]sdkaction.Descriptor, error) {
	s.mu.Lock()
	hook := s.onActions
	s.mu.Unlock()
	if hook != nil {
		hook(plugin, connection)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if connection != "" {
		s.routes = append(s.routes, plugin+"/"+connection)
	}
	return slices.Clone(s.actions[plugin][connection]), nil
}

func (s *fakeSource) BorrowAllowed(consumer, owner, connection string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.allowed[consumer+"/"+owner+"/"+connection]
}

// holdReads keeps the inventory reads from here on until the returned function is called.
func (s *fakeSource) holdReads() func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	hold := make(chan struct{})
	s.hold = hold
	return func() {
		s.mu.Lock()
		s.hold = nil
		s.mu.Unlock()
		close(hold)
	}
}

type fakeFamily struct {
	mu      sync.Mutex
	tools   []HostTool
	changed func()
	// signalsFirstRead says that the family signals a change from inside the first read of its tools.
	signalsFirstRead bool
	// hold, when set, keeps every read of the tools until it is closed. reads counts them.
	hold  chan struct{}
	reads int
}

func (*fakeFamily) ID() string   { return "omniview" }
func (*fakeFamily) Name() string { return "Omniview" }

func (f *fakeFamily) Tools() []HostTool {
	f.mu.Lock()
	changed := f.changed
	signal := f.signalsFirstRead && changed != nil
	if signal {
		f.signalsFirstRead = false
	}
	tools := slices.Clone(f.tools)
	hold := f.hold
	f.reads++
	f.mu.Unlock()
	if hold != nil {
		<-hold
	}
	if signal {
		changed()
	}
	return tools
}

func (f *fakeFamily) Subscribe(changed func()) func() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.changed = changed
	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.changed = nil
	}
}

func (f *fakeFamily) set(tools ...HostTool) {
	f.mu.Lock()
	f.tools = tools
	changed := f.changed
	f.mu.Unlock()
	if changed != nil {
		changed()
	}
}

func closedSchema() *sdkaction.Schema {
	return &sdkaction.Schema{AdditionalProperties: new(false)}
}

func pluginAction(id string) sdkaction.Descriptor {
	return sdkaction.Descriptor{
		ID: id, Label: "Label " + id, Description: "Does " + id + ". More words.", Scope: sdkaction.ScopePlugin,
		Effect: sdkaction.EffectRead, ParamsSchema: closedSchema(), Presentation: &sdkaction.Presentation{Agent: new(true)},
	}
}

func connectionAction(id string) sdkaction.Descriptor {
	d := pluginAction(id)
	d.Scope = sdkaction.ScopeConnection
	return d
}

func hostFixture(id string) HostTool {
	return HostTool{
		Descriptor: sdkaction.Descriptor{
			ID: id, Label: "Host " + id, Description: "Host tool.", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead,
			ParamsSchema: closedSchema(), Keywords: []string{"find"},
		},
		Handler: func(context.Context, json.RawMessage) (HostResult, error) { return HostResult{}, nil },
	}
}

func newBuilder(t *testing.T, source Source, families ...HostTools) *Builder {
	t.Helper()
	b := New(Options{Source: source, Families: families})
	t.Cleanup(b.Close)
	return b
}

func ids(entries []*Entry) []string {
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		out = append(out, entry.ID)
	}
	return out
}

func byID(t *testing.T, snapshot Snapshot, id string) *Entry {
	t.Helper()
	for _, entry := range snapshot.Entries {
		if entry.ID == id {
			return entry
		}
	}
	require.FailNow(t, "no entry "+id, "%v", ids(snapshot.Entries))
	return nil
}

func TestABuildIndexesTheThreeLanes(t *testing.T) {
	source := newFakeSource()
	source.add(fixturePlugin, pluginAction("check"), connectionAction("drain"))
	b := newBuilder(t, source, &fakeFamily{tools: []HostTool{hostFixture("omniview/graph.find.v1")}})
	b.Build(t.Context())

	snapshot := b.Snapshot()
	require.Equal(t, []string{
		"omniview/graph.find.v1", "fixture-plugin/connection-action/drain", "fixture-plugin/plugin-action/check",
	}, ids(snapshot.Entries))
	assert.Equal(t, uint64(1), snapshot.Generation)
	assert.True(t, snapshot.Changed)
	assert.Empty(t, snapshot.Omitted)
	assert.Equal(t, map[string]string{fixturePlugin: fixturePlugin}, snapshot.Plugins)

	drain := byID(t, snapshot, "fixture-plugin/connection-action/drain")
	assert.Equal(t, LaneConnectionAction, drain.Lane)
	assert.Equal(t, fixturePlugin, drain.Plugin)
	assert.Equal(t, "drain", drain.Name)
	assert.Equal(t, "Label drain", drain.Title)
	assert.Equal(t, "Does drain.", drain.Summary)
	assert.Equal(t, []string{"c1"}, drain.Connections)
	assert.Equal(t, "fixture-plugin/drain", drain.PolicyKey)
	assert.Equal(t, sdkaction.ScopeConnection, drain.Scope)
	assert.Equal(t, uint64(1), drain.Generation)
	assert.False(t, drain.TrustedRead, "an action that declares read is not a trusted read")
	assert.True(t, drain.Hints.ReadOnly)
	digest, err := sdkaction.DescriptorDigest(connectionAction("drain"))
	require.NoError(t, err)
	assert.Equal(t, digest, drain.Digest)

	check := byID(t, snapshot, "fixture-plugin/plugin-action/check")
	assert.Empty(t, check.Connections)
	assert.False(t, check.TrustedRead)

	find := byID(t, snapshot, "omniview/graph.find.v1")
	assert.Equal(t, LaneHost, find.Lane)
	assert.Equal(t, "omniview", find.Plugin)
	assert.Equal(t, "graph.find.v1", find.Name)
	assert.Equal(t, "omniview/graph.find.v1", find.PolicyKey)
	assert.Equal(t, []string{"find"}, find.Keywords)
	assert.True(t, find.TrustedRead)
}

// A generation carries what was read for it, which a consumer projects: the connections, the actions of each route as the
// source answered them, and the families' tools. A change of a family keeps the reads of the generation before.
func TestAGenerationCarriesWhatWasReadForIt(t *testing.T) {
	source := newFakeSource()
	refused := pluginAction("Bad-ID")
	source.add(fixturePlugin, pluginAction("check"), refused, connectionAction("drain"))
	source.inventory.Lent = []Loan{{Consumer: fixturePlugin, Owner: otherPlugin, Connection: "lent", Started: true}}
	family := &fakeFamily{tools: []HostTool{hostFixture("omniview/graph.find.v1")}}
	b := newBuilder(t, source, family)
	b.Build(t.Context())

	full := b.Snapshot()
	require.Equal(t, uint64(1), full.Reads)
	require.Equal(t, source.inventory, full.Inventory)
	require.Equal(t, map[string][][]sdkaction.Descriptor{
		fixturePlugin: {{pluginAction("check"), refused}, {connectionAction("drain")}},
	}, full.Actions, "the refused ones too: a consumer says why they are not offered")
	require.Equal(t, []Family{{ID: "omniview", Name: "Omniview", Tools: full.Families[0].Tools}}, full.Families)
	require.Len(t, full.Families[0].Tools, 1)

	release := source.holdReads()
	family.set()
	changed := b.Snapshot()
	require.Equal(t, full.Generation+1, changed.Generation)
	require.Equal(t, full.Reads, changed.Reads)
	require.Equal(t, full.Inventory, changed.Inventory)
	require.Equal(t, full.Actions, changed.Actions)
	require.Empty(t, changed.Families[0].Tools)
	release()
	b.Wait()
	require.Equal(t, uint64(2), b.Snapshot().Reads)
}

// The readiness that a failed read keeps is in the inventory that the generation carries.
func TestAGenerationCarriesTheRetainedReadiness(t *testing.T) {
	source := newFakeSource()
	source.add(fixturePlugin, connectionAction("drain"))
	b := newBuilder(t, source)
	b.Build(t.Context())
	source.inventory = Inventory{Configured: map[string][]string{fixturePlugin: {"c1"}}, Transient: true}
	b.Build(t.Context())
	require.Equal(t, map[string][]string{fixturePlugin: {"c1"}}, b.Snapshot().Inventory.Connected)
	require.False(t, b.Snapshot().Inventory.Complete)
}

func TestAnOfferingLastsWhileTheFamilyDeclaresTheTool(t *testing.T) {
	find, path := hostFixture("omniview/graph.find.v1"), hostFixture("omniview/graph.path.v1")
	family := &fakeFamily{tools: []HostTool{find, path}}
	b := newBuilder(t, newFakeSource(), family)
	b.limits.perPlugin = 1 // path is past the index's room, and is offered all the same
	b.Build(t.Context())
	digest := func(tool HostTool) string {
		out, err := sdkaction.DescriptorDigest(tool.Descriptor)
		require.NoError(t, err)
		return out
	}
	since := func(tool HostTool) uint64 {
		out, ok := b.Snapshot().Offered(tool.ID, digest(tool))
		require.True(t, ok, tool.ID)
		return out
	}
	first := since(path)
	b.Build(t.Context())
	require.Equal(t, first, since(path), "a tool that stayed is the same offering")

	family.set(find)
	_, ok := b.Snapshot().Offered(path.ID, digest(path))
	require.False(t, ok, "withdrawn")
	family.set(find, path)
	require.Greater(t, since(path), first, "withdrawn and declared again is a new offering")

	changed := path
	changed.Description = "Another."
	family.set(find, changed)
	_, ok = b.Snapshot().Offered(path.ID, digest(path))
	require.False(t, ok, "declared otherwise")
}

// An offering is one family's: none while two claim the tool, and another when it passes from one family to the other,
// also in one generation.
func TestAnOfferingIsOneFamilys(t *testing.T) {
	find := hostFixture("omniview/graph.find.v1")
	first, second := &fakeFamily{tools: []HostTool{find}}, &fakeFamily{}
	b := newBuilder(t, newFakeSource(), first, second)
	digest, err := sdkaction.DescriptorDigest(find.Descriptor)
	require.NoError(t, err)
	b.Build(t.Context())
	before, ok := b.Snapshot().Offered(find.ID, digest)
	require.True(t, ok)

	// Both change with no word of it, so that one read finds the tool moved.
	move := func(from, to *fakeFamily) {
		from.mu.Lock()
		from.tools = nil
		from.mu.Unlock()
		to.mu.Lock()
		to.tools = []HostTool{find}
		to.mu.Unlock()
		b.Build(t.Context())
	}
	move(first, second)
	after, ok := b.Snapshot().Offered(find.ID, digest)
	require.True(t, ok)
	require.Greater(t, after, before, "the other family's is a new offering")

	first.set(find)
	_, ok = b.Snapshot().Offered(find.ID, digest)
	require.False(t, ok, "both claim it")
	second.set()
	again, ok := b.Snapshot().Offered(find.ID, digest)
	require.True(t, ok)
	require.Greater(t, again, after)
}

// A loan that ends while the plugin's own actions are read is not used for the read that follows: the borrowed connection
// is chosen after that read, and a pass that a signal overtook sends no connection to the plugin.
func TestARevokedLoanNeverReachesTheBorrowerAfterTheReadBefore(t *testing.T) {
	for name, revoke := range map[string]func(*fakeSource, *Builder){
		"the person blocks it": func(s *fakeSource, _ *Builder) {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.allowed = map[string]bool{}
		},
		"the grant ends": func(s *fakeSource, b *Builder) {
			s.mu.Lock()
			s.inventory.Lent = nil
			s.mu.Unlock()
			b.Request()
		},
	} {
		t.Run(name, func(t *testing.T) {
			source := newFakeSource()
			source.plugins[fixturePlugin] = fixturePlugin
			source.inventory.Lent = []Loan{{Consumer: fixturePlugin, Owner: "owner", Connection: "lent", Started: true}}
			source.allowed[fixturePlugin+"/owner/lent"] = true
			b := newBuilder(t, source)
			var once sync.Once
			source.onActions = func(_, connection string) {
				if connection == "" {
					once.Do(func() { revoke(source, b) })
				}
			}
			b.Build(t.Context())
			b.Wait()
			source.mu.Lock()
			defer source.mu.Unlock()
			assert.Empty(t, source.routes)
		})
	}
}

// Wait returns once what was asked for is built and told.
func TestWaitReturnsOnceTheBuildsAskedForAreTold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := newFakeSource()
		b := New(Options{Source: source})
		defer b.Close()
		var told atomic.Int32
		b.Subscribe(func(Snapshot) { told.Add(1) })
		release := source.holdReads()
		b.Request()
		done := make(chan struct{})
		go func() { defer close(done); b.Wait() }()
		synctest.Wait()
		select {
		case <-done:
			assert.Fail(t, "Wait returned while a build was held")
		default:
		}
		release()
		<-done
		require.Equal(t, int32(1), told.Load())
	})
}

func TestAnEntryGivesACopyOfItsDescriptor(t *testing.T) {
	source := newFakeSource()
	declared := pluginAction("check")
	declared.Keywords = []string{"probe"}
	source.add(fixturePlugin, declared)
	b := newBuilder(t, source)
	b.Build(t.Context())
	entry := byID(t, b.Snapshot(), "fixture-plugin/plugin-action/check")
	got, ok := entry.Descriptor()
	require.True(t, ok)
	require.Equal(t, declared, got)
	got.Keywords[0] = "changed"
	got.Presentation.Agent = new(false)
	again, _ := entry.Descriptor()
	require.Equal(t, []string{"probe"}, again.Keywords)
	require.True(t, *again.Presentation.Agent)
}

func TestASignalDuringABuildCausesExactlyOneMoreRead(t *testing.T) {
	source := newFakeSource()
	release := source.holdReads()
	b := newBuilder(t, source)
	var generations atomic.Int64
	b.Subscribe(func(Snapshot) { generations.Add(1) })
	b.Request()
	<-source.entered
	for range 100 {
		b.Request()
	}
	release()
	b.Wait()
	assert.Equal(t, 2, source.inventoryReads)
	assert.Equal(t, int64(1), generations.Load(), "the pass that a signal overtook publishes nothing")
}

func TestAPassThatASignalOvertookDoesNotUseTheReadiness(t *testing.T) {
	source := newFakeSource()
	source.add(fixturePlugin, connectionAction("drain"))
	b := newBuilder(t, source)
	b.Build(t.Context())
	var published [][]string
	b.Subscribe(func(s Snapshot) {
		published = append(published, byID(t, s, "fixture-plugin/connection-action/drain").Connections)
	})

	source.inventory = Inventory{Configured: map[string][]string{fixturePlugin: {"c1"}}, Transient: true}
	release := source.holdReads()
	done := make(chan struct{})
	go func() { defer close(done); b.Build(context.Background()) }()
	<-source.entered
	b.Request()
	release()
	<-done
	b.Wait()
	require.Equal(t, [][]string{{"c1"}}, published, "one generation, which kept the readiness")
	require.Equal(t, 3, source.inventoryReads, "the synchronous build reads again, and the loop has nothing left to do")
}

func TestASignalThatACancelledBuildOvertookIsNotLost(t *testing.T) {
	source := newFakeSource()
	source.add(fixturePlugin, pluginAction("check"))
	b := newBuilder(t, source)
	release := source.holdReads()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); b.Build(ctx) }()
	<-source.entered
	b.Request()
	cancel()
	release()
	<-done
	b.Wait()
	require.Equal(t, uint64(1), b.Snapshot().Generation)
}

// A signal that arrives while the generation is being made is seen when it is committed.
func TestASignalWhileTheGenerationIsMadeStopsItsPublication(t *testing.T) {
	source := newFakeSource()
	source.add(fixturePlugin, connectionAction("drain"))
	b := newBuilder(t, source)
	b.Build(t.Context())
	source.inventory = Inventory{Configured: map[string][]string{fixturePlugin: {"c1"}}, Transient: true}

	b.build.Lock()
	b.publish.Lock()
	next := b.construct(b.read(t.Context(), b.signals), 1, nil)
	b.Request()
	finished, _ := b.commit(t.Context(), 0, next)
	generation, partial := b.Snapshot().Generation, b.partial
	b.publish.Unlock()
	b.build.Unlock()
	b.Wait()

	assert.False(t, finished, "the pass reads again")
	assert.Equal(t, uint64(1), generation, "nothing is published")
	assert.False(t, partial, "the readiness that may be kept once is not used up")
}

func TestACancellationWhileTheGenerationIsMadeStopsItsPublication(t *testing.T) {
	source := newFakeSource()
	source.add(fixturePlugin, connectionAction("drain"))
	b := newBuilder(t, source)
	b.Build(t.Context())
	source.inventory = Inventory{Configured: map[string][]string{fixturePlugin: {"c1"}}, Transient: true}

	ctx, cancel := context.WithCancel(t.Context())
	b.build.Lock()
	defer b.build.Unlock()
	b.publish.Lock()
	defer b.publish.Unlock()
	next := b.construct(b.read(ctx, b.signals), 1, nil)
	cancel()
	over, _ := b.commit(ctx, 0, next)
	assert.True(t, over, "the pass ends")
	assert.Equal(t, uint64(1), b.Snapshot().Generation)
	assert.False(t, b.partial)
}

// A mark that arrives while the generation is being made has it made again, over the same read.
func TestAMarkWhileTheGenerationIsMadeHasItMadeAgain(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
	b := newBuilder(t, source)
	held(t, b)
	generation := b.Snapshot().Generation

	b.build.Lock()
	defer b.build.Unlock()
	b.publish.Lock()
	defer b.publish.Unlock()
	next := b.construct(b.read(t.Context(), b.signals), 1, nil)
	b.Invalidate(fixturePlugin, "c1")
	over, again := b.commit(t.Context(), b.signals, next)

	assert.False(t, over)
	assert.True(t, again)
	assert.Equal(t, generation, b.Snapshot().Generation, "nothing is published")
}

// Connections are resolved only for the declarations that the index has room for.
func TestConnectionsAreResolvedOnlyForWhatIsKept(t *testing.T) {
	var lists [][]sdkaction.Descriptor
	for _, id := range []string{"a", "b", "c"} {
		d := connectionAction(id)
		d.ConnectionOwner = "owner-" + id
		lists = append(lists, []sdkaction.Descriptor{d})
	}
	for limit := range 4 {
		runs := runsOn{plugin: fixturePlugin, connected: nil, loans: nil, limit: 10, byOwner: map[string]cutIDs{}}
		selected := selectActions(lists, limit, &runs)
		require.Len(t, selected.actions, limit)
		require.Equal(t, 3-limit, selected.omitted)
		require.Len(t, runs.byOwner, limit, "one owner resolved for each declaration kept")
	}
}

// free says whether nothing holds the lock.
func free(lock *sync.Mutex) bool {
	if !lock.TryLock() {
		return false
	}
	lock.Unlock()
	return true
}

// A family may say that its tools changed while they are being asked for, as one does on its first read. The subscribers are
// told with no lock of the builder held then too.
func TestAFamilyThatSignalsFromItsReadIsDeliveredWithNoLockHeld(t *testing.T) {
	family := &fakeFamily{signalsFirstRead: true}
	b := newBuilder(t, newFakeSource(), family)
	// A loop is taken to run, so that none starts: only this goroutine can hold a lock.
	b.active = true
	var once sync.Once
	var lockFree []bool
	b.Subscribe(func(Snapshot) {
		unheld := free(&b.build) && free(&b.publish)
		lockFree = append(lockFree, unheld)
		if unheld {
			once.Do(func() { assert.True(t, b.Build(context.Background()), "it builds here") })
		}
	})
	b.Build(t.Context())
	require.NotEmpty(t, lockFree)
	require.NotContains(t, lockFree, false)
}

// A subscriber never waits for a pass that another goroutine makes: it would hold back every later delivery, and the pass
// may be the one that called it. Its Build asks for a build instead.
func TestASubscribersBuildDoesNotWaitForARunningPass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := newFakeSource()
		family := &fakeFamily{}
		b := New(Options{Source: source, Families: []HostTools{family}})
		defer b.Close()
		release := source.holdReads()
		go b.Build(context.Background())
		<-source.entered

		var built []bool
		var asked bool
		var once sync.Once
		b.Subscribe(func(Snapshot) {
			once.Do(func() {
				before := signalCount(b)
				built = append(built, b.Build(context.Background()))
				asked = signalCount(b) > before
			})
		})
		family.set(hostFixture("omniview/graph.find.v1"))
		release()
		synctest.Wait()
		require.Equal(t, []bool{false}, built)
		require.True(t, asked)
	})
}

func signalCount(b *Builder) uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.signals
}

// Close holds no lock while it waits for the callbacks, so one that builds ends.
func TestCloseWaitsForACallbackThatBuilds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := New(Options{Source: newFakeSource()})
		entered, release := make(chan struct{}), make(chan struct{})
		var once sync.Once
		var ended bool
		b.Subscribe(func(Snapshot) {
			once.Do(func() {
				close(entered)
				<-release
				b.Build(context.Background())
				ended = true
			})
		})
		go b.Build(context.Background())
		<-entered
		closed := make(chan struct{})
		go func() { defer close(closed); b.Close() }()
		synctest.Wait() // Close waits for the callback
		close(release)
		<-closed
		require.True(t, ended)
	})
}

// Close returns only when no call is in a family: not a synchronous build's, not the loop's and not a change's.
func TestCloseWaitsForEveryReadOfAFamily(t *testing.T) {
	for name, start := range map[string]func(*Builder, *fakeFamily){
		"a synchronous build": func(b *Builder, _ *fakeFamily) { b.Build(context.Background()) },
		"the loop":            func(b *Builder, _ *fakeFamily) { b.Request() },
		"a change of a family": func(b *Builder, f *fakeFamily) {
			// A loop is taken to run, so that the read is the change's own.
			b.mu.Lock()
			b.active = true
			b.mu.Unlock()
			f.set()
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				family := &fakeFamily{hold: make(chan struct{})}
				b := New(Options{Source: newFakeSource(), Families: []HostTools{family}})
				go start(b, family)
				synctest.Wait() // the read is held
				closed := make(chan struct{})
				go func() { defer close(closed); b.Close() }()
				synctest.Wait()
				select {
				case <-closed:
					assert.Fail(t, "Close returned while a family was being read")
				default:
				}
				close(family.hold)
				<-closed
			})
		})
	}
}

func TestABuildAfterCloseRefuses(t *testing.T) {
	family := &fakeFamily{}
	b := New(Options{Source: newFakeSource(), Families: []HostTools{family}})
	b.Close()
	require.False(t, b.Build(t.Context()))
	require.Zero(t, family.reads, "a closed builder calls no family")
}

// A subscriber is called with no lock of the builder held: it may build, and it may change a family.
func TestASubscriberMayBuildAndChangeTheHost(t *testing.T) {
	family := &fakeFamily{}
	b := newBuilder(t, newFakeSource(), family)
	var running atomic.Int32
	var seen []uint64
	var last []string
	b.Subscribe(func(s Snapshot) {
		assert.Equal(t, int32(1), running.Add(1), "a callback does not run inside another")
		defer running.Add(-1)
		seen, last = append(seen, s.Generation), ids(s.Entries)
		if len(seen) == 1 {
			family.set(hostFixture("omniview/graph.find.v1"))
			b.Build(context.Background())
		}
	})
	b.Build(t.Context())
	b.Wait()
	require.IsIncreasing(t, seen)
	require.Equal(t, seen[len(seen)-1], b.Snapshot().Generation)
	require.Equal(t, []string{"omniview/graph.find.v1"}, last)
}

func TestCloseWaitsForTheCallbacksOfASynchronousBuild(t *testing.T) {
	b := New(Options{Source: newFakeSource()})
	entered, release := make(chan struct{}), make(chan struct{})
	var ended atomic.Bool
	b.Subscribe(func(Snapshot) {
		close(entered)
		<-release
		ended.Store(true)
	})
	built := make(chan struct{})
	go func() { defer close(built); b.Build(context.Background()) }()
	<-entered
	closed := make(chan struct{})
	go func() { defer close(closed); b.Close() }()
	<-b.ctx.Done()
	close(release)
	<-closed
	require.True(t, ended.Load())
	<-built
}

func TestAChangeInOnePluginKeepsTheEntriesOfTheOthers(t *testing.T) {
	source := newFakeSource()
	source.add(fixturePlugin, pluginAction("check"), pluginAction("keep"))
	source.add(otherPlugin, pluginAction("check"))
	b := newBuilder(t, source)
	var changed []bool
	b.Subscribe(func(s Snapshot) { changed = append(changed, s.Changed) })
	b.Build(t.Context())
	before := b.Snapshot()

	b.Build(t.Context())
	same := b.Snapshot()
	require.Equal(t, uint64(2), same.Generation)
	require.False(t, same.Changed)
	require.Equal(t, before.Entries, same.Entries)
	for i := range before.Entries {
		require.Same(t, before.Entries[i], same.Entries[i])
	}

	moved := pluginAction("check")
	moved.Label = "Moved"
	source.add(fixturePlugin, moved, pluginAction("keep"))
	b.Build(t.Context())
	after := b.Snapshot()
	require.True(t, after.Changed)
	require.Same(t, byID(t, before, "other-plugin/plugin-action/check"), byID(t, after, "other-plugin/plugin-action/check"))
	require.Same(t, byID(t, before, "fixture-plugin/plugin-action/keep"), byID(t, after, "fixture-plugin/plugin-action/keep"))
	rebuilt := byID(t, after, "fixture-plugin/plugin-action/check")
	require.Equal(t, "Moved", rebuilt.Title)
	require.Equal(t, uint64(3), rebuilt.Generation)
	require.Equal(t, []bool{true, false, true}, changed)
}

func TestAChangedConnectionSetReplacesTheEntryAndKeepsTheOld(t *testing.T) {
	source := newFakeSource()
	source.add(fixturePlugin, connectionAction("drain"))
	b := newBuilder(t, source)
	b.Build(t.Context())
	before := byID(t, b.Snapshot(), "fixture-plugin/connection-action/drain")
	source.inventory.Connected = map[string][]string{fixturePlugin: {"c2", "c1"}}
	b.Build(t.Context())
	after := byID(t, b.Snapshot(), "fixture-plugin/connection-action/drain")
	require.Equal(t, []string{"c1", "c2"}, after.Connections)
	require.Equal(t, []string{"c1"}, before.Connections, "a published entry does not change")
	require.Equal(t, before.Title, after.Title)
}

func TestAHostChangeIsPublishedBeforeItsCallbackReturns(t *testing.T) {
	source := newFakeSource()
	source.add(fixturePlugin, pluginAction("check"))
	family := &fakeFamily{}
	b := newBuilder(t, source, family)
	b.Build(t.Context())
	var seen []string
	b.Subscribe(func(s Snapshot) { seen = ids(s.Entries) })

	release := source.holdReads()
	done := make(chan struct{})
	go func() { defer close(done); b.Build(context.Background()) }()
	<-source.entered

	family.set(hostFixture("omniview/graph.find.v1"))
	want := []string{"omniview/graph.find.v1", "fixture-plugin/plugin-action/check"}
	assert.Equal(t, want, ids(b.Snapshot().Entries))
	assert.Equal(t, want, seen)

	family.set()
	assert.Equal(t, want[1:], ids(b.Snapshot().Entries), "a removed host tool is gone while a read is held")
	assert.Equal(t, want[1:], seen)

	release()
	<-done
	b.Wait()
	assert.Equal(t, want[1:], ids(b.Snapshot().Entries))
}

func TestSubscribersSeeTheGenerationsInOrderOneAtATime(t *testing.T) {
	source := newFakeSource()
	source.add(fixturePlugin, pluginAction("check"))
	family := &fakeFamily{}
	b := newBuilder(t, source, family)
	var running atomic.Int32
	var last uint64
	b.Subscribe(func(s Snapshot) {
		assert.Equal(t, int32(1), running.Add(1))
		assert.Greater(t, s.Generation, last)
		last = s.Generation
		running.Add(-1)
	})
	var group sync.WaitGroup
	for i := range 4 {
		group.Add(3)
		go func() { defer group.Done(); b.Build(context.Background()) }()
		go func() { defer group.Done(); b.Request() }()
		go func() { defer group.Done(); family.set(hostFixture("omniview/fixture.t" + strconv.Itoa(i) + ".v1")) }()
	}
	group.Wait()
	b.Wait()
	require.Equal(t, last, b.Snapshot().Generation)
}

func TestAStoppedSubscriberIsNotCalled(t *testing.T) {
	b := newBuilder(t, newFakeSource())
	calls := 0
	stop := b.Subscribe(func(Snapshot) { calls++ })
	b.Build(t.Context())
	stop()
	b.Build(t.Context())
	require.Equal(t, 1, calls)
}

func TestCloseReturnsOnlyAfterTheCallbacksEnded(t *testing.T) {
	family := &fakeFamily{}
	b := New(Options{Source: newFakeSource(), Families: []HostTools{family}})
	entered, release := make(chan struct{}), make(chan struct{})
	var ended atomic.Bool
	b.Subscribe(func(Snapshot) {
		close(entered)
		<-release
		ended.Store(true)
	})
	b.Request()
	<-entered
	closed := make(chan struct{})
	go func() { defer close(closed); b.Close() }()
	<-b.ctx.Done()
	close(release)
	<-closed
	require.True(t, ended.Load())

	generation := b.Snapshot().Generation
	b.Request()
	b.Build(t.Context())
	family.set(hostFixture("omniview/graph.find.v1"))
	b.Wait()
	require.Equal(t, generation, b.Snapshot().Generation, "a closed builder publishes nothing")
	b.Close()
}

func TestABuildWhoseContextEndsPublishesNothing(t *testing.T) {
	source := newFakeSource()
	source.add(fixturePlugin, pluginAction("check"))
	b := newBuilder(t, source)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	b.Build(ctx)
	require.Zero(t, b.Snapshot().Generation)
}

func TestAPartialInventoryKeepsTheLastReadinessOnce(t *testing.T) {
	source := newFakeSource()
	source.add(fixturePlugin, connectionAction("drain"))
	source.inventory.Connected[fixturePlugin] = []string{"c1", "c2"}
	source.inventory.Configured[fixturePlugin] = []string{"c1", "c2"}
	b := newBuilder(t, source)
	connections := func() []string {
		b.Build(t.Context())
		return byID(t, b.Snapshot(), "fixture-plugin/connection-action/drain").Connections
	}
	require.Equal(t, []string{"c1", "c2"}, connections())

	source.inventory = Inventory{Configured: map[string][]string{fixturePlugin: {"c1"}}, Transient: true}
	assert.Equal(t, []string{"c1"}, connections(), "only the profiles still listed")
	assert.Empty(t, connections(), "readiness is reused once")

	source.inventory = Inventory{
		Configured: map[string][]string{fixturePlugin: {"c1"}}, Connected: map[string][]string{fixturePlugin: {"c1"}}, Complete: true,
	}
	assert.Equal(t, []string{"c1"}, connections())
	source.inventory = Inventory{Configured: map[string][]string{fixturePlugin: {"c1"}}}
	assert.Empty(t, connections(), "a failure that does not pass keeps nothing")
}

func TestABorrowedRouteIsReadOnlyWhenTheHostAllowsIt(t *testing.T) {
	source := newFakeSource()
	borrowing := connectionAction("sync")
	borrowing.ConnectionOwner = otherPlugin
	source.plugins = map[string]string{fixturePlugin: fixturePlugin}
	source.actions[fixturePlugin] = map[string][]sdkaction.Descriptor{"lent": {borrowing}, "stopped": {borrowing}, "blocked": {borrowing}}
	source.inventory.Lent = []Loan{
		{Consumer: fixturePlugin, Owner: otherPlugin, Connection: "stopped"},
		{Consumer: fixturePlugin, Owner: otherPlugin, Connection: "blocked", Started: true},
		{Consumer: fixturePlugin, Owner: otherPlugin, Connection: "lent", Started: true},
		{Consumer: otherPlugin, Owner: fixturePlugin, Connection: "other", Started: true},
	}
	source.allowed[fixturePlugin+"/"+otherPlugin+"/stopped"] = true
	b := newBuilder(t, source)
	b.Build(t.Context())
	require.Empty(t, source.routes, "no id that the host did not allow reaches a plugin")
	require.Empty(t, b.Snapshot().Entries)

	source.allowed[fixturePlugin+"/"+otherPlugin+"/lent"] = true
	b.Build(t.Context())
	require.Equal(t, []string{"fixture-plugin/lent"}, source.routes)
	entry := byID(t, b.Snapshot(), "fixture-plugin/connection-action/sync")
	assert.Equal(t, otherPlugin, entry.Owner)
	assert.Equal(t, []string{"blocked", "lent", "stopped"}, entry.Connections, "not filtered by policy")
}

func TestARefusedToolHasNoEntry(t *testing.T) {
	collides := connectionAction("target")
	collides.ParamsSchema = &sdkaction.Schema{Properties: map[string]sdkaction.SchemaProperty{"connection_id": {Type: sdkaction.SchemaString}}}
	badID := pluginAction("Bad-ID")
	hidden := pluginAction("hidden")
	hidden.Hidden = true
	unasked := pluginAction("unasked")
	unasked.Presentation = nil
	refusing := connectionAction("refusing")
	refusing.Presentation = &sdkaction.Presentation{Agent: new(false)}
	twice := pluginAction("twice")
	again := connectionAction("twice")
	noHandler := hostFixture("omniview/fixture.silent.v1")
	noHandler.Handler = nil
	hidingName := pluginAction("hiding")
	hidingName.ParamsSchema = &sdkaction.Schema{Properties: map[string]sdkaction.SchemaProperty{"to\u202eken": {Type: sdkaction.SchemaString}}}

	source := newFakeSource()
	source.add(fixturePlugin, collides, badID, hidden, unasked, refusing, twice, again, hidingName, pluginAction("fine"))
	source.add("omniview", pluginAction("imposter"))
	family := &fakeFamily{tools: []HostTool{
		noHandler, hostFixture("plain_id"), hostFixture(HostDeleteID),
		hostFixture("omniview/fixture.major.v1"), hostFixture("omniview/fixture.major.v2"),
		hostFixture("omniview/fixture.same.v1"), hostFixture("omniview/fixture.same.v1"),
		hostFixture("omniview/fixture.fine.v1"),
	}}
	b := newBuilder(t, source, family)
	b.Build(t.Context())
	require.Equal(t, []string{"omniview/fixture.fine.v1", "fixture-plugin/plugin-action/fine"}, ids(b.Snapshot().Entries))
	require.Empty(t, b.Snapshot().Omitted, "a refusal is not a limit")
}

func TestARefusedToolStaysRefusedOnTheNextBuild(t *testing.T) {
	source := newFakeSource()
	source.add(fixturePlugin, pluginAction("twice"), pluginAction("fine"))
	b := newBuilder(t, source)
	b.Build(t.Context())
	require.Len(t, b.Snapshot().Entries, 2)
	source.add(fixturePlugin, pluginAction("twice"), connectionAction("twice"), pluginAction("fine"))
	b.Build(t.Context())
	require.Equal(t, []string{"fixture-plugin/plugin-action/fine"}, ids(b.Snapshot().Entries))
}

func TestTheConnectionsOfAnEntryAreCut(t *testing.T) {
	source := newFakeSource()
	source.add(fixturePlugin, connectionAction("drain"))
	b := newBuilder(t, source)
	b.limits.connections = 2
	source.inventory.Connected[fixturePlugin] = []string{"c2", "c1"}
	b.Build(t.Context())
	entry := byID(t, b.Snapshot(), "fixture-plugin/connection-action/drain")
	require.Equal(t, []string{"c1", "c2"}, entry.Connections)
	require.Zero(t, entry.MoreConnections)

	source.inventory.Connected[fixturePlugin] = []string{"c3", "c2", "c1"}
	b.Build(t.Context())
	entry = byID(t, b.Snapshot(), "fixture-plugin/connection-action/drain")
	require.Equal(t, []string{"c1", "c2"}, entry.Connections)
	require.Equal(t, 1, entry.MoreConnections)
}

// Two declarations of one id are refused together, so the limit does not part them: one of them alone would be listed under
// a name that the other claims too.
func TestTheLimitDoesNotPartTwoClaimsOfOneName(t *testing.T) {
	source := newFakeSource()
	source.add(fixturePlugin, pluginAction("a"), connectionAction("b"), pluginAction("b"), pluginAction("c"))
	b := newBuilder(t, source)
	b.limits.perPlugin = 2
	b.Build(t.Context())
	require.Equal(t, []string{"fixture-plugin/plugin-action/a"}, ids(b.Snapshot().Entries))
	require.Equal(t, map[string]int{fixturePlugin: 3}, b.Snapshot().Omitted)
}

// What the generation has no room for is not built.
func TestNothingIsBuiltPastTheGenerationLimit(t *testing.T) {
	source := newFakeSource()
	source.add(fixturePlugin, pluginAction("a"), pluginAction("b"))
	source.add(otherPlugin, pluginAction("a"), pluginAction("b"))
	b := newBuilder(t, source)
	b.limits.total = 2
	b.Build(t.Context())
	require.Len(t, b.plugins[fixturePlugin].entries, 2)
	require.Empty(t, b.plugins[otherPlugin].entries)
	require.Equal(t, map[string]int{otherPlugin: 2}, b.Snapshot().Omitted)
}

func TestTheHostFamiliesAreCutAtThePluginLimit(t *testing.T) {
	family := &fakeFamily{tools: []HostTool{
		hostFixture("omniview/fixture.c.v1"), hostFixture("omniview/fixture.a.v1"), hostFixture("omniview/fixture.b.v1"),
	}}
	b := newBuilder(t, newFakeSource(), family)
	b.limits.perPlugin = 2
	b.Build(t.Context())
	require.Equal(t, []string{"omniview/fixture.a.v1", "omniview/fixture.b.v1"}, ids(b.Snapshot().Entries))
	require.Equal(t, map[string]int{"omniview": 1}, b.Snapshot().Omitted)
}

// Choosing the first ids of a list holds no more than twice as many as it chooses.
func TestFirstIDsHoldsNoMoreThanTwiceItsLimit(t *testing.T) {
	first := firstIDs{limit: 3, kept: nil}
	for i := 99; i >= 0; i-- {
		first.add("c" + strconv.Itoa(100+i))
		first.add("c" + strconv.Itoa(100+i))
		require.LessOrEqual(t, cap(first.kept), 8)
	}
	got := first.sorted()
	require.Equal(t, []string{"c100", "c101", "c102"}, got)
	require.Equal(t, 3, cap(got), "a slice of its own size")
}

func TestTheEntryLimitsAreCounted(t *testing.T) {
	source := newFakeSource()
	source.add(fixturePlugin, pluginAction("a"), pluginAction("b"))
	source.add(otherPlugin, pluginAction("a"), pluginAction("b"))
	family := &fakeFamily{tools: []HostTool{hostFixture("omniview/fixture.host.v1")}}
	b := newBuilder(t, source, family)
	b.limits.perPlugin, b.limits.total = 2, 5
	b.Build(t.Context())
	require.Len(t, b.Snapshot().Entries, 5)
	require.Empty(t, b.Snapshot().Omitted)

	source.add(fixturePlugin, pluginAction("c"), pluginAction("b"), pluginAction("a"))
	b.Build(t.Context())
	require.Equal(t, map[string]int{fixturePlugin: 1}, b.Snapshot().Omitted)
	require.Equal(t, []string{
		"omniview/fixture.host.v1", "fixture-plugin/plugin-action/a", "fixture-plugin/plugin-action/b",
		"other-plugin/plugin-action/a", "other-plugin/plugin-action/b",
	}, ids(b.Snapshot().Entries))

	b.limits.total = 3
	b.Build(t.Context())
	require.Equal(t, map[string]int{fixturePlugin: 1, otherPlugin: 2}, b.Snapshot().Omitted)
	require.Len(t, b.Snapshot().Entries, 3)
}

// What is left out is noted against the connections that it runs on, so that only a caller of those is told of it.
func TestWhatIsLeftOutIsNotedByConnection(t *testing.T) {
	kept, left := connectionAction("a"), connectionAction("b")
	left.ConnectionOwner = "owner"
	for name, one := range map[string]struct {
		loans []Loan
		want  gapSet
	}{
		"lent": {
			[]Loan{{Consumer: fixturePlugin, Owner: "owner", Connection: "c2", Started: true}},
			gapSet{{Plugin: fixturePlugin, Owner: "owner", Connection: "c2"}: MissingEntries},
		},
		"not lent": {nil, gapSet{{Plugin: fixturePlugin}: MissingEntries}},
	} {
		runs := runsOn{plugin: fixturePlugin, connected: []string{"c1"}, loans: one.loans, limit: 10, byOwner: map[string]cutIDs{}}
		selected := selectActions([][]sdkaction.Descriptor{{kept, left}}, 1, &runs)
		assert.Equal(t, one.want, selected.gaps, name)
	}

	// A connection that a kept action has no room for is noted too.
	runs := runsOn{plugin: fixturePlugin, connected: []string{"c2", "c1"}, limit: 1, byOwner: map[string]cutIDs{}}
	selected := selectActions([][]sdkaction.Descriptor{{kept}}, 1, &runs)
	assert.Equal(t, gapSet{{Plugin: fixturePlugin, Connection: "c2"}: MissingConnections}, selected.gaps)

	// So is one that is not connected: a caller may be asked about the action by it.
	runs = runsOn{plugin: fixturePlugin, configured: []string{"c2", "c1"}, limit: 1, byOwner: map[string]cutIDs{}}
	selected = selectActions([][]sdkaction.Descriptor{{kept}}, 1, &runs)
	assert.Equal(t, gapSet{{Plugin: fixturePlugin, Connection: "c2"}: MissingConnections}, selected.gaps)
}
