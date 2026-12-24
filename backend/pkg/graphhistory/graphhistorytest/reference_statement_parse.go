package graphhistorytest

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The reference answers a small, read-only subset of the statement language of a provider, which is enough for the kit and for the
// benchmarks to run a statement against it:
//
//	statement = [ "EXPLAIN" ] "MATCH" node [ ( "-" | "<-" ) "[" [ name ] [ ":" name ] "]" ( "-" | "->" ) node ]
//	            "RETURN" item { "," item } [ "ORDER" "BY" item [ "ASC" | "DESC" ] ] [ "LIMIT" int ]
//	node      = "(" [ name ] [ ":" name ] [ "{" prop { "," prop } "}" ] ")"
//	prop      = ( "scope" | "name" ) ":" ( 'text' | $parameter )
//	item      = name | name "." ( "name" | "scope" | "kind" ) | "count(*)" [ "AS" name ]
//
// A type or a name that holds other characters than letters, digits and underscores is written in backticks. A statement that writes is
// refused, and so is every other statement that this subset does not hold, with the code of the fault and its place in the text, from
// where it begins to where it ends.
//
// The language names no environment. The word env, outside backticks and quotes, is no word of it: a statement that holds it, as a
// property of a node, a key of a pattern, an option or an argument of a procedure, or a column that a procedure yields, is refused at
// the first place the word stands, whatever else is wrong with the statement. The reference reads no procedure, so it tells the forms of
// a provider's language by the word alone.

// The codes of the refusals of the reference. They are its own vocabulary, which the host never reads; those that a provider's language
// has too are spelt as it spells them.
const (
	codeSyntax            = "SYNTAX"
	codeInvalidCharacter  = "INVALID_CHARACTER"
	codeWriteClause       = "WRITE_CLAUSE"
	codeUnsupportedClause = "UNSUPPORTED_CLAUSE"
	codeUnknownProperty   = "UNKNOWN_PROPERTY"
	codeUnknownVariable   = "UNKNOWN_VARIABLE"
	codeMissingParameter  = "MISSING_PARAMETER"
	codeBadValue          = "BAD_VALUE"
	codeUnsupportedCount  = "UNSUPPORTED_COUNT"
	codeAmbiguousEndpoint = "AMBIGUOUS_ENDPOINT"
)

// wordEnvironment is the word that the language does not have.
const wordEnvironment = "env"

type tokenKind int

const (
	tokenName tokenKind = iota
	tokenText
	tokenParam
	tokenNumber
	tokenPunct
	tokenEnd
)

// span is a place in the text of a statement: the byte where it begins, and the byte just past where it ends.
type span struct{ start, end int }

// token is a piece of the text of a statement.
type token struct {
	kind tokenKind
	text string
	at   span
	// quoted says that a name was written in backticks: it is a name that holds what it holds, and no word of the language.
	quoted bool
}

// commentOpening is the length of the mark that opens a comment.
const commentOpening = len("//")

// The words that write and that the kit writes too.
const (
	wordCreate = "CREATE"
	wordMerge  = "MERGE"
	wordDelete = "DELETE"
	wordRemove = "REMOVE"
	wordDetach = "DETACH"
)

// lexer cuts the text of a statement into tokens.
type lexer struct {
	text   string
	offset int
	// stopsAtComment is set by a reference that is broken to read nothing of a statement from its first comment on.
	stopsAtComment bool
}

// skip passes the spaces and the comments before the next token: one from // to the end of its line, or from /* to */. It stops at a
// comment that never ends.
func (l *lexer) skip() {
	for l.offset < len(l.text) {
		rest := l.text[l.offset:]
		block := strings.HasPrefix(rest, "/*")
		if block || strings.HasPrefix(rest, "//") {
			mark := "\n"
			if block {
				mark = "*/"
			}
			end := strings.Index(rest[commentOpening:], mark)
			switch {
			case l.stopsAtComment || !block && end < 0:
				l.offset = len(l.text)
			case end < 0:
				return
			default:
				l.offset += commentOpening + end + len(mark)
			}
			continue
		}
		r, size := utf8.DecodeRuneInString(rest)
		if !unicode.IsSpace(r) {
			return
		}
		l.offset += size
	}
}

// next returns the next token, and ok false for text that is not part of the subset.
func (l *lexer) next() (token, bool) {
	l.skip()
	start := l.offset
	if start >= len(l.text) {
		return token{kind: tokenEnd, text: "", at: span{start: start, end: start}, quoted: false}, true
	}
	c := l.text[start]
	if c >= '0' && c <= '9' {
		return l.word(start, tokenNumber, func(b byte) bool { return b >= '0' && b <= '9' }, 0), true
	}
	if isNameByte(c) {
		return l.word(start, tokenName, isNameByte, 0), true
	}
	if c == '$' {
		return l.word(start, tokenParam, isNameByte, 1), true
	}
	if c == '\'' || c == '`' {
		return l.quoted(start, c)
	}
	if strings.HasPrefix(l.text[start:], "<-") || strings.HasPrefix(l.text[start:], "->") {
		l.offset += 2
		return token{kind: tokenPunct, text: l.text[start:l.offset], at: span{start: start, end: l.offset}, quoted: false}, true
	}
	if strings.IndexByte("()[]{}:,.-+*;", c) >= 0 {
		l.offset++
		return token{kind: tokenPunct, text: l.text[start:l.offset], at: span{start: start, end: l.offset}, quoted: false}, true
	}
	_, size := utf8.DecodeRuneInString(l.text[start:])
	return token{kind: tokenEnd, text: "", at: span{start: start, end: start + size}, quoted: false}, false
}

func isNameByte(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c >= utf8.RuneSelf
}

// word reads the bytes that the test accepts, after skip bytes that are not part of the text of the token.
func (l *lexer) word(start int, kind tokenKind, accept func(byte) bool, skip int) token {
	l.offset = start + skip
	for l.offset < len(l.text) && accept(l.text[l.offset]) {
		l.offset++
	}
	return token{kind: kind, text: l.text[start+skip : l.offset], at: span{start: start, end: l.offset}, quoted: false}
}

// quotePair is the length of the quotes around a quoted text: the one that opens it and the one that closes it.
const quotePair = 2

// quoted reads text in single quotes, or a name in backticks, that has no quote of its kind inside it. A quote that is never closed is a fault from the quote to the end of the text.
func (l *lexer) quoted(start int, quote byte) (token, bool) {
	end := strings.IndexByte(l.text[start+1:], quote)
	if end < 0 {
		return token{kind: tokenEnd, text: "", at: span{start: start, end: len(l.text)}, quoted: false}, false
	}
	l.offset = start + end + quotePair
	kind := tokenName
	if quote == '\'' {
		kind = tokenText
	}
	return token{kind: kind, text: l.text[start+1 : start+1+end], at: span{start: start, end: l.offset}, quoted: true}, true
}

// environmentIn finds the first place in the text where the word env stands, outside backticks and quotes. Text that holds a character the subset does not read is
// not read past it: the fault that is first is that character.
func environmentIn(text string) (span, bool) {
	scan := lexer{text: text, offset: 0, stopsAtComment: false}
	for {
		next, ok := scan.next()
		if !ok || next.kind == tokenEnd {
			return span{start: 0, end: 0}, false
		}
		if next.kind == tokenName && !next.quoted && next.text == wordEnvironment {
			return next.at, true
		}
	}
}

// operand is the value of a property of a pattern: text, or the name of a parameter.
type operand struct {
	text  string
	param bool
	at    span
}

// nodePattern is a node of a pattern, with the place of the whole node in the text.
type nodePattern struct {
	variable, typ string
	props         map[string]operand
	at            span
}

// named reports whether a node of a pattern names a resource: its type, its scope and its name.
func (n *nodePattern) named() bool {
	_, hasScope := n.props["scope"]
	_, hasName := n.props["name"]
	return n.typ != "" && hasScope && hasName
}

// relPattern is the relationship of a pattern: forward from the first node to the second, backward, or either way.
type relPattern struct {
	variable, typ string
	direction     int
}

const (
	directionForward  = 1
	directionBackward = -1
	directionEither   = 0
)

// returnItem is one item of what a statement returns, with where it stands in the text.
type returnItem struct {
	text, variable, field string
	count                 bool
	alias                 string
	// at is the whole item, variableAt the variable it names and fieldAt the property of it.
	at, variableAt, fieldAt span
}

// statementText is a parsed statement.
type statementText struct {
	// text is the statement as it was written, which the place of every refusal is counted in.
	text       string
	explain    bool
	first      nodePattern
	rel        *relPattern
	second     *nodePattern
	items      []returnItem
	orderBy    *returnItem
	descending bool
	limit      int
	limitAt    span
}

// refuse is the error of a statement that is wrong in a place of it.
func (s *statementText) refuse(code, message string, at span) error {
	return refusal(s.text, code, message, at)
}

// refusal is the error of a statement the subset does not hold, with the code of the fault and its place in the text, from where it begins to where it ends.
func refusal(text, code, message string, at span) error {
	line, column := placeOf(text, at.start)
	endLine, endColumn := placeOf(text, at.end)
	return graphhistory.RefuseStatement(graphhistory.Diagnostic{Message: message, Code: code, Line: line, Column: column, EndLine: endLine, EndColumn: endColumn})
}

// placeOf is the line and the column, counted from one, of a byte of the text: the column counts characters, as the seam says.
func placeOf(text string, offset int) (int, int) {
	line, column := 1, 1
	for _, r := range text[:min(offset, len(text))] {
		if r == '\n' {
			line, column = line+1, 1
		} else {
			column++
		}
	}
	return line, column
}

// The words of a statement that the reference tells apart from the rest: the one that calls a procedure, and those that stand before it.
const (
	wordProcedure = "CALL"
	wordExplain   = "EXPLAIN"
	wordProfile   = "PROFILE"
)

// isWord reports whether a token is a word of the language, in any case.
func isWord(t token, word string) bool {
	return t.kind == tokenName && !t.quoted && strings.EqualFold(t.text, word)
}

// callIn finds where a statement calls a procedure: the word CALL that begins its body, after EXPLAIN and AS OF when it has them.
func callIn(text string) (span, bool) {
	scan := lexer{text: text, offset: 0, stopsAtComment: false}
	next, ok := scan.next()
	if ok && isWord(next, wordExplain) {
		next, ok = scan.next()
	}
	if ok && isWord(next, "AS") {
		// The instant of AS OF is an expression of its own, a text, a parameter or now(), moved by a duration or not: the body begins at the
		// first CALL or MATCH after it.
		for ok && next.kind != tokenEnd && !isWord(next, wordProcedure) && !isWord(next, "MATCH") {
			next, ok = scan.next()
		}
	}
	return next.at, ok && isWord(next, wordProcedure)
}

// writeIn finds the first word that changes the graph in the text of a statement, outside quotes, backticks and comments.
func writeIn(text string) (span, bool) {
	scan := lexer{text: text, offset: 0, stopsAtComment: false}
	for {
		next, ok := scan.next()
		if !ok || next.kind == tokenEnd {
			return span{start: 0, end: 0}, false
		}
		if next.kind == tokenName && !next.quoted && isWriteWord(next.text) {
			return next.at, true
		}
	}
}

// writes reports whether a word that changes the graph stands in the text of a statement.
func writes(text string) bool {
	_, found := writeIn(text)
	return found
}

// flaws are the ways in which a reference that is broken reads a statement.
type flaws struct {
	// noProcedures is what the query asks, and no flaw: a call of a procedure is refused as one that the query does not run. refusesTheWord
	// says that a reference broken to tell a call by its letters refuses every text that holds them.
	noProcedures, refusesTheWord bool
	// writeNotTold says that a write word that stands after the start of a statement is refused as a fault of its shape, foreachNotAWrite that
	// FOREACH is no write word, ignoresRest that what follows a semicolon is not read, stopsAtComment that nothing is read from a comment on, and
	// stopsAtProfile that a write behind PROFILE is not told.
	writeNotTold, foreachNotAWrite, ignoresRest, stopsAtComment, stopsAtProfile bool
	// anyProperty says that a node of a pattern may name any property: a reference that is broken to ignore the properties that it does not read sets it.
	anyProperty bool
	// readsEnvironment says that env is a word of the language, as a property of a node of a pattern and of what a statement returns: a reference that is broken to
	// give an environment to a statement sets it.
	readsEnvironment bool
}

// parser reads the tokens of a statement.
type parser struct {
	lexer    lexer
	token    token
	previous token
	ok       bool
	err      error
	flaws    flaws
}

func (p *parser) advance() {
	p.previous = p.token
	p.token, p.ok = p.lexer.next()
	if !p.ok && p.err == nil {
		p.err = refusal(p.lexer.text, codeInvalidCharacter, "the text holds a character that the statement language does not", p.token.at)
	}
}

// writeAt reports whether the token is a word that changes the graph.
func (p *parser) writeAt() bool {
	if p.flaws.foreachNotAWrite && p.keyword("FOREACH") {
		return false
	}
	return p.token.kind == tokenName && !p.token.quoted && isWriteWord(p.token.text)
}

// messageWrite says that a statement writes.
const messageWrite = "the statement writes, and this history is read only"

// keyword reports whether the token is a word, in any case.
func (p *parser) keyword(word string) bool {
	return p.token.kind == tokenName && strings.EqualFold(p.token.text, word)
}

func (p *parser) punct(mark string) bool { return p.token.kind == tokenPunct && p.token.text == mark }

// expectPunct takes a mark of punctuation, or fails.
func (p *parser) expectPunct(mark string) {
	if p.punct(mark) {
		p.advance()
		return
	}
	p.fail("the statement is not the shape this history reads: expected " + mark)
}

func (p *parser) expectKeyword(word string) {
	if p.keyword(word) {
		p.advance()
		return
	}
	p.fail("the statement is not the shape this history reads: expected " + word)
}

// fail refuses the statement at the token that is not the one the shape asks for, when nothing has refused it before. A word that writes is told as a write wherever
// it stands.
func (p *parser) fail(message string) {
	if p.err != nil {
		return
	}
	code := codeSyntax
	if p.writeAt() && !p.flaws.writeNotTold {
		code, message = codeWriteClause, messageWrite
	}
	p.err = refusal(p.lexer.text, code, message, p.token.at)
}

// name takes a name, or fails.
func (p *parser) name() string {
	if p.token.kind != tokenName {
		p.fail("the statement is not the shape this history reads: expected a name")
		return ""
	}
	text := p.token.text
	p.advance()
	return text
}

// nameAt takes a name, and says where it stood.
func (p *parser) nameAt() (string, span) {
	at := p.token.at
	return p.name(), at
}

// parseStatement reads the text of a statement. A statement that writes is refused as one that this history does not read, and so is one that names an environment, wherever it does.
func parseStatement(text string, broken flaws) (statementText, error) {
	p := &parser{
		lexer: lexer{text: text, offset: 0, stopsAtComment: broken.stopsAtComment}, token: token{kind: tokenEnd, text: "", at: span{start: 0, end: 0}, quoted: false},
		previous: token{kind: tokenEnd, text: "", at: span{start: 0, end: 0}, quoted: false}, ok: true, err: nil, flaws: broken,
	}
	parsed := statementText{
		text: text, explain: false, first: nodePattern{variable: "", typ: "", props: nil, at: span{start: 0, end: 0}}, rel: nil, second: nil, items: nil, orderBy: nil,
		descending: false, limit: -1, limitAt: span{start: 0, end: 0},
	}
	if at, found := environmentIn(text); found && !broken.readsEnvironment {
		return parsed, refusal(text, codeUnknownProperty, "the statement language names no environment: a call reads the connection that it names", at)
	}
	if broken.noProcedures {
		at, calls := callIn(text)
		if found := strings.Index(strings.ToUpper(text), wordProcedure); !calls && broken.refusesTheWord && found >= 0 {
			at, calls = span{start: found, end: found + len(wordProcedure)}, true
		}
		if calls {
			return parsed, refusal(text, codeUnsupportedClause, "the statement calls a procedure, and this query runs none", at)
		}
	}
	p.advance()
	if p.keyword(wordExplain) {
		parsed.explain = true
		p.advance()
	}
	if p.err == nil && !p.keyword("MATCH") {
		if p.writeAt() {
			return parsed, refusal(text, codeWriteClause, messageWrite, p.token.at)
		}
		// PROFILE is no word that this history reads, and a write behind it is told as a write.
		if at, found := writeIn(text); found && p.keyword(wordProfile) && !broken.stopsAtProfile {
			return parsed, refusal(text, codeWriteClause, messageWrite, at)
		}
		return parsed, refusal(text, codeUnsupportedClause, "the statement is not one that this history reads", p.token.at)
	}
	p.advance()
	parsed.first = p.node()
	if p.punct("-") || p.punct("<-") {
		parsed.rel, parsed.second = p.relationship()
	}
	p.expectKeyword("RETURN")
	p.items(&parsed)
	if p.keyword("ORDER") {
		p.advance()
		p.expectKeyword("BY")
		key := p.item()
		parsed.orderBy = &key
		if p.keyword("DESC") || p.keyword("ASC") {
			parsed.descending = p.keyword("DESC")
			p.advance()
		}
	}
	if p.keyword("LIMIT") {
		p.advance()
		parsed.limit, parsed.limitAt = p.integer()
	}
	if p.punct(";") {
		if p.flaws.ignoresRest {
			return parsed, p.err
		}
		p.advance()
		if p.token.kind != tokenEnd {
			p.fail("send one statement per call")
		}
	}
	if p.err == nil && p.token.kind != tokenEnd {
		p.fail("the statement has more than this history reads")
	}
	return parsed, p.err
}

// isWriteWord reports whether a word begins a statement that changes the graph.
func isWriteWord(word string) bool {
	for _, writes := range [...]string{wordCreate, wordMerge, wordDelete, wordDetach, "SET", wordRemove, "DROP", "LOAD", "FOREACH"} {
		if strings.EqualFold(word, writes) {
			return true
		}
	}
	return false
}

// integer takes a whole number, and says where it stood.
func (p *parser) integer() (int, span) {
	at := p.token.at
	if p.token.kind != tokenNumber {
		p.fail("the statement is not the shape this history reads: expected a number")
		return 0, at
	}
	value, err := strconv.Atoi(p.token.text)
	if err != nil && p.err == nil {
		p.err = refusal(p.lexer.text, codeBadValue, "the number is too large", at)
	}
	p.advance()
	return value, at
}

// node reads a node of a pattern.
func (p *parser) node() nodePattern {
	node := nodePattern{variable: "", typ: "", props: nil, at: span{start: 0, end: 0}}
	opening := p.token.at
	p.expectPunct("(")
	if p.token.kind == tokenName {
		node.variable = p.name()
	}
	if p.punct(":") {
		p.advance()
		node.typ = p.name()
	}
	if p.punct("{") {
		p.advance()
		node.props = make(map[string]operand)
		for p.err == nil && !p.punct("}") {
			key, at := p.nameAt()
			if p.err == nil && !p.flaws.anyProperty && !patternProperty(key, p.flaws.readsEnvironment) {
				p.err = refusal(p.lexer.text, codeUnknownProperty, "a node of a pattern is told by its scope and its name, and by no other property", at)
			}
			p.expectPunct(":")
			node.props[key] = p.operand()
			if p.punct(",") {
				p.advance()
			}
		}
		p.expectPunct("}")
	}
	closing := p.token.at
	p.expectPunct(")")
	node.at = span{start: opening.start, end: closing.end}
	return node
}

// The properties of a node of a pattern that the subset reads.
const (
	propertyScope = "scope"
	propertyName  = "name"
)

// patternProperty reports whether a property of a node of a pattern is one that the subset reads: the environment is one only for a reference that is broken to read it.
func patternProperty(property string, environment bool) bool {
	return property == propertyScope || property == propertyName || (environment && property == wordEnvironment)
}

func (p *parser) operand() operand {
	if p.token.kind != tokenText && p.token.kind != tokenParam {
		p.fail("the statement is not the shape this history reads: expected text or a parameter")
		return operand{text: "", param: false, at: p.token.at}
	}
	value := operand{text: p.token.text, param: p.token.kind == tokenParam, at: p.token.at}
	p.advance()
	return value
}

// relationship reads the relationship of a pattern and the node after it.
func (p *parser) relationship() (*relPattern, *nodePattern) {
	rel := &relPattern{variable: "", typ: "", direction: directionEither}
	backward := p.punct("<-")
	p.advance()
	p.expectPunct("[")
	if p.token.kind == tokenName {
		rel.variable = p.name()
	}
	if p.punct(":") {
		p.advance()
		rel.typ = p.name()
	}
	p.expectPunct("]")
	switch {
	case p.punct("->") && !backward:
		rel.direction = directionForward
		p.advance()
	case p.punct("-"):
		if backward {
			rel.direction = directionBackward
		}
		p.advance()
	default:
		p.fail("the statement is not the shape this history reads: expected the end of a relationship")
	}
	second := p.node()
	return rel, &second
}

// items reads what a statement returns.
func (p *parser) items(parsed *statementText) {
	parsed.items = append(parsed.items, p.item())
	for p.punct(",") {
		p.advance()
		parsed.items = append(parsed.items, p.item())
	}
}

// item reads one item of what a statement returns or of its order.
func (p *parser) item() returnItem {
	item := returnItem{text: "", variable: "", field: "", count: false, alias: "", at: span{start: 0, end: 0}, variableAt: span{start: 0, end: 0}, fieldAt: span{start: 0, end: 0}}
	begin := p.token.at.start
	if p.keyword("count") {
		p.advance()
		p.expectPunct("(")
		p.expectPunct("*")
		p.expectPunct(")")
		item.count, item.text = true, "count(*)"
	} else {
		item.variable, item.variableAt = p.nameAt()
		item.text = item.variable
		if p.punct(".") {
			p.advance()
			item.field, item.fieldAt = p.nameAt()
			item.text += "." + item.field
		}
	}
	if p.keyword("AS") {
		p.advance()
		item.alias = p.name()
	}
	item.at = span{start: begin, end: p.previous.at.end}
	return item
}
