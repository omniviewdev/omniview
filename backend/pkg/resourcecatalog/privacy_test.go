package resourcecatalog

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// pointerPrivacy is the privacy of the pointer the tokens spell, asked one step at a time as a caller walking a record does.
func pointerPrivacy(privacy *PointerPrivacy, tokens ...string) PrivacyScope {
	at := privacy.Root()
	for _, token := range tokens {
		at = privacy.Child(at, token)
	}
	return at
}

// The privacy of a record pointer is its scope: named, patterned and additional properties, items, tuple positions and the tail after them, through
// references and composition. A value above a sensitive schema may hold it.
func TestPointerPrivacyFollowsTheScopeOfEveryPointer(t *testing.T) {
	schema := fixtureSchema(t, resourcev2.DialectJSONSchema202012, `{"type":"object","properties":{
		"name":   {"type":"string"},
		"spec":   {"$ref":"#/$defs/spec"},
		"tuple":  {"type":"array","prefixItems":[{"type":"string"},{"type":"string","format":"password"}],"items":{"type":"string","writeOnly":true}},
		"labels": {"type":"object","additionalProperties":{"type":"string"}}},
		"patternProperties": {"^pin$": {"type":"string","writeOnly":true}},
		"$defs": {"spec": {"allOf":[{"type":"object","properties":{"key":{"type":"string","x-sensitive":true},"size":{"type":"integer"}}}]}}}`)
	privacy := NewPointerPrivacy(context.Background(), schema, DefaultPolicy())
	for _, tc := range []struct {
		tokens            []string
		sensitive, within bool
	}{
		{nil, false, true},
		{[]string{"name"}, false, false},
		{[]string{"pin"}, true, true},
		{[]string{"spec"}, false, true},
		{[]string{"spec", "key"}, true, true},
		{[]string{"spec", "key", "deeper"}, true, true},
		{[]string{"spec", "size"}, false, false},
		{[]string{"tuple", "0"}, false, false},
		{[]string{"tuple", "1"}, true, true},
		{[]string{"tuple", "2"}, true, true},
		{[]string{"labels", "any"}, false, false},
	} {
		at := pointerPrivacy(privacy, tc.tokens...)
		require.Equal(t, tc.sensitive, at.Sensitive(), "%v", tc.tokens)
		require.Equal(t, tc.within, at.Within(), "%v", tc.tokens)
	}
}

// A document with a keyword the scope does not model, and a walk past the budget, are taken as sensitive everywhere: their privacy is not known.
func TestPointerPrivacyFailsClosed(t *testing.T) {
	unmodelled := fixtureSchema(t, resourcev2.DialectJSONSchema202012, `{"type":"object","properties":{
		"name": {"type":"string"},
		"other": {"not": {"type":"integer"}}}}`)
	privacy := NewPointerPrivacy(context.Background(), unmodelled, DefaultPolicy())
	require.True(t, pointerPrivacy(privacy).Sensitive())
	require.True(t, pointerPrivacy(privacy, "name").Sensitive())

	plain := fixtureSchema(t, resourcev2.DialectJSONSchema202012, `{"type":"object","properties":{"a":{"type":"string"},"b":{"type":"string"}}}`)
	policy := DefaultPolicy()
	policy.MaxNavigationVisits = 3
	bounded := NewPointerPrivacy(context.Background(), plain, policy)
	require.False(t, pointerPrivacy(bounded, "a").Sensitive())
	// The budget is one for every pointer this instance is asked about.
	require.True(t, pointerPrivacy(bounded, "b").Sensitive())
	require.True(t, pointerPrivacy(bounded, "a").Sensitive())

	// A sensitive signal alone does not close the document: its scope models it.
	signalled := fixtureSchema(t, resourcev2.DialectJSONSchema202012, `{"type":"object","properties":{"a":{"type":"string","writeOnly":true},"b":{"type":"string"}}}`)
	open := NewPointerPrivacy(context.Background(), signalled, DefaultPolicy())
	require.True(t, pointerPrivacy(open, "a").Sensitive())
	require.False(t, pointerPrivacy(open, "b").Sensitive())
}
