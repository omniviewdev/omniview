package graphquery

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/access"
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
// caller through the reach and admitted again, once (see [translation.nameNode]), so that a statement's node is what an action, a link or an open takes, as a neighbourhood's is. Every relationship
// is the hub's own: its two ends are positions among the nodes, in the order its type reads, and an end that the history did not list is a node that is only referred to (see
// [EnvelopeNode.Unresolved]). Every population that was not observed names its connection, and no handle of an environment is passed on: the language names none, so a column or a cell of a row
// that is one fails the call (see [ReservedHandle]). The instants are the hub's. Whatever the hub does not read is not passed on: not the members of a node that it does not name, not the ids, not the
// notices or the words of a bound, which are the history's own, and not a link that keys made, which a statement does not ask for (see [StatementRequest]).
//
// The names of the members are exact, as the host's check of the envelope holds them to be (see [graphhistory.EnvelopeObject.MisspellsMember]): an object that spells the name of a member that
// the host reads in another case fails the call, as the host and a window read it differently, and so does an object that names a member that it reads twice. The cells of the rows are copied as
// they came, without their white space, and counted: the answer is refused when it holds more rows than the request allowed. A reference that cannot be located fails the call, as every
// resource that cannot be named does.
func (c *call) envelopeOf(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	var refs memberOrder
	t := translation{
		call: c, ctx: ctx, src: raw, pos: 0, depth: 0, depthLimit: maxEnvelopeDepth, rows: 0, out: nil, emit: true,
		allowed: nil, kinds: nil, listed: nil, nextEnd: 0, versions: nil, pending: nil, edgeCount: 0, lastNode: -1, lastEdge: -1,
		paths: pathChecks{nodes: nil, edges: nil, hops: nil}, edgePairs: nil, handles: c.statementHandles(),
		refOrder: refs, instants: [2]parsedInstant{}, forms: [2]resourceForm{}, nextForm: 0,
		columns: nil, rowList: nil, nodes: nil, edges: nil, meta: nil, metaWritten: false, prefixed: false, inlineEdges: false,
		nodeCount: 0, index: nil, key: nil, locate: nil, populations: nil,
		labels: nil, withheld: nil, attrs: nil, pairs: nil, labelKeys: memberSet{small: [smallMembers][]byte{}, count: 0, large: nil},
		labelWire: nil, labelSize: 0,
		truncated: nil, cuts: nil, unobserved: nil, causes: nil,
	}
	t.space()
	if err := t.root(); err != nil {
		return nil, err
	}
	t.space()
	for i := range t.pending {
		if err := t.addEdge(&t.pending[i]); err != nil {
			return nil, err
		}
	}
	if t.pos != len(t.src) || !t.rowsFit() {
		return nil, envelopeBroken()
	}
	if !t.metaWritten {
		t.writeMeta(&metaFacts{asOf: 0, live: false, complete: false, partial: false, limitReached: false, bounded: false, truncated: 0, observed: 0, total: 0, hasTotal: false, maxRows: 0})
	}
	return t.assemble(), nil
}

// The limits and sizes of a pass.
const (
	// maxEnvelopeDepth is how deep a document may nest for encoding/json to read it.
	maxEnvelopeDepth = 10_000
	// hexDigitsOfEscape is how many hexadecimal digits follow \u in a JSON string.
	hexDigitsOfEscape = 4
	// assembleSlack is how much more than its parts the envelope is given room for.
	assembleSlack = 256
	// maxToken is the longest name of a bound, or of an operation of the history, that the hub tells: the history names them by a short token.
	maxToken = 32
	// A complete edge, including its IDs, references and gap instants, fits here.
	smallMembers = 14
)

// These list names are shared by the two versions of the envelope and by path cells.
const (
	memberRows  = "rows"
	memberNodes = "nodes"
	memberEdges = "edges"
)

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
	call       *call
	ctx        context.Context
	src        []byte
	pos        int
	depth      int
	depthLimit int
	rows       int
	// emit is false while skipping an unknown member or validating an already translated cell.
	emit bool
	out  []byte
	// See rowsFit. Only nodes listed by the provider can be named by positions in its rows.
	allowed, kinds     []cellKinds
	edgeCount          int
	lastNode, lastEdge int
	paths              pathChecks
	edgePairs          []pathEnds
	handles            handleGuard
	refOrder           memberOrder
	instants           [2]parsedInstant
	// Only a resource listed at several instants needs the second index, by version start.
	listed   []listedVersion
	nextEnd  int
	versions map[int]*versionIndex
	pending  []edgeFacts
	// When the columns and rows precede the graph, nodes starts with the final
	// document prefix. Otherwise the parts are assembled in order at the end.
	columns, rowList, nodes, edges, meta []byte
	metaWritten, prefixed, inlineEdges   bool
	// nodeCount is how many nodes the answer holds so far: the ones the history listed, and then the ones that a relationship refers to and the history did not list.
	nodeCount int
	// index is the position of the first node that names each reference (see [translation.partsOf]).
	index       map[string]int
	key         []byte
	locate      func(graphhistory.Ref) (access.Location, bool)
	populations []graphhistory.Population
	// Keep the recent resource forms of the two ends of a relationship.
	forms    [2]resourceForm
	nextForm int
	// labels, withheld and attrs are the parts of the node that is being read, and pairs its labels.
	labels, withheld, attrs []byte
	pairs                   []labelPair
	labelKeys               memberSet
	labelWire               []byte
	labelSize               int
	// truncated, cuts and unobserved are the lists of the meta that is being read, and causes the list of one cut.
	truncated, cuts, unobserved, causes []byte
}

// labelPair holds the decoded key and value of a recorded label.
type labelPair struct{ key, value []byte }

func (t *translation) space() {
	for t.pos < len(t.src) && t.src[t.pos] <= ' ' {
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
	if t.depth++; t.depth > t.depthLimit {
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
			_, width := utf8.DecodeRune(t.src[i:])
			if width == 1 {
				return broken, envelopeBroken()
			}
			q.high = true
			i += width - 1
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

// decoded borrows unescaped UTF-8 directly from the envelope.
func (t *translation) decoded(q quoted) ([]byte, error) {
	if !q.escaped {
		return t.text(q), nil
	}
	var text string
	if err := json.Unmarshal(t.src[q.start:q.end], &text); err != nil {
		return nil, envelopeBroken()
	}
	return []byte(text), nil
}

// boundedText checks the wire length before unescaping. One decoded byte can cost at most six
// bytes on the wire (\u00xx). An absent optional field is the empty string.
func (t *translation) boundedText(q quoted, limit int) ([]byte, error) {
	if q.end == 0 {
		return nil, nil
	}
	size := q.end - q.start - len(`""`)
	if !q.escaped {
		if size > limit {
			return nil, envelopeBroken()
		}
		return t.text(q), nil
	}
	if size > limit*len(`\u0000`) {
		return nil, envelopeBroken()
	}
	text, err := t.decoded(q)
	if err != nil || len(text) > limit {
		return nil, envelopeBroken()
	}
	return text, nil
}

// refText reads a name of the seam. Only the environment slot itself may hold a handle.
func (t *translation) refText(fields *refSlots, slot int) ([]byte, error) {
	q := fields[slot]
	text, err := t.boundedText(q, graphhistory.MaxNameBytes)
	// str already checked UTF-8 and rejected control bytes. Only an escape
	// can introduce a NUL into a decoded name.
	if err != nil || q.escaped && !graphhistory.ValidText(string(text)) || slot != refEnv && rejectsHandle(t.handles, text) {
		return nil, envelopeBroken()
	}
	return text, nil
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
// escapes. The escapes it holds are kept.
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

// copyValue scans arbitrary JSON. Only a projection interprets numbers, even in the Go reader
// which emits no bytes. Opaque members still have to be well-formed JSON with unique keys.
func (t *translation) copyValue(projection bool) error {
	switch t.at() {
	case '"':
		q, err := t.str()
		if err != nil || !t.emit {
			return err
		}
		if err = t.guarded(q); err != nil {
			return err
		}
		t.appendString(q)
		return nil
	case '{':
		return t.copyObject(func() error { return t.copyValue(projection) })
	case '[':
		return t.writeList(func() error { return t.copyValue(projection) })
	case 't':
		return t.copyLiteral("true")
	case 'f':
		return t.copyLiteral("false")
	case 'n':
		return t.copyLiteral("null")
	default:
		if !projection {
			return t.number()
		}
		return t.copyNumber(CellJSON)
	}
}

// skip checks JSON syntax and duplicate keys, without allocating a discarded copy.
func (t *translation) skip() error {
	emit := t.emit
	t.emit = false
	err := t.copyValue(false)
	t.emit = emit
	return err
}

func (t *translation) copyObject(value func() error) error {
	if t.emit {
		t.out = append(t.out, '{')
	}
	first := true
	err := t.object(func(key []byte) error {
		if t.emit {
			if rejectsHandle(t.handles, key) {
				return envelopeBroken()
			}
			if !first {
				t.out = append(t.out, ',')
			}
			first = false
			t.out = append(appendQuoted(t.out, key), ':')
		}
		return value()
	})
	if t.emit {
		t.out = append(t.out, '}')
	}
	return err
}

func (t *translation) writeList(element func() error) error {
	if !t.emit {
		return t.list(element)
	}
	t.out = append(t.out, '[')
	first := true
	err := t.list(func() error {
		if !first {
			t.out = append(t.out, ',')
		}
		first = false
		return element()
	})
	t.out = append(t.out, ']')
	return err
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
	if t.emit {
		t.out = append(t.out, word...)
	}
	return nil
}

// number reads a JSON number, leaving the position just after its last digit.
func (t *translation) number() error {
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
	start := t.pos
	if err := t.number(); err != nil {
		return 0, err
	}
	n, parseErr := strconv.Atoi(string(t.src[start:t.pos]))
	if parseErr != nil || n < 0 || int64(n) > maxSafeInteger {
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

type parsedInstant struct {
	wire   []byte
	micros int64
}

// instant reads an instant of the envelope, or null, which is none (zero).
func (t *translation) instant() (int64, error) {
	if t.at() == 'n' {
		return 0, t.literal("null")
	}
	// A single observation often starts or ends many states and relationships.
	// Match either recent token in full, including both quotes.
	for i := range t.instants {
		previous := &t.instants[i]
		if previous.wire != nil && bytes.HasPrefix(t.src[t.pos:], previous.wire) {
			t.pos += len(previous.wire)
			return previous.micros, nil
		}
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
	t.instants[1] = t.instants[0]
	t.instants[0] = parsedInstant{wire: t.src[q.start:q.end], micros: micros}
	return micros, nil
}

// optionalString reads a string, or null, which is a string that is not there.
func (t *translation) optionalString() (quoted, error) {
	if t.at() == 'n' {
		return quoted{start: 0, end: 0, escaped: false, high: false}, t.literal("null")
	}
	return t.str()
}

// Exact names were dispatched by the object reader. Before skipping an
// unknown member, reject case variants that the seam would interpret.
func (t *translation) skipMember(role graphhistory.EnvelopeObject, name []byte) error {
	if role.MisspellsMember(name) {
		return envelopeBroken()
	}
	return t.skip()
}

// memberSet borrows the decoded names of a small object. Large maps switch to a set, so even
// hostile keys take linear work, without making a map and a string per key for every reference.
type memberSet struct {
	small [smallMembers][]byte
	count int
	large map[string]struct{}
}

func (s *memberSet) duplicate(key []byte) bool {
	if s.large == nil {
		for _, previous := range s.small[:s.count] {
			if bytes.Equal(previous, key) {
				return true
			}
		}
		if s.count < len(s.small) {
			s.small[s.count] = key
			s.count++
			return false
		}
		s.large = make(map[string]struct{}, s.count+1)
		for _, name := range s.small {
			s.large[string(name)] = struct{}{}
		}
	}
	if _, exists := s.large[string(key)]; exists {
		return true
	}
	s.large[string(key)] = struct{}{}
	s.count++
	return false
}

// Nodes, edges and references often repeat the same member names in order.
// Only an exact prefix of a previously checked sequence is known to be unique.
// Keep the colon with each name, never the value: each value is read afresh.
type memberOrder struct {
	seen   memberSet
	wire   [smallMembers][]byte
	prefix int
}

func (t *translation) nextMember(order *memberOrder, seen *memberSet, limit int) ([]byte, error) {
	i, start := seen.count, t.pos
	if order != nil && i < order.prefix && bytes.HasPrefix(t.src[start:], order.wire[i]) {
		t.pos += len(order.wire[i])
		t.space()
		seen.count++
		return seen.small[i], nil
	}
	name, err := t.memberName(limit)
	if err != nil {
		return nil, err
	}
	if seen.duplicate(name) {
		return nil, envelopeBroken()
	}
	if order != nil && i < smallMembers {
		// A change invalidates the entire suffix, which might now contain a duplicate.
		order.prefix = i + 1
		order.wire[i] = t.src[start:t.pos]
	}
	return name, nil
}

func (t *translation) object(read func([]byte) error) error {
	var seen memberSet
	return t.readObject(nil, &seen, 0, read)
}

func (t *translation) record(order *memberOrder, read func([]byte) error) error {
	// Retain the validated names in small, in the same order as wire.
	order.seen.count, order.seen.large = 0, nil
	return t.readObject(order, &order.seen, 0, read)
}

func (t *translation) readObject(order *memberOrder, seen *memberSet, limit int, read func([]byte) error) error {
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
		name, err := t.nextMember(order, seen, limit)
		if err != nil {
			return err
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
func (t *translation) memberName(limit int) ([]byte, error) {
	q, err := t.str()
	if err != nil {
		return nil, err
	}
	var name []byte
	if limit == 0 {
		name, err = t.decoded(q)
	} else {
		name, err = t.boundedText(q, limit)
	}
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

// root reads the envelope itself. The outer answer and this document must both name the seam version.
func (t *translation) root() error {
	var version int
	err := t.object(func(name []byte) error {
		switch string(name) {
		case "version":
			var readErr error
			version, readErr = t.count()
			return readErr
		case "columns":
			return t.columnList()
		case memberRows:
			return t.rowsPart()
		case "graph":
			return t.graph()
		case "meta":
			return t.metaObject()
		default:
			return t.skipMember(graphhistory.EnvelopeRoot, name)
		}
	})
	if err == nil && version != graphhistory.StatementEnvelopeVersion {
		return envelopeBroken()
	}
	return err
}

// prefix writes everything before the first node.
func (t *translation) prefix(out []byte) []byte {
	out = append(out, `{"version":`...)
	out = strconv.AppendInt(out, StatementEnvelopeVersion, decimal)
	out = append(append(append(out, `,"columns":[`...), t.columns...), ']')
	out = append(out, `,"rows":`...)
	if len(t.rowList) == 0 {
		out = append(out, '[', ']')
	} else {
		out = append(out, t.rowList...)
	}
	return append(out, `,"graph":{"nodes":[`...)
}

const edgesStart = `],"edges":[`

// assemble puts the parts of the answer in the order a window reads them.
func (t *translation) assemble() []byte {
	const (
		metaStart = `]},"meta":`
		minSlack  = 32 << 10
	)
	out := t.nodes
	if !t.prefixed {
		out = make([]byte, 0, len(t.columns)+len(t.rowList)+len(t.nodes)+len(t.edges)+len(t.meta)+assembleSlack)
		out = append(t.prefix(out), t.nodes...)
	} else {
		// The edge positions estimated the node count. If a dense graph
		// would retain more slack than data, copy just the prefix and nodes
		// before appending the edges. Keep the usual writer in place.
		size := len(out) + len(edgesStart) + len(t.edges) + len(metaStart) + len(t.meta) + 1
		if cap(out) < size || cap(out)-size > max(size, minSlack) {
			out = append(make([]byte, 0, size), out...)
			t.inlineEdges = false
		}
	}
	out = append(out, edgesStart...)
	if t.inlineEdges {
		out = out[:len(out)+len(t.edges)]
	} else {
		out = append(out, t.edges...)
	}
	out = append(append(out, metaStart...), t.meta...)
	return append(out, '}')
}

// columnList reads the columns, or null, which is none.
func (t *translation) columnList() error {
	if t.at() == 'n' {
		return t.literal("null")
	}
	return t.list(t.column)
}

func (t *translation) column() error {
	var name, kind quoted
	err := t.object(func(member []byte) error {
		var readErr error
		switch string(member) {
		case "name":
			name, readErr = t.str()
		case "type":
			kind, readErr = t.str()
		default:
			return t.skipMember(graphhistory.EnvelopeColumn, member)
		}
		return readErr
	})
	if err != nil || name.end == 0 {
		return envelopeBroken()
	}
	text, err := t.decoded(name)
	if err != nil || rejectsHandle(t.handles, text) {
		return envelopeBroken()
	}
	columnType, err := t.boundedText(kind, maxToken)
	if err != nil {
		return err
	}
	kinds := columnKinds(columnType)
	if kinds == 0 {
		return envelopeBroken()
	}
	t.allowed = append(t.allowed, kinds)
	if len(t.columns) > 0 {
		t.columns = append(t.columns, ',')
	}
	t.columns = appendQuoted(append(t.columns, `{"name":`...), text)
	t.columns = appendQuoted(append(t.columns, `,"type":`...), columnType)
	t.columns = append(t.columns, '}')
	return nil
}

// rowsPart reads the rows, or null, which is none, and writes them as they came.
func (t *translation) rowsPart() error {
	if t.at() == 'n' {
		return t.literal("null")
	}
	saved := t.out
	t.out = t.rowList
	err := t.writeList(t.row)
	t.rowList, t.out = t.out, saved
	return err
}

// Current issuers reserve a disjoint syntax. Never ask which handles were issued: creating a
// hidden environment can change the reference's numbering. For an older provider using UUIDv7,
// keep the entire old namespace reserved, not just values equal to visible environment IDs.
// An opaque third-party handle has no syntax to reserve; check only those the call already knows.
type handleGuard struct {
	legacyUUID bool
	opaque     map[string]struct{}
}

func (c *call) statementHandles() handleGuard {
	var guard handleGuard
	var previous graphhistory.Environment
	for _, pop := range c.reach.Allow() {
		if pop.Environment == previous {
			continue
		}
		previous = pop.Environment
		text := string(previous)
		switch {
		case ReservedHandle(text):
			continue
		case providerID(text, '7'):
			guard.legacyUUID = true
		default:
			if guard.opaque == nil {
				guard.opaque = make(map[string]struct{})
			}
			guard.opaque[text] = struct{}{}
		}
	}
	return guard
}

func (g handleGuard) rejects(text string) bool { return rejectsHandle(g, text) }

// Inspect borrowed wire text directly. Only a lookup of an opaque provider's
// handles needs a string, and the map lookup need not copy it.
func rejectsHandle[S ~string | ~[]byte](g handleGuard, text S) bool {
	if g.opaque == nil && len(text) < len("env-ref-1") {
		return false
	}
	if ReservedHandle(text) || g.legacyUUID && providerID(text, '7') {
		return true
	}
	if g.opaque == nil {
		return false
	}
	_, known := g.opaque[string(text)]
	return known
}

// ReservedHandle reports whether the whole text has a reserved environment handle form.
// The history provider's environment IDs use a reserved version nibble, not the UUIDv7
// that identifies a node and that elementId returns. Match the canonical spelling only.
func ReservedHandle[S ~string | ~[]byte](text S) bool {
	const prefix = "env-ref-"
	if len(text) > len(prefix) && string(text[:len(prefix)]) == prefix {
		for i := len(prefix); i < len(text); i++ {
			if text[i] < '0' || text[i] > '9' {
				return false
			}
		}
		return true
	}
	return providerID(text, 'f')
}

func providerID[S ~string | ~[]byte](text S, kind byte) bool {
	const (
		uuidForm = "00000000-0000-0000-0000-000000000000"
		version  = 14
		variant  = 19
	)
	if len(text) != len(uuidForm) || text[version] != kind || strings.IndexByte("89ab", text[variant]) < 0 {
		return false
	}
	for i := range len(text) {
		c := text[i]
		if uuidForm[i] == '-' {
			if c != '-' {
				return false
			}
		} else if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func (t *translation) guarded(q quoted) error {
	if t.handles.opaque == nil && q.end-q.start < len(`"env-ref-1"`) {
		return nil
	}
	text, err := t.decoded(q)
	if err != nil || rejectsHandle(t.handles, text) {
		return envelopeBroken()
	}
	return nil
}

// refObject reads a reference of the envelope into the slots of its members, and skips the members the seam does not describe. A reference that is null names nothing.
func (t *translation) refObject(fields *refSlots) error {
	if t.at() == 'n' {
		return t.literal("null")
	}
	return t.record(&t.refOrder, func(name []byte) error {
		slot := refSlot(name)
		if slot < 0 {
			return t.skipMember(graphhistory.EnvelopeRef, name)
		}
		q, err := t.optionalString()
		fields[slot] = q
		return err
	})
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

// refParts holds the end of each decoded field in the index key. refText rejects
// NUL in every field, so a NUL separator preserves even empty scope boundaries.
type refParts [refFields]int

func (t *translation) partsOf(fields *refSlots) (refParts, error) {
	var ends refParts
	t.key = t.key[:0]
	for slot := range refFields {
		part, err := t.refText(fields, slot)
		if err != nil || slot != refScope && len(part) == 0 {
			return refParts{}, envelopeBroken()
		}
		if slot != 0 {
			t.key = append(t.key, 0)
		}
		t.key = append(t.key, part...)
		ends[slot] = len(t.key)
	}
	return ends, nil
}

// Only a new node needs an owned string. Its reference uses the same copy as its index entry.
func (ends refParts) resourceRef(key string) graphhistory.Ref {
	return graphhistory.Ref{
		Environment: graphhistory.Environment(key[:ends[refEnv]]),
		Type:        key[ends[refEnv]+1 : ends[refKind]],
		Scope:       key[ends[refKind]+1 : ends[refScope]],
		Name:        key[ends[refScope]+1:],
	}
}
