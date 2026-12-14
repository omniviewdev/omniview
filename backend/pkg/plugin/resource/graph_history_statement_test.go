package resource

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// What the host holds the history to when it answers a statement, a coverage and a neighbourhood: the translations that an
// implementation owes (the sense of a relationship, a label recorded by name only, the start of the history of a population, a
// resource that only a relationship names) are the implementation's, and the host checks that they were made.

// statementObject, statementList, statementNodeAt, statementEdgeAt and statementRowAt reach the members of a document that a test changes.
func statementObject(t *testing.T, value any) map[string]any {
	t.Helper()
	object, ok := value.(map[string]any)
	require.True(t, ok, "an object")
	return object
}

func statementList(t *testing.T, value any) []any {
	t.Helper()
	list, ok := value.([]any)
	require.True(t, ok, "a list")
	return list
}

func statementNodeAt(t *testing.T, document map[string]any, index int) map[string]any {
	t.Helper()
	return statementObject(t, statementList(t, statementObject(t, document["graph"])["nodes"])[index])
}

func statementEdgeAt(t *testing.T, document map[string]any, index int) map[string]any {
	t.Helper()
	return statementObject(t, statementList(t, statementObject(t, document["graph"])["edges"])[index])
}

func statementRowAt(t *testing.T, document map[string]any, index int) []any {
	t.Helper()
	return statementList(t, statementList(t, document["rows"])[index])
}

// statementRefOf names a pod of the cluster the tests read as the envelope of a statement does.
func statementRefOf(name string) map[string]any {
	return map[string]any{"env": string(historyEnvironment), "kind": "pods", "scope": "namespace=default", "name": name}
}

// statementAnswer is the answer of a history that keeps every rule of the seam, with the pieces a test changes.
func statementAnswer(t *testing.T, change func(*testing.T, map[string]any)) graphhistory.StatementResult {
	t.Helper()
	document := map[string]any{
		"version": graphhistory.StatementEnvelopeVersion,
		"columns": []any{
			map[string]any{"name": "p.name", "type": "string"},
			map[string]any{"name": "p.labels.owner", "type": graphhistory.ColumnLabel},
		},
		"rows": []any{
			[]any{map[string]any{"string": "web-1"}, map[string]any{"withheld": true}},
			[]any{map[string]any{"string": "web-2"}, map[string]any{"string": "payments"}},
		},
		"graph": map[string]any{
			"nodes": []any{map[string]any{"ref": statementRefOf("web-1"), "labels": map[string]any{"app": "web"}, "withheld_labels": []any{"owner"}}},
			"edges": []any{map[string]any{"src_ref": statementRefOf("web-1"), "dst_ref": statementRefOf("web-2"), "type": "owns", "label": "owned by", "inverse": true}},
		},
		"meta": map[string]any{"live": false, "complete": true},
	}
	if change != nil {
		change(t, document)
	}
	encoded, err := json.Marshal(document)
	require.NoError(t, err)
	return graphhistory.StatementResult{EnvelopeVersion: graphhistory.StatementEnvelopeVersion, Envelope: encoded}
}

func TestGraphHistoryStatementAsksAsOfTheInstantOfTheRequestAndNeverEditsTheText(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	var asked graphhistory.StatementQuery
	fixture.backend.statement = func(query graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
		asked = query
		return statementAnswer(t, nil), nil
	}
	const text = "MATCH (p:pods)\nRETURN p.name, p.labels.owner LIMIT 5"

	result, err := fixture.service.Statement(context.Background(), GraphHistoryStatementRequest{Target: historyConnection(), Text: text, At: "1700000000000002"})

	require.NoError(t, err)
	assert.Equal(t, graphhistory.Instant("1700000000000002"), asked.At, "the instant is a parameter of the request")
	assert.Equal(t, text, asked.Text, "and the text of the statement reaches the history as the person wrote it")
	assert.Equal(t, graphhistory.StatementEnvelopeVersion, result.EnvelopeVersion)

	_, err = fixture.service.Statement(context.Background(), GraphHistoryStatementRequest{Target: historyConnection(), Text: text})
	require.NoError(t, err)
	assert.Empty(t, asked.At, "no instant is now")
}

func TestGraphHistoryStatementRefusesAnInstantThatIsNotCanonicalBeforeAskingTheHistory(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	for name, at := range map[string]graphhistory.Instant{"a leading zero": "0170", "a sign": "-1", "text": "yesterday", "a decimal": "1.5", "too many digits": "12345678901234567890"} {
		_, err := fixture.service.Statement(context.Background(), GraphHistoryStatementRequest{Target: historyConnection(), Text: "MATCH (n) RETURN n LIMIT 1", At: at})

		assert.Equal(t, "INVALID_REQUEST", codeOf(t, err), name)
	}
	assert.Zero(t, fixture.backend.readCount(), "nothing was asked of the history")
}

func TestGraphHistoryStatementPassesOnTheEnvelopeOfAnAnswerThatKeepsTheRulesOfTheSeam(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	answer := statementAnswer(t, nil)
	fixture.backend.statement = func(graphhistory.StatementQuery) (graphhistory.StatementResult, error) { return answer, nil }

	result, err := fixture.service.Statement(context.Background(), GraphHistoryStatementRequest{Target: historyConnection(), Text: "MATCH (n) RETURN n LIMIT 1"})

	require.NoError(t, err)
	assert.JSONEq(t, string(answer.Envelope), string(result.Envelope), "a label recorded by name only, and a relationship read against its stored direction, are said as the seam says them")
	assert.Nil(t, result.Diagnostic)
}

func TestGraphHistoryStatementPassesOnTheMarksOfTheTimesOfAnAnswerAsTheHistoryGaveThem(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	answer := statementAnswer(t, func(t *testing.T, d map[string]any) {
		node := statementNodeAt(t, d, 0)
		node["valid_from"] = "2026-11-17T02:14:00.000000Z"
		node["valid_from_gap"] = "2026-11-17T02:00:00.000000Z"
		edge := statementEdgeAt(t, d, 0)
		edge["valid_from"] = "2026-11-17T01:00:00.000000Z"
		edge["valid_to"] = "2026-11-17T03:30:00.000000Z"
		edge["valid_to_gap"] = "2026-11-17T03:00:00.000000Z"
		d["meta"] = map[string]any{"live": false, "complete": true, "bounded_instants": true}
	})
	fixture.backend.statement = func(graphhistory.StatementQuery) (graphhistory.StatementResult, error) { return answer, nil }

	result, err := fixture.service.Statement(context.Background(), GraphHistoryStatementRequest{Target: historyConnection(), Text: "MATCH (n) RETURN n LIMIT 1"})

	require.NoError(t, err)
	assert.JSONEq(t, string(answer.Envelope), string(result.Envelope), "the host adds nothing and takes nothing from a mark: it is the history's to give")
}

func TestGraphHistoryStatementRefusesAnAnswerThatKeepsAnImplementationsOwnFormsAndSaysNothingOfIt(t *testing.T) {
	const leaked = "leaked-form"
	for name, change := range map[string]func(*testing.T, map[string]any){
		"a label of a node whose value holds a control character": func(t *testing.T, d map[string]any) {
			statementNodeAt(t, d, 0)["labels"] = map[string]any{"owner": leaked + "\x01"}
		},
		"the label of a relationship that holds a control character": func(t *testing.T, d map[string]any) {
			statementEdgeAt(t, d, 0)["label"] = leaked + "\x01"
		},
		"a cell of labels that holds a control character": func(t *testing.T, d map[string]any) {
			statementRowAt(t, d, 1)[1] = map[string]any{"string": leaked + "\x01"}
		},
		"a gap that starts after the instant it qualifies": func(t *testing.T, d map[string]any) {
			statementNodeAt(t, d, 0)["valid_from"] = "2026-11-17T02:00:00.000000Z"
			statementNodeAt(t, d, 0)["valid_from_gap"] = "2026-11-17T02:14:00.000000Z"
		},
		"a gap that qualifies no end": func(t *testing.T, d map[string]any) {
			statementEdgeAt(t, d, 0)["valid_to_gap"] = "2026-11-17T02:14:00.000000Z"
		},
		"an envelope of another version": func(_ *testing.T, d map[string]any) {
			d["version"] = 2
		},
	} {
		fixture := newHistoryFixture(t, fixtureOptions{})
		answer := statementAnswer(t, change)
		fixture.backend.statement = func(graphhistory.StatementQuery) (graphhistory.StatementResult, error) { return answer, nil }

		result, err := fixture.service.Statement(context.Background(), GraphHistoryStatementRequest{Target: historyConnection(), Text: "MATCH (n) RETURN n LIMIT 1"})

		assert.Equal(t, "INTERNAL", codeOf(t, err), name+": the answer is a fault of the history, not of the request")
		assert.Nil(t, result.Envelope, name+": no part of it is shown")
		assert.Zero(t, result.EnvelopeVersion, name)
		assert.NotContains(t, err.Error(), leaked, name+": what the answer held does not reach the window")
	}

	fixture := newHistoryFixture(t, fixtureOptions{})
	answer := statementAnswer(t, nil)
	answer.EnvelopeVersion = graphhistory.StatementEnvelopeVersion + 1
	fixture.backend.statement = func(graphhistory.StatementQuery) (graphhistory.StatementResult, error) { return answer, nil }
	_, err := fixture.service.Statement(context.Background(), GraphHistoryStatementRequest{Target: historyConnection(), Text: "MATCH (n) RETURN n LIMIT 1"})
	assert.Equal(t, "INTERNAL", codeOf(t, err), "an answer of a version the host does not read")
}

func TestGraphHistoryCoverageRefusesAnAnswerThatPutsAGapOrObservationBeforeTheFirstObservation(t *testing.T) {
	population := graphhistory.Population{Environment: historyEnvironment, Type: "pods", Scope: ""}
	for name, test := range map[string]struct {
		entry graphhistory.PopulationCoverage
		held  bool
	}{
		"a gap after the first observation":           {graphhistory.PopulationCoverage{Population: population, FirstObserved: "1700000000000010", ObservedSince: "1700000000000030", Gaps: []graphhistory.Gap{{From: "1700000000000015", To: "1700000000000030"}}}, true},
		"a gap that begins at it":                     {graphhistory.PopulationCoverage{Population: population, FirstObserved: "1700000000000010", Gaps: []graphhistory.Gap{{From: "1700000000000010", To: "1700000000000020"}}}, true},
		"a gap that begins before it":                 {graphhistory.PopulationCoverage{Population: population, FirstObserved: "1700000000000010", Gaps: []graphhistory.Gap{{From: "1700000000000001", To: "1700000000000020"}}}, false},
		"observation since before it":                 {graphhistory.PopulationCoverage{Population: population, FirstObserved: "1700000000000010", ObservedSince: "1700000000000005"}, false},
		"a first observation that is no instant":      {graphhistory.PopulationCoverage{Population: population, FirstObserved: "yesterday"}, false},
		"a population never observed":                 {graphhistory.PopulationCoverage{Population: population, Gaps: []graphhistory.Gap{{From: "1700000000000001", To: "1700000000000020"}}}, true},
		"an answer of a history that does not say it": {graphhistory.PopulationCoverage{Population: population, ObservedSince: "1700000000000005"}, true},
	} {
		fixture := newHistoryFixture(t, fixtureOptions{})
		entry := test.entry
		fixture.backend.coverage = func(graphhistory.CoverageQuery) (graphhistory.CoverageResult, error) {
			return graphhistory.CoverageResult{Populations: []graphhistory.PopulationCoverage{entry}}, nil
		}

		result, err := fixture.service.Coverage(context.Background(), GraphHistoryCoverageRequest{Target: historyConnection()})

		if test.held {
			require.NoError(t, err, name)
			assert.Equal(t, entry.FirstObserved, result.Populations[0].FirstObserved, name+": the first observation is passed on as it is")
			continue
		}
		assert.Equal(t, "INTERNAL", codeOf(t, err), name+": the time before the history of a population is no gap, and the history is not trusted to have said so")
		assert.Empty(t, result.Populations, name)
	}
}

func TestGraphHistoryNeighbourhoodSaysWhichNodesOnlyARelationshipNamesAndRefusesOneThatHoldsAState(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{located: []string{"web-0", "owner-0"}})
	fixture.backend.neighbourhood = func(graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
		return graphhistory.NeighbourhoodResult{
			Nodes: []graphhistory.Node{
				{Ref: historyRef("web-0"), Depth: 0, State: graphhistory.NodeLive, Incarnation: "u0"},
				{Ref: historyRef("owner-0"), Depth: -1, State: graphhistory.NodeRemoved, Unresolved: true},
			},
			Links: []graphhistory.Link{{Source: historyRef("web-0"), Target: historyRef("owner-0"), Relationship: "owned_by", Sense: graphhistory.SenseInverse}},
		}, nil
	}

	result, err := fixture.service.Neighbourhood(context.Background(), GraphHistoryNeighbourhoodRequest{Target: historyTarget("web-0"), Up: 1, At: "1700000000000002"})

	require.NoError(t, err)
	require.Len(t, result.Nodes, 2)
	assert.False(t, result.Nodes[0].Unresolved, "a resource that existed at the instant")
	assert.True(t, result.Nodes[1].Unresolved, "a resource that a relationship names and the history holds no state of at the instant")
	assert.Equal(t, graphhistory.NodeRemoved, result.Nodes[1].State, "and how its name stands now")
	wire, err := json.Marshal(result.Nodes[1])
	require.NoError(t, err)
	assert.Contains(t, string(wire), `"unresolved":true`)

	for name, node := range map[string]graphhistory.Node{
		"an unresolved node with an incarnation": {Ref: historyRef("owner-0"), Depth: -1, State: graphhistory.NodeLive, Unresolved: true, Incarnation: "u1"},
		"an unresolved node that is historical":  {Ref: historyRef("owner-0"), Depth: -1, State: graphhistory.NodeHistorical, Unresolved: true},
	} {
		fixture.backend.neighbourhood = func(graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
			return graphhistory.NeighbourhoodResult{Nodes: []graphhistory.Node{{Ref: historyRef("web-0")}, node}}, nil
		}

		refused, refusedErr := fixture.service.Neighbourhood(context.Background(), GraphHistoryNeighbourhoodRequest{Target: historyTarget("web-0"), Up: 1})

		assert.Equal(t, "INTERNAL", codeOf(t, refusedErr), name+": a resource of which nothing is recorded has no state to compare")
		assert.Empty(t, refused.Nodes, name)
	}
}
