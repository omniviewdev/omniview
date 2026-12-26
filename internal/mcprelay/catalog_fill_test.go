package mcprelay

import (
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v1/logs"
)

// countingService is the controller, counting the reads of resource types and of their actions that the relay asks of it.
type countingService struct {
	resource.Controller
	hub interface {
		agentActionSource
		typeActionReader
	}
	typeReads, actionReads atomic.Int32
	// onRead is told the number of each read of actions.
	onRead func(read int32)
}

func (s *countingService) Catalog(ctx context.Context, plugin string, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	s.typeReads.Add(1)
	return s.Controller.Catalog(ctx, plugin, request)
}

func (s *countingService) IndexActions(
	ctx context.Context, plugin string, route resourcev2.AccessRoute, typ string, catalog resourcev2.Catalog,
) ([]sdkaction.Descriptor, actions.Stamp, error) {
	if read := s.actionReads.Add(1); s.onRead != nil {
		s.onRead(read)
	}
	return s.hub.IndexActions(ctx, plugin, route, typ, catalog)
}

func (s *countingService) ConfirmIndex(
	ctx context.Context, plugin string, route resourcev2.AccessRoute, catalog resourcev2.Catalog, listed actions.Stamp,
) error {
	return s.hub.ConfirmIndex(ctx, plugin, route, catalog, listed)
}

func (s *countingService) ObserveAgentActions(ctx context.Context, plugin string, route resourcev2.AccessRoute) ([]sdkaction.Descriptor, actions.ActionObservation, error) {
	return s.hub.ObserveAgentActions(ctx, plugin, route)
}

func (s *countingService) ObserveActions(ctx context.Context, plugin string, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, actions.ActionObservation, error) {
	return s.hub.ObserveActions(ctx, plugin, route, typ)
}

// countedHub is what of the controller's hub countingService asks.
type countedHub interface {
	agentActionSource
	typeActionReader
}

// A relay that started and idles reads no resource type and no action of one. Held, the fill reads them over the real
// controller, starts no connection, and its reads cause no further build.
func TestTheFillReadsOverTheControllerOnlyWhileHeld(t *testing.T) {
	state := appstate.NewTestService(t)
	epoch, err := resourcev2.NewCatalogBindingEpoch()
	require.NoError(t, err)
	provider := &lazyCatalogProvider{generatedNativeSource: &generatedNativeSource{epoch: epoch, revision: "one", actions: true}}
	authority := NewAuthority()
	ctrl := resource.NewController(logging.NewNop(), nil, state.PluginStore, invocation.NewBoundary(authority))
	ctrl.Run(context.Background())
	require.NoError(t, ctrl.OnPluginStart("alpha", config.PluginMeta{}, plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": provider}})))
	shutdown, ok := ctrl.(interface{ ServiceShutdown() error })
	require.True(t, ok)
	t.Cleanup(func() {
		require.NoError(t, ctrl.OnPluginStop("alpha", config.PluginMeta{}))
		require.NoError(t, shutdown.ServiceShutdown())
	})
	hub, ok := ctrl.(interface {
		agentActionSource
		typeActionReader
	})
	// Counted apart from the controller's own reads: these are what the relay asks.
	require.True(t, ok)
	service := &countingService{Controller: ctrl, hub: hub}
	relay := New(Options{Log: logging.NewNop(), Store: &memoryStore{}, Connections: service, Authority: authority, Version: "test"})
	t.Cleanup(func() { require.NoError(t, relay.ServiceShutdown()) })
	require.NoError(t, relay.loadConfig())
	_, err = ctrl.StartConnection(invocation.HostContext(t.Context()), "alpha", "route-a")
	require.NoError(t, err)
	relay.resync()
	builder := relay.Catalog()
	builder.Wait()
	require.Zero(t, service.typeReads.Load())
	require.Zero(t, service.actionReads.Load())
	started := provider.starts.Load()
	builds := builder.Snapshot().Reads

	release := builder.HoldResources()
	builder.Wait()

	var ops []string
	for _, entry := range builder.Snapshot().Entries {
		if entry.Lane == toolcatalog.LaneOp || entry.Lane == toolcatalog.LaneAction {
			ops = append(ops, entry.ID)
		}
	}
	assert.Equal(t, []string{
		"alpha/action/opaque/items/calculate", "alpha/op/opaque/items/delete", "alpha/op/opaque/items/enumerate",
		"alpha/op/opaque/items/query.fixture.filter.v1",
	}, ops)
	assert.EqualValues(t, 1, service.typeReads.Load())
	assert.EqualValues(t, 1, service.actionReads.Load())
	assert.Equal(t, started, provider.starts.Load(), "the fill starts no connection")
	assert.Equal(t, builds, builder.Snapshot().Reads, "a read of the fill asks for no build")
	release()
	builder.Wait()
	assert.Empty(t, builder.Snapshot().Omitted)
}

// retiringService is a connections service that tells of retirements, with one type that has an action on each connection.
type retiringService struct {
	*hubFake
	mu          sync.Mutex
	retired     func(plugin, connection string)
	actionReads []string
}

func (s *retiringService) OnCatalogRetired(callback func(plugin, connection string)) func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.retired = callback
	return func() {}
}

func (*retiringService) Features(context.Context, string) (resourcev2.FeatureSet, error) {
	return resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeaturePreparedActions}}, nil
}

func (*retiringService) Catalog(context.Context, string, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	var out resourcev2.Catalog
	var item resourcev2.ResourceType
	item.Type, item.DisplayName = "items", "Items"
	item.Capabilities = []resourcev2.Capability{{Operation: resourcev2.OperationAction}}
	out.Provider, out.Revision, out.Types = "fixture", "1", []resourcev2.ResourceType{item}
	return out, nil
}

func (s *retiringService) IndexActions(_ context.Context, plugin string, route resourcev2.AccessRoute, typ string, _ resourcev2.Catalog) ([]sdkaction.Descriptor, actions.Stamp, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.actionReads = append(s.actionReads, plugin+"/"+route.Connection+"/"+typ)
	var under actions.Stamp
	return nil, under, nil
}

func (*retiringService) ConfirmIndex(context.Context, string, resourcev2.AccessRoute, resourcev2.Catalog, actions.Stamp) error {
	return nil
}

func (s *retiringService) reads() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := slices.Clone(s.actionReads)
	s.actionReads = nil
	return out
}

// The controller's retirement of a connection reaches the fill, which reads the connection's actions again.
func TestARetiredConnectionIsReadAgain(t *testing.T) {
	service := &retiringService{hubFake: &hubFake{
		declared: map[string][]sdkaction.Descriptor{"widgets": nil}, fakeConnections: &fakeConnections{
			connections: map[string][]sdktypes.Connection{"widgets": {{ID: "c1", Name: "One"}}},
			states: map[string][]resource.ConnectionState{"widgets": {{
				Connection: sdktypes.Connection{ID: "c1", Name: "One"}, Readiness: sdktypes.ConnectionStatusConnected,
			}}},
		},
	}}
	relay := New(Options{Log: logging.NewNop(), Store: &memoryStore{}, Connections: service, Version: "test"})
	t.Cleanup(func() { require.NoError(t, relay.ServiceShutdown()) })
	require.NoError(t, relay.loadConfig())
	relay.resync()
	t.Cleanup(relay.Catalog().HoldResources())
	relay.Catalog().Wait()
	require.Equal(t, []string{"widgets/c1/items"}, service.reads())
	service.mu.Lock()
	retired := service.retired
	service.mu.Unlock()
	require.NotNil(t, retired, "the relay subscribes to retirements")

	retired("widgets", "c1")
	relay.Catalog().Wait()

	require.Equal(t, []string{"widgets/c1/items"}, service.reads())
}

// connectedSource reads the resource types and actions as the relay does, of the connections given.
type connectedSource struct {
	catalogSource
	plugin      string
	connections []string
}

func (s connectedSource) Plugins(context.Context) (map[string]string, error) {
	return map[string]string{s.plugin: s.plugin}, nil
}

func (s connectedSource) Inventory(context.Context) toolcatalog.Inventory {
	ids := map[string][]string{s.plugin: s.connections}
	return toolcatalog.Inventory{Configured: ids, Connected: ids, Complete: true}
}

func (connectedSource) Actions(context.Context, string, string) ([]sdkaction.Descriptor, error) {
	return nil, nil
}

// fillOver is a held tool catalog over the connections of relay's service.
func fillOver(t *testing.T, relay *Relay, connections ...string) *toolcatalog.Builder {
	t.Helper()
	builder := toolcatalog.New(toolcatalog.Options{
		Context: invocation.HostContext(context.Background()),
		Source:  connectedSource{catalogSource: catalogSource{relay: relay}, plugin: "fixture", connections: connections},
	})
	t.Cleanup(builder.Close)
	builder.Build(invocation.HostContext(t.Context()))
	t.Cleanup(builder.HoldResources())
	return builder
}

// parityService declares health and scope values over the real controller.
type parityService struct {
	*laneService
	index typeActionReader
	// one keeps the reads apart: the generated provider counts its calls with no lock of its own, and the fill reads two
	// connections at once.
	one *sync.Mutex
}

func (s parityService) Catalog(ctx context.Context, plugin string, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	s.one.Lock()
	defer s.one.Unlock()
	return s.laneService.Catalog(ctx, plugin, request)
}

func (s parityService) ConfirmIndex(
	ctx context.Context, plugin string, route resourcev2.AccessRoute, catalog resourcev2.Catalog, listed actions.Stamp,
) error {
	s.one.Lock()
	defer s.one.Unlock()
	return s.index.ConfirmIndex(ctx, plugin, route, catalog, listed)
}

func (s parityService) Features(context.Context, string) (resourcev2.FeatureSet, error) {
	return resourcev2.FeatureSet{Traits: []resourcev2.Feature{
		resourcev2.FeatureHealth, resourcev2.FeatureScopeValues, resourcev2.FeaturePreparedActions,
	}}, nil
}

func (s parityService) IndexActions(
	ctx context.Context, plugin string, route resourcev2.AccessRoute, typ string, catalog resourcev2.Catalog,
) ([]sdkaction.Descriptor, actions.Stamp, error) {
	s.one.Lock()
	defer s.one.Unlock()
	return s.index.IndexActions(ctx, plugin, route, typ, catalog)
}

// The index has the (type, operation) pairs that the relay's own projection offers, with the same trusted reads. The
// generated provider cannot declare a query dimension and a get at once, so each is a case.
func TestTheFillsOperationsAreTheRelaysProjection(t *testing.T) {
	t.Run("query dimensions", func(t *testing.T) {
		requireParity(t, func(s *generatedNativeSource) { s.scopeDiscovery = true }, " scope_values")
	})
	t.Run("actions", func(t *testing.T) {
		requireParity(t, func(s *generatedNativeSource) { s.actions, s.gets = true, true },
			"opaque/items get", "opaque/items health", "opaque/items metrics", "opaque/items logs", "opaque/items action calculate")
	})
}

func requireParity(t *testing.T, declare func(*generatedNativeSource), covers ...string) {
	t.Helper()
	ctrl, source := generatedController(t)
	declare(source)
	index, ok := ctrl.(typeActionReader)
	require.True(t, ok)
	service := parityService{laneService: newLaneService(t, ctrl), index: index, one: new(sync.Mutex)}
	readers := ResourceReaders{
		Metrics: &fakeMetricReader{}, Logs: &fakeLogsV1{handlers: map[string][]sdklogs.Handler{"fixture": {{Resource: "opaque/items"}}}},
	}
	routes := []ResourceRoute{
		{PluginID: "fixture", Route: resourcev2.AccessRoute{Connection: "route-a"}},
		{PluginID: "fixture", Route: resourcev2.AccessRoute{Connection: "route-b"}},
	}
	tools, err := BuildResourceCatalogWithReaders(invocation.HostContext(t.Context()), service, routes, readers)
	require.NoError(t, err)
	projected := map[string]bool{}
	offer := func(typ, op string, trusted bool) { projected[typ+" "+op] = trusted }
	for _, tool := range tools {
		binding, trusted := tool.Resource, tool.agentPolicy().TrustedReadOnly()
		switch binding.Operation {
		case opResourceAction:
			offer(binding.Type, "action "+binding.Action, trusted)
		case opGetResourceEvents, opGetHealth:
			for typ := range binding.Types {
				offer(typ, tool.Name, trusted)
			}
		case "resource.ScopeValues":
			offer("", "scope_values", trusted)
		case "resource.NativeQuery":
			offer(binding.Type, "query."+binding.Language, trusted)
		default:
			offer(binding.Type, tool.Name, trusted)
		}
	}
	for _, offered := range covers {
		require.Contains(t, projected, offered)
	}

	relay := New(Options{Log: logging.NewNop(), Store: &memoryStore{}, Connections: service, Metrics: readers.Metrics, Logs: readers.Logs, Version: "test"})
	t.Cleanup(func() { require.NoError(t, relay.ServiceShutdown()) })
	require.NoError(t, relay.loadConfig())
	builder := fillOver(t, relay, "route-a", "route-b")
	builder.Wait()

	indexed := map[string]bool{}
	for _, entry := range builder.Snapshot().Entries {
		var typ string
		if entry.Resource != nil {
			typ = entry.Resource.Type
		}
		name := entry.Name
		if entry.Lane == toolcatalog.LaneAction {
			name = "action " + name
		}
		indexed[typ+" "+name] = entry.TrustedRead
	}
	assert.Equal(t, projected, indexed)
}

// heldCatalog is a provider whose next catalog read, once armed, waits after it answered.
type heldCatalog struct {
	*generatedNativeSource
	armed         atomic.Bool
	entered, hold chan struct{}
	// competing is the count of reads, once set, after which one read waits too: reading says it does, until resume.
	competing       atomic.Int32
	reading, resume chan struct{}
}

func (p *heldCatalog) Catalog(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	catalog, err := p.generatedNativeSource.Catalog(ctx, request)
	if p.armed.CompareAndSwap(true, false) {
		close(p.entered)
		<-p.hold
	} else if p.competing.Add(-1) == 0 {
		close(p.reading)
		<-p.resume
	}
	return catalog, err
}

// Just after a connect the fill can read a catalog before the route has a binding, and that read retires what the registry
// is acquiring for the route. A cold acquisition that is under way then fails closed, and the next one succeeds.
func TestARunObservedWhileTheFillReadsFailsClosedAtWorst(t *testing.T) {
	state := appstate.NewTestService(t)
	epoch, err := resourcev2.NewCatalogBindingEpoch()
	require.NoError(t, err)
	reading, finish := make(chan struct{}), make(chan struct{})
	provider := &heldCatalog{
		generatedNativeSource: &generatedNativeSource{epoch: epoch, revision: "one", actions: true},
		entered:               make(chan struct{}), hold: make(chan struct{}),
		reading: reading, resume: finish,
	}
	ctrl := resource.NewController(logging.NewNop(), nil, state.PluginStore, invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })))
	ctrl.Run(context.Background())
	require.NoError(t, ctrl.OnPluginStart("fixture", config.PluginMeta{}, plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": provider}})))
	shutdown, ok := ctrl.(interface{ ServiceShutdown() error })
	require.True(t, ok)
	t.Cleanup(func() {
		require.NoError(t, ctrl.OnPluginStop("fixture", config.PluginMeta{}))
		require.NoError(t, shutdown.ServiceShutdown())
	})
	hub, ok := ctrl.(typeObserver)
	require.True(t, ok)
	relay := New(Options{Log: logging.NewNop(), Store: &memoryStore{}, Connections: ctrl, Version: "test"})
	t.Cleanup(func() { require.NoError(t, relay.ServiceShutdown()) })
	require.NoError(t, relay.loadConfig())
	provider.armed.Store(true)
	builder := fillOver(t, relay, "route-a")
	<-provider.entered

	// The fill has its catalog and has not been admitted yet. An acquisition of the route's actions starts and is held.
	observe := func() error {
		_, _, observeErr := hub.ObserveActions(invocation.HostContext(t.Context()), "fixture", resourcev2.AccessRoute{Connection: "route-a"}, "opaque/items")
		return observeErr
	}
	provider.competing.Store(1)
	observed := make(chan error, 1)
	go func() { observed <- observe() }()
	<-reading
	close(provider.hold)
	builder.Wait()
	close(finish)

	err = <-observed
	require.Error(t, err)
	require.Equal(t, "RESET_REQUIRED", apperror.ForResource(err, "").Code, err.Error())
	require.NoError(t, observe())
	var indexed []string
	for _, entry := range builder.Snapshot().Entries {
		if strings.HasPrefix(entry.ID, "fixture/action/") {
			indexed = append(indexed, entry.ID)
		}
	}
	require.Equal(t, []string{"fixture/action/opaque/items/calculate"}, indexed)
}

// typeObserver observes the actions of a type as a run does.
type typeObserver interface {
	ObserveActions(context.Context, string, resourcev2.AccessRoute, string) ([]sdkaction.Descriptor, actions.ActionObservation, error)
}

// unreadFeatures is a service whose plugin does not say its features while failing is set.
type unreadFeatures struct {
	*retiringService
	failing atomic.Bool
}

func (s *unreadFeatures) Features(ctx context.Context, plugin string) (resourcev2.FeatureSet, error) {
	if s.failing.Load() {
		return resourcev2.FeatureSet{}, resourcev2.NewError("UNAVAILABLE", "not now")
	}
	return s.retiringService.Features(ctx, plugin)
}

// A read of a plugin's features that failed does not say that it runs no action: the types are still being read.
func TestAFailedFeatureReadIsStillReading(t *testing.T) {
	service := &unreadFeatures{retiringService: &retiringService{hubFake: &hubFake{
		declared: map[string][]sdkaction.Descriptor{"widgets": nil}, fakeConnections: &fakeConnections{
			connections: map[string][]sdktypes.Connection{"widgets": {{ID: "c1", Name: "One"}}},
			states: map[string][]resource.ConnectionState{"widgets": {{
				Connection: sdktypes.Connection{ID: "c1", Name: "One"}, Readiness: sdktypes.ConnectionStatusConnected,
			}}},
		},
	}}}
	service.failing.Store(true)
	relay := New(Options{Log: logging.NewNop(), Store: &memoryStore{}, Connections: service, Version: "test"})
	t.Cleanup(func() { require.NoError(t, relay.ServiceShutdown()) })
	require.NoError(t, relay.loadConfig())
	relay.resync()
	t.Cleanup(relay.Catalog().HoldResources())
	relay.Catalog().Wait()

	snapshot := relay.Catalog().Snapshot()
	assert.False(t, snapshot.ResourcesComplete)
	assert.True(t, snapshot.ResourcesReading)
	assert.Empty(t, service.reads(), "no action is read before the plugin said that it can run one")

	service.failing.Store(false)
	relay.resync()
	relay.Catalog().Wait()
	assert.False(t, relay.Catalog().Snapshot().ResourcesReading)
	assert.Equal(t, []string{"widgets/c1/items"}, service.reads())
}
