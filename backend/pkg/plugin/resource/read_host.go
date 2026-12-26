package resource

import (
	"context"
	"errors"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ReadArm is the arm of the data plane that reads the bindings of the source read: it runs a read action through the action hub, under a principal of its own for each audience, and keeps the
// answer current by what the action follows (viewdata.ReadArm says how). This is the host it runs on: the controller's action hub, catalog and sessions, and the graph hub's watches. The
// arm is told when a window is retired and when a window missed what its views made, as the source views are.
func (c *controller) ReadArm(hub *graphquery.Hub) *viewdata.ReadArm {
	arm := viewdata.NewReadArm(&readHost{c: c, hub: hub}, c.sources.delivery)
	c.joinViewOwners(viewOwnerHooks{retire: arm.RetireOwner, viewsOf: arm.ViewsOf, resync: arm.ResyncOwner, announce: nil})
	return arm
}

// readHost is what the read arm asks of the controller.
type readHost struct {
	c   *controller
	hub *graphquery.Hub
}

var _ viewdata.ReadHost = (*readHost)(nil)

// Actions lists the descriptors that the route offers for the type, as the caller of ctx may discover them.
func (h *readHost) Actions(ctx context.Context, plugin string, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
	return h.c.GetActions(ctx, plugin, route, typ)
}

// Catalog is the catalog of the connection, as it is held: a read binding that follows a type checks the type against it, and never asks the plugin for a fresh one.
func (h *readHost) Catalog(ctx context.Context, plugin string, route resourcev2.AccessRoute) (resourcev2.Catalog, error) {
	return h.c.Catalog(ctx, plugin, resourcev2.CatalogRequest{Route: route, Refresh: false})
}

// Admit asks whether the caller of ctx may do the operation on the action's target. The target is the one the action hub admits a run for.
func (h *readHost) Admit(ctx context.Context, operation, plugin string, request resourcev2.ActionRequest) (context.Context, error) {
	target, err := actions.RunTarget(plugin, request)
	if err != nil {
		return ctx, err
	}
	return h.c.admit(ctx, operation, target)
}

func (h *readHost) CheckRead(ctx context.Context, plugin string, request resourcev2.ActionRequest) error {
	return h.c.CheckRead(ctx, plugin, request)
}

// Upstream issues the principal that an upstream of the audience runs under, as a source session's is issued: one of its own, of the audience of the caller, with the facts that the audience is
// made of and no window, so that the upstream ends with its last reader. Only the person's audience can run a read binding.
func (h *readHost) Upstream(ctx context.Context, audience access.Audience, plugin string, request resourcev2.ActionRequest) (context.Context, error) {
	caller, ok := invocation.FromContext(ctx)
	if !ok || audience.Class() != access.ClassPerson || access.AudienceOf(caller.Principal()) != audience {
		return nil, resourcev2.NewError("FORBIDDEN", "Read bindings are not opened for this caller.")
	}
	scope := sessionScope(caller.Principal(), audience)
	target, err := actions.RunTarget(plugin, request)
	if err != nil {
		return nil, err
	}
	return h.c.admit(scope.Context(context.WithoutCancel(ctx)), actions.RunOperation, target)
}

func (h *readHost) AuditRead(ctx context.Context, record viewdata.ReadAudit) {
	phase := "ended"
	if record.Started {
		phase = "started"
	}
	h.c.logger.Info(ctx, "read binding audit", logging.String("phase", phase),
		logging.String("audience", record.Audience.String()), logging.String("window", record.Window),
		logging.String("pluginID", record.Plugin), logging.String("connectionID", record.Connection), logging.String("action", record.Action))
}

// Run runs the action once through the action hub's unary lane, for the principal of ctx.
func (h *readHost) Run(ctx context.Context, plugin string, request resourcev2.ActionRequest) (resourcev2.Value, error) {
	return h.c.Action(actions.WithReadBinding(ctx), plugin, request)
}

// FollowChanges follows what the changes name through one watch of the graph hub, for the principal of ctx.
func (h *readHost) FollowChanges(ctx context.Context, changes graphquery.WatchChanges, changed func(error)) (func(), error) {
	return viewdata.FollowChanges(ctx, readWatcher{c: h.c, hub: h.hub}, changes, changed)
}

// readWatcher admits Watch and Next as a window's calls of the graph service.
// Releasing the token reads nothing and requires only the original owner.
type readWatcher struct {
	c   *controller
	hub *graphquery.Hub
}

func (w readWatcher) admitted(ctx context.Context, operation string, targets ...invocation.Target) (context.Context, invocation.Principal, error) {
	var call invocation.Target
	admitted, err := w.c.boundary.Admit(ctx, operation, call)
	if err != nil {
		return ctx, invocation.Principal{}, err
	}
	for _, target := range targets {
		if _, err = w.c.boundary.Admit(admitted, operation, target); err != nil {
			return ctx, invocation.Principal{}, err
		}
	}
	request, _ := invocation.FromContext(admitted)
	return admitted, request.Principal(), nil
}

func (w readWatcher) Watch(ctx context.Context, changes graphquery.WatchChanges) (graphquery.Watch, error) {
	if err := changes.CheckTargetLimit(); err != nil {
		return graphquery.Watch{}, err
	}
	targets := make([]invocation.Target, len(changes.Connections))
	for i := range changes.Connections {
		targets[i] = invocation.Target{Provider: changes.Connections[i].PluginID, Connection: changes.Connections[i].Connection, ResourceType: "", Object: "", Action: "", Scope: nil}
	}
	admitted, principal, err := w.admitted(ctx, graphquery.OperationWatch, targets...)
	if err != nil {
		return graphquery.Watch{}, err
	}
	return w.hub.WatchFollow(admitted, principal, changes)
}

func (w readWatcher) Next(ctx context.Context, token, cursor string) (graphquery.Delta, error) {
	admitted, principal, err := w.admitted(ctx, operationWatchNext)
	if err != nil {
		return graphquery.Delta{}, err
	}
	return w.hub.NextFollow(admitted, principal, token, cursor)
}

func (w readWatcher) Unwatch(ctx context.Context, token string) error {
	// FollowChanges keeps the opening call for cleanup. The hub checks that
	// this principal holds the token, even after all read access was revoked.
	opener, ok := invocation.FromContext(ctx)
	if !ok || !opener.OwnedBy(ctx) {
		return resourcev2.NewError("FORBIDDEN", "Only the opening window can release this watch.")
	}
	return w.hub.Unwatch(ctx, opener.Principal(), token)
}

// FollowRecord follows the record that the reference names, for the principal of ctx, through an interest in the object's source: the session that the host keeps for the object, which is the
// session of the collection that holds it when one does, and the same one a window's view of the object reads. The follow tells that the record has a new revision, appeared, or is gone, and it
// asks the plugin for nothing that a window's view of the object does not: the one record when the type declares the dimension that selects its id (a point read, admitted for that
// record alone), and the collection that holds it otherwise.
func (h *readHost) FollowRecord(ctx context.Context, follow viewdata.FollowRecord, changed func(error)) (func(), error) {
	c := h.c
	address := follow.Reference.Address
	key, err := sourceReferenceKey(follow.Reference)
	if err != nil {
		return nil, err
	}
	catalog, err := c.Catalog(ctx, follow.Plugin, resourcev2.CatalogRequest{Route: follow.Route, Refresh: false})
	if err != nil {
		return nil, err
	}
	scope, point, err := objectScope(catalog, address)
	if err != nil {
		return nil, err
	}
	resolved, err := c.ResolveTarget(ctx, follow.Plugin, ResolveTargetRequest{Route: follow.Route, Type: address.Type, Representation: "", Scope: scope})
	if err != nil {
		return nil, err
	}
	if address.Provider != resolved.Target.Provider || address.Authority != resolved.Target.Authority {
		return nil, resourcev2.NewError("RESET_REQUIRED", "The reference is not current for this route.")
	}
	read := readTarget(follow.Plugin, resolved.Target)
	if point {
		read = referenceTarget(follow.Plugin, follow.Route, follow.Reference)
	}
	admitted, err := c.admit(ctx, viewdata.OperationOpen, read)
	if err != nil {
		return nil, err
	}
	binding := viewdata.ObjectBinding{Plugin: follow.Plugin, Subject: resourcev2.Subject{Route: follow.Route, Reference: &follow.Reference, Part: nil}, Representation: ""}
	interest, err := c.sources.acquireInterestFor(admitted, follow.Plugin, resolved.Target, string(viewdata.UpdatesIfSupported), binding, point, joinWiderList)
	if err != nil {
		return nil, err
	}
	if err = c.sources.attachReadInterest(interest); err != nil {
		c.sources.releaseInterest(interest)
		return nil, err
	}
	record := recordFollow{key: key, mark: sourceReadWatermark{epoch: "", revision: 0}, touched: false}
	if err = record.baseline(admitted, interest); err != nil {
		interest.refuseDenied(err)
		c.sources.releaseInterest(interest)
		return nil, err
	}
	loop, cancel := context.WithCancel(admitted)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if ended := followRecordChanges(loop, interest, &record, func() { changed(nil) }); loop.Err() == nil {
			interest.refuseDenied(ended)
			changed(ended)
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			<-done
			c.sources.releaseInterest(interest)
		})
	}, nil
}

// followRecordChanges reads the interest whenever its session says that something changed, and calls changed when the record at the address key has a new revision, appeared or is gone. The
// first read that the session has synchronized is the baseline: what the record was is no change. A session that says it lost its place says the record may have changed, and the next read
// is the baseline again. A follow holds no view, so its principal is asked again before every read (readmit): a follow that may no longer read what it follows ends.
// It returns the error that ended the interest, and nothing when its context did.
func followRecordChanges(ctx context.Context, interest *sourceInterest, follow *recordFollow, changed func()) error {
	changes := interest.changes()
	for {
		if err := waitForRecord(ctx, interest, changes); err != nil {
			return err
		}
		if err := interest.readmit(); err != nil {
			return err
		}
		follow.touched = false
		if err := interest.view(ctx, follow.consume); err != nil {
			return err
		}
		if follow.touched {
			changed()
		}
	}
}

func waitForRecord(ctx context.Context, interest *sourceInterest, changes <-chan struct{}) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case _, open := <-changes:
		if !open {
			return ingestReadEnd(interest)
		}
		return nil
	}
}

// recordFollow is what a follow of a record keeps between two reads of the interest: the address key of the record, the watermark that the last read ended at, and whether the read that is
// under way saw the record change.
type recordFollow struct {
	key     string
	mark    sourceReadWatermark
	touched bool
}

// Establish the baseline before the action starts. Otherwise a change during
// its first run can be mistaken for part of the initial snapshot.
func (f *recordFollow) baseline(ctx context.Context, interest *sourceInterest) error {
	changes := interest.changes()
	for {
		// The wait for the source can be long: the follower is asked again before every read, this one included.
		if err := interest.readmit(); err != nil {
			return err
		}
		if err := interest.view(ctx, f.consume); err != nil {
			return err
		}
		if f.mark.epoch != "" {
			return nil
		}
		if err := waitForRecord(ctx, interest, changes); err != nil {
			return err
		}
	}
}

// consume is one read of the interest. It runs inside a view, so it keeps no lock and waits for none.
func (f *recordFollow) consume(snapshot *sourceReadSnapshot) error {
	if err := snapshot.err(); err != nil {
		if !errors.Is(err, errSourceReadResetRequired) {
			return err
		}
		f.mark, f.touched = sourceReadWatermark{epoch: "", revision: 0}, f.mark.epoch != ""
		return nil
	}
	if !snapshot.freshness().synchronized {
		return nil
	}
	if snapshot.state != sourceStateFollowing {
		return errSourceReadUnsupported
	}
	if f.mark.epoch == "" {
		// A revision-only watch needs no row bodies. The watermark itself is
		// the entire baseline, acknowledged by finish under the admission fence.
		snapshot.traversed(true)
		f.mark = snapshot.revision()
		return nil
	}
	err := snapshot.changed(f.mark, func(change sourceReadChange) error {
		f.touched = f.touched || change.addressKey == f.key
		return nil
	})
	if errors.Is(err, errSourceReadResetRequired) {
		snapshot.traversed(true)
		f.touched, err = true, nil
	}
	f.mark = snapshot.revision()
	return err
}
