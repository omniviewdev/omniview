//go:build !windows

package resource

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
)

// A private file that could be neither persisted nor removed stays on disk: the caller is told, and the next replay removes it.
func TestAPrivateCredentialFileThatStaysIsReported(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a directory without the permission this test takes away")
	}
	service := appstate.NewTestService(t)
	// The service's own directory, whose changes a test can interrupt.
	root := service.RootDir()
	privateFiles := func() []string {
		var found []string
		entries, err := os.ReadDir(root.ResolvePath(""))
		require.NoError(t, err)
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), profileCredentialPrefix) {
				found = append(found, entry.Name())
			}
		}
		return found
	}
	// The directory cannot be opened to be made durable, and then no change is let through.
	require.NoError(t, os.Chmod(root.ResolvePath(""), 0o300))
	t.Cleanup(func() { _ = os.Chmod(root.ResolvePath(""), 0o700) })
	changes := 0
	service.InterruptChanges(func() error {
		// The store is made and the private file is created; its removal is the third change.
		if changes++; changes > 2 {
			return errors.New("interrupted")
		}
		return nil
	})
	token := "uncommitted-private-token"
	_, err := prepareProfileCredentials(root, emptyDesiredConnections(), "manual", profileTestConnection("route", "endpoint"), &ConnectionProfileCredentials{Token: &token})

	require.ErrorContains(t, err, "cannot persist private credentials")
	require.ErrorContains(t, err, "cannot remove the unfinished private file")
	require.NotContains(t, err.Error(), token)
	require.NotContains(t, err.Error(), root.ResolvePath(""))

	require.NoError(t, os.Chmod(root.ResolvePath(""), 0o700))
	service.InterruptChanges(nil)
	require.Len(t, privateFiles(), 1, "precondition: the private file stayed")
	require.NoError(t, collectProfileCredentialOrphans(root, emptyDesiredConnections()))
	require.Empty(t, privateFiles())
}
