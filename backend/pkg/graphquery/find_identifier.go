package graphquery

import (
	"cmp"
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
)

// identifierTable is the kinds that a text a person typed is read against: the core kinds, and the kinds that the catalogs the caller may read declare. A kind that only a catalog the caller may
// not read declares is not asked, so that what a text is read as never depends on what the caller may not see.
func (c *call) identifierTable() *link.Table {
	table := link.Core()
	if c.hub.links == nil || c.hub.keys == nil {
		return table
	}
	allowed := c.readableCatalogs()
	var declared []link.Kind
	for _, named := range c.hub.links.Kinds(allowed) {
		if _, core := table.Lookup(named.Name); core {
			continue
		}
		if kind, known := c.hub.keys.DeclaredKind(allowed, named.Name); known {
			declared = append(declared, kind)
		}
	}
	if len(declared) == 0 {
		return table
	}
	merged, err := table.With(declared...)
	if err != nil {
		return table
	}
	return merged
}

// findLiveIdentifier is the same single-connection fallback as liveFind. It requires a
// current keys-only listing and never goes to history, even if another connection records.
func (c *call) findLiveIdentifier(ctx context.Context, request *FindRequest, unit graphhistory.Unit) (Matches, error) {
	c.beginLinks(ctx, request.Links, nil)
	if c.link == nil {
		return Matches{}, notRecorded(request.Target.Route.Connection)
	}
	connection := c.reach.Connections()[0]
	for _, state := range c.link.src.States(nil) {
		if state.Plugin == connection.Plugin && state.Connection == connection.Connection {
			c.link.indexed[connection.Key] = append(c.link.indexed[connection.Key], state)
		}
	}
	if !c.link.liveUnit(connection, unit) {
		return Matches{}, notRecorded(request.Target.Route.Connection)
	}
	limit := cmp.Or(request.Limit, graphhistory.DefaultFindResults)
	live, scan, err := c.liveHolders(ctx, request, unit, c.identifierKeys(request.Identifier), limit+1)
	if err != nil {
		return Matches{}, c.words(ctx, err)
	}
	var cut Truncation
	if len(live) > limit {
		live, cut = live[:limit], Truncation{Truncated: true, Causes: []Cause{CauseRows}}
	}
	if scan {
		cut.Truncated, cut.Causes = true, append(cut.Causes, CauseScan)
	}
	page, err := c.livePage(nil, cut)
	if err != nil {
		return Matches{}, err
	}
	c.linkCoverage(&page.Coverage, true, false)
	return Matches{Page: page, Matches: live, Counts: nil, Live: true}, nil
}

// Test sensitivity before any read, including a read for metadata or a truncation mark.
func (c *call) identifierKeys(identifier string) []graphhistory.Key {
	table := c.identifierTable()
	var keys []graphhistory.Key
	for _, candidate := range table.ParseIdentifier(identifier) {
		kind, _ := table.Lookup(candidate.Kind)
		if kind.Sensitive || c.hub.keys != nil && c.hub.keys.Sensitive(kind.Name) || c.hub.links != nil && c.hub.links.Sensitive(kind.Name) {
			continue
		}
		keys = append(keys, graphhistory.Key{Kind: kind.Name, Value: candidate.Value, Relationship: ""})
	}
	return keys
}

// findIdentifier returns one page, in history order followed by live index order.
func (c *call) findIdentifier(ctx context.Context, request FindRequest, unit graphhistory.Unit) (Matches, error) {
	if c.beginLinks(ctx, request.Links, nil); c.link != nil {
		if err := c.reachLinked(ctx); err != nil {
			return Matches{}, err
		}
	}
	now := c.link != nil && request.At == ""
	recorded := request.Type == "" || len(c.environmentsOf(unit)) != 0
	if !recorded && !(now && slices.ContainsFunc(c.reach.Connections(), func(connection access.Connection) bool {
		return c.link.liveUnit(connection, unit)
	})) {
		return Matches{}, c.words(ctx, graphhistory.ErrNotFound)
	}
	keys := c.identifierKeys(request.Identifier)
	limit := cmp.Or(request.Limit, graphhistory.DefaultFindResults)
	var found []graphhistory.Match
	var live []Match
	var said trust
	var err error
	if recorded {
		found, err = c.identifierMatches(ctx, &request, unit, keys, limit+1, &said)
		if err != nil {
			return Matches{}, err
		}
	}
	if now && len(found) <= limit {
		var scan bool
		live, scan, err = c.liveHolders(ctx, &request, unit, keys, limit+1-len(found))
		if err != nil {
			return Matches{}, c.words(ctx, err)
		}
		if scan {
			said.truncation = joinTruncation(said.truncation, graphhistory.Cut(graphhistory.CauseScan))
		}
	}
	return c.identifierAnswer(ctx, found, live, limit, &said, now)
}

func (c *call) identifierAnswer(ctx context.Context, found []graphhistory.Match, live []Match, limit int, said *trust, now bool) (Matches, error) {
	if len(found)+len(live) > limit {
		said.truncation = joinTruncation(said.truncation, graphhistory.Cut(graphhistory.CauseRows))
		found = found[:min(len(found), limit)]
		live = live[:limit-len(found)]
	}
	if ctx.Err() != nil {
		return Matches{}, c.words(ctx, ctx.Err())
	}
	matches, err := c.matchesOf(ctx, found, "", said)
	if err != nil {
		return Matches{}, err
	}
	matches.Matches = append(matches.Matches, live...)
	if c.link != nil {
		c.linkCoverage(&matches.Coverage, now, true)
	}
	return matches, nil
}

// identifierMatches merges ordered runs. A cursor is not evidence of another visible
// row: continue past refused members until one admitted successor or the scan bound.
func (c *call) identifierMatches(ctx context.Context, request *FindRequest, unit graphhistory.Unit, keys []graphhistory.Key, limit int, said *trust) ([]graphhistory.Match, error) {
	var found []graphhistory.Match
	for _, key := range keys {
		asked := graphhistory.FindQuery{
			Environment: "", Type: unit.Type, Scope: unit.Scope, Prefix: request.Prefix, Name: "", Labels: nil, Key: key, At: graphhistory.Instant(request.At),
			Attributes: request.Attributes, Limit: min(max(limit, graphhistory.DefaultFindResults), MaxFindResults), Cursor: "", Allow: c.reach.Allow(), IncludeRemoved: request.IncludeRemoved,
		}
		var err error
		found, err = c.identifierRun(ctx, &asked, found, limit, said)
		if err != nil {
			return nil, err
		}
		if len(keys) > 1 {
			slices.SortStableFunc(found, func(a, b graphhistory.Match) int { return compareRefs(a.Ref, b.Ref) })
			found = slices.CompactFunc(found, func(a, b graphhistory.Match) bool { return a.Ref == b.Ref })
			found = found[:min(limit, len(found))]
		}
	}
	return found, nil
}

func (c *call) identifierRun(ctx context.Context, asked *graphhistory.FindQuery, found []graphhistory.Match, limit int, said *trust) ([]graphhistory.Match, error) {
	stop := len(found) + limit
	for page := range maxFeedReads {
		if ctx.Err() != nil {
			return nil, c.words(ctx, ctx.Err())
		}
		out, err := c.findPage(ctx, asked)
		if err != nil {
			return nil, err
		}
		if page == 0 {
			// Only admitted successors prove a row limit. Keep independent scan limits.
			cut := out.Truncation
			cut.Causes = slices.DeleteFunc(cut.Causes, func(cause graphhistory.Cause) bool { return cause == graphhistory.CauseRows })
			cut.Truncated = len(cut.Causes) > 0
			said.add(out.Coverage, cut, out.Settled)
		}
		for _, match := range out.Matches {
			ok, admission := c.admitEnd(ctx, match.Ref, true)
			if admission != nil {
				return nil, admission
			}
			if !ok {
				continue
			}
			found = append(found, match)
			if len(found) == stop {
				return found, nil
			}
		}
		if out.Next == "" {
			return found, nil
		}
		asked.Cursor = out.Next
	}
	said.truncation = joinTruncation(said.truncation, graphhistory.Cut(graphhistory.CauseScan))
	return found, nil
}
