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
// line of the host's. It is bounded before it is read, its credentials are removed, what hides or moves other text is left
// out (the control characters, as [Canonical] says, and every format character, so the invisible ones too), the tags of
// the envelope are defused as [Plain] says, and it is cut to limit bytes. Text with nothing to clean comes back byte for
// byte.
//
// The text is cleaned on its own. A caller that adds a sentence of the host adds it afterwards, on a line of its own: a
// pattern that reads the end of the plugin's text as the start of a credential then has nothing of the host's to take, here
// or in a later redaction, which reads line by line.
func Clean(text string, limit int) string {
	if text == "" {
		return ""
	}
	text = cutBytes(text, cleanReach*limit)
	// Redacted as it was given, then again without the format characters, which can split a credential.
	text = strings.Map(dropFormat, Canonical(RedactText(text)))
	return cutBytes(Plain(Redact(text)), limit)
}

// Inline is [Clean] for text that stands inside a line that the host writes, a title or a name in a sentence: what would
// break the line is a space.
func Inline(text string, limit int) string {
	return strings.Map(oneLine, Clean(text, limit))
}

// Description is [Clean] for the description of a tool, an action, a resource, a prompt or an argument: with no space at
// either end, and at most [DescriptionBytes].
func Description(text string) string {
	return strings.TrimSpace(Clean(strings.TrimSpace(text), DescriptionBytes))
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
