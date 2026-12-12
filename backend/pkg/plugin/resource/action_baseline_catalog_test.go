package resource

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkresource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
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
	Catalog sdkresource.Catalog          `json:"catalog"`
	Actions map[string][]json.RawMessage `json:"actions"`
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
	}, nil)
	ctx := invocation.HostContext(b.Context())
	catalog, observation, err := ctrl.ObserveCatalog(ctx, actionBaselinePlugin, actionBaselineRoute)
	require.NoError(b, err)
	request, err := actionBaselineRequest(ctx, ctrl, observation)
	require.NoError(b, err)
	ctx, err = ctrl.admit(ctx, "resource.Action", actionTarget(actionBaselinePlugin, request))
	require.NoError(b, err)
	provider, generation, ctx, cleanup, err := ctrl.operationGeneration(ctx, actionBaselinePlugin, request.Route)
	require.NoError(b, err)
	defer cleanup()
	authority, canonicalProvider := actionIdentity(request)

	b.Run("ColdFetch", func(b *testing.B) {
		mark := wire.since(actionBaselineCounts{})
		b.ReportAllocs()
		for b.Loop() {
			if _, _, err := ctrl.admitOperationCatalog(ctx, actionBaselinePlugin, provider, generation, request.Route, authority, canonicalProvider, request); err != nil {
				b.Fatal(err)
			}
		}
		wire.since(mark).report(b)
		actionBaselineReportCatalog(b, catalog)
	})
	b.Run("Fetched", func(b *testing.B) {
		mark := wire.since(actionBaselineCounts{})
		b.ReportAllocs()
		for b.Loop() {
			if _, _, err := ctrl.admitFetchedOperationCatalog(ctx, actionBaselinePlugin, generation, request.Route, catalog, authority, canonicalProvider, request, nil); err != nil {
				b.Fatal(err)
			}
		}
		wire.since(mark).report(b)
		actionBaselineReportCatalog(b, catalog)
	})
}

// Match the exported type keys and per-type fan-out without replaying native
// descriptors. The shared restart shape stays valid on both SDK releases.
// Both paths include the final discovery fence. RetainedObservation reuses
// route metadata, not action descriptors.
func BenchmarkActionBaselineCatalogDiscovery(b *testing.B) {
	fixture := loadActionBaselineCatalog(b)
	actions := make(map[string][]sdkresource.ActionDescriptor, len(fixture.Actions))
	base := actionBaselineDescriptor("restart", false)
	var total, jsonBytes int
	for _, typ := range fixture.Catalog.Types {
		n := len(fixture.Actions[typ.Type])
		if n == 0 {
			continue
		}
		list := make([]sdkresource.ActionDescriptor, n)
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
	ctrl, wire := newActionBaselineController(b, &mockProvider{
		CatalogFunc: func(context.Context, sdkresource.CatalogRequest) (sdkresource.Catalog, error) {
			return fixture.Catalog, nil
		},
		GetActionsFunc: func(_ context.Context, _ sdkresource.AccessRoute, typ string) ([]sdkresource.ActionDescriptor, error) {
			return actions[typ], nil
		},
	}, nil)
	ctx := invocation.HostContext(b.Context())
	catalog, retained, err := ctrl.ObserveCatalog(ctx, actionBaselinePlugin, actionBaselineRoute)
	require.NoError(b, err)
	for _, mode := range []struct {
		name string
		cold bool
	}{{"ColdObservation", true}, {"RetainedObservation", false}} {
		b.Run(mode.name, func(b *testing.B) {
			mark := wire.since(actionBaselineCounts{})
			b.ReportAllocs()
			for b.Loop() {
				observation := retained
				if mode.cold {
					var err error
					_, observation, err = ctrl.ObserveCatalog(ctx, actionBaselinePlugin, actionBaselineRoute)
					if err != nil {
						b.Fatal(err)
					}
				}
				discoveryCtx := observation.DiscoveryContext(ctx)
				discovered := 0
				for _, typ := range catalog.Types {
					if len(actions[typ.Type]) == 0 {
						continue
					}
					list, err := ctrl.GetActions(discoveryCtx, actionBaselinePlugin, actionBaselineRoute, typ.Type)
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
			wire.since(mark).report(b)
			actionBaselineReportCatalog(b, catalog)
			b.ReportMetric(float64(len(actions)), "action-types")
			b.ReportMetric(float64(total), "descriptors")
			b.ReportMetric(float64(jsonBytes), "descriptors-json-B")
		})
	}
}
