package mcprelay

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	promptRefType  = "ref/prompt"
	unknownSubject = "unknown"
)

// completion is what the relay offers for an argument.
type completion struct {
	values []string
	// total is how many values the provider answered, of which the relay offers the first 100.
	total int
}

// completeArgument answers a completion request. A prompt of a provider goes to that provider and gets at most 100 values;
// the completion of any other reference, a resource template included, is answered empty, which MCP allows, until a provider
// needs more. Every completion is a bound read, so one for a prompt nothing serves is audited as unknown and told as the SDK
// tells a prompt it does not have.
func (r *Relay) completeArgument(requestCtx context.Context, req *mcp.CompleteRequest) (*mcp.CompleteResult, error) {
	ref, argument := req.Params.Ref, req.Params.Argument
	var item listedPrompt
	known := false
	if ref.Type == promptRefType {
		item, known = r.promptNamed(ref.Name)
	}
	target := readTarget{operation: CompletionComplete, subject: unknownSubject, plugin: "", also: nil}
	if known {
		target.subject, target.plugin = item.name, item.spec.Plugin
	}
	offer := completion{values: []string{}, total: 0}
	err := r.serveRead(requestCtx, req.Session, target, func(ctx context.Context, call BoundRead) error {
		if ref.Type != promptRefType {
			return nil
		}
		if !known {
			return ErrNotFound
		}
		var completeErr error
		offer, completeErr = r.completeValues(ctx, call, item, argument)
		return completeErr
	})
	if errors.Is(err, ErrNotFound) {
		return nil, unknownPrompt(ref.Name)
	}
	if err != nil {
		return nil, err
	}
	result := new(mcp.CompleteResult)
	result.Completion = mcp.CompletionResultDetails{Values: offer.values, Total: offer.total, HasMore: offer.total > maxCompletionValues}
	return result, nil
}

// completeValues asks the provider of a prompt for the values of an argument that the prompt declares, and offers the first 100
// of them that it can give as they are (see [offerable]). It refuses a prefix over 1 KiB. How many values the provider answered
// is the only thing it counts of the rest.
func (r *Relay) completeValues(ctx context.Context, call BoundRead, item listedPrompt, argument mcp.CompleteParamsArgument) (completion, error) {
	offer := completion{values: []string{}, total: 0}
	if len(argument.Value) > maxArgumentBytes {
		return offer, invalidParams("argument is too long")
	}
	if _, declared := item.spec.argument(argument.Name); !declared {
		return offer, nil
	}
	ref := CompletionRef{Prompt: PromptRef{Plugin: item.spec.Plugin, Name: item.spec.Name}}
	values, err := r.promptProviders[item.provider].Complete(ctx, call, ref, argument.Name, argument.Value)
	if err != nil {
		return offer, err
	}
	offer.total = len(values)
	for _, value := range values[:min(len(values), maxCompletionValues)] {
		if offerable(value) {
			offer.values = append(offer.values, value)
		}
	}
	return offer, nil
}
