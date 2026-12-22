package agentout

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// An identifier is shown as it is unless normalising it would change it. What it reads like changes nothing: it is not a
// credential.
func TestShownAsIsRefusesOnlyWhatNormalisingWouldChange(t *testing.T) {
	for _, id := range []string{"secret:read", "token", "password", "token=a", "Bearer abc", "vault::secret::kv", "a b.c/d_é中", "https://u:p@host/x?q=1"} {
		require.True(t, ShownAsIs(id, IdentifierBytes), id)
	}
	for _, id := range []string{
		"a\u200bb", "a\u202eb", "a\nb", "a\tb", "a\rb", "a\x00b", "a\u2028b", "a\U000E0041b", "<omniview-data>", "a\xffb", strings.Repeat("a", IdentifierBytes+1),
	} {
		require.False(t, ShownAsIs(id, IdentifierBytes), "%q", id)
	}
}

// every is what each entry of the cleaner makes of text.
func every(text string) []string {
	return []string{Description(text), Clean(text, DescriptionBytes), Inline(text, DescriptionBytes), Inline(text, LabelBytes)}
}

// Nothing is cut before the whole text is redacted, so no cut parts a credential from what names it, whatever stands
// between them: userinfo without its "@" looks like a host and a port.
func TestNoCutPartsACredentialFromWhatNamesIt(t *testing.T) {
	for name, between := range map[string]string{
		"nothing":              "",
		"vertical tab":         "\v",
		"form feed":            "\f",
		"next line":            "\u0085",
		"line separator":       "\u2028",
		"no-break space":       "\u00a0",
		"a space in an escape": "\x1b[1 q",
		"a space in a title":   "\x1b]0; t\x07",
	} {
		t.Run(name, func(t *testing.T) {
			url := "https://user:hunter2secret" + between + "@example.test/"
			// At the start of a text far longer than what is shown, and behind padding that is read and not shown.
			for _, text := range []string{
				"see " + url + strings.Repeat("p", 4*DescriptionBytes), "see " + strings.Repeat("\x00", 4*DescriptionBytes-64) + " " + url,
			} {
				for _, shown := range every(text) {
					require.NotContains(t, shown, "hunter2")
				}
			}
		})
	}
	long := strings.Repeat("x", 100*DescriptionBytes)
	require.Equal(t, long[:DescriptionBytes], Description(long), "a long word is cut, not left out")
	for _, shown := range every(strings.Repeat("x", 256<<10+1)) {
		require.Empty(t, shown, "a text that is too long to read whole is not shown")
	}
}

// What stands between a word and the credential that it names does not hide the credential: a line break, another space,
// or what is not shown at all.
func TestACredentialThatSomethingSplitsFromItsNameIsFound(t *testing.T) {
	for name, between := range map[string]string{
		"line feed":                "\n",
		"carriage return and feed": "\r\n",
		"line separator":           "\u2028",
		"vertical tab":             "\v",
		"form feed":                "\f",
		"next line":                "\u0085",
		"no-break space":           "\u00a0",
		"null":                     "\x00",
		"zero width space":         "\u200b",
		"terminal escape":          "\x1b[1m",
	} {
		t.Run(name, func(t *testing.T) {
			for _, text := range []string{"Send Bearer" + between + "abcdef0123456789", `{"a":"Send Bearer` + between + `abcdef0123456789"}`} {
				for _, shown := range every(text) {
					require.NotContains(t, shown, "abcdef0123456789", "%q", text)
				}
			}
		})
	}
}

// What is invisible can split a credential as well as part it from its name, so then nothing of the text is shown.
func TestACredentialThatIsSplitTwiceLeavesNoEnd(t *testing.T) {
	for _, shown := range every("Send Bearer\x00abcdef\x00ghijklmnop") {
		require.Equal(t, "[REDACTED]", shown)
	}
}

// What an escape of JSON writes is read as what it stands for, in a key and in a value.
func TestACredentialThatAnEscapeSpellsIsFound(t *testing.T) {
	for name, text := range map[string]string{
		"an escaped space in a key":   `{"Bearer\u0020abcdef0123456789":"x"}`,
		"an escaped letter in a key":  `{"\u0042earer abcdef0123456789":"x"}`,
		"an escaped space in a value": `{"a":"Bearer\u0020abcdef0123456789"}`,
		"a line break in a value":     `{"a":"Bearer\nabcdef0123456789"}`,
		"an escaped control":          `{"a":"Bearer\u000babcdef0123456789"}`,
		"a document in a string":      `{"a":"{\"Bearer\\u0020abcdef0123456789\":1}"}`,
		"not a document":              `the header {"Bearer\u0020abcdef0123456789"} is sent`,
		"an escaped URL":              `see {"u":"https:\/\/user:abcdef0123456789\u0040example.test"}`,
	} {
		t.Run(name, func(t *testing.T) {
			for _, shown := range every(text) {
				require.NotContains(t, shown, "abcdef0123456789")
			}
		})
	}
}

// An example of JSON with no credential in it is shown as it was written, names of credentials and all.
func TestAnExampleOfJSONIsUnchanged(t *testing.T) {
	const example = "{\n  \"kind\": \"Widget\",\n  \"spec\": {\"automountServiceAccountToken\": true, \"max_token\": 4096, " +
		"\"tokenExpirationSeconds\": 3600, \"notes\": [\"a: b\", \"é \\u00e9 \\\\n\", \"{\\\"password_policy\\\": 12}\"]}\n}"
	// Byte for byte, not as the same JSON.
	for shown, want := range map[string]string{
		Description(example):             example,
		Clean(example, DescriptionBytes): example,
	} {
		require.Zero(t, strings.Compare(want, shown), shown)
	}
	line := Inline(example, DescriptionBytes)
	require.Zero(t, strings.Compare(strings.ReplaceAll(example, "\n", " "), line), line)
}

// A key of a document is shown as its text is, so a credential in one is removed as in any text.
func TestACredentialInAKeyOfADocumentIsRemoved(t *testing.T) {
	for name, text := range map[string]string{
		"bearer":   `{"Bearer abcdef0123456789":"x"}`,
		"nested":   `{"a":[{"Bearer abcdef0123456789":1}]}`,
		"url":      `{"https://user:abcdef0123456789@example.test":true}`,
		"token":    `{"ghp_abcdef0123456789abcdef0123456789":null}`,
		"key=":     `{"password=abcdef0123456789":2}`,
		"indented": "{\n  \"Bearer abcdef0123456789\": \"x\"\n}",
		"split":    "{\"Bear\u200ber abcdef0123456789\":\"x\"}",
	} {
		t.Run(name, func(t *testing.T) {
			require.NotContains(t, Description(text), "abcdef0123456789")
			require.NotContains(t, Clean(text, DescriptionBytes), "abcdef0123456789")
			require.NotContains(t, Inline(text, DescriptionBytes), "abcdef0123456789")
		})
	}
}

// Words with no credential in them are unchanged byte for byte, a document among them, and a long text keeps the same
// start.
func TestANormalTextIsUnchanged(t *testing.T) {
	const paragraph = "Restart every widget.\n\tSee https://example.test/docs/page and the \"widgets\" list: é 中 ✓."
	const document = "{\n  \"kind\": \"Widget\",\n  \"replicas\": 3\n}"
	for _, text := range []string{paragraph, document} {
		require.Equal(t, text, Description(text))
		require.Equal(t, text, Clean(text, DescriptionBytes))
	}
	require.Equal(t, "Restart every widget.", Inline("Restart every widget.", LabelBytes))
	long := strings.Repeat("word ", 4*DescriptionBytes)
	require.Equal(t, long[:DescriptionBytes], Clean(long, DescriptionBytes))
	require.Equal(t, long[:LabelBytes], Inline(long, LabelBytes))
}

// A character that hides in a key does not hide its value: the text is read as it will be shown, as a document when it is one.
func TestACredentialKeyThatAHiddenCharacterSplitsStillHidesItsValue(t *testing.T) {
	for name, text := range map[string]string{
		"zero width":          "{\"to\u200bken\":[\"opaque\"]}",
		"direction":           "{\"to\u202eken\":[\"opaque\"]}",
		"control":             "{\"to\x00ken\":[\"opaque\"]}",
		"escaped in the JSON": `{"to\u200bken":["opaque"]}`,
		"nested":              "{\"a\":{\"pass\u2060word\":{\"value\":\"opaque\"}}}",
		// A document that is longer than what is read of it cannot be judged by its keys, so none of it is shown.
		"a document too long to read whole": `{"token":["opaque"],"pad":"` + strings.Repeat("p", 4*DescriptionBytes) + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			require.NotContains(t, Description(text), "opaque")
			require.NotContains(t, Clean(text, DescriptionBytes), "opaque")
		})
	}
}
