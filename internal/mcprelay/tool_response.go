package mcprelay

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktools "github.com/omniviewdev/plugin-sdk/pkg/v1/tools"
)

const (
	codeOwnerUnavailable = "OWNER_UNAVAILABLE"
	codeTimeout          = "TIMEOUT"
	codeUnsupported      = "UNSUPPORTED"
	ownerUnavailable     = codeOwnerUnavailable + ": The connection owner is unavailable."
	grantDenied          = "GRANT_DENIED: Cross-plugin connection access is not permitted."
	toolFailed           = "tool invocation failed"
)

var errMissingToolResult = errors.New("tool returned no result")

// toolResultError carries the result's classification through authority
// completion. An MCP business error is not an audited success.
type toolResultError struct{ code string }

func (toolResultError) Error() string { return "tool returned an error result" }

func checkedToolResult(result *mcp.CallToolResult, err error) (*mcp.CallToolResult, error) {
	if err != nil {
		return nil, err
	}
	if result.IsError {
		return result, toolResultError{code: ""}
	}
	return result, nil
}

// relayToolResult is the reply of a tool that a plugin or the host runs. The reply of a plugin's tool goes through the reply
// path; a host tool's is framed by its family until the relay frames it (see reply.go).
func relayToolResult(ctx context.Context, tool ToolInfo, connection string, result *sdktools.Result, err error) (*mcp.CallToolResult, error) {
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, errMissingToolResult
	}
	if tool.ConnectionOwner != "" && result.IsError {
		return errorResult(delegatedToolFailure(result.ErrorCode)), toolResultError{code: result.ErrorCode}
	}
	if !tool.Host {
		out, replyErr := pluginToolResult(ctx, tool, connection, result)
		if replyErr != nil {
			return nil, replyErr
		}
		if result.IsError {
			return out, toolResultError{code: result.ErrorCode}
		}
		return out, nil
	}
	out := new(mcp.CallToolResult)
	out.IsError = result.IsError
	out.Content = make([]mcp.Content, 0, len(result.Content))
	for _, content := range result.Content {
		out.Content = append(out.Content, &mcp.TextContent{Meta: nil, Annotations: nil, Text: content.Text})
	}
	if result.IsError {
		return out, toolResultError{code: result.ErrorCode}
	}
	if len(result.StructuredContent) > 0 {
		out.StructuredContent = result.StructuredContent
	}
	return out, nil
}

func toolResponse(ctx context.Context, result *mcp.CallToolResult, err error) (*mcp.CallToolResult, error) {
	if err == nil {
		return result, nil
	}
	if cancelErr := ctx.Err(); cancelErr != nil {
		return nil, cancelErr
	}
	var failure toolResultError
	var refusal consentError
	switch {
	case errors.As(err, &failure):
		return result, nil
	case errors.As(err, &refusal):
		return errorResult(refusal.message()), nil
	case errors.Is(err, errAuthority), errors.Is(err, errResultRetired):
		return errorResult(toolAuthorizationExpired), nil
	case errors.Is(err, errAgentRecordUnavailable):
		return errorResult(agentRecordUnavailable), nil
	default:
		// Only the closed error code selects a host-owned reply.
		code := resourcev2.ErrorCode(err)
		return errorResult(safeToolFailure(code)), nil
	}
}

func safeToolFailure(code string) string {
	switch code {
	case "CONNECTION_NOT_STARTED":
		return "CONNECTION_NOT_STARTED: The owner connection is not started."
	case codeOwnerUnavailable:
		return ownerUnavailable
	case "GRANT_DENIED":
		return grantDenied
	case "DELEGATION_NOT_ACTIVE":
		return "DELEGATION_NOT_ACTIVE: The delegated tool call is not active."
	default:
		return toolFailed
	}
}

func delegatedToolFailure(code string) string {
	switch code {
	case "CONFLICT":
		return "CONFLICT: The object changed during the update."
	case codeTimeout:
		return "TIMEOUT: The operation timed out."
	case codeUnsupported:
		return "UNSUPPORTED: The operation is not supported."
	default:
		return safeToolFailure(code)
	}
}
