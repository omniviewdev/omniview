package graphquery

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// History returns the versions of one resource, newest first, a page at a time, or how many versions it has in a window. A resource that was never recorded, one the caller may not read, and
// one whose reference names an incarnation that is not the one recorded at its address (see [staleIncarnation]) are answered alike. A label whose value the host withholds is a key of the
// version's WithheldLabels, and never of its Labels: a version says that the label exists and that its value is not recorded. The cursor of a page is the hub's, sealed for the holder of the caller
// and the request it continues.
//
// A request that names recorded facts is answered with versions that hold those facts alone, as they were recorded in each, and a version that does not hold one of them has no such fact,
// never a null: a history that returns another is refused. A request that counts is answered with the number of versions current at any time in the window, exact up to [MaxCount] and at least
// that many past it, and no versions and no cursor.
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
	if err := validateHistoryFacts(&request); err != nil {
		return HistoryResult{}, err
	}
	c, cursor, err := h.openPage(ctx, OperationHistory, principal, request.Target, request.Cursor, request.bindHistory, opts)
	if err != nil {
		return HistoryResult{}, err
	}
	// A single projection can hold 256 KiB. Bound the source page before
	// loading it, not just the reply the plugin adapter fits to its byte limit.
	// Smaller pages keep the history's real continuation.
	const pluginPage = 16
	if principal.Kind() == invocation.KindPlugin && !request.Count && (request.Limit == 0 || request.Limit > pluginPage) {
		request.Limit = pluginPage
	}
	out, err := h.reader.History(ctx, graphhistory.HistoryQuery{
		Node: c.root, From: graphhistory.Instant(request.From), To: graphhistory.Instant(request.To), Attributes: request.Attributes, CountOnly: request.Count,
		Limit: request.Limit, Cursor: cursor, Allow: c.reach.Allow(),
	})
	if err != nil {
		return HistoryResult{}, c.words(ctx, err)
	}
	if request.Count {
		return c.historyCount(ctx, &request, &out)
	}
	if out.Count != nil {
		return HistoryResult{}, answeredWrongly("Graph history counted versions that it was asked to list.")
	}
	if err = checkBounds(len(out.Versions), MaxHistoryVersions, out.Coverage, c.reach.Allow()); err != nil {
		return HistoryResult{}, err
	}
	if err = checkVersionFacts(out.Versions, request.Attributes); err != nil {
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
	return HistoryResult{Page: page, Versions: versionsOf(out.Versions), Count: nil}, nil
}

// validateHistoryFacts checks the projection of a history, and that a count of versions asks for nothing it cannot give: it has no page and holds no facts.
func validateHistoryFacts(request *HistoryRequest) error {
	if err := validateAttributes(request.Attributes); err != nil {
		return err
	}
	if request.Count && (request.Limit != 0 || request.Cursor != "" || len(request.Attributes) > 0) {
		return Invalid("A count of versions takes no page and names no facts.")
	}
	return nil
}

// bindHistory adds what the cursors of a history are bound to: the resource, the window, the facts and whether the versions are counted.
func (r *HistoryRequest) bindHistory(f *fields) *fields {
	return f.target(&r.Target).text(string(r.From), string(r.To)).list(r.Attributes).flag(r.Count)
}

// historyCount answers a history that counts. The answer holds the count and nothing else, and says that a count that a bound stopped was stopped by one. A count has no first version to
// compare with the incarnation that the reference names, so the newest version of the window is read for it when the reference names one.
func (c *call) historyCount(ctx context.Context, request *HistoryRequest, out *graphhistory.HistoryResult) (HistoryResult, error) {
	if out.Count == nil || len(out.Versions) != 0 || out.Next != "" {
		return HistoryResult{}, answeredWrongly("Graph history did not answer with a count of versions.")
	}
	if err := checkBounds(0, MaxHistoryVersions, out.Coverage, c.reach.Allow()); err != nil {
		return HistoryResult{}, err
	}
	if err := checkCount(*out.Count, MaxCount); err != nil {
		return HistoryResult{}, err
	}
	if err := checkStopped(out.Count.AtLeast, out.Truncation); err != nil {
		return HistoryResult{}, err
	}
	if err := c.hub.checkRoot(ctx, c.root, request.Target.Reference, c.reach.Allow(), inclusiveEnd(request.To), out.Settled); err != nil {
		return HistoryResult{}, c.words(ctx, err)
	}
	page, err := c.pageOf("", out.Coverage, out.Truncation, out.Settled)
	if err != nil {
		return HistoryResult{}, err
	}
	count := countOf(*out.Count)
	return HistoryResult{Page: page, Versions: []Version{}, Count: &count}, nil
}

// inclusiveEnd is the last instant of a window that ends before the instant, which is the end of a history: empty, for a window that ends now.
func inclusiveEnd(end Instant) graphhistory.Instant {
	micros, err := graphhistory.Instant(end).Micros()
	if err != nil || micros <= 1 {
		return ""
	}
	return graphhistory.InstantFromMicros(micros - 1)
}
