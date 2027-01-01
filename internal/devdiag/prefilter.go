package devdiag

import "strings"

// The first bytes of the UTF-8 encodings of the long s (U+017F) and the Kelvin sign
// (U+212A).
const (
	longSLead  = 0xC5
	kelvinLead = 0xE2
)

// traits are what a text holds of the fixed parts of the patterns in devdiag.go.
type traits uint32

const (
	hasCredentialWord traits = 1 << iota // a word of textWords
	hasBearer                            // bearer
	hasCookie                            // cookie
	hasPrivateKey                        // PRIVATE KEY
	hasTokenPrefix                       // a prefix of tokenShape
	hasLogin                             // see mayLogin
	hasUserinfo                          // "://" and '@'
	hasQuery                             // "://" and '?'
	hasSeparator                         // ':' or '='
	hasColon                             // ':'
	hasEquals                            // '='
	hasDoubleQuote                       // '"'
	hasSingleQuote                       // a single quote
	hasEscapedQuote                      // a backslash and '"'
	hasFlag                              // "--"
	hasValueWord                         // "value:"
	hasEndWordText                       // a word of endTextWords, or one of shortWords after a hyphen
	hasCurl                              // curl
	hasCLI                               // the end of redis-cli
)

// traitsOf is the cheap test in front of the patterns: a pattern whose traits (rule.needs) text does not have cannot match,
// so it does not run. That is exact. A trait that is there only says that the pattern has to run.
//
// What one pattern writes in the place of a credential holds none of the fixed parts, and no part can come to be across it. So
// the traits of the text that came in also stand for what the patterns before have left.
//
// The log sinks call Redact for every message and every field. The patterns cost some 100 ns for each byte of a long text; this
// costs a few ns a byte at most and allocates nothing.
//
// The patterns that ignore case fold more than ASCII: a long s (U+017F) is an s and
// the Kelvin sign (U+212A) is a k. Those two are the only characters outside ASCII
// that fold onto a letter, and each counts here as any of the words.
func traitsOf(text string) traits {
	has := wordsIn(text)
	if strings.Contains(text, "://") {
		has |= when(strings.IndexByte(text, '@') >= 0, hasUserinfo) | when(strings.IndexByte(text, '?') >= 0, hasQuery)
	}
	has |= when(mayLogin(text), hasLogin)
	if has&(hasCredentialWord|hasEndWordText|hasCookie) == 0 {
		return has // What follows is only of use beside one of these.
	}
	has |= when(strings.IndexByte(text, ':') >= 0, hasColon|hasSeparator) | when(strings.IndexByte(text, '=') >= 0, hasEquals|hasSeparator)
	has |= when(strings.IndexByte(text, '\'') >= 0, hasSingleQuote) | when(strings.Contains(text, "--"), hasFlag)
	if strings.IndexByte(text, '"') >= 0 {
		has |= hasDoubleQuote | when(strings.Contains(text, `\"`), hasEscapedQuote)
	}
	return has | when(has&hasColon != 0 && containsValueWord(text), hasValueWord)
}

func when(holds bool, t traits) traits {
	if holds {
		return t
	}
	return 0
}

// containsValueWord says whether text holds "value:", in any case.
func containsValueWord(text string) bool {
	const word = "value"
	for from := 0; ; {
		at := strings.IndexByte(text[from:], ':')
		if at < 0 {
			return false
		}
		from += at + 1
		if start := from - 1 - len(word); start >= 0 && hasPrefixFold(text[start:], word) {
			return true
		}
	}
}

// firstBytes and secondBytes are how the words and prefixes of wordTraits begin: a first and a second byte that share a bit can begin one.
var firstBytes, secondBytes = func() ([256]uint32, [256]uint32) { //nolint:gochecknoglobals // Never written again.
	var first, second [256]uint32
	for i, start := range [...]struct{ first, second string }{
		{"aA", "uUpPcCKS"}, {"bB", "eE"}, {"cC", "rRoOlLu"}, {"e", "y"}, {"g", "hil"}, {"pP", "aArR"}, {"sS", "eEiI"}, {"tT", "oO"}, {"x", "o"},
		{"eE", "nN"}, {"mM", "aA"}, {"hH", "mM"}, {"dD", "bB"}, {"_-", "pPdDcC"}, {"rs", "k"},
		{"\xC5", "\xBF"}, {"\xE2", "\x84"},
	} {
		for _, b := range []byte(start.first) {
			first[b] |= 1 << i
		}
		for _, b := range []byte(start.second) {
			second[b] |= 1 << i
		}
	}
	return first, second
}()

// wordsIn is which words and prefixes of the patterns text holds.
func wordsIn(text string) traits {
	var has traits
	for i := 1; i < len(text); i++ {
		if firstBytes[text[i-1]]&secondBytes[text[i]] != 0 {
			has |= wordTraits(text[i-1:])
		}
	}
	return has
}

// wordTraits is which word or prefix of a pattern s starts with.
func wordTraits(s string) traits {
	switch {
	case strings.HasPrefix(s, "\u017f") || strings.HasPrefix(s, "\u212a"):
		return hasCredentialWord | hasEndWordText | hasBearer | hasCookie
	case strings.HasPrefix(s, "PRIVATE KEY"):
		return hasPrivateKey
	case hasPrefixFold(s, "bearer"):
		return hasBearer
	case hasPrefixFold(s, "cookie"):
		return hasCookie
	case strings.HasPrefix(s, "curl"):
		return hasCurl
	case strings.HasPrefix(s, "-cli"):
		return hasCLI
	case startsKeyValueWord(s):
		return hasCredentialWord | when(startsEndWord(s), hasEndWordText)
	case startsEndWord(s), (s[0] == '_' || s[0] == '-') && startsShortWord(s[1:]) == notALetter:
		return hasEndWordText
	case startsToken(s):
		return hasTokenPrefix
	}
	return 0
}

// What follows a word of shortWords that a text starts with.
type follower int

const (
	noShortWord follower = iota
	notALetter           // the end, or anything but a letter
	aLetter
)

// maybeShortWord says whether s starts with the first two letters of a word of shortWords.
func maybeShortWord(s string) bool {
	if len(s) < len("pat") {
		return false
	}
	switch s[1] | 0x20 {
	case 'a', 'w':
		return s[0]|0x20 == 'p'
	case 's':
		return s[0]|0x20 == 'd'
	case 'r':
		return s[0]|0x20 == 'c'
	}
	return false
}

// startsShortWord says whether s starts with a word of shortWords, and what follows it.
func startsShortWord(s string) follower {
	if !maybeShortWord(s) {
		return noShortWord
	}
	n := listedLen(s, shortWords)
	switch {
	case n == 0:
		return noShortWord
	case n == len(s) || !isLower(s[n]) && !isUpper(s[n]):
		return notALetter
	}
	return aLetter
}

// startsShortName says whether a name that text holds can have a word of shortWords at i: it begins a word there, and does not go on in small
// letters but for a plural. An escape of a document can stand right before a name.
func startsShortName(text string, i int) bool {
	if !maybeShortWord(text[i:]) || !beginsWord(text, i) && (i < len(`\n`) || text[i-2] != '\\') {
		return false
	}
	switch startsShortWord(text[i:]) {
	case notALetter:
		return true
	case aLetter:
		n := listedLen(text[i:], shortWords)
		return endsWord(text, i+n) || endsPlural(text, i+n)
	case noShortWord:
	}
	return false
}

// MayCarryCredential reports whether text could hold what Redact would change, or a
// name that SensitiveKey would hide: it is for a caller that has a document to read (a
// value written out as JSON, say) and wants to know whether reading it can find
// anything. false is exact: neither Redact nor SensitiveKey, applied to any string or
// to any key of the document, can act. true only says that it has to be read.
//
// A document has its separators in its structure, and a name does not need one, so this
// looks for the start of every word, the words of nameWords included, wherever it is.
func MayCarryCredential(text string) bool {
	// What the patterns can read otherwise than a person does has to be read to tell.
	// A value written as JSON holds a control as an escape: only a reading of the document shows what it says.
	if holdsUnseen(text) || strings.Contains(text, `\u`) || strings.Contains(text, `\b`) || strings.Contains(text, `\f`) {
		return true
	}
	if strings.Contains(text, "://") && strings.ContainsAny(text, "@?") {
		return true
	}
	return mayLogin(text) || containsNameStart(text)
}

// containsNameStart reports whether some position of text starts a word of keyWords, of
// nameWords, of endWords or of shortWords.
func containsNameStart(text string) bool {
	for i := range len(text) {
		switch text[i] {
		case 'a', 'A', 'b', 'B', 'c', 'C', 'd', 'D', 'e', 'E', 'g', 'h', 'H', 'k', 'K', 'm', 'M', 'p', 'P', 'r', 's', 'S', 't', 'T', 'x', '-', longSLead, kelvinLead:
			if startsKeyWord(text[i:]) || startsShortName(text, i) {
				return true
			}
		}
	}
	return false
}

// startsKeyWord reports whether s starts with the first part of a word that SensitiveKey
// looks for: one of the patterns' or one of nameWords.
func startsKeyWord(s string) bool {
	return wordTraits(s) != 0 || startsNameWord(s)
}

// startsKeyValueWord reports whether s starts with the first part of a word of textWords.
func startsKeyValueWord(s string) bool {
	switch s[0] | 0x20 { // folds ASCII case; no other byte becomes a letter
	case 'a':
		return hasPrefixFold(s, "authorization") || startsKeyName(s, "api", "key") || startsKeyName(s, "access", "key")
	case 'c':
		return hasPrefixFold(s, "credential") || startsKeyName(s, "client", "key") || startsKeyName(s, "client", "certificate")
	case 'p':
		return hasPrefixFold(s, "password") || hasPrefixFold(s, "passwd") || startsKeyName(s, "private", "key")
	case 's':
		return hasPrefixFold(s, "secret") || hasPrefixFold(s, "signature")
	case 't':
		return hasPrefixFold(s, "token")
	}
	return false
}

// startsEndWord reports whether s starts with the first part of a word of endWords, or with the secret key of endTextWords.
func startsEndWord(s string) bool {
	switch s[0] | 0x20 {
	case 'a':
		return startsKeyName(s, "auth", "key") || startsKeyName(s, "account", "key")
	case 'd':
		return startsKeyName(s, "db", "pass")
	case 'e':
		return startsKeyName(s, "encryption", "key")
	case 'h':
		return startsKeyName(s, "hmac", "key")
	case 'm':
		return startsKeyName(s, "master", "key")
	case 'p':
		return hasPrefixFold(s, "passphrase")
	case 's':
		return startsKeyName(s, "signing", "key") || startsKeyName(s, "secret", "key")
	}
	return false
}

// startsToken reports whether s starts with a prefix of tokenShape.
func startsToken(s string) bool {
	switch s[0] {
	case 'A':
		return strings.HasPrefix(s, "AKIA") || strings.HasPrefix(s, "ASIA")
	case 'e':
		return strings.HasPrefix(s, "eyJ")
	case 'g':
		return len(s) > 3 && s[1] == 'h' && s[3] == '_' && strings.IndexByte("pousr", s[2]) >= 0 ||
			strings.HasPrefix(s, "github_pat_") || strings.HasPrefix(s, "glpat-")
	case 'r', 's':
		return strings.HasPrefix(s[1:], "k_live_") || strings.HasPrefix(s[1:], "k_test_") || strings.HasPrefix(s, "sk-")
	case 'x':
		return len(s) > 4 && s[1] == 'o' && s[2] == 'x' && strings.IndexByte("abprs", s[3]) >= 0 && s[4] == '-'
	}
	return false
}

// startsNameWord reports whether s starts with the first part of a word of nameWords.
func startsNameWord(s string) bool {
	switch s[0] | 0x20 {
	case 'c':
		return hasPrefixFold(s, "cookie")
	case 'k':
		return startsKeyName(s, "kube", "config")
	}
	return false
}

// startsKeyName reports whether s starts with first, an optional '_' or '-', and
// second, in any case: api_key, API-KEY, accesskey, kube-config.
func startsKeyName(s, first, second string) bool {
	if !hasPrefixFold(s, first) {
		return false
	}
	s = s[len(first):]
	if s != "" && (s[0] == '_' || s[0] == '-') {
		s = s[1:]
	}
	return hasPrefixFold(s, second)
}

// hasPrefixFold reports whether s starts with lower, ignoring ASCII case. lower
// must be lower case.
func hasPrefixFold(s, lower string) bool {
	if len(s) < len(lower) {
		return false
	}
	for i := range len(lower) {
		c := s[i]
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lower[i] {
			return false
		}
	}
	return true
}
