package graphtools

import (
	"context"
	"encoding/json"
	"errors"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	sdktools "github.com/omniviewdev/plugin-sdk/pkg/v1/tools"
)

// traceScope is the scope of the span of a call.
const traceScope = "omniview.graphtools"

func tracer() trace.Tracer { return otel.Tracer(traceScope) }

// handler is what the relay runs for a call of a tool, after it admitted the call and checked the arguments against the schema. A call is one span, named by the id of the tool, with
// how it ended, how many bytes its answer has and whether the answer was cut: no argument, no name and no label.
func (f *Family) handler(s spec) actions.MCPHostHandler {
	return func(ctx context.Context, arguments json.RawMessage) (actions.MCPHostResult, error) {
		ctx, end := telemetryutil.StartOp(ctx, tracer(), s.id())
		var failure error
		defer func() { end(&failure) }()
		reply, size, cut, err := f.call(ctx, s, arguments)
		trace.SpanFromContext(ctx).SetAttributes(attribute.Int("result_bytes", size), attribute.Bool("cut", cut))
		if err != nil {
			failure = err
			if errors.Is(err, context.Canceled) {
				return actions.MCPHostResult{Result: nil, Outcome: sdkaction.OutcomeCancelled}, err
			}
			return failed(err), nil
		}
		if reply.Outcome == sdkaction.OutcomeFailed {
			// A diagnostic is a normal reply, but the operation failed. Never put the diagnostic on the span.
			failure = errors.New("graph read failed")
		}
		return reply, nil
	}
}

// call reads for one call: the arguments are decoded before anything is asked of the host, the boundary admits what is read, and only an agent reads. It returns the answer, how many
// bytes its text has and whether it was cut, or the error that the agent is told in the host's words.
func (f *Family) call(ctx context.Context, s spec, arguments json.RawMessage) (actions.MCPHostResult, int, bool, error) {
	var none actions.MCPHostResult
	plan, err := s.prepare(arguments)
	if err != nil {
		return none, 0, false, err
	}
	operation := s.operation
	if plan.following {
		operation = graphquery.OperationWatch
	}
	admitted, err := f.admit(ctx, operation, plan.targets)
	if err != nil {
		return none, 0, false, err
	}
	request, _ := invocation.FromContext(admitted)
	principal := request.Principal()
	if principal.Kind() != invocation.KindAgent {
		return none, 0, false, refused("FORBIDDEN", "These tools are for agent sessions.")
	}
	var reply actions.MCPHostResult
	var size int
	var cut bool
	run := func(readCtx context.Context) error {
		read := &reading{ctx: readCtx, hub: f.hub, principal: principal, m: newMapper(), pool: f.reads.Run, follows: f.follows}
		answer, readErr := plan.read(read)
		if readErr != nil {
			return readErr
		}
		if ctxErr := readCtx.Err(); ctxErr != nil {
			return ctxErr
		}
		text, trimmed, fitErr := fitted(readCtx, agentout.Source{Plugin: ident.HostPlugin, Kind: "graph." + s.verb, Connection: ""}, answer)
		if fitErr != nil {
			return fitErr
		}
		reply, size, cut = succeeded(s, text), len(text), trimmed
		if told, ok := answer.(interface{ outcome() sdkaction.Outcome }); ok {
			reply.Outcome = told.outcome()
		}
		return readCtx.Err()
	}
	if plan.following {
		// A call that waits for a change holds no place of the pool while it waits: it takes one for each read it makes.
		err = run(admitted)
	} else {
		err = f.reads.Run(admitted, run)
	}
	if err != nil {
		return none, 0, false, err
	}
	return reply, size, cut, nil
}

// admit asks the boundary to admit each thing the call is about, for the operation of the tool, and answers the context of the first: the one the call reads with, which the hub holds to its
// principal. A call that is about no connection is admitted as one that names none. What the boundary refuses is told in one sentence, whatever its reason was, so that a session is not told
// more of the rules than that it may not read what it named.
func (f *Family) admit(ctx context.Context, operation string, targets []invocation.Target) (context.Context, error) {
	if len(targets) == 0 {
		targets = []invocation.Target{{Provider: "", Connection: "", ResourceType: "", Object: "", Action: "", Scope: nil}}
	}
	var first context.Context
	for _, target := range targets {
		// Both ends of a chain must use one route. Reject a different
		// route without revealing whether that connection is blocked.
		if target.Provider != targets[0].Provider || target.Connection != targets[0].Connection {
			return nil, refused("FORBIDDEN", apperror.ResourceSentence("FORBIDDEN"))
		}
		admitted, err := f.boundary.Admit(ctx, operation, target)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			return nil, refused("FORBIDDEN", apperror.ResourceSentence("FORBIDDEN"))
		}
		if first == nil {
			first = admitted
		}
	}
	return first, nil
}

// succeeded is the reply of an answer: the text in the envelope of data, and the same JSON as structured content.
func succeeded(s spec, text string) actions.MCPHostResult {
	source := agentout.Source{Plugin: ident.HostPlugin, Kind: "graph." + s.verb, Connection: ""}
	return actions.MCPHostResult{
		Result: &sdktools.Result{
			Content: []sdktools.Content{{Text: agentout.Quote(source, text)}}, StructuredContent: json.RawMessage(text), IsError: false, ErrorCode: "",
		},
		Outcome: sdkaction.OutcomeSucceeded,
	}
}

// failed is the reply of a call that read nothing: the code and the sentence of the host, and nothing of the text of the error.
func failed(err error) actions.MCPHostResult {
	code, sentence := words(err)
	reply := sdktools.ErrorResult("%s: %s", code, sentence)
	reply.ErrorCode = code
	return actions.MCPHostResult{Result: reply, Outcome: outcomeOf(code)}
}

// refusalError is a refusal in the family's own words.
type refusalError struct{ code, sentence string }

func (e refusalError) Error() string { return e.code + ": " + e.sentence }

func refused(code, sentence string) error { return refusalError{code: code, sentence: sentence} }

// invalid is the refusal of arguments that no read would accept.
func invalid(sentence string) error { return refused("INVALID_REQUEST", sentence) }

// notFound is the answer to a read about a resource that cannot be shown, in the words of the hub's for one that was never recorded.
func notFound() error { return refused("NOT_FOUND", "No history was found for this request.") }

// words takes only the class of a boundary, pool or hub error. Provider text
// approved for a window is not approved for an agent.
func words(err error) (string, string) {
	var own refusalError
	if errors.As(err, &own) {
		return own.code, own.sentence
	}
	code := apperror.ForResource(err, "").Code
	return code, apperror.ResourceSentence(code)
}

// outcomeOf is what the relay's audit records of a call that read nothing.
func outcomeOf(code string) sdkaction.Outcome {
	switch code {
	case "FORBIDDEN", "UNAUTHORIZED", "PERMISSION_DENIED", "GRANT_DENIED":
		return sdkaction.OutcomeDenied
	case "CANCELLED":
		return sdkaction.OutcomeCancelled
	}
	return sdkaction.OutcomeFailed
}
