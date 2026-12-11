package estatepolicy

import (
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestReviewedPolicyUsesExactKubernetesTypesAndNamespacePartitions(t *testing.T) {
	policy, err := Load(fstest.MapFS{}, false)
	require.NoError(t, err)
	require.NotNil(t, policy)
	rules := make(map[string]resource.EstateInventoryRule)
	for _, rule := range policy("kubernetes") {
		rules[rule.ResourceType] = rule
	}
	reviewed := []struct{ kind, partition, model string }{
		{"k8s:/pods", "namespace", "kubernetes.model.v1/v1"},
		{"k8s:/services", "namespace", "kubernetes.model.v1/v1"},
		{"k8s:apps/deployments", "namespace", "kubernetes.model.v1/apps/v1"},
		{"k8s:/serviceaccounts", "namespace", "kubernetes.model.v1/v1"},
		{"k8s:/namespaces", "", "kubernetes.model.v1/v1"},
		{"k8s:rbac.authorization.k8s.io/clusterroles", "", "kubernetes.model.v1/rbac.authorization.k8s.io/v1"},
	}
	require.Len(t, rules, len(reviewed))
	for _, want := range reviewed {
		require.Contains(t, rules, want.kind)
		require.Equal(t, want.partition, rules[want.kind].PartitionDimension)
		require.Equal(t, want.model, rules[want.kind].Representation)
		require.Equal(t, resourcev2.QueryScope{{Dimension: "name", Match: resourcev2.ScopeAny}}, rules[want.kind].Scope)
	}
	for _, kind := range []string{"k8s:/secrets", "k8s:/configmaps", "k8s:/events", "k8s:custom.example/clusterroles"} {
		require.NotContains(t, rules, kind)
	}
	require.Empty(t, policy("Kubernetes"))
	require.Empty(t, policy("other"))
}

func TestLocalPolicyOverridesOnlyNamedPlugins(t *testing.T) {
	policy, err := Load(fstest.MapFS{FileName: {Data: []byte(`plugins:
  kubernetes: []
  example:
    - type: example:groups/widgets
      representation: example/widget.v1
      partition_by: group
      scope:
        - {dimension: group, match: oneOf, values: [north, west]}
        - {dimension: name, match: any}
`)}}, false)
	require.NoError(t, err)
	require.Empty(t, policy("kubernetes"), "an empty list opts out instead of falling back to bundled rules")
	require.Equal(t, []resource.EstateInventoryRule{{
		PluginID: "example", ResourceType: "example:groups/widgets", Representation: "example/widget.v1", PartitionDimension: "group",
		Scope: resourcev2.QueryScope{{Dimension: "group", Match: resourcev2.ScopeOneOf, Values: new([]string{"north", "west"})}, {Dimension: "name", Match: resourcev2.ScopeAny}},
	}}, policy("example"))
}

func TestDisabledOrMalformedLocalPolicyNeverRestoresDefaults(t *testing.T) {
	for _, tc := range []struct {
		name, config  string
		forceOff, bad bool
	}{
		{name: "disabled", config: "disabled: true"},
		{name: "startup override", config: ": bad yaml", forceOff: true},
		{name: "all plugins opted out", config: "plugins: {kubernetes: []}"},
		{name: "unknown field", config: "disabld: true", bad: true},
		{name: "unfinished disable", config: "disabled:", bad: true},
		{name: "null plugin map", config: "plugins: null", bad: true},
		{name: "wildcard type", config: "plugins: {kubernetes: [{type: 'k8s:/*', representation: v1}]}", bad: true},
		{name: "unbounded partition", config: "plugins: {kubernetes: [{type: pods, representation: v1, partition_by: namespace, scope: [{dimension: namespace, match: any}]}]}", bad: true},
		{name: "null override", config: "plugins: {kubernetes: null}", bad: true},
		{name: "two documents", config: "disabled: true\n---\n{}", bad: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			policy, err := Load(fstest.MapFS{FileName: {Data: []byte(tc.config)}}, tc.forceOff)
			if tc.bad {
				require.Error(t, err)
				require.NotErrorIs(t, err, ErrDisabled)
			} else {
				require.ErrorIs(t, err, ErrDisabled)
			}
			require.Nil(t, policy)
		})
	}
}
