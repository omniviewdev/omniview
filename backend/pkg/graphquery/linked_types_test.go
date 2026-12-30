package graphquery

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
)

// What can link to a type: the types that declare what a rule joins to it, or a relationship with it, told as a list, as not known yet, or as a type that is not there.

func canLinkRules() []graphhistory.KeyLinkRule {
	rule := func(name string, join graphhistory.KeyJoin, kind, with, relationship string, strength graphhistory.KeyStrength) graphhistory.KeyLinkRule {
		return graphhistory.KeyLinkRule{Name: name, Join: join, Kind: kind, With: with, Agree: nil, Relationship: relationship, Sense: graphhistory.SenseSymmetric, Strength: strength}
	}
	return []graphhistory.KeyLinkRule{
		rule("uses arn", graphhistory.JoinReference, "arn", "", "uses", graphhistory.KeyStrong),
		rule("same serial", graphhistory.JoinHolders, "serial", "", "same_resource", graphhistory.KeyStrong),
		rule("same host with port", graphhistory.JoinPair, "host", "port", "same_resource", graphhistory.KeyWeak),
	}
}

func typeOf(name string, holds []string, refers []string, targets ...string) TypeDeclaration {
	declared := TypeDeclaration{Type: name, Holds: holds, Refers: nil, Targets: targets}
	for _, kind := range refers {
		declared.Refers = append(declared.Refers, TypeReference{Kind: kind, Relationship: "uses"})
	}
	return declared
}

func declaredEstate() []ConnectionDeclarations {
	return []ConnectionDeclarations{
		{Plugin: "acme", Connection: "one", Planned: true, Types: []TypeDeclaration{
			typeOf("widgets", []string{"serial"}, []string{"arn"}, "gears"),
			typeOf("gears", nil, nil),
			typeOf("cogs", nil, nil, "widgets"),
			typeOf("lamps", []string{"host", "port"}, nil),
			typeOf("loose", nil, nil),
		}},
		{Plugin: "globex", Connection: "two", Planned: true, Types: []TypeDeclaration{
			typeOf("certificates", []string{"arn"}, nil),
			typeOf("mirrors", []string{"serial"}, nil),
			typeOf("half", []string{"host"}, nil),
			typeOf("whole", []string{"host", "port"}, nil),
			// Declares a relationship with a type of this name, in its own connection only.
			typeOf("strangers", nil, nil, "widgets"),
		}},
	}
}

func canLinkNames(types []LinkedType) []string {
	names := []string{}
	for _, one := range types {
		name := one.PluginID + "/" + one.Type
		if one.Weak {
			name += " weak"
		}
		names = append(names, name)
	}
	return names
}

func TestTheTypesThatCanLinkToATypeAreTheOnesWhatItDeclaresCanJoin(t *testing.T) {
	for _, one := range []struct {
		plugin, connection, typ string
		types                   []string
	}{
		// A reference to a holder, holders of one value, and its own relationships and those that point at it.
		{"acme", "one", "widgets", []string{"acme/cogs", "acme/gears", "acme/widgets", "globex/certificates", "globex/mirrors"}},
		// The holder of a value is linked to what refers to it.
		{"globex", "two", "certificates", []string{"acme/widgets"}},
		{"acme", "one", "gears", []string{"acme/widgets"}},
		// A pair needs both kinds at both ends.
		{"acme", "one", "lamps", []string{"acme/lamps weak", "globex/whole weak"}},
		{"acme", "one", "loose", []string{}},
	} {
		got := linkableTypes(declaredEstate(), canLinkRules(), one.plugin, one.connection, one.typ)
		assert.Equal(t, LinkedTypesListed, got.State, one.typ)
		assert.Equal(t, one.types, canLinkNames(got.Types), one.typ)
		assert.False(t, got.Truncated, one.typ)
	}
}

func TestWhatCanLinkIsNotKnownYetOrTheTypeIsNotThereAndNeverNone(t *testing.T) {
	got := linkableTypes(declaredEstate(), canLinkRules(), "acme", "one", "nothing")
	assert.Equal(t, LinkedTypes{State: LinkedTypesUnknownType, Types: []LinkedType{}, Truncated: false}, got)

	got = linkableTypes(declaredEstate(), canLinkRules(), "acme", "other", "widgets")
	assert.Equal(t, LinkedTypesNotKnownYet, got.State, "a connection that is not there")

	unplanned := declaredEstate()
	unplanned[0].Planned = false
	got = linkableTypes(unplanned, canLinkRules(), "acme", "one", "widgets")
	assert.Equal(t, LinkedTypes{State: LinkedTypesNotKnownYet, Types: []LinkedType{}, Truncated: false}, got, "its own connection has said nothing")

	unplanned = declaredEstate()
	unplanned[1].Planned = false
	got = linkableTypes(unplanned, canLinkRules(), "acme", "one", "loose")
	assert.Equal(t, LinkedTypesNotKnownYet, got.State, "another connection may hold what joins it")
	got = linkableTypes(unplanned, canLinkRules(), "acme", "one", "widgets")
	assert.Equal(t, LinkedTypesNotKnownYet, got.State)
	assert.Equal(t, []string{"acme/cogs", "acme/gears", "acme/widgets"}, canLinkNames(got.Types), "what is known is listed")
}

func TestTheListOfLinkedTypesIsBounded(t *testing.T) {
	many := declaredEstate()
	for i := range MaxCountTypes + 3 {
		many[1].Types = append(many[1].Types, typeOf(fmt.Sprintf("serial%03d", i), []string{"serial"}, nil))
	}
	got := linkableTypes(many, canLinkRules(), "acme", "one", "widgets")
	assert.Len(t, got.Types, MaxCountTypes)
	assert.True(t, got.Truncated)
}

// Two types of one plugin that hold a kind do not hold one value of it: an identity is one resource's. The type itself, listed by another connection, and another plugin's type that holds the kind, may.
func TestTwoTypesOfOnePluginAreNotOfferedForAValueTheyBothHold(t *testing.T) {
	declared := []ConnectionDeclarations{
		{Plugin: "acme", Connection: "one", Planned: true, Types: []TypeDeclaration{typeOf("buckets", []string{"serial"}, nil), typeOf("roles", []string{"serial"}, nil)}},
		{Plugin: "globex", Connection: "one", Planned: true, Types: []TypeDeclaration{typeOf("mirrors", []string{"serial"}, nil)}},
	}

	got := linkableTypes(declared, canLinkRules(), "acme", "one", "buckets")

	assert.Equal(t, []string{"acme/buckets", "globex/mirrors"}, canLinkNames(got.Types))
}

func TestATypeThatASureAndAProbableRuleBothJoinIsNotWeak(t *testing.T) {
	declared := []ConnectionDeclarations{
		{Plugin: "acme", Connection: "one", Planned: true, Types: []TypeDeclaration{typeOf("lamps", []string{"host", "port", "serial"}, nil)}},
		{Plugin: "globex", Connection: "one", Planned: true, Types: []TypeDeclaration{typeOf("bulbs", []string{"host", "port", "serial"}, nil)}},
	}
	for _, rules := range [][]graphhistory.KeyLinkRule{canLinkRules(), reversed(canLinkRules())} {
		got := linkableTypes(declared, rules, "acme", "one", "lamps")

		assert.Contains(t, got.Types, LinkedType{PluginID: "globex", Type: "bulbs", Weak: false, Connection: "one"})
	}
}

func reversed(rules []graphhistory.KeyLinkRule) []graphhistory.KeyLinkRule {
	slices.Reverse(rules)
	return rules
}

// Every link that the captured catalogs of the Kubernetes and AWS plugins make is between types that are offered for one another.
func TestEveryLinkOfTheCapturedCatalogsIsBetweenTypesThatAreOffered(t *testing.T) {
	var rules []graphhistory.KeyLinkRule
	readEstateFile(t, "rules.json", &rules)
	var aws struct {
		Types []struct {
			Type string          `json:"type"`
			Keys []link.KeyField `json:"keys"`
		} `json:"types"`
	}
	readEstateFile(t, "aws/catalog.json", &aws)
	var kubernetes struct {
		Types map[string][]link.KeyField `json:"types"`
	}
	readEstateFile(t, "kubernetes/keys.json", &kubernetes)
	declares := func(typ string, keys []link.KeyField) TypeDeclaration {
		one := TypeDeclaration{Type: typ, Holds: nil, Refers: nil, Targets: nil}
		for _, field := range keys {
			if field.Relationship == "" {
				one.Holds = append(one.Holds, field.Kind)
			} else {
				one.Refers = append(one.Refers, TypeReference{Kind: field.Kind, Relationship: field.Relationship})
			}
		}
		return one
	}
	declared := []ConnectionDeclarations{
		{Plugin: "aws", Connection: "one", Planned: true, Types: nil}, {Plugin: "kubernetes", Connection: "one", Planned: true, Types: nil},
	}
	for _, typ := range aws.Types {
		declared[0].Types = append(declared[0].Types, declares(typ.Type, typ.Keys))
	}
	for typ, keys := range kubernetes.Types {
		declared[1].Types = append(declared[1].Types, declares(typ, keys))
	}
	// An end of a link is `plugin/type/name`, and a type and a name may each hold a slash.
	endOf := func(id string) (string, string) {
		plugin, rest, _ := strings.Cut(id, "/")
		found := ""
		for _, one := range declared {
			for _, typ := range one.Types {
				if one.Plugin == plugin && strings.HasPrefix(rest, typ.Type+"/") && len(typ.Type) > len(found) {
					found = typ.Type
				}
			}
		}
		require.NotEmpty(t, found, id)
		return plugin, found
	}
	var captured struct {
		Links []struct{ From, To, Strength string } `json:"links"`
	}
	readEstateFile(t, "links.json", &captured)
	require.NotEmpty(t, captured.Links)

	for _, made := range captured.Links {
		fromPlugin, from := endOf(made.From)
		toPlugin, to := endOf(made.To)
		offered := linkableTypes(declared, rules, fromPlugin, "one", from)
		assert.Contains(t, canLinkNames(offered.Types), toPlugin+"/"+to, "%s to %s", made.From, made.To)
		back := linkableTypes(declared, rules, toPlugin, "one", to)
		assert.Contains(t, canLinkNames(back.Types), fromPlugin+"/"+from, "%s to %s, read from its far end", made.From, made.To)
	}
}
