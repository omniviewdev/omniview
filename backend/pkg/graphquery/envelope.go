package graphquery

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// envelopeBroken is the answer to an envelope that cannot be named in the caller's terms. It says nothing of the envelope.
func envelopeBroken() error {
	return resourcev2.NewError("INTERNAL", "Graph history returned an answer that cannot be shown.")
}

// envelopeOf names an envelope the history answered with in the terms of the caller, in one pass over its bytes: the one tokenising of the answer that the hub makes. Every "env"
// of a reference, the node of the graph, the two ends of an edge and the populations that were not observed, is located through the call and written as "connection"; the
// version is the window's; and a row that holds the environment of the reach says the connection instead, and one that holds another environment of the history is refused:
// a statement may return what it reads, and "env" is a property of a node. Nothing else of the envelope is read, changed or copied but as bytes, so a member that this version
// does not know, as a window ignores it, passes on as it came. A member is matched without regard to case, as the host matched it when it checked the envelope against what the
// caller may read, and is written as it is spelt here: a reference that the host read is never left as the history wrote it. A reference that cannot be located fails the call, as
// every resource that cannot be named does, and so does an object that names a member twice or in two spellings, which the host and a window read differently.
//
// The answer is written as a map of its members is, each object of the graph and of the meta in order of the names of its members, so that what a window is sent does not
// depend on the order the history writes in, and the document is the one a window reads whatever white space the history put into it. The rows are counted as they are
// copied, and the answer is refused when it holds more than the request allowed.
func (c *call) envelopeOf(raw json.RawMessage) (json.RawMessage, error) {
	t := translation{
		call: c, src: raw, pos: 0, depth: 0, out: make([]byte, 0, len(raw)+len(raw)>>translationGrowth+translationSlack), tmp: nil,
		members: make([]member, 0, translationMembers), versioned: false, rows: 0, handles: nil, scratch: [translationScratch]byte{},
	}
	t.space()
	if err := t.object(roleEnvelope); err != nil {
		return nil, err
	}
	t.space()
	if t.pos != len(t.src) {
		return nil, envelopeBroken()
	}
	return t.out, nil
}

// The sizes of the working memory of a translation.
const (
	// translationMembers is how many members of the objects that are open at once the translation holds without allocating.
	translationMembers = 32
	// translationScratch is how many bytes of an object it puts in order without allocating: a node or an edge is far under it.
	translationScratch = 4 << 10
	// translationGrowth and translationSlack say how much more than the answer the output is given room for: a reference says "connection" where the history said "env", and
	// a population that was not observed says its name.
	translationGrowth = 3
	translationSlack  = 64
	// maxEnvelopeDepth is how deep a document may nest for encoding/json to read it, which the history's own check of the envelope does first: a deeper one is refused.
	maxEnvelopeDepth = 10_000
	// hexDigitsOfEscape is how many hexadecimal digits follow \u in a JSON string.
	hexDigitsOfEscape = 4
)

// envelopeRole is what an object of the envelope is to the translation.
type envelopeRole uint8

const (
	// roleEnvelope is the envelope: its graph and its meta are translated, its rows are checked, and its version is the window's.
	roleEnvelope envelopeRole = iota
	// roleGraph is the graph: its nodes and its edges.
	roleGraph
	// roleMeta is the meta: the populations that were not observed.
	roleMeta
	// roleNode is a node of the graph: its reference.
	roleNode
	// roleEdge is an edge of the graph: the references of its two ends.
	roleEdge
)

// envelopeRoute is what a member of an object of the envelope holds, which says how it is written.
type envelopeRoute uint8

const (
	// routeNone is a member the translation does not read: it is written as it came.
	routeNone envelopeRoute = iota
	// routeVersion is the version of the envelope, which the window's takes the place of.
	routeVersion
	// routeRows is the rows: they are counted, and every string in them is checked for an environment.
	routeRows
	// routeGraph and routeMeta are the graph and the meta, or null.
	routeGraph
	routeMeta
	// routeNodes and routeEdges are the lists of the nodes and the edges of the graph, or null.
	routeNodes
	routeEdges
	// routeRef is a reference, or null.
	routeRef
	// routeUnobserved is the list of the populations that were not observed, or null.
	routeUnobserved
)

// routeOf says what a member of an object of the role holds by its name, without regard to case, and the name it is written under: empty for a member that keeps the spelling it has.
func routeOf(role envelopeRole, name memberName) (envelopeRoute, string) {
	switch role {
	case roleEnvelope:
		switch {
		case name.is("version"):
			return routeVersion, "version"
		case name.is("graph"):
			return routeGraph, "graph"
		case name.is("meta"):
			return routeMeta, "meta"
		case name.is("rows"):
			return routeRows, ""
		}
	case roleGraph:
		switch {
		case name.is("nodes"):
			return routeNodes, "nodes"
		case name.is("edges"):
			return routeEdges, "edges"
		}
	case roleMeta:
		if name.is("unobserved") {
			return routeUnobserved, "unobserved"
		}
	case roleNode:
		if name.is("ref") {
			return routeRef, "ref"
		}
	case roleEdge:
		switch {
		case name.is("src_ref"):
			return routeRef, "src_ref"
		case name.is("dst_ref"):
			return routeRef, "dst_ref"
		}
	}
	return routeNone, ""
}

// memberName is the name of a member as the translation reads it: with its escapes undone. It is a slice of the envelope when it is spelt in ASCII without an escape, which
// nearly every name is, and its own text when it is not.
type memberName struct {
	text  []byte
	plain bool
}

// is reports whether the name is the canonical one, without regard to case.
func (n memberName) is(canonical string) bool {
	if n.plain {
		return len(n.text) == len(canonical) && foldsASCII(n.text, canonical)
	}
	return strings.EqualFold(string(n.text), canonical)
}

// sameAs reports whether two names are one, without regard to case.
func (n memberName) sameAs(other memberName) bool {
	if n.plain && other.plain {
		return len(n.text) == len(other.text) && foldsASCII(n.text, other.text)
	}
	return bytes.EqualFold(n.text, other.text)
}

// caseBit is the bit by which the capital and the small form of an ASCII letter differ.
const caseBit = 'a' - 'A'

// foldsASCII reports whether two texts of one length, spelt in ASCII, are the same without regard to case.
func foldsASCII[T ~string | ~[]byte](a []byte, b T) bool {
	for i := range a {
		if different := a[i] ^ b[i]; different != 0 && (different != caseBit || !isASCIILetter(a[i])) {
			return false
		}
	}
	return true
}

func isASCIILetter(c byte) bool { return 'a' <= c|caseBit && c|caseBit <= 'z' }

// member is a member of an object that the translation has written to its output, or, for the references, one it has read: the name it was written under, which puts it in
// order, and where it lies, with its comma, in the output.
type member struct {
	name       memberName
	key        []byte
	start, end int
}

// translation is the state of the pass over one envelope.
type translation struct {
	call  *call
	src   []byte
	pos   int
	depth int
	out   []byte
	// tmp is where the members of an object too large for scratch are put aside while the object is put in order.
	tmp []byte
	// members are the members of the objects that are open, the innermost last.
	members   []member
	versioned bool
	rows      int
	handles   *environmentHandles
	scratch   [translationScratch]byte
}

func (t *translation) space() {
	for t.pos < len(t.src) {
		switch t.src[t.pos] {
		case ' ', '\t', '\n', '\r':
			t.pos++
		default:
			return
		}
	}
}

// at returns the byte at the position, and zero past the end of the envelope, where no byte of JSON is.
func (t *translation) at() byte {
	if t.pos < len(t.src) {
		return t.src[t.pos]
	}
	return 0
}

// enter counts a level of nesting, and refuses one that is too deep.
func (t *translation) enter() error {
	if t.depth++; t.depth > maxEnvelopeDepth {
		return envelopeBroken()
	}
	return nil
}

// quoted is a JSON string of the envelope: where it lies, quotes included, and what it holds.
type quoted struct {
	start, end int
	// escaped says it holds an escape, and high that it holds a byte that is not ASCII.
	escaped, high bool
}

func (q quoted) plain() bool { return !q.escaped && !q.high }

// str reads the JSON string at the position.
func (t *translation) str() (quoted, error) {
	broken := quoted{start: 0, end: 0, escaped: false, high: false}
	if t.at() != '"' {
		return broken, envelopeBroken()
	}
	q := quoted{start: t.pos, end: 0, escaped: false, high: false}
	for i := t.pos + 1; i < len(t.src); i++ {
		c := t.src[i]
		switch {
		case ' ' <= c && c < utf8.RuneSelf && c != '"' && c != '\\':
		case c == '"':
			q.end = i + 1
			t.pos = q.end
			return q, nil
		case c == '\\':
			q.escaped = true
			n, ok := escapeLength(t.src[i+1:])
			if !ok {
				return broken, envelopeBroken()
			}
			i += n
		case c >= utf8.RuneSelf:
			q.high = true
		default:
			return broken, envelopeBroken()
		}
	}
	return broken, envelopeBroken()
}

// escapeLength says how long the escape is that follows a backslash, in bytes, and whether it is one JSON writes.
func escapeLength(after []byte) (int, bool) {
	if len(after) == 0 {
		return 0, false
	}
	switch after[0] {
	case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
		return 1, true
	case 'u':
		if len(after) <= hexDigitsOfEscape {
			return 0, false
		}
		for _, digit := range after[1 : 1+hexDigitsOfEscape] {
			if !isHexDigit(digit) {
				return 0, false
			}
		}
		return 1 + hexDigitsOfEscape, true
	}
	return 0, false
}

func isHexDigit(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c|caseBit && c|caseBit <= 'f'
}

// text is what lies between the quotes of a string, as written.
func (t *translation) text(q quoted) []byte { return t.src[q.start+1 : q.end-1] }

// decoded is the text of a string with its escapes undone, as encoding/json reads it: what is not valid UTF-8 is read as the replacement character.
func (t *translation) decoded(q quoted) ([]byte, error) {
	if q.plain() {
		return t.text(q), nil
	}
	var text string
	if err := json.Unmarshal(t.src[q.start:q.end], &text); err != nil {
		return nil, envelopeBroken()
	}
	return []byte(text), nil
}

// memberName reads the name of a member from the string that holds it.
func (t *translation) memberName(q quoted) (memberName, error) {
	text, err := t.decoded(q)
	if err != nil {
		return memberName{text: nil, plain: false}, err
	}
	return memberName{text: text, plain: q.plain()}, nil
}

// encodeString writes a text as encoding/json writes a string, without the escaping of what HTML reads, so that the bytes of a text are its own.
func encodeString(text []byte) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(string(text)); err != nil {
		return nil, envelopeBroken()
	}
	return bytes.TrimSuffix(buffer.Bytes(), []byte{'\n'}), nil
}

// The two characters that JavaScript reads as the end of a line, which encoding/json writes as escapes whatever it writes, in UTF-8.
const (
	lineSeparator      = "\u2028"
	paragraphSeparator = "\u2029"
)

// appendString writes a string of the envelope as it came, with the one change that encoding/json makes of a string it copies: the line separator and the paragraph separator are
// written as escapes. The escapes it holds are kept, and so is a byte that is not valid UTF-8.
func (t *translation) appendString(q quoted) {
	raw := t.src[q.start:q.end]
	if q.high {
		for {
			at := indexSeparator(raw)
			if at < 0 {
				break
			}
			escape := `\u2028`
			if raw[at+2] == paragraphSeparator[2] {
				escape = `\u2029`
			}
			t.out = append(append(t.out, raw[:at]...), escape...)
			raw = raw[at+len(lineSeparator):]
		}
	}
	t.out = append(t.out, raw...)
}

// indexSeparator finds the first line separator or paragraph separator of a text, and is negative when it holds none.
func indexSeparator(text []byte) int {
	for from := 0; ; {
		at := bytes.IndexByte(text[from:], lineSeparator[0])
		if at < 0 {
			return -1
		}
		at += from
		if len(text)-at >= len(lineSeparator) && text[at+1] == lineSeparator[1] && (text[at+2] == lineSeparator[2] || text[at+2] == paragraphSeparator[2]) {
			return at
		}
		from = at + 1
	}
}

// clean reports whether a string that holds no escape can be written as it came, as a string that is read and written again would be: it is valid UTF-8, and holds neither separator.
func (t *translation) clean(q quoted) bool {
	text := t.text(q)
	return utf8.Valid(text) && indexSeparator(text) < 0
}

// copyValue writes the JSON value at the position as it came, without its white space, and holds it to the grammar of JSON. A value that is checked is one of the rows.
func (t *translation) copyValue(checked bool) error {
	c := t.at()
	switch {
	case c == '"':
		return t.copyString(checked)
	case c == '{':
		return t.copyObject(checked)
	case c == '[':
		return t.copyArray(checked)
	case c == '-' || '0' <= c && c <= '9':
		return t.copyNumber()
	case c == 't':
		return t.copyLiteral("true")
	case c == 'f':
		return t.copyLiteral("false")
	case c == 'n':
		return t.copyLiteral("null")
	}
	return envelopeBroken()
}

// skip reads the JSON value at the position, holds it to the grammar of JSON and writes nothing.
func (t *translation) skip() error {
	mark := len(t.out)
	err := t.copyValue(false)
	t.out = t.out[:mark]
	return err
}

func (t *translation) copyString(checked bool) error {
	q, err := t.str()
	if err != nil {
		return err
	}
	if checked && t.handles != nil {
		if handled, handleErr := t.checkString(q); handled || handleErr != nil {
			return handleErr
		}
	}
	t.appendString(q)
	return nil
}

func (t *translation) copyObject(checked bool) error {
	if err := t.enter(); err != nil {
		return err
	}
	t.pos++
	t.out = append(t.out, '{')
	t.space()
	if t.at() == '}' {
		t.pos++
		t.out = append(t.out, '}')
		t.depth--
		return nil
	}
	for {
		if err := t.copyString(checked); err != nil {
			return err
		}
		t.space()
		if t.at() != ':' {
			return envelopeBroken()
		}
		t.pos++
		t.out = append(t.out, ':')
		t.space()
		if err := t.copyValue(checked); err != nil {
			return err
		}
		t.space()
		next := t.at()
		t.pos++
		if next == '}' {
			break
		}
		if next != ',' {
			return envelopeBroken()
		}
		t.out = append(t.out, ',')
		t.space()
	}
	t.out = append(t.out, '}')
	t.depth--
	return nil
}

func (t *translation) copyArray(checked bool) error {
	if err := t.enter(); err != nil {
		return err
	}
	t.pos++
	t.out = append(t.out, '[')
	t.space()
	if t.at() == ']' {
		t.pos++
		t.out = append(t.out, ']')
		t.depth--
		return nil
	}
	for {
		if err := t.copyValue(checked); err != nil {
			return err
		}
		t.space()
		next := t.at()
		t.pos++
		if next == ']' {
			break
		}
		if next != ',' {
			return envelopeBroken()
		}
		t.out = append(t.out, ',')
		t.space()
	}
	t.out = append(t.out, ']')
	t.depth--
	return nil
}

// literal reads true, false or null.
func (t *translation) literal(word string) error {
	if len(t.src)-t.pos < len(word) || string(t.src[t.pos:t.pos+len(word)]) != word {
		return envelopeBroken()
	}
	t.pos += len(word)
	return nil
}

func (t *translation) copyLiteral(word string) error {
	if err := t.literal(word); err != nil {
		return err
	}
	t.out = append(t.out, word...)
	return nil
}

// copyNumber writes a number as JSON writes one: an integer part with no leading zero, and then a fraction and an exponent, each with a digit at least.
func (t *translation) copyNumber() error {
	start := t.pos
	if t.at() == '-' {
		t.pos++
	}
	switch c := t.at(); {
	case c == '0':
		t.pos++
	case '1' <= c && c <= '9':
		t.digits()
	default:
		return envelopeBroken()
	}
	if t.at() == '.' {
		t.pos++
		if !t.digits() {
			return envelopeBroken()
		}
	}
	if c := t.at(); c == 'e' || c == 'E' {
		t.pos++
		if c = t.at(); c == '+' || c == '-' {
			t.pos++
		}
		if !t.digits() {
			return envelopeBroken()
		}
	}
	t.out = append(t.out, t.src[start:t.pos]...)
	return nil
}

// digits skips a run of decimal digits, and reports whether there was one.
func (t *translation) digits() bool {
	start := t.pos
	for t.pos < len(t.src) && '0' <= t.src[t.pos] && t.src[t.pos] <= '9' {
		t.pos++
	}
	return t.pos > start
}

// object writes the object at the position with its members in order of their names, as a map of them is written, and translates the members that name an environment.
func (t *translation) object(role envelopeRole) error {
	if t.at() != '{' {
		return envelopeBroken()
	}
	if err := t.enter(); err != nil {
		return err
	}
	t.pos++
	t.out = append(t.out, '{')
	blocks, base := len(t.out), len(t.members)
	t.space()
	if t.at() == '}' {
		t.pos++
	} else {
		for {
			if err := t.entry(role, base); err != nil {
				return err
			}
			t.space()
			next := t.at()
			t.pos++
			if next == '}' {
				break
			}
			if next != ',' {
				return envelopeBroken()
			}
			t.space()
		}
	}
	if role == roleEnvelope && !t.versioned {
		t.addVersion()
	}
	t.close(blocks, base)
	t.members = t.members[:base]
	t.depth--
	return nil
}

// entry reads one member of an object of the role and writes it, with its comma, after the ones before it. base is where the members of the object begin in the members that
// are open.
func (t *translation) entry(role envelopeRole, base int) error {
	start := len(t.out)
	name, key, err := t.writeName(role)
	if err != nil {
		return err
	}
	for _, earlier := range t.members[base:] {
		if name.sameAs(earlier.name) {
			return envelopeBroken()
		}
	}
	t.space()
	if t.at() != ':' {
		return envelopeBroken()
	}
	t.pos++
	t.out = append(t.out, ':')
	t.space()
	route, _ := routeOf(role, name)
	if err = t.value(route); err != nil {
		return err
	}
	t.out = append(t.out, ',')
	t.members = append(t.members, member{name: name, key: key, start: start, end: len(t.out)})
	return nil
}

// writeName reads the name of the next member and writes it, quotes included, under the name that puts the member in order: the canonical one for a member that is translated,
// and the one it has for another. It returns the name as it was read, and the text that orders the member.
func (t *translation) writeName(role envelopeRole) (memberName, []byte, error) {
	q, err := t.str()
	if err != nil {
		return memberName{text: nil, plain: false}, nil, err
	}
	name, err := t.memberName(q)
	if err != nil {
		return name, nil, err
	}
	if _, canonical := routeOf(role, name); canonical != "" {
		t.out = append(t.out, '"')
		at := len(t.out)
		t.out = append(append(t.out, canonical...), '"')
		return name, t.out[at : at+len(canonical)], nil
	}
	if name.plain {
		t.out = append(t.out, t.src[q.start:q.end]...)
		return name, name.text, nil
	}
	encoded, err := encodeString(name.text)
	if err != nil {
		return name, nil, err
	}
	t.out = append(t.out, encoded...)
	return name, name.text, nil
}

// value writes the value of a member by what the member holds.
func (t *translation) value(route envelopeRoute) error {
	switch route {
	case routeNone:
		return t.copyValue(false)
	case routeVersion:
		t.versioned = true
		if err := t.skip(); err != nil {
			return err
		}
		t.out = strconv.AppendInt(t.out, StatementEnvelopeVersion, decimal)
		return nil
	case routeRows:
		return t.rowsValue()
	case routeGraph:
		return t.nullable(roleGraph)
	case routeMeta:
		return t.nullable(roleMeta)
	case routeNodes:
		return t.objects(roleNode)
	case routeEdges:
		return t.objects(roleEdge)
	case routeRef:
		return t.ref()
	case routeUnobserved:
		return t.references()
	}
	return t.copyValue(false)
}

// nullable writes an object of the role, or null, which is an absent member.
func (t *translation) nullable(role envelopeRole) error {
	if t.at() == 'n' {
		return t.copyLiteral("null")
	}
	return t.object(role)
}

// objects writes a list of objects of the role, or null. An element that is null is kept, and one that is another value is refused.
func (t *translation) objects(role envelopeRole) error {
	return t.list(func() error {
		if t.at() == 'n' {
			return t.copyLiteral("null")
		}
		return t.object(role)
	})
}

// references writes a list of references: the populations that were not observed.
func (t *translation) references() error { return t.list(t.ref) }

// list writes a list, or null, whose elements are written by element.
func (t *translation) list(element func() error) error {
	switch t.at() {
	case 'n':
		return t.copyLiteral("null")
	case '[':
	default:
		return envelopeBroken()
	}
	if err := t.enter(); err != nil {
		return err
	}
	t.pos++
	t.out = append(t.out, '[')
	t.space()
	if t.at() == ']' {
		t.pos++
		t.out = append(t.out, ']')
		t.depth--
		return nil
	}
	for {
		if err := element(); err != nil {
			return err
		}
		t.space()
		next := t.at()
		t.pos++
		if next == ']' {
			break
		}
		if next != ',' {
			return envelopeBroken()
		}
		t.out = append(t.out, ',')
		t.space()
	}
	t.out = append(t.out, ']')
	t.depth--
	return nil
}

// addVersion writes the version of the window for an envelope that names none.
func (t *translation) addVersion() {
	start := len(t.out)
	t.out = append(t.out, `"version":`...)
	t.out = strconv.AppendInt(t.out, StatementEnvelopeVersion, decimal)
	t.out = append(t.out, ',')
	key := t.out[start+1 : start+1+len("version")]
	t.members = append(t.members, member{name: memberName{text: key, plain: true}, key: key, start: start, end: len(t.out)})
}

// close puts the members of an object in order of their names, and ends it. The members that begin at blocks, each followed by its comma, are those from base on.
func (t *translation) close(blocks, base int) {
	members := t.members[base:]
	moved := false
	for i := 1; i < len(members); i++ {
		for j := i; j > 0 && bytes.Compare(members[j-1].key, members[j].key) > 0; j-- {
			members[j-1], members[j] = members[j], members[j-1]
			moved = true
		}
	}
	if moved {
		t.reorder(blocks, members)
	}
	if len(members) == 0 {
		t.out = append(t.out, '}')
		return
	}
	t.out[len(t.out)-1] = '}'
}

// reorder writes the members of an object, that lie one after the other from blocks on, in the order of the list.
func (t *translation) reorder(blocks int, members []member) {
	size := len(t.out) - blocks
	aside := t.scratch[:0]
	if size > len(t.scratch) {
		if cap(t.tmp) < size {
			t.tmp = make([]byte, 0, max(size, cap(t.out)))
		}
		aside = t.tmp[:0]
	}
	aside = append(aside, t.out[blocks:]...)
	at := blocks
	for _, m := range members {
		at += copy(t.out[at:], aside[m.start-blocks:m.end-blocks])
	}
}

// The members of a reference, in the order a window is told them.
const (
	refEnv = iota
	refKind
	refScope
	refName
	refFields
)

// ref writes a reference of the envelope in the caller's terms, and keeps nothing of it that was not named: a member of a reference the seam does not describe is not passed on. A
// reference that is null is one that names nothing.
func (t *translation) ref() error {
	var fields [refFields]quoted
	if t.at() == 'n' {
		if err := t.literal("null"); err != nil {
			return err
		}
	} else if err := t.refMembers(&fields); err != nil {
		return err
	}
	return t.writeRef(&fields)
}

// refMembers reads the members of a reference that the seam describes, and skips the others. A member that is null is as one that is absent.
func (t *translation) refMembers(fields *[refFields]quoted) error {
	if t.at() != '{' {
		return envelopeBroken()
	}
	if err := t.enter(); err != nil {
		return err
	}
	t.pos++
	base := len(t.members)
	t.space()
	if t.at() == '}' {
		t.pos++
		t.depth--
		return nil
	}
	for {
		if err := t.refMember(fields, base); err != nil {
			return err
		}
		t.space()
		next := t.at()
		t.pos++
		if next == '}' {
			break
		}
		if next != ',' {
			return envelopeBroken()
		}
		t.space()
	}
	t.members = t.members[:base]
	t.depth--
	return nil
}

func (t *translation) refMember(fields *[refFields]quoted, base int) error {
	q, err := t.str()
	if err != nil {
		return err
	}
	name, err := t.memberName(q)
	if err != nil {
		return err
	}
	for _, earlier := range t.members[base:] {
		if name.sameAs(earlier.name) {
			return envelopeBroken()
		}
	}
	t.members = append(t.members, member{name: name, key: nil, start: 0, end: 0})
	t.space()
	if t.at() != ':' {
		return envelopeBroken()
	}
	t.pos++
	t.space()
	slot := refSlot(name)
	if slot < 0 {
		return t.skip()
	}
	if t.at() == 'n' {
		return t.literal("null")
	}
	fields[slot], err = t.str()
	return err
}

// refSlot says which member of a reference a name is, without regard to case, and is negative for a member the seam does not describe.
func refSlot(name memberName) int {
	switch {
	case name.is("env"):
		return refEnv
	case name.is("kind"):
		return refKind
	case name.is("scope"):
		return refScope
	case name.is("name"):
		return refName
	}
	return -1
}

// field is the text of a member of a reference, empty for one that was absent or null.
func (t *translation) field(q quoted) ([]byte, error) {
	if q.end == 0 {
		return nil, nil
	}
	return t.decoded(q)
}

// writeRef writes a reference as a window is told it: the connection of the caller that observes what it names, the type, the scope key and the name.
func (t *translation) writeRef(fields *[refFields]quoted) error {
	environment, err := t.field(fields[refEnv])
	if err != nil {
		return err
	}
	kind, err := t.field(fields[refKind])
	if err != nil {
		return err
	}
	entry := t.call.lookupConnection(environment, kind)
	if entry == nil {
		if entry, err = t.locateRef(fields, environment, kind); err != nil {
			return err
		}
	}
	t.out = append(append(t.out, `{"connection":`...), entry.quoted...)
	for _, slot := range [...]struct {
		key   string
		field int
	}{{`,"kind":`, refKind}, {`,"scope":`, refScope}, {`,"name":`, refName}} {
		t.out = append(t.out, slot.key...)
		if err = t.appendField(fields[slot.field]); err != nil {
			return err
		}
	}
	t.out = append(t.out, '}')
	return nil
}

// locateRef names the connection of the first reference the envelope makes to a type of an environment, which every other reference to it shares.
func (t *translation) locateRef(fields *[refFields]quoted, environment, kind []byte) (*connectionEntry, error) {
	scope, err := t.field(fields[refScope])
	if err != nil {
		return nil, err
	}
	name, err := t.field(fields[refName])
	if err != nil {
		return nil, err
	}
	return t.call.connectionFor(graphhistory.Ref{Environment: graphhistory.Environment(environment), Type: string(kind), Scope: string(scope), Name: string(name)})
}

// appendField writes a member of a reference as a JSON string: the empty one for a member that was absent.
func (t *translation) appendField(q quoted) error {
	switch {
	case q.end == 0:
		t.out = append(t.out, `""`...)
	case q.plain() || !q.escaped && t.clean(q):
		t.out = append(t.out, t.src[q.start:q.end]...)
	default:
		text, err := t.decoded(q)
		if err != nil {
			return err
		}
		encoded, err := encodeString(text)
		if err != nil {
			return err
		}
		t.out = append(t.out, encoded...)
	}
	return nil
}

// rowsValue writes the rows. Each row is counted, and the answer is refused when it holds more than the request allowed: the rows are the one member of an answer that a request
// bounds. Every string of the rows, the text of a cell and the key of a map in it, is held to what a window may be told of an environment.
func (t *translation) rowsValue() error {
	t.handles = t.call.environmentHandles()
	if t.at() != '[' {
		return t.copyValue(true)
	}
	if err := t.enter(); err != nil {
		return err
	}
	t.pos++
	t.out = append(t.out, '[')
	t.space()
	if t.at() == ']' {
		t.pos++
		t.out = append(t.out, ']')
		t.depth--
		return nil
	}
	bound := t.call.rowBound()
	for {
		if t.rows++; t.rows > bound {
			return answerOverBounds()
		}
		if err := t.copyValue(true); err != nil {
			return err
		}
		t.space()
		next := t.at()
		t.pos++
		if next == ']' {
			break
		}
		if next != ',' {
			return envelopeBroken()
		}
		t.out = append(t.out, ',')
		t.space()
	}
	t.out = append(t.out, ']')
	t.depth--
	return nil
}

// environmentHandles are the handles of the environments of the history, which no window is told. A statement may return what it reads, and "env" is a property of a node, so a
// cell of a row may be a handle. A cell that holds the handle of the environment the call reads says the connection instead; one that holds the handle of another environment of the
// history is no answer a window may be shown.
type environmentHandles struct {
	own string
	// quoted is the connection of the call, as a JSON string, once a cell has needed it.
	quoted []byte
	// others are the handles of the other environments of the history.
	others map[string]struct{}
	// lengths says which lengths below 64 a handle has, and long that one is longer: a string of another length is none, and is not looked up.
	lengths           uint64
	long              bool
	shortest, longest int
}

// handleClass says what a text is, of the handles that the call knows.
type handleClass uint8

const (
	isNoHandle handleClass = iota
	isOwnHandle
	isOtherHandle
)

// maskedLengths is how many lengths the set of the lengths of the handles holds.
const maskedLengths = 64

// environmentHandles collects the handles that the rows of the call are held to: the environment of its reach, and the other environments the history holds. It is nil when the call
// knows none, so that a call of a history of no environment pays nothing for it.
func (c *call) environmentHandles() *environmentHandles {
	h := &environmentHandles{own: string(c.reach.Environment), quoted: nil, others: nil, lengths: 0, long: false, shortest: 0, longest: 0}
	h.note(h.own)
	for _, horizon := range c.horizons {
		if handle := string(horizon.Environment); handle != "" && handle != h.own {
			if h.others == nil {
				h.others = make(map[string]struct{}, len(c.horizons))
			}
			h.others[handle] = struct{}{}
			h.note(handle)
		}
	}
	if h.longest == 0 {
		return nil
	}
	return h
}

// note takes the length of a handle into the lengths that a handle has.
func (h *environmentHandles) note(handle string) {
	n := len(handle)
	if n == 0 {
		return
	}
	if n < maskedLengths {
		h.lengths |= 1 << n
	} else {
		h.long = true
	}
	if h.shortest == 0 || n < h.shortest {
		h.shortest = n
	}
	h.longest = max(h.longest, n)
}

// candidate reports whether a text of this length may be a handle.
func (h *environmentHandles) candidate(n int) bool {
	if n < maskedLengths {
		return h.lengths&(1<<n) != 0
	}
	return h.long
}

// classOf says whether a text is the handle of the environment of the call, or the handle of another, or none.
func (h *environmentHandles) classOf(text []byte) handleClass {
	if h.own != "" && string(text) == h.own {
		return isOwnHandle
	}
	if h.others != nil {
		if _, other := h.others[string(text)]; other {
			return isOtherHandle
		}
	}
	return isNoHandle
}

// checkString holds a string of the rows to what a window may be told of an environment. It writes the connection in place of the handle of the environment of the call, and
// reports that it did; a string that is the handle of another environment fails the call.
func (t *translation) checkString(q quoted) (bool, error) {
	h := t.handles
	length := q.end - q.start - len(`""`)
	if q.escaped && length < h.shortest || !q.escaped && !h.candidate(length) {
		return false, nil
	}
	text, err := t.decoded(q)
	if err != nil {
		return false, err
	}
	switch h.classOf(text) {
	case isNoHandle:
		return false, nil
	case isOtherHandle:
		return false, envelopeBroken()
	case isOwnHandle:
	}
	if h.quoted == nil {
		entry, connectionErr := t.call.connectionFor(t.call.populationOfEnvironment(t.call.reach.Environment))
		if connectionErr != nil {
			return false, connectionErr
		}
		h.quoted = entry.quoted
	}
	t.out = append(t.out, h.quoted...)
	return true, nil
}
