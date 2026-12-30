//go:build !windows

package resource

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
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

// The leftover is said once in the log, by the plugin's id alone.
func TestAChangeThatLeavesAPrivateFileWarns(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a directory without the permission this test takes away")
	}
	ctrl, _ := newTestControllerWithEmitter(t)
	sink := &logtest.RecordingSink{}
	ctrl.logger = logging.New(logging.Config{Backend: logging.NewSinkBackend(sink), Level: logging.NewLevelController(logging.LevelDebug)})
	service := appstate.NewTestService(t)
	root := service.RootDir()
	ctrl.pluginStoreFn = func(string) (*appstate.ScopedRoot, error) { return root, nil }
	registerMockPlugin(ctrl, "plugin", connectionOverlayTestProvider())
	// The directory cannot be opened to be made durable once the private file is in it.
	changes := 0
	service.InterruptChanges(func() error {
		switch changes++; {
		case changes == 2:
			return os.Chmod(root.ResolvePath(""), 0o300)
		case changes > 2:
			return errors.New("interrupted")
		}
		return nil
	})
	t.Cleanup(func() { _ = os.Chmod(root.ResolvePath(""), 0o700) })
	token := "uncommitted-private-token"

	_, err := ctrl.SaveConnectionProfile(testInvocationContext(), "plugin", profileTestConnection("route", "endpoint"), &ConnectionProfileCredentials{Token: &token})

	require.ErrorIs(t, err, errPrivateFileLeft)
	var said []string
	for _, record := range sink.Records() {
		if record.Level == logging.LevelWarn {
			said = append(said, record.Message+" "+fmt.Sprint(record.Fields))
		}
	}
	require.Len(t, said, 1)
	require.Contains(t, said[0], "private file")
	require.Contains(t, said[0], "plugin")
	require.NotContains(t, said[0], profileCredentialPrefix)
	require.NotContains(t, said[0], root.ResolvePath(""))
}
