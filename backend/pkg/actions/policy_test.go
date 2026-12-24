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

func TestAgentOperationConfirmation(t *testing.T) {
	explicit := &sdkaction.Descriptor{
		Effect:       sdkaction.EffectRead,
		Confirmation: &sdkaction.Confirmation{Title: "Read report", Message: "This report contains sensitive data.", Label: "Read"},
	}
	for _, tc := range []struct {
		name         string
		publicClass  AgentToolClass
		facts        AgentOperationFacts
		defaultAsk   bool
		mandatoryAsk bool
	}{
		{
			name: "custom handler", publicClass: AgentCustomTool,
			facts:      AgentOperationFacts{Class: AgentCustomTool},
			defaultAsk: true, mandatoryAsk: true,
		},
		{
			name: "connection preflight read", publicClass: AgentHostTool,
			facts: AgentOperationFacts{Class: AgentHostTool},
		},
		{
			name: "unresolved write group", publicClass: AgentHostTool,
			facts:      AgentOperationFacts{Class: AgentHostTool, GroupPreflight: true, Destructive: true},
			defaultAsk: true,
		},
		{
			name: "exact raw update", publicClass: AgentHostTool,
			facts:      AgentOperationFacts{Class: AgentHostTool, RawMutation: true, MutationVerb: "update", Destructive: true},
			defaultAsk: true,
		},
		{
			name: "exact raw delete without destructive hint", publicClass: AgentHostTool,
			facts:      AgentOperationFacts{Class: AgentHostTool, RawMutation: true, MutationVerb: "delete"},
			defaultAsk: true, mandatoryAsk: true,
		},
		{
			name: "explicit raw update", publicClass: AgentHostTool,
			facts:      AgentOperationFacts{Class: AgentHostTool, RawMutation: true, MutationVerb: "update", ExplicitConfirmation: true},
			defaultAsk: true, mandatoryAsk: true,
		},
		{
			name: "destructive host tool", publicClass: AgentHostTool,
			facts:      AgentOperationFacts{Class: AgentHostTool, Destructive: true},
			defaultAsk: true, mandatoryAsk: true,
		},
		{
			name: "explicit host read", publicClass: AgentHostTool,
			facts:      AgentOperationFacts{Class: AgentHostTool, ExplicitConfirmation: true},
			defaultAsk: true, mandatoryAsk: true,
		},
		{
			name: "exact read action in group", publicClass: AgentHostTool,
			facts:      AgentOperationFacts{Class: AgentResourceAction, Descriptor: &sdkaction.Descriptor{Effect: sdkaction.EffectRead}},
			defaultAsk: true,
		},
		{
			name: "standalone write action", publicClass: AgentResourceAction,
			facts:      AgentOperationFacts{Class: AgentResourceAction, Descriptor: &sdkaction.Descriptor{Effect: sdkaction.EffectWrite}, Destructive: true},
			defaultAsk: true,
		},
		{
			name: "exact destructive action in group", publicClass: AgentHostTool,
			facts:      AgentOperationFacts{Class: AgentResourceAction, Descriptor: &sdkaction.Descriptor{Effect: sdkaction.EffectDestructive}},
			defaultAsk: true, mandatoryAsk: true,
		},
		{
			name: "exact explicit read action in group", publicClass: AgentHostTool,
			facts:      AgentOperationFacts{Class: AgentResourceAction, Descriptor: explicit},
			defaultAsk: true, mandatoryAsk: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tool := AgentToolPolicy{Class: tc.publicClass}
			operation := tc.facts.Policy()
			require.Equal(t, tc.defaultAsk, tool.Confirm(operation, nil, nil), "default")
			require.Equal(t, tc.mandatoryAsk, tool.Confirm(operation, new(false), nil), "global waiver")
			require.Equal(t, tc.mandatoryAsk, tool.Confirm(operation, new(true), new(false)), "connection waiver")
			require.True(t, tool.Confirm(operation, new(false), new(true)), "connection opt-in")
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
