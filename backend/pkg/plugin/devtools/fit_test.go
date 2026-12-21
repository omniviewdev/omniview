package devtools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/devserver"
)

// callSized runs a tool as the relay does for a person who set size, with the bytes that the relay leaves around the body of the answer.
func callSized(t *testing.T, tools *Tools, size int, name, arguments string) json.RawMessage {
	t.Helper()
	tool, ok := toolsByName(tools)[name]
	require.True(t, ok, "no tool %s", name)
	ctx := agentout.WithFrameBytes(agentout.WithResponseBytes(context.Background(), size), 320)
	result, err := tool.Handler(ctx, json.RawMessage(arguments))
	require.NoError(t, err)
	require.NotNil(t, result.MCPReply)
	require.False(t, result.IsError, text(result))
	return result.StructuredContent
}

func roomOf(size int) int {
	return agentout.BodyBytesFrom(agentout.WithFrameBytes(agentout.WithResponseBytes(context.Background(), size), 320))
}

type shownLogs struct {
	Entries []devserver.LogEntry `json:"entries"`
	Next    uint64               `json:"next"`
	More    bool                 `json:"more"`
	Omitted int                  `json:"omitted"`
}

func loggingTools(t *testing.T, lines int) *Tools {
	t.Helper()
	host := newFakeHost(devPlugin("p", "Plugin", "resource"))
	for seq := range uint64(lines) {
		host.logs["p"] = append(host.logs["p"], devserver.LogEntry{Seq: seq + 1, Source: "go-build", Message: strings.Repeat("m", 150)})
	}
	service, _ := newService(t, host)
	return service.MCPTools()
}

// The newest lines are the ones that a read of the end of the output asks for: an answer that is more than the room keeps the newest whole lines, says how many older ones it left out,
// and still says where the newest line is. At each size the answer costs at most the room, and a larger size keeps more.
func TestTheEndOfTheOutputIsCutToTheRoomKeepingTheNewestLines(t *testing.T) {
	tools := loggingTools(t, 1500)
	kept := make([]int, 0, 3)
	for _, size := range []int{agentout.MinPersonBytes, agentout.DefaultResponseBytes, agentout.MaxResponseBytes} {
		body := callSized(t, tools, size, toolLogs, `{"plugin_id":"p","limit":1000}`)
		require.LessOrEqual(t, agentout.BodyCost(body), roomOf(size), "at %d", size)
		var answer shownLogs
		require.NoError(t, json.Unmarshal(body, &answer))
		require.Equal(t, 1000, len(answer.Entries)+answer.Omitted, "every line that was read is shown or counted, at %d", size)
		require.Equal(t, uint64(1500), answer.Entries[len(answer.Entries)-1].Seq, "the newest line is kept, at %d", size)
		require.Equal(t, uint64(1500), answer.Next)
		require.False(t, answer.More)
		for i := 1; i < len(answer.Entries); i++ {
			require.Equal(t, answer.Entries[i-1].Seq+1, answer.Entries[i].Seq, "the lines kept are in a run, at %d", size)
		}
		kept = append(kept, len(answer.Entries))
		if answer.Omitted > 0 {
			require.Greater(t, agentout.BodyCost(body), roomOf(size)*9/10, "a cut answer fills the room, at %d", size)
		}
	}
	require.Less(t, kept[0], kept[1])
	require.Less(t, kept[1], kept[2])
}

// A reader that follows the output asks for the lines after the last one it has: an answer that is more than the room keeps the first lines after it, and its cursor is the last line it
// kept, so that the next read starts at the first line that was left out.
func TestAFollowOfTheOutputIsCutToTheRoomAndItsCursorSkipsNothing(t *testing.T) {
	tools := loggingTools(t, 1500)
	body := callSized(t, tools, agentout.MinPersonBytes, toolLogs, `{"plugin_id":"p","after":0,"limit":1000}`)
	var answer shownLogs
	require.NoError(t, json.Unmarshal(body, &answer))
	require.NotEmpty(t, answer.Entries)
	require.Less(t, len(answer.Entries), 1000)
	require.Equal(t, uint64(1), answer.Entries[0].Seq)
	require.Equal(t, answer.Entries[len(answer.Entries)-1].Seq, answer.Next, "the cursor is the last line shown")
	require.True(t, answer.More, "the host holds lines after it")
	require.Equal(t, 1000-len(answer.Entries), answer.Omitted)
	require.LessOrEqual(t, agentout.BodyCost(body), roomOf(agentout.MinPersonBytes))
}

// An answer that fits is the answer it was: no member says that anything was left out.
func TestAnAnswerThatFitsSaysNothingWasLeftOut(t *testing.T) {
	tools := loggingTools(t, 10)
	body := callSized(t, tools, agentout.MinPersonBytes, toolLogs, `{"plugin_id":"p"}`)
	require.NotContains(t, string(body), "omitted")
	var answer shownLogs
	require.NoError(t, json.Unmarshal(body, &answer))
	require.Len(t, answer.Entries, 10)
}

// The problems of a plugin are cut by whole problems, the first ones kept, and the answer says how many it left out.
func TestTheProblemsOfAPluginAreCutToTheRoom(t *testing.T) {
	host := newFakeHost(devPlugin("p", "Plugin", "resource"))
	for i := range 400 {
		host.problems["p"] = append(host.problems["p"], devserver.Problem{Source: "go-build", Severity: "error", Message: strings.Repeat("e", 120), Line: i + 1})
	}
	service, _ := newService(t, host)
	tools := service.MCPTools()
	body := callSized(t, tools, agentout.MinPersonBytes, toolProblems, `{"plugin_id":"p"}`)
	require.LessOrEqual(t, agentout.BodyCost(body), roomOf(agentout.MinPersonBytes))
	var answer struct {
		Problems []devserver.Problem `json:"problems"`
		Omitted  int                 `json:"omitted"`
	}
	require.NoError(t, json.Unmarshal(body, &answer))
	require.NotEmpty(t, answer.Problems)
	require.Equal(t, 400, len(answer.Problems)+answer.Omitted)
	require.Equal(t, 1, answer.Problems[0].Line, "the first problems are kept")
}
