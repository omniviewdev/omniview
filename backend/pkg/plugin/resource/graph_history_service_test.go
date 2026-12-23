package resource

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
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
	linked        func(graphhistory.LinkedQuery) (graphhistory.LinkedResult, error)
	find          func(graphhistory.FindQuery) (graphhistory.FindResult, error)
	changes       func(graphhistory.ChangesQuery) (graphhistory.ChangesResult, error)
	diff          func(graphhistory.DiffQuery) (graphhistory.DiffResult, error)
	populationRun func(graphhistory.PopulationActionRunsQuery) (graphhistory.PopulationActionRunsResult, error)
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

func (b *historyBackend) Count(ctx context.Context, query graphhistory.CountQuery) (graphhistory.CountResult, error) {
	b.count()
	return b.Backend.Count(ctx, query)
}

func (b *historyBackend) Tally(ctx context.Context, query graphhistory.TallyQuery) (graphhistory.TallyResult, error) {
	b.count()
	return b.Backend.Tally(ctx, query)
}

func (b *historyBackend) Linked(ctx context.Context, query graphhistory.LinkedQuery) (graphhistory.LinkedResult, error) {
	b.count()
	if b.linked == nil {
		return b.Backend.Linked(ctx, query)
	}
	return b.linked(query)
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

func (b *historyBackend) Diff(_ context.Context, query graphhistory.DiffQuery) (graphhistory.DiffResult, error) {
	b.count()
	if b.diff == nil {
		return b.Backend.Diff(context.Background(), query)
	}
	return b.diff(query)
}

func (b *historyBackend) PopulationActionRuns(ctx context.Context, query graphhistory.PopulationActionRunsQuery) (graphhistory.PopulationActionRunsResult, error) {
	b.count()
	if b.populationRun == nil {
		return b.Backend.PopulationActionRuns(ctx, query)
	}
	return b.populationRun(query)
}

func (b *historyBackend) PopulationChanges(ctx context.Context, query graphhistory.PopulationChangesQuery) (graphhistory.ChangesResult, error) {
	b.count()
	return b.Backend.PopulationChanges(ctx, query)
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

func historyTarget(name string) graphquery.Target {
	reference := historyPod(name)
	return graphquery.Target{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: &reference}
}

func historyConnection() graphquery.Target {
	return graphquery.Target{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: nil}
}

// historySources are the connections the host has open for the history tests: the connection c1 of the plugin kubernetes observes the pods and the replica sets of one
// environment, in every scope, with the authority the pods of the tests carry.
func historySources() *accesstest.Sources {
	observed := func(typ string) access.Observed {
		return access.Observed{Type: typ, Authority: "authority:c1", Environment: historyEnvironment, Scopes: []string{""}}
	}
	return accesstest.NewSources(accesstest.Connection{
		Key: access.Key{Plugin: "kubernetes", Connection: "c1"}, Provider: "kubernetes", Observed: []access.Observed{observed("pods"), observed("replicasets")}, Unobserved: nil,
	})
}

type historySettings struct {
	enabled  bool
	depth    int
	inactive bool
}

func (s *historySettings) Active() bool                         { return !s.inactive }
func (s *historySettings) Enabled(string, string) bool          { return s.enabled }
func (s *historySettings) NeighbourhoodDepth() int              { return s.depth }
func (s *historySettings) RetentionDays() int                   { return 30 }
func (s *historySettings) MaxSizeBytes() int64                  { return 1 << 30 }
func (s *historySettings) Promptness() graphhistory.Promptness  { return graphhistory.PromptnessLive }
func (s *historySettings) Recording() func(string, string) bool { return s.Enabled }

// historyFixture is the service under test, with what it was given.
type historyFixture struct {
	service   *GraphQueryService
	admission *GraphHistoryAdmission
	hub       *graphquery.Hub
	backend   *historyBackend
	admitted  *[]invocation.Target
	validated *[]string
	settings  *historySettings
}

type fixtureOptions struct {
	deny   func(invocation.Target) bool
	refuse func(resourcev2.ResourceReference) error
	// realm is the scope every call is made in: a window's unless a test says another kind of caller.
	realm invocation.ContextScope
	// windows is the transport that authenticates windows for the policy, none unless a test names one.
	windows access.Windows
	links   graphquery.LinkSource
	// agents is the relay's policy for the connections an agent may read, none unless a test names one.
	agents access.AgentPolicy
}

// A test policy without an object filter grants every member of each population it admits.
type historyTestAuthority struct {
	invocation.AuthorizeFunc
	unfiltered bool
}

func (a historyTestAuthority) CoversGraphPopulation(invocation.Principal, string, invocation.Target) bool {
	return a.unfiltered
}

func newHistoryFixture(t *testing.T, options fixtureOptions) historyFixture {
	t.Helper()
	backend := newHistoryBackend()
	var recording sync.Mutex
	var admitted []invocation.Target
	var validated []string
	settings := &historySettings{enabled: true, depth: 2}
	authorize := func(_ invocation.Principal, _ string, target invocation.Target) error {
		recording.Lock()
		admitted = append(admitted, target)
		recording.Unlock()
		if options.deny != nil && options.deny(target) {
			return errors.New("denied")
		}
		return nil
	}
	boundary := invocation.NewBoundary(historyTestAuthority{AuthorizeFunc: authorize, unfiltered: options.deny == nil})
	validate := func(_ context.Context, _ string, _ resourcev2.AccessRoute, reference resourcev2.ResourceReference) error {
		recording.Lock()
		validated = append(validated, reference.Address.ID)
		recording.Unlock()
		if options.refuse != nil {
			return options.refuse(reference)
		}
		return nil
	}
	var realm invocation.ContextScope = invocation.NewScope(invocation.KindWindow)
	if options.realm != nil {
		realm = options.realm
	}
	admission := NewGraphHistoryAdmission(validate, realm, boundary, settings, nil, logging.Default())
	policyOptions := []access.Option{access.WithHostWindows(hostWindowsOf(realm))}
	if options.windows != nil {
		policyOptions = append(policyOptions, access.WithWindows(options.windows))
	}
	if options.agents != nil {
		policyOptions = append(policyOptions, access.WithAgents(options.agents))
	}
	policy := access.New(historySources(), policyOptions...)
	hub, upkeep := graphquery.New(graphquery.Config{
		Reader: backend, Policy: policy, Admit: admission.admitLocation, WholePopulation: admission.wholePopulation, Gate: graphQueryGate{settings: settings, ingest: nil},
		Depth: settings.NeighbourhoodDepth, Report: graphQueryReporter{log: admission.log}, Links: options.links,
	})
	t.Cleanup(upkeep.Close)
	return historyFixture{
		service: NewGraphQueryService(admission, hub, policy, nil), admission: admission, hub: hub, backend: backend, admitted: &admitted, validated: &validated, settings: settings,
	}
}

// codeOf returns the class of the error a window would be shown.
func codeOf(t *testing.T, err error) string {
	t.Helper()
	var app *apperror.AppError
	require.ErrorAs(t, err, &app, "a window is sent the host's error, never a raw one")
	return app.Code
}

// everyCall is each of the calls that read the graph, made with the target the test gives it, so that a property of every one is one loop.
func everyCall(ctx context.Context, f historyFixture) map[string]func() error {
	return map[string]func() error{
		"Info": func() error {
			_, err := f.service.Info(ctx, graphquery.InfoRequest{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}})
			return err
		},
		"History": func() error {
			_, err := f.service.History(ctx, graphquery.HistoryRequest{Target: historyTarget("web-0")})
			return err
		},
		"ActionRuns": func() error {
			target := historyTarget("web-0")
			uid := "uid-web-0"
			target.Reference.Incarnation = &uid
			_, err := f.service.ActionRuns(ctx, graphquery.ActionRunsRequest{Target: target})
			return err
		},
		"Neighbourhood": func() error {
			_, err := f.service.Neighbourhood(ctx, graphquery.NeighbourhoodRequest{Target: historyTarget("web-0"), Up: 1})
			return err
		},
		"Path": func() error {
			_, err := f.service.Path(ctx, graphquery.PathRequest{From: historyTarget("web-0"), To: historyTarget("web-1"), Direction: graphquery.PathAny})
			return err
		},
		"Explain": func() error {
			_, err := f.service.Explain(ctx, graphquery.ExplainRequest{From: historyTarget("web-0"), To: historyTarget("web-1")})
			return err
		},
		"Diff": func() error {
			_, err := f.service.Diff(ctx, graphquery.DiffRequest{Target: historyTarget("web-0"), From: "1"})
			return err
		},
		"Find": func() error {
			_, err := f.service.Find(ctx, graphquery.FindRequest{Target: historyConnection(), Type: "pods"})
			return err
		},
		"Changes": func() error {
			_, err := f.service.Changes(ctx, graphquery.ChangesRequest{Target: historyTarget("web-0")})
			return err
		},
		"Coverage": func() error {
			_, err := f.service.Coverage(ctx, graphquery.CoverageRequest{Target: historyConnection()})
			return err
		},
		"Statement": func() error {
			_, err := f.service.Statement(ctx, graphquery.StatementRequest{Target: historyConnection(), Text: "MATCH (n) RETURN n"})
			return err
		},
		"Catalog": func() error {
			_, err := f.service.Catalog(ctx, graphquery.CatalogRequest{Target: historyConnection()})
			return err
		},
		"LinkedResource": func() error {
			_, err := f.service.Linked(ctx, graphquery.LinkedRequest{Target: historyTarget("web-0"), Types: []string{"pods"}})
			return err
		},
		"Linked": func() error {
			_, err := f.service.Linked(ctx, graphquery.LinkedRequest{Target: historyConnection(), Roots: []resourcev2.ResourceReference{historyPod("web-0"), historyPod("web-1")}, Types: []string{"pods"}})
			return err
		},
		"Dependents": func() error {
			_, err := f.service.Dependents(ctx, graphquery.DependentsRequest{Target: historyTarget("web-0")})
			return err
		},
		"RefreshLinks": func() error {
			connection := historyConnection()
			_, err := f.service.RefreshLinks(ctx, GraphRefreshLinksRequest{PluginID: connection.PluginID, Route: connection.Route})
			return err
		},
		"Watch": func() error {
			connection := historyConnection()
			_, err := f.service.Watch(ctx, GraphWatchRequest{
				Changes: &graphquery.WatchChanges{Connections: []graphquery.WatchConnection{{PluginID: connection.PluginID, Connection: connection.Route.Connection, Types: nil}}, Root: nil},
				State:   nil, Load: "load-a", Replaces: "", Cursor: "",
			})
			return err
		},
	}
}

// Only a window of the host reads the graph or takes an interest in its history, whatever the reach says of the other kinds of caller until the permissions of the graph are
// decided: every other kind is refused by every call of the service, with nothing taken for it and nothing asked of the host or the history. A remote window and a session of the
// audit gateway may read, but cannot refresh links or see the full runs of actions.
func TestEveryCallIsAdmittedAsAWindowOnlyAndReachesNothingForAnyOtherKind(t *testing.T) {
	window := invocation.ForWindow(nil, "", nil).Principal()
	for name, realm := range map[string]invocation.ContextScope{
		"host":      invocation.NewScope(invocation.KindHost),
		"plugin-ui": invocation.ForPluginUI("kubernetes", window),
		"plugin":    invocation.ForPlugin("kubernetes"),
		"agent":     invocation.ForAgent("session-1"),
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newHistoryFixture(t, fixtureOptions{realm: realm})
			// A call that took a slot would wait for one that is free, and be told it is busy: with none free, the refusal of a kind is the only answer that comes at once.
			for range cap(fixture.admission.slots) {
				fixture.admission.slots <- struct{}{}
			}
			for method, call := range everyCall(context.Background(), fixture) {
				assert.Equal(t, "FORBIDDEN", codeOf(t, call()), method)
			}
			assert.Zero(t, fixture.backend.readCount(), "the history is asked nothing")
			assert.Zero(t, fixture.backend.infoCount())
			assert.Empty(t, *fixture.validated, "no route is looked up for it")
		})
	}
}

func TestEveryReadOfAWindowIsAdmittedBeforeTheReachAndTheReachBeforeTheHistory(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{deny: func(target invocation.Target) bool { return target.Connection == "c1" }})
	for method, call := range everyCall(context.Background(), fixture) {
		err := call()
		require.Error(t, err, method)
		assert.Equal(t, "FORBIDDEN", codeOf(t, err), method)
	}
	assert.Zero(t, fixture.backend.readCount(), "a window the host's policy refuses reaches no history")
	assert.Zero(t, fixture.backend.infoCount())
}

func TestGraphHistoryIsRefusedToACallerThatIsNotAWindow(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{realm: invocation.ForAgent("session-1")})

	_, err := fixture.service.Neighbourhood(context.Background(), graphquery.NeighbourhoodRequest{Target: historyTarget("web-0"), Up: 1})

	assert.Equal(t, "FORBIDDEN", codeOf(t, err))
}

func TestGraphHistoryRefusesAReferenceThatIsNotCurrentForItsRoute(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{refuse: func(resourcev2.ResourceReference) error {
		return resourcev2.NewError("RESET_REQUIRED", "Reference authority is not current for this route.")
	}})

	_, err := fixture.service.History(context.Background(), graphquery.HistoryRequest{Target: historyTarget("web-0")})

	assert.Equal(t, "RESET_REQUIRED", codeOf(t, err))
	assert.Zero(t, fixture.backend.readCount())
}

func TestGraphQueryRefusesTwoConnectionsBeforeAdmissionWithoutLinks(t *testing.T) {
	from, to := historyTarget("web-0"), historyTarget("web-1")
	to.Route.Connection = "other"
	f := newHistoryFixture(t, fixtureOptions{deny: func(target invocation.Target) bool { return target.Connection == "other" }})
	_, err := f.service.Path(t.Context(), graphquery.PathRequest{From: from, To: to, Direction: graphquery.PathAny})
	assert.Equal(t, "INVALID_REQUEST", codeOf(t, err))
	_, err = f.service.Explain(t.Context(), graphquery.ExplainRequest{From: from, To: to, Links: graphquery.LinksOff})
	assert.Equal(t, "INVALID_REQUEST", codeOf(t, err))
	assert.Empty(t, *f.admitted)
	assert.Empty(t, *f.validated)
}

type historyLinkRules struct{ graphquery.LinkSource }

func (historyLinkRules) Rules() []graphhistory.KeyLinkRule {
	return []graphhistory.KeyLinkRule{{Name: "uses", Relationship: "uses", Strength: graphhistory.KeyStrong}}
}

func (historyLinkRules) States(into []links.TypeState) []links.TypeState { return into }
func (historyLinkRules) Entry(links.Resource, []links.Key) (links.Entry, bool) {
	return links.Entry{Incarnation: "", Keys: nil, Revision: 0}, false
}

func TestGraphQueryHiddenAndMissingEndsHaveTheSameFailureBeforeCatalog(t *testing.T) {
	windows, open := newActionTestWindows(t.Context(), t, nil)
	f := newHistoryFixture(t, fixtureOptions{
		realm: windows.WindowRealm, windows: windows, links: historyLinkRules{},
		deny: func(target invocation.Target) bool { return target.Connection == "hidden" },
	})
	ctx := open(1)
	from, to := historyTarget("web-0"), historyTarget("web-1")
	for _, connection := range []string{"hidden", "missing"} {
		to.Route.Connection = connection
		_, err := f.service.Path(ctx, graphquery.PathRequest{From: from, To: to, Direction: graphquery.PathAny})
		assert.Equal(t, "NOT_FOUND", codeOf(t, err))
		_, err = f.service.Explain(ctx, graphquery.ExplainRequest{From: from, To: to})
		assert.Equal(t, "NOT_FOUND", codeOf(t, err))
	}
	assert.Empty(t, *f.validated)
}

func TestGraphQueryViewsDoNotFollowUnwatchedFarConnections(t *testing.T) {
	target := historyTarget("web-0")
	for verb, request := range map[string]any{
		"path":    graphquery.PathRequest{From: target, To: target, Direction: graphquery.PathAny, Links: graphquery.LinksAll},
		"explain": graphquery.ExplainRequest{From: target, To: target, Links: graphquery.LinksAll},
		"diff":    graphquery.DiffRequest{Target: target, From: "1", Links: graphquery.LinksAll},
		"find":    json.RawMessage(`{"target":` + hubConnection + `,"identifier":"sg-12345678"}`),
	} {
		body, err := json.Marshal(request)
		require.NoError(t, err)
		row, ok := graphVerbOf(verb)
		require.True(t, ok)
		decoded, err := row.decode(viewdata.GraphBinding{Read: verb, Request: body})
		require.NoError(t, err)
		switch read := decoded.(type) {
		case pathRead:
			assert.Equal(t, graphquery.LinksOff, read.request.Links)
		case explainRead:
			assert.Equal(t, graphquery.LinksOff, read.request.Links)
		case diffRead:
			assert.Equal(t, graphquery.LinksOff, read.request.Links)
		case findRead:
			assert.Equal(t, graphquery.LinksOff, read.request.Links)
		default:
			t.Fatalf("unexpected read %T", read)
		}
	}
}

func TestGraphQueryAdmitsBothEndsBeforeTakingASlot(t *testing.T) {
	from := historyTarget("web-0")
	for method, read := range map[string]func(*GraphQueryService, graphquery.Target) error{
		"Path": func(service *GraphQueryService, to graphquery.Target) error {
			_, err := service.Path(t.Context(), graphquery.PathRequest{From: from, To: to, Direction: graphquery.PathAny})
			return err
		},
		"Explain": func(service *GraphQueryService, to graphquery.Target) error {
			_, err := service.Explain(t.Context(), graphquery.ExplainRequest{From: from, To: to})
			return err
		},
	} {
		t.Run(method, func(t *testing.T) {
			to := historyTarget("web-1")
			denied := referenceTarget(to.PluginID, to.Route, *to.Reference)
			refused := false
			f := newHistoryFixture(t, fixtureOptions{
				deny: func(target invocation.Target) bool { return refused && target.Object == denied.Object },
				refuse: func(ref resourcev2.ResourceReference) error {
					if ref.Address.Authority != "authority:c1" {
						return resourcev2.NewError("RESET_REQUIRED", "Reference authority is not current for this route.")
					}
					return nil
				},
			})
			for range cap(f.admission.slots) {
				f.admission.slots <- struct{}{}
			}
			assert.Equal(t, "INVALID_REQUEST", codeOf(t, read(f.service, historyConnection())))
			assert.Empty(t, *f.admitted, "both targets are checked before admitting either")
			to.Reference.Address.Authority = "stale"
			assert.Equal(t, "RESET_REQUIRED", codeOf(t, read(f.service, to)))
			assert.Equal(t, []string{"web-0", "web-1"}, *f.validated)
			refused = true
			to.Reference.Address.Authority = "authority:c1"
			assert.Equal(t, "FORBIDDEN", codeOf(t, read(f.service, to)))
			require.Len(t, *f.admitted, 4)
			assert.Equal(t, denied, (*f.admitted)[3])
			assert.Zero(t, f.backend.infoCount())
			assert.Zero(t, f.backend.readCount())
		})
	}
}

func TestGraphQueryMissingCatalogTypeKeepsItsLinkedSlot(t *testing.T) {
	f := newHistoryFixture(t, fixtureOptions{refuse: func(ref resourcev2.ResourceReference) error {
		if ref.Address.Type == "missing" {
			return resourcev2.NewError("NOT_FOUND", "Resource type is not in the route catalog.")
		}
		return nil
	}})
	missing := historyPod("missing")
	missing.Address.Type = "missing"
	f.backend.linked = func(q graphhistory.LinkedQuery) (graphhistory.LinkedResult, error) {
		assert.Equal(t, []graphhistory.Ref{historyRef("visible")}, q.Roots)
		return graphhistory.LinkedResult{Roots: []graphhistory.LinkedRoot{{Found: true}}}, nil
	}
	got, err := f.service.Linked(t.Context(), graphquery.LinkedRequest{
		Target: historyConnection(), Roots: []resourcev2.ResourceReference{missing, historyPod("visible")}, Types: []string{"pods"},
	})
	require.NoError(t, err)
	require.Len(t, got.Roots, 2)
	assert.Equal(t, graphquery.LinkedRoot{Nodes: []graphquery.Node{}, Edges: []graphquery.Edge{}}, got.Roots[0])
	assert.True(t, got.Roots[1].Found)
}

// Every root has its own boundary and current authority, checked before the call takes a slot.
func TestGraphQueryAdmitsEveryRootOfALinkedReadBeforeTakingASlot(t *testing.T) {
	roots := []resourcev2.ResourceReference{historyPod("web-0"), historyPod("web-1")}
	denied := referenceTarget("kubernetes", resourcev2.AccessRoute{Connection: "c1"}, roots[1])
	refused := false
	f := newHistoryFixture(t, fixtureOptions{
		deny: func(target invocation.Target) bool { return refused && target.Object == denied.Object },
		refuse: func(ref resourcev2.ResourceReference) error {
			if ref.Address.Authority != "authority:c1" {
				return resourcev2.NewError("RESET_REQUIRED", "Reference authority is not current for this route.")
			}
			return nil
		},
	})
	for range cap(f.admission.slots) {
		f.admission.slots <- struct{}{}
	}
	read := func(roots []resourcev2.ResourceReference) error {
		_, err := f.service.Linked(t.Context(), graphquery.LinkedRequest{Target: historyConnection(), Roots: roots, Types: []string{"pods"}})
		return err
	}

	assert.Equal(t, "INVALID_REQUEST", codeOf(t, read(nil)))
	assert.Empty(t, *f.admitted, "the roots are checked before the connection or any root is admitted")
	stale := slices.Clone(roots)
	stale[1].Address.Authority = "stale"
	assert.Equal(t, "RESET_REQUIRED", codeOf(t, read(stale)))
	assert.Equal(t, []string{"web-0", "web-1"}, *f.validated, "every root has its own authority checked")
	assert.Zero(t, f.backend.infoCount())
	assert.Zero(t, f.backend.readCount())
	for range cap(f.admission.slots) {
		<-f.admission.slots
	}
	refused = true
	asked := []string{}
	f.backend.linked = func(q graphhistory.LinkedQuery) (graphhistory.LinkedResult, error) {
		got := graphhistory.LinkedResult{Roots: make([]graphhistory.LinkedRoot, len(q.Roots)), Settled: "12345"}
		for i, root := range q.Roots {
			asked = append(asked, root.Name)
			got.Roots[i].Found = root.Name != "absent"
		}
		return got, nil
	}
	get := func(names ...string) graphquery.Linked {
		list := make([]resourcev2.ResourceReference, len(names))
		for i, name := range names {
			list[i] = historyPod(name)
		}
		answer, err := f.service.Linked(t.Context(), graphquery.LinkedRequest{Target: historyConnection(), Roots: list, Types: []string{"pods"}})
		require.NoError(t, err)
		return answer
	}
	mixed := get("web-0", "web-1", "web-2")
	assert.Equal(t, []string{"web-0", "web-2"}, asked)
	require.Len(t, mixed.Roots, 3)
	assert.True(t, mixed.Roots[0].Found && mixed.Roots[2].Found)
	assert.False(t, mixed.Roots[1].Found)
	assert.Equal(t, get("web-0", "absent", "web-2"), mixed)
	assert.Equal(t, get("absent"), get("web-1"), "not even the watermark distinguishes an absent slot")
	assert.NotContains(t, asked, "web-1")
}

// A linked read about one resource names it as its target and names no roots: the service admits the target once, as it does for every read about one resource, and a request that names roots as well
// is refused before the host is asked about anything.
func TestGraphQueryReadsWhatIsLinkedToOneResourceNamedAsItsTarget(t *testing.T) {
	f := newHistoryFixture(t, fixtureOptions{})

	_, err := f.service.Linked(t.Context(), graphquery.LinkedRequest{Target: historyTarget("web-0"), Roots: []resourcev2.ResourceReference{historyPod("web-1")}, Types: []string{"pods"}})
	assert.Equal(t, "INVALID_REQUEST", codeOf(t, err))
	assert.Empty(t, *f.admitted)

	var asked []graphhistory.LinkedQuery
	f.backend.linked = func(query graphhistory.LinkedQuery) (graphhistory.LinkedResult, error) {
		asked = append(asked, query)
		return graphhistory.LinkedResult{Roots: []graphhistory.LinkedRoot{{Found: true}}}, nil
	}
	linked, err := f.service.Linked(t.Context(), graphquery.LinkedRequest{Target: historyTarget("web-0"), Types: []string{"pods"}})
	require.NoError(t, err)
	require.Len(t, asked, 1)
	assert.Equal(t, []graphhistory.Ref{historyRef("web-0")}, asked[0].Roots, "the root of a call about one resource is the resource")
	require.Len(t, linked.Roots, 1, "a call about one resource answers one root")
	assert.True(t, linked.Roots[0].Found)
	target := referenceTarget("kubernetes", resourcev2.AccessRoute{Connection: "c1"}, historyPod("web-0"))
	assert.Equal(t, []invocation.Target{target, target}, *f.admitted, "the target is admitted at the door of the service and again by the hub, as the resource of an answer is, and no root besides")
}

func TestGraphQueryFindUsesTheWritersKeyPolicy(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	f := newHistoryFixture(t, fixtureOptions{})
	f.admission.ingest = rig.ingest
	hasher := &fakeKeyHasher{ready: true, custody: true}
	const kind = "kubernetes.token"
	listed := func(name string) bool { return name == kind || name == link.KindDNSName }
	rig.ingest.SetKeyPolicy(NewGraphKeyPolicy(hasher, listed))
	catalog := keysCatalog("kubernetes", map[string][]link.KeyField{"pods": {refers("uses", kind)}})
	catalog.KeyKinds = []link.KindSpec{{Name: kind, Form: link.FormLower, Cardinality: link.Exclusive, Strength: link.Strong}}
	contribution := contributionOf(t, "kubernetes", catalog)
	rig.ingest.ruleSet.set(ingestConnectionKey{pluginID: "kubernetes", connection: "c1"}, &contribution)
	hub := NewGraphHub(f.backend, f.admission, f.service.policy, nil)
	t.Cleanup(rig.ingest.closeWatches)
	service := NewGraphQueryService(f.admission, hub, f.service.policy, nil)

	var queries []graphhistory.FindQuery
	f.backend.find = func(query graphhistory.FindQuery) (graphhistory.FindResult, error) {
		queries = append(queries, query)
		return graphhistory.FindResult{Matches: []graphhistory.Match{{Ref: historyRef("web-0"), State: graphhistory.NodeLive}}}, nil
	}
	request := graphquery.FindRequest{Target: historyConnection(), Key: &graphquery.FindKey{Kind: kind, Value: " " + tokenA + " ", Relationship: "uses"}}
	answer, err := service.Find(t.Context(), request)
	require.NoError(t, err)
	require.Len(t, answer.Matches, 1)
	require.Len(t, queries, 1)
	digest, ok := hasher.Hash(kind, tokenA)
	require.True(t, ok)
	assert.Equal(t, graphhistory.Key{Kind: kind, Value: digest, Relationship: "uses"}, queries[0].Key)
	assert.Equal(t, " "+tokenA+" ", request.Key.Value, "the caller keeps its own request")
	requireNoLeak(t, tokenA, queries, *f.admitted, answer, rig.logs.Records())

	hasher.become(false)
	_, unavailable := service.Find(t.Context(), request)
	require.Equal(t, "UNAVAILABLE", codeOf(t, unavailable))
	requireNoLeak(t, tokenA, unavailable, rig.logs.Records())
	rig.ingest.SetKeyPolicy(NewGraphKeyPolicy(nil, listed))
	request.Key = &graphquery.FindKey{Kind: link.KindDNSName, Value: "Private.Example."}
	_, absent := service.Find(t.Context(), request)
	require.Equal(t, "UNAVAILABLE", codeOf(t, absent))
	var locked, missing *apperror.AppError
	require.ErrorAs(t, unavailable, &locked)
	require.ErrorAs(t, absent, &missing)
	assert.NotEmpty(t, locked.Detail)
	assert.Equal(t, locked.Detail, missing.Detail, "no kind or value in the refusal")
	requireNoLeak(t, "Private.Example", absent, rig.logs.Records())

	rig.ingest.ruleSet.drop(ingestConnectionKey{pluginID: "kubernetes", connection: "c1"})
	rig.ingest.ruleSet.set(ingestConnectionKey{pluginID: "kubernetes", connection: "other"}, &contribution)
	request.Key = &graphquery.FindKey{Kind: kind, Value: tokenA}
	_, unknown := service.Find(t.Context(), request)
	assert.Equal(t, "INVALID_REQUEST", codeOf(t, unknown), "a kind declared only outside the reach is unknown")
	requireNoLeak(t, tokenA, unknown, *f.admitted, rig.logs.Records())
	assert.Len(t, queries, 1, "no search when the kind is unknown or the host cannot hash")
}

func TestGraphHistoryThatIsTurnedOffIsNotAskedAnything(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{realm: newHostWindowRealm()})
	fixture.settings.inactive = true

	for method, call := range everyCall(context.Background(), fixture) {
		// A watch is granted before there is anything to read.
		if method == "Watch" {
			continue
		}
		err := call()
		if method != "Info" {
			assert.Equal(t, "UNAVAILABLE", codeOf(t, err), method)
		}
	}
	assert.Zero(t, fixture.backend.readCount())
	assert.Zero(t, fixture.backend.infoCount(), "its files are left alone")
}

func TestGraphHistoryReadStopsAtItsDeadline(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	fixture.backend.entered = make(chan struct{}, 1)
	fixture.service.readTimeout = 20 * time.Millisecond

	_, err := fixture.service.History(context.Background(), graphquery.HistoryRequest{Target: historyTarget("web-0")})

	assert.Equal(t, "TIMEOUT", codeOf(t, err))
}

func TestGraphHistoryReadStopsWhenTheCallerLeaves(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	fixture.backend.entered = make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	failed := make(chan error, 1)
	go func() {
		_, err := fixture.service.History(ctx, graphquery.HistoryRequest{Target: historyTarget("web-0")})
		failed <- err
	}()
	<-fixture.backend.entered
	cancel()

	assert.Equal(t, "CANCELLED", codeOf(t, <-failed))
}

func historyActionRun(uid string) graphhistory.ActionRun {
	return graphhistory.ActionRun{
		Environment: historyEnvironment, RunID: "11111111-1111-4111-8111-111111111111", PluginID: "kubernetes", ActionID: "restart",
		DescriptorDigest: strings.Repeat("a", 64), ParamsHash: strings.Repeat("b", 64), ActorKind: "agent", SessionLabel: "a1b2c3d4",
		Started: "1700000000000001", Finished: "1700000000000003", Outcome: "succeeded",
		Links: []graphhistory.ActionLink{{Node: historyRef("web-0"), Incarnation: uid, Role: graphhistory.ActionRoleTarget}},
	}
}

// diffRunsOf asks for the diff of a pod, between two instants, of a history in which one run of an action touched it between them, and returns the runs the diff carries.
func diffRunsOf(ctx context.Context, t *testing.T, fixture historyFixture) []graphquery.ChangeRun {
	t.Helper()
	fixture.backend.diff = func(graphhistory.DiffQuery) (graphhistory.DiffResult, error) {
		return graphhistory.DiffResult{Truncation: graphhistory.Cut(), Settled: "1700000000000009"}, nil
	}
	fixture.backend.populationRun = func(graphhistory.PopulationActionRunsQuery) (graphhistory.PopulationActionRunsResult, error) {
		run := historyActionRun("uid-web-0")
		run.Recorded = "1700000000000005"
		return graphhistory.PopulationActionRunsResult{Runs: []graphhistory.ActionRun{run}, Settled: "1700000000000009"}, nil
	}
	result, err := fixture.service.Diff(ctx, graphquery.DiffRequest{Target: historyTarget("web-0"), From: "1700000000000002", Runs: true})
	require.NoError(t, err)
	return result.Runs
}

func actionRunsOf(ctx context.Context, t *testing.T, fixture historyFixture) []graphquery.ActionRun {
	t.Helper()
	fixture.backend.actionRuns = func(query graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
		return graphhistory.ActionRunsResult{Runs: []graphhistory.ActionRun{historyActionRun(query.Incarnation)}}, nil
	}
	target := historyTarget("web-0")
	uid := "uid-web-0"
	target.Reference.Incarnation = &uid
	result, err := fixture.service.ActionRuns(ctx, graphquery.ActionRunsRequest{Target: target})
	require.NoError(t, err)
	return result.Runs
}

// The runs that a diff carries are shown as the runs of every other read are: the session that made one and its parameters to a window that the transport authenticated, and to nobody else.
func TestOnlyAnAuthenticatedWindowIsShownTheSessionOfTheRunsOfADiff(t *testing.T) {
	windows, open := newActionTestWindows(t.Context(), t, nil)
	authenticated := newHistoryFixture(t, fixtureOptions{realm: windows.WindowRealm, windows: windows})

	shown := diffRunsOf(open(1), t, authenticated)

	require.Len(t, shown, 1)
	assert.Equal(t, "a1b2c3d4", shown[0].SessionLabel, "the authenticated window is shown the session")
	assert.Equal(t, strings.Repeat("b", 64), shown[0].ParamsHash)
	assert.Equal(t, historyActionRun("uid-web-0").RunID, shown[0].RunID)

	for name, ctx := range map[string]context.Context{
		"a window Wails picked as a fallback":     context.Background(),
		"a window with no stamp of the transport": invocation.WithNativeWindowID(context.Background(), 0),
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newHistoryFixture(t, fixtureOptions{realm: windows.WindowRealm, windows: windows})
			fixture.backend.diff = authenticated.backend.diff
			fixture.backend.populationRun = authenticated.backend.populationRun

			runs, err := fixture.service.Diff(ctx, graphquery.DiffRequest{Target: historyTarget("web-0"), From: "1700000000000002", Runs: true})

			if err != nil {
				assert.NotEmpty(t, codeOf(t, err), "a caller no window admits is refused, and is shown nothing")
				return
			}
			for _, run := range runs.Runs {
				assert.Empty(t, run.SessionLabel)
				assert.Empty(t, run.ParamsHash)
				assert.NotEqual(t, historyActionRun("uid-web-0").RunID, run.RunID)
			}
		})
	}

	none := newHistoryFixture(t, fixtureOptions{})
	trimmed := diffRunsOf(context.Background(), t, none)
	require.Len(t, trimmed, 1)
	assert.Empty(t, trimmed[0].SessionLabel, "without authenticated windows nobody is shown the session")
	assert.Empty(t, trimmed[0].ParamsHash)
	assert.Equal(t, "restart", trimmed[0].ActionID, "the same run, trimmed")
}

// The session that made a run and the parameters of it are shown to a window that the transport authenticated, and to nobody else: a window that Wails picked as
// a fallback, a page whose socket is not the one the host mapped, a remote session, and every caller when the host has no authenticated windows.
func TestOnlyAnAuthenticatedWindowIsShownTheSessionOfAnActionRun(t *testing.T) {
	windows, open := newActionTestWindows(t.Context(), t, nil)
	authenticated := newHistoryFixture(t, fixtureOptions{realm: windows.WindowRealm, windows: windows})

	shown := actionRunsOf(open(1), t, authenticated)
	require.Len(t, shown, 1)
	assert.Equal(t, "a1b2c3d4", shown[0].SessionLabel, "the authenticated window is shown the session")
	assert.Equal(t, strings.Repeat("b", 64), shown[0].ParamsHash)

	for name, ctx := range map[string]context.Context{
		"a window Wails picked as a fallback":     context.Background(),
		"a window with no stamp of the transport": invocation.WithNativeWindowID(context.Background(), 0),
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newHistoryFixture(t, fixtureOptions{realm: windows.WindowRealm, windows: windows})

			runs, err := fixture.service.ActionRuns(ctx, graphquery.ActionRunsRequest{Target: historyTarget("web-0")})

			if err != nil {
				assert.NotEmpty(t, codeOf(t, err), "a caller no window admits is refused, and is shown nothing")
				return
			}
			for _, run := range runs.Runs {
				assert.Empty(t, run.SessionLabel)
				assert.Empty(t, run.ParamsHash)
			}
		})
	}

	none := newHistoryFixture(t, fixtureOptions{})
	runs := actionRunsOf(context.Background(), t, none)
	require.Len(t, runs, 1)
	assert.Empty(t, runs[0].SessionLabel, "without authenticated windows nobody is shown the session")
	assert.Empty(t, runs[0].ParamsHash)
	assert.Equal(t, "restart", runs[0].ActionID, "the same run, trimmed")
}
