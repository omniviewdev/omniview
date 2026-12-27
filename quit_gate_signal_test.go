//go:build !windows

package main

import (
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const earlySignalChild = "OMNIVIEW_TEST_EARLY_SIGNAL"

// Until the application runs nothing can quit it, so a signal must do what it does to any process.
func TestASignalBeforeTheApplicationRunsEndsTheProcess(t *testing.T) {
	if os.Getenv(earlySignalChild) != "" {
		newQuitGate(nil)
		_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
		time.Sleep(2 * time.Second)
		return
	}
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestASignalBeforeTheApplicationRunsEndsTheProcess$")
	child.Env = append(os.Environ(), earlySignalChild+"=1")
	_ = child.Run()
	status, ok := child.ProcessState.Sys().(syscall.WaitStatus)
	require.True(t, ok)
	require.True(t, status.Signaled(), "SIGTERM was swallowed")
}
