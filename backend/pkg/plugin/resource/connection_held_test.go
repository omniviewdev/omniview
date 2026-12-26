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

// A plugin keeps the client of a started connection, and with it the login that was read when it started. A start alone joins that client, so
// after a refused login the connection is stopped first. One whose login is good is only joined.
func TestAStartAfterARefusedLoginBeginsAnew(t *testing.T) {
	for _, start := range []func(*ServiceWrapper) error{
		func(w *ServiceWrapper) error {
			_, err := w.StartConnection(context.Background(), "p1", "p1-native")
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
		require.Equal(t, []string{"stop", "start", "release"}, did)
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
			status, _ := wrapper.StartConnection(context.Background(), "p1", "p1-native")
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
			status, _ := wrapper.StartConnection(context.Background(), "p1", "p1-native")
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
			status, err := wrapper.StartConnection(ctx, "p1", "p1-native")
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
		_, err := wrapper.StartConnection(ctx, "p1", "p1-native")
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
	status, err := wrapper.StartConnection(ctx, "p1", "p1-native")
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
		start := func() {
			_, err := wrapper.StartConnection(context.Background(), "p1", "p1-native")
			said <- err
		}
		for range 5 {
			go start()
		}
		synctest.Wait()
		close(goOn)
		for range 5 {
			require.Equal(t, "UNAUTHORIZED", sdkresource.ErrorCode(<-said))
		}
		require.EqualValues(t, 1, starts.Load())

		// A press afterwards is a new one.
		start()
		require.EqualValues(t, 2, starts.Load())
	})
}
