package graphtools

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// testFrame stands for what the relay writes around the body of an answer: a little more than the envelope, the names of the members and the provenance.
const testFrame = 320

// sized is the context of a call of an agent whose person set size, with the frame that the relay leaves around the body.
func sized(size int) context.Context {
	return agentout.WithFrameBytes(agentout.WithResponseBytes(agent(), size), testFrame)
}

func costSizes() []int {
	return []int{agentout.MinPersonBytes, agentout.DefaultResponseBytes, agentout.MaxResponseBytes}
}

// A reply of the family is the answer and nothing else: the family does not quote it, and its text is the JSON of its structured content. The relay frames it.
func TestTheFamilysReplyIsTheAnswerAndNotItsEnvelope(t *testing.T) {
	w := newWorld(t, false)
	for _, call := range []struct {
		verb string
		args map[string]any
	}{
		{"history", map[string]any{"target": podArg("web-0")}},
		{"neighbourhood", map[string]any{"target": resourceArg("replicasets", "rs-1", ""), "down": 1}},
	} {
		reply := w.call(call.verb, call.args)
		text := quoted(reply)
		require.NotContains(t, text, "<omniview-data", call.verb)
		require.JSONEq(t, structured(t, reply), text, call.verb)
		require.Equal(t, structured(t, reply), text, "the same bytes, compact: %s", call.verb)
	}
}

// An answer is cut by what it costs in the result of the call, which holds it twice: as text, escaped, and as structured content. At each size the body costs at most the
// room that the size leaves after the frame, and it keeps whole entries until the next would not fit, so a larger size keeps more.
func TestAnAnswerIsCutToWhatItCostsInTheResult(t *testing.T) {
	w := newWorld(t, false)
	w.addCrowd(graphquery.MaxNeighbourhoodNodes, 0)
	arguments := map[string]any{"target": resourceArg("replicasets", "rs-big", ""), "down": 1}
	kept := make([]int, 0, 3)
	for _, size := range costSizes() {
		ctx := sized(size)
		reply := w.callAs(ctx, "neighbourhood", arguments)
		read := answer(t, reply)
		room := agentout.BodyBytesFrom(ctx)
		cost := agentout.BodyCost([]byte(quoted(reply)))
		require.LessOrEqual(t, cost, room, "at %d", size)
		nodes := asList(t, read["nodes"])
		kept = append(kept, len(nodes))
		left := 0
		if omitted, cut := read["omitted"]; cut {
			left = asNumber(t, asObject(t, omitted)["nodes"])
			require.Greater(t, cost, room*9/10, "a cut answer fills the room, at %d", size)
		}
		require.Equal(t, int(graphquery.MaxNeighbourhoodNodes), len(nodes)+left, "every node is kept or counted, at %d", size)
		for _, e := range asList(t, read["edges"]) {
			require.Less(t, asNumber(t, asObject(t, e)["from"]), len(nodes), "an edge is kept with both of its nodes")
			require.Less(t, asNumber(t, asObject(t, e)["to"]), len(nodes))
		}
	}
	require.Less(t, kept[0], kept[1], "a larger size keeps more: %v", kept)
	require.Less(t, kept[1], kept[2], "a larger size keeps more: %v", kept)
	require.Less(t, kept[0], int(graphquery.MaxNeighbourhoodNodes), "the least size cannot hold 250 nodes: %v", kept)
}

// A call without a size from the relay is the least size and not the one that the family used to hold to: it never reads a constant of its own.
func TestACallWithoutASizeIsAnsweredAtTheLeast(t *testing.T) {
	w := newWorld(t, false)
	w.addCrowd(graphquery.MaxNeighbourhoodNodes, 0)
	arguments := map[string]any{"target": resourceArg("replicasets", "rs-big", ""), "down": 1}
	bare := w.callAs(invocation.ForAgent(session).Context(context.Background()), "neighbourhood", arguments)
	usual := w.callAs(agent(), "neighbourhood", arguments)
	require.LessOrEqual(t, agentout.BodyCost([]byte(quoted(bare))), agentout.MinPersonBytes)
	require.Less(t, len(asList(t, answer(t, bare)["nodes"])), len(asList(t, answer(t, usual)["nodes"])))
}

// The cost of a row of a statement is what the row adds to the result, whatever the kind of its cells: the brackets, the commas, and each cell as the standard library writes it, in both
// copies. A tagged cell is an object whose key is quoted, and the text copy escapes both quotes.
func TestTheCostOfARowIsWhatItAddsToTheResult(t *testing.T) {
	cells := []graphquery.Cell{
		{}, {Tag: graphquery.CellInt, Value: json.RawMessage(`1`)}, {Tag: graphquery.CellFloat, Value: json.RawMessage(`1.5`)}, {Tag: graphquery.CellBool, Value: json.RawMessage(`true`)},
		{Tag: graphquery.CellString, Value: json.RawMessage(`"a \"quoted\" <b>&amp; word"`)}, {Tag: graphquery.CellTime, Value: json.RawMessage(`"2026-11-17T02:14:00.000000Z"`)},
		{Tag: graphquery.CellJSON, Value: json.RawMessage(`{"k":["v",1]}`)}, {Tag: graphquery.CellList, Value: json.RawMessage(`[1,2]`)}, {Tag: graphquery.CellMap, Value: json.RawMessage(`{"a":1}`)},
		{Tag: graphquery.CellNode, Value: json.RawMessage(`3`)}, {Tag: graphquery.CellEdge, Value: json.RawMessage(`4`)}, {Tag: graphquery.CellPath, Value: json.RawMessage(`[0,1]`)},
		{Tag: graphquery.CellWithheld, Value: json.RawMessage(`true`)},
	}
	for _, cell := range cells {
		for _, row := range [][]graphquery.Cell{{cell}, {cell, cell}} {
			var written bytes.Buffer
			enc := json.NewEncoder(&written)
			enc.SetEscapeHTML(false) // as the family writes an answer
			require.NoError(t, enc.Encode(row))
			encoded := bytes.TrimSuffix(written.Bytes(), []byte("\n"))
			require.Equal(t, agentout.BodyCost(encoded)+copies*len(","), statementRowBytes(t.Context(), row, 1<<30), "%s", encoded)
		}
	}
}

// A first row that is larger than the room is not an answer with no rows: it is the refusal of the family, as any answer that cannot be cut to the room is.
func TestAStatementWhoseFirstRowDoesNotFitIsRefused(t *testing.T) {
	complete := true
	row := []graphquery.Cell{{Tag: graphquery.CellString, Value: json.RawMessage(`"` + strings.Repeat("x", 2*agentout.MinPersonBytes) + `"`)}}
	answer := &statementResult{Rows: [][]graphquery.Cell{row}, Complete: &complete, ends: make([]statementPrefix, 1)}
	_, _, err := fitted(sized(agentout.MinPersonBytes), answer)
	var refusal refusalError
	require.ErrorAs(t, err, &refusal)
	require.Equal(t, "RESOURCE_LIMIT", refusal.code)
}

// An answer that is still larger than the room when it is cut as far as it goes is the refusal of the family, in its words, and nothing of the answer. A frame that leaves no room
// is such a case for every answer.
func TestAnAnswerThatCannotBeCutToTheRoomIsRefusedInTheFamilysWords(t *testing.T) {
	var chain result = &pathResult{Found: true, Nodes: []node{{resource: resource{Name: strings.Repeat("x", 100)}}}}
	_, _, err := fitted(agentout.WithFrameBytes(sized(agentout.MinPersonBytes), 1<<20), chain)
	var refusal refusalError
	require.ErrorAs(t, err, &refusal)
	require.Equal(t, "RESOURCE_LIMIT", refusal.code)
}
