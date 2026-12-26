//go:build !windows

package terminal

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The device number of a closed terminal is given to the next terminal at once. The close of the first asks whether its shell lives before it reads the process
// table, and by then the shell may be reaped and the next terminal started: nothing of that terminal may be taken for the closed one's.
func TestACloseNeverSignalsTheTerminalThatTookItsDeviceNumber(t *testing.T) {
	m, _ := newTestManager(t)
	dir := t.TempDir()
	// start starts a terminal and says which device its shell is on.
	start := func(name string) (Session, string) {
		t.Helper()
		out := filepath.Join(dir, name)
		info, err := m.Start(Options{Command: []string{sh(t), "-c", `tty > "$1"; exec sleep 600`, "sh", out}}, nil)
		require.NoError(t, err)
		var device string
		require.Eventually(t, func() bool {
			data, readErr := os.ReadFile(out)
			device = strings.TrimSpace(string(data))
			return readErr == nil && strings.HasSuffix(string(data), "\n")
		}, 20*time.Second, 5*time.Millisecond, "the shell never said its device")
		return info, device
	}

	closed, number := start("closed")
	// What the close of the first terminal learns of it while its shell lives.
	l := newLineage(closed.PID, m.session(t, closed.ID).shellStart, nil)
	l.holders = nil
	_, ok := l.scanWith(true, false, false)
	require.True(t, ok)
	require.NoError(t, m.CloseSession(closed.ID))

	var next Session
	for i := 0; ; i++ {
		info, device := start(strconv.Itoa(i))
		if device == number {
			next = info
			break
		}
		require.Less(t, i, 100, "no later terminal got the device %s", number)
	}

	var signalled []int
	l.kill = func(pid int, _ syscall.Signal) error {
		signalled = append(signalled, pid)
		return nil
	}
	// shellLives is true: it was asked before the shell was reaped. The answer is false where a process went while its row was read (a busy
	// host): the look is made again, until one read the whole table.
	require.Eventually(t, func() bool { return l.signalWith(syscall.SIGHUP, true, false, false, false, 0) }, 20*time.Second, time.Millisecond)
	assert.Empty(t, signalled, "the closed terminal signals nothing of the terminal on %s, whose shell is %d", number, next.PID)
}
