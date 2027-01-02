// Package devdiag sanitizes diagnostics that carry command or tool output before
// they reach typed errors, persisted launch status or logs. Every producer of such
// text (the controller's graph, the supervisor's launch commands, the host's managed
// plugin builder and the SDK verifier) goes through the same redactor so that a
// credential removed in one place cannot survive in another.
package devdiag

import (
	"os"
	"regexp"
	"strings"
)

// MaxBytes bounds the text Safe returns: its tail, where the go command and the
// compilers print the failing line.
const MaxBytes = 8192

const redacted = "[REDACTED]"

// Placeholder is the text that takes the place of a credential, in the text Redact
// returns and wherever else a caller replaces a value it knows to be one.
const Placeholder = redacted

// optionalSeparator stands, in keyWords and nameWords, for "an underscore, a hyphen or
// nothing".
const optionalSeparator = `[_-]?`

// keyWords are the words that mark a key as holding a credential: the one list
// behind both the key=value pattern below, which looks for them in text, and
// SensitiveKey, which looks for them in the name of a field. They are written as a
// regexp alternation in lower case, with optionalSeparator where a separator may be.
// A word added here is found by both; it also has to be added to startsKeyValueWord
// (prefilter.go), which only tells the two when to bother looking.
const keyWords = `token|password|passwd|secret|authorization|api` + optionalSeparator + `key|access` +
	optionalSeparator + `key|credential|signature|private` + optionalSeparator + `key|client` +
	optionalSeparator + `key` + optionalSeparator + `data|client` + optionalSeparator + `certificate` + optionalSeparator + `data`

// textWords are the words that the patterns look for before a value. A name in camel case, secretKey, is found by SensitiveKey
// for the word it begins with, and in text it has to be written out.
const textWords = keyWords + `|secret` + optionalSeparator + `key`

// endWords are the words that name a credential only where they end a name: an encryption key is one, and its id, its type and
// its ARN are not. They are in the same form as keyWords, and are looked for in text as well. A word added here also has to be
// added to startsEndWord (prefilter.go).
const endWords = `passphrase|encryption` + optionalSeparator + `key|signing` + optionalSeparator + `key|master` + optionalSeparator + `key|auth` +
	optionalSeparator + `key|hmac` + optionalSeparator + `key|account` + optionalSeparator + `key|db` + optionalSeparator + `pass`

// shortWords are endWords that also stand within other words (compass, path, compat), so they have to begin a word too: DB_PASS,
// dbPass. A text says "pass=3" of a test run and "first-pass: ok" of a step, so there one has to follow an underscore, or stand in a
// flag. A word added here also has to have its first two letters in firstBytes and in maybeShortWord (prefilter.go).
const shortWords = `pass|pwd|pat|dsn|creds`

// endTextWords are the words of endWords and shortWords as the patterns look for them, and a secret key that ends as the base of others.
const endTextWords = endWords + `|secret` + optionalSeparator + `key` + optionalSeparator + `base|_(?:` + shortWords + `)`

// nameWords are the words that mark the NAME of a field as holding a credential and
// that the key=value pattern does not look for. They are in the same form as keyWords.
// In a name they say what the field holds: a whole kubeconfig, a cookie. In text they are ordinary words
// ("loading kubeconfig: stat ...", "setting a cookie: ..."), and Redact, which
// apperror.PublicText shares, would blank the sentence after them. A word added here is
// found by SensitiveKey only; it also has to be added to startsNameWord (prefilter.go).
//
// The public half of a kubeconfig, certificate-authority-data, is not in the list.
const nameWords = `cookie|kube` + optionalSeparator + `config`

// unquoted is one character of a value that no quote opens. A backslash is part of it, but not before a quote: that is the
// escaped quote that ends a string of a document, which has to stay one.
const unquoted = `(?:\\+[^\s"'\\]|[^\s,;"'\\])`

// The patterns Redact applies. Each is also described, as the least it needs in
// order to match, in rules (spans.go): a new word in one of these has to be added to
// what finds that (prefilter.go) too, or Redact stops running it.
var (
	// Credentials in a URL authority. The class is greedy up to the LAST '@' before
	// the path, so a password that itself contains an unescaped '@' cannot leak the
	// remainder after its first '@'.
	urlUserinfo = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)[^/\s"']*@`)
	// Query strings routinely carry tokens (signatures, API keys, access tokens).
	// The query of every URL is dropped; its path is kept because module proxy
	// failures are undiagnosable without it.
	urlQuery = regexp.MustCompile(`(://[^\s"'?#]*\?)[^\s"']*`)
	// A quote can open the token, escaped where the text is a string of a document.
	bearer = regexp.MustCompile(`(?i)\b(bearer\s+(?:\\*["'])?)` + unquoted + `+`)
	// A secret-looking key, optionally quoted (JSON), with its value. The key may
	// carry a prefix (access_token, GITHUB_TOKEN, x-api-key). The words are keyWords.
	// YAML can write the value under the key, after a mark for a block.
	keyValue = regexp.MustCompile(`(?i)\b([a-z0-9_.-]*(?:` + textWords + `)["']?\s*[:=]\s*(?:[|>][+0-9-]*\s*\n\s*)?["']?)(?:(?:bearer|basic)\s+)?` + unquoted + `+`)
	// The same key with a value that a quote opens: all of the value, up to the quote that ends it, whatever it holds. A value of
	// several words is one secret. A value that is not closed ends with the line.
	keyQuotedDouble = regexp.MustCompile(`(?i)\b([a-z0-9_.-]*(?:` + textWords + `)["']?\s*[:=]\s*")(?:[^"\\\n]|\\.)*`)
	keyQuotedSingle = regexp.MustCompile(`(?i)\b([a-z0-9_.-]*(?:` + textWords + `)["']?\s*[:=]\s*')(?:[^'\\\n]|\\.)*`)
	// The same key in JSON that is written within a string, once or more often: its quotes are escaped.
	keyEscaped = regexp.MustCompile(`(?i)\b([a-z0-9_.-]*(?:` + textWords + `)\\+"\s*:\s*\\+")(?:[^"\\\n]|\\[^"\\\n])*`)
	// A flag of a command that is named for a credential, with its value as the next word. What begins with a hyphen is another flag.
	flagQuoted = regexp.MustCompile(`(?i)((?:^|[\s"'(\[=])--[a-z0-9_.-]*(?:` + textWords + `)[ \t]+")(?:[^"\\\n]|\\.)*`)
	flagValue  = regexp.MustCompile(`(?i)((?:^|[\s"'(\[=])--[a-z0-9_.-]*(?:` + textWords + `)[ \t]+["']?)[^\s"',;<>-][^\s"',;]*`)
	// A sentence that says whose it is before the colon: "Password for bob: …".
	keyFor = regexp.MustCompile(`(?i)\b([a-z0-9_.-]*(?:` + textWords + `)\s+for(?:\s+[^\s:]{1,64}){1,2}:[ \t]+["']?)` + unquoted + `+`)
	// The cookies of a header, each a name and a value. "setting a cookie: failed" is a sentence.
	cookies = regexp.MustCompile(`(?i)(cookie["']?\s*:\s*["']?)[^\s=;,"']+=[^\s;,"']*(?:;\s*[^\s=;,"']+(?:=[^\s;,"']*)?)*`)
	// An API server says what it refuses, in quotes: `spec.password: Invalid value: "…": too short`.
	refusedValue = regexp.MustCompile(`(?i)\b([a-z0-9_.\[\]-]*(?:` + textWords + `)[a-z0-9_.\[\]"'-]*:\s*(?:invalid|unsupported|duplicate) value:\s*)(?:"(?:[^"\\\n]|\\.)*"?|\\+"(?:[^"\\\n]|\\[^"\\\n])*(?:\\+")?)`)
	// A private key, to its end, or as far as it can be one where it has no end.
	keyBlock = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----(?:(?:[^-]|-{1,4}[^-])*-----END [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----|(?:(?:\s|\\[nr])*[A-Za-z0-9+/=]{16,})*)`)
	// Credentials with a recognizable shape wherever they appear, including URL
	// paths: GitHub and GitLab tokens, Slack tokens, AWS access key IDs, JWTs, Stripe keys, and the keys of OpenAI and of
	// the APIs that took its form. A name can begin with "sk-" too, so one of those without a kind has no hyphen further on.
	// An AWS access key id is found after a letter or a digit too: the escape sequence of a terminal ends in a letter, and once it is
	// removed the key stands next to it, with no word boundary in the text as it was given or as it is shown.
	tokenShape = regexp.MustCompile(`(?:\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|glpat-[A-Za-z0-9_-]{20,}|xox[abprs]-[A-Za-z0-9-]{10,}|eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}|[sr]k_(?:live|test)_[A-Za-z0-9]{16,}|sk-(?:(?:proj|svcacct|admin|ant|or)-[A-Za-z0-9_-]{20,}|[A-Za-z0-9]{20,}))|(?:AKIA|ASIA)[0-9A-Z]{16})\b`)
)

// The patterns for endTextWords. They run after the others and change nothing of what those find.
var (
	endQuotedDouble = regexp.MustCompile(`(?i)\b([a-z0-9_.-]*(?:` + endTextWords + `)["']?\s*[:=]\s*")(?:[^"\\\n]|\\.)+`)
	endQuotedSingle = regexp.MustCompile(`(?i)\b([a-z0-9_.-]*(?:` + endTextWords + `)["']?\s*[:=]\s*')(?:[^'\\\n]|\\.)+`)
	endEscaped      = regexp.MustCompile(`(?i)\b([a-z0-9_.-]*(?:` + endTextWords + `)\\+"\s*:\s*\\+")(?:[^"\\\n]|\\[^"\\\n])+`)
	endValue        = regexp.MustCompile(`(?i)\b([a-z0-9_.-]*(?:` + endTextWords + `)["']?\s*[:=]\s*["']?)` + unquoted + `+`)
	endFlagQuoted   = regexp.MustCompile(`(?i)((?:^|[\s"'(\[=])--[a-z0-9_.-]*(?:` + endTextWords + `|-(?:` + shortWords + `))(?:[ \t]+|=)")(?:[^"\\\n]|\\.)+`)
	endFlag         = regexp.MustCompile(`(?i)((?:^|[\s"'(\[=])--[a-z0-9_.-]*(?:` + endTextWords + `|-(?:` + shortWords + `))(?:[ \t]+|=)["']?)[^\s"',;<>-][^\s"',;]*`)
)

// Redact removes credentials from text without bounding it. Truncate only after
// redacting, never before: a cut through the middle of a URL would otherwise
// leave a credential without the scheme that identifies it.
//
// A pattern that cannot match text does not run (see traitsOf): the log sinks call
// Redact for every record.
func Redact(text string) string {
	// Before the patterns' own test: what is not seen can part the very word that the test looks for.
	return redactAs(text, misread(text))
}

// redactAs is [Redact] of a text of which it is known whether the patterns can read it otherwise than a person does.
func redactAs(text string, odd bool) string {
	text = hideWithin(text)
	if odd {
		// Most lines that are read twice hold nothing that a pattern needs, in either reading.
		if traitsOf(text) == 0 && traitsOf(shownText(text, false).out.String()) == 0 {
			return text
		}
		if isDocument(text) {
			return redactDocument(text)
		}
		return redactMisread(text)
	}
	has := traitsOf(text)
	if has != 0 && isDocument(text) {
		return redactDocument(text)
	}
	return applyRules(text, has)
}

// redactWritten is [Redact] of text as it is written.
func redactWritten(text string) string { return applyRules(text, traitsOf(text)) }

// applyRules is redactWritten of a text with these traits.
func applyRules(text string, has traits) string {
	if has == 0 {
		return text
	}
	if spans := commandSpans(text, has); len(spans) > 0 {
		text = hideSpans(text, spans)
	}
	for _, r := range rules() {
		if r.canMatch(has) {
			text = r.replace(text)
		}
	}
	return text
}

// RedactLines returns text with each of its lines redacted by Redact, one at a time. Use
// it for text that holds more than one line, which is what log output and the text of
// an agent's reply are: a pattern that reached across a newline would take the first
// word of the next line for the value of a key at the end of this one, and that line
// would stop being a line of its own.
//
// A value that YAML or JSON writes on the lines under its key is found by the key: a line that holds only the name of a
// credential says that of the lines under it that are indented more. So are the lines of a private key.
//
// Every line keeps the ending it had, and the last one, which has none when the text does
// not end in a newline, keeps none: text can be a chunk that ends in the middle of a line.
// It returns text itself, uncopied, when no line changes. The text can be a string or a
// byte slice, and the result is of the same kind.
func RedactLines[T ~string | ~[]byte](text T) T {
	var out []byte // set at the first line that changes
	var under underKey
	for start := 0; start < len(text); {
		end := lineEnd(text, start)
		next := min(end+1, len(text))
		line := string(text[start:end])
		clean := under.redact(line)
		if out == nil && clean != line {
			out = make([]byte, 0, len(text)+len(clean)-len(line))
			out = append(out, text[:start]...)
		}
		if out != nil {
			out = append(out, clean...)
			out = append(out, text[end:next]...) // the ending: a newline, or nothing
		}
		start = next
	}
	if out == nil {
		return text
	}
	return T(out)
}

// lineEnd returns where the line of text that begins at start ends: the index of its
// newline, or len(text) for a last line that has none.
func lineEnd[T ~string | ~[]byte](text T, start int) int {
	for i := start; i < len(text); i++ {
		if text[i] == '\n' {
			return i
		}
	}
	return len(text)
}

// Tail returns the last limit bytes of text, marked with a leading "..." when it
// had to cut. Redact first.
func Tail(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return "..." + strings.ToValidUTF8(text[len(text)-limit:], "")
}

// Safe sanitizes command or compiler output for a diagnostic: credentials are
// removed (including the values of secret-named environment variables), the
// workspace root and home directory are replaced by placeholders, and only the
// last MaxBytes remain. An empty root is not replaced.
func Safe(text, root string) string {
	text = Redact(text)
	for _, entry := range os.Environ() {
		key, value, ok := strings.Cut(entry, "=")
		key = strings.ToLower(key)
		if ok && len(value) >= 4 && (strings.Contains(key, "token") || strings.Contains(key, "secret") || strings.Contains(key, "password") || strings.Contains(key, "api_key")) {
			text = strings.ReplaceAll(text, value, redacted)
		}
	}
	if root != "" {
		text = strings.ReplaceAll(text, root, "$WORKSPACE")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		text = strings.ReplaceAll(text, home, "$HOME")
	}
	if len(text) > MaxBytes {
		text = strings.ToValidUTF8(text[len(text)-MaxBytes:], "")
	}
	return strings.TrimSpace(text)
}
