package resource

import (
	"context"
	"encoding/json"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestObservedSearchKindPreferences(t *testing.T) {
	const configType, workloadType = "app::Config", "app::Workload"
	ctrl, _ := newTestControllerWithEmitter(t)
	owner := invocation.NewScope(invocation.KindWindow)
	service := NewObservedResourceSearch(ctrl, owner)
	var calls atomic.Int32
	for _, plugin := range []string{"p1", "p2"} {
		registerMockPlugin(ctrl, plugin, &mockProvider{
			CatalogFunc: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
				calls.Add(1)
				catalog := canonicalTestCatalog("native", configType)
				catalog.Types = append(catalog.Types, canonicalTestCatalog("native", workloadType).Types[0])
				return catalog, nil
			},
			EnumerateFunc: func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
				calls.Add(1)
				name, dashboard := "grafana-config", "dashboard"
				if req.Target.Type == workloadType {
					name, dashboard = "grafana-workload-canary", "dashbaord"
				}
				rows := []resourcev2.Record{sourceTestRecord(req.Target, name, ""), sourceTestRecord(req.Target, dashboard, "")}
				return resourcev2.SourcePage{Records: rows, Count: resourcev2.Count{Kind: "exact", Value: new("2")}, Coverage: rows[0].Coverage, Consistency: resourcev2.ConsistencyBestEffort}, nil
			},
		})
		for _, connection := range []string{"prod", "stage"} {
			for _, kind := range []string{configType, workloadType} {
				target := admittedReadTarget(t, ctrl, plugin, connection, kind)
				_, err := ctrl.Enumerate(owner.Context(t.Context()), plugin, HostEnumerateRequest{
					TargetID: target.TargetID, Request: resourcev2.EnumerateRequest{Target: target.Target, PageSize: 2},
				})
				require.NoError(t, err)
			}
		}
	}
	before := calls.Load()
	search := func(query, payload string) ObservedResourceHit {
		t.Helper()
		var scope ObservedResourceScope
		require.NoError(t, json.Unmarshal([]byte(payload), &scope))
		hits := searchObserved(t, service, query, scope).Hits
		require.Len(t, hits, 1)
		return hits[0]
	}
	const active = `{"rankingContext":{"pluginID":"p1","connectionID":"prod","activeTypeVisualKey":"type:native/app::Workload"},"kindHints":{"p1":{"priorities":{"type:native/app::Workload":"low","type:native/app::Config":"high"}}}}`
	hit := search("grafana", active)
	require.Equal(t, workloadType, hit.ResourceKey, "active catalog kind wins before truncation")
	require.Equal(t, "p1", hit.PluginID)
	require.Equal(t, "prod", hit.ConnectionID)
	const policy = `{"kindHints":{"p1":{"priorities":{"type:native/app::Workload":"high","type:native/app::Config":"low"}}}}`
	require.Equal(t, search("grafana", `{}`), search("grafana", policy), "global results without an origin do not take plugin priority")
	scopedPolicy := `{"pluginID":"p1",` + policy[1:]
	require.Equal(t, workloadType, search("grafana", scopedPolicy).ResourceKey)
	require.Equal(t, configType, search("grafana", `{"pluginID":"p2",`+policy[1:]).ResourceKey, "one plugin cannot rank another plugin's identical native types")
	require.Equal(t, "exact", search("dashboard", active).Tier, "an exact name beats the active kind's typo")
	const wrongProvider = `{"rankingContext":{"pluginID":"p1","connectionID":"prod","activeTypeVisualKey":"type:p1/app::Workload"}}`
	require.Equal(t, configType, search("grafana", wrongProvider).ResourceKey, "plugin ID is not the catalog provider ID")

	const neutralPolicy = `{"pluginID":"p1","kindHints":{"p1":{"priorities":{"type:native/app::Workload":"normal"}}}}`
	require.Equal(t, search("grafana", `{"pluginID":"p1"}`), search("grafana", neutralPolicy))
	const invalidPolicy = `{"pluginID":"p1","kindHints":{"p1":{"priorities":{"type:native/app::Workload":"MAX","type:native/APP::Workload":"high"}}}}`
	require.Equal(t, configType, search("grafana", invalidPolicy).ResourceKey, "out-of-range values and noncanonical identities are neutral")
	unknownRoute := `{"rankingContext":{"pluginID":"p1","connectionID":"PROD","activeTypeVisualKey":"type:native/app::Workload"},` + policy[1:]
	require.Equal(t, search("grafana", `{}`), search("grafana", unknownRoute), "stale route cannot move global hits")
	tooMany := make(map[string]string)
	for n := range 64 {
		tooMany["type:native/unobserved-"+strconv.Itoa(n)] = "high"
	}
	cappedPolicy := ObservedResourceScope{PluginID: "p1", KindHints: map[string]ObservedResourceKindHints{
		"p1": {Priorities: map[string]string{"type:native/app::Workload": "high"}},
		"p2": {Priorities: tooMany},
	}}
	hits := searchObserved(t, service, "grafana", cappedPolicy).Hits
	require.Len(t, hits, 1)
	require.Equal(t, configType, hits[0].ResourceKey, "a request over the total hint budget must stay neutral")
	delete(tooMany, "type:native/unobserved-0")
	hits = searchObserved(t, service, "grafana", cappedPolicy).Hits
	require.Len(t, hits, 1)
	require.Equal(t, workloadType, hits[0].ResourceKey, "the bound admits exactly 64 declarations")

	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, target invocation.Target) error {
		if operation == observedSearchOperation && target.ResourceType == workloadType {
			return resourcev2.NewError("FORBIDDEN", "Revoked resource kind.")
		}
		return nil
	}))
	require.Equal(t, configType, search("grafana", active).ResourceKey, "a preferred kind needs admitted observations")
	require.Equal(t, before, calls.Load(), "ranking must not call the provider")
}
