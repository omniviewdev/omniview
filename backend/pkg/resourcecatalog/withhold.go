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

// listTypeKeyword says how the items of a list are told apart.
const listTypeKeyword = "x-kubernetes-list-type"

// OnlyNarrows says that every constraint admission left unenforced can only narrow which values the schema takes. The
// keywords listed here name, type and place nothing, so the sensitive places of a value stand where they are read from
// whether or not they hold. Every other keyword that is not enforced leaves the places unsure.
func OnlyNarrows(unvalidated []Constraint) bool {
	for i := range unvalidated {
		switch unvalidated[i].Keyword {
		// Items that must differ from each other, as a set or by their keys: each is still of the items schema.
		case listTypeKeyword:
		// Which members may be set together: each is still of its own schema.
		case "x-kubernetes-unions":
		// Rules that refuse a value: none names, types or places a member.
		case "x-kubernetes-validations":
		default:
			return false
		}
	}
	return true
}

// kindString is the kind of the Value that holds a text.
const kindString = "string"

// Sensitive lists the places of a record that schema marks sensitive: writeOnly, x-sensitive, or a password, binary or
// byte format. The listing has the shape and the bounds of WriteOnly, and says Everything on the same grounds. It also
// says Everything when the walk may miss a mark (missesMarks).
func (s *Schema) Sensitive(ctx context.Context) WriteOnly {
	if s.missesMarks() {
		return WriteOnly{Everything: true, Paths: nil}
	}
	return s.places(ctx, s.Document.marksSensitive, (*Node).sensitive, map[walkedAt]bool{}, true)
}

// missesMarks says that a walk of the schema's nodes may miss a mark: the document marks something, and either a mark or a reference of a schema stands where no node does (beside a reference whose siblings the dialect ignores,
// under a keyword the host does not model), or the schema reaches a discriminator that may name a subtype the walk does not take.
func (s *Schema) missesMarks() bool {
	d := s.Document
	return d.marksSensitive && (d.unplacedMark || s.reachesOpenDiscriminator())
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
		// The ids are in the order they were recorded, which ascends.
		if _, open := slices.BinarySearch(d.openDiscriminators, id); open {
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
	var pointer []byte
	n.doc.unplacedMark = !n.marksPlaced(tree, n.rootContext(), &pointer, false, n.placedPointers())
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
// reference of a schema, or of anything a schema holds, and every discriminator at a placed node. It reads the document
// as the hint gate does: what a schema holds as data is none of them. inSchema says that value is within a schema.
// pointer is where value is, in one buffer that the walk lengthens and cuts back.
func (n *normalizer) marksPlaced(value any, ctx schemaContext, pointer *[]byte, inSchema bool, placed map[string]bool) bool {
	inSchema = inSchema || ctx == ctxSchema
	switch v := value.(type) {
	case []any:
		if ctx == ctxSchemaList {
			ctx = ctxSchema
		}
		at := len(*pointer)
		for i, item := range v {
			// Nothing but an object holds a mark, so nothing else is given a pointer.
			if !holdsObjects(item) {
				continue
			}
			*pointer = append(append((*pointer)[:at], '/'), strconv.Itoa(i)...)
			if !n.marksPlaced(item, ctx, pointer, inSchema, placed) {
				return false
			}
		}
		*pointer = (*pointer)[:at]
	case map[string]any:
		return n.memberMarksPlaced(v, ctx, pointer, inSchema, placed)
	}
	return true
}

func holdsObjects(value any) bool {
	switch value.(type) {
	case []any, map[string]any:
		return true
	}
	return false
}

func (n *normalizer) memberMarksPlaced(
	m map[string]any, ctx schemaContext, pointer *[]byte, inSchema bool, placed map[string]bool,
) bool {
	if ctx != ctxSchemaMap && !n.accounted(m, *pointer, inSchema, placed) {
		return false
	}
	at := len(*pointer)
	for key, member := range m {
		if !holdsObjects(member) || (ctx == ctxSchema && dataKeyword(key)) {
			continue
		}
		child := ctxSchema
		if ctx != ctxSchemaMap {
			child = childContext(ctx, key)
		}
		*pointer = appendPointerToken(append((*pointer)[:at], '/'), key)
		if !n.marksPlaced(member, child, pointer, inSchema, placed) {
			return false
		}
	}
	*pointer = (*pointer)[:at]
	return true
}

// appendPointerToken appends a token of a JSON pointer, escaped as childPointer escapes it.
func appendPointerToken(dst []byte, token string) []byte {
	for i := range len(token) {
		switch token[i] {
		case '~':
			dst = append(dst, '~', '0')
		case '/':
			dst = append(dst, '~', '1')
		default:
			dst = append(dst, token[i])
		}
	}
	return dst
}

// accounted says that what one object of the document marks, refers to or discriminates stands at a node.
func (n *normalizer) accounted(m map[string]any, pointer []byte, inSchema bool, placed map[string]bool) bool {
	// Neither lookup copies the pointer.
	sensitive, at := placed[string(pointer)]
	_, refers := m["$ref"]
	// The keyword holds an object: an extension may name a member so and hold a text.
	if _, discriminates := m["discriminator"].(map[string]any); discriminates && n.rules.openAPI {
		refers = true
	}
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

// Under is the paths that lead on beneath a member, or an item, of the place that paths reach after depth steps, and
// whether one of them ends there: the member is then a marked place.
func Under(paths [][]WriteOnlyStep, depth int, name string, item bool) ([][]WriteOnlyStep, bool) {
	var beneath [][]WriteOnlyStep
	marked := false
	for _, path := range paths {
		if len(path) <= depth || !path[depth].takes(name, item) {
			continue
		}
		if len(path) == depth+1 {
			marked = true
			continue
		}
		beneath = append(beneath, path)
	}
	return beneath, marked
}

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
