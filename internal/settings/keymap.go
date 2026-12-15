package categories

import (
	"encoding/json"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/plugin-sdk/settings"
)

const (
	// KeymapBindings is the commit id of the bindings document.
	KeymapBindings = "keymap.bindings"

	keymapDocumentLimit   = 256 << 10
	keymapRevisionLimit   = 1<<53 - 1
	keymapDocumentVersion = 1
	keymapDefaultDocument = `{"version":1,"revision":0,"bindings":[]}`
)

// Keymap holds what a person chose for the keys of the window: a chord for a host command, or none, and the chords of the actions they accepted
// (the window's Keyboard page, ui-next/plugins/host/actions/KeyboardSettings.tsx, reads and writes it through the settings service). The host's
// defaults are not in it: they are internal/keymap/defaults.json, which the native menu embeds and the window imports. The page has no
// description, and the setting is drawn nowhere by the generic Settings page: the Keyboard page edits it.
//
//nolint:gochecknoglobals // host setting declaration
var Keymap = settings.Category{
	ID:          "keymap",
	Label:       "Keyboard",
	Description: "",
	Icon:        "LuKeyboard",
	Settings: map[string]settings.Setting{
		"bindings": {
			ID:        "bindings",
			Label:     "Keyboard bindings",
			Type:      settings.Text,
			Default:   keymapDefaultDocument,
			Validator: validateKeymapDocument,
		},
	},
}

// keymapRevision reads the envelope of a document: version 1, a revision that is a whole number a window can hold, and a list of bindings. What the
// bindings hold is the window's: an entry the window cannot read is left out by it, as a damaged rule is by the visual rules, and never makes the
// document unusable.
func keymapRevision(text string) (int64, string) {
	if len(text) > keymapDocumentLimit {
		return 0, "The keyboard bindings are too large."
	}
	var envelope map[string]json.RawMessage
	if json.Unmarshal([]byte(text), &envelope) != nil {
		return 0, "The keyboard bindings are not a document."
	}
	var version int
	var revision int64
	var bindings []json.RawMessage
	if json.Unmarshal(envelope["version"], &version) != nil || version != keymapDocumentVersion {
		return 0, "The keyboard bindings are of a version this build does not read."
	}
	if json.Unmarshal(envelope["revision"], &revision) != nil || revision < 0 || revision > keymapRevisionLimit {
		return 0, "The keyboard bindings have no revision."
	}
	if json.Unmarshal(envelope["bindings"], &bindings) != nil || bindings == nil {
		return 0, "The keyboard bindings are not a list."
	}
	return revision, ""
}

func validateKeymapDocument(value any) settings.ValidationResult {
	text, ok := value.(string)
	if !ok {
		return invalidKeymapDocument("The keyboard bindings are not a document.")
	}
	if _, problem := keymapRevision(text); problem != "" {
		return invalidKeymapDocument(problem)
	}
	return settings.ValidationResult{Valid: true, Code: validValueCode, Message: validValueMessage}
}

func invalidKeymapDocument(message string) settings.ValidationResult {
	return settings.ValidationResult{Valid: false, Code: "keymap", Message: message}
}

// GuardKeymap is the commit guard of KeymapBindings. The window replaces one versioned document, so the guard takes the envelope alone and
// refuses a stale window: the revision must be the current one plus one. The size is at most 256 KiB.
func GuardKeymap(current, proposed any) error {
	next, ok := proposed.(string)
	if !ok {
		return status.Error(codes.InvalidArgument, "The keyboard bindings are not a document.")
	}
	after, problem := keymapRevision(next)
	if problem != "" {
		return status.Error(codes.InvalidArgument, problem)
	}
	previous, _ := current.(string)
	before, _ := keymapRevision(previous)
	if after != before+1 {
		return status.Error(codes.Aborted, "Keyboard bindings changed in another window. Review them and try again.")
	}
	return nil
}
