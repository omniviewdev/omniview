package mcprelay

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
)

const (
	promptRefType  = "ref/prompt"
	unknownSubject = "unknown"
)

// completeArgument answers a completion request. A prompt of a provider goes to that provider and gets at most 100
// values; the completion of any other reference, a resource template included, is answered empty, which MCP allows,
// until a provider needs more. Every completion is a bound read, so one for a prompt nothing serves is audited as
// unknown and told as the SDK tells a prompt it does not have.
func (r *Relay) completeArgument(requestCtx context.Context, req *mcp.CompleteRequest) (*mcp.CompleteResult, error) {
	ref, argument := req.Params.Ref, req.Params.Argument
	var item listedPrompt
	known := false
	if ref.Type == promptRefType {
		item, known = r.promptNamed(ref.Name)
	}
	target := readTarget{operation: CompletionComplete, subject: unknownSubject, plugin: ""}
	if known {
		target.subject, target.plugin = item.spec.Name, item.spec.Plugin
	}
	values := []string{}
	err := r.serveRead(requestCtx, req.Session, target, func(ctx context.Context, call BoundRead) error {
		if ref.Type != promptRefType {
			return nil
		}
		if !known {
			return ErrNotFound
		}
		offered, completeErr := r.completeValues(ctx, call, item, argument)
		values = append(values, offered...)
		return completeErr
	})
	if errors.Is(err, ErrNotFound) {
		return nil, unknownPrompt(ref.Name)
	}
	if err != nil {
		return nil, err
	}
	result := new(mcp.CompleteResult)
	result.Completion = mcp.CompletionResultDetails{Values: values, Total: len(values), HasMore: false}
	if len(values) > maxCompletionValues {
		result.Completion.Values, result.Completion.HasMore = values[:maxCompletionValues], true
	}
	return result, nil
}

// completeValues asks the provider of a prompt for the values of an argument that the prompt declares. It refuses a
// prefix over 1 KiB and a reply over the size the relay allows.
func (r *Relay) completeValues(ctx context.Context, call BoundRead, item listedPrompt, argument mcp.CompleteParamsArgument) ([]string, error) {
	if len(argument.Value) > maxArgumentBytes {
		return nil, invalidParams("argument is too long")
	}
	if _, declared := item.spec.argument(argument.Name); !declared {
		return nil, nil
	}
	values, err := r.promptProviders[item.provider].Complete(ctx, call, CompletionRef{Prompt: item.spec.Name}, argument.Name, argument.Value)
	if err != nil {
		return nil, err
	}
	size := 0
	for _, value := range values {
		size += len(value)
	}
	if size > agentout.MaxResponseBytes {
		return nil, errReplyTooLarge
	}
	return values, nil
}
