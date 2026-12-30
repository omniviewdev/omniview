package agentout

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Quote removes the controls that hide text, after redaction: a key that a control splits is not found by the patterns, and is whole once Quote has cleaned it. Redact reads the text
// as Quote will write it (RedactShown), so that what is redacted is what is shown.
func TestRedactShownFindsACredentialThatAControlSplits(t *testing.T) {
	const key = "AKIAIOSFODNN7EXAMPLE"
	require.NotEqual(t, key, Redact(key), "the fixture must be a credential that is found")
	for name, split := range map[string]string{
		"bidirectional override": key[:7] + "\u202e" + key[7:],
		"tag character":          key[:7] + "\U000E0041" + key[7:],
		"escape sequence":        key[:7] + "\x1b[31m" + key[7:],
		"control":                key[:7] + "\x01" + key[7:],
	} {
		redacted := RedactShown("built with " + split + " today")
		require.NotContains(t, redacted, "FODNN7EXAMPLE", name)
		require.NotContains(t, Quote(Source{Plugin: "p", Kind: "k"}, redacted), "FODNN7EXAMPLE", name)
		require.Contains(t, redacted, "built with", name)
		require.Contains(t, redacted, "today", name)
	}
}

// The value of a key that names a credential is all of the value, up to the quote that ends it, and not its first word.
func TestRedactTakesAWholeQuotedValue(t *testing.T) {
	for name, c := range map[string]struct {
		in      string
		secrets []string
		keep    []string
	}{
		"double quotes":             {`{"password":"two words"} ok`, []string{"words", "two"}, []string{"ok"}},
		"single quotes":             {`password='two words and more' ok`, []string{"words", "more"}, []string{"ok"}},
		"an escaped quote inside":   {`{"secret":"a \"quoted\" word"} ok`, []string{"quoted", "word"}, []string{"ok"}},
		"a colon with a space":      {`token: "one two three" ok`, []string{"two", "three"}, []string{"ok"}},
		"an unquoted value":         {`password=hunter2 other=1`, []string{"hunter2"}, []string{"other=1"}},
		"a value that is not ended": {`password="never ends`, []string{"never", "ends"}, nil},
	} {
		redacted := Redact(c.in)
		for _, secret := range c.secrets {
			require.NotContains(t, redacted, secret, name)
		}
		for _, kept := range c.keep {
			require.Contains(t, redacted, kept, name)
		}
	}
}

// A string of a document that is itself a JSON document, the way a build log line is, is read as one: a key that names a credential under it hides its value, however the plain-text
// patterns see the text.
func TestRedactDocumentReadsAStringThatHoldsJSON(t *testing.T) {
	inner := func(doc string) string {
		encoded, err := json.Marshal(map[string]string{"message": doc})
		require.NoError(t, err)
		return string(encoded)
	}
	for name, c := range map[string]struct {
		doc     string
		secrets []string
		keep    []string
	}{
		"a key that the text patterns do not know": {`{"privateKey":"opaque","step":"build"}`, []string{"opaque"}, []string{"build"}},
		"a value of several words":                 {`{"password":"two words","step":"build"}`, []string{"words", "two"}, []string{"build"}},
		"a list":                                   {`[{"clientKeyData":"opaque"},{"step":"build"}]`, []string{"opaque"}, []string{"build"}},
		"a number under such a key is kept":        {`{"token":{"ttl":30,"value":"opaque"}}`, []string{"opaque"}, []string{"30"}},
	} {
		redacted := string(RedactJSON([]byte(inner(c.doc))))
		require.True(t, json.Valid([]byte(redacted)), "%s: %s", name, redacted)
		for _, secret := range c.secrets {
			require.NotContains(t, redacted, secret, name)
		}
		for _, kept := range c.keep {
			require.Contains(t, redacted, kept, name)
		}
	}
	// Text that only looks like JSON is text.
	text := `{"message":"{not json password=hunter2"}`
	require.NotContains(t, string(RedactJSON([]byte(text))), "hunter2")
}

// A string that holds JSON that holds a string that holds JSON is read one level deep, and not as deep as the text goes: the work is bounded by the size of the document.
func TestRedactDocumentDoesNotRecurseWithoutBound(t *testing.T) {
	doc := `"leaf"`
	for range 10 { // each level escapes the quotes of the one below, so the text doubles
		encoded, err := json.Marshal(map[string]string{"message": doc})
		require.NoError(t, err)
		doc = string(encoded)
		doc = strings.TrimSpace(doc)
		wrapped, err := json.Marshal(doc)
		require.NoError(t, err)
		doc = string(wrapped)
	}
	require.NotPanics(t, func() { RedactJSON([]byte(`{"message":` + doc + `}`)) })
}
