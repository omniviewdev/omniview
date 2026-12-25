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

// A preset of the person's that gives a write and leaves reads out is not dropped for the wider default: the reset gives nothing it did not give.
func TestEndConnectionGrantsGivesNothingAPresetLeftOut(t *testing.T) {
	read := ToolInfo{MCPName: "kubernetes_resource_read", PluginID: "kubernetes", Scope: ScopeConnection}
	other := ToolInfo{MCPName: "kubernetes_resource_list", PluginID: "kubernetes", Scope: ScopeConnection}
	for name, test := range map[string]struct {
		global string
		preset []string
		on     []string
	}{
		"writes alone":   {global: actions.PresetReadOnly, preset: []string{"kubernetes_resource_write"}, on: nil},
		"a read and one": {global: actions.PresetReadOnly, preset: []string{read.MCPName, "kubernetes_resource_write"}, on: []string{read.MCPName}},
		"under none":     {global: actions.PresetNone, preset: []string{read.MCPName, "kubernetes_resource_write"}, on: nil},
	} {
		t.Run(name, func(t *testing.T) {
			c := DefaultConfig("token")
			c.Global.Preset = test.global
			c.UserPresets = map[string]UserPreset{"mine": {Tools: test.preset, Owners: nil}}
			c.Connections = map[string]map[string]ConnectionPolicy{"kubernetes": {"prod": {Access: actions.AccessAllowed, Policy: Policy{Preset: "mine", ToolOverrides: nil}}}}

			require.True(t, c.endGrants("kubernetes", "prod", []ToolInfo{read, other}))

			row := c.Connections["kubernetes"]["prod"]
			require.Equal(t, actions.AccessInherit, row.Access)
			var on []string
			for tool, choice := range row.ToolOverrides {
				require.True(t, *choice.Enabled)
				on = append(on, tool)
			}
			require.Equal(t, test.on, on)
			if test.global == actions.PresetReadOnly {
				require.Equal(t, actions.PresetNone, row.Preset, "what the default gives beyond the preset stays refused")
			}
		})
	}
}
