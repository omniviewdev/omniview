package devdiag

import "strings"

// SensitiveKey reports whether key is the name of a credential: whether the value
// of a log field, a map entry or a JSON member with this name should be hidden
// whatever it looks like. Most secrets have no shape that Redact can find (a
// database password, an opaque API token); the name is what gives them away.
//
// The names are those of Redact's key=value pattern (keyWords): what hides the value
// in "password=hunter2" hides the value of a field called password. A few words only
// a name can mean are looked for as well (nameWords): a private key, the key or the
// certificate of a kubeconfig user, a whole kubeconfig, a cookie. A word matches
// without regard to the case of its letters, in the plural as well as in the singular,
// and ends where a word of the key ends: at the end of the key, before anything that
// is not a letter (a separator such as '_', '-' or '.', a digit) and where a camelCase
// word starts. Nothing is required of what comes before it, so authtoken matches as
// authtoken=... does in text.
//
//	matches    token, Token, auth_token, accessToken, X-Api-Key, apikey, API_KEY,
//	           accessKeyId, clientSecret, secret2, db.password, password_hash,
//	           proxy-authorization, x-amz-signature, awsCredential, authtoken,
//	           tokens, secrets, credentials, apiKeys, private_key, privateKey,
//	           client-key-data, client-certificate-data, kubeconfig, cookie, Set-Cookie,
//	           session_token, SessionToken, X-Amz-Security-Token, DB_PASS, GH_PAT,
//	           sentry_dsn, encryptionKey
//	no match   compass, path, encryption_key_id, pass_count, tokenizer, secretary, passwordless_enabled, keyboard, monkey, key,
//	           primary_key, client_key, certificate-authority-data, id, pluginID,
//	           session, sessionID
//
// A bare "key" is not a credential here: it is not in the list, and the host logs
// it as the key of a map entry or of a resource. client_key and ssh_key are not in the
// list either, and neither is certificate-authority-data, which is public. A word
// with letters after it is another word (tokenizer), and so is a plural with letters
// after it (secretsmanager). The letters are matched as ASCII; the long s and the
// Kelvin sign that the text pattern also folds are not looked for in names. Words with
// a sensitive name and a harmless value (token_type, secretName) match all the same:
// the name is all that is looked at. Some words name a credential only where they end
// the name (endWords, shortWords): encryption_key and DB_PASS do, encryption_key_id and
// pass_count do not.
//
// A session is not a word of the list. The host's own handles for an exec, a log and a
// terminal session are called session and sessionID: they correlate the lines of one
// session and are not credentials, and hiding them would cost debugging for no gain.
// What a session holds that is one has a name that matches: session_token, a cookie,
// X-Amz-Security-Token.
//
// A key is looked at only if it holds the start of one of the words (the same first
// test Redact runs on text, with the words of nameWords added), so an ordinary key
// costs a few nanoseconds and no allocation.
func SensitiveKey(key string) bool {
	if misread(key) {
		key = shownText(key, false).out.String()
	}
	return containsNameStart(key) && (hasKeyWord(key) || hasEndWord(key))
}

// hasKeyWord is the exact test SensitiveKey runs on a key that passed its first one.
func hasKeyWord(key string) bool {
	for i := range len(key) {
		if !startsKeyWord(key[i:]) {
			continue
		}
		if n := keyWordLen(key[i:]); n > 0 && (endsWord(key, i+n) || endsPlural(key, i+n)) {
			return true
		}
	}
	return false
}

// tailWords are what can follow a word of endWords or shortWords that still ends the name: which one it is, or how it is written.
const tailWords = `value|base64|b64|hex|old|new|previous|current|0|1|2|3|4|5|6|7|8|9`

// hasEndWord is the test for the words that have to end a key: endWords, and shortWords, which have to begin a word of it too.
func hasEndWord(key string) bool {
	for i := range len(key) {
		n := 0
		if startsEndWord(key[i:]) {
			n = listedLen(key[i:], endWords)
		} else if maybeShortWord(key[i:]) && beginsWord(key, i) && (i > 0 || !hasPrefixFold(key, "pass")) { // A pass alone is a result.
			n = listedLen(key[i:], shortWords)
		}
		if n == 0 {
			continue
		}
		if endsWord(key, i+n) && onlyWords(key[i+n:], tailWords) || endsPlural(key, i+n) && onlyWords(key[i+n+1:], tailWords) {
			return true
		}
	}
	return false
}

// beginsWord reports whether a word of key begins at start: at the start of the key, after anything that is not a letter, and
// where a camelCase word starts (db|Pass, DB|Pass).
func beginsWord(key string, start int) bool {
	if start == 0 || !isLower(key[start-1]) && !isUpper(key[start-1]) {
		return true
	}
	return isUpper(key[start]) && (isLower(key[start-1]) || start+1 < len(key) && isLower(key[start+1]))
}

// nextWord is the first word of a part of a key, and what follows it: letters up to where a word ends (see endsWord), or one digit
// or the digits after the letters. It is empty when there is none.
func nextWord(s string) (string, string) {
	from := 0
	for from < len(s) && !isLower(s[from]) && !isUpper(s[from]) && !isDigit(s[from]) {
		from++
	}
	if from == len(s) {
		return "", ""
	}
	to := from + 1
	if isDigit(s[from]) {
		return s[from:to], s[to:]
	}
	for to < len(s) && (isDigit(s[to]) || (isLower(s[to]) || isUpper(s[to])) && !isDigit(s[to-1]) && !beginsWord(s, to)) {
		to++
	}
	return s[from:to], s[to:]
}

// onlyWords says whether each word of a part of a key is in the list, as it is when there is none.
func onlyWords(s, list string) bool {
	for {
		var word string
		if word, s = nextWord(s); word == "" {
			return true
		}
		if !isWordOf(word, list) {
			return false
		}
	}
}

func isWordOf(word, list string) bool {
	for list != "" {
		var listed string
		if listed, list, _ = strings.Cut(list, "|"); strings.EqualFold(word, listed) {
			return true
		}
	}
	return false
}

// keyWordLen returns the length of the word of keyWords or nameWords that s starts
// with, in any ASCII case, or 0.
func keyWordLen(s string) int {
	if n := listedLen(s, keyWords); n > 0 {
		return n
	}
	return listedLen(s, nameWords)
}

// listedLen returns the length of the word of words, a list in the form of keyWords, that s starts with, in any ASCII case, or 0.
func listedLen(s, words string) int {
	for words != "" {
		var word string
		word, words, _ = strings.Cut(words, "|")
		if n := wordLen(s, word); n > 0 {
			return n
		}
	}
	return 0
}

// wordLen returns the length of the prefix of s that is word, in any ASCII case, or
// 0. Each optionalSeparator in word is an underscore, a hyphen or nothing.
func wordLen(s, word string) int {
	n := 0
	for {
		before, after, optional := strings.Cut(word, optionalSeparator)
		if !hasPrefixFold(s[n:], before) {
			return 0
		}
		n += len(before)
		if !optional {
			return n
		}
		if n < len(s) && (s[n] == '_' || s[n] == '-') {
			n++
		}
		word = after
	}
}

// endsWord reports whether a word of key ends at end, an index of key after the last
// letter of a word of keyWords. It does at the end of the key, before anything that is
// not a letter, before a capital that follows a lower case letter (accessToken|Id) and
// before the last capital of a run of capitals when a lower case letter follows it
// (TOKEN|Value, written TOKENValue); it does not before a lower case letter (tokenizer).
func endsWord(key string, end int) bool {
	if end >= len(key) {
		return true
	}
	next := key[end]
	if isLower(next) {
		return false
	}
	if !isUpper(next) {
		return true
	}
	if !isUpper(key[end-1]) {
		return true
	}
	return end+1 < len(key) && isLower(key[end+1])
}

// endsPlural reports whether the word that ends at end is followed by an s that ends
// the word of the key: tokens, accessKeys, TOKENS, credentials_id.
func endsPlural(key string, end int) bool {
	return end < len(key) && (key[end] == 's' || key[end] == 'S') && endsWord(key, end+1)
}

func isLower(c byte) bool { return 'a' <= c && c <= 'z' }

func isUpper(c byte) bool { return 'A' <= c && c <= 'Z' }

func isDigit(c byte) bool { return '0' <= c && c <= '9' }
