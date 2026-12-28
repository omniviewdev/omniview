package resource

import (
	"context"
	"slices"
	"strings"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// heldInventoryPage reads a page of a scan from a list that the host follows, and says whether there is one: the plugin is asked only for the types that nobody reads.
// The cursor of such a page is the key of its last row, which the plugin would not know: a scan that began so starts again when no list serves it any more.
func (c *controller) heldInventoryPage(ctx context.Context, pluginID string, generation *pluginState, descriptor resourcev2.ResourceType, run *inventorySearchRun, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, bool, error) {
	var none resourcev2.SourcePage
	if run == nil || !run.held && request.Cursor != nil {
		return none, false, nil
	}
	_, audience, err := sourceRequester(ctx)
	if err != nil {
		return none, false, err
	}
	var want sourceCover
	want.pluginID, want.audience, want.generation, want.target, want.names = pluginID, audience, generation, request.Target, true
	want.binding.Descriptor = descriptor
	want.binding.Epoch = sourceEpochSnapshot{Connection: request.Target.Route.Connection, Epoch: run.scope.key.epoch}
	after := ""
	if request.Cursor != nil {
		after = *request.Cursor
	}
	for _, s := range c.sources.coverCandidates(want) {
		rows, ok := c.sources.heldRows(ctx, s, want, after, int(request.PageSize))
		if !ok {
			continue
		}
		// What the host holds says nothing about whether the plugin answers.
		run.held, run.replayed = true, true
		return heldPage(rows, int(request.PageSize)), true, nil
	}
	if run.held {
		return none, false, resourcev2.NewError(scopeCodeResetRequired, "The list that the scan read is no longer held.")
	}
	return none, false, nil
}

// heldRows is the first rows by key that the session holds of those that the reader asks for, past a key, if it can serve the reader and the host may show the reader all that it reads:
// a page of them, and one more if there are more.
func (sc *sourceCoordinator) heldRows(ctx context.Context, s *sourceSession, want sourceCover, after string, size int) ([]*sourceMemberHeader, bool) {
	s.mu.Lock()
	asked := s.stampLocked()
	s.mu.Unlock()
	if s.admitReader(ctx, observedWatchOperation, asked.target) != nil {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sc.mu.Lock()
	usable := sc.sessions[s.key] == s && s.stampLocked().same(asked) && s.holdsWholeLocked() && sc.coverUsableLocked(s, want)
	sc.mu.Unlock()
	if !usable {
		return nil, false
	}
	// A scan reads a list page by page: only the rows of the page are put in order, not all that is left of the list.
	var rows []*sourceMemberHeader
	for key, member := range s.members {
		if key <= after || len(rows) > size && key > rows[size].key || !addressWithinScope(member.header.reference.Address, want.target.Scope) {
			continue
		}
		at, _ := slices.BinarySearchFunc(rows, key, func(row *sourceMemberHeader, key string) int { return strings.Compare(row.key, key) })
		rows = slices.Insert(rows, at, member.header)
		rows = rows[:min(len(rows), size+1)]
	}
	return rows, true
}

// heldPage is a page of rows that are in order, and the key to go on from if there is one more.
func heldPage(rows []*sourceMemberHeader, size int) resourcev2.SourcePage {
	var page resourcev2.SourcePage
	page.Coverage.Kind = readCoverageComplete
	if len(rows) > size {
		rows = rows[:size]
		page.NextCursor = &rows[size-1].key
	}
	page.Records = make([]resourcev2.Record, len(rows))
	for i, row := range rows {
		page.Records[i].Reference = row.reference
	}
	return page
}
