package mcprelay

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// scopeCovers is a copy of the check that the SDK's controller makes for a read, which the SDK does not export. The SDK exports one answer of it, which source updates are admitted by: the
// guarantee of the first capability of source updates whose scope contains the scope of a target ([resourcev2.SourceGuaranteeForTarget]), and none when none does. A descriptor with one
// such capability is therefore the SDK's answer to "does this scope contain that one", and the copy must give it for every pair of scopes, so that a change of the SDK cannot make them differ
// unseen.
func TestScopeCoversIsTheContainmentTheSDKAdmitsAReadBy(t *testing.T) {
	scopes := reachTestScopes()
	covers, refuses := 0, 0
	for _, outer := range scopes {
		descriptor := resourcev2.ResourceType{Capabilities: []resourcev2.Capability{
			{Operation: resourcev2.OperationSourceUpdates, Scope: outer, Guarantee: resourcev2.ContinuityBestEffort},
		}}
		for _, inner := range scopes {
			sdk := resourcev2.SourceGuaranteeForTarget(descriptor, resourcev2.ReadTarget{Scope: inner}) != ""
			require.Equal(t, sdk, scopeCovers(outer, inner), "a capability of %s and a target of %s", describeScope(outer), describeScope(inner))
			if sdk {
				covers++
			} else {
				refuses++
			}
		}
	}
	require.Positive(t, covers, "the pairs hold some that the SDK admits")
	require.Positive(t, refuses, "and some that it refuses")
}

// reachTestScopes is every scope of two dimensions that a capability or a target may be made of, valid or not: none, none that is not nil, and one or both of the dimensions, of another
// dimension, and in another order, each constraint any or one of, with the values of a selection that are a subset of another's, that match nothing, or that are absent.
func reachTestScopes() []resourcev2.QueryScope {
	values := func(of ...string) *[]string { return &of }
	constraints := func(dimension string) []resourcev2.ScopeConstraint {
		return []resourcev2.ScopeConstraint{
			{Dimension: dimension, Match: resourcev2.ScopeAny},
			{Dimension: dimension, Match: resourcev2.ScopeOneOf, Values: values("a")},
			{Dimension: dimension, Match: resourcev2.ScopeOneOf, Values: values("a", "b")},
			{Dimension: dimension, Match: resourcev2.ScopeOneOf, Values: values("b")},
			{Dimension: dimension, Match: resourcev2.ScopeOneOf, Values: values()},
			{Dimension: dimension, Match: resourcev2.ScopeOneOf, Values: nil},
			{Dimension: dimension, Match: resourcev2.ScopeAny, Values: values("a")},
		}
	}
	scopes := []resourcev2.QueryScope{nil, {}}
	for _, first := range constraints("d1") {
		scopes = append(scopes, resourcev2.QueryScope{first})
		for _, second := range constraints("d2") {
			scopes = append(scopes, resourcev2.QueryScope{first, second}, resourcev2.QueryScope{second, first})
		}
	}
	return append(scopes, resourcev2.QueryScope{{Dimension: "other", Match: resourcev2.ScopeAny}})
}

// describeScope writes a scope as a failure says it, without the SDK's encoder, which refuses the scopes that are not valid.
func describeScope(scope resourcev2.QueryScope) string {
	if scope == nil {
		return "no scope"
	}
	out := make([]string, 0, len(scope))
	for _, constraint := range scope {
		text := fmt.Sprintf("%s:%s", constraint.Dimension, constraint.Match)
		if constraint.Values != nil {
			text += fmt.Sprintf("%q", *constraint.Values)
		}
		out = append(out, text)
	}
	return "[" + strings.Join(out, " ") + "]"
}
