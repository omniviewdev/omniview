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
	carried, read, hid := u.hide(line)
	if hid {
		return carried
	}
	return redactAs(carried, read.misread)
}

// hide replaces in line what the lines before announced, and takes from it what it announces for the next one. It reports
// that the line is hidden whole, and else has it still to be redacted. All of it is decided by the line as a person reads it.
func (u *underKey) hide(line string) (string, lineRead, bool) {
	read := readLine(line)
	if u.inKey && isKeyLine(read.body) {
		u.inKey = !strings.Contains(read.body, "-----END ")
		return hidden(line, read.body), read, true
	}
	u.inKey = false
	if u.bearer {
		if after := u.hideToken(line, read); after != line {
			line, read = after, readLine(after)
		}
	}
	body := read.body
	u.bearer = u.bearer || endsWithBearer(body)
	indent := indentOf(read.shown)
	// Before a line is hidden for the name above it: the key goes on under a line that is.
	if strings.Contains(body, "PRIVATE KEY") {
		begin := strings.LastIndex(body, "-----BEGIN ")
		u.inKey = begin >= 0 && strings.Contains(body[begin:], "PRIVATE KEY") && !strings.Contains(body[begin:], "-----END ")
	}
	if u.named && indent > u.indent && (u.block || !isMember(body)) {
		u.named = u.block
		return hidden(line, body), read, true
	}
	if body != "" || !u.block {
		u.named = false
	}
	if name, block, ok := onlyName(body); ok && SensitiveKey(name) {
		u.named, u.block, u.indent = true, block, indent
	}
	return line, read, false
}

// Following reads the lines of one source in their order, where each is shown by itself: [RedactLines] does it for a text.
// The zero value is at the start of a source, where nothing came before.
type Following struct{ under underKey }

// Hide replaces in the next text of the source what the lines before it announced: the token after "Bearer", the value of
// a name that stood alone, the lines of a private key. What a line holds by itself is left to the caller to redact.
func (f *Following) Hide(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i], _, _ = f.under.hide(line)
	}
	return strings.Join(lines, "\n")
}

// hideToken is line without the token that the "bearer" of a line before it announced, where its first word that is not a
// time can be one. A line with such a word ends the wait for it.
func (u *underKey) hideToken(line string, read lineRead) string {
	from, to, ok := wordAfterTimes(read.body)
	if !ok {
		return line
	}
	u.bearer = false
	if !looksIssued(read.body[from:to]) {
		return line
	}
	lead := strings.Index(read.shown, read.body)
	from, to = lead+from, lead+to
	if read.misread {
		from, to = shownText(line, true).written(from, to)
	}
	return line[:from] + redacted + line[to:]
}

// lineRead is a line as a person reads it: shown, and body without the space around it. misread says that the patterns can
// read the line otherwise.
type lineRead struct {
	body, shown string
	misread     bool
}

func readLine(line string) lineRead {
	shown, odd := line, misread(line)
	if odd {
		shown = shownText(line, false).out.String()
	}
	return lineRead{body: strings.TrimSpace(shown), shown: shown, misread: odd}
}

// hidden is line with its indentation and its ending and nothing else. A line that shows nothing is left as it is.
func hidden(line, body string) string {
	if body == "" {
		return line
	}
	written := strings.TrimSpace(line)
	begin := strings.Index(line, written)
	return line[:begin] + redacted + line[begin+len(written):]
}

// wordAfterTimes is where the first word of body stands that is not a time or a date, and whether there is one.
func wordAfterTimes(body string) (int, int, bool) {
	const between = " \n\r\t\"',;[]"
	for from := 0; from < len(body); {
		if strings.IndexByte(between, body[from]) >= 0 {
			from++
			continue
		}
		to := len(body)
		if end := strings.IndexAny(body[from:], between); end >= 0 {
			to = from + end
		}
		if strings.Trim(body[from:to], "0123456789-:.TZ+") != "" {
			return from, to, true
		}
		from = to
	}
	return 0, 0, false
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

// endsWithBearer says whether the last word of a line, as it is read, is "bearer".
func endsWithBearer(body string) bool {
	at := len(body) - len(bearerWord)
	return at >= 0 && strings.EqualFold(body[at:], bearerWord) && (at == 0 || !inName(body[at-1]))
}
