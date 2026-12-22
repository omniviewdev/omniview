package resourcecatalog

import (
	"context"
	"slices"
	"strings"
)

// The bounds of a listing of write-only places. A record of a schema that needs more is one whose places cannot all be
// listed.
const (
	maxWriteOnlyPaths  = 256
	maxWriteOnlyDepth  = 32
	maxWriteOnlyVisits = 20_000
)

// WriteOnlyPaths lists the places of a record that schema marks write-only, each as the steps to it from the root of
// the record: a member by its name (SegmentField), any item of a list (SegmentItem), or any member of a map that the
// schema does not name (SegmentMapValue). It says false when the places cannot all be listed, so that a caller takes
// every value for one of them: a type that holds itself and a write-only value, a mark in a document that uses a
// keyword the host does not model, and a listing past its bounds.
func (s *Schema) WriteOnlyPaths(ctx context.Context) ([][]PathSegment, bool) {
	if !s.Document.marksWriteOnly {
		return nil, true
	}
	if s.Document.scopeUnmodelled {
		return nil, false
	}
	walk := writeOnlyWalk{ctx: ctx, doc: s.Document, above: map[NodeID]int{}, listed: map[string]bool{}, paths: nil, visits: 0}
	if !walk.node(s.Root, nil) {
		return nil, false
	}
	return walk.paths, true
}

type writeOnlyWalk struct {
	ctx context.Context
	doc *Document
	// above holds the nodes being walked, each with the number of steps it was reached by.
	above  map[NodeID]int
	listed map[string]bool
	paths  [][]PathSegment
	visits int
}

// node lists the places at and beneath path that the node marks. It says false when they cannot all be listed.
func (w *writeOnlyWalk) node(id NodeID, path []PathSegment) bool {
	if id == 0 || !w.doc.Nodes[id].sensitiveWithin {
		return true
	}
	if at, again := w.above[id]; again {
		// The same schema at the same place says nothing new; further down, it repeats without end.
		return at == len(path)
	}
	w.visits++
	if w.visits > maxWriteOnlyVisits || w.ctx.Err() != nil {
		return false
	}
	node := &w.doc.Nodes[id]
	if node.WriteOnly {
		return w.list(path)
	}
	w.above[id] = len(path)
	defer delete(w.above, id)
	for _, branches := range [][]NodeID{{node.Ref}, node.AllOf, node.AnyOf, node.OneOf} {
		for _, branch := range branches {
			if !w.node(branch, path) {
				return false
			}
		}
	}
	return w.members(node, path)
}

func (w *writeOnlyWalk) members(node *Node, path []PathSegment) bool {
	for _, property := range node.Properties {
		if !w.step(property.Node, path, PathSegment{Kind: SegmentField, Name: property.Name}) {
			return false
		}
	}
	mapValue := PathSegment{Kind: SegmentMapValue, Name: ""}
	if node.Additional == AdditionalSchema && !w.step(node.AdditionalOf, path, mapValue) {
		return false
	}
	item := PathSegment{Kind: SegmentItem, Name: ""}
	if !w.step(node.Items, path, item) {
		return false
	}
	edges := node.pointerEdges
	if edges == nil {
		return true
	}
	for _, pattern := range edges.patterns {
		if !w.step(pattern.node, path, mapValue) {
			return false
		}
	}
	for _, element := range append(slices.Clip(edges.prefix), edges.tail) {
		if !w.step(element, path, item) {
			return false
		}
	}
	return true
}

func (w *writeOnlyWalk) step(id NodeID, path []PathSegment, segment PathSegment) bool {
	if id == 0 || !w.doc.Nodes[id].sensitiveWithin {
		return true
	}
	if len(path) == maxWriteOnlyDepth {
		return false
	}
	return w.node(id, append(slices.Clip(path), segment))
}

func (w *writeOnlyWalk) list(path []PathSegment) bool {
	// A record's body is its root: a schema that marks the root marks everything.
	if len(path) == 0 {
		return false
	}
	var key strings.Builder
	for _, segment := range path {
		key.WriteString(segment.Kind)
		key.WriteByte(0)
		key.WriteString(segment.Name)
		key.WriteByte(0)
	}
	if w.listed[key.String()] {
		return true
	}
	w.listed[key.String()] = true
	w.paths = append(w.paths, slices.Clone(path))
	return len(w.paths) <= maxWriteOnlyPaths
}

// marksWriteOnly says that some object of a decoded document says writeOnly, wherever it stands: in a place the parser
// does not read as a schema, it is a mark the host cannot place.
func marksWriteOnly(value any) bool {
	switch v := value.(type) {
	case []any:
		return slices.ContainsFunc(v, marksWriteOnly)
	case map[string]any:
		if v["writeOnly"] == true {
			return true
		}
		for _, member := range v {
			if marksWriteOnly(member) {
				return true
			}
		}
	}
	return false
}
