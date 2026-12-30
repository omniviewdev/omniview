package graphquery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	Live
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
		WholePopulation: everyMember,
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
	if request.Target.PluginID != principal.Plugin() {
		request.Target = w.hub.PageAnchor(principal, request.Target)
	}
	return w.hub.Neighbourhood(ctx, principal, request)
}

func TestOnlyTheHostPageOrAnOpenedHandleSelectsAnAnchor(t *testing.T) {
	w := newAnchorWorld(t, true)
	ctx, principal := admittedAs(t, w.ui("acme"), OperationNeighbourhood)
	root := w.pod("web-0")
	foreign := access.AnchorTarget(root.PluginID, root.Route.Connection, root.Reference.Address)
	for _, opts := range [][]Option{nil, {WithTargets(foreign)}} {
		_, err := w.hub.Neighbourhood(ctx, principal, NeighbourhoodRequest{Target: root, Up: 1}, opts...)
		require.Error(t, err)
		assert.Equal(t, "FORBIDDEN", codeOf(err))
		_, err = w.hub.Explain(ctx, principal, ExplainRequest{From: root, To: root}, opts...)
		require.Error(t, err)
		assert.Equal(t, "FORBIDDEN", codeOf(err))
	}
	assert.Zero(t, w.reader.callCount())

	approved := w.hub.PageAnchor(principal, root)
	_, err := w.hub.Explain(ctx, principal, ExplainRequest{From: approved, To: root})
	require.Error(t, err, "a plain second endpoint cannot be used to guess the hidden address of the root")
	assert.Equal(t, "FORBIDDEN", codeOf(err))
	hood, err := w.hub.Neighbourhood(ctx, principal, NeighbourhoodRequest{Target: approved, Up: 1})
	require.NoError(t, err)
	require.Len(t, hood.Nodes, 2)
	next, caller := admittedAs(t, w.ui("acme"), OperationNeighbourhood)
	opened, err := w.hub.OpenHandle(next, caller, hood.Nodes[0].Resource.Handle)
	require.NoError(t, err)
	again, err := w.hub.Neighbourhood(next, caller, NeighbourhoodRequest{Target: opened, Up: 1})
	require.NoError(t, err)
	assert.Equal(t, anchoredNames(hood), anchoredNames(again))

	other, stranger := admittedAs(t, w.ui("zeta"), OperationNeighbourhood)
	for _, target := range []Target{approved, opened} {
		_, err = w.hub.Neighbourhood(other, stranger, NeighbourhoodRequest{Target: target})
		require.Error(t, err, "a page or opened target of another holder")
		encoded, marshalErr := json.Marshal(target)
		require.NoError(t, marshalErr)
		var copied Target
		require.NoError(t, json.Unmarshal(encoded, &copied))
		_, err = w.hub.Neighbourhood(ctx, principal, NeighbourhoodRequest{Target: copied})
		require.Error(t, err, "round-tripping a request cannot grant an anchor")
		target.Reference.Address.ID = "web-1"
		target.Reference.Incarnation = nil
		_, err = w.hub.Neighbourhood(ctx, principal, NeighbourhoodRequest{Target: target}, WithTargets(foreign))
		require.Error(t, err, "changing the object cannot carry its approval")
	}
}

func TestWithTargetsCannotAddAnAnchorToARead(t *testing.T) {
	w := newAnchorWorld(t, true)
	ctx, principal := admittedAs(t, w.ui("acme"), OperationNeighbourhood)
	root := w.pod("web-0")
	foreign := access.AnchorTarget(root.PluginID, root.Route.Connection, root.Reference.Address)
	own := w.gadget("gadget-1")
	hood, err := w.hub.Neighbourhood(ctx, principal, NeighbourhoodRequest{Target: own, Down: 1}, WithTargets(foreign))
	require.NoError(t, err)
	assert.Equal(t, []string{"gadget-1"}, anchoredNames(hood))
	assert.NotContains(t, w.reader.seen(), "web-0")
	own.Reference = nil
	c, err := w.hub.open(ctx, OperationFind, principal, own, []Option{WithTargets(foreign)})
	require.NoError(t, err)
	_, selected := c.reach.Anchor()
	assert.False(t, selected)
	assert.Equal(t, []graphhistory.Population{{Environment: w.env, Type: "gadgets"}}, c.allow())

	reach, err := w.hub.policy.Reach(ctx, principal, []invocation.Target{foreign})
	require.NoError(t, err)
	_, selected = reach.Anchor()
	require.True(t, selected)
	for _, anchor := range []*Target{nil, new(w.pod("web-1"))} {
		c.anchor = anchor
		c.useReach(reach)
		assert.Nil(t, c.anchored)
		assert.Equal(t, reach.Allow(), c.allow())
	}
}

func TestAnAnchoredReadDoesNotReuseAnotherCallersAdmission(t *testing.T) {
	w := newAnchorWorld(t, false)
	ctx, plugin := admittedAs(t, invocation.ForPlugin("kubernetes"), OperationChanges)
	stamp, digest := w.ref.Clock(), strings.Repeat("a", 64)
	require.NoError(t, w.ref.RecordActionRun(ctx, graphhistory.ActionRun{
		Environment: w.env, RunID: "run-1", PluginID: "kubernetes", ActionID: "restart", DescriptorDigest: digest,
		ActorKind: "person", Outcome: "succeeded", Started: stamp, Finished: stamp,
		Links: []graphhistory.ActionLink{{Node: podRef(w.env, "web-0"), Incarnation: "uid-web-0", Role: graphhistory.ActionRoleTarget}},
	}))
	w.ref.Advance(time.Second)
	changes, err := w.hub.Changes(ctx, plugin, ChangesRequest{Connections: []WatchConnection{{PluginID: "kubernetes", Connection: "k1"}}, Runs: true})
	require.NoError(t, err)
	require.NotEmpty(t, changes.Nodes)
	require.Len(t, changes.Runs, 1)
	require.Len(t, changes.Runs[0].Links, 1)
	assert.Equal(t, []string{"web-0"}, w.admissions(), "the change and the run share an admission within this read")
	for _, resource := range []Resource{changes.Nodes[0].Resource, changes.Runs[0].Links[0].Resource} {
		target, openErr := w.hub.OpenHandle(ctx, plugin, resource.Handle)
		require.NoError(t, openErr)
		assert.Equal(t, w.pod("web-0"), target)
	}

	// Another kind of caller now reads that same resource as a page anchor, twice in different windows.
	allowed := w.ui("acme")
	other := invocation.ForPluginUI("acme", invocation.ForWindow(nil, "", nil).Principal())
	w.hub.admit = func(ctx context.Context, operation string, location access.Location) error {
		caller, _ := invocation.FromContext(ctx)
		if caller.Principal().Holder() == allowed.Principal().Holder() {
			return w.admit(ctx, operation, location)
		}
		return historyForbidden()
	}
	request := NeighbourhoodRequest{Target: w.pod("web-0")}
	hood, err := w.neighbourhood(allowed, request)
	require.NoError(t, err)
	require.Len(t, hood.Nodes, 1)
	assert.Nil(t, hood.Nodes[0].Resource.Reference)
	assert.Equal(t, []string{"web-0", "web-0"}, w.admissions(), "the plugin's admission does not carry over to a UI")
	second, err := w.neighbourhood(other, request)
	require.EqualError(t, err, notFound().Error(), "another UI holder needs its own admission")
	assert.Empty(t, second.Nodes)
}

func TestAnOpenedHandleCannotFollowAReboundConnection(t *testing.T) {
	for _, change := range []string{"provider", "authority"} {
		for _, foreign := range []bool{false, true} {
			w := newAnchorWorld(t, false)
			root, own := handlesOf(t, w)
			ctx, principal := admittedAs(t, w.ui("acme"), OperationNeighbourhood)
			anchor := accesstest.Observing("kubernetes", "k1", w.env, "pods")
			gadgets := accesstest.Observing("acme", "a1", w.env, "gadgets")
			handle, connection := own, &gadgets
			if foreign {
				handle, connection = root, &anchor
			}
			target, err := w.hub.OpenHandle(ctx, principal, handle)
			require.NoError(t, err)
			if change == "provider" {
				connection.Provider = "changed"
			} else {
				connection.Observed[0].Authority = "changed"
			}
			w.sources.Sources = accesstest.NewSources(anchor, gadgets)
			before := w.reader.readCount()
			_, err = w.hub.Neighbourhood(ctx, principal, NeighbourhoodRequest{Target: target, Up: 1})
			require.EqualError(t, err, notFound().Error(), "%s foreign=%v", change, foreign)
			_, err = w.hub.Explain(ctx, principal, ExplainRequest{From: target, To: target})
			require.EqualError(t, err, notFound().Error(), "%s foreign=%v", change, foreign)
			assert.Equal(t, before, w.reader.readCount())
		}
	}
}

// shape is an answer as a person who compares two worlds reads it: what it says, without the instants and the handles that belong to one answer.
func shape(t *testing.T, answer any, err error) string {
	t.Helper()
	if err != nil {
		return "error: " + codeOf(err) + ": " + err.Error()
	}
	encoded, marshalErr := json.Marshal(answer)
	require.NoError(t, marshalErr)
	return withoutHandles(t, string(encoded))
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
	plain := withoutHandles(t, string(encoded))
	for _, hidden := range []string{"k1", "web-0", "authority-of-k1", "ENV-SHARED-HANDLE", string(w.env), "uid-web-0"} {
		assert.NotContains(t, plain, hidden, "the public fields hold neither the foreign address nor an environment handle")
	}
	assert.Equal(t, []string{"web-0"}, slices.DeleteFunc(w.admissions(), func(name string) bool { return strings.HasPrefix(name, "gadget") }), "the resources the hub admitted are the anchor and the caller's own")
}

func TestAnchoredFactsWithholdRefusedNeighbours(t *testing.T) {
	read := func(extra bool) Neighbourhood {
		w := newAnchorWorld(t, false)
		w.hub.wholePopulation = nil
		w.hub.admit = func(_ context.Context, _ string, location access.Location) error {
			if location.Reference.Address.ID == "gadget-2" {
				return errors.New("refused")
			}
			return nil
		}
		if extra {
			w.linkSecondGadget()
		}
		answer, err := w.neighbourhood(w.ui("acme"), NeighbourhoodRequest{Target: w.pod("web-0"), Up: 1, MaxNodes: 2, Attributes: []string{"phase"}})
		require.NoError(t, err)
		return answer
	}
	without, with := read(false), read(true)
	require.Len(t, with.Nodes, 2)
	assert.Equal(t, shape(t, without, nil), shape(t, with, nil))
	assert.False(t, with.Truncation.Truncated)
}

func TestAnchorStubWithholdsProjectedFacts(t *testing.T) {
	w := newAnchorWorld(t, false)
	pod := withFacts(upsertOf(namespaceDefault, "web-0", "2", "uid-web-0"), `{"state":"private"}`)
	gadget := withFacts(upsertOf("", "gadget-1", "2", "uid-gadget-1", edgeOf(podRef(w.env, "web-0"), "uses", graphhistory.SenseForward)), `{"state":"public"}`)
	require.NoError(t, w.ref.Update(graphhistory.Population{Environment: w.env, Type: "pods"}, []graphhistory.Upsert{pod}, nil))
	require.NoError(t, w.ref.Update(graphhistory.Population{Environment: w.env, Type: "gadgets"}, []graphhistory.Upsert{gadget}, nil))

	got, err := w.neighbourhood(w.ui("acme"), NeighbourhoodRequest{Target: w.pod("web-0"), Up: 1, Attributes: []string{"state"}})

	require.NoError(t, err)
	require.Len(t, got.Nodes, 2)
	require.NotNil(t, got.Nodes[0].Stub)
	assert.Nil(t, got.Nodes[0].Attributes)
	assert.NotContains(t, asJSON(t, got), "private")
	assert.JSONEq(t, `{"state":"public"}`, string(got.Nodes[1].Attributes))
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
	for _, sense := range []graphhistory.Sense{graphhistory.SenseForward, graphhistory.SenseInverse, graphhistory.SenseSymmetric} {
		t.Run("hidden shortcut/"+string(sense), func(t *testing.T) { compareAnchorShortcut(t, sense) })
	}
}

// The long visible walk is R, g1, g3, g2. A hidden pod H peers with R, and g2 also uses H.
// H moves g2 ahead of g3 at the seam. Neither its position nor its shorter distance may survive.
func shortcutWorld(t *testing.T, sense graphhistory.Sense, shortcut bool) *anchorWorld {
	t.Helper()
	w := newAnchorWorld(t, shortcut)
	gadgetRef := func(name string) graphhistory.Ref {
		return graphhistory.Ref{Environment: w.env, Type: "gadgets", Name: name}
	}
	second := []graphhistory.Edge{edgeOf(gadgetRef("gadget-3"), "uses", sense)}
	if shortcut {
		second = append(second, edgeOf(podRef(w.env, "web-2"), "uses", sense))
	}
	require.NoError(t, w.ref.Update(graphhistory.Population{Environment: w.env, Type: "gadgets"}, []graphhistory.Upsert{
		upsertOf("", "gadget-1", "2", "uid-gadget-1", edgeOf(podRef(w.env, "web-0"), "uses", sense)),
		upsertOf("", "gadget-2", "2", "uid-gadget-2", second...),
		upsertOf("", "gadget-3", "2", "uid-gadget-3", edgeOf(gadgetRef("gadget-1"), "uses", sense)),
	}, nil))
	w.ref.Advance(time.Second)
	return w
}

func compareAnchorShortcut(t *testing.T, sense graphhistory.Sense) {
	t.Helper()
	without, with := shortcutWorld(t, sense, false), shortcutWorld(t, sense, true)
	for _, request := range []NeighbourhoodRequest{
		{Up: 2}, {Down: 2}, {Up: 3}, {Down: 3}, {Up: 2, Down: 3}, {Up: 3, Down: 2},
		{Up: 2, Down: 2, MaxNodes: 3}, {Up: 3, Down: 3, MaxNodes: 3}, {Up: 3, Down: 3},
	} {
		request.Target = without.pod("web-0")
		left, err := without.neighbourhood(without.ui("acme"), request)
		require.NoError(t, err)
		request.Target = with.pod("web-0")
		right, err := with.neighbourhood(with.ui("acme"), request)
		require.NoError(t, err)
		assert.Equal(t, shape(t, left, nil), shape(t, right, nil), "up=%d down=%d max=%d", request.Up, request.Down, request.MaxNodes)
		if request.Up == 3 && request.Down == 3 && request.MaxNodes == 0 {
			require.Equal(t, []string{"<kubernetes>", "gadget-1", "gadget-3", "gadget-2"}, anchoredNames(right))
			depth := 3
			if sense == graphhistory.SenseForward {
				depth = -3
			}
			assert.Equal(t, depth, right.Nodes[3].Depth)
		}
		if request.Up == 2 && request.Down == 2 {
			assert.Equal(t, []string{"<kubernetes>", "gadget-1", "gadget-3"}, anchoredNames(right))
			assert.False(t, right.Truncation.Truncated)
			assert.Contains(t, with.reader.hoods[len(with.reader.hoods)-1].names, "gadget-2", "the history took the shortcut")
		}
	}
}

func TestAHiddenEdgeCannotIntroduceAnUnresolvedAnchor(t *testing.T) {
	w := newAnchorWorld(t, false)
	missing := w.pod("missing")
	missing.Reference.Incarnation = nil
	read := func() Neighbourhood {
		out, err := w.neighbourhood(w.ui("acme"), NeighbourhoodRequest{Target: missing, Up: 3})
		require.NoError(t, err)
		return out
	}
	absent := read()
	require.Empty(t, absent.Nodes)
	require.NoError(t, w.ref.Update(graphhistory.Population{Environment: w.env, Type: "pods"}, []graphhistory.Upsert{
		upsertOf(namespaceDefault, "hidden", "1", "uid-hidden", edgeOf(podRef(w.env, "missing"), "uses", graphhistory.SenseForward)),
	}, nil))
	assert.Equal(t, shape(t, absent, nil), shape(t, read(), nil))
	assert.Contains(t, w.reader.seen(), "missing", "the history returned the unresolved anchor because the hidden edge named it")
	// An edge between two of the caller's resources is not evidence for the root either:
	// the only way to reach that island is still through the hidden pod.
	first := graphhistory.Ref{Environment: w.env, Type: "gadgets", Name: "first"}
	require.NoError(t, w.ref.Update(graphhistory.Population{Environment: w.env, Type: "gadgets"}, []graphhistory.Upsert{
		upsertOf("", "first", "1", "uid-first", edgeOf(podRef(w.env, "hidden"), "uses", graphhistory.SenseForward)),
		upsertOf("", "second", "1", "uid-second", edgeOf(first, "uses", graphhistory.SenseForward)),
	}, nil))
	assert.Equal(t, shape(t, absent, nil), shape(t, read(), nil))
	assert.Contains(t, w.reader.seen(), "second")
}

func TestHiddenNeighboursAtTheHistoryLimitRefuseTheWholeAnchoredWalk(t *testing.T) {
	w := newAnchorWorld(t, false)
	pods := make([]graphhistory.Upsert, MaxNeighbourhoodNodes)
	for i := range pods {
		name := fmt.Sprintf("hidden-%03d", i)
		pods[i] = upsertOf(namespaceDefault, name, "1", "uid-"+name, edgeOf(podRef(w.env, "web-0"), "uses", graphhistory.SenseForward))
	}
	require.NoError(t, w.ref.Update(graphhistory.Population{Environment: w.env, Type: "pods"}, pods, nil))
	answer, err := w.neighbourhood(w.ui("acme"), NeighbourhoodRequest{Target: w.pod("web-0"), Up: 1, MaxNodes: 2})
	require.Error(t, err)
	assert.Equal(t, "RESOURCE_LIMIT", codeOf(err))
	assert.Contains(t, err.Error(), "The neighbourhood is too large to read from here.")
	assert.Empty(t, answer.Nodes)
	assert.Empty(t, w.admissions())
}

func TestAnAnchoredReadRefusesEverySeamCapInTheSameWords(t *testing.T) {
	w := newAnchorWorld(t, false)
	ctx, caller := admittedAs(t, w.ui("acme"), OperationExplain)
	root := w.hub.PageAnchor(caller, w.pod("web-0"))
	for _, cause := range []graphhistory.Cause{graphhistory.CauseNodes, graphhistory.CauseEdges, graphhistory.CauseFanOut, graphhistory.CauseScan} {
		cut := graphhistory.Cut(graphhistory.CauseDepth, cause)
		w.hub.reader = &liar{Reader: w.reader,
			neighbourhood: func(q graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
				out, err := w.reader.Neighbourhood(ctx, q)
				out.Truncation = cut
				return out, err
			},
			path: func(q graphhistory.PathQuery) (graphhistory.PathResult, error) {
				out, err := w.reader.Path(ctx, q)
				out.Truncation = cut
				return out, err
			},
		}
		hood, walkErr := w.hub.Neighbourhood(ctx, caller, NeighbourhoodRequest{Target: root, Up: 1})
		answer, explainErr := w.hub.Explain(ctx, caller, ExplainRequest{From: root, To: w.gadget("gadget-1")})
		require.Error(t, walkErr)
		require.Error(t, explainErr)
		assert.Equal(t, "RESOURCE_LIMIT", codeOf(walkErr))
		assert.Contains(t, walkErr.Error(), "The neighbourhood is too large to read from here.")
		assert.Equal(t, walkErr.Error(), explainErr.Error())
		assert.Empty(t, hood.Nodes)
		assert.Empty(t, answer.Nodes)
	}
	assert.Empty(t, w.admissions())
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

// Where the hub makes the cut itself, of what the caller may read, it cuts as the history does.
func TestTheHubsOwnCutSharesItsRoomBetweenTheKinds(t *testing.T) {
	for _, c := range graphhistorytest.CutCases() {
		root := graphhistory.Ref{Environment: "env", Type: "widgets", Name: "w-0"}
		out := graphhistory.NeighbourhoodResult{Nodes: []graphhistory.Node{{Ref: root, State: graphhistory.NodeLive}}}
		want := map[string]int{"widgets": 1}
		for _, kind := range c.Kinds {
			sense := graphhistory.SenseForward
			if kind.Down {
				sense = graphhistory.SenseInverse
			}
			for i := range kind.Have {
				far := graphhistory.Ref{Environment: "env", Type: kind.Type, Name: fmt.Sprintf("m-%02d", i)}
				out.Nodes = append(out.Nodes, graphhistory.Node{Ref: far, State: graphhistory.NodeLive})
				out.Links = append(out.Links, graphhistory.Link{Source: far, Target: root, Sense: sense})
			}
			if kind.Kept > 0 {
				want[kind.Type] = kind.Kept
			}
		}

		reads := make([]graphhistory.Population, len(out.Nodes))
		for i := range out.Nodes {
			reads[i] = graphhistory.Population{Environment: "env", Type: out.Nodes[i].Ref.Type}
		}
		(&call{root: root, laid: graphhistory.NewAllowSet(reads), isLaid: true}).keepVisible(&out, &NeighbourhoodRequest{Up: 1, Down: 1, MaxNodes: c.MaxNodes})

		got := make(map[string]int)
		for i := range out.Nodes {
			got[out.Nodes[i].Ref.Type]++
		}
		assert.Equal(t, want, got, c.Name)
		assert.Len(t, out.Links, len(out.Nodes)-1, c.Name)
	}
}

func TestAPluginUICannotWatchEvenItsOwnConnection(t *testing.T) {
	w := newAnchorWorld(t, false)
	ctx, caller := admittedAs(t, w.ui("acme"), OperationWatch)
	for _, target := range []Target{w.gadget("gadget-1"), w.pod("web-0")} {
		watch, err := w.hub.Watch(ctx, caller, WatchRequest{Changes: &WatchChanges{Root: &WatchRoot{Target: target}}}, DetailFull)
		require.Error(t, err)
		assert.Equal(t, "FORBIDDEN", codeOf(err))
		assert.Contains(t, err.Error(), "A plugin UI cannot watch the graph.")
		assert.Empty(t, watch.Token)
	}
	assert.Zero(t, w.reader.callCount())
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
					_, err := w.hub.ActionRuns(ctx, p, ActionRunsRequest{Target: target}, DetailFull)
					return err
				},
				"actionRunsOfPopulations": func() error {
					ctx, p := operation(OperationActionRuns)
					_, err := w.hub.ActionRuns(ctx, p, ActionRunsRequest{Target: connection}, DetailFull)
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
				"findCount": func() error {
					ctx, p := operation(OperationFind)
					_, err := w.hub.Find(ctx, p, FindRequest{Target: connection, Count: &FindCount{Types: []string{"pods"}}})
					return err
				},
				"dependents": func() error {
					ctx, p := operation(OperationDependents)
					_, err := w.hub.Dependents(ctx, p, DependentsRequest{Target: target})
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
			assert.Equal(t, "FORBIDDEN", codeOf(err), "%s names the anchor of the page, which only a neighbourhood, a linked read and an explanation take: extras=%v", name, extras)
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
			return w.hub.Explain(ctx, p, ExplainRequest{From: w.hub.PageAnchor(p, from), To: w.hub.PageAnchor(p, to), Hops: hops})
		}

		explained, err := explain(w.pod("web-0"), w.pod("web-0"), 0)
		require.NoError(t, err)
		assert.True(t, explained.Related, "the anchor is related to itself")
		assert.Equal(t, []string{"<kubernetes>"}, anchoredNames(Neighbourhood{Nodes: explained.Nodes}))
		assert.False(t, explained.Truncation.Truncated, "the depth of an anchored chain is what the caller chose")

		explained, err = explain(w.pod("web-0"), w.gadget("gadget-1"), 1)
		require.NoError(t, err)
		assert.True(t, explained.Related)
		assert.Equal(t, []string{"<kubernetes>", "gadget-1"}, anchoredNames(Neighbourhood{Nodes: explained.Nodes}))
		require.Len(t, explained.Edges, 1)
		assert.Equal(t, "uses", explained.Edges[0].Type)
		explained, err = explain(w.pod("web-0"), w.gadget("gadget-2"), 1)
		require.NoError(t, err)
		assert.False(t, explained.Related)
		assert.Equal(t, ExplainUnrelated, explained.Reason)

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

func TestExplainChecksBothIncarnationsBeforeGivingOutHandles(t *testing.T) {
	w := newAnchorWorld(t, false)
	ctx, caller := admittedAs(t, w.ui("acme"), OperationExplain)
	for _, staleFrom := range []bool{true, false} {
		from, to := w.pod("web-0"), w.gadget("gadget-1")
		old := "previous"
		if staleFrom {
			from.Reference.Incarnation = &old
		} else {
			to.Reference.Incarnation = &old
		}
		answer, err := w.hub.Explain(ctx, caller, ExplainRequest{From: w.hub.PageAnchor(caller, from), To: to})
		require.EqualError(t, err, notFound().Error())
		assert.Empty(t, answer.Nodes)
	}
	anchor := w.pod("web-0")
	stale := w.pod("web-0")
	old := "previous"
	stale.Reference.Incarnation = &old
	_, err := w.hub.Explain(ctx, caller, ExplainRequest{From: w.hub.PageAnchor(caller, anchor), To: w.hub.PageAnchor(caller, stale)})
	require.EqualError(t, err, notFound().Error(), "a path of one node still has two claims")
	unrelated := w.gadget("gadget-2")
	unrelated.Reference.Incarnation = &old
	_, err = w.hub.Explain(ctx, caller, ExplainRequest{From: w.hub.PageAnchor(caller, anchor), To: unrelated})
	require.EqualError(t, err, notFound().Error(), "even an unsuccessful search must not answer for a replacement")
	assert.Empty(t, w.admissions(), "the replacement was never mapped")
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
	reach, err := w.hub.policy.Reach(t.Context(), principal, []invocation.Target{access.AnchorTarget("kubernetes", "k1", w.pod("web-0").Reference.Address)})
	require.NoError(t, err)
	target := w.hub.PageAnchor(principal, w.pod("web-0"))
	c := &call{hub: w.hub, principal: principal, anchor: &target}
	c.useReach(reach)
	require.NotNil(t, c.anchored)
	c.root = c.anchored.Root

	anchorPopulation := graphhistory.Population{Environment: w.env, Type: "pods", Scope: namespaceDefault}
	ownPopulation := graphhistory.Population{Environment: w.env, Type: "gadgets", Scope: ""}
	gadget := graphhistory.Ref{Environment: w.env, Type: "gadgets", Name: "gadget-1"}
	hood := func(unobserved ...graphhistory.Population) graphhistory.NeighbourhoodResult {
		return graphhistory.NeighbourhoodResult{
			Nodes: []graphhistory.Node{{Ref: c.anchored.Root, State: graphhistory.NodeLive}, {Ref: gadget, State: graphhistory.NodeLive}},
			Links: []graphhistory.Link{{Source: gadget, Target: c.anchored.Root, Sense: graphhistory.SenseForward}},
			Coverage: graphhistory.Coverage{
				Partial: true, Unobserved: unobserved, UnobservedTotal: len(unobserved), HistoryStart: "999", BeforeHistoryStart: true,
			},
		}
	}

	both := hood(anchorPopulation, ownPopulation)
	c.keepVisible(&both, &NeighbourhoodRequest{Up: 1})
	assert.Equal(t, []graphhistory.Population{ownPopulation}, both.Coverage.Unobserved, "what the caller's own plugin does not observe is said")
	assert.Equal(t, 1, both.Coverage.UnobservedTotal)
	assert.True(t, both.Coverage.Partial)

	only := hood(anchorPopulation)
	c.keepVisible(&only, &NeighbourhoodRequest{Up: 1})
	assert.Empty(t, only.Coverage.Unobserved, "what the plugin of the anchor does not observe of itself is not said")
	assert.Zero(t, only.Coverage.UnobservedTotal)
	assert.False(t, only.Coverage.Partial)
	assert.False(t, only.Coverage.BeforeHistoryStart)
	assert.Empty(t, only.Coverage.HistoryStart)

	hiddenPath := hood(anchorPopulation, ownPopulation)
	hidden := podRef(w.env, "web-2")
	hiddenPath.Nodes = append(hiddenPath.Nodes, graphhistory.Node{Ref: hidden, State: graphhistory.NodeLive})
	hiddenPath.Links = []graphhistory.Link{
		{Source: hidden, Target: c.anchored.Root, Sense: graphhistory.SenseSymmetric},
		{Source: gadget, Target: hidden, Sense: graphhistory.SenseForward},
	}
	c.keepVisible(&hiddenPath, &NeighbourhoodRequest{Up: 2})
	assert.Empty(t, hiddenPath.Coverage.Unobserved)
	assert.Zero(t, hiddenPath.Coverage.UnobservedTotal)
	assert.False(t, hiddenPath.Coverage.Partial)
	assert.Empty(t, hiddenPath.Coverage.HistoryStart)
}

func TestExplainCoversOnlyTheVisibleEndOfAnAnchor(t *testing.T) {
	w := newAnchorWorld(t, true)
	ctx, caller := admittedAs(t, w.ui("acme"), OperationExplain)
	root := w.hub.PageAnchor(caller, w.pod("web-0"))
	missing := []graphhistory.Population{{Environment: w.env, Type: "pods", Scope: namespaceDefault}}
	w.hub.reader = &liar{Reader: w.reader, path: func(q graphhistory.PathQuery) (graphhistory.PathResult, error) {
		out, err := w.reader.Path(ctx, q)
		out.Coverage = graphhistory.Coverage{
			Partial: true, Unobserved: slices.Clone(missing), UnobservedTotal: len(missing), BeforeHistoryStart: true, HistoryStart: "999",
		}
		return out, err
	}}
	for _, to := range []Target{root, w.gadget("gadget-1"), w.gadget("gadget-2")} {
		answer, err := w.hub.Explain(ctx, caller, ExplainRequest{From: root, To: to})
		require.NoError(t, err)
		assert.Empty(t, answer.Coverage.Unobserved)
		assert.Zero(t, answer.Coverage.UnobservedTotal)
		assert.False(t, answer.Coverage.Partial)
		assert.False(t, answer.Coverage.BeforeHistoryStart)
		assert.NotEqual(t, Instant("999"), answer.Coverage.HistoryStart)
		if !answer.Related {
			assert.Equal(t, ExplainUnrelated, answer.Reason)
		}
	}
	missing = append(missing, graphhistory.Population{Environment: w.env, Type: "gadgets"})
	answer, err := w.hub.Explain(ctx, caller, ExplainRequest{From: root, To: w.gadget("gadget-2")})
	require.NoError(t, err)
	assert.Equal(t, ExplainNotRecorded, answer.Reason)
	assert.Equal(t, []Population{{Connection: "a1", Type: "gadgets"}}, answer.Coverage.Unobserved)
	assert.Equal(t, 1, answer.Coverage.UnobservedTotal)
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
	assert.NotContains(t, err.Error(), "k1")
	ctx, caller := admittedAs(t, w.ui("acme"), OperationExplain)
	_, explainErr := w.hub.Explain(ctx, caller, ExplainRequest{From: w.hub.PageAnchor(caller, w.pod("web-0")), To: w.gadget("gadget-1")})
	require.EqualError(t, explainErr, err.Error())

	_, err = w.neighbourhood(w.ui("acme"), NeighbourhoodRequest{Target: w.gadget("gadget-1"), Up: 1})
	require.Error(t, err)
	assert.Equal(t, "UNAVAILABLE", codeOf(err))
	assert.Zero(t, w.live.asked(), "neither an anchor nor a plugin's own route opens a live walk for a plugin page")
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
		plain := withoutHandles(t, string(shown))
		for _, hidden := range []string{"ENV-SHARED-HANDLE", string(w.env), "kubernetes", "web-0"} {
			assert.NotContains(t, plain, hidden, name)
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
