package agentout

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/internal/devdiag"
)

// TooLong is what stands for a description of more than [TextBytes].
const TooLong = "Description too long to show."

// separator stands, while a text is read, where something invisible stands between two words. The patterns take it for a
// space, and no text that is read holds it for anything else (see asRead).
const separator = '\f'

// documentDepth is how many documents held as a string, one in another, are read by their keys below the outer one. A
// deeper one is not shown.
const documentDepth = 2

// The bounds of the search for documents of JSON that stand within a text: how many with members are read, how many bytes
// are looked through in all, and how large one may be. A text past either of the first two is not shown; a larger document
// is redacted as flat text alone.
const (
	maxFragments     = 64
	maxFragmentBytes = 64 << 10
	maxFragmentScan  = 4 * TextBytes
)

// Clean is text that a plugin wrote, as it stands in a list that an agent reads: a description, or a name or a title in a
// line of the host's. What hides or moves other text is left out (the control characters, as [Canonical] says, and every
// format character, so the invisible ones too), its credentials are removed, the tags of the envelope are defused as
// [Plain] says, and it is cut to limit bytes. Text with nothing to clean comes back byte for byte. A text of more than
// [TextBytes] is not shown: [TooLong] stands for it.
//
// The whole text is read, and it is redacted for the last time as it is shown: after that it is only laid out and cut.
// Where two readings of it disagree on what is a credential, or a pattern reaches across a line break, none of it is shown.
// A document of JSON is redacted by its keys and string by string, never as flat text, which would change what it says,
// and so is one that stands within a text.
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

// cleaned is text read whole, redacted, redacted again as it is shown, laid out and cut.
func cleaned(text string, limit int, layout func(string) string) string {
	if text == "" || len(text) > TextBytes {
		return ""
	}
	redact := redactFlat
	if document, ok := asDocument(text); ok {
		text, redact = document, redactAsDocument
	}
	shown := Plain(layout(normalise(redact(text, documentDepth))))
	// The last pass reads what is shown: a word that a hidden character split is whole in it, and the lines are those that
	// an agent reads. It is laid out once more, so that nothing that the pass writes can break a line.
	return cutBytes(layout(redact(shown, documentDepth)), limit)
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
// of it as it reads once decoded. depth is how many documents it may still read within its strings.
func redactAsDocument(doc string, depth int) string {
	return string(redactDocument([]byte(doc), false, depth, nil, readDecoded(depth)))
}

// readDecoded redacts a key or a string of a document, decoded, as a text of its own: as it is written and as it is shown.
// A string that changes is written back with its characters as they are, so a tag of the envelope that an escape held is
// defused here.
func readDecoded(depth int) func(string) string {
	return func(text string) string {
		return redactFlat(defused(normalise(redactFlat(text, depth))), depth)
	}
}

// redactFlat is text that is no document, redacted: each document that stands within it by its keys, then all of it as it
// reads.
func redactFlat(text string, depth int) string { return redactAsRead(redactFragments(text, depth)) }

// redactFragments redacts each document of JSON that stands within a text, as an example in prose does, as a document. One
// that would be deeper than is read is not shown, and neither is a text that holds more of them than is looked for.
func redactFragments(text string, depth int) string {
	if !strings.ContainsAny(text, "{[") {
		return text
	}
	edit := redaction{doc: []byte(text), out: nil, copied: 0}
	for i, found, scanned := 0, 0, 0; i < len(edit.doc); i++ {
		if c := edit.doc[i]; c != '{' && c != '[' {
			continue
		}
		if found == maxFragments || scanned >= maxFragmentScan {
			return redactedText
		}
		end := valueEnd(edit.doc[:min(len(edit.doc), i+maxFragmentBytes)], i)
		scanned += end - i
		fragment := edit.doc[i:end]
		if !json.Valid(fragment) {
			continue
		}
		// One with no member has nothing to redact by key.
		if bytes.IndexByte(fragment, ':') < 0 {
			i = end - 1
			continue
		}
		found++
		after := []byte(redactedText)
		if depth > 0 {
			after = redactDocument(fragment, false, depth-1, nil, readDecoded(depth-1))
		}
		if !bytes.Equal(after, fragment) {
			edit.replace(i, end, after)
		}
		i = end - 1
	}
	return string(edit.bytes())
}

// defused is text with the tags of the envelope written as [Plain] writes them.
func defused(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	writeEscaped(&b, text)
	return b.String()
}

// redactAsRead is text without the credentials that it holds as it is written, when reading it as it is given to read (see
// asRead) finds no other. Where the two disagree, none of the text is shown: one of them takes for a credential what the
// other does not, and no part of it can be trusted to be none.
func redactAsRead(text string) string {
	shown, whole := redactAcross(text)
	if !whole {
		return redactedText
	}
	read := asRead(text)
	if read == text {
		return shown
	}
	found, whole := redactAcross(read)
	if !whole || visible(found) != visible(asRead(shown)) {
		return redactedText
	}
	return shown
}

// redactAcross is text redacted as one text, and whether that says what redacting it line by line says. A pattern that
// reaches across a line break takes a name on the next line for a value, and leaves what that name names.
func redactAcross(text string) (string, bool) {
	whole := devdiag.Redact(text)
	return whole, whole == devdiag.RedactLines(text)
}

// visible is a text that was read without what stood in it for something invisible.
func visible(read string) string { return strings.ReplaceAll(read, string(separator), "") }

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
