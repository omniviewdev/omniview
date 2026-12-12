package actions

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

func TestAgentReadOnlyPresetRequiresHostClassification(t *testing.T) {
	for _, tc := range []struct {
		name    string
		class   AgentToolClass
		allowed bool
	}{
		{name: "host read", class: AgentHostTool, allowed: true},
		{name: "custom read hint", class: AgentCustomTool, allowed: false},
		{name: "resource action read effect", class: AgentResourceAction, allowed: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tool := AgentToolPolicy{Name: "inspect", Class: tc.class, ReadOnlyHint: true}
			require.Equal(t, tc.allowed, tool.Enabled(AgentPolicyScope{Preset: PresetReadOnly}, AgentPolicyScope{}, nil))
		})
	}
}

func TestAgentPresetOverridesRespectScopeAndNamedMembership(t *testing.T) {
	tool := AgentToolPolicy{Name: "plugin_inspect", Class: AgentCustomTool}
	presets := map[string][]string{"Inspect": {tool.Name}, "Other": {"plugin_other"}}
	lookup := func(name string) []string { return presets[name] }
	global := AgentPolicyScope{Preset: PresetNone, EnabledOverride: new(true)}
	require.True(t, tool.Enabled(global, AgentPolicyScope{}, lookup))
	require.False(t, tool.Enabled(global, AgentPolicyScope{Preset: "Other"}, lookup), "connection preset ignores a global override")
	require.False(t, tool.Enabled(global, AgentPolicyScope{Preset: "missing"}, lookup), "unknown preset does not fall back to global")
	require.False(t, tool.Enabled(global, AgentPolicyScope{Preset: "Inspect", EnabledOverride: new(false)}, lookup))
	global.EnabledOverride = new(false)
	require.True(t, tool.Enabled(global, AgentPolicyScope{Preset: "Inspect"}, lookup), "user-saved grant overrides global denial")
}

func TestAgentConfirmationWaiverCannotOverrideMandatoryConsent(t *testing.T) {
	explicit := &sdkaction.Descriptor{
		Effect:       sdkaction.EffectRead,
		Confirmation: &sdkaction.Confirmation{Title: "Read report", Message: "This report contains sensitive data.", Label: "Read"},
	}
	for _, tc := range []struct {
		name      string
		class     AgentToolClass
		operation AgentOperationPolicy
		required  bool
	}{
		{name: "custom handler", class: AgentCustomTool, required: true},
		{name: "host delete", class: AgentHostTool, operation: AgentOperationPolicy{HostRequired: true}, required: true},
		{name: "destructive action", class: AgentHostTool, operation: AgentOperationPolicy{Descriptor: &sdkaction.Descriptor{Effect: sdkaction.EffectDestructive}}, required: true},
		{name: "explicit read", class: AgentHostTool, operation: AgentOperationPolicy{Descriptor: explicit}, required: true},
		{name: "waivable group default", class: AgentHostTool, operation: AgentOperationPolicy{ConfirmByDefault: true}},
		{name: "waivable action default", class: AgentResourceAction, operation: AgentOperationPolicy{ConfirmByDefault: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tool := AgentToolPolicy{Class: tc.class}
			require.Equal(t, tc.required, tool.Confirm(tc.operation, new(false), nil))
			require.Equal(t, tc.required, tool.Confirm(tc.operation, new(true), new(false)))
		})
	}
}

func TestDelegatedResourcePolicyKeepsReadGrantNarrow(t *testing.T) {
	consumer := config.PluginMeta{ID: "flux", Requires: &config.RequiresSpec{Connections: []config.ConnectionRequirement{{Plugin: "kubernetes", Operations: []string{"catalog", "get", "update"}, ResourceTypes: []string{"flux/*"}}}}}
	owner := config.PluginMeta{ID: "kubernetes", Exports: &config.ExportsSpec{Connections: &config.ConnectionExport{Operations: []string{"catalog", "get", "update"}, ResourceTypes: []string{"flux/*"}}}}
	rights, err := config.GrantConnections(consumer, owner)
	require.NoError(t, err)
	grant := invocation.Delegation{Consumer: "flux", Owner: "kubernetes", Connection: "cluster", ReadOnly: true, Grant: rights}
	read := invocation.Target{Provider: "kubernetes", Connection: "cluster", ResourceType: "flux/items"}
	require.True(t, DelegatedResourceAllowed(&grant, "resource.Get", read))
	require.False(t, DelegatedResourceAllowed(&grant, "resource.Enumerate", read), "listing requires an independent right")
	require.False(t, DelegatedResourceAllowed(nil, "resource.Get", read))

	for _, target := range []invocation.Target{
		{Provider: "other", Connection: "cluster", ResourceType: "flux/items"},
		{Provider: "kubernetes", Connection: "other", ResourceType: "flux/items"},
		{Provider: "kubernetes", Connection: "cluster", ResourceType: "secret/items"},
	} {
		require.False(t, DelegatedResourceAllowed(&grant, "resource.Get", target))
	}
	update := read
	update.Action = "update"
	require.False(t, DelegatedResourceAllowed(&grant, "resource.Mutate", update))
	grant.ReadOnly = false
	require.True(t, DelegatedResourceAllowed(&grant, "resource.Mutate", update))
	update.Action = "delete"
	require.False(t, DelegatedResourceAllowed(&grant, "resource.Mutate", update))
}
