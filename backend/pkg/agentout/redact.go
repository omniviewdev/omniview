package agentout

import "github.com/omniviewdev/omniview/internal/devdiag"

// Redact returns text with its credentials removed, line by line, by the redactor that
// every log of the host goes through: URL userinfo and query strings, bearer tokens,
// "key=value" and "key": "value" pairs whose key names a secret, and the shapes of
// GitHub, GitLab, Slack, AWS, Stripe and OpenAI tokens and of JWTs, and the password in a command line of curl or
// redis-cli ([devdiag.RedactLines]). It is by
// pattern and not a guarantee: text with no shape of a credential is not found.
//
// SecretKey says whether the name of a member of a document names a credential: its value is replaced
// whole, whatever its shape, where [Redact] would only look for the shapes of credentials in a string.
// It is the test that the host runs on the names of the fields of its logs.
func SecretKey(name string) bool {
	return devdiag.SensitiveKey(name)
}

// Redact the strings that go into a reply before they are sized or quoted: a cut
// through the middle of a URL leaves a credential without the scheme that identifies it.
func Redact(text string) string {
	return redactLines(text)
}

// Canonical is text as [Quote] and [Plain] write it before anything else: without what hides or moves other text (the
// control characters, the escape sequences of a terminal, the directional controls, the tag characters), with a carriage
// return and the separators of lines and paragraphs as line breaks, and a run of bytes that are not UTF-8 as one U+FFFD.
// It is the one function that does it. Text that is shown is made canonical first, then redacted, then measured and cut:
// redaction reads the text as the agent will read it, and Quote's cleaning has nothing left to change.
func Canonical(text string) string { return clean(text) }

// RedactShown is [Redact] for text that [Quote] or [Plain] will write after it, or that goes in the structured content of
// a reply. It is the one rule of every reply: redact(canonical(redact(text))). The first pass reads the text as it was
// given, which finds a credential that a control delimits (the control is a word boundary, and the marker that replaces the
// credential survives the cleaning). The cleaning is [Canonical]. The second pass reads the text as the agent will read it,
// which finds a credential that a control split. What it returns is canonical, and a caller that quotes it changes nothing
// more. A caller that checks for itself that a spelling is safe (the graph tools do) uses Redact.
//
// It also removes compressed data, which only text for agents must not hold, so [Redact] keeps it: see withoutCompressed.
// The whole text is read for it before each pass of the patterns: a pattern reads one line, and could take the first line
// of a wrapped run and leave the rest, which no longer begins as compressed data does.
func RedactShown(text string) string {
	return redactLines(withoutCompressed(clean(redactLines(withoutCompressed(text)))))
}
