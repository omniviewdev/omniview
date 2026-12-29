package resource

import (
	"cmp"
	"context"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// stateOf is what a window reads of a listed connection.
func (r *reaching) stateOf(t *testing.T, id string) ConnectionState {
	t.Helper()
	var found ConnectionState
	until(func() bool {
		states, err := r.ctrl.GetAllConnectionStates(testInvocationContext())
		if err != nil {
			return false
		}
		for _, state := range states["plugin"] {
			if state.Connection.ID == id {
				found = state
			}
		}
		return true
	})
	require.Equal(t, id, found.Connection.ID)
	return found
}

// A window that has not dismissed an answered move still has it to tell once a later one is undone before anyone answered it. The next run
// says it too, for a window that was closed meanwhile.
func TestAnUndoneMoveLeavesTheAnsweredOne(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	r := newReaching(t, ctrl, "one")
	r.says(t, "one", "one")
	r.untilKept()
	r.says(t, "two", "two")
	named := r.move(t)
	require.NoError(t, ctrl.AcceptConnectionTarget(aPersons(t), "plugin", "route", named))

	r.says(t, "three", "three")
	require.NotEqual(t, named, r.move(t))
	r.says(t, "two", "two")
	require.False(t, r.moved(t))
	require.Equal(t, named, r.move(t))

	restarted, _ := newTestControllerWithEmitter(t)
	restarted.pluginStoreFn = ctrl.pluginStoreFn
	again := newReaching(t, restarted, "two")
	again.says(t, "two", "two")
	require.False(t, again.moved(t))
	require.Equal(t, named, again.move(t))
}

// The host says which of its moves it saw for itself: another system behind the same address, or one it could not compare at all.
func TestAMoveSaysWhatTheHostKnowsOfIt(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	root, err := ctrl.pluginStoreFn("plugin")
	require.NoError(t, err)
	_, err = writeStoreFile(root, connectionTargetsStoreName, []byte("{not json"))
	require.NoError(t, err)
	r := newReaching(t, ctrl, "one")
	r.says(t, "one", "one")

	require.Equal(t, "unchecked", r.stateOf(t, "route").MoveCause)
	name := r.stateOf(t, "route").Connection.Name
	require.Equal(t, "Could not check whether "+name+" is the same cluster.", ctrl.MovedWords("plugin", "route"))

	require.NoError(t, ctrl.AcceptConnectionTarget(aPersons(t), "plugin", "route", r.move(t)))
	require.Empty(t, ctrl.MovedWords("plugin", "route"))
	r.says(t, "two", "two")
	require.Empty(t, r.stateOf(t, "route").MoveCause)
	require.Equal(t, name+" now points at another cluster.", ctrl.MovedWords("plugin", "route"))

	// A file written anew after a damaged one still says nothing of a connection that was not listed then: one that something was given to
	// waits, and one that nothing was, a new one as far as anything can say, does not.
	list := func(context.Context) ([]types.Connection, error) {
		other, fresh := targeted("one"), targeted("one")
		other.ID, fresh.ID = "other", "fresh"
		return []types.Connection{targeted("two"), other, fresh}, nil
	}
	restarted, _ := newTestControllerWithEmitter(t)
	restarted.pluginStoreFn = ctrl.pluginStoreFn
	restarted.SetGivenConnections(func(_, connection string) bool { return connection == "other" })
	again := newReaching(t, restarted, "two")
	again.provider.ListConnectionsFunc = list
	_, err = restarted.refreshWatchedConnections(testInvocationContext(), "plugin", again.provider, restarted.plugins["plugin"])
	require.NoError(t, err)
	require.True(t, again.stateOf(t, "other").Moved)
	require.Equal(t, "unchecked", again.stateOf(t, "other").MoveCause)
	require.False(t, again.stateOf(t, "fresh").Moved)
}

// listsItself has the host ask the plugin for its own list at every change, as it asks one that is built on the SDK's controller.
func (r *reaching) listsItself() {
	r.ctrl.plugins["plugin"].features = resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeatureConnectionFormerIDs, resourcev2.FeatureConnectionOverlay}}
}

// replaced has the check of a started connection find another system behind it.
func (r *reaching) replaced(t *testing.T) {
	t.Helper()
	require.NoError(t, r.start())
	stops := r.stops.Load()
	r.provider.CheckConnectionFunc = func(context.Context, string) (types.ConnectionStatus, error) {
		return types.ConnectionStatus{}, resourcev2.NewError("RESET_REQUIRED", "backing identity changed")
	}
	_, err := r.ctrl.CheckConnection(testInvocationContext(), "plugin", "route")
	require.Error(t, err)
	until(func() bool { return r.stops.Load() == stops+1 })
	require.True(t, r.moved(t))
}

// replacedAndAnswered is replaced, and a person answers it.
func (r *reaching) replacedAndAnswered(t *testing.T) {
	t.Helper()
	r.replaced(t)
	require.NoError(t, r.ctrl.AcceptConnectionTarget(aPersons(t), "plugin", "route", r.move(t)))
	require.False(t, r.moved(t))
}

// An answer while the plugin states no target is for what the connection reaches then: the target it states next is the first one, and no
// other than the person answered for. The one after that is another.
func TestAnAnswerWhileNothingIsStatedLeavesNoQuestion(t *testing.T) {
	for name, restarts := range map[string]bool{"in one run": false, "over a restart": true} {
		t.Run(name, func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			r := newReaching(t, ctrl, "")
			r.replacedAndAnswered(t)
			if restarts {
				restarted, _ := newTestControllerWithEmitter(t)
				restarted.pluginStoreFn = ctrl.pluginStoreFn
				r = newReaching(t, restarted, "")
			}

			r.says(t, "two", "two")
			require.False(t, r.moved(t))
			require.NoError(t, r.start())
			r.says(t, "three", "three")
			require.True(t, r.moved(t))
			require.ErrorContains(t, r.start(), movedSentence)
		})
	}
}

// The plugin stops stating a target before it finds another system: the answer is not for the target it stated last. That one is asked about
// when it is stated again, and another passes for what was answered, of which a plugin that names nothing says no more.
func TestAnAnswerIsNotForTheTargetStatedBefore(t *testing.T) {
	for next, held := range map[string]bool{"one": true, "two": false} {
		for name, restarts := range map[string]bool{"in one run": false, "over a restart": true} {
			t.Run(next+" "+name, func(t *testing.T) {
				ctrl, _ := newTestControllerWithEmitter(t)
				r := newReaching(t, ctrl, "one")
				ctrl.plugins["plugin"].suppressAutoConnect = true
				r.listsItself()
				r.says(t, "one", "one")
				require.NoError(t, r.start())
				r.says(t, "", "")
				r.replacedAndAnswered(t)
				r.says(t, "", "")
				require.False(t, r.moved(t), "answered")
				if restarts {
					restarted, _ := newTestControllerWithEmitter(t)
					restarted.pluginStoreFn = ctrl.pluginStoreFn
					r = newReaching(t, restarted, "")
					r.listsItself()
				}
				r.says(t, next, next)
				require.Equal(t, held, r.moved(t))
			})
		}
	}
}

// A plugin that finds another system again and again, and names none: the target it stated last is asked about whenever it is stated again, however
// many answers, restarts and unanswered finds lie between.
func TestTheTargetStatedLastIsAskedAboutHoweverManyMovesNameNone(t *testing.T) {
	for _, order := range []string{
		"answered answered", "answered answered answered", "answered restart answered", "found restart answered",
		"answered found restart answered", "answered found restart",
	} {
		t.Run(order, func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			r := newReaching(t, ctrl, "one")
			ctrl.plugins["plugin"].suppressAutoConnect = true
			r.listsItself()
			r.says(t, "one", "one")
			require.NoError(t, r.start())
			r.says(t, "", "")
			for _, step := range strings.Fields(order) {
				switch step {
				case "answered":
					r.replacedAndAnswered(t)
				case "found":
					r.replaced(t)
				case "restart":
					restarted, _ := newTestControllerWithEmitter(t)
					restarted.pluginStoreFn = r.ctrl.pluginStoreFn
					r = newReaching(t, restarted, "")
					restarted.plugins["plugin"].suppressAutoConnect = true
					r.listsItself()
				}
				r.says(t, "", "")
			}
			r.says(t, "one", "one")
			require.True(t, r.moved(t), "the target it stated last is asked about")
		})
	}
}

// unnaming is a plugin that names no system it finds, and what a person has its connection connected to: accepted. Where that has no name, left
// is the target that it is not. unsure is a find that a quit left without an answer.
type unnaming struct {
	*reaching
	now, accepted, left string
	unsure, found       bool
}

func (p *unnaming) waits() bool {
	return p.found || p.now != "" && (p.unsure || p.now != p.accepted && (p.accepted != "" || p.now == p.left))
}

func (p *unnaming) run(t *testing.T, target string, store func(string) (*appstate.ScopedRoot, error)) {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	if store != nil {
		ctrl.pluginStoreFn = store
	}
	p.reaching = newReaching(t, ctrl, target)
	ctrl.plugins["plugin"].suppressAutoConnect = true
	p.listsItself()
	p.says(t, target, target)
}

func (p *unnaming) step(t *testing.T, step string) {
	t.Helper()
	switch step {
	case "found":
		if !p.waits() {
			p.replaced(t)
			p.found, p.left = true, cmp.Or(p.accepted, p.left)
		}
	case "answer":
		if p.waits() {
			p.answer(t)
		}
	case "restart":
		p.run(t, "", p.ctrl.pluginStoreFn)
		p.now, p.unsure, p.found = "", p.unsure || p.found, false
	default:
		p.says(t, step, step)
		p.now = cmp.Or(step, p.now)
		if p.accepted == "" && !p.unsure && !p.found && p.now != p.left {
			p.accepted = p.now
		}
	}
}

func (p *unnaming) answer(t *testing.T) {
	t.Helper()
	require.NoError(t, p.ctrl.AcceptConnectionTarget(aPersons(t), "plugin", "route", p.move(t)))
	if p.found && p.ctrl.targets.silent[[2]string{"plugin", "route"}] {
		p.left, p.now = cmp.Or(p.now, p.left), ""
	}
	p.accepted, p.unsure, p.found = p.now, false, false
}

// In whatever order a plugin that names no system it finds states targets, finds others, is answered and starts again with the application, a
// target waits for a person exactly where it is not known to be what they answered for.
func TestATargetWaitsWheneverItIsNotWhatWasAnswered(t *testing.T) {
	steps := []string{"one", "two", "", "", "found", "found", "answer", "answer", "restart"}
	for seed := range uint64(40) {
		t.Run(strconv.FormatUint(seed, 10), func(t *testing.T) {
			random := rand.New(rand.NewPCG(seed, 1))
			p := &unnaming{now: "one", accepted: "one"}
			p.run(t, "one", nil)
			require.NoError(t, p.start())
			told := []string{}
			for range 14 {
				told = append(told, steps[random.IntN(len(steps))])
				p.step(t, told[len(told)-1])
				require.Equal(t, p.waits(), p.moved(t), "%q", told)
			}
		})
	}
}

// Of the connections that a damaged file left without a record, the one that a person answered for is not asked about again.
func TestAnAnswerWhileNothingIsStatedStandsOverADamagedFile(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	root, err := ctrl.pluginStoreFn("plugin")
	require.NoError(t, err)
	_, err = writeStoreFile(root, connectionTargetsStoreName, []byte("{not json"))
	require.NoError(t, err)
	newReaching(t, ctrl, "").replacedAndAnswered(t)

	restarted, _ := newTestControllerWithEmitter(t)
	restarted.pluginStoreFn = ctrl.pluginStoreFn
	r := newReaching(t, restarted, "")
	r.provider.ListConnectionsFunc = func(context.Context) ([]types.Connection, error) {
		other := targeted("one")
		other.ID = "other"
		return []types.Connection{targeted("two"), other}, nil
	}
	_, err = restarted.refreshWatchedConnections(testInvocationContext(), "plugin", r.provider, restarted.plugins["plugin"])
	require.NoError(t, err)
	require.False(t, r.stateOf(t, "route").Moved)
	require.Equal(t, "unchecked", r.stateOf(t, "other").MoveCause)
}

// The sentences of a move say what the plugin's connections are, by a word of the host's own.
func TestAMoveIsSaidInTheWordForTheConnection(t *testing.T) {
	for kind, noun := range map[any]string{
		nil: "cluster", "": "cluster", "cluster": "cluster", "cloud-account": "account", "vault</b>": "system", 7: "system",
	} {
		t.Run(noun, func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			r := newReaching(t, ctrl, "one")
			kindred := func(target string) []types.Connection {
				connection := targeted(target)
				connection.Labels = map[string]any{"connection.kind": kind}
				return []types.Connection{connection}
			}
			target := "one"
			r.provider.ListConnectionsFunc = func(context.Context) ([]types.Connection, error) { return kindred(target), nil }
			r.provider.NativeConnectionsFunc = r.provider.ListConnectionsFunc
			r.provider.StopConnectionFunc = func(context.Context, string) (types.Connection, error) {
				r.stops.Add(1)
				return kindred(target)[0], nil
			}
			reads := func() {
				_, err := ctrl.refreshWatchedConnections(testInvocationContext(), "plugin", r.provider, ctrl.plugins["plugin"])
				require.NoError(t, err)
			}
			reads()
			require.NoError(t, r.start())
			r.untilKept()
			target = "two"
			reads()

			state := r.stateOf(t, "route")
			require.Equal(t, noun, state.Reaches)
			require.Equal(t, state.Connection.Name+" now points at another "+noun+".", ctrl.MovedWords("plugin", "route"))
			require.ErrorContains(t, r.start(), "This connection now points at another "+noun+".")
			until(func() bool { return r.stops.Load() == 1 })

			ctrl.targets.mu.Lock()
			ctrl.acceptedLocked("plugin")["route"] = unknownTarget
			delete(ctrl.targets.moves, [2]string{"plugin", "route"})
			ctrl.targets.mu.Unlock()
			require.Equal(t, "Could not check whether "+state.Connection.Name+" is the same "+noun+".", ctrl.MovedWords("plugin", "route"))
		})
	}
}
