package actions

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// An answer is one value written once: the same compact JSON is the text of the reply and its structured content, so that the relay, which prints the structured content, and a
// reader of the text see one answer.
func TestAJSONReplyIsOneCompactAnswerAsTextAndAsStructuredContent(t *testing.T) {
	reply, err := MCPJSONReply(map[string]any{"b": []int{1, 2}, "a": "x<y"})
	require.NoError(t, err)
	want, err := json.Marshal(map[string]any{"b": []int{1, 2}, "a": "x<y"})
	require.NoError(t, err)
	require.Equal(t, []MCPText{{Text: string(want)}}, reply.Content)
	require.JSONEq(t, string(want), string(reply.StructuredContent))
	require.Equal(t, reply.Content[0].Text, string(reply.StructuredContent), "one copy of the answer, written once")
	require.False(t, reply.IsError)
	require.Empty(t, reply.ErrorCode)
}

func TestAJSONReplyOfAValueThatCannotBeWrittenIsAnErrorAndNoReply(t *testing.T) {
	reply, err := MCPJSONReply(make(chan int))
	require.Error(t, err)
	require.Nil(t, reply)
}

func TestAnErrorReplyIsOneFormattedBlockMarkedAsAnError(t *testing.T) {
	reply := MCPErrorReply("%s: %d", "FORBIDDEN", 3)
	require.Equal(t, []MCPText{{Text: "FORBIDDEN: 3"}}, reply.Content)
	require.True(t, reply.IsError)
	require.Empty(t, reply.StructuredContent)
	require.Empty(t, reply.ErrorCode)
}
