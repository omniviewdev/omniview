package devdiag

import (
	"strings"
	"testing"
)

// The name of a credential can stand beside or above the value it names, in a document that a message quotes.
func TestAValueThatItsDocumentNamesIsReplaced(t *testing.T) {
	const secret = "hunter2zz"
	for _, text := range []string{
		`{"name":"DB_PASSWORD","value":"` + secret + `"}`,
		`{"value":"` + secret + `","name":"DB_PASSWORD"}`,
		`{"env":[{"name":"HOME","value":"/root"},{"key":"api_token","value":"` + secret + `"}]}`,
		`env is {"name":"DB_PASSWORD","value":"` + secret + `"} now`,
		`{"credentials":{"value":"` + secret + `"}}`,
		`sent {"credentials":{"value":"` + secret + `"}} ok`,
		`sent {"token":{"a":"` + secret + `"}} ok`,
		`[INFO] plugin: request: body="{\"token\":{\"a\":\"` + secret + `\"}}"`,
		`{"@level":"info","@message":"got {\"name\":\"DB_PASSWORD\",\"value\":\"` + secret + `\"}"}`,
		`{"@message":"got","body":"{\"spec\":{\"credentials\":{\"value\":\"` + secret + `\"}}}"}`,
		`cut: {"name":"DB_PASSWORD","value":"` + secret,
		`Password for bob: ` + secret,
		`Token for user 'bob': ` + secret,
		`connecting with password ` + secret,
		`sent basic auth bob:` + secret,
		`Basic Auth for bob:` + secret + ` refused`,
	} {
		for _, got := range []string{Redact(text), RedactLines(text)} {
			if strings.Contains(got, secret) || !strings.Contains(got, redacted) {
				t.Errorf("Redact(%q) = %q", text, got)
			}
		}
	}
	for _, kept := range []string{
		`{"name":"replicas","value":"3"}`,
		`{"name":"DB_PASSWORD","valueFrom":{"ref":"db"}}`,
		`{"name":"DB_PASSWORD","value":""}`,
		`a template {name} with a "quote`,
		`password for bob: not found`,
		`connect with password authentication`,
		`basic auth failed: try again`,
		`the secret for this cluster of ours: see the docs`,
	} {
		if got := Redact(kept); got != kept {
			t.Errorf("Redact(%q) = %q, want it kept", kept, got)
		}
	}
}
