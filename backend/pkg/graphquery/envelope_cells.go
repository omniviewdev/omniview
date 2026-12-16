package graphquery

import (
	"bytes"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// A provider may write rows before columns or before the graph. Keep only the kinds seen in each
// column and the two largest positions, not a second copy of the rows or a list of references.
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
	if t.lastNode >= t.listedNodes || t.lastEdge >= t.edgeCount || t.rows > 0 && len(t.kinds) != len(t.allowed) {
		return false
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
	return err
}

// A cell is null or a single tagged value. The provider may not introduce tags the hub cannot
// check. A reader of a hub document can keep a future tag as an unknown, without interpreting it.
func (t *translation) cell() (cellKinds, error) {
	if t.at() == 'n' {
		return 0, t.copyLiteral("null")
	}
	var kind cellKinds
	if t.emit {
		t.out = append(t.out, '{')
	}
	err := t.members(graphhistory.EnvelopeRoot, false, func(tag []byte) error {
		if kind != 0 || len(tag) == 0 {
			return envelopeBroken()
		}
		if t.emit {
			t.out = append(appendQuoted(t.out, tag), ':')
		}
		var readErr error
		kind, readErr = t.payload(CellTag(tag))
		return readErr
	})
	if err != nil || kind == 0 {
		return 0, envelopeBroken()
	}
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
		return kindInt, t.cellNumber(true)
	case CellFloat:
		return kindFloat, t.cellNumber(false)
	case CellBool:
		if t.at() == 'f' {
			return kindBool, t.copyLiteral("false")
		}
		return kindBool, t.copyLiteral("true")
	case CellWithheld:
		return kindWithheld, t.copyLiteral("true")
	case CellJSON:
		return kindJSON, t.copyValue()
	case CellList:
		return kindList, t.writeList(t.nestedCell)
	case CellMap:
		return kindMap, t.copyObject(t.nestedCell)
	case CellNode:
		return kindNode, t.position(&t.lastNode)
	case CellEdge:
		return kindEdge, t.position(&t.lastEdge)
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
	if err != nil || t.emit && reservedHandle(string(text)) {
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

// Integers outside the exact range of a window's number must travel as decimal text. The same
// range applies to integer literals in JSON projections, which a window also parses as numbers.
const maxSafeInteger = 1<<53 - 1

func (t *translation) cellNumber(integer bool) error {
	if t.at() != '"' {
		return t.copyNumber(integer)
	}
	q, err := t.str()
	if err != nil {
		return err
	}
	text, err := t.decoded(q)
	if err != nil || !numberText(text, integer) {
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

func (t *translation) copyNumber(integer bool) error {
	start := t.pos
	if err := t.number(); err != nil {
		return err
	}
	text := t.src[start:t.pos]
	if bytes.ContainsAny(text, ".eE") {
		if integer {
			return envelopeBroken()
		}
		if _, err := strconv.ParseFloat(string(text), 64); err != nil {
			return envelopeBroken()
		}
	} else if value, err := strconv.ParseInt(string(text), decimal, 64); err != nil || value < -maxSafeInteger || value > maxSafeInteger {
		return envelopeBroken()
	}
	if t.emit {
		t.out = append(t.out, text...)
	}
	return nil
}

func (t *translation) position(last *int) error {
	if t.at() == 'n' {
		return envelopeBroken()
	}
	start := t.pos
	position, err := t.count()
	if err != nil {
		return err
	}
	*last = max(*last, position)
	if t.emit {
		t.out = append(t.out, t.src[start:t.pos]...)
	}
	return nil
}

func (t *translation) path() error {
	nodes, edges := -1, -1
	if t.emit {
		t.out = append(t.out, '{')
	}
	err := t.members(graphhistory.EnvelopeRoot, false, func(name []byte) error {
		var last, count *int
		switch string(name) {
		case memberNodes:
			last, count = &t.lastNode, &nodes
		case memberEdges:
			last, count = &t.lastEdge, &edges
		default:
			return envelopeBroken()
		}
		if t.emit {
			if nodes >= 0 || edges >= 0 {
				t.out = append(t.out, ',')
			}
			t.out = append(appendQuoted(t.out, name), ':')
		}
		*count = 0
		return t.writeList(func() error {
			*count++
			return t.position(last)
		})
	})
	if err != nil || edges < 0 || nodes != edges+1 {
		return envelopeBroken()
	}
	if t.emit {
		t.out = append(t.out, '}')
	}
	return nil
}
