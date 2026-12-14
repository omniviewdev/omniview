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
//	prop      = ( "env" | "scope" | "name" ) ":" ( 'text' | $parameter )
//	item      = name | name "." ( "name" | "scope" | "kind" ) | "count(*)" [ "AS" name ]
//
// A type or a name that holds other characters than letters, digits and underscores is written in backticks. A statement that writes is
// refused, and so is every other statement that this subset does not hold, with the place of the fault in the text.

type tokenKind int

const (
	tokenName tokenKind = iota
	tokenText
	tokenParam
	tokenNumber
	tokenPunct
	tokenEnd
)

// token is a piece of the text of a statement.
type token struct {
	kind   tokenKind
	text   string
	offset int
}

// lexer cuts the text of a statement into tokens.
type lexer struct {
	text   string
	offset int
}

// next returns the next token, and ok false for text that is not part of the subset.
func (l *lexer) next() (token, bool) {
	for l.offset < len(l.text) {
		r, size := utf8.DecodeRuneInString(l.text[l.offset:])
		if !unicode.IsSpace(r) {
			break
		}
		l.offset += size
	}
	start := l.offset
	if start >= len(l.text) {
		return token{kind: tokenEnd, text: "", offset: start}, true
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
		return token{kind: tokenPunct, text: l.text[start:l.offset], offset: start}, true
	}
	if strings.IndexByte("()[]{}:,.-*", c) >= 0 {
		l.offset++
		return token{kind: tokenPunct, text: l.text[start:l.offset], offset: start}, true
	}
	return token{kind: tokenEnd, text: "", offset: start}, false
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
	return token{kind: kind, text: l.text[start+skip : l.offset], offset: start}
}

// quotePair is the length of the quotes around a quoted text: the one that opens it and the one that closes it.
const quotePair = 2

// quoted reads text in single quotes, or a name in backticks, that has no quote of its kind inside it.
func (l *lexer) quoted(start int, quote byte) (token, bool) {
	end := strings.IndexByte(l.text[start+1:], quote)
	if end < 0 {
		return token{kind: tokenEnd, text: "", offset: start}, false
	}
	l.offset = start + end + quotePair
	kind := tokenName
	if quote == '\'' {
		kind = tokenText
	}
	return token{kind: kind, text: l.text[start+1 : start+1+end], offset: start}, true
}

// operand is the value of a property of a pattern: text, or the name of a parameter.
type operand struct {
	text  string
	param bool
}

// nodePattern is a node of a pattern.
type nodePattern struct {
	variable, typ string
	props         map[string]operand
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

// returnItem is one item of what a statement returns.
type returnItem struct {
	text, variable, field string
	count                 bool
	alias                 string
}

// statementText is a parsed statement.
type statementText struct {
	explain    bool
	first      nodePattern
	rel        *relPattern
	second     *nodePattern
	items      []returnItem
	orderBy    *returnItem
	descending bool
	limit      int
}

// parser reads the tokens of a statement.
type parser struct {
	lexer lexer
	token token
	ok    bool
	err   error
	// anyProperty says that a node of a pattern may name any property: a reference that is broken to ignore the properties that it does not read sets it.
	anyProperty bool
}

// refuse is the error of a statement the subset does not hold, with the place of the fault.
func (p *parser) refuse(message string, offset int) error {
	line, column := 1, 1
	for _, r := range p.lexer.text[:min(offset, len(p.lexer.text))] {
		if r == '\n' {
			line, column = line+1, 1
		} else {
			column++
		}
	}
	return graphhistory.RefuseStatement(graphhistory.Diagnostic{Message: message, Line: line, Column: column})
}

func (p *parser) advance() {
	p.token, p.ok = p.lexer.next()
	if !p.ok && p.err == nil {
		p.err = p.refuse("the text holds a character that the statement language does not", p.token.offset)
	}
}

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

func (p *parser) fail(message string) {
	if p.err == nil {
		p.err = p.refuse(message, p.token.offset)
	}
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

// parseStatement reads the text of a statement. A statement that writes is refused as one that this history does not read.
func parseStatement(text string, anyProperty bool) (statementText, error) {
	p := &parser{lexer: lexer{text: text, offset: 0}, token: token{kind: tokenEnd, text: "", offset: 0}, ok: true, err: nil, anyProperty: anyProperty}
	p.advance()
	parsed := statementText{
		explain: false, first: nodePattern{variable: "", typ: "", props: nil}, rel: nil, second: nil, items: nil, orderBy: nil,
		descending: false, limit: -1,
	}
	if p.keyword("EXPLAIN") {
		parsed.explain = true
		p.advance()
	}
	if p.err == nil && !p.keyword("MATCH") {
		if p.token.kind == tokenName && isWriteWord(p.token.text) {
			return parsed, p.refuse("the statement writes, and this history is read only", p.token.offset)
		}
		return parsed, p.refuse("the statement is not one that this history reads", p.token.offset)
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
		parsed.limit = p.integer()
	}
	if p.err == nil && p.token.kind != tokenEnd {
		p.fail("the statement has more than this history reads")
	}
	return parsed, p.err
}

// isWriteWord reports whether a word begins a statement that changes the graph.
func isWriteWord(word string) bool {
	for _, writes := range [...]string{"CREATE", "MERGE", "DELETE", "DETACH", "SET", "REMOVE", "DROP", "LOAD"} {
		if strings.EqualFold(word, writes) {
			return true
		}
	}
	return false
}

func (p *parser) integer() int {
	if p.token.kind != tokenNumber {
		p.fail("the statement is not the shape this history reads: expected a number")
		return 0
	}
	value, err := strconv.Atoi(p.token.text)
	if err != nil {
		p.fail("the number is too large")
	}
	p.advance()
	return value
}

// node reads a node of a pattern.
func (p *parser) node() nodePattern {
	node := nodePattern{variable: "", typ: "", props: nil}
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
			at := p.token.offset
			key := p.name()
			if p.err == nil && !p.anyProperty && !patternProperty(key) {
				p.err = p.refuse("a node of a pattern is told by its env, its scope and its name, and by no other property", at)
			}
			p.expectPunct(":")
			node.props[key] = p.operand()
			if p.punct(",") {
				p.advance()
			}
		}
		p.expectPunct("}")
	}
	p.expectPunct(")")
	return node
}

// The properties of a node of a pattern that the subset reads.
const (
	propertyEnv   = "env"
	propertyScope = "scope"
	propertyName  = "name"
)

// patternProperty reports whether a property of a node of a pattern is one that the subset reads.
func patternProperty(property string) bool {
	return property == propertyEnv || property == propertyScope || property == propertyName
}

func (p *parser) operand() operand {
	if p.token.kind != tokenText && p.token.kind != tokenParam {
		p.fail("the statement is not the shape this history reads: expected text or a parameter")
		return operand{text: "", param: false}
	}
	value := operand{text: p.token.text, param: p.token.kind == tokenParam}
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
	item := returnItem{text: "", variable: "", field: "", count: false, alias: ""}
	if p.keyword("count") {
		p.advance()
		p.expectPunct("(")
		p.expectPunct("*")
		p.expectPunct(")")
		item.count, item.text = true, "count(*)"
	} else {
		item.variable = p.name()
		item.text = item.variable
		if p.punct(".") {
			p.advance()
			item.field = p.name()
			item.text += "." + item.field
		}
	}
	if p.keyword("AS") {
		p.advance()
		item.alias = p.name()
	}
	return item
}
