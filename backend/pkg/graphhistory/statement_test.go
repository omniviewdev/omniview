package graphhistory_test

import (
	"encoding/json"
	"maps"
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
	document["meta"] = map[string]any{"live": false, "complete": false, "notices": []any{}}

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
		"a notice in the meta, which holds none": func(t *testing.T, d map[string]any) {
			objectOf(t, d["meta"])["notices"] = []any{"1 population(s) were not observed"}
		},
		"a notice in the meta, spelt in another case": func(t *testing.T, d map[string]any) {
			objectOf(t, d["meta"])["Notices"] = []any{"a sentence"}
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

// A relationship of the graph says the sense it reads in, and, when keys made it, what joined its ends.

func viaOf(kind, value, rule, strength string) map[string]any {
	return map[string]any{"kind": kind, "value": value, "rule": rule, "strength": strength}
}

// pairViaOf is what joined the ends of a relationship that a rule of a pair of keys made: the first key as viaOf says it, and the second beside it.
func pairViaOf(withKind, withValue string) map[string]any {
	via := viaOf("kit.id", "v1", "kit-pair", "strong")
	via["with"] = map[string]any{"kind": withKind, "value": withValue}
	return via
}

func TestAStatementAnswerMayNameTheSenseOfARelationshipAndWhatJoinedItsEnds(t *testing.T) {
	for name, edge := range map[string]map[string]any{
		"a relationship that reads as it is stored":                       {"inverse": false, "sense": "forward"},
		"a relationship that reads against the way it is stored":          {"inverse": true, "sense": "inverse"},
		"a relationship that reads either way":                            {"inverse": false, "sense": "symmetric"},
		"a relationship that keys made":                                   {"inverse": false, "sense": "forward", "via": viaOf("kit.id", "v1", "kit-id", "strong")},
		"a relationship that a weak key made":                             {"inverse": true, "sense": "inverse", "via": viaOf("kit.id", "v1", "kit-id", "weak")},
		"a relationship that a pair of keys made":                         {"inverse": false, "sense": "symmetric", "via": pairViaOf("kit.other", "v2")},
		"a relationship of an implementation that does not say its sense": {"inverse": true},
	} {
		document := envelope()
		maps.Copy(edgeAt(t, document, 0), edge)

		require.NoError(t, answerOf(t, document).Validate(), name)
	}
}

func TestAStatementAnswerWhoseRelationshipsSaySomethingTheSeamDoesNotMeanIsRefused(t *testing.T) {
	for name, edge := range map[string]map[string]any{
		"a sense that is none of the three":                {"inverse": false, "sense": "sideways"},
		"a sense that is empty":                            {"inverse": false, "sense": ""},
		"an inverse sense that is not marked inverse":      {"inverse": false, "sense": "inverse"},
		"a forward sense that is marked inverse":           {"inverse": true, "sense": "forward"},
		"a symmetric sense that is marked inverse":         {"inverse": true, "sense": "symmetric"},
		"a via that names no kind":                         {"sense": "forward", "inverse": false, "via": viaOf("", "v1", "kit-id", "strong")},
		"a via that names no value":                        {"sense": "forward", "inverse": false, "via": viaOf("kit.id", "", "kit-id", "strong")},
		"a via that names no rule":                         {"sense": "forward", "inverse": false, "via": viaOf("kit.id", "v1", "", "strong")},
		"a via whose second key names no kind":             {"sense": "symmetric", "inverse": false, "via": pairViaOf("", "v2")},
		"a via whose second key names no value":            {"sense": "symmetric", "inverse": false, "via": pairViaOf("kit.other", "")},
		"a via whose second key is not an object":          {"sense": "symmetric", "inverse": false, "via": map[string]any{"kind": "kit.id", "value": "v1", "rule": "r", "strength": "strong", "with": "kit.other"}},
		"a via whose strength is none that the seam names": {"sense": "forward", "inverse": false, "via": viaOf("kit.id", "v1", "kit-id", "certain")},
		"a via whose kind holds a NUL byte":                {"sense": "forward", "inverse": false, "via": viaOf("kit\x00id", "v1", "kit-id", "strong")},
		"a via that is not an object":                      {"sense": "forward", "inverse": false, "via": "kit.id"},
		"a via that names a member in two spellings":       {"sense": "forward", "inverse": false, "via": map[string]any{"kind": "kit.id", "Kind": "kit.id", "value": "v1", "rule": "r", "strength": "strong"}},
		"a via that is given in two spellings":             {"sense": "forward", "inverse": false, "via": viaOf("kit.id", "v1", "kit-id", "strong"), "VIA": viaOf("kit.id", "v1", "kit-id", "strong")},
	} {
		document := envelope()
		maps.Copy(edgeAt(t, document, 0), edge)

		err := answerOf(t, document).Validate()

		require.ErrorIs(t, err, graphhistory.ErrStatementAnswer, name)
		require.NotErrorIs(t, err, graphhistory.ErrInvalid, name+": it is a fault of the implementation")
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

// A time of a node or a relationship that the history noticed only after a gap carries the start of that gap, with the meaning of
// Version.FromGap and ToGap. The host checks what can be checked of it.

const (
	gapStart  = "2026-11-17T02:00:00.000000Z"
	instantAt = "2026-11-17T02:14:00.000000Z"
	laterAt   = "2026-11-17T03:30:00.123456Z"
)

func TestAStatementAnswerMayMarkTheTimesOfANodeAndOfARelationshipAsBounds(t *testing.T) {
	for name, times := range map[string]map[string]any{
		"a state that began after a gap":                        {"valid_from": instantAt, "valid_from_gap": gapStart},
		"a state that ended after a gap":                        {"valid_from": gapStart, "valid_to": laterAt, "valid_to_gap": instantAt},
		"a state of which both times are bounds":                {"valid_from": instantAt, "valid_from_gap": gapStart, "valid_to": laterAt, "valid_to_gap": instantAt},
		"a gap that starts at the instant it qualifies":         {"valid_from": instantAt, "valid_from_gap": instantAt},
		"a state that was seen as it happened":                  {"valid_from": instantAt, "valid_to": laterAt},
		"a state that is current and has no time of its own":    {"valid_from": nil, "valid_to": nil, "valid_from_gap": nil},
		"a state that the history holds none of at the instant": {},
	} {
		document := envelope()
		for key, value := range times {
			nodeAt(t, document, 0)[key] = value
			edgeAt(t, document, 0)[key] = value
		}

		require.NoError(t, answerOf(t, document).Validate(), name)
	}
}

func TestAStatementAnswerWhoseTimesAreNotWhatTheSeamSaysIsRefused(t *testing.T) {
	for name, times := range map[string]map[string]any{
		"a gap for a beginning that is not given":                     {"valid_from_gap": gapStart},
		"a gap for an end that is not given":                          {"valid_from": instantAt, "valid_to_gap": gapStart},
		"a gap that starts after the beginning it qualifies":          {"valid_from": gapStart, "valid_from_gap": instantAt},
		"a gap that starts after the end it qualifies":                {"valid_from": gapStart, "valid_to": instantAt, "valid_to_gap": laterAt},
		"a gap that is not an instant":                                {"valid_from": instantAt, "valid_from_gap": "before"},
		"a gap that is empty":                                         {"valid_from": instantAt, "valid_from_gap": ""},
		"a gap in microseconds, as the history writes an instant":     {"valid_from": instantAt, "valid_from_gap": "1700000000000002"},
		"a gap with fewer than six fractional digits":                 {"valid_from": instantAt, "valid_from_gap": "2026-11-17T02:00:00Z"},
		"a gap with a zone that is not UTC":                           {"valid_from": instantAt, "valid_from_gap": "2026-11-17T02:00:00.000000+01:00"},
		"a gap on a day that does not exist":                          {"valid_from": instantAt, "valid_from_gap": "2026-02-30T02:00:00.000000Z"},
		"a beginning that is not canonical, with a gap":               {"valid_from": "2026-11-17T02:14:00Z", "valid_from_gap": gapStart},
		"a beginning that is not canonical, with none":                {"valid_from": "yesterday"},
		"an end that is not canonical":                                {"valid_from": instantAt, "valid_to": "2026-11-17 03:30:00"},
		"a gap that is a number":                                      {"valid_from": instantAt, "valid_from_gap": 1700000000000002},
		"a name spelled another way, with a gap that would be marked": {"valid_from": instantAt, "Valid_From_Gap": gapStart},
		"a name given in two spellings":                               {"valid_from": instantAt, "valid_from_gap": gapStart, "VALID_FROM_GAP": gapStart},
	} {
		for _, held := range []string{"node", "edge"} {
			document := envelope()
			target := nodeAt(t, document, 0)
			if held == "edge" {
				target = edgeAt(t, document, 0)
			}
			for key, value := range times {
				target[key] = value
			}

			err := answerOf(t, document).Validate()

			require.ErrorIs(t, err, graphhistory.ErrStatementAnswer, name+" of a "+held)
			require.NotErrorIs(t, err, graphhistory.ErrInvalid, name+": it is a fault of the implementation")
			require.NotContains(t, err.Error(), gapStart, name+": the text of a refusal holds nothing of the answer")
		}
	}
}
