package graphquery

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/link/linktest"
)

// The cap on a reference, the snapshot and the admission of a linked read that follows links: what it lists and counts is what a neighbourhood shows of the same root, or says that it is less sure.

const (
	otherKey = "serial-other"
	vaultEnv = "vault"
)

// holderOf is a resource of the plugin globex that holds a serial: recorded in the environment globexEnv, or live only in annexEnv.
func holderOf(typ, name, serial string, live, refused bool) linktest.Resource {
	environment := globexEnv
	if live {
		environment = annexEnv
	}
	far := widget(name, name, live, refused)
	far.Type, far.Environment, far.Keys = typ, environment, []linktest.Key{keyOf(serialKind, serial, "")}
	return far
}

func holders(count int, prefix string, live, refused bool) []linktest.Resource {
	out := make([]linktest.Resource, count)
	for i := range out {
		out[i] = holderOf("widgets", fmt.Sprintf("%s%02d", prefix, i), sharedKey, live, refused)
	}
	return out
}

func (w *hubWorld) widgetSource(environment, typ string) graphextract.KeySource {
	return graphextract.KeySource{Plugin: "globex", Connection: "c-" + environment, Type: typ, Session: 1, Polled: false}
}

// comparableRows is an answer without what two worlds, or two reads, name afresh: the handles and the instants.
func comparableRows(t *testing.T, got Linked) string {
	t.Helper()
	for i := range got.Roots {
		for k := range got.Roots[i].Nodes {
			got.Roots[i].Nodes[k].Resource.Handle = ""
		}
		for k := range got.Roots[i].Edges {
			got.Roots[i].Edges[k].From, got.Roots[i].Edges[k].To = "", ""
		}
	}
	got.Settled, got.Coverage.HistoryStart = "", ""
	text, err := json.Marshal(got)
	require.NoError(t, err)
	return string(text)
}

func TestARecordedHolderThatAdmissionRefusesTakesNoPlaceOfTheCap(t *testing.T) {
	without := append([]linktest.Resource{gadget(), holderOf("widgets", "live", sharedKey, true, false)}, holders(7, "r", false, false)...)
	with := append(slices.Clone(without), holderOf("widgets", "a-refused", sharedKey, false, true))

	got := serialWorld(t, nil, with...).windowLinked(LinkedRequest{}, "gadget")

	assert.Contains(t, listedNames(got.Roots[0]), "live")
	assert.Equal(t, Count{N: graphhistory.MaxLinksPerReference, AtLeast: false}, got.Roots[0].Count)
	assert.Equal(t, comparableRows(t, serialWorld(t, nil, without...).windowLinked(LinkedRequest{}, "gadget")), comparableRows(t, got),
		"a holder that is refused changes nothing: rows, order, counts, truncation or coverage")
}

func TestTheHoldersOfATypeThatWasNotAskedForTakeTheirPlacesOfTheCap(t *testing.T) {
	resources := []linktest.Resource{gadget(), holderOf("widgets", "live", sharedKey, true, false)}
	for i := range graphhistory.MaxLinksPerReference {
		resources = append(resources, holderOf("gizmos", fmt.Sprintf("g%02d", i), sharedKey, false, false))
	}

	got := serialWorld(t, nil, resources...).windowLinked(LinkedRequest{}, "gadget")

	assert.Empty(t, listedNames(got.Roots[0]), "the recorded holders fill the cap, whatever their type")
	assert.Equal(t, Count{N: 0, AtLeast: false}, got.Roots[0].Count)
	assert.Contains(t, got.Truncation.Causes, CauseFanOut, "a live holder of an asked type was left out")
}

// A recorded type the index does not know all of can hold the value: how many places of the cap are taken is then not known, and a count that a live end is added to is a lower bound.
func TestACountWithALiveEndIsALowerBoundWhileTheIndexDoesNotKnowEveryHolder(t *testing.T) {
	doodad := holderOf("doodads", "cold", sharedKey, false, false)
	w := serialWorld(t, nil, gadget(), holderOf("widgets", "recorded", sharedKey, false, false), holderOf("widgets", "live", sharedKey, true, false), doodad)
	source := w.widgetSource(globexEnv, "doodads")
	w.src.Forget(source)
	w.src.Follow(source)

	got := w.windowLinked(LinkedRequest{}, "gadget")

	assert.Equal(t, []string{"recorded", "live"}, listedNames(got.Roots[0]))
	assert.Equal(t, Count{N: 2, AtLeast: true}, got.Roots[0].Count)
	assert.Contains(t, got.Truncation.Causes, CauseScan)
}

func TestALinkedReadSaysThatTheCapLeftOutLiveHolders(t *testing.T) {
	cut := serialWorld(t, nil, append([]linktest.Resource{gadget()}, holders(12, "l", true, false)...)...).windowLinked(LinkedRequest{}, "gadget")
	assert.Equal(t, Count{N: graphhistory.MaxLinksPerReference, AtLeast: false}, cut.Roots[0].Count)
	assert.Equal(t, Truncation{Truncated: true, Causes: []Cause{CauseFanOut}}, cut.Truncation)

	resources := append([]linktest.Resource{gadget()}, holders(graphhistory.MaxLinksPerReference, "l", true, false)...)
	refused := serialWorld(t, nil, append(resources, holders(4, "no", true, true)...)...).windowLinked(LinkedRequest{}, "gadget")
	assert.False(t, refused.Truncation.Truncated, "holders that are refused leave no mark")
}

// The history's snapshot is pinned before the keys of the roots are read: a root that was replaced meanwhile is not joined by the keys of the object that replaced it.
func TestARootReplacedAfterTheHistoryReadItIsNotJoinedByTheKeysOfItsReplacement(t *testing.T) {
	w := serialWorld(t, nil, gadget(), holderOf("widgets", "recorded", sharedKey, false, false), holderOf("widgets", "live", sharedKey, true, false),
		holderOf("widgets", "of-the-replacement", otherKey, true, false))
	replaced := []graphhistory.Key{{Kind: serialKind, Value: otherKey, Relationship: "uses"}}
	population := graphhistory.Population{Environment: w.envs[acmeEnv], Type: "gadgets", Scope: ""}
	// The gadget is an object the history knows by an incarnation.
	require.NoError(t, w.ref.Update(population, []graphhistory.Upsert{{Name: "gadget-1", Incarnation: "uid-1", Keys: w.keysOf(&w.resources[0])}}, nil))
	w.hub.reader = &liar{Reader: w.ref, linked: func(query graphhistory.LinkedQuery) (graphhistory.LinkedResult, error) {
		out, err := w.ref.Linked(t.Context(), query)
		w.ref.Advance(time.Second)
		require.NoError(t, w.ref.Update(population, []graphhistory.Upsert{{Name: "gadget-1", Incarnation: "uid-2", Keys: replaced}}, nil))
		w.src.Update(graphextract.KeySource{Plugin: "acme", Connection: "c-" + acmeEnv, Type: "gadgets", Session: 1, Polled: false}, "",
			[]graphextract.KeyMember{{Scope: "", Name: "gadget-1", Keys: replaced}}, nil)
		return out, err
	}}

	got := w.windowLinked(LinkedRequest{}, "gadget")

	assert.Equal(t, []string{"recorded"}, listedNames(got.Roots[0]))
	assert.Equal(t, Count{N: 1, AtLeast: true}, got.Roots[0].Count)
}

// The keys that a live walk read of a root are its keys, none included: the index is not asked for those it held before.
func TestALiveRootWhoseKeysAreGoneIsJoinedByNone(t *testing.T) {
	root := gadget()
	root.Live = true
	w := serialWorld(t, nil, root, holderOf("widgets", "live", sharedKey, true, false))
	w.resources[0].Keys = nil

	got := w.windowLinked(LinkedRequest{}, "gadget")

	assert.Empty(t, listedNames(got.Roots[0]))
	assert.Equal(t, Count{N: 0, AtLeast: false}, got.Roots[0].Count)
}

// warmingSource finishes a listing when the coverage of the answer asks what the index knows, as a listing that ends while a read is under way does.
type warmingSource struct {
	*worldSource
	warm func()
}

func (s *warmingSource) Indexing(plugin, connection string, person bool) LinkIndexing {
	s.warm()
	return s.worldSource.Indexing(plugin, connection, person)
}

func TestALinkedReadSaysWhatTheIndexDidNotKnowWhenItJoined(t *testing.T) {
	w := serialWorld(t, nil, gadget(), holderOf("widgets", "live", sharedKey, true, false))
	source := w.widgetSource(annexEnv, "widgets")
	w.src.Forget(source)
	w.src.Follow(source)
	w.src.Begin(source, "")
	w.src.Part(source, "", []graphextract.KeyMember{{Scope: "", Name: "live", Keys: []graphhistory.Key{{Kind: serialKind, Value: sharedKey, Relationship: ""}}}})
	w.hub.links = &warmingSource{worldSource: w.src, warm: func() { w.src.End(source, "", true, time.Unix(2, 0)) }}

	got := w.windowLinked(LinkedRequest{}, "gadget")

	assert.Empty(t, listedNames(got.Roots[0]))
	require.Len(t, got.Coverage.Indexing, 1, "an exact zero with complete coverage would say that nothing holds the serial")
	assert.Equal(t, IndexListing, got.Coverage.Indexing[0].State)
}

// The roots are admitted with the call's own context, as the root of a neighbourhood is: the bound on how long a connection may take that a link reaches is not one on the resource that was asked about.
func TestTheRootsOfALinkedReadThatFollowsLinksAreNotAdmittedUnderTheBoundOfALink(t *testing.T) {
	w := serialWorld(t, nil, gadget(), secondGadget(), holderOf("widgets", "live", sharedKey, true, false))
	bounded := map[string]bool{}
	w.hub.admit = func(ctx context.Context, operation string, location access.Location) error {
		if location.Reference.Address.Type == "gadgets" {
			_, deadline := ctx.Deadline()
			bounded[location.Reference.Address.ID] = deadline
		}
		return w.admit(ctx, operation, location)
	}

	got := w.windowLinked(LinkedRequest{}, "gadget", "gadget-two")

	assert.True(t, got.Roots[0].Found && got.Roots[1].Found)
	assert.Equal(t, map[string]bool{"gadget-1": false, secondName: false}, bounded)
}

func TestALiveLinkedReadListsARecordedHolderOfAPopulationTheCallerDoesNotReadWhole(t *testing.T) {
	root := gadget()
	root.Live = true
	w := serialWorld(t, nil, root, holderOf("widgets", "recorded", sharedKey, false, false))
	w.hub.wholePopulation = func(_ context.Context, _ string, location access.Location) bool {
		return location.Route.Connection != "c-"+globexEnv
	}
	around, err := w.read(invocation.NewScope(invocation.KindWindow), "gadget", NeighbourhoodRequest{Up: 1, Down: 1})
	require.NoError(t, err)
	require.Len(t, around.Nodes, 2, "a neighbourhood shows it, or what is below proves nothing")

	got := w.windowLinked(LinkedRequest{}, "gadget")

	assert.Equal(t, []string{"recorded"}, listedNames(got.Roots[0]))
	assert.Equal(t, Count{N: 1, AtLeast: false}, got.Roots[0].Count)
}

func TestALiveLinkedReadAsksTheWalkForTheRowsItListsAndCountsAResourceOnce(t *testing.T) {
	root := gadget()
	root.Live = true
	keyed := linktest.Resource{ID: "keyed", Plugin: "acme", Environment: acmeEnv, Type: "widgets", Name: "keyed", Keys: []linktest.Key{keyOf(serialKind, sharedKey, "")}, Live: true}
	plain := linktest.Resource{ID: "plain", Plugin: "acme", Environment: acmeEnv, Type: "widgets", Name: "plain", Live: true}
	w := serialWorld(t, nil, root, keyed, plain)
	asked := &LiveRequest{}
	w.hub.live = worldLive{w: w, declared: map[string][]string{"gadget": {"plain", "keyed"}}, asked: asked}

	got := w.windowLinked(LinkedRequest{PerRoot: 1}, "gadget")

	assert.Equal(t, 1, asked.MaxNodes, "the rows past the list are not projected or charged")
	assert.Equal(t, []string{"plain"}, listedNames(got.Roots[0]))
	assert.Equal(t, Count{N: 2, AtLeast: false}, got.Roots[0].Count, "the one that is declared and joined is counted once")
}

// The history's answer is checked whole, past what the list keeps of it.
func TestALinkedReadRefusesAHistoryThatBreaksARuleOfAnyPairItReturns(t *testing.T) {
	for name, spoil := range map[string]func(*graphhistory.LinkedRoot){
		"a label on a link of keys":     func(root *graphhistory.LinkedRoot) { root.Links[1].Label = "h1:" + sharedKey },
		"attributes on a link of keys":  func(root *graphhistory.LinkedRoot) { root.Links[1].Attributes = json.RawMessage(`{"port":1}`) },
		"a depth past the first hop":    func(root *graphhistory.LinkedRoot) { root.Nodes[1].Depth = 22 },
		"a depth against the sense":     func(root *graphhistory.LinkedRoot) { root.Nodes[1].Depth = -1 },
		"a state that is none":          func(root *graphhistory.LinkedRoot) { root.Nodes[1].State = "gone" },
		"a second link that joins none": func(root *graphhistory.LinkedRoot) { root.Links[1].Source = root.Nodes[0].Ref },
		"one resource listed twice":     func(root *graphhistory.LinkedRoot) { root.Nodes[1], root.Links[1] = root.Nodes[0], root.Links[0] },
		"a second link of no rule":      func(root *graphhistory.LinkedRoot) { root.Links[1].Via.Rule = "no such rule" },
	} {
		t.Run(name, func(t *testing.T) {
			w := serialWorld(t, nil, gadget(), holderOf("widgets", "a", sharedKey, false, false), holderOf("widgets", "b", sharedKey, false, false))
			w.hub.reader = &liar{Reader: w.ref, linked: func(query graphhistory.LinkedQuery) (graphhistory.LinkedResult, error) {
				out, err := w.ref.Linked(t.Context(), query)
				if err == nil && len(out.Roots[0].Links) == 2 {
					spoil(&out.Roots[0])
				}
				return out, err
			}}

			got, err := w.linkedRead(invocation.NewScope(invocation.KindWindow), LinkedRequest{PerRoot: 1}, "gadget")

			require.Error(t, err)
			assert.Equal(t, internalFault, codeOf(err))
			assert.Empty(t, got.Roots)
		})
	}
}

func TestALinkedReadOfAPastInstantJoinsNoLiveEnd(t *testing.T) {
	w := serialWorld(t, nil, gadget(), holderOf("widgets", "recorded", sharedKey, false, false), holderOf("widgets", "live", sharedKey, true, false))
	at := w.windowLinked(LinkedRequest{}, "gadget").Settled
	require.NotEmpty(t, at)
	w.ref.Advance(time.Second)

	got := w.windowLinked(LinkedRequest{At: at}, "gadget")

	assert.Equal(t, []string{"recorded"}, listedNames(got.Roots[0]))
	assert.Equal(t, Count{N: 1, AtLeast: false}, got.Roots[0].Count)
	assert.Contains(t, got.Coverage.Left, LeftOut{Plugin: "globex", Connection: "c-" + annexEnv, Type: "widgets"})
}

func TestTheRootsOfALinkedReadShareOneBoundOnWhatTheyLookAtInTheIndex(t *testing.T) {
	w := serialWorld(t, nil, append([]linktest.Resource{gadget(), secondGadget()}, holders(3, "l", true, false)...)...)
	// The hits of the value of the serial: the two gadgets that refer to it and the three holders.
	w.hub.linkedScan = 5

	got := w.windowLinked(LinkedRequest{}, "gadget", "gadget-two")

	assert.Equal(t, Count{N: 3, AtLeast: false}, got.Roots[0].Count)
	assert.Equal(t, Count{N: 0, AtLeast: true}, got.Roots[1].Count)
	assert.Contains(t, got.Truncation.Causes, CauseScan)
}

// smallEstate is a small estate: gadgets that refer to a serial, and holders of it and of another, recorded and live only, readable, refused and hidden, of a type that is asked for and of one that
// is not.
func smallEstate(random *rand.Rand) ([]linktest.Resource, []string) {
	root := gadget()
	root.Live = random.IntN(4) == 0
	resources := []linktest.Resource{root}
	roots := []string{"gadget"}
	if random.IntN(2) == 0 {
		second := secondGadget()
		second.Live = root.Live
		resources, roots = append(resources, second), append(roots, "gadget-two")
	}
	for i := range random.IntN(16) {
		typ, serial := "widgets", sharedKey
		if random.IntN(4) == 0 {
			typ = "gizmos"
		}
		if random.IntN(6) == 0 {
			serial = otherKey
		}
		far := holderOf(typ, fmt.Sprintf("h%02d", i), serial, random.IntN(3) == 0, random.IntN(6) == 0)
		if random.IntN(8) == 0 {
			far.Environment = vaultEnv
		}
		resources = append(resources, far)
	}
	return resources, roots
}

// What a linked read lists and counts for a root is what a neighbourhood of one hop shows of it, of the types asked, over estates of recorded and live ends that the caller reads, is refused and
// cannot see. What differs is named in DECISIONS.md, and none of it is in these estates: their index knows every holder.
func TestALinkedReadShowsOfEachRootWhatANeighbourhoodShowsOfIt(t *testing.T) {
	const estates = 300
	for seed := range uint64(estates) {
		random := rand.New(rand.NewPCG(seed, 7))
		resources, roots := smallEstate(random)
		w := serialWorld(t, nil, resources...)
		scope := invocation.NewScope(invocation.KindWindow)
		read := func(operation string) (invocation.Principal, context.Context) {
			return w.callerWithout(operation, scope, w.byID("gadget"), vaultEnv)
		}
		principal, ctx := read(OperationLinked)
		linked, err := w.hub.Linked(ctx, principal, w.linkedRequest(LinkedRequest{PerRoot: MaxLinkedPerRoot}, roots...))
		require.NoError(t, err, "seed %d", seed)

		cut := false
		for i, id := range roots {
			principal, ctx = read(OperationNeighbourhood)
			around, readErr := w.hub.Neighbourhood(ctx, principal, NeighbourhoodRequest{Target: w.target(w.byID(id)), Up: 1, Down: 1})
			require.NoError(t, readErr, "seed %d, %s", seed, id)
			want := []string{}
			for k := range around.Nodes {
				if node := &around.Nodes[k]; node.Depth != 0 && node.Stub == nil && node.Resource.Reference.Address.Type == "widgets" {
					want = append(want, node.Resource.Reference.Address.ID)
				}
			}
			got := listedNames(linked.Roots[i])
			assert.ElementsMatch(t, want, got, "seed %d, %s", seed, id)
			assert.Equal(t, Count{N: len(want), AtLeast: false}, linked.Roots[i].Count, "seed %d, %s", seed, id)
			cut = cut || slices.Contains(around.Truncation.Causes, CauseFanOut)
		}
		if slices.Contains(linked.Truncation.Causes, CauseFanOut) {
			assert.True(t, cut, "seed %d: a linked read marks a cut that a neighbourhood does not", seed)
		}
		if t.Failed() {
			t.Fatalf("seed %d: %+v", seed, resources)
		}
	}
}
