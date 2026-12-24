package graphextract

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math/bits"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"github.com/omniviewdev/plugin-sdk/pkg/link"
)

// A pathSet is immutable. Each distinct path has one slot, even if several
// rules, scopes and keys ask for it. The trie is shared by all members.
type pathSet struct {
	root    pathNode
	paths   []string
	flatten []int
}

type pathNode struct {
	name     string
	index    int
	plain    bool // a JSON name can match literally, without any escape
	children []*pathNode
	leaves   []int
	// below includes the leaves of every child. A # opens a projection
	// for each of these slots, even when the array or the result is empty.
	below []int
	// For #, gjson looks up the remaining path on each item's raw JSON.
	// Keep that path for the unusual case of brackets inside quoted items.
	projections []pathSuffix
}

type pathSuffix struct {
	slot int
	expr string
}

const (
	objectOnly = -1
	eachItem   = -2
	countItems = -3
)

// Compile groups the edge, scope and key paths of a type, and the paths of the
// conditions of its keys, for [Reader.Scan]. Call it after setting Rules and
// before sharing the reader.
func (r *Reader) Compile(fields []link.KeyField) {
	var paths pathSet
	for i := range r.Rules {
		rule := &r.Rules[i].Descriptor
		if Reads(*rule) {
			paths.add(rule.Extractor.FieldPath)
		}
		for _, scope := range rule.ScopeExtractors {
			paths.add(scope.FieldPath)
		}
	}
	for _, field := range fields {
		paths.add(field.Path)
		if field.When != nil {
			paths.add(field.When.Path)
		}
	}
	r.paths = &paths
}

func (p *pathSet) add(path string) {
	for _, held := range p.paths {
		if held == path {
			return
		}
	}
	rest, flatten, ok := compiledPath(path)
	if !ok {
		// Do not insert even a prefix. Get delegates the whole expression
		// to gjson, which decides its meaning in the original root context.
		return
	}
	slot := len(p.paths)
	p.paths = append(p.paths, path)
	node := &p.root
	if flatten {
		p.flatten = append(p.flatten, slot)
	}
	for {
		node.below = append(node.below, slot)
		part, tail, _ := pathPart(rest)
		node = node.child(part, tail == "")
		if part == "#" && tail != "" {
			node.projections = append(node.projections, pathSuffix{slot: slot, expr: tail})
		}
		if tail == "" {
			node.leaves = append(node.leaves, slot)
			node.below = append(node.below, slot)
			return
		}
		rest = tail
	}
}

// recursiveModifier excludes the two gjson operations that repeatedly
// traverse descendants. Neither is needed by relationship or scope rules.
// Scan the whole expression, including pipes, queries and subselectors.
func recursiveModifier(path string) bool {
	for i := 0; i < len(path); i++ {
		switch path[i] {
		case '\\':
			i++
		case '@':
			if i > 0 && path[i-1] > ' ' && !strings.ContainsRune(":.|,([{", rune(path[i-1])) {
				continue
			}
			if recursiveAt(path[i:]) {
				return true
			}
		}
	}
	return false
}

func recursiveAt(path string) bool {
	if tail, dig := strings.CutPrefix(path, "@dig"); dig {
		return tail == "" || tail[0] <= ' ' || strings.ContainsRune(":.|,)]}=!%<>", rune(tail[0]))
	}
	args, flatten := strings.CutPrefix(path, "@flatten:")
	if !flatten {
		return false
	}
	deep := false
	gjson.Parse(args).ForEach(func(key, value gjson.Result) bool {
		deep = key.Str == "deep" && value.Bool()
		return !deep
	})
	return deep
}

// compiledPath admits only non-empty literal steps (in which a backslash
// quotes a dot or a backslash, see pathPart), numeric indexes, # projections/
// counts and a final |@flatten on a projection ending in a field. In
// particular, a pipe after a count can bind *inside* the projection.
// Queries, wildcards, multipaths, static values, other modifiers and every
// other escape have context-dependent semantics: what is not admitted is
// read by gjson itself, for keys and conditions as for edges.
func compiledPath(path string) (string, bool, bool) {
	base, flatten := strings.CutSuffix(path, "|@flatten")
	projection := false
	for rest := base; ; {
		part, tail, ok := pathPart(rest)
		if !ok {
			return "", false, false
		}
		if tail == "" {
			if flatten && (!projection || part == "#") {
				return "", false, false
			}
			return base, flatten, true
		}
		projection = projection || part == "#"
		rest = tail
	}
}

// pathPart splits the first step off a path. In a step a backslash quotes a
// dot or a backslash, which is all that the name of a member needs (an
// annotation is named `example\.test/name`), and nothing else: a path with
// any other escape is left to gjson. An escaped pipe must be. gjson reads the
// escapes of a name in the objects it walks, but its reader of an array reads
// none: it takes the first | of what remains of the path for a pipe, quoted
// or not, and keeps it when the array does not hold the value. If a later
// member of the same name then gives the value, gjson reads it through that
// pipe, and finds nothing, or the text that follows the pipe in what the path
// names. A matcher that reads a body once cannot know which pipe an earlier
// member left, so it cannot read such a path as gjson does.
func pathPart(path string) (string, string, bool) {
	for i := 0; i < len(path); i++ {
		switch path[i] {
		case '\\':
			i++
			if i == len(path) || path[i] != '.' && path[i] != '\\' {
				return "", "", false
			}
		case '.':
			return path[:i], path[i+1:], i > 0 && i+1 < len(path)
		case '#':
			if i != 0 || len(path) > 1 && path[1] != '.' {
				return "", "", false
			}
		case '*', '?', '|', '@', '!', '[', ']', '{', '}', '(', ')', '"':
			return "", "", false
		}
	}
	return path, "", path != ""
}

func (n *pathNode) child(part string, last bool) *pathNode {
	index := objectOnly
	switch {
	case last && part == "#":
		index = countItems
	case part == "#":
		index = eachItem
	case strings.Contains(part, `\`):
		var name strings.Builder
		for i := 0; i < len(part); i++ {
			if part[i] == '\\' {
				i++
			}
			name.WriteByte(part[i])
		}
		part = name.String()
	case part[0] >= '0' && part[0] <= '9':
		if number, err := strconv.Atoi(part); err == nil {
			index = number
		}
	}
	for _, step := range n.children {
		if step.name == part && step.index == index {
			return step
		}
	}
	child := new(pathNode)
	child.name, child.index = part, index
	child.plain = !strings.Contains(part, `\`)
	n.children = append(n.children, child)
	return child
}

// Doc holds the results for one member. A walk can reuse it across members.
// It is not safe for concurrent use. Results returned by Get own their text
// and remain valid after the walk releases or overwrites the body.
//
// A body that names a member twice is read as gjson reads it: the first
// member that holds the whole path gives the value (a null is a value), and a
// later member of the same name gives what an earlier one lacks.
type Doc struct {
	body     []byte
	paths    *pathSet
	slots    []docSlot
	stack    []*pathNode
	valid    bool
	left     int
	extras   []docAsk
	computed []gjson.Result
}

type docAsk struct {
	path   string
	result gjson.Result
}

type docSlot struct {
	result gjson.Result
	// at is one plus the position of the first complete match. A repeated
	// parent may supply a missing child, but never replace a match, even null.
	at  int
	end int
	// A projection remembers byte ranges, not copies of the member. Only
	// a caller asking for JSON needs the synthetic array and its indexes.
	items   []docItem
	depth   int
	item    int // offset of the item whose projected path is being read
	flatten bool
	// A walk may reuse canonical public keys for this field. A second
	// entry lets adjacent values in a list share across members too.
	// Never retain a raw list, a rejected value, or a sensitive key.
	previous *keyField
	public   string
	second   string
}

type docItem struct {
	start int
	end   int
}

const (
	openArray  = -1
	closeArray = -2
	calculated = -3
)

// NewDoc makes a Doc for ad hoc lookups. A reader with compiled paths can
// also fill it on first use. For a series of members use [Reader.Scan].
func NewDoc(body []byte) Doc {
	var doc Doc
	doc.body = body
	return doc
}

// Body is the JSON the Doc reads.
func (d *Doc) Body() []byte { return d.body }

// Clear releases the member and its lookup results. Only scratch space
// and a bounded memo of published, non-sensitive keys survive to the next scan.
func (d *Doc) Clear() {
	d.body = nil
	d.paths = nil
	d.valid = false
	var empty gjson.Result
	for i := range d.slots {
		slot := &d.slots[i]
		slot.result = empty
		slot.at, slot.end, slot.depth, slot.flatten = 0, 0, 0, false
		slot.items = keepScratch(slot.items)
	}
	d.slots = d.slots[:0]
	clear(d.extras)
	d.extras = d.extras[:0]
	clear(d.computed)
	d.computed = keepScratch(d.computed)
}

// A single large projection must not pin its scratch for the lifetime of
// the source. This limits reuse, not how many matches a document can hold.
func keepScratch[T any](items []T) []T {
	const retained = 256
	if cap(items) > retained {
		return nil
	}
	return items[:0]
}

// Scan fills doc from body for the paths set by [Reader.Compile]. Invalid
// JSON retains gjson's best-effort behavior for every path. The body must
// stay unchanged while reading the document.
func (r Reader) Scan(doc *Doc, body []byte) {
	r.scan(doc, body, false)
}

// ScanValid is Scan for JSON freshly encoded by the host, or nil for a
// member without a body. Never use it for bytes received from a plugin.
func (r Reader) ScanValid(doc *Doc, body []byte) {
	r.scan(doc, body, true)
}

func (r Reader) scan(doc *Doc, body []byte, valid bool) {
	if r.paths == nil && len(r.Rules) != 0 {
		r.Compile(nil)
	}
	doc.scan(body, r.paths, valid)
}

func (d *Doc) scan(body []byte, paths *pathSet, valid bool) {
	if d.paths != nil || len(d.extras) > 0 {
		d.Clear()
	}
	d.body, d.paths, d.valid = body, paths, valid
	if paths == nil || len(paths.paths) == 0 || len(body) == 0 {
		return
	}
	start := space(body, 0)
	if start == len(body) || body[start] != '{' && body[start] != '[' || !valid && (!json.Valid(body) || !utf8.Valid(body)) {
		// No slots: all Get calls go straight to gjson on the original body.
		return
	}
	d.left = len(paths.paths)
	if cap(d.slots) < d.left {
		d.slots = make([]docSlot, d.left)
	} else {
		d.slots = d.slots[:d.left]
	}
	for _, id := range paths.flatten {
		d.slots[id].flatten = true
	}
	d.walk(start, []*pathNode{&paths.root})
}

// Get returns a path with gjson's syntax. Paths outside the compiled set
// are still available for ad hoc callers and are memoized separately.
func (d *Doc) Get(path string) gjson.Result {
	if slot := d.lookup(path); slot != nil {
		if !slot.result.Exists() {
			switch {
			case slot.end > 0:
				slot.result = parseValue(d.body[slot.at-1:slot.end], slot.at-1)
			case len(slot.items) > 0:
				slot.result = slot.array(d)
			}
		}
		if slot.flatten && slot.result.Exists() {
			slot.result = gjson.Get(slot.result.Raw, "@flatten")
			slot.flatten = false
		}
		return slot.result
	}
	for i := range d.extras {
		if d.extras[i].path == path {
			return d.extras[i].result
		}
	}
	result := gjson.GetBytes(d.body, path)
	d.extras = append(d.extras, docAsk{path: path, result: result})
	return result
}

func (d *Doc) lookup(path string) *docSlot {
	if len(d.slots) != 0 {
		for i, name := range d.paths.paths {
			if path == name {
				return &d.slots[i]
			}
		}
	}
	return nil
}

// walk starts at the first byte of a value. The active nodes normally
// number one; an array item can match both a numeric step and #.
func (d *Doc) walk(start int, nodes []*pathNode) int {
	var end int
	switch {
	case len(nodes) == 1 && len(nodes[0].children) == 0:
		end = skipValue(d.body, start)
	case d.body[start] == '{':
		end = d.object(start+1, nodes)
	case d.body[start] == '[':
		end = d.array(start, nodes)
	default:
		end = skipValue(d.body, start)
	}
	if end < 0 || d.left == 0 {
		return end
	}
	for _, node := range nodes {
		for _, id := range node.leaves {
			d.capture(id, start, end)
		}
	}
	return end
}

func (d *Doc) object(i int, nodes []*pathNode) int {
	body := d.body
	var literal string
	if len(nodes) == 1 && len(nodes[0].children) == 1 && nodes[0].children[0].plain {
		literal = nodes[0].children[0].name
	}
	for i = space(body, i); i < len(body); i = space(body, i) {
		if body[i] == '}' {
			return i + 1
		}
		if body[i] != '"' {
			return -1
		}
		// When just one name can match, try it in place. The next
		// quote must end the name, not just a matching prefix.
		base := len(d.stack)
		var matches []*pathNode
		end := i + len(literal) + 1
		if literal != "" && end < len(body) && body[end] == '"' && string(body[i+1:end]) == literal {
			matches = nodes[0].children
			end++
		} else {
			end = skipQuoted(body, i+1)
			if end < 0 {
				return -1
			}
			// An escape can only shorten the name.
			if literal == "" || end-i-len(`""`) > len(literal) {
				matches = d.match(nodes, body[i:end])
			}
		}
		i = space(body, end)
		if i >= len(body) || body[i] != ':' {
			return -1
		}
		i = space(body, i+1)
		if i >= len(body) {
			return -1
		}
		if len(matches) == 0 {
			i = skipValue(body, i)
		} else {
			// A single branch with no leaf needs only its children.
			// No outer value or overlapping path remains to capture.
			if body[i] == '{' && len(matches) == 1 && len(matches[0].leaves) == 0 {
				i = d.object(i+1, matches)
			} else {
				i = d.walk(i, matches)
			}
			d.stack = d.stack[:base]
		}
		if i < 0 || d.left == 0 {
			return i
		}
		if len(matches) != 0 && len(nodes) == 1 && d.complete(nodes[0]) {
			return skipGroup(body, i)
		}
		i = commaEnd(body, i)
	}
	return -1
}

func (d *Doc) match(nodes []*pathNode, raw []byte) []*pathNode {
	key := raw[1 : len(raw)-1]
	if bytes.IndexByte(key, '\\') >= 0 {
		key = []byte(gjson.Parse(string(raw)).Str)
	}
	// A literal name selects one child, except that "#" can be
	// compiled for both a count and a projection. Overlapping paths
	// (including a numeric index alongside #) use the stack.
	if len(nodes) == 1 && string(key) != "#" {
		children := nodes[0].children
		for i, child := range children {
			if child.name == string(key) {
				return children[i : i+1]
			}
		}
		return nil
	}
	base := len(d.stack)
	for _, node := range nodes {
		for _, step := range node.children {
			if step.name == string(key) {
				d.stack = append(d.stack, step)
			}
		}
	}
	return d.stack[base:]
}

func (d *Doc) complete(node *pathNode) bool {
	for _, id := range node.below {
		if d.slots[id].at == 0 {
			return false
		}
	}
	return len(node.below) > 0
}

func (d *Doc) next(start, base int) int {
	if start >= len(d.body) {
		return -1
	}
	if base == len(d.stack) {
		return skipValue(d.body, start)
	}
	end := d.walk(start, d.stack[base:])
	d.stack = d.stack[:base]
	return end
}

func (d *Doc) array(start int, nodes []*pathNode) int {
	d.project(nodes, start, openArray)
	body := d.body
	i := space(body, start+1)
	for index := 0; i < len(body); index++ {
		if body[i] == ']' {
			d.finishArray(nodes, start, index)
			return i + 1
		}
		base := len(d.stack)
		d.project(nodes, start, i)
		d.matchIndex(nodes, index)
		i = d.arrayItem(nodes, i, base)
		if i < 0 || d.left == 0 {
			return i
		}
		i = space(body, commaEnd(body, i))
	}
	return -1
}

func (d *Doc) finishArray(nodes []*pathNode, start, count int) {
	for _, node := range nodes {
		for _, step := range node.children {
			switch step.index {
			case eachItem:
				d.group(step, start, closeArray)
			case countItems:
				for _, id := range step.leaves {
					var result gjson.Result
					result.Type, result.Num, result.Raw = gjson.Number, float64(count), strconv.Itoa(count)
					if slot := &d.slots[id]; slot.depth != 0 {
						// A calculated count has no source token. Result.Get
						// uses the offset of the item, not that of its child.
						result.Index = slot.item
					}
					d.computedValue(id, start, result)
				}
			}
		}
	}
}

func (d *Doc) arrayItem(nodes []*pathNode, start, base int) int {
	end := d.next(start, base)
	if end < 0 {
		return end
	}
	if d.body[start] == '"' && bytes.ContainsAny(d.body[start:end], "[{") {
		d.quotedItem(nodes, start, end)
	}
	return end
}

// A projected string is normally a dead end. gjson's Result.Get does
// search for an opening container inside its raw text, though. Evaluate
// that expression only on the quoted item, not again on the member.
func (d *Doc) quotedItem(nodes []*pathNode, start, end int) {
	for _, node := range nodes {
		for _, step := range node.children {
			for _, path := range step.projections {
				value := gjson.GetBytes(d.body[start:end], path.expr)
				if value.Exists() {
					d.computedValue(path.slot, start, value)
				}
			}
		}
	}
}

func (d *Doc) computedValue(id, start int, value gjson.Result) {
	slot := &d.slots[id]
	if slot.at != 0 {
		return
	}
	slot.at = start + 1
	if slot.depth == 0 {
		slot.result = value
		d.left--
		return
	}
	slot.items = append(slot.items, docItem{start: calculated, end: len(d.computed)})
	d.computed = append(d.computed, value)
}

func (d *Doc) matchIndex(nodes []*pathNode, index int) {
	for _, node := range nodes {
		for _, step := range node.children {
			if step.index == eachItem || step.index == index {
				d.stack = append(d.stack, step)
			}
		}
	}
}

// project opens or closes one level of each # result, or starts the next
// item. Only matches inside this array may be reset for its next item.
func (d *Doc) project(nodes []*pathNode, start, event int) {
	for _, node := range nodes {
		for _, step := range node.children {
			if step.index == eachItem {
				d.group(step, start, event)
			}
		}
	}
}

func (d *Doc) group(node *pathNode, start, event int) {
	for _, id := range node.below {
		slot := &d.slots[id]
		if slot.at != 0 && slot.at <= start {
			continue
		}
		slot.at = 0
		if event >= 0 {
			slot.item = event
			continue
		}
		slot.items = append(slot.items, docItem{start: event, end: 0})
		if event == openArray {
			slot.depth++
			continue
		}
		slot.depth--
		slot.at = start + 1
		if slot.depth == 0 {
			d.left--
		}
	}
}

func (d *Doc) capture(id, start, end int) {
	slot := &d.slots[id]
	if slot.at != 0 {
		return
	}
	slot.at = start + 1
	if slot.depth != 0 {
		slot.items = append(slot.items, docItem{start: start, end: end})
		return
	}
	slot.end = end
	d.left--
}

func parseValue(raw []byte, index int) gjson.Result {
	text := string(raw)
	if text[0] == '"' && strings.IndexByte(text, '\\') < 0 {
		var result gjson.Result
		result.Type, result.Raw, result.Str, result.Index = gjson.String, text, text[1:len(text)-1], index
		return result
	}
	result := gjson.Parse(text)
	result.Index = index
	return result
}

func (s *docSlot) array(doc *Doc) gjson.Result {
	var out strings.Builder
	var result gjson.Result
	result.Type = gjson.JSON
	result.Indexes = make([]int, 0, len(s.items))
	depth := 0
	comma := false
	for _, item := range s.items {
		if item.start == closeArray {
			depth--
			out.WriteByte(']')
			comma = true
			continue
		}
		if comma {
			out.WriteByte(',')
		}
		if depth == 1 {
			index := max(item.start, 0)
			if item.start == calculated {
				index = doc.computed[item.end].Index
			}
			result.Indexes = append(result.Indexes, index)
		}
		if item.start == openArray {
			depth++
			out.WriteByte('[')
			comma = false
		} else {
			if item.start == calculated {
				out.WriteString(doc.computed[item.end].Raw)
			} else {
				out.Write(doc.body[item.start:item.end])
			}
			comma = true
		}
	}
	result.Raw = out.String()
	return result
}

func commaEnd(body []byte, i int) int {
	i = space(body, i)
	if i < len(body) && body[i] == ',' {
		i++
	}
	return i
}

func space(body []byte, i int) int {
	for i < len(body) && body[i] <= ' ' {
		i++
	}
	return i
}

// skipValue skips an unmatched subtree iteratively. Nesting in the body
// alone cannot grow the stack: only a step in the trie does that.
func skipValue(body []byte, start int) int {
	switch body[start] {
	case '"':
		return skipQuoted(body, start+1)
	case '[', '{':
		return skipGroup(body, start+1)
	}
	i := start
	for i < len(body) && body[i] > ' ' && body[i] != ',' && body[i] != '}' && body[i] != ']' {
		i++
	}
	if i == start {
		return -1
	}
	return i
}

func skipQuoted(body []byte, i int) int {
	// Most object names and many values end within a word or two. XOR
	// makes quotes zero bytes. A borrow can set later bits but never
	// one before the first zero in little-endian order.
	const (
		ones        = 0x0101010101010101
		highs       = 0x8080808080808080
		short       = 64
		stride      = 8
		bitsPerByte = 8
	)
	window := body[i : i+min(short, len(body)-i)]
	for len(window) >= stride {
		word := binary.LittleEndian.Uint64(window) ^ ('"' * ones)
		if quotes := (word - ones) &^ word & highs; quotes != 0 {
			i += bits.TrailingZeros64(quotes) / bitsPerByte
			if body[i-1] != '\\' {
				return i + 1
			}
			return escapedQuote(body, i)
		}
		i += stride
		window = window[stride:]
	}
	// Let the platform search long strings in bulk.
	end := bytes.IndexByte(body[i:], '"')
	if end < 0 {
		return -1
	}
	i += end
	if body[i-1] == '\\' {
		return escapedQuote(body, i)
	}
	return i + 1
}

// Back up to the start of the run, even across a word boundary. Only an
// odd number of backslashes escapes this quote. Walk any further escapes
// directly so a string full of quotes still takes just one pass.
func escapedQuote(body []byte, i int) int {
	start := i - 1
	for start > 0 && body[start-1] == '\\' {
		start--
	}
	if (i-start)%2 == 0 {
		return i + 1
	}
	for i++; i < len(body); i++ {
		switch body[i] {
		case '"':
			return i + 1
		case '\\':
			i++
		}
	}
	return -1
}

func skipGroup(body []byte, i int) int {
	depth := 1
	for ; i < len(body); i++ {
		switch body[i] {
		case '"':
			end := skipQuoted(body, i+1)
			if end < 0 {
				return -1
			}
			i = end - 1
		case '[', '{':
			depth++
		case ']', '}':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return -1
}
