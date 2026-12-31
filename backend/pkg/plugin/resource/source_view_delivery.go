package resource

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
)

// A source view tells its window through the delivery of the data plane (viewdata.Delivery): it gives each event it makes to the delivery of its owner, which tells the window in
// batches, in order and within the window's budget. The view is what the delivery asks about the events it holds (viewdata.View).

var _ viewdata.View = (*sourceView)(nil)

// ID names the view.
func (v *sourceView) ID() string { return v.id }

// Owner is the window the view tells.
func (v *sourceView) Owner() string { return v.owner }

// Cursors are the private pull cursors of the view's page. The window's queue reads and advances them under its lock.
func (v *sourceView) Cursors() *viewdata.Cursors { return &v.cursors }

// Standing is what the view is at the moment the delivery asks, read under the view's lock.
func (v *sourceView) Standing() viewdata.Standing {
	v.mu.Lock()
	defer v.mu.Unlock()
	return viewdata.Standing{Closed: v.closed, Detached: v.detached.Load(), Unsubscribed: v.unsubscribed, Revision: v.deliveryRevision}
}

// Detached says that the view was taken out of the coordinator. It takes no lock.
func (v *sourceView) Detached() bool { return v.detached.Load() }

// Admitter is the session the view reads: the host is asked about the recipient of its rows there. A lent view asks its lending too.
func (v *sourceView) Admitter() viewdata.Admitter {
	if v.lent != nil {
		return v.lent
	}
	if v.session == nil {
		return nil
	}
	return v.session
}

// SetViewWindows installs the windows that the controller tells its events of a window to: the events of the source views, and the estate inventory's ([EventEstateInventoryChanged]).
// Native composition only.
func (c *controller) SetViewWindows(windows viewdata.Windows) {
	c.sources.delivery.SetWindows(windows)
	st := &c.searchObservations
	st.mu.Lock()
	defer st.mu.Unlock()
	if !c.estateNotices.setWindows(windows) {
		st.detachNoticesLocked()
		return
	}
	st.notices = &c.estateNotices
	for _, actor := range st.actors {
		st.scheduleExpiryLocked(actor)
	}
}

// pullViewEvents returns one batch for the requested views of the admitted owner.
// Start with each open's private pullCursor. After processing a reply, merge its cursors
// into since and pull again, even for the last batch. Retry a lost reply with since unchanged.
//
//nolint:nonamedreturns // Deferred completion of the admitted request observes the returned error.
func (c *controller) pullViewEvents(ctx context.Context, viewIDs []string, since map[string]string) (_batch viewdata.Batch, retErr error) {
	var target invocation.Target
	ctx, admissionErr := c.admit(ctx, viewdata.OperationPull, target)
	if admissionErr != nil {
		return _batch, admissionErr
	}
	defer finishResource(ctx, &retErr)
	request, _ := invocation.FromContext(ctx)
	return c.sources.delivery.Pull(request.Principal().Owner(), viewIDs, since), nil
}

// resyncOwner asks every view of the owner to be built again: the window was not told what they made while it could not be reached.
func (sc *sourceCoordinator) resyncOwner(owner string) {
	for _, v := range sc.viewsOf(owner) {
		v.resyncLater()
	}
	sc.ctrl.schemaArm.Resync(owner)
	sc.ctrl.viewOwners.resync(owner)
}

// announceOwner asks every view of the owner to tell its window its status again: what the budget of the window says of its views changed (it is over its budget, or it is not).
func (sc *sourceCoordinator) announceOwner(owner string) {
	for _, v := range sc.viewsOf(owner) {
		v.announceLater()
	}
	sc.ctrl.schemaArm.Announce(owner)
	sc.ctrl.viewOwners.announce(owner)
}

// viewsOf are the views that the owner holds now.
func (sc *sourceCoordinator) viewsOf(owner string) []*sourceView {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	var views []*sourceView
	for _, v := range sc.views {
		if v.owner == owner {
			views = append(views, v)
		}
	}
	return views
}
