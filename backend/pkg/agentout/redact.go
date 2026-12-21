package agentout

import "github.com/omniviewdev/omniview/internal/devdiag"

// Redact returns text with its credentials removed, line by line, by the redactor that
// every log of the host goes through: URL userinfo and query strings, bearer tokens,
// "key=value" and "key": "value" pairs whose key names a secret, and the shapes of
// GitHub, GitLab, Slack and AWS tokens and of JWTs ([devdiag.RedactLines]). It is by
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
	return devdiag.RedactLines(text)
}

// RedactShown is [Redact] for text that [Quote] or [Plain] will write after it. Quote removes what
// hides text (the controls, the tag characters, the directional controls), after the redaction, and
// a key that such a character splits is whole once it is gone. RedactShown reads the text in both
// spellings: as it is, and as Quote will write it. When the cleaned spelling holds a credential,
// the text that RedactShown returns is that spelling, redacted. Text with nothing to remove is
// redacted as it is. A caller that checks for itself that a spelling is safe (the graph tools do)
// uses Redact.
func RedactShown(text string) string {
	redacted := devdiag.RedactLines(text)
	cleaned := clean(text)
	if cleaned == text {
		return redacted
	}
	if again := devdiag.RedactLines(cleaned); again != clean(redacted) {
		return again // the cleaned spelling holds a credential that the text as it is did not show
	}
	return redacted
}
