package resourcecatalog

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"sort"
	"strings"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Path segment kinds.
const (
	SegmentField    = "field"
	SegmentMapValue = "mapValue"
	SegmentItem     = "item"
)

// FieldInfo attribute values.
const (
	PresenceRequired = "required"
	PresenceOptional = "optional"
	PresenceUnknown  = "unknown"

	NullableYes     = "yes"
	NullableNo      = "no"
	NullableUnknown = "unknown"

	ApplicabilityUnconditional = "unconditional"
	ApplicabilityConditional   = "conditional"

	CELCheckingStatic  = "static"
	CELCheckingPartial = "partial"
	CELCheckingDynamic = "dynamic"

	NativeFilterUnsupported = "unsupported"

	// MapKind values. They say how a collection merges: as one unit, entry by
	// entry (a map, or a list whose entries ListKeys identify), or as a set of
	// unique entries.
	MapKindAtomic   = "atomic"
	MapKindGranular = "granular"
	MapKindSet      = "set"

	// Annotation bounds. An annotation over its bound is dropped whole, before
	// any value is built, and never refuses the document.
	//
	// MaxAnnotationExamples bounds Examples of one field.
	MaxAnnotationExamples = 3
	// MaxAnnotationValueBytes bounds one default or one example, counted as
	// its compact JSON text. The text is read from at most eight times as many
	// source bytes, white space included.
	MaxAnnotationValueBytes = 4096
	// MaxNavigationAnnotationBytes bounds the defaults and examples that one
	// Navigate answer carries, counted as their JSON text. A field whose hints
	// do not fit is listed with AnnotationsOmitted instead.
	MaxNavigationAnnotationBytes = 256 << 10
	// MaxListKeys bounds ListKeys of one field.
	MaxListKeys = 16
	// MaxListKeyBytes bounds one entry of ListKeys.
	MaxListKeyBytes = 256

	TruncatedFields = "fields"
	TruncatedVisits = "visits"
)

// PathSegment is one navigation step from the schema root.
type PathSegment struct {
	Kind string // "field"|"mapValue"|"item"
	Name string `json:",omitempty"`
}

// BranchCondition names the union branch that makes a field applicable.
type BranchCondition struct {
	Pointer    string
	Branch     int
	Combinator string // "anyOf"|"oneOf"
}

// FieldInfo describes one child of the navigated position.
type FieldInfo struct {
	Segment       PathSegment
	Types         []string // sorted; empty = any
	Format        string
	Title         string
	Description   string
	Enum          []resourcev2.Value // first MaxEnumValues
	Presence      string             // "required"|"optional"|"unknown"
	Nullable      string             // "yes"|"no"|"unknown"
	Applicability string             // "unconditional"|"conditional"
	Conditions    []BranchCondition
	CELChecking   string // "static"|"partial"|"dynamic"
	HasChildren   bool
	NativeFilter  string // always "unsupported" in P07

	// Annotations. They are never enforced: admission accepts a value the
	// annotations call read-only, deprecated or unlike the default. A form
	// decides what to draw from them.
	//
	// The members are omitted from the JSON of a field that has none, under
	// both encoding/json and encoding/json/v2: v2 omits a false boolean only
	// for omitzero.
	Default    json.RawMessage   `json:",omitzero"`           // compact JSON; a hint, never applied; null, "", {} and [] are defaults
	Examples   []json.RawMessage `json:",omitempty,omitzero"` // at most MaxAnnotationExamples
	ReadOnly   bool              `json:",omitzero"`           // any declaration says read-only
	WriteOnly  bool              `json:",omitzero"`           // any declaration says write-only
	Deprecated bool              `json:",omitzero"`           // every declaration says deprecated
	ListKeys   []string          `json:",omitempty,omitzero"` // member names that identify a list entry
	MapKind    string            `json:",omitempty,omitzero"` // MapKindAtomic, MapKindGranular or MapKindSet
	// AnnotationsOmitted says the field has a default or examples that this
	// answer leaves out to stay within MaxNavigationAnnotationBytes.
	AnnotationsOmitted bool `json:",omitzero"`
}

// Navigation lists the next tier of fields below a path.
type Navigation struct {
	Fields           []FieldInfo
	Truncated        bool
	TruncationReason string // "fields"|"visits"
}

// Navigate walks path from the schema root and lists the children of the
// reached position. A nil schema (absent) returns an empty Navigation; the
// caller reports the type as dynamic. Navigate builds branch views but
// otherwise never writes to the Document.
func Navigate(ctx context.Context, schema *Schema, path []PathSegment, policy Policy) (Navigation, error) {
	if schema == nil {
		return Navigation{}, nil
	}
	nav := navigator{ctx: ctx, doc: schema.Document, policy: policy}
	positions := []position{{node: schema.Root, dynamic: celChecking(schema.Document, schema.Root) == CELCheckingDynamic}}
	for index, segment := range path {
		if ctx.Err() != nil {
			return Navigation{}, contextError(ctx)
		}
		next, err := nav.step(positions, segment)
		if err != nil {
			return Navigation{}, err
		}
		if nav.exhausted {
			return Navigation{Truncated: true, TruncationReason: TruncatedVisits}, nil
		}
		if len(next) == 0 {
			return Navigation{}, invalidf("schema path does not resolve at segment %d (%s %q)", index, segment.Kind, segment.Name)
		}
		positions = next
	}
	if ctx.Err() != nil {
		return Navigation{}, contextError(ctx)
	}
	return budgetAnnotations(nav.list(positions)), nil
}

// budgetAnnotations keeps the defaults and examples of a Navigate answer within
// MaxNavigationAnnotationBytes of JSON text, so that a schema which repeats one
// large hint across many fields (through $ref) cannot make an answer too large
// to send. Fields are taken in order; one whose hints do not fit loses them all
// and says so. A later, smaller field may still fit.
func budgetAnnotations(nav Navigation) Navigation {
	remaining := MaxNavigationAnnotationBytes
	for i := range nav.Fields {
		f := &nav.Fields[i]
		size := len(f.Default)
		for _, example := range f.Examples {
			size += len(example)
		}
		switch {
		case size == 0:
		case size <= remaining:
			remaining -= size
		default:
			f.Default, f.Examples, f.AnnotationsOmitted = nil, nil, true
		}
	}
	return nav
}

// position is one member of the navigated position set: a node, the branch
// conditions accumulated on the way to it, and whether CEL checking of the
// path is already dynamic.
type position struct {
	node       NodeID
	conditions []BranchCondition
	dynamic    bool
	// sensitive: the node, or an ancestor on the way here, is sensitive, so
	// nothing at or beneath this position carries a default or examples.
	sensitive bool
}

type navigator struct {
	ctx       context.Context
	doc       *Document
	policy    Policy
	visits    int
	exhausted bool
}

// visit charges one node expansion or branch-view property declaration.
// It fails once the budget is spent.
func (n *navigator) visit() bool {
	if n.visits >= n.policy.MaxNavigationVisits {
		n.exhausted = true
		return false
	}
	n.visits++
	return true
}

// expansion is everything a position contributes: the nodes reached through
// Ref and allOf without a condition, and the union views met on the way.
type expansion struct {
	plain []NodeID
	views []viewUse
	// sensitive: the position is sensitive, or a node it expands to is, or
	// reaches one through $ref, allOf, anyOf or oneOf. Every declaration made
	// from this expansion is then sensitive, in every branch.
	sensitive bool
}

type viewUse struct {
	view   *BranchView
	prefix []BranchCondition
}

func (n *navigator) expand(p position) expansion {
	var out expansion
	seen := map[NodeID]bool{}
	var walk func(NodeID)
	walk = func(id NodeID) {
		if id == 0 || seen[id] || n.exhausted || !n.visit() {
			return
		}
		seen[id] = true
		out.plain = append(out.plain, id)
		node := &n.doc.Nodes[id]
		if isUnion(node) {
			view := n.doc.branchView(id, n.visit)
			if view == nil {
				return
			}
			out.views = append(out.views, viewUse{view: view, prefix: p.conditions})
		}
		walk(node.Ref)
		for _, branch := range node.AllOf {
			walk(branch)
		}
	}
	walk(p.node)
	out.sensitive = p.sensitive
	for _, id := range out.plain {
		out.sensitive = out.sensitive || n.doc.Nodes[id].sensitiveVia
	}
	return out
}

// declaration is one node contributing a child entry.
type declaration struct {
	node       NodeID
	conditions []BranchCondition
	plain      bool // declared without crossing a union at this tier
	required   bool
	dynamic    bool // CEL checking of the parent path is dynamic
	sensitive  bool // see expansion.sensitive
}

func joinConditions(prefix, local []BranchCondition) []BranchCondition {
	if len(local) == 0 {
		return prefix
	}
	return append(slices.Clip(prefix), local...)
}

// fieldDeclarations returns the declarations of name contributed by one
// position: own and allOf properties first, then union branch properties.
func (n *navigator) fieldDeclarations(p position, exp expansion, name string) []declaration {
	required := false
	for _, id := range exp.plain {
		if slices.Contains(n.doc.Nodes[id].Required, name) {
			required = true
		}
	}
	var out []declaration
	for _, id := range exp.plain {
		if child, ok := propertyNode(&n.doc.Nodes[id], name); ok {
			out = append(out, declaration{node: child, conditions: p.conditions, plain: true, required: required, dynamic: p.dynamic, sensitive: exp.sensitive})
		}
	}
	for _, use := range exp.views {
		for _, field := range use.view.fields[name] {
			out = append(out, declaration{
				node:       field.node,
				conditions: joinConditions(use.prefix, field.conditions),
				required:   required || field.required,
				dynamic:    true,
				sensitive:  exp.sensitive,
			})
		}
	}
	return out
}

func propertyNode(n *Node, name string) (NodeID, bool) {
	i, ok := slices.BinarySearchFunc(n.Properties, name, func(p Property, name string) int { return strings.Compare(p.Name, name) })
	if !ok {
		return 0, false
	}
	return n.Properties[i].Node, true
}

// edgeDeclarations follows the additional-properties (mapValue) or items
// edge of every contributing node.
func (n *navigator) edgeDeclarations(p position, exp expansion, kind string, mapsOnly bool) []declaration {
	edge := func(node *Node) NodeID {
		if kind == SegmentItem {
			return node.Items
		}
		if node.Additional != AdditionalSchema || (mapsOnly && len(node.Properties) > 0) {
			return 0
		}
		return node.AdditionalOf
	}
	var out []declaration
	for _, id := range exp.plain {
		if child := edge(&n.doc.Nodes[id]); child != 0 {
			out = append(out, declaration{node: child, conditions: p.conditions, plain: true, required: false, dynamic: p.dynamic, sensitive: exp.sensitive})
		}
	}
	for _, use := range exp.views {
		for _, m := range use.view.members {
			if child := edge(&n.doc.Nodes[m.node]); child != 0 {
				out = append(out, declaration{node: child, conditions: joinConditions(use.prefix, m.conditions), plain: false, required: false, dynamic: true, sensitive: exp.sensitive})
			}
		}
	}
	return out
}

func (n *navigator) step(positions []position, segment PathSegment) ([]position, error) {
	if segment.Kind == SegmentField || segment.Kind == SegmentItem && segment.Name != "" {
		group := n.pointerGroup(positions, segment.Name, segment.Kind)
		return n.positionsOf(&group), nil
	}
	var group fieldGroup
	for _, p := range positions {
		exp := n.expand(p)
		if n.exhausted {
			return nil, nil
		}
		switch segment.Kind {
		case SegmentMapValue:
			group.decls = append(group.decls, n.edgeDeclarations(p, exp, SegmentMapValue, false)...)
		case SegmentItem:
			group.decls = append(group.decls, n.edgeDeclarations(p, exp, SegmentItem, false)...)
		default:
			return nil, invalidf("schema path segment kind %q is not field, mapValue or item", segment.Kind)
		}
	}
	return n.positionsOf(&group), nil
}

// positionsOf makes the positions that the declarations of an entry reach.
// Privacy is the entry's, not the declaration's: when any schema the entry is
// checked against is sensitive, every position is, in every branch.
func (n *navigator) positionsOf(group *fieldGroup) []position {
	decls := group.decls
	sensitive, _ := n.privacy(group)
	next := make([]position, 0, len(decls))
	for _, decl := range decls {
		p := position{
			node:       decl.node,
			conditions: decl.conditions,
			dynamic:    decl.dynamic || len(decls) > 1 || celChecking(n.doc, decl.node) == CELCheckingDynamic,
			sensitive:  sensitive,
		}
		if !slices.ContainsFunc(next, func(q position) bool {
			return q.node == p.node && slices.Equal(q.conditions, p.conditions)
		}) {
			next = append(next, p)
		}
	}
	return next
}

// fieldGroup accumulates the declarations of one listed entry.
type fieldGroup struct {
	segment PathSegment
	decls   []declaration
	// sensitive and sensitiveWithin merge the privacy of the schemas that
	// the entry's value is checked against beyond its declarations: matching
	// patternProperties, additionalProperties, and the other entries a
	// pointer token could select. See privacy.
	sensitive, sensitiveWithin bool
}

// merge adds the privacy of one schema the entry's value is checked against.
func (g *fieldGroup) merge(d *Document, id NodeID) {
	g.sensitive = g.sensitive || d.Nodes[id].sensitiveVia
	g.sensitiveWithin = g.sensitiveWithin || d.Nodes[id].sensitiveWithin
}

// privacy says whether an entry is sensitive, so that nothing at or beneath it
// carries a hint, and then whether a structured value of it may hold a
// sensitive value. Both are the union over every declaration, in every
// branch, and over every other schema the value is checked against.
func (n *navigator) privacy(group *fieldGroup) (bool, bool) {
	sensitive, within := group.sensitive, group.sensitiveWithin
	for _, d := range group.decls {
		node := &n.doc.Nodes[d.node]
		sensitive = sensitive || d.sensitive || node.sensitiveVia
		within = within || node.sensitiveWithin
	}
	return sensitive, within
}

// matchPrivacy merges into group the privacy of the schemas beyond literal
// properties that a member called name of a value at node is checked
// against: each patternProperties schema whose pattern matches the name, and
// additionalProperties when node neither declares nor patterns the name. It
// charges one visit per pattern.
func (n *navigator) matchPrivacy(group *fieldGroup, node *Node, name string) {
	_, matched := propertyNode(node, name)
	if edges := node.pointerEdges; edges != nil {
		for _, edge := range edges.patterns {
			if !n.visit() {
				return
			}
			if edge.pattern.MatchString(name) {
				matched = true
				group.merge(n.doc, edge.node)
			}
		}
	}
	if node.Additional == AdditionalSchema && !matched {
		group.merge(n.doc, node.AdditionalOf)
	}
}

// openNodes are the nodes of an expansion, union members included, that
// check names beyond their literal properties.
func (n *navigator) openNodes(exp expansion) []*Node {
	var out []*Node
	add := func(id NodeID) {
		node := &n.doc.Nodes[id]
		if node.Additional == AdditionalSchema || node.pointerEdges != nil && len(node.pointerEdges.patterns) > 0 {
			out = append(out, node)
		}
	}
	for _, id := range exp.plain {
		add(id)
	}
	for _, use := range exp.views {
		for _, member := range use.view.members {
			add(member.node)
		}
	}
	return out
}

// structured says that a compact JSON value is an object or an array.
func structured(value json.RawMessage) bool {
	return len(value) > 0 && (value[0] == '{' || value[0] == '[')
}

func (n *navigator) list(positions []position) Navigation {
	byName := map[string]*fieldGroup{}
	var mapValues, items fieldGroup
	mapValues.segment = PathSegment{Kind: SegmentMapValue}
	items.segment = PathSegment{Kind: SegmentItem}
	for _, p := range positions {
		exp := n.expand(p)
		names := map[string]bool{}
		for _, id := range exp.plain {
			for _, prop := range n.doc.Nodes[id].Properties {
				names[prop.Name] = true
			}
		}
		for _, use := range exp.views {
			for _, name := range use.view.names {
				names[name] = true
			}
		}
		open := n.openNodes(exp)
		for name := range names {
			group, ok := byName[name]
			if !ok {
				group = &fieldGroup{segment: PathSegment{Kind: SegmentField, Name: name}}
				byName[name] = group
			}
			group.decls = append(group.decls, n.fieldDeclarations(p, exp, name)...)
			for _, node := range open {
				n.matchPrivacy(group, node, name)
			}
		}
		mapValues.decls = append(mapValues.decls, n.edgeDeclarations(p, exp, SegmentMapValue, true)...)
		items.decls = append(items.decls, n.edgeDeclarations(p, exp, SegmentItem, false)...)
		if n.exhausted {
			break
		}
	}

	var own, branch []string
	for name, group := range byName {
		if slices.ContainsFunc(group.decls, func(d declaration) bool { return d.plain }) {
			own = append(own, name)
		} else {
			branch = append(branch, name)
		}
	}
	sort.Strings(own)
	sort.Strings(branch)

	var nav Navigation
	add := func(group *fieldGroup) {
		if len(group.decls) == 0 {
			return
		}
		if len(nav.Fields) >= n.policy.MaxNavigationFields {
			nav.Truncated, nav.TruncationReason = true, TruncatedFields
			return
		}
		nav.Fields = append(nav.Fields, n.fieldInfo(group))
	}
	for _, name := range own {
		add(byName[name])
	}
	for _, name := range branch {
		add(byName[name])
	}
	add(&mapValues)
	add(&items)
	if n.exhausted {
		// The walk stopped before every schema was seen, so the privacy of a
		// listed field may be incomplete: no field carries a hint.
		nav.Truncated, nav.TruncationReason = true, TruncatedVisits
		for i := range nav.Fields {
			nav.Fields[i].Default, nav.Fields[i].Examples = nil, nil
		}
	}
	return nav
}

// fieldInfo merges the declarations of one entry. When the name is declared
// outside any union at this tier, those declarations are authoritative and
// branch redeclarations do not make it conditional.
func (n *navigator) fieldInfo(group *fieldGroup) FieldInfo {
	decls := group.decls
	if plain := slices.DeleteFunc(slices.Clone(decls), func(d declaration) bool { return !d.plain }); len(plain) > 0 {
		decls = plain
	}
	info := FieldInfo{Segment: group.segment, NativeFilter: NativeFilterUnsupported}

	var types TypeSet
	anyType := false
	for _, d := range decls {
		t := effectiveTypes(n.doc, d.node)
		if t == 0 {
			anyType = true
		}
		types |= t
	}
	if !anyType {
		info.Types = typeNames(types)
	}
	switch {
	case anyType:
		info.Nullable = NullableUnknown
	case types&TypeNull != 0:
		info.Nullable = NullableYes
	default:
		info.Nullable = NullableNo
	}

	first := annotationsOf(n.doc, decls[0].node, n.policy.MaxEnumValues)
	shared := first
	for _, d := range decls[1:] {
		other := annotationsOf(n.doc, d.node, n.policy.MaxEnumValues)
		if other.format != shared.format {
			shared.format = ""
		}
		if other.title != shared.title {
			shared.title = ""
		}
		if other.description != shared.description {
			shared.description = ""
		}
		if !slices.EqualFunc(other.enum, shared.enum, valuesEqual) {
			shared.enum = nil
		}
		if !bytes.Equal(other.def, shared.def) {
			shared.def = nil
		}
		if !slices.EqualFunc(other.examples, shared.examples, func(x, y json.RawMessage) bool { return bytes.Equal(x, y) }) {
			shared.examples = nil
		}
		if !slices.Equal(other.listKeys, shared.listKeys) {
			shared.listKeys = nil
		}
		if other.listKind != shared.listKind {
			shared.listKind = ""
		}
		if other.objectKind != shared.objectKind {
			shared.objectKind = ""
		}
		// A field that any declaration locks or hides is locked or hidden;
		// it is deprecated only when every declaration says so.
		shared.readOnly = shared.readOnly || other.readOnly
		shared.writeOnly = shared.writeOnly || other.writeOnly
		shared.deprecated = shared.deprecated && other.deprecated
	}
	info.Format, info.Title, info.Description, info.Enum = shared.format, shared.title, shared.description, shared.enum
	info.ListKeys, info.MapKind = fitHints(info.Types, shared)
	// Defaults and examples are withheld from a field that is sensitive in any
	// schema it is checked against, or that sits beneath a sensitive node. An
	// object or array hint is withheld too when a schema it is checked against
	// holds a sensitive one: the hint could carry that member's value.
	if sensitive, within := n.privacy(group); !sensitive {
		info.Default, info.Examples = shared.def, shared.examples
		if within && structured(info.Default) {
			info.Default = nil
		}
		if within && slices.ContainsFunc(info.Examples, structured) {
			info.Examples = nil
		}
	}
	info.ReadOnly, info.WriteOnly, info.Deprecated = shared.readOnly, shared.writeOnly, shared.deprecated

	switch {
	case group.segment.Kind != SegmentField || anyType:
		info.Presence = PresenceUnknown
	case !slices.ContainsFunc(decls, func(d declaration) bool { return !d.required }):
		info.Presence = PresenceRequired
	default:
		info.Presence = PresenceOptional
	}

	info.Conditions = mergedConditions(decls)
	info.Applicability = ApplicabilityUnconditional
	if len(info.Conditions) > 0 {
		info.Applicability = ApplicabilityConditional
	}

	distinct := map[NodeID]bool{}
	dynamic := false
	for _, d := range decls {
		distinct[d.node] = true
		dynamic = dynamic || d.dynamic
		info.HasChildren = info.HasChildren || hasChildren(n.doc, d.node)
	}
	if dynamic || len(distinct) > 1 || len(info.Conditions) > 0 {
		info.CELChecking = CELCheckingDynamic
	} else {
		info.CELChecking = celChecking(n.doc, decls[0].node)
	}
	return info
}

// mergedConditions returns nil when any declaration is unconditional,
// otherwise the union of all conditions sorted by (Pointer, Branch).
func mergedConditions(decls []declaration) []BranchCondition {
	var out []BranchCondition
	for _, d := range decls {
		if len(d.conditions) == 0 {
			return nil
		}
		out = append(out, d.conditions...)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Pointer != out[j].Pointer {
			return out[i].Pointer < out[j].Pointer
		}
		if out[i].Branch != out[j].Branch {
			return out[i].Branch < out[j].Branch
		}
		return out[i].Combinator < out[j].Combinator
	})
	return slices.Compact(out)
}

// effectiveNode follows Ref and single-branch allOf links of nodes that add
// no type or properties of their own.
func effectiveNode(d *Document, id NodeID) NodeID {
	for range len(d.Nodes) {
		n := &d.Nodes[id]
		if n.Types != 0 || len(n.Properties) > 0 || isUnion(n) {
			return id
		}
		switch {
		case n.Ref != 0 && len(n.AllOf) == 0:
			id = n.Ref
		case n.Ref == 0 && len(n.AllOf) == 1:
			id = n.AllOf[0]
		default:
			return id
		}
	}
	return id
}

func effectiveTypes(d *Document, id NodeID) TypeSet {
	return d.Nodes[effectiveNode(d, id)].Types
}

type annotations struct {
	format, title, description string
	enum                       []resourcev2.Value
	def                        json.RawMessage
	examples                   []json.RawMessage
	readOnly, writeOnly        bool
	deprecated                 bool
	listKeys                   []string
	listKind, objectKind       string
}

// fitHints keeps a list hint only for a field that can be an array and a map
// hint only for one that can be an object; a field with no declared type can
// be either, and its list hint wins. List keys name the members of a keyed
// list, so they stay only beside no list type or the keyed one.
func fitHints(types []string, a annotations) ([]string, string) {
	arrayOK := len(types) == 0 || slices.Contains(types, "array")
	objectOK := len(types) == 0 || slices.Contains(types, "object")
	var keys []string
	var kind string
	if arrayOK {
		kind = a.listKind
		if a.listKind == "" || a.listKind == MapKindGranular {
			keys = a.listKeys
		}
	}
	if kind == "" && objectOK {
		kind = a.objectKind
	}
	return keys, kind
}

// annotationsOf takes each annotation from the first node that sets it on
// the Ref/allOf chain from id to its effective node. A flag counts when any
// node on the chain sets it: a referenced schema's read-only field stays
// read-only where it is used.
func annotationsOf(d *Document, id NodeID, maxEnum int) annotations {
	var a annotations
	target := effectiveNode(d, id)
	for range len(d.Nodes) {
		n := &d.Nodes[id]
		if a.format == "" {
			a.format = n.Format
		}
		if a.title == "" {
			a.title = n.Title
		}
		if a.description == "" {
			a.description = n.Description
		}
		if a.enum == nil && len(n.Enum) > 0 {
			a.enum = n.Enum[:min(len(n.Enum), maxEnum)]
		}
		if a.def == nil {
			a.def = n.Default
		}
		if a.examples == nil && len(n.Examples) > 0 {
			a.examples = n.Examples
		}
		if a.listKeys == nil {
			a.listKeys = n.ListKeys
		}
		if a.listKind == "" {
			a.listKind = n.ListKind
		}
		if a.objectKind == "" {
			a.objectKind = n.ObjectKind
		}
		a.readOnly = a.readOnly || n.ReadOnly
		a.writeOnly = a.writeOnly || n.WriteOnly
		a.deprecated = a.deprecated || n.Deprecated
		if id == target {
			break
		}
		if n.Ref != 0 {
			id = n.Ref
		} else {
			id = n.AllOf[0]
		}
	}
	return a
}

// hasChildren reports whether navigation below id can list anything.
func hasChildren(d *Document, id NodeID) bool {
	seen := map[NodeID]bool{}
	var walk func(NodeID) bool
	walk = func(id NodeID) bool {
		if id == 0 || seen[id] {
			return false
		}
		seen[id] = true
		n := &d.Nodes[id]
		if len(n.Properties) > 0 || n.Additional == AdditionalSchema || n.Items != 0 || n.pointerEdges != nil {
			return true
		}
		for _, next := range append(append(append([]NodeID{n.Ref}, n.AllOf...), n.AnyOf...), n.OneOf...) {
			if walk(next) {
				return true
			}
		}
		return false
	}
	return walk(id)
}

var typeNameOrder = []struct {
	bit  TypeSet
	name string
}{ // alphabetical
	{TypeArray, "array"},
	{TypeBoolean, "boolean"},
	{TypeInteger, "integer"},
	{TypeNull, "null"},
	{TypeNumber, "number"},
	{TypeObject, "object"},
	{TypeString, "string"},
}

// typeNames returns the sorted JSON type names of a set; nil for any.
func typeNames(types TypeSet) []string {
	var out []string
	for _, t := range typeNameOrder {
		if types&t.bit != 0 {
			out = append(out, t.name)
		}
	}
	return out
}

// celChecking classifies how the CEL checker types a value at node id under
// mapping omniview.schema-cel.v1 (spec §8).
func celChecking(d *Document, id NodeID) string {
	id, ok := CELShape(d, id)
	if !ok {
		return CELCheckingDynamic
	}
	n := &d.Nodes[id]
	switch n.Types {
	case TypeObject:
		switch {
		case n.Additional == AdditionalForbidden:
			return CELCheckingStatic
		case len(n.Properties) > 0:
			return CELCheckingPartial
		case n.Additional == AdditionalSchema:
			return CELCheckingStatic
		default:
			return CELCheckingPartial
		}
	case TypeArray:
		if n.Items != 0 {
			return CELCheckingStatic
		}
		return CELCheckingPartial
	case TypeString:
		if n.Format == "date-time" {
			return CELCheckingPartial
		}
		return CELCheckingStatic
	case TypeInteger:
		switch n.Format {
		case "int32", "int64", "uint32", "uint64":
			return CELCheckingStatic
		}
		return CELCheckingPartial
	case TypeNumber:
		return CELCheckingPartial
	case TypeBoolean:
		return CELCheckingStatic
	default:
		// any, null alone, nullable or multi-type sets.
		return CELCheckingDynamic
	}
}

// CELShape resolves the structural node used by the CEL checker. Annotation-only
// allOf branches are ignored; multiple shapes, unions and cycles are dynamic.
func CELShape(d *Document, id NodeID) (NodeID, bool) {
	for range len(d.Nodes) {
		if id == 0 || int(id) >= len(d.Nodes) {
			return 0, false
		}
		n := &d.Nodes[id]
		if isUnion(n) {
			return 0, false
		}
		var shape NodeID
		count := 0
		if celHasOwnShape(n) {
			shape, count = id, 1
		}
		if n.Ref != 0 {
			shape, count = n.Ref, count+1
		}
		for _, branch := range n.AllOf {
			b := &d.Nodes[branch]
			if celHasOwnShape(b) || b.Ref != 0 || len(b.AllOf) > 0 || isUnion(b) {
				shape, count = branch, count+1
			}
		}
		if count != 1 {
			return 0, false
		}
		if shape == id {
			return id, true
		}
		id = shape
	}
	return 0, false
}

func celHasOwnShape(n *Node) bool {
	return n.Types != 0 || len(n.Properties) > 0 || n.Items != 0 || n.Additional != AdditionalAny
}
