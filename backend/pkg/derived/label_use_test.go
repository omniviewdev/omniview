package derived

import (
	"testing"

	"github.com/stretchr/testify/assert"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// held is an engine that holds objects of acme, whose types are declared with their policies.
func held(policies map[string]*resourcev2.HistoryPolicy, objects map[string]struct {
	typ    string
	labels map[string]string
}) *Engine {
	e := &Engine{entities: map[string]*entity{}, byType: map[typeKey]map[*entity]struct{}{}, known: map[typeKey]*typeInfo{}}
	for typ, policy := range policies {
		e.known[typeKey{provider: "acme", typ: typ}] = &typeInfo{provider: "acme", typ: typ, declared: true, history: policy}
	}
	for key, object := range objects {
		n := &entity{provider: "acme", typ: object.typ, labels: object.labels, hasLabels: true, holders: []*Holder{{}}}
		e.entities[key] = n
		of := n.typeOf()
		if e.byType[of] == nil {
			e.byType[of] = map[*entity]struct{}{}
		}
		e.byType[of][n] = struct{}{}
	}
	return e
}

type object = struct {
	typ    string
	labels map[string]string
}

func only(typ string) []LabelType { return []LabelType{{Provider: "acme", Type: typ}} }

// A key that no held object of the condition's types has is counted as none of those looked at.
func TestLabelUseCountsTheHeldObjectsOfTheTypes(t *testing.T) {
	e := held(map[string]*resourcev2.HistoryPolicy{"acme:x/cog": nil, "acme:y/gear": nil}, map[string]object{
		"a": {"acme:x/cog", map[string]string{"team": "a"}}, "b": {"acme:x/cog", nil}, "c": {"acme:y/gear", map[string]string{"team": "b"}},
	})
	e.entities["d"] = &entity{provider: "acme", typ: "acme:x/cog", hasLabels: true}
	e.byType[typeKey{provider: "acme", typ: "acme:x/cog"}][e.entities["d"]] = struct{}{}

	got := e.labelUse([]LabelAsk{
		{Label: "team", Types: only("acme:x/cog")},
		{Label: "tema", Types: only("acme:x/*")},
		{Label: "team"},
		{Label: "team", Types: []LabelType{{Provider: "other", Type: "acme:x/cog"}}},
	})

	assert.Equal(t, []LabelCount{{Seen: 2, With: 1}, {Seen: 2}, {Seen: 3, With: 2}, {}}, got)
}

// What may not be told of a label is not counted: of a sensitive type, of a key that names a credential or is withheld, and
// of a type whose rule is not known, not even that an object has no such label.
func TestLabelUseTellsNothingThatMayNotBeTold(t *testing.T) {
	labels := map[string]string{"team": "a", "password": "x", "internal/owner": "y"}
	e := held(map[string]*resourcev2.HistoryPolicy{
		"acme:x/secret": {Sensitive: true},
		"acme:x/cog":    {WithholdLabelValues: []string{"internal/*"}},
	}, map[string]object{"s": {"acme:x/secret", labels}, "c": {"acme:x/cog", labels}, "u": {"acme:x/undeclared", labels}})

	got := e.labelUse([]LabelAsk{
		{Label: "team", Types: only("acme:x/secret")},
		{Label: "password", Types: only("acme:x/cog")},
		{Label: "internal/owner", Types: only("acme:x/cog")},
		{Label: "team", Types: only("acme:x/undeclared")},
		{Label: "team"},
	})

	assert.Equal(t, []LabelCount{{Withheld: true}, {Withheld: true}, {Withheld: true}, {}, {Seen: 1, With: 1, Withheld: true}}, got)
}
