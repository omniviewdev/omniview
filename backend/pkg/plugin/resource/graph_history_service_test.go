package resource

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const historyEnvironment graphhistory.Environment = "environment-1"

// historyBackend is a graph history that answers from functions a test sets, and says it is unavailable for any call it has none
// for. It records what it was asked.
type historyBackend struct {
	graphhistory.Backend
	mu            sync.Mutex
	info          func() (graphhistory.Info, error)
	history       func(graphhistory.HistoryQuery) (graphhistory.HistoryResult, error)
	actionRuns    func(graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error)
	neighbourhood func(graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error)
	find          func(graphhistory.FindQuery) (graphhistory.FindResult, error)
	changes       func(graphhistory.ChangesQuery) (graphhistory.ChangesResult, error)
	coverage      func(graphhistory.CoverageQuery) (graphhistory.CoverageResult, error)
	statement     func(graphhistory.StatementQuery) (graphhistory.StatementResult, error)
	catalog       func(graphhistory.CatalogQuery) (graphhistory.CatalogResult, error)
	reads         int
	infos         int
	closed        int
	entered       chan struct{}
}

func newHistoryBackend() *historyBackend {
	return &historyBackend{Backend: graphhistory.NewUnavailable(graphhistory.ReasonFile)}
}

func (b *historyBackend) count() {
	b.mu.Lock()
	b.reads++
	b.mu.Unlock()
}

func (b *historyBackend) readCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.reads
}

func (b *historyBackend) infoCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.infos
}

func (b *historyBackend) Info(context.Context) (graphhistory.Info, error) {
	b.mu.Lock()
	b.infos++
	b.mu.Unlock()
	if b.info != nil {
		return b.info()
	}
	return graphhistory.Info{Available: true, Version: "fake", Horizons: []graphhistory.Horizon{{Environment: historyEnvironment, HistoryStart: "1700000000000000"}}}, nil
}

func (b *historyBackend) History(ctx context.Context, query graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
	b.count()
	if b.entered != nil {
		b.entered <- struct{}{}
		<-ctx.Done()
		return graphhistory.HistoryResult{}, ctx.Err()
	}
	if b.history == nil {
		return b.Backend.History(context.Background(), query)
	}
	return b.history(query)
}

func (b *historyBackend) ActionRuns(ctx context.Context, query graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
	b.count()
	if b.actionRuns == nil {
		return b.Backend.ActionRuns(ctx, query)
	}
	return b.actionRuns(query)
}

func (b *historyBackend) Neighbourhood(_ context.Context, query graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
	b.count()
	if b.neighbourhood == nil {
		return b.Backend.Neighbourhood(context.Background(), query)
	}
	return b.neighbourhood(query)
}

func (b *historyBackend) Find(ctx context.Context, query graphhistory.FindQuery) (graphhistory.FindResult, error) {
	b.count()
	if b.entered != nil {
		b.entered <- struct{}{}
		<-ctx.Done()
		return graphhistory.FindResult{}, ctx.Err()
	}
	if b.find == nil {
		return b.Backend.Find(context.Background(), query)
	}
	return b.find(query)
}

func (b *historyBackend) Changes(_ context.Context, query graphhistory.ChangesQuery) (graphhistory.ChangesResult, error) {
	b.count()
	if b.changes == nil {
		return b.Backend.Changes(context.Background(), query)
	}
	return b.changes(query)
}

func (b *historyBackend) Coverage(_ context.Context, query graphhistory.CoverageQuery) (graphhistory.CoverageResult, error) {
	b.count()
	if b.coverage == nil {
		return b.Backend.Coverage(context.Background(), query)
	}
	return b.coverage(query)
}

func (b *historyBackend) Statement(_ context.Context, query graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
	b.count()
	if b.statement == nil {
		return b.Backend.Statement(context.Background(), query)
	}
	return b.statement(query)
}

func (b *historyBackend) Catalog(_ context.Context, query graphhistory.CatalogQuery) (graphhistory.CatalogResult, error) {
	b.count()
	if b.catalog == nil {
		return b.Backend.Catalog(context.Background(), query)
	}
	return b.catalog(query)
}

func (b *historyBackend) Close(context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed++
	return nil
}

// historyPod names a pod of the cluster the tests read: in the host's terms, with the authority of its connection.
func historyPod(name string) resourcev2.ResourceReference {
	return resourcev2.ResourceReference{
		Address: resourcev2.ResourceAddress{
			Provider: "kubernetes", Authority: "authority:c1", Type: "pods",
			Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "default"}}, ID: name,
		},
		Incarnation: nil,
	}
}

func historyRef(name string) graphhistory.Ref {
	return graphhistory.Ref{Environment: historyEnvironment, Type: "pods", Scope: "namespace=default", Name: name}
}

func historyTarget(name string) GraphHistoryTarget {
	reference := historyPod(name)
	return GraphHistoryTarget{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: &reference}
}

func historyConnection() GraphHistoryTarget {
	return GraphHistoryTarget{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: nil}
}

// historyReach reaches two populations of one environment and names every pod that the test lists in the caller's terms.
func historyReach(located ...string) (graphHistoryReachFunc, *int) {
	calls := 0
	return func(context.Context, GraphHistoryTarget) (graphHistoryReach, error) {
		return graphHistoryReach{
			Environment: historyEnvironment,
			Allow: []graphhistory.Population{
				{Environment: historyEnvironment, Type: "pods", Scope: ""},
				{Environment: historyEnvironment, Type: "replicasets", Scope: ""},
			},
			Locate: func(ref graphhistory.Ref) (graphHistoryLocation, bool) {
				calls++
				for _, name := range located {
					if ref == historyRef(name) {
						return graphHistoryLocation{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: historyPod(name)}, true
					}
				}
				return graphHistoryLocation{PluginID: "", Route: resourcev2.AccessRoute{Connection: ""}, Reference: resourcev2.ResourceReference{}}, false
			},
		}, nil
	}, &calls
}

// historySettings answers the graph history settings from memory.
type historySettings struct {
	enabled  bool
	depth    int
	inactive bool
}

func (s *historySettings) Active() bool                        { return !s.inactive }
func (s *historySettings) Enabled(string, string) bool         { return s.enabled }
func (s *historySettings) NeighbourhoodDepth() int             { return s.depth }
func (s *historySettings) RetentionDays() int                  { return 30 }
func (s *historySettings) MaxSizeBytes() int64                 { return 1 << 30 }
func (s *historySettings) Promptness() graphhistory.Promptness { return graphhistory.PromptnessLive }

// historyFixture is the service under test, with what it was given.
type historyFixture struct {
	service   *GraphHistoryService
	backend   *historyBackend
	admitted  *[]invocation.Target
	validated *[]string
	settings  *historySettings
	locates   *int
}

type fixtureOptions struct {
	deny    func(invocation.Target) bool
	refuse  func(resourcev2.ResourceReference) error
	located []string
}

func newHistoryFixture(t *testing.T, options fixtureOptions) historyFixture {
	t.Helper()
	backend := newHistoryBackend()
	var admitted []invocation.Target
	var validated []string
	settings := &historySettings{enabled: true, depth: 2}
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
		admitted = append(admitted, target)
		if options.deny != nil && options.deny(target) {
			return errors.New("denied")
		}
		return nil
	}))
	validate := func(_ context.Context, _ string, _ resourcev2.AccessRoute, reference resourcev2.ResourceReference) error {
		validated = append(validated, reference.Address.ID)
		if options.refuse != nil {
			return options.refuse(reference)
		}
		return nil
	}
	service := NewGraphHistoryService(validate, invocation.NewScope(invocation.KindWindow), boundary, backend, settings, nil, nil, logging.Default())
	reach, locates := historyReach(options.located...)
	service.reach = reach
	return historyFixture{service: service, backend: backend, admitted: &admitted, validated: &validated, settings: settings, locates: locates}
}

// codeOf returns the class of the error a window would be shown.
func codeOf(t *testing.T, err error) string {
	t.Helper()
	var app *apperror.AppError
	require.ErrorAs(t, err, &app, "a window is sent the host's error, never a raw one")
	return app.Code
}

func TestGraphHistoryInfoAnswersEveryStateOfTheBackendAndTheConnection(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	ctx := context.Background()

	info, err := fixture.service.Info(ctx, GraphHistoryInfoRequest{PluginID: "", Route: resourcev2.AccessRoute{Connection: ""}})
	require.NoError(t, err)
	assert.True(t, info.Available)
	assert.Equal(t, "fake", info.Version)
	assert.Equal(t, graphhistory.Instant(""), info.HistoryStart, "the history as a whole has no single start")
	assert.NotNil(t, info.Settings, "the list is an array on the wire, never null")

	connection := GraphHistoryInfoRequest{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}}
	info, err = fixture.service.Info(ctx, connection)
	require.NoError(t, err)
	assert.True(t, info.Available)
	assert.Equal(t, graphhistory.Instant("1700000000000000"), info.HistoryStart, "the history start of the environment of the connection")
	assert.Equal(t, 2, info.NeighbourhoodDepth, "the depth a graph view starts with is the person's setting")
	fixture.settings.depth = 4
	info, err = fixture.service.Info(ctx, connection)
	require.NoError(t, err)
	assert.Equal(t, 4, info.NeighbourhoodDepth, "a change of the setting is read at the next call")

	fixture.settings.enabled = false
	info, err = fixture.service.Info(ctx, connection)
	require.NoError(t, err)
	assert.False(t, info.Available)
	assert.Equal(t, graphhistory.ReasonOff, info.Reason, "recording is off for this connection")
	assert.Empty(t, info.Version, "an unavailable history says nothing but why")
	info, err = fixture.service.Info(ctx, GraphHistoryInfoRequest{PluginID: "", Route: resourcev2.AccessRoute{Connection: ""}})
	require.NoError(t, err)
	assert.True(t, info.Available, "a connection that is off does not make the history as a whole unavailable")
	assert.Equal(t, 4, info.NeighbourhoodDepth, "and the history as a whole also says the depth")

	fixture.settings.enabled = true
	fixture.backend.info = func() (graphhistory.Info, error) {
		return graphhistory.Info{Available: false, Reason: graphhistory.ReasonFile}, nil
	}
	info, err = fixture.service.Info(ctx, connection)
	require.NoError(t, err, "an unavailable history is an answer, not an error")
	assert.False(t, info.Available)
	assert.Equal(t, graphhistory.ReasonFile, info.Reason)
	assert.Zero(t, info.Usage)
}

func TestGraphHistoryReadsAnswerUnavailableWhileTheHistoryIsUnavailable(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	fixture.backend.info = func() (graphhistory.Info, error) {
		return graphhistory.Info{Available: false, Reason: graphhistory.ReasonFile}, nil
	}
	ctx := context.Background()

	_, historyErr := fixture.service.History(ctx, GraphHistoryRequest{Target: historyTarget("web-0")})
	_, neighbourhoodErr := fixture.service.Neighbourhood(ctx, GraphHistoryNeighbourhoodRequest{Target: historyTarget("web-0")})
	_, changesErr := fixture.service.Changes(ctx, GraphHistoryChangesRequest{Target: historyTarget("web-0")})
	_, coverageErr := fixture.service.Coverage(ctx, GraphHistoryCoverageRequest{Target: historyConnection()})
	_, statementErr := fixture.service.Statement(ctx, GraphHistoryStatementRequest{Target: historyConnection(), Text: "any statement text"})
	_, catalogErr := fixture.service.Catalog(ctx, GraphHistoryCatalogRequest{Target: historyConnection()})

	for name, err := range map[string]error{
		"History": historyErr, "Neighbourhood": neighbourhoodErr, "Changes": changesErr,
		"Coverage": coverageErr, "Statement": statementErr, "Catalog": catalogErr,
	} {
		assert.Equal(t, "UNAVAILABLE", codeOf(t, err), name)
	}
	assert.Zero(t, fixture.backend.readCount(), "nothing was asked of a history that is unavailable")
}

func TestGraphHistoryReadsAreRefusedForAConnectionThatIsOff(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	fixture.settings.enabled = false

	_, err := fixture.service.History(context.Background(), GraphHistoryRequest{Target: historyTarget("web-0")})

	assert.Equal(t, "UNAVAILABLE", codeOf(t, err), "Info said so, so the read agrees")
	assert.Zero(t, fixture.backend.readCount())
}

func TestGraphHistoryAsksForTheCallersPopulationsAndNamesTheResourceByItsIdentity(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	var asked graphhistory.HistoryQuery
	fixture.backend.history = func(query graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
		asked = query
		return graphhistory.HistoryResult{
			Versions: []graphhistory.Version{{From: "1700000000000002", Incarnation: "uid-1"}},
			Next:     "cursor-2", Coverage: graphhistory.Coverage{HistoryStart: "1700000000000000", BeforeHistoryStart: true},
		}, nil
	}

	result, err := fixture.service.History(context.Background(), GraphHistoryRequest{
		Target: historyTarget("web-0"), From: "1700000000000001", To: "1700000000000009", Limit: 25, Cursor: "cursor-1",
	})

	require.NoError(t, err)
	assert.Equal(t, historyRef("web-0"), asked.Node, "the environment of the connection, the type, the scope key and the ID: no authority, no plugin")
	assert.Equal(t, graphhistory.Instant("1700000000000001"), asked.From)
	assert.Equal(t, graphhistory.Instant("1700000000000009"), asked.To)
	assert.Equal(t, 25, asked.Limit)
	assert.Equal(t, "cursor-1", asked.Cursor)
	assert.Equal(t, []graphhistory.Population{
		{Environment: historyEnvironment, Type: "pods", Scope: ""},
		{Environment: historyEnvironment, Type: "replicasets", Scope: ""},
	}, asked.Allow, "the history is asked for what the caller may read")
	assert.Equal(t, "cursor-2", result.Next)
	assert.True(t, result.Coverage.BeforeHistoryStart, "what the history says of its coverage reaches the window unchanged")
	require.Len(t, result.Versions, 1)
}

func TestGraphHistoryNamesTheLabelsWhoseValuesTheHostWithholdsAndNeverAnswersNull(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	fixture.backend.history = func(graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
		return graphhistory.HistoryResult{Versions: []graphhistory.Version{
			{From: "1700000000000003", Labels: map[string]string{"app": "web", "empty": ""}, WithheldLabels: []string{"owner", "token"}},
			{From: "1700000000000001", Labels: map[string]string{"app": "web"}, WithheldLabels: nil},
		}}, nil
	}

	result, err := fixture.service.History(context.Background(), GraphHistoryRequest{Target: historyTarget("web-0")})

	require.NoError(t, err)
	require.Len(t, result.Versions, 2)
	assert.Equal(t, []string{"owner", "token"}, result.Versions[0].WithheldLabels, "the keys of the labels whose values are withheld reach the window")
	assert.Contains(t, result.Versions[0].Labels, "empty", "a label with an empty value is a label whose value is recorded, and is not a withheld one")
	encoded, err := json.Marshal(result.Versions[1])
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"withheldLabels":[]`, "a history that withholds nothing may answer none, and a window reads an array")
}

func TestGraphHistoryAdmitsTheTargetBeforeItAsksForAnything(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{
		deny: func(target invocation.Target) bool { return target.Object == "secret-pod" },
	})

	_, err := fixture.service.History(context.Background(), GraphHistoryRequest{Target: historyTarget("secret-pod")})

	assert.Equal(t, "FORBIDDEN", codeOf(t, err))
	assert.Zero(t, fixture.backend.readCount(), "a resource the boundary refuses is never looked up")
	assert.Empty(t, *fixture.validated)
}

func TestGraphHistoryRefusesAReferenceThatIsNotCurrentForItsRoute(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{
		refuse: func(resourcev2.ResourceReference) error {
			return resourcev2.NewError("RESET_REQUIRED", "Reference authority is not current for this route.")
		},
	})

	_, err := fixture.service.History(context.Background(), GraphHistoryRequest{Target: historyTarget("web-0")})

	assert.Equal(t, "RESET_REQUIRED", codeOf(t, err))
	assert.Zero(t, fixture.backend.readCount())
}

func TestGraphHistoryIsRefusedToACallerThatIsNotAWindow(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	service := NewGraphHistoryService(func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error { return nil },
		invocation.NewScope(invocation.KindHost), invocation.NewBoundary(nil), fixture.backend, &historySettings{enabled: true, depth: 2}, nil, nil, logging.Default())

	_, err := service.History(context.Background(), GraphHistoryRequest{Target: historyTarget("web-0")})
	_, connectionErr := service.Coverage(context.Background(), GraphHistoryCoverageRequest{Target: historyConnection()})

	assert.Equal(t, "FORBIDDEN", codeOf(t, err))
	assert.Equal(t, "FORBIDDEN", codeOf(t, connectionErr))
	assert.Zero(t, fixture.backend.readCount())
}

func TestGraphHistoryHasNoReachUntilTheIngestGivesIt(t *testing.T) {
	backend := newHistoryBackend()
	service := NewGraphHistoryService(func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error { return nil },
		invocation.NewScope(invocation.KindWindow), invocation.NewBoundary(nil), backend, &historySettings{enabled: true, depth: 2}, nil, nil, logging.Default())

	_, err := service.History(context.Background(), GraphHistoryRequest{Target: historyTarget("web-0")})

	assert.Equal(t, "NOT_FOUND", codeOf(t, err), "no connection has an environment yet, so there is nothing to read")
	assert.Zero(t, backend.readCount(), "a read with no populations the caller may read never reaches the history")
}

func TestGraphHistoryNeighbourhoodNamesEveryNodeForTheCallerAndAdmitsItAgain(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{located: []string{"web-0", "owner-0", "node-0"}})
	var asked graphhistory.NeighbourhoodQuery
	fixture.backend.neighbourhood = func(query graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
		asked = query
		return graphhistory.NeighbourhoodResult{
			Nodes: []graphhistory.Node{
				{Ref: historyRef("web-0"), Depth: 0, State: graphhistory.NodeLive, Incarnation: "u0"},
				{Ref: historyRef("owner-0"), Depth: -1, State: graphhistory.NodeHistorical, Incarnation: "u1"},
				{Ref: historyRef("node-0"), Depth: 1, State: graphhistory.NodeRemoved, Incarnation: "u2"},
			},
			Links: []graphhistory.Link{
				{Source: historyRef("web-0"), Target: historyRef("owner-0"), Relationship: "owned_by", Label: "owned by", From: "1700000000000001", To: ""},
				{Source: historyRef("web-0"), Target: historyRef("node-0"), Relationship: "runs_on", Label: "runs on", From: "1700000000000002", To: "1700000000000003"},
			},
			Coverage:   graphhistory.Coverage{Partial: true, Unobserved: []graphhistory.Population{{Environment: historyEnvironment, Type: "replicasets", Scope: ""}}, UnobservedTotal: 1},
			Truncation: graphhistory.Cut(graphhistory.CauseNodes),
		}, nil
	}

	result, err := fixture.service.Neighbourhood(context.Background(), GraphHistoryNeighbourhoodRequest{
		Target: historyTarget("web-0"), At: "1700000000000002", Up: 2, Down: 1, Relationships: []string{"owned_by"}, MaxNodes: 10,
	})

	require.NoError(t, err)
	assert.Equal(t, historyRef("web-0"), asked.Root)
	assert.Equal(t, 2, asked.Up)
	assert.Equal(t, 1, asked.Down)
	assert.Equal(t, []string{"owned_by"}, asked.Relationships)
	assert.Equal(t, 10, asked.MaxNodes)
	require.Len(t, result.Nodes, 3)
	assert.Equal(t, "owner-0", result.Nodes[1].Resource.Reference.Address.ID)
	assert.Equal(t, "authority:c1", result.Nodes[1].Resource.Reference.Address.Authority, "a node carries the current authority of its connection")
	assert.Equal(t, "kubernetes", result.Nodes[1].Resource.PluginID)
	assert.Equal(t, -1, result.Nodes[1].Depth)
	assert.Equal(t, graphhistory.NodeRemoved, result.Nodes[2].State)
	assert.Equal(t, []GraphHistoryEdge{
		{Source: 0, Target: 1, Type: "owned_by", Label: "owned by", From: "1700000000000001", To: ""},
		{Source: 0, Target: 2, Type: "runs_on", Label: "runs on", From: "1700000000000002", To: "1700000000000003"},
	}, result.Edges)
	assert.True(t, result.Coverage.Partial)
	assert.True(t, result.Truncation.Truncated)

	objects := make(map[string]int)
	for _, target := range *fixture.admitted {
		objects[target.Object]++
	}
	assert.Equal(t, 2, objects["web-0"], "the target is admitted for the call and again as a node of its answer")
	assert.Equal(t, 1, objects["owner-0"], "every node of the answer is admitted again")
	assert.Equal(t, 1, objects["node-0"])
	assert.ElementsMatch(t, []string{"web-0", "web-0", "owner-0", "node-0"}, *fixture.validated, "and checked against the catalog and authority of its route")
}

func TestGraphHistoryNeighbourhoodFailsWholeWhenANodeIsRefusedOnTheSecondLook(t *testing.T) {
	refused := 0
	fixture := newHistoryFixture(t, fixtureOptions{
		located: []string{"web-0", "owner-0"},
		deny: func(target invocation.Target) bool {
			if target.Object != "owner-0" {
				return false
			}
			refused++
			return true
		},
	})
	fixture.backend.neighbourhood = func(graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
		return graphhistory.NeighbourhoodResult{
			Nodes: []graphhistory.Node{{Ref: historyRef("web-0")}, {Ref: historyRef("owner-0"), Depth: -1}},
			Links: []graphhistory.Link{{Source: historyRef("web-0"), Target: historyRef("owner-0"), Relationship: "owned_by"}},
		}, nil
	}

	result, err := fixture.service.Neighbourhood(context.Background(), GraphHistoryNeighbourhoodRequest{Target: historyTarget("web-0"), Up: 1})

	assert.Equal(t, "FORBIDDEN", codeOf(t, err))
	assert.Equal(t, 1, refused)
	assert.Empty(t, result.Nodes, "no part of an answer that was refused is shown")
	assert.Empty(t, result.Edges)
}

func TestGraphHistoryNeighbourhoodFailsWhenAConnectionWentAwayMidCall(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{located: []string{"web-0"}})
	fixture.backend.neighbourhood = func(graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
		return graphhistory.NeighbourhoodResult{Nodes: []graphhistory.Node{{Ref: historyRef("web-0")}, {Ref: historyRef("stranger-0"), Depth: 1}}}, nil
	}

	result, err := fixture.service.Neighbourhood(context.Background(), GraphHistoryNeighbourhoodRequest{Target: historyTarget("web-0"), Down: 1})

	assert.Equal(t, "RESET_REQUIRED", codeOf(t, err), "a node the caller has no route to is never shown, and the call is asked again")
	assert.Empty(t, result.Nodes)
}

func TestGraphHistoryNeighbourhoodRefusesAnEdgeBetweenNodesItDidNotReturn(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{located: []string{"web-0"}})
	fixture.backend.neighbourhood = func(graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
		return graphhistory.NeighbourhoodResult{
			Nodes: []graphhistory.Node{{Ref: historyRef("web-0")}},
			Links: []graphhistory.Link{{Source: historyRef("web-0"), Target: historyRef("ghost-0"), Relationship: "uses"}},
		}, nil
	}

	_, err := fixture.service.Neighbourhood(context.Background(), GraphHistoryNeighbourhoodRequest{Target: historyTarget("web-0"), Down: 1})

	assert.Equal(t, "INTERNAL", codeOf(t, err))
}

func TestGraphHistoryChangesAskAboutOneResourceAndItsNeighboursAndAdmitEachResourceOnce(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{located: []string{"web-0", "web-1", "owner-0"}})
	var asked graphhistory.ChangesQuery
	fixture.backend.changes = func(query graphhistory.ChangesQuery) (graphhistory.ChangesResult, error) {
		asked = query
		return graphhistory.ChangesResult{
			Nodes: []graphhistory.NodeChange{
				{Kind: graphhistory.ChangeAdded, At: "1700000000000001", Ref: historyRef("web-0")},
				{Kind: graphhistory.ChangeModified, At: "1700000000000002", Ref: historyRef("web-0")},
				{Kind: graphhistory.ChangeRemoved, At: "1700000000000003", Ref: historyRef("web-1")},
			},
			Links: []graphhistory.LinkChange{{
				Kind: graphhistory.ChangeAdded, At: "1700000000000001",
				Link: graphhistory.Link{Source: historyRef("web-0"), Target: historyRef("owner-0"), Relationship: "owned_by", Label: "owned by", From: "1700000000000001", To: ""},
			}},
			Next: "more",
		}, nil
	}

	result, err := fixture.service.Changes(context.Background(), GraphHistoryChangesRequest{
		Target: historyTarget("web-0"), Up: 2, Down: 1, Relationships: []string{"owned_by"},
		From: "1700000000000000", To: "1700000000000009", Limit: 5, Cursor: "c",
	})

	require.NoError(t, err)
	assert.Equal(t, historyRef("web-0"), asked.Root, "the scope is exactly the resource that was named, with the environment of its connection")
	assert.Equal(t, 2, asked.Up)
	assert.Equal(t, 1, asked.Down)
	assert.Equal(t, []string{"owned_by"}, asked.Relationships)
	assert.Equal(t, graphhistory.Instant("1700000000000000"), asked.From)
	assert.Equal(t, graphhistory.Instant("1700000000000009"), asked.To)
	assert.Equal(t, 5, asked.Limit)
	assert.Equal(t, "c", asked.Cursor)
	assert.Len(t, asked.Allow, 2, "the history is asked for what the caller may read")
	require.Len(t, result.Nodes, 3)
	require.Len(t, result.Edges, 1)
	assert.Equal(t, "more", result.Next)
	assert.Equal(t, "owner-0", result.Edges[0].Target.Reference.Address.ID)
	assert.Equal(t, 3, *fixture.locates, "three resources are named: web-0, web-1 and owner-0, each once however many changes name it")
	assert.ElementsMatch(t, []string{"web-0", "web-0", "web-1", "owner-0"}, *fixture.validated, "the target is checked for the call, and each resource of the answer once, however many changes name it")

	_, err = fixture.service.Changes(context.Background(), GraphHistoryChangesRequest{Target: historyTarget("web-0")})
	require.NoError(t, err)
	assert.Zero(t, asked.Up, "no depth asks about the resource alone")
	assert.Zero(t, asked.Down)
	assert.Empty(t, asked.Relationships)
}

func TestGraphHistoryChangesFailWholeWhenAResourceOfTheAnswerIsRefusedOnTheSecondLook(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{
		located: []string{"web-0", "owner-0"},
		deny:    func(target invocation.Target) bool { return target.Object == "owner-0" },
	})
	fixture.backend.changes = func(graphhistory.ChangesQuery) (graphhistory.ChangesResult, error) {
		return graphhistory.ChangesResult{Nodes: []graphhistory.NodeChange{
			{Kind: graphhistory.ChangeModified, At: "1700000000000002", Ref: historyRef("web-0")},
			{Kind: graphhistory.ChangeModified, At: "1700000000000003", Ref: historyRef("owner-0")},
		}}, nil
	}

	result, err := fixture.service.Changes(context.Background(), GraphHistoryChangesRequest{Target: historyTarget("web-0"), Up: 1})

	assert.Equal(t, "FORBIDDEN", codeOf(t, err))
	assert.Empty(t, result.Nodes, "no part of an answer that was refused is shown")
}

func TestGraphHistoryCoverageStatementAndCatalogPassTheirAnswersOnUnread(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	var coverage graphhistory.CoverageQuery
	var statement graphhistory.StatementQuery
	var catalog graphhistory.CatalogQuery
	fixture.backend.coverage = func(query graphhistory.CoverageQuery) (graphhistory.CoverageResult, error) {
		coverage = query
		return graphhistory.CoverageResult{Populations: []graphhistory.PopulationCoverage{{
			Population: graphhistory.Population{Environment: historyEnvironment, Type: "pods", Scope: ""}, ObservedSince: "1700000000000001",
			Gaps: []graphhistory.Gap{{From: "1700000000000002", To: "1700000000000003"}},
		}}}, nil
	}
	fixture.backend.statement = func(query graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
		statement = query
		return graphhistory.StatementResult{EnvelopeVersion: 1, Envelope: []byte(`{"version":1,"rows":[]}`)}, nil
	}
	fixture.backend.catalog = func(query graphhistory.CatalogQuery) (graphhistory.CatalogResult, error) {
		catalog = query
		return graphhistory.CatalogResult{Types: []graphhistory.CatalogEntry{{Name: "pods", Count: 3}}}, nil
	}
	ctx := context.Background()

	coverageResult, err := fixture.service.Coverage(ctx, GraphHistoryCoverageRequest{Target: historyConnection(), Type: "pods", From: "1700000000000000", To: "1700000000000009"})
	require.NoError(t, err)
	statementResult, err := fixture.service.Statement(ctx, GraphHistoryStatementRequest{Target: historyConnection(), Text: "any statement text", Params: []byte(`{"name":"web"}`), Explain: true, MaxRows: 50})
	require.NoError(t, err)
	catalogResult, err := fixture.service.Catalog(ctx, GraphHistoryCatalogRequest{Target: historyConnection()})
	require.NoError(t, err)

	assert.Equal(t, historyEnvironment, coverage.Environment)
	assert.Equal(t, "pods", coverage.Type)
	assert.Len(t, coverage.Allow, 2)
	assert.Equal(t, "any statement text", statement.Text)
	assert.JSONEq(t, `{"name":"web"}`, string(statement.Params))
	assert.True(t, statement.Explain)
	assert.Equal(t, 50, statement.MaxRows)
	assert.Len(t, statement.Allow, 2, "a statement reads nothing outside the allow list")
	assert.Len(t, catalog.Allow, 2)
	assert.Equal(t, "1700000000000002", string(coverageResult.Populations[0].Gaps[0].From))
	assert.Equal(t, 1, statementResult.EnvelopeVersion)
	assert.JSONEq(t, `{"version":1,"rows":[]}`, string(statementResult.Envelope), "the host passes the envelope on without reading it")
	assert.Nil(t, statementResult.Diagnostic, "a statement that ran has no diagnostic")
	assert.Equal(t, "pods", catalogResult.Types[0].Name)
}

// namedCoverage answers every unit it is asked about with one population, as the history does for units that were observed.
func namedCoverage(asked *graphhistory.CoverageQuery) func(graphhistory.CoverageQuery) (graphhistory.CoverageResult, error) {
	return func(query graphhistory.CoverageQuery) (graphhistory.CoverageResult, error) {
		*asked = query
		result := graphhistory.CoverageResult{Populations: []graphhistory.PopulationCoverage{}}
		for _, unit := range query.Units {
			result.Populations = append(result.Populations, graphhistory.PopulationCoverage{
				Population: graphhistory.Population{Environment: query.Environment, Type: unit.Type, Scope: unit.Scope}, ObservedSince: "1700000000000001",
			})
		}
		return result, nil
	}
}

func TestGraphHistoryCoverageAsksAboutTheUnitsItIsGivenAndNothingElse(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	var asked graphhistory.CoverageQuery
	fixture.backend.coverage = namedCoverage(&asked)

	result, err := fixture.service.Coverage(context.Background(), GraphHistoryCoverageRequest{
		Target: historyConnection(), From: "1700000000000000",
		Units: []GraphHistoryUnit{
			{Type: "pods", Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "default"}}},
			{Type: "replicasets", Scope: nil},
		},
	})

	require.NoError(t, err)
	assert.Equal(t, []graphhistory.Unit{{Type: "pods", Scope: "namespace=default"}, {Type: "replicasets", Scope: ""}}, asked.Units,
		"a unit is a type and the scope key of its dimensions, and the empty scope is every scope")
	assert.Empty(t, asked.Type)
	assert.Equal(t, historyEnvironment, asked.Environment)
	assert.Len(t, asked.Allow, 2, "the allow list is sent as permission beside the units, not instead of them")
	require.Len(t, result.Populations, 2)
	assert.Equal(t, "namespace=default", result.Populations[0].Population.Scope)
}

func TestGraphHistoryCoverageDiscoversWhenNoUnitIsNamed(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	var asked graphhistory.CoverageQuery
	fixture.backend.coverage = namedCoverage(&asked)

	result, err := fixture.service.Coverage(context.Background(), GraphHistoryCoverageRequest{Target: historyConnection(), Type: "pods"})

	require.NoError(t, err)
	assert.Empty(t, asked.Units, "no unit asks the history to discover what is observed, of the type")
	assert.Equal(t, "pods", asked.Type)
	assert.Empty(t, result.Populations)
}

func TestGraphHistoryCoverageRefusesAUnitTheCallerMayNotReadBeforeAskingTheHistory(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	fixture.service.reach = func(context.Context, GraphHistoryTarget) (graphHistoryReach, error) {
		return graphHistoryReach{
			Environment: historyEnvironment,
			Allow:       []graphhistory.Population{{Environment: historyEnvironment, Type: "pods", Scope: "namespace=default"}},
		}, nil
	}
	var asked graphhistory.CoverageQuery
	fixture.backend.coverage = namedCoverage(&asked)
	scope := func(namespace string) []resourcev2.ScopeEntry {
		return []resourcev2.ScopeEntry{{Dimension: "namespace", Value: namespace}}
	}

	for name, units := range map[string][]GraphHistoryUnit{
		"another type":  {{Type: "secrets", Scope: scope("default")}},
		"another scope": {{Type: "pods", Scope: scope("kube-system")}},
		"every scope of a type that the caller may read in one": {{Type: "pods", Scope: nil}},
		"one that may be read and one that may not":             {{Type: "pods", Scope: scope("default")}, {Type: "pods", Scope: scope("kube-system")}},
	} {
		_, err := fixture.service.Coverage(context.Background(), GraphHistoryCoverageRequest{Target: historyConnection(), Units: units})
		assert.Equal(t, "NOT_FOUND", codeOf(t, err), name+": answered as a population that was never observed")
	}
	assert.Zero(t, fixture.backend.readCount(), "a unit outside the reach is never asked about")

	_, err := fixture.service.Coverage(context.Background(), GraphHistoryCoverageRequest{Target: historyConnection(), Units: []GraphHistoryUnit{{Type: "pods", Scope: scope("default")}}})
	require.NoError(t, err, "the unit within the reach is read")
}

func TestGraphHistoryCoverageRefusesAnAnswerThatHoldsAPopulationThatWasNotNamed(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	fixture.backend.coverage = func(query graphhistory.CoverageQuery) (graphhistory.CoverageResult, error) {
		return graphhistory.CoverageResult{Populations: []graphhistory.PopulationCoverage{
			{Population: graphhistory.Population{Environment: query.Environment, Type: "replicasets", Scope: ""}},
		}}, nil
	}

	result, err := fixture.service.Coverage(context.Background(), GraphHistoryCoverageRequest{Target: historyConnection(), Units: []GraphHistoryUnit{{Type: "pods"}}})

	assert.Equal(t, "INTERNAL", codeOf(t, err), "the history is not trusted to have kept to the units it was asked about")
	assert.Empty(t, result.Populations)
}

// refusal is the answer of a history to a statement it refuses, with the diagnostic it gives.
func refusal(diagnostic graphhistory.Diagnostic) func(graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
	return func(graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
		return graphhistory.StatementResult{}, graphhistory.RefuseStatement(diagnostic)
	}
}

func TestGraphHistoryStatementAnswersARefusalWithItsDiagnosticAndNoEnvelope(t *testing.T) {
	const text = "MATCH (n)\nRETRUN n"
	diagnostic := graphhistory.Diagnostic{Message: "RETRUN is not a keyword; did you mean RETURN?", Line: 2, Column: 1}
	for _, explain := range []bool{false, true} {
		fixture := newHistoryFixture(t, fixtureOptions{})
		fixture.backend.statement = refusal(diagnostic)

		result, err := fixture.service.Statement(context.Background(), GraphHistoryStatementRequest{Target: historyConnection(), Text: text, Explain: explain})

		require.NoError(t, err, "a refusal of the text is an answer for an editor, not a failure of the call (explain: %v)", explain)
		require.NotNil(t, result.Diagnostic)
		assert.Equal(t, diagnostic, *result.Diagnostic)
		assert.Zero(t, result.EnvelopeVersion)
		assert.Nil(t, result.Envelope)
		wire, marshalErr := json.Marshal(result)
		require.NoError(t, marshalErr)
		assert.JSONEq(t, `{"envelopeVersion":0,"envelope":null,"diagnostic":{"message":"RETRUN is not a keyword; did you mean RETURN?","line":2,"column":1}}`, string(wire))
	}
}

func TestGraphHistoryStatementShowsADiagnosticOnlyWhenItIsSafeToShow(t *testing.T) {
	const text = "MATCH (n)\nRETURN n"
	const path = "/Users/someone/.omniview/graph/graph.db"
	for name, test := range map[string]struct {
		returned error
		shown    *graphhistory.Diagnostic
		code     string
	}{
		"a position at the end of a line":      {graphhistory.RefuseStatement(graphhistory.Diagnostic{Message: "Unexpected end.", Line: 2, Column: 9}), &graphhistory.Diagnostic{Message: "Unexpected end.", Line: 2, Column: 9}, ""},
		"a fault with no position":             {graphhistory.RefuseStatement(graphhistory.Diagnostic{Message: "A statement reads, and does not write."}), &graphhistory.Diagnostic{Message: "A statement reads, and does not write."}, ""},
		"a line without a column":              {graphhistory.RefuseStatement(graphhistory.Diagnostic{Message: "Unknown label.", Line: 1}), &graphhistory.Diagnostic{Message: "Unknown label.", Line: 1}, ""},
		"a message on many lines is one":       {graphhistory.RefuseStatement(graphhistory.Diagnostic{Message: "Unexpected\n\ttoken."}), &graphhistory.Diagnostic{Message: "Unexpected token."}, ""},
		"wrapped with other text":              {errors.Join(errors.New(path), graphhistory.RefuseStatement(graphhistory.Diagnostic{Message: "Unexpected token."})), &graphhistory.Diagnostic{Message: "Unexpected token."}, ""},
		"a message that names a path":          {graphhistory.RefuseStatement(graphhistory.Diagnostic{Message: "Cannot read " + path + "."}), nil, "INVALID_REQUEST"},
		"an empty message":                     {graphhistory.RefuseStatement(graphhistory.Diagnostic{Message: " \n "}), nil, "INVALID_REQUEST"},
		"a line past the text":                 {graphhistory.RefuseStatement(graphhistory.Diagnostic{Message: "Unexpected token.", Line: 3, Column: 1}), nil, "INVALID_REQUEST"},
		"a column past the line":               {graphhistory.RefuseStatement(graphhistory.Diagnostic{Message: "Unexpected token.", Line: 1, Column: 11}), nil, "INVALID_REQUEST"},
		"a column without a line":              {graphhistory.RefuseStatement(graphhistory.Diagnostic{Message: "Unexpected token.", Column: 1}), nil, "INVALID_REQUEST"},
		"a negative line":                      {graphhistory.RefuseStatement(graphhistory.Diagnostic{Message: "Unexpected token.", Line: -1}), nil, "INVALID_REQUEST"},
		"an invalid request that says nothing": {graphhistory.ErrInvalid, nil, "INVALID_REQUEST"},
		"an invalid request that wraps a file": {errors.Join(errors.New(path), graphhistory.ErrInvalid), nil, "INVALID_REQUEST"},
		"another failure that has words":       {errors.New("syntax error near " + path), nil, "INTERNAL"},
	} {
		fixture := newHistoryFixture(t, fixtureOptions{})
		returned := test.returned
		fixture.backend.statement = func(graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
			return graphhistory.StatementResult{}, returned
		}

		result, err := fixture.service.Statement(context.Background(), GraphHistoryStatementRequest{Target: historyConnection(), Text: text})

		if test.shown != nil {
			require.NoError(t, err, name)
			require.NotNil(t, result.Diagnostic, name)
			assert.Equal(t, *test.shown, *result.Diagnostic, name)
			continue
		}
		assert.Equal(t, test.code, codeOf(t, err), name)
		assert.Nil(t, result.Diagnostic, name)
		assert.NotContains(t, err.Error(), path, name+": nothing but a diagnostic of the statement is shown, and a path never is")
		assert.NotContains(t, err.Error(), "syntax error", name)
	}
}

func TestGraphHistoryStatementCutsALongDiagnosticToItsBound(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	fixture.backend.statement = refusal(graphhistory.Diagnostic{Message: strings.Repeat("a long fault ", 100)})

	result, err := fixture.service.Statement(context.Background(), GraphHistoryStatementRequest{Target: historyConnection(), Text: "q"})

	require.NoError(t, err)
	require.NotNil(t, result.Diagnostic)
	assert.LessOrEqual(t, utf8.RuneCountInString(result.Diagnostic.Message), graphhistory.MaxDiagnosticRunes)
}

func TestGraphHistoryHoldsEveryRequestToItsBounds(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	ctx := context.Background()
	target := historyTarget("web-0")
	connection := historyConnection()
	huge := strings.Repeat("x", graphhistory.MaxStatementBytes+1)
	long := strings.Repeat("l", graphhistory.MaxNameBytes+1)
	noReference := GraphHistoryTarget{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: nil}
	noConnection := GraphHistoryTarget{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: ""}, Reference: nil}

	calls := map[string]func() error{
		"a history without a resource": func() error {
			_, err := fixture.service.History(ctx, GraphHistoryRequest{Target: connection})
			return err
		},
		"a history without a connection": func() error {
			_, err := fixture.service.History(ctx, GraphHistoryRequest{Target: noConnection})
			return err
		},
		"a page over the most versions the host serves": func() error {
			_, err := fixture.service.History(ctx, GraphHistoryRequest{Target: target, Limit: graphHistoryMaxVersions + 1})
			return err
		},
		"a negative page": func() error {
			_, err := fixture.service.History(ctx, GraphHistoryRequest{Target: target, Limit: -1})
			return err
		},
		"a window that ends before it starts": func() error {
			_, err := fixture.service.History(ctx, GraphHistoryRequest{Target: target, From: "20", To: "10"})
			return err
		},
		"an empty window": func() error {
			_, err := fixture.service.History(ctx, GraphHistoryRequest{Target: target, From: "10", To: "10"})
			return err
		},
		"an instant that is a date": func() error {
			_, err := fixture.service.History(ctx, GraphHistoryRequest{Target: target, From: "2026-12-07"})
			return err
		},
		"a cursor over 1 KiB": func() error {
			_, err := fixture.service.History(ctx, GraphHistoryRequest{Target: target, Cursor: strings.Repeat("c", graphhistory.MaxCursorBytes+1)})
			return err
		},
		"a plugin that is too long": func() error {
			_, err := fixture.service.History(ctx, GraphHistoryRequest{Target: GraphHistoryTarget{PluginID: long, Route: target.Route, Reference: target.Reference}})
			return err
		},
		"a connection with a NUL byte": func() error {
			_, err := fixture.service.History(ctx, GraphHistoryRequest{Target: GraphHistoryTarget{PluginID: "k", Route: resourcev2.AccessRoute{Connection: "c\x00"}, Reference: target.Reference}})
			return err
		},
		"a plugin without a connection": func() error {
			_, err := fixture.service.Catalog(ctx, GraphHistoryCatalogRequest{Target: GraphHistoryTarget{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: ""}, Reference: nil}})
			return err
		},
		"a catalog of one resource": func() error {
			_, err := fixture.service.Catalog(ctx, GraphHistoryCatalogRequest{Target: target})
			return err
		},
		"a depth over five": func() error {
			_, err := fixture.service.Neighbourhood(ctx, GraphHistoryNeighbourhoodRequest{Target: target, Up: 6})
			return err
		},
		"a negative depth": func() error {
			_, err := fixture.service.Neighbourhood(ctx, GraphHistoryNeighbourhoodRequest{Target: target, Down: -1})
			return err
		},
		"more than 250 nodes": func() error {
			_, err := fixture.service.Neighbourhood(ctx, GraphHistoryNeighbourhoodRequest{Target: target, MaxNodes: 251})
			return err
		},
		"more than 64 relationships": func() error {
			_, err := fixture.service.Neighbourhood(ctx, GraphHistoryNeighbourhoodRequest{Target: target, Relationships: make([]string, 65)})
			return err
		},
		"an empty relationship": func() error {
			_, err := fixture.service.Neighbourhood(ctx, GraphHistoryNeighbourhoodRequest{Target: target, Relationships: []string{""}})
			return err
		},
		"changes of a connection": func() error {
			_, err := fixture.service.Changes(ctx, GraphHistoryChangesRequest{Target: noReference})
			return err
		},
		"changes without a connection": func() error {
			_, err := fixture.service.Changes(ctx, GraphHistoryChangesRequest{Target: noConnection})
			return err
		},
		"changes over a depth of five": func() error {
			_, err := fixture.service.Changes(ctx, GraphHistoryChangesRequest{Target: target, Down: 6})
			return err
		},
		"changes with a negative depth": func() error {
			_, err := fixture.service.Changes(ctx, GraphHistoryChangesRequest{Target: target, Up: -1})
			return err
		},
		"changes over 64 relationships": func() error {
			_, err := fixture.service.Changes(ctx, GraphHistoryChangesRequest{Target: target, Relationships: make([]string, 65)})
			return err
		},
		"changes with an empty relationship": func() error {
			_, err := fixture.service.Changes(ctx, GraphHistoryChangesRequest{Target: target, Relationships: []string{""}})
			return err
		},
		"changes over 1000 entries": func() error {
			_, err := fixture.service.Changes(ctx, GraphHistoryChangesRequest{Target: target, Limit: 1001})
			return err
		},
		"coverage of a resource": func() error {
			_, err := fixture.service.Coverage(ctx, GraphHistoryCoverageRequest{Target: target})
			return err
		},
		"coverage without a connection": func() error {
			_, err := fixture.service.Coverage(ctx, GraphHistoryCoverageRequest{Target: noConnection})
			return err
		},
		"coverage of units and a type": func() error {
			_, err := fixture.service.Coverage(ctx, GraphHistoryCoverageRequest{Target: connection, Type: "pods", Units: []GraphHistoryUnit{{Type: "pods"}}})
			return err
		},
		"coverage of over 256 units": func() error {
			_, err := fixture.service.Coverage(ctx, GraphHistoryCoverageRequest{Target: connection, Units: make([]GraphHistoryUnit, graphhistory.MaxCoverageUnits+1)})
			return err
		},
		"coverage of a unit with no type": func() error {
			_, err := fixture.service.Coverage(ctx, GraphHistoryCoverageRequest{Target: connection, Units: []GraphHistoryUnit{{Type: ""}}})
			return err
		},
		"coverage of a unit that is too long": func() error {
			_, err := fixture.service.Coverage(ctx, GraphHistoryCoverageRequest{Target: connection, Units: []GraphHistoryUnit{{Type: long}}})
			return err
		},
		"coverage of a scope that names a dimension twice": func() error {
			scope := []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "a"}, {Dimension: "namespace", Value: "b"}}
			_, err := fixture.service.Coverage(ctx, GraphHistoryCoverageRequest{Target: connection, Units: []GraphHistoryUnit{{Type: "pods", Scope: scope}}})
			return err
		},
		"coverage of a scope with an empty dimension": func() error {
			_, err := fixture.service.Coverage(ctx, GraphHistoryCoverageRequest{Target: connection, Units: []GraphHistoryUnit{{Type: "pods", Scope: []resourcev2.ScopeEntry{{Dimension: "", Value: "a"}}}}})
			return err
		},
		"an empty statement": func() error {
			_, err := fixture.service.Statement(ctx, GraphHistoryStatementRequest{Target: noReference})
			return err
		},
		"a statement over 16 KiB": func() error {
			_, err := fixture.service.Statement(ctx, GraphHistoryStatementRequest{Target: noReference, Text: huge})
			return err
		},
		"a statement that is not UTF-8": func() error {
			_, err := fixture.service.Statement(ctx, GraphHistoryStatementRequest{Target: noReference, Text: "MATCH \xff"})
			return err
		},
		"a statement over 10000 rows": func() error {
			_, err := fixture.service.Statement(ctx, GraphHistoryStatementRequest{Target: noReference, Text: "q", MaxRows: 10001})
			return err
		},
		"parameters that are no object": func() error {
			_, err := fixture.service.Statement(ctx, GraphHistoryStatementRequest{Target: noReference, Text: "q", Params: []byte(`[1]`)})
			return err
		},
		"parameters that are not JSON": func() error {
			_, err := fixture.service.Statement(ctx, GraphHistoryStatementRequest{Target: noReference, Text: "q", Params: []byte(`{"a":`)})
			return err
		},
		"parameters over 16 KiB": func() error {
			_, err := fixture.service.Statement(ctx, GraphHistoryStatementRequest{Target: noReference, Text: "q", Params: []byte(`{"a":"` + huge + `"}`)})
			return err
		},
	}
	for name, call := range calls {
		assert.Equal(t, "INVALID_REQUEST", codeOf(t, call()), name)
	}
	assert.Zero(t, fixture.backend.readCount(), "a request over a bound never reaches the history")
	assert.Empty(t, *fixture.admitted, "nor does it reach the boundary")
}

func TestGraphHistoryAcceptsRequestsAtTheirBounds(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	fixture.backend.history = func(graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
		return graphhistory.HistoryResult{Versions: make([]graphhistory.Version, graphHistoryMaxVersions)}, nil
	}
	fixture.backend.neighbourhood = func(graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
		return graphhistory.NeighbourhoodResult{Nodes: []graphhistory.Node{{Ref: historyRef("web-0")}}}, nil
	}
	fixture.backend.statement = func(graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
		return graphhistory.StatementResult{EnvelopeVersion: graphhistory.StatementEnvelopeVersion, Envelope: []byte(`{"version":1}`)}, nil
	}
	fixture.backend.changes = func(graphhistory.ChangesQuery) (graphhistory.ChangesResult, error) {
		return graphhistory.ChangesResult{}, nil
	}
	fixture.backend.coverage = func(graphhistory.CoverageQuery) (graphhistory.CoverageResult, error) {
		return graphhistory.CoverageResult{}, nil
	}
	fixture.service.reach, _ = historyReach("web-0")
	ctx := context.Background()

	history, err := fixture.service.History(ctx, GraphHistoryRequest{Target: historyTarget("web-0"), Limit: graphHistoryMaxVersions})
	require.NoError(t, err)
	assert.Len(t, history.Versions, graphHistoryMaxVersions)
	_, err = fixture.service.Neighbourhood(ctx, GraphHistoryNeighbourhoodRequest{
		Target: historyTarget("web-0"), Up: graphhistory.MaxNeighbourhoodDepth, Down: graphhistory.MaxNeighbourhoodDepth,
		MaxNodes: graphhistory.MaxNeighbourhoodNodes, Relationships: make64Relationships(),
	})
	require.NoError(t, err)
	_, err = fixture.service.Changes(ctx, GraphHistoryChangesRequest{
		Target: historyTarget("web-0"), Up: graphhistory.MaxNeighbourhoodDepth, Down: graphhistory.MaxNeighbourhoodDepth,
		Relationships: make64Relationships(), Limit: graphhistory.MaxChangeEntries,
	})
	require.NoError(t, err)
	units := make([]GraphHistoryUnit, graphhistory.MaxCoverageUnits)
	for i := range units {
		units[i] = GraphHistoryUnit{Type: "pods", Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: strings.Repeat("n", i+1)}}}
	}
	_, err = fixture.service.Coverage(ctx, GraphHistoryCoverageRequest{Target: historyConnection(), Units: units})
	require.NoError(t, err)
	_, err = fixture.service.Statement(ctx, GraphHistoryStatementRequest{
		Target: historyConnection(), Text: strings.Repeat("q", graphhistory.MaxStatementBytes), MaxRows: graphhistory.MaxStatementRows,
		Params: []byte(`{"a":"` + strings.Repeat("p", graphhistory.MaxStatementParamsBytes-len(`{"a":""}`)) + `"}`),
	})
	require.NoError(t, err)
}

// The seam holds pages of a thousand versions, and the host serves the five hundred that its binding says, in the generated types and in the runtime of the window, until the binding
// is generated again: a request for more is refused before the history is asked, whatever the seam would hold, and so is an answer of more.
func TestGraphHistoryServesNoMoreVersionsThanItsBindingSays(t *testing.T) {
	const bound = 500
	fixture := newHistoryFixture(t, fixtureOptions{})
	fixture.backend.history = func(graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
		return graphhistory.HistoryResult{Versions: make([]graphhistory.Version, bound)}, nil
	}
	fixture.service.reach, _ = historyReach("web-0")
	ctx := context.Background()

	served, err := fixture.service.History(ctx, GraphHistoryRequest{Target: historyTarget("web-0"), Limit: bound})
	require.NoError(t, err)
	assert.Len(t, served.Versions, bound)
	reads := fixture.backend.readCount()
	_, err = fixture.service.History(ctx, GraphHistoryRequest{Target: historyTarget("web-0"), Limit: bound + 1})
	assert.Equal(t, "INVALID_REQUEST", codeOf(t, err), "a page of more versions than the binding says is refused, though the seam would hold it")
	assert.Equal(t, reads, fixture.backend.readCount(), "and the history is not asked")

	fixture.backend.history = func(graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
		return graphhistory.HistoryResult{Versions: make([]graphhistory.Version, bound+1)}, nil
	}
	_, err = fixture.service.History(ctx, GraphHistoryRequest{Target: historyTarget("web-0"), Limit: bound})
	assert.Equal(t, "INTERNAL", codeOf(t, err), "an answer of more versions than the binding says is the fault of the history")
}

func make64Relationships() []string {
	relationships := make([]string, graphhistory.MaxRelationshipFilters)
	for i := range relationships {
		relationships[i] = "relationship"
	}
	return relationships
}

func TestGraphHistoryRefusesAnAnswerLargerThanTheRequestAllowed(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	fixture.backend.history = func(graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
		return graphhistory.HistoryResult{Versions: make([]graphhistory.Version, graphHistoryMaxVersions+1)}, nil
	}
	fixture.backend.coverage = func(graphhistory.CoverageQuery) (graphhistory.CoverageResult, error) {
		return graphhistory.CoverageResult{Coverage: graphhistory.Coverage{Unobserved: make([]graphhistory.Population, graphhistory.MaxUnobserved+1)}}, nil
	}
	ctx := context.Background()

	_, historyErr := fixture.service.History(ctx, GraphHistoryRequest{Target: historyTarget("web-0")})
	_, coverageErr := fixture.service.Coverage(ctx, GraphHistoryCoverageRequest{Target: historyConnection()})

	assert.Equal(t, "INTERNAL", codeOf(t, historyErr), "the history is not trusted to keep to the bounds it was asked to")
	assert.Equal(t, "INTERNAL", codeOf(t, coverageErr))
}

func TestGraphHistoryAnswersInTheHostsWordsAndNeverInTheHistorys(t *testing.T) {
	const path = "/Users/someone/.omniview/graph/graph.db"
	fixture := newHistoryFixture(t, fixtureOptions{})
	ctx := context.Background()

	for name, test := range map[string]struct {
		returned error
		code     string
	}{
		"not found":     {graphhistory.ErrNotFound, "NOT_FOUND"},
		"invalid":       {graphhistory.ErrInvalid, "INVALID_REQUEST"},
		"a limit":       {graphhistory.ErrLimit, "RESOURCE_LIMIT"},
		"unavailable":   {graphhistory.Unavailable(graphhistory.ReasonFile), "UNAVAILABLE"},
		"closed":        {graphhistory.ErrClosed, "UNAVAILABLE"},
		"a file":        {errors.New("open " + path + ": permission denied"), "INTERNAL"},
		"a wrapped one": {errors.Join(errors.New(path), graphhistory.ErrNotFound), "NOT_FOUND"},
		"an apperror":   {&apperror.AppError{Type: apperror.TypeValidation, Status: 400, Title: "x", Detail: path, Code: "INVALID_REQUEST"}, "INTERNAL"},
	} {
		fixture.backend.history = func(graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
			return graphhistory.HistoryResult{}, test.returned
		}
		_, err := fixture.service.History(ctx, GraphHistoryRequest{Target: historyTarget("web-0")})
		assert.Equal(t, test.code, codeOf(t, err), name)
		assert.NotContains(t, err.Error(), path, name+": a path never reaches a window")
		assert.NotContains(t, err.Error(), "permission denied", name)
	}
}

func TestGraphHistoryReadStopsAtItsDeadline(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	fixture.service.readTimeout = 10 * time.Millisecond
	fixture.backend.entered = make(chan struct{}, 1)

	_, err := fixture.service.History(context.Background(), GraphHistoryRequest{Target: historyTarget("web-0")})

	assert.Equal(t, "TIMEOUT", codeOf(t, err), "the history waited for its context, and the deadline ended it")
	<-fixture.backend.entered
}

func TestGraphHistoryReadStopsWhenTheCallerLeaves(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	fixture.backend.entered = make(chan struct{}, 1)
	ctx, leave := context.WithCancel(context.Background())
	go func() {
		<-fixture.backend.entered
		leave()
	}()

	_, err := fixture.service.History(ctx, GraphHistoryRequest{Target: historyTarget("web-0")})

	assert.Equal(t, "CANCELLED", codeOf(t, err), "the caller's cancellation reaches the history")
}

func codeOfOrEmpty(err error) string {
	var app *apperror.AppError
	if errors.As(err, &app) {
		return app.Code
	}
	return ""
}

func TestGraphHistoryServiceShutdownClosesTheBackend(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})

	require.NoError(t, fixture.service.ServiceShutdown())

	assert.Equal(t, 1, fixture.backend.closed)
}

func TestGraphHistoryThatIsTurnedOffIsNotAskedAnything(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	fixture.settings.inactive = true
	ctx := context.Background()

	for name, request := range map[string]GraphHistoryInfoRequest{
		"the history as a whole": {PluginID: "", Route: resourcev2.AccessRoute{Connection: ""}},
		"a connection":           {PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}},
	} {
		info, err := fixture.service.Info(ctx, request)
		require.NoError(t, err, name)
		assert.False(t, info.Available, name)
		assert.Equal(t, graphhistory.ReasonOff, info.Reason, name)
	}
	_, historyErr := fixture.service.History(ctx, GraphHistoryRequest{Target: historyTarget("web-0")})
	_, statementErr := fixture.service.Statement(ctx, GraphHistoryStatementRequest{Target: historyConnection(), Text: "any statement text"})
	_, costErr := fixture.service.CompactionCost(ctx)
	compactErr := fixture.service.Compact(ctx)
	for name, err := range map[string]error{"History": historyErr, "Statement": statementErr, "CompactionCost": costErr, "Compact": compactErr} {
		assert.Equal(t, "UNAVAILABLE", codeOf(t, err), name)
	}
	assert.Zero(t, fixture.backend.readCount(), "nothing was read")
	assert.Zero(t, fixture.backend.infoCount(), "a history that is off is not even asked whether it is open: its files are left alone")

	// The negative control: the switch is what answered above, and the connection was on.
	fixture.settings.inactive = false
	info, err := fixture.service.Info(ctx, GraphHistoryInfoRequest{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}})
	require.NoError(t, err)
	assert.True(t, info.Available)
	assert.Positive(t, fixture.backend.infoCount())
}
