package resource

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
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
	admission := NewGraphHistoryAdmission(
		func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error { return nil },
		invocation.NewScope(invocation.KindWindow), invocation.NewBoundary(nil), backend, &historySettings{enabled: true, depth: 2}, nil, logging.Default(),
	)
	service := NewGraphHistoryService(admission)
	ctx := context.Background()
	connection := GraphHistoryInfoRequest{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}}

	info, err := service.Info(ctx, connection)
	require.NoError(t, err)
	assert.False(t, info.Available)
	assert.Equal(t, graphhistory.ReasonNotInBuild, info.Reason)
	global, err := service.Info(ctx, GraphHistoryInfoRequest{PluginID: "", Route: resourcev2.AccessRoute{Connection: ""}})
	require.NoError(t, err)
	assert.Equal(t, graphhistory.ReasonNotInBuild, global.Reason)

	_, historyErr := service.History(ctx, GraphHistoryRequest{Target: historyTarget("web-0")})
	_, neighbourhoodErr := service.Neighbourhood(ctx, GraphHistoryNeighbourhoodRequest{Target: historyTarget("web-0")})
	_, findErr := service.Find(ctx, GraphHistoryFindRequest{Target: historyConnection(), Type: "pods"})
	_, changesErr := service.Changes(ctx, GraphHistoryChangesRequest{Target: historyTarget("web-0")})
	_, coverageErr := service.Coverage(ctx, GraphHistoryCoverageRequest{Target: historyConnection()})
	_, statementErr := service.Statement(ctx, GraphHistoryStatementRequest{Target: historyConnection(), Text: "any statement text"})
	_, catalogErr := service.Catalog(ctx, GraphHistoryCatalogRequest{Target: historyConnection()})
	for name, readErr := range map[string]error{
		"History": historyErr, "Neighbourhood": neighbourhoodErr, "Find": findErr, "Changes": changesErr,
		"Coverage": coverageErr, "Statement": statementErr, "Catalog": catalogErr,
	} {
		assert.Equal(t, "UNAVAILABLE", codeOf(t, readErr), name)
	}
	require.NoError(t, NewGraphHistoryAdminService(admission, nil).ServiceShutdown(), "shutting down a history that is not there is nothing to do")
}
