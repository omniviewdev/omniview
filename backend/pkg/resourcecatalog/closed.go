package resourcecatalog

import (
	"context"
	"slices"
)

// The bounds of a reading of closed lists. A place past them has none.
const (
	maxClosedDepth  = 32
	maxClosedVisits = 1 << 17
	maxClosedPlaces = 1024
)

// ClosedPlaces is where a schema closes what a value can be: a text to a list of values, its enum, and an object to the
// members it declares. They are the places that it declares by the names of members and the items of lists, and no
// member of a map whose keys are free. A nil one has no place.
type ClosedPlaces struct {
	Values  []string // the texts that the list of this place holds
	Only    []string // the members that the object here declares, where it can declare no others (see declaredOnly)
	Members map[string]*ClosedPlaces
	Items   *ClosedPlaces
}

// Member is the places beneath the member of that name.
func (p *ClosedPlaces) Member(name string) *ClosedPlaces {
	if p == nil {
		return nil
	}
	return p.Members[name]
}

// Item is the places beneath an item of the list.
func (p *ClosedPlaces) Item() *ClosedPlaces {
	if p == nil {
		return nil
	}
	return p.Items
}

// Lists says that text is one of the closed list of this place.
func (p *ClosedPlaces) Lists(text string) bool {
	return p != nil && slices.Contains(p.Values, text)
}

// DeclaredOnly is the members of the object of this place that declares these and no others.
func (p *ClosedPlaces) DeclaredOnly() []string {
	if p == nil {
		return nil
	}
	return p.Only
}

// ClosedPlaces is the closed lists and objects of a record of this type at and beneath the members that named says. A list counts where it
// holds for every value of the place: its own, and those of its references and of its allOf, each of which a listed
// text is one of. A list of one branch of an anyOf or a oneOf is none.
func (s *Schema) ClosedPlaces(ctx context.Context, named func(name string) bool) *ClosedPlaces {
	walk := closedWalk{ctx: ctx, doc: s.Document, named: named, above: map[NodeID]bool{}, visits: 0, places: 0}
	return walk.at([]NodeID{s.Root}, false, 0)
}

type closedWalk struct {
	ctx            context.Context //nolint:containedctx // One walk, and no longer.
	doc            *Document
	named          func(string) bool
	above          map[NodeID]bool // the nodes of the positions on the way here: a type that holds itself is read once
	visits, places int
}

// listedPosition is what the schemas that all hold at one position of a record say of it.
type listedPosition struct {
	held    []NodeID            // they, what they reference and what their allOf holds
	values  []string            // the texts that every list of them holds
	members map[string][]NodeID // the schemas of each declared member
	items   []NodeID            // those of the items, where one schema describes them all
}

// at is the places at and beneath the position that the schemas of ids describe, all of which hold there. listed says
// that the lists here and beneath are asked for.
func (w *closedWalk) at(ids []NodeID, listed bool, depth int) *ClosedPlaces {
	found, ok := w.read(ids)
	defer func() {
		for _, id := range found.held {
			delete(w.above, id)
		}
	}()
	if !ok {
		return nil
	}
	var here ClosedPlaces
	if listed && len(found.values) > 0 && w.places < maxClosedPlaces {
		w.places++
		here.Values = found.values
	}
	if listed && len(found.members) > 0 && w.places < maxClosedPlaces {
		if here.Only = w.declaredOnly(ids); here.Only != nil {
			w.places++
		}
	}
	if depth < maxClosedDepth {
		here.Members = w.beneath(found.members, listed, depth+1)
		if len(found.items) > 0 {
			here.Items = w.at(found.items, listed, depth+1)
		}
	}
	if here.Values == nil && here.Only == nil && here.Members == nil && here.Items == nil {
		return nil
	}
	return &here
}

// beneath is the places of the members that have any.
func (w *closedWalk) beneath(members map[string][]NodeID, listed bool, depth int) map[string]*ClosedPlaces {
	// In the order of the names, so that the bounds cut alike at every reading.
	names := make([]string, 0, len(members))
	for name := range members {
		names = append(names, name)
	}
	slices.Sort(names)
	var places map[string]*ClosedPlaces
	for _, name := range names {
		if child := w.at(members[name], listed || w.named(name), depth); child != nil {
			if places == nil {
				places = map[string]*ClosedPlaces{}
			}
			places[name] = child
		}
	}
	return places
}

// read is the position of ids, and whether anything of it may be listed: nothing of an embedded resource, which may be
// a Secret. The schemas it holds are marked as above the positions beneath.
func (w *closedWalk) read(ids []NodeID) (listedPosition, bool) {
	found := listedPosition{held: nil, values: nil, members: map[string][]NodeID{}, items: nil}
	listed, positional, embedded := false, false, false
	pending := slices.Clone(ids)
	for len(pending) > 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if id == 0 || w.above[id] || w.visits >= maxClosedVisits || w.ctx.Err() != nil {
			continue
		}
		w.visits++
		w.above[id] = true
		found.held = append(found.held, id)
		node := &w.doc.Nodes[id]
		pending = append(append(pending, node.Ref), node.AllOf...)
		if len(node.Enum) > 0 {
			found.values, listed = alsoListed(node, found.values, listed), true
		}
		for i := range node.Properties {
			found.members[node.Properties[i].Name] = append(found.members[node.Properties[i].Name], node.Properties[i].Node)
		}
		if node.Items != 0 {
			found.items = append(found.items, node.Items)
		}
		positional = positional || node.Positional()
		embedded = embedded || node.Embedded
	}
	if positional {
		found.items = nil
	}
	return found, !embedded
}

// declaredOnly is the members that the schemas of a position declare, those of its branches among them, where there can
// be no others: nil where a key is free or follows a pattern, where members may be attached that are not read here, or
// where the object or a member of it is marked.
func (w *closedWalk) declaredOnly(ids []NodeID) []string {
	var names []string
	var members []NodeID
	sealed := w.every(ids, func(node *Node) bool {
		for i := range node.Properties {
			names, members = append(names, node.Properties[i].Name), append(members, node.Properties[i].Node)
		}
		patterned := node.pointerEdges != nil && len(node.pointerEdges.patterns) > 0
		return !node.Free && !patterned && !node.Embedded && !node.Unseen && !node.sensitive()
	})
	if !sealed || !w.every(members, func(node *Node) bool { return !node.sensitive() }) {
		return nil
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// every says that test holds of each schema that can apply at a position of ids: they, what they reference and what
// their compositions hold. A walk that runs out of its budget says no.
func (w *closedWalk) every(ids []NodeID, test func(*Node) bool) bool {
	seen := map[NodeID]bool{}
	pending := slices.Clone(ids)
	for len(pending) > 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if id == 0 || seen[id] {
			continue
		}
		if w.visits >= maxClosedVisits || w.ctx.Err() != nil {
			return false
		}
		w.visits++
		seen[id] = true
		node := &w.doc.Nodes[id]
		if !test(node) {
			return false
		}
		pending = append(append(append(append(pending, node.Ref), node.AllOf...), node.AnyOf...), node.OneOf...)
	}
	return true
}

// alsoListed is the texts of the node's list that are also of values, where one was read before.
func alsoListed(node *Node, values []string, held bool) []string {
	var texts []string
	for i := range node.Enum {
		if text := node.Enum[i]; text.Kind == kindString && (!held || slices.Contains(values, text.String)) {
			texts = append(texts, text.String)
		}
	}
	return texts
}
