package mcprelay

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	codeOwnerUnavailable = "OWNER_UNAVAILABLE"
	codeTimeout          = "TIMEOUT"
	codeResetRequired    = "RESET_REQUIRED"
	codeUnsupported      = "UNSUPPORTED"
	codeForbidden        = "FORBIDDEN"
	codeNotFound         = "NOT_FOUND"
	codeConflict         = "CONFLICT"
	// These name what the agent has to get before it calls again.
	codeConnectionNotStarted = "CONNECTION_NOT_STARTED"
	codeGrantDenied          = "GRANT_DENIED"
	codeDelegationNotActive  = "DELEGATION_NOT_ACTIVE"
	verbCreate               = "create"
	verbDelete               = "delete"
	codeUnauthorized         = "UNAUTHORIZED"
	codeUnavailable          = "UNAVAILABLE"
	codeCancelled            = "CANCELLED"
	ownerUnavailable         = codeOwnerUnavailable + ": The connection owner is unavailable."
	grantDenied              = "GRANT_DENIED: Cross-plugin connection access is not permitted."
	toolFailed               = "tool invocation failed"
	// Each of these can answer a call that already acted, so none says that nothing ran and each says to check before a retry.
	targetChanged   = "The action or its target changed. If the call changes something, check the result. Then list the tools or read the catalog again before you retry."
	callUnavailable = "Something this call needs is not available now. If the call changes something, check the result before you retry."
	loginEnded      = "Login expired or refused. The person may have to log in again. If the call changes something, check the result before you retry."
	writeEndedFirst = "This had succeeded before the person's stop reached it. Its result is lost: read it again."
	writeNotBegun   = "The person stopped this before anything was sent."
	writeStopped    = "The person stopped this after it began, so its outcome is not known. Check the result before you ask again."
	mayBeDone       = "This may have been done. Check before you retry."
	// refusedNothingWritten follows why a write was refused, where the plugin proved that nothing was written.
	refusedNothingWritten = " Refused. Nothing was written."
	nothingWritten        = " Nothing was written."
	callTimedOut          = "The call did not finish in time. If it changes something, check the result before you retry."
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

// relayToolResult is the reply of a tool of a host family, which goes through the reply path (see reply.go). The answer of a plugin's action is made by [pluginToolResult] in
// [Relay.dispatchHubAction].
func relayToolResult(ctx context.Context, tool ToolInfo, result *toolcatalog.Reply, err error) (*mcp.CallToolResult, error) {
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, errMissingToolResult
	}
	out, replyErr := hostToolResult(ctx, tool, result)
	if replyErr != nil {
		return nil, replyErr
	}
	if result.IsError {
		return out, toolResultError{code: result.ErrorCode}
	}
	return out, nil
}

func toolResponse(ctx context.Context, tool ToolInfo, args []byte, result *mcp.CallToolResult, err error) (*mcp.CallToolResult, error) {
	if err == nil {
		return result, nil
	}
	if cancelErr := ctx.Err(); cancelErr != nil {
		return nil, cancelErr
	}
	var failure toolResultError
	var moved movedQuestionError
	var refusal consentError
	switch {
	case errors.As(err, new(stoppedWriteError)):
		return stoppedResult(err), nil
	case apperror.IsNotSent(err):
		// The host's own refusal of the send, in the words a person reads.
		return errorResult(apperror.ForResource(err, "").Detail), nil
	case errors.As(err, &failure):
		return result, nil
	case errors.As(err, &moved):
		return errorResult(moved.message()), nil
	case errors.As(err, &refusal):
		return errorResult(refusal.message()), nil
	case errors.Is(err, errAuthority), errors.Is(err, errResultRetired):
		return errorResult(toolAuthorizationExpired), nil
	case errors.Is(err, errContinuationGone):
		return errorResult(continuationGone), nil
	case errors.Is(err, errAgentRecordUnavailable):
		return errorResult(agentRecordUnavailable), nil
	case errors.Is(err, actions.ErrCannotRunActions):
		return errorResult(actions.CannotRunActions), nil
	case errors.Is(err, errCreateInWindow):
		return errorResult(createInWindow), nil
	case errors.Is(err, resource.ErrAgentWriteOnly):
		return errorResult(resource.AgentWriteOnlySentence), nil
	case errors.Is(err, resource.ErrConnectionDisconnected):
		return errorResult(resource.ConnectionDisconnectedSentence), nil
	case errors.Is(err, resource.ErrPluginKeepsStopping):
		return errorResult(resource.PluginKeepsStoppingSentence), nil
	case unknownEnd(err):
		return errorResult(mayBeDone), nil
	default:
		// Only the closed error code selects a host-owned reply.
		code := resourcev2.ErrorCode(err)
		switch {
		// A read changes nothing: there is nothing to say of what was written.
		case tool.ReadOnly:
		// Only the proof says that nothing was written.
		case resourcev2.IsWriteRefused(err) && code != codeCancelled:
			switch code {
			// The host's own sentences for these tell the agent what to do.
			case codeConnectionNotStarted, codeOwnerUnavailable, codeGrantDenied, codeDelegationNotActive:
				return errorResult(safeToolFailure(code) + nothingWritten), nil
			}
			sentence := apperror.WriteSentence(writeVerb(tool, args), code)
			if sentence == apperror.ChangeRefused {
				// It says already that it was refused.
				return errorResult(sentence + nothingWritten), nil
			}
			return errorResult(sentence + refusedNothingWritten), nil
		// A write that the plugin answered says why it was not made.
		case actions.PluginAnswered(err) && safeToolFailure(code) == toolFailed:
			return errorResult(apperror.WriteSentence(writeVerb(tool, args), code)), nil
		}
		return errorResult(calledFrom(ctx).said(safeToolFailure(code))), nil
	}
}

// writeVerb is the write of a resource that the call makes, empty for every other call. The one tool of the resource writes says it in its arguments.
func writeVerb(tool ToolInfo, args []byte) string {
	if tool.Group != resourceWriteGroup {
		if tool.Resource == nil {
			return ""
		}
		return tool.Resource.Verb
	}
	var call struct {
		Operation string `json:"operation"`
	}
	if json.Unmarshal(args, &call) != nil {
		return ""
	}
	return call.Operation
}

// unknownEnd says that the write of err may have been done. A class by which the plugin answered that it was not says more than the host's mark on every
// write that was sent, and the plugin's own mark more than its class.
func unknownEnd(err error) bool { return actions.OutcomeUnknown(err) && !actions.WriteRefused(err) }

// stoppedResult answers the agent whose write a person stopped.
func stoppedResult(err error) *mcp.CallToolResult {
	var stopped stoppedWriteError
	errors.As(err, &stopped)
	switch stopped.said {
	case writeEndedFirst:
		return errorResult(writeEndedFirst)
	case writeNotBegun:
		return errorResult(writeNotBegun)
	default:
		return errorResult(writeStopped)
	}
}

func safeToolFailure(code string) string {
	switch code {
	case codeConnectionNotStarted:
		return "CONNECTION_NOT_STARTED: The owner connection is not started."
	case codeOwnerUnavailable:
		return ownerUnavailable
	case codeGrantDenied:
		return grantDenied
	case codeDelegationNotActive:
		return "DELEGATION_NOT_ACTIVE: The delegated tool call is not active."
	case "RESET_REQUIRED":
		return targetChanged
	case codeUnavailable:
		return callUnavailable
	case codeUnauthorized:
		return loginEnded
	case codeTimeout:
		return callTimedOut
	default:
		return toolFailed
	}
}
