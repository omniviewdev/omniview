//go:build windows

package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"

	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

const (
	consoleChildFileEnv = "OMNIVIEW_TEST_CONSOLE_FILE"
	consoleChildHostEnv = "OMNIVIEW_TEST_CONSOLE_HOST_PID"
)

// TestPluginConsoleChildProcess is a console tool that a plugin starts, such as a credential helper: it writes down the
// console it was given and ends. It does nothing in a normal run.
func TestPluginConsoleChildProcess(t *testing.T) {
	file := os.Getenv(consoleChildFileEnv)
	if file == "" {
		return
	}
	host, err := strconv.ParseUint(os.Getenv(consoleChildHostEnv), 10, 32)
	require.NoError(t, err)
	kernel32 := windows.NewLazySystemDLL("kernel32.dll")
	processes := make([]uint32, 64)
	attached, _, _ := kernel32.NewProc("GetConsoleProcessList").Call(uintptr(unsafe.Pointer(&processes[0])), uintptr(len(processes)))
	window, _, _ := kernel32.NewProc("GetConsoleWindow").Call()
	said := fmt.Sprintf("console=%t window=%t host's=%t", attached > 0, window != 0, slices.Contains(processes, uint32(host)))
	require.NoError(t, os.WriteFile(file, []byte(said), 0o600))
}

// The installed app has no console, so Windows would open a window for each plugin. A plugin gets a console of its own
// without a window. It must have one: a console tool that it starts would otherwise open a window for itself.
func TestCreateBackendGivesThePluginAConsoleWithoutAWindow(t *testing.T) {
	pm := newTestManager(t)
	root := channelWrapperFor(t, "TestPluginConsoleChildProcess", nil)
	file := filepath.Join(t.TempDir(), "console")
	t.Setenv(consoleChildFileEnv, file)
	t.Setenv(consoleChildHostEnv, strconv.Itoa(os.Getpid()))

	// The process ends without a handshake, once the tool has written what it saw.
	_, err := pm.createBackend("console-test", config.PluginMeta{ID: "console-test"}, root)
	require.Error(t, err)

	said, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, "console=true window=false host's=false", string(said))
}
