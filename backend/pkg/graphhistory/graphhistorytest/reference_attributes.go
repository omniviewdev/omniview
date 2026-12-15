package graphhistorytest

import (
	"encoding/json"
	"slices"
)

// facts reads the top-level keys of a version. The sink admits only JSON objects, and a resource
// that has no recorded details (including an unresolved name) has no facts.
func facts(v *version) map[string]json.RawMessage {
	if v == nil || len(v.attributes) == 0 {
		return nil
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(v.attributes, &values); err != nil {
		panic(err)
	}
	return values
}

// project returns a new object, not a view of the stored bytes. Keep the JSON of each value intact:
// in particular, never round an integer through a floating point number. Validated names need no escaping.
func (r *Reference) project(v *version, names []string) json.RawMessage {
	if r.is(mutProjectionAll) && v != nil {
		return slices.Clone(v.attributes)
	}
	if len(names) == 0 || v == nil && r.is(mutProjectionUnresolved) {
		return nil
	}
	values := facts(v)
	out := json.RawMessage{'{'}
	for _, name := range names {
		value, held := values[name]
		switch {
		case held:
			if !r.is(mutProjectionRepeat) {
				delete(values, name)
			}
		case r.is(mutProjectionInventsFacts) && (v == nil || len(v.attributes) == 0):
			value = json.RawMessage("false")
		case r.is(mutProjectionNull):
			value = json.RawMessage("null")
		default:
			continue
		}
		if len(out) > 1 {
			out = append(out, ',')
		}
		out = append(out, '"')
		out = append(out, name...)
		out = append(out, '"', ':')
		out = append(out, value...)
	}
	return append(out, '}')
}
