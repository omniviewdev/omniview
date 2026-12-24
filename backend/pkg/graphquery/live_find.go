package graphquery

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A period cannot begin a base64 environment tag or sealed history cursor. It is also part of the
// authenticated binding: a change of backend between pages requires starting over.
const liveTag = "."

func (c *call) liveFind(ctx context.Context, query FindRequest, unit graphhistory.Unit) (Matches, error) {
	if unit.Scope != "" && !c.liveScope(unit.Type, unit.Scope) {
		return Matches{}, notFound()
	}
	query.Limit = cmp.Or(query.Limit, graphhistory.DefaultFindResults)
	out, err := c.hub.live.Find(ctx, c.liveRequest(query.Target, nil), query)
	if err != nil {
		return Matches{}, c.liveWords(ctx, err)
	}
	if len(out.Counts) != 0 || len(out.Matches) > query.Limit || out.Next != "" && (out.Next == query.Cursor || len(out.Matches) == 0) {
		return Matches{}, brokenLive()
	}
	for i := range out.Matches {
		if err = c.liveMatch(ctx, &out.Matches[i], &query, unit); err != nil {
			return Matches{}, err
		}
	}
	page, err := c.livePage(out.Coverage.Unread, out.Truncation)
	if err != nil {
		return Matches{}, err
	}
	if out.Next != "" {
		bound := c.bound.at(liveTag)
		sealed, sealErr := c.hub.cursors.seal(out.Next, &bound)
		if sealErr != nil {
			return Matches{}, sealErr
		}
		page.Next = liveTag + sealed
	}
	return Matches{Page: page, Matches: out.Matches, Counts: nil, Live: true}, nil
}

func (c *call) liveMatch(ctx context.Context, m *Match, query *FindRequest, unit graphhistory.Unit) error {
	if m.Resource.Reference == nil || m.Removed || m.RemovedAt != "" || m.RemovedGap != "" {
		return brokenLive()
	}
	a := &m.Resource.Reference.Address
	if unit.Type != "" && unit.Type != a.Type || unit.Scope != "" && unit.Scope != access.ScopeKey(a.Scope) ||
		query.Name != "" && query.Name != a.ID || !strings.HasPrefix(a.ID, query.Prefix) {
		return brokenLive()
	}
	node := Node{Resource: m.Resource, State: m.State, Depth: 0, Unresolved: false, Stub: nil, Attributes: m.Attributes}
	if err := c.showLiveNode(ctx, &node, query.Attributes); err != nil {
		return err
	}
	m.Resource = node.Resource
	return nil
}

// A metadata count has no individual resources to admit. Ask only for populations the caller can
// read in full, and keep the reach's reasons for the populations it says are not read.
func (c *call) liveCount(ctx context.Context, query FindRequest, types []string) (Matches, error) {
	rows := make([]CountRow, len(types))
	ask := make([]string, 0, len(types))
	for i, typ := range types {
		rows[i] = CountRow{Plugin: query.Target.PluginID, Connection: query.Target.Route.Connection, Type: typ, Count: nil, Reason: c.liveCountReason(ctx, typ, query.Scope)}
		if rows[i].Reason == "" {
			ask = append(ask, typ)
		}
	}
	var out Matches
	if len(ask) != 0 {
		query.Count = &FindCount{Types: ask}
		var err error
		out, err = c.hub.live.Find(ctx, c.liveRequest(query.Target, nil), query)
		if err != nil {
			return Matches{}, c.liveWords(ctx, err)
		}
		if len(out.Counts) != len(ask) || len(out.Matches) != 0 || out.Next != "" {
			return Matches{}, brokenLive()
		}
	}
	return c.liveCountRows(ctx, rows, query.Scope, out)
}

func (c *call) liveCountRows(ctx context.Context, rows []CountRow, scope []resourcev2.ScopeEntry, out Matches) (Matches, error) {
	var unread []Unread
	j := 0
	for i := range rows {
		row := &rows[i]
		if row.Reason == "" {
			got := out.Counts[j]
			j++
			if got.Plugin != row.Plugin || got.Connection != row.Connection || got.Type != row.Type || !validLiveCountRow(got, out.Truncation) {
				return Matches{}, brokenLive()
			}
			// A grant can be narrowed while a later type is being listed. Do not disclose
			// any row (or a scan cut caused by it) under the old grant.
			if c.liveCountReason(ctx, row.Type, scope) != "" {
				return Matches{}, resourcev2.NewError("FORBIDDEN", "Access to the requested population changed.")
			}
			*row = got
		}
		if row.Reason == CountPending || row.Reason == CountRefused {
			unread = append(unread, Unread{Connection: row.Connection, Type: row.Type, Reason: UnreadReason(row.Reason)})
		}
	}
	page, err := c.livePage(unread, out.Truncation)
	if err != nil {
		return Matches{}, err
	}
	return Matches{Page: page, Matches: []Match{}, Counts: rows, Live: true}, ctx.Err()
}

func validLiveCountRow(row CountRow, cut Truncation) bool {
	if row.Count != nil {
		return row.Reason == "" && liveBound(*row.Count, MaxCount, cut)
	}
	return row.Reason == CountPending || row.Reason == CountRefused || row.Reason == CountNeverRecorded
}

func (c *call) liveCountReason(ctx context.Context, typ string, scope []resourcev2.ScopeEntry) CountReason {
	connection := &c.reach.Connections()[0]
	if i := slices.IndexFunc(connection.Unobserved, func(u access.Unobserved) bool { return u.Type == typ }); i >= 0 {
		if connection.Unobserved[i].Reason == access.Refused {
			return CountRefused
		}
		return CountPending
	}
	var ref resourcev2.ResourceReference
	ref.Address.Type, ref.Address.Scope = typ, scope
	location := access.Location{PluginID: c.target.PluginID, Route: c.target.Route, Reference: ref}
	if !c.liveScope(typ, access.ScopeKey(scope)) || c.hub.wholePopulation == nil || !c.hub.wholePopulation(ctx, c.operation, location) {
		return CountNotCounted
	}
	return ""
}

// Only one connection may take this arm. No observation means that recording is off, not that
// an existing restriction on the scopes of a type can be widened by a live source.
func (c *call) liveScope(typ, scope string) bool {
	if !c.reach.Observes(c.reach.Connections()[0].Key, typ) {
		return true
	}
	for _, population := range c.reach.Allow() {
		if population.Type == typ && (population.Scope == "" || population.Scope == scope) {
			return true
		}
	}
	return false
}
