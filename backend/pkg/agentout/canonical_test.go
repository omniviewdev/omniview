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
	} {
		out := RedactShown("built with " + in + " today")
		require.NotContains(t, out, key, name)
		require.Contains(t, out, "today", name)
	}
}

// The key of a member is read as it will be shown for the test of a credential key: a control that splits it does not hide the value. The key bytes are kept as they were, since
// two keys can become one when they are cleaned, and the envelope cleans what is displayed.
func TestRedactDocumentReadsKeysAsTheyAreShown(t *testing.T) {
	out := string(RedactJSON([]byte("{\"to\u202eken\":\"opaque\",\"pass\x01word\":[\"a b\",3],\"n\":1}")))
	require.NotContains(t, out, "opaque")
	require.NotContains(t, out, "a b")
	require.Contains(t, out, "\"to\u202eken\":\"[REDACTED]\"", "the key is kept as it was")
	require.Contains(t, out, "\"pass\x01word\":[\"[REDACTED]\",3]", "a number under such a key stays")
	require.Contains(t, out, `"n":1`)
}

// A string that holds JSON is parsed as it was given, and then each of its strings is made canonical and redacted: a line separator inside one of them does not break the document
// and skip the redaction of its members.
func TestRedactDocumentParsesAStringBeforeItCleansIt(t *testing.T) {
	inner := "{\"privateKey\":\"opaque\u2028x\",\"step\":\"build\u202e\",\"to\u202eken\":{\"a\":1}}"
	require.True(t, json.Valid([]byte(inner)))
	encoded, err := json.Marshal(map[string]string{"message": inner})
	require.NoError(t, err)
	var shown map[string]string
	require.NoError(t, json.Unmarshal(RedactJSON(encoded), &shown))
	require.NotContains(t, shown["message"], "opaque")
	var held map[string]any
	require.NoError(t, json.Unmarshal([]byte(shown["message"]), &held), shown["message"])
	require.Equal(t, "[REDACTED]", held["privateKey"])
	require.Equal(t, "build", held["step"], "a string is canonical")
	require.Contains(t, held, "to\u202eken", "the key is kept")
}

// Each shape of credential that the patterns know is found with a control before it, after it and inside it, and with letters that stand next to it once the control is removed.
// The text is redacted as it is, made canonical, and redacted again: what a control delimits, and what a control split, are both found.
func TestEachShapeOfCredentialIsFoundWithAControlAround(t *testing.T) {
	shapes := map[string]struct{ before, secret, after string }{
		"aws key id":          {"", "AKIAIOSFODNN7EXAMPLE", ""},
		"github token":        {"", "ghp_0123456789abcdefghijklmnop", ""},
		"json web token":      {"", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abcdefghijk", ""},
		"bearer":              {"Authorization: ", "Bearer abcdef123456", ""},
		"key and value":       {"", "password=hunter2", ""},
		"quoted value":        {"", `password="two words"`, ""},
		"quoted json":         {"", `"token":"one two three"`, ""},
		"a url with userinfo": {"", "https://user:pass@host.example/path", ""},
	}
	tails := map[string]string{
		"aws key id": "FODNN7EXAMPLE", "github token": "0123456789abcdef", "json web token": "abcdefghijk", "bearer": "abcdef123456", "key and value": "hunter2",
		"quoted value": "words", "quoted json": "three", "a url with userinfo": "pass@",
	}
	for name, shape := range shapes {
		tail := tails[name]
		for control, c := range map[string]string{"bidirectional": "\u202e", "tag character": "\U000E0041", "escape sequence": "\x1b[31m", "control": "\x01"} {
			mid := len(shape.secret) / 2
			cases := map[string]string{
				"before":                   "word" + c + shape.secret + " tail",
				"after":                    "head " + shape.secret + c + "x tail",
				"inside":                   "head " + shape.secret[:mid] + c + shape.secret[mid:] + " tail",
				"letters before and after": "abc" + c + shape.secret + c + "xyz",
				"first byte split":         shape.secret[:1] + c + shape.secret[1:],
			}
			if name == "bearer" {
				// A control inside the word Bearer of a header makes the pattern of the key take that word for the value, and what follows is a word of its own.
				delete(cases, "first byte split")
			}
			if control == "escape sequence" && name != "aws key id" {
				// A terminal sequence ends in a letter: next to a word it is no boundary as it was given, and no boundary once it is removed. The
				// text that the agent reads is then a longer word, which no pattern that needs a boundary finds, as in text that never had the sequence.
				delete(cases, "before")
				delete(cases, "letters before and after")
			}
			for place, text := range cases {
				out := RedactShown(shape.before + text)
				require.NotContains(t, out, tail, "%s, %s %s", name, control, place)
				require.Equal(t, clean(out), out, "%s, %s %s: canonical", name, control, place)
			}
		}
	}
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
	texts = append(texts, "AKIAIOSFODNN7EXAMPLE\u202ex", "ghp_0123456789abcdefghijklmnop\u202ex")
	for _, text := range texts {
		redacted := RedactShown(text)
		require.Equal(t, clean(redacted), redacted, "%q", text)
		require.Equal(t, Quote(source, redacted), quoteWithoutCleaning(source, redacted), "%q", text)
		// Redaction does not undo the escape of a tag.
		require.Equal(t, 1, strings.Count(Quote(source, redacted), "</omniview-data>"), "%q", text)
	}
	doc := "{\"to\u202eken\":\"a\u202eb\",\"list\":[\"x\\u0001y\"],\"" + "k\\u001b[0mey\":\"{\\\"password\\\":\\\"v\\\"}\"}"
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
			for _, item := range value { // the keys are kept as they were: the envelope cleans what is displayed
				walk(item)
			}
		}
	}
	var read any
	require.NoError(t, json.Unmarshal(RedactJSON([]byte(doc)), &read))
	walk(read)
}
