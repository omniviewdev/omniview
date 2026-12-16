package graphquery

import (
	"context"
	"hash"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Detail is the most a caller is to be shown of an action run. Only an authenticated host window
// can see the session and the parameters, even when a caller requests the full run.
type Detail int

// The details of an action run.
const (
	// DetailTrimmed omits the session label and parameter and evidence hashes, and replaces each run identifier with a name of the hub's:
	// a keyed digest of it, which is the same for the same run in every read of the process and which nothing else of the host shows. The identifier of a run is the
	// identifier of the record the host keeps of it in its activity list, which says who made the run: a caller that is shown the one must not be able to join it to the other.
	DetailTrimmed Detail = iota
	// DetailFull lists the runs as they were recorded: with their identifier, their session label and their parameter hash.
	DetailFull
)

func (h *Hub) actionDetail(ctx context.Context, principal invocation.Principal, requested Detail) Detail {
	if requested == DetailFull && h.ownWindow(ctx, principal) {
		return DetailFull
	}
	return DetailTrimmed
}

// ActionRuns returns the completed attempts linked to one exact resource incarnation, newest first, when the request names a resource, and otherwise the attempts that touched
// resources of the populations of a connection, oldest first (see [Hub.populationRuns]). The caller may read the resource, and the incarnation is
// required. A run that was recorded against another name of the resource is never mixed in. A clearing of the history, started or finished while the read
// ran, ends the read without an answer. The cursor of a page is the hub's, sealed for the caller and the request it continues.
func (h *Hub) ActionRuns(ctx context.Context, principal invocation.Principal, request ActionRunsRequest, detail Detail, opts ...Option) (ActionRunsResult, error) {
	if request.Target.Reference == nil {
		return h.populationRuns(ctx, principal, &request, detail, opts)
	}
	if err := validateActionRuns(request); err != nil {
		return ActionRunsResult{}, err
	}
	c, cursor, err := h.openPage(ctx, OperationActionRuns, principal, request.Target, request.Cursor, func(f *fields) *fields {
		return f.flag(false).target(&request.Target).text(string(request.From), string(request.To)).count(request.Limit).flag(request.TrimRuns)
	}, opts)
	if err != nil {
		return ActionRunsResult{}, err
	}
	reference := *request.Target.Reference
	query := graphhistory.ActionRunsQuery{
		Node: c.root, Incarnation: *reference.Incarnation, Allow: c.reach.Allow(),
		From: graphhistory.Instant(request.From), To: graphhistory.Instant(request.To), Limit: request.Limit, Cursor: cursor,
	}
	if err = query.Validate(); err != nil {
		return ActionRunsResult{}, c.words(ctx, err)
	}
	environments := []graphhistory.Environment{query.Node.Environment}
	cleared := h.gate.ClearedIn(environments)
	if h.gate.ClearingIn(query.Node.Environment) {
		return ActionRunsResult{}, resourcev2.NewError("UNAVAILABLE", "This graph history is being cleared.")
	}
	out, err := c.readExactRuns(ctx, query)
	if err != nil {
		return ActionRunsResult{}, err
	}
	if request.TrimRuns {
		detail = DetailTrimmed
	}
	result, err := c.projectRuns(ctx, out, query, h.actionDetail(ctx, principal, detail))
	if err != nil {
		return ActionRunsResult{}, err
	}
	if err = c.stillReachable(ctx, query.Node, environments, cleared); err != nil {
		return ActionRunsResult{}, err
	}
	return result, nil
}

func validateActionRuns(request ActionRunsRequest) error {
	if err := ValidateTarget(request.Target, TargetResource); err != nil {
		return err
	}
	if len(request.Units) != 0 {
		return Invalid("A read of the runs of one resource names no unit: name a connection for the runs of populations.")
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
func (c *call) stillReachable(ctx context.Context, root graphhistory.Ref, environments []graphhistory.Environment, cleared graphhistory.Instant) error {
	reference := *c.target.Reference
	if err := c.hub.admit(ctx, c.operation, access.Location{PluginID: c.target.PluginID, Route: c.target.Route, Reference: reference}); err != nil {
		return err
	}
	reach, now, why, err := c.resolve(ctx)
	if err != nil {
		return err
	}
	if why != access.Reads {
		return c.refusal(ctx, why)
	}
	if now != root {
		return connectionChanged()
	}
	c.reach, c.root = reach, now
	if !c.hub.gate.Active() || !c.hub.gate.Enabled(c.target.PluginID, c.target.Route.Connection) {
		return c.words(ctx, graphhistory.Unavailable(graphhistory.ReasonOff))
	}
	if c.hub.gate.ClearedIn(environments) != cleared || c.hub.gate.ClearingIn(root.Environment) {
		return resourcev2.NewError("UNAVAILABLE", "This graph history changed while it was read.")
	}
	return invocation.Recheck(ctx)
}

// The host records one intended resource per attempt. A projected receipt alone
// proves nothing about that target. Require a target link and, for populations,
// admission of every target before any run or link cut. An exact query already
// checked each link against the one admitted resource and incarnation.
func targetsAdmitted(run *graphhistory.ActionRun, members map[graphhistory.Ref]bool) bool {
	found := false
	for i := range run.Links {
		link := &run.Links[i]
		if link.Role != graphhistory.ActionRoleTarget {
			continue
		}
		if members != nil && !members[link.Node] {
			return false
		}
		found = true
	}
	return found
}

type agentRunPage struct {
	graphhistory.ActionRunsResult
	bytes int
}

// Add only full batches: a seam cursor cannot resume in the middle of one.
func (p *agentRunPage) add(out *graphhistory.ActionRunsResult, limit int) bool {
	start := len(p.Runs)
	for i := range out.Runs {
		run := &out.Runs[i]
		if !targetsAdmitted(run, nil) {
			continue
		}
		p.bytes += run.EncodedBytes()
		if start == limit || (start > 0 && graphhistory.ActionRunsPageBytes(len(p.Runs)+1, p.bytes, out.Next) > graphhistory.MaxActionRunsPageBytes) {
			p.Runs = p.Runs[:start]
			return false
		}
		p.Runs = append(p.Runs, *run)
	}
	if len(p.Runs) != start {
		p.Next = out.Next
	}
	return true
}

func allTargeted(runs []graphhistory.ActionRun) bool {
	for i := range runs {
		if !targetsAdmitted(&runs[i], nil) {
			return false
		}
	}
	return true
}

// readExactRuns validates each batch before filtering. Look past a full page
// too: a hidden tail must not create a continuation. Keep the cursor of the
// last batch used, never one from the hidden tail.
func (c *call) readExactRuns(ctx context.Context, query graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
	limit := query.Limit
	if limit == 0 {
		limit = graphhistory.DefaultActionRuns
	}
	var result agentRunPage
	var previous *graphhistory.ActionRun
	for {
		out, err := c.hub.reader.ActionRuns(ctx, query)
		if err != nil {
			return graphhistory.ActionRunsResult{}, c.words(ctx, err)
		}
		if out.Validate(query) != nil || !orderedBatch(previous, out.Runs) {
			return graphhistory.ActionRunsResult{}, invalidRunPage()
		}
		if c.principal.Kind() != invocation.KindAgent || (len(result.Runs) == 0 && out.Next == "" && allTargeted(out.Runs)) {
			return out, nil
		}
		if !result.add(&out, limit) {
			return result.ActionRunsResult, nil
		}
		if out.Next == "" {
			result.Next = ""
			return result.ActionRunsResult, nil
		}
		previous = &out.Runs[len(out.Runs)-1]
		query.Cursor, query.Limit = out.Next, limit-len(result.Runs)
	}
}

// The seam checks order inside each batch. Check the seam between batches
// too, including when every row is hidden, so a repeated page cannot loop.
func orderedBatch(before *graphhistory.ActionRun, runs []graphhistory.ActionRun) bool {
	if before == nil || len(runs) == 0 {
		return true
	}
	after := &runs[0]
	left, _ := before.Finished.Micros()
	right, _ := after.Finished.Micros()
	return left > right || left == right && before.RunID > after.RunID
}

// projectRuns names independently admitted rollback targets and prefers the
// explicit receipt of an affected resource when both roles match.
func (c *call) projectRuns(ctx context.Context, out graphhistory.ActionRunsResult, query graphhistory.ActionRunsQuery, detail Detail) (ActionRunsResult, error) {
	scope := c.changeScope(nil)
	origins, err := scope.rollbackTargets(ctx, out.Runs, &query, nil)
	if err != nil {
		return ActionRunsResult{}, err
	}
	var names hash.Hash
	if detail != DetailFull {
		names = c.hub.rows.mac()
	}
	runs := make([]ActionRun, len(out.Runs))
	for i := range out.Runs {
		run := &out.Runs[i]
		if run.PluginID != c.target.PluginID {
			return ActionRunsResult{}, invalidRunPage()
		}
		link := &run.Links[0]
		for j := 1; j < len(run.Links); j++ {
			if run.Links[j].Role == graphhistory.ActionRoleAffected {
				link = &run.Links[j]
			}
		}
		runs[i] = ActionRun{
			RunID: "", ActionID: run.ActionID, ActorKind: run.ActorKind, SessionLabel: "", ParamsHash: "", Origin: origins.project(run, names),
			Started: Instant(run.Started), Finished: Instant(run.Finished), Outcome: run.Outcome, Role: link.Role, Disposition: link.Disposition, Incomplete: run.Incomplete, Links: nil,
		}
		if detail == DetailFull {
			runs[i].RunID, runs[i].SessionLabel, runs[i].ParamsHash = run.RunID, run.SessionLabel, run.ParamsHash
		} else {
			runs[i].RunID = rowKeyOf(names, run.RunID)
		}
	}
	next, err := c.sealed(out.Next)
	if err != nil {
		return ActionRunsResult{}, err
	}
	return ActionRunsResult{Runs: runs, Next: next, Trimmed: names != nil, Settled: "", Truncation: nil, Skipped: c.skipped()}, nil
}

type runIdentity struct {
	environment graphhistory.Environment
	id          string
}

// rollbackTargets holds only independently admitted runs. A rollback is not itself proof
// that the caller may know the Activity ID (or even the keyed name) of the original.
type rollbackTargets map[runIdentity]bool

func (s *changeScope) rollbackTargets(
	ctx context.Context, runs []graphhistory.ActionRun, exact *graphhistory.ActionRunsQuery, populations []graphhistory.Population,
) (rollbackTargets, error) {
	var targets rollbackTargets
	for i := range runs {
		run := &runs[i]
		if run.Origin != nil && run.Origin.OfRun != "" && run.Origin.OfRun != run.RunID {
			if targets == nil {
				targets = make(rollbackTargets)
			}
			targets[runIdentity{run.Environment, run.Origin.OfRun}] = false
		}
	}
	if len(targets) == 0 {
		return targets, nil
	}
	found, matchErr := s.matchOrigins(ctx, targets, runs, false)
	if matchErr != nil {
		return nil, matchErr
	}
	// A prior page or window may contain the original. There is no by-ID read: use one
	// bounded search for all origins on the page, withholding any name we cannot prove.
	cursor := ""
	for reads := 0; found < len(targets) && reads < maxFeedReads; reads++ {
		batch, next, err := s.originPage(ctx, exact, populations, cursor)
		if err != nil {
			return nil, err
		}
		added, err := s.matchOrigins(ctx, targets, batch, exact == nil)
		if err != nil {
			return nil, err
		}
		found += added
		if next == "" {
			break
		}
		cursor = next
	}
	return targets, nil
}

func (s *changeScope) matchOrigins(ctx context.Context, targets rollbackTargets, batch []graphhistory.ActionRun, checkLinks bool) (int, error) {
	found := 0
	for i := range batch {
		run := &batch[i]
		id := runIdentity{run.Environment, run.RunID}
		if admitted, needed := targets[id]; !needed || admitted || run.PluginID != s.c.target.PluginID {
			continue
		}
		if !checkLinks && s.c.principal.Kind() == invocation.KindAgent && !targetsAdmitted(run, nil) {
			continue
		}
		if checkLinks {
			visible, err := s.admittedRun(ctx, run)
			if err != nil {
				return 0, err
			}
			if len(visible.Links) == 0 {
				continue
			}
		}
		targets[id] = true
		found++
	}
	return found, nil
}

func (s *changeScope) originPage(
	ctx context.Context, exact *graphhistory.ActionRunsQuery, populations []graphhistory.Population, cursor string,
) ([]graphhistory.ActionRun, string, error) {
	if exact == nil {
		page, err := s.c.readRuns(ctx, graphhistory.PopulationActionRunsQuery{
			Populations: populations, From: "", To: "", Limit: MaxActionRuns, Cursor: cursor, Allow: s.c.reach.Allow(),
		})
		return page.Runs, page.Next, err
	}
	query := graphhistory.ActionRunsQuery{Node: exact.Node, Incarnation: exact.Incarnation, From: "", To: "", Limit: MaxActionRuns, Cursor: cursor, Allow: exact.Allow}
	page, err := s.c.hub.reader.ActionRuns(ctx, query)
	if err != nil {
		return nil, "", s.c.words(ctx, err)
	}
	if err = page.Validate(query); err != nil {
		return nil, "", invalidRunPage()
	}
	return page.Runs, page.Next, nil
}

func (targets rollbackTargets) project(run *graphhistory.ActionRun, names hash.Hash) *ActionOrigin {
	if run.Origin == nil {
		return nil
	}
	out := ActionOrigin(*run.Origin)
	if out.OfRun == run.RunID || !targets[runIdentity{run.Environment, out.OfRun}] {
		out.OfRun = ""
	}
	if names != nil {
		out.EvidenceHash = ""
		// OfRun is an activity ID too. Use the same key as the earlier row, never its raw ID.
		if out.OfRun != "" {
			out.OfRun = rowKeyOf(names, out.OfRun)
		}
	}
	return &out
}

// A run can name resources of more than one connection. Bracket all reads, including
// membership, look-ahead and rollback admission, with the same clear and authority checks.
type runGuard struct {
	gate         Gate
	environments []graphhistory.Environment
	cleared      graphhistory.Instant
}

func (c *call) beginRunRead() (runGuard, error) {
	environments := environmentsWhere(c.reach.Allow(), everyPopulation)
	gate := c.hub.gate
	cleared := gate.ClearedIn(environments)
	if slices.ContainsFunc(environments, gate.ClearingIn) {
		return runGuard{}, resourcev2.NewError("UNAVAILABLE", "This graph history is being cleared.")
	}
	return runGuard{gate: gate, environments: environments, cleared: cleared}, nil
}

func (g runGuard) finish(ctx context.Context) error {
	if g.gate.ClearedIn(g.environments) != g.cleared || slices.ContainsFunc(g.environments, g.gate.ClearingIn) {
		return resourcev2.NewError("UNAVAILABLE", "This graph history changed while it was read.")
	}
	return invocation.Recheck(ctx)
}
