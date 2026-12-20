package graphquery

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/links"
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

// findIdentifier answers a find that names an identifier: the text is read as every kind that accepts it, the history is asked for the holders of each candidate in one read across the environments
// of the reach, and the answers are merged into one, each resource once, in the order the history lists them. A window or the host that follows links reads the connections that bear keys that it
// may read whole, as well as the one the request names: a resource of one that the caller may not read is not found, as one that does not exist is not. A read of now also takes the holders that are
// live only from the host's key index, after the recorded ones. The answer is one page: when more match than the page holds it is cut at the limit and says so.
func (c *call) findIdentifier(ctx context.Context, request FindRequest, unit graphhistory.Unit) (Matches, error) {
	if c.beginLinks(LinksStrong, nil); c.link != nil {
		if err := c.reachLinked(ctx); err != nil {
			return Matches{}, err
		}
		c.reachWhole(ctx)
	}
	if request.Type != "" && len(c.environmentsOf(unit)) == 0 {
		return Matches{}, c.words(ctx, graphhistory.ErrNotFound)
	}
	limit := cmp.Or(request.Limit, graphhistory.DefaultFindResults)
	found, keys, said, cut, err := c.identifierMatches(ctx, &request, unit, limit)
	if err != nil {
		return Matches{}, err
	}
	var live []Match
	if request.At == "" && c.link != nil && !request.IncludeRemoved {
		live = c.liveHolders(ctx, &request, unit, keys)
	}
	if len(found)+len(live) > limit {
		cut = true
		found = found[:min(len(found), limit)]
		live = live[:min(len(live), limit-len(found))]
	}
	if cut {
		said.truncation = joinTruncation(said.truncation, graphhistory.Cut(graphhistory.CauseRows))
	}
	matches, err := c.matchesOf(ctx, found, "", &said)
	if err != nil {
		return Matches{}, err
	}
	matches.Matches = append(matches.Matches, live...)
	if c.link != nil {
		c.linkCoverage(&matches.Coverage, request.At == "", true)
	}
	return matches, nil
}

// identifierMatches asks the history for the holders of each key that the text is read as, in one read for each, and merges what it returns: the keys it asked for as the history holds them, the
// matches in the order of the history with a resource that holds more than one of them once, what the reads said of how far to trust them, and whether more matched than a page holds.
func (c *call) identifierMatches(ctx context.Context, request *FindRequest, unit graphhistory.Unit, limit int) ([]graphhistory.Match, []graphhistory.Key, trust, bool, error) {
	table := c.identifierTable()
	var found []graphhistory.Match
	var keys []graphhistory.Key
	var said trust
	cut := false
	for _, candidate := range table.ParseIdentifier(request.Identifier) {
		kind, _ := table.Lookup(candidate.Kind)
		key, err := c.storedKey(ctx, kind, candidate.Value, "")
		if err != nil {
			return nil, nil, said, false, err
		}
		asked := graphhistory.FindQuery{
			Environment: "", Type: unit.Type, Scope: unit.Scope, Prefix: request.Prefix, Name: "", Labels: nil, Key: key, At: graphhistory.Instant(request.At),
			Attributes: request.Attributes, Limit: limit, Cursor: "", Allow: c.reach.Allow(), IncludeRemoved: request.IncludeRemoved,
		}
		out, err := c.hub.reader.Find(ctx, asked)
		if err != nil {
			return nil, nil, said, false, c.words(ctx, err)
		}
		if err = checkBounds(len(out.Matches), limit, out.Coverage, c.reach.Allow()); err != nil {
			return nil, nil, said, false, err
		}
		if err = checkFound(out.Matches, &asked); err != nil {
			return nil, nil, said, false, err
		}
		found = append(found, out.Matches...)
		keys = append(keys, key)
		said.add(out.Coverage, out.Truncation, out.Settled)
		cut = cut || out.Next != ""
	}
	// Each candidate lists in the order of the history: the union is ordered by environment, type, scope and name, and a resource that holds more than one candidate is one match.
	slices.SortStableFunc(found, func(a, b graphhistory.Match) int { return compareRefs(a.Ref, b.Ref) })
	return slices.CompactFunc(found, func(a, b graphhistory.Match) bool { return a.Ref == b.Ref }), keys, said, cut, nil
}

// liveHolders lists the resources that hold one of the keys and that are live only: the host's key index holds the keys of every open connection, recorded or not, and the history holds what it records.
// A resource of a type that the history records is the history's, and is never listed twice; one that the caller may not read is not listed. They come in the order of the live index, by connection,
// type, scope and name, after the recorded ones.
func (c *call) liveHolders(ctx context.Context, request *FindRequest, unit graphhistory.Unit, keys []graphhistory.Key) []Match {
	l := c.link
	var hits []links.Hit
	var held []links.Resource
	for _, key := range keys {
		hits = l.src.Lookup(links.DigestOf(key.Kind, key.Value), hits[:0])
		for _, hit := range hits {
			far := hit.Resource
			if hit.Relationship != "" || (unit.Type != "" && far.Type != unit.Type) || (unit.Scope != "" && far.Scope != unit.Scope) || !strings.HasPrefix(far.Name, request.Prefix) {
				continue
			}
			held = append(held, far)
		}
	}
	slices.SortFunc(held, compareResources)
	held = slices.Compact(held)
	var walk NeighbourhoodRequest
	join := newJoiner(c, &walk, true)
	var matches []Match
	for _, far := range held {
		if !l.current(access.Key{Plugin: far.Plugin, Connection: far.Connection}, far.Type) {
			continue
		}
		if named, _ := join.reads(ctx, far); named.Reference != nil {
			matches = append(matches, Match{Resource: named, State: NodeLive, Removed: false, RemovedAt: "", RemovedGap: "", Attributes: nil})
		}
	}
	return matches
}
