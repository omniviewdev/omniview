package graphextract

import (
	"bytes"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/omniviewdev/plugin-sdk/pkg/link"
)

// A pathSet is immutable. Each distinct path has one slot, even if several
// rules, scopes and keys ask for it. The trie is shared by all members.
type pathSet struct {
	root    pathNode
	paths   []string
	flatten []int
	depth   int
	scratch int
}

type pathNode struct {
	children []pathStep
	leaves   []int
	// below includes the leaves of every child. A # opens a projection
	// for each of these slots, even when the array or the result is empty.
	below []int
	// For #, gjson looks up the remaining path on each item's raw JSON.
	// Keep that path for the unusual case of brackets inside quoted items.
	projections []pathSuffix
	// suffixes are gjson expressions, not field names (queries, modifiers,
	// etc.). Evaluate them on the selected value, never on its ancestors.
	suffixes []pathSuffix
	// Equality filters read the tested field and the returned field in the
	// same pass, including when the returned field appears first.
	filter *pathNode
	tests  []pathTest
}

type pathStep struct {
	name  string
	index int
	node  *pathNode
}

type pathSuffix struct {
	slot int
	expr string
}

type pathTest struct {
	slot  int
	key   int
	value int
	want  string
}

const (
	objectOnly = -1
	eachItem   = -2
	countItems = -3
)

// Compile groups the edge, scope and key paths of a type for [Reader.Scan].
// Call it after setting Rules and before sharing the reader.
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
	}
	r.paths = &paths
}

func (p *pathSet) add(path string) {
	for _, held := range p.paths {
		if held == path {
			return
		}
	}
	slot := len(p.paths)
	p.paths = append(p.paths, path)
	node := &p.root
	rest, flatten := flattenPath(path)
	if flatten {
		p.flatten = append(p.flatten, slot)
	}
	projecting := false
	for depth := 1; ; depth++ {
		p.depth = max(p.depth, depth)
		node.below = append(node.below, slot)
		part, tail, ok := pathPart(rest)
		if !ok || !projecting && part == "#" && !simplePath(tail) {
			if !p.filter(node, rest, slot) {
				node.suffixes = append(node.suffixes, pathSuffix{slot: slot, expr: rest})
			}
			return
		}
		node = node.child(part, tail == "")
		if part == "#" && tail != "" {
			projecting = true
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

func flattenPath(path string) (string, bool) {
	prefix, found := strings.CutSuffix(path, "|@flatten")
	if !found {
		return path, false
	}
	// A backslash can quote the pipe as part of a field name.
	for i := len(prefix) - 1; i >= 0 && prefix[i] == '\\'; i-- {
		found = !found
	}
	if !found {
		return path, false
	}
	return prefix, true
}

func simplePath(path string) bool {
	for path != "" {
		_, rest, ok := pathPart(path)
		if !ok {
			return false
		}
		path = rest
	}
	return true
}

// filter recognizes the single equality queries used for ownership, such as
// ownerReferences.#(kind=="ReplicaSet").name. Other query syntax stays with
// gjson. In an object the query segment itself is a literal field name.
func (p *pathSet) filter(node *pathNode, path string, slot int) bool {
	expr, field, ok := strings.Cut(path, `").`)
	if !ok || !strings.HasPrefix(expr, "#(") {
		return false
	}
	key, want, ok := strings.Cut(expr[2:], `=="`)
	if !ok || key == "" || field == "" || strings.HasPrefix(want, "~") ||
		strings.ContainsAny(key+field, `.\|@![]{}*?#()="<>' `) || strings.ContainsAny(want, `\".`) {
		return false
	}
	if node.filter == nil {
		node.filter = new(pathNode)
	}
	test := pathTest{slot: slot, key: p.operand(node.filter, key), value: p.operand(node.filter, field), want: want}
	node.tests = append(node.tests, test)
	literal := node.child(expr+`")`, false).child(field, true)
	literal.leaves = append(literal.leaves, slot)
	return true
}

// Negative leaf IDs denote per-item scratch slots, shared by filters
// asking for the same operand. They are not document results.
func (p *pathSet) operand(node *pathNode, name string) int {
	child := node.child(name, true)
	if len(child.leaves) == 0 {
		p.scratch++
		child.leaves = append(child.leaves, -p.scratch)
	}
	return -child.leaves[0] - 1
}

func pathPart(path string) (string, string, bool) {
	for i := 0; i < len(path); i++ {
		switch path[i] {
		case '\\':
			i++
			if i == len(path) {
				return "", "", false
			}
		case '.':
			return path[:i], path[i+1:], i > 0 && i+1 < len(path)
		case '*', '?', '|', '@', '!', '[', '{', '(':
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
			return step.node
		}
	}
	child := new(pathNode)
	n.children = append(n.children, pathStep{name: part, index: index, node: child})
	return child
}

// Doc holds the results for one member. A walk can reuse it across members.
// It is not safe for concurrent use. Results returned by Get own their text
// and remain valid after the walk releases or overwrites the body.
type Doc struct {
	body     []byte
	paths    *pathSet
	slots    []docSlot
	stack    []*pathNode
	tests    []docItem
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
	var empty gjson.Result
	for i := range d.slots {
		slot := &d.slots[i]
		slot.result = empty
		slot.at, slot.end, slot.depth, slot.flatten = 0, 0, 0, false
		slot.items = keepScratch(slot.items)
	}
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

// Scan fills doc from body in one traversal of the paths set by [Reader.Compile].
// The body must stay unchanged while reading the document.
func (r Reader) Scan(doc *Doc, body []byte) {
	if r.paths == nil && len(r.Rules) != 0 {
		r.Compile(nil)
	}
	doc.scan(body, r.paths)
}

func (d *Doc) scan(body []byte, paths *pathSet) {
	if d.paths != nil || len(d.extras) > 0 {
		d.Clear()
	}
	d.body, d.paths = body, paths
	if paths == nil || len(paths.paths) == 0 {
		return
	}
	d.left = len(paths.paths)
	if cap(d.slots) < d.left {
		d.slots = make([]docSlot, d.left)
	} else {
		d.slots = d.slots[:d.left]
	}
	if len(body) == 0 {
		return
	}
	for _, id := range paths.flatten {
		d.slots[id].flatten = true
	}
	if cap(d.tests) < paths.scratch {
		d.tests = make([]docItem, paths.scratch)
	} else {
		d.tests = d.tests[:paths.scratch]
		clear(d.tests)
	}
	if cap(d.stack) <= paths.depth {
		d.stack = make([]*pathNode, 1, paths.depth+1)
	}
	d.stack = d.stack[:1]
	d.stack[0] = &paths.root
	start := space(body, 0)
	if start == len(body) || body[start] != '{' && body[start] != '[' || d.walk(start, 0) < 0 {
		// Ingest supplies JSON. For malformed or scalar input preserve the
		// best-effort behavior of ad hoc gjson lookups.
		d.Clear()
		d.body = body
	}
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
	if d.paths != nil {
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
func (d *Doc) walk(start, base int) int {
	nodes := d.stack[base:]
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
		for _, suffix := range node.suffixes {
			d.expression(suffix, start, end)
		}
	}
	return end
}

func (d *Doc) object(i int, nodes []*pathNode) int {
	body := d.body
	for i = space(body, i); i < len(body); i = space(body, i) {
		if body[i] == '}' {
			return i + 1
		}
		if body[i] != '"' {
			return -1
		}
		end := skipQuoted(body, i+1)
		if end < 0 {
			return -1
		}
		base := len(d.stack)
		d.match(nodes, body[i:end])
		i = space(body, end)
		if i >= len(body) || body[i] != ':' {
			return -1
		}
		matched := base != len(d.stack)
		i = d.next(space(body, i+1), base)
		if i < 0 || d.left == 0 {
			return i
		}
		if matched && len(nodes) == 1 && d.complete(nodes[0]) {
			return skipGroup(body, i)
		}
		i = commaEnd(body, i)
	}
	return -1
}

func (d *Doc) match(nodes []*pathNode, raw []byte) {
	key := raw[1 : len(raw)-1]
	if bytes.IndexByte(key, '\\') >= 0 {
		key = []byte(gjson.Parse(string(raw)).Str)
	}
	for _, node := range nodes {
		for _, step := range node.children {
			if step.name == string(key) {
				d.stack = append(d.stack, step.node)
			}
		}
	}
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
	end := d.walk(start, base)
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
		d.matchIndex(nodes, index, body[i] == '{')
		i = d.arrayItem(nodes, i, base)
		if i < 0 || d.left == 0 {
			return i
		}
		d.project(nodes, start, 0)
		i = space(body, commaEnd(body, i))
	}
	return -1
}

func (d *Doc) finishArray(nodes []*pathNode, start, count int) {
	for _, node := range nodes {
		for _, step := range node.children {
			switch step.index {
			case eachItem:
				d.group(step.node, start, closeArray)
			case countItems:
				for _, id := range step.node.leaves {
					var result gjson.Result
					result.Type, result.Num, result.Raw = gjson.Number, float64(count), strconv.Itoa(count)
					if d.slots[id].depth != 0 {
						result.Index = start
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
	if len(d.tests) != 0 {
		d.selectItem(nodes, start)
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
			for _, path := range step.node.projections {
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

func (d *Doc) matchIndex(nodes []*pathNode, index int, object bool) {
	for _, node := range nodes {
		if node.filter != nil && object {
			d.stack = append(d.stack, node.filter)
		}
		for _, step := range node.children {
			if step.index == eachItem || step.index == index {
				d.stack = append(d.stack, step.node)
			}
		}
	}
}

func (d *Doc) selectItem(nodes []*pathNode, start int) {
	for _, node := range nodes {
		for _, test := range node.tests {
			key, value := d.tests[test.key], d.tests[test.value]
			if d.slots[test.slot].at != 0 || key.end == 0 || !test.matches(d.body[key.start:key.end]) {
				continue
			}
			// A first match with a missing field is still the first match.
			if value.end == 0 {
				d.slots[test.slot].at = start + 1
				d.left--
			} else {
				d.capture(test.slot, value.start, value.end)
			}
		}
		for _, test := range node.tests {
			d.tests[test.key].end, d.tests[test.value].end = 0, 0
		}
	}
}

func (t *pathTest) matches(raw []byte) bool {
	switch raw[0] {
	case '"':
		if bytes.IndexByte(raw, '\\') < 0 {
			return string(raw[1:len(raw)-1]) == t.want
		}
		return gjson.Parse(string(raw)).Str == t.want
	case 't', 'f':
		return string(raw) == t.want
	case 'n', '[', '{':
		return false
	}
	value, _ := strconv.ParseFloat(string(raw), 64)
	number, _ := strconv.ParseFloat(t.want, 64)
	return value == number
}

// project opens or closes one level of each # result, or starts the next
// item. Only matches inside this array may be reset for its next item.
func (d *Doc) project(nodes []*pathNode, start, event int) {
	for _, node := range nodes {
		for _, step := range node.children {
			if step.index == eachItem {
				d.group(step.node, start, event)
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
		if event == 0 {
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
	if id < 0 {
		item := &d.tests[-id-1]
		if item.end == 0 {
			item.start, item.end = start, end
		}
		return
	}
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

func (d *Doc) expression(suffix pathSuffix, start, end int) {
	slot := &d.slots[suffix.slot]
	if slot.at != 0 {
		return
	}
	value := gjson.GetBytes(d.body[start:end], suffix.expr)
	if !value.Exists() {
		return
	}
	if value.Indexes == nil && value.Index != 0 {
		value.Index += start
	} else {
		for i := range value.Indexes {
			value.Indexes[i] += start
		}
	}
	slot.result, slot.at = value, start+1
	d.left--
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
	end := bytes.IndexByte(body[i:], '"')
	if end < 0 {
		return -1
	}
	if body[i+end-1] != '\\' {
		return i + end + 1
	}
	for ; i < len(body); i++ {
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
