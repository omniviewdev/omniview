//go:build !windows

package plugin

import (
	"os/exec"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/devsession"
)

// A record whose process still runs holds a second backend back, and says so instead of printing the check's missing error.
func TestARetainedBackendRecordSaysThatItsProcessRuns(t *testing.T) {
	tracker := NewPIDTracker(appstate.NewTestService(t).RootDir())
	start := func() int {
		child := exec.Command("sleep", "300")
		require.NoError(t, child.Start())
		t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
		return child.Process.Pid
	}
	require.NoError(t, tracker.RecordOwned("fixture", start(), trackerOwner()))
	require.NoError(t, tracker.Save())

	for name, err := range map[string]error{
		"before a launch": tracker.CheckAvailable("fixture", trackerWorkspace),
		"after a launch":  tracker.RecordOwned("fixture", start(), trackerOwner()),
	} {
		require.ErrorContains(t, err, "is still running", name)
		require.NotContains(t, err.Error(), "nil", name)
	}

	err := tracker.CheckAvailable("fixture", "6ba7b810-9dad-11d1-80b4-00c04fd430c8")
	require.ErrorIs(t, err, devsession.ErrOwnership)
}
