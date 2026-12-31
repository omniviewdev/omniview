package resource

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// reaching is a plugin with one connection, which it says reaches a target: native is what it reads itself, listed what it
// lists with a person's profiles laid over that.
type reaching struct {
	ctrl     *controller
	provider *mockProvider

	mu             sync.Mutex
	native, listed string

	starts, stops atomic.Int32
}

func targeted(target string) types.Connection {
	connection := profileTestConnection("route", "A")
	connection.Target = target
	connection.Lifecycle.AutoConnect = &types.ConnectionAutoConnect{
		Enabled: true,
		Triggers: []types.ConnectionAutoConnectTrigger{
			types.ConnectionAutoConnectTriggerConnectionDiscovered, types.ConnectionAutoConnectTriggerPluginStart,
		},
		Retry: types.ConnectionAutoConnectRetryOnChange,
	}
	return connection
}

func newReaching(t *testing.T, ctrl *controller, target string) *reaching {
	t.Helper()
	r := &reaching{ctrl: ctrl, native: target, listed: target}
	read := func(which *string) types.Connection {
		r.mu.Lock()
		defer r.mu.Unlock()
		return targeted(*which)
	}
	r.provider = connectionOverlayTestProvider(targeted(target))
	r.provider.setCatalog(lifecycleTestCatalog("objects"))
	r.provider.NativeConnectionsFunc = func(context.Context) ([]types.Connection, error) { return []types.Connection{read(&r.native)}, nil }
	r.provider.ListConnectionsFunc = func(context.Context) ([]types.Connection, error) { return []types.Connection{read(&r.listed)}, nil }
	r.provider.StartConnectionFunc = func(context.Context, string) (types.ConnectionStatus, error) {
		r.starts.Add(1)
		connection := read(&r.listed)
		return types.ConnectionStatus{Connection: &connection, Status: types.ConnectionStatusConnected}, nil
	}
	r.provider.StopConnectionFunc = func(context.Context, string) (types.Connection, error) {
		r.stops.Add(1)
		return read(&r.listed), nil
	}
	registerMockPlugin(ctrl, "plugin", r.provider)
	_, err := ctrl.replayConnectionProfiles(testInvocationContext(), "plugin", []types.Connection{targeted(target)})
	require.NoError(t, err)
	return r
}

// says has the plugin read and list these targets from now on, and the host hear of it.
func (r *reaching) says(t *testing.T, native, listed string) {
	t.Helper()
	r.mu.Lock()
	r.native, r.listed = native, listed
	r.mu.Unlock()
	_, err := r.ctrl.refreshWatchedConnections(testInvocationContext(), "plugin", r.provider, r.ctrl.plugins["plugin"])
	require.NoError(t, err)
}

func (r *reaching) start() error {
	_, err := r.ctrl.StartConnection(testInvocationContext(), "plugin", "route")
	return err
}

func (r *reaching) moved(t *testing.T) bool {
	t.Helper()
	// A read that a stop of the connection overtakes is refused and asked again, as a window asks it.
	var states map[string][]ConnectionState
	until(func() bool {
		var err error
		states, err = r.ctrl.GetAllConnectionStates(testInvocationContext())
		return err == nil
	})
	require.Len(t, states["plugin"], 1)
	require.Empty(t, states["plugin"][0].Connection.Target, "a target is the host's and the plugin's, and no window's")
	return states["plugin"][0].Moved
}

// until waits, without a clock, for what another goroutine does.
func until(done func() bool) {
	for !done() {
		runtime.Gosched()
	}
}

// move is the id of the move that the notice of the connection names.
// untilKept waits until the host has kept what the started connection reaches: what is said before that is what it is first taken to reach.
func (r *reaching) untilKept() {
	until(func() bool {
		r.ctrl.targetsMu.Lock()
		defer r.ctrl.targetsMu.Unlock()
		return r.ctrl.acceptedLocked("plugin")["route"] != ""
	})
}

func (r *reaching) move(t *testing.T) string {
	t.Helper()
	var states map[string][]ConnectionState
	until(func() bool {
		var err error
		states, err = r.ctrl.GetAllConnectionStates(testInvocationContext())
		return err == nil
	})
	require.NotEmpty(t, states["plugin"][0].MoveID)
	return states["plugin"][0].MoveID
}

// A file of what the connections reached that cannot be read says nothing of where a person had them: they wait for one.
func TestAnUnreadableTargetsFileHoldsTheConnections(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	root, err := ctrl.pluginStoreFn("plugin")
	require.NoError(t, err)
	_, err = writeStoreFile(root, connectionTargetsStoreName, []byte("{not json"))
	require.NoError(t, err)
	r := newReaching(t, ctrl, "one")
	r.says(t, "one", "one")
	require.True(t, r.moved(t))
	require.ErrorContains(t, r.start(), movedSentence)
	require.NoError(t, ctrl.AcceptConnectionTarget(aPersons(t), "plugin", "route", r.move(t)))
	require.NoError(t, r.start())
}

// A list of several connections says that one moved until it hears that a person has answered.
func TestTheListsAreToldThatAMoveIsAnswered(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	r := newReaching(t, ctrl, "one")
	require.NoError(t, r.start())
	r.untilKept()
	r.says(t, "two", "two")
	require.True(t, r.moved(t))
	var saysMoved atomic.Bool
	saysMoved.Store(true)
	ctrl.viewOwners.join(viewOwnerHooks{connections: func() {
		if ctrl.targetsMu.TryLock() {
			saysMoved.Store(len(ctrl.waitingMoves) != 0)
			ctrl.targetsMu.Unlock()
		}
	}})
	require.NoError(t, ctrl.AcceptConnectionTarget(aPersons(t), "plugin", "route", r.move(t)))
	require.False(t, saysMoved.Load())
}

func aPersons(t *testing.T) context.Context {
	return invocation.NewScope(invocation.KindWindow).Context(t.Context())
}

const movedSentence = "This connection now points at another cluster."

func TestAConnectionThatReachesAnotherSystemEndsAndWaitsForAPerson(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	r := newReaching(t, ctrl, "one")
	r.says(t, "one", "one")
	r.untilKept() // It connects on discovery.
	require.False(t, r.moved(t))

	r.says(t, "two", "two")
	until(func() bool { return r.stops.Load() == 1 }) // What runs is ended.
	require.True(t, r.moved(t))
	require.ErrorContains(t, r.start(), movedSentence)
	// Not by connecting on its own either, and a stop that the host makes is no person's.
	_, err := ctrl.StopConnection(testInvocationContext(), "plugin", "route")
	require.NoError(t, err)
	require.ErrorContains(t, r.start(), movedSentence)
	// Whoever asks: a person's own Connect is refused too, until their Reconnect.
	_, err = ctrl.StartConnection(aPersons(t), "plugin", "route")
	require.ErrorContains(t, err, movedSentence)
	require.EqualValues(t, 1, r.starts.Load())

	// No disconnect is the answer, a person's neither: it may have been pressed before the person was told.
	_, err = ctrl.StopConnection(aPersons(t), "plugin", "route")
	require.NoError(t, err)
	require.True(t, r.moved(t))
	require.ErrorContains(t, r.start(), movedSentence)

	// The answer to the notice is about the move that it named: a further move is another notice.
	named := r.move(t)
	r.says(t, "three", "three")
	require.Error(t, ctrl.AcceptConnectionTarget(aPersons(t), "plugin", "route", named))
	require.True(t, r.moved(t))
	require.NoError(t, ctrl.AcceptConnectionTarget(aPersons(t), "plugin", "route", r.move(t)))
	require.False(t, r.moved(t))
	require.NoError(t, r.start())
	require.EqualValues(t, 2, r.starts.Load())
}

func TestAConnectionWithNoTargetOnEitherSideConcludesNothing(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	r := newReaching(t, ctrl, "one")
	// Its starts are the test's alone.
	ctrl.plugins["plugin"].suppressAutoConnect = true
	require.NoError(t, r.start())
	r.says(t, "", "")
	require.False(t, r.moved(t))
	require.Zero(t, r.stops.Load())

	// But what was concluded stands while the plugin cannot say.
	r.says(t, "two", "two")
	r.says(t, "", "")
	require.True(t, r.moved(t))
}

func TestWhatAConnectionReachedIsKeptOverARestart(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	require.NoError(t, newReaching(t, ctrl, "one").start())

	restarted, _ := newTestControllerWithEmitter(t)
	restarted.pluginStoreFn = ctrl.pluginStoreFn
	r := newReaching(t, restarted, "two")
	r.says(t, "two", "two")
	require.ErrorContains(t, r.start(), movedSentence)
	require.Zero(t, r.starts.Load())
}

// A saved connection whose profile changes its client configuration is listed with no target, and its client is not ended by
// the plugin: what the plugin reads itself says where it leads.
func TestASavedConnectionFollowsWhatThePluginReadsItself(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	r := newReaching(t, ctrl, "one")
	// The plugin is one that the host asks for its own list on every change (a claim of former ids is of those).
	ctrl.plugins["plugin"].features = resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeatureConnectionFormerIDs, resourcev2.FeatureConnectionOverlay}}
	r.says(t, "one", "")
	r.untilKept()

	r.says(t, "two", "")
	until(func() bool { return r.stops.Load() == 1 })
	require.True(t, r.moved(t))
	require.ErrorContains(t, r.start(), movedSentence)
}

// A target is a guessable digest of an address: the host compares it and says it to nobody, in no answer and no event.
func TestNoAnswerAndNoEventCarriesATarget(t *testing.T) {
	ctrl, emitter := newTestControllerWithEmitter(t)
	const target = "sha256:where-it-reaches"
	r := newReaching(t, ctrl, target)
	r.says(t, target, target)
	r.untilKept()
	ctx := testInvocationContext()

	answers := map[string]func() (any, error){
		"GetConnection":          func() (any, error) { return ctrl.GetConnection(ctx, "plugin", "route") },
		"GetDisplayedConnection": func() (any, error) { return ctrl.GetDisplayedConnection(ctx, "plugin", "route") },
		"ListConnections":        func() (any, error) { return ctrl.ListConnections(ctx, "plugin") },
		"ListAllConnections":     func() (any, error) { return ctrl.ListAllConnections(ctx) },
		"GetAllConnectionStates": func() (any, error) { return ctrl.GetAllConnectionStates(ctx) },
		"ListConnectionProfiles": func() (any, error) { return ctrl.ListConnectionProfiles(ctx, "plugin") },
		"StartConnection":        func() (any, error) { return ctrl.StartConnection(ctx, "plugin", "route") },
		"CheckConnection":        func() (any, error) { return ctrl.CheckConnection(ctx, "plugin", "route") },
		"StopConnection":         func() (any, error) { return ctrl.StopConnection(ctx, "plugin", "route") },
	}
	for name, ask := range answers {
		var answer any
		var err error
		until(func() bool {
			answer, err = ask()
			return err == nil || resourcev2.ErrorCode(err) != "RESET_REQUIRED"
		})
		if err != nil {
			continue // What the mock does not serve says nothing.
		}
		said, err := json.Marshal(answer)
		require.NoError(t, err)
		require.NotContains(t, string(said), target, name)
	}
	for _, event := range emitter.Events() {
		said, err := json.Marshal(event.Data)
		require.NoError(t, err)
		require.NotContains(t, string(said), target, event.Key)
	}
}

// What the host runs on a connection that moved is ended, and nothing of one that was only read again.
func TestWhatTheHostRunsOnAMovedConnectionIsEnded(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	r := newReaching(t, ctrl, "one")
	ended := make(chan string, 4)
	ctrl.OnConnectionMoved(func(_, connection string) error {
		ended <- connection
		return nil
	})
	ctrl.tellRuns = func(_, connection string) { ended <- "the creates on " + connection }
	r.says(t, "one", "one")
	r.untilKept()
	r.says(t, "one", "one")
	require.Empty(t, ended, "a list read again ends nothing")

	r.says(t, "two", "two")
	require.Equal(t, "the creates on route", <-ended)
	require.Equal(t, "route", <-ended)
}

// What was given for the system a connection reached before ends with the answer, and no answer is taken without it. The move keeps its id
// after the answer, for the windows that did not give it.
func TestAnAnswerRevokesWhatWasGivenAndKeepsTheMoveID(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	var revoked []string
	broken := errors.New("disk full")
	ctrl.OnConnectionAccepted(func(plugin, connection string) error {
		revoked = append(revoked, plugin+"/"+connection)
		return broken
	})
	r := newReaching(t, ctrl, "one")
	r.says(t, "one", "one")
	r.untilKept()
	r.says(t, "two", "two")
	named := r.move(t)

	require.Error(t, ctrl.AcceptConnectionTarget(aPersons(t), "plugin", "route", named))
	require.True(t, r.moved(t))
	broken = nil
	require.NoError(t, ctrl.AcceptConnectionTarget(aPersons(t), "plugin", "route", named))
	require.Equal(t, []string{"plugin/route", "plugin/route"}, revoked)
	require.False(t, r.moved(t))
	require.Equal(t, named, r.move(t))
	// A second window's press of the same notice finds it answered.
	require.NoError(t, ctrl.AcceptConnectionTarget(aPersons(t), "plugin", "route", named))
	require.Len(t, revoked, 2)

	// The next move is a new one, also back to where a person had been and away again.
	r.says(t, "one", "one")
	back := r.move(t)
	require.NotEqual(t, named, back)
	r.says(t, "two", "two")
	r.says(t, "one", "one")
	require.NotEqual(t, back, r.move(t))
}

// A listing that says another target while a start runs is no person's answer: the start does not take it for one.
func TestAStartOvertakenByAMoveDoesNotAcceptIt(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	r := newReaching(t, ctrl, "one")
	ctrl.plugins["plugin"].suppressAutoConnect = true
	started := r.provider.StartConnectionFunc
	r.provider.StartConnectionFunc = func(ctx context.Context, id string) (types.ConnectionStatus, error) {
		ctrl.noteTargets("plugin", nil, []types.Connection{targeted("two")})
		return started(ctx, id)
	}
	require.NoError(t, r.start())
	require.True(t, ctrl.targetMoved("plugin", "route"))
}

// Another system can come up behind the same address, with nothing in the Target to say so: the plugin then refuses its checks until the
// connection is made anew. That is a move like any other: nothing is made anew until a person has answered it.
func TestAConnectionReplacedBehindItsAddressWaitsForAPerson(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	r := newReaching(t, ctrl, "one")
	r.says(t, "one", "one")
	r.untilKept()
	var replaced atomic.Bool
	replaced.Store(true)
	r.provider.CheckConnectionFunc = func(context.Context, string) (types.ConnectionStatus, error) {
		connection := targeted("one")
		if replaced.Load() {
			return types.ConnectionStatus{}, resourcev2.NewError("RESET_REQUIRED", "backing identity changed")
		}
		return types.ConnectionStatus{Connection: &connection, Status: types.ConnectionStatusConnected}, nil
	}

	_, err := ctrl.CheckConnection(testInvocationContext(), "plugin", "route")
	require.Error(t, err)

	until(func() bool { return r.stops.Load() == 1 })
	require.True(t, r.moved(t))
	require.ErrorContains(t, r.start(), movedSentence)
	replaced.Store(false)
	require.NoError(t, ctrl.AcceptConnectionTarget(aPersons(t), "plugin", "route", r.move(t)))
	require.False(t, r.moved(t))
	require.NoError(t, r.start())
}

// No answer is taken before what the move ends is ended: a late end would take the new connection's work with it.
func TestAnAnswerWaitsForWhatTheMoveEnds(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	r := newReaching(t, ctrl, "one")
	r.says(t, "one", "one")
	r.untilKept()
	release := make(chan struct{})
	ctrl.OnConnectionMoved(func(string, string) error {
		<-release
		return nil
	})
	ctx, giveUp := context.WithCancel(aPersons(t))
	ctrl.OnConnectionAccepted(func(string, string) error {
		giveUp()
		return nil
	})
	r.says(t, "two", "two")
	named := r.move(t)

	require.ErrorIs(t, ctrl.AcceptConnectionTarget(ctx, "plugin", "route", named), context.Canceled)
	require.True(t, r.moved(t))
	close(release)
	require.NoError(t, ctrl.AcceptConnectionTarget(aPersons(t), "plugin", "route", named))
	require.EqualValues(t, 1, r.stops.Load(), "it is over before the answer is taken")
}

// A move is kept elsewhere once its answer is certain, and none is taken that could not be kept.
func TestAMoveIsNotedOnceItsAnswerIsTaken(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	r := newReaching(t, ctrl, "one")
	r.says(t, "one", "one")
	r.untilKept()
	var noted []string
	var broken error
	ctrl.OnMoveAnswered(func(plugin, connection string) error {
		if broken == nil {
			noted = append(noted, plugin+"/"+connection)
		}
		return broken
	})
	ctx, giveUp := context.WithCancel(aPersons(t))
	release := make(chan struct{})
	ctrl.OnConnectionMoved(func(string, string) error {
		<-release
		return nil
	})
	ctrl.OnConnectionAccepted(func(string, string) error {
		giveUp()
		return nil
	})
	r.says(t, "two", "two")
	require.ErrorIs(t, ctrl.AcceptConnectionTarget(ctx, "plugin", "route", r.move(t)), context.Canceled)
	close(release)
	require.Empty(t, noted, "the answer was given up")

	ctrl.OnConnectionAccepted(func(string, string) error {
		ctrl.noteTargets("plugin", nil, []types.Connection{targeted("one")})
		return nil
	})
	require.ErrorContains(t, ctrl.AcceptConnectionTarget(aPersons(t), "plugin", "route", r.move(t)), "changed again")
	require.Empty(t, noted, "the connection is back where it was")

	ctrl.OnConnectionAccepted(nil)
	r.says(t, "two", "two")
	broken = errors.New("disk full")
	require.ErrorContains(t, ctrl.AcceptConnectionTarget(aPersons(t), "plugin", "route", r.move(t)), "could not be saved")
	require.True(t, r.moved(t))
	broken = nil
	require.NoError(t, ctrl.AcceptConnectionTarget(aPersons(t), "plugin", "route", r.move(t)))
	require.Equal(t, []string{"plugin/route"}, noted)
	require.False(t, r.moved(t))
}

// A second window's answer to the same move, given while the first still runs, revokes nothing again.
func TestAnswersToOneMoveAreTakenOneAfterTheOther(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	r := newReaching(t, ctrl, "one")
	r.says(t, "one", "one")
	r.untilKept()
	r.says(t, "two", "two")
	named := r.move(t)
	var revokes atomic.Int32
	second := make(chan error, 1)
	ctx := aPersons(t)
	ctrl.OnConnectionAccepted(func(string, string) error {
		if revokes.Add(1) == 1 {
			go func() { second <- ctrl.AcceptConnectionTarget(ctx, "plugin", "route", named) }()
			// Room for the second answer to get as far as it can.
			for range 10_000 {
				runtime.Gosched()
			}
		}
		return nil
	})

	require.NoError(t, ctrl.AcceptConnectionTarget(ctx, "plugin", "route", named))
	require.NoError(t, <-second)
	require.EqualValues(t, 1, revokes.Load())
}

// An answer is of the move it names, also where a later one was answered meanwhile.
func TestAnAnswerOfAnOlderMoveIsRefusedAlsoWhenNothingWaits(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	r := newReaching(t, ctrl, "one")
	r.says(t, "one", "one")
	r.untilKept()
	r.says(t, "two", "two")
	ctrl.OnConnectionAccepted(func(string, string) error {
		ctrl.noteTargets("plugin", nil, []types.Connection{targeted("three")})
		ctrl.targetMoved("plugin", "route")
		ctrl.noteTargets("plugin", nil, []types.Connection{targeted("one")})
		return nil
	})

	require.ErrorContains(t, ctrl.AcceptConnectionTarget(aPersons(t), "plugin", "route", r.move(t)), "changed again")
}

// A file that holds nothing says nothing of where a person had the connections, and takes no write.
func TestANullTargetsFileHoldsTheConnections(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	root, err := ctrl.pluginStoreFn("plugin")
	require.NoError(t, err)
	_, err = writeStoreFile(root, connectionTargetsStoreName, []byte("null"))
	require.NoError(t, err)
	r := newReaching(t, ctrl, "one")
	r.says(t, "one", "one")
	require.True(t, r.moved(t))
	require.NoError(t, ctrl.AcceptConnectionTarget(aPersons(t), "plugin", "route", r.move(t)))
}

// A record that could not be written is written by the next listing: without it, a change made while the application is closed is not seen.
func TestATargetThatCouldNotBeSavedIsSavedByTheNextListing(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	r := newReaching(t, ctrl, "one")
	ctrl.plugins["plugin"].suppressAutoConnect = true
	r.says(t, "one", "one")
	require.False(t, r.moved(t))
	// A folder stands where the file is to be written.
	root, err := ctrl.pluginStoreFn("plugin")
	require.NoError(t, err)
	require.NoError(t, root.MkdirAll(connectionTargetsStoreName+"/in-the-way", 0o700))
	require.NoError(t, r.start())
	require.NoError(t, root.RemoveAll(connectionTargetsStoreName))
	r.says(t, "one", "one")

	restarted, _ := newTestControllerWithEmitter(t)
	restarted.pluginStoreFn = ctrl.pluginStoreFn
	again := newReaching(t, restarted, "two")
	again.says(t, "two", "two")
	require.ErrorContains(t, again.start(), movedSentence)
}

// Quitting is no answer: the next run does not start a connection whose other system was found behind an unchanged address.
func TestAReplacedConnectionStillWaitsAfterARestart(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	r := newReaching(t, ctrl, "one")
	r.says(t, "one", "one")
	r.untilKept()
	r.provider.CheckConnectionFunc = func(context.Context, string) (types.ConnectionStatus, error) {
		return types.ConnectionStatus{}, resourcev2.NewError("RESET_REQUIRED", "backing identity changed")
	}
	_, err := ctrl.CheckConnection(testInvocationContext(), "plugin", "route")
	require.Error(t, err)
	until(func() bool { return r.stops.Load() == 1 })

	restarted, _ := newTestControllerWithEmitter(t)
	restarted.pluginStoreFn = ctrl.pluginStoreFn
	again := newReaching(t, restarted, "one")
	again.says(t, "one", "one")
	require.ErrorContains(t, again.start(), movedSentence)
}

// A plugin that restarts has its record read again, but not one that could not be written: the file holds less than the host does.
func TestARestartOfThePluginKeepsARecordThatWasNotWritten(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	r := newReaching(t, ctrl, "one")
	ctrl.plugins["plugin"].suppressAutoConnect = true
	r.says(t, "one", "one")
	require.False(t, r.moved(t))
	root, err := ctrl.pluginStoreFn("plugin")
	require.NoError(t, err)
	require.NoError(t, root.MkdirAll(connectionTargetsStoreName+"/in-the-way", 0o700))
	require.NoError(t, r.start())

	ctrl.rereadTargets("plugin")

	require.NoError(t, root.RemoveAll(connectionTargetsStoreName))
	r.says(t, "one", "one")
	written, err := root.ReadFile(connectionTargetsStoreName)
	require.NoError(t, err)
	require.Contains(t, string(written), "route")
}

// Back where the person had it before anyone answered, there is nothing left to tell: the move has no id for a window to show.
func TestAMoveBackBeforeAnAnswerLeavesNothingToTell(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	r := newReaching(t, ctrl, "one")
	r.says(t, "one", "one")
	r.untilKept()
	r.says(t, "two", "two")
	require.NotEmpty(t, r.move(t))

	r.says(t, "one", "one")

	require.False(t, r.moved(t))
	require.Empty(t, r.stateOf(t, "route").MoveID)
}

// What did not end when the move was found is tried once more at the answer, and what still does not is said: the move is taken either way,
// so that nobody is held by a forward that cannot be closed.
func TestAnAnswerTriesAgainWhatDidNotEndAndSaysWhatStays(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	var ends atomic.Int32
	ctrl.OnConnectionMoved(func(string, string) error {
		ends.Add(1)
		return errors.New("forward still open")
	})
	r := newReaching(t, ctrl, "one")
	r.says(t, "one", "one")
	r.untilKept()
	r.says(t, "two", "two")
	named := r.move(t)

	err := ctrl.AcceptConnectionTarget(aPersons(t), "plugin", "route", named)

	require.ErrorContains(t, err, "A port forward could not be stopped. Stop it in Ports.")
	require.EqualValues(t, 2, ends.Load())
	require.False(t, r.moved(t))
}

func TestADisconnectIsToldToTheHost(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	newReaching(t, ctrl, "one")
	var stopped []string
	ctrl.OnConnectionStopped(func(plugin, connection string) { stopped = append(stopped, plugin+"/"+connection) })
	system, _, _ := ctrl.ConnectionReach("plugin", "route")
	require.NotEmpty(t, system)
	require.NotContains(t, system, "one", "a digest")
	_, err := ctrl.StartConnection(testInvocationContext(), "plugin", "route")
	require.NoError(t, err)
	require.Empty(t, stopped)
	_, err = ctrl.StopConnection(testInvocationContext(), "plugin", "route")
	require.NoError(t, err)
	require.Equal(t, []string{"plugin/route"}, stopped)
	ctrl.HoldConnection("plugin", "route")
	require.Len(t, stopped, 2, "before the stop")
}

func TestAnActionOnAConnectionThatMovedSaysSo(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	r := newReaching(t, ctrl, "one")
	r.says(t, "one", "one")
	r.untilKept()
	acquire := func() error {
		_, release, err := actionHost{ctrl}.Acquire(testInvocationContext(), "plugin", resourcev2.AccessRoute{Connection: "route"})
		if release != nil {
			release()
		}
		return err
	}
	require.NoError(t, acquire())
	r.says(t, "two", "two")
	require.Equal(t, systemWords{&ctrl.connectionBook}.moved("plugin", "route"), acquire())
	request := resourcev2.MutationRequest{
		Route: resourcev2.AccessRoute{Connection: "route"}, Operation: string(resourcev2.OperationDelete),
		Reference: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: "plugin", Type: "example::v1::Widget", Authority: "authority", ID: "one"}},
		Input:     resourcev2.Value{Kind: "null"},
	}
	window := invocation.NewScope(invocation.KindWindow).Context(t.Context())
	_, err := ctrl.Mutate(window, "plugin", request)
	require.ErrorContains(t, err, movedSentence)
	_, err = ctrl.prepareDeleteBatch(window, "plugin", []resourcev2.MutationRequest{request})
	require.ErrorContains(t, err, movedSentence)
}

// An answer to a move waits for every stop that the move began, not for the first that is over: what still ends could take the new connection's
// work with it.
func TestAnAnswerWaitsForEachStopOfTheMove(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		ctrl.acceptedTargets = map[string]map[string]string{"plugin": {"route": "one"}}
		ctrl.listedTargets = map[string]map[string]string{"plugin": {"route": "two"}}
		moveID, waits := ctrl.move("plugin", "route")
		require.True(t, waits)
		_, first := ctrl.beginEnding("plugin", "route")
		_, second := ctrl.beginEnding("plugin", "route")

		answered := make(chan error, 1)
		go func() { answered <- ctrl.answerMove(testInvocationContext(), "plugin", "route", moveID) }()
		first()
		synctest.Wait()
		require.Empty(t, answered, "a stop of the move still runs")
		require.True(t, ctrl.targetMoved("plugin", "route"))
		second()
		require.NoError(t, <-answered)
		require.False(t, ctrl.targetMoved("plugin", "route"))
	})
}
