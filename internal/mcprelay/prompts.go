package mcprelay

import (
	"context"
	"errors"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
)

// This file serves the MCP prompts of the providers: the only place that gives a server a prompt.

// projectPrompts gives the server of s the prompts that cfg lets an agent be told of, and takes away the ones that are
// gone.
func (r *Relay) projectPrompts(s *surface, prompts []listedPrompt, cfg *Config) {
	for _, item := range prompts {
		if cfg.contentOn(item.spec.Plugin) && keep(s.prompts, item.spec.Name, item, s.pass, listedPrompt.same) {
			s.server.AddPrompt(mcpPrompt(item.spec), r.getPrompt(item))
		}
	}
	if gone := sweep(s.prompts, s.pass); len(gone) > 0 {
		s.server.RemovePrompts(gone...)
	}
}

func mcpPrompt(spec PromptSpec) *mcp.Prompt {
	prompt := new(mcp.Prompt)
	prompt.Name, prompt.Title, prompt.Description = spec.Name, spec.Title, spec.Description
	for _, argument := range spec.Arguments {
		declared := new(mcp.PromptArgument)
		declared.Name, declared.Description, declared.Required = argument.Name, argument.Description, argument.Required
		prompt.Arguments = append(prompt.Arguments, declared)
	}
	return prompt
}

// promptNamed is the prompt that the server holds under name.
func (r *Relay) promptNamed(name string) (listedPrompt, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	held, ok := r.surface.prompts[name]
	if !ok {
		var none listedPrompt
		return none, false
	}
	return held.entry, true
}

// checkPromptArguments refuses the arguments of a request that the spec does not declare: too many, one it does not
// know, one over 1 KiB, a required one that is missing. The provider is called only after this. The first refusal is the
// first declared argument that fails, so the answer does not depend on the order the arguments arrived in.
func checkPromptArguments(spec PromptSpec, args map[string]string) error {
	if len(args) > maxPromptArguments {
		return invalidParams("too many arguments")
	}
	given := 0
	for _, argument := range spec.Arguments {
		value, ok := args[argument.Name]
		switch {
		case ok && len(value) > maxArgumentBytes:
			return invalidParams("argument " + strconv.Quote(argument.Name) + " is too long")
		case ok:
			given++
		case argument.Required:
			return invalidParams("missing required argument " + strconv.Quote(argument.Name))
		}
	}
	if given < len(args) {
		return invalidParams("unknown argument")
	}
	return nil
}

// getPrompt is what a server runs for a request of the prompt of item: one user message with the text of the provider.
func (r *Relay) getPrompt(item listedPrompt) mcp.PromptHandler {
	provider := r.promptProviders[item.provider]
	spec := item.spec
	target := readTarget{operation: PromptsGet, subject: spec.Name, plugin: spec.Plugin}
	return func(requestCtx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		var reply agentout.Result
		err := r.serveRead(requestCtx, req.Session, target, func(ctx context.Context, call BoundRead) error {
			if refusal := checkPromptArguments(spec, req.Params.Arguments); refusal != nil {
				return refusal
			}
			var getErr error
			reply, getErr = provider.Get(ctx, call, spec.Name, req.Params.Arguments)
			return checkReply(reply, getErr)
		})
		if errors.Is(err, ErrNotFound) {
			return nil, unknownPrompt(spec.Name)
		}
		if err != nil {
			return nil, err
		}
		message := new(mcp.PromptMessage)
		message.Role = "user"
		message.Content = &mcp.TextContent{Text: reply.Text, Meta: nil, Annotations: nil}
		result := new(mcp.GetPromptResult)
		result.Messages = []*mcp.PromptMessage{message}
		return result, nil
	}
}
