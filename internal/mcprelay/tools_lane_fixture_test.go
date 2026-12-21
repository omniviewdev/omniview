package mcprelay

import (
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/tools"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdktools "github.com/omniviewdev/plugin-sdk/pkg/v1/tools"
)

// The one fixture of this package that builds a plugin on the tools lane. Only a test whose subject is that lane (the controller's admission of a plugin's tools) uses it,
// and it goes with the lane.

type nativeChangeProvider struct {
	tools []sdkaction.Descriptor
	calls atomic.Int32
}

func (p *nativeChangeProvider) ListTools(*sdktypes.PluginContext) ([]sdkaction.Descriptor, error) {
	return p.tools, nil
}

func (p *nativeChangeProvider) CallTool(*sdktypes.PluginContext, sdktools.CallInput) (*sdktools.Result, error) {
	p.calls.Add(1)
	return sdktools.TextResult("changed"), nil
}

func startNativeTools(t *testing.T, ctrl tools.Controller, plugin string, descriptors ...sdkaction.Descriptor) (*nativeChangeProvider, error) {
	t.Helper()
	provider := &nativeChangeProvider{tools: descriptors}
	backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]any{sdktools.PluginID: provider}})
	meta := config.PluginMeta{ID: plugin}
	if err := ctrl.OnPluginStart(plugin, meta, backend); err != nil {
		return nil, err
	}
	t.Cleanup(func() { require.NoError(t, ctrl.OnPluginStop(plugin, meta)) })
	return provider, nil
}
