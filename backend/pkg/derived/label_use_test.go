package derived

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A key that no held object of the condition's types has is counted as none of those looked at. An object that nobody
// holds, or whose labels are not held, was not looked at.
func TestLabelUseCountsTheHeldObjectsOfTheTypes(t *testing.T) {
	held := []*Holder{{}}
	object := func(typ string, labels map[string]string) *entity {
		return &entity{provider: "acme", typ: typ, labels: labels, hasLabels: true, holders: held}
	}
	e := &Engine{entities: map[string]*entity{
		"a": object("acme:x/cog", map[string]string{"team": "a"}),
		"b": object("acme:x/cog", nil),
		"c": object("acme:y/gear", map[string]string{"team": "b"}),
		"d": {provider: "acme", typ: "acme:x/cog", hasLabels: true},
		"e": {provider: "acme", typ: "acme:x/cog", holders: held},
	}}

	got := e.labelUse([]LabelAsk{
		{Label: "team", Types: []LabelType{{Provider: "acme", Type: "acme:x/cog"}}},
		{Label: "tema", Types: []LabelType{{Provider: "acme", Type: "acme:x/*"}}},
		{Label: "team"},
		{Label: "team", Types: []LabelType{{Provider: "other", Type: "acme:x/cog"}}},
	})

	assert.Equal(t, []LabelCount{{Seen: 2, With: 1}, {Seen: 2, With: 0}, {Seen: 3, With: 2}, {Seen: 0, With: 0}}, got)
}
