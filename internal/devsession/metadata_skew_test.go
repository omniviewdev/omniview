package devsession

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPrivateRecordSkewRefusesWithoutLeakingOrMigrating(t *testing.T) {
	root, dirErr := EnsurePrivateDirectory(t.TempDir())
	require.NoError(t, dirErr)
	path := filepath.Join(root, "launch.json")
	for raw, reason := range map[string]string{
		`{"reviewedSDKRevision":"private-value"}`: "obsolete SDK approval",
		`{"private-key":"private-value"}`:         "unsupported field",
		`{"workspaceID":{}}`:                      "incompatible JSON",
		`{} {"private-key":true}`:                 "trailing content",
	} {
		require.NoError(t, WritePrivateFile(path, []byte(raw)))
		err := ReadPrivateJSON(path, new(metadataFixture))
		var failure *RecordError
		require.ErrorAs(t, err, &failure)
		require.Equal(t, "launch.json", failure.Kind)
		require.ErrorContains(t, err, reason)
		require.ErrorContains(t, err, "matching controller")
		require.NotContains(t, err.Error(), "private-")
		unchanged, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, raw, string(unchanged))
	}
}
