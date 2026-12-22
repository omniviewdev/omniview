package agentout

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// cleanReach is how many times its bound is read of a text to find the credentials in the part that is kept: one that
// starts inside the part ends inside what is read.
const cleanReach = 4

// Clean is text that a plugin wrote, as it stands in a list that an agent reads: a description, or a name or a title in a
// line of the host's. It is bounded before it is read, what hides or moves other text is left out (the control characters,
// as [Canonical] says, and every format character, so the invisible ones too), its credentials are removed, the tags of the
// envelope are defused as [Plain] says, and it is cut to limit bytes. Text with nothing to clean comes back byte for byte.
//
// An overlong text is read up to its last space, so that no credential is cut away from what names it, and a document that
// is longer than what is read of it is not shown: cut short, its keys could not hide their values. What is shown is read
// once more as flat text, so that a credential in a key of a document goes too.
//
// The text is cleaned on its own. A caller that adds a sentence of the host adds it afterwards, on a line of its own: a
// pattern that reads the end of the plugin's text as the start of a credential then has nothing of the host's to take, here
// or in a later redaction, which reads line by line.
func Clean(text string, limit int) string {
	if text == "" {
		return ""
	}
	if reach := cleanReach * limit; len(text) > reach {
		if opensDocument(text) {
			return ""
		}
		text = wholeTokens(text, reach)
	}
	return cutBytes(Plain(Redact(redactNormalised(text))), limit)
}

// Inline is [Clean] for text that stands inside a line that the host writes, a title or a name in a sentence: what would
// break the line is a space.
func Inline(text string, limit int) string {
	return strings.Map(oneLine, Clean(text, limit))
}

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

// redactNormalised is text without what hides or moves other text, and then without its credentials, read as the document
// that it is once that is left out: a character that hides in a key does not hide its value.
func redactNormalised(text string) string {
	normal := normalise(text)
	// The text is redacted as it was given too, which finds a credential that a control character delimits. Not when it
	// would be read as flat text and is a document once normalised: a flat pattern can break the document, and its keys.
	if isDocument(text) || !isDocument(normal) {
		normal = normalise(RedactText(text))
	}
	return RedactText(normal)
}

// normalise is text without its control and format characters.
func normalise(text string) string { return strings.Map(dropFormat, Canonical(text)) }

// wholeTokens is the start of text within n bytes up to its last space, line break or tab: the token that the cut would
// split is left out. No other character ends one: a pattern takes another space as part of a token, and what normalising
// leaves out joins what stands on its two sides.
func wholeTokens(text string, n int) string {
	head := cutBytes(text, n)
	return head[:max(strings.LastIndexAny(head, " \n\t"), 0)]
}

// opensDocument says whether text begins as a JSON object or array does.
func opensDocument(text string) bool {
	text = strings.TrimLeftFunc(text, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
	return text != "" && (text[0] == '{' || text[0] == '[')
}

// dropFormat leaves the format characters of Unicode out.
func dropFormat(r rune) rune {
	if unicode.Is(unicode.Cf, r) {
		return -1
	}
	return r
}

// oneLine writes a line break and a tab, the control characters that [Clean] keeps, as a space.
func oneLine(r rune) rune {
	if r == '\n' || r == '\t' {
		return ' '
	}
	return r
}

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
