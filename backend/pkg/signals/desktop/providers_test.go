package desktop_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestProvidersListsTheFixedConnection(t *testing.T) {
	windows := newRealm()
	h, err := hub.New(hub.Config{Providers: hubtest.Providers{}, Policy: hubtest.Policy(nil)})
	require.NoError(t, err)
	t.Cleanup(h.Close)
	service, err := desktop.New(desktop.Config{
		Hub: h, Windows: windows,
		Admit: func(ctx context.Context, _, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) (context.Context, error) {
			return ctx, nil
		},
		Batch:   func(ctx context.Context) (context.Context, func()) { return ctx, func() {} },
		Current: func(context.Context) error { return nil },
		Emit:    func(string, string) {},
		Retired: windows.onRetire,
		Providers: func() ([]desktop.ProviderAnswer, error) {
			return []desktop.ProviderAnswer{{PluginID: "beta", Name: "Beta", Connections: []desktop.FixedConnection{{ID: "default", Name: "Beta's"}}}}, nil
		},
	})
	require.NoError(t, err)

	_, err = service.Providers(t.Context())
	require.Error(t, err, "only a window is told")

	ctx, _ := windows.window(t)
	answer, err := service.Providers(ctx)
	require.NoError(t, err)
	encoded, err := json.Marshal(answer)
	require.NoError(t, err)
	assert.JSONEq(t, `{"providers":[{"pluginId":"beta","name":"Beta","connections":[{"connection":"default","name":"Beta's"}]}]}`, string(encoded))
}
