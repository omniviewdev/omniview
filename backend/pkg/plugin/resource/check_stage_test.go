package resource

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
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
		got, durable, err := checkKey(owner, ingestTestEnvironment(environment), h)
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
		got, durable, err := checkKey("owner", weak, h)
		require.NoError(t, err)
		require.False(t, durable)
		require.Equal(t, h.key, got)
	}
	require.NotEqual(t, first.key, replacement.key)
}

func TestGraphCheckSubjectInvalidDurableIdentityCannotFallBackToLocalAddress(t *testing.T) {
	h := &sourceMemberHeader{key: "prior"}
	key, durable, err := checkKey("owner", ingestTestEnvironment("west"), h)
	require.Error(t, err)
	require.False(t, durable)
	require.Empty(t, key)
}

// An event that names no incarnation is told from one of an older object of the same name by when the object was made.
func TestASubjectSaysWhenItsObjectWasMade(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		require.Empty(t, rig.host.Engine().LoadPacks("p1", []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{{
			ID: "p1/named", Version: "1.0.0", Title: "Named", Category: check.CategoryReliability,
			Severity: severity.Warning, Maturity: check.MaturityStable, Target: check.Target{Provider: "p1", Type: "pods"},
			When: `self.facts.phase == "Running"`, Message: "it runs",
		}}}}))
		rig.start(t, "p1", checkRigConnection)
		open := rig.open(t, "pods")
		made := time.Date(2001, time.February, 3, 4, 5, 6, 0, time.UTC)
		dated := ingestObservation(open, "one", "uid-1", map[string]resourcev2.Value{}, nil)
		dated.Metadata.CreatedAt = &made
		ingestSnapshot(open, resourcev2.EnumerationExhausted, dated, ingestObservation(open, "two", "uid-2", map[string]resourcev2.Value{}, nil))
		rig.judge()

		got := map[string]time.Time{}
		require.Len(t, rig.host.feed.connections, 1)
		for connection := range rig.host.feed.connections {
			require.NoError(t, rig.host.feed.Subjects(t.Context(), connection, "pods", func(batch []checks.Subject) bool {
				for i := range batch {
					got[batch[i].Reference.Address.ID] = batch[i].Created
				}
				return true
			}))
		}
		require.Equal(t, map[string]time.Time{"one": made, "two": {}}, got)
	})
}
