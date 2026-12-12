package cli

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
)

// These are workbench color IDs, not TextMate or semantic token selectors.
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
	"textLink.foreground":                   "link",
	"focusBorder":                           "focus-ring",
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
	"terminal.ansiBlack":                    "ansi-black",
	"terminal.ansiRed":                      "ansi-red",
	"terminal.ansiGreen":                    "ansi-green",
	"terminal.ansiYellow":                   "ansi-yellow",
	"terminal.ansiBlue":                     "ansi-blue",
	"terminal.ansiMagenta":                  "ansi-magenta",
	"terminal.ansiCyan":                     "ansi-cyan",
	"terminal.ansiWhite":                    "ansi-white",
	"terminal.ansiBrightBlack":              "ansi-bright-black",
	"terminal.ansiBrightRed":                "ansi-bright-red",
	"terminal.ansiBrightGreen":              "ansi-bright-green",
	"terminal.ansiBrightYellow":             "ansi-bright-yellow",
	"terminal.ansiBrightBlue":               "ansi-bright-blue",
	"terminal.ansiBrightMagenta":            "ansi-bright-magenta",
	"terminal.ansiBrightCyan":               "ansi-bright-cyan",
	"terminal.ansiBrightWhite":              "ansi-bright-white",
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
	family := newImportFamily(file, importIdentity{Name: name, Scheme: scheme, Contrast: contrast}, id, base, make(map[string]string))
	return vetVSCodeColors(ctx, file, family, changes, issues)
}

func readVSCodeColors(root map[string]any) ([]vscodeColor, []interchangeIssue, error) {
	var issues []interchangeIssue
	for key, value := range root {
		if key == "name" || key == "type" || key == "colors" {
			continue
		}
		path := "/" + pointerEscape.Replace(key)
		switch key {
		case "$schema":
			issues = append(issues, interchangeIssue{path, "unmapped", "schema hints are not loaded"})
		case "tokenColors":
			const reason = "TextMate syntax rules have no workbench color mapping"
			if rules, ok := value.([]any); ok {
				for i := range rules {
					issues = append(issues, interchangeIssue{fmt.Sprintf("%s/%d", path, i), "unmapped", reason})
				}
			} else {
				issues = append(issues, interchangeIssue{path, "unmapped", reason + "; external files are not loaded"})
			}
		case "semanticTokenColors":
			const reason = "semantic token selectors have no workbench color mapping"
			if rules, ok := value.(map[string]any); ok {
				for selector := range rules {
					issues = append(issues, interchangeIssue{path + "/" + pointerEscape.Replace(selector), "unmapped", reason})
				}
			} else {
				issues = append(issues, interchangeIssue{path, "unmapped", reason})
			}
		case "include":
			issues = append(issues, interchangeIssue{path, "unmapped", "theme includes are not loaded; supply a standalone theme"})
		default:
			issues = append(issues, interchangeIssue{path, "unmapped", "not a workbench color or theme identity field"})
		}
	}
	colors, ok := root["colors"].(map[string]any)
	if !ok {
		return nil, issues, fmt.Errorf("VS Code theme requires a colors object")
	}
	var changes []vscodeColor
	for _, key := range slices.Sorted(maps.Keys(colors)) {
		path := "/colors/" + pointerEscape.Replace(key)
		role, mapped := vscodeColorRoles[key]
		if !mapped {
			issues = append(issues, interchangeIssue{path, "unmapped", "no Omniview role for this workbench color"})
			continue
		}
		color, ok := vscodeLiteralColor(colors[key])
		if !ok {
			issues = append(issues, interchangeIssue{path, "unmapped", "expected a literal #RGB, #RGBA, #RRGGBB or #RRGGBBAA color for " + role})
			continue
		}
		changes = append(changes, vscodeColor{path, role, color})
	}
	if len(changes) == 0 {
		return nil, issues, fmt.Errorf("no workbench color entries map to Omniview roles")
	}
	return changes, issues, nil
}

func vscodeLiteralColor(value any) (string, bool) {
	color, ok := value.(string)
	if !ok || len(color) < 4 || color[0] != '#' {
		return "", false
	}
	switch len(color) {
	case 4, 5:
		var expanded [9]byte
		expanded[0] = '#'
		for i := 1; i < len(color); i++ {
			expanded[2*i-1], expanded[2*i] = color[i], color[i]
		}
		color = string(expanded[:2*len(color)-1])
	case 7, 9:
	default:
		return "", false
	}
	var channels [4]byte
	_, err := hex.Decode(channels[:], []byte(color[1:]))
	return color, err == nil
}

func vscodeAppearance(typ, base string) (scheme, contrast string, err error) {
	if typ == "" {
		switch base {
		case "void":
			return "dark", "normal", nil
		case "light":
			return "light", "normal", nil
		case "high-contrast-dark":
			return "dark", "high", nil
		case "high-contrast-light":
			return "light", "high", nil
		case "":
			return "", "", fmt.Errorf("pass --base for a VS Code theme without a type")
		default:
			return "", "", fmt.Errorf("VS Code --base must be void, light, high-contrast-dark or high-contrast-light")
		}
	}

	var expected string
	switch typ {
	case "dark", "vs-dark":
		expected, scheme, contrast = "void", "dark", "normal"
	case "light", "vs":
		expected, scheme, contrast = "light", "light", "normal"
	case "hc", "hcDark", "hc-black":
		expected, scheme, contrast = "high-contrast-dark", "dark", "high"
	case "hcLight", "hc-light":
		expected, scheme, contrast = "high-contrast-light", "light", "high"
	default:
		return "", "", fmt.Errorf("unsupported VS Code theme type %q", typ)
	}
	if base != "" && base != expected {
		return "", "", fmt.Errorf("--base %q conflicts with VS Code theme type %q", base, typ)
	}
	return scheme, contrast, nil
}

// Try the complete mapping first so dependent paints can succeed together.
// Subdivide only failed batches; every retained batch passes with the paints
// retained so far, and each dropped color gets the compiler's actual reason.
func vetVSCodeColors(ctx context.Context, file string, family authorFamily, changes []vscodeColor, issues []interchangeIssue) ([]byte, []interchangeIssue, error) {
	colors := family.Variants[0].Colors
	var accepted int
	try := func(batch []vscodeColor) (string, error) {
		for _, change := range batch {
			colors[change.role] = change.value
		}
		encoded, err := json.Marshal(family)
		if err != nil {
			return "", err
		}
		input := source{owner: interchangeOwner, families: []SourceFamily{{File: file, Family: encoded}}}
		result, err := compileSource(ctx, input, false)
		if err != nil {
			return "", interchangeCompilerError(err)
		}
		if !result.Failed() {
			accepted += len(batch)
			return "", nil
		}
		for _, change := range batch {
			delete(colors, change.role)
		}
		return interchangeLintErrors(result), nil
	}
	var divide func([]vscodeColor, string) error
	divide = func(batch []vscodeColor, failure string) error {
		if len(batch) == 1 {
			change := batch[0]
			issues = append(issues, interchangeIssue{change.path, "rejected", fmt.Sprintf("%s = %s failed strict lint: %s", change.role, change.value, failure)})
			return nil
		}
		n := len(batch) / 2
		for _, part := range [2][]vscodeColor{batch[:n], batch[n:]} {
			failure, err := try(part)
			if err != nil {
				return err
			}
			if failure != "" {
				if err := divide(part, failure); err != nil {
					return err
				}
			}
		}
		return nil
	}
	failure, err := try(changes)
	if err != nil {
		return nil, issues, err
	}
	if failure != "" {
		baseFailure, err := try(nil)
		if err != nil {
			return nil, issues, err
		}
		if baseFailure != "" {
			return nil, issues, fmt.Errorf("import base failed strict theme lint: %s", baseFailure)
		}
		if err := divide(changes, failure); err != nil {
			return nil, issues, err
		}
		if accepted == 0 {
			return nil, issues, fmt.Errorf("no mapped VS Code colors passed strict theme lint")
		}
	}
	output, err := encodeInterchange(family)
	return output, issues, err
}
