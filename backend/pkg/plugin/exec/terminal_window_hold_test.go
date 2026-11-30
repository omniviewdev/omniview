package exec

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// A channel terminal lives as long as the window that holds it (#693): the wiring from a real GoStream-shaped connection and the real window
// realm to the manager. The manager's own cases are in backend/pkg/terminal/channel_window_test.go.

// serveFrom serves one stream of a terminal from window (nil: none), lets it attach and ends it, as a page that goes away does.
func (fx *terminalFixture) serveFrom(window application.Window, capability string) {
	fx.t.Helper()
	conn := newFakeStreamConn()
	conn.window = window
	served := make(chan struct{})
	go func() {
		defer close(served)
		fx.ctrl.ServeTerminalChannel(streamChannel{conn: conn, admit: nil})
	}()
	conn.in <- attachRequest(capability)
	require.Eventually(fx.t, func() bool {
		conn.mu.Lock()
		defer conn.mu.Unlock()
		return len(conn.sent) >= 1
	}, 30*time.Second, 2*time.Millisecond, "the host answered the attach")
	conn.cancel()
	select {
	case <-served:
	case <-time.After(30 * time.Second):
		require.Fail(fx.t, "the host did not return from serving the stream")
	}
}

func (fx *terminalFixture) leaseOf(capability string) (attached bool, lease int64) {
	fx.t.Helper()
	listed, err := fx.ctrl.ListChannelTerminals([]string{capability})
	require.NoError(fx.t, err)
	require.Len(fx.t, listed, 1)
	return listed[0].Attached, listed[0].LeaseExpiresUnixMs
}

// The window of a stream that ended is alive: the terminal runs no lease. The window is retired (its close event, through the realm): the
// lease starts. A stream of a window the realm never held, or of none (the server build), keeps the lease of old.
func TestAChannelTerminalIsKeptByTheWindowOfItsStreamUntilTheRealmRetiresIt(t *testing.T) {
	fx := newTerminalFixture(t)
	fx.wrapper.holdTerminalsByWindow()
	window := &terminalNativeWindow{id: 7}
	info := fx.openChannel(nil, `sleep 600`)

	fx.serveFrom(window, info.Cap)
	attached, lease := fx.leaseOf(info.Cap)
	assert.False(t, attached)
	assert.Zero(t, lease, "the stream ended and its window is alive: no lease runs")

	window.closes()
	attached, lease = fx.leaseOf(info.Cap)
	assert.False(t, attached)
	assert.NotZero(t, lease, "the realm retired the window: the lease runs")
}

func TestAStreamWithNoWindowKeepsTheLeaseOfOldThroughTheWiring(t *testing.T) {
	fx := newTerminalFixture(t)
	fx.wrapper.holdTerminalsByWindow()
	info := fx.openChannel(nil, `sleep 600`)

	fx.serveFrom(nil, info.Cap)
	_, lease := fx.leaseOf(info.Cap)
	assert.NotZero(t, lease, "a stream with no window (the server build): the lease runs as soon as it ends")
}

// A window that the realm refuses (retired) is no window for the terminal, and a service with no realm wires nothing.
func TestARetiredWindowIsNoWindowForAStream(t *testing.T) {
	fx := newTerminalFixture(t)
	fx.wrapper.holdTerminalsByWindow()
	window := &terminalNativeWindow{id: 8}
	_, err := fx.realm.AdmitWindow(window)
	require.NoError(t, err)
	window.closes()
	info := fx.openChannel(nil, `sleep 600`)

	fx.serveFrom(window, info.Cap)
	_, lease := fx.leaseOf(info.Cap)
	assert.NotZero(t, lease, "the realm refuses a retired window: the lease runs")

	bare := &ServiceWrapper{Ctrl: fx.ctrl, Realm: nil}
	assert.NotPanics(t, bare.holdTerminalsByWindow)
}
