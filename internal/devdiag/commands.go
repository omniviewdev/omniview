package devdiag

import "strings"

// A command that takes a password as an argument whose flag does not say so. Its arguments are read one by one, as a shell
// writes them, `redis-cli -a "a b"`, or as the list that a container has, `["redis-cli","-a","a b"]`.
type command struct {
	needs traits
	names []string
	// value is where the value of a flag that takes a credential begins in an argument, and false where there is no such flag. A
	// value at the end of the argument is the whole of the next one.
	value func(argument string) (int, bool)
	// login says that the value is a name and a password. A name alone is no credential: curl asks for the rest.
	login bool
}

// commands are the commands that Redact and Spans read.
func commands() [2]command {
	return [...]command{
		{needs: hasCurl, names: []string{"curl"}, value: curlLogin, login: true},
		{needs: hasCLI, names: []string{"redis-cli", "valkey-cli"}, value: redisPassword, login: false},
	}
}

func redisPassword(argument string) (int, bool) {
	return len(argument), argument == "-a" || argument == "--pass"
}

// curlLogin finds --user, --proxy-user, and -u and -U, also after other short flags (-sSu) and right before the value.
func curlLogin(argument string) (int, bool) {
	flag, _, _ := strings.Cut(argument, "=")
	if flag == "--user" || flag == "--proxy-user" {
		return min(len(flag)+len("="), len(argument)), true
	}
	if !strings.HasPrefix(argument, "-") {
		return 0, false
	}
	for i := 1; i < len(argument) && inName(argument[i]) && argument[i] != '-'; i++ {
		if argument[i]|0x20 == 'u' {
			return i + 1, true
		}
	}
	return 0, false
}

// maxQuoted is how many quotes within quotes are looked into for a command.
const maxQuoted = 4

// commandSpans is [Spans] for the credentials that the commands of text are given. has are the traits of text.
func commandSpans(text string, has traits) []Span {
	var spans []Span
	for _, c := range commands() {
		if has&c.needs != 0 {
			spans = c.within(text, 0, maxQuoted, spans)
		}
	}
	return spans
}

// within adds the credentials of text, which stands at base in the whole, to spans.
func (c command) within(text string, base, depth int, spans []Span) []Span {
	for at := 0; ; {
		start, end := c.next(text[at:])
		if start < 0 {
			return spans
		}
		spans, at = c.arguments(text, at+start, at+end, base, depth, spans)
	}
}

// next finds the first name of the command in text, as a word of its own.
func (c command) next(text string) (int, int) {
	start, end := -1, -1
	for _, name := range c.names {
		for from := 0; ; {
			i := strings.Index(text[from:], name)
			if i < 0 {
				break
			}
			i, from = from+i, from+i+len(name)
			if (i == 0 || !inWord(text[i-1])) && (from == len(text) || !inWord(text[from])) {
				if start < 0 || i < start {
					start, end = i, from
				}
				break
			}
		}
	}
	return start, end
}

// inWord says whether c is a letter, a digit or an underscore, as \b has it.
func inWord(c byte) bool { return inName(c) && c != '.' && c != '-' }

// arguments reads what follows the name of a command, which stands at name, and returns where the command ends.
func (c command) arguments(text string, name, at, base, depth int, spans []Span) ([]Span, int) {
	r := arguments{text: text, at: at, start: at, end: at, quote: listQuote(text[at:])}
	for given := false; r.next(); {
		argument := text[r.start:r.end]
		from, flagged := r.start, given
		given = false
		if !flagged {
			var value int
			if value, flagged = c.value(argument); flagged && value == len(argument) {
				given, flagged = true, false
			}
			from += value
		}
		if flagged && c.isCredential(text[name:from], text[from:r.end]) {
			spans = append(spans, Span{From: base + name, Secret: base + from, To: base + r.end})
		}
		// What stands in quotes can be a command of its own, and so can what a quote that nothing ends has taken.
		if depth > 0 && strings.ContainsAny(argument, `"' `) {
			spans = c.within(argument, base+r.start, depth-1, spans)
		}
	}
	return spans, r.at
}

// isCredential says whether value, which follows kept, is a credential and not a word of a manual, such as <password>.
func (c command) isCredential(kept, value string) bool {
	value = strings.TrimLeft(value, `\"'`)
	if c.login {
		_, password, _ := strings.Cut(value, ":")
		return value[:min(1, len(value))] != "<" && strings.Trim(password, `\"'`) != ""
	}
	return value != "" && !strings.ContainsRune(",;<>", rune(value[0])) && !isSentence(kept, value)
}

// arguments reads the arguments of a command.
type arguments struct {
	text string
	// at is where the next argument is looked for, and in the end where the command ends. The one that was found is text[start:end].
	at, start, end int
	// quote is what stands around each argument of a list, and empty for a command line.
	quote string
}

// listQuote returns the quote that ends the name of a command in a list of arguments, or nothing: `\"` of `\", \"-a\"`.
func listQuote(rest string) string {
	n := quoteLen(rest)
	if n == 0 || !strings.HasPrefix(strings.TrimLeft(rest[n:], " \t"), ",") {
		return ""
	}
	return rest[:n]
}

// quoteLen is the length of the quote that text starts with, the backslashes before it included, and 0 where it starts with none.
func quoteLen(text string) int {
	n := len(text) - len(strings.TrimLeft(text, `\`))
	if n < len(text) && (text[n] == '"' || text[n] == '\'') {
		return n + 1
	}
	return 0
}

// untilQuote is how much of text stands before the quote that ends what quote began, or before the end of the line.
func untilQuote(text, quote string) int {
	escapes, mark := len(quote)-1, quote[len(quote)-1]
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			return i
		}
		if text[i] != mark {
			continue
		}
		before := i - len(strings.TrimRight(text[:i], `\`))
		switch {
		case escapes > 0 && before <= escapes: // one with fewer ends what the command itself stands in
			return i - before
		case escapes == 0 && (mark == '\'' || before%2 == 0):
			return i
		}
	}
	return len(text)
}

// next finds the next argument, and says whether there is one.
func (r *arguments) next() bool {
	if r.quote != "" {
		return r.nextInList()
	}
	for r.at < len(r.text) && isBlank(r.text[r.at]) {
		r.at++
	}
	r.start = r.at
	for r.at < len(r.text) && !isBlank(r.text[r.at]) && !r.isOver() {
		r.at += r.part()
	}
	r.end = r.at
	return r.start < r.end
}

// isOver says whether the command ends at r.at, inside or before an argument.
func (r *arguments) isOver() bool {
	rest, first := r.text[r.at:], r.at == r.start
	switch rest[0] {
	case '\n':
		return true
	case ';', '|', '&':
		// One that nothing parts from what follows can be a part of an address or a password.
		return first || len(rest) == 1 || isBlank(rest[1]) || rest[1] == '\n'
	}
	n := quoteLen(rest)
	if n == 0 || first || strings.IndexByte(":=", r.text[r.at-1]) >= 0 {
		return false
	}
	// The quote that the command itself stands in.
	return n == len(rest) || strings.IndexByte(" \t\r\n,;:)]}", rest[n]) >= 0
}

// part is the length of what stands at r.at in one piece: something in quotes, a character after its backslashes, or a character.
func (r *arguments) part() int {
	rest := r.text[r.at:]
	if n := quoteLen(rest); n > 0 {
		end := n + untilQuote(rest[n:], rest[:n])
		return end + quoteLen(rest[end:])
	}
	escapes := len(rest) - len(strings.TrimLeft(rest, `\`))
	if escapes == len(rest) || rest[escapes] == '\n' {
		return max(escapes, 1)
	}
	return escapes + 1
}

func isBlank(c byte) bool { return c == ' ' || c == '\t' || c == '\r' }

// nextInList is next for a list, in which r.at is at the quote that ends the argument before.
func (r *arguments) nextInList() bool {
	rest, ok := strings.CutPrefix(r.text[r.at:], r.quote)
	if !ok {
		return false
	}
	for _, token := range []string{",", r.quote} {
		if rest, ok = strings.CutPrefix(strings.TrimLeft(rest, " \t\r\n"), token); !ok {
			return false
		}
	}
	r.start = len(r.text) - len(rest)
	r.end = r.start + untilQuote(rest, r.quote)
	r.at = r.end
	return true
}
