package plugin

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

// A window asks for the backend of each built-in by itself. In a safe start the host refuses, so that nothing runs.
func TestASafeStartStartsNoBuiltinForAWindow(t *testing.T) {
	starts := 0
	pm := catalogManager(t, []CatalogEntry{{Metadata: config.PluginMeta{ID: "native", Name: "Native", Version: "1.0.0", Capabilities: []string{"resource"}}, NewBackend: func(context.Context) (plugintypes.PluginBackend, error) {
		starts++
		return nil, errors.New("the factory of this test makes none")
	}}})
	SetSafeStart(pm, true)
	require.NoError(t, pm.Initialize(context.Background()))
	wrapper := &ServiceWrapper{Mgr: pm}

	_, err := wrapper.LoadPlugin(context.Background(), "native", nil)
	require.ErrorContains(t, err, "without plugins")
	require.Zero(t, starts)

	// The person's own Start, on the Plugins page, starts it.
	_, err = wrapper.ReloadPlugin(context.Background(), "native")
	require.ErrorContains(t, err, "makes none")
	require.Equal(t, 1, starts)
}
