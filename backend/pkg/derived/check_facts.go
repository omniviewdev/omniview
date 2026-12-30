package derived

import (
	"maps"
	"slices"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// CheckFacts reads an immutable Observed using the same host facts and
// precedence as visual rules. Without a reference it reads only the FactSet.
type CheckFacts Observed

// Lookup returns an SDK value owned by the caller, or false for an absent or unset fact.
func (r CheckFacts) Lookup(name string) (resourcev2.FactValue, bool) {
	if r.Reference == nil {
		return checkFact(r.Facts.Lookup(name))
	}
	var n entity
	n.typ, n.scope = r.Reference.Address.Type, r.Reference.Address.Scope
	fields := view{entity: &n, name: r.Name, labels: r.Labels, hasLabels: r.HasLabels, facts: r.Facts}
	return checkFact(fields.Lookup(name))
}

func checkFact(v Value, ok bool) (resourcev2.FactValue, bool) {
	var unset resourcev2.FactValue
	if !ok {
		return unset, false
	}
	switch v.kind {
	case valueString:
		return resourcev2.StringFact(v.text), true
	case valueStrings:
		return resourcev2.StringsFact(slices.Clone(v.list)), true
	case valueStringMap:
		return resourcev2.StringMapFact(maps.Clone(v.dict)), true
	case valueBool:
		return resourcev2.BoolFact(v.num != 0), true
	case valueNumber:
		return resourcev2.NumberFact(v.num), true
	}
	return unset, false
}
