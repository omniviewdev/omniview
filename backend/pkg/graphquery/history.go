package graphquery

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// History returns the versions of one resource, newest first, a page at a time. A resource that was never recorded, one the caller may not read, and one whose reference names an
// incarnation that is not the one recorded at its address (see [staleIncarnation]) are answered alike. A label whose value the host withholds is a key of the version's WithheldLabels, and never of its Labels: a version says that the label
// exists and that its value is not recorded. The cursor of a page is the hub's, sealed for the holder of the caller and the request it continues.
func (h *Hub) History(ctx context.Context, principal invocation.Principal, request HistoryRequest, opts ...Option) (HistoryResult, error) {
	if err := ValidateTarget(request.Target, TargetResource); err != nil {
		return HistoryResult{}, err
	}
	if err := validateWindow(request.From, request.To); err != nil {
		return HistoryResult{}, err
	}
	if err := validatePage(request.Limit, MaxHistoryVersions, request.Cursor); err != nil {
		return HistoryResult{}, err
	}
	c, cursor, err := h.openPage(ctx, OperationHistory, principal, request.Target, request.Cursor, func(f *fields) *fields {
		return f.target(&request.Target).text(string(request.From), string(request.To))
	}, opts)
	if err != nil {
		return HistoryResult{}, err
	}
	out, err := h.reader.History(ctx, graphhistory.HistoryQuery{
		Node: c.root, From: graphhistory.Instant(request.From), To: graphhistory.Instant(request.To),
		Limit: request.Limit, Cursor: cursor, Allow: c.reach.Allow(),
	})
	if err != nil {
		return HistoryResult{}, c.words(ctx, err)
	}
	if err = checkBounds(len(out.Versions), MaxHistoryVersions, out.Coverage, c.reach.Allow()); err != nil {
		return HistoryResult{}, err
	}
	// The first page begins with the newest version in the window: the incarnation that stands at the address at its end. The pages after it are of the answer it began.
	if cursor == "" && len(out.Versions) > 0 {
		if err = c.checkIncarnation(ctx, request.Target.Reference, out.Versions[0].Incarnation); err != nil {
			return HistoryResult{}, err
		}
	}
	page, err := c.pageOf(out.Next, out.Coverage, out.Truncation, out.Settled)
	if err != nil {
		return HistoryResult{}, err
	}
	return HistoryResult{Page: page, Versions: versionsOf(out.Versions)}, nil
}
