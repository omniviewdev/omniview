package resource

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
	"golang.org/x/text/unicode/norm"

	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

// connectionHues are the colours a connection is given by default, in the order they are tried. None of them says a status: orange, green
// and red are a person's choice only.
//
//nolint:gochecknoglobals // A constant table.
var connectionHues = [...]visuals.Tone{visuals.ToneBlue, visuals.TonePurple, visuals.ToneTeal, visuals.TonePink, visuals.ToneNeutral}

// connectionWords are the words of a connection's name. Of a path the first part counts, and under an address or an ARN (a colon in the
// first part) the last; after an @, what follows it.
func connectionWords(name string) []string {
	parts := strings.FieldsFunc(strings.TrimSpace(name), func(r rune) bool { return r == '/' })
	if len(parts) == 0 {
		return nil
	}
	part := parts[0]
	if strings.ContainsRune(part, ':') {
		part = parts[len(parts)-1]
	}
	part = part[strings.LastIndexByte(part, '@')+1:]
	return strings.FieldsFunc(part, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("._:-", r) })
}

// connectionLetters are the letters of a connection that a person gave none: the first of each of the last two words, where a last word
// that ends in a digit gives the digit. One word gives its first two.
func connectionLetters(words []string) string {
	shown := make([][]string, 0, len(words))
	for _, word := range words {
		if characters := shownCharacters(word); len(characters) > 0 {
			shown = append(shown, characters)
		}
	}
	if len(shown) == 0 {
		return "?"
	}
	last := shown[len(shown)-1]
	first, second := last[0], ""
	if len(shown) > 1 {
		first, second = shown[len(shown)-2][0], last[0]
	} else if len(last) > 1 {
		second = last[1]
	}
	const short = 2 // a word this short is shown whole
	if end := last[len(last)-1]; len(end) == 1 && end[0] >= '0' && end[0] <= '9' && (len(shown) > 1 || len(last) > short) {
		second = end
	}
	return norm.NFC.String(upperLetter(first) + upperLetter(second))
}

// upperLetter is a character in upper case, with as many of its marks as half of what a person's letters may have.
func upperLetter(character string) string {
	upper := norm.NFC.String(strings.ToUpper(character))
	runes := 0
	for at := range upper {
		if runes == maxConnectionLetterRunes/maxConnectionLetters {
			return upper[:at]
		}
		runes++
	}
	return upper
}

// shownCharacters are the characters of a word as a person sees them, whole: a flag or a letter with its marks is one. What draws nothing
// and what is only punctuation or a mark is left out.
func shownCharacters(word string) []string {
	var out []string
	for graphemes := uniseg.NewGraphemes(word); graphemes.Next(); {
		character := strings.Map(func(r rune) rune {
			if isFormatCharacter(r) || unicode.IsControl(r) {
				return -1
			}
			return r
		}, graphemes.Str())
		if base, _ := utf8.DecodeRuneInString(character); character != "" && showsAsText(base) && !unicode.IsPunct(base) {
			out = append(out, character)
		}
	}
	return out
}

// connectionHueStart is where the search for a connection's hue starts: FNV-1a of its name with a final mix.
func connectionHueStart(name string) int {
	const offset, prime, mix = 2166136261, 16777619, 2246822519
	hash := uint32(offset)
	for _, r := range norm.NFC.String(strings.TrimSpace(name)) {
		hash = (hash ^ uint32(r)) * prime //nolint:gosec // A rune is never negative.
	}
	hash = (hash ^ hash>>15) * mix
	return int((hash ^ hash>>13) % uint32(len(connectionHues)))
}

// facedConnection is a listed connection for its default face. hue is empty for one that has none yet.
type facedConnection struct {
	id, name string
	hue      visuals.Tone
}

// giveConnectionHues gives every connection that has no hue the first one, from connectionHueStart on, that no sibling (a connection of
// the same words but the last) and no connection of the same letters has. A hue that a connection has is never changed. The connections
// without one are taken in the order of their names, so that one list gives one result on every machine.
func giveConnectionHues(connections []facedConnection) {
	type group struct{ letters, stem string }
	taken := make(map[group]map[visuals.Tone]bool, len(connections))
	groups := func(name string) (group, group) {
		words := connectionWords(name)
		letters := group{letters: connectionLetters(words), stem: ""}
		if len(words) < 2 { //nolint:mnd // One word has no siblings.
			return letters, letters
		}
		return letters, group{letters: "", stem: strings.Join(words[:len(words)-1], "-")}
	}
	take := func(name string, hue visuals.Tone) {
		letters, stem := groups(name)
		for _, key := range []group{letters, stem} {
			if taken[key] == nil {
				taken[key] = make(map[visuals.Tone]bool, len(connectionHues))
			}
			taken[key][hue] = true
		}
	}
	fresh := make([]*facedConnection, 0, len(connections))
	for i := range connections {
		if connections[i].hue != "" {
			take(connections[i].name, connections[i].hue)
		} else {
			fresh = append(fresh, &connections[i])
		}
	}
	slices.SortFunc(fresh, func(a, b *facedConnection) int { return cmp.Or(cmp.Compare(a.name, b.name), cmp.Compare(a.id, b.id)) })
	for _, connection := range fresh {
		letters, stem := groups(connection.name)
		start := connectionHueStart(connection.name)
		free := func(keys ...group) visuals.Tone {
			for step := range connectionHues {
				hue := connectionHues[(start+step)%len(connectionHues)]
				if !slices.ContainsFunc(keys, func(key group) bool { return taken[key][hue] }) {
					return hue
				}
			}
			return ""
		}
		connection.hue = cmp.Or(free(letters, stem), free(letters), connectionHues[start])
		take(connection.name, connection.hue)
	}
}
