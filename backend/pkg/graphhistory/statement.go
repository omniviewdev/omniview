package graphhistory

import (
	"encoding/json"
	"errors"
	"fmt"
)

// StatementEnvelopeVersion is the version of the statement envelope that this file describes, and the only one the host and its
// window read: [StatementResult.EnvelopeVersion] and the "version" of the envelope itself both say it. A change of a name, a tag or a
// meaning below changes it. A new optional member does not: a reader ignores a member it does not know.
const StatementEnvelopeVersion = 1

// The types of the columns of a statement envelope. A column says what its cells hold before any of them is read; a column of type
// ColumnAny holds cells of different types, and every cell of every column may be null.
const (
	// ColumnAny holds cells of different types, such as the value of an attribute.
	ColumnAny = "any"
	// ColumnNode holds nodes: cells that name a position in the nodes of the graph.
	ColumnNode = "node"
	// ColumnEdge holds relationships: cells that name a position in the edges of the graph.
	ColumnEdge = "edge"
	// ColumnPath holds paths from one node to another.
	ColumnPath = "path"
	// ColumnString holds text.
	ColumnString = "string"
	// ColumnInteger holds whole numbers.
	ColumnInteger = "integer"
	// ColumnBoolean holds true and false.
	ColumnBoolean = "boolean"
	// ColumnTimestamp holds instants.
	ColumnTimestamp = "timestamp"
	// ColumnList holds lists of cells.
	ColumnList = "list"
	// ColumnMap holds maps from text to cells.
	ColumnMap = "map"
	// ColumnJSON holds a JSON document, or a part of one.
	ColumnJSON = "json"
	// ColumnLabel holds the value of a label of a resource, or the label of a relationship: a cell of type
	// [StatementCellString] whose text is a label as the host recorded it and holds no control character (see [ValidLabelValue]),
	// the cell [StatementCellWithheld] when the resource carries the label and the history does not hold its value, or null when
	// there is no such label.
	ColumnLabel = "label"
)

// The tags of the cells of a statement envelope that the host reads. A cell is null, or a JSON object with one member whose name is
// its tag, so that a reader tells a node from a map and a time from a string. The other tags are described on [StatementResult].
const (
	// StatementCellString is a text: {"string": "web"}.
	StatementCellString = "string"
	// StatementCellWithheld is a label that the host records by its key alone: {"withheld": true}. It is the one way an answer says
	// that a label is carried and its value is not recorded. It is never a text, and no text stands for it.
	StatementCellWithheld = "withheld"
)

// ErrStatementAnswer means the answer to a statement is not what this package says an answer holds: the envelope is not the one
// this package describes, or it says something in the words of the implementation that the host does not read. It is a fault of the
// implementation and never of the request, so the host does not show it as an invalid request. Its text says which rule was broken
// in fixed words and holds nothing of the answer.
var ErrStatementAnswer = errors.New("graph history: the answer to a statement is not what the seam says")

// answerBroken returns ErrStatementAnswer with the rule that was broken.
func answerBroken(rule string) error {
	return fmt.Errorf("%w: %s", ErrStatementAnswer, rule)
}

// statementEnvelope is the part of an envelope that the host reads, and nothing it does not.
type statementEnvelope struct {
	Version int                 `json:"version"`
	Columns []statementColumn   `json:"columns"`
	Rows    [][]json.RawMessage `json:"rows"`
	Graph   struct {
		Nodes []statementNode `json:"nodes"`
		Edges []statementEdge `json:"edges"`
	} `json:"graph"`
	Meta struct {
		Unobserved []statementRef    `json:"unobserved"`
		Notices    []json.RawMessage `json:"notices"`
	} `json:"meta"`
}

type statementColumn struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// statementRef names a resource, or with no name a population, as the envelope does: the environment, the type, the scope key and the name.
type statementRef struct {
	Env   string `json:"env"`
	Kind  string `json:"kind"`
	Scope string `json:"scope"`
	Name  string `json:"name"`
}

type statementNode struct {
	Ref            statementRef      `json:"ref"`
	Labels         map[string]string `json:"labels"`
	WithheldLabels []string          `json:"withheld_labels"`
	statementTimes
}

type statementEdge struct {
	Label   string        `json:"label"`
	Inverse bool          `json:"inverse"`
	Sense   *string       `json:"sense"`
	Via     *statementVia `json:"via"`
	SrcRef  statementRef  `json:"src_ref"`
	DstRef  statementRef  `json:"dst_ref"`
	statementTimes
}

// statementVia is what joined the two ends of a relationship that keys made: the kind and the value of the key, the rule and how sure it is, and the second key of a
// rule of a pair when it made the relationship.
type statementVia struct {
	Kind     string        `json:"kind"`
	Value    string        `json:"value"`
	Rule     string        `json:"rule"`
	Strength string        `json:"strength"`
	With     *statementKey `json:"with"`
}

// statementKey is the second key that a relationship rests on: its kind and its value.
type statementKey struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// Validate refuses an answer to a statement that breaks the rules of this package, so that the host and a test of an
// implementation hold an answer to the same ones. It reads the envelope only as far as the rules need and passes nothing on; the
// window reads what is left. The rules, each of which is a translation that is the implementation's duty and the host never makes:
//
//   - The envelope is the version this package describes, in the answer and in the envelope, and every row has a cell for every
//     column, of a column type this package names.
//   - A label whose value the history records holds no control character (see [ValidLabelValue]): the value of a label of a node
//     of the graph, the label of a relationship of the graph, and the text of a cell of a column of type [ColumnLabel]. A label that
//     the history carries by its key alone is the cell [StatementCellWithheld] and a key of the node's withheld_labels, never a
//     value: a key is not both a label of a node and one of its withheld_labels.
//   - The instants of a node and of a relationship of the graph ("valid_from", "valid_to" and the gap that each may carry:
//     "valid_from_gap", "valid_to_gap") are canonical instants (see "What a statement answers" in the package documentation), a
//     gap is given only for an instant that is, and it starts at or before the instant it qualifies.
//   - The names of the members are exact. An object of the envelope names no member twice, and none of the members that the host
//     reads (see [EnvelopeObject.MisspellsMember]) in another case than this package writes it, by any folding of case, such as
//     "Graph", "VALID_TO" or an "edges" with a long s: the host decodes a name without regard to case and the window reads it
//     exactly, and what one checked would not be what the other draws.
//   - The meta holds no notice: "notices" is absent, null or empty. The words of an implementation may name what it read, and the
//     language names no environment for a window to be told of.
//
// The text of an error says which rule was broken and nothing of what the envelope holds.
func (r StatementResult) Validate() error {
	envelope, err := r.parse()
	if err != nil {
		return err
	}
	return envelope.validate()
}

// ValidateWithin is [StatementResult.Validate], and refuses besides an answer whose graph holds a resource, or names a resource at
// the end of a relationship, that the allow list does not hold, a node or a relationship end that names none, and a population
// that the answer says was not observed and the allow list does not hold. The statement was given the allow list and reads
// nothing outside it, so the host holds the answer to it as it holds the answer of every other read: it is the part of the rule
// that can be checked of an answer that the host does not build. A cell of a row that holds text, a number or a time names no
// resource, so that part of the answer rests on the implementation, which must read nothing outside the list.
func (r StatementResult) ValidateWithin(allow []Population) error {
	envelope, err := r.parse()
	if err != nil {
		return err
	}
	if err = envelope.validate(); err != nil {
		return err
	}
	return envelope.within(allow)
}

// parse reads the envelope of an answer, and refuses one that is not the version this package describes.
func (r StatementResult) parse() (*statementEnvelope, error) {
	if r.EnvelopeVersion != StatementEnvelopeVersion {
		return nil, answerBroken("the envelope is not of the version this host reads")
	}
	if err := exactEnvelope(r.Envelope); err != nil {
		return nil, err
	}
	var envelope statementEnvelope
	if err := json.Unmarshal(r.Envelope, &envelope); err != nil {
		return nil, answerBroken("the envelope is not the JSON object this package describes")
	}
	if envelope.Version != StatementEnvelopeVersion {
		return nil, answerBroken("the envelope says another version than the answer")
	}
	return &envelope, nil
}

func (e *statementEnvelope) validate() error {
	if len(e.Meta.Notices) != 0 {
		return answerBroken("the meta holds a notice, and it holds none")
	}
	if err := e.validateGraph(); err != nil {
		return err
	}
	return e.validateRows()
}

// within refuses a graph that holds a resource the allow list does not, and a population that is not observed and is not in the list. The list is laid out once, so that
// an answer of thousands of references is held to a list of a thousand populations in one lookup for each.
func (e *statementEnvelope) within(allow []Population) error {
	held := NewAllowSet(allow)
	for _, node := range e.Graph.Nodes {
		if !allowHolds(held, node.Ref) {
			return answerBroken("a node of the graph is a resource that the allow list does not hold")
		}
	}
	for _, edge := range e.Graph.Edges {
		if !allowHolds(held, edge.SrcRef) || !allowHolds(held, edge.DstRef) {
			return answerBroken("a relationship of the graph has an end that the allow list does not hold")
		}
	}
	for _, population := range e.Meta.Unobserved {
		if !held.Within(Environment(population.Env), Unit{Type: population.Kind, Scope: population.Scope}) {
			return answerBroken("a population that is not observed is one that the allow list does not hold")
		}
	}
	return nil
}

// allowHolds reports whether a population of the list holds the resource a reference names. A reference that names none holds nothing.
func allowHolds(held AllowSet, ref statementRef) bool {
	if ref.Env == "" || ref.Kind == "" || ref.Name == "" {
		return false
	}
	return held.Within(Environment(ref.Env), Unit{Type: ref.Kind, Scope: ref.Scope})
}

// validateGraph refuses a node or a relationship of the graph that holds what the history does not.
func (e *statementEnvelope) validateGraph() error {
	for _, node := range e.Graph.Nodes {
		if err := node.validate(); err != nil {
			return err
		}
		if err := node.validateTimes(); err != nil {
			return err
		}
	}
	for _, edge := range e.Graph.Edges {
		if !ValidLabelValue(edge.Label) {
			return answerBroken("the label of a relationship holds a control character or is not text the history holds")
		}
		if err := edge.validateSense(); err != nil {
			return err
		}
		if err := edge.validateTimes(); err != nil {
			return err
		}
	}
	return nil
}

// validateSense refuses a relationship whose sense is none of the three, one whose "inverse" does not say what its sense does, and one that says what joined its
// ends and names no kind, value or rule that the history can hold, or a strength that is none.
func (e statementEdge) validateSense() error {
	if e.Sense != nil && (!Sense(*e.Sense).Valid() || e.Inverse != (Sense(*e.Sense) == SenseInverse)) {
		return answerBroken("the sense of a relationship is forward, inverse or symmetric, and its inverse is true exactly when its sense is inverse")
	}
	if e.Via == nil {
		return nil
	}
	if e.Via.Kind == "" || e.Via.Value == "" || e.Via.Rule == "" || !ValidText(e.Via.Kind) || !ValidText(e.Via.Rule) || !KeyStrength(e.Via.Strength).Valid() {
		return answerBroken("what joined the ends of a relationship that keys made is a kind, a value, a rule and a strength")
	}
	if with := e.Via.With; with != nil && (with.Kind == "" || with.Value == "" || !ValidText(with.Kind)) {
		return answerBroken("the second key of a relationship that a pair of keys made is a kind and a value")
	}
	return nil
}

// validateRows refuses a column of a type this package does not name, a row that does not fit the columns, and a cell of a column of
// labels that is not what a label may be.
func (e *statementEnvelope) validateRows() error {
	labels := make([]bool, len(e.Columns))
	for i, column := range e.Columns {
		if !statementColumnType(column.Type) {
			return answerBroken("a column has a type this package does not name")
		}
		labels[i] = column.Type == ColumnLabel
	}
	for _, row := range e.Rows {
		if len(row) != len(e.Columns) {
			return answerBroken("a row has another number of cells than the answer has columns")
		}
		for i, cell := range row {
			if !labels[i] {
				continue
			}
			if err := validLabelCell(cell); err != nil {
				return err
			}
		}
	}
	return nil
}

// validate refuses a node whose labels say what the history does not hold.
func (n statementNode) validate() error {
	for _, value := range n.Labels {
		if !ValidLabelValue(value) {
			return answerBroken("the value of a label holds a control character or is not text the history holds")
		}
	}
	for i, key := range n.WithheldLabels {
		if _, recorded := n.Labels[key]; recorded {
			return answerBroken("a label is both recorded and recorded by name only")
		}
		for _, earlier := range n.WithheldLabels[:i] {
			if earlier == key {
				return answerBroken("a label is recorded by name only twice")
			}
		}
	}
	return nil
}

// validLabelCell refuses a cell of a column of labels that is not null, the cell of a label recorded by name only, or a text a
// label may be.
func validLabelCell(cell json.RawMessage) error {
	var tagged map[string]json.RawMessage
	if err := json.Unmarshal(cell, &tagged); err != nil {
		return answerBroken("a cell of labels is neither null nor an object with one member")
	}
	if tagged == nil {
		return nil
	}
	if len(tagged) != 1 {
		return answerBroken("a cell of labels is neither null nor an object with one member")
	}
	if withheld, ok := tagged[StatementCellWithheld]; ok {
		if string(withheld) != "true" {
			return answerBroken("a label recorded by name only is the cell withheld, true")
		}
		return nil
	}
	text, ok := tagged[StatementCellString]
	if !ok {
		return answerBroken("a cell of labels is a text or a label recorded by name only")
	}
	var value string
	if err := json.Unmarshal(text, &value); err != nil || !ValidLabelValue(value) {
		return answerBroken("the value of a label holds a control character or is not text the history holds")
	}
	return nil
}

// statementColumnType reports whether the text names a column type of this package.
func statementColumnType(text string) bool {
	switch text {
	case ColumnAny, ColumnNode, ColumnEdge, ColumnPath, ColumnString, ColumnInteger, ColumnBoolean, ColumnTimestamp, ColumnList, ColumnMap, ColumnJSON, ColumnLabel:
		return true
	}
	return false
}
