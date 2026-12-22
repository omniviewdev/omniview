package agentout

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// descriptionReach is how many times [DescriptionBytes] is read of a description to find the credentials in the part that is
// kept: one that starts inside the part ends inside what is read.
const descriptionReach = 4

// Description is text that a plugin wrote, as it stands in a description that an agent reads in a list: of a tool, an
// action, a resource, a prompt or an argument. It is bounded before it is read, its credentials are removed, what hides or
// moves other text is left out (the control characters, as [Canonical] says, and every format character, so the invisible
// ones too), the tags of the envelope are defused as [Plain] says, and it is cut to [DescriptionBytes].
//
// The text is cleaned on its own. A caller that adds a sentence of the host adds it afterwards, on a line of its own: a
// pattern that reads the end of the plugin's text as the start of a credential then has nothing of the host's to take, here
// or in a later redaction, which reads line by line.
func Description(text string) string {
	text = cutBytes(text, descriptionReach*DescriptionBytes)
	// Redacted as it was given, then again without the format characters, which can split a credential.
	text = strings.Map(dropFormat, Canonical(RedactText(text)))
	return cutBytes(strings.TrimSpace(Plain(Redact(text))), DescriptionBytes)
}

// dropFormat leaves the format characters of Unicode out.
func dropFormat(r rune) rune {
	if unicode.Is(unicode.Cf, r) {
		return -1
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
