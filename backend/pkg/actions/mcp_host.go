package actions

import (
	"context"
	"encoding/json"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdktools "github.com/omniviewdev/plugin-sdk/pkg/v1/tools"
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

// MCPHostResult reports the native operation separately from its MCP reply.
// An operation can fail and still answer normally with useful diagnostics.
type MCPHostResult struct {
	*sdktools.Result
	Outcome sdkaction.Outcome
}
