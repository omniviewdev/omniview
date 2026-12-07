package settingseffects_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/settings"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/settingseffects"
	logging "github.com/omniviewdev/plugin-sdk/log"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

type fakeReactive struct {
	settings.Reactive
	effect  pkgsettings.Effect
	handler settings.PluginChangeHandler
	stopped bool
}

func (f *fakeReactive) SubscribeEffect(effect pkgsettings.Effect, fn settings.PluginChangeHandler) func() {
	f.effect, f.handler = effect, fn
	return func() { f.stopped = true }
}

type fakeDiscovery struct {
	mu    sync.Mutex
	calls []string
	err   error
}

func (f *fakeDiscovery) RediscoverConnections(_ context.Context, pluginID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, pluginID)
	return f.err
}

func TestConnectionDiscoveryEffectRerunsDiscoveryOfThatPlugin(t *testing.T) {
	reactive, discovery := &fakeReactive{}, &fakeDiscovery{}
	stop := settingseffects.Wire(reactive, discovery, logging.NewNop())

	require.Equal(t, pkgsettings.EffectConnectionDiscovery, reactive.effect)
	reactive.handler(t.Context(), "kube", pkgsettings.NewChangeSet(map[string]pkgsettings.Change{"kubeconfigs": {Old: "a", New: "b"}}))
	require.Equal(t, []string{"kube"}, discovery.calls)

	stop()
	require.True(t, reactive.stopped)
}

func TestFailedDiscoveryDoesNotPanicTheHandler(t *testing.T) {
	reactive, discovery := &fakeReactive{}, &fakeDiscovery{err: errors.New("boom")}
	settingseffects.Wire(reactive, discovery, logging.NewNop())
	reactive.handler(t.Context(), "kube", pkgsettings.NewChangeSet(nil))
	require.Equal(t, []string{"kube"}, discovery.calls)
}
