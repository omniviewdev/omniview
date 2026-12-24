package devtools

import (
	"encoding/json"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
)

// maxNesting is how many AppErrors deep a summary looks: an AppError's detail
// may be the JSON of the one it wraps, and the host nests no deeper.
const maxNesting = 4

// summary is one line that says why something failed: the host's title of the
// failure and the first line of its cause. The host's errors say themselves as
// JSON (an AppError's text, and the detail of one that wraps another), which
// no reader should see; they come with a prefix too (`plugin lifecycle reload:
// {...}`), the host's way of saying where, which is not why.
func summary(text string) string {
	title := ""
	line := firstLine(text)
	for range maxNesting {
		var app apperror.AppError
		start := strings.IndexByte(line, '{')
		if start < 0 || json.NewDecoder(strings.NewReader(line[start:])).Decode(&app) != nil || app.Title == "" {
			break
		}
		if title == "" {
			title = app.Title
		}
		line = firstLine(app.Detail)
		if line == "" {
			line = app.Title
		}
	}
	switch {
	case title == "" || line == title:
		return line
	case line == "":
		return title
	default:
		return title + ": " + line
	}
}

// firstLine is the first line of text that says something: not blank, and not
// the "# package" heading the Go compiler puts before its errors.
func firstLine(text string) string {
	for line := range strings.SplitSeq(text, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" && !strings.HasPrefix(trimmed, "# ") {
			return trimmed
		}
	}
	return ""
}
