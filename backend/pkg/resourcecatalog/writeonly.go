package resourcecatalog

import (
	"context"
	"slices"
	"strconv"
	"strings"
)

// The bounds of a listing of write-only places. A record of a schema that needs more is one whose places cannot all be
// listed.
const (
	maxWriteOnlyPaths  = 256
	maxWriteOnlyDepth  = 32
	maxWriteOnlyVisits = 20_000
	// The names a map step excepts are said again with every path through it: this bounds them over a whole listing.
	maxWriteOnlyExceptBytes = 32 << 10
)

// WriteOnlyStep is one step of a path to a write-only place of a record: a member by its name (SegmentField), any item
// of a list (SegmentItem), or any member of a map that the schema does not name (SegmentMapValue), which Except lists.
type WriteOnlyStep struct {
	Kind   string
	Name   string   `json:",omitempty"`
	Except []string `json:",omitempty"`
}

// WriteOnly is where a schema says the write-only values of a record are.
type WriteOnly struct {
	// Everything says that the places cannot all be listed: any value of a record may be one.
	Everything bool `json:"everything,omitempty"`
	// Paths are the places, each the steps to it from the root of a record's body.
	Paths [][]WriteOnlyStep `json:"paths,omitempty"`
	// Closed is for the host's cover by names, which says nothing of a text of a closed list: it is read beside the marks
	// by whoever covers for a person, and is nil elsewhere.
	Closed *ClosedPlaces `json:"-"`
}

// WriteOnlyPlace is one place of a record, as the write-only paths of its type see it.
type WriteOnlyPlace struct {
	// paths are those that lead here or further, which the place has walked depth steps of.
	paths      [][]WriteOnlyStep
	depth      int
	marked     bool
	everything bool
}

// Root is the place of a record's body.
func (w WriteOnly) Root() WriteOnlyPlace {
	return WriteOnlyPlace{paths: w.Paths, depth: 0, marked: false, everything: w.Everything}
}

// Member is the place of the member of a map that key names, or with item set, of an item of a list.
func (p WriteOnlyPlace) Member(key string, item bool) WriteOnlyPlace {
	next := WriteOnlyPlace{paths: nil, depth: p.depth + 1, marked: p.marked || p.everything, everything: p.everything}
	for _, path := range p.paths {
		if len(path) <= p.depth || !path[p.depth].takes(key, item) {
			continue
		}
		next.paths = append(next.paths, path)
		next.marked = next.marked || len(path) == next.depth
	}
	return next
}

// Marked says that the value here is write-only.
func (p WriteOnlyPlace) Marked() bool { return p.marked }

// Within says that a value here or beneath may be write-only.
func (p WriteOnlyPlace) Within() bool { return p.marked || p.everything || len(p.paths) > 0 }

func (s WriteOnlyStep) takes(key string, item bool) bool {
	switch s.Kind {
	case SegmentItem:
		return item
	case SegmentField:
		return !item && s.Name == key
	default:
		return !item && !slices.Contains(s.Except, key)
	}
}

// WriteOnly lists the places of a record that schema marks write-only. It says Everything when the places cannot all
// be listed: a reference that leaves the document, a type that holds itself and a write-only value, a mark in a
// document where the type uses a keyword the host does not model, and a listing past its bounds. Another type of the
// document that only leaves a part free says nothing of this one.
func (s *Schema) WriteOnly(ctx context.Context) WriteOnly {
	return s.places(ctx, s.Document.marksWriteOnly, func(node *Node) bool { return node.WriteOnly }, nil, false)
}

// walkedAt is a node walked at one position of a record.
type walkedAt struct {
	id       NodeID
	position int
}

// places lists the places of a record at which schema has a node that marks. present says that some part of the document
// carries such a mark, whether or not it is read as a schema. A node that marks is sensitive: see Node.sensitive.
//
// With expanded, a node that references and compositions name many times at one position is walked there once. Without,
// each naming is a visit, which is what WriteOnly counts against its bound.
func (s *Schema) places(ctx context.Context, present bool, marks func(*Node) bool, expanded map[walkedAt]bool, wholeDocument bool) WriteOnly {
	everything := WriteOnly{Everything: true, Paths: nil}
	// What a reference leads to outside the document was never read.
	if s.Document.refsElsewhere {
		return everything
	}
	if !present {
		return WriteOnly{Everything: false, Paths: nil}
	}
	if s.Document.scopeUnmodelled && (wholeDocument || s.missesMarks() || s.reaches(func(node *Node) bool { return node.Unseen })) {
		return everything
	}
	walk := writeOnlyWalk{
		ctx: ctx, doc: s.Document, marks: marks, above: map[NodeID]int{}, listed: map[string]bool{},
		paths: nil, visits: 0, excepted: 0, expanded: expanded, positions: 0,
	}
	if !walk.node(s.Root, nil, 0) {
		return everything
	}
	return WriteOnly{Everything: false, Paths: walk.paths}
}

type writeOnlyWalk struct {
	ctx context.Context
	doc *Document
	// marks says that a node marks the places it applies at.
	marks func(*Node) bool
	// above holds the nodes being walked, each with the number of steps it was reached by.
	above  map[NodeID]int
	listed map[string]bool
	paths  [][]WriteOnlyStep
	visits int
	// excepted counts the bytes of excepted names of the paths listed and offered.
	excepted int
	// expanded, when not nil, holds what was walked already. positions numbers the positions that steps lead to.
	expanded  map[walkedAt]bool
	positions int
}

// node lists the places at and beneath path that the node marks. It says false when they cannot all be listed.
func (w *writeOnlyWalk) node(id NodeID, path []WriteOnlyStep, position int) bool {
	if id == 0 || !w.doc.Nodes[id].sensitiveWithin {
		return true
	}
	if at, again := w.above[id]; again {
		// The same schema at the same place says nothing new; further down, it repeats without end.
		return at == len(path)
	}
	if w.expanded != nil {
		if w.expanded[walkedAt{id: id, position: position}] {
			return true
		}
		w.expanded[walkedAt{id: id, position: position}] = true
	}
	w.visits++
	if w.visits > maxWriteOnlyVisits || w.ctx.Err() != nil {
		return false
	}
	node := &w.doc.Nodes[id]
	if w.marks(node) {
		return w.list(path)
	}
	w.above[id] = len(path)
	defer delete(w.above, id)
	for _, branches := range [][]NodeID{{node.Ref}, node.AllOf, node.AnyOf, node.OneOf} {
		for _, branch := range branches {
			if !w.node(branch, path, position) {
				return false
			}
		}
	}
	return w.members(node, path)
}

func (w *writeOnlyWalk) members(node *Node, path []WriteOnlyStep) bool {
	var named []string
	for _, property := range node.Properties {
		named = append(named, property.Name)
		if !w.step(property.Node, path, WriteOnlyStep{Kind: SegmentField, Name: property.Name, Except: nil}) {
			return false
		}
	}
	// What a schema says of the members it does not name says nothing of those it does.
	if node.Additional == AdditionalSchema && !w.step(node.AdditionalOf, path, WriteOnlyStep{Kind: SegmentMapValue, Name: "", Except: named}) {
		return false
	}
	item := WriteOnlyStep{Kind: SegmentItem, Name: "", Except: nil}
	if !w.step(node.Items, path, item) {
		return false
	}
	edges := node.pointerEdges
	if edges == nil {
		return true
	}
	// A pattern may match a member that the schema also names.
	mapValue := WriteOnlyStep{Kind: SegmentMapValue, Name: "", Except: nil}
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

func (w *writeOnlyWalk) step(id NodeID, path []WriteOnlyStep, step WriteOnlyStep) bool {
	if id == 0 || !w.doc.Nodes[id].sensitiveWithin {
		return true
	}
	if len(path) == maxWriteOnlyDepth {
		return false
	}
	w.positions++
	return w.node(id, append(slices.Clip(path), step), w.positions)
}

func (w *writeOnlyWalk) list(path []WriteOnlyStep) bool {
	// A record's body is its root: a schema that marks the root marks everything.
	if len(path) == 0 {
		return false
	}
	for _, step := range path {
		for _, name := range step.Except {
			w.excepted += len(name)
		}
	}
	if w.excepted > maxWriteOnlyExceptBytes {
		return false
	}
	// Every string is led by its length, so that no name can read as another path.
	var key strings.Builder
	for _, step := range path {
		for _, part := range append([]string{step.Kind, step.Name, strconv.Itoa(len(step.Except))}, step.Except...) {
			key.WriteString(strconv.Itoa(len(part)))
			key.WriteByte(':')
			key.WriteString(part)
		}
	}
	if w.listed[key.String()] {
		return true
	}
	w.listed[key.String()] = true
	w.paths = append(w.paths, slices.Clone(path))
	return len(w.paths) <= maxWriteOnlyPaths
}

// scanWriteOnly reads a whole decoded document for what its listings of marked places turn on: whether some object says
// writeOnly, or marks its values sensitive, wherever it stands (in a place the parser does not read as a schema, it is a
// mark the host cannot place), and whether some reference leaves the document.
func (d *Document) scanWriteOnly(value any) {
	switch v := value.(type) {
	case []any:
		for _, item := range v {
			d.scanWriteOnly(item)
		}
	case map[string]any:
		format, _ := v["format"].(string)
		d.marksWriteOnly = d.marksWriteOnly || v["writeOnly"] == true
		d.marksSensitive = d.marksSensitive || v["writeOnly"] == true || v["x-sensitive"] == true || sensitiveFormat(format)
		for _, keyword := range []string{"$ref", "$dynamicRef", "$recursiveRef"} {
			if ref, ok := v[keyword].(string); ok {
				_, local := fragmentPointer(ref)
				d.refsElsewhere = d.refsElsewhere || !local
			}
		}
		for _, member := range v {
			d.scanWriteOnly(member)
		}
	}
}
