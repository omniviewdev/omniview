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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The anchored linked read: the UI of the plugin acme reads, for the pod web-0 that its page is about, what of its own plugin is linked to it. The world that has more holds, besides, what the UI may not
// read and must not be able to tell is there: a pod of the anchor's population that web-0 peers with, which a list of the type of the anchor would hold, and the second gadget that is linked to another pod.

// linkedLog records the names of the resources that the history listed for the roots of the linked reads that the hub asked for, before the hub dropped anything of the lists.
type linkedLog struct {
	Reader
	mu     sync.Mutex
	listed []string
}

func (l *linkedLog) Linked(ctx context.Context, query graphhistory.LinkedQuery) (graphhistory.LinkedResult, error) {
	out, err := l.Reader.Linked(ctx, query)
	l.mu.Lock()
	for i := range out.Roots {
		for j := range out.Roots[i].Nodes {
			l.listed = append(l.listed, out.Roots[i].Nodes[j].Ref.Name)
		}
	}
	l.mu.Unlock()
	return out, err
}

func (l *linkedLog) names() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.listed)
}

// logLinked has the hub read through a log of the lists that the history gives.
func (w *anchorWorld) logLinked() *linkedLog {
	logged := &linkedLog{Reader: w.reader}
	w.hub.reader = logged
	return logged
}

// linkedAs reads the linked list as the scope: a call about a resource of another plugin names it as the page of the UI is about it, which only the host can say.
func (w *anchorWorld) linkedAs(scope *invocation.Scope, request LinkedRequest) (Linked, error) {
	ctx, principal := admittedAs(w.t, scope, OperationLinked)
	if request.Target.Reference != nil && request.Target.PluginID != principal.Plugin() {
		request.Target = w.hub.PageAnchor(principal, request.Target)
	}
	return w.hub.Linked(ctx, principal, request)
}

func (w *anchorWorld) kubernetes() Target {
	return Target{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "k1"}, Reference: nil}
}

// linkSecondGadget makes the second gadget use web-0 too, so that two resources of the caller's own plugin are linked to the anchor.
func (w *anchorWorld) linkSecondGadget() {
	w.t.Helper()
	w.ref.Advance(1)
	second := upsertOf("", "gadget-2", "2", "uid-gadget-2", edgeOf(podRef(w.env, "web-0"), "uses", graphhistory.SenseForward))
	require.NoError(w.t, w.ref.Update(graphhistory.Population{Environment: w.env, Type: "gadgets", Scope: ""}, []graphhistory.Upsert{second}, nil))
}

func listedNames(root LinkedRoot) []string {
	names := make([]string, len(root.Nodes))
	for i, node := range root.Nodes {
		if node.Resource.Reference != nil {
			names[i] = node.Resource.Reference.Address.ID
		} else {
			names[i] = "<" + node.Resource.PluginID + ">"
		}
	}
	return names
}

func TestAPluginUIReadsWhatOfItsOwnPluginIsLinkedToTheResourceItsPageIsAbout(t *testing.T) {
	w := newAnchorWorld(t, false)

	linked, err := w.linkedAs(w.ui("acme"), LinkedRequest{Target: w.pod("web-0"), Types: []string{"gadgets"}})

	require.NoError(t, err)
	require.Len(t, linked.Roots, 1, "a call about one resource answers one root")
	root := linked.Roots[0]
	assert.True(t, root.Found)
	assert.Equal(t, Count{N: 1, AtLeast: false}, root.Count)
	require.Len(t, root.Nodes, 1)
	require.Len(t, root.Edges, 1)
	own := root.Nodes[0]
	assert.Equal(t, "acme", own.Resource.PluginID)
	require.NotNil(t, own.Resource.Reference, "a resource of the caller's own plugin has its reference")
	assert.Equal(t, "gadget-1", own.Resource.Reference.Address.ID)
	assert.NotEmpty(t, own.Resource.AddressKey)
	assert.NotEmpty(t, own.Resource.Handle)
	assert.Nil(t, own.Stub)
	assert.Equal(t, "uses", root.Edges[0].Type)
	assert.Equal(t, 1, root.Edges[0].Source+root.Edges[0].Target, "the edge joins the root, which is position 0, and the one resource listed, which is position 1")

	encoded, err := json.Marshal(linked)
	require.NoError(t, err)
	plain := withoutHandles(t, string(encoded))
	for _, hidden := range []string{"k1", "web-0", "authority-of-k1", "ENV-SHARED-HANDLE", string(w.env), "uid-web-0"} {
		assert.NotContains(t, plain, hidden, "the public fields hold neither the foreign address nor an environment handle")
	}
	assert.Equal(t, []string{"web-0"}, slices.DeleteFunc(w.admissions(), func(name string) bool { return strings.HasPrefix(name, "gadget") }), "the resources the hub admitted are the anchor, once, and the caller's own")
}

func TestAnAnchoredLinkedReadIsTheSameWhetherOrNotTheRestOfTheAnchorsPopulationHoldsAnything(t *testing.T) {
	requests := map[string]LinkedRequest{
		"the types of its own plugin":             {Types: []string{"gadgets"}},
		"the type of the anchor besides":          {Types: []string{"gadgets", "pods"}},
		"the type of the anchor alone":            {Types: []string{"pods"}},
		"one relationship":                        {Types: []string{"gadgets", "pods"}, Relationships: []string{"uses"}},
		"the relationship of the hidden resource": {Types: []string{"gadgets", "pods"}, Relationships: []string{"peers"}},
		"one resource for the root":               {Types: []string{"gadgets", "pods"}, PerRoot: 1},
		"as many as a root lists":                 {Types: []string{"gadgets", "pods"}, PerRoot: MaxLinkedPerRoot},
	}
	without, with := newAnchorWorld(t, false), newAnchorWorld(t, true)
	withoutLog, withLog := without.logLinked(), with.logLinked()
	without.linkSecondGadget()
	with.linkSecondGadget()
	for name, request := range requests {
		t.Run(name, func(t *testing.T) {
			request.Target = without.pod("web-0")
			left, leftErr := without.linkedAs(without.ui("acme"), request)
			request.Target = with.pod("web-0")
			right, rightErr := with.linkedAs(with.ui("acme"), request)

			require.NoError(t, leftErr)
			require.NoError(t, rightErr)
			assert.Equal(t, shape(t, left, nil), shape(t, right, nil), "the whole answer, its count, its coverage and its marks included")
			assert.NotContains(t, listedNames(right.Roots[0]), "web-2", "a resource of the anchor's population is not the caller's, whatever relationship joins it to the anchor")
			assert.NotContains(t, listedNames(right.Roots[0]), "<kubernetes>")
		})
	}
	assert.Equal(t, without.reader.readCount(), with.reader.readCount(), "what the rest of the population holds does not change how many reads the history is asked for")
	assert.NotContains(t, withLog.names(), "web-2", "the foreign type must not take a place in the history's list")
	assert.NotContains(t, withoutLog.names(), "web-2")

	cut, err := with.linkedAs(with.ui("acme"), LinkedRequest{Target: with.pod("web-0"), Types: []string{"gadgets", "pods"}, PerRoot: 1})
	require.NoError(t, err)
	assert.Equal(t, []string{"gadget-1"}, listedNames(cut.Roots[0]))
	assert.Equal(t, Count{N: 2, AtLeast: false}, cut.Roots[0].Count, "the count is of what the caller may read, which is the two gadgets and never the pod that it may not")
	assert.Equal(t, Truncation{Truncated: true, Causes: []Cause{CauseNodes}}, cut.Truncation)
	assert.Empty(t, cut.Settled)
}

func TestAnchoredLinkedSkipsForeignKindsBeforeTheLimit(t *testing.T) {
	hiddenPods := func(w *anchorWorld, count int) {
		t.Helper()
		pods := make([]graphhistory.Upsert, count)
		for i := range pods {
			name := fmt.Sprintf("hidden-%03d", i)
			pods[i] = upsertOf(namespaceDefault, name, "1", "uid-"+name, edgeOf(podRef(w.env, "web-0"), "uses", graphhistory.SenseForward))
		}
		require.NoError(t, w.ref.Update(graphhistory.Population{Environment: w.env, Type: "pods"}, pods, nil))
	}

	t.Run("more than a root lists", func(t *testing.T) {
		w := newAnchorWorld(t, false)
		request := LinkedRequest{Target: w.pod("web-0"), Types: []string{"pods", "gadgets"}, PerRoot: 1}
		before, err := w.linkedAs(w.ui("acme"), request)
		require.NoError(t, err)
		hiddenPods(w, MaxLinkedPerRoot+1)
		answer, err := w.linkedAs(w.ui("acme"), request)
		require.NoError(t, err)
		assert.Equal(t, shape(t, before, nil), shape(t, answer, nil))
		assert.Equal(t, []string{"gadget-1"}, listedNames(answer.Roots[0]))
		assert.Empty(t, answer.Settled)
	})

	t.Run("as many as a root lists", func(t *testing.T) {
		w := newAnchorWorld(t, false)
		hiddenPods(w, MaxLinkedPerRoot-1)

		answer, err := w.linkedAs(w.ui("acme"), LinkedRequest{Target: w.pod("web-0"), Types: []string{"pods", "gadgets"}, PerRoot: 1})

		require.NoError(t, err, "the list is whole: the history lists a hundred and the root is linked to a hundred")
		assert.Equal(t, []string{"gadget-1"}, listedNames(answer.Roots[0]))
		assert.Equal(t, Count{N: 1, AtLeast: false}, answer.Roots[0].Count)
	})
}

func TestAnchoredLinkedRefusesSharedTypeBeforeReading(t *testing.T) {
	for _, extras := range []bool{false, true} {
		w := newAnchorWorld(t, extras)
		w.sources.Sources = accesstest.NewSources(
			accesstest.Observing("kubernetes", "k1", w.env, "pods"),
			accesstest.Observing("acme", "a1", "other", "pods", "gadgets"),
		)
		_, err := w.linkedAs(w.ui("acme"), LinkedRequest{Target: w.pod("web-0"), Types: []string{"pods", "gadgets"}})
		require.Error(t, err)
		assert.Equal(t, "RESOURCE_LIMIT", codeOf(err))
		assert.Equal(t, anchoredTooLarge().Error(), err.Error())
		assert.Zero(t, w.reader.readCount())
	}
}

func TestAnchoredLinkedWithNoReadableKindChecksOnlyTheRoot(t *testing.T) {
	w := newAnchorWorld(t, true)
	w.hub.reader = &liar{Reader: w.reader, linked: func(graphhistory.LinkedQuery) (graphhistory.LinkedResult, error) {
		t.Fatal("no requested type is readable")
		return graphhistory.LinkedResult{}, nil
	}}
	read := func(target Target) (Linked, error) {
		return w.linkedAs(w.ui("acme"), LinkedRequest{Target: target, Types: []string{"pods"}})
	}
	got, err := read(withoutIncarnation(w.pod("web-0")))
	require.NoError(t, err)
	assert.True(t, got.Roots[0].Found)
	assert.Equal(t, Count{}, got.Roots[0].Count)
	assert.Empty(t, got.Settled)
	for _, missing := range []Target{withoutIncarnation(w.pod("absent")), withIncarnation(w.pod("web-0"), "stale")} {
		_, err = read(missing)
		assert.Equal(t, "NOT_FOUND", codeOf(err))
	}
}

func TestAPluginUIReadsOnlyTheAnchorOfItsPageAndTheHostSaysWhichItIs(t *testing.T) {
	w := newAnchorWorld(t, true)
	_, stranger := admittedAs(t, w.ui("other"), OperationLinked)
	ctx, caller := admittedAs(t, w.ui("acme"), OperationLinked)
	types := []string{"gadgets", "pods"}
	reads := map[string]func(Target) error{
		"the anchor named as a root of its connection": func(target Target) error {
			_, err := w.hub.Linked(ctx, caller, LinkedRequest{Target: w.kubernetes(), Roots: []resourcev2.ResourceReference{*target.Reference}, Types: types})
			return err
		},
		"the anchor named without the page that selects it": func(target Target) error {
			_, err := w.hub.Linked(ctx, caller, LinkedRequest{Target: target, Types: types})
			return err
		},
		"the anchor of the page of another plugin's UI": func(target Target) error {
			_, err := w.hub.Linked(ctx, caller, LinkedRequest{Target: w.hub.PageAnchor(stranger, target), Types: types})
			return err
		},
	}
	for name, read := range reads {
		err := read(w.pod("web-0"))
		require.Error(t, err, name)
		assert.Equal(t, "FORBIDDEN", codeOf(err), name)
		assert.Equal(t, err.Error(), read(w.pod("nothing")).Error(), "%s: what exists and what does not are told alike", name)
	}
	assert.Zero(t, w.reader.callCount(), "the history is not asked anything for a read that the rules refuse, not even its Info")
}

func TestALinkedReadAboutOneResourceIsTheReadOfItsRootAndFailsAsEveryReadAboutOneResourceDoes(t *testing.T) {
	w := newAnchorWorld(t, true)
	window, principal := admittedAs(t, w.page, OperationLinked)
	types := []string{"pods"}

	byRoots, err := w.hub.Linked(window, principal, LinkedRequest{Target: w.kubernetes(), Roots: []resourcev2.ResourceReference{*w.pod("web-0").Reference}, Types: types})
	require.NoError(t, err)
	byTarget, err := w.hub.Linked(window, principal, LinkedRequest{Target: w.pod("web-0"), Types: types})
	require.NoError(t, err)
	assert.Equal(t, shape(t, byRoots, nil), shape(t, byTarget, nil), "a call about one resource answers what a call about its connection answers for it")
	assert.Equal(t, []string{"web-2"}, listedNames(byTarget.Roots[0]))

	absent, err := w.hub.Linked(window, principal, LinkedRequest{Target: w.kubernetes(), Roots: []resourcev2.ResourceReference{*w.pod("nothing").Reference}, Types: types})
	require.NoError(t, err)
	assert.False(t, absent.Roots[0].Found, "a root that was never recorded is told in the list of its call")
	_, err = w.hub.Linked(window, principal, LinkedRequest{Target: w.pod("nothing"), Types: types})
	require.Error(t, err, "and fails the call about it")
	assert.Equal(t, "NOT_FOUND", codeOf(err))

	replaced := w.pod("web-0")
	other := "uid-another-object"
	replaced.Reference.Incarnation = &other
	_, err = w.hub.Linked(window, principal, LinkedRequest{Target: replaced, Types: types})
	require.Error(t, err, "the object that the reference names is not the one that stands at the address")
	assert.Equal(t, "NOT_FOUND", codeOf(err))

	_, err = w.hub.Linked(window, principal, LinkedRequest{Target: w.pod("web-0"), Roots: []resourcev2.ResourceReference{*w.pod("web-1").Reference}, Types: types})
	require.Error(t, err)
	assert.Equal(t, "INVALID_REQUEST", codeOf(err), "a request names its roots or one resource, and not both")
}

func TestARootThatTheHostRefusesIsNeverSentToTheHistoryAndIsAnsweredAsOneThatWasNeverRecorded(t *testing.T) {
	w := newAnchorWorld(t, true)
	w.hub.admit = func(_ context.Context, _ string, location access.Location) error {
		if location.Reference.Address.ID == "web-0" {
			return errors.New("the host refuses this resource")
		}
		return nil
	}
	var asked []graphhistory.LinkedQuery
	w.hub.reader = &liar{Reader: w.reader, linked: func(q graphhistory.LinkedQuery) (graphhistory.LinkedResult, error) {
		asked = append(asked, q)
		return w.reader.Linked(context.Background(), q)
	}}
	window, principal := admittedAs(t, w.page, OperationLinked)
	roots := []resourcev2.ResourceReference{*w.pod("web-0").Reference, *w.pod("web-1").Reference, *w.pod("nothing").Reference}

	linked, err := w.hub.Linked(window, principal, LinkedRequest{Target: w.kubernetes(), Roots: roots, Types: []string{"pods"}})

	require.NoError(t, err)
	require.Len(t, linked.Roots, 3)
	require.Len(t, asked, 1)
	assert.Equal(t, []graphhistory.Ref{podRef(w.env, "web-1")}, asked[0].Roots, "neither a refused nor a missing named object spends scan capacity")
	assert.True(t, linked.Roots[1].Found)
	assert.Equal(t, shape(t, linked.Roots[2], nil), shape(t, linked.Roots[0], nil), "refused and never recorded are told alike")
	assert.False(t, linked.Roots[0].Found)
	assert.Equal(t, Count{N: 0, AtLeast: false}, linked.Roots[0].Count)

	// An anchor that the host refuses is refused as an anchor that was never recorded is, before the history is asked anything.
	anchored := newAnchorWorld(t, true)
	anchored.hub.admit = func(_ context.Context, _ string, location access.Location) error {
		if location.Reference.Address.ID == "web-0" {
			return errors.New("the host refuses this resource")
		}
		return nil
	}
	_, refused := anchored.linkedAs(anchored.ui("acme"), LinkedRequest{Target: anchored.pod("web-0"), Types: []string{"gadgets"}})
	require.Error(t, refused)
	assert.Equal(t, "NOT_FOUND", codeOf(refused))
	assert.Zero(t, anchored.reader.readCount())
	absent := newAnchorWorld(t, true)
	_, missing := absent.linkedAs(absent.ui("acme"), LinkedRequest{Target: absent.pod("nothing"), Types: []string{"gadgets"}})
	require.Error(t, missing)
	assert.Equal(t, missing.Error(), refused.Error(), "an anchor that the host refuses and one that was never recorded are told alike")
}

func TestAnAnchoredLinkedReadSaysWhichOfTheCallersOwnConnectionsWereNotRead(t *testing.T) {
	w := newAnchorWorld(t, true)
	w.sources.set(access.Key{Plugin: "acme", Connection: "a1"}, access.ErrNotConnected)

	linked, err := w.linkedAs(w.ui("acme"), LinkedRequest{Target: w.pod("web-0"), Types: []string{"gadgets", "pods"}})

	require.NoError(t, err)
	assert.True(t, linked.Roots[0].Found)
	assert.Empty(t, linked.Roots[0].Nodes, "none of what its plugin could not be read of, and none of the anchor's population")
	assert.Equal(t, Count{N: 0, AtLeast: false}, linked.Roots[0].Count)
	assert.Equal(t, []Skipped{{Plugin: "acme", Connection: "a1", Reason: SkipNotConnected}}, linked.Coverage.Skipped, "the connection of the anchor is never said to be skipped: it was read")
}

func TestAnAnchoredLinkedReadIsNeverWalkedLiveAndComputesTheReachBeforeItAsksTheHistory(t *testing.T) {
	w := newAnchorWorld(t, true)
	w.gate.set(func(g *scriptedGate) { g.disabled = true })

	_, err := w.linkedAs(w.ui("acme"), LinkedRequest{Target: w.pod("web-0"), Types: []string{"gadgets"}})

	require.Error(t, err)
	assert.Equal(t, "UNAVAILABLE", codeOf(err))
	assert.NotContains(t, err.Error(), "k1")
	assert.Zero(t, w.live.asked())

	for name, failure := range map[string]error{
		"a connection that is not open":                      access.ErrNotConnected,
		"a connection whose catalog cannot be read just now": errors.New("the plugin did not answer"),
	} {
		down := newAnchorWorld(t, true)
		down.sources.set(access.Key{Plugin: "kubernetes", Connection: "k1"}, failure)

		_, err = down.linkedAs(down.ui("acme"), LinkedRequest{Target: down.pod("web-0"), Types: []string{"gadgets"}})

		require.Error(t, err, name)
		assert.Equal(t, "UNAVAILABLE", codeOf(err), name)
		assert.Zero(t, down.reader.readCount(), "%s: the history is asked for no resource", name)
	}
}

func TestAnAnchoredNeighbourhoodHoldsNoCountsBecauseTheyWouldCountWhatTheCallerMayNotRead(t *testing.T) {
	for _, extras := range []bool{false, true} {
		w := newAnchorWorld(t, extras)

		hood, err := w.neighbourhood(w.ui("acme"), NeighbourhoodRequest{Target: w.pod("web-0"), Up: 1, Down: 1, Counts: true})

		require.Error(t, err, "extras=%v", extras)
		assert.Equal(t, "INVALID_REQUEST", codeOf(err), "the refusal does not depend on what the rest of the population holds: extras=%v", extras)
		assert.Empty(t, hood.Nodes)
		assert.Empty(t, w.reader.seen(), "the history was not asked for the walk")
		assert.Empty(t, w.admissions())
	}
}

func TestAnchoredLinkedDropsRefusedOwnNeighbourWithoutASeamMark(t *testing.T) {
	read := func(extra bool) Linked {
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
		got, err := w.linkedAs(w.ui("acme"), LinkedRequest{Target: w.pod("web-0"), Types: []string{"gadgets"}, PerRoot: 1})
		require.NoError(t, err)
		return got
	}
	left, right := read(false), read(true)
	assert.Equal(t, shape(t, left, nil), shape(t, right, nil))
	assert.Equal(t, []string{"gadget-1"}, listedNames(right.Roots[0]))
	assert.Equal(t, Count{N: 1, AtLeast: true}, right.Roots[0].Count)
	assert.False(t, right.Truncation.Truncated)
}

func TestEveryResourceOfALinkedListIsAdmittedBeforeTheListIsCutOrCounted(t *testing.T) {
	w := newAnchorWorld(t, true)
	w.linkSecondGadget()

	linked, err := w.linkedAs(w.ui("acme"), LinkedRequest{Target: w.pod("web-0"), Types: []string{"gadgets"}, PerRoot: 1})

	require.NoError(t, err)
	assert.Equal(t, []string{"gadget-1"}, listedNames(linked.Roots[0]))
	assert.Equal(t, Count{N: 2, AtLeast: false}, linked.Roots[0].Count)
	assert.ElementsMatch(t, []string{"web-0", "gadget-1", "gadget-2"}, w.admissions(), "the count includes both admitted neighbours")
}
