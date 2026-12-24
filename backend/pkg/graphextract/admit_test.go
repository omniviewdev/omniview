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

func TestAdmitRefusesRecursiveFieldAndScopePaths(t *testing.T) {
	for _, tc := range []struct {
		path   string
		refuse bool
	}{
		{"@dig:x", true},
		{"a.@dig:x", true},
		{"a|@dig:x", true},
		{"a.[b,@dig:x]", true},
		{`a.#(@dig == "bad").value`, true},
		{`a.#(name=="@dig:x").value`, false},
		{`a.addr@dig.test`, false},
		{`a|@flatten:{"deep":true}`, true},
		{`a|@flatten:{"de\u0065p":1}`, true},
		{`a|@flatten:{"deep":false}`, false},
		{`a.#.v|@flatten`, false},
		{`a.\@dig:x`, false},
		{"a.@digital", false},
	} {
		t.Run(tc.path, func(t *testing.T) {
			edge, scope := grants(resourcev2.RelUses, resourcev2.EdgeOutgoing), grants("acme.grants", resourcev2.EdgeOutgoing)
			edge.Extractor.FieldPath = tc.path
			scope.ScopeExtractors = []resourcev2.ScopeExtractor{{Dimension: "zone", FieldPath: tc.path}}
			all := map[string][]resourcev2.RelationshipDescriptor{"widgets": {edge, scope}}
			kept, refused := Admit("acme", all)
			if tc.refuse {
				assert.Empty(t, kept["widgets"])
				assert.ElementsMatch(t, []resourcev2.RelationshipType{edge.Type, scope.Type}, refused)
			} else {
				assert.Empty(t, refused)
				assert.Equal(t, all, kept)
			}
		})
	}
}

func TestExtractCompiledPathGrammar(t *testing.T) {
	for _, tc := range []struct {
		path     string
		compiled bool
		flatten  bool
	}{
		{"spec.nodeName", true, false},
		{`meta.annotations.acme\.test/owner`, true, false},
		{`a.x\\y.b\.c`, true, false},
		{`a.\#.\!true.\*.\?.x`, false, false},
		{`a.x\|b`, false, false},
		{`a.x\|b.d`, false, false},
		{`a.#.x\|b`, false, false},
		{`a.\|`, false, false},
		{`a.x\@b`, false, false},
		{`a.01.v.0`, true, false},
		{"#", true, false},
		{"a.#.v.#", true, false},
		{"spec.groups.#.names|@flatten", true, true},
		{"spec.rules.#.paths.#.to|@flatten", true, true},
		{"a.#.v.#|@flatten", false, false},
		{`a.#(0=="foo").1`, false, false},
		{`a.#(kind=="ReplicaSet").name.x`, false, false},
		{"a.#.*", false, false},
		{"a...b", false, false},
		{"a.", false, false},
		{`a.b\`, false, false},
		{"a.!true", false, false},
		{"a.@dig:x", false, false},
		{"a.[name,kind]", false, false},
		{"a.#.v|@this|@flatten", false, false},
		{`a.\#|@flatten`, false, false},
	} {
		t.Run(tc.path, func(t *testing.T) {
			_, flatten, ok := compiledPath(tc.path)
			assert.Equal(t, tc.compiled, ok)
			assert.Equal(t, tc.flatten, flatten)
		})
	}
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
