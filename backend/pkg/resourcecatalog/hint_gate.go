package resourcecatalog

import (
	"context"
	"regexp"
	"slices"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The hint gate is the outer rule of hint privacy. Hints are a nicety and a
// leaked secret default is not, so a document serves Default and Examples for
// no field at all when any schema in it carries a sensitivity signal, or when
// it uses a keyword that can attach a schema to a location in a way the scope
// (navigate.go) does not model exactly. Inside a document that passes, the
// scope of each pointer decides. The gate walks the decoded document
// generically, every object that is a schema or might be one, and does not
// depend on the scope. The other annotations are not hints and are kept.

// unmodelledKeyword says that a keyword attaches a schema to a location that
// the scope does not model.
func unmodelledKeyword(key string) bool {
	switch key {
	case "if", "then", "else", "not", "contains", "propertyNames", keywordDependent,
		"unevaluatedProperties", "unevaluatedItems", "additionalItems", "$dynamicRef", "$recursiveRef":
		return true
	}
	return false
}

// withholdsHints says that no field of the document serves a hint. tree is
// the decoded document and n has scanned it, so its locations are known.
func (n *normalizer) withholdsHints(tree any) bool {
	return n.gateValue(tree, n.rootContext(), true, true)
}

// WithholdsHints says that the schema's document fails the hint gate: it serves no default or examples, and no other hint about its values
// is followed.
func (s *Schema) WithholdsHints() bool { return s.Document.hintsWithheld }

// WithholdsNames says that no value a type declares is to be named: somewhere in the type's own schema a value is marked secret, or a keyword attaches what the host does not see. The hint gate above judges a whole document, which holds
// every type of a group and serves hints for values nobody named. This judges what one type's schema leads to: another type's secrets say nothing of it, and a part that is only free (see unseen) declares nothing, so a walk to a
// declared value passes it by. A mark that no node holds is judged as the places of values judge it (missesMarks), which looks at the whole document: an odd mark of another type withholds here too. A value that is only encoded
// (a byte or binary format) withholds no type: Marked judges it at the values it reaches.
func (s *Schema) WithholdsNames() bool {
	return s.missesMarks() || s.reaches(func(node *Node) bool { return node.Unseen || node.Secret })
}

// Covered lists the places of a record of this type that a screen covers: those its schema marks secret, encoded ones
// among them. It judges what the type's own schema leads to, as WithholdsNames does, and says Everything on the same
// grounds: another type of the document that only leaves a part free says nothing of this one. It also says Everything
// when the places cannot all be listed. Sensitive judges the whole document, for what is sent or stored.
func (s *Schema) Covered(ctx context.Context) WriteOnly {
	everything := WriteOnly{Everything: true, Paths: nil}
	if s.missesMarks() || s.reaches(func(node *Node) bool { return node.Unseen }) {
		return everything
	}
	if !s.Document.marksSensitive {
		return WriteOnly{Everything: false, Paths: nil}
	}
	walk := writeOnlyWalk{
		ctx: ctx, doc: s.Document, marks: (*Node).sensitive, above: map[NodeID]int{}, listed: map[string]bool{},
		paths: nil, visits: 0, excepted: 0, expanded: map[walkedAt]bool{}, positions: 0,
	}
	if !walk.node(s.Root, nil, 0) {
		return everything
	}
	return WriteOnly{Everything: false, Paths: walk.paths}
}

// reaches says that a node the type's schema leads to is one that found says.
func (s *Schema) reaches(found func(*Node) bool) bool {
	seen := make([]bool, len(s.Document.Nodes))
	pending := []NodeID{s.Root}
	for len(pending) > 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		node := &s.Document.Nodes[id]
		if found(node) {
			return true
		}
		pending = append(append(append(append(pending, node.Ref, node.AdditionalOf, node.Items), node.AllOf...), node.AnyOf...), node.OneOf...)
		for i := range node.Properties {
			pending = append(pending, node.Properties[i].Node)
		}
		if edges := node.pointerEdges; edges != nil {
			pending = append(append(pending, edges.prefix...), edges.tail)
			for i := range edges.patterns {
				pending = append(pending, edges.patterns[i].node)
			}
		}
	}
	return false
}

// unmodelledScope says that a schema of the document uses a keyword the scope does not model: the privacy of no pointer of it is known. A
// sensitivity signal alone does not close it; the scope reads signals.
func (n *normalizer) unmodelledScope(tree any) bool {
	return n.gateValue(tree, n.rootContext(), true, false)
}

// rootContext is what the root of the document is, as the parser reads it: an OpenAPI document or a schema.
func (n *normalizer) rootContext() schemaContext {
	if n.rules.openAPI {
		return ctxEnvelope
	}
	return ctxSchema
}

// gateValue reads a value where ctx says it stands (see childContext): every member of a map from names to schemas is a schema whatever its name,
// and enum, const, default, example and examples are data only as keywords of a schema. A value whose place the gate does not know is walked whole,
// so that no name is taken for a keyword. root marks the document root; signals says that a sensitivity signal closes the gate too.
func (n *normalizer) gateValue(value any, ctx schemaContext, root, signals bool) bool {
	switch v := value.(type) {
	case []any:
		element := ctx
		if ctx == ctxSchemaList {
			element = ctxSchema
		}
		return slices.ContainsFunc(v, func(item any) bool { return n.gateValue(item, element, false, signals) })
	case map[string]any:
		return n.gateSchema(v, ctx, root, signals)
	}
	return false
}

func (n *normalizer) gateSchema(m map[string]any, ctx schemaContext, root, signals bool) bool {
	if ctx != ctxSchemaMap && ((signals && sensitiveSignal(m)) || n.unmodelled(m, root)) {
		return true
	}
	for key, value := range m {
		if ctx == ctxSchema && dataKeyword(key) {
			continue
		}
		child := ctxSchema
		if ctx != ctxSchemaMap {
			child = childContext(ctx, key)
		}
		if n.gateValue(value, child, false, signals) {
			return true
		}
	}
	return false
}

// dataKeyword says that a keyword of a schema holds data and never a schema.
func dataKeyword(key string) bool {
	switch key {
	case "enum", "const", keywordDefault, keywordExamples, keywordExample:
		return true
	}
	return false
}

// sensitiveSignal says that a schema marks its values sensitive.
func sensitiveSignal(m map[string]any) bool {
	format, _ := m["format"].(string)
	return m["writeOnly"] == true || m["x-sensitive"] == true || sensitiveFormat(format)
}

// unmodelled says that a schema uses a keyword the scope does not model
// exactly.
func (n *normalizer) unmodelled(m map[string]any, root bool) bool {
	if m["x-kubernetes-preserve-unknown-fields"] == true || m["x-kubernetes-embedded-resource"] == true {
		return true
	}
	if _, not := m["not"]; not {
		return true
	}
	return n.unseen(m, root)
}

// unseen says that a schema uses a keyword that can attach a schema, a mark of secrecy with it, to a value the scope does not see. It is what unmodelled says, less what only leaves a part free: an object that keeps unknown fields
// or embeds a resource declares nothing more, and what stands under `not` says what a value is not and marks nothing.
func (n *normalizer) unseen(m map[string]any, root bool) bool {
	for key := range m {
		if key != "not" && unmodelledKeyword(key) {
			return true
		}
	}
	if _, tuple := m["items"].([]any); tuple {
		return true
	}
	if _, ok := m["prefixItems"]; ok && n.rules.dialect != resourcev2.DialectJSONSchema202012 {
		return true
	}
	if _, ok := m["$id"]; ok && !root {
		return true
	}
	return n.unmodelledDependencies(m["dependencies"]) || n.unmodelledPatterns(m[patternProperties]) || n.unresolvedRef(m["$ref"])
}

// unmodelledDependencies says that dependencies holds a schema, not only
// lists of names.
func (n *normalizer) unmodelledDependencies(value any) bool {
	entries, _ := value.(map[string]any)
	for _, entry := range entries {
		if _, schema := entry.(map[string]any); schema {
			return true
		}
	}
	return false
}

// unmodelledPatterns says that a patternProperties keyword holds a pattern
// the scope does not match: any pattern of a dialect whose schemas ignore the
// keyword, or one the regular expression engine refuses.
func (n *normalizer) unmodelledPatterns(value any) bool {
	if value == nil {
		return false
	}
	entries, isMap := value.(map[string]any)
	if !isMap || n.rules.openAPI {
		return true
	}
	for pattern := range entries {
		if _, err := regexp.Compile(pattern); err != nil {
			return true
		}
	}
	return false
}

// unresolvedRef says that a $ref is one the normalizer does not resolve to a
// schema of the document.
func (n *normalizer) unresolvedRef(value any) bool {
	if value == nil {
		return false
	}
	ref, isString := value.(string)
	if !isString {
		return true
	}
	pointer, local := fragmentPointer(ref)
	if !local {
		return true
	}
	_, scanned := n.locations[pointer]
	return !scanned
}

// Marked says that a sensitive schema applies to the value that names lead to, or to one above it, by any rule that can reach it: a declared property, a pattern that matches the name, and additionalProperties of a branch that
// does not declare it (the scope of navigate.go). A name of digits also reads the items of a list. It is for a type whose names are not withheld (WithholdsNames): the parts of its document that the scope does not model are then
// not its own. It also says true below an embedded resource, whose own payloads the names of its members do not tell apart from any other member. A walk that runs out of its budget says true: what was not read is not known to be unmarked.
func (s *Schema) Marked(ctx context.Context, names []string) bool {
	privacy := NewPointerPrivacy(ctx, s, DefaultPolicy())
	privacy.closed = false
	at := privacy.Root()
	for _, name := range names {
		if slices.ContainsFunc(at.s.nodes, func(id NodeID) bool { return s.Document.Nodes[id].Embedded }) {
			return true
		}
		at = privacy.Child(at, name)
	}
	return at.Sensitive()
}
