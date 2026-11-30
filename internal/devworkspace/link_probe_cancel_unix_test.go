//go:build !windows

package devworkspace

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func processGone(pid int) bool {
	return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

// waitForPID returns the pid a file holds, or 0 if none was written in time.
func waitForPID(path string, limit time.Duration) int {
	for deadline := time.Now().Add(limit); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if raw, err := os.ReadFile(path); err == nil {
			if pid, convErr := strconv.Atoi(strings.TrimSpace(string(raw))); convErr == nil {
				return pid
			}
		}
	}
	return 0
}

// A probe whose pnpm never exits is ended when its caller cancels and when its own bound passes. Each time it returns after the child's whole process group is
// gone, it removes its temporary directory, and it says why in a sentence. The child is a shell that starts a sleeper of its own and waits for it, run by the
// owned runner the probe's real pnpm runs by.
func TestProbeEndsOnCancelAndAtItsBoundLeavingNothingBehind(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: dev workspace, real git worktrees and a child that never exits")
	}
	for _, tc := range []struct {
		name    string
		cancel  bool
		message string
	}{
		{"the caller cancels", true, "it was interrupted"},
		{"the bound passes", false, "it did not finish within 8s"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			temp := t.TempDir()
			t.Setenv("TMPDIR", temp)
			pidFile := filepath.Join(t.TempDir(), "sleeper.pid")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			p := newProtocolProbe(ctx)
			p.tools.registry = func(context.Context) error { return nil }
			var leader *exec.Cmd
			p.tools.pnpm = func(f *probeFixture, _ ...string) error {
				leader = exec.Command("sh", "-c", `sleep 3600 & echo $! > "$1"; wait`, "sh", pidFile)
				leader.Dir = f.root
				return RunRepositoryCommand(f.owned, leader, f.owner())
			}
			if tc.cancel {
				go func() {
					waitForPID(pidFile, time.Minute)
					cancel()
				}()
			} else {
				p.bound = 8 * time.Second
			}
			started := time.Now()

			_, err := p.execute()

			require.ErrorContains(t, err, tc.message)
			require.Less(t, time.Since(started), time.Minute, "it ended, and not by the test's own timeout")
			entries, readErr := os.ReadDir(temp)
			require.NoError(t, readErr)
			require.Empty(t, entries, "the probe's temporary directory is removed")
			// The bound may pass before the fixtures are made on a slow machine, and then no child was ever started.
			if leader != nil && leader.Process != nil {
				require.True(t, processGone(leader.Process.Pid), "the shell is gone")
				if sleeper := waitForPID(pidFile, time.Second); sleeper != 0 {
					require.True(t, processGone(sleeper), "and so is the sleeper it started")
				}
			}
		})
	}
}
