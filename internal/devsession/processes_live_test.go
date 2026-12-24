package devsession

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

// The id of a process that is gone can be another's by now, and that one's program can be closed to this user. Its start time says enough.
func TestARecordedProcessWhoseIDAnotherUsersProcessHasNowIsGone(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads every process")
	}
	record := devcontract.ProcessIdentity{PID: 1, StartIdentity: "another:1", Executable: "/bin/plugin",
		WorkspaceID: "6ba7b810-9dad-11d1-80b4-00c04fd430c8", Generation: "1", Role: "plugin-backend", Source: "test"}

	live, err := ProcessRecordLive(record)

	require.NoError(t, err)
	require.False(t, live)
}
