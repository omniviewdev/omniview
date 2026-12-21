package themepack

import (
	json "encoding/json/v2"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/theme"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

// A plugin with no process and no UI is data-only (config.PluginMeta.IsDataOnly). A theme bundle is
// the narrower shape whose theme files are read and extracted under strict member rules. Themes
// beside check packs is data-only and is not a theme bundle, so its check packs are never refused
// as unknown theme members.
func TestAThemeBundleIsNarrowerThanADataOnlyPlugin(t *testing.T) {
	for _, shape := range []struct {
		capabilities         []string
		dataOnly, themeFiles bool
	}{
		{[]string{"themes"}, true, true},
		{[]string{"themes", "visuals"}, true, true},
		{[]string{"themes", "checks"}, true, false},
		{[]string{"visuals"}, true, false},
		{[]string{"checks"}, true, false},
		{[]string{"themes", "ui"}, false, false},
		{[]string{"resource"}, false, false},
		{nil, false, false},
	} {
		meta := config.PluginMeta{ID: "acme", Capabilities: shape.capabilities}
		require.Equal(t, shape.dataOnly, meta.IsDataOnly(), "IsDataOnly %v", shape.capabilities)
		require.Equal(t, shape.themeFiles, IsThemeBundle(meta), "IsThemeBundle %v", shape.capabilities)
	}
}

const (
	familyPath       = "themes/arctic.theme.json"
	validDeclaration = "id: arctic\ncapabilities: [themes]\nthemes:\n  families: [" + familyPath + "]\n"
	validFamily      = `{"schema":"omniview.theme/v1","contract":3,"id":"arctic","name":"Arctic","variants":[{"id":"night","name":"Night","scheme":"dark","extends":"builtin:void","colors":{"accent":"#81A1C1"}}]}`

	maxPaletteEntries    = 256
	maxFamilyEntries     = 2048
	maxDescriptionLength = 500
	maxAuthorNameLength  = 120
)

func TestValidateThemeFamily(t *testing.T) {
	meta := testThemeMetadata("a+@ b%", familyPath)
	for name, family := range map[string]string{
		"duplicate member":   strings.Replace(validFamily, `"id":"arctic"`, `"id":"arctic","id":"arctic"`, 1),
		"misspelled case":    strings.Replace(validFamily, `"name":"Arctic"`, `"Name":"Arctic"`, 1),
		"unpaired surrogate": strings.Replace(validFamily, `"Night"`, `"\uD800"`, 1),
		"scheme mismatch":    strings.Replace(validFamily, `"scheme":"dark"`, `"scheme":"light"`, 1),
		"sibling base":       strings.Replace(validFamily, `"builtin:void"`, `"arctic/night"`, 1),
		"CSS value":          strings.Replace(validFamily, `"#81A1C1"`, `"red"`, 1),
		"unknown role":       strings.Replace(validFamily, `"accent"`, `"--ov-accent"`, 1),
		"flattened role":     strings.Replace(validFamily, `"accent"`, `"example.accent"`, 1),
		"null colors":        strings.Replace(validFamily, `{"accent":"#81A1C1"}`, `null`, 1),
		"retired contract":   strings.Replace(validFamily, `"contract":3`, `"contract":2`, 1),
		"retired purple":     strings.Replace(validFamily, `"accent"`, `"chart-purple"`, 1),
		"retired teal":       strings.Replace(validFamily, `"accent"`, `"chart-teal"`, 1),
		"oversize":           validFamily + strings.Repeat(" ", theme.MaxFileSize),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Validate(meta, func(string) ([]byte, error) { return []byte(family), nil })
			require.Error(t, err)
		})
	}
	pack, err := Validate(meta, func(string) ([]byte, error) { return []byte(validFamily), nil })
	require.NoError(t, err)
	require.Equal(t, []theme.Variant{{ID: "plugin:a%2B%40%20b%25/arctic/night", Name: "Night", Scheme: "dark", Base: "void", Colors: map[string]string{"accent": "#81A1C1"}}}, paintVariants(pack))
}

func TestValidateThemeFamilyResolvesPaletteBeforeInheritance(t *testing.T) {
	const family = `{
		"schema":"omniview.theme/v1","contract":3,"id":"arctic","name":"Arctic",
		"palette":{"ice":"#98765432"},
		"variants":[
			{"id":"leaf","name":"Leaf","scheme":"dark","extends":"variant:child","colors":{}},
			{"id":"child","name":"Child","scheme":"dark","extends":"variant:base","colors":{"data-purple":"{palette.ice}","data-cyan":"#ABCDEF","focus-ring":"#AABBCC"}},
			{"id":"base","name":"Base","scheme":"dark","extends":"builtin:void","colors":{"data-purple":"#123456","data-cyan":"#314159","fg":"#FEDCBA"}}
		]}`
	pack, err := validateFamily(family)
	require.NoError(t, err)
	child := map[string]string{
		"data-purple": "#98765432", "data-cyan": "#ABCDEF", "fg": "#FEDCBA", "focus-ring": "#AABBCC",
	}
	require.Equal(t, []theme.Variant{
		{ID: "plugin:arctic/arctic/leaf", Name: "Leaf", Scheme: "dark", Base: "void", Colors: child},
		{ID: "plugin:arctic/arctic/child", Name: "Child", Scheme: "dark", Base: "void", Colors: child},
		{ID: "plugin:arctic/arctic/base", Name: "Base", Scheme: "dark", Base: "void", Colors: map[string]string{
			"data-purple": "#123456", "data-cyan": "#314159", "fg": "#FEDCBA",
		}},
	}, paintVariants(pack))
}

func TestThemeFamilyKitVocabularyParity(t *testing.T) {
	schema := readKitFamilySchema(t)

	t.Run("current contract roles", func(t *testing.T) {
		for _, role := range kitColorRoles(t, schema) {
			require.True(t, theme.IsColorRole(role), "kit admits %q but the SDK does not", role)
		}
	})
	t.Run("built-in bases", func(t *testing.T) {
		checkKitBaseParity(t, schema)
	})
}

func readKitFamilySchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	data, err := os.ReadFile("../../packages/kit/schema/theme/v1.json")
	require.NoError(t, err)
	var schema jsonschema.Schema
	require.NoError(t, json.Unmarshal(data, &schema))
	return &schema
}

func kitColorRoles(t *testing.T, schema *jsonschema.Schema) []string {
	t.Helper()
	colors := schema.Defs["variant"].Properties["colors"]
	require.NotNil(t, colors)
	require.NotNil(t, colors.PropertyNames)
	require.NotEmpty(t, colors.PropertyNames.Enum)
	roles := make([]string, 0, len(colors.PropertyNames.Enum))
	for _, name := range colors.PropertyNames.Enum {
		roles = append(roles, schemaString(t, name))
	}
	return roles
}

func checkKitBaseParity(t *testing.T, schema *jsonschema.Schema) {
	t.Helper()
	variant := schema.Defs["variant"]
	require.NotNil(t, variant)
	expected := make(map[string]string)
	for _, branch := range variant.AnyOf {
		scheme := branch.Properties["scheme"]
		if scheme == nil {
			continue // The sibling branch has no built-in theme names.
		}
		extends := branch.Properties["extends"]
		require.NotNil(t, extends)
		require.NotNil(t, scheme.Const)
		name := schemaString(t, *scheme.Const)
		for _, value := range extends.Enum {
			id := strings.TrimPrefix(schemaString(t, value), "builtin:")
			expected[id] = name
		}
	}
	require.NotEmpty(t, expected)
	for _, id := range slices.Sorted(maps.Keys(expected)) {
		for _, scheme := range []string{"dark", "light"} {
			doc := strings.NewReplacer(`"builtin:void"`, fmt.Sprintf("%q", "builtin:"+id), `"dark"`, fmt.Sprintf("%q", scheme)).Replace(validFamily)
			_, err := validateFamily(doc)
			if expected[id] == scheme {
				require.NoError(t, err, "kit accepts %s on %s", id, scheme)
			} else {
				require.Error(t, err, "kit rejects %s on %s", id, scheme)
			}
		}
	}
}

func schemaString(t *testing.T, value any) string {
	t.Helper()
	text, ok := value.(string)
	require.True(t, ok, "expected a string in the kit schema, got %T", value)
	return text
}

func TestValidateThemeFamilyFlattensVariantsInDeclarationOrder(t *testing.T) {
	family := `{
		"$schema":"https://omniview.dev/schema/theme/v1.json",
		"schema":"omniview.theme/v1","contract":3,"id":"arctic","name":"Arctic",
		"palette":{"glacier":"#81A1C1","ice-2":"#98765432","spare":"#ABCDEF"},
		"variants":[
			{"id":"midnight","name":"Midnight","scheme":"dark","extends":"variant:dusk","colors":{"accent":"#123456"}},
			{"id":"base","name":"Base","scheme":"dark","extends":"builtin:void","colors":{"accent":"{palette.glacier}","fg":"#FEDCBA"}},
			{"id":"dusk","name":"Dusk","scheme":"dark","extends":"variant:base","colors":{"accent":"{palette.ice-2}","link":"#314159"}},
			{"id":"twilight","name":"Twilight","scheme":"dark","extends":"variant:dusk","colors":{}}
		]}`
	pack, err := validateFamily(family)
	require.NoError(t, err)
	require.Equal(t, []theme.Variant{
		{ID: "plugin:arctic/arctic/midnight", Name: "Midnight", Scheme: "dark", Base: "void", Colors: map[string]string{"accent": "#123456", "fg": "#FEDCBA", "link": "#314159"}},
		{ID: "plugin:arctic/arctic/base", Name: "Base", Scheme: "dark", Base: "void", Colors: map[string]string{"accent": "#81A1C1", "fg": "#FEDCBA"}},
		{ID: "plugin:arctic/arctic/dusk", Name: "Dusk", Scheme: "dark", Base: "void", Colors: map[string]string{"accent": "#98765432", "fg": "#FEDCBA", "link": "#314159"}},
		{ID: "plugin:arctic/arctic/twilight", Name: "Twilight", Scheme: "dark", Base: "void", Colors: map[string]string{"accent": "#98765432", "fg": "#FEDCBA", "link": "#314159"}},
	}, paintVariants(pack))

	variants := pack.Documents[0].Variants
	variants[0].Paint.Colors["fg"] = "#000000"
	delete(variants[3].Paint.Colors, "link")
	require.Equal(t, "#FEDCBA", variants[1].Paint.Colors["fg"])
	require.Equal(t, "#FEDCBA", variants[2].Paint.Colors["fg"])
	require.Equal(t, "#314159", variants[2].Paint.Colors["link"])
}

func TestValidateThemeFamilyInheritsPluginColorsByOwnerAndRole(t *testing.T) {
	const family = `{
		"schema":"omniview.theme/v1","contract":3,"id":"arctic","name":"Arctic",
		"palette":{"ice":"#98765432"},
		"variants":[
			{"id":"leaf","name":"Leaf","scheme":"dark","extends":"variant:child","colors":{}},
			{"id":"child","name":"Child","scheme":"dark","extends":"variant:base","colors":{"accent":"#FEDCBA"},
				"pluginColors":{"example":{"accent":"{palette.ice}","retrying":"#ABCDEF"}}},
			{"id":"base","name":"Base","scheme":"dark","extends":"builtin:void","colors":{"accent":"#123456"},
				"pluginColors":{"example":{"accent":"#334455","pending":"#8899AA"},"other":{"accent":"#6789AB"}}}
		]}`
	pack, err := validateFamily(family)
	require.NoError(t, err)
	child := map[string]string{
		"accent": "#FEDCBA", "example.accent": "#98765432", "example.retrying": "#ABCDEF",
		"example.pending": "#8899AA", "other.accent": "#6789AB",
	}
	require.Equal(t, []theme.Variant{
		{ID: "plugin:arctic/arctic/leaf", Name: "Leaf", Scheme: "dark", Base: "void", Colors: child},
		{ID: "plugin:arctic/arctic/child", Name: "Child", Scheme: "dark", Base: "void", Colors: child},
		{ID: "plugin:arctic/arctic/base", Name: "Base", Scheme: "dark", Base: "void", Colors: map[string]string{
			"accent": "#123456", "example.accent": "#334455", "example.pending": "#8899AA", "other.accent": "#6789AB",
		}},
	}, paintVariants(pack))
}

func TestValidateThemeFamilyRejectsInvalidPluginColors(t *testing.T) {
	for _, tc := range []struct{ name, pluginColors, problem string }{
		{"null field", `null`, "pluginColors must be an object"},
		{"null namespace", `{"example":null}`, `pluginColors owner "example" must be an object`},
		{"duplicate field", `{},"plugin\u0043olors":{}`, "duplicate"},
		{"duplicate namespace", `{"exam-ple":{},"exam\u002dple":{}}`, "duplicate"},
		{"duplicate role", `{"example":{"pending":"#123456","p\u0065nding":"#654321"}}`, "duplicate"},
		{"digit-led owner", `{"1example":{"pending":"#123456"}}`, "invalid plugin color owner"},
		{"dotted owner", `{"example.foo":{"pending":"#123456"}}`, "invalid plugin color owner"},
		{"underscore role", `{"example":{"pending_now":"#123456"}}`, "invalid plugin color role"},
		{"uppercase role", `{"example":{"Pending":"#123456"}}`, "invalid plugin color role"},
		{"overlong role", fmt.Sprintf(`{"example":{%q:"#123456"}}`, strings.Repeat("a", 65)), "invalid plugin color role"},
		{"null value", `{"example":{"pending":null}}`, `color role "example.pending" requires`},
		{"CSS value", `{"example":{"pending":"var(--ov-accent)"}}`, `color role "example.pending" requires`},
		{"padded reference", `{"example":{"pending":"{palette.ice}\n"}}`, `color role "example.pending" requires`},
		{"missing reference", `{"example":{"pending":"{palette.ice}"}}`, `color role "example.pending" references unknown palette key "ice"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			family := strings.Replace(validFamily, `"colors":`, `"pluginColors":`+tc.pluginColors+`,"colors":`, 1)
			_, err := validateFamily(family)
			require.ErrorContains(t, err, tc.problem)
		})
	}
}

func TestValidateThemeFamilyPluginColorsShareEntryBudget(t *testing.T) {
	const family = `{
		"schema":"omniview.theme/v1","contract":3,"id":"arctic","name":"Arctic",
		"palette":%s,
		"variants":[
			{"id":"child","name":"Child","scheme":"dark","extends":"variant:base","colors":{},"pluginColors":%s},
			{"id":"base","name":"Base","scheme":"dark","extends":"builtin:void","colors":{"accent":"#123456"},
				"pluginColors":{"example":%s}}
		]}`
	palette := make(map[string]string, maxPaletteEntries)
	for i := range maxPaletteEntries {
		palette[fmt.Sprintf("ink-%d", i)] = "#123456"
	}
	const roleCount = maxFamilyEntries - maxPaletteEntries - 1 // One built-in override.
	roles := make(map[string]string, roleCount)
	for i := range roleCount {
		roles[fmt.Sprintf("role-%d", i)] = "#654321"
	}
	paletteJSON, err := json.Marshal(palette)
	require.NoError(t, err)
	rolesJSON, err := json.Marshal(roles)
	require.NoError(t, err)

	pack, err := validateFamily(fmt.Sprintf(family, paletteJSON, `{}`, rolesJSON))
	require.NoError(t, err)
	require.Equal(t, "#654321", paintVariants(pack)[0].Colors["example.role-0"])

	// An explicit child override consumes an entry even if the key already exists in its parent.
	_, err = validateFamily(fmt.Sprintf(family, paletteJSON, `{"example":{"role-0":"#123456"}}`, rolesJSON))
	require.ErrorContains(t, err, "no more than 2048 palette and color entries")
}

func TestValidateThemeFamilyRejectsInvalidInheritance(t *testing.T) {
	variant := func(id, scheme, parent string) string {
		return fmt.Sprintf(`{"id":%q,"name":%q,"scheme":%q,"extends":%q,"colors":{}}`, id, id, scheme, parent)
	}
	root := variant("root", "dark", "builtin:void")
	child := variant("child", "dark", "variant:root")
	grandchild := variant("grandchild", "dark", "variant:child")
	deep := variant("deep", "dark", "variant:grandchild")
	for _, test := range []struct {
		name     string
		variants []string
		message  string
	}{
		{"cached depth", []string{root, child, grandchild, deep}, `variant "deep": inheritance exceeds 3 edges`},
		{"forward depth", []string{deep, grandchild, child, root}, `variant "deep": inheritance exceeds 3 edges`},
		{"missing parent", []string{child}, `variant "child": parent variant "root" does not exist in this family`},
		{"sibling scheme mismatch", []string{variant("child", "light", "variant:root"), root}, `variant "child": parent variant "root" must have the same scheme`},
		{"self cycle", []string{variant("loop", "dark", "variant:loop")}, `variant "loop": inheritance cycle`},
		{"indirect cycle", []string{child, variant("root", "dark", "variant:child")}, `variant "child": inheritance cycle`},
		{"duplicate variant", []string{root, root}, `duplicate theme variant ID "root"`},
	} {
		t.Run(test.name, func(t *testing.T) {
			family := `{"schema":"omniview.theme/v1","contract":3,"id":"arctic","name":"Arctic","variants":[` + strings.Join(test.variants, ",") + `]}`
			_, err := validateFamily(family)
			require.ErrorContains(t, err, "themes/arctic.theme.json: "+test.message)
		})
	}
}

func TestValidateThemeFamilyCompleteRootsAndMetadata(t *testing.T) {
	roles := kitColorRoles(t, readKitFamilySchema(t))
	for _, tc := range []struct{ scheme, base string }{{"dark", "void"}, {"light", "light"}} {
		t.Run(tc.scheme, func(t *testing.T) {
			colors := make(map[string]string, len(roles))
			for _, role := range roles {
				colors[role] = "#AABBCC"
			}
			colors["data-purple"] = "#112233"
			colors["accent"] = "{palette.ice}"
			encodeFamily := func() string {
				t.Helper()
				encoded, err := json.Marshal(colors)
				require.NoError(t, err)
				return fmt.Sprintf(`{
					"schema":"omniview.theme/v1","contract":3,"id":"arctic","name":"Arctic",
					"description":%q,"author":{"name":%q,"url":"https://example.com/author"},
					"palette":{"ice":"#98765432"},
					"variants":[
						{"id":"leaf","name":"Leaf","scheme":%q,"extends":"variant:reset"},
						{"id":"reset","name":"Reset","scheme":%q,"extends":"variant:inherited","presets":{"shape":"default"},"material":"any","contrast":"normal",
							"syntaxStyle":{"syntax-variable":"underline"}},
						{"id":"inherited","name":"Inherited","scheme":%q,"extends":"variant:root","presets":{},
							"syntaxStyle":{"syntax-comment":"normal"}},
						{"id":"root","name":"Root","scheme":%q,"colors":%s,"presets":{"shape":"round"},"material":"opaque-only","contrast":"high",
							"syntaxStyle":{"syntax-comment":"bold italic underline","syntax-variable":"italic"},
							"pluginColors":{"example":{"accent":"{palette.ice}"}}}
					]}`, strings.Repeat("雪", maxDescriptionLength), strings.Repeat("雪", maxAuthorNameLength),
					tc.scheme, tc.scheme, tc.scheme, tc.scheme, encoded)
			}
			family := encodeFamily()
			pack, err := validateFamily(family)
			require.NoError(t, err)
			variants := paintVariants(pack)
			require.Len(t, variants, 4)
			leaf, reset, inherited, root := variants[0], variants[1], variants[2], variants[3]

			require.Equal(t, tc.base, leaf.Base)
			require.True(t, leaf.NoBuiltinBase)
			require.True(t, root.NoBuiltinBase)
			require.Equal(t, family, string(pack.Documents[0].JSON))
			require.Equal(t, "opaque-only", pack.Documents[0].Variants[2].Material)
			require.Equal(t, "normal", pack.Documents[0].Variants[2].Contrast)
			require.Equal(t, "#112233", leaf.Colors["data-purple"])
			require.Equal(t, "#98765432", leaf.Colors["accent"])
			require.Equal(t, "#98765432", leaf.Colors["example.accent"])

			require.Equal(t, "high", root.Contrast)
			require.Empty(t, inherited.Contrast)
			require.Equal(t, "normal", reset.Contrast)
			require.Empty(t, leaf.Contrast)
			require.Equal(t, "round", inherited.Shape)
			require.Equal(t, "opaque-only", inherited.Material)
			require.Equal(t, "default", leaf.Shape)
			require.Equal(t, "any", leaf.Material)
			require.Equal(t, map[string]string{"syntax-comment": "normal", "syntax-variable": "italic"}, inherited.SyntaxStyle)
			require.Equal(t, map[string]string{"syntax-comment": "normal", "syntax-variable": "underline"}, leaf.SyntaxStyle)
			leaf.SyntaxStyle["syntax-comment"] = "bold"
			require.Equal(t, "normal", reset.SyntaxStyle["syntax-comment"])
			require.Equal(t, "bold italic underline", root.SyntaxStyle["syntax-comment"])

			tooDeep := fmt.Sprintf(`"variants":[{"id":"too-deep","name":"Too Deep","scheme":%q,"extends":"variant:leaf"},`, tc.scheme)
			_, err = validateFamily(strings.Replace(family, `"variants":[`, tooDeep, 1))
			require.ErrorContains(t, err, "inheritance exceeds 3 edges")

			delete(colors, "tint-blue")
			_, err = validateFamily(encodeFamily())
			require.ErrorContains(t, err, `missing "tint-blue"`)
		})
	}
}

func TestValidateThemeFamiliesIsolateReferences(t *testing.T) {
	meta := testThemeMetadata("arctic", "themes/other.theme.json", familyPath)
	other := strings.NewReplacer(`"id":"arctic"`, `"id":"other"`, `"id":"night"`, `"id":"foreign"`, `"variants"`, `"palette":{"foreign":"#112233"},"variants"`).Replace(validFamily)
	for _, test := range []struct {
		name, from, to, message string
	}{
		{"sibling in another family", `"builtin:void"`, `"variant:foreign"`, `parent variant "foreign" does not exist in this family`},
		{"owner-qualified parent", `"builtin:void"`, `"plugin:other/other/foreign"`, `extends must name a built-in theme with the same scheme`},
		{"owner-qualified sibling", `"builtin:void"`, `"variant:plugin:other/other/foreign"`, `invalid base`},
		{"palette in another family", `"#81A1C1"`, `"{palette.foreign}"`, `color role "accent" references unknown palette key "foreign"`},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := Validate(meta, func(path string) ([]byte, error) {
				if path == "themes/other.theme.json" {
					return []byte(other), nil
				}
				return []byte(strings.Replace(validFamily, test.from, test.to, 1)), nil
			})
			require.ErrorContains(t, err, `themes/arctic.theme.json: variant "night": `+test.message)
		})
	}
}

func TestValidateThemeFamilyPalette(t *testing.T) {
	for _, test := range []struct {
		name, palette, color, message string
	}{
		{"null palette", `null`, `"#81A1C1"`, `palette must be an object`},
		{"array palette", `[]`, `"#81A1C1"`, `palette must be an object`},
		{"duplicate key", `{"snow":"#111111","snow":"#222222"}`, `"#81A1C1"`, `duplicate`},
		{"uppercase key", `{"Snow":"#123456"}`, `"#81A1C1"`, `invalid palette key "Snow"`},
		{"key starts with digit", `{"1snow":"#123456"}`, `"#81A1C1"`, `invalid palette key "1snow"`},
		{"key too long", fmt.Sprintf(`{%q:"#123456"}`, strings.Repeat("a", 65)), `"#81A1C1"`, `invalid palette key`},
		{"CSS palette value", `{"snow":"var(--snow)"}`, `"#81A1C1"`, `palette key "snow" requires a 6- or 8-digit hex literal`},
		{"palette cannot reference itself", `{"snow":"{palette.snow}"}`, `"#81A1C1"`, `palette key "snow" requires a 6- or 8-digit hex literal`},
		{"missing palette key", `{"snow":"#123456"}`, `"{palette.ice}"`, `color role "accent" references unknown palette key "ice"`},
		{"trailing space in reference", `{"snow":"#123456"}`, `"{palette.snow} "`, `color role "accent" requires a 6- or 8-digit hex literal`},
		{"CSS wrapping reference", `{"snow":"#123456"}`, `"var({palette.snow})"`, `color role "accent" requires a 6- or 8-digit hex literal`},
	} {
		t.Run(test.name, func(t *testing.T) {
			family := strings.NewReplacer(`"variants"`, `"palette":`+test.palette+`,"variants"`, `"#81A1C1"`, test.color).Replace(validFamily)
			_, err := validateFamily(family)
			require.ErrorContains(t, err, test.message)
		})
	}
}

func TestValidateThemeFamilyPaletteEntryLimit(t *testing.T) {
	key := strings.Repeat("a", 64)
	palette := map[string]string{key: "#12345678"}
	for i := range 255 {
		palette[fmt.Sprintf("color-%d", i)] = "#123456"
	}
	familyWithPalette := func() string {
		data, err := json.Marshal(palette)
		require.NoError(t, err)
		return strings.NewReplacer(`"variants"`, `"palette":`+string(data)+`,"variants"`, `"#81A1C1"`, `"{palette.`+key+`}"`).Replace(validFamily)
	}

	family := familyWithPalette()
	pack, err := validateFamily(family)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"accent": "#12345678"}, paintVariants(pack)[0].Colors)

	// The entry budget applies per family, not across independent files.
	files := make(map[string][]byte, 9)
	var paths []string
	for i := range 9 {
		id := fmt.Sprintf("arctic-%d", i)
		path := "themes/" + id + ".theme.json"
		paths = append(paths, path)
		files[path] = []byte(strings.Replace(family, `"id":"arctic"`, `"id":"`+id+`"`, 1))
	}
	pack, err = Validate(testThemeMetadata("arctic", paths...), func(path string) ([]byte, error) {
		return files[path], nil
	})
	require.NoError(t, err)
	require.Equal(t, "plugin:arctic/arctic-8/night", paintVariants(pack)[8].ID)

	palette["too-many"] = "#123456"
	_, err = validateFamily(familyWithPalette())
	require.ErrorContains(t, err, "palette must contain no more than 256 entries")
}

func TestValidateThemeFamilyDocumentFields(t *testing.T) {
	longName := strings.Repeat("雪", 80)
	family := strings.NewReplacer("Arctic", longName, "Night", longName).Replace(validFamily)
	pack, err := validateFamily(family)
	require.NoError(t, err)
	require.Equal(t, longName, paintVariants(pack)[0].Name)

	inherited := strings.Replace(validFamily, `,"colors":{"accent":"#81A1C1"}`, "", 1)
	pack, err = validateFamily(inherited)
	require.NoError(t, err)
	require.Equal(t, theme.Variant{
		ID: "plugin:arctic/arctic/night", Name: "Night", Scheme: "dark", Base: "void",
		Colors: map[string]string{},
	}, paintVariants(pack)[0])

	for _, test := range []struct {
		name, from, to, message string
	}{
		{"blank family name", "Arctic", "\u3000", "invalid theme family ID or name"},
		{"long family name", "Arctic", longName + "雪", "invalid theme family ID or name"},
		{"blank variant name", "Night", "\u3000", "invalid theme variant ID or name"},
		{"long variant name", "Night", longName + "雪", "invalid theme variant ID or name"},
		{"wrong schema URL", `"schema"`, `"$schema":"https://example.com/theme.json","schema"`, "$schema must be"},
		{"empty schema URL", `"schema"`, `"$schema":"","schema"`, "$schema must be"},
		{"null schema URL", `"schema"`, `"$schema":null,"schema"`, "$schema must be"},
		{"future contract", `"contract":3`, `"contract":4`, "contract_unsupported: theme contract 4 needs a newer Omniview"},
		{"digit-led family ID", `"id":"arctic"`, `"id":"1arctic"`, "invalid theme family ID or name"},
		{"digit-led variant ID", `"id":"night"`, `"id":"1night"`, "invalid theme variant ID or name"},
		{"long description", `"variants"`, `"description":"` + strings.Repeat("雪", maxDescriptionLength+1) + `","variants"`, "description"},
		{"null description", `"variants"`, `"description":null,"variants"`, "null"},
		{"blank author", `"variants"`, `"author":{"name":"\u3000"},"variants"`, "author.name"},
		{"long author name", `"variants"`, `"author":{"name":"` + strings.Repeat("雪", maxAuthorNameLength+1) + `"},"variants"`, "author.name"},
		{"non-HTTPS author URL", `"variants"`, `"author":{"name":"Polar","url":"http://example.com"},"variants"`, "author.url"},
		{"hostless author URL", `"variants"`, `"author":{"name":"Polar","url":"https:///example"},"variants"`, "author.url"},
		{"unknown author field", `"variants"`, `"author":{"name":"Polar","handle":"polar"},"variants"`, "handle"},
		{"duplicate author field", `"variants"`, `"author":{"name":"Polar","name":"Dawn"},"variants"`, "duplicate"},
		{"null extends", `"extends":"builtin:void"`, `"extends":null`, "null"},
		{"unknown syntax role", `"colors"`, `"syntaxStyle":{"fg":"bold"},"colors"`, `unknown syntax role "fg"`},
		{"invalid syntax style", `"colors"`, `"syntaxStyle":{"syntax-comment":"italic bold"},"colors"`, "invalid style"},
		{"null syntax style", `"colors"`, `"syntaxStyle":null,"colors"`, "null"},
		{"unknown preset", `"colors"`, `"presets":{"font":"mono"},"colors"`, "font"},
		{"invalid shape", `"colors"`, `"presets":{"shape":"box"},"colors"`, "presets.shape"},
		{"invalid material", `"colors"`, `"material":"glass","colors"`, "material"},
		{"invalid contrast", `"colors"`, `"contrast":"medium","colors"`, "contrast"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, validateErr := validateFamily(strings.Replace(validFamily, test.from, test.to, 1))
			require.ErrorContains(t, validateErr, test.message)
		})
	}
}

func paintVariants(pack Pack) []theme.Variant {
	var variants []theme.Variant
	for _, family := range pack.Documents {
		for _, variant := range family.Variants {
			variants = append(variants, variant.Paint)
		}
	}
	return variants
}

func testThemeMetadata(id string, paths ...string) config.PluginMeta {
	return config.PluginMeta{
		ID: id, Capabilities: []string{string(capability.Themes)},
		Themes: &config.ThemesSpec{Families: paths},
	}
}

func validateFamily(family string) (Pack, error) {
	return Validate(testThemeMetadata("arctic", familyPath), func(string) ([]byte, error) {
		return []byte(family), nil
	})
}

func TestBundleManifestAdmitsOnlyCanonicalDeclarations(t *testing.T) {
	const accent = "accent: {colors: {primary: '#112233'}}\n"
	const retired = "theme: {colors: {primary: '#445566'}}\n"
	dir := t.TempDir()
	path := filepath.Join(dir, "plugin.yaml")
	require.NoError(t, os.WriteFile(path, []byte(validDeclaration+accent), 0600))
	meta, err := LoadPluginMetadata(dir)
	require.NoError(t, err)
	require.Equal(t, "#112233", meta.Accent.Colors.Primary)
	require.Equal(t, []string{familyPath}, meta.Themes.Families)

	for _, test := range []struct{ name, manifest string }{
		{"old branding", validDeclaration + retired},
		{"dual branding", validDeclaration + accent + retired},
		{"escaping path", strings.Replace(validDeclaration, familyPath, "themes/../arctic.theme.json", 1)},
		{"backslash path", strings.Replace(validDeclaration, familyPath, `themes\arctic.theme.json`, 1)},
		{"duplicate path", strings.Replace(validDeclaration, familyPath, familyPath+", "+familyPath, 1)},
		{"capability missing", strings.Replace(validDeclaration, "[themes]", "[ui]", 1)},
		{"declaration missing", "id: arctic\ncapabilities: [themes]\n"},
		{"second document", validDeclaration + "---\nid: shifted\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			require.NoError(t, os.WriteFile(path, []byte(test.manifest), 0600))
			_, err = LoadPluginMetadata(dir)
			require.Error(t, err)
		})
	}
}

func TestLoadLinkedThemePackRefusesChangedBinding(t *testing.T) {
	source := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(source, "themes"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(source, "themes", "arctic.theme.json"), []byte(validFamily), 0600))
	meta := testThemeMetadata("arctic", familyPath)
	require.NoError(t, os.WriteFile(filepath.Join(source, "plugin.yaml"), []byte(validDeclaration), 0600))
	pack, err := LoadLinked(source, meta)
	require.NoError(t, err)
	require.Equal(t, "plugin:arctic/arctic/night", paintVariants(pack)[0].ID)

	for _, manifest := range []string{
		strings.Replace(validDeclaration, "id: arctic", "id: changed", 1),
		strings.Replace(validDeclaration, "[themes]", "[themes, ui]", 1),
	} {
		require.NoError(t, os.WriteFile(filepath.Join(source, "plugin.yaml"), []byte(manifest), 0600))
		_, err = LoadLinked(source, meta)
		require.ErrorContains(t, err, "changed identity or capabilities")
	}
}

func TestLoadThemePackRefusesSymlinkOutsideBundle(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(validDeclaration), 0600))
	require.NoError(t, os.Mkdir(filepath.Join(dir, "themes"), 0700))
	outside := filepath.Join(t.TempDir(), "arctic.theme.json")
	require.NoError(t, os.WriteFile(outside, []byte(validFamily), 0600))
	if err := os.Symlink(outside, filepath.Join(dir, "themes", "arctic.theme.json")); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	defer root.Close()
	meta, err := ReadMetadata(root)
	require.NoError(t, err)
	_, err = LoadRoot(root, meta)
	require.Error(t, err)
}
