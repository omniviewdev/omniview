package apperror

import "github.com/omniviewdev/omniview/backend/pkg/agentout"

// RedactedDisplayText is [CleanDisplayText] for a text that may hold a credential. It is redacted as it was given, which
// finds what a control parts from its name, then cleaned, and redacted again, which finds what stood on two lines or was
// split by what cleaning drops. A caller that cuts the text cuts what this answers. No caller takes these steps itself.
func RedactedDisplayText(value string) string {
	return agentout.Redact(CleanDisplayText(agentout.Redact(value)))
}
