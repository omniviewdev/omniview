package graphtools

import (
	"bytes"
	"context"
	"encoding/json"
	"iter"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

const (
	// listRows is the name an answer gives the rows that it left out.
	listRows = "rows"
	// statementNote is what an answer that was cut to fit a reply says to do about it.
	statementNote = "The answer was cut to fit a reply. Add a LIMIT to the statement, or return fewer columns, to read the rest."
	// overBudgetWords is what an agent is told of a statement whose plan costs more than its budget allows. It says no number: the plan has them.
	overBudgetWords = "The statement costs more than this caller may run. Set explain to true to read its plan and its cost beside your budget."
)

func statementSpec() spec {
	const kibibyte = 1 << 10
	budget := graphquery.GuestStatementBudget()
	return spec{
		verb:  "statement",
		label: "Run a read-only graph statement",
		description: "Run a bounded, read-only graph statement over the connections you may read; its cost is checked before it runs. " +
			"Send one statement with no comments. Procedures, writes, PROFILE and inline EXPLAIN are not allowed. " +
			"Put property and variable names that match refused keywords in backticks. Rename parameters that match them. " +
			"Set explain to true to read the plan and its cost beside your budget without running the statement. " +
			"A statement whose plan may cost more than your budget is refused before it runs. Your budget is at most " + strconv.Itoa(budget.Rounds) + " rounds, " + strconv.Itoa(budget.Operations) +
			" reads of the history, " + strconv.Itoa(budget.Anchors) + " starting resources and " + strconv.Itoa(budget.Rows) + " rows. Name the resource that a statement starts from, and add a LIMIT, to make it cheaper. " +
			"An answer has columns, rows of typed cells, the resources and relationships that the rows name, what the plan costs, your budget, and how far to trust it. A cell that names a resource or a relationship is a position in nodes or in edges. " +
			"It follows only declared relationships, never links made from keys. Credential-like values are withheld. Column filtering is best-effort: it checks the returned name, which an alias can change.",
		operation: graphquery.OperationStatement,
		params: closed(map[string]sdkaction.SchemaProperty{
			"text": name("The statement, at most " + strconv.Itoa(graphquery.MaxStatementBytes/kibibyte) + " KiB. It reads the recorded history and writes nothing. A name that holds other characters than letters, digits and underscores is written in backticks."),
			"params": property(sdkaction.SchemaObject, "The named parameters of the statement, written $name in its text, as a JSON object of at most "+strconv.Itoa(graphquery.MaxStatementParamsBytes/kibibyte)+
				" KiB. Omit when it takes none."),
			"at":      instantSchema("The instant to read. Omit for now. The text of the statement is never edited to apply it."),
			"explain": flag("Answer with the plan of the statement and its cost beside your budget, and read nothing of the history. Use it to see what a statement may cost before it runs."),
			argConnections: connectionsSchema("The connections to read. Omit for every connection the session may read. The first is the one the call is about: a session that may not read it is refused. " +
				"A later one that the session may not read is left out, and the answer says so."),
		}, "text"),
		follows: false,
		prepare: prepareStatement,
	}
}

// statementArgs are the arguments of the tool.
type statementArgs struct {
	Text        string          `json:"text"`
	Params      json.RawMessage `json:"params"`
	At          string          `json:"at"`
	Explain     bool            `json:"explain"`
	Connections connections     `json:"connections"`
}

func prepareStatement(arguments json.RawMessage) (prepared, error) {
	var args statementArgs
	if err := decode(arguments, &args); err != nil {
		return prepared{}, err
	}
	if err := args.Connections.check(false); err != nil {
		return prepared{}, err
	}
	const kibibyte = 1 << 10
	if args.Text == "" || len(args.Text) > graphquery.MaxStatementBytes {
		return prepared{}, invalid("A statement is text of at most " + strconv.Itoa(graphquery.MaxStatementBytes/kibibyte) + " KiB.")
	}
	if !agentStatement(args.Text) {
		return prepared{}, invalid("Send one read-only statement without procedures, PROFILE or inline EXPLAIN.")
	}
	if len(args.Params) > graphquery.MaxStatementParamsBytes || len(args.Params) > 0 && !bytes.HasPrefix(bytes.TrimSpace(args.Params), []byte("{")) {
		return prepared{}, invalid("The parameters of a statement are a JSON object of at most " + strconv.Itoa(graphquery.MaxStatementParamsBytes/kibibyte) + " KiB.")
	}
	at, err := instantOf(args.At)
	if err != nil {
		return prepared{}, err
	}
	target, options := args.Connections.hub()
	// The request is built member by member. The budget is the hub's to choose for the kind of caller, and the request asks for no link that keys make: the mode is off, which the hub would give an agent
	// whatever it said, since only the host and the person's own window follow links. A guest names the rows it wants, and the most it may run is the rows of its budget: a statement that asks for fewer
	// says so with a LIMIT.
	request := graphquery.StatementRequest{
		Target: target, Text: args.Text, Params: args.Params, At: at, Explain: args.Explain, MaxRows: graphquery.GuestStatementRows, Links: graphquery.LinksOff,
	}
	return prepared{
		targets:   args.Connections.admissions(),
		following: false,
		read: func(r *reading) (result, error) {
			out, readErr := r.hub.Statement(r.ctx, r.principal, request, options...)
			if graphquery.OverBudget(readErr) {
				return nil, refused("RESOURCE_LIMIT", overBudgetWords)
			}
			if readErr != nil {
				return nil, readErr
			}
			return statementOf(r.ctx, r.m, &out)
		},
	}, nil
}

// statementCost is what the plan of a statement may cost, or what a budget allows, in the four numbers that a budget bounds.
type statementCost struct {
	Rounds     int `json:"rounds"`
	Operations int `json:"operations"`
	Anchors    int `json:"anchors"`
	Rows       int `json:"rows"`
}

// statementColumn is a column of the rows of an answer. A column whose name is that of a credential is withheld: none of its cells is told.
type statementColumn struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Withheld bool   `json:"withheld,omitempty"`
}

// statementNode is a resource that the rows of an answer name. It is what the rows name and nothing of what the resource holds: a statement returns the values it wants as cells.
type statementNode struct {
	resource
	// Unresolved says that nothing is recorded of the resource at the instant, and that it is here because a relationship names it.
	Unresolved bool `json:"unresolved,omitempty"`
}

// statementDiagnostic says what is wrong with a statement that was refused, and where. The place counts from one.
type statementDiagnostic struct {
	Message   string `json:"message"`
	Code      string `json:"code,omitempty"`
	Line      int    `json:"line,omitempty"`
	Column    int    `json:"column,omitempty"`
	EndLine   int    `json:"end_line,omitempty"`
	EndColumn int    `json:"end_column,omitempty"`
}

// statementResult is the answer of the tool: the rows of a statement that ran, or the plan of one that was explained, or the diagnostic of one that was refused, with what the plan costs and the
// budget of the caller on each.
type statementResult struct {
	Diagnostic *statementDiagnostic `json:"diagnostic,omitempty"`
	Columns    []statementColumn    `json:"columns"`
	// Rows have a cell for each column. A cell is null, or has one member whose name is its type: string, int, float, bool, time, json, list, map, node, edge, path or withheld.
	Rows  [][]graphquery.Cell `json:"rows"`
	Nodes []statementNode     `json:"nodes"`
	Edges []edge              `json:"edges"`
	Cost  statementCost       `json:"cost"`
	// Budget is the most that the plan of a statement may cost the caller. It is always a limit.
	Budget statementCost `json:"budget"`
	AsOf   string        `json:"as_of,omitempty"`
	// Complete is false when a bound cut the answer, when a population it depends on was not observed, or when something was withheld. It is not there for a statement that was refused.
	Complete        *bool   `json:"complete,omitempty"`
	LimitReached    bool    `json:"limit_reached,omitempty"`
	BoundedInstants bool    `json:"bounded_instants,omitempty"`
	Omitted         omitted `json:"omitted,omitempty"`
	page
	ends []statementPrefix
}

// Each row names a prefix of the nodes and edges. A reply cut can keep that prefix without renumbering cells.
type statementPrefix struct {
	nodes, edges, bytes int
}

// outcome is what the audit records of the call. A statement that the language refused read nothing, and answers with a diagnostic all the same.
func (r *statementResult) outcome() sdkaction.Outcome {
	if r.Diagnostic != nil {
		return sdkaction.OutcomeFailed
	}
	return sdkaction.OutcomeSucceeded
}

// broken is the answer to a history that gave the hub something it cannot read, which the hub did not catch: no more is said than the class.
func broken() error { return refused("INTERNAL", apperror.ResourceSentence("INTERNAL")) }

func costOf(cost graphquery.StatementCost) statementCost {
	return statementCost{Rounds: cost.Rounds, Operations: cost.Operations, Anchors: cost.Anchors, Rows: cost.Rows}
}

func statementOf(ctx context.Context, m *mapper, out *graphquery.StatementResult) (result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// An agent runs under a budget that is a limit in every number. A budget that is not one is never shown as if it were, and no answer of a run under it is passed on.
	if out.Budget.Unbounded {
		return nil, broken()
	}
	var unknown page
	answer := &statementResult{
		Diagnostic: nil, Columns: []statementColumn{}, Rows: [][]graphquery.Cell{}, Nodes: []statementNode{}, Edges: []edge{}, Cost: costOf(out.Cost),
		Budget: statementCost{Rounds: out.Budget.Rounds, Operations: out.Budget.Operations, Anchors: out.Budget.Anchors, Rows: out.Budget.Rows},
		AsOf:   "", Complete: nil, LimitReached: false, BoundedInstants: false, Omitted: nil, page: unknown, ends: nil,
	}
	var trust graphquery.Page
	trust.Coverage.Skipped, trust.Settled = out.Skipped, out.Settled
	if d := out.Diagnostic; d != nil {
		answer.Diagnostic = &statementDiagnostic{Message: m.text(d.Message), Code: m.text(d.Code), Line: d.Line, Column: d.Column, EndLine: d.EndLine, EndColumn: d.EndColumn}
		answer.page = m.page(trust)
		return answer, nil
	}
	envelope, err := graphquery.ReadEnvelope(out.Envelope)
	if err != nil {
		return nil, broken()
	}
	if err = answer.mapRows(ctx, m, &envelope); err != nil {
		return nil, err
	}
	meta := &envelope.Meta
	if answer.Nodes == nil {
		answer.Nodes = []statementNode{}
	}
	if answer.Edges == nil {
		answer.Edges = []edge{}
	}
	trust.Coverage.Partial, trust.Coverage.Unobserved, trust.Coverage.UnobservedTotal = meta.Partial, meta.Unobserved, meta.UnobservedTotal
	trust.Truncation = graphquery.Truncation{Truncated: len(meta.Truncated) > 0, Causes: meta.Truncated}
	answer.page = m.page(trust)
	// Coverage can itself contain text the mapper withheld.
	complete := meta.Complete && !m.withheld
	answer.AsOf, answer.Complete, answer.LimitReached, answer.BoundedInstants = rfc3339(meta.AsOf), &complete, meta.LimitReached, meta.BoundedInstants
	return answer, ctx.Err()
}

func (r *statementResult) mapRows(ctx context.Context, m *mapper, envelope *graphquery.Envelope) error {
	cells := &statementCells{
		m: m, graph: &envelope.Graph, nodes: make([]slot, len(envelope.Graph.Nodes)), edges: make([]slot, len(envelope.Graph.Edges)), named: make([]resource, len(envelope.Graph.Nodes)),
		shownNodes: nil, shownEdges: nil,
	}
	for i := range cells.nodes {
		cells.nodes[i].at = -1
	}
	for i := range cells.edges {
		cells.edges[i].at = -1
	}
	r.Columns = make([]statementColumn, len(envelope.Columns))
	for i := range envelope.Columns {
		if err := ctx.Err(); err != nil {
			return err
		}
		column := &envelope.Columns[i]
		name, safe := filteredText(column.Name, true)
		if !safe {
			// A sensitive key such as p.attrs.token can still be a safe display name.
			name = m.text(visibleKey(column.Name))
			m.withheld = true
		}
		r.Columns[i] = statementColumn{Name: name, Type: m.text(column.Type), Withheld: !safe}
	}
	r.Rows = envelope.Rows
	r.ends = make([]statementPrefix, len(r.Rows))
	for i, row := range r.Rows {
		for j := range row {
			if err := ctx.Err(); err != nil {
				return err
			}
			if r.Columns[j].Withheld {
				row[j] = withheldCell()
			} else {
				row[j] = cells.cell(ctx, row[j])
			}
		}
		r.ends[i].nodes, r.ends[i].edges = len(cells.shownNodes), len(cells.shownEdges)
	}
	r.Nodes, r.Edges = cells.shownNodes, cells.shownEdges
	return ctx.Err()
}

// measure charges each row and its newly named resources once. The cells already contain compact JSON.
// Stop at the first prefix that could not fit even without the rest of the answer.
func (r *statementResult) measure(ctx context.Context, budget int) bool {
	used, nodes, edges := 0, 0, 0
	for i, row := range r.Rows {
		end := &r.ends[i]
		used += statementRowBytes(ctx, row, budget-used)
		for ; nodes < end.nodes && used <= budget && ctx.Err() == nil; nodes++ {
			used += sizeOf(&r.Nodes[nodes])
		}
		for ; edges < end.edges && used <= budget && ctx.Err() == nil; edges++ {
			used += sizeOf(&r.Edges[edges])
		}
		end.bytes = used
		if used > budget || ctx.Err() != nil {
			return false
		}
	}
	return true
}

func statementRowBytes(ctx context.Context, row []graphquery.Cell, budget int) int {
	used := copies * len("[],")
	for j, cell := range row {
		if ctx.Err() != nil || used > budget {
			break
		}
		if j > 0 {
			used += copies * len(",")
		}
		if cell.Tag == "" {
			used += copies * len("null")
		} else {
			// The key is quoted in the structured copy, and its quotes are escaped in the text copy.
			used += copies*(len(`{"":}`)+len(cell.Tag)) + len(`""`) + agentout.BodyCost(cell.Value)
		}
	}
	return used
}

// cut keeps the first rows that fit, whole, with the nodes and the edges that they name, and says how many it left out of each.
func (r *statementResult) cut(budget int) {
	if len(r.Rows) == 0 {
		return
	}
	rows, nodes, edges := r.Rows, r.Nodes, r.Edges
	r.Rows, r.Nodes, r.Edges = rows[:0], nodes[:0], edges[:0]
	*r.Complete = false
	r.Omitted = omission(statementNote, map[string]int{listRows: len(rows), listNodes: len(nodes), listEdges: len(edges)})
	avail := room(budget, r)
	var kept statementPrefix
	count := 0
	for i, end := range r.ends {
		if end.bytes > avail {
			break
		}
		count, kept = i+1, end
	}
	r.Rows, r.Nodes, r.Edges = rows[:count], nodes[:kept.nodes], edges[:kept.edges]
	r.Omitted = omission(statementNote, map[string]int{listRows: len(rows) - count, listNodes: len(nodes) - kept.nodes, listEdges: len(edges) - kept.edges})
}

// withheldCell is the cell of a value that is not told.
func withheldCell() graphquery.Cell {
	return graphquery.Cell{Tag: graphquery.CellWithheld, Value: json.RawMessage("true")}
}

// decimal is the base that a position is written in.
const decimal = 10

// positionOf is the position of a node or an edge as a cell holds it.
func positionOf(at int) json.RawMessage { return strconv.AppendInt(nil, int64(at), decimal) }

// slotState says whether a node or an edge of the envelope is shown.
type slotState uint8

const (
	slotUnknown slotState = iota
	slotShown
	slotLeftOut
)

// slot is what is known of a node or an edge of the envelope: whether it is shown, and the position it has in the answer once a row names it.
type slot struct {
	state slotState
	at    int
}

// statementCells makes the cells of the rows of an answer safe for an agent, and numbers the nodes and the edges that the rows name in the order that they name them. So the rows that an answer
// keeps, which are the first ones, name the first nodes and the first edges of its lists, and a cut needs no number made again.
type statementCells struct {
	m          *mapper
	graph      *graphquery.EnvelopeGraph
	nodes      []slot
	edges      []slot
	named      []resource
	shownNodes []statementNode
	shownEdges []edge
}

func (s *statementCells) cell(ctx context.Context, c graphquery.Cell) graphquery.Cell {
	switch c.Tag {
	case "", graphquery.CellInt, graphquery.CellFloat, graphquery.CellBool, graphquery.CellTime:
		// The hub read these as what their tags say: a number, a flag, an instant of its own form, or null. None of them can hold text.
		return c
	case graphquery.CellString:
		var text string
		if json.Unmarshal(c.Value, &text) != nil {
			return s.leftOut()
		}
		if shown := s.m.text(text); shown != text {
			encoded, _ := json.Marshal(shown)
			return graphquery.Cell{Tag: c.Tag, Value: encoded}
		}
		return c
	case graphquery.CellWithheld:
		s.m.withheld = true
		return c
	case graphquery.CellJSON, graphquery.CellList, graphquery.CellMap, graphquery.CellPath:
		return s.compound(ctx, c)
	case graphquery.CellNode:
		if position, ok := c.Position(); ok {
			if at, shown := s.placeNode(position); shown {
				return graphquery.Cell{Tag: c.Tag, Value: positionOf(at)}
			}
		}
		return s.leftOut()
	case graphquery.CellEdge:
		if position, ok := c.Position(); ok {
			if at, shown := s.placeEdge(position); shown {
				return graphquery.Cell{Tag: c.Tag, Value: positionOf(at)}
			}
		}
		return s.leftOut()
	}
	// A tag that this reader does not know is never passed on: it could hold anything.
	return s.leftOut()
}

// leftOut is the cell of a value that is not told, and says that something was withheld.
func (s *statementCells) leftOut() graphquery.Cell {
	s.m.withheld = true
	return withheldCell()
}

// Check the decoded tree before filtering keys or assigning graph positions. Even a hidden member
// counts towards the bound, and no reference in a too-deep cell may add a node to the answer.
func withinCellDepth(ctx context.Context, value any, tagged bool, remaining int) bool {
	var members iter.Seq[any]
	switch v := value.(type) {
	case []any:
		members = slices.Values(v)
	case map[string]any:
		members = maps.Values(v)
	default:
		return true
	}
	if remaining == 0 {
		return false
	}
	for member := range members {
		if ctx.Err() != nil {
			return false
		}
		if !tagged {
			if !withinCellDepth(ctx, member, false, remaining-1) {
				return false
			}
			continue
		}
		// A tag is not another level. Only list, map and JSON can hold nested data.
		cell, _ := member.(map[string]any)
		for key, payload := range cell {
			if key != string(graphquery.CellPath) && !withinCellDepth(ctx, payload, key != string(graphquery.CellJSON), remaining-1) {
				return false
			}
		}
	}
	return true
}

func (s *statementCells) compound(ctx context.Context, c graphquery.Cell) graphquery.Cell {
	decoder := json.NewDecoder(bytes.NewReader(c.Value))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil || ctx.Err() != nil {
		return s.leftOut()
	}
	if c.Tag == graphquery.CellPath {
		if !s.path(ctx, value) {
			return s.leftOut()
		}
	} else {
		tagged := c.Tag != graphquery.CellJSON
		// Even the shortest container needs two delimiters.
		if len(c.Value) >= (graphquery.MaxAttributesDepth+1)*len("[]") && !withinCellDepth(ctx, value, tagged, graphquery.MaxAttributesDepth) {
			return s.leftOut()
		}
		value = s.walk(ctx, value, tagged)
	}
	if ctx.Err() != nil {
		return s.leftOut()
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return s.leftOut()
	}
	return graphquery.Cell{Tag: c.Tag, Value: encoded}
}

// walk visits each container once. In a list or map each member is a tagged cell; in JSON it is plain data.
func (s *statementCells) walk(ctx context.Context, value any, tagged bool) any {
	switch v := value.(type) {
	case string:
		return s.m.text(v)
	case json.Number:
		const maxSafeInteger = 1<<53 - 1
		if !strings.ContainsAny(v.String(), ".eE") {
			if n, err := v.Int64(); err != nil || n < -maxSafeInteger || n > maxSafeInteger {
				return v.String()
			}
		}
	case []any:
		for i, member := range v {
			if ctx.Err() != nil {
				return nil
			}
			v[i] = s.member(ctx, member, tagged)
		}
	case map[string]any:
		return s.members(ctx, v, tagged)
	}
	return value
}

func (s *statementCells) member(ctx context.Context, value any, tagged bool) any {
	if !tagged || value == nil {
		return s.walk(ctx, value, false)
	}
	// ReadEnvelope has checked that a non-null cell has exactly one tag and a payload of its type.
	cell, _ := value.(map[string]any)
	for name, payload := range cell {
		switch tag := graphquery.CellTag(name); tag {
		case graphquery.CellList, graphquery.CellMap, graphquery.CellJSON:
			cell[name] = s.walk(ctx, payload, tag != graphquery.CellJSON)
		case graphquery.CellString:
			text, _ := payload.(string)
			cell[name] = s.m.text(text)
		case graphquery.CellInt, graphquery.CellFloat, graphquery.CellBool, graphquery.CellTime:
			// Already checked by the hub.
		case graphquery.CellNode, graphquery.CellEdge, graphquery.CellPath:
			if !s.place(ctx, cell, name, payload) {
				return s.leftOut()
			}
		case graphquery.CellWithheld:
			s.m.withheld = true
		default:
			return s.leftOut()
		}
	}
	return cell
}

// Filter names before walking values: two keys with the same safe spelling lose both values and all their references.
func (s *statementCells) members(ctx context.Context, held map[string]any, tagged bool) map[string]any {
	clean := make(map[string]any, len(held))
	var collisions []string
	for key, member := range held {
		if ctx.Err() != nil {
			return nil
		}
		name, safe := filteredText(key, true)
		if !safe {
			s.m.withheld = true
			continue
		}
		if _, duplicate := clean[name]; duplicate {
			s.m.withheld = true
			collisions = append(collisions, name)
			continue
		}
		clean[name] = member
	}
	for _, name := range collisions {
		delete(clean, name)
	}
	keys := maps.Keys(clean)
	if tagged {
		// Visit cells in key order so graph numbering never depends on Go's map iteration order.
		keys = slices.Values(slices.Sorted(keys))
	}
	for key := range keys {
		if ctx.Err() != nil {
			return nil
		}
		clean[key] = s.member(ctx, clean[key], tagged)
	}
	return clean
}

// The hub checked the range and type of every position, including all the hops of a path.
func cellPosition(value any) int {
	number, _ := value.(json.Number)
	position, _ := strconv.Atoi(number.String())
	return position
}

func (s *statementCells) place(ctx context.Context, cell map[string]any, key string, value any) bool {
	var ok bool
	switch key {
	case string(graphquery.CellNode):
		cell[key], ok = s.placeNode(cellPosition(value))
	case string(graphquery.CellEdge):
		cell[key], ok = s.placeEdge(cellPosition(value))
	case string(graphquery.CellPath):
		ok = s.path(ctx, value)
	}
	return ok
}

func (s *statementCells) path(ctx context.Context, value any) bool {
	hops, _ := value.(map[string]any)
	nodes, _ := hops[listNodes].([]any)
	edges, _ := hops[listEdges].([]any)
	// A path that crosses a resource that is not shown is not shown: its ends would no longer be joined.
	for _, position := range nodes {
		if ctx.Err() != nil || !s.readableNode(cellPosition(position)) {
			return false
		}
	}
	for _, position := range edges {
		if ctx.Err() != nil || !s.readableEdge(cellPosition(position)) {
			return false
		}
	}
	for i, position := range nodes {
		if ctx.Err() != nil {
			return false
		}
		nodes[i], _ = s.placeNode(cellPosition(position))
	}
	for i, position := range edges {
		if ctx.Err() != nil {
			return false
		}
		edges[i], _ = s.placeEdge(cellPosition(position))
	}
	return true
}

// readableNode says whether a resource of the envelope is shown. What names a resource is shown as it is or not at all, since an altered name names another resource.
func (s *statementCells) readableNode(i int) bool {
	if s.nodes[i].state == slotUnknown {
		named, ok := s.m.resource(s.graph.Nodes[i].Resource)
		s.nodes[i].state, s.named[i] = slotLeftOut, named
		if ok {
			s.nodes[i].state = slotShown
		}
	}
	return s.nodes[i].state == slotShown
}

// readableEdge says whether a relationship of the envelope is shown: both of its ends must be.
func (s *statementCells) readableEdge(i int) bool {
	if s.edges[i].state == slotUnknown {
		s.edges[i].state = slotLeftOut
		if s.readableNode(s.graph.Edges[i].Source) && s.readableNode(s.graph.Edges[i].Target) {
			s.edges[i].state = slotShown
		}
	}
	return s.edges[i].state == slotShown
}

// placeNode gives a resource that a row names its position in the answer, the next one the first time, and says false for one that is not shown.
func (s *statementCells) placeNode(i int) (int, bool) {
	if !s.readableNode(i) {
		return 0, false
	}
	if s.nodes[i].at < 0 {
		s.nodes[i].at = len(s.shownNodes)
		s.shownNodes = append(s.shownNodes, statementNode{resource: s.named[i], Unresolved: s.graph.Nodes[i].Unresolved})
	}
	return s.nodes[i].at, true
}

// placeEdge gives a relationship that a row names its position in the answer, and its ends theirs. A relationship is what it reads from, to, and under; the facts recorded with it are never told.
func (s *statementCells) placeEdge(i int) (int, bool) {
	if !s.readableEdge(i) {
		return 0, false
	}
	if s.edges[i].at < 0 {
		held := &s.graph.Edges[i]
		from, _ := s.placeNode(held.Source)
		to, _ := s.placeNode(held.Target)
		s.edges[i].at = len(s.shownEdges)
		s.shownEdges = append(s.shownEdges, edge{
			From: from, To: to, Relationship: s.m.text(held.Type), Label: s.m.text(held.Label), Sense: string(held.Sense), Origin: string(held.Origin),
		})
	}
	return s.edges[i].at, true
}
