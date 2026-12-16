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

// StatementBudget is the most the plan of a statement may cost the caller that runs it, in the four numbers of [StatementCost]. A statement whose plan costs more than the budget allows in
// any of them is refused before it runs. A number that is zero bounds nothing: the person's own windows and the host are held to the ceilings of the history alone, which refuses a plan over
// them with a diagnostic of its own, and the hub adds none.
type StatementBudget struct {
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
	return StatementBudget{Rounds: 0, Operations: 0, Anchors: 0, Rows: 0}
}

// GuestStatementBudget is the budget of every other caller that may run statements: an agent, and a window that is not the person's own (a page of a browser, a session of the audit
// gateway). Its numbers are set so that the most expensive plan that fits in all four runs in the time of a read of the history, and docs/graph/budgets.md holds the measurements.
func GuestStatementBudget() StatementBudget {
	return StatementBudget{Rounds: GuestStatementRounds, Operations: GuestStatementOperations, Anchors: GuestStatementAnchors, Rows: GuestStatementRows}
}

// over reports whether a plan costs more than the budget allows in any of its four numbers.
func (b StatementBudget) over(cost StatementCost) bool {
	return above(cost.Rounds, b.Rounds) || above(cost.Operations, b.Operations) || above(cost.Anchors, b.Anchors) || above(cost.Rows, b.Rows)
}

// above reports whether a number is over a bound that is set: a bound of zero says there is none.
func above(n, bound int) bool { return bound > 0 && n > bound }

// beyond reports whether a cost is more than another in any of its four numbers.
func (c StatementCost) beyond(planned StatementCost) bool {
	return c.Rounds > planned.Rounds || c.Operations > planned.Operations || c.Anchors > planned.Anchors || c.Rows > planned.Rows
}

// statementCostOf names the cost that the history said in the terms of a window.
func statementCostOf(cost graphhistory.StatementCost) StatementCost {
	return StatementCost{Rounds: cost.Rounds, Operations: cost.Operations, Anchors: cost.Anchors, Rows: cost.Rows}
}

// isPlanCost reports whether a cost is one that a plan can have: it makes at least one round of at least one read, and no number of it is negative. A history that says another has no
// cost to hold to a budget, which is its fault and not the request's.
func isPlanCost(cost graphhistory.StatementCost) bool {
	return cost.Rounds >= 1 && cost.Operations >= 1 && cost.Anchors >= 0 && cost.Rows >= 0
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
	return OwnStatementBudget(), resourcev2.NewError("FORBIDDEN", "Statements are not read by this kind of caller.")
}

// openStatement is open for a statement, which also learns its budget: the call must be the caller's, its kind must run statements, and both are decided before the reach is computed
// or the history is asked anything, so that a caller whose kind runs none costs the host nothing and is told nothing but that.
func (h *Hub) openStatement(ctx context.Context, principal invocation.Principal, target Target, opts []Option) (*call, StatementBudget, error) {
	if err := h.admits(ctx, principal, OperationStatement); err != nil {
		return nil, OwnStatementBudget(), err
	}
	budget, err := h.budgetOf(ctx, principal)
	if err != nil {
		return nil, budget, err
	}
	c := h.begin(OperationStatement, principal, target, optionsOf(opts))
	if err = c.reachable(ctx); err != nil {
		var none noRecordError
		if errors.As(err, &none) {
			return nil, budget, none.words
		}
		return nil, budget, err
	}
	return c, budget, nil
}

// overBudget is the answer to a statement whose plan costs more than its caller's budget allows. It says no number: a caller that wants them asks for the plan.
func overBudget() error {
	return resourcev2.NewError("RESOURCE_LIMIT", "The statement costs more than this caller may run.")
}

// planBroken is the answer to a history that said a cost that no plan has.
func planBroken() error {
	return resourcev2.NewError("INTERNAL", "Graph history returned a cost that no plan has.")
}

// runBeyondPlan is the answer to a history that ran a statement for more than its plan said it costs, which the seam says a run never does.
func runBeyondPlan() error {
	return resourcev2.NewError("INTERNAL", "Graph history ran a statement for more than its plan said.")
}
