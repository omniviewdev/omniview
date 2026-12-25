package mcprelay

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
)

// The rules a person gave a connection were given for the system it reached: what they give ends with it, and what they refuse stays.
func TestEndConnectionGrantsEndsWhatWasGivenAndKeepsWhatWasRefused(t *testing.T) {
	h := newHarness(t)
	s, ctx := h.service, h.settingsCtx
	moved := Scope{PluginID: "kubernetes", ConnectionID: "prod"}
	stays := Scope{PluginID: "kubernetes", ConnectionID: "other"}
	require.NoError(t, s.SetBlockConnectionsByDefault(ctx, true))
	for _, scope := range []Scope{moved, stays} {
		require.NoError(t, s.SetConnectionAccess(ctx, scope.PluginID, "", scope.ConnectionID, actions.AccessAllowed))
		require.NoError(t, s.SetToolOverride(ctx, scope, "kubernetes_resource_write", ToolOverride{Enabled: new(true), Confirm: new(false)}))
		require.NoError(t, s.SetToolOverride(ctx, scope, "kubernetes_resource_read", ToolOverride{Enabled: new(false)}))
	}

	require.NoError(t, h.relay.EndConnectionGrants(t.Context(), moved.PluginID, moved.ConnectionID))

	after := relaySettingsConfig(h.relay)
	require.False(t, after.ConnectionAccess(moved.PluginID, moved.ConnectionID))
	require.Equal(t, map[string]ToolOverride{"kubernetes_resource_read": {Enabled: new(false)}}, after.Connections["kubernetes"]["prod"].ToolOverrides)
	require.True(t, after.ConnectionAccess(stays.PluginID, stays.ConnectionID))
	require.Len(t, after.Connections["kubernetes"]["other"].ToolOverrides, 2)
}
