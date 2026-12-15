package graphhistorytest

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// statementTimeLayout is the form of an instant in the envelope of a statement: UTC, with six fractional digits.
const statementTimeLayout = "2006-01-02T15:04:05.000000Z"

// widgetNames is the statement that returns the name of every widget of the environment of the kit.
const widgetNames = "MATCH (w:widgets {env: $env}) RETURN w.name"

// envelopeTime writes an instant of the history as the envelope of a statement writes one, and the empty text for the empty instant.
func envelopeTime(at graphhistory.Instant) string {
	moment, err := at.Time()
	if err != nil || moment.IsZero() {
		return ""
	}
	return moment.Format(statementTimeLayout)
}

// statementAt runs a statement as of an instant, and returns the envelope of its answer.
func (k *kit) statementAt(allow []graphhistory.Population, text string, at graphhistory.Instant) document {
	k.t.Helper()
	result, err := k.b.Statement(k.ctx, graphhistory.StatementQuery{Text: text, Params: k.params(), At: at, Links: false, Explain: false, MaxRows: 0, Allow: allow})
	k.must("Statement", err)
	return k.read(result)
}

// wantMarks says what an envelope holds of the beginning and the end of a node or of a relationship: whether the state ended, and the gaps
// that qualify its instants.
func wantMarks(t T, what string, got stamped, ended bool, fromGap, toGap string) {
	t.Helper()
	if got.ValidFrom == "" || (got.ValidTo != "") != ended || got.ValidFromGap != fromGap || got.ValidToGap != toGap {
		t.Errorf("%s: the state is valid from %q to %q, and its gaps are %q and %q; it must have begun, ended %t, and have the gaps %q and %q",
			what, got.ValidFrom, got.ValidTo, got.ValidFromGap, got.ValidToGap, ended, fromGap, toGap)
	}
}

// statementWorld records widgets w-0, w-1 and w-2, and a gadget that uses w-0. It returns the allow list of the world.
func (k *kit) statementWorld() []graphhistory.Population {
	widgets, gadgets := k.pop(typeWidgets), k.pop("gadgets")
	k.list(widgets, upsert("", nameW0, "1"), upsert("", nameW1, "1"), upsert("", "w-2", "1"))
	k.list(gadgets, linked("", nameG0, "1", edgeTo(ref(widgets, nameW0), "uses", graphhistory.SenseForward)))
	k.flush()
	return []graphhistory.Population{widgets, gadgets}
}

func sentenceStatementEnvelope(t T, harness Harness) {
	k := start(t, harness)
	allow := k.statementWorld()
	// The answer is the envelope of the seam, and holds only what the list holds, every resource with its reference.
	check := func(what string, result graphhistory.StatementResult, err error) {
		t.Helper()
		k.must(what, err)
		if result.EnvelopeVersion != graphhistory.StatementEnvelopeVersion {
			t.Errorf("%s: the envelope is of version %d, and not %d", what, result.EnvelopeVersion, graphhistory.StatementEnvelopeVersion)
		}
		if validation := result.ValidateWithin(allow); validation != nil {
			t.Errorf("%s: the answer breaks the rules of the seam: %v", what, validation)
		}
		micros(t, "the Settled of "+what, result.Settled)
	}

	names, err := k.statement(allow, "MATCH (w:widgets {env: $env}) RETURN w.name ORDER BY w.name", 0)
	check("the names of the widgets", names, err)
	if doc := k.read(names); len(doc.Columns) != 1 || doc.Columns[0].Type != graphhistory.ColumnString {
		t.Errorf("the names of the widgets are in %v, and not in one column of text", doc.Columns)
	} else {
		wantList(t, "the names of the widgets", doc.column(0), []string{nameW0, nameW1, "w-2"})
	}

	// A resource is a node of the graph of the answer, with its reference and its labels.
	nodes, err := k.statement(allow, "MATCH (w:widgets {env: $env, name: 'w-1'}) RETURN w", 0)
	check("a widget", nodes, err)
	doc := k.read(nodes)
	if len(doc.Graph.Nodes) != 1 || doc.Graph.Nodes[0].Ref["name"] != nameW1 || doc.Graph.Nodes[0].Ref["kind"] != typeWidgets ||
		doc.Graph.Nodes[0].Ref["env"] != string(k.env) || doc.Graph.Nodes[0].Labels[labelRev] != "1" {
		t.Errorf("a widget is not the one node of the graph of the answer, with its reference and labels: %+v", doc.Graph.Nodes)
	}

	// A relationship is an edge of the graph, from the resource that holds it, and the answer says which way it reads.
	edges, err := k.statement(allow, "MATCH (g:gadgets {env: $env})-[r]->(w) RETURN g.name, r, w.name", 0)
	check("the relationships of the gadgets", edges, err)
	doc = k.read(edges)
	if len(doc.Graph.Edges) != 1 || doc.Graph.Edges[0].Type != relUses || doc.Graph.Edges[0].Inverse || doc.Graph.Edges[0].Sense != string(graphhistory.SenseForward) ||
		doc.Graph.Edges[0].SrcRef["name"] != nameG0 ||
		doc.Graph.Edges[0].DstRef["name"] != nameW0 {
		t.Errorf("a gadget that uses a widget is not an edge of the graph, from the gadget to the widget: %+v", doc.Graph.Edges)
	}

	// The rows are bounded by the query.
	bounded, err := k.statement(allow, widgetNames, pageOfTwo)
	check("two of the names of the widgets", bounded, err)
	if rows := k.read(bounded).column(0); len(rows) != pageOfTwo {
		t.Errorf("a statement that may return 2 rows returned %d: %q", len(rows), rows)
	}

	// The bounds are those of what is returned: a count is one row, whatever the bound on the rows that it counts.
	counted, err := k.statement(allow, "MATCH (w:widgets {env: $env}) RETURN count(*)", pageOfTwo)
	check("the count of the widgets under a bound of two rows", counted, err)
	if rows := k.read(counted).Rows; len(rows) != 1 || string(rows[0][0]["int"]) != "3" {
		t.Errorf("the count of three widgets under a bound of two rows is %s, and not one row of 3", rows)
	}

	// A plan is an answer of the same envelope.
	explained, err := k.b.Statement(k.ctx, graphhistory.StatementQuery{
		Text: widgetNames, Params: k.params(), At: "", Links: false, Explain: true, MaxRows: 0, Allow: allow,
	})
	check("the plan of a statement", explained, err)
}

func sentenceStatementMeta(t T, harness Harness) {
	k := start(t, harness)
	allow := k.statementWorld()
	widgets := k.pop(typeWidgets)
	// The widgets are returned as nodes of the graph, so the answer depends on the population that holds them.
	const text = "MATCH (w:widgets {env: $env}) RETURN w"
	read := func(maxRows int) document {
		t.Helper()
		result, err := k.statement(allow, text, maxRows)
		k.must("the widgets", err)
		return k.read(result)
	}
	cut := string(graphhistory.CauseRows)
	// A statement that no widget matches has read the population of the widgets all the same, so it depends on it: what it says of the absence of a widget is that of
	// a history that observed them, or of one that did not.
	const noMatch = "MATCH (w:widgets {env: $env, name: 'absent'}) RETURN count(*)"
	readNoMatch := func() document {
		t.Helper()
		result, err := k.statement(allow, noMatch, 0)
		k.must("the widgets that no widget matches", err)
		return k.read(result)
	}

	// Nothing cut it and every population it depends on was observed: the rows are the whole answer.
	if meta := read(0).Meta; !meta.Complete || meta.Partial || meta.UnobservedTotal != 0 || len(meta.Truncated) != 0 {
		t.Errorf("an answer that no bound cut, over populations that are observed, is not complete: %+v", meta)
	}
	if meta := readNoMatch().Meta; !meta.Complete || meta.Partial || meta.UnobservedTotal != 0 || len(meta.Truncated) != 0 {
		t.Errorf("an answer that matches no row, over populations that are observed, is not complete: %+v", meta)
	}
	// A bound that cut it, with every population observed.
	if meta := read(pageOfTwo).Meta; meta.Complete || meta.Partial || !slices.Contains(meta.Truncated, cut) {
		t.Errorf("an answer that the bound on its rows cut is complete, or says it is partial, or does not name the bound: %+v", meta)
	}

	// A population that was not observed, with no bound cutting the answer: it is partial, and so it is not complete.
	k.must("Reset", k.b.Reset(widgets, graphhistory.ResetStopped))
	k.settle()
	meta := read(0).Meta
	if meta.Complete || !meta.Partial || meta.UnobservedTotal != 1 || len(meta.Truncated) != 0 || len(meta.Unobserved) != 1 || meta.Unobserved[0]["kind"] != typeWidgets {
		t.Errorf("an answer that depends on a population that was not observed is complete, or does not name it: %+v", meta)
	}
	if meta = read(pageOfTwo).Meta; meta.Complete || !meta.Partial || !slices.Contains(meta.Truncated, cut) {
		t.Errorf("an answer that is cut and partial is complete, or lacks one of the two: %+v", meta)
	}
	if meta = readNoMatch().Meta; meta.Complete || !meta.Partial || meta.UnobservedTotal != 1 || len(meta.Unobserved) != 1 || meta.Unobserved[0]["kind"] != typeWidgets {
		t.Errorf("an answer that matches no row, over a population that was not observed, is complete, or does not name it: %+v", meta)
	}

	// What the statement returns of the widgets is not what it depends on: a name and a count are as partial as the node.
	for _, projection := range []string{"w.name", "count(*)"} {
		result, err := k.statement(allow, "MATCH (w:widgets {env: $env}) RETURN "+projection, 0)
		k.must("the widgets", err)
		if meta = k.read(result).Meta; meta.Complete || !meta.Partial || meta.UnobservedTotal != 1 {
			t.Errorf("an answer that returns %s of a population that was not observed is complete, or does not say that it is partial: %+v", projection, meta)
		}
	}
}

func sentenceStatementBeforeTheStart(t T, harness Harness) {
	k := start(t, harness)
	allow := k.statementWorld()
	// The start of the history of an environment that the list leaves out is not told: a statement that names such an environment is answered as one that names an
	// environment that is not recorded at all, as of an instant before either starts.
	hidden := k.otherEnvironment()
	k.list(graphhistory.Population{Environment: hidden, Type: typeWidgets, Scope: ""}, upsert("", nameW0, "1"))
	k.settle()
	type outcome struct {
		failure string
		rows    int
	}
	answered := func(environment string) outcome {
		t.Helper()
		params, err := json.Marshal(map[string]string{"env": environment})
		k.must("the parameters of a statement", err)
		result, err := k.b.Statement(k.ctx, graphhistory.StatementQuery{
			Text: widgetNames, Params: params, At: "1", Links: false, Explain: false, MaxRows: 0, Allow: allow,
		})
		if err != nil {
			return outcome{failure: err.Error(), rows: 0}
		}
		return outcome{failure: "", rows: len(k.read(result).Rows)}
	}
	if left, right := answered(string(hidden)), answered("never-recorded"); left != right {
		t.Errorf("a statement that names an environment that the list leaves out, as of an instant before its history starts, was answered %+v, and one that names an environment that is not recorded %+v", left, right)
	}
	// An instant before the history starts has no history to read, whether or not the statement names an environment: it reads those of its list.
	for _, read := range []struct {
		what, text string
		params     json.RawMessage
	}{
		{"a pattern that names the environment", widgetNames, k.params()},
		{"a pattern that names none", "MATCH (w:widgets) RETURN w.name", nil},
	} {
		_, err := k.b.Statement(k.ctx, graphhistory.StatementQuery{Text: read.text, Params: read.params, At: "1", Links: false, Explain: false, MaxRows: 0, Allow: allow})
		if !notFound(err) {
			t.Errorf("a statement with %s, as of an instant before the history starts, was answered with %v, and not as one that is not found", read.what, err)
		}
	}
}

func sentenceStatementGaps(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets := k.pop(typeWidgets), k.pop("gadgets")
	allow := []graphhistory.Population{widgets, gadgets}
	w0, w1 := ref(widgets, nameW0), ref(widgets, nameW1)
	k.list(widgets, upsert("", nameW0, "1"), upsert("", nameW1, "1"))
	k.list(gadgets, linked("", nameG0, "1", edgeTo(w0, "uses", graphhistory.SenseForward)))
	k.settle()
	before := k.b.Clock()
	k.pass()

	// The gadgets are not observed for a while. The first listing after it finds g-0 changed, and using another widget: the history notices both
	// at the listing, and they happened some time after the last instant the gadgets were observed.
	k.must("Reset", k.b.Reset(gadgets, graphhistory.ResetStopped))
	k.settle()
	k.list(gadgets, linked("", nameG0, "2", edgeTo(w1, "uses", graphhistory.SenseForward)))
	k.settle()
	observed := k.coverageOf(allow, unit("gadgets")).Populations
	if len(observed) != 1 || len(observed[0].Gaps) != 1 {
		t.Fatalf("the gadgets were not observed once, and not for one period: %+v", observed)
	}
	gap := envelopeTime(observed[0].Gaps[0].From)
	const text = "MATCH (g:gadgets {env: $env})-[r]->(w) RETURN g, r, w"

	// As of now, the state that was noticed after the gap began after it, and has not ended.
	now := k.statementAt(allow, text, "")
	node, found := now.node(nameG0)
	if !found || len(now.Graph.Edges) != 1 {
		t.Fatalf("a gadget that uses a widget is not a node and a relationship of the graph: %+v", now.Graph)
	}
	wantMarks(t, "a gadget that was noticed after a gap", node, false, gap, "")
	wantMarks(t, "a relationship that was noticed after a gap", now.Graph.Edges[0].stamped, false, gap, "")

	// As of before the gap, the state that the listing replaced ended in it: it began as the history saw it, and it ended some time after the
	// last instant that the gadgets were observed.
	then := k.statementAt(allow, text, before)
	node, found = then.node(nameG0)
	if !found || len(then.Graph.Edges) != 1 {
		t.Fatalf("a gadget that used a widget before the gap is not a node and a relationship of the graph: %+v", then.Graph)
	}
	wantMarks(t, "a gadget that ended in a gap", node, true, "", gap)
	wantMarks(t, "a relationship that ended in a gap", then.Graph.Edges[0].stamped, true, "", gap)
}

func sentenceStatementRefusals(t T, harness Harness) {
	k := start(t, harness)
	allow := k.statementWorld()
	for _, text := range []string{
		"CREATE (w:widgets {env: $env, name: 'w-9'})",
		"MATCH (w:widgets {env: $env}) DELETE w",
		"MATCH (w:widgets {env: $env}) RETURN count(*) LIMIT 0",
		"MATCH (w:widgets {env: $env}) SET w.name = 'x' RETURN w",
		"this is not a statement",
		"",
		"MATCH (w:widgets {env: $env}) RETURN w.name " + strings.Repeat("x", graphhistory.MaxStatementBytes),
	} {
		result, err := k.statement(allow, text, 0)
		if !errorIs(err, graphhistory.ErrInvalid) || len(result.Envelope) != 0 {
			t.Errorf("a statement that writes, or is not one, or is too long, was answered with %v and %d bytes, and not refused as invalid: %.40q", err, len(result.Envelope), text)
		}
		wantList(t, "the widgets after a statement was refused", k.widgetsNow(allow), []string{matchW0, matchW1, matchW2})
	}
	if _, err := k.statement(allow, widgetNames, graphhistory.MaxStatementRows+1); !errorIs(err, graphhistory.ErrInvalid) {
		t.Errorf("a statement that may return more rows than the seam holds was answered with %v, and not refused as invalid", err)
	}
	if _, err := k.statement(nil, widgetNames, 0); !errorIs(err, graphhistory.ErrInvalid) {
		t.Errorf("a statement with no allow list was answered with %v, and not refused as invalid", err)
	}

	// A filter on a property that the language does not read is refused, or finds nothing: it is never read as no filter at all, which returns every widget.
	filtered, err := k.statement(allow, "MATCH (w:widgets {env: $env, nam: 'w-9'}) RETURN w.name", 0)
	switch {
	case err != nil && !errorIs(err, graphhistory.ErrInvalid):
		t.Errorf("a statement that filters on a property that no widget has was answered with %v, and not refused as invalid or answered with no row", err)
	case err == nil && len(k.read(filtered).Rows) != 0:
		t.Errorf("a statement that filters on a property that no widget has returned %d rows, and not none", len(k.read(filtered).Rows))
	}

	// A statement that was refused wrote nothing.
	catalog, err := k.b.Catalog(k.ctx, graphhistory.CatalogQuery{Allow: allow})
	k.must("Catalog", err)
	if len(catalog.Types) != 2 || catalog.Types[0].Count+catalog.Types[1].Count != 4 {
		t.Errorf("a statement that was refused changed what the history holds: %v", catalog.Types)
	}
}
