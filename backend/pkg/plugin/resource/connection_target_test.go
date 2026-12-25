package resource

import (
	"context"
	"encoding/json"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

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

func aPersons(t *testing.T) context.Context {
	return invocation.NewScope(invocation.KindWindow).Context(t.Context())
}

const movedSentence = "This connection now points at another cluster."

func TestAConnectionThatReachesAnotherSystemEndsAndWaitsForAPerson(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	r := newReaching(t, ctrl, "one")
	r.says(t, "one", "one")
	until(func() bool { return r.starts.Load() == 1 }) // It connects on discovery.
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
	until(func() bool { return r.starts.Load() == 1 })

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
	until(func() bool { return r.starts.Load() == 1 })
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
	ctrl.OnConnectionMoved(func(_, connection string) { ended <- connection })
	r.says(t, "one", "one")
	until(func() bool { return r.starts.Load() == 1 })
	r.says(t, "one", "one")
	require.Empty(t, ended, "a list read again ends nothing")

	r.says(t, "two", "two")
	require.Equal(t, "route", <-ended)
}
