package resource

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

// movingHost is the application started again and again on one folder, in front of a real SDK controller whose plugin is of one version
// or another.
type movingHost struct {
	svc    *appstate.Service
	ctrl   *controller
	engine *derived.Engine
}

// run starts the application with a plugin that lists natives, after what the last one had to save is saved.
func (m *movingHost) run(t *testing.T, states bool, natives ...types.Connection) {
	t.Helper()
	if m.ctrl != nil {
		m.settled(t)
		require.NoError(t, m.ctrl.OnPluginStop(formerPlugin, defaultMeta()))
	}
	provider, backend := formerProcess(t, states, &natives, new(bool))
	require.NotNil(t, provider)
	m.ctrl, _ = newLastKnownController(t, m.svc)
	m.engine = derived.NewEngine(derived.Options{})
	m.ctrl.SetDerived(m.engine)
	t.Cleanup(m.ctrl.visualDemand.stop)
	m.ctrl.OnPluginInit(formerPlugin, defaultMeta())
	require.NoError(t, m.ctrl.OnPluginStartWithoutAutoConnect(formerPlugin, defaultMeta(), backend))
	ctrl := m.ctrl
	t.Cleanup(func() { _ = ctrl.OnPluginStop(formerPlugin, defaultMeta()) })
	m.list(t)
}

func (m *movingHost) list(t *testing.T) {
	t.Helper()
	_, err := m.ctrl.LoadConnections(testInvocationContext(), formerPlugin)
	require.NoError(t, err)
	m.ctrl.emitConnectionSync(formerPlugin)
	m.settled(t)
}

func (m *movingHost) settled(t *testing.T) {
	t.Helper()
	looks := m.ctrl.identities.looks
	require.Eventually(t, func() bool {
		looks.proposing.Lock()
		defer looks.proposing.Unlock()
		return !looks.saving[formerPlugin]
	}, 10*time.Second, time.Millisecond)
}

func (m *movingHost) set(t *testing.T, id string, look derived.ConnectionLook) {
	t.Helper()
	require.NoError(t, setLook(m.ctrl, testInvocationContext(), formerPlugin, id, look))
}

// chosen is what a person sees chosen for a connection, read twice: as it is drawn and as the editor says it.
func (m *movingHost) chosen(t *testing.T, id string) derived.ConnectionLook {
	t.Helper()
	state, err := m.ctrl.identities.Look(testInvocationContext(), formerPlugin, id, "")
	require.NoError(t, err)
	drawn := m.engine.Visual(derived.ConnectionKeyPrefix + formerPlugin + "/" + id)
	require.NotNil(t, drawn, id)
	require.Equal(t, state.Look.IsZero(), drawn.Auto, id)
	require.Equal(t, state.Look.Icon, drawn.Icon, id)
	return state.Look
}

func starred(tone visuals.Tone) derived.ConnectionLook {
	return derived.ConnectionLook{Icon: "star", Tone: tone}
}

func TestARemovedConnectionThatIsRestoredHasItsDefaultAlsoWhenItMoved(t *testing.T) {
	m := movingHost{svc: appstate.NewTestService(t)}
	m.run(t, true, native("old", "a"))
	m.set(t, "old", starred(visuals.ToneRed))
	m.run(t, true, native("new", "a", "old"))
	require.Equal(t, starred(visuals.ToneRed), m.chosen(t, "new"))

	require.NoError(t, m.ctrl.RemoveConnection(testInvocationContext(), formerPlugin, "new"))
	require.Empty(t, m.ctrl.identities.looks.of(formerPlugin), "nothing is left of a removed connection")
	_, err := m.ctrl.ResetConnectionProfile(testInvocationContext(), formerPlugin, "new")
	require.NoError(t, err)
	m.list(t)
	require.Zero(t, m.chosen(t, "new"))
}

func TestAConnectionThatMovesTwiceHasItsLastLook(t *testing.T) {
	for _, formers := range [][]string{{"m", "z"}, {"z", "m"}} {
		m := movingHost{svc: appstate.NewTestService(t)}
		m.run(t, true, native("z", "a"))
		m.set(t, "z", starred(visuals.ToneBlue))
		m.run(t, true, native("m", "a", "z"))
		m.set(t, "m", starred(visuals.ToneRed))
		m.run(t, true, native("n", "a", formers...))
		require.Equal(t, starred(visuals.ToneRed), m.chosen(t, "n"), formers)
	}
}

func TestARemovedConnectionThatIsRestoredDoesNotTakeTheLookOfAnother(t *testing.T) {
	m := movingHost{svc: appstate.NewTestService(t)}
	m.run(t, true, native("old", "a"), native("new", "b"))
	m.set(t, "old", starred(visuals.ToneRed))
	m.set(t, "new", starred(visuals.ToneBlue))
	m.run(t, true, native("new", "b", "old"))
	require.Equal(t, starred(visuals.ToneBlue), m.chosen(t, "new"))

	require.NoError(t, m.ctrl.RemoveConnection(testInvocationContext(), formerPlugin, "new"))
	_, err := m.ctrl.ResetConnectionProfile(testInvocationContext(), formerPlugin, "new")
	require.NoError(t, err)
	m.list(t)
	require.Zero(t, m.chosen(t, "new"))
}

// Two connections that are listed beside each other are two, whatever one of them was called before: the one that is new has nothing.
func TestAnIDThatAnotherConnectionHasNowStartsAnew(t *testing.T) {
	m := movingHost{svc: appstate.NewTestService(t)}
	m.run(t, true, native("old", "a"))
	m.set(t, "old", starred(visuals.ToneRed))
	m.run(t, true, native("new", "a", "old"))
	m.run(t, true, native("new", "a", "old"), native("old", "b"))
	require.Zero(t, m.chosen(t, "old"))
	m.set(t, "old", starred(visuals.ToneBlue))
	m.set(t, "new", starred(visuals.ToneGreen))
	require.Equal(t, starred(visuals.ToneBlue), m.chosen(t, "old"))
	require.NoError(t, m.ctrl.RemoveConnection(testInvocationContext(), formerPlugin, "new"))
	m.list(t)
	require.Equal(t, starred(visuals.ToneBlue), m.chosen(t, "old"))
}

// Two files, each with a connection that its plugin says was called default before.
func TestTwoConnectionsWithOneFormerIDShareNoLook(t *testing.T) {
	first, second := native("default-1", "a", "default"), native("default-2", "b", "default")
	te := derived.ConnectionLook{Letters: "TE"}
	for name, before := range map[string]func(m *movingHost){
		"nothing was ever listed under it": func(*movingHost) {},
		"the first was listed under it": func(m *movingHost) {
			m.run(t, false, native("default", "a"))
			m.set(t, "default", starred(visuals.TonePink))
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := movingHost{svc: appstate.NewTestService(t)}
			before(&m)
			m.run(t, true, first)
			m.set(t, "default-1", starred(visuals.ToneRed))
			m.run(t, true, second)
			require.Zero(t, m.chosen(t, "default-2"))
			m.set(t, "default-2", te)
			m.run(t, true, first)
			require.Equal(t, starred(visuals.ToneRed), m.chosen(t, "default-1"))
			m.run(t, true, second)
			require.Equal(t, te, m.chosen(t, "default-2"))
			require.NoError(t, m.ctrl.RemoveConnection(testInvocationContext(), formerPlugin, "default-2"))
			m.run(t, true, first, second)
			require.Equal(t, starred(visuals.ToneRed), m.chosen(t, "default-1"))
		})
	}
}

// The person removed the first, and the plugin still lists it.
func TestAFormerIDOfARemovedConnectionGoesToNoOther(t *testing.T) {
	m := movingHost{svc: appstate.NewTestService(t)}
	first, second := native("default-1", "a", "default"), native("default-2", "b", "default")
	m.run(t, true, first)
	require.NoError(t, m.ctrl.RemoveConnection(testInvocationContext(), formerPlugin, "default-1"))
	m.run(t, false, native("default", "a"))
	m.set(t, "default", starred(visuals.ToneRed))
	m.run(t, true, first, second)
	require.Zero(t, m.chosen(t, "default-2"))
}

// The first has a look under its new id already, and so takes none over; the id is its former one all the same.
func TestAFormerIDThatWasNotTakenOverGoesToNoOther(t *testing.T) {
	m := movingHost{svc: appstate.NewTestService(t)}
	first := native("default-1", "a", "default")
	m.run(t, true, first)
	m.run(t, false, native("default", "a"))
	m.set(t, "default", starred(visuals.ToneRed))
	m.run(t, true, first)
	require.Zero(t, m.chosen(t, "default-1"))
	m.run(t, true, native("default-2", "b", "default"))
	require.Zero(t, m.chosen(t, "default-2"))
}

func TestAnIDThatTwoConnectionsHaveHadGoesToNoThird(t *testing.T) {
	m := movingHost{svc: appstate.NewTestService(t)}
	m.run(t, true, native("old", "a"))
	m.run(t, true, native("new", "a", "old"))
	m.run(t, true, native("new", "a"), native("old", "b"))
	m.set(t, "old", starred(visuals.ToneBlue))
	m.run(t, true, native("third", "c", "old"))
	require.Zero(t, m.chosen(t, "third"))

	// Of an id that was only ever listed beside one that says it had it.
	m = movingHost{svc: appstate.NewTestService(t)}
	m.run(t, true, native("new", "a", "old"), native("old", "b"))
	m.set(t, "old", starred(visuals.ToneBlue))
	m.run(t, true, native("third", "c", "old"))
	require.Zero(t, m.chosen(t, "third"))
}

func TestAFormerIDThatTwoConnectionsHaveClaimedIsOfNeither(t *testing.T) {
	m := movingHost{svc: appstate.NewTestService(t)}
	m.run(t, false, native("default", "a"))
	m.set(t, "default", starred(visuals.ToneRed))
	m.run(t, true, native("default-1", "a", "default"), native("default-2", "b", "default"))
	require.Zero(t, m.chosen(t, "default-1"))
	require.Zero(t, m.chosen(t, "default-2"))
	m.run(t, true, native("default-3", "c", "default"))
	require.Zero(t, m.chosen(t, "default-3"), "each claims it alone in a list of its own")
	m.run(t, false, native("default", "a"))
	require.Equal(t, starred(visuals.ToneRed), m.chosen(t, "default"), "the id itself keeps it")
}

// lookModel is what a person expects of one connection, a, that its plugin gives other ids in versions that go forward and back.
type lookModel struct {
	last derived.ConnectionLook
	// kept are the ids under which last is found, and head the one of them that the connection had last: "" where that is not known.
	kept map[string]bool
	head string
	// older are ids under which an older look of the same connection may be.
	older map[string]bool
}

func newLookModel() lookModel {
	return lookModel{last: derived.ConnectionLook{}, kept: map[string]bool{}, head: "", older: map[string]bool{}}
}

// shows checks what is shown for the connection when it is listed as id, formers being the ids that it alone says it had.
//
// THE EXCEPTION. An id that nothing was listed under has no look, and one that another id has taken over goes to no third. So a plugin that
// goes back to an id not listed since the look was chosen, or forward from there, shows the default or an older look of this connection.
// The host cannot tell such an id from one that a second file gives another connection (two contexts of one name), and a look that is
// missing is better than one on the wrong connection.
func (m *lookModel) shows(t *testing.T, id string, formers []string, shown derived.ConnectionLook, did string) {
	t.Helper()
	took := slices.ContainsFunc(formers, func(former string) bool {
		return m.kept[former] && m.head != "" && (former == m.head || slices.Contains(formers, m.head))
	})
	known := func(id string) bool { return m.kept[id] || m.older[id] }
	switch {
	case m.kept[id]:
		require.Equal(t, m.last, shown, did)
	case !known(id) && took && !slices.ContainsFunc(formers, func(former string) bool { return m.older[former] }):
		require.Equal(t, m.last, shown, did)
		m.kept[id], m.head = true, id
	default:
		m.head = ""
		if !known(id) && !slices.ContainsFunc(formers, known) {
			require.Zero(t, shown, did)
			m.head = id
		}
		maps.Copy(m.older, m.kept)
		delete(m.older, id)
		m.last, m.kept = shown, map[string]bool{id: true}
	}
}

// Whatever a plugin calls its connections, in versions that go forward and back, from files that come and go, and whatever a person does
// in between: no connection ever shows a look that was chosen for another, and each shows the one chosen last for it, under any of its ids,
// or its default when it was removed since.
func TestEveryConnectionShowsItsOwnLastLook(t *testing.T) { //nolint:gocognit,gocyclo,cyclop,maintidx // One model beside the host, step by step.
	runs := uint64(40)
	if more, err := strconv.ParseUint(os.Getenv("LOOK_MODEL_RUNS"), 10, 64); err == nil {
		runs = more
	}
	const steps, shared = 30, "default"
	for seed := range runs {
		random := rand.New(rand.NewPCG(seed, 7))
		m := movingHost{svc: appstate.NewTestService(t)}
		// a and b are of two files and both were called default, which only a was ever listed as. c is another connection, which is given an
		// id that a had.
		versions, at, floor := []string{shared}, 0, 0
		a, lastB, lastC := newLookModel(), derived.ConnectionLook{}, derived.ConnectionLook{}
		hasA, hasB, hasC, idC := true, false, false, ""
		var did []string
		var formers []string
		listed := func(id string) bool { return slices.ContainsFunc(m.ctrl.getConnections(formerPlugin), hasID(id)) }
		look := func(whose string) derived.ConnectionLook {
			return []derived.ConnectionLook{{Letters: whose + strconv.Itoa(random.IntN(10))}, {Letters: whose, Tone: visuals.ToneRed}, {}}[random.IntN(3)]
		}
		check := func() {
			trace := fmt.Sprintf("seed %d: %s", seed, strings.Join(did, ", "))
			if at > 0 && listed("b") {
				require.Equal(t, lastB, m.chosen(t, "b"), trace)
			}
			if hasC && listed(idC) {
				require.Equal(t, lastC, m.chosen(t, idC), trace)
			}
			if at > 0 && hasA && hasB && slices.Contains(formers, shared) && !listed(shared) && a.kept[shared] && a.head == shared {
				// Both say that they were called default, also one that was removed, and it is of neither from now on.
				delete(a.kept, shared)
				a.older[shared], a.head = true, ""
			}
			if !hasA || !listed(versions[at]) {
				return
			}
			shown := m.chosen(t, versions[at])
			require.True(t, shown.IsZero() || strings.HasPrefix(shown.Letters, "A"), "%s: %v", trace, shown)
			alone := slices.DeleteFunc(slices.Clone(formers), func(id string) bool { return listed(id) || (id == shared && hasB) })
			a.shows(t, versions[at], alone, shown, trace)
		}
		start := func() {
			formers = slices.Clone(versions[max(at-types.MaxFormerIDs, 0):at])
			random.Shuffle(len(formers), func(i, j int) { formers[i], formers[j] = formers[j], formers[i] })
			if at > 0 && random.IntN(3) == 0 {
				formers = versions[at-1 : at] // a plugin that says only what it was called last
			}
			var natives []types.Connection
			if hasA {
				natives = append(natives, native(versions[at], "a", formers...))
			}
			if hasB && at > 0 {
				natives = append(natives, native("b", "b", shared))
			}
			if hasC {
				natives = append(natives, native(idC, "c"))
			}
			m.run(t, at > 0, natives...)
			check()
		}
		start()
		for range steps {
			step := random.IntN(12)
			switch {
			case step < 2 && hasA && listed(versions[at]):
				if at == len(versions)-1 {
					// Ids in no order: what sorts last is not what came last.
					versions = append(versions, "id-"+strconv.Itoa(random.IntN(1_000_000)+1))
				}
				at++
				did = append(did, "forward to "+versions[at])
				start()
			case step == 2 && at > floor && hasA:
				at--
				did = append(did, "back to "+versions[at])
				start()
			case step == 3 && at > 0:
				hasA = !hasA
				did = append(did, fmt.Sprintf("first file %t", hasA))
				start()
			case step == 4 && at > 0:
				hasB = !hasB
				did = append(did, fmt.Sprintf("second file %t", hasB))
				start()
			case step == 5 && idC != "":
				hasC = !hasC
				did = append(did, fmt.Sprintf("third %t", hasC))
				start()
			case step == 5 && at > 0 && hasA && listed(versions[at]) && a.head == versions[at]:
				// An id that is used again beside the connection that had it. While that is away, the plugin may as well have gone back.
				of := random.IntN(at)
				if !a.kept[versions[of]] && a.older[versions[of]] {
					continue
				}
				hasC, idC, floor = true, versions[of], of+1
				lastC = derived.ConnectionLook{}
				delete(a.kept, idC)
				did = append(did, "third is "+idC)
				start()
			case step == 6 && at > 0 && listed("b"):
				lastB = look("B")
				did = append(did, "look of b "+lastB.Letters)
				m.set(t, "b", lastB)
				check()
			case step == 7 && hasC && listed(idC):
				lastC = look("C")
				did = append(did, "look of the third "+lastC.Letters)
				m.set(t, idC, lastC)
				check()
			case step == 8:
				id := versions[at]
				if hasB && random.IntN(2) == 0 {
					id = "b"
				}
				if listed(id) {
					did = append(did, "remove "+id)
					require.NoError(t, m.ctrl.RemoveConnection(testInvocationContext(), formerPlugin, id))
					if id == "b" {
						lastB = derived.ConnectionLook{}
					} else {
						a.last, a.kept, a.head = derived.ConnectionLook{}, map[string]bool{}, ""
					}
				} else if (id == "b" && hasB && at > 0) || (id != "b" && hasA) {
					did = append(did, "restore "+id)
					_, err := m.ctrl.ResetConnectionProfile(testInvocationContext(), formerPlugin, id)
					require.NoError(t, err)
				}
				m.list(t)
				check()
			case step == 9 && random.IntN(3) == 0:
				did = append(did, "uninstall")
				m.settled(t)
				require.NoError(t, m.ctrl.OnPluginStop(formerPlugin, defaultMeta()))
				require.NoError(t, m.ctrl.identities.erase(formerPlugin))
				m.ctrl = nil
				a, lastB, floor = newLookModel(), derived.ConnectionLook{}, 0
				// Nothing is left that says that two connections had the id of the third: one that alone says it had it is believed.
				hasC, idC = false, ""
				start()
			case step > 9 && hasA && listed(versions[at]):
				a.last = look("A")
				did = append(did, "look "+a.last.Letters)
				m.set(t, versions[at], a.last)
				check()
			}
		}
	}
}
