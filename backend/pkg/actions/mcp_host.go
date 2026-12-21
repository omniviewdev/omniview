package actions

import (
	"context"
	"encoding/json"
	"fmt"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// MCPHostTool is a trusted host family's finite MCP tool. Plugin tools never
// use this handler or supply its native outcome.
type MCPHostTool struct {
	sdkaction.Descriptor
	Handler MCPHostHandler
	// NativeOperations are the host service operations the dispatched tool
	// may ask the invocation boundary to admit, and no others. The first is the
	// one its call is recorded under. Empty grants no native read.
	NativeOperations []string
}

// MCPHostHandler receives an admitted native context and finite arguments.
type MCPHostHandler func(context.Context, json.RawMessage) (MCPHostResult, error)

// MCPReply is a finite reply of a tool that the host runs or relays: a host family's tool, or a plugin's action run for an agent.
type MCPReply struct {
	Content           []MCPText
	StructuredContent json.RawMessage
	IsError           bool
	ErrorCode         string
}

// MCPText is one block of text of a reply.
type MCPText struct{ Text string }

// MCPErrorReply is a failure: the formatted text as one block.
func MCPErrorReply(format string, args ...any) *MCPReply {
	return &MCPReply{Content: []MCPText{{Text: fmt.Sprintf(format, args...)}}, StructuredContent: nil, IsError: true, ErrorCode: ""}
}

// MCPJSONReply is the reply of an answer: the compact JSON of v as the text block and as the structured content.
func MCPJSONReply(v any) (*MCPReply, error) {
	compact, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("marshal tool result: %w", err)
	}
	return &MCPReply{Content: []MCPText{{Text: string(compact)}}, StructuredContent: compact, IsError: false, ErrorCode: ""}, nil
}

// MCPHostResult reports the native operation separately from its MCP reply.
// An operation can fail and still answer normally with useful diagnostics.
type MCPHostResult struct {
	*MCPReply
	Outcome sdkaction.Outcome
}
