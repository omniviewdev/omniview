package resourcecatalog

import (
	"context"
	"reflect"
	"strconv"
	"strings"
	"testing"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const canary = "CANARY-9f1c"

func schemaOf(t testing.TB, document string) *Schema {
	t.Helper()
	schema, err := resolveDocument(t, d2020, document, "")
	if err != nil {
		t.Fatalf("resolve: %v\n%s", err, document)
	}
	return schema
}

// resolveDocument is the schema of a document, or why the catalog refuses it.
func resolveDocument(t testing.TB, dialect, document, root string) (*Schema, error) {
	t.Helper()
	if root != "" {
		root = "#" + root
	}
	c := NewCatalog(DefaultPolicy())
	s := c.Observe(key("a"), catalogOf("c1", typeOf("widgets", "r0")))
	e, err := s.Entry("widgets", "r0")
	if err != nil {
		t.Fatal(err)
	}
	result, err := e.Resolve(context.Background(), bindingFor("widgets", inlineBinding(dialect, document, root)), nil)
	if err != nil {
		return nil, err
	}
	return result.Schema, nil
}

func text(s string) resourcev2.Value { return resourcev2.Value{Kind: "string", String: s} }

func object(members map[string]resourcev2.Value) resourcev2.Value {
	return resourcev2.Value{Kind: "map", Map: members}
}

func list(items ...resourcev2.Value) resourcev2.Value {
	return resourcev2.Value{Kind: "list", List: items}
}

// holds reports whether the canary is anywhere in a value.
func holds(v resourcev2.Value) bool {
	if strings.Contains(v.String, canary) {
		return true
	}
	for _, item := range v.List {
		if holds(item) {
			return true
		}
	}
	for name, member := range v.Map {
		if strings.Contains(name, canary) || holds(member) {
			return true
		}
	}
	return false
}

func withheld(t *testing.T, document string, value resourcev2.Value) resourcev2.Value {
	t.Helper()
	out, ok := Withhold(value, schemaOf(t, document).Sensitive(context.Background()))
	if !ok {
		t.Fatalf("the places cannot be listed: %s", document)
	}
	return out
}

func TestASensitiveValueIsNotInTheCopy(t *testing.T) {
	marks := map[string]string{
		"writeOnly": `"writeOnly":true`, "x-sensitive": `"x-sensitive":true`,
		"password": `"format":"password"`, "binary": `"format":"binary"`, "byte": `"format":"byte"`,
	}
	for name, mark := range marks {
		secret := `{"type":"string",` + mark + `}`
		holder := `{"type":"object","properties":{"code":` + secret + `,"plain":{"type":"string"}}}`
		shapes := map[string]struct {
			schema string
			value  func(resourcev2.Value) resourcev2.Value
		}{
			"ref":   {`{"$ref":"#/$defs/o"}`, func(v resourcev2.Value) resourcev2.Value { return v }},
			"allOf": {`{"allOf":[{"$ref":"#/$defs/o"}]}`, func(v resourcev2.Value) resourcev2.Value { return v }},
			"anyOf": {`{"anyOf":[{"type":"string"},{"$ref":"#/$defs/o"}]}`, func(v resourcev2.Value) resourcev2.Value { return v }},
			"list":  {`{"type":"array","items":{"$ref":"#/$defs/o"}}`, func(v resourcev2.Value) resourcev2.Value { return list(v, v) }},
			"map": {`{"type":"object","additionalProperties":{"$ref":"#/$defs/o"}}`, func(v resourcev2.Value) resourcev2.Value {
				return object(map[string]resourcev2.Value{"unnamed": v})
			}},
		}
		for shape, row := range shapes {
			document := `{"type":"object","properties":{"spec":` + row.schema + `},"$defs":{"o":` + holder + `}}`
			in := object(map[string]resourcev2.Value{"spec": row.value(object(map[string]resourcev2.Value{
				"code": text(canary), "plain": text("seen"),
			}))})
			out := withheld(t, document, in)
			if holds(out) {
				t.Errorf("%s through %s: the value is in the copy", name, shape)
			}
			if !holds(in) {
				t.Errorf("%s through %s: the input was changed", name, shape)
			}
			want := object(map[string]resourcev2.Value{"spec": row.value(object(map[string]resourcev2.Value{
				"code": text(Withheld), "plain": text("seen"),
			}))})
			if !reflect.DeepEqual(out, want) {
				t.Errorf("%s through %s: %+v", name, shape, out)
			}
		}
	}
}

// What is at a marked place is replaced, whatever it was.
func TestAMarkedPlaceHoldsTheMarkerWhateverItWas(t *testing.T) {
	document := `{"type":"object","properties":{"code":{"x-sensitive":true},"named":{"type":"string"}},
		"additionalProperties":{"format":"password"}}`
	for _, value := range []resourcev2.Value{
		text(canary), {Kind: "int", Int: "7"}, {Kind: "bool", Bool: true}, {Kind: "null"},
		object(map[string]resourcev2.Value{"a": text(canary)}), list(text(canary)),
	} {
		out := withheld(t, document, object(map[string]resourcev2.Value{"code": value, "other": value, "named": text("seen")}))
		want := object(map[string]resourcev2.Value{"code": text(Withheld), "other": text(Withheld), "named": text("seen")})
		if !reflect.DeepEqual(out, want) {
			t.Errorf("%s: %+v", value.Kind, out)
		}
	}
}

func TestPlacesThatCannotBeListedGiveNoCopy(t *testing.T) {
	defs := []string{`"d0":{"type":"string","format":"password"}`}
	for i := 1; i <= maxWriteOnlyDepth+1; i++ {
		defs = append(defs, `"d`+strconv.Itoa(i)+`":{"type":"object","properties":{"a":{"$ref":"#/$defs/d`+strconv.Itoa(i-1)+`"}}}`)
	}
	deep := `{"$ref":"#/$defs/d` + strconv.Itoa(maxWriteOnlyDepth+1) + `","$defs":{` + strings.Join(defs, ",") + `}}`
	var wide []string
	for i := range maxWriteOnlyPaths + 1 {
		wide = append(wide, `"p`+strconv.Itoa(i)+`":{"x-sensitive":true}`)
	}
	for name, document := range map[string]string{
		"an external reference": `{"type":"object","properties":{"spec":{"$ref":"https://example.test/s.json"}}}`,
		"recursion": `{"$ref":"#/$defs/n","$defs":{"n":{"type":"object","properties":{
			"next":{"$ref":"#/$defs/n"},"code":{"format":"password"}}}}}`,
		"too deep":            deep,
		"too many places":     `{"type":"object","properties":{` + strings.Join(wide, ",") + `}}`,
		"a marked root":       `{"type":"object","x-sensitive":true}`,
		"an unmodelled scope": `{"type":"object","if":{"properties":{"code":{"format":"password"}}}}`,
	} {
		places := schemaOf(t, document).Sensitive(context.Background())
		out, ok := Withhold(object(map[string]resourcev2.Value{"code": text(canary)}), places)
		if ok || !reflect.DeepEqual(out, resourcev2.Value{}) {
			t.Errorf("%s: %+v, %v", name, out, ok)
		}
	}
}

// A value with nothing marked in it is the value itself, and costs nothing.
func TestAValueWithNoMarkIsNotCopied(t *testing.T) {
	in := object(map[string]resourcev2.Value{"a": list(text("x"), text("y"))})
	places := schemaOf(t, `{"type":"object"}`).Sensitive(context.Background())
	if places.Everything || len(places.Paths) != 0 {
		t.Fatalf("places = %+v", places)
	}
	if n := testing.AllocsPerRun(10, func() { Withhold(in, places) }); n != 0 {
		t.Fatalf("%v allocations", n)
	}
	out, ok := Withhold(in, places)
	if !ok || reflect.ValueOf(out.Map).UnsafePointer() != reflect.ValueOf(in.Map).UnsafePointer() {
		t.Fatal("copied")
	}
	// Beside a marked place, what holds none is shared too.
	marked := schemaOf(t, `{"type":"object","properties":{"code":{"format":"password"}}}`).Sensitive(context.Background())
	in = object(map[string]resourcev2.Value{"code": text(canary), "a": list(text("x"))})
	out, ok = Withhold(in, marked)
	if !ok || holds(out) || &out.Map["a"].List[0] != &in.Map["a"].List[0] {
		t.Fatalf("out = %+v", out)
	}
}

// shape makes a schema and a value it describes from a run of bytes: the value holds the canary wherever the schema
// marks it, and nowhere else.
type shape struct {
	data []byte
	defs []string
	// refs is where the definitions of the dialect are.
	refs string
}

func (s *shape) next() byte {
	if len(s.data) == 0 {
		return 0
	}
	b := s.data[0]
	s.data = s.data[1:]
	return b
}

func (s *shape) node(depth int, marked bool) (string, resourcev2.Value) {
	b := s.next()
	mark := ""
	if b&0x80 != 0 {
		marks := []string{`"writeOnly":true,`, `"x-sensitive":true,`, `"format":"password",`, `"format":"byte",`}
		mark, marked = marks[b>>4&3], true
	}
	leaf := text("plain")
	if marked {
		leaf = text(canary)
	}
	if depth > 4 {
		return `{` + mark + `"title":"t"}`, leaf
	}
	switch b & 7 {
	case 1:
		a, x := s.node(depth+1, marked)
		c, y := s.node(depth+1, marked)
		return `{` + mark + `"type":"object","properties":{"a":` + a + `,"b":` + c + `}}`,
			object(map[string]resourcev2.Value{"a": x, "b": y})
	case 2:
		item, v := s.node(depth+1, marked)
		return `{` + mark + `"type":"array","items":` + item + `}`, list(v, v)
	case 3:
		member, v := s.node(depth+1, marked)
		return `{` + mark + `"type":"object","additionalProperties":` + member + `}`,
			object(map[string]resourcev2.Value{"k": v, "l": v})
	case 4:
		branch, v := s.node(depth+1, marked)
		group := []string{"allOf", "anyOf", "oneOf"}[b>>3&1+b>>5&1]
		return `{` + mark + `"` + group + `":[` + branch + `]}`, v
	case 5:
		target, v := s.node(depth+1, marked)
		name := "d" + strconv.Itoa(len(s.defs))
		s.defs = append(s.defs, `"`+name+`":`+target)
		return `{` + mark + `"$ref":"` + s.refs + name + `"}`, v
	case 6:
		// Members named beside a reference, which some dialects read for nothing but their marks.
		name := "d" + strconv.Itoa(len(s.defs))
		s.defs = append(s.defs, `"`+name+`":{"type":"object"}`)
		member, v := s.node(depth+1, marked)
		return `{` + mark + `"$ref":"` + s.refs + name + `","properties":{"beside":` + member + `}}`,
			object(map[string]resourcev2.Value{"beside": v})
	default:
		return `{` + mark + `"title":"t"}`, leaf
	}
}

func FuzzWithhold(f *testing.F) {
	for _, seed := range [][]byte{{1, 0x80, 0}, {2, 0x93}, {3, 0xa0}, {4, 5, 0xb1, 0x80}, {0x81}, {5, 3, 2, 1, 0xf0}, {6, 0x91}, {'&', '%', 0xe5}} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, dialect := range []string{d2020, draft07, oas30} {
			s := &shape{data: data, refs: map[string]string{
				d2020: "#/$defs/", draft07: "#/definitions/", oas30: "#/components/schemas/",
			}[dialect]}
			root, value := s.node(0, false)
			body := `{"type":"object","properties":{"root":` + root + `}}`
			var document, at string
			switch dialect {
			case oas30:
				s.defs = append(s.defs, `"Root":`+body)
				document, at = `{"components":{"schemas":{`+strings.Join(s.defs, ",")+`}}}`, "/components/schemas/Root"
			default:
				container := strings.TrimSuffix(strings.TrimPrefix(s.refs, "#/"), "/")
				document = strings.TrimSuffix(body, "}") + `,"` + container + `":{` + strings.Join(s.defs, ",") + `}}`
			}
			in := object(map[string]resourcev2.Value{"root": value})
			before := deepCopy(in)
			schema, err := resolveDocument(t, dialect, document, at)
			if err != nil {
				// A schema past the catalog's limits gives no body at all.
				continue
			}
			out, ok := Withhold(in, schema.Sensitive(context.Background()))
			if ok && holds(out) {
				t.Fatalf("a marked value is in the copy\n%s\n%+v", document, out)
			}
			if !reflect.DeepEqual(in, before) {
				t.Fatalf("the input was changed\n%s", document)
			}
		}
	})
}

func deepCopy(v resourcev2.Value) resourcev2.Value {
	if v.List != nil {
		items := make([]resourcev2.Value, len(v.List))
		for i := range v.List {
			items[i] = deepCopy(v.List[i])
		}
		v.List = items
	}
	if v.Map != nil {
		members := make(map[string]resourcev2.Value, len(v.Map))
		for name, member := range v.Map {
			members[name] = deepCopy(member)
		}
		v.Map = members
	}
	return v
}
