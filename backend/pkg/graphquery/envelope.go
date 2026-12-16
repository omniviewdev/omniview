package graphquery

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// envelopeBroken is the answer to an envelope that cannot be named in the caller's terms. It says nothing of the envelope.
func envelopeBroken() error {
	return resourcev2.NewError("INTERNAL", "Graph history returned an answer that cannot be shown.")
}

// envelopeOf reads the envelope of a statement that the history answered with, in one pass over its bytes, and writes it as the envelope of the version a window reads (see
// [StatementEnvelopeVersion]): the one tokenising of the answer that the hub makes.
//
// What the hub reads of it, it reads exactly, and writes in its own terms. Every node of the graph, and every end of a relationship that the graph does not list, is a resource, named for the
// caller through the reach and admitted again, once (see [call.resourceOf]), so that a statement's node is what an action, a link or an open takes, as a neighbourhood's is. Every relationship
// is the hub's own: its two ends are positions among the nodes, in the order its type reads, and an end that the history did not list is a node that is only referred to (see
// [EnvelopeNode.Unresolved]). Every population that was not observed names its connection, and no handle of an environment is passed on: the language names none, so a column or a cell of a row
// that is one fails the call (see [handleGuard]). The instants are the hub's. Whatever the hub does not read is not passed on: not the members of a node that it does not name, not the ids, not the
// notices or the words of a bound, which are the history's own, and not a link that keys made, which a statement does not ask for (see [StatementRequest]).
//
// The names of the members are exact, as the host's check of the envelope holds them to be (see [graphhistory.EnvelopeObject.MisspellsMember]): an object that spells the name of a member that
// the host reads in another case fails the call, as the host and a window read it differently, and so does an object that names a member that it reads twice. The cells of the rows are copied as
// they came, without their white space, and counted: the answer is refused when it holds more rows than the request allowed. A reference that cannot be located fails the call, as every
// resource that cannot be named does.
func (c *call) envelopeOf(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	t := translation{
		call: c, ctx: ctx, src: raw, pos: 0, depth: 0, guard: c.handleGuard(), rows: 0, out: nil,
		columns: nil, rowList: nil, nodes: nil, edges: nil, meta: nil, metaWritten: false, nodeCount: 0, index: make(map[string]int), key: nil, types: nil,
		labels: nil, withheld: nil, attrs: nil, pairs: nil,
		truncated: nil, cuts: nil, unobserved: nil, causes: nil,
	}
	t.space()
	if err := t.root(); err != nil {
		return nil, err
	}
	t.space()
	if t.pos != len(t.src) {
		return nil, envelopeBroken()
	}
	if !t.metaWritten {
		t.writeMeta(&metaFacts{asOf: 0, live: false, complete: false, partial: false, limitReached: false, bounded: false, truncated: 0, observed: 0, total: 0, hasTotal: false, maxRows: 0})
	}
	return t.assemble(), nil
}

// The limits and sizes of a pass.
const (
	// maxEnvelopeDepth is how deep a document may nest for encoding/json to read it, which the history's own check of the envelope does first: a deeper one is refused.
	maxEnvelopeDepth = 10_000
	// hexDigitsOfEscape is how many hexadecimal digits follow \u in a JSON string.
	hexDigitsOfEscape = 4
	// assembleSlack is how much more than its parts the envelope is given room for.
	assembleSlack = 256
	// maxToken is the longest name of a bound, or of an operation of the history, that the hub tells: the history names them by a short token.
	maxToken = 32
)

// envelopeRole is what an object of the envelope is to the pass: one of the objects of which the host reads members by their names.
type envelopeRole = graphhistory.EnvelopeObject

// caseBit is the bit by which the capital and the small form of an ASCII letter differ.
const caseBit = 'a' - 'A'

// The members of a reference, in the order of their slots.
const (
	refEnv = iota
	refKind
	refScope
	refName
	refFields
)

// refSlots are the members of a reference that the pass reads, each as the string that holds it: a slot whose string ends at zero is absent or null.
type refSlots [refFields]quoted

// translation is the state of the pass over one envelope.
type translation struct {
	call  *call
	ctx   context.Context
	src   []byte
	pos   int
	depth int
	guard *handleGuard
	rows  int
	// out is where a value that is copied is written: the part of the answer that is being copied.
	out []byte
	// columns, rowList, nodes, edges and meta are the parts of the answer that the pass has written, which it puts in the order a window reads them when it ends. The columns, the
	// nodes and the edges are the members of lists, each followed by a comma but the last.
	columns, rowList, nodes, edges, meta []byte
	metaWritten                          bool
	// nodeCount is how many nodes the answer holds so far: the ones the history listed, and then the ones that a relationship refers to and the history did not list.
	nodeCount int
	// index is the position of the first node that names each reference, found by the key of the reference (see [translation.refKey]).
	index map[string]int
	key   []byte
	// types are the environments and the types that the pass has named, so that a thousand references to one are made of the same two strings.
	types []typeName
	// labels, withheld and attrs are the parts of the node that is being read, and pairs its labels.
	labels, withheld, attrs []byte
	pairs                   []labelPair
	// truncated, cuts and unobserved are the lists of the meta that is being read, and causes the list of one cut.
	truncated, cuts, unobserved, causes []byte
}

// typeName is a type of an environment as the pass names them.
type typeName struct{ environment, kind string }

// labelPair is a label of a node as it was read: its name, and the string that holds its value.
type labelPair struct {
	key   []byte
	value quoted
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

// quoted is a JSON string of the envelope: where it lies, quotes included, and what it holds. The zero value is a string that is not there.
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

// decoded is the text of a string with its escapes undone, as encoding/json reads it: what is not valid UTF-8 is read as the replacement character. It is a slice of the envelope when the
// string holds no escape and nothing that is not ASCII, which nearly every one does not, and its own text when it does.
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

// field is the text of a string that may be absent: the empty one for a string that is.
func (t *translation) field(q quoted) ([]byte, error) {
	if q.end == 0 {
		return nil, nil
	}
	return t.decoded(q)
}

// appendText writes a string of the envelope as a JSON string, in the form the hub writes one: as it came when it is in that form, and otherwise as the text it holds is written. A string that is
// not there is the empty one.
func (t *translation) appendText(dst []byte, q quoted) ([]byte, error) {
	switch {
	case q.end == 0:
		return append(dst, '"', '"'), nil
	case q.plain() || !q.escaped && t.clean(q):
		return append(dst, t.src[q.start:q.end]...), nil
	}
	text, err := t.decoded(q)
	if err != nil {
		return dst, err
	}
	return appendQuoted(dst, text), nil
}

// clean reports whether a string that holds no escape can be written as it came, as a string that is read and written again would be: it is valid UTF-8, and holds neither separator.
func (t *translation) clean(q quoted) bool {
	text := t.text(q)
	return utf8.Valid(text) && indexSeparator(text) < 0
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

// appendString writes a string of the rows as it came, with the one change that encoding/json makes of a string it copies: the line separator and the paragraph separator are written as
// escapes. The escapes it holds are kept, and so is a byte that is not valid UTF-8.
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

// copyValue writes the JSON value at the position as it came, without its white space, and holds it to the grammar of JSON. A value that is checked is one of the rows or the columns.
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
	if checked && t.guard != nil {
		if guardErr := t.guarded(q); guardErr != nil {
			return guardErr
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

// count reads a whole number that is not negative, or null, which is zero.
func (t *translation) count() (int, error) {
	if t.at() == 'n' {
		return 0, t.literal("null")
	}
	scratch := t.out
	t.out = t.out[len(t.out):]
	err := t.copyNumber()
	text := t.out
	t.out = scratch
	if err != nil {
		return 0, err
	}
	n, parseErr := strconv.Atoi(string(text))
	if parseErr != nil || n < 0 {
		return 0, envelopeBroken()
	}
	return n, nil
}

// boolean reads true or false, or null, which is false.
func (t *translation) boolean() (bool, error) {
	switch t.at() {
	case 't':
		return true, t.literal("true")
	case 'f':
		return false, t.literal("false")
	case 'n':
		return false, t.literal("null")
	}
	return false, envelopeBroken()
}

// instant reads an instant of the envelope, or null, which is none (zero).
func (t *translation) instant() (int64, error) {
	if t.at() == 'n' {
		return 0, t.literal("null")
	}
	q, err := t.str()
	if err != nil {
		return 0, err
	}
	text, err := t.decoded(q)
	if err != nil {
		return 0, err
	}
	micros, ok := instantMicros(text)
	if !ok {
		return 0, envelopeBroken()
	}
	return micros, nil
}

// optionalString reads a string, or null, which is a string that is not there.
func (t *translation) optionalString() (quoted, error) {
	if t.at() == 'n' {
		return quoted{start: 0, end: 0, escaped: false, high: false}, t.literal("null")
	}
	return t.str()
}

// members reads the object at the position member by member: read is told the name of each, with its escapes undone, and reads the value that follows it. When the object is one that the
// host reads members of (see [graphhistory.EnvelopeObject]), a member that is spelt as one of them in another case than the seam writes it fails the call.
func (t *translation) members(role envelopeRole, tabled bool, read func(name []byte) error) error {
	if t.at() != '{' {
		return envelopeBroken()
	}
	if err := t.enter(); err != nil {
		return err
	}
	t.pos++
	t.space()
	if t.at() == '}' {
		t.pos++
		t.depth--
		return nil
	}
	for {
		name, err := t.memberName()
		if err != nil {
			return err
		}
		if tabled && role.MisspellsMember(name) {
			return envelopeBroken()
		}
		if err = read(name); err != nil {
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
	t.depth--
	return nil
}

// memberName reads the name of a member and the colon after it, and leaves the position at its value.
func (t *translation) memberName() ([]byte, error) {
	q, err := t.str()
	if err != nil {
		return nil, err
	}
	name, err := t.decoded(q)
	if err != nil {
		return nil, err
	}
	t.space()
	if t.at() != ':' {
		return nil, envelopeBroken()
	}
	t.pos++
	t.space()
	return name, nil
}

// list reads the list at the position element by element: each is read by element, which reads it from the position.
func (t *translation) list(element func() error) error {
	if t.at() != '[' {
		return envelopeBroken()
	}
	if err := t.enter(); err != nil {
		return err
	}
	t.pos++
	t.space()
	if t.at() == ']' {
		t.pos++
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
		t.space()
	}
	t.depth--
	return nil
}

// The members of the envelope that the pass reads, as a bit each of the members that an object has named.
const (
	rootColumns = 1 << iota
	rootRows
	rootGraph
	rootMeta
)

// root reads the envelope itself.
func (t *translation) root() error {
	var seen uint8
	return t.members(graphhistory.EnvelopeRoot, true, func(name []byte) error {
		var bit uint8
		var read func() error
		switch string(name) {
		case "columns":
			bit, read = rootColumns, t.columnList
		case "rows":
			bit, read = rootRows, t.rowsPart
		case "graph":
			bit, read = rootGraph, t.graph
		case "meta":
			bit, read = rootMeta, t.metaObject
		default:
			return t.skip()
		}
		if seen&bit != 0 {
			return envelopeBroken()
		}
		seen |= bit
		return read()
	})
}

// assemble puts the parts of the answer in the order a window reads them.
func (t *translation) assemble() []byte {
	out := make([]byte, 0, len(t.columns)+len(t.rowList)+len(t.nodes)+len(t.edges)+len(t.meta)+assembleSlack)
	out = append(out, `{"version":`...)
	out = strconv.AppendInt(out, StatementEnvelopeVersion, decimal)
	out = append(append(append(out, `,"columns":[`...), t.columns...), ']')
	out = append(out, `,"rows":`...)
	if len(t.rowList) == 0 {
		out = append(out, '[', ']')
	} else {
		out = append(out, t.rowList...)
	}
	out = append(append(out, `,"graph":{"nodes":[`...), t.nodes...)
	out = append(append(out, `],"edges":[`...), t.edges...)
	out = append(append(out, `]},"meta":`...), t.meta...)
	return append(out, '}')
}

// columnList reads the columns, or null, which is none, and writes each as the hub writes it. The name and the type of a column are held to the guard of the handles of environments.
func (t *translation) columnList() error {
	if t.at() == 'n' {
		return t.literal("null")
	}
	return t.list(func() error {
		var name, kind quoted
		var seen uint8
		err := t.members(graphhistory.EnvelopeColumn, true, func(member []byte) error {
			var dst *quoted
			bit := uint8(1)
			switch string(member) {
			case "name":
				dst = &name
			case "type":
				dst, bit = &kind, 2
			default:
				return t.skip()
			}
			if seen&bit != 0 {
				return envelopeBroken()
			}
			seen |= bit
			var err error
			if *dst, err = t.optionalString(); err != nil || dst.end == 0 {
				return err
			}
			return t.guardOf(*dst)
		})
		if err != nil {
			return err
		}
		if len(t.columns) > 0 {
			t.columns = append(t.columns, ',')
		}
		t.columns = append(t.columns, `{"name":`...)
		if t.columns, err = t.appendText(t.columns, name); err != nil {
			return err
		}
		t.columns = append(t.columns, `,"type":`...)
		if t.columns, err = t.appendText(t.columns, kind); err != nil {
			return err
		}
		t.columns = append(t.columns, '}')
		return nil
	})
}

// guardOf holds a string of the columns or the rows to the guard of the handles of environments, when the call reads one.
func (t *translation) guardOf(q quoted) error {
	if t.guard == nil {
		return nil
	}
	return t.guarded(q)
}

// rowsPart reads the rows, or null, which is none, and writes them as they came.
func (t *translation) rowsPart() error {
	saved := t.out
	t.out = t.rowList
	err := t.copyRows()
	t.rowList, t.out = t.out, saved
	return err
}

// copyRows counts rows against the admitted plan for a run, or the request for an explanation. Every string of the rows, the text of a cell and the key of a map in it, is held to the guard
// of the handles of environments.
func (t *translation) copyRows() error {
	if t.at() == 'n' {
		return t.literal("null")
	}
	if t.at() != '[' {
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
	bound := t.call.rowBound()
	for {
		if t.rows++; t.rows > bound {
			if t.call.running {
				return runBeyondPlan()
			}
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

// handleGuard refuses a column or cell that names an environment of the call. It must not consult the history's
// full list of environments: a caller could then test for a hidden handle by choosing it as an alias or a literal.
type handleGuard struct {
	// known are the handles.
	known map[string]struct{}
	// lengths says which lengths below guardLengths a handle has, and long that one is longer: a string of another length is none, and is not looked up.
	lengths  uint64
	long     bool
	shortest int
}

// guardLengths is how many lengths the set of the lengths of the handles holds.
const guardLengths = 64

// handleGuard collects the handles of the environments in reach, or returns nil when there are none.
func (c *call) handleGuard() *handleGuard {
	guard := &handleGuard{known: nil, lengths: 0, long: false, shortest: 0}
	var previous graphhistory.Environment
	for _, population := range c.reach.Allow() {
		if population.Environment != previous {
			guard.add(string(population.Environment))
			previous = population.Environment
		}
	}
	if guard.known == nil {
		return nil
	}
	return guard
}

// add takes a handle into the guard, unless it is empty.
func (g *handleGuard) add(handle string) {
	if handle == "" {
		return
	}
	if g.known == nil {
		g.known = make(map[string]struct{})
	}
	g.known[handle] = struct{}{}
	if n := len(handle); n < guardLengths {
		g.lengths |= 1 << n
	} else {
		g.long = true
	}
	if n := len(handle); g.shortest == 0 || n < g.shortest {
		g.shortest = n
	}
}

// candidate reports whether a text of this length may be a handle.
func (g *handleGuard) candidate(n int) bool {
	if n < guardLengths {
		return g.lengths&(1<<n) != 0
	}
	return g.long
}

// guarded fails the call when a string of the columns or the rows is a handle in reach. It allocates nothing for a string that is not of the length of a handle.
func (t *translation) guarded(q quoted) error {
	guard := t.guard
	length := q.end - q.start - len(`""`)
	if q.escaped && length < guard.shortest || !q.escaped && !guard.candidate(length) {
		return nil
	}
	text, err := t.decoded(q)
	if err != nil {
		return err
	}
	if _, isHandle := guard.known[string(text)]; isHandle {
		return envelopeBroken()
	}
	return nil
}

// refMember reads a member of a reference, when it is one the seam describes: a member that is null is as one that is absent.
func (t *translation) refMember(fields *refSlots, seen *uint8, name []byte) error {
	slot := refSlot(name)
	if slot < 0 {
		return t.skip()
	}
	if *seen&(1<<slot) != 0 {
		return envelopeBroken()
	}
	*seen |= 1 << slot
	q, err := t.optionalString()
	fields[slot] = q
	return err
}

// refObject reads a reference of the envelope into the slots of its members, and skips the members the seam does not describe. A reference that is null names nothing.
func (t *translation) refObject(fields *refSlots) error {
	if t.at() == 'n' {
		return t.literal("null")
	}
	var seen uint8
	return t.members(graphhistory.EnvelopeRef, true, func(name []byte) error { return t.refMember(fields, &seen, name) })
}

// refSlot says which member of a reference a name is, and is negative for a member the seam does not describe.
func refSlot(name []byte) int {
	switch string(name) {
	case "env":
		return refEnv
	case "kind":
		return refKind
	case "scope":
		return refScope
	case "name":
		return refName
	}
	return -1
}

// refParts is the four members of a reference, with their escapes undone.
type refParts struct{ environment, kind, scope, name []byte }

// partsOf reads the slots of a reference, and puts in t.key the key that finds it again among the nodes: its four members, each with its length before it, which no other four members make.
func (t *translation) partsOf(fields *refSlots) (refParts, error) {
	var parts refParts
	var err error
	for _, one := range [...]struct {
		part *[]byte
		slot int
	}{{&parts.environment, refEnv}, {&parts.kind, refKind}, {&parts.scope, refScope}, {&parts.name, refName}} {
		if *one.part, err = t.field(fields[one.slot]); err != nil {
			return refParts{environment: nil, kind: nil, scope: nil, name: nil}, err
		}
	}
	t.key = t.key[:0]
	for _, part := range [...][]byte{parts.environment, parts.kind, parts.scope, parts.name} {
		t.key = append(strconv.AppendInt(t.key, int64(len(part)), decimal), ':')
		t.key = append(t.key, part...)
	}
	return parts, nil
}

// typeOf names the environment and the type of a reference, with strings that the pass has made for them already when it has.
func (t *translation) typeOf(environment, kind []byte) (string, string) {
	for _, known := range t.types {
		if string(environment) == known.environment && string(kind) == known.kind {
			return known.environment, known.kind
		}
	}
	made := typeName{environment: string(environment), kind: string(kind)}
	t.types = append(t.types, made)
	return made.environment, made.kind
}

// resourceRef is the reference to a resource that the history names, for the reach: it names an environment, a type and a name, as the seam holds every reference of the graph to.
func (t *translation) resourceRef(parts *refParts) (graphhistory.Ref, error) {
	if len(parts.environment) == 0 || len(parts.kind) == 0 || len(parts.name) == 0 {
		return graphhistory.Ref{Environment: "", Type: "", Scope: "", Name: ""}, envelopeBroken()
	}
	environment, kind := t.typeOf(parts.environment, parts.kind)
	return graphhistory.Ref{Environment: graphhistory.Environment(environment), Type: kind, Scope: string(parts.scope), Name: string(parts.name)}, nil
}
