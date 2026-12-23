package graphquery

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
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
