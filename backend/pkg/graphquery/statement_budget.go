package graphquery

import (
	"context"
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// StatementCost is what the plan of a statement may cost at the most, as the history says it from the text of the statement and the bounds of the request before it reads anything
// (see [graphhistory.StatementCost]). It is the same for the answer that explains a statement as for the one that runs it, and the same however much the history holds. It says nothing
// of how long a statement takes: the numbers of a budget are set by measuring how long the plans that fit in them run.
type StatementCost struct {
	// Rounds is the most rounds of reads the plan makes, one after another.
	Rounds int `json:"rounds"`
	// Operations is the most reads of the history that the plan asks for, over all its rounds.
	Operations int `json:"operations"`
	// Anchors is the most resources the search for the start of the pattern may return, from which the rest of the pattern is read. A statement that names the resource it starts from has one.
	Anchors int `json:"anchors"`
	// Rows is the most rows the answer holds: the bound of the request, lowered to the limit of the statement when it says one.
	Rows int `json:"rows"`
}

// StatementBudget bounds a plan in the four numbers of [StatementCost]. Unless Unbounded is set, each
// number is a limit, including zero. The zero value admits only a plan that costs nothing.
type StatementBudget struct {
	// Unbounded leaves the host and the person's own windows subject only to the history's ceilings.
	Unbounded bool `json:"unbounded"`
	// Rounds is the most rounds of reads a plan may make.
	Rounds int `json:"rounds"`
	// Operations is the most reads of the history a plan may ask for.
	Operations int `json:"operations"`
	// Anchors is the most resources a plan may search for its start.
	Anchors int `json:"anchors"`
	// Rows is the most rows a plan may return.
	Rows int `json:"rows"`
}

// OwnStatementBudget is the budget of the person's own window (a window of the host that the transport authenticated for the call) and of the host: no number of it bounds anything.
func OwnStatementBudget() StatementBudget {
	return StatementBudget{Unbounded: true, Rounds: 0, Operations: 0, Anchors: 0, Rows: 0}
}

// GuestStatementBudget is the budget of every other caller that may run statements: an agent, and a window that is not the person's own (a page of a browser, a session of the audit
// gateway). See docs/graph/budgets.md for the live-graph measurements and the limits of the historical calibration.
func GuestStatementBudget() StatementBudget {
	return StatementBudget{Unbounded: false, Rounds: GuestStatementRounds, Operations: GuestStatementOperations, Anchors: GuestStatementAnchors, Rows: GuestStatementRows}
}

// over reports whether a plan costs more than the budget allows in any of its four numbers.
func (b StatementBudget) over(cost StatementCost) bool {
	return !b.Unbounded && cost.beyond(StatementCost{Rounds: b.Rounds, Operations: b.Operations, Anchors: b.Anchors, Rows: b.Rows})
}

// beyond reports whether a cost is more than another in any of its four numbers.
func (c StatementCost) beyond(planned StatementCost) bool {
	return c.Rounds > planned.Rounds || c.Operations > planned.Operations || c.Anchors > planned.Anchors || c.Rows > planned.Rows
}

// statementCostOf names the cost that the history said in the terms of a window.
func statementCostOf(cost graphhistory.StatementCost) StatementCost {
	return StatementCost{Rounds: cost.Rounds, Operations: cost.Operations, Anchors: cost.Anchors, Rows: cost.Rows}
}

// isPlanCost accepts plans that do no reads, but no negative costs.
func isPlanCost(cost graphhistory.StatementCost) bool {
	return cost.Rounds >= 0 && cost.Operations >= 0 && cost.Anchors >= 0 && cost.Rows >= 0
}

// budgetOf says what a statement may cost the caller of a call that was admitted, from its kind alone and, for a window, from whether it is the person's own: the host and the person's own
// window are held to the ceilings of the history, an agent and any other window run statements of the guest budget, and a plugin, the page of a plugin and an automation run none.
func (h *Hub) budgetOf(ctx context.Context, principal invocation.Principal) (StatementBudget, error) {
	switch principal.Kind() {
	case invocation.KindHost:
		return OwnStatementBudget(), nil
	case invocation.KindWindow:
		if h.ownWindow(ctx, principal) {
			return OwnStatementBudget(), nil
		}
		return GuestStatementBudget(), nil
	case invocation.KindAgent:
		return GuestStatementBudget(), nil
	case invocation.KindPluginUI, invocation.KindPlugin, invocation.KindAutomation:
	}
	return GuestStatementBudget(), resourcev2.NewError("FORBIDDEN", "Statements are not read by this kind of caller.")
}

// openStatement is open for a statement, which also learns its budget: the call must be the caller's, its kind must run statements, and both are decided before the reach is computed
// or the history is asked anything, so that a caller whose kind runs none costs the host nothing and is told nothing but that.
func (h *Hub) openStatement(ctx context.Context, principal invocation.Principal, target Target, mode LinkMode, opts []Option) (*call, StatementBudget, error) {
	if err := h.admits(ctx, principal, OperationStatement); err != nil {
		return nil, GuestStatementBudget(), err
	}
	budget, err := h.budgetOf(ctx, principal)
	if err != nil {
		return nil, budget, err
	}
	c := h.begin(OperationStatement, principal, target, optionsOf(opts))
	// The gate comes first: a kind that is not admitted for a statement is refused before any link rule is looked at or the reach is computed. Only the host and the person's own window follow links, so
	// the statement of an agent has none whatever its request says, and it keeps the guest budget that [Hub.budgetOf] chose above.
	if !c.admitsOperation() {
		return nil, GuestStatementBudget(), kindForbidden()
	}
	if mode != "" {
		c.beginLinks(ctx, mode, nil)
	}
	if err = c.reachable(ctx); err != nil {
		var none noRecordError
		if errors.As(err, &none) {
			err = none.words
		}
		return nil, GuestStatementBudget(), err
	}
	return c, budget, nil
}

// The words of the refusal of a statement whose plan costs more than its caller's budget allows: the code of a request that goes past a limit of the host, and the hub's fixed sentence.
const (
	overBudgetCode     = "RESOURCE_LIMIT"
	overBudgetSentence = "The statement costs more than this caller may run."
)

// overBudget is the answer to a statement whose plan costs more than its caller's budget allows. It says no number: a caller that wants them asks for the plan.
func overBudget() error {
	return resourcev2.NewError(overBudgetCode, overBudgetSentence)
}

// OverBudget says whether err is the refusal of a statement whose plan costs more than the budget of its caller allows, which the hub gives before anything of the history is read for the
// statement. It says nothing else of the error: a caller that tells a refusal in words of its own can tell this one apart from every other limit.
func OverBudget(err error) bool {
	var refusal *resourcev2.ResourceOperationError
	return errors.As(err, &refusal) && refusal.Code == overBudgetCode && refusal.Message == overBudgetSentence
}

// planBroken is the answer to a history that said a cost that no plan has.
func planBroken() error {
	return resourcev2.NewError("INTERNAL", "Graph history returned a cost that no plan has.")
}

// runBeyondPlan is the answer to a history that ran a statement for more than its plan said it costs, which the seam says a run never does.
func runBeyondPlan() error {
	return resourcev2.NewError("INTERNAL", "Graph history ran a statement for more than its plan said.")
}
