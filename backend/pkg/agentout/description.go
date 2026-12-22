package agentout

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/internal/devdiag"
)

// maxCleanBytes is the most of one text of a plugin that is read. A longer one is not shown: cut before it is redacted, it
// could lose what names a credential in it, and the SDK lets a descriptor hold far more than this.
const maxCleanBytes = 256 << 10

// separator stands, while a text is read, where something invisible stands between two words. The patterns take it for a
// space, and no text that is read holds it for anything else (see asRead).
const separator = '\f'

// Clean is text that a plugin wrote, as it stands in a list that an agent reads: a description, or a name or a title in a
// line of the host's. What hides or moves other text is left out (the control characters, as [Canonical] says, and every
// format character, so the invisible ones too), its credentials are removed, the tags of the envelope are defused as
// [Plain] says, and it is cut to limit bytes. Text with nothing to clean comes back byte for byte. A text of more than
// 256 KiB is not shown.
//
// The whole text is read, and it is redacted for the last time as it is shown: nothing changes it after that but the cut.
// A document of JSON is redacted by its keys and string by string, never as flat text, which would change what it says.
//
// The text is cleaned on its own. A caller that adds a sentence of the host adds it afterwards, on a line of its own: a
// pattern that reads the end of the plugin's text as the start of a credential then has nothing of the host's to take, here
// or in a later redaction, which reads line by line.
func Clean(text string, limit int) string { return cleaned(text, limit, asWritten) }

// Inline is [Clean] for text that stands inside a line that the host writes, a title or a name in a sentence: what would
// break the line is a space.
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
	return droppedRune(r) || unicode.Is(unicode.Cf, r) || r == lineSeparator || r == paragraphSeparator
}

// Description is [Clean] for the description of a tool, an action, a resource, a prompt or an argument: with no space at
// either end, and at most [DescriptionBytes].
func Description(text string) string {
	return strings.TrimSpace(Clean(strings.TrimSpace(text), DescriptionBytes))
}

// cleaned is text read whole, redacted, laid out, redacted again as it is shown and then cut.
func cleaned(text string, limit int, layout func(string) string) string {
	if text == "" || len(text) > maxCleanBytes {
		return ""
	}
	redact := redactAsRead
	if document, ok := asDocument(text); ok {
		text, redact = document, redactAsDocument
	}
	shown := Plain(layout(normalise(redact(text))))
	// The last pass reads what is shown: a word that a hidden character split is whole in it, and the lines are those that
	// an agent reads.
	return cutBytes(redact(shown), limit)
}

// asDocument is text when it is a document of JSON: as it was written, but for a control character that JSON lets stand
// only as its escape, which is written so and is read as what it is, or once it is normalised.
func asDocument(text string) (string, bool) {
	if quoted := quoteControls(text); isDocument(quoted) {
		return quoted, true
	}
	normal := normalise(text)
	return normal, isDocument(normal)
}

// quoteControls writes each control character of text that is not white space of JSON as its escape. It returns text
// itself, uncopied, when there is none.
func quoteControls(text string) string {
	if strings.IndexFunc(text, unquoted) < 0 {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	for _, r := range text {
		if unquoted(r) {
			b.WriteString(`\u00`)
			b.WriteByte(hexDigits[r>>4])
			b.WriteByte(hexDigits[r&0x0f])
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// unquoted says whether r is a control character that JSON holds in a string only as an escape.
func unquoted(r rune) bool { return r < ' ' && r != '\t' && r != '\n' && r != '\r' }

const hexDigits = "0123456789abcdef"

// redactAsDocument hides the values under the keys of a document that name a credential, and redacts every key and string
// of it as it reads once decoded.
func redactAsDocument(doc string) string {
	return string(redactDocument([]byte(doc), false, true, nil, readDecoded))
}

// readDecoded is a key or a string of a document, decoded, redacted as it reads. A string that changes is written back with
// its characters as they are, so a tag of the envelope that an escape held is defused here.
func readDecoded(text string) string { return defused(redactAsRead(text)) }

// defused is text with the tags of the envelope written as [Plain] writes them.
func defused(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	writeEscaped(&b, text)
	return b.String()
}

// redactAsRead is text without its credentials: those that it holds as it is written, whatever lines they are on, and
// those that show only when it is read (see asRead). Text in which the reading shows none is not changed by it. Where the
// reading finds one in a text that holds something invisible, none of the text is shown: what is invisible can split the
// credential itself too, and its end would stay.
func redactAsRead(text string) string {
	text = devdiag.Redact(text)
	read := asRead(text)
	found := devdiag.Redact(read)
	switch {
	case found == read:
		return text
	case strings.ContainsRune(found, separator):
		return redactedText
	}
	return found
}

// asRead is text as it reads to whom it is given: the escapes of JSON written out, a space that no pattern takes for one
// as a space, a separator of lines as a line break, and in the place of what is invisible the separator. It returns text
// itself, uncopied, when there is nothing of these.
func asRead(text string) string {
	if !strings.ContainsRune(text, '\\') && !strings.ContainsFunc(text, readOtherwise) {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	for i := 0; i < len(text); {
		if text[i] == esc {
			i = escapeEnd(text, i)
			b.WriteByte(separator)
			continue
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		if escaped, n := jsonEscape(text[i:]); n > 0 {
			r, size = escaped, n
		}
		b.WriteRune(readRune(r))
		i += size
	}
	return defused(b.String())
}

// readOtherwise says whether r reads as another character than it is.
func readOtherwise(r rune) bool { return readRune(r) != r }

// readRune is r as a pattern is given it to read.
func readRune(r rune) rune {
	switch {
	case r == ' ' || r == '\n' || r == '\r' || r == '\t':
		return r
	case r == lineSeparator || r == paragraphSeparator:
		return '\n'
	case droppedRune(r) || unicode.Is(unicode.Cf, r):
		return separator
	case unicode.IsSpace(r):
		return ' '
	}
	return r
}

// jsonEscape is the character that the escape of JSON at the start of text writes, and the bytes of the escape, or no bytes
// when text does not start with one.
func jsonEscape(text string) (rune, int) {
	const short, long = 2, 6 // \n and \u0020
	if len(text) < short || text[0] != '\\' {
		return 0, 0
	}
	if i := strings.IndexByte(`"\/bfnrt`, text[1]); i >= 0 {
		return rune("\"\\/\b\f\n\r\t"[i]), short
	}
	if text[1] != 'u' || len(text) < long {
		return 0, 0
	}
	code, err := strconv.ParseUint(text[short:long], 16, 16)
	if err != nil {
		return 0, 0
	}
	return rune(code), long
}

// normalise is text without its control and format characters.
func normalise(text string) string { return strings.Map(dropFormat, Canonical(text)) }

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
