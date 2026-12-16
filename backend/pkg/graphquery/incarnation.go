package graphquery

import (
	"context"
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The incarnation of a resource. A reference names a resource by its address, and the address of a resource that was deleted and made again is the same one: what tells the two apart is the
// incarnation, the plugin's identifier of the object, which the history records of every version. A read about one resource that names an incarnation is about that object. When the history
// records another at the address (at the instant the read is about), the object that was named is not the one that stands there, and what would be answered is the answer about another resource.
// The read is answered as a resource that was never recorded is, and as one that the caller may not read: the same error in the same words, so that no answer tells the three apart.
//
// A reference that names no incarnation is read by its address, as a resource that records none is. Which reads are held to it: a history, a neighbourhood, the changes around a resource
// and the root of a watch. A read that is about the runs of one exact incarnation says so in its request, and the history holds it there. A read of a connection that no history holds is
// walked live, and the walk holds the root to its incarnation itself.

// staleIncarnation says that a reference names an incarnation of its resource and that the history recorded another one at its address. Neither side is a claim when it is empty.
func staleIncarnation(reference *resourcev2.ResourceReference, recorded string) bool {
	return reference != nil && reference.Incarnation != nil && *reference.Incarnation != "" && recorded != "" && recorded != *reference.Incarnation
}

// checkIncarnation holds a read of one resource to the incarnation its reference names, which recorded is the one the history holds at the address: the answer of the read has it, as a
// neighbourhood's first node and the newest version of a history do. It answers as a resource that was never recorded when they differ, and nothing when they do not.
func (c *call) checkIncarnation(ctx context.Context, reference *resourcev2.ResourceReference, recorded string) error {
	if !staleIncarnation(reference, recorded) {
		return nil
	}
	return c.words(ctx, graphhistory.ErrNotFound)
}

// checkRoot is checkIncarnation for a read whose answer does not say which incarnation stands at the address of its root: the changes around a resource, and the root of a watch. It asks the
// history for the newest version of the root before the instant the read ends at (a page of one, in the reach of the call), once, and only for a reference that names an incarnation.
// A root that the history holds nothing of is no stale one: the read that follows answers as it does for any root that was never recorded. A page that continues another is not checked: the cursor
// is bound to the reference, and the first page held the answer it continues to it.
func (c *call) checkRoot(ctx context.Context, continued bool, root graphhistory.Ref, reference *resourcev2.ResourceReference, to graphhistory.Instant) error {
	if continued || reference == nil || reference.Incarnation == nil || *reference.Incarnation == "" {
		return nil
	}
	newest, err := c.hub.reader.History(ctx, graphhistory.HistoryQuery{
		Node: root, From: "", To: to, Attributes: nil, CountOnly: false, Limit: 1, Cursor: "", Allow: c.reach.Allow(),
	})
	switch {
	case errors.Is(err, graphhistory.ErrNotFound):
		return nil
	case err != nil:
		return c.words(ctx, err)
	case len(newest.Versions) == 0:
		return nil
	}
	return c.checkIncarnation(ctx, reference, newest.Versions[0].Incarnation)
}

// checkWatchRoot holds the root of a watch of a neighbourhood to the incarnation it names, when the watch is taken: the watch follows the address from then on, and every change it tells names
// the incarnation it is of. A root that the reach does not name is not read, and is followed once it does.
func (c *call) checkWatchRoot(ctx context.Context, root *WatchRoot) error {
	ref, why := c.reach.Ref(root.Target.PluginID, root.Target.Route, *root.Target.Reference)
	if why != access.Reads {
		return nil
	}
	return c.checkRoot(ctx, false, ref, root.Target.Reference, "")
}
