package mcprelay

import (
	"strings"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
)

// The most bytes of each kind of text that a provider gives an agent. They are the relay's, here and nowhere else, and a
// provider cannot raise them: every string a provider supplies goes through this file before a client reads it.
const (
	// maxLabelBytes is the room of a name or a title of a resource, a template or a prompt.
	maxLabelBytes = 256
	// maxDescriptionBytes is the room of a description of a resource, a template, a prompt or an argument.
	maxDescriptionBytes = 2 << 10
	// maxCompletionValueBytes is the room of one value offered for an argument.
	maxCompletionValueBytes = 256
	// redactReach is how many times its cap the relay reads of a string to find the credentials in the part it keeps: one
	// that starts inside the part ends inside what is read.
	redactReach = 4
)

// cut returns the first n bytes of text, fewer when n is inside a character, so that it never ends in the middle of one.
func cut(text string, n int) string {
	if len(text) <= n {
		return text
	}
	for n > 0 && !utf8.RuneStart(text[n]) {
		n--
	}
	return text[:n]
}

// plainShown is the text of a value on its own (a name, a title, a line of a log, a label) as an agent is given it: the text redacted as
// [agentout.RedactText] says, then the tags of the envelope defused as [agentout.Plain] says. RedactText reads a text that is a JSON document as one
// first, so that a key that names a credential hides its value whatever shape the value has (a flat pattern run first would change the document and
// the key could no longer find it), and reads every string of it, and any other text, by the rule of every reply, redact(canonical(redact(text))):
// the credentials are found before anything is cleaned, so that a control that delimits one is a boundary, and after, so that a control that split
// one is not.
func plainShown(text string) string { return agentout.Plain(agentout.RedactText(text)) }

// label makes a name or a title of an entry of a provider into what an agent is given: one line, its credentials removed,
// defused as [agentout.Plain] says and cut to its cap.
func label(text string) string {
	text = plainShown(cut(text, redactReach*maxLabelBytes))
	return cut(strings.Join(strings.Fields(text), " "), maxLabelBytes)
}

// describe makes a description of an entry of a provider into what an agent is given: its credentials removed, defused as
// [agentout.Plain] says and cut to its cap. A description is not put in the envelope that quotes data: a person reads it in the
// list of their own client, where an envelope around each is noise; what the content says is quoted when it is read.
func describe(text string) string {
	if text == "" {
		return ""
	}
	return cut(plainShown(cut(text, redactReach*maxDescriptionBytes)), maxDescriptionBytes)
}

// shown makes the text of a reply of a provider into what an agent is given. The relay does it for every reply, so that a
// provider cannot skip it: it removes the credentials, and the text of a plugin's content, which the provider's spec
// names by its plugin, is quoted as data. A reply of the host's own is not quoted, and a provider that quotes the parts of
// a plugin's content itself has them defused inside the envelope that the relay writes.
func shown(plugin, kind, text string) string {
	if hostOwned(plugin) {
		return agentout.Redact(text) // the host's own text is not quoted, and nothing cleans it after it
	}
	return agentout.Quote(agentout.Source{Plugin: plugin, Kind: kind, Connection: ""}, agentout.RedactShown(text))
}

// offerable says whether a value can be offered to an agent as one to try for an argument. It is offered as it is, because
// the agent hands it back, so the relay refuses a value that it would have to change: one over its cap, one with a line
// break, a control character or a tag of the envelope, or one that has a shape of a credential.
func offerable(value string) bool {
	return value != "" && len(value) <= maxCompletionValueBytes && !strings.ContainsAny(value, "\r\n") &&
		agentout.Plain(value) == value && agentout.RedactShown(value) == value
}
