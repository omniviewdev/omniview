package cli

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
)

// These are workbench color IDs, not TextMate or semantic token selectors.
//
//nolint:gochecknoglobals // This fixed lookup is shared by every import.
var vscodeColorRoles = map[string]string{
	"titleBar.activeBackground":            "bg-window",
	"sideBar.background":                   "bg-island",
	"editor.background":                    "bg-editor",
	"input.background":                     "bg-inline",
	"menu.background":                      "bg-popup",
	"editorHoverWidget.background":         "bg-feedback",
	"foreground":                           "fg",
	"descriptionForeground":                "fg-muted",
	"disabledForeground":                   "fg-disabled",
	"editor.foreground":                    "fg-editor",
	"button.foreground":                    "fg-over-accent",
	"icon.foreground":                      "icon",
	"panel.border":                         "border-subtle",
	"menu.border":                          "border-popup",
	"input.border":                         "border-control",
	"button.background":                    "accent",
	"textLink.foreground":                  "link",
	"focusBorder":                          "focus-ring",
	"list.activeSelectionBackground":       "selection-active",
	"list.inactiveSelectionBackground":     "selection-inactive",
	"list.hoverBackground":                 "hover-row",
	"tab.activeBackground":                 "tab-bg",
	"tab.activeBorder":                     "tab-border",
	"tab.inactiveBackground":               "tab-inactive-bg",
	"errorForeground":                      "error-fg",
	"inputValidation.infoBackground":       "info-bg",
	"inputValidation.infoBorder":           "info-border",
	"inputValidation.warningBackground":    "warning-bg",
	"inputValidation.warningBorder":        "warning-border",
	"inputValidation.errorBackground":      "error-bg",
	"inputValidation.errorBorder":          "error-border",
	"diffEditor.insertedTextBackground":    "diff-added-bg",
	"diffEditor.removedTextBackground":     "diff-removed-bg",
	"terminal.background":                  "terminal-bg",
	"terminal.foreground":                  "terminal-fg",
	"terminalCursor.foreground":            "terminal-cursor",
	"terminalCursor.background":            "terminal-cursor-accent",
	"terminal.selectionBackground":         "terminal-selection",
	"terminal.inactiveSelectionBackground": "terminal-selection-inactive",
	"terminal.ansiBlack":                   "ansi-black",
	"terminal.ansiRed":                     "ansi-red",
	"terminal.ansiGreen":                   "ansi-green",
	"terminal.ansiYellow":                  "ansi-yellow",
	"terminal.ansiBlue":                    "ansi-blue",
	"terminal.ansiMagenta":                 "ansi-magenta",
	"terminal.ansiCyan":                    "ansi-cyan",
	"terminal.ansiWhite":                   "ansi-white",
	"terminal.ansiBrightBlack":             "ansi-bright-black",
	"terminal.ansiBrightRed":               "ansi-bright-red",
	"terminal.ansiBrightGreen":             "ansi-bright-green",
	"terminal.ansiBrightYellow":            "ansi-bright-yellow",
	"terminal.ansiBrightBlue":              "ansi-bright-blue",
	"terminal.ansiBrightMagenta":           "ansi-bright-magenta",
	"terminal.ansiBrightCyan":              "ansi-bright-cyan",
	"terminal.ansiBrightWhite":             "ansi-bright-white",
}

type vscodeColor struct {
	path, role, value string
}

func importVSCode(ctx context.Context, file string, data []byte, requestedBase, id string) ([]byte, []interchangeIssue, error) {
	data, err := normalizeJSONC(data)
	if err != nil {
		return nil, nil, err
	}
	root, err := parseInterchangeObject(data)
	if err != nil {
		return nil, nil, err
	}
	changes, issues, err := readVSCodeColors(root)
	if err != nil {
		return nil, issues, err
	}
	name, err := interchangeString(root, "name")
	if err != nil {
		return nil, issues, err
	}
	typ, err := interchangeString(root, "type")
	if err != nil {
		return nil, issues, err
	}
	scheme, contrast, err := vscodeAppearance(typ, requestedBase)
	if err != nil {
		return nil, issues, err
	}
	base := scaffoldBase(scheme, contrast)
	identity := importIdentity{ID: "", Name: name, Variant: "", Scheme: scheme, Contrast: contrast}
	family := newImportFamily(file, identity, id, base, make(map[string]string))
	return vetVSCodeColors(ctx, file, family, changes, issues)
}

func readVSCodeColors(root map[string]any) ([]vscodeColor, []interchangeIssue, error) {
	var issues []interchangeIssue
	for key, value := range root {
		if key == "name" || key == "type" || key == "colors" {
			continue
		}
		issues = appendVSCodeFieldIssues(issues, key, value)
	}
	colors, object := root["colors"].(map[string]any)
	if !object {
		return nil, issues, errors.New("VS Code theme requires a colors object")
	}
	var changes []vscodeColor
	for _, key := range slices.Sorted(maps.Keys(colors)) {
		path := jsonPointer("", "colors", key)
		role, mapped := vscodeColorRoles[key]
		if !mapped {
			issues = append(issues, interchangeIssue{path, issueUnmapped, "no Omniview role for this workbench color"})
			continue
		}
		color, ok := vscodeLiteralColor(colors[key])
		if !ok {
			issues = append(issues, interchangeIssue{path, issueUnmapped, "expected a literal #RGB, #RGBA, #RRGGBB or #RRGGBBAA color for " + role})
			continue
		}
		changes = append(changes, vscodeColor{path, role, color})
	}
	if len(changes) == 0 {
		return nil, issues, errors.New("no workbench color entries map to Omniview roles")
	}
	return changes, issues, nil
}

func appendVSCodeFieldIssues(issues []interchangeIssue, key string, value any) []interchangeIssue {
	path := jsonPointer("", key)
	switch key {
	case "$schema":
		return append(issues, interchangeIssue{path, issueUnmapped, "schema hints are not loaded"})
	case "tokenColors":
		const reason = "TextMate syntax rules have no workbench color mapping"
		rules, ok := value.([]any)
		if !ok {
			return append(issues, interchangeIssue{path, issueUnmapped, reason + "; external files are not loaded"})
		}
		for i := range rules {
			issues = append(issues, interchangeIssue{fmt.Sprintf("%s/%d", path, i), issueUnmapped, reason})
		}
		return issues
	case "semanticTokenColors":
		const reason = "semantic token selectors have no workbench color mapping"
		rules, ok := value.(map[string]any)
		if !ok {
			return append(issues, interchangeIssue{path, issueUnmapped, reason})
		}
		for selector := range rules {
			issues = append(issues, interchangeIssue{jsonPointer(path, selector), issueUnmapped, reason})
		}
		return issues
	case "include":
		return append(issues, interchangeIssue{path, issueUnmapped, "theme includes are not loaded; supply a standalone theme"})
	default:
		return append(issues, interchangeIssue{path, issueUnmapped, "not a workbench color or theme identity field"})
	}
}

func vscodeLiteralColor(value any) (string, bool) {
	color, ok := value.(string)
	if !ok || len(color) < shortRGBLen || color[0] != '#' {
		return "", false
	}
	switch len(color) {
	case shortRGBLen, shortRGBALen:
		var expanded [hexRGBALen]byte
		expanded[0] = '#'
		for i := 1; i < len(color); i++ {
			at := hex.EncodedLen(i)
			expanded[at-1], expanded[at] = color[i], color[i]
		}
		color = string(expanded[:1+hex.EncodedLen(len(color)-1)])
	case hexRGBLen, hexRGBALen:
	default:
		return "", false
	}
	var channels [rgbaChannels]byte
	_, err := hex.Decode(channels[:], []byte(color[1:]))
	return color, err == nil
}

func vscodeAppearance(typ, base string) (string, string, error) {
	if typ == "" {
		return vscodeBaseAppearance(base)
	}

	var scheme, contrast string
	switch typ {
	case schemeDark, "vs-dark":
		scheme, contrast = schemeDark, contrastNormal
	case schemeLight, "vs":
		scheme, contrast = schemeLight, contrastNormal
	case "hc", "hcDark", "hc-black":
		scheme, contrast = schemeDark, contrastHigh
	case "hcLight", slotHCLight:
		scheme, contrast = schemeLight, contrastHigh
	default:
		return "", "", fmt.Errorf("unsupported VS Code theme type %q", typ)
	}
	if base != "" && base != scaffoldBase(scheme, contrast) {
		return "", "", fmt.Errorf("--base %q conflicts with VS Code theme type %q", base, typ)
	}
	return scheme, contrast, nil
}

func vscodeBaseAppearance(base string) (string, string, error) {
	switch base {
	case builtinVoid:
		return schemeDark, contrastNormal, nil
	case builtinLight:
		return schemeLight, contrastNormal, nil
	case builtinHighContrastPrefix + schemeDark:
		return schemeDark, contrastHigh, nil
	case builtinHighContrastPrefix + schemeLight:
		return schemeLight, contrastHigh, nil
	case "":
		return "", "", errors.New("pass --base for a VS Code theme without a type")
	default:
		return "", "", errors.New("VS Code --base must be void, light, high-contrast-dark or high-contrast-light")
	}
}

func vetVSCodeColors(ctx context.Context, file string, family authorFamily, changes []vscodeColor, issues []interchangeIssue) ([]byte, []interchangeIssue, error) {
	selection := vscodeSelection{file: file, family: family, issues: issues, accepted: false}
	if err := selection.apply(ctx, changes); err != nil {
		return nil, selection.issues, err
	}
	output, err := encodeInterchange(selection.family)
	return output, selection.issues, err
}

type vscodeSelection struct {
	file     string
	family   authorFamily
	issues   []interchangeIssue
	accepted bool
}

// Try the complete mapping first so dependent paints can succeed together.
func (s *vscodeSelection) apply(ctx context.Context, changes []vscodeColor) error {
	failure, err := s.tryColors(ctx, changes)
	if err != nil || failure == "" {
		return err
	}
	baseFailure, err := s.tryColors(ctx, nil)
	if err != nil {
		return err
	}
	if baseFailure != "" {
		return fmt.Errorf("import base failed strict theme lint: %s", baseFailure)
	}
	if splitErr := s.divide(ctx, changes, failure); splitErr != nil {
		return splitErr
	}
	if !s.accepted {
		return errors.New("no mapped VS Code colors passed strict theme lint")
	}
	return nil
}

func (s *vscodeSelection) tryColors(ctx context.Context, batch []vscodeColor) (string, error) {
	colors := s.family.Variants[0].Colors
	for _, change := range batch {
		colors[change.role] = change.value
	}
	encoded, err := json.Marshal(s.family)
	if err != nil {
		return "", err
	}
	result, err := compileSource(ctx, singleFamilySource(interchangeOwner, s.file, encoded), false)
	if err != nil {
		return "", interchangeCompilerError(err)
	}
	if !result.Failed() {
		s.accepted = s.accepted || len(batch) != 0
		return "", nil
	}
	for _, change := range batch {
		delete(colors, change.role)
	}
	return interchangeLintErrors(result), nil
}

// Subdivide only failed batches, testing against the paints retained so far.
func (s *vscodeSelection) divide(ctx context.Context, batch []vscodeColor, failure string) error {
	if len(batch) == 1 {
		change := batch[0]
		s.issues = append(s.issues, interchangeIssue{change.path, "rejected", fmt.Sprintf("%s = %s failed strict lint: %s", change.role, change.value, failure)})
		return nil
	}
	const batchParts = 2
	n := len(batch) / batchParts
	for _, part := range [batchParts][]vscodeColor{batch[:n], batch[n:]} {
		partFailure, err := s.tryColors(ctx, part)
		if err != nil {
			return err
		}
		if partFailure == "" {
			continue
		}
		if splitErr := s.divide(ctx, part, partFailure); splitErr != nil {
			return splitErr
		}
	}
	return nil
}
