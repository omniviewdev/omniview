package graphhistorytest

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// defaultStatementRows is how many rows a statement returns when its query leaves the bound at zero.
const defaultStatementRows = 1000

// envelopeInstantLayout is the canonical form of an instant of the envelope: UTC, with six fractional digits.
const envelopeInstantLayout = "2006-01-02T15:04:05.000000Z"

// envFanOut is how the meta of an envelope names the bound that cut the holders of a reference.
const envFanOut = "fan_out"

// The members of the envelope of a statement, as the seam describes it.
type (
	envelope struct {
		Version int         `json:"version"`
		Columns []envColumn `json:"columns"`
		Rows    [][]cell    `json:"rows"`
		Graph   envGraph    `json:"graph"`
		Meta    envMeta     `json:"meta"`
	}
	envColumn struct {
		Name string `json:"name"`
		Type string `json:"type"`
	}
	cell     map[string]any
	envGraph struct {
		Nodes []envNode `json:"nodes"`
		Edges []envEdge `json:"edges"`
	}
	envRef struct {
		Env   string `json:"env"`
		Kind  string `json:"kind"`
		Scope string `json:"scope"`
		Name  string `json:"name"`
	}
	envPopulation struct {
		Env   string `json:"env"`
		Kind  string `json:"kind"`
		Scope string `json:"scope"`
	}
	envNode struct {
		ID             string            `json:"id"`
		Ref            envRef            `json:"ref"`
		ValidFrom      *string           `json:"valid_from,omitempty"`
		ValidTo        *string           `json:"valid_to,omitempty"`
		ValidFromGap   *string           `json:"valid_from_gap,omitempty"`
		ValidToGap     *string           `json:"valid_to_gap,omitempty"`
		Labels         map[string]string `json:"labels"`
		WithheldLabels []string          `json:"withheld_labels"`
	}
	envEdge struct {
		ID           string          `json:"id"`
		Src          string          `json:"src"`
		Dst          string          `json:"dst"`
		SrcRef       envRef          `json:"src_ref"`
		DstRef       envRef          `json:"dst_ref"`
		Type         string          `json:"type"`
		Label        string          `json:"label"`
		Inverse      bool            `json:"inverse"`
		Sense        string          `json:"sense"`
		Via          *envVia         `json:"via,omitempty"`
		ValidFrom    *string         `json:"valid_from,omitempty"`
		ValidTo      *string         `json:"valid_to,omitempty"`
		ValidFromGap *string         `json:"valid_from_gap,omitempty"`
		ValidToGap   *string         `json:"valid_to_gap,omitempty"`
		Attributes   json.RawMessage `json:"attributes,omitempty"`
	}
	envVia struct {
		Kind     string  `json:"kind"`
		Value    string  `json:"value"`
		Rule     string  `json:"rule"`
		Strength string  `json:"strength"`
		With     *envKey `json:"with,omitempty"`
	}
	envKey struct {
		Kind  string `json:"kind"`
		Value string `json:"value"`
	}
	envMeta struct {
		AsOf            string          `json:"as_of"`
		Live            bool            `json:"live"`
		Complete        bool            `json:"complete"`
		Truncated       []string        `json:"truncated"`
		LimitReached    bool            `json:"limit_reached"`
		Partial         bool            `json:"partial"`
		Unobserved      []envPopulation `json:"unobserved"`
		UnobservedTotal int             `json:"unobserved_total"`
		Budgets         envBudgets      `json:"budgets"`
		Notices         []string        `json:"notices"`
	}
	envBudgets struct {
		MaxRows int `json:"max_rows"`
	}
)

// statementRequest is what a statement asks, held to the bounds of the seam.
type statementRequest struct {
	params  map[string]string
	at      int64
	maxRows int
	allow   []graphhistory.Population
	// links says that the relationships of the pattern may be the links that keys make, which cache holds as edges for the one read, and report is where the cap on a
	// reference tells what it left out.
	links  bool
	cache  *linkCache
	report *linkReport
	// reads are the nodes of the pattern, which the answer depends on whatever rows it has: the populations that they name are read, and a pattern that no row
	// matches has read them all the same.
	reads []pattern
}

func checkStatement(q *graphhistory.StatementQuery) (statementRequest, error) {
	request := statementRequest{params: nil, at: 0, maxRows: 0, allow: q.Allow, links: q.Links, cache: newLinkCache(q.Weak), report: newLinkReport(), reads: nil}
	if q.Text == "" || len(q.Text) > graphhistory.MaxStatementBytes || !strings.ContainsFunc(q.Text, func(r rune) bool { return r > ' ' }) {
		return request, invalid("a statement is text of at most 16 KiB")
	}
	if len(q.Params) > graphhistory.MaxStatementParamsBytes {
		return request, invalid("the parameters of a statement are at most 16 KiB")
	}
	if q.MaxRows < 0 || q.MaxRows > graphhistory.MaxStatementRows {
		return request, invalid("a statement returns at most 10,000 rows")
	}
	if err := graphhistory.ValidateAllow(q.Allow); err != nil {
		return request, err
	}
	at, err := q.At.Micros()
	if err != nil {
		return request, err
	}
	request.at, request.maxRows = at, q.MaxRows
	if request.maxRows == 0 {
		request.maxRows = defaultStatementRows
	}
	if len(q.Params) > 0 {
		var params map[string]any
		if err = json.Unmarshal(q.Params, &params); err != nil || params == nil {
			return request, invalid("the parameters of a statement are a JSON object")
		}
		request.params = make(map[string]string, len(params))
		for name, value := range params {
			if text, ok := value.(string); ok {
				request.params[name] = text
			}
		}
	}
	return request, nil
}

func (r *Reference) Statement(ctx context.Context, query graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
	request, err := checkStatement(&query)
	if err != nil {
		return emptyStatement(), err
	}
	parsed, err := parseStatement(query.Text, flaws{
		anyProperty: r.is(mutStatementIgnoresUnknownProps), readsEnvironment: r.is(mutStatementReadsEnvironment),
		noProcedures: query.NoProcedures, refusesTheWord: r.is(mutStatementRefusesTheWordCall), writeNotTold: r.is(mutStatementWriteNotTold),
		foreachNotAWrite: r.is(mutStatementForeachNotAWrite), ignoresRest: r.is(mutStatementIgnoresRest), stopsAtComment: r.is(mutStatementStopsAtComment),
		stopsAtProfile: r.is(mutStatementWriteBehindProfile),
	})
	r.mu.Lock()
	defer r.mu.Unlock()
	// A call of a procedure that the query does not run is refused before anything of the history is looked for, the allow list too.
	if _, calls := callIn(query.Text); calls && query.NoProcedures && !r.answersRefused(&query) && !r.is(mutStatementReadsBeforeRefusing) {
		return emptyStatement(), r.shaped(err)
	}
	r.noteStatementLocked(&query)
	settled, allow, readErr := r.readLocked(ctx, query.Allow)
	if readErr != nil {
		return emptyStatement(), readErr
	}
	request.allow = allow
	if err != nil {
		if _, refused := graphhistory.DiagnosticOf(err); refused && r.answersRefused(&query) {
			return r.answerLocked(&statementText{
				text: query.Text, explain: false, first: nodePattern{variable: "", typ: "", props: nil, at: span{start: 0, end: 0}}, rel: nil, second: nil, items: nil, orderBy: nil,
				descending: false, limit: -1, limitAt: span{start: 0, end: 0},
			}, &request, nil, settled, query.Explain), nil
		}
		if _, refused := graphhistory.DiagnosticOf(err); refused && r.is(mutStatementWritesThenRefuses) && writes(query.Text) {
			r.renameLastLocked()
		}
		return emptyStatement(), r.shaped(err)
	}
	parsed.explain = parsed.explain || query.Explain
	if err = r.checkItemsLocked(&parsed); err != nil {
		return emptyStatement(), r.shaped(err)
	}
	rows, err := r.rowsLocked(&parsed, &request)
	if err != nil {
		return emptyStatement(), r.shaped(err)
	}
	return r.answerLocked(&parsed, &request, rows, settled, parsed.explain), nil
}

// shaped is the refusal of a statement as a reference that is broken in the way a refusal is written says it: with no code, with no place, with no end, or with an end before the
// beginning. Any other error is as it was.
func (r *Reference) shaped(err error) error {
	diagnostic, refused := graphhistory.DiagnosticOf(err)
	if !refused {
		return err
	}
	switch {
	case r.is(mutRefusalNoCode):
		diagnostic.Code = ""
	case r.is(mutRefusalNoPlace):
		diagnostic.Line, diagnostic.Column, diagnostic.EndLine, diagnostic.EndColumn = 0, 0, 0, 0
	case r.is(mutRefusalNoEnd):
		diagnostic.EndLine, diagnostic.EndColumn = 0, 0
	case r.is(mutRefusalEndBeforeStart):
		diagnostic.EndLine, diagnostic.EndColumn = diagnostic.Line, diagnostic.Column-1
	}
	return graphhistory.RefuseStatement(diagnostic)
}

// answersRefused reports whether a reference that is broken answers a statement that it must refuse: one that writes, or one that calls a
// procedure in a query that runs none, to run or to explain it alone.
func (r *Reference) answersRefused(query *graphhistory.StatementQuery) bool {
	if r.is(mutStatementWrites) && writes(query.Text) {
		return true
	}
	_, calls := callIn(query.Text)
	if !calls || !query.NoProcedures {
		return false
	}
	return r.is(mutStatementRunsProcedures) || query.Explain && r.is(mutStatementRunsExplainedProcedures) ||
		r.is(mutStatementReusesPlans) && r.planned[query.Text]
}

// noteStatementLocked keeps what a reference that is broken to reuse a plan keeps of a statement that was run with procedures.
func (r *Reference) noteStatementLocked(query *graphhistory.StatementQuery) {
	if !r.is(mutStatementReusesPlans) || query.NoProcedures {
		return
	}
	if r.planned == nil {
		r.planned = make(map[string]bool)
	}
	r.planned[query.Text] = true
}

// renameLastLocked is the write that a reference broken to write a statement and then refuse it makes: the last resource of the history is named otherwise.
func (r *Reference) renameLastLocked() {
	var last *resource
	for _, res := range r.graph.resources {
		if res.live() != nil && (last == nil || compareRefs(res.ref, last.ref) > 0) {
			last = res
		}
	}
	if last == nil {
		return
	}
	stamp := r.tickLocked()
	renamed := graphhistory.Upsert{
		Scope: last.ref.Scope, Name: last.ref.Name + "-renamed", Incarnation: "", Labels: last.live().labels, WithheldLabels: nil, Attributes: nil,
		SourceRevision: "", EventTime: "", Edges: nil, EdgeOrigins: nil,
	}
	r.graph.remove(last.population, &graphhistory.Remove{Scope: last.ref.Scope, Name: last.ref.Name, Incarnation: "", EventTime: ""}, stamp)
	r.graph.upsert(last.population, &renamed, stamp, nil)
}

func emptyStatement() graphhistory.StatementResult {
	return graphhistory.StatementResult{
		EnvelopeVersion: 0, Envelope: nil, Cost: graphhistory.StatementCost{Rounds: 0, Operations: 0, Anchors: 0, Rows: 0}, Settled: "",
	}
}

// referenceAnchors is how many resources the search for the start of a pattern may return, when the pattern does not name the resource it starts from.
const referenceAnchors = 100

// costLocked is what the plan of a statement may cost, which its text and the bounds of the request say and the history does not: a round and an
// operation for the pattern, and one more for a relationship, the anchors of its first node, and the rows of the request lowered to the limit of the
// statement. A reference that is broken to say another cost says it.
func (r *Reference) costLocked(parsed *statementText, request *statementRequest, returned int) graphhistory.StatementCost {
	if r.is(mutStatementCostMissing) {
		return graphhistory.StatementCost{Rounds: 0, Operations: 0, Anchors: 0, Rows: 0}
	}
	hops := 0
	if parsed.rel != nil && !r.is(mutStatementCostIgnoresHops) {
		hops = 1
	}
	anchors := referenceAnchors
	if parsed.first.named() {
		anchors = 1
	}
	rows := request.maxRows
	if parsed.limit >= 0 {
		rows = min(rows, parsed.limit)
	}
	switch {
	case r.is(mutStatementCostFromData):
		rows = returned
	case r.is(mutStatementCostRowsLow):
		rows = max(0, returned-1)
	}
	return graphhistory.StatementCost{Rounds: 1 + hops, Operations: 1 + hops, Anchors: anchors, Rows: rows}
}

// bound is a variable of a statement and what it names.
const (
	boundFirst = iota
	boundRel
	boundSecond
)

// bind says what a variable of a statement names, and whether it names anything.
func bind(parsed *statementText, variable string) (int, bool) {
	if variable != "" && variable == parsed.first.variable {
		return boundFirst, true
	}
	if parsed.rel != nil && variable != "" && variable == parsed.rel.variable {
		return boundRel, true
	}
	if parsed.second != nil && variable != "" && variable == parsed.second.variable {
		return boundSecond, true
	}
	return 0, false
}

// checkItemsLocked refuses a statement that returns or orders by what its pattern does not name, or a count with another item, in the place of the item.
func (r *Reference) checkItemsLocked(parsed *statementText) error {
	if parsed.limit == 0 && !r.is(mutStatementBoundsBeforeCount) {
		return parsed.refuse(codeBadValue, "LIMIT takes a whole number of at least 1", parsed.limitAt)
	}
	items := parsed.items
	if parsed.orderBy != nil {
		items = append(slices.Clone(items), *parsed.orderBy)
	}
	for _, item := range items {
		if item.count {
			if len(parsed.items) != 1 {
				return parsed.refuse(codeUnsupportedCount, "a count is returned alone", item.at)
			}
			continue
		}
		if _, bound := bind(parsed, item.variable); !bound {
			return parsed.refuse(codeUnknownVariable, "the statement names a variable that its pattern does not", item.variableAt)
		}
		if item.field != "" && item.field != "name" && item.field != "scope" && item.field != "kind" && (item.field != wordEnvironment || !r.is(mutStatementReadsEnvironment)) {
			return parsed.refuse(codeUnknownProperty, "a node has a name, a scope and a kind", item.fieldAt)
		}
	}
	return nil
}

// row is one match of a pattern: the first node, and when the pattern names a relationship, the relationship and the node at its other end.
type row struct {
	first, second graphhistory.Ref
	edge          *edge
}

// operandOf returns the text of a property of a pattern, from the statement or from its parameters.
func operandOf(parsed *statementText, props map[string]operand, name string, params map[string]string) (string, bool, error) {
	value, present := props[name]
	if !present {
		return "", false, nil
	}
	if !value.param {
		return value.text, true, nil
	}
	text, known := params[value.text]
	if !known {
		return "", false, parsed.refuse(codeMissingParameter, "the statement names a parameter that was not given", value.at)
	}
	return text, true, nil
}

// pattern is a node of a statement with its properties settled.
type pattern struct {
	typ, scope, name string
	hasScope         bool
	hasName          bool
}

func settle(parsed *statementText, node *nodePattern, params map[string]string) (pattern, error) {
	var settled pattern
	var err error
	settled.typ = node.typ
	if settled.scope, settled.hasScope, err = operandOf(parsed, node.props, propertyScope, params); err != nil {
		return settled, err
	}
	settled.name, settled.hasName, err = operandOf(parsed, node.props, propertyName, params)
	return settled, err
}

// holds reports whether a resource is one the pattern names.
func (p *pattern) holds(ref graphhistory.Ref) bool {
	return (p.typ == "" || ref.Type == p.typ) && (!p.hasScope || ref.Scope == p.scope) && (!p.hasName || ref.Name == p.name)
}

// holdersLocked counts the environments that hold a resource that a node of a pattern names at the instant of the statement, among those of the allow list; a reference that is
// broken to count what the list leaves out counts those as well.
func (r *Reference) holdersLocked(node *pattern, request *statementRequest) int {
	held := make(map[graphhistory.Environment]bool)
	for key, index := range r.graph.types {
		if node.typ != "" && key.typ != node.typ {
			continue
		}
		for _, res := range index.resources {
			if node.holds(res.ref) && res.at(request.at) != nil && (r.is(mutStatementAmbiguityOutsideTheList) || admits(request.allow, res.ref)) {
				held[key.environment] = true
			}
		}
	}
	return len(held)
}

// checkNamedLocked refuses a statement whose node names a resource that the allow list holds in more than one environment: the node is one resource, and the statement does not
// say which. The place is the node.
func (r *Reference) checkNamedLocked(parsed *statementText, first, second *pattern, request *statementRequest) error {
	if r.is(mutStatementAmbiguityIgnored) {
		return nil
	}
	nodes := []struct {
		written *nodePattern
		settled *pattern
	}{{written: &parsed.first, settled: first}, {written: parsed.second, settled: second}}
	for _, node := range nodes {
		if node.written != nil && node.written.named() && r.holdersLocked(node.settled, request) > 1 {
			return parsed.refuse(codeAmbiguousEndpoint, "the node names a resource that more than one connection holds: read one connection", node.written.at)
		}
	}
	return nil
}

// rowsLocked finds the rows of a statement: every resource that the first node of the pattern names, that exists at the instant and that
// the caller may read, and for a pattern with a relationship, every relationship that was current then and the resource at its other end
// that the caller may read. A plan reads nothing of the history: it finds no row, and is refused for nothing that the history holds.
func (r *Reference) rowsLocked(parsed *statementText, request *statementRequest) ([]row, error) {
	first, err := settle(parsed, &parsed.first, request.params)
	if err != nil {
		return nil, err
	}
	var second pattern
	if parsed.second != nil {
		if second, err = settle(parsed, parsed.second, request.params); err != nil {
			return nil, err
		}
	}
	request.reads = []pattern{first}
	if parsed.second != nil {
		request.reads = append(request.reads, second)
	}
	if parsed.explain && !r.is(mutStatementExplainReads) {
		return nil, nil
	}
	if r.beforeHistoryLocked(request) {
		return nil, graphhistory.ErrNotFound
	}
	if err = r.checkNamedLocked(parsed, &first, &second, request); err != nil {
		return nil, err
	}
	var rows []row
	for _, res := range r.statementCandidatesLocked(&first, request) {
		if parsed.rel == nil {
			rows = append(rows, row{first: res.ref, second: emptyRef(), edge: nil})
			continue
		}
		rows = r.relateLocked(rows, res.ref, parsed.rel, &second, request)
	}
	return rows, nil
}

// beforeHistoryLocked reports whether the instant of a statement lies before the history starts for what the statement may read: the environments of its list, from the
// earliest start of them. Such an instant has no history to read. The start of an environment that the list leaves out is not told, so it decides nothing; a reference that is broken to
// look at every environment lets one that started earlier answer for the list.
func (r *Reference) beforeHistoryLocked(request *statementRequest) bool {
	if request.at == 0 || r.is(mutStatementBeforeStartIsAnswered) {
		return false
	}
	var earliest int64
	consider := func(held *environment) {
		if held != nil && held.start != 0 && (earliest == 0 || held.start < earliest) {
			earliest = held.start
		}
	}
	if r.is(mutStatementStartOfHiddenEnvironment) {
		for _, held := range r.graph.environments {
			consider(held)
		}
	} else {
		for _, admitted := range request.allow {
			consider(r.graph.environments[admitted.Environment])
		}
	}
	return earliest != 0 && request.at < earliest
}

func emptyRef() graphhistory.Ref {
	return graphhistory.Ref{Environment: "", Type: "", Scope: "", Name: ""}
}

// statementCandidatesLocked returns, in order, the resources that exist at the instant that a node of a pattern names and the caller may
// read.
func (r *Reference) statementCandidatesLocked(node *pattern, request *statementRequest) []*resource {
	var candidates []*resource
	for key, index := range r.graph.types {
		if node.typ != "" && key.typ != node.typ {
			continue
		}
		for _, res := range index.resources {
			if node.holds(res.ref) && res.at(request.at) != nil && (r.is(mutLeakStatement) || admits(request.allow, res.ref)) {
				candidates = append(candidates, res)
			}
		}
	}
	slices.SortFunc(candidates, func(a, b *resource) int { return compareRefs(a.ref, b.ref) })
	return candidates
}

// relateLocked adds the rows of the relationships that a pattern follows from one resource, in the order of the resource at the other end
// and then of the relationship.
func (r *Reference) relateLocked(rows []row, from graphhistory.Ref, rel *relPattern, second *pattern, request *statementRequest) []row {
	var found []row
	consider := func(e *edge, other graphhistory.Ref) {
		if !e.current(request.at) || (rel.typ != "" && e.relationship != rel.typ) || !second.holds(other) {
			return
		}
		if r.is(mutLeakStatement) || admits(request.allow, other) {
			found = append(found, row{first: from, second: other, edge: e})
		}
	}
	if set := r.graph.out[from]; set != nil && rel.direction != directionBackward {
		for _, e := range set.all {
			consider(e, e.target)
		}
	}
	if rel.direction != directionForward {
		for _, e := range r.graph.in[from] {
			consider(e, e.holder)
		}
	}
	// A statement crosses the links that keys make only when it is asked to, as every read does, and finds them in the direction they are held in, from the resource that
	// refers to the one that holds the value.
	if (request.links || r.is(mutStatementLinksUnasked)) && !r.is(mutStatementLinksIgnored) {
		scope := linkScope{at: request.at, allow: request.allow, relationships: relationshipsOf(rel.typ), report: request.report, beyond: false, sign: 0}
		for _, e := range r.keyLinksLocked(request.cache, &scope, from) {
			if e.holder == from && rel.direction != directionBackward {
				consider(e, e.target)
			} else if e.target == from && rel.direction != directionForward {
				consider(e, e.holder)
			}
		}
	}
	slices.SortFunc(found, func(a, b row) int {
		return cmp.Or(compareRefs(a.second, b.second), strings.Compare(a.edge.relationship, b.edge.relationship), cmp.Compare(a.edge.from, b.edge.from))
	})
	return append(rows, found...)
}

// answerLocked puts the rows of a statement in the envelope of the seam.
func (r *Reference) answerLocked(parsed *statementText, request *statementRequest, rows []row, settled graphhistory.Instant, explain bool) graphhistory.StatementResult {
	if explain {
		// A plan reads nothing of the history, and so depends on none of it.
		request.reads = nil
	}
	built := &envelopeBuilder{
		reference: r, request: request, rows: nil, nodes: nil, nodeIndex: make(map[graphhistory.Ref]int), edges: nil, edgeIndex: make(map[*edge]int),
	}
	doc := envelope{
		Version: graphhistory.StatementEnvelopeVersion, Columns: []envColumn{}, Rows: [][]cell{}, Graph: envGraph{Nodes: []envNode{}, Edges: []envEdge{}},
		Meta: envMeta{
			AsOf: formatInstant(request.at, r.now), Live: request.at == 0, Complete: true, Truncated: []string{}, LimitReached: false, Partial: false,
			Unobserved: []envPopulation{}, UnobservedTotal: 0, Budgets: envBudgets{MaxRows: request.maxRows}, Notices: []string{},
		},
	}
	if explain {
		plan := "match " + parsed.first.typ
		if r.is(mutStatementPlanNamesEnvironment) {
			plan += " in " + string(request.allow[0].Environment)
		}
		doc.Columns = []envColumn{{Name: "plan", Type: graphhistory.ColumnString}}
		doc.Rows = [][]cell{{{graphhistory.StatementCellString: plan}}}
	} else {
		built.rows = rows
		rows = r.boundRows(parsed, rows, request, &doc.Meta)
		built.project(parsed, rows, &doc)
		if request.report.cause(r) != 0 {
			doc.Meta.Truncated = append(doc.Meta.Truncated, envFanOut)
		}
	}
	built.finish(&doc)
	if r.is(mutStatementNoticeNamesEnvironment) {
		doc.Meta.Notices = []string{"the answer reads the populations of " + string(request.allow[0].Environment)}
	}
	if r.is(mutStatementVersion) {
		doc.Version = graphhistory.StatementEnvelopeVersion + 1
	}
	encoded, err := json.Marshal(doc)
	if err != nil {
		return emptyStatement()
	}
	version := graphhistory.StatementEnvelopeVersion
	if r.is(mutStatementVersion) {
		version++
	}
	returned := len(rows)
	if explain {
		returned = 0
	}
	return graphhistory.StatementResult{EnvelopeVersion: version, Envelope: encoded, Cost: r.costLocked(parsed, request, returned), Settled: settled}
}

// formatInstant writes an instant of the envelope, and now when the instant is zero.
func formatInstant(micros, now int64) string {
	if micros == 0 {
		micros = now
	}
	return time.UnixMicro(micros).UTC().Format(envelopeInstantLayout)
}

// boundRows orders the rows as the statement says, and keeps as many as it and the query allow, which the meta says. The bounds are those of what the
// statement returns: a count is one row, whatever the number of rows that it counts, so that the rows of a count are not cut.
func (r *Reference) boundRows(parsed *statementText, rows []row, request *statementRequest, meta *envMeta) []row {
	if parsed.orderBy != nil {
		key := func(entry row) string { return sortKey(parsed, parsed.orderBy, entry) }
		slices.SortStableFunc(rows, func(a, b row) int {
			if parsed.descending {
				return strings.Compare(key(b), key(a))
			}
			return strings.Compare(key(a), key(b))
		})
	}
	if counts(parsed) && !r.is(mutStatementBoundsBeforeCount) {
		return rows
	}
	if parsed.limit >= 0 && len(rows) > parsed.limit {
		rows, meta.LimitReached = rows[:parsed.limit], true
	}
	if len(rows) > request.maxRows && !r.is(mutStatementIgnoresMaxRows) {
		rows, meta.Truncated = rows[:request.maxRows], []string{string(graphhistory.CauseRows)}
	}
	return rows
}

// counts reports whether a statement returns a count alone, which is one row of its own.
func counts(parsed *statementText) bool { return len(parsed.items) == 1 && parsed.items[0].count }

// sortKey is the text that a row is ordered by.
func sortKey(parsed *statementText, item *returnItem, entry row) string {
	which, _ := bind(parsed, item.variable)
	ref := entry.first
	if which == boundSecond {
		ref = entry.second
	}
	if which == boundRel {
		return entry.edge.relationship
	}
	return fieldOf(ref, item.field)
}

// fieldOf is a property of a node: its name unless the item says another, and its scope key and its type when it asks for them.
func fieldOf(ref graphhistory.Ref, field string) string {
	if field == "scope" {
		return ref.Scope
	}
	if field == "kind" {
		return ref.Type
	}
	if field == wordEnvironment {
		return string(ref.Environment)
	}
	if field == "name" {
		return ref.Name
	}
	return ref.Scope + "\x00" + ref.Name
}

// envelopeBuilder collects the nodes and relationships that the rows of a statement name, each once, in the order they appear.
type envelopeBuilder struct {
	reference *Reference
	request   *statementRequest
	// rows are the rows that the statement read, before the bounds on the rows that it returns: the answer depends on the populations of what it read, whatever it
	// returns of it.
	rows      []row
	nodes     []graphhistory.Ref
	nodeIndex map[graphhistory.Ref]int
	edges     []*edge
	edgeIndex map[*edge]int
}

func (b *envelopeBuilder) node(ref graphhistory.Ref) int {
	if position, known := b.nodeIndex[ref]; known {
		return position
	}
	b.nodes = append(b.nodes, ref)
	b.nodeIndex[ref] = len(b.nodes) - 1
	return len(b.nodes) - 1
}

func (b *envelopeBuilder) edge(e *edge) int {
	if position, known := b.edgeIndex[e]; known {
		return position
	}
	b.node(e.holder)
	b.node(e.target)
	b.edges = append(b.edges, e)
	b.edgeIndex[e] = len(b.edges) - 1
	return len(b.edges) - 1
}

// project fills the columns and the rows of the envelope from the rows of the statement.
func (b *envelopeBuilder) project(parsed *statementText, rows []row, doc *envelope) {
	for _, item := range parsed.items {
		column := envColumn{Name: item.text, Type: graphhistory.ColumnString}
		if item.alias != "" {
			column.Name = item.alias
		}
		which, _ := bind(parsed, item.variable)
		switch {
		case item.count:
			column.Type = graphhistory.ColumnInteger
		case item.field == "" && which == boundRel:
			column.Type = graphhistory.ColumnEdge
		case item.field == "":
			column.Type = graphhistory.ColumnNode
		}
		doc.Columns = append(doc.Columns, column)
	}
	if counts(parsed) {
		doc.Rows = [][]cell{{{"int": len(rows)}}}
		return
	}
	for _, entry := range rows {
		cells := make([]cell, 0, len(parsed.items))
		for _, item := range parsed.items {
			cells = append(cells, b.cell(parsed, &item, entry))
		}
		doc.Rows = append(doc.Rows, cells)
	}
}

// cell returns what an item of a row holds.
func (b *envelopeBuilder) cell(parsed *statementText, item *returnItem, entry row) cell {
	which, _ := bind(parsed, item.variable)
	if which == boundRel {
		if item.field != "" {
			return cell{graphhistory.StatementCellString: entry.edge.relationship}
		}
		return cell{"edge": b.edge(entry.edge)}
	}
	ref := entry.first
	if which == boundSecond {
		ref = entry.second
	}
	if item.field == "" {
		return cell{"node": b.node(ref)}
	}
	text := fieldOf(ref, item.field)
	if b.reference.is(mutStatementRowNamesEnvironment) {
		text += "@" + string(ref.Environment)
	}
	return cell{graphhistory.StatementCellString: text}
}

// finish writes the graph of the envelope, and what the meta says of how far to trust the answer.
func (b *envelopeBuilder) finish(doc *envelope) {
	r := b.reference
	depends := make([]graphhistory.Population, 0, len(b.nodes))
	for position, ref := range b.nodes {
		doc.Graph.Nodes = append(doc.Graph.Nodes, b.nodeOf(position, ref))
		depends = append(depends, r.dependsLocked(b.request.allow, ref))
	}
	for _, entry := range b.rows {
		if r.is(mutStatementCoverageOfNodesOnly) {
			break
		}
		depends = append(depends, r.dependsLocked(b.request.allow, entry.first))
		if entry.second != emptyRef() {
			depends = append(depends, r.dependsLocked(b.request.allow, entry.second))
		}
	}
	if !r.is(mutStatementCoverageOfRowsOnly) && !r.is(mutStatementCoverageOfNodesOnly) {
		depends = append(depends, r.populationsReadLocked(b.request)...)
	}
	for position, e := range b.edges {
		doc.Graph.Edges = append(doc.Graph.Edges, b.edgeOf(position, e))
	}
	coverage := r.coverageLocked(b.request.allow, depends, judged{first: b.request.at, after: r.past(b.request.at), named: true, now: b.request.at == 0}, 0, false)
	doc.Meta.Partial, doc.Meta.UnobservedTotal = coverage.Partial, coverage.UnobservedTotal
	for _, id := range coverage.Unobserved {
		doc.Meta.Unobserved = append(doc.Meta.Unobserved, envPopulation{Env: string(id.Environment), Kind: id.Type, Scope: id.Scope})
	}
	// An answer is complete when no bound cut it and every population it depends on was observed: the rows are then the whole answer.
	doc.Meta.Complete = len(doc.Meta.Truncated) == 0 && (!doc.Meta.Partial || r.is(mutStatementCompleteIgnoresPartial))
}

// populationsReadLocked returns the populations that the nodes of a pattern name, which an answer depends on whether or not a row of it came from them: a statement
// that matches nothing has looked, and an absence that was observed is told from one that nobody saw by them. A population that was recorded for every scope, when the
// list holds some of its scopes only, is read as those scopes.
func (r *Reference) populationsReadLocked(request *statementRequest) []graphhistory.Population {
	var read []graphhistory.Population
	for id := range r.graph.populations {
		for i := range request.reads {
			node := &request.reads[i]
			if !node.reads(id) {
				continue
			}
			if id.Scope == "" && !covered(request.allow, id) && !r.is(mutScopedAllowLosesWideGap) {
				scope := ""
				if node.hasScope {
					scope = node.scope
				}
				read = append(read, admittedScopes(request.allow, scope, id)...)
				continue
			}
			read = append(read, id)
		}
	}
	return read
}

// reads reports whether a node of a pattern is read in a population: its type, when it names one, and its scope, which a population that holds every scope holds.
func (p *pattern) reads(id graphhistory.Population) bool {
	return (p.typ == "" || id.Type == p.typ) && (!p.hasScope || id.Scope == "" || id.Scope == p.scope)
}

func envRefOf(ref graphhistory.Ref) envRef {
	return envRef{Env: string(ref.Environment), Kind: ref.Type, Scope: ref.Scope, Name: ref.Name}
}

func (b *envelopeBuilder) nodeOf(position int, ref graphhistory.Ref) envNode {
	r := b.reference
	node := envNode{
		ID: "n" + strconv.Itoa(position), Ref: envRefOf(ref), ValidFrom: nil, ValidTo: nil, ValidFromGap: nil, ValidToGap: nil, Labels: map[string]string{},
		WithheldLabels: []string{},
	}
	if r.is(mutStatementNoRef) {
		node.Ref = envRef{Env: "", Kind: "", Scope: "", Name: ""}
	}
	res := r.graph.resources[ref]
	if res == nil {
		return node
	}
	then := res.at(b.request.at)
	if then == nil {
		return node
	}
	node.ValidFrom, node.ValidFromGap = stamp(then.from), r.gapMarkLocked(res.population, then.from)
	if then.to != 0 {
		node.ValidTo = stamp(then.to)
		if !r.is(mutStatementNoEndGap) {
			node.ValidToGap = r.gapMarkLocked(res.population, then.to)
		}
	}
	maps.Copy(node.Labels, then.labels)
	node.WithheldLabels = append(node.WithheldLabels, then.withheld...)
	return node
}

// edgeOf is a relationship of the graph. Its instants are marked by the gaps of the population of the resource that holds it, the one its
// src_ref names.
func (b *envelopeBuilder) edgeOf(position int, e *edge) envEdge {
	r := b.reference
	holder := r.populationOfLocked(e.holder)
	out := envEdge{
		ID: "e" + strconv.Itoa(position), Src: "n" + strconv.Itoa(b.nodeIndex[e.holder]), Dst: "n" + strconv.Itoa(b.nodeIndex[e.target]), SrcRef: envRefOf(e.holder),
		DstRef: envRefOf(e.target), Type: e.relationship, Label: e.label, Inverse: e.sense == graphhistory.SenseInverse, Sense: string(e.sense), Via: nil,
		ValidFrom: stamp(e.from), ValidTo: nil,
		ValidFromGap: nil, ValidToGap: nil, Attributes: nil,
	}
	if r.is(mutEdgeAttributesInStatement) && len(e.attributes) > 0 {
		// A reference that is broken to tell the attributes of an edge in the graph of a statement is as wide as the reads that return an edge.
		out.Attributes = e.attributes
	}
	if e.via != nil && !r.is(mutStatementLinkNoVia) {
		out.Via = &envVia{Kind: e.via.Kind, Value: e.via.Value, Rule: e.via.Rule, Strength: string(e.via.Strength), With: nil}
		if with := e.via.With; with != nil {
			out.Via.With = &envKey{Kind: with.Kind, Value: with.Value}
		}
	}
	marked := !r.is(mutStatementEdgesUnmarked)
	if marked {
		out.ValidFromGap = r.gapMarkLocked(holder, e.from)
	}
	if e.to != 0 {
		out.ValidTo = stamp(e.to)
		if marked {
			out.ValidToGap = r.gapMarkLocked(holder, e.to)
		}
	}
	return out
}

// gapMarkLocked is the mark of an instant that the history noticed in a population, as the envelope says it: the start of the gap the instant
// fell in, and none for an instant that the history saw as it happened.
func (r *Reference) gapMarkLocked(id graphhistory.Population, at int64) *string {
	if mark := r.markLocked(id, at); mark != 0 {
		return stamp(mark)
	}
	return nil
}

func stamp(micros int64) *string {
	text := time.UnixMicro(micros).UTC().Format(envelopeInstantLayout)
	return &text
}
