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
