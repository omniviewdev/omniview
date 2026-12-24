package resource

import (
	"context"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// A widget lives in a team (its identity) and is named by a query dimension. When the plugin declares that the
// name dimension selects the native ID (Dimension.SelectsID), an object binding of one widget reads that widget.
const pointWidgetType = "acme::Widget"

func pointWidgetDescriptor(selects, follow bool) resourcev2.ResourceType {
	descriptor := canonicalTestCatalog("p1", pointWidgetType).Types[0]
	everything := resourcev2.QueryScope{{Dimension: "team", Match: resourcev2.ScopeAny}, {Dimension: "name", Match: resourcev2.ScopeAny}}
	descriptor.DefaultRepresentation = descriptor.Representations[0].ID
	descriptor.IdentityDimensions = []resourcev2.Dimension{{Name: "team"}}
	descriptor.QueryDimensions = []resourcev2.Dimension{{Name: "team"}, {Name: "name", SelectsID: selects}}
	descriptor.Capabilities = []resourcev2.Capability{
		{Operation: resourcev2.OperationGet, Scope: everything},
		{Operation: resourcev2.OperationEnumerate, Scope: everything},
	}
	if follow {
		descriptor.Capabilities = append(descriptor.Capabilities, resourcev2.Capability{Operation: resourcev2.OperationSourceUpdates, Scope: everything, Guarantee: resourcev2.ContinuityBestEffort})
	}
	return descriptor
}

func pointWidgetAddress(target resourcev2.ReadTarget, id string) resourcev2.ResourceAddress {
	return resourcev2.ResourceAddress{
		Provider: target.Provider, Authority: target.Authority, Type: pointWidgetType,
		Scope: []resourcev2.ScopeEntry{{Dimension: "team", Value: "blue"}}, ID: id,
	}
}

func pointWidgetRecord(target resourcev2.ReadTarget, id, value string) resourcev2.Record {
	record := canonicalTestRecord(target.Provider, target.Authority, pointWidgetType, id)
	record.Reference.Address = pointWidgetAddress(target, id)
	record.Body.Map["value"] = resourcev2.Value{Kind: "string", String: value}
	return record
}

func pointWidgetObservations(target resourcev2.ReadTarget, value string, ids ...string) []resourcev2.SourceObservation {
	observations := make([]resourcev2.SourceObservation, len(ids))
	for i, id := range ids {
		observations[i] = resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(pointWidgetRecord(target, id, value))}
	}
	return observations
}

func pointWidgetBinding(target resourcev2.ReadTarget, id string) viewdata.ObjectBinding {
	address := pointWidgetAddress(target, id)
	return viewdata.ObjectBinding{
		Plugin: "p1", Representation: target.Representation,
		Subject: resourcev2.Subject{Route: target.Route, Reference: &resourcev2.ResourceReference{Address: address}},
	}
}

// pointWidgetScope is the scope of the one widget id: its team, and its name.
func pointWidgetScope(id string) resourcev2.QueryScope {
	return resourcev2.QueryScope{oneOfScope("team", "blue"), oneOfScope("name", id)}
}

// pointWidgetsFixture is a host with one plugin whose source the test scripts frame by frame.
func pointWidgetsFixture(t *testing.T, selects bool) (*controller, *recordingEmitter, *scriptedSourceProvider, ResolvedTarget) {
	t.Helper()
	ctrl, events, provider, target, _ := pointWidgetsCatalogFixture(t, selects)
	return ctrl, events, provider, target
}

// pointCatalog is the plugin's catalog of widgets, which a test changes: whether the name dimension selects the ID, under which revision and binding epoch.
type pointCatalog struct {
	mu        sync.Mutex
	epoch     string
	label     string
	selects   bool
	sensitive bool
}

func (c *pointCatalog) get(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	catalog := canonicalTestCatalog("p1", pointWidgetType)
	catalog.Types[0] = pointWidgetDescriptor(c.selects, true)
	if c.sensitive {
		catalog.Types[0].History = &resourcev2.HistoryPolicy{Sensitive: true}
	}
	var err error
	catalog.Revision, err = resourcev2.BindCatalogRevision(c.epoch, c.label)
	return catalog, err
}

// set makes the plugin declare (or stop declaring) the dimension that selects the ID, in a new revision of the same binding epoch. The host reads it when it next asks.
func (c *pointCatalog) set(selects bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.selects, c.label = selects, c.label+"+"
}

// declare is set, and has the host read the revision.
func (c *pointCatalog) declare(t *testing.T, ctrl *controller, selects bool) {
	t.Helper()
	c.set(selects)
	c.observe(t, ctrl)
}

// setSensitive makes the plugin declare the type's history sensitive (or stop declaring it), in a new revision that the host reads when it next asks.
func (c *pointCatalog) setSensitive(sensitive bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sensitive, c.label = sensitive, c.label+"+"
}

// observe has the host read the catalog.
func (c *pointCatalog) observe(t *testing.T, ctrl *controller) {
	t.Helper()
	_, _, err := ctrl.ObserveCatalog(testInvocationContext(), "p1", resourcev2.AccessRoute{Connection: "conn-1"})
	require.NoError(t, err)
}

// recoverRoute moves the route's source epoch and binds every session of the route again, in a recovery of its own, as a change of the connection's configuration does.
func recoverRoute(ctrl *controller) {
	const connection = "conn-1"
	ctrl.pluginsMu.Lock()
	generation := ctrl.plugins["p1"]
	if generation.sourceEpoch == nil {
		generation.sourceEpoch = make(map[string]uint64)
	}
	generation.sourceEpoch[connection]++
	epoch := generation.sourceEpoch[connection]
	ctrl.pluginsMu.Unlock()
	ctrl.sources.recoverBinding("p1", connection, generation, epoch)
}

func pointWidgetsCatalogFixture(t *testing.T, selects bool) (*controller, *recordingEmitter, *scriptedSourceProvider, ResolvedTarget, *pointCatalog) {
	t.Helper()
	ctrl, events := newTestControllerWithEmitter(t)
	catalog := &pointCatalog{epoch: bindingTestEpoch(t), label: "widgets", selects: selects}
	provider := &scriptedSourceProvider{opens: make(chan scriptedSourceOpen, 16), mockProvider: &mockProvider{CatalogFunc: catalog.get}}
	registerMockPlugin(ctrl, "p1", provider)
	return ctrl, events, provider, admittedReadTarget(t, ctrl, "p1", "conn-1", pointWidgetType), catalog
}

// viewRows are the ids of the rows a view holds: what its events say, applied in order.
func viewRows(t *testing.T, events *recordingEmitter, view viewdata.Opened) []string {
	t.Helper()
	return (&audienceRig{events: events}).rows(t, view)
}

// viewIDs are the ids of every record any event of the view ever carried.
func viewIDs(t *testing.T, events *recordingEmitter, view viewdata.Opened) []string {
	t.Helper()
	seen := map[string]bool{}
	for _, emitted := range events.EventsWithKey(view.ViewID) {
		event := requireSourceViewEvent(t, emitted)
		for _, record := range slices.Concat(event.Records, event.Upserts) {
			seen[record.Record.Reference.Address.ID] = true
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

func bindingPhase(phase viewdata.Phase) func(viewdata.Event) bool {
	return func(e viewdata.Event) bool { return e.State != nil && e.State.Phase == phase }
}

func openBinding(ctx context.Context, t *testing.T, ctrl *controller, binding viewdata.Binding) viewdata.Opened {
	t.Helper()
	arm := ctrl.ViewArm()
	opened, err := arm.Open(ctx, binding, viewdata.Reader{})
	require.NoError(t, err)
	require.NoError(t, arm.Sync(ctx, opened.ViewID))
	return opened
}

// beginPoint is the first frame of a plugin that confirms the point read it was asked for.
func beginPoint(open scriptedSourceOpen) {
	sourceSend(open.stream, resourcev2.SourceFrame{Begin: &resourcev2.SourceBegin{Mode: open.request.Mode, Point: true}})
}

func TestAnObjectBindingOfATypeThatSelectsAnIDReadsTheOneRecord(t *testing.T) {
	ctrl, events, provider, target := pointWidgetsFixture(t, true)
	_, ctx := windowScope(t, ctrl)

	found := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
	open := sourceNextOpen(t, provider)
	want := pointWidgetAddress(target.Target, "w1")
	require.Equal(t, &want, open.request.Point, "the open names the one record it reads")
	require.Equal(t, pointWidgetScope("w1"), open.request.Target.Scope, "and its scope selects that record by its id")
	beginPoint(open)
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: pointWidgetObservations(open.request.Target, "first", "w1")}})
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	waitSourceView(t, events, found.ViewID, bindingPhase(viewdata.PhaseReady))
	require.Equal(t, []string{"w1"}, viewRows(t, events, found))

	missing := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w9"))
	open = sourceNextOpen(t, provider)
	require.Equal(t, pointWidgetScope("w9"), open.request.Target.Scope)
	beginPoint(open)
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	waitSourceView(t, events, missing.ViewID, bindingPhase(viewdata.PhaseNotFound))
	require.Empty(t, viewRows(t, events, missing), "a complete, empty point read is the record's absence")
}

func TestAPointReadThatThePluginBreaksFailsTheBindingWithItsCode(t *testing.T) {
	for name, tc := range map[string]struct {
		code string
		send func(scriptedSourceOpen)
	}{
		"a plugin that does not confirm the point": {code: "UNSUPPORTED", send: func(open scriptedSourceOpen) {
			sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: pointWidgetObservations(open.request.Target, "first", "w1")}})
		}},
		"a plugin that sends a neighbour of the point": {code: "PROVIDER_ERROR", send: func(open scriptedSourceOpen) {
			beginPoint(open)
			sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: pointWidgetObservations(open.request.Target, "first", "w1", "w2")}})
		}},
	} {
		t.Run(name, func(t *testing.T) {
			ctrl, events, provider, target := pointWidgetsFixture(t, true)
			_, ctx := windowScope(t, ctrl)
			opened := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
			open := sourceNextOpen(t, provider)
			require.NotNil(t, open.request.Point)
			tc.send(open)
			failed := waitSourceView(t, events, opened.ViewID, bindingPhase(viewdata.PhaseFailed))
			require.NotNil(t, failed.State.Error)
			require.Equal(t, tc.code, failed.State.Error.Code)
			require.Empty(t, viewIDs(t, events, opened), "no record of a broken point read reaches the page")
		})
	}
}

// onlyRecord is a host policy that never admits a read of the widgets' collection and admits one widget, w1.
func onlyRecord(_ invocation.Principal, _ string, at invocation.Target) error {
	if _, collection := at.Scope["query-scope"]; collection && at.ResourceType == pointWidgetType {
		return errReaderRefused
	}
	if at.Object != "" && at.Object != "w1" {
		return errReaderRefused
	}
	return nil
}

func TestAPointReadIsAdmittedForItsRecordAndNotForTheCollection(t *testing.T) {
	ctrl, events, provider, target := pointWidgetsFixture(t, true)
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(onlyRecord))
	reader, ctx := windowScope(t, ctrl)

	opened := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
	open := sourceNextOpen(t, provider)
	beginPoint(open)
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: pointWidgetObservations(open.request.Target, "first", "w1")}})
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	waitSourceView(t, events, opened.ViewID, bindingPhase(viewdata.PhaseReady))
	require.Equal(t, []string{"w1"}, viewRows(t, events, opened), "a holder of one record reads it without a read of the collection")
	upserted(open, pointWidgetObservations(open.request.Target, "second", "w1")[0])
	waitSourceView(t, events, opened.ViewID, func(e viewdata.Event) bool { return e.Kind == "changes" && len(e.Upserts) == 1 })

	_, err := ctrl.ViewArm().Open(ctx, pointWidgetBinding(target.Target, "w2"), viewdata.Reader{})
	require.Error(t, err, "nor does it read another record of the collection")
	require.Len(t, ctrl.sources.viewsOf(reader.Principal().Owner()), 1)
	select {
	case other := <-provider.opens:
		t.Fatalf("a refused binding opened a source: %+v", other.request.Point)
	default:
	}
}

func TestAnObjectBindingOfATypeThatDoesNotSelectAnIDStillNeedsTheCollection(t *testing.T) {
	ctrl, _, provider, target := pointWidgetsFixture(t, false)
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(onlyRecord))
	_, ctx := windowScope(t, ctrl)
	_, err := ctrl.ViewArm().Open(ctx, pointWidgetBinding(target.Target, "w1"), viewdata.Reader{})
	require.Error(t, err, "without the plugin's declaration the binding reads the collection, which the holder may not")
	select {
	case open := <-provider.opens:
		t.Fatalf("a refused binding opened a source: %+v", open.request.Target.Scope)
	default:
	}
}

func TestFollowingARecordOfATypeThatSelectsAnIDReadsTheOneRecord(t *testing.T) {
	ctrl, _, provider, target := pointWidgetsFixture(t, true)
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(onlyRecord))
	_, ctx := windowScope(t, ctrl)
	host := &readHost{c: ctrl}
	follow := viewdata.FollowRecord{Plugin: "p1", Route: target.Target.Route, Reference: resourcev2.ResourceReference{Address: pointWidgetAddress(target.Target, "w1")}}
	type followed struct {
		stop func()
		err  error
	}
	done := make(chan followed, 1)
	go func() {
		stop, err := host.FollowRecord(ctx, follow, func(error) {})
		done <- followed{stop: stop, err: err}
	}()
	var open scriptedSourceOpen
	select {
	case open = <-provider.opens:
	case result := <-done:
		t.Fatalf("the follow ended before it opened a source: %v", result.err)
	}
	want := pointWidgetAddress(target.Target, "w1")
	require.Equal(t, &want, open.request.Point)
	require.Equal(t, pointWidgetScope("w1"), open.request.Target.Scope)
	beginPoint(open)
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: pointWidgetObservations(open.request.Target, "first", "w1")}})
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	result := <-done
	require.NoError(t, result.err)
	result.stop()
}

// pointWidgetPlugin is the SDK's own controller, served over the plugin transport, for a widget type: its Get, Enumerate and
// Source count their calls, and its Source watches the whole team, as a plugin without a field-selected watch does.
type pointWidgetPlugin struct {
	gets, enumerates atomic.Int32
	sources          chan resourcev2.SourceRequest
	change           chan struct{}
}

type pointWidgetClient struct{}

func (p *pointWidgetPlugin) nextSource(t *testing.T) resourcev2.SourceRequest {
	t.Helper()
	select {
	case request := <-p.sources:
		return request
	case <-time.After(5 * time.Second):
		t.Fatal("the plugin's source was not opened")
		return resourcev2.SourceRequest{}
	}
}

func newPointWidgetPlugin(t *testing.T, follow bool) (*pointWidgetPlugin, *controller, *recordingEmitter, ResolvedTarget) {
	t.Helper()
	plugin := &pointWidgetPlugin{sources: make(chan resourcev2.SourceRequest, 8), change: make(chan struct{})}
	registration := resourcev2.Registration[pointWidgetClient]{
		Type: pointWidgetType, Scope: resourcev2.QueryScope{{Dimension: "team", Match: resourcev2.ScopeAny}, {Dimension: "name", Match: resourcev2.ScopeAny}},
		Get: func(_ context.Context, _ *pointWidgetClient, request resourcev2.GetRequest) (resourcev2.Record, error) {
			plugin.gets.Add(1)
			address := request.Reference.Address
			if !slices.Contains([]string{"w1", "w2", "w3"}, address.ID) {
				return resourcev2.Record{}, resourcev2.NewError("NOT_FOUND", "No such widget.")
			}
			return pointWidgetRecord(resourcev2.ReadTarget{Provider: address.Provider, Authority: address.Authority}, address.ID, "first"), nil
		},
		Enumerate: func(_ context.Context, _ *pointWidgetClient, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			plugin.enumerates.Add(1)
			records := []resourcev2.Record{
				pointWidgetRecord(request.Target, "w1", "first"), pointWidgetRecord(request.Target, "w2", "first"), pointWidgetRecord(request.Target, "w3", "first"),
			}
			return resourcev2.SourcePage{Records: records, Count: resourcev2.Count{Kind: "unknown"}, Coverage: resourcev2.Coverage{Kind: "complete"}, Consistency: resourcev2.ConsistencyPointInTime}, nil
		},
	}
	if follow {
		registration.Source = func(ctx context.Context, _ *pointWidgetClient, request resourcev2.SourceRequest, emitter resourcev2.SourceEmitter) error {
			plugin.sources <- request
			if err := emitter.Snapshot(ctx, pointWidgetObservations(request.Target, "first", "w1", "w2", "w3")); err != nil {
				return err
			}
			if err := emitter.EndSnapshot(ctx, resourcev2.SourceCoverage{Enumeration: resourcev2.EnumerationExhausted, Consistency: resourcev2.ConsistencyBestEffort}, resourcev2.ContinuityBestEffort); err != nil {
				return err
			}
			select {
			case <-plugin.change:
			case <-ctx.Done():
				return ctx.Err()
			}
			changes := make([]resourcev2.SourceChange, 0, 2)
			for _, observation := range pointWidgetObservations(request.Target, "second", "w2", "w1") {
				changes = append(changes, resourcev2.SourceChange{Kind: resourcev2.SourceChangeUpsert, Observation: &observation})
			}
			if err := emitter.Changes(ctx, changes, nil); err != nil {
				return err
			}
			<-ctx.Done()
			return ctx.Err()
		}
	}
	provider, err := resourcev2.NewController(resourcev2.Config[pointWidgetClient]{
		Catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog := canonicalTestCatalog("p1", pointWidgetType)
			catalog.Types[0] = pointWidgetDescriptor(true, follow)
			return catalog, nil
		},
		Lifecycle: &resourcev2.Lifecycle[pointWidgetClient]{
			LoadConnections: func(context.Context) ([]types.Connection, error) {
				return []types.Connection{{ID: "local"}}, nil
			},
			CreateClient:  func(context.Context, types.Connection) (*pointWidgetClient, error) { return &pointWidgetClient{}, nil },
			DestroyClient: func(context.Context, *pointWidgetClient) error { return nil },
			CheckConnection: func(_ context.Context, connection types.Connection, _ *pointWidgetClient) (types.ConnectionStatus, error) {
				return types.ConnectionStatus{Connection: &connection, Status: types.ConnectionStatusConnected}, nil
			},
		},
		Registrations: []resourcev2.Registration[pointWidgetClient]{registration},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, provider.Close()) })
	transport := setupGRPCProvider(t, provider)
	ctrl, events := newTestControllerWithEmitter(t)
	backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": transport}})
	require.NoError(t, ctrl.OnPluginStart("p1", defaultMeta(), backend))
	t.Cleanup(func() { require.NoError(t, ctrl.OnPluginShutdown("p1", defaultMeta())) })
	_, err = ctrl.StartConnection(testInvocationContext(), "p1", "local")
	require.NoError(t, err)
	return plugin, ctrl, events, admittedReadTarget(t, ctrl, "p1", "local", pointWidgetType)
}

func TestAnObjectBindingGetsItsRecordFromThePluginAndNeverListsTheCollection(t *testing.T) {
	plugin, ctrl, events, target := newPointWidgetPlugin(t, false)
	_, ctx := windowScope(t, ctrl)

	first := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
	waitSourceView(t, events, first.ViewID, bindingPhase(viewdata.PhaseReady))
	require.Equal(t, int32(1), plugin.gets.Load(), "the plugin reads the one record by its id")
	require.Zero(t, plugin.enumerates.Load(), "and never lists the collection")
	require.Equal(t, []string{"w1"}, viewIDs(t, events, first))

	second := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w2"))
	waitSourceView(t, events, second.ViewID, bindingPhase(viewdata.PhaseReady))
	require.Equal(t, int32(2), plugin.gets.Load(), "another record is a read of its own, not the first record's source")
	require.Zero(t, plugin.enumerates.Load())
	require.Equal(t, []string{"w2"}, viewIDs(t, events, second))
	require.Equal(t, []string{"w1"}, viewIDs(t, events, first))
	require.NotSame(t, viewOf(ctrl, first.ViewID).session, viewOf(ctrl, second.ViewID).session)

	missing := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w9"))
	waitSourceView(t, events, missing.ViewID, bindingPhase(viewdata.PhaseNotFound))
	require.Zero(t, plugin.enumerates.Load())
	require.Empty(t, viewIDs(t, events, missing))
}

func TestAnObjectThatOpenedBeforeItsCollectionKeepsItsOwnRead(t *testing.T) {
	plugin, ctrl, events, target := newPointWidgetPlugin(t, true)
	_, ctx := windowScope(t, ctrl)

	object := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
	waitSourceView(t, events, object.ViewID, bindingPhase(viewdata.PhaseReady))
	collection := openBinding(ctx, t, ctrl, resourcesBindingOf(target))
	waitSourceView(t, events, collection.ViewID, bindingPhase(viewdata.PhaseReady))

	requests := []resourcev2.SourceRequest{plugin.nextSource(t), plugin.nextSource(t)}
	slices.SortFunc(requests, func(a, b resourcev2.SourceRequest) int {
		if a.Point == nil {
			return -1
		}
		if b.Point == nil {
			return 1
		}
		return 0
	})
	require.Nil(t, requests[0].Point, "the collection is read as a collection")
	want := pointWidgetAddress(target.Target, "w1")
	require.Equal(t, &want, requests[1].Point, "and the object as its one record, not from the collection's source")
	require.ElementsMatch(t, pointWidgetScope("w1"), requests[1].Target.Scope)

	close(plugin.change)
	waitSourceView(t, events, object.ViewID, func(e viewdata.Event) bool { return e.Kind == "changes" && len(e.Upserts) == 1 })
	waitSourceView(t, events, collection.ViewID, func(e viewdata.Event) bool {
		return e.Kind == "changes" && len(e.Upserts) == 2
	})
	require.Equal(t, []string{"w1", "w2", "w3"}, viewRows(t, events, collection))
	require.Equal(t, []string{"w1"}, viewIDs(t, events, object), "a neighbour the plugin watched never reaches the object's page")
	require.Zero(t, plugin.gets.Load()+plugin.enumerates.Load(), "both follow through the plugin's source")
}
