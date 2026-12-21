package mcprelay

import (
	"bytes"
	"context"
	"errors"
	"math"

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
	// cut says that values were left out, beyond the 100, because the rest did not fit the size of a reply.
	cut bool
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
	return completionResult(offer), nil
}

// completeValues asks the provider of a prompt for the values of an argument that the prompt declares, and offers the first 100
// of them that it can give as they are (see [offerable]), as many as the size of a reply holds: the values are counted as the
// client reads them, in JSON. It refuses a prefix over 1 KiB. How many values the provider answered is the only thing it counts
// of the rest.
func (r *Relay) completeValues(ctx context.Context, call BoundRead, item listedPrompt, argument mcp.CompleteParamsArgument) (completion, error) {
	offer := completion{values: []string{}, total: 0, cut: false}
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
	candidates := []string{}
	for _, value := range values[:min(len(values), maxCompletionValues)] {
		if offerable(value) {
			candidates = append(candidates, value)
		}
	}
	size := call.Budget().ResponseBytes
	// The whole result first: it is whole when it fits, and says nothing of more that the count does not.
	if whole := (completion{values: candidates, total: offer.total, cut: false}); completionFits(whole, size) {
		return whole, nil
	}
	// What the result holds with no value, with the words that say there are more: the values are what is left of the size.
	room := size - completionBytes(completionResult(completion{values: []string{}, total: offer.total, cut: true}))
	for _, value := range candidates {
		cost := jsonBytes(value)
		if len(offer.values) > 0 {
			cost++ // the comma before it
		}
		if cost > room {
			break
		}
		room -= cost
		offer.values = append(offer.values, value)
	}
	offer.cut = true
	return offer, nil
}

// completionBytes is the bytes of the JSON that the SDK writes for v, a result of a completion or a value of it. The SDK writes a
// completion without the escapes of HTML that the standard library adds, and the result of one is not given the member that the
// SDK adds to the results of tools, prompts and resources, so no reserve is held back for it.
func completionBytes(v any) int { return jsonBytes(v) }

// unencodableBytes is what a value that cannot be written counts as: more than any size, and not so many that adding to it overflows.
const unencodableBytes = math.MaxInt / 2

// jsonBytes is the bytes of the JSON of v, written without the escapes of HTML.
func jsonBytes(v any) int {
	var buf bytes.Buffer
	if err := encodeJSON(&buf, v); err != nil {
		return unencodableBytes
	}
	return buf.Len()
}

// completionFits says whether the result of the completion is at most size bytes.
func completionFits(offer completion, size int) bool {
	return completionBytes(completionResult(offer)) <= size
}

// completionResult is the result of a completion: the values, how many the provider answered, and whether the values leave some out.
func completionResult(offer completion) *mcp.CompleteResult {
	result := new(mcp.CompleteResult)
	result.Completion = mcp.CompletionResultDetails{Values: offer.values, Total: offer.total, HasMore: offer.total > maxCompletionValues || offer.cut}
	return result
}
