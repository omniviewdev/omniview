package devsession

import (
	"context"
	"os"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

// The id of a process that is gone can be another's by now, and that one's program can be closed to this user. Its start time says enough.
func TestARecordedProcessWhoseIDAnotherUsersProcessHasNowIsGone(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads every process")
	}
	if runtime.GOOS == "windows" {
		t.Skip("the record names a Unix path")
	}
	record := devcontract.ProcessIdentity{PID: 1, StartIdentity: "another:1", Executable: "/bin/plugin",
		WorkspaceID: "6ba7b810-9dad-11d1-80b4-00c04fd430c8", Generation: "1", Role: "plugin-backend", Source: "test"}

	live, err := ProcessRecordLive(record)

	require.NoError(t, err)
	require.False(t, live)
}

func TestAWaitForAProcessEndsWithItsBoundAndNeverForAnotherProcess(t *testing.T) {
	record, err := CaptureProcess(os.Getpid(), ProcessOwner{WorkspaceID: "6ba7b810-9dad-11d1-80b4-00c04fd430c8", Generation: "1", Role: "plugin-backend", Source: "test"})
	require.NoError(t, err)
	ended, cancel := context.WithCancel(t.Context())
	cancel()

	require.ErrorIs(t, AwaitProcessEnd(ended, record), context.Canceled, "the process runs")
	record.StartIdentity += "0"
	require.NoError(t, AwaitProcessEnd(ended, record), "the recorded process is gone, whoever has its id")
}
