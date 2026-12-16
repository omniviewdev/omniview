package graphquery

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
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The anchored world: the plugin kubernetes holds three pods in one environment, and the plugin acme, which a page of the first is shown with, holds two gadgets in the same environment. The page is
// about the pod web-0 and the first gadget declares a link to it, so that the pod is the anchor of the UI of acme and the first gadget is what of its own plugin it is linked to. The world that has more
// holds, besides, what the UI of acme may not read and must not be able to tell is there: two more pods of the anchor's population, one that web-0 is linked to and one that the first gadget is, and a second
// gadget that is linked to a pod that the first is only linked to by.
type anchorWorld struct {
	t       *testing.T
	ref     *graphhistorytest.Reference
	env     graphhistory.Environment
	reader  *seamLog
	hub     *Hub
	page    *invocation.Scope
	live    *recordingLive
	sources *flakySources
	gate    *scriptedGate

	mu       sync.Mutex
	admitted []string
}

// seamLog records what the history answered to the neighbourhoods the hub asked for, before the hub dropped anything of it.
type seamLog struct {
	*countingReader
	mu    sync.Mutex
	hoods []seamHood
}

// seamHood is what the history answered to one neighbourhood: the names of its nodes and the bounds that cut it, copied when it was answered, since the hub works on the answer it is given.
type seamHood struct {
	names  []string
	causes []graphhistory.Cause
}

func (s *seamLog) Neighbourhood(ctx context.Context, query graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
	out, err := s.countingReader.Neighbourhood(ctx, query)
	held := seamHood{names: make([]string, len(out.Nodes)), causes: slices.Clone(out.Truncation.Causes)}
	for i, node := range out.Nodes {
		held.names[i] = node.Ref.Name
	}
	s.mu.Lock()
	s.hoods = append(s.hoods, held)
	s.mu.Unlock()
	return out, err
}

// seen is every name that the history put in the nodes of the answers it gave.
func (s *seamLog) seen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var names []string
	for _, hood := range s.hoods {
		names = append(names, hood.names...)
	}
	return names
}

// flakySources is the connections of the anchored world, some of which the host cannot observe just now.
type flakySources struct {
	access.Sources
	mu   sync.Mutex
	fail map[access.Key]error
}

func (s *flakySources) set(key access.Key, err error) {
	s.mu.Lock()
	s.fail[key] = err
	s.mu.Unlock()
}

func (s *flakySources) Observe(ctx context.Context, plugin, connection string) (access.Observation, error) {
	s.mu.Lock()
	err := s.fail[access.Key{Plugin: plugin, Connection: connection}]
	s.mu.Unlock()
	if err != nil {
		return access.Observation{}, err
	}
	return s.Sources.Observe(ctx, plugin, connection)
}

// recordingLive is a live port that says that it was asked and has nothing to answer.
type recordingLive struct {
	mu    sync.Mutex
	calls int
}

func (l *recordingLive) Neighbourhood(context.Context, LiveRequest) (LiveNeighbourhood, error) {
	l.mu.Lock()
	l.calls++
	l.mu.Unlock()
	return LiveNeighbourhood{}, resourcev2.NewError("UNAVAILABLE", "the live graph is not read in this test")
}

func (l *recordingLive) asked() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.calls
}

func newAnchorWorld(t *testing.T, extras bool) *anchorWorld {
	t.Helper()
	ctx := context.Background()
	ref := graphhistorytest.NewReference()
	t.Cleanup(func() { require.NoError(t, ref.Close(ctx)) })
	env, err := ref.EnsureEnvironment(ctx, graphhistory.EnvironmentSpec{
		Fingerprints: []graphhistory.Fingerprint{{Scheme: "test.target", Value: "ENV-SHARED-HANDLE", Strong: true, Exclusive: false}}, DisplayName: "shared",
	})
	require.NoError(t, err)
	w := &anchorWorld{t: t, ref: ref, env: env, page: invocation.ForWindow(nil, "", nil), live: &recordingLive{}}

	rootEdges := []graphhistory.Edge{}
	firstEdges := []graphhistory.Edge{edgeOf(podRef(env, "web-0"), "uses", graphhistory.SenseForward)}
	secondEdges := []graphhistory.Edge{}
	pods := []graphhistory.Upsert{}
	if extras {
		// web-2 is linked to the anchor, web-1 to the first gadget, and the second gadget to web-2: the second is linked to the anchor only through a pod the caller may not read.
		rootEdges = append(rootEdges, edgeOf(podRef(env, "web-2"), "peers", graphhistory.SenseSymmetric))
		firstEdges = append(firstEdges, edgeOf(podRef(env, "web-1"), "peers", graphhistory.SenseSymmetric))
		secondEdges = append(secondEdges, edgeOf(podRef(env, "web-2"), "uses", graphhistory.SenseForward))
		pods = append(pods, upsertOf(namespaceDefault, "web-1", "1", "uid-web-1"), upsertOf(namespaceDefault, "web-2", "1", "uid-web-2"))
	}
	pods = append([]graphhistory.Upsert{upsertOf(namespaceDefault, "web-0", "1", "uid-web-0", rootEdges...)}, pods...)
	listing(t, ref, graphhistory.Population{Environment: env, Type: "pods", Scope: ""}, pods...)
	listing(t, ref, graphhistory.Population{Environment: env, Type: "gadgets", Scope: ""},
		upsertOf("", "gadget-1", "1", "uid-gadget-1", firstEdges...), upsertOf("", "gadget-2", "1", "uid-gadget-2", secondEdges...))
	ref.Advance(time.Second)

	w.sources = &flakySources{
		Sources: accesstest.NewSources(accesstest.Observing("kubernetes", "k1", env, "pods"), accesstest.Observing("acme", "a1", env, "gadgets")), fail: make(map[access.Key]error),
	}
	w.reader, w.gate = &seamLog{countingReader: &countingReader{Reader: ref}}, &scriptedGate{}
	w.hub, _ = New(Config{
		Reader: w.reader, Policy: access.New(w.sources), Admit: w.admit, Gate: w.gate, Depth: func() int { return 2 }, Report: &recordedFailures{}, Live: w.live,
	})
	return w
}

func (w *anchorWorld) admit(_ context.Context, _ string, location access.Location) error {
	w.mu.Lock()
	w.admitted = append(w.admitted, location.Reference.Address.ID)
	w.mu.Unlock()
	return nil
}

// admissions is the names of the resources that the hub admitted again, which is every resource that it would have named in an answer.
func (w *anchorWorld) admissions() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.admitted)
}

// ui is the UI of a plugin in the window of the page, as one call of it.
func (w *anchorWorld) ui(plugin string) *invocation.Scope {
	return invocation.ForPluginUI(plugin, w.page.Principal())
}

// admitted is the context of a call of a scope, admitted by a boundary that lets every operation through: what the hub holds a call to is the reach, which the policy decides.
func admittedAs(t testing.TB, scope *invocation.Scope, operation string) (context.Context, invocation.Principal) {
	t.Helper()
	allow := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
	ctx, err := invocation.NewBoundary(allow).Admit(scope.Context(context.Background()), operation, invocation.Target{})
	require.NoError(t, err)
	return ctx, scope.Principal()
}

func (w *anchorWorld) pod(name string) Target {
	address := resourcev2.ResourceAddress{
		Provider: "kubernetes", Authority: "authority-of-k1", Type: "pods", Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "default"}}, ID: name,
	}
	uid := "uid-" + name
	return Target{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "k1"}, Reference: &resourcev2.ResourceReference{Address: address, Incarnation: &uid}}
}

func (w *anchorWorld) gadget(name string) Target {
	address := resourcev2.ResourceAddress{Provider: "acme", Authority: "authority-of-a1", Type: "gadgets", Scope: []resourcev2.ScopeEntry{}, ID: name}
	uid := "uid-" + name
	return Target{PluginID: "acme", Route: resourcev2.AccessRoute{Connection: "a1"}, Reference: &resourcev2.ResourceReference{Address: address, Incarnation: &uid}}
}

func (w *anchorWorld) neighbourhood(scope *invocation.Scope, request NeighbourhoodRequest) (Neighbourhood, error) {
	ctx, principal := admittedAs(w.t, scope, OperationNeighbourhood)
	return w.hub.Neighbourhood(ctx, principal, request)
}

// shape is an answer as a person who compares two worlds reads it: what it says, without the instants and the handles that belong to one answer.
func shape(t *testing.T, answer any, err error) string {
	t.Helper()
	if err != nil {
		return "error: " + codeOf(err) + ": " + err.Error()
	}
	encoded, marshalErr := json.Marshal(answer)
	require.NoError(t, marshalErr)
	return withoutHandles(t, withoutSettled(t, string(encoded)))
}

func anchoredNames(hood Neighbourhood) []string {
	names := make([]string, len(hood.Nodes))
	for i, node := range hood.Nodes {
		if node.Resource.Reference != nil {
			names[i] = node.Resource.Reference.Address.ID
		} else {
			names[i] = "<" + node.Resource.PluginID + ">"
		}
	}
	return names
}

func TestAPluginUIReadsTheResourceItsPageIsAboutAndWhatOfItsOwnPluginIsLinkedToIt(t *testing.T) {
	w := newAnchorWorld(t, false)

	hood, err := w.neighbourhood(w.ui("acme"), NeighbourhoodRequest{Target: w.pod("web-0"), Up: 1, Down: 1})

	require.NoError(t, err)
	require.Len(t, hood.Nodes, 2)
	require.Len(t, hood.Edges, 1)
	anchor, own := hood.Nodes[0], hood.Nodes[1]

	assert.Equal(t, "kubernetes", anchor.Resource.PluginID)
	assert.Nil(t, anchor.Resource.Reference, "the resource of another plugin has no reference")
	assert.Empty(t, anchor.Resource.AddressKey)
	assert.Empty(t, anchor.Resource.Route.Connection)
	assert.Equal(t, &Stub{Plugin: "kubernetes", Type: "pods"}, anchor.Stub, "it is a stub, which names its plugin and its type, and carries a handle")
	assert.NotEmpty(t, anchor.Resource.Handle)

	assert.Equal(t, "acme", own.Resource.PluginID)
	require.NotNil(t, own.Resource.Reference, "a resource of the caller's own plugin has its reference")
	assert.Equal(t, "gadget-1", own.Resource.Reference.Address.ID)
	assert.NotEmpty(t, own.Resource.AddressKey)
	assert.NotEmpty(t, own.Resource.Handle)
	assert.Nil(t, own.Stub)

	encoded, err := json.Marshal(hood)
	require.NoError(t, err)
	for _, hidden := range []string{"k1", "web-0", "authority-of-k1", "ENV-SHARED-HANDLE", string(w.env), "uid-web-0"} {
		assert.NotContains(t, string(encoded), hidden, "what the UI of acme is told of the other plugin's resource holds no part of its address, and no handle of an environment")
	}
	assert.Equal(t, []string{"web-0"}, slices.DeleteFunc(w.admissions(), func(name string) bool { return strings.HasPrefix(name, "gadget") }), "the resources the hub admitted are the anchor and the caller's own")
}

func TestAnAnchoredReadIsTheSameWhetherOrNotTheRestOfTheAnchorsPopulationHoldsAnything(t *testing.T) {
	requests := map[string]NeighbourhoodRequest{
		"the anchor alone":               {Up: 0, Down: 0},
		"one step up":                    {Up: 1},
		"one step down":                  {Down: 1},
		"one step both ways":             {Up: 1, Down: 1},
		"two steps up":                   {Up: 2},
		"two steps both ways":            {Up: 2, Down: 2},
		"the deepest walk":               {Up: MaxNeighbourhoodDepth, Down: MaxNeighbourhoodDepth},
		"two steps up, cut at two nodes": {Up: 2, MaxNodes: 2},
		"two steps up, cut at one node":  {Up: 2, MaxNodes: 1},
	}
	without, with := newAnchorWorld(t, false), newAnchorWorld(t, true)
	for name, request := range requests {
		t.Run(name, func(t *testing.T) {
			request.Target = without.pod("web-0")
			left, leftErr := without.neighbourhood(without.ui("acme"), request)
			request.Target = with.pod("web-0")
			right, rightErr := with.neighbourhood(with.ui("acme"), request)

			require.NoError(t, leftErr)
			require.NoError(t, rightErr)
			assert.Equal(t, shape(t, left, nil), shape(t, right, nil))
			assert.NotEmpty(t, anchoredNames(right))
			assert.NotContains(t, anchoredNames(right), "web-1")
			assert.NotContains(t, anchoredNames(right), "web-2")
			assert.NotContains(t, anchoredNames(right), "gadget-2", "a resource that is linked to the anchor only through one the caller may not read is not linked to it for the caller")
		})
	}
	assert.Equal(t, without.reader.readCount(), with.reader.readCount(), "what the rest of the population holds does not change how many reads the history is asked for")
	assert.Subset(t, with.reader.seen(), []string{"web-1", "web-2", "gadget-2"}, "the history did answer with them, or the comparison above compared nothing")
	assert.NotContains(t, without.reader.seen(), "web-1")
	assert.True(t, slices.ContainsFunc(with.reader.hoods, func(hood seamHood) bool { return slices.Contains(hood.causes, graphhistory.CauseDepth) }),
		"the history marked the walk as cut by its depth because of what the caller may not read, and the answer does not say so")
	for _, hood := range without.reader.hoods {
		assert.NotContains(t, hood.causes, graphhistory.CauseDepth, "the world without them has nothing beyond the walk")
	}
}

func TestTheDepthOfAnAnchoredWalkIsWhatTheCallerChoseAndNotABoundThatCutIt(t *testing.T) {
	w := newAnchorWorld(t, true)
	// The first gadget is linked to a pod of the anchor's population that the caller may not read, which the walk of one step does not reach: the history says that the depth cut the walk, as it would if the
	// pod were one the caller reads, and the caller is not told, so that it cannot tell the one from the other.
	hood, err := w.neighbourhood(w.ui("acme"), NeighbourhoodRequest{Target: w.pod("web-0"), Up: 1})
	require.NoError(t, err)
	assert.Equal(t, []string{"<kubernetes>", "gadget-1"}, anchoredNames(hood))
	assert.False(t, hood.Truncation.Truncated)
	assert.Empty(t, hood.Truncation.Causes)
	require.Len(t, w.reader.hoods, 1)
	assert.Contains(t, w.reader.hoods[0].causes, graphhistory.CauseDepth)
}

func TestAnAnchoredNeighbourhoodAsksTheHistoryForTheMostItHoldsAndCutsWhatTheCallerReads(t *testing.T) {
	w := newAnchorWorld(t, true)

	hood, err := w.neighbourhood(w.ui("acme"), NeighbourhoodRequest{Target: w.pod("web-0"), Up: 2, MaxNodes: 2})

	require.NoError(t, err)
	assert.Equal(t, []string{"<kubernetes>", "gadget-1"}, anchoredNames(hood), "two nodes that the caller reads, though the walk met a third that it may not read before the second")
	assert.False(t, hood.Truncation.Truncated, "it is not cut: the caller reads no more than two")
	hood, err = w.neighbourhood(w.ui("acme"), NeighbourhoodRequest{Target: w.pod("web-0"), Up: 2, MaxNodes: 1})
	require.NoError(t, err)
	assert.Equal(t, []string{"<kubernetes>"}, anchoredNames(hood))
	assert.Equal(t, Truncation{Truncated: true, Causes: []Cause{CauseNodes}}, hood.Truncation)
}

func TestEveryReadButTheOnesThatTakeAnAnchorRefusesAResourceOfAnotherPluginsConnection(t *testing.T) {
	for _, extras := range []bool{false, true} {
		w := newAnchorWorld(t, extras)
		other := w.pod("web-0")
		missing := w.pod("nothing")
		connection := Target{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "k1"}, Reference: nil}
		reads := func(target Target) map[string]func() error {
			operation := func(name string) (context.Context, invocation.Principal) {
				return admittedAs(t, w.ui("acme"), name)
			}
			return map[string]func() error{
				"history": func() error {
					ctx, p := operation(OperationHistory)
					_, err := w.hub.History(ctx, p, HistoryRequest{Target: target})
					return err
				},
				"actionRuns": func() error {
					ctx, p := operation(OperationActionRuns)
					_, err := w.hub.ActionRuns(ctx, p, HistoryRequest{Target: target}, DetailFull)
					return err
				},
				"changes": func() error {
					ctx, p := operation(OperationChanges)
					_, err := w.hub.Changes(ctx, p, ChangesRequest{Target: target})
					return err
				},
				"path": func() error {
					ctx, p := operation(OperationPath)
					_, err := w.hub.Path(ctx, p, PathRequest{From: target, To: target, Direction: PathAny})
					return err
				},
				"diff": func() error {
					ctx, p := operation(OperationDiff)
					_, err := w.hub.Diff(ctx, p, DiffRequest{Target: target, From: Instant("1")})
					return err
				},
				"find": func() error {
					ctx, p := operation(OperationFind)
					_, err := w.hub.Find(ctx, p, FindRequest{Target: connection, Type: "pods"})
					return err
				},
				"coverage": func() error {
					ctx, p := operation(OperationCoverage)
					_, err := w.hub.Coverage(ctx, p, CoverageRequest{Target: connection})
					return err
				},
				"catalog": func() error {
					ctx, p := operation(OperationCatalog)
					_, err := w.hub.Catalog(ctx, p, CatalogRequest{Target: connection})
					return err
				},
				"statement": func() error {
					ctx, p := operation(OperationStatement)
					_, err := w.hub.Statement(ctx, p, StatementRequest{Target: connection, Text: "MATCH (p:pods) RETURN p.name"})
					return err
				},
				"watch": func() error {
					ctx, p := operation(OperationWatch)
					_, err := w.hub.Watch(ctx, p, WatchRequest{Changes: &WatchChanges{Root: &WatchRoot{Target: target}}}, DetailFull)
					return err
				},
			}
		}
		for name, call := range reads(other) {
			err := call()
			require.Error(t, err, name)
			assert.Equal(t, "FORBIDDEN", codeOf(err), "%s names the anchor of the page, which only a neighbourhood and an explanation take: extras=%v", name, extras)
			assert.Equal(t, "FORBIDDEN", codeOf(reads(missing)[name]()), "%s: what exists and what does not are told alike", name)
		}
		assert.Zero(t, w.reader.callCount(), "the history is not asked anything for a read that the rules refuse, not even its Info")
	}
}

func TestAnExplanationTakesTheAnchorAndNoOtherResourceOfItsConnection(t *testing.T) {
	for _, extras := range []bool{false, true} {
		w := newAnchorWorld(t, extras)
		explain := func(from, to Target, hops int) (Explanation, error) {
			ctx, p := admittedAs(t, w.ui("acme"), OperationExplain)
			return w.hub.Explain(ctx, p, ExplainRequest{From: from, To: to, Hops: hops})
		}

		explained, err := explain(w.pod("web-0"), w.pod("web-0"), 0)
		require.NoError(t, err)
		assert.True(t, explained.Related, "the anchor is related to itself")
		assert.Equal(t, []string{"<kubernetes>"}, anchoredNames(Neighbourhood{Nodes: explained.Nodes}))
		assert.False(t, explained.Truncation.Truncated, "the depth of an anchored chain is what the caller chose")

		for _, to := range []Target{w.pod("web-1"), w.pod("web-2"), w.pod("nothing")} {
			_, err = explain(w.pod("web-0"), to, 0)
			require.Error(t, err)
			assert.Equal(t, "FORBIDDEN", codeOf(err), "a second resource of the connection, and one that is not there, are told alike")
		}
		_, err = explain(w.pod("web-0"), w.pod("web-0"), 2)
		require.Error(t, err)
		assert.Equal(t, "INVALID_REQUEST", codeOf(err), "a chain from the anchor crosses one relationship, which the shortest chain of the history may not have crossed without a resource the caller may not read")
	}
}

func TestTheBackendOfAPluginHasNoAnchorAndTheUIOfAPluginThatHasNoConnectionReadsTheAnchorAlone(t *testing.T) {
	w := newAnchorWorld(t, false)
	request := NeighbourhoodRequest{Target: w.pod("web-0"), Up: 1, Down: 1}
	for name, scope := range map[string]*invocation.Scope{
		"the backend of acme":                   invocation.ForPlugin("acme"),
		"the backend of a plugin that has none": invocation.ForPlugin("zeta"),
	} {
		ctx, principal := admittedAs(t, scope, OperationNeighbourhood)
		_, err := w.hub.Neighbourhood(ctx, principal, request)
		require.Error(t, err, name)
		assert.Equal(t, "FORBIDDEN", codeOf(err), name)
	}
	assert.Zero(t, w.reader.callCount())

	// The UI of a plugin that holds no connection reads the anchor and nothing of its own plugin, which it has none of.
	alone, err := w.neighbourhood(w.ui("zeta"), request)
	require.NoError(t, err)
	assert.Equal(t, []string{"<kubernetes>"}, anchoredNames(alone))

	// The UI of the plugin that holds the resource reads it as its own, and is no anchor.
	hood, err := w.neighbourhood(w.ui("kubernetes"), request)
	require.NoError(t, err)
	assert.Equal(t, []string{"web-0"}, anchoredNames(hood), "its own plugin's connection, which holds no link to a resource of another plugin")
	assert.NotNil(t, hood.Nodes[0].Resource.Reference)
	assert.NotEmpty(t, hood.Nodes[0].Resource.Handle)
}

func TestAnAnchorThatWasReplacedByAnotherObjectIsNotFoundAsAResourceOfTheCallersOwnIs(t *testing.T) {
	w := newAnchorWorld(t, true)
	stale := w.pod("web-0")
	replaced := "uid-another-object"
	stale.Reference.Incarnation = &replaced
	staleOwn := w.gadget("gadget-1")
	staleOwn.Reference.Incarnation = &replaced

	_, anchorErr := w.neighbourhood(w.ui("acme"), NeighbourhoodRequest{Target: stale, Up: 1})
	_, ownErr := w.neighbourhood(w.ui("acme"), NeighbourhoodRequest{Target: staleOwn, Up: 1})
	absent, absentErr := w.neighbourhood(w.ui("acme"), NeighbourhoodRequest{Target: w.pod("nothing"), Up: 1})

	require.Error(t, anchorErr)
	require.Error(t, ownErr)
	assert.Equal(t, "NOT_FOUND", codeOf(anchorErr))
	assert.Equal(t, ownErr.Error(), anchorErr.Error(), "a resource that was replaced by another is told in one way, whose it is")
	require.NoError(t, absentErr)
	assert.Empty(t, absent.Nodes, "a resource that was never recorded has no neighbourhood, as it has none for any caller")
}

func TestAnAnchoredAnswerDoesNotNameTheAnchorsPopulationAsOneThatWasNotObserved(t *testing.T) {
	w := newAnchorWorld(t, false)
	principal := w.ui("acme").Principal()
	reach, err := w.hub.policy.Reach(t.Context(), principal, []invocation.Target{invocation.ResourceTarget("kubernetes", "k1", w.pod("web-0").Reference.Address)})
	require.NoError(t, err)
	c := &call{hub: w.hub, principal: principal}
	c.useReach(reach)
	require.NotNil(t, c.anchored)

	anchorPopulation := graphhistory.Population{Environment: w.env, Type: "pods", Scope: namespaceDefault}
	ownPopulation := graphhistory.Population{Environment: w.env, Type: "gadgets", Scope: ""}
	hood := func(unobserved ...graphhistory.Population) graphhistory.NeighbourhoodResult {
		return graphhistory.NeighbourhoodResult{
			Nodes:    []graphhistory.Node{{Ref: c.anchored.Root, State: graphhistory.NodeLive}},
			Coverage: graphhistory.Coverage{Partial: true, Unobserved: unobserved, UnobservedTotal: len(unobserved)},
		}
	}

	both := hood(anchorPopulation, ownPopulation)
	c.keepVisible(&both, 0)
	assert.Equal(t, []graphhistory.Population{ownPopulation}, both.Coverage.Unobserved, "what the caller's own plugin does not observe is said")
	assert.Equal(t, 1, both.Coverage.UnobservedTotal)
	assert.True(t, both.Coverage.Partial)

	only := hood(anchorPopulation)
	c.keepVisible(&only, 0)
	assert.Empty(t, only.Coverage.Unobserved, "what the plugin of the anchor does not observe of itself is not said")
	assert.Zero(t, only.Coverage.UnobservedTotal)
	assert.False(t, only.Coverage.Partial)
}

func TestAnAnchoredReadComputesTheReachBeforeItAsksTheHistory(t *testing.T) {
	for name, failure := range map[string]error{
		"a connection that is not open":                      access.ErrNotConnected,
		"a connection whose catalog cannot be read just now": errors.New("the plugin did not answer"),
	} {
		w := newAnchorWorld(t, true)
		w.sources.set(access.Key{Plugin: "kubernetes", Connection: "k1"}, failure)

		_, err := w.neighbourhood(w.ui("acme"), NeighbourhoodRequest{Target: w.pod("web-0"), Up: 1})

		require.Error(t, err, name)
		assert.Equal(t, "UNAVAILABLE", codeOf(err), name)
		assert.Zero(t, w.reader.readCount(), "%s: the history is asked for no resource", name)
	}
}

func TestAnAnchoredAnswerSaysWhichOfTheCallersOwnConnectionsWereNotRead(t *testing.T) {
	w := newAnchorWorld(t, true)
	w.sources.set(access.Key{Plugin: "acme", Connection: "a1"}, access.ErrNotConnected)

	hood, err := w.neighbourhood(w.ui("acme"), NeighbourhoodRequest{Target: w.pod("web-0"), Up: 2})

	require.NoError(t, err)
	assert.Equal(t, []string{"<kubernetes>"}, anchoredNames(hood), "the anchor, and none of what its plugin could not be read of")
	assert.Equal(t, []Skipped{{Plugin: "acme", Connection: "a1", Reason: SkipNotConnected}}, hood.Coverage.Skipped, "the connection of the anchor is never said to be skipped: it was read")
}

func TestAnAnchoredNeighbourhoodIsNeverWalkedLive(t *testing.T) {
	w := newAnchorWorld(t, true)
	w.gate.set(func(g *scriptedGate) { g.disabled = true })

	_, err := w.neighbourhood(w.ui("acme"), NeighbourhoodRequest{Target: w.pod("web-0"), Up: 1})

	require.Error(t, err)
	assert.Equal(t, "UNAVAILABLE", codeOf(err))
	assert.Equal(t, 0, w.live.asked(), "the live walk reads the whole connection of the resource it starts from, and the caller reads one resource of the connection of an anchor")

	_, err = w.neighbourhood(w.ui("acme"), NeighbourhoodRequest{Target: w.gadget("gadget-1"), Up: 1})
	require.Error(t, err)
	assert.Equal(t, 1, w.live.asked(), "its own plugin's connection is walked live as it always was")
}

func TestEveryReadOfAPluginAnswersForItsOwnConnectionsWithHandlesAndForAWindowWithNone(t *testing.T) {
	w := newAnchorWorld(t, false)
	request := NeighbourhoodRequest{Target: w.gadget("gadget-1"), Up: 1, Down: 1}
	windowScope := w.page
	ctx, window := admittedAs(t, windowScope, OperationNeighbourhood)
	seen, err := w.hub.Neighbourhood(ctx, window, NeighbourhoodRequest{Target: w.gadget("gadget-1"), Up: 1, Down: 1})
	require.NoError(t, err)
	encoded, err := json.Marshal(seen)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), `"handle"`, "a window is told what it always was")

	for name, scope := range map[string]*invocation.Scope{"a plugin": invocation.ForPlugin("acme"), "the UI of a plugin": w.ui("acme")} {
		callCtx, principal := admittedAs(t, scope, OperationNeighbourhood)
		hood, hoodErr := w.hub.Neighbourhood(callCtx, principal, request)
		require.NoError(t, hoodErr, name)
		require.NotEmpty(t, hood.Nodes, name)
		for _, node := range hood.Nodes {
			assert.NotEmpty(t, node.Resource.Handle, name)
			assert.NotNil(t, node.Resource.Reference, "%s: a resource of its own plugin has its reference", name)
		}
		shown, marshalErr := json.Marshal(hood)
		require.NoError(t, marshalErr)
		for _, hidden := range []string{"ENV-SHARED-HANDLE", string(w.env), "kubernetes", "web-0"} {
			assert.NotContains(t, string(shown), hidden, name)
		}
	}
}

func TestTheNodesOfTwoAnswersAboutOneResourceCarryTwoHandles(t *testing.T) {
	w := newAnchorWorld(t, false)
	handles := make(map[Handle]struct{})
	for i := range 6 {
		hood, err := w.neighbourhood(w.ui("acme"), NeighbourhoodRequest{Target: w.pod("web-0"), Up: 1})
		require.NoError(t, err, "answer %d", i)
		for _, node := range hood.Nodes {
			handles[node.Resource.Handle] = struct{}{}
		}
	}
	assert.Len(t, handles, 12, "two nodes of six answers, and no two alike: the handle of a resource tells nothing of the resource it is of, of the anchor included")
}
