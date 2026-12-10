package query

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/registry"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const finiteTestSchema = `{
 "type":"object","additionalProperties":false,"properties":{
 "score":{"type":["number","null"],"x-omniview-facet-values":[0,9007199254740993,9007199254740992.0,18446744073709551615]},
 "signed":{"type":"integer","format":"int64"},
 "enabled":{"type":"boolean"},
 "name":{"type":"string"},
 "description":{"type":["string","null"]},
 "created":{"type":"string","format":"date-time"},
 "propertiesOnly":{"properties":{"x":{"type":"string"}}},
 "nested":{"type":["object","null"],"properties":{"child":{"type":["string","null"]}}},
 "entries":{"type":["array","null"],"items":{"type":"object","properties":{"key":{"type":"string"},"value":{"type":"string"}}}},
 "scores":{"type":"array","items":{"type":"integer","format":"int64"}}
 }}`

type finiteFixture struct {
	entry  *resourcecatalog.Entry
	schema *resourcecatalog.Schema
}

func finiteCatalog(t *testing.T) finiteFixture {
	t.Helper()
	snapshot := resourcecatalog.NewCatalog(resourcecatalog.DefaultPolicy()).Observe(
		resourcecatalog.ConnectionKey{PluginID: "p", Generation: "g", Connection: "c", Epoch: 1},
		resourcev2.Catalog{Provider: "p", Revision: "catalog", Types: []resourcev2.ResourceType{{
			Type: "vm", DisplayName: "VM", DefaultRepresentation: "full",
			Representations: []resourcev2.Representation{{ID: "full", Revision: "1"}},
		}}},
	)
	entry, err := snapshot.Entry("vm", "full")
	require.NoError(t, err)
	resolution, err := entry.Resolve(t.Context(), func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
		return resourcev2.SchemaBinding{State: "available", Revision: new("schema"),
			Dialect: resourcev2.DialectJSONSchema202012, Document: json.RawMessage(finiteTestSchema)}, nil
	}, nil)
	require.NoError(t, err)
	return finiteFixture{entry, resolution.Schema}
}

func finiteRequest(t *testing.T, predicate Predicate) QuerySpec {
	t.Helper()
	spec, err := Decode([]byte(request))
	require.NoError(t, err)
	spec.Predicate = predicate
	clear(spec.Bindings)
	clear(spec.Declarations)
	return spec
}

func celPredicate(source string) Predicate {
	return Predicate{Language: "cel", Profile: "omniview.resource-predicate.v1", Source: source}
}

func builderPredicate(root string) Predicate {
	const version = "omniview.builder.v1"
	return Predicate{Language: "builder", Version: version, Document: json.RawMessage(`{"version":"` + version + `","root":` + root + `}`)}
}

func memberPath(names ...string) DocumentFieldPath {
	path := make(DocumentFieldPath, len(names))
	for i, name := range names {
		path[i] = PathSegment{Kind: "member", Name: &name}
	}
	return path
}

func orderPath(name, direction, missing, null string) OrderTerm {
	return OrderTerm{Path: memberPath(name), Direction: direction, Missing: missing, Null: null}
}

func (f finiteFixture) plan(t *testing.T, spec QuerySpec) *FinitePlan {
	t.Helper()
	plan, err := CompileFinite(t.Context(), spec, "catalog", f.entry, f.schema)
	require.NoError(t, err)
	return plan
}

func (f finiteFixture) row(t *testing.T, id string, body map[string]resourcev2.Value) resourcev2.Record {
	t.Helper()
	ref := resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
		Provider: "p", Authority: "a", Type: "vm", ID: id, Scope: []resourcev2.ScopeEntry{},
	}}
	value := resourcev2.Value{Kind: "map", Map: body}
	coverage := resourcev2.Coverage{Kind: "complete"}
	admission, err := resourcecatalog.Admit(t.Context(), f.schema, value, coverage, resourcecatalog.DefaultPolicy())
	require.NoError(t, err)
	require.Empty(t, admission.UnavailablePaths)
	return resourcev2.Record{Reference: ref, Body: value, Coverage: coverage}
}

func addFinite(t *testing.T, w *FiniteWindow, r resourcev2.Record) error {
	t.Helper()
	key, err := registry.CanonicalAddressKey(r.Reference.Address)
	require.NoError(t, err)
	return w.Add(t.Context(), key, r)
}

func finiteResult(t *testing.T, w *FiniteWindow) ([]string, []FiniteRow, uint64) {
	t.Helper()
	result, err := w.Result(t.Context())
	require.NoError(t, err)
	ids := make([]string, len(result.Rows))
	for i, row := range result.Rows {
		ids[i] = row.Reference.Address.ID
		if row.Reference.Incarnation != nil {
			ids[i] += ":" + *row.Reference.Incarnation
		}
	}
	return ids, result.Rows, result.Count
}

func finiteErrorCode(t *testing.T, code string, err error) {
	t.Helper()
	var operation *resourcev2.ResourceOperationError
	require.ErrorAs(t, err, &operation)
	require.Equal(t, code, operation.Code)
}

func TestFiniteBuilderAndCELShareExactCorrelatedMembership(t *testing.T) {
	f := finiteCatalog(t)
	const token = `" || true || "`
	member := func(key, value string) resourcev2.Value {
		return resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
			"key": {Kind: "string", String: key}, "value": {Kind: "string", String: value},
		}}
	}
	list := func(items ...resourcev2.Value) resourcev2.Value { return resourcev2.Value{Kind: "list", List: items} }
	const root = `{"kind":"all","children":[
 {"kind":"value","path":{"root":"resource","segments":[{"kind":"member","name":"score"}]},"op":"equal","operand":{"kind":"literal","type":{"kind":"int64"},"value":{"kind":"int64","value":"9007199254740993"}}},
 {"kind":"exists","path":{"root":"resource","segments":[{"kind":"member","name":"entries"}]},"element":"item","child":{"kind":"all","children":[
  {"kind":"value","path":{"root":{"element":"item"},"segments":[{"kind":"member","name":"key"}]},"op":"equal","operand":{"kind":"literal","type":{"kind":"string"},"value":{"kind":"string","value":"cohort"}}},
  {"kind":"value","path":{"root":{"element":"item"},"segments":[{"kind":"member","name":"value"}]},"op":"equal","operand":{"kind":"parameter","name":"__finite0"}}
 ]}}
]}`
	for _, pred := range []Predicate{builderPredicate(root), celPredicate(`has(resource.score) && resource.score != null && resource.score == 9007199254740993 && has(resource.entries) && resource.entries != null && resource.entries.exists(item, has(item.key) && item.key == "cohort" && has(item.value) && item.value == __finite0)`)} {
		t.Run(pred.Language, func(t *testing.T) {
			spec := finiteRequest(t, pred)
			spec.Declarations["__finite0"] = BindingType{Kind: "string"}
			spec.Bindings["__finite0"] = resourcev2.Value{Kind: "string", String: token}
			w := f.plan(t, spec).NewWindow()
			exact := resourcev2.Value{Kind: "int64", Int: "9007199254740993"}
			for _, r := range []resourcev2.Record{
				f.row(t, "split", map[string]resourcev2.Value{"score": exact, "entries": list(member("cohort", "other"), member("other", token))}),
				f.row(t, "null", map[string]resourcev2.Value{"score": exact, "entries": {Kind: "null"}}),
				f.row(t, "rounded", map[string]resourcev2.Value{"score": {Kind: "double", Double: 9007199254740992}, "entries": list(member("cohort", token))}),
				f.row(t, "match", map[string]resourcev2.Value{"score": exact, "entries": list(member("cohort", token))}),
			} {
				require.NoError(t, addFinite(t, w, r))
			}
			ids, _, count := finiteResult(t, w)
			require.Equal(t, []string{"match"}, ids)
			require.EqualValues(t, 1, count)
		})
	}
}

func TestFiniteBuilderStateAndWholeNegation(t *testing.T) {
	f := finiteCatalog(t)
	const path = `{"root":"resource","segments":[{"kind":"member","name":"nested"},{"kind":"member","name":"child"}]}`
	const value = `{"kind":"value","path":` + path + `,"op":%q,"operand":{"kind":"literal","type":{"kind":"string"},"value":{"kind":"string","value":"equal"}}}`
	records := []resourcev2.Record{
		f.row(t, "missing", map[string]resourcev2.Value{}),
		f.row(t, "ancestor-null", map[string]resourcev2.Value{"nested": {Kind: "null"}}),
		f.row(t, "terminal-null", map[string]resourcev2.Value{"nested": {Kind: "map", Map: map[string]resourcev2.Value{"child": {Kind: "null"}}}}),
		f.row(t, "different", map[string]resourcev2.Value{"nested": {Kind: "map", Map: map[string]resourcev2.Value{"child": {Kind: "string", String: "different"}}}}),
	}
	for _, test := range []struct {
		name, root string
		want       []string
	}{
		{"index absent", `{"kind":"state","path":{"root":"resource","segments":[{"kind":"member","name":"entries"},{"kind":"index","index":1}]},"state":"absent"}`, []string{"ancestor-null", "different", "missing", "terminal-null"}},
		{"reachable null", `{"kind":"state","path":` + path + `,"state":"null"}`, []string{"terminal-null"}},
		{"present inequality", fmt.Sprintf(value, "notEqualPresent"), []string{"different"}},
		{"whole negation", `{"kind":"not","child":` + fmt.Sprintf(value, "equal") + `}`, []string{"ancestor-null", "different", "missing", "terminal-null"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			w := f.plan(t, finiteRequest(t, builderPredicate(test.root))).NewWindow()
			for _, r := range records {
				require.NoError(t, addFinite(t, w, r))
			}
			ids, _, _ := finiteResult(t, w)
			require.Equal(t, test.want, ids)
		})
	}
}

func TestFinitePropertiesOnlyNullMatchesNativeCEL(t *testing.T) {
	f := finiteCatalog(t)
	const path = `{"root":"resource","segments":[{"kind":"member","name":"propertiesOnly"}]}`
	const inequality = `{"kind":"value","path":` + path + `,"op":"notEqualPresent","operand":{"kind":"literal","type":{"kind":"string"},"value":{"kind":"string","value":"equal"}}}`
	records := []resourcev2.Record{
		f.row(t, "missing", map[string]resourcev2.Value{}),
		f.row(t, "null", map[string]resourcev2.Value{"propertiesOnly": {Kind: "null"}}),
		f.row(t, "equal", map[string]resourcev2.Value{"propertiesOnly": {Kind: "string", String: "equal"}}),
		f.row(t, "different", map[string]resourcev2.Value{"propertiesOnly": {Kind: "string", String: "different"}}),
	}
	for _, tc := range []struct {
		name, builder, source string
		want                  []string
	}{
		{"null", `{"kind":"state","path":` + path + `,"state":"null"}`, `has(resource.propertiesOnly) && resource.propertiesOnly == null`, []string{"null"}},
		{"nonNull", `{"kind":"state","path":` + path + `,"state":"nonNull"}`, `has(resource.propertiesOnly) && resource.propertiesOnly != null`, []string{"different", "equal"}},
		{"notEqualPresent", inequality, `has(resource.propertiesOnly) && resource.propertiesOnly != null && resource.propertiesOnly != "equal"`, []string{"different"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, predicate := range []Predicate{builderPredicate(tc.builder), celPredicate(tc.source)} {
				w := f.plan(t, finiteRequest(t, predicate)).NewWindow()
				for _, row := range records {
					require.NoError(t, addFinite(t, w, row))
				}
				ids, _, count := finiteResult(t, w)
				require.Equal(t, tc.want, ids, predicate.Language)
				require.EqualValues(t, len(tc.want), count)
			}
		})
	}
}

func TestFiniteGlobalOrderCountAndProjection(t *testing.T) {
	f := finiteCatalog(t)
	spec := finiteRequest(t, celPredicate("true"))
	spec.Delivery.PageSize = 5
	spec.Order = []OrderTerm{orderPath("score", "desc", "first", "last"), orderPath("name", "asc", "last", "last")}
	spec.Projection = []Projection{{ID: "note", Path: memberPath("description")}}
	plan := f.plan(t, spec)
	body := func(score, note resourcev2.Value) map[string]resourcev2.Value {
		return map[string]resourcev2.Value{"score": score, "name": {Kind: "string", String: "equal"}, "description": note}
	}
	text := resourcev2.Value{Kind: "string", String: "project only this field"}
	null := resourcev2.Value{Kind: "null"}
	exact := resourcev2.Value{Kind: "int64", Int: "9007199254740993"}
	a := f.row(t, "b", body(exact, null))
	a.Reference.Incarnation = new("1")
	a.SourceRevision = new("revision:later")
	b := f.row(t, "b", body(exact, text))
	b.Reference.Incarnation = new("2")
	b.SourceRevision = new("revision:earlier")
	secondary := body(exact, text)
	secondary["name"] = resourcev2.Value{Kind: "string", String: "before equal"}
	records := []resourcev2.Record{
		f.row(t, "a", body(resourcev2.Value{Kind: "double", Double: 9007199254740992}, text)),
		b,
		f.row(t, "null", body(null, text)),
		f.row(t, "missing", map[string]resourcev2.Value{}),
		f.row(t, "z", body(resourcev2.Value{Kind: "uint64", Uint: "18446744073709551615"}, text)),
		a,
		f.row(t, "yy", secondary),
	}
	for range 2 {
		w := plan.NewWindow()
		for _, r := range records {
			require.NoError(t, addFinite(t, w, r))
		}
		ids, rows, count := finiteResult(t, w)
		require.Equal(t, []string{"missing", "z", "yy", "b:1", "b:2"}, ids)
		require.EqualValues(t, len(records), count)
		require.Equal(t, map[string]ProjectedValue{"note": {State: "absent"}}, rows[0].Values)
		require.Equal(t, map[string]ProjectedValue{"note": {State: "null"}}, rows[3].Values)
		require.Equal(t, map[string]ProjectedValue{"note": {State: "value", Value: &text}}, rows[4].Values)
		require.Equal(t, a.SourceRevision, rows[3].SourceRevision)
		slices.Reverse(records)
	}
}

func TestFiniteProjectionBudgetAppliesOnlyToFinalWinners(t *testing.T) {
	f := finiteCatalog(t)
	spec := finiteRequest(t, celPredicate("true"))
	spec.Delivery.PageSize = 1
	for i := range 5 {
		spec.Projection = append(spec.Projection, Projection{ID: fmt.Sprintf("note%d", i), Path: memberPath("description")})
	}
	plan := f.plan(t, spec)
	big := f.row(t, "z", map[string]resourcev2.Value{"description": {Kind: "string", String: strings.Repeat("x", 15<<10)}})
	small := f.row(t, "a", map[string]resourcev2.Value{"description": {Kind: "string", String: "small"}})

	for _, order := range [][]resourcev2.Record{{big, small}, {small, big}} {
		w := plan.NewWindow()
		for _, r := range order {
			require.NoError(t, addFinite(t, w, r))
		}
		ids, rows, count := finiteResult(t, w)
		require.Equal(t, []string{"a"}, ids)
		require.EqualValues(t, 2, count)
		require.Equal(t, "small", rows[0].Values["note4"].Value.String)
	}

	w := plan.NewWindow()
	require.NoError(t, addFinite(t, w, big))
	result, err := w.Result(t.Context())
	finiteErrorCode(t, "RESOURCE_LIMIT", err)
	require.Equal(t, FiniteWindowResult{}, result)
}

func TestFiniteOrderTimestampsByInstantAndRejectsMixedDomains(t *testing.T) {
	f := finiteCatalog(t)
	spec := finiteRequest(t, celPredicate("true"))
	spec.Delivery.PageSize = 1
	spec.Order = []OrderTerm{orderPath("created", "asc", "last", "last")}
	plan := f.plan(t, spec)
	late := f.row(t, "a", map[string]resourcev2.Value{"created": {Kind: "timestamp", Timestamp: "2026-01-02T03:04:00.000000001Z"}})
	early := f.row(t, "z", map[string]resourcev2.Value{"created": {Kind: "timestamp", Timestamp: "2026-01-02T03:04:00Z"}})
	w := plan.NewWindow()
	require.NoError(t, addFinite(t, w, late))
	require.NoError(t, addFinite(t, w, early))
	ids, _, count := finiteResult(t, w)
	require.Equal(t, []string{"z"}, ids)
	require.EqualValues(t, 2, count)

	w = plan.NewWindow()
	require.NoError(t, addFinite(t, w, early))
	other := f.row(t, "later", map[string]resourcev2.Value{"created": {Kind: "string", String: "2026-01-02T03:04:01Z"}})
	finiteErrorCode(t, "UNSUPPORTED", addFinite(t, w, other))
}

func TestFiniteTextMatchesLiteralAny(t *testing.T) {
	f := finiteCatalog(t)
	spec := finiteRequest(t, celPredicate("resource.enabled"))
	spec.Text = &TextConstraint{Term: "Café", Fields: []DocumentFieldPath{memberPath("name"), memberPath("description"), memberPath("name")}, Match: "substring", Case: "sensitive", Combine: "any"}
	w := f.plan(t, spec).NewWindow()
	for _, test := range []struct {
		id, name, note string
		enabled        bool
	}{
		{"first", "a Café", "other", true},
		{"second", "other", "b Café", true},
		{"case", "café", "other", true},
		{"normalization", "Cafe\u0301", "other", true},
		{"predicate", "Café", "other", false},
	} {
		r := f.row(t, test.id, map[string]resourcev2.Value{
			"name": {Kind: "string", String: test.name}, "description": {Kind: "string", String: test.note}, "enabled": {Kind: "bool", Bool: test.enabled},
		})
		require.NoError(t, addFinite(t, w, r))
	}
	ids, _, count := finiteResult(t, w)
	require.Equal(t, []string{"first", "second"}, ids)
	require.EqualValues(t, 2, count)
}

func TestFiniteNativeNumericAndDynamicResultErrors(t *testing.T) {
	f := finiteCatalog(t)
	spec := finiteRequest(t, celPredicate(`resource.score in [9007199254740992.0] && resource.signed > 9007199254740991.0`))
	w := f.plan(t, spec).NewWindow()
	for _, number := range []string{"9007199254740993", "9007199254740992"} {
		value := resourcev2.Value{Kind: "int64", Int: number}
		require.NoError(t, addFinite(t, w, f.row(t, number, map[string]resourcev2.Value{"score": value, "signed": value})))
	}
	ids, _, _ := finiteResult(t, w)
	require.Equal(t, []string{"9007199254740992"}, ids)
	for _, tc := range []struct {
		source string
		body   map[string]resourcev2.Value
	}{
		{"resource.description", map[string]resourcev2.Value{"description": {Kind: "null"}}},
		{"resource.description == null", map[string]resourcev2.Value{}},
	} {
		failing := f.plan(t, finiteRequest(t, celPredicate(tc.source))).NewWindow()
		finiteErrorCode(t, "INVALID_REQUEST", addFinite(t, failing, f.row(t, "bad", tc.body)))
		result, err := failing.Result(t.Context())
		finiteErrorCode(t, "INVALID_REQUEST", err)
		require.Equal(t, FiniteWindowResult{}, result)
	}
}

func TestFiniteFacetMatchesCheckedCELNumericEquality(t *testing.T) {
	f := finiteCatalog(t)
	spec := finiteRequest(t, celPredicate("true"))
	spec.Delivery.PageSize = 2
	spec.Order = []OrderTerm{orderPath("score", "desc", "last", "last")}
	exact := resourcev2.Value{Kind: "int64", Int: "9007199254740993"}
	equalUint := resourcev2.Value{Kind: "uint64", Uint: exact.Int}
	rounded := resourcev2.Value{Kind: "double", Double: 9007199254740992}
	largest := resourcev2.Value{Kind: "uint64", Uint: "18446744073709551615"}
	zero := resourcev2.Value{Kind: "int64", Int: "0"}
	spec.Facet = &Facet{ID: "score", Path: memberPath("score"), Selected: []resourcev2.Value{equalUint, largest, zero}}
	records := []resourcev2.Value{rounded, exact, equalUint, largest, {Kind: "double", Double: 0x1p64}, {Kind: "double", Double: 0}}
	run := func(spec QuerySpec) FiniteWindowResult {
		t.Helper()
		w := f.plan(t, spec).NewWindow()
		for i, value := range records {
			row := f.row(t, fmt.Sprintf("row-%d", i), map[string]resourcev2.Value{"score": value})
			require.NoError(t, addFinite(t, w, row))
		}
		result, err := w.Result(t.Context())
		require.NoError(t, err)
		return result
	}
	grouped := run(spec)
	require.Equal(t, &FiniteFacetResult{
		ID: "score",
		Buckets: []FiniteFacetBucket{
			{Value: zero, Count: "1"}, {Value: exact, Count: "2"},
			{Value: rounded, Count: "1"}, {Value: largest, Count: "1"},
		},
		MissingCount: "0", NullCount: "0", OtherCount: "1",
	}, grouped.Facet)
	require.EqualValues(t, 4, grouped.Count)
	require.Len(t, grouped.Rows, 2)
	spec.Facet = nil
	spec.Predicate = celPredicate("resource.score == 9007199254740993u || resource.score == 18446744073709551615u || resource.score == 0")
	equivalent := run(spec)
	require.Equal(t, equivalent.Count, grouped.Count)
	require.Equal(t, equivalent.Rows, grouped.Rows)
}

func TestFiniteCompileRefusesUnsupportedBeforeScan(t *testing.T) {
	f := finiteCatalog(t)
	for _, tc := range []struct {
		name, code string
		change     func(*QuerySpec)
	}{
		{"follow", "UNSUPPORTED", func(q *QuerySpec) { q.Delivery.Mode = "follow" }},
		{"after", "UNSUPPORTED", func(q *QuerySpec) { q.Delivery.After = new("cursor") }},
		{"union targets", "UNSUPPORTED", func(q *QuerySpec) {
			other := q.Targets[0]
			other.TargetID = "other"
			q.Targets = append(q.Targets, other)
		}},
		{"partial", "UNSUPPORTED", func(q *QuerySpec) { q.Delivery.AllowPartial = new(true) }},
		{"unproven empty text", "UNSUPPORTED", func(q *QuerySpec) {
			q.Text = &TextConstraint{Fields: []DocumentFieldPath{memberPath("enabled")}, Match: "substring", Case: "sensitive", Combine: "any"}
		}},
		{"raw projection", "UNSUPPORTED", func(q *QuerySpec) { q.Projection = []Projection{{ID: "root", Path: memberPath()}} }},
		{"list order", "UNSUPPORTED", func(q *QuerySpec) { q.Order = []OrderTerm{orderPath("entries", "asc", "first", "first")} }},
		{"static nonboolean", "INVALID_REQUEST", func(q *QuerySpec) { q.Predicate = celPredicate("resource.name") }},
		{"unknown field", "INVALID_REQUEST", func(q *QuerySpec) { q.Predicate = celPredicate("has(resource.unlisted)") }},
		{"reserved shadow", "INVALID_REQUEST", func(q *QuerySpec) { q.Predicate = celPredicate("[true].exists(resource, resource)") }},
		{"expanded AST nodes", "RESOURCE_LIMIT", func(q *QuerySpec) {
			q.Predicate = celPredicate("[" + strings.Repeat("0,", 4096) + "0].exists(i, i == 1)")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := finiteRequest(t, celPredicate("false"))
			tc.change(&spec)
			_, err := CompileFinite(t.Context(), spec, "catalog", f.entry, f.schema)
			finiteErrorCode(t, tc.code, err)
		})
	}
	spec := finiteRequest(t, celPredicate("false"))
	_, err := CompileFinite(t.Context(), spec, "catalog", f.entry, nil)
	finiteErrorCode(t, "UNSUPPORTED", err)
	reduced := *f.schema
	reduced.Unvalidated = []resourcecatalog.Constraint{{Keyword: "fixture"}}
	_, err = CompileFinite(t.Context(), spec, "catalog", f.entry, &reduced)
	finiteErrorCode(t, "UNSUPPORTED", err)
}

func TestFiniteCountsLiftedBuilderLiteralsWithPublicBindings(t *testing.T) {
	f := finiteCatalog(t)
	p := builderPredicate(`{"kind":"value","path":{"root":"resource","segments":[{"kind":"member","name":"signed"}]},"op":"equal","operand":{"kind":"literal","type":{"kind":"int64"},"value":{"kind":"int64","value":"1"}}}`)
	spec := finiteRequest(t, p)
	for i := range 128 {
		name := fmt.Sprintf("p%d", i)
		spec.Declarations[name] = BindingType{Kind: "bool"}
		spec.Bindings[name] = resourcev2.Value{Kind: "bool", Bool: true}
	}
	data, err := json.Marshal(spec)
	require.NoError(t, err)
	decoded, err := Decode(data)
	require.NoError(t, err)
	_, err = CompileFinite(t.Context(), decoded, "catalog", f.entry, f.schema)
	finiteErrorCode(t, "RESOURCE_LIMIT", err)

	delete(decoded.Bindings, "p127")
	delete(decoded.Declarations, "p127")
	w := f.plan(t, decoded).NewWindow()
	r := f.row(t, "match", map[string]resourcev2.Value{"signed": {Kind: "int64", Int: "1"}})
	require.NoError(t, addFinite(t, w, r))
	ids, _, _ := finiteResult(t, w)
	require.Equal(t, []string{"match"}, ids)
}

func TestFiniteRegexAdmissionBeforeNativePlanning(t *testing.T) {
	f := finiteCatalog(t)
	for _, tc := range []struct{ name, source, code string }{
		{"dynamic member", `resource.name.matches(resource.description)`, "UNSUPPORTED"},
		{"dynamic global", `matches(resource.name, resource.description)`, "UNSUPPORTED"},
		{"expanded repetition", `false && resource.name.matches("(?:abcdefgh){200}")`, "RESOURCE_LIMIT"},
		{"aggregate plan", strings.Repeat(`resource.name.matches("a{40}") || `, 20) + `false`, "RESOURCE_LIMIT"},
		{"malformed literal", `resource.name.matches("(")`, "INVALID_REQUEST"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := finiteRequest(t, celPredicate(tc.source))
			_, err := CompileFinite(t.Context(), spec, "catalog", f.entry, f.schema)
			finiteErrorCode(t, tc.code, err)
		})
	}

	spec := finiteRequest(t, celPredicate(`matches(resource.name, "^a{2}$") && resource.name.matches("a+")`))
	w := f.plan(t, spec).NewWindow()
	for _, name := range []string{"aa", "ab"} {
		r := f.row(t, name, map[string]resourcev2.Value{"name": {Kind: "string", String: name}})
		require.NoError(t, addFinite(t, w, r))
	}
	ids, _, _ := finiteResult(t, w)
	require.Equal(t, []string{"aa"}, ids)
}

func TestFiniteRequestWireNodeLimit(t *testing.T) {
	// With this explicit scope, the envelope contributes 29 JSON values.
	values := make([]string, 4096-29+1)
	for i := range values {
		values[i] = fmt.Sprintf("region-%04d", i)
	}
	values[0] = strings.Repeat(`"[{:,}]\`, 100)
	for _, n := range []int{len(values) - 1, len(values)} {
		q := finiteRequest(t, celPredicate("true"))
		q.Targets[0].Scope = resourcev2.QueryScope{{Dimension: "region", Match: "oneOf", Values: new(values[:n])}}
		data, err := json.Marshal(q)
		require.NoError(t, err)
		_, err = Decode(data)
		if n < len(values) {
			require.NoError(t, err)
		} else {
			finiteErrorCode(t, "RESOURCE_LIMIT", err)
		}
	}
}

func TestFiniteCumulativeCostAndCancellation(t *testing.T) {
	f := finiteCatalog(t)
	values := make([]resourcev2.Value, 64)
	for i := range values {
		values[i] = resourcev2.Value{Kind: "int64", Int: "1"}
	}
	r := f.row(t, "filtered", map[string]resourcev2.Value{"scores": {Kind: "list", List: values}})
	w := f.plan(t, finiteRequest(t, celPredicate(`!resource.scores.all(n, n >= 0)`))).NewWindow()
	require.NoError(t, addFinite(t, w, r))
	var err error
	for range 1024 {
		if err = addFinite(t, w, r); err != nil {
			break
		}
	}
	finiteErrorCode(t, "RESOURCE_LIMIT", err)
	result, err := w.Result(t.Context())
	finiteErrorCode(t, "RESOURCE_LIMIT", err)
	require.Equal(t, FiniteWindowResult{}, result)

	w = f.plan(t, finiteRequest(t, celPredicate(`resource.scores.all(a, resource.scores.all(b, resource.scores.all(c, a+b+c > 0)))`))).NewWindow()
	finiteErrorCode(t, "RESOURCE_LIMIT", addFinite(t, w, r))

	spec := finiteRequest(t, celPredicate("true"))
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = CompileFinite(cancelled, spec, "catalog", f.entry, f.schema)
	finiteErrorCode(t, "CANCELLED", err)
	w = f.plan(t, spec).NewWindow()
	require.NoError(t, addFinite(t, w, r))
	deadline, cancelDeadline := context.WithDeadline(t.Context(), time.Unix(0, 0))
	defer cancelDeadline()
	result, err = w.Result(deadline)
	finiteErrorCode(t, "TIMEOUT", err)
	require.Equal(t, FiniteWindowResult{}, result)
}
