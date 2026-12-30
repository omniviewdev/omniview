package categories

import (
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/internal/keymap"
	"github.com/omniviewdev/plugin-sdk/settings"
)

const (
	// KeymapBindings is the commit id of the bindings document.
	KeymapBindings = "keymap.bindings"

	keymapDocumentLimit   = 256 << 10
	keymapRevisionLimit   = 1<<53 - 1
	keymapDefaultDocument = `{"version":2,"revision":0,"active":"omniview","schemes":[]}`
)

// Keymap holds what a person chose for the keys of the window: the active scheme, the schemes they made (a chord for a host command, or none, over the scheme each derives from) and the chords of the actions they accepted
// (the window's Keyboard page, ui-next/plugins/host/actions/KeyboardSettings.tsx, reads and writes it through the settings service). The host's
// built-in schemes are not in it: they are internal/keymap/schemes/*.json, which the native menu embeds and the window imports. The page has no
// description, and the setting is drawn nowhere by the generic Settings page: the Keyboard page edits it.
//
//nolint:gochecknoglobals // host setting declaration
var Keymap = settings.Category{
	ID:          "keymap",
	Label:       "Keymap",
	Description: "",
	Icon:        "LuKeyboard",
	Order:       orderKeymap,
	Settings: arrange(map[string]settings.Setting{
		"bindings": {
			ID:        "bindings",
			Label:     "Keyboard bindings",
			Type:      settings.Text,
			Default:   keymapDefaultDocument,
			Validator: validateKeymapDocument,
		},
	}, keymapRows()...),
}

// keymapRevision reads the envelope of a document: version 2, a revision that is a whole number a window can hold, the active scheme, and the schemes a person made with
// what each derives from (internal/keymap/document.go). What the bindings of a scheme hold is the window's: an entry the window cannot read is left out by it, as a damaged
// rule is by the visual rules, and never makes the document unusable.
func keymapRevision(text string) (int64, string) {
	if len(text) > keymapDocumentLimit {
		return 0, "The keyboard bindings are too large."
	}
	document, err := keymap.ParseDocument(text)
	if err != nil {
		return 0, "The keyboard bindings are not usable: " + err.Error() + "."
	}
	return document.Revision, ""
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
