package resource

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkresource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const actionBaselineCatalogEnv = "OMNIVIEW_ACTION_BASELINE_CATALOG"

func makeActionBaselineCatalog() sdkresource.Catalog {
	return sdkresource.Catalog{
		Provider: actionBaselinePlugin,
		Revision: "baseline",
		Coverage: sdkresource.Coverage{Kind: "complete"},
		Types: []sdkresource.ResourceType{{
			Type:               actionBaselineType,
			DisplayName:        "Deployment",
			IdentityDimensions: []sdkresource.Dimension{{Name: "namespace"}},
			QueryDimensions:    []sdkresource.Dimension{{Name: "namespace"}, {Name: "name"}},
			Representations:    []sdkresource.Representation{canonicalTestRepresentation()},
			Capabilities: []sdkresource.Capability{{
				Operation: sdkresource.OperationAction,
				Scope:     sdkresource.QueryScope{{Dimension: "name", Match: sdkresource.ScopeAny}, {Dimension: "namespace", Match: sdkresource.ScopeAny}},
			}},
		}},
	}
}

type actionBaselineCatalogFixture struct {
	Catalog sdkresource.Catalog               `json:"catalog"`
	Actions map[string][]sdkaction.Descriptor `json:"actions"`
}

func loadActionBaselineCatalog(tb testing.TB) actionBaselineCatalogFixture {
	tb.Helper()
	path := os.Getenv(actionBaselineCatalogEnv)
	if path == "" {
		tb.Skipf("set %s to the synthetic Kubernetes catalog export", actionBaselineCatalogEnv)
	}
	data, err := os.ReadFile(path)
	require.NoError(tb, err)
	var fixture actionBaselineCatalogFixture
	require.NoError(tb, json.Unmarshal(data, &fixture))
	require.NoError(tb, sdkresource.ValidateCatalog(fixture.Catalog))
	require.NotEmpty(tb, fixture.Actions)
	for typ, descriptors := range fixture.Actions {
		require.NoError(tb, sdkresource.ValidateActionCatalogResponse(actionBaselineRoute(), typ, descriptors))
	}
	return fixture
}

func actionBaselineReportCatalog(b *testing.B, catalog sdkresource.Catalog) {
	b.Helper()
	wire, err := sdkresource.ToProtoCatalog(catalog)
	require.NoError(b, err)
	b.ReportMetric(float64(proto.Size(wire)), "catalog-proto-B")
	b.ReportMetric(float64(len(catalog.Types)), "catalog-types")
}

// ColdFetch reacquires the published catalog over gRPC per operation. The
// transport and route identity stay warm; first-use identity persistence is
// outside the measurement. Fetched excludes transport but admits the same catalog.
func BenchmarkActionBaselineCatalogAdmission(b *testing.B) {
	fixture := loadActionBaselineCatalog(b)
	ctrl, wire := newActionBaselineController(b, &mockProvider{
		CatalogFunc: func(context.Context, sdkresource.CatalogRequest) (sdkresource.Catalog, error) {
			return fixture.Catalog, nil
		},
	})
	ctx := invocation.HostContext(b.Context())
	catalog, observation, err := ctrl.ObserveCatalog(ctx, actionBaselinePlugin, actionBaselineRoute())
	require.NoError(b, err)
	request, err := actionBaselineRequest(ctx, ctrl, observation, actionBaselineType, "restart")
	require.NoError(b, err)
	target := referenceTarget(actionBaselinePlugin, request.Route, request.Reference)
	target.Action = request.Action
	ctx, err = ctrl.admit(ctx, "resource.Action", target)
	require.NoError(b, err)
	provider, generation, ctx, cleanup, err := ctrl.operationGeneration(ctx, actionBaselinePlugin, request.Route)
	require.NoError(b, err)
	defer cleanup()
	authority, canonicalProvider := request.Reference.Address.Authority, request.Reference.Address.Provider

	b.Run("ColdFetch", func(b *testing.B) {
		mark := wire.since(actionBaselineCounts{})
		b.ReportAllocs()
		for b.Loop() {
			if _, _, admitErr := ctrl.admitOperationCatalog(ctx, actionBaselinePlugin, provider, generation, request.Route, authority, canonicalProvider, request); admitErr != nil {
				b.Fatal(admitErr)
			}
		}
		wire.since(mark).report(b)
		actionBaselineReportCatalog(b, catalog)
	})
	b.Run("Fetched", func(b *testing.B) {
		mark := wire.since(actionBaselineCounts{})
		b.ReportAllocs()
		for b.Loop() {
			if _, _, admitErr := ctrl.admitFetchedOperationCatalog(ctx, actionBaselinePlugin, generation, request.Route, catalog, authority, canonicalProvider, request, nil); admitErr != nil {
				b.Fatal(admitErr)
			}
		}
		wire.since(mark).report(b)
		actionBaselineReportCatalog(b, catalog)
	})
}

// Match the exported type keys and per-type fan-out with a uniform descriptor shape.
func makeActionBaselineDiscoveryActions(b *testing.B, fixture actionBaselineCatalogFixture) (map[string][]sdkaction.Descriptor, int, int) {
	b.Helper()
	actions := make(map[string][]sdkaction.Descriptor, len(fixture.Actions))
	base := actionBaselineDescriptor("restart", false, sdkaction.EffectWrite)
	var total, jsonBytes int
	for _, typ := range fixture.Catalog.Types {
		n := len(fixture.Actions[typ.Type])
		if n == 0 {
			continue
		}
		list := make([]sdkaction.Descriptor, n)
		for i := range list {
			list[i] = base
			list[i].ID += "-" + strconv.Itoa(total+i)
		}
		actions[typ.Type] = list
		total += n
		data, err := json.Marshal(list)
		require.NoError(b, err)
		jsonBytes += len(data)
	}
	return actions, total, jsonBytes
}

// Both paths include the final discovery fence. RetainedObservation reuses
// route metadata, not action descriptors.
func BenchmarkActionBaselineCatalogDiscovery(b *testing.B) {
	fixture := loadActionBaselineCatalog(b)
	actions, total, jsonBytes := makeActionBaselineDiscoveryActions(b, fixture)
	ctrl, wire := newActionBaselineController(b, &mockProvider{
		CatalogFunc: func(context.Context, sdkresource.CatalogRequest) (sdkresource.Catalog, error) {
			return fixture.Catalog, nil
		},
		GetActionsFunc: func(_ context.Context, _ sdkresource.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
			return actions[typ], nil
		},
	})
	ctx := invocation.HostContext(b.Context())
	catalog, retained, err := ctrl.ObserveCatalog(ctx, actionBaselinePlugin, actionBaselineRoute())
	require.NoError(b, err)
	for _, mode := range []struct {
		name string
		cold bool
	}{{name: "ColdObservation", cold: true}, {name: "RetainedObservation", cold: false}} {
		b.Run(mode.name, func(b *testing.B) {
			mark := wire.since(actionBaselineCounts{})
			b.ReportAllocs()
			runActionBaselineCatalogDiscovery(ctx, b, ctrl, retained, catalog.Types, actions, total, mode.cold)
			wire.since(mark).report(b)
			actionBaselineReportCatalog(b, catalog)
			b.ReportMetric(float64(len(actions)), "action-types")
			b.ReportMetric(float64(total), "descriptors")
			b.ReportMetric(float64(jsonBytes), "descriptors-json-B")
		})
	}
}

func runActionBaselineCatalogDiscovery(
	ctx context.Context,
	b *testing.B,
	ctrl *controller,
	retained Observation,
	types []sdkresource.ResourceType,
	actions map[string][]sdkaction.Descriptor,
	total int,
	cold bool,
) {
	route := actionBaselineRoute()
	for b.Loop() {
		observation := retained
		if cold {
			var observeErr error
			_, observation, observeErr = ctrl.ObserveCatalog(ctx, actionBaselinePlugin, route)
			if observeErr != nil {
				b.Fatal(observeErr)
			}
		}
		discoveryCtx := observation.DiscoveryContext(ctx)
		discovered := 0
		for _, typ := range types {
			if len(actions[typ.Type]) == 0 {
				continue
			}
			list, err := ctrl.GetActions(discoveryCtx, actionBaselinePlugin, route, typ.Type)
			if err != nil {
				b.Fatal(err)
			}
			discovered += len(list)
		}
		if discovered != total {
			b.Fatalf("discovered %d actions, want %d", discovered, total)
		}
		if err := observation.ValidateDiscovery(ctx); err != nil {
			b.Fatal(err)
		}
	}
}
