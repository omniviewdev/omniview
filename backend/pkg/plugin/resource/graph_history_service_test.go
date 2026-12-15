package resource

import (
	"context"
	"errors"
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

func (s *historySettings) Active() bool                        { return !s.inactive }
func (s *historySettings) Enabled(string, string) bool         { return s.enabled }
func (s *historySettings) NeighbourhoodDepth() int             { return s.depth }
func (s *historySettings) RetentionDays() int                  { return 30 }
func (s *historySettings) MaxSizeBytes() int64                 { return 1 << 30 }
func (s *historySettings) Promptness() graphhistory.Promptness { return graphhistory.PromptnessLive }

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
	// agents is the relay's policy for the connections an agent may read, none unless a test names one.
	agents access.AgentPolicy
}

func newHistoryFixture(t *testing.T, options fixtureOptions) historyFixture {
	t.Helper()
	backend := newHistoryBackend()
	var recording sync.Mutex
	var admitted []invocation.Target
	var validated []string
	settings := &historySettings{enabled: true, depth: 2}
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
		recording.Lock()
		admitted = append(admitted, target)
		recording.Unlock()
		if options.deny != nil && options.deny(target) {
			return errors.New("denied")
		}
		return nil
	}))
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
	var policyOptions []access.Option
	if options.windows != nil {
		policyOptions = append(policyOptions, access.WithWindows(options.windows))
	}
	if options.agents != nil {
		policyOptions = append(policyOptions, access.WithAgents(options.agents))
	}
	policy := access.New(historySources(), policyOptions...)
	hub := graphquery.New(graphquery.Config{
		Reader: backend, Policy: policy, Admit: admission.admitLocation, Gate: graphQueryGate{settings: settings, ingest: nil},
		Depth: settings.NeighbourhoodDepth, Report: graphQueryReporter{log: admission.log},
	})
	return historyFixture{
		service: NewGraphQueryService(admission, hub, policy), admission: admission, hub: hub, backend: backend, admitted: &admitted, validated: &validated, settings: settings,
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
			_, err := f.service.ActionRuns(ctx, graphquery.HistoryRequest{Target: target})
			return err
		},
		"Neighbourhood": func() error {
			_, err := f.service.Neighbourhood(ctx, graphquery.NeighbourhoodRequest{Target: historyTarget("web-0"), Up: 1})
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
		"Subscribe": func() error {
			_, err := f.service.Subscribe(ctx, GraphHistorySubscribeRequest{Target: historyConnection(), Data: true, Load: "load-a", Replaces: ""})
			return err
		},
	}
}

// One admission path serves every kind of caller: a window is admitted, and every other kind meets the rules of its kind in the reach before the history is asked anything.
// A caller whose kind reads none of the connection it names is refused, and the history, the reach of another connection and the plugin are asked nothing. Taking an
// interest in the history of a connection is no read, and is for the windows of the host alone. A remote window and a session of the audit gateway are windows of the host
// and so are admitted; what they are shown differs only in the runs of actions (TestOnlyAnAuthenticatedWindowIsShownTheSessionOfAnActionRun).
func TestEveryCallMeetsTheRulesOfItsKindBeforeTheHistoryIsAsked(t *testing.T) {
	window := invocation.ForWindow(nil, "", nil).Principal()
	connection := access.Key{Plugin: "kubernetes", Connection: "c1"}
	for name, test := range map[string]struct {
		realm  invocation.ContextScope
		agents access.AgentPolicy
		reads  bool
	}{
		"the host":                                {invocation.NewScope(invocation.KindHost), nil, true},
		"the plugin-ui of the plugin":             {invocation.ForPluginUI("kubernetes", window), nil, true},
		"the plugin":                              {invocation.ForPlugin("kubernetes"), nil, true},
		"the plugin-ui of another plugin":         {invocation.ForPluginUI("other", window), nil, false},
		"another plugin":                          {invocation.ForPlugin("other"), nil, false},
		"an agent that the relay does not allow":  {invocation.ForAgent("session-1"), nil, false},
		"an agent that the relay allows":          {invocation.ForAgent("session-1"), accesstest.NewAgents(connection), true},
		"an agent of a relay that allows another": {invocation.ForAgent("session-1"), accesstest.NewAgents(access.Key{Plugin: "kubernetes", Connection: "c2"}), false},
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newHistoryFixture(t, fixtureOptions{realm: test.realm, agents: test.agents})
			for method, call := range everyCall(context.Background(), fixture) {
				err := call()
				switch {
				case method == "Subscribe":
					assert.Equal(t, "FORBIDDEN", codeOf(t, err), "an interest is the windows' alone")
				case method == "Info":
					require.NoError(t, err, "Info answers for a connection that reaches nothing")
				case test.reads:
					assert.NotEqual(t, "FORBIDDEN", errorClassOf(err), method)
				default:
					assert.Equal(t, "FORBIDDEN", codeOf(t, err), method)
				}
			}
			if !test.reads {
				assert.Zero(t, fixture.backend.readCount(), "the history is asked nothing for a kind that reads nothing of the connection")
			}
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

func TestGraphHistoryThatIsTurnedOffIsNotAskedAnything(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	fixture.settings.inactive = true

	for method, call := range everyCall(context.Background(), fixture) {
		if method == "Subscribe" {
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

func actionRunsOf(ctx context.Context, t *testing.T, fixture historyFixture) []graphquery.ActionRun {
	t.Helper()
	fixture.backend.actionRuns = func(query graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
		return graphhistory.ActionRunsResult{Runs: []graphhistory.ActionRun{historyActionRun(query.Incarnation)}}, nil
	}
	target := historyTarget("web-0")
	uid := "uid-web-0"
	target.Reference.Incarnation = &uid
	result, err := fixture.service.ActionRuns(ctx, graphquery.HistoryRequest{Target: target})
	require.NoError(t, err)
	return result.Runs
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

			runs, err := fixture.service.ActionRuns(ctx, graphquery.HistoryRequest{Target: historyTarget("web-0")})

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
