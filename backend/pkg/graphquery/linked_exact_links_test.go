package graphquery

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdklink "github.com/omniviewdev/plugin-sdk/pkg/link"
	"github.com/omniviewdev/plugin-sdk/pkg/link/linktest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A count of a linked read that follows links is a lower bound unless the hub can prove it exact.

// cold makes the index forget what it listed of a type of a connection of globex: the type is followed, and not listed.
func (w *hubWorld) cold(environment, typ string) {
	source := w.widgetSource(environment, typ)
	w.src.Forget(source)
	w.src.Follow(source)
}

// pending makes a connection say that it plans a type that it does not observe yet, as at start-up.
func (w *hubWorld) pending(key access.Key, typ string) {
	sources := slices.Clone(w.sources)
	for i := range sources {
		if sources[i].Key == key {
			sources[i].Observed = slices.DeleteFunc(slices.Clone(sources[i].Observed), func(one access.Observed) bool { return one.Type == typ })
			sources[i].Unobserved = append(slices.Clone(sources[i].Unobserved), access.Unobserved{Type: typ, Reason: access.Pending})
		}
	}
	w.see(sources)
	for i := range w.src.bearing {
		one := &w.src.bearing[i]
		if (access.Key{Plugin: one.Plugin, Connection: one.Connection}) == key && !slices.Contains(one.Types, typ) {
			one.Types = append(slices.Clone(one.Types), typ)
		}
	}
}

func globexKey() access.Key { return access.Key{Plugin: "globex", Connection: "c-" + globexEnv} }

// see gives the hub other sources for what the connections of the world observe.
func (w *hubWorld) see(sources []accesstest.Connection) {
	w.sources = sources
	policy := []access.Option{bothAgents()}
	if len(w.hostTypes) > 0 {
		policy = append(policy, access.WithHost(accesstest.Hosted(w.hostEnv, w.hostTypes...)))
	}
	w.hub.policy = linkPolicy(accesstest.NewSources(sources...), policy...)
}

// selected makes a connection observe a type in the scopes named and no other.
func (w *hubWorld) selected(key access.Key, typ string, scopes ...string) {
	sources := slices.Clone(w.sources)
	for i := range sources {
		if sources[i].Key == key {
			sources[i].Observed = slices.Clone(sources[i].Observed)
			for j := range sources[i].Observed {
				if sources[i].Observed[j].Type == typ {
					sources[i].Observed[j].Scopes = scopes
				}
			}
		}
	}
	w.see(sources)
}

// gizmos are holders of the serial of a type that no read here asks for.
func gizmos(count int, live bool) []linktest.Resource {
	out := make([]linktest.Resource, count)
	for i := range out {
		out[i] = holderOf("gizmos", fmt.Sprintf("g%02d", i), sharedKey, live, false)
	}
	return out
}

func TestACountThatCannotBeProvedExactIsALowerBound(t *testing.T) {
	recorded := holderOf("widgets", "recorded", sharedKey, false, false)
	scoped := recorded
	scoped.Scope = "s1"
	for name, tc := range map[string]struct {
		resources []linktest.Resource
		broken    func(*hubWorld)
		types     []string
		want      Count
	}{
		"the root's own type is not listed whole": {
			[]linktest.Resource{gadget(), recorded},
			func(w *hubWorld) {
				source := graphextract.KeySource{Plugin: "acme", Connection: "c-" + acmeEnv, Type: "gadgets", Session: 1, Polled: false}
				w.src.Forget(source)
				w.src.Follow(source)
			},
			nil, Count{N: 1, AtLeast: true},
		},
		"a type asked for is pending in a connection of the reach": {
			[]linktest.Resource{gadget(), recorded},
			func(w *hubWorld) { w.pending(globexKey(), "groups") },
			[]string{"widgets", "groups"}, Count{N: 1, AtLeast: true},
		},
		"a type that is recorded in some of its scopes only": {
			[]linktest.Resource{gadget(), scoped},
			func(w *hubWorld) { w.selected(globexKey(), "widgets", scopeKeyOf("s1")) },
			nil, Count{N: 1, AtLeast: true},
		},
		"a connection the host has no plan of": {
			[]linktest.Resource{gadget(), recorded},
			func(w *hubWorld) {
				w.src.bearing = append(w.src.bearing, KeyBearing{Plugin: "globex", Connection: "c-later", Planned: true, Types: []string{"widgets"}})
				w.src.unplanned[access.Key{Plugin: "globex", Connection: "c-later"}] = true
			},
			nil, Count{N: 1, AtLeast: true},
		},
		"a bearing type that nothing observes or follows": {
			[]linktest.Resource{gadget(), recorded},
			func(w *hubWorld) {
				w.src.bearing = append(w.src.bearing, KeyBearing{Plugin: "globex", Connection: "c-later", Planned: true, Types: []string{"widgets"}})
			},
			nil, Count{N: 1, AtLeast: true},
		},
		"holders of a type that was not asked for fill the cap": {
			append(gizmos(graphhistory.MaxLinksPerReference, false), gadget(), recorded), nil, nil, Count{N: 0, AtLeast: true},
		},
		"as many recorded holders as the cap": {
			append([]linktest.Resource{gadget()}, holders(20, "r", false, false)...), nil, nil, Count{N: graphhistory.MaxLinksPerReference, AtLeast: true},
		},
		"fewer recorded holders than the cap": {
			append([]linktest.Resource{gadget()}, holders(graphhistory.MaxLinksPerReference-1, "r", false, false)...), nil, nil, Count{N: graphhistory.MaxLinksPerReference - 1, AtLeast: false},
		},
		"a refused holder at the history's cap, which is told of as nothing": {
			append([]linktest.Resource{gadget(), holderOf("widgets", "a-refused", sharedKey, false, true)}, holders(graphhistory.MaxLinksPerReference-1, "r", false, false)...),
			nil, nil, Count{N: graphhistory.MaxLinksPerReference - 1, AtLeast: false},
		},
		"the hub cut live holders of a type that was not asked for": {
			append(gizmos(10, true), gadget(), recorded), nil, nil, Count{N: 1, AtLeast: true},
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := serialWorld(t, nil, tc.resources...)
			if tc.broken != nil {
				tc.broken(w)
			}

			got := w.windowLinked(LinkedRequest{Types: tc.types}, "gadget")

			assert.Equal(t, tc.want, got.Roots[0].Count)
		})
	}
}

func TestACountOfAResourceTheHostRecordsOfItselfIsALowerBound(t *testing.T) {
	root := gadget()
	root.ID, root.Name, root.Plugin, root.Environment = "hosted", "hosted-1", access.HostPlugin, "of-the-host"
	w := serialWorld(t, nil, root, holderOf("widgets", "recorded", sharedKey, false, false))

	got := w.windowLinked(LinkedRequest{}, "hosted")

	assert.Equal(t, []string{"recorded"}, listedNames(got.Roots[0]))
	assert.Equal(t, Count{N: 1, AtLeast: true}, got.Roots[0].Count, "the index does not hold what the host records of itself")
}

func TestAPendingTypeOfTheReachIsNamedInTheCoverage(t *testing.T) {
	w := serialWorld(t, nil, gadget(), holderOf("widgets", "recorded", sharedKey, false, false))
	w.pending(globexKey(), "groups")
	w.src.bearing = append(w.src.bearing, KeyBearing{Plugin: "globex", Connection: "c-later", Planned: false, Types: nil})
	w.src.unplanned[access.Key{Plugin: "globex", Connection: "c-later"}] = true

	got := w.windowLinked(LinkedRequest{Types: []string{"widgets", "groups"}}, "gadget")

	assert.True(t, got.Coverage.Partial)
	assert.Contains(t, got.Coverage.Unobserved, Population{Connection: "c-" + globexEnv, Type: "groups", Scope: ""})
	assert.Contains(t, got.Coverage.Skipped, Skipped{Plugin: "globex", Connection: "c-later", Reason: SkipNotObserved})
}

func TestALiveRootCountsALowerBoundUnlessEveryTypeInReachIsReadWholeAndNothingIsCut(t *testing.T) {
	root := gadget()
	root.Live = true
	cut := serialWorld(t, nil, append([]linktest.Resource{root}, holders(9, "l", true, false)...)...)
	assert.Equal(t, Count{N: graphhistory.MaxLinksPerReference, AtLeast: true}, cut.windowLinked(LinkedRequest{}, "gadget").Roots[0].Count, "the hub cut a holder")

	whole := serialWorld(t, nil, root, holderOf("widgets", "live", sharedKey, true, false))
	assert.Equal(t, Count{N: 1, AtLeast: false}, whole.windowLinked(LinkedRequest{}, "gadget").Roots[0].Count)

	// The holders of a recorded type are read from the index too for a live root.
	w := serialWorld(t, nil, root, holderOf("widgets", "recorded", sharedKey, false, false), holderOf("gizmos", "cold", otherKey, false, false))
	w.cold(globexEnv, "gizmos")
	assert.Equal(t, Count{N: 1, AtLeast: true}, w.windowLinked(LinkedRequest{}, "gadget").Roots[0].Count, "a type in reach that is not read whole")
}

// Two roots hold one value of each kind of a pair, or hold one and only refer to the other: the second is linked by the pair to nothing, whichever is asked first.
func TestTheEndsOfAPairAreSharedByTheRootsThatHoldTheSameValues(t *testing.T) {
	pair := linktest.Rule{Name: "matches", Join: linktest.RulePair, Kind: serialKind, With: hostKind, Relationship: "same_resource", Sense: linktest.SenseSymmetric, Strength: sdklink.Strong}
	holds := gadget()
	holds.Keys = []linktest.Key{keyOf(serialKind, sharedKey, ""), keyOf(hostKind, "h", "")}
	refers := secondGadget()
	refers.Keys = []linktest.Key{keyOf(serialKind, sharedKey, ""), keyOf(hostKind, "h", "uses")}
	far := holderOf("widgets", "far", sharedKey, true, false)
	far.Keys = []linktest.Key{keyOf(serialKind, sharedKey, ""), keyOf(hostKind, "h", "")}
	w := newHubWorld(t, []linktest.Rule{pair}, nil, []linktest.Resource{holds, refers, far}, 1, bothAgents())
	w.wholly()

	for _, order := range [][]string{{"gadget", "gadget-two"}, {"gadget-two", "gadget"}} {
		got := w.windowLinked(LinkedRequest{}, order...)
		for i, id := range order {
			want := []string{}
			if id == "gadget" {
				want = []string{"far"}
			}
			assert.Equal(t, want, listedNames(got.Roots[i]), "%s of %v", id, order)
		}
	}
}

// A root that is replaced between the check of its name and the history's read, or right after the changes were read, is not joined by the keys of the object that replaced it.
func TestARootReplacedWhileItIsReadIsNotJoinedByTheKeysOfItsReplacement(t *testing.T) {
	for name, replaceAt := range map[string]func(w *hubWorld, t *testing.T, replace func()) *liar{
		"between the check of its name and the history's read": func(w *hubWorld, t *testing.T, replace func()) *liar {
			return &liar{Reader: w.ref, linked: func(query graphhistory.LinkedQuery) (graphhistory.LinkedResult, error) {
				replace()
				return w.ref.Linked(t.Context(), query)
			}}
		},
		"after the changes were read": func(w *hubWorld, t *testing.T, replace func()) *liar {
			return &liar{Reader: w.ref, populationChanges: func(query graphhistory.PopulationChangesQuery) (graphhistory.ChangesResult, error) {
				out, err := w.ref.PopulationChanges(t.Context(), query)
				replace()
				return out, err
			}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := serialWorld(t, nil, gadget(), holderOf("widgets", "recorded", sharedKey, false, false), holderOf("widgets", "of-the-replacement", otherKey, true, false))
			population := graphhistory.Population{Environment: w.envs[acmeEnv], Type: "gadgets", Scope: ""}
			require.NoError(t, w.ref.Update(population, []graphhistory.Upsert{{Name: "gadget-1", Incarnation: "uid-1", Keys: w.keysOf(&w.resources[0])}}, nil))
			replaced := []graphhistory.Key{{Kind: serialKind, Value: otherKey, Relationship: "uses"}}
			done := false
			w.hub.reader = replaceAt(w, t, func() {
				if done {
					return
				}
				done = true
				w.ref.Advance(time.Second)
				require.NoError(t, w.ref.Update(population, []graphhistory.Upsert{{Name: "gadget-1", Incarnation: "uid-2", Keys: replaced}}, nil))
				w.src.Update(graphextract.KeySource{Plugin: "acme", Connection: "c-" + acmeEnv, Type: "gadgets", Session: 1, Polled: false}, "",
					[]graphextract.KeyMember{{Scope: "", Name: "gadget-1", Keys: replaced}}, nil)
			})
			uid := "uid-1"
			reference := *w.target(w.byID("gadget")).Reference
			reference.Incarnation = &uid
			principal, ctx := w.callerFor(OperationLinked, invocation.NewScope(invocation.KindWindow), w.byID("gadget"))

			got, err := w.hub.Linked(ctx, principal, LinkedRequest{Target: w.connectionTarget(w.byID("gadget")), Roots: []resourcev2.ResourceReference{reference}, Types: []string{"widgets"}})

			require.NoError(t, err)
			require.True(t, done)
			assert.NotContains(t, listedNames(got.Roots[0]), "of-the-replacement")
		})
	}
}

// drawnEstate is an estate drawn by chance, with the types of the index that are not listed whole, the connections the host has no plan of, and the types that are pending.
type drawnEstate struct {
	resources []linktest.Resource
	roots     []string
	cold      map[[2]string]bool
	unplanned bool
	pending   bool
}

func drawEstate(random *rand.Rand) drawnEstate {
	root := gadget()
	root.Live = random.IntN(4) == 0
	if !root.Live && random.IntN(8) == 0 {
		root.ID, root.Name, root.Plugin, root.Environment = "hosted", "hosted-1", access.HostPlugin, "of-the-host"
	}
	estate := drawnEstate{resources: []linktest.Resource{root}, roots: []string{root.ID}, cold: map[[2]string]bool{}, unplanned: false, pending: false}
	if root.Plugin != access.HostPlugin && random.IntN(2) == 0 {
		second := secondGadget()
		second.Live = root.Live
		estate.resources, estate.roots = append(estate.resources, second), append(estate.roots, "gadget-two")
	}
	// Some estates hold few holders and some more than the cap, of the types asked and of others.
	most := []int{3, 6, 30}[random.IntN(3)]
	for i := range random.IntN(most + 1) {
		typ, serial := "widgets", sharedKey
		if random.IntN(3) == 0 {
			typ = "gizmos"
		}
		if random.IntN(6) == 0 {
			serial = otherKey
		}
		far := holderOf(typ, fmt.Sprintf("h%02d", i), serial, random.IntN(3) == 0, random.IntN(8) == 0)
		if random.IntN(10) == 0 {
			far.Environment = vaultEnv
		}
		estate.resources = append(estate.resources, far)
	}
	if random.IntN(6) == 0 {
		late := holderOf("widgets", "late", sharedKey, true, false)
		late.Environment = "late"
		estate.resources, estate.unplanned = append(estate.resources, late), true
	}
	for _, environment := range []string{globexEnv, annexEnv} {
		for _, typ := range []string{"widgets", "gizmos"} {
			if random.IntN(12) == 0 {
				estate.cold[[2]string{environment, typ}] = true
			}
		}
	}
	estate.pending = random.IntN(10) == 0
	return estate
}

func (e *drawnEstate) world(t *testing.T) *hubWorld {
	t.Helper()
	w := serialWorld(t, nil, e.resources...)
	for one := range e.cold {
		if slices.ContainsFunc(e.resources, func(r linktest.Resource) bool { return r.Environment == one[0] && r.Type == one[1] }) {
			w.cold(one[0], one[1])
		}
	}
	if e.unplanned {
		w.src.Forget(w.widgetSource("late", "widgets"))
		w.src.unplanned[access.Key{Plugin: "globex", Connection: "c-late"}] = true
	}
	if e.pending && slices.ContainsFunc(e.resources, func(r linktest.Resource) bool { return r.Environment == globexEnv && r.Type == "widgets" && !r.Live }) {
		w.pending(globexKey(), "widgets")
	}
	return w
}

// related is the widgets that hold the serial that the roots refer to and that the caller may read, whatever the hub knows of them.
func (e *drawnEstate) related() map[string]bool {
	related := map[string]bool{}
	for i := range e.resources {
		far := &e.resources[i]
		if far.Type == "widgets" && !far.Outside && far.Environment != vaultEnv && far.Keys[0].Value == sharedKey && far.Keys[0].Relationship == "" {
			related[far.Name] = true
		}
	}
	return related
}

// refusedAtTheCap says whether the history's cap on the serial may have held a holder that admission refuses in the place of one that the caller reads: the one count that can then be exact and
// wrong, since marking it would tell of the refusal.
func (e *drawnEstate) refusedAtTheCap() bool {
	recorded, refused := 0, 0
	for i := range e.resources {
		far := &e.resources[i]
		if far.Plugin == "globex" && !far.Live && far.Environment != vaultEnv && far.Keys[0].Value == sharedKey {
			recorded++
			if far.Outside {
				refused++
			}
		}
	}
	return refused > 0 && recorded > graphhistory.MaxLinksPerReference
}

func TestEveryExactCountOfALinkedReadIsTheWholeTruth(t *testing.T) {
	const estates = 2000
	exact := 0
	for seed := range uint64(estates) {
		estate := drawEstate(rand.New(rand.NewPCG(seed, 11)))
		w := estate.world(t)
		scope := invocation.NewScope(invocation.KindWindow)
		read := func(ids ...string) Linked {
			principal, ctx := w.callerWithout(OperationLinked, scope, w.byID(ids[0]), vaultEnv)
			got, err := w.hub.Linked(ctx, principal, w.linkedRequest(LinkedRequest{PerRoot: MaxLinkedPerRoot}, ids...))
			require.NoError(t, err, "seed %d: %+v", seed, estate)
			return got
		}

		batch := read(estate.roots...)
		related := estate.related()
		for i, id := range estate.roots {
			root := batch.Roots[i]
			for _, name := range listedNames(root) {
				assert.True(t, related[name], "seed %d, %s: %s is not to be listed", seed, id, name)
			}
			assert.LessOrEqual(t, root.Count.N, len(related), "seed %d, %s: a count is of what is related", seed, id)
			if !root.Count.AtLeast {
				assert.NotEqual(t, access.HostPlugin, estate.resources[0].Plugin, "seed %d: the host's own root is never exact", seed)
				if !estate.refusedAtTheCap() {
					exact++
					assert.Equal(t, len(related), root.Count.N, "seed %d, %s: an exact count is the truth", seed, id)
				}
			}
			alone := read(id).Roots[0]
			assert.Equal(t, listedNames(alone), listedNames(root), "seed %d, %s: a root of a batch is listed as alone", seed, id)
			assert.Equal(t, alone.Count, root.Count, "seed %d, %s: a root of a batch is counted as alone", seed, id)
		}
		if t.Failed() {
			t.Fatalf("seed %d: %+v", seed, estate)
		}
	}
	assert.Greater(t, exact, estates/10, "the estates prove counts exact often enough to say something of them")
}
