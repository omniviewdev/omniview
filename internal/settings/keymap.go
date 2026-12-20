package categories

import (
	"encoding/json"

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

// migrateKeymapV1 is the migration of the keymap category from version 1 of the document to version 2: what a person bound becomes the scheme "custom", derived from the root
// scheme, which is active when it holds anything; an empty document leaves the root scheme active. The revision and every chord are kept, and a document of another version
// (or one that is no document) is left as it is, to be refused or replaced by the commit that reads it.
func migrateKeymapV1(values map[string]any) (map[string]any, bool) {
	text, ok := values["bindings"].(string)
	if !ok {
		return values, false
	}
	migrated, changed := migrateKeymapDocumentV1(text)
	if !changed {
		return values, false
	}
	out := make(map[string]any, len(values))
	for key, value := range values {
		out[key] = value
	}
	out["bindings"] = migrated
	return out, true
}

type keymapV1Entry struct {
	Kind    string  `json:"kind"`
	Command string  `json:"command"`
	Chord   *string `json:"chord"`
}

func migrateKeymapDocumentV1(text string) (string, bool) {
	var legacy struct {
		Version  int               `json:"version"`
		Revision int64             `json:"revision"`
		Bindings []json.RawMessage `json:"bindings"`
	}
	if json.Unmarshal([]byte(text), &legacy) != nil || legacy.Version != keymap.LegacyDocumentVersion || legacy.Bindings == nil {
		return "", false
	}
	commands := make([]map[string]any, 0, len(legacy.Bindings))
	actions := make([]json.RawMessage, 0)
	// A command is chosen once in a version 1 document; a second entry, which the window left out as a collision, is left out here too.
	held := map[string]int{}
	var order []keymapV1Entry
	for _, raw := range legacy.Bindings {
		var entry keymapV1Entry
		if json.Unmarshal(raw, &entry) != nil {
			continue
		}
		switch {
		case entry.Kind == "command" && entry.Command != "" && (entry.Chord == nil || keymap.ChordParses(*entry.Chord)):
			held[entry.Command]++
			order = append(order, entry)
		case entry.Kind == "action":
			actions = append(actions, raw)
		}
	}
	for _, entry := range order {
		if held[entry.Command] != 1 {
			continue
		}
		chords := []string{}
		if entry.Chord != nil {
			chords = append(chords, *entry.Chord)
		}
		commands = append(commands, map[string]any{"command": entry.Command, "chords": chords})
	}
	document := map[string]any{"version": keymap.DocumentVersion, "revision": legacy.Revision, "active": keymap.RootScheme, "schemes": []any{}}
	if len(commands) > 0 || len(actions) > 0 {
		scheme := map[string]any{"id": "custom", "title": "Custom", "parent": keymap.RootScheme, "bindings": commands}
		if len(actions) > 0 {
			scheme["actions"] = actions
		}
		document["active"] = "custom"
		document["schemes"] = []any{scheme}
	}
	out, err := json.Marshal(document)
	if err != nil {
		return "", false
	}
	return string(out), true
}

// MigrateKeymapValues is the migration of the keymap category, registered with the settings service.
func MigrateKeymapValues(values map[string]any) (map[string]any, bool) {
	return migrateKeymapV1(values)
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
