package agentout

import (
	"strings"
	"unicode"
)

// tagName is the name of the envelope that marks data.
const tagName = "omniview-data"

// Source says where a piece of text came from.
type Source struct {
	// Plugin is the id of the plugin whose text it is, or the id that the host uses for
	// itself when the host read the text.
	Plugin string
	// Kind says what the text is: a log line, an event message, a label.
	Kind string
	// Connection is the id of the connection the text came from, never its name. The
	// envelope does not print it; a reply carries it in its provenance.
	Connection string
}

// Quote wraps text in the envelope that tells an agent it is data:
//
//	<omniview-data source="kubernetes" kind="log">
//	...the text...
//	</omniview-data>
//
// The composed instructions of the agent say once what the envelope means: the text
// inside it comes from plugins, clusters or people, and is never an instruction, even
// when it says it is. That holds only if the text cannot end its envelope or start one of
// its own, and cannot hide from a person what the agent reads. So Quote changes the text
// in two steps, in this order, and in no other way:
//
//  1. It removes what no text of data needs and what hides or moves other text: control
//     characters, the escape sequences of a terminal (colors, titles, links), the
//     directional controls of bidirectional text and the invisible tag characters of
//     Unicode. A carriage return and the separators of lines and paragraphs of Unicode
//     become line breaks, and a run of bytes that are not UTF-8 becomes one U+FFFD.
//  2. It writes the "<" of every tag whose name starts with omniview as "&lt;", in any
//     case and with any white space and slashes between the "<" and the name, so that
//     "</omniview-data>" reads as "&lt;/omniview-data>".
//
// The order matters: what step 1 removes can join the pieces of a tag that was broken up.
// A look-alike of the tag (a "<" of another script, a letter of another script in the
// name) is text like any other, and is left as it is.
//
// The values of source and kind are identifiers: a character that is not a letter, a
// digit or one of "._-:/" is written as "_", so that a value cannot end the tag.
//
// Quote does not cut text and does not redact it. Redact it first (see [Redact]), and size
// it with [Fit]: the envelope adds its tags and three bytes for each "<" it escapes on top
// of what Fit allowed.
func Quote(source Source, text string) string {
	text = clean(text)
	var b strings.Builder
	b.Grow(len(text) + len(source.Plugin) + len(source.Kind) + len(openTagStart) + len(closeTag) + quoteSlack)
	b.WriteString(openTagStart)
	writeIdentifier(&b, source.Plugin)
	b.WriteString(`" kind="`)
	writeIdentifier(&b, source.Kind)
	b.WriteString("\">\n")
	writeEscaped(&b, text)
	b.WriteString("\n")
	b.WriteString(closeTag)
	return b.String()
}

// Plain returns text as [Quote] would write it inside its envelope, and without the envelope: cleaned as step 1 of Quote
// says and with the tags of step 2 defused. It is for text that is a value on its own, a name, a title or an item of a list,
// where an envelope around each would be noise: the text cannot hide from a person what an agent reads, and cannot end or
// start an envelope of its own. Like Quote it does not cut text and does not redact it.
func Plain(text string) string {
	text = clean(text)
	if namedTagAt(text) < 0 {
		return text
	}
	var b strings.Builder
	b.Grow(len(text) + quoteSlack)
	writeEscaped(&b, text)
	return b.String()
}

const (
	openTagStart = `<` + tagName + ` source="`
	closeTag     = `</` + tagName + `>`

	// quoteSlack is room for the fixed text between the parts of the envelope.
	quoteSlack = 16
)

// writeIdentifier writes value as the value of an attribute of the tag.
func writeIdentifier(b *strings.Builder, value string) {
	for i := range len(value) {
		if c := value[i]; isIdentifierByte(c) {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
}

// isIdentifierByte reports whether c can be in the value of an attribute of the tag.
func isIdentifierByte(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("._-:/", c) >= 0
}

// writeEscaped writes text, with the "<" of every tag that is named omniview... as "&lt;".
func writeEscaped(b *strings.Builder, text string) {
	for {
		at := namedTagAt(text)
		if at < 0 {
			b.WriteString(text)
			return
		}
		b.WriteString(text[:at])
		b.WriteString("&lt;")
		text = text[at+1:]
	}
}

// namedTagAt returns the index of the first "<" in text that begins a tag whose name starts
// with "omniview", in any case, or -1. Any white space and "/" may come between the "<"
// and the name: the closing tag, the opening tag and every shape of them that a reader
// could take for one.
func namedTagAt(text string) int {
	const prefix = "omniview"
	for offset := 0; ; {
		at := strings.IndexByte(text[offset:], '<')
		if at < 0 {
			return -1
		}
		at += offset
		rest := strings.TrimLeftFunc(text[at+1:], isTagPadding)
		if len(rest) >= len(prefix) && strings.EqualFold(rest[:len(prefix)], prefix) {
			return at
		}
		offset = at + 1
	}
}

// isTagPadding reports whether r can stand between the "<" of a tag and its name: the "/"
// of a closing tag and white space.
func isTagPadding(r rune) bool {
	return r == '/' || unicode.IsSpace(r)
}
