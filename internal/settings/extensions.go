package categories

import (
	"encoding/json"
	"strings"

	"github.com/omniviewdev/plugin-sdk/settings"
)

const (
	// maxDisabledExtensions is how many contributions the list of turned-off extensions can name.
	maxDisabledExtensions = 1024
	// maxDisabledExtensionsBytes is the longest text the list is kept as.
	maxDisabledExtensionsBytes = 64 << 10
	// maxExtensionSegment is the longest plugin or offer ID.
	maxExtensionSegment = 128
	// settingExtensionsEnabled and settingExtensionsDisabled are the IDs of the two switches in the extensions category.
	settingExtensionsEnabled  = "enabled"
	settingExtensionsDisabled = "disabled"
)

// Extensions holds the two recovery switches of UI extension points (decision A28): nothing is off until a person turns it
// off, and nothing asks them anything. The window reads both through the settings service and applies them as they change.
//
//nolint:gochecknoglobals // we're providing this as a package level variable
var Extensions = settings.Category{
	ID:          "extensions",
	Label:       "Extensions",
	Description: "What plugins add to other plugins' pages",
	Icon:        "LuPuzzle",
	Groups:      extensionsGroups(),
	Order:       orderExtensions,
	Settings: arrange(map[string]settings.Setting{
		settingExtensionsEnabled: {
			ID:          settingExtensionsEnabled,
			Label:       "Allow plugin extensions",
			Description: "Let plugins add tabs, menu items, sections and pages to other plugins. Turn off to recover from a misbehaving extension. Starting Omniview with OMNIVIEW_DISABLE_UI_EXTENSIONS=1 turns them off whatever this says.",
			Type:        settings.Toggle,
			Default:     true,
		},
		settingExtensionsDisabled: {
			ID:          settingExtensionsDisabled,
			Label:       "Turned-off extensions",
			Description: "Managed on the Extensions page.",
			Type:        settings.Text,
			Default:     "[]",
			Validator:   validateDisabledExtensions,
		},
	}, extensionsRows()...),
}

// extensionSegment reports whether text is one segment of an extension ID: the rule of the manifest decoder
// (packages/omniviewdev-runtime/src/ui/extensions/wire.ts, isSegment) and of the native inventory (extensionSegment).
func extensionSegment(text string) bool {
	if text == "" || len(text) > maxExtensionSegment || text == "constructor" || text == "prototype" {
		return false
	}
	for i := range len(text) {
		c := text[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || i > 0 && (c == '.' || c == '-' || c == '_') {
			continue
		}
		return false
	}
	return true
}

// validateDisabledExtensions accepts a JSON list of distinct "<plugin>/<offer>" IDs, at most 1024 of them in at most 64 KiB.
// The list is a person's own record of what to leave out, so an ID that no installed plugin has is as good as any other.
func validateDisabledExtensions(value any) settings.ValidationResult {
	invalid := settings.ValidationResult{
		Valid:   false,
		Code:    "disabled_extensions",
		Message: "Enter a JSON list of up to 1024 different plugin/offer IDs.",
	}
	text, ok := value.(string)
	if !ok || len(text) > maxDisabledExtensionsBytes {
		return invalid
	}
	var ids []string
	// A JSON null is no list: it leaves ids nil, and an empty list does not.
	if err := json.Unmarshal([]byte(text), &ids); err != nil || ids == nil || len(ids) > maxDisabledExtensions {
		return invalid
	}
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		plugin, offer, found := strings.Cut(id, "/")
		if !found || !extensionSegment(plugin) || !extensionSegment(offer) {
			return invalid
		}
		if _, repeated := seen[id]; repeated {
			return invalid
		}
		seen[id] = struct{}{}
	}
	return settings.ValidationResult{Valid: true, Code: validValueCode, Message: validValueMessage}
}
