package graphextract

import (
	"testing"

	"github.com/stretchr/testify/assert"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func grants(relationship resourcev2.RelationshipType, direction resourcev2.EdgeDirection) resourcev2.RelationshipDescriptor {
	return declared(relationship, "gizmos", direction, resourcev2.MethodFieldPath, "spec.to")
}

func TestAdmitTakesWhatTheVocabularyAllows(t *testing.T) {
	all := map[string][]resourcev2.RelationshipDescriptor{
		"widgets": {grants(resourcev2.RelUses, resourcev2.EdgeOutgoing), grants("acme.grants", resourcev2.EdgeOutgoing)},
		"gizmos":  {grants("acme.grants", resourcev2.EdgeOutgoing)},
	}

	kept, refused := Admit("acme", all)

	assert.Equal(t, all, kept, "a core relationship, and a relation of the plugin's own that its declarations agree on, are taken")
	assert.Empty(t, refused)
}

func TestAdmitRefusesARelationOfAnotherPlugin(t *testing.T) {
	all := map[string][]resourcev2.RelationshipDescriptor{
		"widgets": {grants(resourcev2.RelUses, resourcev2.EdgeOutgoing), grants("other.grants", resourcev2.EdgeOutgoing), grants("acme", resourcev2.EdgeOutgoing)},
		"gizmos":  {grants("acme.grants", resourcev2.EdgeOutgoing)},
	}

	kept, refused := Admit("acme", all)

	assert.Equal(t, []resourcev2.RelationshipType{"acme", "other.grants"}, refused, "a plugin has no say in what another's relations mean, and a name with no dot is none of its own")
	assert.Equal(t, map[string][]resourcev2.RelationshipDescriptor{
		"widgets": {grants(resourcev2.RelUses, resourcev2.EdgeOutgoing)},
		"gizmos":  {grants("acme.grants", resourcev2.EdgeOutgoing)},
	}, kept)
	assert.Len(t, all["widgets"], 3, "what was declared is left as it was")
}

func TestAdmitLinksTakesTheRelationsOfThePluginAndTheCore(t *testing.T) {
	types := []resourcev2.ResourceType{
		{Type: "widgets", Links: []string{"owns", "acme.grants", "member_of"}},
		{Type: "gizmos", Links: nil},
	}

	kept, refused := AdmitLinks("acme", types)

	assert.Equal(t, types, kept, "a core relation and a relation under the prefix of the plugin are taken")
	assert.Empty(t, refused)
}

func TestAdmitLinksRefusesARelationOfAnotherPluginAndLeavesTheCatalogAlone(t *testing.T) {
	types := []resourcev2.ResourceType{
		{Type: "widgets", Links: []string{"owns", "other.grants", "acme.grants", "grants"}},
		{Type: "gizmos", Links: []string{"other.grants"}},
	}

	kept, refused := AdmitLinks("acme", types)

	assert.Equal(t, []resourcev2.RelationshipType{"grants", "other.grants"}, refused)
	assert.Equal(t, []string{"owns", "acme.grants"}, kept[0].Links)
	assert.Empty(t, kept[1].Links)
	assert.Equal(t, []string{"owns", "other.grants", "acme.grants", "grants"}, types[0].Links, "the types that were given are not changed")
}

func TestAdmitRefusesARelationWhoseDeclarationsDisagreeOnADirection(t *testing.T) {
	all := map[string][]resourcev2.RelationshipDescriptor{
		"widgets": {grants("acme.grants", resourcev2.EdgeOutgoing)},
		"gizmos":  {grants("acme.grants", resourcev2.EdgeIncoming), grants("acme.owns", resourcev2.EdgeIncoming)},
		"parts":   {grants("acme.owns", resourcev2.EdgeIncoming)},
	}

	kept, refused := Admit("acme", all)

	assert.Equal(t, []resourcev2.RelationshipType{"acme.grants"}, refused, "a plugin relation is held by the end that its declarations share, and a relation that has two has none")
	assert.Empty(t, kept["widgets"])
	assert.Len(t, kept["gizmos"], 1)
	assert.Len(t, kept["parts"], 1)
}
