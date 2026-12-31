package resource

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkresource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

func disconnectFixture(t *testing.T) (*controller, *ServiceWrapper, *atomic.Int32) {
	t.Helper()
	ctrl, _, provider := lifecycleCallFixture(t)
	starts := &atomic.Int32{}
	provider.StartConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
		starts.Add(1)
		return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &types.Connection{ID: id}}, nil
	}
	return ctrl, &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow)}, starts
}

func listedState(t *testing.T, ctrl *controller, id string) ConnectionState {
	t.Helper()
	states, err := ctrl.GetAllConnectionStates(testInvocationContext())
	require.NoError(t, err)
	for _, state := range states["p1"] {
		if state.Connection.ID == id {
			return state
		}
	}
	t.Fatalf("connection %q is not listed", id)
	return ConnectionState{}
}

// A person's Disconnect holds: a page of any window that finds the connection stopped asks for a start, and gets none.
func TestDisconnectedConnectionIsStartedForNoOneUntilConnected(t *testing.T) {
	ctrl, wrapper, starts := disconnectFixture(t)
	ctx := context.Background()
	_, err := wrapper.StartConnection(ctx, "p1", "p1-native")
	require.NoError(t, err)

	_, err = wrapper.DisconnectConnection(ctx, "p1", "p1-native", false)
	require.NoError(t, err)

	_, err = wrapper.StartConnection(ctx, "p1", "p1-native")
	require.ErrorContains(t, err, "The connection is disconnected.")
	require.EqualValues(t, 1, starts.Load(), "a page's start reached the plugin")
	_, err = ctrl.StartConnection(testInvocationContext(), "p1", "p1-native")
	require.ErrorContains(t, err, "The connection is disconnected.", "nor does the host's own start")
	require.True(t, listedState(t, ctrl, "p1-native").Held)

	_, err = wrapper.ConnectConnection(ctx, "p1", "p1-native")
	require.NoError(t, err)
	require.EqualValues(t, 2, starts.Load())
	require.False(t, listedState(t, ctrl, "p1-native").Held)
	_, err = wrapper.StartConnection(ctx, "p1", "p1-native")
	require.NoError(t, err, "after the person's Connect pages ask as before")
}

// Disconnecting one connection holds no other, and a stop that is not a person's holds nothing.
func TestOnlyThePersonsDisconnectHolds(t *testing.T) {
	ctrl, wrapper, _ := disconnectFixture(t)
	ctx := context.Background()
	_, err := wrapper.StartConnection(ctx, "p1", "p1-native")
	require.NoError(t, err)
	_, err = wrapper.StopConnection(ctx, "p1", "p1-native")
	require.NoError(t, err)
	require.False(t, listedState(t, ctrl, "p1-native").Held)
	_, err = wrapper.StartConnection(ctx, "p1", "p1-native")
	require.NoError(t, err)
}

// A disconnect of a connection in use that finds nothing running does nothing, so it holds nothing; one that asked and stopped holds.
func TestDisconnectInUseHoldsOnlyWhatItStopped(t *testing.T) {
	ctrl, wrapper, _ := disconnectFixture(t)
	ctx := context.Background()
	ran := false
	wrapper.PrepareEnd = func(context.Context, string, string, string, string) (func(), bool, error) {
		return func() {}, ran, nil
	}
	_, err := wrapper.StartConnection(ctx, "p1", "p1-native")
	require.NoError(t, err)

	stopped, err := wrapper.DisconnectConnection(ctx, "p1", "p1-native", true)
	require.NoError(t, err)
	require.False(t, stopped)
	require.False(t, listedState(t, ctrl, "p1-native").Held)

	ran = true
	stopped, err = wrapper.DisconnectConnection(ctx, "p1", "p1-native", true)
	require.NoError(t, err)
	require.True(t, stopped)
	require.True(t, listedState(t, ctrl, "p1-native").Held)
}

// Windows hear of the hold before the stop begins, so that they hide the connection's pages before anything they read ends.
func TestTheHoldIsSaidBeforeAnythingOfTheConnectionStops(t *testing.T) {
	ctrl, wrapper, _ := disconnectFixture(t)
	emitter := newRecordingEmitter()
	ctrl.emitter = emitter
	ctx := context.Background()
	_, err := wrapper.StartConnection(ctx, "p1", "p1-native")
	require.NoError(t, err)

	_, err = wrapper.DisconnectConnection(ctx, "p1", "p1-native", false)
	require.NoError(t, err)

	var said []string
	for _, event := range emitter.Events() {
		switch payload := event.Data[0].(type) {
		case ConnectionHeldPayload:
			said = append(said, fmt.Sprintf("held %t %s", payload.Held, payload.ConnectionID))
		case ConnectionStatusPayload:
			if payload.Status == "DISCONNECTED" {
				said = append(said, "disconnected "+payload.ConnectionID)
			}
		}
	}
	require.Equal(t, []string{"held true p1-native", "disconnected p1-native"}, said)
}

// The same order for who hears of stops in the host, as the terminals do: what they end reads that the connection is held.
func TestTheHoldIsSaidBeforeTheHostHearsOfTheStop(t *testing.T) {
	ctrl, emitter := newTestControllerWithEmitter(t)
	told := 0
	ctrl.OnConnectionStopped(func(_, _ string) {
		told++
		require.Equal(t, 1, emitter.CountEvents(EventConnectionHeld))
	})
	var lookedAt []string // The creates on it.
	ctrl.tellRuns = func(_, connection string) { lookedAt = append(lookedAt, connection) }
	ctrl.HoldConnection("p1", "p1-native")
	require.Equal(t, 1, told)
	require.Equal(t, []string{"p1-native"}, lookedAt)
}

// A plugin keeps the client of a started connection, and with it the login that was read when it started. A start alone joins that client, so
// after a refused login the connection is stopped first. One whose login is good is only joined.
func TestAStartAfterARefusedLoginBeginsAnew(t *testing.T) {
	for _, start := range []func(*ServiceWrapper) error{
		func(w *ServiceWrapper) error {
			_, err := w.StartOverConnection(context.Background(), "p1", "p1-native")
			return err
		},
		func(w *ServiceWrapper) error {
			_, err := w.ConnectConnection(context.Background(), "p1", "p1-native")
			return err
		},
	} {
		ctrl, _, provider := lifecycleCallFixture(t)
		wrapper := &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow)}
		var did []string
		login, held := "old", ""
		status := func(id string) types.ConnectionStatus {
			state := types.ConnectionStatusConnected
			if held == "" {
				state = types.ConnectionStatusDisconnected
			} else if held != login {
				state = types.ConnectionStatusUnauthorized
			}
			return types.ConnectionStatus{Status: state, Connection: &types.Connection{ID: id}}
		}
		provider.StartConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
			did = append(did, "start")
			if held == "" {
				held = login
			}
			return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &types.Connection{ID: id}}, nil
		}
		provider.StopConnectionFunc = func(_ context.Context, id string) (types.Connection, error) {
			did, held = append(did, "stop"), ""
			return types.Connection{ID: id}, nil
		}
		provider.CheckConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) { return status(id), nil }

		require.NoError(t, start(wrapper))
		require.NoError(t, start(wrapper))
		require.Equal(t, []string{"start", "start"}, did, "a good login was started anew")
		login = "new"
		require.NoError(t, start(wrapper))
		require.Equal(t, []string{"start", "start", "stop", "start"}, did)
		require.Equal(t, "new", held)

		// The person is asked about what that ends. After a no the login is refused as before, and nothing failed.
		login, did = "newer", nil
		var answer error
		wrapper.PrepareRestart = func(context.Context, string, string, string, string) (func(), error) {
			return func() { did = append(did, "release") }, answer
		}
		answer = errors.New("no window")
		require.ErrorContains(t, start(wrapper), "no window")
		answer = sdkresource.NewError(apperror.CodeDeclined, "no")
		require.NoError(t, start(wrapper))
		require.Empty(t, did)
		answer = nil
		require.NoError(t, start(wrapper))
		require.Equal(t, []string{"stop", "release", "start"}, did)
		// Problems counts a connection as left off by the hold alone: the stop of a sign-in makes none, so no loss is wiped.
		require.False(t, listedState(t, ctrl, "p1-native").Held)
	}
}

// refusedLogin is a started connection whose login is refused. Its plugin answers the next checks once so many wait for them.
func refusedLogin(t *testing.T, checks int) (*ServiceWrapper, *mockProvider, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	ctrl, _, provider := lifecycleCallFixture(t)
	stops, starts := &atomic.Int32{}, &atomic.Int32{}
	provider.StopConnectionFunc = func(_ context.Context, id string) (types.Connection, error) {
		stops.Add(1)
		return types.Connection{ID: id}, nil
	}
	provider.StartConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
		starts.Add(1)
		return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &types.Connection{ID: id}}, nil
	}
	var asked sync.WaitGroup
	asked.Add(checks)
	provider.CheckConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
		refused := stops.Load() == 0
		asked.Done()
		asked.Wait()
		state := types.ConnectionStatusConnected
		if refused {
			state = types.ConnectionStatusUnauthorized
		}
		return types.ConnectionStatus{Status: state, Connection: &types.Connection{ID: id}}, nil
	}
	return &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow)}, provider, stops, starts
}

// Two windows can press at the same moment, and both hear that the login is refused. The good client of the one is not stopped for the other.
func TestTwoSignInsAreOne(t *testing.T) {
	wrapper, _, stops, _ := refusedLogin(t, 2)
	said := make(chan types.ConnectionStatus, 2)
	for range 2 {
		go func() {
			status, _ := wrapper.ConnectConnection(context.Background(), "p1", "p1-native")
			said <- status
		}()
	}
	for range 2 {
		require.Equal(t, types.ConnectionStatusConnected, (<-said).Status)
	}
	require.EqualValues(t, 1, stops.Load())
}

// The question can stand behind another window. One that presses there brings it to the front, and asks nothing of its own.
func TestASecondPressRaisesTheOpenQuestion(t *testing.T) {
	wrapper, _, stops, _ := refusedLogin(t, 2)
	asked, raised := &atomic.Int32{}, make(chan string, 2)
	wrapper.RaiseQuestion = func(_, connection string) { raised <- connection }
	wrapper.PrepareRestart = func(context.Context, string, string, string, string) (func(), error) {
		asked.Add(1)
		require.Equal(t, "p1-native", <-raised)
		return func() {}, nil
	}
	said := make(chan types.ConnectionStatus, 2)
	for range 2 {
		go func() {
			status, _ := wrapper.ConnectConnection(context.Background(), "p1", "p1-native")
			said <- status
		}()
	}
	for range 2 {
		require.Equal(t, types.ConnectionStatusConnected, (<-said).Status)
	}
	require.EqualValues(t, 1, asked.Load())
	require.EqualValues(t, 1, stops.Load())
	require.Empty(t, raised, "the first press raised its own question")
}

type closingWindow struct {
	application.Window
	id     uint
	closed []func(*application.WindowEvent)
}

func (w *closingWindow) ID() uint { return w.id }

func (w *closingWindow) OnWindowEvent(_ events.WindowEventType, f func(*application.WindowEvent)) func() {
	w.closed = append(w.closed, f)
	return func() {}
}

// The window that asked first can close while another one waits. A yes is then for the one that is there.
func TestAYesCountsForTheWindowThatStillWaits(t *testing.T) {
	wrapper, _, stops, starts := refusedLogin(t, 2)
	wrapper.Realm = invocation.NewWindowRealm(nil)
	joined, asked, yes := make(chan struct{}), make(chan int, 1), make(chan struct{})
	wrapper.RaiseQuestion = func(string, string) { close(joined) }
	wrapper.PrepareRestart = func(ctx context.Context, _, _, _, _ string) (func(), error) {
		window, _ := ctx.Value(application.WindowKey).(*closingWindow)
		asked <- int(window.id)
		<-yes
		return func() {}, nil
	}
	type answer struct {
		window int
		status types.ConnectionStatus
		err    error
	}
	windows, said := []*closingWindow{{id: 0}, {id: 1}}, make(chan answer, 2)
	closes := make([]context.CancelFunc, 2)
	for i, window := range windows {
		var ctx context.Context
		ctx, closes[i] = context.WithCancel(context.WithValue(context.Background(), application.WindowKey, application.Window(window)))
		defer closes[i]()
		go func() {
			status, err := wrapper.ConnectConnection(ctx, "p1", "p1-native")
			said <- answer{i, status, err}
		}()
	}
	first := <-asked
	<-joined
	for _, f := range windows[first].closed {
		f(nil)
	}
	closes[first]()
	require.Equal(t, first, (<-said).window)
	close(yes)
	got := <-said
	require.NoError(t, got.err)
	require.Equal(t, types.ConnectionStatusConnected, got.status.Status)
	require.EqualValues(t, 1, stops.Load())
	require.EqualValues(t, 1, starts.Load())
}

// A window that closes takes its question with it. Once the person said yes, the connection does not stay stopped.
func TestAClosingWindowEndsTheQuestionAndNotTheStart(t *testing.T) {
	wrapper, _, stops, _ := refusedLogin(t, 1)
	asked, answered := make(chan struct{}), make(chan error, 1)
	wrapper.PrepareRestart = func(ctx context.Context, _, _, _, _ string) (func(), error) {
		close(asked)
		<-ctx.Done()
		answered <- ctx.Err()
		return nil, ctx.Err()
	}
	ctx, closes := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	press := func(ctx context.Context) {
		_, err := wrapper.ConnectConnection(ctx, "p1", "p1-native")
		ended <- err
	}
	go press(ctx)
	<-asked
	closes()
	require.ErrorIs(t, <-ended, context.Canceled)
	require.ErrorIs(t, <-answered, context.Canceled)
	require.Zero(t, stops.Load())

	wrapper, provider, stops, starts := refusedLogin(t, 1)
	stopping, goOn := make(chan struct{}), make(chan struct{})
	stop := provider.StopConnectionFunc
	provider.StopConnectionFunc = func(ctx context.Context, id string) (types.Connection, error) {
		close(stopping)
		<-goOn
		return stop(ctx, id)
	}
	ctx, closes = context.WithCancel(context.Background())
	go press(ctx)
	<-stopping
	closes()
	require.ErrorIs(t, <-ended, context.Canceled)
	close(goOn)
	require.Eventually(t, func() bool { return starts.Load() == 1 }, 10*time.Second, time.Millisecond)
	require.EqualValues(t, 1, stops.Load())
}

// A page starts a connection that it finds stopped, by itself, and an agent's call starts one too. Neither does it again where the login was refused: a
// login program would run each time. That is left to a person.
func TestAStartThatNobodyPressedMakesNoNewLogin(t *testing.T) {
	ctrl, _, provider := lifecycleCallFixture(t)
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
	starts, refused := 0, true
	provider.StartConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
		starts++
		if refused {
			return types.ConnectionStatus{}, sdkresource.NewError("UNAUTHORIZED", "")
		}
		return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &types.Connection{ID: id}}, nil
	}
	provider.CheckConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
		return types.ConnectionStatus{Status: types.ConnectionStatusDisconnected, Connection: &types.Connection{ID: id}}, nil
	}
	wrapper := &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow)}
	ctx, agent := context.Background(), invocation.ForAgent("session").Context(context.Background())
	check := func() types.ConnectionStatusCode {
		status, err := wrapper.CheckConnection(ctx, "p1", "p1-native")
		require.NoError(t, err)
		return status.Status
	}
	require.Equal(t, types.ConnectionStatusDisconnected, check())
	_, err := ctrl.StartConnection(agent, "p1", "p1-native")
	require.Error(t, err)
	require.Equal(t, 1, starts, "the first start of an agent is made")

	require.Equal(t, types.ConnectionStatusUnauthorized, check(), "a page takes the connection for one that it can start")
	_, err = ctrl.StartConnection(agent, "p1", "p1-native")
	require.Equal(t, "UNAUTHORIZED", sdkresource.ErrorCode(err))
	require.Equal(t, 1, starts, "an agent made a login after one that was refused")

	refused = false
	status, err := wrapper.ConnectConnection(ctx, "p1", "p1-native")
	require.NoError(t, err)
	require.Equal(t, types.ConnectionStatusConnected, status.Status)
	_, err = ctrl.StartConnection(agent, "p1", "p1-native")
	require.NoError(t, err)
	require.Equal(t, 3, starts)
}

// Nobody has to press for an agent once the login is good again. Its call looks whether it is, and makes no login for that.
func TestAnAgentGoesOnWhenTheLoginIsGoodAgain(t *testing.T) {
	ctrl, _, provider := lifecycleCallFixture(t)
	now := time.Now()
	ctrl.health.now = func() time.Time { return now }
	ctrl.health.after = func(time.Duration, func()) func() { return func() {} }
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
	starts, checks, said, replaced := 0, 0, types.ConnectionStatusUnauthorized, false
	provider.StartConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
		starts++
		return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &types.Connection{ID: id}}, nil
	}
	provider.CheckConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
		checks++
		if replaced {
			return types.ConnectionStatus{}, sdkresource.NewError(scopeCodeResetRequired, "")
		}
		return types.ConnectionStatus{Status: said, Connection: &types.Connection{ID: id}}, nil
	}
	require.NoError(t, startCall(ctrl, "p1", "p1-native")())
	for range 2 {
		_, err := ctrl.CheckConnection(testInvocationContext(), "p1", "p1-native")
		require.NoError(t, err)
		now = now.Add(healthRetryFirst)
	}
	require.NotNil(t, ctrl.LoginRefused("p1", "p1-native"))
	call := func() string {
		_, err := ctrl.StartConnection(invocation.ForAgent("session").Context(context.Background()), "p1", "p1-native")
		return sdkresource.ErrorCode(err)
	}
	checks = 0
	for range 5 {
		require.Equal(t, "UNAUTHORIZED", call())
	}
	require.Equal(t, 1, checks, "an agent that tries again and again asks each time")
	require.Equal(t, 1, starts)

	said = types.ConnectionStatusConnected
	now = now.Add(healthRetryLongest)
	require.Empty(t, call())
	require.Equal(t, 2, starts)
	require.Nil(t, ctrl.LoginRefused("p1", "p1-native"), "the windows are not told that it is good again")

	// Another cluster can stand behind the same address by then. That is for a person.
	said = types.ConnectionStatusUnauthorized
	for range 2 {
		_, err := ctrl.CheckConnection(testInvocationContext(), "p1", "p1-native")
		require.NoError(t, err)
		now = now.Add(healthRetryLongest)
	}
	replaced = true
	require.NotEmpty(t, call())
	require.Equal(t, 2, starts)
	_, moved := ctrl.move("p1", "p1-native")
	require.True(t, moved, "nobody is asked about the cluster that was replaced")
}

// Every window starts a connection that it finds stopped, and the starts wait for each other. One login that is refused answers them all.
func TestStartsThatWaitedForARefusedLoginMakeNone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider := lifecycleCallFixture(t)
		var starts atomic.Int32
		goOn := make(chan struct{})
		provider.StartConnectionFunc = func(context.Context, string) (types.ConnectionStatus, error) {
			starts.Add(1)
			<-goOn
			return types.ConnectionStatus{}, sdkresource.NewError("UNAUTHORIZED", "")
		}
		provider.CheckConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
			return types.ConnectionStatus{Status: types.ConnectionStatusDisconnected, Connection: &types.Connection{ID: id}}, nil
		}
		wrapper := &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow)}
		said := make(chan error, 5)
		press := func() {
			_, err := wrapper.ConnectConnection(context.Background(), "p1", "p1-native")
			said <- err
		}
		for range 3 {
			go press()
		}
		synctest.Wait() // A page that came before every press would hear that one is under way.
		for range 2 {
			go func() {
				_, err := wrapper.StartConnection(context.Background(), "p1", "p1-native")
				said <- err
			}()
		}
		synctest.Wait()
		close(goOn)
		for range 5 {
			require.Equal(t, "UNAUTHORIZED", sdkresource.ErrorCode(<-said))
		}
		require.EqualValues(t, 1, starts.Load())

		// A press afterwards is a new one.
		press()
		require.EqualValues(t, 2, starts.Load())
	})
}

// A login program can wait for a person who closed its page. The connection says so, and only a press of theirs ends that login and begins another.
func TestALoginThatIsNotDoneIsToldAndStartsOverAtAPress(t *testing.T) {
	ctrl, emitter, provider := lifecycleCallFixture(t)
	ctrl.health.after = func(time.Duration, func()) func() { return func() {} }
	var did []string
	said, details := types.ConnectionStatusConnected, "Logging in"
	provider.StopConnectionFunc = func(_ context.Context, id string) (types.Connection, error) {
		did, said = append(did, "stop"), types.ConnectionStatusConnected
		return types.Connection{ID: id}, nil
	}
	provider.StartConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
		did = append(did, "start")
		return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &types.Connection{ID: id}}, nil
	}
	provider.CheckConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
		return types.ConnectionStatus{Status: said, Details: details, Connection: &types.Connection{ID: id}}, nil
	}
	wrapper := &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow)}
	ctx := context.Background()
	check := func() {
		_, err := wrapper.CheckConnection(ctx, "p1", "p1-native")
		require.NoError(t, err)
	}
	told := func() string {
		state := ConnectionState{Connection: types.Connection{ID: "p1-native"}, Readiness: types.ConnectionStatusConnected}
		ctrl.withHealth("p1", &state)
		require.Equal(t, types.ConnectionStatusConnected, state.Readiness, "what is on the pages would go")
		return state.Pending
	}
	_, err := wrapper.StartConnection(ctx, "p1", "p1-native")
	require.NoError(t, err)
	check()
	require.Empty(t, told())
	details = "Waking up"
	said = types.ConnectionStatusPending
	before := len(emitter.Events())
	check()
	require.Equal(t, "connecting", told())
	require.False(t, ctrl.LoginPending("p1", "p1-native"))
	details = "Logging in"
	check()
	require.Equal(t, "login", told())
	require.Greater(t, len(emitter.Events()), before, "no window reads the list again")

	did = nil
	_, err = wrapper.StartConnection(ctx, "p1", "p1-native")
	require.NoError(t, err)
	require.Equal(t, []string{"start"}, did, "a page that opened ended a login")
	said = types.ConnectionStatusPending
	check()
	did = nil
	_, err = wrapper.StartOverConnection(ctx, "p1", "p1-native")
	require.NoError(t, err)
	require.Equal(t, []string{"stop", "start"}, did)
	check()
	require.Empty(t, told())
}

// The login goes on after a start that gave up waiting for it. Every window can press, and only the first press ends it.
func TestAStartThatGaveUpOnALoginStartsOverOnce(t *testing.T) {
	ctrl, _, provider := lifecycleCallFixture(t)
	var did []string
	provider.StopConnectionFunc = func(_ context.Context, id string) (types.Connection, error) {
		did = append(did, "stop")
		return types.Connection{ID: id}, nil
	}
	provider.StartConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
		did = append(did, "start")
		if len(did) == 1 {
			return types.ConnectionStatus{}, sdkresource.NewError("CONFLICT", "The login command has not finished.")
		}
		return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &types.Connection{ID: id}}, nil
	}
	wrapper := &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow)}
	_, err := wrapper.ConnectConnection(context.Background(), "p1", "p1-native")
	require.Error(t, err)
	did = []string{"gave up"}
	for range 2 {
		_, err = wrapper.StartOverConnection(context.Background(), "p1", "p1-native")
		require.NoError(t, err)
	}
	require.Equal(t, []string{"gave up", "stop", "start", "start"}, did)
}

// A first login can wait a minute for a person who changed their mind.
func TestADisconnectEndsTheStartThatRuns(t *testing.T) {
	ctrl, _, provider := lifecycleCallFixture(t)
	begun := make(chan struct{})
	provider.StartConnectionFunc = func(ctx context.Context, _ string) (types.ConnectionStatus, error) {
		close(begun)
		<-ctx.Done()
		return types.ConnectionStatus{}, ctx.Err()
	}
	stopped := false
	provider.StopConnectionFunc = func(_ context.Context, id string) (types.Connection, error) {
		stopped = true
		return types.Connection{ID: id}, nil
	}
	wrapper := &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow)}
	ended := make(chan error, 1)
	go func() {
		_, err := wrapper.ConnectConnection(context.Background(), "p1", "p1-native")
		ended <- err
	}()
	<-begun
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := wrapper.DisconnectConnection(ctx, "p1", "p1-native", false)
	require.NoError(t, err)
	require.True(t, stopped)
	require.Error(t, <-ended)
	ctrl.connsMu.RLock()
	defer ctrl.connsMu.RUnlock()
	require.Nil(t, ctrl.startFailures["p1"]["p1-native"], "a start that a person ended is no failure")
}

// cancelWindow is the host's window for the question of an end.
type cancelWindow struct {
	shown  chan access.Confirmation
	answer chan bool
}

func (w cancelWindow) ApproveEnd(ctx context.Context, c access.Confirmation, _ <-chan access.EndChange) (bool, error) {
	w.shown <- c
	select {
	case yes := <-w.answer:
		return yes, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

// Cancel ends the start and says so to every window that waits for it, or says why not. It asks as the host does (actions.Endings), and only about
// what no yes was given for.
//
//nolint:gocognit // One table over every start, moment and number of windows.
func TestACancelDoesWhatItSaysOrSaysWhyNot(t *testing.T) {
	type moment string
	const open, running, done moment = "the question is open", "the start runs", "it is just done"
	starts := map[string]struct {
		state  types.ConnectionStatusCode
		press  func(w *ServiceWrapper) error
		asks   bool // before it stops what is up
		leaves bool // what is up stays up, and a Cancel would end it
	}{
		"a first start": {types.ConnectionStatusDisconnected, func(w *ServiceWrapper) error {
			_, err := w.ConnectConnection(context.Background(), "p1", "p1-native")
			return err
		}, false, false},
		"Sign in": {types.ConnectionStatusUnauthorized, func(w *ServiceWrapper) error {
			_, err := w.ConnectConnection(context.Background(), "p1", "p1-native")
			return err
		}, true, false},
		"Start over": {types.ConnectionStatusPending, func(w *ServiceWrapper) error {
			_, err := w.StartOverConnection(context.Background(), "p1", "p1-native")
			return err
		}, true, false},
		"a restart": {types.ConnectionStatusConnected, func(w *ServiceWrapper) error {
			_, err := w.Ctrl.StartConnection(w.realmContext(context.Background()), "p1", "p1-native")
			return err
		}, false, true},
	}
	for name, start := range starts {
		for _, when := range []moment{open, running, done} {
			for _, windows := range []int{1, 2} {
				if when == open && !start.asks {
					continue
				}
				t.Run(fmt.Sprintf("%s, %s, %d windows", name, when, windows), func(t *testing.T) {
					ctrl, _, provider := lifecycleCallFixture(t)
					window := cancelWindow{shown: make(chan access.Confirmation, 1), answer: make(chan bool)}
					endings := ctrl.Endings(window)
					var up atomic.Bool
					up.Store(start.asks || start.leaves)
					endings.AlsoEnds = func(string, string) actions.AlsoEnds {
						if up.Load() {
							return actions.AlsoEnds{{Noun: "terminal", Count: 2}}
						}
						return nil
					}
					joined := make(chan struct{}, windows)
					w := &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow), PrepareEnd: endings.PrepareConnection, PrepareRestart: endings.PrepareRestart}
					w.RaiseQuestion = func(string, string) { joined <- struct{}{} }
					var stops atomic.Int32
					begun, finish := make(chan struct{}, windows), make(chan struct{})
					checked := make(chan struct{}, windows+1)
					provider.CheckConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
						checked <- struct{}{}
						return types.ConnectionStatus{Status: start.state, Details: "Logging in", Connection: &types.Connection{ID: id}}, nil
					}
					provider.StopConnectionFunc = func(_ context.Context, id string) (types.Connection, error) {
						stops.Add(1)
						up.Store(false)
						return types.Connection{ID: id}, nil
					}
					connected := func(id string) types.ConnectionStatus {
						return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &types.Connection{ID: id}}
					}
					provider.StartConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) { return connected(id), nil }
					_, err := ctrl.StartConnection(w.realmContext(context.Background()), "p1", "p1-native")
					require.NoError(t, err)
					_, err = w.CheckConnection(context.Background(), "p1", "p1-native")
					require.NoError(t, err)
					<-checked
					provider.StartConnectionFunc = func(ctx context.Context, id string) (types.ConnectionStatus, error) {
						begun <- struct{}{}
						select {
						case <-finish:
							return connected(id), nil
						case <-ctx.Done():
							return types.ConnectionStatus{}, ctx.Err()
						}
					}

					ended := make(chan error, windows)
					for range windows {
						go func() { ended <- start.press(w) }()
					}
					if name == "a first start" {
						for range windows {
							<-checked // A press that comes after the Cancel is another one.
						}
					}
					if start.asks {
						require.Equal(t, "Sign in again?", (<-window.shown).Title)
						for range windows - 1 {
							<-joined
						}
						if when != open {
							window.answer <- true
						}
					}
					if when != open {
						<-begun
					}
					before := stops.Load()
					if when == done {
						close(finish)
						for range windows {
							require.NoError(t, <-ended)
						}
						refused := apperror.ForResource(w.CancelConnection(context.Background(), "p1", "p1-native"), "")
						require.NotNil(t, refused)
						require.Equal(t, "The start has already ended.", refused.Detail)
						require.Equal(t, before, stops.Load())
						require.False(t, ctrl.connectionHeld("p1", "p1-native"))
						return
					}

					cancelled := make(chan error, 1)
					press := func() { cancelled <- w.CancelConnection(context.Background(), "p1", "p1-native") }
					if when == running && start.leaves {
						go press()
						question := <-window.shown
						require.Equal(t, [2]string{"Disconnect?", "2 terminals"}, [2]string{question.Title, question.AlsoEnds})
						window.answer <- false
						require.Equal(t, apperror.CodeDeclined, apperror.ForResource(<-cancelled, "").Code)
						require.Empty(t, ended, "a no ended the start")
						go press()
						<-window.shown
						window.answer <- true
					} else {
						go press()
					}
					select {
					case err = <-cancelled:
						require.NoError(t, err)
					case question := <-window.shown:
						t.Fatalf("asked again: %+v", question)
					}
					for range windows {
						select {
						case err = <-ended:
							// One that waited behind the start hears that the connection was disconnected.
							require.Contains(t, []string{"CANCELLED", "CONNECTION_ERROR"}, requireAppError(t, err).Code)
						case <-time.After(5 * time.Second):
							t.Fatal("a window goes on waiting")
						}
					}
					require.Equal(t, when == running, ctrl.connectionHeld("p1", "p1-native"))
					if when == open {
						require.Zero(t, stops.Load(), "a cancel beside the question ended the connection")
						require.True(t, up.Load())
					} else {
						require.Equal(t, before+1, stops.Load())
					}
				})
			}
		}
	}
}

// A page's check waits no longer than the host's own: two that ran out of time would count as a server that does not answer.
func TestAPagesCheckWaitsNoLongerThanTheHosts(t *testing.T) {
	ctrl, _, provider := lifecycleCallFixture(t)
	provider.CheckConnectionFunc = func(ctx context.Context, id string) (types.ConnectionStatus, error) {
		until, ok := ctx.Deadline()
		require.True(t, ok)
		require.LessOrEqual(t, time.Until(until), healthProbeTimeout)
		return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &types.Connection{ID: id}}, nil
	}
	_, err := (&ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow)}).CheckConnection(context.Background(), "p1", "p1-native")
	require.NoError(t, err)
}

// A login can take longer than any check waits. It stays a login until the plugin says something else.
func TestACheckThatRunsOutOfTimeDuringALoginSaysNothingOfTheServer(t *testing.T) {
	h := newHealthHarness(t)
	wrapper := &ServiceWrapper{Ctrl: h.ctrl, Realm: invocation.NewScope(invocation.KindWindow)}
	var said types.ConnectionStatus
	var err error
	check := func(status types.ConnectionStatus, answer error) ConnectionState {
		h.mu.Lock()
		h.answer = func(context.Context) (types.ConnectionStatus, error) { return status, answer }
		h.mu.Unlock()
		said, err = wrapper.CheckConnection(context.Background(), "p1", "c1")
		state := ConnectionState{Connection: types.Connection{ID: "c1"}, Readiness: types.ConnectionStatusConnected}
		h.ctrl.withHealth("p1", &state)
		return state
	}
	// The words are the plugin's own. One from before the field says it by them.
	require.Equal(t, "connecting", check(types.ConnectionStatus{Status: types.ConnectionStatusPending, Details: "Waking up"}, nil).Pending)
	require.Equal(t, "login", check(types.ConnectionStatus{Status: types.ConnectionStatusPending, Details: "Logging in"}, nil).Pending)
	require.Equal(t, "connecting", check(types.ConnectionStatus{Status: types.ConnectionStatusPending}, nil).Pending)
	require.Equal(t, "login", check(types.ConnectionStatus{Status: types.ConnectionStatusPending, Details: "Anmeldung", WaitsFor: types.ConnectionWaitsForLogin}, nil).Pending)
	for _, late := range []struct {
		status types.ConnectionStatus
		err    error
	}{
		{types.ConnectionStatus{}, context.DeadlineExceeded},
		{types.ConnectionStatus{}, sdkresource.NewError("TIMEOUT", "")},
		{types.ConnectionStatus{Status: types.ConnectionStatusTimeout}, nil},
	} {
		for range 3 {
			h.timers.mu.Lock()
			h.timers.clock = h.timers.clock.Add(time.Minute)
			h.timers.mu.Unlock()
			state := check(late.status, late.err)
			require.Equal(t, types.ConnectionStatusConnected, state.Readiness)
			require.Equal(t, "login", state.Pending)
			require.NoError(t, err, "the window that asked hears of a server that does not answer")
			require.Equal(t, types.ConnectionStatusPending, said.Status)
			require.Equal(t, types.ConnectionWaitsForLogin, said.WaitsFor)
		}
	}
	for range 3 {
		h.timers.mu.Lock()
		h.timers.clock = h.timers.clock.Add(time.Minute)
		h.timers.mu.Unlock()
		check(types.ConnectionStatus{Status: types.ConnectionStatusUnavailable}, nil)
	}
	require.Equal(t, types.ConnectionStatusFailed, check(types.ConnectionStatus{Status: types.ConnectionStatusTimeout}, nil).Readiness, "the plugin said that the server does not answer")
}

// A plugin answers a check of a connection that starts only when the start is over. A page that opens meanwhile hears that it is under way.
func TestACheckDuringAFirstStartSaysThatItIsUnderWay(t *testing.T) {
	ctrl, _, provider := lifecycleCallFixture(t)
	begun, finish := make(chan struct{}), make(chan struct{})
	provider.StartConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
		close(begun)
		<-finish
		return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &types.Connection{ID: id}}, nil
	}
	provider.CheckConnectionFunc = func(ctx context.Context, id string) (types.ConnectionStatus, error) {
		select {
		case <-finish:
			return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &types.Connection{ID: id}}, nil
		case <-ctx.Done():
			return types.ConnectionStatus{}, ctx.Err()
		}
	}
	wrapper := &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow)}
	started := make(chan error, 1)
	go func() {
		_, err := wrapper.StartConnection(context.Background(), "p1", "p1-native")
		started <- err
	}()
	<-begun
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	status, err := wrapper.CheckConnection(ctx, "p1", "p1-native")
	require.NoError(t, err)
	require.Equal(t, types.ConnectionStatusPending, status.Status)
	close(finish)
	require.NoError(t, <-started)
	status, err = wrapper.CheckConnection(context.Background(), "p1", "p1-native")
	require.NoError(t, err)
	require.Equal(t, types.ConnectionStatusConnected, status.Status)
}

// A window that heard so asks again at the next word of the host. Every end of a start is one, also an end that no status tells, and by then the start is over.
func TestAFirstStartThatEndsWithoutAStatusIsTold(t *testing.T) {
	for name, closes := range map[string]bool{"the host refuses the catalog": false, "the window that started it closes": true} {
		t.Run(name, func(t *testing.T) {
			ctrl, emitter, provider := lifecycleCallFixture(t)
			provider.CatalogFunc = func(context.Context, sdkresource.CatalogRequest) (sdkresource.Catalog, error) {
				return sdkresource.Catalog{}, sdkresource.NewError("UNAVAILABLE", "no catalog")
			}
			ctx, shut := context.WithCancel(context.Background())
			defer shut()
			wrapper := &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow)}
			provider.StartConnectionFunc = func(ctx context.Context, id string) (types.ConnectionStatus, error) {
				status, err := wrapper.CheckConnection(context.Background(), "p1", "p1-native")
				require.NoError(t, err)
				require.Equal(t, types.ConnectionStatusPending, status.Status)
				if closes {
					shut()
					return types.ConnectionStatus{}, ctx.Err()
				}
				return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &types.Connection{ID: id}}, nil
			}
			before := len(emitter.Events())
			_, err := wrapper.StartConnection(ctx, "p1", "p1-native")
			require.Error(t, err)
			var told []string
			for _, event := range emitter.Events()[before:] {
				told = append(told, event.Key)
			}
			require.Contains(t, told, "p1/connection/sync")
			require.False(t, ctrl.FirstStartRuns("p1", "p1-native"))
		})
	}
}

// Whoever asks for a start, windows are told where it begins, and between the stop that belongs to it and its end nobody reads or hears that the
// connection is disconnected.
//
//nolint:gocognit // One table over every way to start, connected and failed.
func TestAConnectionThatIsBeingStartedIsNeverDisconnected(t *testing.T) {
	type rig struct {
		ctrl    *controller
		wrapper *ServiceWrapper
	}
	press := func(r rig) error {
		_, err := r.wrapper.ConnectConnection(context.Background(), "p1", "p1-native")
		return err
	}
	for name, one := range map[string]struct {
		isUp, isHeld, isRefused bool
		start                   func(rig) error
	}{
		"Connect":                    {start: press},
		"Connect after a disconnect": {isUp: true, isHeld: true, start: press},
		"Sign in":                    {isUp: true, isRefused: true, start: press},
		"Start over": {start: func(r rig) error {
			_, err := r.wrapper.StartOverConnection(context.Background(), "p1", "p1-native")
			return err
		}},
		"a page that opens": {start: func(r rig) error {
			_, err := r.wrapper.StartConnection(context.Background(), "p1", "p1-native")
			return err
		}},
		"an agent": {start: func(r rig) error {
			r.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
			_, err := r.ctrl.StartConnection(invocation.ForAgent("session").Context(context.Background()), "p1", "p1-native")
			return err
		}},
		"a restart for other credentials": {isUp: true, start: func(r rig) error {
			r.ctrl.SetCredentialSources(&bindingHook{
				fakeCredentialSources: newFakeCredentialSources(&callLog{}), binding: map[string]string{"p1-native": "other"}, recorded: map[string]attachedSet{},
			})
			_, err := r.ctrl.RestartRunningConnection(testInvocationContext(), "p1", "p1-native")
			return err
		}},
	} {
		for _, fails := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, fails %v", name, fails), func(t *testing.T) {
				ctrl, emitter, provider := lifecycleCallFixture(t)
				r := rig{ctrl, &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow)}}
				isRefused, looks := false, 0
				watch := false
				look := func(where string) {
					if watch {
						looks++
						state := listedState(t, ctrl, "p1-native")
						require.False(t, state.Held, where)
						require.Equal(t, types.ConnectionStatusPending, state.Readiness, where)
						require.Nil(t, state.ReadinessError, where)
					}
				}
				provider.CheckConnectionFunc = func(context.Context, string) (types.ConnectionStatus, error) {
					if isRefused {
						return types.ConnectionStatus{Status: types.ConnectionStatusUnauthorized}, nil
					}
					if ctrl.FirstStartRuns("p1", "p1-native") { // A page asks whether it has to start.
						look("at the check before the start")
					}
					return types.ConnectionStatus{Status: types.ConnectionStatusDisconnected}, nil
				}
				provider.StopConnectionFunc = func(_ context.Context, id string) (types.Connection, error) {
					if watch { // The list cannot be read while a stop runs.
						status, err := r.wrapper.CheckConnection(context.Background(), "p1", "p1-native")
						require.NoError(t, err)
						require.Equal(t, types.ConnectionStatusPending, status.Status, "in the stop")
					}
					return types.Connection{ID: id}, nil
				}
				provider.StartConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
					look("in the start")
					if watch && fails {
						return types.ConnectionStatus{Status: types.ConnectionStatusFailed}, nil
					}
					return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &types.Connection{ID: id}}, nil
				}
				if one.isUp {
					_, err := r.wrapper.StartConnection(context.Background(), "p1", "p1-native")
					require.NoError(t, err)
				}
				if one.isHeld {
					_, err := r.wrapper.DisconnectConnection(context.Background(), "p1", "p1-native", false)
					require.NoError(t, err)
				}
				isRefused = one.isRefused
				before := len(emitter.Events())
				watch = true
				require.NoError(t, one.start(r))
				watch = false
				require.Positive(t, looks)
				require.False(t, ctrl.FirstStartRuns("p1", "p1-native"))

				var told []string
				for _, event := range emitter.Events()[before:] {
					if payload, isStatus := event.Data[0].(ConnectionStatusPayload); isStatus {
						told = append(told, payload.Status)
						require.NotEmpty(t, payload.Name, payload.Status)
					} else if event.Key == "p1/connection/sync" {
						told = append(told, "sync")
					}
				}
				require.Contains(t, told, "PENDING")
				require.NotContains(t, told, "DISCONNECTED")
				if fails {
					require.Equal(t, "sync", told[len(told)-1], "who read the list during the start reads it again after it")
					require.Equal(t, types.ConnectionStatusFailed, listedState(t, ctrl, "p1-native").Readiness)
				} else {
					require.Contains(t, told, "CONNECTED")
				}
			})
		}
	}
}

// A press that comes to no start leaves nothing being started.
func TestAPressThatStartsNothingIsOver(t *testing.T) {
	ctrl, emitter, provider := lifecycleCallFixture(t)
	wrapper := &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow)}
	ctx, shut := context.WithCancel(context.Background())
	provider.CheckConnectionFunc = func(context.Context, string) (types.ConnectionStatus, error) {
		shut()
		return types.ConnectionStatus{Status: types.ConnectionStatusDisconnected}, nil
	}
	_, err := wrapper.ConnectConnection(ctx, "p1", "p1-native")
	require.Error(t, err)
	require.False(t, ctrl.FirstStartRuns("p1", "p1-native"))
	told := emitter.Events()
	require.Equal(t, "p1/connection/sync", told[len(told)-1].Key)
}

// A failure stands while the connection is tried again and nobody pressed anything: every try would take it away and bring it back. A press says at
// once that it connects.
func TestAFailureStandsWhileNobodyPressedTheTry(t *testing.T) {
	for name, pressed := range map[string]bool{"a page or the host tries": false, "a person presses Connect": true} {
		t.Run(name, func(t *testing.T) {
			ctrl, emitter, provider := lifecycleCallFixture(t)
			wrapper := &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow)}
			comesUp := false
			var during ConnectionState
			var checked types.ConnectionStatus
			var refused error
			now := time.Now()
			ctrl.health.now = func() time.Time { return now }
			provider.StartConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
				during = listedState(t, ctrl, "p1-native")
				checked, refused = wrapper.CheckConnection(context.Background(), "p1", "p1-native")
				if comesUp {
					return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &types.Connection{ID: id}}, nil
				}
				return types.ConnectionStatus{}, sdkresource.NewError("UNAVAILABLE", "")
			}
			start := wrapper.StartConnection
			if pressed {
				start = wrapper.ConnectConnection
			}
			told := func(from int) []string {
				var statuses []string
				for _, event := range emitter.EventsWithKey(EventConnectionStatus)[from:] {
					payload, isStatus := event.Data[0].(ConnectionStatusPayload)
					require.True(t, isStatus)
					statuses = append(statuses, payload.Status)
				}
				return statuses
			}
			_, err := wrapper.StartConnection(context.Background(), "p1", "p1-native")
			require.Error(t, err)
			require.Equal(t, types.ConnectionStatusPending, during.Readiness, "the first try takes no failure away")
			for range 2 {
				now = now.Add(startPauseLongest)
				before := len(emitter.EventsWithKey(EventConnectionStatus))
				_, err = start(context.Background(), "p1", "p1-native")
				require.Error(t, err)
				if pressed {
					require.Equal(t, types.ConnectionStatusPending, during.Readiness)
					require.NoError(t, refused)
					require.Equal(t, types.ConnectionStatusPending, checked.Status)
					require.Equal(t, []string{"PENDING", "FAILED"}, told(before))
					continue
				}
				require.Equal(t, types.ConnectionStatusFailed, during.Readiness)
				require.NotNil(t, during.ReadinessError)
				require.Equal(t, "UNAVAILABLE", during.ReadinessError.Code)
				var said *apperror.AppError
				require.ErrorAs(t, refused, &said)
				require.Equal(t, "UNAVAILABLE", said.Code)
				require.Equal(t, []string{"FAILED"}, told(before))
			}
			comesUp, now = true, now.Add(startPauseLongest)
			before := len(emitter.EventsWithKey(EventConnectionStatus))
			_, err = start(context.Background(), "p1", "p1-native")
			require.NoError(t, err)
			require.Equal(t, "CONNECTED", told(before)[len(told(before))-1])
		})
	}
}

// A press beside a try that nobody pressed counts from the press on.
func TestAPressDuringATryIsShownAtOnce(t *testing.T) {
	ctrl, _, provider := lifecycleCallFixture(t)
	wrapper := &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow)}
	fails := func(context.Context, string) (types.ConnectionStatus, error) {
		return types.ConnectionStatus{}, sdkresource.NewError("UNAVAILABLE", "")
	}
	provider.StartConnectionFunc = fails
	_, err := wrapper.StartConnection(context.Background(), "p1", "p1-native")
	require.Error(t, err)
	provider.StartConnectionFunc = func(ctx context.Context, id string) (types.ConnectionStatus, error) {
		require.Equal(t, types.ConnectionStatusFailed, listedState(t, ctrl, "p1-native").Readiness)
		defer ctrl.ExpectStart("p1", "p1-native")()
		require.Equal(t, types.ConnectionStatusPending, listedState(t, ctrl, "p1-native").Readiness)
		return fails(ctx, id)
	}
	_, err = wrapper.StartConnection(context.Background(), "p1", "p1-native")
	require.Error(t, err)
}

// A page starts what a check calls stopped. While nothing may be started by itself the check says why instead, so that a start that comes all the same
// is a press, and goes past the pause. Two pages that ask at once are no press.
func TestAPageStartsByItselfOnlyWhatACheckCallsStopped(t *testing.T) {
	ctrl, _, provider := lifecycleCallFixture(t)
	wrapper := &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow)}
	now := time.Now()
	ctrl.health.now = func() time.Time { return now }
	provider.CheckConnectionFunc = func(context.Context, string) (types.ConnectionStatus, error) {
		return types.ConnectionStatus{Status: types.ConnectionStatusDisconnected}, nil
	}
	starts, code := 0, "UNAVAILABLE"
	provider.StartConnectionFunc = func(context.Context, string) (types.ConnectionStatus, error) {
		starts++
		return types.ConnectionStatus{}, sdkresource.NewError(code, "")
	}
	page := func() error {
		status, err := wrapper.CheckConnection(context.Background(), "p1", "p1-native")
		if err == nil && status.Status == types.ConnectionStatusDisconnected {
			_, err = wrapper.StartConnection(context.Background(), "p1", "p1-native")
		}
		return err
	}
	says := func(err error) string {
		var said *apperror.AppError
		if errors.As(err, &said) {
			return said.Code
		}
		return sdkresource.ErrorCode(err)
	}
	for want, wait := range []time.Duration{0, startPauseFirst, startPauseGrowth * startPauseFirst} {
		now = now.Add(wait - time.Second)
		if wait > 0 {
			err := page()
			require.Equal(t, "UNAVAILABLE", says(err), "the failure stays on the page")
			require.Equal(t, want, starts, "it is too soon")
		}
		now = now.Add(time.Second)
		err := page()
		require.Error(t, err)
		require.Equal(t, want+1, starts)
	}

	_, err := wrapper.StartConnection(context.Background(), "p1", "p1-native")
	require.Error(t, err)
	require.Equal(t, 4, starts, "Retry of a plugin that has no other word")
	now = now.Add(startPauseFirst)
	code = applyConflictCode
	err = page()
	require.Error(t, err)
	require.Equal(t, 5, starts, "a press sets the pause back")
	now = now.Add(startPauseLongest)
	err = page()
	require.Equal(t, applyConflictCode, says(err))
	require.Equal(t, 5, starts, "a login that is not done is no page's to begin again")
}

// Of two pages that open together the second finds the failure of the first, and makes no start of its own.
func TestTwoPagesThatOpenTogetherAreOneTry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider := lifecycleCallFixture(t)
		wrapper := &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow)}
		starts := 0
		provider.StartConnectionFunc = func(context.Context, string) (types.ConnectionStatus, error) {
			starts++
			time.Sleep(time.Second)
			return types.ConnectionStatus{}, sdkresource.NewError("UNAVAILABLE", "")
		}
		ended := make(chan error, 2)
		for range 2 {
			go func() {
				_, err := wrapper.StartConnection(context.Background(), "p1", "p1-native")
				ended <- err
			}()
		}
		require.Error(t, <-ended)
		require.Error(t, <-ended)
		require.Equal(t, 1, starts)
	})
}

// A login that is refused or was not finished is begun again by a press on a button of the host, and by nothing else that asks for a start,
// whenever it comes.
func TestOnlyAPressOfTheHostBeginsALoginAgain(t *testing.T) {
	type rig struct {
		ctrl    *controller
		wrapper *ServiceWrapper
	}
	background := context.Background()
	unmarked := func(r rig) error {
		_, err := r.wrapper.StartConnection(background, "p1", "p1-native")
		return err
	}
	callers := map[string]struct {
		start  func(rig) error
		begins bool
	}{
		"Connect, Sign in and Retry": {start: func(r rig) error {
			_, err := r.wrapper.ConnectConnection(background, "p1", "p1-native")
			return err
		}, begins: true},
		"Start over": {start: func(r rig) error {
			_, err := r.wrapper.StartOverConnection(background, "p1", "p1-native")
			return err
		}, begins: true},
		"a page that checked before, a plugin, an older window": {start: unmarked},
		"a page that opens, or a window that comes to the front": {start: func(r rig) error {
			status, err := r.wrapper.CheckConnection(background, "p1", "p1-native")
			if err != nil || status.Status != types.ConnectionStatusDisconnected {
				return err
			}
			return unmarked(r)
		}},
		"the host by itself": {start: func(r rig) error {
			_, err := r.ctrl.startByItself(background, "p1", "p1-native")
			return err
		}},
		"an agent": {start: func(r rig) error {
			_, err := r.ctrl.StartConnection(invocation.ForAgent("session").Context(background), "p1", "p1-native")
			return err
		}},
		"a call that says nothing of who asks": {start: func(r rig) error {
			_, err := r.ctrl.StartConnection(testInvocationContext(), "p1", "p1-native")
			return err
		}},
	}
	for _, code := range []string{"UNAUTHORIZED", applyConflictCode} {
		for name, caller := range callers {
			t.Run(code+", "+name, func(t *testing.T) {
				ctrl, _, provider := lifecycleCallFixture(t)
				ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
				now := time.Now()
				ctrl.health.now = func() time.Time { return now }
				r := rig{ctrl, &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow)}}
				provider.CheckConnectionFunc = func(context.Context, string) (types.ConnectionStatus, error) {
					return types.ConnectionStatus{Status: types.ConnectionStatusDisconnected}, nil
				}
				logins := 0
				provider.StartConnectionFunc = func(context.Context, string) (types.ConnectionStatus, error) {
					logins++
					return types.ConnectionStatus{}, sdkresource.NewError(code, "")
				}
				require.Error(t, unmarked(r))
				require.Equal(t, 1, logins, "the first start is a page's")
				for _, wait := range []time.Duration{0, 20 * time.Millisecond, 3 * time.Second, startPauseLongest} {
					now = now.Add(wait)
					logins = 0
					_ = caller.start(r)
					if caller.begins {
						require.Equal(t, 1, logins, wait)
					} else {
						require.Zero(t, logins, wait)
					}
				}
			})
		}
	}
}

// The login program of a start that gave up can still run, and a start would only wait for it again. A press begins another login, also one
// that does not name it, such as Retry. While a start runs, or where the connection is up, a press joins.
func TestAPressAfterAStartThatGaveUpOnALoginBeginsAnother(t *testing.T) {
	ctrl, _, provider := lifecycleCallFixture(t)
	var did []string
	gaveUp := false
	provider.StopConnectionFunc = func(_ context.Context, id string) (types.Connection, error) {
		did = append(did, "stop")
		return types.Connection{ID: id}, nil
	}
	provider.StartConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
		did = append(did, "start")
		if gaveUp = !gaveUp; gaveUp {
			return types.ConnectionStatus{}, sdkresource.NewError("CONFLICT", "The login command has not finished.")
		}
		return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &types.Connection{ID: id}}, nil
	}
	wrapper := &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow)}
	press := func() error {
		_, err := wrapper.ConnectConnection(context.Background(), "p1", "p1-native")
		return err
	}
	require.Error(t, press())
	did = nil
	require.NoError(t, press())
	require.Equal(t, []string{"stop", "start"}, did, "it waited for the old login again")
}

// Two windows can press Retry at the same moment. The old login is ended once, and the login that the one press began is not ended for the
// other, whether that one comes while the old login ends, while the new start runs, or at any moment.
func TestTwoPressesAfterAStartThatGaveUpOnALoginBeginOne(t *testing.T) {
	for _, during := range []string{"stop", "start", ""} {
		t.Run("during "+during, func(t *testing.T) {
			ctrl, _, provider := lifecycleCallFixture(t)
			var stops, starts atomic.Int32
			reached, goOn := make(chan struct{}), make(chan struct{})
			at := func(step string, count int32) {
				if step == during && count == 1 {
					close(reached)
					<-goOn
				}
			}
			provider.StopConnectionFunc = func(_ context.Context, id string) (types.Connection, error) {
				at("stop", stops.Add(1))
				return types.Connection{ID: id}, nil
			}
			provider.StartConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
				count := starts.Add(1)
				if count == 1 {
					return types.ConnectionStatus{}, sdkresource.NewError("CONFLICT", "The login command has not finished.")
				}
				at("start", count-1)
				return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &types.Connection{ID: id}}, nil
			}
			wrapper := &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow)}
			said := make(chan types.ConnectionStatus, 2)
			press := func() {
				status, _ := wrapper.ConnectConnection(context.Background(), "p1", "p1-native")
				said <- status
			}
			press()
			<-said
			go press()
			if during != "" {
				<-reached
			}
			go press()
			if during != "" {
				key := connectionKey{"p1", "p1-native"}
				require.Eventually(t, func() bool {
					wrapper.signIns.mu.Lock()
					defer wrapper.signIns.mu.Unlock()
					return len(wrapper.signIns.calls[key]) == 2
				}, 5*time.Second, time.Millisecond)
				close(goOn)
			}
			for range 2 {
				require.Equal(t, types.ConnectionStatusConnected, (<-said).Status)
			}
			require.EqualValues(t, 1, stops.Load())
		})
	}
}

// The arms that keep views of their own hear of a hold at once, and of one that is taken back: they count what is connected.
func TestAHoldIsToldToTheViewsOfTheArms(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	told := 0
	ctrl.viewOwners.join(viewOwnerHooks{connections: func() { told++ }})
	takeBack := ctrl.HoldConnection("p1", "a")
	require.Equal(t, 1, told)
	ctrl.HoldConnection("p1", "a")
	require.Equal(t, 1, told, "it is held already")
	takeBack()
	require.Equal(t, 1, told, "another holds it")
	ctrl.ReleaseConnection("p1", "a")
	ctrl.HoldConnection("p1", "a")()
	require.Equal(t, 3, told)
}
