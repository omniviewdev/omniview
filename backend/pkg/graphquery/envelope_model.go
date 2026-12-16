package graphquery

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The envelope of the answer to a statement, as a window and every other reader of it read it: version 3. The hub writes it (see [Hub.Statement]), and [ReadEnvelope] reads it again for
// a caller that is not a window, an agent or a check. A window reads the same document with the runtime's parser, over the same files in testdata. It holds only what the hub reads of the
// answer of the history, in the hub's own terms: resources the host names, instants as the hub writes them, relationships in the sense they read, populations that name their connection.

// ErrEnvelope means a document is not the envelope of the version that the hub writes. Its text says which rule was broken in fixed words, and holds nothing of the document.
var ErrEnvelope = errors.New("graph statement envelope: not an envelope the hub writes")

func envelopeRule(rule string) error { return fmt.Errorf("%w: %s", ErrEnvelope, rule) }

// Envelope is the answer to a statement that ran: its columns, its rows, the graph of the resources and relationships that the rows name, and how far to trust it.
type Envelope struct {
	// Version is StatementEnvelopeVersion.
	Version int `json:"version"`
	// Columns are the columns of the rows, in order.
	Columns []EnvelopeColumn `json:"columns"`
	// Rows are the rows of the answer, each with a cell for every column.
	Rows [][]Cell `json:"rows"`
	// Graph holds each state and relationship named by a row once. Different versions of a resource have distinct positions.
	Graph EnvelopeGraph `json:"graph"`
	// Meta says how far to trust the answer.
	Meta EnvelopeMeta `json:"meta"`
}

// EnvelopeColumn is a column of an answer: its name, and the type that its cells have, which is one of the history's (see [graphhistory.ColumnAny]).
type EnvelopeColumn struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// EnvelopeGraph is the resources and the relationships that the rows of an answer name, and the resources at the ends of the relationships.
type EnvelopeGraph struct {
	Nodes []EnvelopeNode `json:"nodes"`
	Edges []EnvelopeEdge `json:"edges"`
}

// EnvelopeNode is a resource of the graph of an answer. Its resource is what an action, a link or an open takes, as the resource of a neighbourhood's node is.
type EnvelopeNode struct {
	Resource Resource `json:"resource"`
	// From is the instant the state of the resource that the statement read began, and To the instant it ended, empty while it is current. FromGap and ToGap say of them what AtGap of a change says of At:
	// they are empty when the history saw the instant as it happened.
	From    Instant `json:"from"`
	To      Instant `json:"to"`
	FromGap Instant `json:"fromGap"`
	ToGap   Instant `json:"toGap"`
	// Labels are the labels of the state whose values the history holds, and WithheldLabels the keys of the labels that it carries and does not hold the value of. The second is empty, never null.
	Labels         map[string]string `json:"labels"`
	WithheldLabels []string          `json:"withheldLabels"`
	// Attributes is the recorded projection of the state, a JSON object, or null for none.
	Attributes json.RawMessage `json:"attributes"`
	// Unresolved is true when the history holds no state of the resource at the instant that was read, and the resource is in the graph only because a relationship names it.
	Unresolved bool `json:"unresolved"`
}

// EnvelopeEdge is a relationship of the graph of an answer: the edge as every read of the hub tells one, which reads from Source to Target in the sense Type has, with the gaps of its instants.
type EnvelopeEdge struct {
	Edge
	// FromGap says of From what AtGap of a change says of At, and ToGap of To: empty when the history saw the instant as it happened.
	FromGap Instant `json:"fromGap"`
	ToGap   Instant `json:"toGap"`
}

// EnvelopeMeta says how far to trust an answer, and which instant it is as of.
type EnvelopeMeta struct {
	// AsOf is the instant the answer is as of: when Live, the time of the statement.
	AsOf Instant `json:"asOf"`
	// Live is true for a statement that reads the state of every operation as it ran.
	Live bool `json:"live"`
	// Complete is true when nothing was cut and nothing was left out for want of an observation. It is never more than the rest of the meta says.
	Complete bool `json:"complete"`
	// Truncated names the bounds that cut the answer.
	Truncated []Cause `json:"truncated"`
	// Cuts says which bounds stopped which operations of the statement, and what that did.
	Cuts []EnvelopeCut `json:"cuts"`
	// LimitReached is true when the LIMIT of the statement held rows back, which is no bound of the history.
	LimitReached bool `json:"limitReached"`
	// Partial is true when the answer depends on populations that were not observed.
	Partial bool `json:"partial"`
	// Unobserved lists those populations, and UnobservedTotal says how many there are.
	Unobserved      []Population `json:"unobserved"`
	UnobservedTotal int          `json:"unobservedTotal"`
	// MaxRows is the bound on rows that the history applied, and zero when it does not say.
	MaxRows int `json:"maxRows"`
	// BoundedInstants is true when a cell of a row holds an instant that is only a bound: a cell that is a bare instant cannot carry the mark of a gap that a node and a relationship do.
	BoundedInstants bool `json:"boundedInstants"`
}

// CutEffect says what a bound did to the operation it stopped.
type CutEffect string

// The effects of a cut. They are declared together, in one block of one file.
const (
	// CutIncomplete means the operation left out what qualified, so that the answer lacks it.
	CutIncomplete CutEffect = "incomplete"
	// CutBound means the operation stopped where the statement asked it to, and more is beyond.
	CutBound CutEffect = "bound"
)

// EnvelopeCut is a bound that stopped an operation of the statement.
type EnvelopeCut struct {
	// Op names the operation, in the history's own token.
	Op     string    `json:"op"`
	Causes []Cause   `json:"causes"`
	Effect CutEffect `json:"effect"`
}

// CellTag names the type of the value that a cell holds, as the history names it. A cell that holds none is null, and has no tag.
type CellTag string

// The tags of the cells of an envelope that this version knows. They are declared together, in one block of one file.
const (
	// CellString holds a text, CellInt a whole number (a number, or a decimal text above 2^53-1) and CellFloat a number or the text of one.
	CellString CellTag = "string"
	CellInt    CellTag = "int"
	CellFloat  CellTag = "float"
	// CellBool holds true or false, and CellTime an instant as the history writes one, in UTC with six fractional digits.
	CellBool CellTag = "bool"
	CellTime CellTag = "time"
	// CellJSON holds a document, or part of one.
	CellJSON CellTag = "json"
	// CellList holds a list of cells, and CellMap a map from text to cells.
	CellList CellTag = "list"
	CellMap  CellTag = "map"
	// CellNode and CellEdge hold the position of a node or an edge in the graph, and CellPath the positions of the nodes and the edges of a path.
	CellNode CellTag = "node"
	CellEdge CellTag = "edge"
	CellPath CellTag = "path"
	// CellWithheld holds true: a label that the history records by its key alone, carried and not valued.
	CellWithheld CellTag = "withheld"
)

// Cell is one value of a row: null, which is the zero Cell, or a value that says its own type. A tag that this version does not know is kept with its value, which a reader says it cannot draw.
type Cell struct {
	// Tag is the type of the value, and empty for null.
	Tag CellTag
	// Value is what the tag holds, as the history wrote it. A node, an edge and a path hold positions in the graph.
	Value json.RawMessage
}

// MarshalJSON writes null, or an object with one member that holds the value.
func (c Cell) MarshalJSON() ([]byte, error) {
	if c.Tag == "" {
		return []byte("null"), nil
	}
	out := append(append([]byte{'{'}, appendQuoted(nil, string(c.Tag))...), ':')
	return append(append(out, c.Value...), '}'), nil
}

// UnmarshalJSON reads null, or an object with one member.
func (c *Cell) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		*c = Cell{Tag: "", Value: nil}
		return nil
	}
	var held map[string]json.RawMessage
	if err := json.Unmarshal(data, &held); err != nil || len(held) != 1 {
		return envelopeRule("a cell is null or an object with one member")
	}
	for tag, value := range held {
		*c = Cell{Tag: CellTag(tag), Value: value}
	}
	return nil
}

// Position is the position in the graph that a cell of a node or an edge holds.
func (c Cell) Position() (int, bool) {
	if c.Tag != CellNode && c.Tag != CellEdge {
		return 0, false
	}
	var position int
	if err := json.Unmarshal(c.Value, &position); err != nil || position < 0 || bytes.Equal(bytes.TrimSpace(c.Value), []byte("null")) {
		return 0, false
	}
	return position, true
}

// ReadEnvelope reads the envelope of the answer to a statement, the document that [StatementResult.Envelope] holds, and holds it to what the hub writes: the version, a cell for every column
// of every row, cells that are what their tags say and name positions that the graph has, relationships between nodes that it has, in a sense, and instants in the hub's form. It is the one reader
// of the envelope in Go, for the callers that are no window: an agent and a check read an answer by it, and a window by the runtime's parser, over the same files.
func ReadEnvelope(raw []byte) (Envelope, error) {
	var envelope Envelope
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return Envelope{}, envelopeRule("the document is not an envelope")
	}
	if envelope.Version != StatementEnvelopeVersion {
		return Envelope{}, envelopeRule("This version of Omniview can’t read the statement answer.")
	}
	// encoding/json maps null and absence to the same zero values as a valid position, flag or
	// empty instant. Check the wire shape and cells before exposing any part of the decoded answer.
	var scan translation
	scan.src, scan.depthLimit, scan.lastNode, scan.lastEdge = raw, maxEnvelopeDepth, -1, -1
	scan.space()
	if scan.document() != nil || scan.lastNode >= len(envelope.Graph.Nodes) || scan.lastEdge >= len(envelope.Graph.Edges) {
		return Envelope{}, envelopeRule("a required member, cell or graph position is invalid")
	}
	for i, ends := range scan.paths.hops {
		edge := &envelope.Graph.Edges[i]
		if ends != pathPair(edge.Source, edge.Target) {
			return Envelope{}, envelopeRule("a path edge does not join its adjacent nodes")
		}
	}
	if err := envelope.validate(); err != nil {
		return Envelope{}, err
	}
	m := &envelope.Meta
	m.Complete = statementComplete(m.Complete, m.Partial, len(m.Truncated), len(m.Cuts), m.UnobservedTotal)
	return envelope, nil
}

func (e *Envelope) validate() error {
	for _, row := range e.Rows {
		if len(row) != len(e.Columns) {
			return envelopeRule("a row has another number of cells than the envelope has columns")
		}
	}
	for i := range e.Graph.Nodes {
		if err := e.Graph.Nodes[i].validate(); err != nil {
			return err
		}
	}
	for i := range e.Graph.Edges {
		if err := e.Graph.Edges[i].validate(len(e.Graph.Nodes)); err != nil {
			return err
		}
	}
	return e.Meta.validate()
}

func validBound(at, gap Instant) bool {
	instant, atErr := graphhistory.Instant(at).Micros()
	after, gapErr := graphhistory.Instant(gap).Micros()
	return atErr == nil && gapErr == nil && gapQualifies(instant, after)
}

func (n *EnvelopeNode) validate() error {
	if n.Resource.Reference == nil || n.Resource.AddressKey == "" || n.Resource.PluginID == "" || n.Resource.Route.Connection == "" || !validBound(n.From, n.FromGap) || !validBound(n.To, n.ToGap) {
		return envelopeRule("a node is a resource that has a reference and a key, and its instants are the hub's")
	}
	address := n.Resource.Reference.Address
	if address.Provider == "" || address.Authority == "" || address.Type == "" || address.ID == "" || address.Scope == nil {
		return envelopeRule("a resource names its full address")
	}
	if !bytes.Equal(n.Attributes, []byte("null")) && (len(n.Attributes) == 0 || n.Attributes[0] != '{') {
		return envelopeRule("attributes are an object or null")
	}
	return nil
}

func (e *EnvelopeEdge) validate(nodes int) error {
	if e.Source < 0 || e.Source >= nodes || e.Target < 0 || e.Target >= nodes || e.Type == "" || !validBound(e.From, e.FromGap) || !validBound(e.To, e.ToGap) {
		return envelopeRule("a relationship has a type, ends that are nodes of the graph and instants that are the hub's")
	}
	if _, valid := edgeSense(graphhistory.Sense(e.Sense)); !valid {
		return envelopeRule("a relationship reads in the sense forward, inverse or symmetric")
	}
	if keyed := e.Origin == OriginKeys; (e.Origin != OriginStored && !keyed) || keyed != (e.Via != nil) {
		return envelopeRule("a relationship that a resource declared is stored, and one that keys made says what joined its ends")
	}
	return nil
}

// A statement's own LIMIT is not a cut. The total also counts populations omitted from the list.
func statementComplete(complete, partial bool, truncated, cuts, total int) bool {
	return complete && !partial && truncated == 0 && cuts == 0 && total == 0
}

func (m *EnvelopeMeta) validate() error {
	if _, err := graphhistory.Instant(m.AsOf).Micros(); err != nil || m.UnobservedTotal < len(m.Unobserved) || int64(m.UnobservedTotal) > maxSafeInteger || m.MaxRows < 0 || int64(m.MaxRows) > maxSafeInteger {
		return envelopeRule("the meta says an instant that is the hub's, and lists no more populations than it counts")
	}
	for _, cut := range m.Cuts {
		if cut.Effect != CutBound && cut.Effect != CutIncomplete {
			return envelopeRule("a cut names a known effect")
		}
	}
	for _, population := range m.Unobserved {
		if population.Connection == "" || population.Type == "" {
			return envelopeRule("a population that was not observed names its connection and its type")
		}
	}
	return nil
}

// required checks the fields whose zero values cannot distinguish missing members from present
// ones. Unknown optional fields are ignored, but not a second spelling of a required member.
func (t *translation) required(names ...string) error {
	found := 0
	err := t.object(0, func(key []byte) error {
		name := string(key)
		if !slices.Contains(names, name) {
			for _, known := range names {
				if strings.EqualFold(known, name) {
					return envelopeBroken()
				}
			}
			return t.skip()
		}
		found++
		if name != "attributes" && t.at() == 'n' {
			return envelopeBroken()
		}
		return t.wireMember(name)
	})
	if err != nil || found != len(names) {
		return envelopeBroken()
	}
	return nil
}

func (t *translation) document() error {
	return t.required("version", "columns", memberRows, "graph", "meta")
}

func (t *translation) wireMember(name string) error {
	switch name {
	case "columns":
		return t.list(func() error { return t.required("name", "type") })
	case memberRows:
		return t.list(func() error { return t.list(t.nestedCell) })
	case "graph":
		return t.required(memberNodes, memberEdges)
	case memberNodes:
		return t.list(func() error {
			return t.required("resource", "from", "to", "fromGap", "toGap", "labels", "withheldLabels", "attributes", "unresolved")
		})
	case memberEdges:
		return t.list(func() error {
			return t.required("source", "target", "type", "label", "sense", "origin", "from", "to", "fromGap", "toGap")
		})
	case "resource":
		return t.required("pluginID", "route", "reference", "addressKey")
	case "route":
		return t.required("connection")
	case "reference":
		return t.required("address")
	case "address":
		return t.required("provider", "authority", "type", "scope", "id")
	case "scope":
		if t.at() == '[' {
			return t.list(func() error { return t.required("dimension", "value") })
		}
	case "labels":
		return t.object(0, func([]byte) error { return t.wireString() })
	case "attributes":
		return t.copyValue(true)
	case "withheldLabels", "truncated", "causes":
		return t.list(t.wireString)
	case "meta":
		return t.required("asOf", "live", "complete", "truncated", "cuts", "limitReached", "partial", "unobserved", "unobservedTotal", "maxRows", "boundedInstants")
	case "cuts":
		return t.list(func() error { return t.required("op", "causes", "effect") })
	case "unobserved":
		return t.list(func() error { return t.required("connection", "type", "scope") })
	}
	return t.skip()
}

func (t *translation) wireString() error {
	_, err := t.str()
	return err
}
