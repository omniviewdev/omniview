package views_test

import (
	"encoding/json"
	"flag"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/view"
)

// document.json is every word of the view file format that this build reads: what the contract index takes as the items
// of host/view-document@1. `go test ./backend/pkg/views -run Document -update` writes it from the SDK that the host is
// built with; then run `pnpm --filter @omniviewdev/runtime run contract:update`.
var update = flag.Bool( //nolint:gochecknoglobals // A flag of the test binary.
	"update", false, "write document.json")

type document struct {
	Items    []string `json:"items"`
	Required []string `json:"required"`
}

// object is a value of the schema that is an object.
func object(t *testing.T, value any) map[string]any {
	t.Helper()
	out, ok := value.(map[string]any)
	require.True(t, ok, "%v", value)
	return out
}

// text is a value of the schema that is a string.
func text(t *testing.T, value any) string {
	t.Helper()
	out, ok := value.(string)
	require.True(t, ok, "%v", value)
	return out
}

// words walks the SDK's JSON Schema: a key for each member, for each word that a member takes and for each bound of a
// list. A section is named by its kind.
func words(t *testing.T, root, node map[string]any, at string, doc *document) {
	t.Helper()
	if ref, ok := node["$ref"].(string); ok {
		words(t, root, object(t, object(t, root["$defs"])[strings.TrimPrefix(ref, "#/$defs/")]), at, doc)
		return
	}
	if word, ok := node["const"].(string); ok {
		doc.Items = append(doc.Items, "key:"+at+"="+word)
	}
	if list, ok := node["enum"].([]any); ok {
		for _, word := range list {
			doc.Items = append(doc.Items, "key:"+at+"="+text(t, word))
		}
	}
	for bound, name := range map[string]string{"maxItems": "items", "maxProperties": "words", "maxLength": "length"} {
		if most, ok := node[bound].(float64); ok {
			doc.Items = append(doc.Items, "key:limit."+at+"."+name+"="+strconv.Itoa(int(most)))
		}
	}
	required, _ := node["required"].([]any)
	properties, _ := node["properties"].(map[string]any)
	for name, child := range properties {
		path := strings.TrimPrefix(at+"."+name, ".")
		doc.Items = append(doc.Items, "key:"+path)
		if slices.Contains(required, any(name)) {
			doc.Required = append(doc.Required, "key:"+path)
		}
		words(t, root, object(t, child), path, doc)
	}
	if items, ok := node["items"].(map[string]any); ok {
		words(t, root, items, at+"[]", doc)
	}
	if other, ok := node["additionalProperties"].(map[string]any); ok {
		words(t, root, other, at+"{}", doc)
	}
	branches, _ := node["oneOf"].([]any)
	for _, branch := range branches {
		section := object(t, branch)
		kind := strings.TrimSuffix(strings.TrimPrefix(text(t, section["$ref"]), "#/$defs/"), "Section")
		words(t, root, section, strings.TrimSuffix(at, "[]")+"["+kind+"]", doc)
	}
}

func current(t *testing.T) document {
	t.Helper()
	raw, err := view.Schema()
	require.NoError(t, err)
	var schema map[string]any
	require.NoError(t, json.Unmarshal(raw, &schema))
	var doc document
	words(t, schema, schema, "", &doc)
	// What the schema cannot say: the rules of a value, of a path and of a file, and the limits that a reader holds.
	doc.Items = append(doc.Items,
		"key:cell=none",
		"key:unit-of.number=optional", "key:unit-of.quantity=required", "key:unit-of.duration=seconds",
		"key:value.amount", "key:value.duration=go", "key:value.duration=iso8601", "key:value.bool=text",
		"key:value.time=rfc3339",
		"key:path=rfc6901", "key:path.escape=~0", "key:path.escape=~1", "key:path.digit-keys",
	)
	for name, most := range map[string]int{
		"file.bytes": view.MaxFileBytes, "plugin.bytes": view.MaxSetBytes, "plugin.files": view.MaxViews,
		"plugin.views-of-a-type": 1, "name.words": view.MaxTitleWords, "id.bytes": view.MaxIDBytes,
		"type.bytes": view.MaxTypeBytes, "representation.bytes": view.MaxTypeBytes,
		"path.keys": resourcev2.MaxFieldPathSegments, "path.key-bytes": resourcev2.MaxFieldPathSegmentBytes,
		"status-word.bytes": resourcev2.MaxStatusWordBytes,
	} {
		doc.Items = append(doc.Items, "key:limit."+name+"="+strconv.Itoa(most))
	}
	slices.Sort(doc.Items)
	slices.Sort(doc.Required)
	doc.Items = slices.Compact(doc.Items)
	doc.Required = slices.Compact(doc.Required)
	return doc
}

// bound splits a limit into its name and its number.
func bound(item string) (string, int, bool) {
	name, text, found := strings.Cut(item, "=")
	most, err := strconv.Atoi(text)
	return name, most, found && err == nil && strings.HasPrefix(name, "key:limit.")
}

// A raised limit is a new item, and the old one stays: a plugin that was built for it still fits.
func TestDocumentHoldsEveryWordOfTheFormat(t *testing.T) {
	want := current(t)
	raw, err := os.ReadFile("document.json")
	if !*update {
		require.NoError(t, err)
	}
	var have document
	if err == nil {
		require.NoError(t, json.Unmarshal(raw, &have))
	}
	limits := make(map[string]int)
	for _, item := range want.Items {
		if name, most, ok := bound(item); ok {
			limits[name] = most
		}
	}
	var former []string
	for _, item := range have.Items {
		if name, most, ok := bound(item); ok && most < limits[name] {
			former = append(former, item)
		}
	}
	want.Items = append(want.Items, former...)
	slices.Sort(want.Items)
	want.Items = slices.Compact(want.Items)
	if *update {
		out, marshalErr := json.MarshalIndent(want, "", "  ")
		require.NoError(t, marshalErr)
		require.NoError(t, os.WriteFile("document.json", append(out, '\n'), 0o644))
		return
	}
	require.Equal(t, want, have, "run this test with -update, then contract:update")
}
