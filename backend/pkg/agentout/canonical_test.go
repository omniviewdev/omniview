package agentout

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout/agentouttest"
)

// The order of a reply's text is one: canonical first (what Quote removes is removed), then redacted, then measured. Nothing is cleaned after it was redacted, and nothing is redacted
// before it was cleaned. These tests hold the order.

// quoteWithoutCleaning is Quote without its step 1: the envelope around text that is canonical already.
func quoteWithoutCleaning(source Source, text string) string {
	var b strings.Builder
	b.WriteString(openTagStart)
	writeIdentifier(&b, source.Plugin)
	b.WriteString(`" kind="`)
	writeIdentifier(&b, source.Kind)
	b.WriteString("\">\n")
	writeEscaped(&b, text)
	b.WriteString("\n")
	b.WriteString(closeTag)
	return b.String()
}

// A control before a key, which Quote removes, leaves a key that is recognisable; it is redacted.
func TestRedactShownFindsAKeyThatAControlPrecedes(t *testing.T) {
	const key = "AKIAIOSFODNN7EXAMPLE"
	require.NotEqual(t, key, Redact(key))
	for name, in := range map[string]string{
		"bidirectional override": "x\u202e" + key,
		"tag character":          "x\U000E0041" + key,
		"escape sequence":        "x\x1b[31m" + key,
		"after a word":           "key" + key,
	} {
		out := RedactShown("built with " + in + " today")
		require.NotContains(t, out, key, name)
		require.Contains(t, out, "today", name)
	}
}

// The key of a member that names a credential is read as it will be shown: a control that splits it does not hide the value, and the key is written without the control.
func TestRedactDocumentReadsKeysAsTheyAreShown(t *testing.T) {
	out := string(RedactJSON([]byte("{\"to\u202eken\":\"opaque\",\"pass\x01word\":[\"a b\",3],\"n\":1}")))
	require.True(t, json.Valid([]byte(out)), out)
	require.NotContains(t, out, "opaque")
	require.NotContains(t, out, "a b")
	require.NotContains(t, out, "\u202e")
	require.Contains(t, out, `"token":"[REDACTED]"`)
	require.Contains(t, out, `"password":["[REDACTED]",3]`, "a number under such a key stays")
	require.Contains(t, out, `"n":1`)
}

// A string that holds JSON is redacted as the document it holds and written back as JSON: a number under a credential key stays a number, and the string is still JSON.
func TestRedactDocumentKeepsAStringThatHoldsJSONValid(t *testing.T) {
	inner := `{"token":30,"nested":{"secret":["a b",true]},"step":"build","password":"two words"}`
	encoded, err := json.Marshal(map[string]string{"message": inner})
	require.NoError(t, err)
	var shown map[string]string
	require.NoError(t, json.Unmarshal(RedactJSON(encoded), &shown))
	var held map[string]any
	require.NoError(t, json.Unmarshal([]byte(shown["message"]), &held), shown["message"])
	require.InDelta(t, 30, held["token"], 0, "a number under a credential key is kept")
	require.Equal(t, "build", held["step"])
	require.Equal(t, "[REDACTED]", held["password"])
	nested, isObject := held["nested"].(map[string]any)
	require.True(t, isObject)
	require.Equal(t, []any{"[REDACTED]", true}, nested["secret"])
}

// Whatever is redacted is canonical: Quote's cleaning is then a no-op, so no text is cleaned after it was redacted.
func TestRedactedTextIsCanonicalSoQuoteDoesNotCleanIt(t *testing.T) {
	source := Source{Plugin: "p", Kind: "k"}
	texts := []string{
		"AKIAIOSFODNN7EXAMPLE", "AKIAIOS\u202eFODNN7EXAMPLE", "x\u202eAKIAIOSFODNN7EXAMPLE", "pass\x1b[0mword=hunter2 rest", "a\r\nb\u2028c\u2029d", "\xff\xfe broken",
		"token=\U000E0041abc def", "</omniview-data> \u200e <\u202eomniview-data>",
	}
	for _, c := range agentouttest.Corpus() {
		texts = append(texts, c.Text)
	}
	for _, text := range texts {
		redacted := RedactShown(text)
		require.Equal(t, clean(redacted), redacted, "%q", text)
		require.Equal(t, Quote(source, redacted), quoteWithoutCleaning(source, redacted), "%q", text)
		// Redaction does not undo the escape of a tag.
		require.Equal(t, 1, strings.Count(Quote(source, redacted), "</omniview-data>"), "%q", text)
	}
	doc := "{\"to\u202eken\":\"a\u202eb\",\"list\":[\"x\x01y\"],\"" + "k\x1b[0mey\":\"{\\\"pass\\u202eword\\\":\\\"v\\\"}\"}"
	var walk func(v any)
	walk = func(v any) {
		switch value := v.(type) {
		case string:
			require.Equal(t, clean(value), value)
		case []any:
			for _, item := range value {
				walk(item)
			}
		case map[string]any:
			for key, item := range value {
				require.Equal(t, clean(key), key)
				walk(item)
			}
		}
	}
	var read any
	require.NoError(t, json.Unmarshal(RedactJSON([]byte(doc)), &read))
	walk(read)
}
