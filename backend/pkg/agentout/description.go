package agentout

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// TooLong is what stands for a description of more than [TextBytes].
const TooLong = "Description too long to show."

// Clean is text that a plugin wrote, as it stands in a list that an agent reads: a description, or a name or a title in a
// line of the host's. What hides or moves other text is left out (the control characters, as [Canonical] says, and every
// format character, so the invisible ones too), every break of a line is a line feed, its credentials are removed, the tags
// of the envelope are defused as [Plain] says, and it is cut to limit bytes. Text with nothing to clean comes back byte for
// byte. A text of more than [TextBytes] is not shown: [TooLong] stands for it.
//
// The whole text is read before any of it is cut. A credential that it holds as it is shown is replaced where it stands, and
// a document of JSON is redacted by its keys and string by string. Where another way of reading it (with a space for what is
// invisible, with the escapes of JSON written out, by the keys of a document that stands within it) finds a credential that
// this leaves in place, where a match reaches across a line break, and where the text is more than is read, none of it is
// shown.
//
// What this hides is a credential written in these forms. It does not defeat an author who encodes one on purpose, with
// percent encoding, entities of HTML, base64 or what only looks like JSON.
//
// The text is cleaned on its own. A caller that adds a sentence of the host adds it afterwards, on a line of its own: a
// pattern that reads the end of the plugin's text as the start of a credential then has nothing of the host's to take, here
// or in a later redaction, which reads line by line.
func Clean(text string, limit int) string {
	if len(text) > TextBytes {
		return cutBytes(TooLong, limit)
	}
	return cleaned(text, limit, asWritten)
}

// Inline is [Clean] for text that stands inside a line that the host writes, a title or a name in a sentence: what would
// break the line is a space. A name of more than [TextBytes] is none, so that what stands for a missing name stands for it.
func Inline(text string, limit int) string { return cleaned(text, limit, oneLine) }

// Label is [Inline] for a name or a title of an entry: its words with one space between each two, at most [LabelBytes].
func Label(text string) string { return cleaned(text, LabelBytes, words) }

// ShownAsIs says whether an identifier, which a caller sends back to name a thing, can be shown as it is: at most limit
// bytes of valid UTF-8, with nothing that normalising leaves out or rewrites, a control or format character, a separator
// of lines or a tag of the envelope. One that cannot is not offered: shown otherwise it would name nothing, or name two
// things alike. An identifier is not a credential, so what it reads like changes nothing.
func ShownAsIs(id string, limit int) bool {
	return len(id) <= limit && utf8.ValidString(id) && !strings.ContainsFunc(id, rewrittenInAnID) && namedTagAt(id) < 0
}

// rewrittenInAnID says whether r is a character that normalising leaves out of a line or writes as another.
func rewrittenInAnID(r rune) bool {
	if r >= ' ' && r < del {
		return false
	}
	return droppedRune(r) || unicode.Is(unicode.Cf, r) || r == lineSeparator || r == paragraphSeparator
}

// Description is [Clean] for the description of a tool, an action, a resource, a prompt or an argument: with no space at
// either end, and at most [DescriptionBytes].
func Description(text string) string {
	// The length first: what is too long is not looked at.
	if len(text) > TextBytes {
		return TooLong
	}
	return strings.TrimSpace(Clean(strings.TrimSpace(text), DescriptionBytes))
}

// cleaned is text read whole and redacted, then laid out and cut: nothing that follows the redaction changes what a
// credential is.
func cleaned(text string, limit int, layout func(string) string) string {
	if text == "" || len(text) > TextBytes {
		return ""
	}
	var r reading
	return cutBytes(Plain(layout(r.redacted(text))), limit)
}

// dropFormat leaves the format characters of Unicode out.
func dropFormat(r rune) rune {
	if unicode.Is(unicode.Cf, r) {
		return -1
	}
	return r
}

// asWritten leaves the lines of a text as they are.
func asWritten(text string) string { return text }

// oneLine writes a line break and a tab, the control characters that [Canonical] keeps, as a space.
func oneLine(text string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return ' '
		}
		return r
	}, text)
}

// words is the words of a text with one space between each two.
func words(text string) string { return strings.Join(strings.Fields(text), " ") }

// cutBytes is the first n bytes of text, fewer when n is inside a character.
func cutBytes(text string, n int) string {
	if len(text) <= n {
		return text
	}
	for n > 0 && !utf8.RuneStart(text[n]) {
		n--
	}
	return text[:n]
}
