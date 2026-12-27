package devdiag

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

const colour, zeroWidth = "\x1b[31m", "\u200b"

// A line of a private key, and the value under its name, are decided by what a person reads on the line.
func TestWhatIsNotSeenOnALineDoesNotEndWhatTheLinesBeforeBegan(t *testing.T) {
	const first, last = "MIIEvQIBADANBgkqhkiG9w0BAQ", "c2VjcmV0c2VjcmV0c2VjcmV0"
	for name, text := range map[string]string{
		"a colour code on a line of the key": "-----BEGIN PRIVATE KEY-----\n" + first + "\n" + colour + first + "\n" + last + "\n-----END PRIVATE KEY-----",
		"a zero-width space on a line":       "-----BEGIN PRIVATE KEY-----\n" + first + zeroWidth + "\n" + last + "\n-----END PRIVATE KEY-----",
		"a zero-width space in BEGIN":        "-----BEGIN PRI" + zeroWidth + "VATE KEY-----\n" + first + "\n" + last,
		"a colour around the whole key":      colour + "-----BEGIN PRIVATE KEY-----" + colour + "\n" + colour + first + colour + "\n" + colour + last,
		"a name with a zero-width space":     "pass" + zeroWidth + "word:\n  " + last,
		"a name in a colour":                 colour + "password:" + colour + "\n  " + last,
		"a value in a colour":                "password:\n  " + colour + last,
	} {
		t.Run(name, func(t *testing.T) {
			out := RedactLines(text)
			require.NotContains(t, out, first, "%q", out)
			require.NotContains(t, out, last, "%q", out)
		})
	}
}

// The token that a line ending in "bearer" hides is the first word after it that is not a time.
func TestTheTimeBeforeATokenIsPassedOver(t *testing.T) {
	const token = "s3cr3tTOKENvalue"
	for name, tc := range map[string]struct{ in, want string }{
		"a time on the line": {"Bearer\n2026-12-26T18:19:38.180Z " + token, "Bearer\n2026-12-26T18:19:38.180Z [REDACTED]"},
		"a time in brackets": {"Bearer\n[18:19:38] " + token, "Bearer\n[18:19:38] [REDACTED]"},
		"a line of the time": {"Bearer\n2026-12-26 18:19:38\n" + token, "Bearer\n2026-12-26 18:19:38\n[REDACTED]"},
		"a sentence follows": {"the Bearer\nValues of version 2 apply", "the Bearer\nValues of version 2 apply"},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, tc.want, RedactLines(tc.in))
		})
	}
}

// A vertical tab and a form feed are controls, not spaces, and a value that ends in a space of Unicode takes all of it.
func TestAControlThatIsASpaceAndASpaceAtTheEndOfAValue(t *testing.T) {
	const head, tail = "s3cr3tHEAD", "valueTAIL"
	for _, text := range []string{
		"Bearer " + head + "\f" + tail,
		"Bearer " + head + "\v" + tail,
		"Bearer " + head + "\u0085" + tail,
		"Bea\vrer " + head + tail,
		"Bea\frer " + head + tail,
		"Bea\ue000rer " + head + tail,
		`Authorization: Bearer "` + head + tail + `"`,
		`Bearer '` + head + tail + `'`,
		`{"header":"Bearer \"` + head + tail + `\""}`,
	} {
		out := Redact(text)
		require.NotContains(t, out, head, "%q: %q", text, out)
		require.NotContains(t, out, tail, "%q: %q", text, out)
	}
	for _, text := range []string{
		"password=abc\u00a0", "token=x\u3000y", "password=\"abc\u2003", "Bearer abc\u00a0",
	} {
		out := Redact(text)
		require.True(t, utf8.ValidString(out), "%q: %q", text, out)
	}
}

// Every credential of a long text that holds what is not seen is replaced, and the patterns read no byte of it again for
// each credential before.
func TestManyCredentialsBesideWhatIsNotSeen(t *testing.T) {
	text := strings.Repeat("token=a ", 2000) + "\x00"
	_, again, complete := Spans(text, math.MaxInt)
	require.True(t, complete)
	require.LessOrEqual(t, again, len(text))
	require.Equal(t, strings.Repeat("token=[REDACTED] ", 2000)+"\x00", Redact(text))
}

// A value that JSON writes holds a control as an escape, which only a reading of the document undoes.
func TestADocumentWithAnEscapedControlHasToBeRead(t *testing.T) {
	for _, value := range []string{"Bea\x00rer t", "Bea\x1b[31mrer t", "Bea\brer t", "Bea\frer t", "Bea\vrer t"} {
		data, err := json.Marshal(map[string]string{"header": value})
		require.NoError(t, err)
		require.True(t, MayCarryCredential(string(data)), "%s", data)
	}
}

// No text stops the redactor, what is UTF-8 stays UTF-8, and a second redaction changes nothing.
func FuzzRedact(f *testing.F) {
	for _, seed := range []string{
		"", "plain line", "a\tb", colour + "warn" + colour, "Bearer abc", "Bea" + zeroWidth + "rer abc", "Bearer\nabc12345678",
		"password=abc\u00a0", "token=\"a b\" x", `{"token":"a\u0000b"}`, "-----BEGIN PRIVATE KEY-----\nMIIE\n", "pass\u00adword:\n  v",
		"https://u:p@host/a?q=1\x00", "Cookie:\x00\x04=\f040=03U =\f0 0=\x00", `{"e":"Bearer\nabc12345"}`, `Bea\u0001rer x`, `token=a\tb \u`, `\udb40\udc41 password:\n x`, "Bearer \"x\"", "Bearer token: x\u2028y", "--password " + zeroWidth + " x", "cookie: a=b\f; c=d",
		"Authorization: Bearer\n\u00a0x1234567", "\x1b]0;title\x07Bearer x", "\x1b", "\xff Bearer \xfe",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		for name, redact := range map[string]func(string) string{"Redact": Redact, "RedactLines": RedactLines[string]} {
			out := redact(text)
			if utf8.ValidString(text) {
				require.True(t, utf8.ValidString(out), "%s(%q) = %q", name, text, out)
			}
			require.Equal(t, out, redact(out), "%s twice of %q", name, text)
		}
	})
}

// A plugin's log arrives as JSON: a control and a line break are escapes there, and are read as what they stand for.
func TestAnEscapeOfJSONIsReadAsTheCharacterItStandsFor(t *testing.T) {
	const token = "RgG15F8VA8VMpm6Aff69ZUu8nnLdS"
	for _, value := range []string{
		"Bearer\n" + token, "Bearer\r\n" + token, "Bearer\t" + token, "Be\x01arer " + token, "Bearer\x03" + token,
		"Bea\brer " + token, "Bea\frer " + token, "Bea\x00rer\n\x1b[31m" + token, "Bea\u200brer " + token,
		"Bearer \U000E0041" + token, `{"h":"Be` + "\x01" + `arer ` + token + `"}`, "Authorization: Bearer \"" + token + "\"",
		// A colour code written as an escape is left out whole.
		"\x1b[32mBearer\x1b[0m " + token, "authorization: \x1b[33mBearer " + token, "Bea\x1b[31mrer " + token,
	} {
		data, err := json.Marshal(map[string]string{"level": "warn", "error": value})
		require.NoError(t, err)
		out := RedactLines(string(data))
		require.NotContains(t, out, token, "%s -> %s", data, out)
		require.True(t, json.Valid([]byte(out)), "%s -> %s", data, out)
	}
	// As an encoder writes it that escapes what is not ASCII.
	for _, line := range []string{`{"error":"Bea\u200brer ` + token + `"}`, `{"error":"Bearer\u00a0` + token + `"}`, `{"error":"Bea\udb40\udc41rer ` + token + `"}`} {
		require.NotContains(t, RedactLines(line), token, "%s", line)
	}
	for _, value := range []string{"\x1b[32mghp_" + token + "\x1b[0m", "\x1b\x1b[32mghp_" + token} {
		data, err := json.Marshal(map[string]string{"@message": value})
		require.NoError(t, err)
		require.NotContains(t, RedactLines(string(data)), token, "%s", data)
	}
	// As Go's %q writes them in a log of text.
	for _, value := range []string{
		"Bea\x00rer " + token, "Bea\vrer " + token, "Bea\arer " + token, "\x1b[32mBearer\x1b[0m " + token, "Bea\U000E0041rer " + token,
	} {
		line := fmt.Sprintf("header=%q", value)
		require.NotContains(t, RedactLines(line), token, "%s", line)
	}
	require.Equal(t, `cannot open C:\new\table: no such file`, Redact(`cannot open C:\new\table: no such file`))
}

// A backslash in a token is part of it; one before a quote ends it, so that a document stays one.
func TestABackslashInATokenIsPartOfIt(t *testing.T) {
	require.Equal(t, "Bearer [REDACTED]", Redact(`Bearer abc\def`))
	require.JSONEq(t, `{"h":"Bearer \"[REDACTED]\""}`, Redact(`{"h":"Bearer \"abc123\""}`))
}

// A quoted value of a message is written with escaped quotes in a line of JSON.
func TestAQuotedValueOfAMessageInAJSONLineIsRedacted(t *testing.T) {
	const secret = "Hx7fQ2pLm9TzKd"
	for _, message := range []string{`password: "` + secret + `"`, `token: "` + secret + `"`, `api_key="two words ` + secret + `"`} {
		line, err := json.Marshal(map[string]string{"@level": "warn", "@message": message})
		require.NoError(t, err)
		out := RedactLines(string(line))
		require.NotContains(t, out, secret, "%s -> %s", line, out)
		require.True(t, json.Valid([]byte(out)), "%s -> %s", line, out)
	}
	// A character of two code units, written as JSON twice.
	require.NotContains(t, RedactLines(`{"h":"Be\\udb40\\udc41arer `+secret+`"}`), secret)
}

// A redaction stays within a string of a document: a message that ends where a value would begin takes nothing of what
// follows it.
func TestARedactionDoesNotCrossTheEndOfAJSONString(t *testing.T) {
	for _, message := range []string{
		"password:\n", "api_key:\t", "Authorization:\n", "token:", "password=", `secret: "`, "cookie:\n", "--token ",
	} {
		line, err := json.Marshal([]any{map[string]string{"@message": message}, "info", "next"})
		require.NoError(t, err)
		out := Redact(string(line))
		require.True(t, json.Valid([]byte(out)), "%s -> %s", line, out)
		require.Contains(t, out, `},"info","next"]`, "%s -> %s", line, out)
	}
	// A value that is no string is replaced by one.
	require.JSONEq(t, `{"password":"[REDACTED]","n":1}`, Redact(`{"password":12345,"n":1}`))
}

// A line of a log that is a document is still one after its redaction.
func FuzzRedactKeepsADocument(f *testing.F) {
	for _, seed := range []string{
		`{"@message":"password:\n","a":"b"}`, `{"token":12345,"x":[true,null]}`, `{"m":"Bearer \"abc\""}`, `{"m":"--token x\"","n":1}`,
		`{"password":{"a":"b"}}`, `{"m":"-----BEGIN PRIVATE KEY-----","k":"MIIE"}`, `{"m":"https://u:p@h/?q=","n":"cookie: a=b"}`,
		`["token=\\","\u001b[32mBearer\u001b[0m x"]`, `{"m":"password: \"a b","n":"\""}`,
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, line string) {
		if !json.Valid([]byte(line)) || strings.ContainsRune(line, '\n') {
			return
		}
		out := RedactLines(line)
		require.True(t, json.Valid([]byte(out)), "%s -> %s", line, out)
		require.Equal(t, out, RedactLines(out), "twice of %s", line)
	})
}

// No pattern knows what a list or an object under the name of a credential holds: all of it is replaced.
func TestAListOrAnObjectUnderASecretNameIsRedacted(t *testing.T) {
	out := Redact(`{"token":["opaque1"],"secret":{"data":{"k":"opaque2"}},"pass\u0077ord":[ "opaque3" ],"secrets":[],"tokenizer":["kept"],"n":1}`)
	require.JSONEq(t, `{"token":"[REDACTED]","secret":"[REDACTED]","password":"[REDACTED]","secrets":[],"tokenizer":["kept"],"n":1}`, out)
}
