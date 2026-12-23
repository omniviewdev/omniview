package resourcecatalog

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Withheld is the text that stands in a copy of a value for what was at a marked place.
const Withheld = "[withheld]"

// kindString is the kind of the Value that holds a text.
const kindString = "string"

// Sensitive lists the places of a record that schema marks sensitive: writeOnly, x-sensitive, or a password, binary or
// byte format. The listing has the shape and the bounds of WriteOnly, and says Everything on the same grounds. It also
// says Everything when the walk may miss a mark: the document marks something, and either a mark or a reference of a
// schema stands where no node does (beside a reference whose siblings the dialect ignores, under a keyword the host does
// not model), or the schema reaches a discriminator that may name a subtype the walk does not take.
func (s *Schema) Sensitive(ctx context.Context) WriteOnly {
	d := s.Document
	if d.marksSensitive && (d.unplacedMark || s.reachesOpenDiscriminator()) {
		return WriteOnly{Everything: true, Paths: nil}
	}
	return s.places(ctx, d.marksSensitive, (*Node).sensitive, map[walkedAt]bool{})
}

// reachesOpenDiscriminator says that the schema reaches a node whose discriminator may name a subtype that is none of
// its branches.
func (s *Schema) reachesOpenDiscriminator() bool {
	d := s.Document
	if len(d.openDiscriminators) == 0 {
		return false
	}
	seen := make([]bool, len(d.Nodes))
	seen[s.Root] = true
	for queue := []NodeID{s.Root}; len(queue) > 0; {
		id := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if slices.Contains(d.openDiscriminators, id) {
			return true
		}
		forEachChild(&d.Nodes[id], func(child NodeID) {
			if !seen[child] {
				seen[child] = true
				queue = append(queue, child)
			}
		})
	}
	return false
}

// placeSensitive records what the listing of sensitive places cannot read from the nodes: whether the document marks or
// refers to something where no node stands, and which discriminators may name subtypes that are not walked.
func (n *normalizer) placeSensitive(tree any) {
	if !n.doc.marksSensitive {
		return
	}
	n.doc.unplacedMark = !n.marksPlaced(tree, n.rootContext(), "", false, n.placedPointers())
	if !n.rules.openAPI {
		return
	}
	for id := NodeID(1); int(id) < len(n.doc.Nodes); id++ {
		m, _ := n.locations[n.doc.Nodes[id].Pointer].(map[string]any)
		if discriminator, has := m["discriminator"]; has && !n.branchesCover(&n.doc.Nodes[id], discriminator) {
			n.doc.openDiscriminators = append(n.doc.openDiscriminators, id)
		}
	}
}

// placedPointers are the pointers of the nodes that stand where the document puts their schema: a definition, or a schema
// held by one that does. A node a reference alone leads to is at its target's place and no other. Each says whether its
// node is sensitive.
func (n *normalizer) placedPointers() map[string]bool {
	containers := []string{"/$defs", "/definitions"}
	if n.rules.openAPI {
		containers = []string{"/components/schemas"}
	}
	nodes := n.doc.Nodes
	seen := make([]bool, len(nodes))
	var queue []NodeID
	for id := NodeID(1); int(id) < len(nodes); id++ {
		pointer := nodes[id].Pointer
		if pointer == "" || slices.Contains(containers, pointer[:strings.LastIndexByte(pointer, '/')]) {
			seen[id] = true
			queue = append(queue, id)
		}
	}
	placed := map[string]bool{}
	for len(queue) > 0 {
		id := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		node := nodes[id]
		placed[node.Pointer] = node.sensitive()
		node.Ref = 0
		forEachChild(&node, func(child NodeID) {
			if !seen[child] && strings.HasPrefix(nodes[child].Pointer, node.Pointer+"/") {
				seen[child] = true
				queue = append(queue, child)
			}
		})
	}
	return placed
}

// marksPlaced says that every sensitive mark at or beneath value is at a placed node that is sensitive, and every
// reference of a schema, or of anything a schema holds, at a placed node. It reads the document as the hint gate does:
// what a schema holds as data is neither. inSchema says that value is within a schema.
func (n *normalizer) marksPlaced(value any, ctx schemaContext, pointer string, inSchema bool, placed map[string]bool) bool {
	inSchema = inSchema || ctx == ctxSchema
	switch v := value.(type) {
	case []any:
		if ctx == ctxSchemaList {
			ctx = ctxSchema
		}
		for i, item := range v {
			if !n.marksPlaced(item, ctx, childPointer(pointer, strconv.Itoa(i)), inSchema, placed) {
				return false
			}
		}
	case map[string]any:
		return n.memberMarksPlaced(v, ctx, pointer, inSchema, placed)
	}
	return true
}

func (n *normalizer) memberMarksPlaced(
	m map[string]any, ctx schemaContext, pointer string, inSchema bool, placed map[string]bool,
) bool {
	if ctx != ctxSchemaMap && !accounted(m, pointer, inSchema, placed) {
		return false
	}
	for key, member := range m {
		if ctx == ctxSchema && dataKeyword(key) {
			continue
		}
		child := ctxSchema
		if ctx != ctxSchemaMap {
			child = childContext(ctx, key)
		}
		if !n.marksPlaced(member, child, childPointer(pointer, key), inSchema, placed) {
			return false
		}
	}
	return true
}

// accounted says that what one object of the document marks or refers to stands at a node.
func accounted(m map[string]any, pointer string, inSchema bool, placed map[string]bool) bool {
	sensitive, at := placed[pointer]
	_, refers := m["$ref"]
	return (!refers || !inSchema || at) && (!sensitiveSignal(m) || sensitive)
}

// branchesCover says that every subtype a discriminator can name is a oneOf or anyOf branch of its schema. Without
// such branches the subtypes are whatever names the schema, which nothing lists.
func (n *normalizer) branchesCover(node *Node, raw any) bool {
	targets := map[string]bool{}
	for _, branches := range [][]NodeID{node.OneOf, node.AnyOf} {
		for _, id := range branches {
			branch := &n.doc.Nodes[id]
			if branch.Ref != 0 {
				branch = &n.doc.Nodes[branch.Ref]
			}
			targets[branch.Pointer] = true
		}
	}
	discriminator, _ := raw.(map[string]any)
	mapping, _ := discriminator["mapping"].(map[string]any)
	for _, value := range mapping {
		name, _ := value.(string)
		pointer, local := fragmentPointer(name)
		if !strings.HasPrefix(name, "#") {
			pointer, local = childPointer("/components/schemas", name), true
		}
		if !local || !targets[pointer] {
			return false
		}
	}
	return len(targets) > 0
}

// Withhold returns a copy of value with the text Withheld in place of whatever was at a marked place. It reports false,
// with no value, when the places are Everything. What holds no marked value is shared with value, which is not changed,
// and the caller changes neither.
//
// The places are followed by the names and items of the value, so the value must be one the schema describes: the caller
// admits it first (Admit) and passes it on only when it is admitted as full, with nothing unvalidated and complete
// coverage. A value of another shape keeps what it holds. The zero WriteOnly says that nothing is marked: pass what
// Sensitive answered and no other.
func Withhold(value resourcev2.Value, places WriteOnly) (resourcev2.Value, bool) {
	if places.Everything {
		var none resourcev2.Value
		return none, false
	}
	w := withholder{paths: slices.Clip(places.Paths)}
	out, _ := w.walk(value, 0, len(places.Paths), 0)
	return out, true
}

// withholder follows the paths through a value. paths is a stack: beneath the listed paths lie, for the place being
// read and each one above it, those that lead on from it. It grows no longer than the paths times their depth.
type withholder struct{ paths [][]WriteOnlyStep }

// walk replaces the marked values beneath a place that the paths from start to end lead to, each depth steps long so far.
func (w *withholder) walk(value resourcev2.Value, start, end, depth int) (resourcev2.Value, bool) {
	// The list and the members are both read whatever the kind says, so that no value goes past unread.
	out, changed := value, false
	var list []resourcev2.Value
	for i := range value.List {
		next, replaced := w.child(value.List[i], start, end, depth, "", true)
		if !replaced {
			continue
		}
		if list == nil {
			list = slices.Clone(value.List)
		}
		list[i] = next
	}
	if list != nil {
		out.List, changed = list, true
	}
	var members map[string]resourcev2.Value
	for name, member := range value.Map {
		next, replaced := w.child(member, start, end, depth, name, false)
		if !replaced {
			continue
		}
		if members == nil {
			members = maps.Clone(value.Map)
		}
		members[name] = next
	}
	if members != nil {
		out.Map, changed = members, true
	}
	return out, changed
}

// child is walk for a member or an item of the place: it takes the paths that go through it.
func (w *withholder) child(value resourcev2.Value, start, end, depth int, name string, item bool) (resourcev2.Value, bool) {
	// Nothing lies beneath a value that holds nothing: only a path that ends at it matters.
	bare := len(value.List) == 0 && len(value.Map) == 0
	from := len(w.paths)
	for i := start; i < end; i++ {
		path := w.paths[i]
		if len(path) <= depth || !path[depth].takes(name, item) {
			continue
		}
		if len(path) == depth+1 {
			w.paths = w.paths[:from]
			return resourcev2.Value{
				Kind: kindString, String: Withheld, Bool: false, Int: "", Uint: "", Double: 0, Timestamp: "", List: nil, Map: nil,
			}, true
		}
		if !bare {
			w.paths = append(w.paths, path)
		}
	}
	if len(w.paths) == from {
		return value, false
	}
	out, changed := w.walk(value, from, len(w.paths), depth+1)
	w.paths = w.paths[:from]
	return out, changed
}
