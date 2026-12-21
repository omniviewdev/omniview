package graphtools

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
)

// copies is how many times the body of an answer is in the result of a call: as the text block and as the structured content. The room that [agentout.BodyBytesFrom] says is in the
// bytes of the result, so a size that an answer holds in its own bytes is paid for in both.
const copies = 2

// fitted sizes an answer for a reply: the compact JSON of the answer, whose cost in the result of the call (see [agentout.BodyCost]) is at most the room that the person's size leaves
// after the frame that the relay writes around it ([agentout.BodyBytesFrom]). An answer that is larger is cut by whole entries (see [result.cut]) and says what it left out. The text
// is the body only: the relay quotes it, once. It reports whether it cut.
func fitted(ctx context.Context, answer result) (string, bool, error) {
	room := agentout.BodyBytesFrom(ctx)
	// A statement may be much larger than a reply. Stop sizing its rows as soon as they alone exceed the room.
	statement, ok := answer.(*statementResult)
	if !ok || statement.measure(ctx, room) {
		text, err := encoded(answer)
		if err != nil {
			return "", false, err
		}
		if agentout.BodyCost([]byte(text)) <= room {
			return text, false, ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	if changes, following := answer.(*changesResult); following && changes.resume != nil {
		if err := changes.cutFollow(room); err != nil {
			return "", false, err
		}
	} else {
		rows := 0
		if statement, isStatement := answer.(*statementResult); isStatement {
			rows = len(statement.Rows)
		}
		answer.cut(room)
		if statement, isStatement := answer.(*statementResult); isStatement && rows > 0 && len(statement.Rows) == 0 {
			// Not even the first row fits: an answer with no row is not the answer to the statement.
			return "", false, refused("RESOURCE_LIMIT", "The answer is larger than a reply can hold, even cut. Ask for less.")
		}
	}
	text, err := encoded(answer)
	if err != nil {
		return "", false, err
	}
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	if agentout.BodyCost([]byte(text)) > room {
		return "", false, refused("RESOURCE_LIMIT", "The answer is larger than a reply can hold, even cut. Ask for less.")
	}
	return text, true, nil
}

// encoded is the compact JSON of an answer, written without the escapes of HTML so that a value of <none> reads as <none>. The text and the structured content of a reply are these bytes.
func encoded(answer result) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(answer); err != nil {
		return "", err
	}
	return string(bytes.TrimSuffix(buf.Bytes(), []byte("\n"))), nil // Encode ends what it writes with a newline
}

// sizeOf is how many bytes a value takes in the result of a call when it is an entry of a list of an answer: what its JSON costs ([agentout.BodyCost]) and the comma that follows
// it in each copy.
func sizeOf(v any) int {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return 0
	}
	return agentout.BodyCost(bytes.TrimSuffix(buf.Bytes(), []byte("\n"))) + copies*len(",")
}

// sizesOf is what each entry of a list takes in an answer.
func sizesOf[T any](entries []T) []int {
	sizes := make([]int, len(entries))
	for i := range entries {
		sizes[i] = sizeOf(&entries[i])
	}
	return sizes
}

// An omitted empty list is not part of the base reply. Charge its name,
// quotes, colon and brackets with its first entry, which already pays a comma.
func optionalSizes[T any](name string, entries []T) []int {
	sizes := sizesOf(entries)
	if len(sizes) > 0 {
		sizes[0] += agentout.BodyCost([]byte(`"` + name + `":[]`))
	}
	return sizes
}

// total is the sum of sizes.
func total(sizes []int) int {
	sum := 0
	for _, size := range sizes {
		sum += size
	}
	return sum
}

// room is what the lists of an answer may take: what is left of the budget when the answer has none, which it encodes with the counts of what it will say it left out.
func room(budget int, base any) int { return budget - sizeOf(base) }

// prefix is how many of the first entries a list may keep in avail bytes.
func prefix(sizes []int, avail int) int {
	kept, used := 0, 0
	for _, size := range sizes {
		if used+size > avail {
			break
		}
		used += size
		kept++
	}
	return kept
}

// roundRobin says how many of the first entries each list keeps in avail bytes when they share them: one entry of each list in turn, while the next of any fits, so that no list is cut to
// nothing while another keeps all.
func roundRobin(avail int, lists ...[]int) []int {
	kept := make([]int, len(lists))
	for progress := true; progress; {
		progress = false
		for i, sizes := range lists {
			if kept[i] < len(sizes) && sizes[kept[i]] <= avail {
				avail -= sizes[kept[i]]
				kept[i]++
				progress = true
			}
		}
	}
	return kept
}

// cutGraph keeps the first nodes of a graph that fit in avail bytes, which are the nearest to the first, with the edges among them.
func cutGraph(avail int, nodes []node, edges []edge) ([]node, []edge) {
	needs := make([]int, len(edges))
	for i := range edges {
		needs[i] = max(edges[i].From, edges[i].To) + 1
	}
	kept := graphPrefix(avail, sizesOf(nodes), sizesOf(edges), needs)
	links := make([]edge, 0, len(edges))
	for i := range edges {
		if needs[i] <= kept {
			links = append(links, edges[i])
		}
	}
	return nodes[:kept], links
}

// graphPrefix is how many of the first nodes of a graph fit in avail bytes with the edges among them: an edge is kept when both of its ends are. needs[i] is the number of nodes that the
// edge i needs to be kept, which is one more than the position of its later end.
func graphPrefix(avail int, nodes, edges, needs []int) int {
	byNeed := make([]int, len(nodes)+1)
	for i, need := range needs {
		if need <= len(nodes) {
			byNeed[need] += edges[i]
		}
	}
	kept, used := 0, 0
	for i, size := range nodes {
		used += size + byNeed[i+1]
		if used > avail {
			break
		}
		kept = i + 1
	}
	return kept
}
