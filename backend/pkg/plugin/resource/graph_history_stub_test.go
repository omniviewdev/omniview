package resource

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// graph-history: remove at publication
// TestGraphHistoryServiceOverTheBackendOfABuildWithoutHistory is the public build: no history is provided, so Info says
// the build does not have one and every read says the history is unavailable.
func TestGraphHistoryServiceOverTheBackendOfABuildWithoutHistory(t *testing.T) {
	backend, err := graphhistory.Open(graphhistory.Config{Directory: nil, Options: graphhistory.Options{Now: nil}, Logger: nil})
	require.NoError(t, err)
	settings := &historySettings{enabled: true, depth: 2}
	admission := NewGraphHistoryAdmission(
		func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error { return nil },
		newHostWindowRealm(), invocation.NewBoundary(nil), settings, nil, logging.Default(),
	)
	policy := access.New(admission.ingest)
	hub := NewGraphHub(backend, admission, policy, nil)
	service := NewGraphQueryService(admission, hub, policy)
	ctx := context.Background()
	connection := graphquery.InfoRequest{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}}

	info, err := service.Info(ctx, connection)
	require.NoError(t, err)
	assert.False(t, info.Available)
	assert.Equal(t, graphquery.ReasonNotInBuild, info.Reason)
	global, err := service.Info(ctx, graphquery.InfoRequest{PluginID: "", Route: resourcev2.AccessRoute{Connection: ""}})
	require.NoError(t, err)
	assert.Equal(t, graphquery.ReasonNotInBuild, global.Reason)

	_, historyErr := service.History(ctx, graphquery.HistoryRequest{Target: historyTarget("web-0")})
	_, neighbourhoodErr := service.Neighbourhood(ctx, graphquery.NeighbourhoodRequest{Target: historyTarget("web-0")})
	_, findErr := service.Find(ctx, graphquery.FindRequest{Target: historyConnection(), Type: "pods"})
	_, changesErr := service.Changes(ctx, graphquery.ChangesRequest{Target: historyTarget("web-0")})
	_, coverageErr := service.Coverage(ctx, graphquery.CoverageRequest{Target: historyConnection()})
	_, statementErr := service.Statement(ctx, graphquery.StatementRequest{Target: historyConnection(), Text: "any statement text"})
	_, catalogErr := service.Catalog(ctx, graphquery.CatalogRequest{Target: historyConnection()})
	_, refreshErr := service.RefreshLinks(ctx, GraphRefreshLinksRequest{PluginID: connection.PluginID, Route: connection.Route})
	for name, readErr := range map[string]error{
		"History": historyErr, "Neighbourhood": neighbourhoodErr, "Find": findErr, "Changes": changesErr,
		"Coverage": coverageErr, "Statement": statementErr, "Catalog": catalogErr, "RefreshLinks": refreshErr,
	} {
		assert.Equal(t, "UNAVAILABLE", codeOf(t, readErr), name)
	}
	require.NoError(t, NewGraphHistoryAdminService(admission, hub, graphquery.NewPresence(backend), backend, nil).ServiceShutdown(), "shutting down a history that is not there is nothing to do")
}
