package actions

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/textfold"
)

const (
	// connectionLabelRunes bounds the name of a connection in a question.
	connectionLabelRunes = 128
	// connectionLabelWhole is how long a name is sure to be drawn whole: the window clips one at two lines.
	connectionLabelWhole = 40
)

// ConnectionLabel is what a question calls a connection, and whether its id must stand beside that. names is what the host
// calls every connection of the plugin, by id. The id is left out only where the name says which connection it is: not where
// the list has no such connection (or could not be read), where another one has a name that is drawn the same, where the name has a
// character outside ASCII, which can be drawn as one of ASCII, where it is too long to be sure to be drawn whole, and where there is none that may be shown. Then the label is the id.
func ConnectionLabel(id string, names map[string]string) (string, bool) {
	name, listed := names[id]
	label, named := apperror.PublicText(name, connectionLabelRunes)
	if !listed || !named {
		return id, true
	}
	if utf8.RuneCountInString(label) > connectionLabelWhole || !textfold.IsASCII(label) {
		return label, true
	}
	drawn := drawnAs(label)
	for other, called := range names {
		if other == id {
			continue
		}
		shown, ok := apperror.PublicText(called, connectionLabelRunes)
		if !ok {
			shown = other
		}
		if drawnAs(shown) == drawn {
			return label, true
		}
	}
	return label, false
}

// asciiLookAlikes folds the characters of ASCII that a face draws alike, once letter case is gone: I l 1 | and O 0.
var asciiLookAlikes = strings.NewReplacer("i", "l", "1", "l", "|", "l", "0", "o") //nolint:gochecknoglobals // A table.

// drawnAs is the form in which two names that a person cannot tell apart are one: without letter case, with the look-alikes of
// ASCII folded, and with every character that is drawn as a blank as one space.
func drawnAs(label string) string {
	return asciiLookAlikes.Replace(textfold.Fold(strings.Join(strings.FieldsFunc(label, func(r rune) bool {
		switch r {
		case '\u115f', '\u1160', '\u2800', '\u3164', '\uffa0': // Letters and a pattern with no ink.
			return true
		}
		return unicode.IsSpace(r)
	}), " ")))
}
