package resource

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

const comebackPlugin = "p1"

// mortal is a plugin that can die: each process of it is a new provider that knows of no client.
type mortal struct {
	t    *testing.T
	ctrl *controller
	wrap *ServiceWrapper
	told *recordingEmitter

	mu     sync.Mutex
	listed []string
	// signIns is what the plugin says of the sign-in of each connection.
	signIns map[string]string
	// reread is what a later read of the list says of the sign-ins, targets what it says each reaches.
	reread, targets map[string]string
	// checks is what a check of a connection that is up answers, where it is not that it is connected.
	checks map[string]types.ConnectionStatusCode
	up     map[string]bool
	starts []string
	// start is what a start answers, beside its default.
	start func(ctx context.Context, id string) error
	// alive ends with the process, and every call of the plugin with it.
	alive context.Context //nolint:containedctx // It is the life of the process.
	ends  context.CancelFunc
	// asking is how many starts run now, and most the most that did.
	asking, most atomic.Int32
	stops        atomic.Int32
	// loggingIn says of a start that runs that it waits for its login.
	loggingIn atomic.Bool
}

func newMortal(t *testing.T, listed ...string) *mortal {
	t.Helper()
	ctrl, told := newTestControllerWithEmitter(t)
	return newMortalOn(t, ctrl, told, listed...)
}

// newMortalOn loads the plugin into a controller that the test has set up. What the plugin's goroutines read, such as the logger, is set before.
func newMortalOn(t *testing.T, ctrl *controller, told *recordingEmitter, listed ...string) *mortal {
	t.Helper()
	m := &mortal{t: t, ctrl: ctrl, wrap: &ServiceWrapper{Ctrl: ctrl}, told: told, listed: listed}
	m.load()
	t.Cleanup(func() { m.ends() })
	return m
}

func (m *mortal) load() {
	m.t.Helper()
	m.mu.Lock()
	up, starting := make(map[string]bool), make(map[string]bool) // Of this process: a start that an earlier one still makes is none of it.
	m.up = up
	m.alive, m.ends = context.WithCancel(context.Background())
	alive := m.alive
	m.mu.Unlock()
	base := connectionOverlayTestProvider()
	base.setCatalog(lifecycleTestCatalog("objects"))
	base.NativeConnectionsFunc = func(context.Context) ([]types.Connection, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		var out []types.Connection
		signIns := m.signIns
		if m.reread != nil {
			signIns = m.reread
		}
		// A plugin ends the clients of what it lists no more, and says nothing of it.
		maps.DeleteFunc(up, func(id string, _ bool) bool { return !slices.Contains(m.listed, id) })
		for _, id := range m.listed {
			out = append(out, types.Connection{ID: id, Name: id, UnpromptedSignIn: signIns[id], Target: m.targets[id]})
		}
		return out, nil
	}
	base.StartConnectionFunc = func(ctx context.Context, id string) (types.ConnectionStatus, error) {
		m.most.Store(max(m.most.Load(), m.asking.Add(1)))
		defer m.asking.Add(-1)
		m.mu.Lock()
		start := m.start
		m.starts = append(m.starts, id)
		if starting[id] {
			m.t.Errorf("the host asks for a start of %s while the plugin still makes one", id)
		}
		starting[id] = true
		m.mu.Unlock()
		defer func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			delete(starting, id)
		}()
		if start != nil {
			call, cancel := context.WithCancel(ctx)
			defer cancel()
			defer context.AfterFunc(alive, cancel)()
			if err := start(call, id); err != nil {
				if alive.Err() != nil {
					err = resourcev2.NewError("UNAVAILABLE", "")
				}
				return types.ConnectionStatus{}, err
			}
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		up[id] = true
		return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &types.Connection{ID: id, Name: id, UnpromptedSignIn: m.signIns[id], Target: m.targets[id]}}, nil
	}
	base.StopConnectionFunc = func(_ context.Context, id string) (types.Connection, error) {
		m.stops.Add(1)
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(up, id)
		return types.Connection{ID: id, Name: id}, nil
	}
	says := func(_ context.Context, id string) (types.ConnectionStatus, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if code, said := m.checks[id]; said {
			return types.ConnectionStatus{Status: code}, nil
		}
		if up[id] {
			return types.ConnectionStatus{Status: types.ConnectionStatusConnected}, nil
		}
		return types.ConnectionStatus{Status: types.ConnectionStatusDisconnected}, nil
	}
	base.CheckConnectionFunc = func(ctx context.Context, id string) (types.ConnectionStatus, error) {
		status, err := says(ctx, id)
		if status.Status == types.ConnectionStatusConnected && m.loggingIn.Load() {
			return types.ConnectionStatus{Status: types.ConnectionStatusPending, WaitsFor: types.ConnectionWaitsForLogin}, nil
		}
		return status, err
	}
	state := func(ctx context.Context, id string) (types.ConnectionStatus, error) {
		// A process that has ended answers nothing: asked about the login as its start returned, this one would say that none waits.
		if alive.Err() != nil {
			return types.ConnectionStatus{}, resourcev2.NewError("UNAVAILABLE", "")
		}
		if m.asking.Load() > 0 && m.loggingIn.Load() {
			return types.ConnectionStatus{Status: types.ConnectionStatusPending, WaitsFor: types.ConnectionWaitsForLogin}, nil
		}
		return says(ctx, id)
	}
	backend, err := plugintypes.ComposeNativeBackend(plugintypes.NativeProviders{Resource: &readinessTestProvider{mockProvider: base, statusFunc: state}})
	require.NoError(m.t, err)
	m.ctrl.OnPluginInit(comebackPlugin, defaultMeta())
	require.NoError(m.t, m.ctrl.OnPluginStart(comebackPlugin, defaultMeta(), backend))
}

// dies ends the process and has the manager load the plugin again.
func (m *mortal) dies() {
	m.t.Helper()
	m.ctrl.PluginGone(comebackPlugin, true)
	m.ends()
	require.NoError(m.t, m.ctrl.OnPluginStop(comebackPlugin, defaultMeta()))
	m.load()
}

func (m *mortal) reloads() {
	m.t.Helper()
	m.ctrl.PluginGone(comebackPlugin, false)
	require.NoError(m.t, m.ctrl.OnPluginStop(comebackPlugin, defaultMeta()))
	m.load()
}

func (m *mortal) connect(ids ...string) {
	m.t.Helper()
	for _, id := range ids {
		_, err := m.wrap.ConnectConnection(testInvocationContext(), comebackPlugin, id)
		require.NoError(m.t, err)
	}
	m.took()
}

// took are the starts that the plugin was asked for since the last call, in order of their names.
func (m *mortal) took() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	starts := m.starts
	m.starts = nil
	slices.Sort(starts)
	return starts
}

func (m *mortal) answers(start func(ctx context.Context, id string) error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.start = start
}

// pageAsks is what a page is told of a connection that it finds.
func (m *mortal) pageAsks(id string) types.ConnectionStatusCode {
	m.t.Helper()
	status, err := m.wrap.CheckConnection(testInvocationContext(), comebackPlugin, id)
	require.NoError(m.t, err)
	return status.Status
}

func (m *mortal) state(id string) ConnectionState {
	m.t.Helper()
	states, err := m.ctrl.GetAllConnectionStates(testInvocationContext())
	require.NoError(m.t, err)
	for _, state := range states[comebackPlugin] {
		if state.Connection.ID == id {
			return state
		}
	}
	m.t.Fatalf("%s is not listed", id)
	return ConnectionState{}
}

func refusesLogin(context.Context, string) error { return resourcev2.NewError(unauthorizedCode, "") }

func TestWhatWasOnComesBackOnceWithItsPlugin(t *testing.T) {
	for name, ends := range map[string]func(*mortal){"it died": (*mortal).dies, "it was reloaded": (*mortal).reloads} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newMortal(t, "on", "off", "disconnected", "gone")
				m.connect("on", "disconnected", "gone")
				_, err := m.wrap.DisconnectConnection(testInvocationContext(), comebackPlugin, "disconnected", false)
				require.NoError(t, err)
				m.mu.Lock()
				m.listed = []string{"on", "off", "disconnected"}
				m.mu.Unlock()

				ends(m)
				synctest.Wait()

				require.Equal(t, []string{"on"}, m.took())
				require.Equal(t, types.ConnectionStatusConnected, m.state("on").Readiness)
				require.True(t, m.state("disconnected").Held)
			})
		})
	}
}

func TestAPluginThatAPersonTurnedOffBringsNothingBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMortal(t, "on")
		m.connect("on")
		require.NoError(t, m.ctrl.OnPluginStop(comebackPlugin, defaultMeta()))
		m.load()
		synctest.Wait()
		require.Empty(t, m.took())
	})
}

func TestARefusedLoginIsRunByNobodyButAPersonAfterItsPluginDied(t *testing.T) {
	for name, ends := range map[string]func(*mortal){"it died": (*mortal).dies, "it was reloaded": (*mortal).reloads} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newMortal(t, "login")
				m.answers(refusesLogin)
				_, err := m.wrap.ConnectConnection(testInvocationContext(), comebackPlugin, "login")
				require.Error(t, err)
				m.took()

				for range 2 { // It is known through every end.
					ends(m)
					synctest.Wait()
					require.Equal(t, types.ConnectionStatusUnauthorized, m.pageAsks("login"), "a page starts what is disconnected")
					require.Equal(t, unauthorizedCode, m.state("login").ReadinessError.Code)
				}
				require.Empty(t, m.took())

				m.answers(nil)
				m.connect("login")
				require.Equal(t, types.ConnectionStatusConnected, m.pageAsks("login"))
			})
		})
	}
}

// The login was good until the plugin died: it is run once, and what comes of it is not tried again.
func TestALoginThatFailsWhileItComesBackIsNotRepeated(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMortal(t, "login")
		m.connect("login")
		m.answers(refusesLogin)

		m.dies()
		synctest.Wait()
		require.Equal(t, []string{"login"}, m.took())
		require.Equal(t, types.ConnectionStatusUnauthorized, m.pageAsks("login"))

		m.dies()
		time.Sleep(time.Hour)
		synctest.Wait()
		require.Empty(t, m.took())
	})
}

func TestAPageThatFindsAConnectionComingBackWaitsAndStartsNone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMortal(t, "on")
		m.connect("on")
		release := make(chan struct{})
		m.answers(func(context.Context, string) error { <-release; return nil })

		m.dies()
		require.Equal(t, types.ConnectionStatusPending, m.state("on").Readiness, "from the first list")
		require.Equal(t, types.ConnectionStatusPending, m.pageAsks("on"))
		synctest.Wait()
		require.Equal(t, types.ConnectionStatusPending, m.pageAsks("on"), "while it is started")
		close(release)
		synctest.Wait()
		require.Equal(t, types.ConnectionStatusConnected, m.pageAsks("on"))
		require.Equal(t, []string{"on"}, m.took())
	})
}

func TestAStartOfAnybodysDuringThePauseIsTheOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMortal(t, "on")
		m.connect("on")
		m.dies()
		synctest.Wait()
		m.dies() // The second death: the host waits.
		synctest.Wait()
		m.took()

		_, err := m.ctrl.StartConnection(testInvocationContext(), comebackPlugin, "on")
		require.NoError(t, err)
		time.Sleep(time.Hour)
		synctest.Wait()
		require.Equal(t, []string{"on"}, m.took())
	})
}

func TestACancelDuringThePauseHoldsTheConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMortal(t, "on")
		m.connect("on")
		m.dies()
		synctest.Wait()
		m.dies()
		synctest.Wait()
		m.took()
		require.Equal(t, types.ConnectionStatusPending, m.pageAsks("on"))

		require.NoError(t, m.wrap.CancelConnection(testInvocationContext(), comebackPlugin, "on"))
		time.Sleep(time.Hour)
		synctest.Wait()
		require.Empty(t, m.took())
		require.True(t, m.state("on").Held)
		require.NotEqual(t, types.ConnectionStatusPending, m.state("on").Readiness)
	})
}

// A person's disconnect during the pause stays theirs when the plugin dies once more.
func TestTheHoldOfAPersonIsNotTakenOver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMortal(t, "on")
		m.connect("on")
		for range comebackPauses() {
			m.dies()
			synctest.Wait()
		}
		_, err := m.wrap.DisconnectConnection(testInvocationContext(), comebackPlugin, "on", false)
		require.NoError(t, err)

		m.dies()
		synctest.Wait()
		require.True(t, m.state("on").Held)
		require.Equal(t, types.ConnectionStatusDisconnected, m.state("on").Readiness)
	})
}

func TestAPluginThatKeepsStoppingIsGivenLongerPausesAndThenLeftToAPerson(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMortal(t, "on")
		m.connect("on")
		for _, pause := range comebackPauses() {
			m.dies()
			if pause > 0 {
				time.Sleep(pause - time.Nanosecond)
				synctest.Wait()
				require.Empty(t, m.took(), "before %s", pause)
				time.Sleep(time.Nanosecond)
			}
			synctest.Wait()
			require.Equal(t, []string{"on"}, m.took(), "after %s", pause)
		}

		m.dies()
		time.Sleep(time.Hour)
		synctest.Wait()
		require.Empty(t, m.took())
		state := m.state("on")
		require.True(t, state.Held, "a page starts none that is held")
		require.Equal(t, types.ConnectionStatusFailed, state.Readiness)
		require.Equal(t, pluginKeepsStopping, state.ReadinessError.Detail)
		m.agents()
		_, err := m.ctrl.StartConnection(invocation.ForAgent("session").Context(t.Context()), comebackPlugin, "on")
		require.ErrorIs(t, err, ErrPluginKeepsStopping, "it is no disconnect of a person")
		require.ErrorIs(t, m.ctrl.AgentStartRefused(t.Context(), comebackPlugin, "on"), ErrPluginKeepsStopping)

		m.connect("on")
		require.Equal(t, types.ConnectionStatusConnected, m.state("on").Readiness)
		m.reloads() // No death: neither a pause nor a hold.
		synctest.Wait()
		require.Equal(t, []string{"on"}, m.took())

		time.Sleep(comebackForget)
		m.dies()
		synctest.Wait()
		require.Equal(t, []string{"on"}, m.took(), "after a while without a death they count anew")
	})
}

// isGone ends the process while the host still works on what it began for it, and the manager has not loaded the plugin again.
func (m *mortal) isGone() *pluginState {
	m.t.Helper()
	m.ctrl.pluginsMu.RLock()
	gone := m.ctrl.plugins[comebackPlugin]
	m.ctrl.pluginsMu.RUnlock()
	m.ctrl.PluginGone(comebackPlugin, true)
	require.NoError(m.t, m.ctrl.OnPluginStop(comebackPlugin, defaultMeta()))
	m.ends()
	synctest.Wait()
	return gone
}

// The start that brings the connection back runs as the plugin dies: it is still owed one.
func TestAStartThatEndsWithItsPluginIsStillOwed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMortal(t, "on")
		m.connect("on")
		m.answers(takes(time.Minute))
		m.dies()
		synctest.Wait()
		require.Equal(t, []string{"on"}, m.took())

		m.isGone()
		m.answers(nil)
		m.load()
		time.Sleep(comebackPauses()[1])
		synctest.Wait()
		require.Equal(t, []string{"on"}, m.took())
	})
}

// The plugin dies between its list and the starts that follow it: the list is empty then, and says nothing of what is owed.
func TestAPluginThatEndsBeforeItsConnectionsComeBackStillOwesThem(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMortal(t, "on")
		m.connect("on")
		gone := m.isGone()
		m.ctrl.bringBack(comebackPlugin, gone, []returning{{id: "on", expected: m.ctrl.expectStart(comebackPlugin, "on", false)}}, 0)

		m.load()
		synctest.Wait()
		require.Equal(t, []string{"on"}, m.took())
	})
}

// The host waits before the starts that follow a death. A wait of a process that has ended meanwhile takes nothing from what the next one owes.
func TestAWaitOfAnEndedProcessPaysNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMortal(t, "on")
		m.connect("on")
		for range comebackPauses() {
			m.dies()
			synctest.Wait()
		}
		m.took()
		time.Sleep(comebackPauses()[1]) // The wait after the second death ends in the process after the third.
		synctest.Wait()
		require.Empty(t, m.took())

		m.reloads()
		time.Sleep(comebackPauses()[2])
		synctest.Wait()
		require.Equal(t, []string{"on"}, m.took())
	})
}

// No start follows in a plugin that is gone: nobody is to read that one does.
func TestAStartIsNoLongerExpectedOnceItsPluginIsGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMortal(t, "on")
		m.connect("on")
		m.dies()
		synctest.Wait()
		m.dies() // The host waits before it starts the connection again.
		synctest.Wait()
		require.True(t, m.ctrl.FirstStartRuns(comebackPlugin, "on"))

		m.isGone()
		require.False(t, m.ctrl.FirstStartRuns(comebackPlugin, "on"))
	})
}

// The plugin dies again before its connections are back: they are still owed their start.
func TestADeathDuringThePauseLosesNoConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMortal(t, "on")
		m.connect("on")
		m.dies()
		synctest.Wait()
		m.dies()
		synctest.Wait()
		m.dies()
		m.took()
		time.Sleep(time.Hour)
		synctest.Wait()
		require.Equal(t, []string{"on"}, m.took())
	})
}

func TestManyConnectionsComeBackAFewAtATimeAndALoginThatWaitsHoldsUpNone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var ids []string
		for i := range 30 {
			ids = append(ids, string(rune('a'+i/10))+string(rune('0'+i%10)))
		}
		m := newMortal(t, ids...)
		m.connect(ids...)
		m.most.Store(0)
		m.answers(func(context.Context, string) error { time.Sleep(time.Second); return nil })
		m.dies()
		time.Sleep(time.Minute)
		synctest.Wait()
		require.Equal(t, ids, m.took())
		require.EqualValues(t, comebacksAtOnce, m.most.Load())

		time.Sleep(comebackForget)
		login := make(chan struct{})
		m.answers(func(_ context.Context, id string) error {
			if id < "b0" {
				<-login
			}
			return nil
		})
		m.dies()
		time.Sleep(time.Minute)
		synctest.Wait()
		require.Equal(t, ids, m.took(), "ten logins wait for a person, and all others are back")
		close(login)
		synctest.Wait()
	})
}

func TestAConnectionThatFailedToComeBackIsNotTriedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMortal(t, "on")
		m.connect("on")
		m.answers(func(context.Context, string) error { return errors.New("no route to host") })
		m.dies()
		time.Sleep(time.Hour)
		synctest.Wait()
		require.Equal(t, []string{"on"}, m.took())
		require.Equal(t, types.ConnectionStatusFailed, m.state("on").Readiness)
	})
}

func TestWhatAWindowShowsComesBackFirst(t *testing.T) {
	ctrl := newTestController()
	ctrl.comebacks.plugins = map[string]*comeback{comebackPlugin: {on: map[string]bool{"a": false, "b": true, "c": false, "d": true}}}
	back, _, _ := ctrl.comingBack(comebackPlugin, &pluginState{})
	var order []string
	for _, one := range back {
		order = append(order, one.id)
	}
	require.Equal(t, []string{"b", "d", "a", "c"}, order)
}

// From the word that a start follows until that start is over nobody hears that the connection is stopped: a page would start it itself.
func TestAStartThatFollowsIsNeverReadAsStoppedBeforeItBegins(t *testing.T) {
	ctrl, _, plugin := newClientNaming(t)
	for range 200 { // The reader has to meet the instant in which the one word takes the place of the other.
		begun, goOn, over := make(chan struct{}), make(chan struct{}), make(chan error, 1)
		plugin.StartConnectionFunc = func(context.Context, string) (types.ConnectionStatus, error) {
			close(begun)
			<-goOn
			return answeredBy("1"), nil
		}
		expected := ctrl.expectStart("p1", "a", false)
		go func() {
			_, err := ctrl.StartConnection(testInvocationContext(), "p1", "a")
			over <- err
		}()
		stopped := 0
		for reads := true; reads; {
			select {
			case <-begun:
				reads = false
			default:
				if !ctrl.FirstStartRuns("p1", "a") {
					stopped++
				}
			}
		}
		close(goOn)
		require.NoError(t, <-over)
		expected.end()
		require.Zero(t, stopped, "it was read as stopped")
		_, err := ctrl.StopConnection(testInvocationContext(), "p1", "a")
		require.NoError(t, err)
	}
}
