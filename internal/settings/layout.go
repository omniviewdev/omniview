package categories

import (
	"encoding/json"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/plugin-sdk/settings"
)

const (
	// LayoutDocument is the commit id of the layout document.
	LayoutDocument = "layout.document"

	layoutDocumentLimit   = 256 << 10
	layoutDocumentVersion = 1
	layoutRevisionLimit   = 1<<53 - 1
	layoutDefaultDocument = `{"version":1,"revision":0,"lists":{},"details":{},"chrome":{}}`
)

// Layout holds the person's arrangement of a kind of resource and of the window's bars: one versioned document with the column
// choices of every list, the tab and section choices of every detail page, and the order of the bar items. The host's window is the
// only writer. Go reads no column: it keeps the envelope sound and the revision in step, and the window reads everything else.
//
//nolint:gochecknoglobals // host setting declaration
var Layout = settings.Category{
	ID:          "layout",
	Label:       "Layout",
	Description: "",
	Icon:        "LuLayoutTemplate",
	Parent:      "appearance", //nolint:goconst // ids of the declaration
	Order:       10,           //nolint:mnd // the bound of a percent setting
	Settings: arrange(map[string]settings.Setting{
		"document": {
			ID:        "document",
			Label:     "Layout",
			Type:      settings.Text,
			Default:   layoutDefaultDocument,
			Validator: validateLayoutDocument,
		},
	}, layoutRows...),
}

// layoutEnvelope is the part of the document Go reads.
type layoutEnvelope struct {
	version  int
	revision uint64
}

// readLayoutEnvelope reads the version and the revision of a document: a JSON object with both. Nothing else of it is read.
func readLayoutEnvelope(document string) (layoutEnvelope, bool) {
	none := layoutEnvelope{version: 0, revision: 0}
	var members map[string]json.RawMessage
	if json.Unmarshal([]byte(document), &members) != nil || members == nil {
		return none, false
	}
	var version int
	var revision uint64
	if json.Unmarshal(members["version"], &version) != nil || version < 1 {
		return none, false
	}
	if json.Unmarshal(members["revision"], &revision) != nil || revision > layoutRevisionLimit {
		return none, false
	}
	return layoutEnvelope{version: version, revision: revision}, true
}

// validateLayoutDocument accepts every document whose envelope is sound, whatever version it is: a document of a later version
// is kept for the build that reads it, and the window of this one leaves it as it is.
func validateLayoutDocument(value any) settings.ValidationResult {
	text, ok := value.(string)
	if !ok || len(text) > layoutDocumentLimit {
		return invalidLayoutDocument("The layout is too large.")
	}
	if _, sound := readLayoutEnvelope(text); !sound {
		return invalidLayoutDocument("The layout could not be read.")
	}
	return settings.ValidationResult{Valid: true, Code: validValueCode, Message: validValueMessage}
}

func invalidLayoutDocument(message string) settings.ValidationResult {
	return settings.ValidationResult{Valid: false, Code: "layout", Message: message}
}

// GuardLayout returns the commit guard of LayoutDocument. The window replaces one versioned document, so the guard
//   - refuses a document that is too large or has no sound envelope of version 1,
//   - refuses a stale window (revision must be the current one plus one).
//
// A reset to a fresh document passes. The guard reads no column, list, tab or section.
func GuardLayout() func(current, proposed any) error {
	return func(current, proposed any) error {
		next, ok := proposed.(string)
		if !ok || len(next) > layoutDocumentLimit {
			return status.Error(codes.InvalidArgument, "The layout is too large.")
		}
		after, sound := readLayoutEnvelope(next)
		if !sound || after.version != layoutDocumentVersion {
			return status.Error(codes.InvalidArgument, "The layout could not be read.")
		}
		previous, _ := current.(string)
		before, _ := readLayoutEnvelope(previous)
		if after.revision != before.revision+1 {
			return status.Error(codes.Aborted, "The layout changed in another window. Try again.")
		}
		return nil
	}
}
