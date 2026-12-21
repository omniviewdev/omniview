package mcprelay

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
)

// The proof of AC1, as one scenario, through the live relay and a client of the SDK, with the fixture plugin, the real graph family and the real dev family:
//
//  1. a client reads the instructions, and every tool name they give is a tool that its session lists;
//  2. it calls one tool of each kind, and each reply is one envelope, within the size, valid against the tool's output schema;
//  3. a collection over the size says what it cut and the budget that cut it;
//  4. the person raises the size (the question is put to the native window and the fake approver agrees), and the same call returns more;
//  5. the source of the instructions changes: a second client gets the new text, the first keeps the old one and is still told that the tools changed;
//  6. the first client's next calls are admitted and refused exactly as the second's are.
//
// Each step is covered by a test of its own elsewhere. This one holds them together, in the order that an agent meets them.
func TestAC1Proof(t *testing.T) {
	source := &fakeInstructions{}
	w := newConformanceWorld(t, false, func(o *Options) { o.Instructions = source })
	settle(w.h.relay)
	calls := map[string]conformanceCall{}
	for _, call := range w.conformanceCalls() {
		calls[call.name] = call
	}

	firstChanges := newListChanges()
	first := w.h.connect(t, firstChanges.options())
	instructions := first.InitializeResult().Instructions
	listed := listedBy(t, first)
	validators := map[string]*jsonschema.Resolved{}
	for name, tool := range listed {
		validators[name] = outputValidator(t, tool)
	}

	// 1. The instructions name only tools that the session lists.
	require.Equal(t, hostText(), instructions, "with no plugin text, the instructions are the host's text alone")
	checked := 0
	for _, match := range toolPattern.FindAllStringSubmatch(instructions, -1) {
		form := strings.ReplaceAll(match[1], "<plugin>", "fixture")
		if strings.Contains(form, "<") {
			continue // a placeholder form, such as omniview_<area>_<verb>
		}
		checked++
		if prefix, isPattern := strings.CutSuffix(form, "*"); isPattern {
			require.True(t, hasPrefixIn(listed, prefix), "%s matches no tool of the session", match[1])
			continue
		}
		require.Contains(t, listed, form, "%s is not a tool of the session", match[1])
	}
	require.Equal(t, 5, checked, "every concrete form in the instructions was checked")
	// The size paragraph says what the code does: the default size, what a cut reply says, and how to ask for less.
	require.Contains(t, instructions, "32 KiB by default", "the default size is the one of the code")
	require.Contains(t, instructions, "`truncated`")
	require.Contains(t, instructions, "`omitted`")
	require.Contains(t, instructions, "`resource_type`")
	require.Contains(t, instructions, `{"after":"<next>"}`)
	require.Contains(t, instructions, `{"action":"<id>"}`)
	require.Contains(t, instructions, "`limit`")
	require.Contains(t, instructions, "`cut`")
	require.Contains(t, instructions, "An action has run when its answer is cut: never run it again to see more", "the ask-again guidance is for reads only")
	require.Contains(t, instructions, "`problemsOmitted` or `omitted`", "a development action reports what it left out by one of these names, the smallest answer by the second")
	require.Contains(t, instructions, "a graph read says `omitted`; a development read says `omitted` or `problemsOmitted`", "a development read does not always say omitted")
	require.Contains(t, instructions, "a line too long to show ends in ` [cut]`", "one oversized log line is returned cut, with no count")
	require.Contains(t, instructions, "`cut.omitted` counts them", "in a connection list, omitted counts the rows that were shortened")
	require.Contains(t, instructions, "it is `truncated` with the `budget` and an `ask`", "a connection list whose ids and names do not fit is the notice, which has all three")
	require.Equal(t, 32<<10, agentout.DefaultResponseBytes, "the number that the paragraph gives")
	require.LessOrEqual(t, len(instructions), hostTextMax)

	// 2. One tool of each kind, at the default size: one envelope, within the size, valid against its output schema.
	require.NoError(t, w.h.service.SetResponseBytes(w.h.settingsCtx, agentout.DefaultResponseBytes))
	for _, name := range []string{
		"a host tool with an output schema", "a plugin action", "a plugin action that answers text", "the connections of a plugin", "the catalog", "a collection", "one record",
		"events", "health", "metrics", "logs", "dev logs", "dev problems", "graph find", "graph catalog",
	} {
		call, ok := calls[name]
		require.True(t, ok, "the table has a row %q", name)
		reply := w.callOn(t, first, call)
		require.False(t, requireReply(t, call, reply, agentout.DefaultResponseBytes, validators), "%s is not refused for its size", name)
		require.False(t, reply.IsError, name)
		require.Len(t, reply.Content, 1, "%s: one block of text, which is one envelope", name)
	}

	// 3. A collection over the size says what it cut and the budget that cut it.
	collection := calls["a collection"]
	small := collectionAt(t, w, first, collection, agentout.MinPersonBytes)
	require.NotNil(t, small.Cut, "500 records do not fit 8 KiB")
	require.True(t, small.Cut.Truncated)
	require.Equal(t, agentout.MinPersonBytes, small.Cut.Budget.ResponseBytes, "it names the budget that cut it")
	require.Positive(t, small.Cut.Omitted)
	require.Equal(t, askSmallerLimit, small.Cut.Ask)
	require.Nil(t, small.Continuation, "a cut page has no continuation: it would skip records")
	require.Len(t, small.Records, small.Returned)
	require.Equal(t, 500, small.Returned+small.Cut.Omitted, "every record that was read is shown or counted")

	// 4. The person raises the size. The question is put to the native window, the fake approver agrees, and the same call returns more.
	// The recording approver stays installed to the end of the size steps, so that what it was not asked is a fact and not a side effect of another approver.
	person := &askedBroker{answer: true}
	harnessBroker := w.h.relay.broker
	w.h.relay.broker = person.broker()
	require.NoError(t, w.h.service.SetResponseBytes(w.h.settingsCtx, agentout.MaxResponseBytes))
	asked := person.questions()
	require.Len(t, asked, 1, "raising the size asks the person once")
	require.Equal(t, settingsConfirmationPrefix+"response-bytes", asked[0].MCPName)
	large := collectionAt(t, w, first, collection, agentout.MaxResponseBytes)
	require.Greater(t, large.Returned, small.Returned, "a larger size shows more of the same call")
	require.Equal(t, 500, large.Returned+cutOmitted(large), "every record that was read is shown or counted at the larger size too")

	// 5. The source of the instructions changes. A second client gets the new text; the first keeps its own and is still told that the tools changed.
	require.NoError(t, w.h.service.SetResponseBytes(w.h.settingsCtx, agentout.DefaultResponseBytes))
	require.Len(t, person.questions(), 1, "lowering asked no one")
	require.NoError(t, w.h.service.SetResponseBytes(w.h.settingsCtx, 65536))
	require.Len(t, person.questions(), 2, "the control: a raise is asked, so the recording approver would have seen a question for the lowering")
	require.NoError(t, w.h.service.SetResponseBytes(w.h.settingsCtx, agentout.DefaultResponseBytes))
	require.Len(t, person.questions(), 2, "lowering again asked no one")
	w.h.relay.broker = harnessBroker
	source.set(fixtureText("Read the catalog first."))
	settle(w.h.relay)
	changed := composedFor("Read the catalog first.")
	require.NotEqual(t, instructions, changed)

	secondChanges := newListChanges()
	second := w.h.connect(t, secondChanges.options())
	require.Equal(t, changed, second.InitializeResult().Instructions, "a client that connects after the change gets the new text")
	require.Equal(t, instructions, first.InitializeResult().Instructions, "the first client keeps the text that it started with")
	require.ElementsMatch(t, namesOf(listed), namesOf(listedBy(t, second)), "the new generation starts with every tool that is published")

	drain(firstChanges.tools)
	drain(secondChanges.tools)
	require.NoError(t, w.h.service.SetToolOverride(w.h.settingsCtx, Scope{}, "alpha_ping", ToolOverride{Enabled: new(false)}))
	told(t, firstChanges.tools, "tools/list_changed on the first client, whose generation is no longer the newest")
	told(t, secondChanges.tools, "tools/list_changed on the second client")

	// 6. The first client is admitted and refused exactly as the second is.
	find := calls["graph find"]
	require.Equal(t, withoutCursor(t, w.callOn(t, first, find)), withoutCursor(t, w.callOn(t, second, find)), "the same call, admitted by both, answers the same")
	ping := &mcp.CallToolParams{Name: "alpha_ping", Arguments: map[string]any{}}
	refused := func(session *mcp.ClientSession) string {
		result, err := session.CallTool(t.Context(), ping)
		if err != nil {
			return err.Error()
		}
		require.True(t, result.IsError, "a tool that the person switched off is not run")
		return blockText(t, result.Content[0])
	}
	require.Equal(t, refused(second), refused(first), "a tool that policy now refuses is refused to the old session as to the new")
	require.NotContains(t, listedBy(t, first), "alpha_ping")
}

// withoutCursor is the data of a reply as a value, without the cursor, which is bound to the session that was given it.
func withoutCursor(t *testing.T, reply *mcp.CallToolResult) map[string]any {
	t.Helper()
	require.False(t, reply.IsError, "%v", reply.Content)
	var data map[string]any
	require.NoError(t, json.Unmarshal([]byte(dataIn(t, blockText(t, reply.Content[0]))), &data))
	delete(data, "cursor")
	return data
}

// collectionAnswer is the structured content of a collection call: what it shows and what it says it cut.
type collectionAnswer struct {
	Records      []json.RawMessage `json:"records"`
	Returned     int               `json:"returned"`
	Continuation *string           `json:"continuation"`
	Cut          *cutNotice        `json:"cut"`
}

// collectionAt makes the collection call at the size. A size that it sets is a lowering, or the size that the test has raised to already, so it asks no one.
func collectionAt(t *testing.T, w *conformanceWorld, session *mcp.ClientSession, call conformanceCall, size int) collectionAnswer {
	t.Helper()
	require.NoError(t, w.h.service.SetResponseBytes(w.h.settingsCtx, size))
	reply := w.callOn(t, session, call)
	require.False(t, reply.IsError, "%v", reply.Content)
	require.LessOrEqual(t, wireSize(t, reply)+resultTypeReserve, size)
	raw, err := json.Marshal(reply.StructuredContent)
	require.NoError(t, err)
	var answer collectionAnswer
	require.NoError(t, json.Unmarshal(raw, &answer))
	return answer
}

func cutOmitted(a collectionAnswer) int {
	if a.Cut == nil {
		return 0
	}
	return a.Cut.Omitted
}

func hasPrefixIn(listed map[string]*mcp.Tool, prefix string) bool {
	for name := range listed {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func namesOf(listed map[string]*mcp.Tool) []string {
	names := make([]string, 0, len(listed))
	for name := range listed {
		names = append(names, name)
	}
	return names
}

// drain empties a channel of notifications that are already there.
func drain(ch <-chan struct{}) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}
