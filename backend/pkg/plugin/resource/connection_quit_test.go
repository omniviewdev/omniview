package resource

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// A quit ends what the host started by itself before the state directory closes. The bubble makes the order a fact: synctest.Wait returns when
// every goroutine in it is blocked, so a quit that did not wait for the start has returned by then.
func TestAQuitWaitsForAnAutomaticStartAndStartsNoMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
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
		synctest.Wait()
		select {
		case <-done:
			close(release)
			t.Fatal("the quit went on with an automatic start under way")
		default:
		}
		select {
		case <-cancelled:
		default:
			close(release)
			t.Fatal("the quit did not cancel the start under way")
		}
		close(release)
		<-done
	})
}

// A list that arrives while the host quits starts nothing, also where nothing was started before it.
func TestNothingIsStartedOnceTheHostQuits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		r := newReaching(t, ctrl, "one")
		require.NoError(t, ctrl.ServiceShutdown())

		ctrl.scheduleAutoConnect("plugin", []types.Connection{targeted("one")}, types.ConnectionAutoConnectTriggerPluginStart)
		synctest.Wait()
		require.Zero(t, r.starts.Load())
	})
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
