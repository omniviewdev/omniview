package graphquery

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Statement runs one bounded, read-only statement over what the caller may read, and returns its result as an [Envelope] of version 3, which the hub reads from the envelope of the history,
// after it has held it to the bounds of the request and to the rules of the seam, and checked it against the allow list for every resource and population it names (see [call.envelopeOf]):
// every node is a resource that the host names and admits, every population names its connection, and no environment handle is passed on: the language names none, so a cell of a row that is
// one fails the call. It is for the host's own Graph page and for the agents: a plugin's views use the typed reads. The statement reads the environments of the connection that the request names,
// and of every connection the caller may read when it names none: it never selects one itself. Before planning, the host must certify that the caller may read every member of
// every population passed to the history, including those that may contribute only a scalar to the answer.
//
// A statement the history refuses, and can say why, is answered with the diagnostic of the refusal, with its code and its place, so that an editor can show what is wrong beside
// the text, whether the statement was to run or to be explained. Any other failure is told by its class and nothing else.
//
// The plan of every statement is asked for first, and reads nothing of the history: what it may cost is known from its text and the bounds of the request. A statement that is to run is
// refused when its plan costs more than the budget of its caller allows (see [StatementBudget]), before anything of the history is read for it, and a run that costs more than its plan
// said is the history's fault, which the seam says a run never does. A request that asks to explain a statement is answered with the plan, whatever it costs, so that a caller sees what
// each of the four numbers is against its budget before it runs. A kind of caller that runs no statement is refused before the reach is computed. An agent runs a statement only through the
// tool of the relay that declares this operation, as it reads every other thing of the hub: its call is held to the operation it was admitted for ([owned]), and the relay's authority admits
// the operation to that tool alone.
//
// A statement that follows links (see [StatementRequest.Links]) is planned and run with them, and its plan is the plan of that mode: the history joins the links that keys make of the recorded resources of
// the reach. A named connection selects its own environments even with links on. The relationships of the answer that keys made say what joined their ends, in the host's terms, and
// never the value of a key of a kind that the host stores as a hash. Only the host and the person's own window follow links (see [Hub.FollowsLinks]): the statement of an agent is planned and run with none,
// whatever its request says.
//
// Only the host and a window may call a procedure through a statement: the history is told to refuse it for every other kind of caller
// (see [graphhistory.StatementQuery.NoProcedures]), whatever a tool checked of the text before.
func (h *Hub) Statement(ctx context.Context, principal invocation.Principal, request StatementRequest, opts ...Option) (StatementResult, error) {
	if err := ValidateTarget(request.Target, TargetOptional); err != nil {
		return StatementResult{}, err
	}
	if err := validateStatement(request); err != nil {
		return StatementResult{}, err
	}
	c, budget, err := h.openStatement(ctx, principal, request.Target, request.Links, opts)
	if err != nil {
		return StatementResult{}, err
	}
	c.maxRows = request.MaxRows
	out, diagnostic, err := c.explainedThenRun(ctx, &request, budget)
	if err != nil {
		return StatementResult{}, err
	}
	if diagnostic != nil {
		return StatementResult{EnvelopeVersion: 0, Envelope: nil, Diagnostic: diagnostic, Cost: StatementCost{Rounds: 0, Operations: 0, Anchors: 0, Rows: 0}, Budget: budget, Settled: "", Skipped: c.skipped()}, nil
	}
	// The translation enforces the seam's document rules and allow list as it reads. Decoding
	// the document into the seam's model first would allocate unbounded labels before the check.
	if out.EnvelopeVersion != graphhistory.StatementEnvelopeVersion {
		h.report.Broke(ctx, c.operation, graphhistory.ErrStatementAnswer)
		return StatementResult{}, envelopeBroken()
	}
	envelope, err := c.envelopeOf(ctx, out.Envelope)
	if err != nil {
		// An envelope that cannot be named for the caller, or that holds more rows than were asked for, is the history's fault. A reference that cannot be located is not.
		if resourcev2.ErrorCode(err) == "INTERNAL" {
			h.report.Broke(ctx, c.operation, err)
		}
		return StatementResult{}, err
	}
	return StatementResult{
		EnvelopeVersion: StatementEnvelopeVersion, Envelope: envelope, Diagnostic: nil, Cost: statementCostOf(out.Cost), Budget: budget, Settled: settledOf(out.Settled), Skipped: c.skipped(),
	}, nil
}

// explainedThenRun answers a statement from the history: the plan of the statement alone for a request that asks to explain it, and for one that does not, the run of a statement whose plan
// was asked for first and costs no more than the budget allows. It returns the answer, or the diagnostic of a refusal that may be shown, or the error that tells why there is none.
func (c *call) explainedThenRun(ctx context.Context, request *StatementRequest, budget StatementBudget) (graphhistory.StatementResult, *Diagnostic, error) {
	query := graphhistory.StatementQuery{
		Text: request.Text, Params: request.Params, At: graphhistory.Instant(request.At), Links: c.link != nil, Weak: c.link.weak(), Explain: true,
		// The kind of the principal of this call decides it, and no member of a request does.
		NoProcedures: !c.principal.Kind().HostOrWindow(), MaxRows: request.MaxRows, Allow: c.reach.Allow(),
	}
	plan, diagnostic, err := c.askStatement(ctx, query, request.Text)
	if err != nil || diagnostic != nil || request.Explain {
		return plan, diagnostic, err
	}
	planned := statementCostOf(plan.Cost)
	if budget.over(planned) {
		return graphhistory.StatementResult{}, nil, overBudget()
	}
	// The plan already fits both the request and the budget. Hold the actual rows to it, including a plan for no rows.
	c.maxRows, c.running = planned.Rows, true
	query.Explain = false
	out, diagnostic, err := c.askStatement(ctx, query, request.Text)
	if err != nil || diagnostic != nil {
		return out, diagnostic, err
	}
	if statementCostOf(out.Cost).beyond(planned) {
		err = runBeyondPlan()
		c.hub.report.Broke(ctx, c.operation, err)
		return graphhistory.StatementResult{}, nil, err
	}
	out.Cost = plan.Cost
	return out, nil, nil
}

// askStatement puts one statement to the history and holds its answer to the bounds of the request: it returns the answer, or the diagnostic of a refusal that may be shown, or the
// error that tells why there is none.
func (c *call) askStatement(ctx context.Context, query graphhistory.StatementQuery, text string) (graphhistory.StatementResult, *Diagnostic, error) {
	var none graphhistory.StatementResult
	out, err := c.hub.reader.Statement(ctx, query)
	if diagnostic, refused := c.diagnosticOf(text, err); refused {
		return none, &diagnostic, nil
	}
	if err != nil {
		return none, nil, c.words(ctx, err)
	}
	if err = c.boundStatement(out); err != nil {
		c.hub.report.Broke(ctx, c.operation, err)
		return none, nil, err
	}
	return out, nil, nil
}

// answerOverBounds is the answer to a history that returned more than the request allows, whatever it was asked: the history is not trusted to have kept to a bound.
func answerOverBounds() error {
	return resourcev2.NewError("INTERNAL", "Graph history returned more than the request allows.")
}

// rowBound is the request's limit for an explanation and the admitted plan's limit for a run.
func (c *call) rowBound() int {
	if c.running || c.maxRows > 0 {
		return c.maxRows
	}
	return DefaultStatementRows
}

// boundStatement checks the envelope size, the cost and the rows planned against the request. A run's reported
// rows are checked against its plan with the other costs; the actual rows are counted in the envelope translation.
func (c *call) boundStatement(out graphhistory.StatementResult) error {
	if !isPlanCost(out.Cost) {
		return planBroken()
	}
	if len(out.Envelope) > MaxStatementEnvelopeBytes || !c.running && out.Cost.Rows > c.rowBound() {
		return answerOverBounds()
	}
	return nil
}

// diagnosticOf returns the diagnostic an error carries when it may be shown, and false when it carries none or none that may. What the history says of a
// statement reaches a window only through here: its message must be text the host admits to a person, its code must be a token, and its place must lie in the statement
// that was sent, from its beginning to its end. It is not a proof that the message holds no data: that is the rule of [graphhistory.Diagnostic].
func (c *call) diagnosticOf(text string, err error) (Diagnostic, bool) {
	diagnostic, carried := graphhistory.DiagnosticOf(err)
	if !carried {
		return Diagnostic{Message: "", Code: "", Line: 0, Column: 0, EndLine: 0, EndColumn: 0}, false
	}
	message, admitted := apperror.PublicText(diagnostic.Message, graphhistory.MaxDiagnosticRunes)
	handles := c.statementHandles()
	if !admitted || handles.rejects(message) || handles.rejects(diagnostic.Code) || !graphhistory.ValidDiagnosticCode(diagnostic.Code) || !diagnostic.PlaceIn(text) {
		return Diagnostic{Message: "", Code: "", Line: 0, Column: 0, EndLine: 0, EndColumn: 0}, false
	}
	return Diagnostic{Message: message, Code: diagnostic.Code, Line: diagnostic.Line, Column: diagnostic.Column, EndLine: diagnostic.EndLine, EndColumn: diagnostic.EndColumn}, true
}
