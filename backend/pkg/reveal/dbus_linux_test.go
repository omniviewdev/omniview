//go:build linux

package reveal

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/internal/testexec"
)

// A bus that accepts the connection and never answers: the call is bounded by the deadline in the dial, the authentication and the greeting too, and nothing stays behind.
func TestABusThatNeverAnswersIsATimeoutAndLeavesNoGoroutine(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "bus")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	listener, err := net.Listen("unix", socket)
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	accepted := make(chan net.Conn, 4)
	go func() {
		for {
			c, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			accepted <- c // held open, never read from, never written to
		}
	}()
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+socket)

	before := runtime.NumGoroutine()
	start := time.Now()
	err = showItemsOverDBus([]string{"file:///x"})
	require.ErrorIs(t, err, errTimeout)
	assert.Less(t, time.Since(start), 3*time.Second, "the call stopped at its deadline")
	select {
	case c := <-accepted:
		_ = c.Close()
	default:
		t.Fatal("the control: the bus was dialled")
	}
	// polled here, not with Eventually: its own goroutines would be counted
	deadline := time.Now().Add(10 * time.Second)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		runtime.Gosched()
	}
	assert.LessOrEqual(t, runtime.NumGoroutine(), before, "goroutines")
}

// No session bus is no file manager: the library is not allowed to start a bus of its own (dbus-launch), and the environment of the host, which the shells it starts inherit, is not changed.
func TestNoSessionBusStartsNothingAndChangesNoEnvironment(t *testing.T) {
	bin := t.TempDir()
	marker := filepath.Join(bin, "launched")
	script := "#!/bin/sh\necho launched > '" + marker + "'\necho 'DBUS_SESSION_BUS_ADDRESS=unix:path=/nowhere;'\n"
	require.NoError(t, testexec.WriteFile(filepath.Join(bin, "dbus-launch"), []byte(script), 0o755))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir()) // holds no bus socket
	t.Setenv("DISPLAY", ":99")               // what dbus-launch would use to autolaunch

	err := showItemsOverDBus([]string{"file:///x"})
	require.ErrorIs(t, err, errNoFileManager)
	_, statErr := os.Stat(marker)
	require.Error(t, statErr, "no dbus-launch was started")
	assert.Empty(t, os.Getenv("DBUS_SESSION_BUS_ADDRESS"), "the host's environment is as it was")
}

func TestTheSessionBusAddressIsTheEnvironmentsOrTheRuntimeDirectoriesAndNothingIsSet(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/run/x/bus")
	assert.Equal(t, "unix:path=/run/x/bus", sessionBusAddress())
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "autolaunch:")
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	assert.Empty(t, sessionBusAddress(), "autolaunch is not an address")
	runtimeDir, err := os.MkdirTemp("/tmp", "run")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(runtimeDir) })
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	assert.Empty(t, sessionBusAddress(), "no socket yet")
	listener, err := net.Listen("unix", filepath.Join(runtimeDir, "bus"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	assert.Equal(t, "unix:path="+dbus.EscapeBusAddressValue(filepath.Join(runtimeDir, "bus")), sessionBusAddress(), "the user's bus socket")
	assert.Empty(t, os.Getenv("DBUS_SESSION_BUS_ADDRESS"), "finding it sets nothing")
}

// A runtime directory whose name holds a character that a bus address reads as syntax (`,`, `;`, `%`) is still found: the path is escaped in the address, and godbus dials the socket.
func TestARuntimeDirectoryWithAddressSyntaxInItsNameIsFound(t *testing.T) {
	parent, err := os.MkdirTemp("/tmp", "rd")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(parent) })
	runtimeDir := filepath.Join(parent, "a,b;c%d=e")
	require.NoError(t, os.Mkdir(runtimeDir, 0o700))
	listener, err := net.Listen("unix", filepath.Join(runtimeDir, "bus"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	accepted := make(chan struct{}, 1)
	go func() {
		if c, acceptErr := listener.Accept(); acceptErr == nil {
			accepted <- struct{}{}
			_ = c.Close()
		}
	}()
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	address := sessionBusAddress()
	require.NotEmpty(t, address)
	conn, err := dbus.Dial(address)
	require.NoError(t, err, "the address names the socket, whatever its directory is called: %s", address)
	t.Cleanup(func() { _ = conn.Close() })
	<-accepted
}
