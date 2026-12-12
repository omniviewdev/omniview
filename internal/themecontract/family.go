// Package theme validates declarative Omniview theme packs and plugin role declarations.
package theme

import (
	_ "embed"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"fmt"
	"io"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	// MaxFileSize is the maximum size in bytes of one complete family file.
	MaxFileSize          = 256 << 10
	maxVariants          = 8
	maxIDSize            = 256 // Appearance's persisted theme ID limit.
	maxNameLength        = 80
	maxDescriptionLength = 500
	maxAuthorNameLength  = 120
	maxPaletteEntries    = 256
	maxFamilyEntries     = 2048
	maxInheritanceDepth  = 3
)

var (
	slug = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)
	hex  = regexp.MustCompile(`^#[0-9a-fA-F]{6}([0-9a-fA-F]{2})?$`)
)

// CurrentFormat returns the schema and color contract for a new family file.
func CurrentFormat() (schema string, contract int) {
	return vocabulary.schema, vocabulary.current
}

// ValidID reports whether id can identify a family or variant.
func ValidID(id string) bool { return slug.MatchString(id) }

// Family is a validated family. Variants are in the file's declaration order.
type Family struct {
	ID       string
	Variants []Variant
}

// DecodeFamily reads one family file for owner, enforcing the byte limit even
// for unbounded readers. The SDK does not compute built-in palettes or contrast.
func DecodeFamily(owner string, reader io.Reader) (Family, error) {
	data, err := io.ReadAll(io.LimitReader(reader, MaxFileSize+1))
	if err != nil {
		return Family{}, err
	}
	return ParseFamily(owner, data)
}

// ParseFamily validates one already buffered family file for owner.
// It leaves data unchanged; callers may retain the author document for compilation.
func ParseFamily(owner string, data []byte) (Family, error) {
	return parseFamily(owner, false, data)
}

// ParseUserFamily admits the file format for user-owned families, with an
// optional installed plugin variant as an external base.
func ParseUserFamily(data []byte) (Family, error) {
	return parseFamily("", true, data)
}

// ValidUserFamilyID guarantees that a slug also works as a filename on Windows.
func ValidUserFamilyID(id string) bool {
	if !slug.MatchString(id) {
		return false
	}
	switch id {
	case "con", "prn", "aux", "nul":
		return false
	}
	return !(len(id) == 4 && (strings.HasPrefix(id, "com") || strings.HasPrefix(id, "lpt")) &&
		id[3] >= '0' && id[3] <= '9')
}

func parseFamily(owner string, user bool, data []byte) (Family, error) {
	if len(data) > MaxFileSize {
		return Family{}, fmt.Errorf("theme family exceeds %d bytes", MaxFileSize)
	}
	// The schema URL is optional but must be exact when supplied.
	family := familyDocument{SchemaURL: vocabulary.schemaURL}
	if err := json.Unmarshal(data, &family, json.RejectUnknownMembers(true)); err != nil {
		return Family{}, err
	}
	variants, err := family.resolve(owner, user)
	if err != nil {
		return Family{}, err
	}
	return Family{ID: family.ID, Variants: variants}, nil
}

// Variant contains only data the host can hand to a window. Colors are role
// overrides on Base, not CSS. Plugin color keys use owner.role.
type Variant struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Scheme        string            `json:"scheme"`
	Base          string            `json:"base"`
	Colors        map[string]string `json:"colors"`
	SyntaxStyle   map[string]string `json:"syntaxStyle,omitempty"`
	Shape         string            `json:"shape,omitempty"`
	Material      string            `json:"material,omitempty"`
	Contrast      string            `json:"contrast,omitempty"`
	NoBuiltinBase bool              `json:"-"`
	ThemeParent   string            `json:"-"`
}

// optional distinguishes omitted members from explicit nulls and zero values.
type optional[T any] struct {
	value   T
	present bool
}

func (v *optional[T]) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() == 'n' {
		return fmt.Errorf("must not be null")
	}
	v.present = true
	return json.UnmarshalDecode(dec, &v.value, json.RejectUnknownMembers(true))
}

type familyDocument struct {
	SchemaURL   string                   `json:"$schema"`
	Schema      string                   `json:"schema"`
	Contract    int                      `json:"contract"`
	ID          string                   `json:"id"`
	Name        string                   `json:"name"`
	Description optional[string]         `json:"description"`
	Author      optional[authorDocument] `json:"author"`
	Palette     paletteDocument          `json:"palette"`
	Variants    []variantDocument        `json:"variants"`
}

type authorDocument struct {
	Name string           `json:"name"`
	URL  optional[string] `json:"url"`
}

type paletteDocument map[string]string

func (p *paletteDocument) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() != '{' {
		return fmt.Errorf("palette must be an object")
	}
	return json.UnmarshalDecode(dec, (*map[string]string)(p))
}

type variantDocument struct {
	ID           string                      `json:"id"`
	Name         string                      `json:"name"`
	Scheme       string                      `json:"scheme"`
	Extends      optional[string]            `json:"extends"`
	Colors       optional[map[string]string] `json:"colors"`
	PluginColors pluginColorsDocument        `json:"pluginColors"`
	SyntaxStyle  optional[map[string]string] `json:"syntaxStyle"`
	Presets      optional[presetsDocument]   `json:"presets"`
	Material     optional[string]            `json:"material"`
	Contrast     optional[string]            `json:"contrast"`
}

type presetsDocument struct {
	Shape optional[string] `json:"shape"`
}

type pluginColorsDocument map[string]map[string]string

func (p *pluginColorsDocument) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() != '{' {
		return fmt.Errorf("pluginColors must be an object")
	}
	return json.UnmarshalDecode(dec, (*map[string]map[string]string)(p))
}

func validName(name string) bool {
	return strings.TrimSpace(name) != "" && utf8.RuneCountInString(name) <= maxNameLength
}

func (family familyDocument) resolve(owner string, user bool) ([]Variant, error) {
	if family.Schema == vocabulary.schema && family.Contract > vocabulary.current {
		return nil, fmt.Errorf("contract_unsupported: theme contract %d needs a newer Omniview", family.Contract)
	}
	if family.Schema != vocabulary.schema || vocabulary.roles[family.Contract] == nil {
		return nil, fmt.Errorf("theme family must use schema %s and contract %d or %d", vocabulary.schema, vocabulary.legacy, vocabulary.current)
	}
	if family.SchemaURL != vocabulary.schemaURL {
		return nil, fmt.Errorf("$schema must be %q", vocabulary.schemaURL)
	}
	if !slug.MatchString(family.ID) || (user && !ValidUserFamilyID(family.ID)) || !validName(family.Name) {
		return nil, fmt.Errorf("invalid theme family ID or name")
	}
	if utf8.RuneCountInString(family.Description.value) > maxDescriptionLength {
		return nil, fmt.Errorf("description must be no longer than %d characters", maxDescriptionLength)
	}
	if family.Author.present {
		author := family.Author.value
		if strings.TrimSpace(author.Name) == "" || utf8.RuneCountInString(author.Name) > maxAuthorNameLength {
			return nil, fmt.Errorf("author.name must be nonblank and no longer than %d characters", maxAuthorNameLength)
		}
		if author.URL.present {
			target, err := url.Parse(author.URL.value)
			if err != nil || target.Hostname() == "" || !vocabulary.authorURL.MatchString(author.URL.value) {
				return nil, fmt.Errorf("author.url must be an absolute HTTPS URL")
			}
		}
	}
	if len(family.Variants) == 0 || len(family.Variants) > maxVariants {
		return nil, fmt.Errorf("theme family must contain 1 to %d variants", maxVariants)
	}
	if len(family.Palette) > maxPaletteEntries {
		return nil, fmt.Errorf("palette must contain no more than %d entries", maxPaletteEntries)
	}
	if err := firstEntryError(family.Palette, func(key, value string) error {
		if !slug.MatchString(key) {
			return fmt.Errorf("invalid palette key %q", key)
		}
		if !hex.MatchString(value) {
			return fmt.Errorf("palette key %q requires a 6- or 8-digit hex literal", key)
		}
		return nil
	}); err != nil {
		return nil, err
	}

	prefix := "user:" + family.ID + "/"
	if !user {
		prefix = "plugin:" + encodeThemeOwner(owner) + "/" + family.ID + "/"
	}

	entries := len(family.Palette)
	index := make(map[string]int, len(family.Variants))
	for i, raw := range family.Variants {
		if _, exists := index[raw.ID]; exists {
			return nil, fmt.Errorf("duplicate theme variant ID %q", raw.ID)
		}
		index[raw.ID] = i
		entries += len(raw.Colors.value)
		for _, roles := range raw.PluginColors {
			entries += len(roles)
		}
	}
	if entries > maxFamilyEntries {
		return nil, fmt.Errorf("theme family must declare no more than %d palette and color entries", maxFamilyEntries)
	}

	// Fill slots in declaration order, even if a later variant is needed first.
	resolved := make([]Variant, len(family.Variants))
	const resolving = -1
	var depths [maxVariants]int // Completed values are 1 + edge count, including a built-in edge when present.
	var resolve func(int) error
	resolve = func(i int) error {
		raw := family.Variants[i]
		switch depths[i] {
		case resolving:
			return fmt.Errorf("variant %q: inheritance cycle", raw.ID)
		case 0:
			depths[i] = resolving
		default:
			return nil
		}

		depth := 0
		if raw.Extends.present {
			depth = 1
		}
		var parent *Variant
		if parentID, sibling := strings.CutPrefix(raw.Extends.value, "variant:"); sibling {
			if !slug.MatchString(parentID) {
				return fmt.Errorf("variant %q: invalid base; extends must name a built-in theme or sibling variant", raw.ID)
			}
			j, exists := index[parentID]
			if !exists {
				return fmt.Errorf("variant %q: parent variant %q does not exist in this family", raw.ID, parentID)
			}
			if raw.Scheme != family.Variants[j].Scheme {
				return fmt.Errorf("variant %q: parent variant %q must have the same scheme", raw.ID, parentID)
			}
			if err := resolve(j); err != nil {
				return err
			}
			depth = depths[j] // Parent's encoded depth already adds this sibling edge.
			if depth > maxInheritanceDepth {
				return fmt.Errorf("variant %q: inheritance exceeds %d edges", raw.ID, maxInheritanceDepth)
			}
			parent = &resolved[j]
		}
		variant, err := raw.resolve(prefix, family.Palette, family.Contract, parent, user)
		if err != nil {
			return fmt.Errorf("variant %q: %w", raw.ID, err)
		}
		resolved[i] = variant
		depths[i] = depth + 1
		return nil
	}
	for i := range family.Variants {
		if err := resolve(i); err != nil {
			return nil, err
		}
	}
	return resolved, nil
}

func encodeThemeOwner(owner string) string {
	// QueryEscape encodes reserved owner bytes, unlike PathEscape. Use percent
	// encoding for spaces too so the result fits the Appearance ID grammar.
	return strings.ReplaceAll(url.QueryEscape(owner), "+", "%20")
}

func validPluginThemeID(id string) bool {
	path, ok := strings.CutPrefix(id, "plugin:")
	if !ok || len(id) > maxIDSize {
		return false
	}
	encodedOwner, rest, _ := strings.Cut(path, "/")
	family, variant, _ := strings.Cut(rest, "/")
	owner, err := url.PathUnescape(encodedOwner)
	return err == nil && owner != "" && utf8.ValidString(owner) && encodeThemeOwner(owner) == encodedOwner &&
		slug.MatchString(family) && slug.MatchString(variant)
}

func (raw variantDocument) resolve(prefix string, palette paletteDocument, contract int, parent *Variant, user bool) (Variant, error) {
	id := prefix + raw.ID
	if !slug.MatchString(raw.ID) || len(id) > maxIDSize || !validName(raw.Name) {
		return Variant{}, fmt.Errorf("invalid theme variant ID or name")
	}
	var base, themeParent string
	switch {
	case parent != nil:
		base, themeParent = parent.Base, parent.ThemeParent
	case user && strings.HasPrefix(raw.Extends.value, "theme:"):
		themeParent = strings.TrimPrefix(raw.Extends.value, "theme:")
		if !validPluginThemeID(themeParent) {
			return Variant{}, fmt.Errorf("theme parent must be an exact installed plugin variant ID")
		}
		switch raw.Scheme {
		case "dark":
			base = "void"
		case "light":
			base = "light"
		default:
			return Variant{}, fmt.Errorf("scheme must be dark or light")
		}
	case raw.Extends.present:
		var ok bool
		base, ok = strings.CutPrefix(raw.Extends.value, "builtin:")
		scheme := vocabulary.bases[base]
		if !ok || scheme == "" || raw.Scheme != scheme {
			return Variant{}, fmt.Errorf("extends must name a built-in theme with the same scheme")
		}
	case raw.Scheme == "dark":
		base = "void"
	case raw.Scheme == "light":
		base = "light"
	default:
		return Variant{}, fmt.Errorf("scheme must be dark or light")
	}
	colors := raw.Colors.value
	allowedRoles := vocabulary.roles[contract]
	if err := firstEntryError(colors, func(role, value string) error {
		if _, ok := allowedRoles[role]; !ok {
			return fmt.Errorf("unknown color role %q", role)
		}
		color, err := resolveColor(role, value, palette)
		if err == nil && color != value {
			colors[role] = color
		}
		return err
	}); err != nil {
		return Variant{}, err
	}
	// Normalize the variant's own overrides before inheriting canonical keys.
	if err := firstEntryError(vocabulary.aliases, func(alias, canonical string) error {
		if color, present := colors[alias]; present {
			if _, present := colors[canonical]; present {
				return fmt.Errorf("color roles %q and %q cannot be used together", alias, canonical)
			}
			delete(colors, alias)
			colors[canonical] = color
		}
		return nil
	}); err != nil {
		return Variant{}, err
	}
	if !raw.Extends.present {
		for _, role := range vocabulary.sourceRoles[contract] {
			canonical := role
			if alias, ok := vocabulary.aliases[role]; ok {
				canonical = alias
			}
			if _, present := colors[canonical]; !present {
				return Variant{}, fmt.Errorf("extends is required unless colors specifies every source-contract role; missing %q", role)
			}
		}
	}
	if err := firstEntryError(raw.PluginColors, func(owner string, roles map[string]string) error {
		if !slug.MatchString(owner) {
			return fmt.Errorf("invalid plugin color owner %q", owner)
		}
		if roles == nil {
			return fmt.Errorf("pluginColors owner %q must be an object", owner)
		}
		return firstEntryError(roles, func(role, value string) error {
			if !slug.MatchString(role) {
				return fmt.Errorf("invalid plugin color role %q for owner %q", role, owner)
			}
			key := owner + "." + role
			color, err := resolveColor(key, value, palette)
			if err != nil {
				return err
			}
			if colors == nil {
				colors = make(map[string]string, len(roles))
			}
			colors[key] = color
			return nil
		})
	}); err != nil {
		return Variant{}, err
	}
	style := raw.SyntaxStyle.value
	if err := firstEntryError(style, func(role, value string) error {
		if !slices.Contains(vocabulary.syntaxRoles, role) {
			return fmt.Errorf("syntaxStyle: unknown syntax role %q", role)
		}
		if !slices.Contains(vocabulary.syntaxStyles, value) {
			return fmt.Errorf("syntaxStyle: invalid style %q for %q", value, role)
		}
		return nil
	}); err != nil {
		return Variant{}, err
	}
	shape, material, contrast := raw.Presets.value.Shape, raw.Material, raw.Contrast
	if shape.present && !slices.Contains(vocabulary.shapes, shape.value) {
		return Variant{}, fmt.Errorf("presets.shape must be default, sharp or round")
	}
	if material.present && !slices.Contains(vocabulary.materials, material.value) {
		return Variant{}, fmt.Errorf("material must be any or opaque-only")
	}
	if contrast.present && !slices.Contains(vocabulary.contrasts, contrast.value) {
		return Variant{}, fmt.Errorf("contrast must be normal or high")
	}

	// Local keys win. A child can reset an inherited style, shape or material
	// explicitly. Contrast describes this variant alone and does not inherit.
	if parent != nil {
		colors = inheritMissing(colors, parent.Colors)
		style = inheritMissing(style, parent.SyntaxStyle)
		if !shape.present {
			shape.value = parent.Shape
		}
		if !material.present {
			material.value = parent.Material
		}
	}
	if colors == nil {
		colors = make(map[string]string)
	}
	return Variant{
		ID: id, NoBuiltinBase: !raw.Extends.present || parent != nil && parent.NoBuiltinBase, ThemeParent: themeParent,
		Name: raw.Name, Scheme: raw.Scheme, Base: base, Colors: colors,
		SyntaxStyle: style, Shape: shape.value, Material: material.value, Contrast: contrast.value,
	}, nil
}

// Report the first bad member in key order without sorting or copying valid maps.
func firstEntryError[V any](entries map[string]V, check func(string, V) error) error {
	var first string
	var issue error
	for key, value := range entries {
		if issue == nil || key < first {
			if err := check(key, value); err != nil {
				first, issue = key, err
			}
		}
	}
	return issue
}

func inheritMissing(local, parent map[string]string) map[string]string {
	if local == nil {
		return maps.Clone(parent)
	}
	for key, value := range parent {
		if _, overridden := local[key]; !overridden {
			local[key] = value
		}
	}
	return local
}

func resolveColor(role, value string, palette paletteDocument) (string, error) {
	if hex.MatchString(value) {
		return value, nil
	}
	key, hasPrefix := strings.CutPrefix(value, "{palette.")
	key, hasSuffix := strings.CutSuffix(key, "}")
	if !hasPrefix || !hasSuffix || !slug.MatchString(key) {
		return "", fmt.Errorf("color role %q requires a 6- or 8-digit hex literal", role)
	}
	color, exists := palette[key]
	if !exists {
		return "", fmt.Errorf("color role %q references unknown palette key %q", role, key)
	}
	return color, nil
}

//go:embed vocabulary.json
var vocabularyJSON []byte

var vocabulary = loadVocabulary()

type themeVocabulary struct {
	schema, schemaURL            string
	legacy, current              int
	bases, aliases               map[string]string
	roles                        map[int]map[string]struct{}
	sourceRoles                  map[int][]string
	authorURL                    *regexp.Regexp
	syntaxRoles, syntaxStyles    []string
	shapes, materials, contrasts []string
}

func loadVocabulary() themeVocabulary {
	var source struct {
		Schema           string            `json:"schema"`
		SchemaURL        string            `json:"schemaURL"`
		LegacyContract   int               `json:"legacyContract"`
		CurrentContract  int               `json:"currentContract"`
		Bases            map[string]string `json:"bases"`
		LegacyRoles      []string          `json:"legacyRoles"`
		CurrentRoles     []string          `json:"currentRoles"`
		AdditiveRoles    []string          `json:"additiveRoles"`
		Aliases          map[string]string `json:"aliases"`
		AuthorURLPattern string            `json:"authorURLPattern"`
		SyntaxRoles      []string          `json:"syntaxRoles"`
		SyntaxStyles     []string          `json:"syntaxStyles"`
		Shapes           []string          `json:"shapes"`
		Materials        []string          `json:"materials"`
		Contrasts        []string          `json:"contrasts"`
	}
	if err := json.Unmarshal(vocabularyJSON, &source); err != nil {
		panic(fmt.Errorf("invalid generated theme vocabulary: %w", err))
	}
	legacy := make(map[string]struct{}, len(source.LegacyRoles))
	for _, role := range source.LegacyRoles {
		legacy[role] = struct{}{}
	}
	current := make(map[string]struct{}, len(source.CurrentRoles)+len(source.Aliases))
	required := source.CurrentRoles[:0]
	for _, role := range source.CurrentRoles {
		current[role] = struct{}{}
		if !slices.Contains(source.AdditiveRoles, role) {
			required = append(required, role)
		}
	}
	for alias := range source.Aliases {
		current[alias] = struct{}{}
	}
	return themeVocabulary{
		schema: source.Schema, schemaURL: source.SchemaURL,
		legacy: source.LegacyContract, current: source.CurrentContract,
		bases: source.Bases, aliases: source.Aliases,
		roles:       map[int]map[string]struct{}{source.LegacyContract: legacy, source.CurrentContract: current},
		sourceRoles: map[int][]string{source.LegacyContract: source.LegacyRoles, source.CurrentContract: required},
		authorURL:   regexp.MustCompile(source.AuthorURLPattern),
		syntaxRoles: source.SyntaxRoles, syntaxStyles: source.SyntaxStyles,
		shapes: source.Shapes, materials: source.Materials, contrasts: source.Contrasts,
	}
}
