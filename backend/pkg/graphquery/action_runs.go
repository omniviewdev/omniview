package graphquery

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Detail is how much of an action run a caller is shown. The host decides it from who the caller is and the hub applies it: what a run says of the session that
// made it and of its parameters is for a person at a window of the host.
type Detail int

// The details of an action run.
const (
	// DetailTrimmed lists the same runs with an empty session label and an empty parameter hash.
	DetailTrimmed Detail = iota
	// DetailFull lists the runs with their session label and their parameter hash.
	DetailFull
)

// ActionRuns returns the completed attempts linked to one exact resource incarnation, newest first. The caller may read the resource, and the incarnation is
// required. A run that was recorded against another name of the resource is never mixed in. A clearing of the history, started or finished while the read
// ran, ends the read without an answer.
func (h *Hub) ActionRuns(ctx context.Context, principal invocation.Principal, request HistoryRequest, detail Detail) (ActionRunsResult, error) {
	if err := validateActionRuns(request); err != nil {
		return ActionRunsResult{}, err
	}
	c, err := h.open(ctx, OperationActionRuns, principal, request.Target)
	if err != nil {
		return ActionRunsResult{}, err
	}
	reference := *request.Target.Reference
	query := graphhistory.ActionRunsQuery{
		Node: subject(c.reach.Environment, reference), Incarnation: *reference.Incarnation, Allow: c.reach.Allow,
		From: graphhistory.Instant(request.From), To: graphhistory.Instant(request.To), Limit: request.Limit, Cursor: request.Cursor,
	}
	if err = query.Validate(); err != nil {
		return ActionRunsResult{}, c.words(ctx, err)
	}
	environments := []graphhistory.Environment{query.Node.Environment}
	cleared := h.gate.ClearedIn(environments)
	if h.gate.ClearingIn(query.Node.Environment) {
		return ActionRunsResult{}, resourcev2.NewError("UNAVAILABLE", "This graph history is being cleared.")
	}
	out, err := h.reader.ActionRuns(ctx, query)
	if err != nil {
		return ActionRunsResult{}, c.words(ctx, err)
	}
	result, err := projectRuns(out, query, c.target.PluginID, detail)
	if err != nil {
		return ActionRunsResult{}, err
	}
	if err = c.stillReachable(ctx, query.Node.Environment, environments, cleared); err != nil {
		return ActionRunsResult{}, err
	}
	return result, nil
}

func validateActionRuns(request HistoryRequest) error {
	if err := ValidateTarget(request.Target, TargetResource); err != nil {
		return err
	}
	if uid := request.Target.Reference.Incarnation; uid == nil || *uid == "" || !ValidText(*uid) {
		return Invalid("Action history requires a valid resource incarnation.")
	}
	if err := validateWindow(request.From, request.To); err != nil {
		return err
	}
	return validatePage(request.Limit, MaxActionRuns, request.Cursor)
}

// stillReachable checks, when the read of the history is over, that what it read is still what the caller may read: the same incarnation is admitted, the
// connection still reaches the same environment, the history is still on, and no clearing of it began or finished meanwhile.
func (c *call) stillReachable(ctx context.Context, environment graphhistory.Environment, environments []graphhistory.Environment, cleared graphhistory.Instant) error {
	reference := *c.target.Reference
	if err := c.hub.admit(ctx, c.operation, Location{PluginID: c.target.PluginID, Route: c.target.Route, Reference: reference}); err != nil {
		return err
	}
	if err := c.reachOf(ctx); err != nil {
		return err
	}
	if c.reach.Environment != environment {
		return resourcev2.NewError("RESET_REQUIRED", "The connection changed while the history was read.")
	}
	if !c.hub.gate.Active() || !c.hub.gate.Enabled(c.target.PluginID, c.target.Route.Connection) {
		return c.words(ctx, graphhistory.Unavailable(graphhistory.ReasonOff))
	}
	if c.hub.gate.ClearedIn(environments) != cleared || c.hub.gate.ClearingIn(environment) {
		return resourcev2.NewError("UNAVAILABLE", "This graph history changed while it was read.")
	}
	return invocation.Recheck(ctx)
}

// projectRuns checks a page of runs against the query and names each run in relation to the incarnation that was asked about: the link of the run that matches
// it, and the explicit receipt of an affected resource in preference to the requested target when both match.
func projectRuns(out graphhistory.ActionRunsResult, query graphhistory.ActionRunsQuery, pluginID string, detail Detail) (ActionRunsResult, error) {
	invalid := resourcev2.NewError("INTERNAL", "Graph history returned an invalid action run page.")
	if err := out.Validate(query); err != nil {
		return ActionRunsResult{}, invalid
	}
	runs := make([]ActionRun, len(out.Runs))
	for i := range out.Runs {
		run := &out.Runs[i]
		if run.PluginID != pluginID {
			return ActionRunsResult{}, invalid
		}
		link := &run.Links[0]
		for j := 1; j < len(run.Links); j++ {
			if run.Links[j].Role == graphhistory.ActionRoleAffected {
				link = &run.Links[j]
			}
		}
		runs[i] = ActionRun{
			RunID: run.RunID, ActionID: run.ActionID, ActorKind: run.ActorKind, SessionLabel: "", ParamsHash: "",
			Started: Instant(run.Started), Finished: Instant(run.Finished), Outcome: run.Outcome, Role: link.Role, Disposition: link.Disposition, Incomplete: run.Incomplete,
		}
		if detail == DetailFull {
			runs[i].SessionLabel, runs[i].ParamsHash = run.SessionLabel, run.ParamsHash
		}
	}
	return ActionRunsResult{Runs: runs, Next: out.Next}, nil
}
