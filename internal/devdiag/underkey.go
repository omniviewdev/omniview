package devdiag

import "strings"

// underKey is what the lines before say of the next one.
type underKey struct {
	// inKey: a private key began and did not end.
	inKey bool
	// named: the line before held only the name of a credential. Its value is indented by more than indent, and with block it can have more lines than one.
	named, block bool
	indent       int
	// bearer: a line ended with the word "bearer", and its token may begin the next line that has a word.
	bearer bool
}

// redact is [Redact] for a line that follows the ones before.
func (u *underKey) redact(line string) string {
	body := strings.TrimSpace(line)
	if u.inKey && isKeyLine(body) {
		u.inKey = !strings.Contains(body, "-----END ")
		return hidden(line, body)
	}
	u.inKey = false
	if u.bearer && body != "" {
		u.bearer = false
		token := strings.TrimLeft(body, `"'`)
		if end := strings.IndexAny(token, " \t\"',;"); end >= 0 {
			token = token[:end]
		}
		if looksIssued(token) {
			line = strings.Replace(line, token, redacted, 1)
			body = strings.TrimSpace(line)
		}
	}
	u.bearer = u.bearer && body == "" || endsWithBearer(body)
	if u.named && indentOf(line) > u.indent && (u.block || !isMember(body)) {
		u.named = u.block
		return hidden(line, body)
	}
	if body != "" || !u.block {
		u.named = false
	}
	if strings.Contains(body, "PRIVATE KEY") {
		at := strings.LastIndex(body, "-----BEGIN ")
		u.inKey = at >= 0 && strings.Contains(body[at:], "PRIVATE KEY") && !strings.Contains(body[at:], "-----END ")
	} else if name, block, ok := onlyName(body); ok && SensitiveKey(name) {
		u.named, u.block, u.indent = true, block, indentOf(line)
	}
	return Redact(line)
}

// hidden is line with its indentation and its ending and nothing else.
func hidden(line, body string) string {
	if body == "" {
		return line
	}
	at := strings.Index(line, body)
	return line[:at] + redacted + line[at+len(body):]
}

// keyHeaders are the lines that can stand in a private key before its characters.
const keyHeaders = " Proc-Type: DEK-Info: Version: Comment: Hash: Charset: MessageID: "

// isKeyLine says whether a line can be of a private key: its characters, one of its headers, its end, or nothing.
func isKeyLine(body string) bool {
	first, _, isSpaced := strings.Cut(body, " ")
	if isSpaced {
		return strings.Contains(keyHeaders, " "+first+" ") || strings.HasPrefix(body, "-----END ")
	}
	return strings.Trim(body, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/=") == ""
}

// isMember says whether a line is a member or an item of its own, and not the value of the key above it.
func isMember(body string) bool {
	return body == "" || strings.HasSuffix(body, ":") || strings.Contains(body, ": ") || strings.HasPrefix(body, "- ") || body[0] == '{' || body[0] == '['
}

// onlyName reads a line that holds a key and no value: its name, and whether a block follows, as after "key: |".
func onlyName(body string) (string, bool, bool) {
	if body == "" || strings.IndexByte(":|>-+123456789", body[len(body)-1]) < 0 {
		return "", false, false
	}
	key := strings.TrimRight(body, "-+123456789")
	block := strings.HasSuffix(key, "|") || strings.HasSuffix(key, ">")
	if block {
		key = strings.TrimRight(key[:len(key)-1], " \t")
	} else {
		key = body
	}
	name, isKey := strings.CutSuffix(key, ":")
	name = strings.Trim(strings.TrimPrefix(name, "- "), `"' `)
	if !isKey || name == "" {
		return "", false, false
	}
	for i := range len(name) {
		if !inName(name[i]) {
			return "", false, false
		}
	}
	return name, block, true
}

func indentOf(line string) int { return len(line) - len(strings.TrimLeft(line, " \t")) }

// looksIssued says whether a word on a line of its own can be a token: eight characters or more, one of them a digit. A
// sentence that ends in "bearer" is followed by the words of the next sentence.
func looksIssued(word string) bool {
	const shortest = 8
	return len(word) >= shortest && strings.ContainsAny(word, "0123456789")
}

// endsWithBearer says whether the last word of a line is "bearer", as a person reads the line.
func endsWithBearer(body string) bool {
	if misread(body) {
		shown, _ := shownText(body)
		body = strings.TrimSpace(shown)
	}
	at := len(body) - len(bearerWord)
	return at >= 0 && strings.EqualFold(body[at:], bearerWord) && (at == 0 || !inName(body[at-1]))
}
