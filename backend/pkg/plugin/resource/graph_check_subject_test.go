package resource

import (
	"testing"

	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestGraphCheckSubjectIdentityFollowsScopeAndEnvironmentNotIncarnation(t *testing.T) {
	zone := resourcev2.ScopeEntry{Dimension: "zone", Value: "a/b"}
	group := resourcev2.ScopeEntry{Dimension: "group", Value: "one"}
	member := func(authority, incarnation string, scope ...resourcev2.ScopeEntry) *sourceMemberHeader {
		t.Helper()
		ref := resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
			Provider: "provider", Type: "item", ID: "current", Authority: authority, Scope: scope,
		}, Incarnation: &incarnation}
		key, err := resourcev2.AddressKey(ref.Address)
		require.NoError(t, err)
		return &sourceMemberHeader{reference: ref, key: key}
	}
	first := member("first", "original", zone, group)
	replacement := member("second", "recreated", group, zone)
	other := member("first", "original", group, resourcev2.ScopeEntry{Dimension: "zone", Value: "a"})
	key := func(owner, environment string, h *sourceMemberHeader) string {
		t.Helper()
		got, durable, err := graphCheckKey(owner, ingestTestEnvironment(environment), h)
		require.NoError(t, err)
		require.True(t, durable)
		return got
	}
	original := key("owner", "west", first)
	require.Equal(t, original, key("owner", "west", replacement))
	require.NotEqual(t, original, key("owner", "west", other))
	require.NotEqual(t, original, key("other", "west", first))
	require.NotEqual(t, original, key("owner", "east", first))

	// A weak fingerprint must not join two independently issued authorities.
	weak := []resourcev2.EnvironmentIdentity{{Scheme: "hint", ID: "west", Strength: resourcev2.EnvironmentWeak}}
	for _, h := range []*sourceMemberHeader{first, replacement} {
		got, durable, err := graphCheckKey("owner", weak, h)
		require.NoError(t, err)
		require.False(t, durable)
		require.Equal(t, h.key, got)
	}
	require.NotEqual(t, first.key, replacement.key)
}

func TestGraphCheckSubjectInvalidDurableIdentityCannotFallBackToLocalAddress(t *testing.T) {
	h := &sourceMemberHeader{key: "prior"}
	key, durable, err := graphCheckKey("owner", ingestTestEnvironment("west"), h)
	require.Error(t, err)
	require.False(t, durable)
	require.Empty(t, key)
}
