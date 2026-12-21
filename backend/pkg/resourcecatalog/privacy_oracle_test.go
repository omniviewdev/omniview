package resourcecatalog

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The privacy oracle: an independent, brute-force reading of a raw schema
// document. For a record pointer it enumerates every schema that applies:
// through $ref and every allOf, anyOf and oneOf branch, then for each token
// the declared property, every matching patternProperties schema,
// additionalProperties when neither matched in that schema, and, for an
// index, items and prefixItems. A pointer is sensitive when a schema that
// applies to it, or to an ancestor pointer, is writeOnly, x-sensitive or of a
// password, binary or byte format.

// oracleTokens are the member names and indices the oracle tries at each step.
func oracleTokens() []string { return []string{"a", "b", "0", "1", "z"} }

const oracleDepth = 3

type schemaOracle struct {
	root  map[string]any
	memo  map[string][]map[string]any
	marks map[string]bool
}

func newSchemaOracle(root map[string]any) *schemaOracle {
	return &schemaOracle{root: root, memo: map[string][]map[string]any{}, marks: map[string]bool{}}
}

func identity(m map[string]any) uintptr { return reflect.ValueOf(m).Pointer() }

func (o *schemaOracle) resolve(ref string) map[string]any {
	name, ok := strings.CutPrefix(ref, "#/$defs/")
	if !ok {
		panic("oracle: unexpected $ref " + ref)
	}
	defs, _ := o.root["$defs"].(map[string]any)
	target, _ := defs[name].(map[string]any)
	return target
}

// closure adds every schema reached through $ref, allOf, anyOf and oneOf, and,
// conservatively, through if, then, else, not, propertyNames and the schemas
// of dependentSchemas: each of them may apply to the same value.
func (o *schemaOracle) closure(nodes []map[string]any) []map[string]any {
	seen := map[uintptr]bool{}
	var out []map[string]any
	var visit func(map[string]any)
	visit = func(m map[string]any) {
		if m == nil || seen[identity(m)] {
			return
		}
		seen[identity(m)] = true
		out = append(out, m)
		if ref, ok := m["$ref"].(string); ok {
			visit(o.resolve(ref))
		}
		for _, keyword := range []string{"allOf", "anyOf", "oneOf"} {
			branches, _ := m[keyword].([]any)
			for _, branch := range branches {
				b, _ := branch.(map[string]any)
				visit(b)
			}
		}
		for _, keyword := range []string{"if", "then", "else", "not", "propertyNames"} {
			b, _ := m[keyword].(map[string]any)
			visit(b)
		}
		dependent, _ := m["dependentSchemas"].(map[string]any)
		for _, schema := range dependent {
			b, _ := schema.(map[string]any)
			visit(b)
		}
	}
	for _, m := range nodes {
		visit(m)
	}
	return out
}

func (o *schemaOracle) children(nodes []map[string]any, token string) []map[string]any {
	var out []any
	for _, node := range o.closure(nodes) {
		out = append(out, memberSchemas(node, token)...)
		index, err := strconv.Atoi(token)
		if err != nil || index < 0 {
			continue
		}
		out = append(out, itemSchemas(node, index)...)
	}
	var schemas []map[string]any
	for _, v := range out {
		if m, ok := v.(map[string]any); ok {
			schemas = append(schemas, m)
		}
	}
	return schemas
}

// memberSchemas are the schemas one schema applies to its member token;
// unevaluatedProperties conservatively always.
func memberSchemas(node map[string]any, token string) []any {
	var out []any
	properties, _ := node["properties"].(map[string]any)
	if child, declared := properties[token]; declared {
		out = append(out, child)
	}
	patterns, _ := node["patternProperties"].(map[string]any)
	for pattern, child := range patterns {
		if regexp.MustCompile(pattern).MatchString(token) {
			out = append(out, child)
		}
	}
	if len(out) == 0 {
		out = append(out, node["additionalProperties"])
	}
	return append(out, node["unevaluatedProperties"])
}

// itemSchemas are the schemas one schema applies to its item at index: a
// tuple position (prefixItems, or the array form of items) or the schema
// after the tuple, and conservatively contains and unevaluatedItems.
func itemSchemas(node map[string]any, index int) []any {
	out := []any{node["contains"], node["unevaluatedItems"]}
	tuple, isTuple := node["items"].([]any)
	if !isTuple {
		tuple, _ = node["prefixItems"].([]any)
	}
	switch {
	case index < len(tuple):
		return append(out, tuple[index])
	case isTuple:
		return append(out, node["additionalItems"])
	}
	return append(out, node["items"])
}

// set is the closed set of schemas that apply to pointer.
func (o *schemaOracle) set(pointer []string) []map[string]any {
	key := strings.Join(pointer, "/")
	if nodes, ok := o.memo[key]; ok {
		return nodes
	}
	var nodes []map[string]any
	if len(pointer) == 0 {
		nodes = o.closure([]map[string]any{o.root})
	} else {
		nodes = o.closure(o.children(o.set(pointer[:len(pointer)-1]), pointer[len(pointer)-1]))
	}
	o.memo[key] = nodes
	return nodes
}

func oracleMarked(m map[string]any) bool {
	format, _ := m["format"].(string)
	return m["writeOnly"] == true || m["x-sensitive"] == true || format == "password" || format == "binary" || format == "byte"
}

func (o *schemaOracle) sensitive(pointer []string) bool {
	key := strings.Join(pointer, "/")
	if marked, ok := o.marks[key]; ok {
		return marked
	}
	marked := len(pointer) > 0 && o.sensitive(pointer[:len(pointer)-1]) || slices.ContainsFunc(o.set(pointer), oracleMarked)
	o.marks[key] = marked
	return marked
}

// sensitiveBeneath says that a pointer, or one beneath it within the oracle's
// depth, is sensitive.
func (o *schemaOracle) sensitiveBeneath(pointer []string, depth int) bool {
	if o.sensitive(pointer) {
		return true
	}
	if depth == 0 {
		return false
	}
	return slices.ContainsFunc(oracleTokens(), func(token string) bool {
		return o.sensitiveBeneath(append(slices.Clip(pointer), token), depth-1)
	})
}

// declared are the member names that some schema of the pointer declares.
func (o *schemaOracle) declared(pointer []string) map[string]bool {
	out := map[string]bool{}
	for _, node := range o.set(pointer) {
		properties, _ := node["properties"].(map[string]any)
		for name := range properties {
			out[name] = true
		}
	}
	return out
}

// speaksFor lists the concrete pointers that a listed entry describes below
// each of the prefixes: a field its name, an item every index, a map value
// every key that no schema of the prefix declares.
func (o *schemaOracle) speaksFor(prefixes [][]string, segment PathSegment) [][]string {
	var out [][]string
	for _, prefix := range prefixes {
		var tokens []string
		switch {
		case segment.Kind == SegmentField || segment.Name != "":
			tokens = []string{segment.Name}
		case segment.Kind == SegmentItem:
			tokens = []string{"0", "1"}
		default:
			declared := o.declared(prefix)
			for _, token := range oracleTokens() {
				if !declared[token] {
					tokens = append(tokens, token)
				}
			}
		}
		for _, token := range tokens {
			out = append(out, append(slices.Clip(prefix), token))
		}
	}
	return out
}

// isStructured decodes a hint and says whether it is an object or an array.
func isStructured(t *testing.T, hint json.RawMessage) bool {
	t.Helper()
	var value any
	if err := json.Unmarshal(hint, &value); err != nil {
		t.Fatalf("hint %s is not JSON: %v", hint, err)
	}
	switch value.(type) {
	case map[string]any, []any:
		return true
	}
	return false
}

// privacyCheck holds what a check of one schema saw.
type privacyCheck struct {
	t        *testing.T
	o        *schemaOracle
	schema   *Schema
	document string
	served   int
}

// require fails when a field serves a hint for a pointer the oracle calls
// sensitive, or a structured hint above one.
func (c *privacyCheck) require(where string, f FieldInfo, pointers [][]string) {
	c.t.Helper()
	if f.Default == nil && f.Examples == nil {
		return
	}
	c.served++
	structuredHint := f.Default != nil && isStructured(c.t, f.Default) ||
		slices.ContainsFunc(f.Examples, func(e json.RawMessage) bool { return isStructured(c.t, e) })
	for _, pointer := range pointers {
		if c.o.sensitive(pointer) {
			c.t.Fatalf("%s serves default %s examples %q for /%s, which is sensitive\n%s", where, f.Default, texts(f.Examples), strings.Join(pointer, "/"), c.document)
		}
		if structuredHint && c.o.sensitiveBeneath(pointer, oracleDepth-len(pointer)+1) {
			c.t.Fatalf("%s serves the structured hint %s %q for /%s, above a sensitive pointer\n%s", where, f.Default, texts(f.Examples), strings.Join(pointer, "/"), c.document)
		}
	}
}

// listings walks every listing that navigation can reach, generic map values
// and items included, and checks each entry against the pointers it describes.
func (c *privacyCheck) listings(path []PathSegment, prefixes [][]string) {
	c.t.Helper()
	nav, err := Navigate(context.Background(), c.schema, path, DefaultPolicy())
	if err != nil {
		c.t.Fatalf("navigate %v: %v\n%s", path, err, c.document)
	}
	for _, f := range nav.Fields {
		pointers := c.o.speaksFor(prefixes, f.Segment)
		c.require(fmt.Sprintf("listing %v", append(slices.Clip(path), f.Segment)), f, pointers)
		if len(path) < oracleDepth-1 && f.HasChildren {
			c.listings(append(slices.Clip(path), f.Segment), pointers)
		}
	}
}

// replays resolves every pointer of the oracle's alphabet, as a schema
// binding does, and checks the field it names and the fields listed below it.
func (c *privacyCheck) replays(prefix []string) {
	c.t.Helper()
	for _, token := range oracleTokens() {
		pointer := append(slices.Clip(prefix), token)
		text := "/" + strings.Join(pointer, "/")
		path, info, err := PathOfPointer(context.Background(), c.schema, text, DefaultPolicy())
		if err != nil {
			continue
		}
		c.require("pointer "+text, *info, [][]string{pointer})
		nav, err := Navigate(context.Background(), c.schema, path, DefaultPolicy())
		if err != nil {
			c.t.Fatalf("navigate the path %v of %s: %v\n%s", path, text, err, c.document)
		}
		for _, f := range nav.Fields {
			c.require(fmt.Sprintf("listing below %s: %v", text, f.Segment), f, c.o.speaksFor([][]string{pointer}, f.Segment))
		}
		if len(pointer) < oracleDepth {
			c.replays(pointer)
		}
	}
}

// checkPrivacy checks one document by navigation, listing and replay, and
// says how many hints it served: as served, behind the document gate, and,
// when the document holds only keywords the scope models, under the scope
// alone with the gate lifted.
func checkPrivacy(t *testing.T, document string, modelled bool) (int, int) {
	t.Helper()
	var root map[string]any
	if err := json.Unmarshal([]byte(document), &root); err != nil {
		t.Fatal(err)
	}
	o := newSchemaOracle(root)
	served := &privacyCheck{t: t, o: o, document: document}
	served.schema = resolvedSchema(t, NewCatalog(DefaultPolicy()), "a", d2020, document, "")
	served.listings(nil, [][]string{{}})
	served.replays(nil)
	if !modelled {
		return served.served, 0
	}
	inner := &privacyCheck{t: t, o: o, document: document}
	inner.schema = scopeOnly(resolvedSchema(t, NewCatalog(DefaultPolicy()), "a", d2020, document, ""))
	inner.listings(nil, [][]string{{}})
	inner.replays(nil)
	return served.served, inner.served
}

func TestNoHintIsServedForAPointerThatAnySchemaMarksSensitive(t *testing.T) {
	cases := map[string]string{
		"a pattern in one branch, a default in another": `{"type":"object","oneOf":[
			{"properties":{"a":{"type":"object","properties":{"b":{"type":"string","default":"d"}}}}},
			{"properties":{"a":{"type":"object","patternProperties":{"^b$":{"type":"string","writeOnly":true}}}}}]}`,
		"an additional schema beside a declaring branch": `{"type":"object","allOf":[
			{"properties":{"a":{"type":"object","properties":{"b":{"type":"string","default":"d"}}}}},
			{"additionalProperties":{"type":"object","properties":{"b":{"type":"string","writeOnly":true}}}}]}`,
		"a map value of a schema with literal properties": `{"type":"object","properties":{"m":{"type":"object","allOf":[
			{"additionalProperties":{"type":"string","default":"d"}},
			{"properties":{"fixed":{"type":"string"}},"additionalProperties":{"type":"string","writeOnly":true}}]}}}`,
		"an index that is also a member name": `{"type":"object","properties":{"spec":{"oneOf":[
			{"type":"object","properties":{"0":{"type":"object","properties":{"b":{"type":"string","default":"d"}}}}},
			{"type":"array","items":{"type":"object","writeOnly":true}}]}}}`,
		"a map key that another branch declares": `{"type":"object","allOf":[
			{"properties":{"a":{"type":"object","additionalProperties":{"type":"object","properties":{"c":{"type":"string","default":"d"}}}}}},
			{"additionalProperties":{"type":"object","properties":{"b":{"type":"object","writeOnly":true}}}}]}`,
	}
	for name, document := range cases {
		t.Run(name, func(t *testing.T) { checkPrivacy(t, document, true) })
	}
}

func TestAScopeOverItsBudgetServesNoHint(t *testing.T) {
	schema := fixtureSchema(t, d2020, `{"type":"object","properties":{
		"a": {"type": "string", "default": "d", "allOf": [{"type": "string"}, {"type": "string"}, {"type": "string"}]}}}`)
	scopeOfA := func(visits int) scope {
		n := navigator{ctx: context.Background(), doc: schema.Document, policy: Policy{MaxNavigationVisits: visits}}
		return n.childScope(n.rootScope(schema.Root), scopeKey{token: "a", any: ""})
	}
	// The root, a and its three branches: five schemas.
	if got := scopeOfA(5); got.sensitive || len(got.nodes) != 4 {
		t.Fatalf("a scope within its budget = %+v", got)
	}
	over := scopeOfA(4)
	info := FieldInfo{Default: json.RawMessage(`"d"`), Examples: []json.RawMessage{json.RawMessage(`"e"`)}}
	withholdHints(&info, over)
	if info.Default != nil || info.Examples != nil {
		t.Fatalf("a scope over its budget serves %s %q", info.Default, texts(info.Examples))
	}
}

// schemaGenerator builds small schemas from every keyword that decides which
// schemas apply to a pointer, with random sensitive marks and hints, and
// sometimes a keyword that the scope does not model.
type schemaGenerator struct {
	r    *rand.Rand
	defs int
	// unmodelled: the document holds a keyword that the scope does not model;
	// allowUnmodelled: the document may.
	unmodelled, allowUnmodelled bool
}

// unmodelledKeyword adds, sometimes, one keyword that the scope does not
// model, in the documents that may hold one.
func (g *schemaGenerator) unmodelledKeyword(s map[string]any, child func() map[string]any) {
	if !g.allowUnmodelled || !g.chance(15) {
		return
	}
	g.unmodelled = true
	switch g.r.IntN(8) {
	case 0:
		s["if"], s["then"] = child(), child()
	case 1:
		s["else"] = child()
	case 2:
		s["not"] = child()
	case 3:
		s["contains"] = child()
	case 4:
		s["dependentSchemas"] = map[string]any{"a": child()}
	case 5:
		s["unevaluatedProperties"] = child()
	case 6:
		s["unevaluatedItems"] = child()
	default:
		s["x-kubernetes-preserve-unknown-fields"] = true
	}
}

func (g *schemaGenerator) chance(percent int) bool { return g.r.IntN(100) < percent }

// leaf is a schema with a random type, sensitive mark and hint.
func (g *schemaGenerator) leaf() map[string]any {
	s := map[string]any{}
	if kinds, kind := []string{"object", "array", "string"}, g.r.IntN(4); kind < 3 {
		s["type"] = kinds[kind]
	}
	switch mark := g.r.IntN(100); {
	case mark < 8:
		s["writeOnly"] = true
	case mark < 13:
		s["x-sensitive"] = true
	case mark < 18:
		s["format"] = "password"
	}
	switch g.r.IntN(5) {
	case 0:
		s["default"] = "d"
	case 1:
		s["default"] = map[string]any{"b": "d", "0": "d"}
	case 2:
		s["examples"] = []any{[]any{map[string]any{"a": "e"}}}
	}
	return s
}

func (g *schemaGenerator) schema(depth, minDef int) map[string]any {
	s := g.leaf()
	if depth == 0 {
		return s
	}
	child := func() map[string]any { return g.schema(depth-1, minDef) }
	if g.chance(50) {
		properties := map[string]any{}
		for _, name := range []string{"a", "b", "0"} {
			if g.chance(40) {
				properties[name] = child()
			}
		}
		s["properties"] = properties
	}
	if g.chance(25) {
		patterns := []string{"^b$", "^[0-9]+$", "a", "^z"}
		s["patternProperties"] = map[string]any{patterns[g.r.IntN(len(patterns))]: child()}
	}
	if g.chance(25) {
		s["additionalProperties"] = child()
	}
	if g.chance(25) {
		s["items"] = child()
	}
	if g.chance(15) {
		s["prefixItems"] = []any{child()}
	}
	for _, keyword := range []string{"allOf", "anyOf", "oneOf"} {
		if g.chance(15) {
			branches := []any{child()}
			if g.chance(50) {
				branches = append(branches, child())
			}
			s[keyword] = branches
		}
	}
	if minDef < g.defs && g.chance(20) {
		s["$ref"] = fmt.Sprintf("#/$defs/d%d", minDef+g.r.IntN(g.defs-minDef))
	}
	g.unmodelledKeyword(s, child)
	return s
}

// document builds a root schema and its definitions. A definition refers
// only to later ones, so $ref chains never cycle.
func (g *schemaGenerator) document() string {
	g.defs, g.unmodelled, g.allowUnmodelled = 2, false, g.chance(30)
	defs := map[string]any{}
	for i := g.defs - 1; i >= 0; i-- {
		defs[fmt.Sprintf("d%d", i)] = g.schema(2, i+1)
	}
	root := g.schema(3, 0)
	root["$defs"] = defs
	text, err := json.Marshal(root)
	if err != nil {
		panic(err)
	}
	return string(text)
}

func TestGeneratedSchemasServeNoHintForASensitivePointer(t *testing.T) {
	const documents = 400
	g := &schemaGenerator{r: rand.New(rand.NewPCG(1532, 4)), defs: 0, unmodelled: false, allowUnmodelled: false}
	served, inner, unmodelled := 0, 0, 0
	for range documents {
		document := g.document()
		if g.unmodelled {
			unmodelled++
		}
		s, i := checkPrivacy(t, document, !g.unmodelled)
		served, inner = served+s, inner+i
	}
	// The check is not vacuous: documents behind the gate and under the
	// scope alone serve hints, and some hold unmodelled keywords.
	if served == 0 || inner < documents || unmodelled == 0 {
		t.Fatalf("served %d hints, %d under the scope alone, %d documents with unmodelled keywords of %d", served, inner, unmodelled, documents)
	}
}
