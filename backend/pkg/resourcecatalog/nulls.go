package resourcecatalog

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// kindNull is the kind of the Value that holds a null.
const kindNull = "null"

// WithoutRefusedNulls returns value without the members that hold a null their schema refuses: servers write one for a
// member that is not set, and such a member is read as absent. A null that the schema takes stays, and so does a null
// item of a list. Dropping one makes no required member optional: Admit, which the caller runs on the answer, still
// misses it.
//
// The schemas of a member are those that hold whatever the value is: of the node, of what it refers to and of its
// allOf. A member that only a branch of anyOf or oneOf declares keeps its null. What holds nothing to drop is shared
// with value, which is not changed. A nil schema drops nothing.
func WithoutRefusedNulls(ctx context.Context, schema *Schema, value resourcev2.Value, policy Policy) (resourcev2.Value, error) {
	if schema == nil {
		return value, nil
	}
	//nolint:exhaustruct // A walk starts with nothing done. Its one branch keeps a mismatch from being worded.
	p := pruner{a: admitter{ctx: ctx, nodes: schema.Document.Nodes, policy: policy, branchDepth: 1}}
	out, _, err := p.value(value, []NodeID{schema.Root}, 0)
	if err != nil {
		var none resourcev2.Value
		return none, err
	}
	return out, nil
}

type pruner struct{ a admitter }

// value prunes what is beneath a value that the nodes at describe, and reports whether it dropped anything.
func (p *pruner) value(v resourcev2.Value, at []NodeID, depth int) (resourcev2.Value, bool, error) {
	// Admit refuses what is nested deeper.
	if depth > resourcev2.MaxValueDepth || (len(v.Map) == 0 && len(v.List) == 0) {
		return v, false, nil
	}
	at, err := p.expand(at)
	if err != nil {
		return v, false, err
	}
	if len(v.List) != 0 {
		return p.list(v, at, depth)
	}
	return p.members(v, at, depth)
}

func (p *pruner) list(v resourcev2.Value, at []NodeID, depth int) (resourcev2.Value, bool, error) {
	var items []NodeID
	for _, id := range at {
		if child := p.a.nodes[id].Items; child != 0 {
			items = append(items, child)
		}
	}
	var out []resourcev2.Value
	for i := range v.List {
		if err := p.a.chargeValue(); err != nil {
			return v, false, err
		}
		next, changed, err := p.value(v.List[i], items, depth+1)
		if err != nil {
			return v, false, err
		}
		if !changed {
			continue
		}
		if out == nil {
			out = slices.Clone(v.List)
		}
		out[i] = next
	}
	if out == nil {
		return v, false, nil
	}
	v.List = out
	return v, true, nil
}

func (p *pruner) members(v resourcev2.Value, at []NodeID, depth int) (resourcev2.Value, bool, error) {
	var out map[string]resourcev2.Value
	var children []NodeID
	for name, member := range v.Map {
		if err := p.a.chargeValue(); err != nil {
			return v, false, err
		}
		children = p.declared(children[:0], at, name)
		drop, err := p.refused(member, children)
		if err != nil {
			return v, false, err
		}
		var next resourcev2.Value
		changed := drop
		if !drop {
			if next, changed, err = p.value(member, children, depth+1); err != nil {
				return v, false, err
			}
		}
		if !changed {
			continue
		}
		if out == nil {
			out = maps.Clone(v.Map)
		}
		if drop {
			delete(out, name)
		} else {
			out[name] = next
		}
	}
	if out == nil {
		return v, false, nil
	}
	v.Map = out
	return v, true, nil
}

// declared appends the nodes that the nodes at give the member name.
func (p *pruner) declared(into, at []NodeID, name string) []NodeID {
	for _, id := range at {
		n := &p.a.nodes[id]
		i, found := slices.BinarySearchFunc(n.Properties, name, func(property Property, name string) int {
			return strings.Compare(property.Name, name)
		})
		switch {
		case found:
			into = append(into, n.Properties[i].Node)
		case n.Additional == AdditionalSchema:
			into = append(into, n.AdditionalOf)
		}
	}
	return into
}

// refused says the member holds a null that one of the schemas of it does not take.
func (p *pruner) refused(member resourcev2.Value, of []NodeID) (bool, error) {
	if member.Kind != kindNull {
		return false, nil
	}
	for _, id := range of {
		switch err := p.a.evaluate(id, &member); {
		case err == nil:
		case errors.Is(err, errBranchMismatch):
			return true, nil
		default:
			return false, err
		}
	}
	return false, nil
}

// expand adds to at what each node of it refers to and is all of.
func (p *pruner) expand(at []NodeID) ([]NodeID, error) {
	out := slices.Clone(at)
	for i := 0; i < len(out); i++ {
		if err := p.a.chargeSchemaNode(); err != nil {
			return nil, err
		}
		n := &p.a.nodes[out[i]]
		if n.Ref != 0 && !slices.Contains(out, n.Ref) {
			out = append(out, n.Ref)
		}
		for _, id := range n.AllOf {
			if !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
	}
	return out, nil
}
