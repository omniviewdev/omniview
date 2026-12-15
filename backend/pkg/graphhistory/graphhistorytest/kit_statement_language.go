package graphhistorytest

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The sentences of the language of a statement, which the package documentation describes ("What a statement answers"): it names no environment, a node that names a
// resource is one resource, no answer shows the handle of an environment, and a refusal says what is wrong and where.

// place is where a word stands in the text of a statement, in the terms of a [graphhistory.Diagnostic]: the line and the column of its beginning, counted in characters from
// one, and the line and the column just past its end.
type place struct{ line, column, endLine, endColumn int }

// placeOfFirst returns the place of the first occurrence of the text in a statement. The text of a statement that holds it holds it at the fault, and the text may not end a line.
func placeOfFirst(statement, text string) place {
	at := strings.Index(statement, text)
	before := statement[:max(at, 0)]
	line := 1 + strings.Count(before, "\n")
	column := utf8.RuneCountInString(before[strings.LastIndex(before, "\n")+1:]) + 1
	return place{line: line, column: column, endLine: line, endColumn: column + utf8.RuneCountInString(text)}
}

// precedes reports whether a position is earlier than another.
func precedes(line, column, otherLine, otherColumn int) bool {
	return line < otherLine || line == otherLine && column < otherColumn
}

// placeRelation says how the place of a refusal stands to the text that is wrong.
type placeRelation int

const (
	// placeIs is a place that is the text and no more.
	placeIs placeRelation = iota
	// placeHolds is a place that holds the text, and may be more of the statement.
	placeHolds
	// placeWithin is a place that lies in the text.
	placeWithin
)

// wantRefusal says that a statement was refused as invalid, and that the refusal says what is wrong and where: a message, the code of the fault, and a place that lies in the
// statement from its beginning to its end and stands to the text that is wrong as the relation says.
func wantRefusal(t T, what, statement string, err error, wrong string, relation placeRelation) {
	t.Helper()
	if !errorIs(err, graphhistory.ErrInvalid) {
		t.Errorf("%s: the statement was answered with %v, and not refused as invalid", what, err)
		return
	}
	diagnostic, carried := graphhistory.DiagnosticOf(err)
	if !carried {
		t.Errorf("%s: the statement was refused with no diagnostic, which says what is wrong and where", what)
		return
	}
	if diagnostic.Message == "" || diagnostic.Code == "" || !graphhistory.ValidDiagnosticCode(diagnostic.Code) {
		t.Errorf("%s: the diagnostic says no message, or a code that is none: %+v", what, diagnostic)
	}
	if diagnostic.Line < 1 || diagnostic.Column < 1 || diagnostic.EndLine < 1 || diagnostic.EndColumn < 1 || !diagnostic.PlaceIn(statement) {
		t.Errorf("%s: the diagnostic does not say where the fault is, from its beginning to its end, in the statement: %+v", what, diagnostic)
		return
	}
	wrongAt := placeOfFirst(statement, wrong)
	startsBefore, endsBefore := precedes(diagnostic.Line, diagnostic.Column, wrongAt.line, wrongAt.column), precedes(diagnostic.EndLine, diagnostic.EndColumn, wrongAt.endLine, wrongAt.endColumn)
	startsAfter, endsAfter := precedes(wrongAt.line, wrongAt.column, diagnostic.Line, diagnostic.Column), precedes(wrongAt.endLine, wrongAt.endColumn, diagnostic.EndLine, diagnostic.EndColumn)
	var fits bool
	switch relation {
	case placeIs:
		fits = !startsBefore && !startsAfter && !endsBefore && !endsAfter
	case placeHolds:
		fits = !startsAfter && !endsBefore
	case placeWithin:
		fits = !startsBefore && !endsAfter
	}
	if !fits {
		t.Errorf("%s: the diagnostic places the fault from %d:%d to %d:%d, and %q stands from %d:%d to %d:%d", what, diagnostic.Line, diagnostic.Column, diagnostic.EndLine,
			diagnostic.EndColumn, wrong, wrongAt.line, wrongAt.column, wrongAt.endLine, wrongAt.endColumn)
	}
}

func sentenceStatementNamesNoEnvironment(t T, harness Harness) {
	k := start(t, harness)
	allow := k.statementWorld()
	handle, encodeErr := json.Marshal(map[string]string{"e": string(k.env)})
	k.must("marshal the parameters", encodeErr)
	const (
		when = "'2026-01-01T00:00:00Z', '2026-01-02T00:00:00Z'"
		word = "env"
	)
	for _, test := range []struct {
		what, text string
		params     json.RawMessage
	}{
		{"a key of a pattern", "MATCH (w:widgets {env: 'e'}) RETURN w.name", nil},
		{"a key of a pattern that a parameter gives the handle of the environment to", "MATCH (w:widgets {env: $e}) RETURN w.name", handle},
		{"a key of the node at the other end of a relationship", "MATCH (g:gadgets)-[r]->(w:widgets {name: 'w-0', env: 'e'}) RETURN g.name", nil},
		{"a property of a node that a condition tests", "MATCH (w:widgets) WHERE w.env = 'e' RETURN w.name", nil},
		{"a property of a node that is returned", "MATCH (w:widgets) RETURN w.env", nil},
		{"a property of a node that orders the rows", "MATCH (w:widgets) RETURN w.name ORDER BY w.env", nil},
		{"an option of a procedure", "CALL graph.catalog({facet: 'populations', env: 'e'})", nil},
		{"the node that a procedure reads", "CALL graph.history({env: 'e', kind: 'widgets', scope: '', name: 'w-0'}, " + when + ") YIELD version RETURN version.valid_from", nil},
		{"the populations that a procedure reads", "CALL graph.coverage({env: 'e', kind: 'widgets', scope: ''}, " + when + ") YIELD kind RETURN kind", nil},
		{"a column that a procedure yields", "CALL graph.catalog({facet: 'populations'}) YIELD env RETURN env", nil},
	} {
		result, err := k.b.Statement(k.ctx, graphhistory.StatementQuery{Text: test.text, Params: test.params, At: "", Links: false, Explain: false, MaxRows: 0, Allow: allow})
		if err == nil && len(result.Envelope) != 0 {
			t.Errorf("a statement with %s was answered with %d bytes, and not refused: %.60q", test.what, len(result.Envelope), test.text)
			continue
		}
		wantRefusal(t, test.what, test.text, err, word, placeIs)
	}

	// The word is no more than a word of the language: it is a name in a parameter and a text in a quote, and is read there as it is anywhere.
	params, paramsErr := json.Marshal(map[string]string{word: nameW1})
	k.must("marshal the parameters", paramsErr)
	for what, test := range map[string]struct {
		text   string
		params json.RawMessage
		want   []string
	}{
		"a parameter that is named env": {"MATCH (w:widgets {name: $env}) RETURN w.name", params, []string{nameW1}},
		"a text that is env":            {"MATCH (w:widgets {name: 'env'}) RETURN w.name", nil, nil},
	} {
		result, err := k.b.Statement(k.ctx, graphhistory.StatementQuery{Text: test.text, Params: test.params, At: "", Links: false, Explain: false, MaxRows: 0, Allow: allow})
		if err != nil {
			t.Errorf("a statement with %s was answered with %v, and not read", what, err)
			continue
		}
		if got := k.read(result).column(0); len(got) != len(test.want) || (len(got) == 1 && got[0] != test.want[0]) {
			t.Errorf("a statement with %s returned %q, and not %q", what, got, test.want)
		}
	}
}

// showsEnvironment returns the member of an envelope that holds the handle of an environment, or the empty text when none does: the references of the graph and the
// populations that were not observed name theirs, as the seam says, and no other member of an envelope may.
func showsEnvironment(envelope json.RawMessage, handle string) string {
	var document map[string]any
	if json.Unmarshal(envelope, &document) != nil {
		return "an envelope that is not an object"
	}
	delete(document, "graph")
	if meta, isObject := document["meta"].(map[string]any); isObject {
		delete(meta, "unobserved")
	}
	for member, value := range document {
		if encoded, err := json.Marshal(value); err != nil || strings.Contains(string(encoded), handle) {
			return member
		}
	}
	return ""
}

func sentenceStatementShowsNoEnvironment(t T, harness Harness) {
	k := start(t, harness)
	allow := k.statementWorld()
	handle := string(k.env)
	for what, text := range map[string]string{
		"the nodes of a pattern":        "MATCH (w:widgets) RETURN w",
		"the properties of a node":      "MATCH (w:widgets) RETURN w.name, w.scope, w.kind",
		"a count":                       "MATCH (w:widgets) RETURN count(*)",
		"the relationships of nodes":    "MATCH (g:gadgets)-[r]->(w) RETURN g, r, w",
		"a plan that the text asks for": "EXPLAIN MATCH (w:widgets) RETURN w.name",
	} {
		result, err := k.statement(allow, text, 0)
		k.must(what, err)
		if validation := result.ValidateWithin(allow); validation != nil {
			t.Errorf("the answer to a statement of %s breaks the rules of the seam: %v", what, validation)
		}
		if member := showsEnvironment(result.Envelope, handle); member != "" {
			t.Errorf("the answer to a statement of %s holds the handle of the environment in its %q, which no member but the references of the graph may", what, member)
		}
	}
	plan, err := k.b.Statement(k.ctx, graphhistory.StatementQuery{Text: widgetNames, Params: nil, At: "", Links: false, Explain: true, MaxRows: 0, Allow: allow})
	k.must("the plan of a statement", err)
	if validation := plan.ValidateWithin(allow); validation != nil {
		t.Errorf("the plan of a statement breaks the rules of the seam: %v", validation)
	}
	if member := showsEnvironment(plan.Envelope, handle); member != "" {
		t.Errorf("the plan of a statement holds the handle of the environment in its %q", member)
	}
}

func sentenceStatementNamedNodeIsOne(t T, harness Harness) {
	k := start(t, harness)
	far := k.otherEnvironment()
	widgets, gadgets := k.pop(typeWidgets), k.pop("gadgets")
	farWidgets := graphhistory.Population{Environment: far, Type: typeWidgets, Scope: ""}
	k.list(widgets, upsert("", nameW0, "1"), upsert("", nameW1, "1"))
	k.list(farWidgets, upsert("", nameW0, "1"))
	k.list(gadgets, linked("", nameG0, "1", edgeTo(ref(widgets, nameW0), "uses", graphhistory.SenseForward)))
	k.flush()
	both, one := []graphhistory.Population{widgets, farWidgets, gadgets}, []graphhistory.Population{widgets, gadgets}
	const (
		node   = "(w:widgets {scope: '', name: 'w-0'})"
		named  = "MATCH " + node + " RETURN w.name"
		unique = "MATCH (w:widgets {scope: '', name: 'w-1'}) RETURN w.name"
		partly = "MATCH (w:widgets {name: 'w-0'}) RETURN w.name"
		other  = "MATCH (g:gadgets)-[r]->" + node + " RETURN g.name"
	)
	// A node that names a resource, by its type, its scope and its name, is one resource. Two environments of the list hold this one, and the statement does not say which it means:
	// it is refused, at the node, wherever the node stands in the pattern.
	for what, text := range map[string]string{"a node that starts a pattern": named, "the node at the other end of a relationship": other} {
		_, err := k.statement(both, text, 0)
		wantRefusal(t, "a statement with "+what+" that two environments of the list hold", text, err, node, placeWithin)
	}
	// The call that names one connection narrows the list to one, and reads the resource that the one holds. A resource that the other holds is not the one of the list.
	if answer, err := k.statement(one, named, 0); err != nil {
		t.Errorf("a statement that names a resource that one environment of the list holds, and another that the list leaves out, was answered with %v", err)
	} else {
		wantList(t, "the resource that the list holds", k.read(answer).column(0), []string{nameW0})
	}
	if answer, err := k.statement(one, other, 0); err != nil {
		t.Errorf("a statement that names the node at the end of a relationship that one environment of the list holds, and another that the list leaves out, was answered with %v", err)
	} else {
		wantList(t, "the gadget that uses the resource that the list holds", k.read(answer).column(0), []string{nameG0})
	}
	// A resource that one environment holds is one, and a node that is named in part names none: it reads every resource of the list that it matches.
	if answer, err := k.statement(both, unique, 0); err != nil {
		t.Errorf("a statement that names a resource that one environment of the list holds was answered with %v", err)
	} else {
		wantList(t, "the resource that one environment holds", k.read(answer).column(0), []string{nameW1})
	}
	if answer, err := k.statement(both, partly, 0); err != nil {
		t.Errorf("a statement that names a resource by its name alone was answered with %v, and not with every resource of the list that is so named", err)
	} else {
		wantList(t, "the resources that a name alone matches", k.read(answer).column(0), []string{nameW0, nameW0})
	}
	// A plan reads nothing of the history, and so finds no resource that two environments hold.
	if _, err := k.b.Statement(k.ctx, graphhistory.StatementQuery{Text: named, Params: nil, At: "", Links: false, Explain: true, MaxRows: 0, Allow: both}); err != nil {
		t.Errorf("the plan of a statement that names a resource that two environments of the list hold was answered with %v, and not as the plan it is", err)
	}
}

func sentenceStatementRefusalSaysWhere(t T, harness Harness) {
	k := start(t, harness)
	allow := k.statementWorld()
	for _, test := range []struct{ what, text, wrong string }{
		{"text that writes", "CREATE (w:widgets {name: 'w-9'})", "CREATE"},
		{"a word that is no keyword", "MATCH (w:widgets) RETRN w.name", "RETRN"},
		{"a property that nothing has, in a pattern", "MATCH (w:widgets {nam: 'w-9'}) RETURN w.name", "nam"},
		{"a property that nothing has, on the second line", "MATCH (w:widgets)\nRETURN w.nam", "nam"},
		{"a place that is counted in characters and not in bytes", "MATCH (w:widgets {name: 'é', nom: 'x'}) RETURN w.name", "nom"},
	} {
		_, err := k.statement(allow, test.text, 0)
		wantRefusal(t, test.what, test.text, err, test.wrong, placeHolds)
	}
}
