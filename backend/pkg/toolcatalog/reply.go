package toolcatalog

import (
	"encoding/json"
	"fmt"
)

// Reply is a finite reply of a tool that the host runs or relays: a host family's tool, or a plugin's action run for an agent.
type Reply struct {
	Content           []Text
	StructuredContent json.RawMessage
	IsError           bool
	ErrorCode         string
}

// Text is one block of text of a reply.
type Text struct{ Text string }

// ErrorReply is a failure: the formatted text as one block.
func ErrorReply(format string, args ...any) *Reply {
	return &Reply{Content: []Text{{Text: fmt.Sprintf(format, args...)}}, StructuredContent: nil, IsError: true, ErrorCode: ""}
}

// JSONReply is the reply of an answer: the compact JSON of v as the text block and as the structured content.
func JSONReply(v any) (*Reply, error) {
	compact, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("marshal tool result: %w", err)
	}
	return &Reply{Content: []Text{{Text: string(compact)}}, StructuredContent: compact, IsError: false, ErrorCode: ""}, nil
}
