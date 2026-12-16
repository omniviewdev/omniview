package graphquery

import (
	"cmp"
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The runs of a read of changes and of a diff. The history keeps the runs of actions apart from the changes of resources and reads them by the populations of the resources they touched,
// so a read around one resource asks for the populations of its neighbourhood and holds each run to the resources of it: a run that touched another resource of the same population is
// not one of them, and a link of a run to a resource that is not of the neighbourhood is not told. A read of populations holds each run to none: every resource of its populations belongs
// to it.
//
// What the caller may read decides before anything of this is asked. The history is asked for populations of the reach only, and the resources of a neighbourhood that a read which follows
// links reaches are those the caller is told of, by the same walk that admits the changes (see [changeScope.expand]): a resource that is refused is no member and no bridge, and the
// populations that the history is asked for are those of the members alone. A page is cut by the runs it holds and never by the ones it leaves out: the history is read on, as a page of
// changes is filled, until the page holds as many runs as it may or the window ends, and it says that another page follows only when a run follows that the caller is told of.

// runsAround says what a read of runs around one resource is of: the neighbourhood of the resource as it was at the start of the window and as it was at its end.
type runsAround struct {
	root          graphhistory.Ref
	up, down      int
	relationships []string
}

// runScope is what the runs of a read are held to.
type runScope struct {
	// members is every resource of the neighbourhood that the caller is told of, and is nil for a read of populations.
	members map[graphhistory.Ref]struct{}
	// populations are the populations that the history is asked for the runs of: those of the members, or every one that the reach holds.
	populations []graphhistory.Population
}

// held says whether a run belongs to a read, and returns it with the links to the resources of the read alone. It never changes the run it is given.
func (s *runScope) held(run *graphhistory.ActionRun) (graphhistory.ActionRun, bool) {
	if s.members == nil {
		return *run, true
	}
	kept := *run
	kept.Links = slices.DeleteFunc(slices.Clone(run.Links), func(link graphhistory.ActionLink) bool {
		_, member := s.members[link.Node]
		return !member
	})
	return kept, len(kept.Links) != 0
}

// runsRead is a read of the runs of one read of changes, or of one diff.
type runsRead struct {
	c *call
	// around is what the read is of, and is nil for a read of the populations that the reach holds.
	around *runsAround
	// from is the start of the window, exclusive.
	from graphhistory.Instant
	// detail is how much of a run the caller is shown.
	detail Detail
	// scope is what the runs are held to, worked out when the first page is read.
	scope *runScope
}

// page reads one page of the runs of the window that ends at end (the first page's own instant when it is empty), oldest first, at most limit of them after the place a cursor names. The
// runs are those of the read alone, and the cursor that goes on is the one after the last of them.
func (r *runsRead) page(ctx context.Context, end graphhistory.Instant, limit int, cursor string) (runFeed, error) {
	scope, err := r.scoped(ctx, end)
	if err != nil {
		return runFeed{}, err
	}
	got, err := r.read(ctx, scope, end, limit, cursor)
	if err != nil {
		return runFeed{}, err
	}
	out := graphhistory.PopulationActionRunsResult{Runs: got.Runs, Next: got.Next, Settled: got.Settled}
	// Each refill asks for at most the room that is left, so that when the page fills, its cursor is that of its last run.
	for out.Next != "" && len(out.Runs) < limit {
		if got, err = r.read(ctx, scope, end, limit-len(out.Runs), out.Next); err != nil {
			return runFeed{}, err
		}
		out.Runs, out.Next = append(out.Runs, got.Runs...), got.Next
	}
	// A cursor is promised only when a run that the caller is told of follows: every run of a read of populations is.
	if out.Next != "" && scope.members != nil {
		if out.Next, err = r.successor(ctx, scope, end, out.Next); err != nil {
			return runFeed{}, err
		}
	}
	feed := runFeed{read: true, out: out, times: nil, last: 0}
	return feed, feed.stamp()
}

// read reads one page of the history's runs of the populations of the read, at most ask of them, and holds it to what the read is of: the runs it returns are those that the caller is told of, with
// their links to the resources of the read alone, and its cursor is the history's, after the last run of the page that was read, told or not.
func (r *runsRead) read(ctx context.Context, scope *runScope, end graphhistory.Instant, ask int, cursor string) (graphhistory.PopulationActionRunsResult, error) {
	c := r.c
	query := graphhistory.PopulationActionRunsQuery{Populations: scope.populations, From: r.from, To: end, Limit: ask, Cursor: cursor, Allow: c.reach.Allow()}
	page, err := c.hub.reader.PopulationActionRuns(ctx, query)
	if err != nil {
		return graphhistory.PopulationActionRunsResult{}, c.words(ctx, err)
	}
	if err = page.Validate(query); err != nil {
		return graphhistory.PopulationActionRunsResult{}, resourcev2.NewError("INTERNAL", "Graph history returned an invalid action run page.")
	}
	if scope.members == nil {
		return page, nil
	}
	told := make([]graphhistory.ActionRun, 0, len(page.Runs))
	for i := range page.Runs {
		if run, held := scope.held(&page.Runs[i]); held {
			told = append(told, run)
		}
	}
	page.Runs = told
	return page, nil
}

// successor reads the history on after a cursor for a run that the caller is told of. It returns the cursor when one follows, and none when the window ends first.
func (r *runsRead) successor(ctx context.Context, scope *runScope, end graphhistory.Instant, after string) (string, error) {
	for at := after; at != ""; {
		got, err := r.read(ctx, scope, end, MaxActionRuns, at)
		if err != nil {
			return "", err
		}
		if len(got.Runs) != 0 {
			return after, nil
		}
		at = got.Next
	}
	return "", nil
}

// scoped works out what the runs are held to, once for the read: the populations of the reach when it is of them, and otherwise the members of the neighbourhood.
func (r *runsRead) scoped(ctx context.Context, end graphhistory.Instant) (*runScope, error) {
	if r.scope != nil {
		return r.scope, nil
	}
	if r.around == nil {
		r.scope = &runScope{members: nil, populations: r.c.reach.Allow()}
		return r.scope, nil
	}
	members, err := r.c.membersAround(ctx, r.around, r.from, end)
	if err != nil {
		return nil, err
	}
	r.scope = &runScope{members: members, populations: populationsOfRefs(members)}
	return r.scope, nil
}

// populationsOfRefs lists the populations of some resources, in order, so that the cursors of the history, which are good for the populations that gave them, are the same on every page.
func populationsOfRefs(refs map[graphhistory.Ref]struct{}) []graphhistory.Population {
	populations := make([]graphhistory.Population, 0, len(refs))
	for ref := range refs {
		population := graphhistory.Population{Environment: ref.Environment, Type: ref.Type, Scope: ref.Scope}
		if !slices.Contains(populations, population) {
			populations = append(populations, population)
		}
	}
	slices.SortFunc(populations, func(a, b graphhistory.Population) int {
		return cmp.Or(cmp.Compare(a.Environment, b.Environment), cmp.Compare(a.Type, b.Type), cmp.Compare(a.Scope, b.Scope))
	})
	return populations
}

// membersAround lists the resources of the neighbourhood of a resource as it was at the start of a window and as it was at its end, that the caller is told of: the union of the two, as
// the history reads it for the changes of a window. A read that follows links walks them as the changes do, admitting each far end for the caller and never crossing a refused one; any other read
// follows the edges that resources declare, all of them within the reach, which the host admitted when it made the call.
func (c *call) membersAround(ctx context.Context, around *runsAround, from, end graphhistory.Instant) (map[graphhistory.Ref]struct{}, error) {
	allow := c.reach.Allow()
	members := map[graphhistory.Ref]struct{}{around.root: {}}
	if around.up == 0 && around.down == 0 {
		return members, nil
	}
	if c.link != nil {
		query := graphhistory.ChangesQuery{
			Root: around.root, Up: around.up, Down: around.down, Relationships: around.relationships, Links: true, Weak: c.link.weak(), From: from, To: end, Limit: 0, Cursor: "", Allow: allow,
		}
		scope := changeScope{c: c, peek: nil, members: map[graphhistory.Ref]bool{around.root: true}, walked: true}
		var page graphhistory.ChangesResult
		if err := scope.expand(ctx, &query, &page); err != nil {
			return nil, err
		}
		for ref, told := range scope.members {
			if told {
				members[ref] = struct{}{}
			}
		}
		return members, nil
	}
	for _, at := range c.windowEnds(around.root, from, end) {
		hood, err := c.hub.reader.Neighbourhood(ctx, graphhistory.NeighbourhoodQuery{
			Root: around.root, At: at, Up: around.up, Down: around.down, Relationships: around.relationships, Links: false, Weak: false, Beyond: false,
			Attributes: nil, MaxNodes: 0, Allow: allow,
		})
		if err != nil {
			return nil, c.words(ctx, err)
		}
		if err = checkBounds(len(hood.Nodes), MaxNeighbourhoodNodes, hood.Coverage, allow); err != nil {
			return nil, err
		}
		for i := range hood.Nodes {
			if !c.within(hood.Nodes[i].Ref) {
				return nil, resourcev2.NewError("INTERNAL", "Graph history returned a resource the caller may not read.")
			}
			members[hood.Nodes[i].Ref] = struct{}{}
		}
	}
	return members, nil
}

// windowEnds are the instants whose neighbourhoods a window around a resource is of: its end, and its start, which is the start of the history when the window begins before it or has no
// start of its own. A window whose start is its end is of one.
func (c *call) windowEnds(root graphhistory.Ref, from, end graphhistory.Instant) []graphhistory.Instant {
	for _, horizon := range c.horizons {
		if horizon.Environment == root.Environment {
			from = latest(from, horizon.HistoryStart)
			break
		}
	}
	if from == "" || from == end {
		return []graphhistory.Instant{end}
	}
	return []graphhistory.Instant{end, from}
}

// changeRuns names the runs of a page in the caller's terms, each with the instant the history recorded it at, and decides what the caller is told of each: the whole of it for a person at a
// window of the host, and for every other caller a name of the hub's in place of the identifier of the run, no session label and no parameter hash. A run that touched more resources than a page
// lists says so in the truncation.
func (r *runsRead) changeRuns(ctx context.Context, runs []graphhistory.ActionRun, truncation *Truncation) ([]ChangeRun, error) {
	told := make([]ChangeRun, 0, len(runs))
	if len(runs) == 0 {
		return told, nil
	}
	translated, err := r.c.runChangesOf(ctx, &graphhistory.PopulationActionRunsResult{Runs: runs, Next: "", Settled: ""}, r.detail, truncation)
	if err != nil {
		return nil, err
	}
	for i := range translated {
		told = append(told, ChangeRun{RunChange: translated[i], At: Instant(runs[i].Recorded)})
	}
	return told, nil
}

// diffRuns reads the runs that the history recorded between the two instants of a diff and that touched the neighbourhood of its resource, as the diff has it: the first MaxActionRuns of them,
// oldest first, and the truncation says when more were left out. A diff with no later instant ends where the history says that its answer is complete up to.
func (c *call) diffRuns(ctx context.Context, asked *graphhistory.DiffQuery, settled graphhistory.Instant, detail Detail, truncation *Truncation) ([]ChangeRun, error) {
	end := cmp.Or(asked.To, graphhistory.Instant(settledOf(settled)))
	reading := runsRead{
		c: c, around: &runsAround{root: asked.Root, up: asked.Up, down: asked.Down, relationships: asked.Relationships}, from: asked.From, detail: detail, scope: nil,
	}
	feed, err := reading.page(ctx, end, MaxActionRuns, "")
	if err != nil {
		return nil, err
	}
	if feed.out.Next != "" {
		truncation.Truncated = true
		if !slices.Contains(truncation.Causes, CauseRows) {
			truncation.Causes = append(truncation.Causes, CauseRows)
		}
	}
	return reading.changeRuns(ctx, feed.out.Runs, truncation)
}
