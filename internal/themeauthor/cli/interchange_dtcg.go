package cli

import (
	"context"
	"encoding/hex"
	"fmt"
	"maps"
	"math"
	"net/url"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/internal/themecontract"
)

const (
	dtcgThemeExtension = "dev.omniview.theme"
	maxDTCGReferences  = 64
)

var pointerUnescape = strings.NewReplacer("~1", "/", "~0", "~")

type dtcgColor struct {
	ColorSpace string     `json:"colorSpace"`
	Components [3]float64 `json:"components"`
	Alpha      *float64   `json:"alpha,omitempty"`
	Hex        string     `json:"hex"`
}

type dtcgToken struct {
	Value dtcgColor `json:"$value"`
}

func exportDTCG(variant CompiledVariant) ([]byte, error) {
	colors := make(map[string]any, len(variant.Colors)+1)
	colors["$type"] = "color"
	for role, value := range variant.Colors {
		var channels [4]byte
		n, err := hex.Decode(channels[:], []byte(value[1:]))
		if err != nil {
			return nil, fmt.Errorf("invalid compiled color for %s: %w", role, err)
		}
		color := dtcgColor{
			ColorSpace: "srgb",
			Components: [3]float64{float64(channels[0]) / 255, float64(channels[1]) / 255, float64(channels[2]) / 255},
			Hex:        value[:7],
		}
		if n == 4 {
			alpha := float64(channels[3]) / 255
			color.Alpha = &alpha
		}
		colors[role] = dtcgToken{Value: color}
	}
	id := variant.Family
	if id == "" {
		id = variant.ID
	}
	identity := importIdentity{ID: id, Name: variant.Name, Variant: variant.ID, Scheme: variant.Scheme, Contrast: variant.Contrast}
	return encodeInterchange(map[string]any{
		"color":       colors,
		"$extensions": map[string]importIdentity{dtcgThemeExtension: identity},
	})
}

func importDTCG(ctx context.Context, file string, data []byte, base, id string) ([]byte, []interchangeIssue, error) {
	root, err := parseInterchangeObject(data)
	if err != nil {
		return nil, nil, err
	}
	identity, err := dtcgIdentity(root)
	if err != nil {
		return nil, nil, err
	}
	if base != "" {
		builtin, err := compileBuiltin(ctx, base)
		if err != nil {
			return nil, nil, interchangeCompilerError(err)
		}
		if identity.Scheme != "" && identity.Scheme != builtin.Scheme {
			return nil, nil, fmt.Errorf("--base %q conflicts with DTCG scheme %q", base, identity.Scheme)
		}
		identity.Scheme = builtin.Scheme
		if identity.Contrast == "" {
			identity.Contrast = builtin.Contrast
		}
	}
	if identity.Scheme == "" {
		return nil, nil, fmt.Errorf("pass --base for a DTCG document without an Omniview scheme")
	}
	group, ok := root["color"].(map[string]any)
	if !ok {
		return nil, nil, fmt.Errorf("DTCG requires a top-level color group")
	}
	colors := make(map[string]string)
	var issues []interchangeIssue
	for _, role := range slices.Sorted(maps.Keys(group)) {
		if strings.HasPrefix(role, "$") && role != "$root" {
			continue
		}
		path := "/color/" + pointerEscape.Replace(role)
		if !theme.IsColorRole(role) {
			issues = append(issues, interchangeIssue{path, "unmapped", "not a canonical Omniview color role"})
			continue
		}
		color, err := resolveDTCGColor(root, []string{"color", role})
		if err != nil {
			return nil, issues, fmt.Errorf("%s: %w", path, err)
		}
		colors[role] = color
	}
	if len(colors) == 0 {
		return nil, issues, fmt.Errorf("the color group contains no Omniview color roles")
	}
	encoded, err := encodeInterchange(newImportFamily(file, identity, id, base, colors))
	if err == nil {
		// DTCG conversion preserves the palette, not the built-in's lint exemptions.
		_, err = theme.ParseFamily(interchangeOwner, encoded)
	}
	return encoded, issues, err
}

func dtcgIdentity(root map[string]any) (importIdentity, error) {
	var identity importIdentity
	raw, present := root["$extensions"]
	if !present {
		return identity, nil
	}
	extensions, ok := raw.(map[string]any)
	if !ok {
		return identity, fmt.Errorf("DTCG $extensions must be an object")
	}
	raw, present = extensions[dtcgThemeExtension]
	if !present {
		return identity, nil
	}
	meta, ok := raw.(map[string]any)
	if !ok {
		return identity, fmt.Errorf("DTCG %s extension must be an object", dtcgThemeExtension)
	}
	for _, field := range []struct {
		key string
		out *string
	}{
		{"id", &identity.ID}, {"name", &identity.Name}, {"variant", &identity.Variant},
		{"scheme", &identity.Scheme}, {"contrast", &identity.Contrast},
	} {
		value, err := interchangeString(meta, field.key)
		if err != nil {
			return identity, fmt.Errorf("DTCG %s extension: %w", dtcgThemeExtension, err)
		}
		*field.out = value
	}
	return identity, nil
}

func resolveDTCGColor(root map[string]any, path []string) (string, error) {
	var seen map[string]bool
	for range maxDTCGReferences {
		token, typ, err := dtcgLookup(root, path)
		if err != nil {
			return "", err
		}
		if typ != "" && typ != "color" {
			return "", fmt.Errorf("token type %q is not color", typ)
		}
		value, hasValue := token["$value"]
		var next []string
		if ref, hasRef := token["$ref"]; hasRef {
			if hasValue {
				return "", fmt.Errorf("a color token cannot specify both $ref and $value")
			}
			next, err = dtcgPointerPath(ref)
			if err != nil {
				return "", err
			}
		} else if alias, ok := value.(string); ok && strings.HasPrefix(alias, "{") && strings.HasSuffix(alias, "}") {
			next = strings.Split(alias[1:len(alias)-1], ".")
		} else {
			if typ == "" {
				return "", fmt.Errorf("missing DTCG color type")
			}
			return importDTCGColor(value)
		}
		if seen == nil {
			seen = make(map[string]bool)
		}
		key := dtcgReferenceKey(next)
		if seen[key] {
			return "", fmt.Errorf("DTCG color reference cycle at %s", key)
		}
		seen[key] = true
		path = next
	}
	return "", fmt.Errorf("DTCG color reference chain exceeds %d tokens", maxDTCGReferences)
}

func dtcgLookup(root map[string]any, path []string) (map[string]any, string, error) {
	obj := root
	typ := ""
	for i := 0; ; i++ {
		if _, extends := obj["$extends"]; extends {
			return nil, "", fmt.Errorf("DTCG group inheritance is not supported at %s", dtcgReferenceKey(path[:i]))
		}
		if local, err := interchangeString(obj, "$type"); err != nil {
			return nil, "", err
		} else if local != "" {
			typ = local
		}
		if i == len(path) {
			return obj, typ, nil
		}
		if _, token := obj["$value"]; token {
			return nil, "", fmt.Errorf("%s does not reference a whole color token", dtcgReferenceKey(path))
		}
		if _, ref := obj["$ref"]; ref {
			return nil, "", fmt.Errorf("DTCG group references are not supported at %s", dtcgReferenceKey(path[:i]))
		}
		child, ok := obj[path[i]].(map[string]any)
		if !ok || path[i] == "" || strings.HasPrefix(path[i], "$") && path[i] != "$root" {
			return nil, "", fmt.Errorf("%s does not reference a color token", dtcgReferenceKey(path))
		}
		obj = child
	}
}

func dtcgPointerPath(value any) ([]string, error) {
	ref, ok := value.(string)
	if !ok || !strings.HasPrefix(ref, "#/") {
		return nil, fmt.Errorf("DTCG $ref must be a local pointer to a token's $value")
	}
	fragment, err := url.PathUnescape(ref[2:])
	if err != nil {
		return nil, fmt.Errorf("invalid DTCG $ref %q: %w", ref, err)
	}
	path := strings.Split(fragment, "/")
	if len(path) < 2 || path[len(path)-1] != "$value" {
		return nil, fmt.Errorf("DTCG $ref %q must address a whole token's $value", ref)
	}
	path = path[:len(path)-1]
	for i, segment := range path {
		for at := range len(segment) {
			if segment[at] == '~' && (at+1 == len(segment) || segment[at+1] != '0' && segment[at+1] != '1') {
				return nil, fmt.Errorf("invalid JSON Pointer escape in DTCG $ref %q", ref)
			}
		}
		path[i] = pointerUnescape.Replace(segment)
	}
	return path, nil
}

func dtcgReferenceKey(path []string) string {
	var key strings.Builder
	key.WriteByte('#')
	for _, part := range path {
		key.WriteByte('/')
		key.WriteString(pointerEscape.Replace(part))
	}
	return key.String()
}

func importDTCGColor(value any) (string, error) {
	obj, ok := value.(map[string]any)
	if !ok {
		return "", fmt.Errorf("$value must be a DTCG 2025.10 color object or reference")
	}
	if obj["colorSpace"] != "srgb" {
		return "", fmt.Errorf("only the DTCG srgb color space maps to Omniview colors")
	}
	components, ok := obj["components"].([]any)
	if !ok || len(components) != 3 {
		return "", fmt.Errorf("DTCG srgb colors need exactly three components")
	}
	var rgb [3]byte
	for i, component := range components {
		b, ok := dtcgColorByte(component)
		if !ok {
			return "", fmt.Errorf("DTCG srgb component %d must be a number in [0, 1]", i)
		}
		rgb[i] = b
	}
	color := fmt.Sprintf("#%02X%02X%02X", rgb[0], rgb[1], rgb[2])
	if rawHex, present := obj["hex"]; present {
		text, ok := rawHex.(string)
		var fallback [3]byte
		if !ok || len(text) != 7 || text[0] != '#' {
			return "", fmt.Errorf("DTCG hex fallback must be a 6-digit hex color")
		}
		if _, err := hex.Decode(fallback[:], []byte(text[1:])); err != nil {
			return "", fmt.Errorf("DTCG hex fallback must be a 6-digit hex color")
		}
		if fallback == rgb {
			color = text
		}
	}
	if rawAlpha, present := obj["alpha"]; present {
		alpha, ok := dtcgColorByte(rawAlpha)
		if !ok {
			return "", fmt.Errorf("DTCG alpha must be a number in [0, 1]")
		}
		color += fmt.Sprintf("%02X", alpha)
	}
	return color, nil
}

func dtcgColorByte(value any) (byte, bool) {
	n, ok := value.(float64)
	if !ok || n < 0 || n > 1 {
		return 0, false
	}
	return byte(math.Round(n * 255)), true
}
