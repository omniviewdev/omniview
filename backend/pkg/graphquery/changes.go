package graphquery

import (
	"cmp"
	"context"
	"slices"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Changes returns what changed in a window among one resource and its neighbours, as slim entries in order of time, a page at a time, optionally with action runs. The neighbours are those of
// the resource as it was at the start of the window and as it was at its end: a resource linked to it only inside the window may be missing. As for a
// neighbourhood, a resource that the connection does not observe, and a relationship that reaches one, is not among them. The cursor of a page is the hub's, sealed for
// the holder and the request it continues. The first page holds the root to the incarnation its reference names: when the history recorded another at the address as of the end of the window, the
// read is answered as a history of a resource that was never recorded is (see [staleIncarnation]).
//
// A request that follows links (its mode is not off, and the host has rules that join keys) is answered with the links that keys make as it is with the edges that resources declare: a link
// opens and closes in the window as an edge does, and says what made it (the kind of the key, the rule, its strength, and the kind of the second key of a pair, never a value). The history joins
// the keys of the resources it records, at every instant of the window; a resource that is live only has no history, so its links are left out, and the coverage names the types that were:
// the live key index holds what is now, and a window is no instant. The reach is widened to the connections the caller may read that bear keys, as a neighbourhood's is, each end of a link is
// admitted for the caller again, and what the history counts of the holders it left out is withheld, as a neighbourhood withholds it: it counts resources the hub cannot check. Only a window
// or the host follows links, and a stub is no part of the answer. The runs of such a read are those that touched the resources the caller is told of, the far end of a link among them.
//
// A request that names connections reads their admitted populations and follows no links. The cursor holds where both feeds of the history stand; the page is complete up to
// the earlier of the instants that the two feeds are (see [changesWindow]).
func (h *Hub) Changes(ctx context.Context, principal invocation.Principal, request ChangesRequest, opts ...Option) (Changes, error) {
	if err := request.validate(); err != nil {
		return Changes{}, err
	}
	w, err := h.openWindow(ctx, principal, &request, opts)
	if err != nil {
		return Changes{}, err
	}
	var guard runGuard
	if request.Runs {
		if guard, err = w.c.beginRunRead(); err != nil {
			return Changes{}, err
		}
	}
	page, err := w.page(ctx)
	if err != nil {
		return Changes{}, err
	}
	if request.Runs {
		if err = guard.finish(ctx); err != nil {
			return Changes{}, err
		}
	}
	if err = w.c.confirmChanges(ctx, nil); err != nil {
		return Changes{}, err
	}
	return page, nil
}

// A second feed can outlive admission of the first. Recheck the sources, not
// just the session or the union of populations: another connection can still
// observe the same data after the route or authority we are naming went away.
func (c *call) confirmChanges(ctx context.Context, watched *WatchChanges) error {
	if c.principal.Kind() != invocation.KindAgent && c.principal.Kind() != invocation.KindPlugin {
		return nil
	}
	var current access.Reach
	var err error
	if watched == nil {
		current, err = c.readsOf(ctx)
	} else {
		current, err = c.hub.watchReach(ctx, c.principal, watched, c.extra, nil)
		if err != nil {
			return c.words(ctx, err)
		}
	}
	if err != nil {
		return err
	}
	if !c.stillReadable(current) {
		return historyForbidden()
	}
	for ref, named := range c.located {
		if now, why := current.Ref(named.PluginID, named.Route, *named.Reference); why != access.Reads || now != ref {
			return historyForbidden()
		}
	}
	if c.principal.Kind() == invocation.KindPlugin && invocation.Recheck(ctx) != nil {
		return historyForbidden()
	}
	return ctx.Err()
}

func (c *call) stillReadable(current access.Reach) bool {
	if !slices.Equal(c.reach.Allow(), current.Allow()) {
		allowed := graphhistory.NewAllowSet(current.Allow())
		for _, p := range c.reach.Allow() {
			if !allowed.Within(p.Environment, graphhistory.Unit{Type: p.Type, Scope: p.Scope}) {
				return false
			}
		}
	}
	for _, old := range c.reach.Connections() {
		if old.Reason != access.Reads {
			continue
		}
		if !c.hub.policy.Permits(c.principal, old.Key) || !slices.ContainsFunc(current.Connections(), func(now access.Connection) bool {
			return now.Key == old.Key && now.Reason == access.Reads
		}) {
			return false
		}
	}
	return true
}

func changeCount(page *graphhistory.ChangesResult) int {
	return len(page.Nodes) + len(page.Links) + len(page.Keys)
}

// changePage reads a watch page. A pump peek checks only the boundary; it never calls a plugin.
// Only the read that translates the page can disclose resources.
func (c *call) changePage(ctx context.Context, query graphhistory.ChangesQuery, peek *invocation.Request) (graphhistory.ChangesResult, error) {
	page, err := c.readChanges(ctx, query)
	if err != nil {
		return graphhistory.ChangesResult{}, err
	}
	if !query.Links {
		return page, nil
	}
	scope := c.changeScope(peek)
	return scope.visiblePage(ctx, query, page, false)
}

func (c *call) changeScope(peek *invocation.Request) changeScope {
	return changeScope{c: c, peek: peek, members: nil, depth: nil, walked: false}
}

// prepare admits each endpoint before it can be a bridge. Runs need the complete membership even when
// there are no changes in this part of the window. Both feeds and any reread of a prefix share this walk.
func (s *changeScope) prepare(ctx context.Context, q *graphhistory.ChangesQuery, page *graphhistory.ChangesResult, runs bool) error {
	if s.members != nil {
		return nil
	}
	s.members = make(map[graphhistory.Ref]bool)
	if q.Root.Environment == "" {
		return nil
	}
	s.members[q.Root] = true
	depth := max(q.Up, q.Down)
	s.walked = runs || q.Links && (depth > 1 || page.Coverage.Partial)
	if s.walked && depth != 0 {
		return s.expand(ctx, q, page)
	}
	return nil
}

func (s *changeScope) visiblePage(ctx context.Context, query graphhistory.ChangesQuery, page graphhistory.ChangesResult, runs bool) (graphhistory.ChangesResult, error) {
	if err := s.prepare(ctx, &query, &page, runs); err != nil {
		return graphhistory.ChangesResult{}, err
	}
	if err := s.admit(ctx, &page); err != nil {
		return graphhistory.ChangesResult{}, err
	}
	if page.Next == "" {
		return page, nil
	}
	return s.fill(ctx, query, page)
}

func (c *call) readChanges(ctx context.Context, query graphhistory.ChangesQuery) (graphhistory.ChangesResult, error) {
	var page graphhistory.ChangesResult
	var err error
	switch {
	case query.Root.Environment == "":
		page, err = c.hub.reader.PopulationChanges(ctx, graphhistory.PopulationChangesQuery{
			Populations: query.Allow, From: query.From, To: query.To, Limit: query.Limit, Cursor: query.Cursor, Allow: query.Allow,
		})
	case c.operation == OperationWatch:
		page, err = c.hub.rootChanges(ctx, query, c.target.Reference)
	default:
		// A typed window checks its root once it has pinned the end shared with its run feed.
		page, err = c.hub.reader.Changes(ctx, query)
	}
	if err != nil {
		return graphhistory.ChangesResult{}, c.changeError(ctx, err)
	}
	if !query.Links && len(page.LinkCuts) != 0 {
		return graphhistory.ChangesResult{}, resourcev2.NewError("INTERNAL", "Graph history counted links that were not asked for.")
	}
	if page.Next != "" && (page.Next == query.Cursor || len(page.Next) > graphhistory.MaxCursorBytes || !utf8.ValidString(page.Next)) {
		return graphhistory.ChangesResult{}, resourcev2.NewError("INTERNAL", "Graph history returned an invalid change cursor.")
	}
	if len(query.Relationships) != 0 {
		for i := range page.Links {
			if !slices.Contains(query.Relationships, page.Links[i].Link.Relationship) {
				return graphhistory.ChangesResult{}, answeredWrongly("Graph history returned a relationship outside the requested walk.")
			}
		}
	}
	return page, checkChangePage(&page, query.Limit, query.Allow, query.Up, query.Down)
}

func withinWalk(depth, up, down int) bool {
	return depth >= -up && depth <= down
}

// checkChangePage checks every entry before admission can drop it or fetch a replacement. A feed of populations has no walk and passes zero in both directions.
func checkChangePage(page *graphhistory.ChangesResult, limit int, allow []graphhistory.Population, up, down int) error {
	if err := checkBounds(changeCount(page), cmp.Or(limit, graphhistory.DefaultChangeEntries), page.Coverage, allow); err != nil {
		return err
	}
	const outside = "Graph history returned a change outside the requested walk."
	for i := range page.Nodes {
		if !withinWalk(page.Nodes[i].Depth, up, down) {
			return answeredWrongly(outside)
		}
	}
	for i := range page.Links {
		if !withinWalk(page.Links[i].Depth, up, down) {
			return answeredWrongly(outside)
		}
	}
	for i := range page.Keys {
		if !withinWalk(page.Keys[i].Depth, up, down) {
			return answeredWrongly(outside)
		}
	}
	return nil
}

// A watch needs the original history error to recognize a clearing or an outage.
func (c *call) changeError(ctx context.Context, err error) error {
	if c.operation == OperationWatch {
		return err
	}
	return c.words(ctx, err)
}

// changeScope is the union of two independent walks, never a walk over the union. A one-hop read has no
// intermediate resources: admission of the individual changes suffices unless coverage needs the whole scope.
type changeScope struct {
	c       *call
	peek    *invocation.Request
	members map[graphhistory.Ref]bool
	depth   map[graphhistory.Ref]int // Only a partially admitted diff must replace the seam's distances.
	walked  bool
}

// Look ahead for a visible successor before promising another page. At the scan bound the
// cursor advances past every row examined, but the unexamined tail is not a known row cut.
func (s *changeScope) fill(ctx context.Context, query graphhistory.ChangesQuery, out graphhistory.ChangesResult) (graphhistory.ChangesResult, error) {
	limit := cmp.Or(query.Limit, graphhistory.DefaultChangeEntries)
	next := out.Next
	for reads := 1; next != "" && (s.c.operation == OperationWatch || reads < maxFeedReads); reads++ {
		room := limit - changeCount(&out)
		query.Cursor, query.Limit = next, cmp.Or(room, graphhistory.DefaultChangeEntries)
		if s.peek != nil {
			if changeCount(&out) != 0 {
				return out, nil
			}
			query.Limit = graphhistory.DefaultChangeEntries
		}
		page, split, err := s.refill(ctx, query, room)
		if err != nil {
			return graphhistory.ChangesResult{}, err
		}
		next = page.Next
		if room == 0 {
			if changeCount(&page) != 0 {
				return out, nil
			}
			continue
		}
		out.Nodes = append(out.Nodes, page.Nodes...)
		out.Links = append(out.Links, page.Links...)
		out.Keys = append(out.Keys, page.Keys...)
		out.Next = next
		if split {
			return out, nil // The uncut batch already proved a visible successor.
		}
	}
	out.Next = next
	out.Truncation.Causes = slices.DeleteFunc(out.Truncation.Causes, func(cause graphhistory.Cause) bool { return cause == graphhistory.CauseRows })
	out.Truncation.Truncated = len(out.Truncation.Causes) != 0
	return out, nil
}

// Read sparse typed feeds in batches, even for a page of one. A split batch
// returns the history's cursor after exactly room visible changes.
func (s *changeScope) refill(ctx context.Context, query graphhistory.ChangesQuery, room int) (graphhistory.ChangesResult, bool, error) {
	if s.c.operation != OperationWatch {
		query.Limit = max(query.Limit, graphhistory.DefaultChangeEntries)
	}
	page, err := s.c.readChanges(ctx, query)
	if err != nil {
		return graphhistory.ChangesResult{}, false, err
	}
	raw := changeCount(&page)
	if err = s.admit(ctx, &page); err != nil {
		return graphhistory.ChangesResult{}, false, err
	}
	visible := changeCount(&page)
	if room > 0 && visible > room && s.c.operation != OperationWatch {
		page, err = s.changePrefix(ctx, query, room, raw-visible)
		return page, true, err
	}
	return page, false, nil
}

// The three lists lose the history's order across kinds at one instant. Search
// prefixes of the same cursor instead: each raw row adds zero or one visible
// change, so the cut is between room and room+hidden. Only a batch enlarged
// to DefaultChangeEntries can split: at most 199 lengths, eight extra reads.
func (s *changeScope) changePrefix(ctx context.Context, query graphhistory.ChangesQuery, room, hidden int) (graphhistory.ChangesResult, error) {
	for low, high := room, room+hidden; low <= high; {
		query.Limit = (low + high) >> 1
		page, err := s.c.readChanges(ctx, query)
		if err != nil {
			return graphhistory.ChangesResult{}, err
		}
		if changeCount(&page) != query.Limit || page.Next == "" {
			return graphhistory.ChangesResult{}, errInvalidChanges()
		}
		if err = s.admit(ctx, &page); err != nil {
			return graphhistory.ChangesResult{}, err
		}
		visible := changeCount(&page)
		switch {
		case visible < room:
			low = query.Limit + (room - visible)
		case visible > room:
			high = query.Limit - (visible - room)
		default:
			return page, nil
		}
	}
	return graphhistory.ChangesResult{}, errInvalidChanges()
}

func (s *changeScope) expand(ctx context.Context, q *graphhistory.ChangesQuery, page *graphhistory.ChangesResult) error {
	from := q.From
	for _, horizon := range s.c.horizons {
		if horizon.Environment == q.Root.Environment {
			from = latest(from, horizon.HistoryStart)
			break
		}
	}
	end := cmp.Or(q.To, graphhistory.Instant(settledOf(page.Settled)))
	for i, at := range [...]graphhistory.Instant{end, from} {
		if i != 0 && (at == "" || at == end) {
			continue
		}
		hood, err := s.c.hub.reader.Neighbourhood(ctx, graphhistory.NeighbourhoodQuery{
			Root: q.Root, At: at, Up: q.Up, Down: q.Down, Relationships: q.Relationships,
			Links: q.Links, Weak: q.Weak, Beyond: false, MaxNodes: 0, Allow: q.Allow, Attributes: nil,
		})
		if err != nil {
			return s.c.changeError(ctx, err)
		}
		if i == 0 && s.depth != nil && q.To == "" {
			q.To = graphhistory.Instant(settledOf(hood.Settled))
		}
		if err = checkBounds(len(hood.Nodes), MaxNeighbourhoodNodes, hood.Coverage, q.Allow); err != nil {
			return err
		}
		for i := range hood.Nodes {
			if !s.c.within(hood.Nodes[i].Ref) {
				return answeredWrongly("Graph history returned a resource the caller may not read.")
			}
		}
		if err = s.walk(ctx, q, hood.Links); err != nil {
			return err
		}
	}
	return nil
}

func (s *changeScope) outside(pop graphhistory.Population) bool {
	for ref, visible := range s.members {
		if visible && ref.Environment == pop.Environment && ref.Type == pop.Type && (pop.Scope == "" || pop.Scope == ref.Scope) {
			return false
		}
	}
	return true
}

// Walk down and up separately. A refused resource is never a bridge, even when its descendant's
// change appears on an earlier page than the link to it.
func (s *changeScope) walk(ctx context.Context, q *graphhistory.ChangesQuery, links []graphhistory.Link) error {
	for i := range links {
		link := &links[i]
		if !s.c.within(link.Source) || !s.c.within(link.Target) || !q.Links && link.Via != nil ||
			len(q.Relationships) != 0 && !slices.Contains(q.Relationships, link.Relationship) {
			return answeredWrongly("Graph history returned an edge outside the requested walk.")
		}
		if err := s.validate(link); err != nil {
			return err
		}
	}
	for direction, depth := range [...]int{q.Down, q.Up} {
		if depth == 0 {
			continue
		}
		reached := map[graphhistory.Ref]int{q.Root: 0}
		for step := range depth {
			before := len(reached)
			for i := range links {
				if err := s.cross(ctx, &links[i], reached, step, direction == 1); err != nil {
					return err
				}
			}
			if len(reached) == before {
				break
			}
		}
	}
	return ctx.Err()
}

func (s *changeScope) cross(ctx context.Context, link *graphhistory.Link, reached map[graphhistory.Ref]int, step int, up bool) error {
	a, b := link.Source, link.Target
	if up != (link.Sense == graphhistory.SenseInverse) {
		a, b = b, a
	}
	if _, ok := reached[a]; !ok && link.Sense == graphhistory.SenseSymmetric {
		a, b = b, a
	}
	if level, ok := reached[a]; !ok || level != step {
		return nil
	}
	if _, seen := reached[b]; seen {
		return nil
	}
	if err := s.check(ctx, b); err != nil {
		return err
	}
	if s.members[b] {
		reached[b] = step + 1
		if s.depth != nil {
			d := step + 1
			if up {
				d = -d
			}
			if old, ok := s.depth[b]; !ok || nearerDepth(d, old) == d {
				s.depth[b] = d
			}
		}
	}
	return nil
}

func (s *changeScope) validate(link *graphhistory.Link) error {
	if link.Via != nil && s.c.link != nil {
		_, err := s.c.link.rules.check(link)
		return err
	}
	return nil
}

func (s *changeScope) check(ctx context.Context, ref graphhistory.Ref) error {
	if _, known := s.members[ref]; known {
		return nil
	}
	if s.peek == nil {
		ok, err := s.c.admitEnd(ctx, ref, true)
		s.members[ref] = ok
		return err
	}
	location, err := s.c.locate(ref)
	if err != nil {
		return err
	}
	key := access.Key{Plugin: location.PluginID, Connection: location.Route.Connection}
	s.members[ref] = permitsConnection(ctx, s.peek, key) &&
		s.peek.PermitsTarget(ctx, invocation.ResourceTarget(key.Plugin, key.Connection, location.Reference.Address))
	return ctx.Err()
}

func (s *changeScope) checkMember(ctx context.Context, ref graphhistory.Ref) error {
	if !s.c.within(ref) {
		return resourcev2.NewError("INTERNAL", "Graph history returned a resource the caller may not read.")
	}
	if s.walked {
		return nil
	}
	return s.check(ctx, ref)
}

func (s *changeScope) checkEntries(ctx context.Context, page *graphhistory.ChangesResult) error {
	for i := range page.Nodes {
		if err := s.checkMember(ctx, page.Nodes[i].Ref); err != nil {
			return err
		}
	}
	for i := range page.Links {
		link := &page.Links[i].Link
		if err := s.validate(link); err != nil {
			return err
		}
		for _, ref := range [...]graphhistory.Ref{link.Source, link.Target} {
			if err := s.checkMember(ctx, ref); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *changeScope) admit(ctx context.Context, page *graphhistory.ChangesResult) error {
	if err := s.checkEntries(ctx, page); err != nil {
		return err
	}
	if err := s.admitKeys(ctx, page); err != nil {
		return err
	}
	if coverage := &page.Coverage; s.walked && coverage.Partial {
		coverage.Unobserved = slices.DeleteFunc(coverage.Unobserved, s.outside)
		coverage.UnobservedTotal = len(coverage.Unobserved)
		coverage.Partial = coverage.UnobservedTotal > 0
	}
	page.Nodes = slices.DeleteFunc(page.Nodes, func(change graphhistory.NodeChange) bool { return !s.members[change.Ref] })
	page.Links = slices.DeleteFunc(page.Links, func(change graphhistory.LinkChange) bool {
		return !s.members[change.Link.Source] || !s.members[change.Link.Target]
	})
	// The history's traversal bounds include holders it cannot admit for us. Never vary their presence on refusal.
	page.Truncation.Causes = slices.DeleteFunc(page.Truncation.Causes, func(cause graphhistory.Cause) bool {
		return cause == graphhistory.CauseFanOut || cause == graphhistory.CauseNodes || cause == graphhistory.CauseEdges
	})
	page.Truncation.Truncated = len(page.Truncation.Causes) != 0
	return ctx.Err()
}

func (s *changeScope) admitKeys(ctx context.Context, page *graphhistory.ChangesResult) error {
	for _, cut := range page.LinkCuts {
		if cut.Count <= 0 || (s.c.link != nil && s.c.link.rules.byName[cut.Rule] == nil) {
			return resourcev2.NewError("INTERNAL", "Graph history counted links that no rule in force makes.")
		}
	}
	if s.c.operation != OperationWatch {
		// The typed response does not expose keys. They cannot consume slots or make an empty page.
		page.Keys = nil
		return nil
	}
	for i := range page.Keys {
		if err := s.checkMember(ctx, page.Keys[i].Ref); err != nil {
			return err
		}
	}
	page.Keys = slices.DeleteFunc(page.Keys, func(change graphhistory.KeyChange) bool { return !s.members[change.Ref] })
	return nil
}

// nodeChangesOf names the resources of the changes of resources in the caller's terms. The feed of the changes of populations, which a watch reads, is translated by the same
// functions as the changes around one resource: a typed read of the changes of populations takes them from here.
func (c *call) nodeChangesOf(ctx context.Context, in []graphhistory.NodeChange) ([]NodeChange, error) {
	nodes := make([]NodeChange, 0, len(in))
	for i := range in {
		change := &in[i]
		resource, err := c.resourceOf(ctx, change.Ref, change.Incarnation)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, NodeChange{Kind: ChangeKind(change.Kind), At: Instant(change.At), AtGap: Instant(change.AtGap), Resource: resource, Depth: change.Depth})
	}
	return nodes, nil
}

// edgeChangesOf names the ends of the changes of links in the caller's terms: see edgeChangeOf for keyed.
func (c *call) edgeChangesOf(ctx context.Context, in []graphhistory.LinkChange, keyed bool) ([]EdgeChange, error) {
	edges := make([]EdgeChange, 0, len(in))
	for i := range in {
		edge, err := c.edgeChangeOf(ctx, &in[i], keyed)
		if err != nil {
			return nil, err
		}
		edges = append(edges, edge)
	}
	return edges, nil
}

// edgeChangeOf names the ends of a change of a link in the caller's terms. A read that follows no link has no change of one that keys made, and what the history returns as
// such is its fault; a read that follows the links of keys (keyed) tells it with what joined the two ends, and without the value of the key.
func (c *call) edgeChangeOf(ctx context.Context, change *graphhistory.LinkChange, keyed bool) (EdgeChange, error) {
	held, err := c.resourceOf(ctx, change.Link.Source, "")
	if err != nil {
		return EdgeChange{}, err
	}
	target, err := c.resourceOf(ctx, change.Link.Target, "")
	if err != nil {
		return EdgeChange{}, err
	}
	origin, via := OriginStored, (*Via)(nil)
	var sense Sense
	if keyed && change.Link.Via != nil {
		sense, err = keyedLink(&change.Link)
		origin, via = OriginKeys, &Via{Kind: change.Link.Via.Kind, Value: "", Rule: change.Link.Via.Rule, Strength: string(change.Link.Via.Strength), With: nil}
		if with := change.Link.Via.With; with != nil {
			via.With = &ViaKey{Kind: with.Kind, Value: ""}
		}
	} else {
		sense, err = storedLink(&change.Link)
	}
	if err != nil {
		return EdgeChange{}, err
	}
	source, end := edgeEnds(sense, held, target)
	return EdgeChange{
		Kind: ChangeKind(change.Kind), At: Instant(change.At), AtGap: Instant(change.AtGap), Source: source, Target: end,
		Type: change.Link.Relationship, Label: change.Link.Label, Sense: sense, Origin: origin, Via: via, Depth: change.Depth,
	}, nil
}
