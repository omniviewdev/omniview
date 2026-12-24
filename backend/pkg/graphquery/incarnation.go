package graphquery

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The incarnation of a resource. A reference names a resource by its address, and the address of a resource that was deleted and made again is the same one: what tells the two apart is the
// incarnation, the plugin's identifier of the object, which the history records of every version. A read about one resource that names an incarnation is about that object. When the history
// records another at the address (at the instant the read is about), the object that was named is not the one that stands there, and what would be answered is the answer about another resource.
// The read is answered as a resource that was never recorded is, and as one that the caller may not read: the same error in the same words, so that no answer tells the three apart.
//
// A reference that names no incarnation is read by its address, as a resource that records none is. Which reads are held to it: a history, a neighbourhood, both ends of an explanation,
// the changes around a resource and the root of a watch. A read that is about the runs of one exact incarnation says so in its request, and the history holds it there. A read of a connection that no history holds is
// walked live, and the walk holds the root to its incarnation itself.

func namesIncarnation(reference *resourcev2.ResourceReference) bool {
	return reference != nil && reference.Incarnation != nil && *reference.Incarnation != ""
}

// staleIncarnation says that a reference names an incarnation of its resource and that the history recorded another one at its address. Neither side is a claim when it is empty.
func staleIncarnation(reference *resourcev2.ResourceReference, recorded string) bool {
	return namesIncarnation(reference) && recorded != "" && recorded != *reference.Incarnation
}

// checkIncarnation holds a read of one resource to the incarnation its reference names, which recorded is the one the history holds at the address: the answer of the read has it, as a
// neighbourhood's first node and the newest version of a history do. It answers as a resource that was never recorded when they differ, and nothing when they do not.
func (c *call) checkIncarnation(ctx context.Context, reference *resourcev2.ResourceReference, recorded string) error {
	if !staleIncarnation(reference, recorded) {
		return nil
	}
	return c.words(ctx, graphhistory.ErrNotFound)
}

// A watch must distinguish a replacement from a temporary clearing. Other reads disclose only ErrNotFound.
var errRootReplaced = fmt.Errorf("watch root replaced: %w", graphhistory.ErrNotFound)

// rootChanges checks the first page before any changes or links are admitted. The page fixes its own snapshot; a probe before the read could miss a replacement in that page.
// Subsequent pages continue the same snapshot under the cursor bound to the reference.
func (h *Hub) rootChanges(ctx context.Context, query graphhistory.ChangesQuery, reference *resourcev2.ResourceReference) (graphhistory.ChangesResult, error) {
	page, err := h.reader.Changes(ctx, query)
	if err != nil || query.Cursor != "" {
		return page, err
	}
	if err = h.checkRoot(ctx, query.Root, reference, query.Allow, query.To, page.Settled); err != nil {
		return graphhistory.ChangesResult{}, err
	}
	return page, nil
}

// checkRoot checks a named incarnation through the inclusive end of a read, no later than its snapshot. History excludes its upper bound.
// An unrecorded root or a resource that records no incarnation makes no claim about which object holds the address.
func (h *Hub) checkRoot(ctx context.Context, root graphhistory.Ref, reference *resourcev2.ResourceReference, allow []graphhistory.Population, until, settled graphhistory.Instant) error {
	if !namesIncarnation(reference) {
		return nil
	}
	_, _, err := h.checkedRoot(ctx, root, reference, allow, earlierSnapshot(until, settled))
	return err
}

func earlierSnapshot(at, settled graphhistory.Instant) graphhistory.Instant {
	if settled != "" && (at == "" || latest(at, settled) == at) {
		return settled
	}
	return at
}

// requireRoot is the root-only counterpart of a read that normally reports whether it found the root.
func (c *call) requireRoot(ctx context.Context, reference *resourcev2.ResourceReference, at Instant) error {
	_, found, err := c.hub.checkedRoot(ctx, c.root, reference, c.allow(), graphhistory.Instant(at))
	if err != nil {
		return c.words(ctx, err)
	}
	if !found {
		return notFound()
	}
	return nil
}

// checkedRoot is the snapshot-bound check shared by checkRoot and reads that must check an object before
// scanning. The newest version may have ended by the requested instant. An absent version makes no
// incarnation claim for callers that check the identity of a historical interval rather than a live root.
func (h *Hub) checkedRoot(ctx context.Context, root graphhistory.Ref, reference *resourcev2.ResourceReference, allow []graphhistory.Population, at graphhistory.Instant) (graphhistory.Instant, bool, error) {
	end, _ := at.Micros()
	var to graphhistory.Instant
	if end > 0 && end < math.MaxInt64 {
		to = graphhistory.InstantFromMicros(end + 1)
	}
	newest, err := h.reader.History(ctx, graphhistory.HistoryQuery{
		Node: root, From: "", To: to, Attributes: nil, CountOnly: false, Limit: 1, Cursor: "", Allow: allow,
	})
	if errors.Is(err, graphhistory.ErrNotFound) {
		return at, false, nil
	}
	if err != nil || len(newest.Versions) == 0 {
		return at, false, err
	}
	at = earlierSnapshot(at, newest.Settled)
	version := &newest.Versions[0]
	if staleIncarnation(reference, version.Incarnation) {
		return at, false, errRootReplaced
	}
	return at, version.To == "" || (at != "" && latest(version.To, at) != at), nil
}

// checkWatchRoot skips a live-only root. The first readable changes window will check the incarnation against its own snapshot.
func (c *call) checkWatchRoot(ctx context.Context, root *WatchRoot, settled graphhistory.Instant) error {
	if !namesIncarnation(root.Target.Reference) || !c.hub.gate.Active() {
		return nil
	}
	ref, why := c.reach.Ref(root.Target.PluginID, root.Target.Route, *root.Target.Reference)
	if why != access.Reads {
		return nil
	}
	err := c.hub.checkRoot(ctx, ref, root.Target.Reference, c.reach.Allow(), "", settled)
	if errors.Is(err, graphhistory.ErrUnavailable) || errors.Is(err, graphhistory.ErrClosed) {
		return nil
	}
	return err
}

// A reset advances the watch without reading a changes page. It must not carry a watch past the replacement of its root.
func (c *call) checkResetRoot(ctx context.Context, e *entry, settled Instant) error {
	root := e.changes.Root
	if settled == "" || root == nil || !namesIncarnation(root.Target.Reference) || !permitsRoot(ctx, e.admission, root) {
		return nil
	}
	err := c.checkWatchRoot(ctx, root, graphhistory.Instant(settled))
	if errors.Is(err, errRootReplaced) {
		return err
	}
	return c.words(ctx, err)
}
