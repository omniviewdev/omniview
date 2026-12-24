package agentout

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devdiag"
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
			const password = "https://user:hunter2secret"
			url := password + between + "@example.test/"
			for _, limit := range []int{DescriptionBytes, LabelBytes} {
				// Behind padding that is read and not shown, so placed that a cut at four times the bound would fall between
				// the password and its "@".
				padding := strings.Repeat("\x00", 4*limit-5-len(password))
				for _, text := range []string{"see " + url + strings.Repeat("p", 4*limit), "see " + padding + " " + url} {
					require.NotContains(t, Clean(text, limit), "hunter2")
					require.NotContains(t, Inline(text, limit), "hunter2")
				}
			}
		})
	}
	long := strings.Repeat("x", 100*DescriptionBytes)
	require.Equal(t, long[:DescriptionBytes], Description(long), "a long word is cut, not left out")
}

// A text that is too long to read whole is not shown: a description says so, and a name is left to what stands for it.
func TestATextThatIsTooLongSaysSo(t *testing.T) {
	const sentence = "Description too long to show."
	for _, text := range []string{strings.Repeat("x", 256<<10+1), strings.Repeat(" ", 256<<10) + "x"} {
		require.Equal(t, sentence, Description(text))
		require.Equal(t, sentence, Clean(text, DescriptionBytes))
		require.Empty(t, Inline(text, LabelBytes))
		require.Empty(t, Label(text))
	}
}

// A pattern that reaches across a line break can take the name on the next line for a value, and leave what that name
// names. A text where it does is not shown.
func TestAMatchAcrossLinesLeavesNoCredentialBehind(t *testing.T) {
	for name, c := range map[string]struct{ text, secret string }{
		"a key under a key":        {"secret:\n  password: hunter2", "hunter2"},
		"a list of schemes":        {"Schemes: basic, bearer\npassword: hunter2", "hunter2"},
		"names with no value":      {"Set these:\nusername:\npassword:\ntoken: hunter2", "hunter2"},
		"in a document":            {`{"a":"secret:\n  password: hunter2"}`, "hunter2"},
		"a header":                 {"Authorization: Bearer\nabcdef0123456789", "abcdef0123456789"},
		"a token under a key":      {"secret:\n  token: opaque", "opaque"},
		"a scheme and then a line": {"password=bearer \nabcdef0123456789", "abcdef0123456789"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, shown := range every(c.text) {
				require.NotContains(t, shown, c.secret)
			}
		})
	}
	// Nothing of it is lost without saying so.
	require.Equal(t, "[REDACTED]", Description("scheme: bearer\nbearerFormat: JWT"))
}

// Two readings of a text that disagree on what is a credential show none of it.
func TestReadingsThatDisagreeShowNothing(t *testing.T) {
	for name, c := range map[string]struct{ text, secret string }{
		"another space taken for the value":    {"Bearer \u00a0 opaque", "opaque"},
		"an escaped invisible character":       {`{"msg":"Bea\u200brer opaque"}`, "opaque"},
		"an invisible character in a document": {"{\"msg\":\"Bea\u200brer opaque\"}", "opaque"},
		"an example in prose":                  {`Example: {"cookie":"opaque"}`, "opaque"},
		"two documents":                        {"{\"cookie\":\"opaque\"}\n{}", "opaque"},
		"an array in prose":                    {`see [{"cookie":"opaque"}] here`, "opaque"},
		"a document in a document twice":       {`{"a":"{\"b\":\"{\\\"cookie\\\":\\\"opaque\\\"}\"}"}`, "opaque"},
		"a document deeper than is read":       {nested(6, `{"cookie":"opaque"}`), "opaque"},
		"an example in a string of a document": {`{"a":"Example: {\"cookie\":\"opaque\"}"}`, "opaque"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, shown := range every(c.text) {
				require.NotContains(t, shown, c.secret, "%q", c.text)
			}
		})
	}
}

// What any reading of a text takes for a credential is hidden in what is shown, or none of the text is shown.
func TestACredentialThatOneReadingMissesIsNotShown(t *testing.T) {
	for name, text := range map[string]string{
		"a carriage return before the name": "secret:\r  token: opaque",
		"matches that overlap":              "Bearer token: opaque",
		"a large example":                   `Example: {"cookie":"opaque","pad":"` + strings.Repeat("p", 64<<10) + `"}`,
		"an array with no member":           `Example: ["Bea\u200brer opaque"]`,
		"a document that is a string":       `"{\"cookie\":\"opaque\"}"`,
	} {
		t.Run(name, func(t *testing.T) {
			for _, shown := range every(text) {
				require.NotContains(t, shown, "opaque")
			}
		})
	}
}

// A line break or a control character within a document does not turn its keys off, and a value that a quote opens is
// hidden to where the quote ends it, on whatever line.
func TestALineBreakWithinADocumentOrAQuotedValueHidesNothingLess(t *testing.T) {
	for name, text := range map[string]string{
		"a control and a next line in a value": "{\"cookie\":\"\x00a\u0085opaque\"}",
		"a control and a next line elsewhere":  "{\"secretName\":\"opaque\",\"note\":\"a\x00b\u0085c\"}",
		"a control in a key":                   "{\"to\x00ken\":[\"opaque\"],\"note\":\"a\u0085b\"}",
		"a quoted value of two lines":          "password: \"first\nopaque\"",
		"a single-quoted value of two lines":   "password: 'first\nopaque'",
	} {
		t.Run(name, func(t *testing.T) {
			for _, shown := range every(text) {
				require.NotContains(t, shown, "opaque", "%q", text)
			}
		})
	}
	// A quote that never closes hides all of the text, not half of the value.
	for _, text := range []string{"password: \"first\nopaque", "password: 'first\nopaque"} {
		require.Equal(t, "[REDACTED]", Description(text))
		require.Equal(t, "[REDACTED]", Inline(text, LabelBytes))
	}
}

// The documents within a text are read within bounds: a text with more of them, or more to look through, than is read is
// not shown. Brackets that hold no string hold no name and no value, and do not count.
func TestATextWithMoreDocumentsThanAreReadIsNotShown(t *testing.T) {
	const example = `{"a":"b"} `
	require.Equal(t, strings.Repeat(example, 64), Clean(strings.Repeat(example, 64), TextBytes))
	require.Equal(t, "[REDACTED]", Clean(strings.Repeat(example, 65), TextBytes))
	require.Equal(t, "[REDACTED]", Clean(strings.Repeat("{ ", 4000), TextBytes))
	brackets := strings.Repeat("see [1] ", 200) + example
	require.Equal(t, brackets, Clean(brackets, TextBytes))
}

// Every way of reading a text is charged to one bound, so a document of many strings that each take long to read cannot
// take longer than one long text.
func TestAReadingLooksThroughABoundedNumberOfBytes(t *testing.T) {
	text := "[" + strings.Repeat(`"`+strings.Repeat("[", 1000)+`",`, 199) + `""]`
	var r reading
	require.Equal(t, "[REDACTED]", r.redacted(text))
	require.LessOrEqual(t, r.read, maxRead+TextBytes, "bytes looked through")
}

// FuzzCleanShowsNothingThatALineByLineReadingHides holds the cleaner to what redacting a text line by line hides, as it
// stands, as it is shown and with its escapes written out: whatever that hides, no entry of the cleaner shows.
func FuzzCleanShowsNothingThatALineByLineReadingHides(f *testing.F) {
	const secret = "zq9secretvalue"
	for _, seed := range []string{
		"secret:\n  password: " + secret,
		"Schemes: basic, bearer\npassword: " + secret,
		"Set these:\nusername:\npassword:\ntoken: " + secret,
		`{"a":"secret:\n  password: ` + secret + `"}`,
		"Authorization: Bearer\n" + secret,
		"password=bearer \n" + secret,
		"Bearer \u00a0 " + secret,
		"Bea\u200brer " + secret,
		`Example: {"cookie":"` + secret + `"}`,
		"see https://user:" + secret + "\x1b[1 q@example.test/",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		lines := view{text: devdiag.RedactLines(text), at: nil, base: 0}
		for _, reads := range []view{lines.canonical(false), lines.canonical(true), lines.canonical(false).unescaped()} {
			if strings.Contains(reads.text, secret) {
				return
			}
		}
		for _, shown := range every(text) {
			if strings.Contains(shown, secret) {
				t.Fatalf("%q shows %q", text, shown)
			}
		}
	})
}

// nested is document held as a string in a document, levels deep.
func nested(levels int, document string) string {
	for range levels {
		held, err := json.Marshal(map[string]string{"a": document})
		if err != nil {
			panic(err)
		}
		document = string(held)
	}
	return document
}

// What is shown is laid out last: an escape that stands for a line break cannot put one in a title.
func TestATitleStaysOneLine(t *testing.T) {
	text := "Bear\u200ber" + `\u0020opaque\nNext`
	for _, shown := range []string{Inline(text, LabelBytes), Label(text)} {
		require.NotContains(t, shown, "\n")
		require.NotContains(t, shown, "opaque")
	}
}

// What is invisible does not blank a text by itself: a credential that both readings find is removed where it stands.
func TestAJoinedEmojiDoesNotBlankAText(t *testing.T) {
	require.Equal(t, "Family \U0001F468\U0001F469 icon. Set token=[REDACTED] here.",
		Description("Family \U0001F468\u200d\U0001F469 icon. Set token=abc123secretvalue here."))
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
