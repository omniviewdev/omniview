package graphhistory_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// A statement is the one read whose answer the host does not build, so the host holds it to what the seam says it holds: the
// translations that an implementation owes (the sense of a relationship, a label recorded by name only) are made, and what is
// left is checked, never made good.

// answerOf returns the answer to a statement whose envelope is the document, in the version of the seam.
func answerOf(t *testing.T, document map[string]any) graphhistory.StatementResult {
	t.Helper()
	encoded, err := json.Marshal(document)
	require.NoError(t, err)
	return graphhistory.StatementResult{EnvelopeVersion: graphhistory.StatementEnvelopeVersion, Envelope: encoded}
}

// objectOf, listOf, nodeAt, edgeAt and rowAt reach the members of a document that a test changes.
func objectOf(t *testing.T, value any) map[string]any {
	t.Helper()
	object, ok := value.(map[string]any)
	require.True(t, ok, "an object")
	return object
}

func listOf(t *testing.T, value any) []any {
	t.Helper()
	list, ok := value.([]any)
	require.True(t, ok, "a list")
	return list
}

func nodeAt(t *testing.T, document map[string]any, index int) map[string]any {
	t.Helper()
	return objectOf(t, listOf(t, objectOf(t, document["graph"])["nodes"])[index])
}

func edgeAt(t *testing.T, document map[string]any, index int) map[string]any {
	t.Helper()
	return objectOf(t, listOf(t, objectOf(t, document["graph"])["edges"])[index])
}

func rowAt(t *testing.T, document map[string]any, index int) []any {
	t.Helper()
	return listOf(t, listOf(t, document["rows"])[index])
}

// envelope is an answer that keeps every rule: a column of names, one of label values, one of resources, a graph with a node that
// carries a label by name only and an edge that reads against the direction it is stored in.
func envelope() map[string]any {
	return map[string]any{
		"version": graphhistory.StatementEnvelopeVersion,
		"columns": []any{
			map[string]any{"name": "p.name", "type": "string"},
			map[string]any{"name": "p.labels.owner", "type": graphhistory.ColumnLabel},
			map[string]any{"name": "p", "type": "node"},
		},
		"rows": []any{
			[]any{map[string]any{"string": "web-1"}, map[string]any{"string": "payments"}, map[string]any{"node": 0}},
			[]any{map[string]any{"string": "web-2"}, map[string]any{"withheld": true}, map[string]any{"node": 0}},
			[]any{map[string]any{"string": "web-3"}, nil, map[string]any{"node": 0}},
		},
		"graph": map[string]any{
			"nodes": []any{map[string]any{
				"ref":             map[string]any{"env": "environment-1", "kind": "pods", "scope": "namespace=shop", "name": "web-1"},
				"labels":          map[string]any{"app": "web", "tier": ""},
				"withheld_labels": []any{"owner"},
			}},
			"edges": []any{map[string]any{"type": "owns", "label": "owned by", "inverse": true}},
		},
		"meta": map[string]any{"live": true, "complete": true},
	}
}

func TestAStatementAnswerThatKeepsTheRulesOfTheSeamIsValid(t *testing.T) {
	require.NoError(t, answerOf(t, envelope()).Validate())

	assert.Equal(t, 1, graphhistory.StatementEnvelopeVersion, "the window reads version 1")
}

func TestAStatementAnswerMayHoldTextThatIsNotALabelAnyWayItIsWritten(t *testing.T) {
	document := envelope()
	// A text of an attribute or a message is not a label: a new line, a tab and a control character are what it holds.
	document["rows"] = append(listOf(t, document["rows"]), []any{map[string]any{"string": "line one\nline two\t\x01"}, nil, nil})
	document["meta"] = map[string]any{"live": false, "complete": false, "notices": []any{"a sentence\nof the implementation"}}

	require.NoError(t, answerOf(t, document).Validate(), "only the cells and members that the seam types as labels are checked for control characters")
}

func TestAStatementAnswerThatDoesNotKeepTheRulesIsRefusedAsFaultOfTheImplementation(t *testing.T) {
	damage := map[string]func(*testing.T, map[string]any){
		"a label of a node whose value holds a control character": func(t *testing.T, d map[string]any) {
			nodeAt(t, d, 0)["labels"] = map[string]any{"app": "web", "owner": "pay\x01ments"}
		},
		"a label of a node whose value holds a tab": func(t *testing.T, d map[string]any) {
			nodeAt(t, d, 0)["labels"] = map[string]any{"app": "a\tb"}
		},
		"the label of a relationship that holds a control character": func(t *testing.T, d map[string]any) {
			edgeAt(t, d, 0)["label"] = "owned\x01by"
		},
		"the label of a relationship that holds DEL": func(t *testing.T, d map[string]any) {
			edgeAt(t, d, 0)["label"] = "owned\x7fby"
		},
		"a cell of a column of labels that holds a control character": func(t *testing.T, d map[string]any) {
			rowAt(t, d, 0)[1] = map[string]any{"string": "pay\x01ments"}
		},
		"a cell of a column of labels that is not a text or a label recorded by name only": func(t *testing.T, d map[string]any) {
			rowAt(t, d, 0)[1] = map[string]any{"int": 3}
		},
		"a label recorded by name only that says it is not": func(t *testing.T, d map[string]any) {
			rowAt(t, d, 1)[1] = map[string]any{"withheld": false}
		},
		"a cell of labels with two members": func(t *testing.T, d map[string]any) {
			rowAt(t, d, 0)[1] = map[string]any{"string": "payments", "withheld": true}
		},
		"a cell of labels with no member": func(t *testing.T, d map[string]any) {
			rowAt(t, d, 0)[1] = map[string]any{}
		},
		"a label that is recorded and recorded by name only": func(t *testing.T, d map[string]any) {
			nodeAt(t, d, 0)["withheld_labels"] = []any{"app"}
		},
		"a label recorded by name only twice": func(t *testing.T, d map[string]any) {
			nodeAt(t, d, 0)["withheld_labels"] = []any{"owner", "owner"}
		},
		"a row with fewer cells than the answer has columns": func(t *testing.T, d map[string]any) {
			listOf(t, d["rows"])[0] = rowAt(t, d, 0)[:2]
		},
		"a row with more cells than the answer has columns": func(t *testing.T, d map[string]any) {
			listOf(t, d["rows"])[0] = append(rowAt(t, d, 0), nil)
		},
		"a column of a type the seam does not name": func(t *testing.T, d map[string]any) {
			objectOf(t, listOf(t, d["columns"])[0])["type"] = "relationship"
		},
		"an envelope of another version than the answer": func(_ *testing.T, d map[string]any) {
			d["version"] = graphhistory.StatementEnvelopeVersion + 1
		},
	}
	for name, change := range damage {
		document := envelope()
		change(t, document)
		err := answerOf(t, document).Validate()
		require.ErrorIs(t, err, graphhistory.ErrStatementAnswer, name)
		require.NotErrorIs(t, err, graphhistory.ErrInvalid, name+": an answer that breaks the seam is no fault of the request")
	}

	other := answerOf(t, envelope())
	other.EnvelopeVersion = graphhistory.StatementEnvelopeVersion + 1
	require.ErrorIs(t, other.Validate(), graphhistory.ErrStatementAnswer, "an answer of a version the host does not read")

	for name, text := range map[string]string{"empty": "", "text": "not json", "a list": "[]", "null": "null", "columns that are not a list": `{"version":1,"columns":3}`} {
		require.ErrorIs(t, graphhistory.StatementResult{EnvelopeVersion: 1, Envelope: json.RawMessage(text)}.Validate(), graphhistory.ErrStatementAnswer, name)
	}
}

func TestTheTextOfARefusalOfAStatementAnswerSaysTheRuleAndNothingOfTheAnswer(t *testing.T) {
	const secret = "s3cr3t-value"
	document := envelope()
	nodeAt(t, document, 0)["labels"] = map[string]any{"token": secret + "\x01"}

	err := answerOf(t, document).Validate()

	require.ErrorIs(t, err, graphhistory.ErrStatementAnswer)
	assert.NotContains(t, err.Error(), secret, "the host logs this text, and it holds nothing the answer held")
	assert.NotContains(t, err.Error(), "\x01")
	assert.NotContains(t, err.Error(), "token", "nor the key of a label")
}
