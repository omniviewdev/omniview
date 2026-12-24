package graphquery

import (
	"bytes"
	"slices"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// A provider may write rows before columns or before the graph. Keep the kinds seen in each
// column, the two largest positions, and the ends required by paths, not a second copy of the rows.
type cellKinds uint16

const (
	kindText cellKinds = 1 << iota
	kindLabel
	kindWithheld
	kindInt
	kindFloat
	kindBool
	kindTime
	kindJSON
	kindList
	kindMap
	kindNode
	kindEdge
	kindPath
)

func columnKinds(name []byte) cellKinds {
	switch string(name) {
	case graphhistory.ColumnAny:
		return ^cellKinds(0)
	case graphhistory.ColumnLabel:
		return kindLabel | kindWithheld
	case graphhistory.ColumnString:
		return kindLabel | kindText
	case graphhistory.ColumnInteger:
		return kindInt
	case graphhistory.ColumnBoolean:
		return kindBool
	case graphhistory.ColumnTimestamp:
		return kindTime
	case graphhistory.ColumnJSON:
		return kindJSON
	case graphhistory.ColumnList:
		return kindList
	case graphhistory.ColumnMap:
		return kindMap
	case graphhistory.ColumnNode:
		return kindNode
	case graphhistory.ColumnEdge:
		return kindEdge
	case graphhistory.ColumnPath:
		return kindPath
	}
	return 0
}

func (t *translation) rowsFit() bool {
	if t.lastNode >= len(t.listed) || t.lastEdge >= t.edgeCount || t.rows > 0 && len(t.kinds) != len(t.allowed) {
		return false
	}
	for edge, ends := range t.paths.hops {
		if t.edgePairs[edge] != ends {
			return false
		}
	}
	for i, kinds := range t.kinds {
		if kinds&^t.allowed[i] != 0 {
			return false
		}
	}
	return true
}

func (t *translation) row() error {
	if t.rows++; t.rows > t.call.rowBound() {
		if t.call.running {
			return runBeyondPlan()
		}
		return answerOverBounds()
	}
	column := 0
	err := t.writeList(func() error {
		kind, readErr := t.cell()
		if readErr != nil {
			return readErr
		}
		switch {
		case t.rows == 1:
			t.kinds = append(t.kinds, kind)
		case column < len(t.kinds):
			t.kinds[column] |= kind
		default:
			return envelopeBroken()
		}
		column++
		return nil
	})
	if err == nil && column != len(t.kinds) {
		return envelopeBroken()
	}
	if t.rows == 1 && err == nil && t.at() == ',' {
		// Size the temporary row buffer from a real row, not the plan alone.
		// A large first row or a loose limit must not multiply into a large allocation.
		const maxHint = 16 << 10
		width := len(t.out)
		more := min(t.call.rowBound()-1, min(maxHint, len(t.src)-t.pos)/width)
		t.out = slices.Grow(t.out, more*width)
	}
	return err
}

// A cell is null or a single tagged value. The provider may not introduce tags the hub cannot
// check. A reader of a hub document can keep a future tag as an unknown, without interpreting it.
func (t *translation) cell() (cellKinds, error) {
	if t.at() == 'n' {
		return 0, t.copyLiteral("null")
	}
	// Exactly one member: require the closing brace immediately after
	// its payload rather than maintaining a set of member names.
	if t.at() != '{' || t.enter() != nil {
		return 0, envelopeBroken()
	}
	t.pos++
	t.space()
	tag, err := t.memberName(0)
	if err != nil || len(tag) == 0 {
		return 0, envelopeBroken()
	}
	if t.emit {
		t.out = append(appendQuoted(append(t.out, '{'), tag), ':')
	}
	kind, err := t.payload(CellTag(tag))
	if err != nil || kind == 0 {
		return 0, envelopeBroken()
	}
	t.space()
	if t.at() != '}' {
		return 0, envelopeBroken()
	}
	t.pos++
	t.depth--
	if t.emit {
		t.out = append(t.out, '}')
	}
	return kind, nil
}

func (t *translation) nestedCell() error {
	_, err := t.cell()
	return err
}

func (t *translation) payload(tag CellTag) (cellKinds, error) {
	switch tag {
	case CellString, CellTime:
		return t.cellText(tag)
	case CellInt:
		return kindInt, t.cellNumber(tag)
	case CellFloat:
		return kindFloat, t.cellNumber(tag)
	case CellBool:
		if t.at() == 'f' {
			return kindBool, t.copyLiteral("false")
		}
		return kindBool, t.copyLiteral("true")
	case CellWithheld:
		return kindWithheld, t.copyLiteral("true")
	case CellJSON:
		return kindJSON, t.copyValue(true)
	case CellList:
		return kindList, t.writeList(t.nestedCell)
	case CellMap:
		return kindMap, t.copyObject(t.nestedCell)
	case CellNode:
		return kindNode, t.position(&t.lastNode, nil)
	case CellEdge:
		return kindEdge, t.position(&t.lastEdge, nil)
	case CellPath:
		return kindPath, t.path()
	}
	if !t.emit && tag != "" {
		return kindJSON, t.skip()
	}
	return 0, envelopeBroken()
}

func (t *translation) cellText(tag CellTag) (cellKinds, error) {
	q, err := t.str()
	if err != nil {
		return 0, err
	}
	text, err := t.decoded(q)
	if err != nil || t.emit && rejectsHandle(t.handles, text) {
		return 0, envelopeBroken()
	}
	if t.emit {
		t.appendString(q)
	}
	if tag == CellTime {
		if _, ok := instantMicros(text); !ok {
			return 0, envelopeBroken()
		}
		return kindTime, nil
	}
	if graphhistory.ValidLabelValue(string(text)) {
		return kindLabel, nil
	}
	return kindText, nil
}

// Tagged integers outside the safe range of a window's number must travel as decimal text.
const maxSafeInteger = 1<<53 - 1

func (t *translation) cellNumber(tag CellTag) error {
	if t.at() != '"' {
		return t.copyNumber(tag)
	}
	q, err := t.str()
	if err != nil {
		return err
	}
	text, err := t.decoded(q)
	if err != nil || !numberText(text, tag == CellInt) {
		return envelopeBroken()
	}
	if t.emit {
		t.appendString(q)
	}
	return nil
}

func numberText(text []byte, integer bool) bool {
	var scan translation
	scan.src = text
	if scan.number() != nil || scan.pos != len(text) {
		return false
	}
	if integer {
		return !bytes.ContainsAny(text, ".eE")
	}
	_, err := strconv.ParseFloat(string(text), 64)
	return err == nil
}

func (t *translation) copyNumber(tag CellTag) error {
	start := t.pos
	if err := t.number(); err != nil {
		return err
	}
	text := t.src[start:t.pos]
	switch {
	case tag == CellInt:
		if value, err := strconv.ParseInt(string(text), decimal, 64); err != nil || value < -maxSafeInteger || value > maxSafeInteger {
			return envelopeBroken()
		}
	case tag == CellFloat:
		if _, err := strconv.ParseFloat(string(text), 64); err != nil {
			return envelopeBroken()
		}
	case !roundTripsJSON(text):
		return envelopeBroken()
	}
	if t.emit {
		t.out = append(t.out, text...)
	}
	return nil
}

// Numeric facts are float64 values, even when their JSON has no decimal point. A window
// parses the number and prints its shortest round-trip decimal. Require the same decimal
// value, allowing a different exponent or trailing zeroes, but not rounding or underflow.
func roundTripsJSON(text []byte) bool {
	const (
		safeDigits = 15 // All integers this short are exactly representable.
		floatBytes = 32 // Sign, 17 digits, decimal point and a signed exponent.
		floatBits  = 64
	)
	if len(text) <= safeDigits && !bytes.ContainsAny(text, ".eE") {
		return true
	}
	value, err := strconv.ParseFloat(string(text), floatBits)
	if err != nil {
		return false
	}
	var buf [floatBytes]byte
	shortest := strconv.AppendFloat(buf[:0], value, 'e', -1, floatBits)
	return significantDigits(text) == significantDigits(shortest)
}

// Both spellings parse to the same float. If their significant digits agree, they cannot
// differ in scale: even for the smallest nonzero float, a factor of ten changes the result.
// A shortest float64 has at most 17 significant digits. Stop at the first excess digit.
func significantDigits(text []byte) uint64 {
	const tooMany = 100_000_000_000_000_000
	if i := bytes.IndexAny(text, "eE"); i >= 0 {
		text = text[:i]
	}
	var digits uint64
	for _, c := range bytes.TrimRight(text, ".0") {
		if c != '-' && c != '.' {
			digits = digits*decimal + uint64(c-'0')
			if digits >= tooMany {
				return tooMany
			}
		}
	}
	return digits
}

func (t *translation) position(last *int, path *[]int) error {
	if t.at() == 'n' {
		return envelopeBroken()
	}
	start := t.pos
	position, err := t.count()
	if err != nil {
		return err
	}
	*last = max(*last, position)
	if path != nil {
		*path = append(*path, position)
	}
	if t.emit {
		t.out = append(t.out, t.src[start:t.pos]...)
	}
	return nil
}

// A path may cross an edge in either direction. Reuse the two lists for each path and
// remember only one unordered pair per referenced edge, including paths inside lists and maps.
type pathEnds [2]int

func pathPair(a, b int) pathEnds { return pathEnds{min(a, b), max(a, b)} }

type pathChecks struct {
	nodes, edges []int
	hops         map[int]pathEnds
}

func (p *pathChecks) record() error {
	if len(p.nodes) != len(p.edges)+1 {
		return envelopeBroken()
	}
	for i, edge := range p.edges {
		ends := pathPair(p.nodes[i], p.nodes[i+1])
		if previous, ok := p.hops[edge]; ok && previous != ends {
			return envelopeBroken()
		}
		if p.hops == nil {
			p.hops = make(map[int]pathEnds)
		}
		p.hops[edge] = ends
	}
	return nil
}

func (t *translation) path() error {
	p := &t.paths
	p.nodes, p.edges = p.nodes[:0], p.edges[:0]
	var hasNodes, hasEdges bool
	if t.emit {
		t.out = append(t.out, '{')
	}
	err := t.object(func(name []byte) error {
		if t.emit {
			if hasNodes || hasEdges {
				t.out = append(t.out, ',')
			}
			t.out = append(appendQuoted(t.out, name), ':')
		}
		switch string(name) {
		case memberNodes:
			hasNodes = true
			return t.writeList(func() error { return t.position(&t.lastNode, &p.nodes) })
		case memberEdges:
			hasEdges = true
			return t.writeList(func() error { return t.position(&t.lastEdge, &p.edges) })
		default:
			return envelopeBroken()
		}
	})
	if err != nil || !hasNodes || !hasEdges {
		return envelopeBroken()
	}
	if t.emit {
		t.out = append(t.out, '}')
	}
	return p.record()
}
