package actions

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
)

// The words of a plan's lines, which are the host's alone. A name or a value of an object or a plugin is written bare
// only where it cannot be read as more than itself, and quoted as data everywhere else.

var plainWord = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

// hostWord tells whether word is what the host says in the place of a value: a value that is one keeps its quotes.
func hostWord(word string) bool {
	return word == "nothing" || word == "removed"
}

// namePlanned names each line of one object as a person reads it: an annotation or a label of the object by its key, and
// any other field by its whole path, so that no line can be taken for a change of another field. An annotation's or a
// label's value is a string, so it is written without quotes where it is a plain word.
func namePlanned(rows []access.Change) {
	for i := range rows {
		row := &rows[i]
		steps := planSteps(row.Path)
		if len(steps) == 3 && steps[0] == "metadata" && (steps[1] == "annotations" || steps[1] == "labels") {
			row.Name = strings.TrimSuffix(steps[1], "s") + " " + plainName(steps[2])
			row.Before, row.After = bareValue(row.Before), bareValue(row.After)
			continue
		}
		row.Name = dotted(steps)
	}
}

func dotted(steps []string) string {
	var path strings.Builder
	for i, step := range steps {
		switch {
		case !plainWord.MatchString(step) || strings.ContainsAny(step, "./"):
			path.WriteString("[" + quotedData(step) + "]")
		case i > 0:
			path.WriteString("." + step)
		default:
			path.WriteString(step)
		}
	}
	return path.String()
}

func plainName(name string) string {
	if plainWord.MatchString(name) {
		return name
	}
	return quotedData(name)
}

func quotedData(text string) string {
	encoded, _ := json.Marshal(text) //nolint:errchkjson // A string always encodes.
	return escapedText(encoded)
}

// bareValue takes the quotes off a string that is one plain word, and no word of the host's.
func bareValue(shown string) string {
	word, isString := strings.CutPrefix(shown, `"`)
	word, ends := strings.CutSuffix(word, `"`)
	if !isString || !ends || !plainWord.MatchString(word) || hostWord(word) {
		return shown
	}
	return word
}
