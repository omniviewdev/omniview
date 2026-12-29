//go:build !windows

package devserver

import (
	"encoding/json"
	"os"
	"os/exec"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsession"
)

// An earlier record of a port is refused either because its process still runs, which is no error to print, or for the reason that the check gives.
func TestARetainedViteRecordSaysWhyItIsRefused(t *testing.T) {
	allocator := newTestPortAllocator(t)
	registry, err := devsession.OpenRegistry(t.TempDir(), devsession.RegistryOptions{})
	require.NoError(t, err)
	allocator.registry = registry
	allocator.owner = devcontract.ProcessIdentity{WorkspaceID: "9f479dc5-9fd0-4359-915a-ed307fbe5510", Generation: "generation"}
	allocator.assigned[25000], allocator.sources["plugin"] = "plugin", "source"
	owner := devsession.ProcessOwner{WorkspaceID: allocator.owner.WorkspaceID, Generation: "generation", Role: "plugin-vite", Source: "source"}
	capture := func() devcontract.ProcessIdentity {
		child := exec.Command("sleep", "300")
		require.NoError(t, child.Start())
		t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
		record, captureErr := devsession.CaptureProcess(child.Process.Pid, owner)
		require.NoError(t, captureErr)
		return record
	}
	earlier, next := capture(), capture()
	record := func() error {
		data, marshalErr := json.Marshal(map[string]devcontract.ProcessIdentity{strconv.Itoa(25000): earlier})
		require.NoError(t, marshalErr)
		require.NoError(t, allocator.stateRoot.WriteFile(devserverPIDFileName, data, os.FileMode(0o600)))
		return allocator.RecordProcess(25000, next)
	}

	err = record()
	require.ErrorContains(t, err, "is still running")
	require.NotContains(t, err.Error(), "nil")

	earlier.WorkspaceID = "6ba7b810-9dad-11d1-80b4-00c04fd430c8"
	require.ErrorIs(t, record(), devsession.ErrOwnership)
}
