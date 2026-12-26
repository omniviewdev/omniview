package resource

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// A quit ends what the host started by itself before the state directory closes.
func TestAQuitWaitsForAnAutomaticStartAndStartsNoMore(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	r := newReaching(t, ctrl, "one")
	entered, cancelled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	r.provider.StartConnectionFunc = func(ctx context.Context, _ string) (types.ConnectionStatus, error) {
		r.starts.Add(1)
		close(entered)
		select {
		case <-ctx.Done():
			close(cancelled)
		case <-release:
		}
		<-release
		return types.ConnectionStatus{}, ctx.Err()
	}
	r.says(t, "one", "one")
	<-entered

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = ctrl.ServiceShutdown()
	}()
	select {
	case <-cancelled:
	case <-done:
		close(release)
		t.Fatal("the quit went on with an automatic start under way")
	}
	select {
	case <-done:
		t.Fatal("the quit did not wait for the start to return")
	default:
	}
	close(release)
	<-done

	ctrl.scheduleAutoConnect("plugin", ctrl.getConnections("plugin"), types.ConnectionAutoConnectTriggerPluginStart)
	ctrl.background.wait(t.Context())
	require.EqualValues(t, 1, r.starts.Load(), "nothing is started once the host quits")
}

// What a connection reached is compared with what a person had it connected to: a quit must not write "not known" over that.
func TestAClosedStateDirectoryLeavesTheTargetsFileAsItIs(t *testing.T) {
	root := t.TempDir()
	state, err := appstate.New(appstate.WithRoot(root))
	require.NoError(t, err)
	ctrl, _ := newTestControllerWithEmitter(t)
	ctrl.pluginStoreFn = state.PluginStore
	ctrl.keepFirstTarget("plugin", "route", "one")
	file := filepath.Join(state.Root(), "plugins", "plugin", "store", connectionTargetsStoreName)
	before, err := os.ReadFile(file)
	require.NoError(t, err)

	require.NoError(t, state.Close())
	ctrl.rereadTargets("plugin")
	ctrl.keepFirstTarget("plugin", "route", "two")
	ctrl.keepFirstTarget("plugin", "other", "two")

	after, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, string(before), string(after))
}
