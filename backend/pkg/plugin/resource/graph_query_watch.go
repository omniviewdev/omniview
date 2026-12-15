package resource

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The operations of the calls that follow the graph, besides [graphquery.OperationWatch]: what a window is told of a watch is read with one call, and a watch is let go of with another.
const (
	operationWatchNext = "graphquery.WatchNext"
	operationUnwatch   = "graphquery.Unwatch"
)

// GraphWatchRequest says what a window asks to be told of, and by which page load: see [GraphQueryService.Watch].
type GraphWatchRequest struct {
	// Changes says what the window follows of the graph: the populations that it may read of some connections, or the neighbourhood of one resource.
	Changes graphquery.WatchChanges `json:"changes"`
	// Load names the page load that asks: an identifier the page made when it loaded and keeps until it is gone, which every watch of a page carries. The watches of one load are let go
	// together, when the page lets go of the last or when the host is told that the load was replaced.
	Load string `json:"load"`
	// Replaces names the load this one took the place of, when the page knows it: the same tab, loaded again. The watches that load left behind are let go, so that a window that is
	// reloaded does not leave a watch for each reload.
	Replaces string `json:"replaces"`
	// Cursor continues a watch that ended, or one that another page held: the cursor that a delta of a watch of the same changes gave. The watch then begins where that watch left
	// off, and its first nudge says so at once. It is empty for a watch that begins now.
	Cursor string `json:"cursor"`
}

// Watch asks to be told, through [EventGraphWatchChanged], when something the window reads of what it names changed. It answers the token of the watch, which names it in every later
// call, and the cursor it begins at. The event carries nothing of what changed: the window reads that with [GraphQueryService.WatchNext], under its own principal and its reach of
// that moment, so that a window that may not read a connection is never told anything of it, and a reach that lapsed shows in the next read. Nothing is recorded differently for it:
// the history is written as promptly whether a window follows it or not, and what a watch changes is whether the host tells the window, never what the history holds.
//
// It is granted before a connection observes anything, and while the history is off: the watch is told when there is something to read. Every connection and the resource it names are
// admitted as for a read of the history, so that a window that may not read one cannot ask to be told of it. A watch is of one window and ends when its window's scope is retired,
// when it is let go of, or when the page load that took it is replaced; a window holds a bounded number of them (see [graphquery.MaxWatchesWindow]), and the earliest of its other page
// loads' are let go to make room, each told by an event of its own. It takes no slot: it keeps an interest in memory and writes nothing, and a window that cannot ask to be told has no
// other way to learn that the history changed. An interest is no read, so no reach says who may take one: only a window of the host does.
func (s *GraphQueryService) Watch(ctx context.Context, request GraphWatchRequest) (graphquery.Watch, error) {
	targets := watchedTargets(&request.Changes)
	var watched graphquery.Watch
	err := s.serveFree(ctx, graphquery.OperationWatch, targets[0], func(ctx context.Context, call *graphHistoryCall) error {
		if request.Load == "" {
			return resourcev2.NewError("INVALID_REQUEST", "A watch names the page load that takes it.")
		}
		for _, target := range targets[1:] {
			if _, err := s.admitTarget(ctx, call.operation, target, nil); err != nil {
				return err
			}
		}
		// The window is known before the watch is held: a watch that continues one that ended is told at once, and the nudge must find the window it is told to.
		if feed := s.ingest.watchFeed(); feed != nil {
			window, _ := ctx.Value(application.WindowKey).(application.Window)
			feed.windows.remember(principalOf(ctx), window)
		}
		var err error
		watched, err = s.hub.Watch(ctx, principalOf(ctx), graphquery.WatchRequest{
			Changes: &request.Changes, State: nil, Notify: true, Load: request.Load, Replaces: request.Replaces, Cursor: request.Cursor,
		}, s.actionDetail(ctx))
		return err
	})
	return watched, err
}

// watchedTargets lists what a watch names, for the boundary to admit: the resource of its root first, as a read of one admits it, then each connection. A watch that names nothing
// follows every connection the window may read, and is admitted as a call that names none is.
func watchedTargets(changes *graphquery.WatchChanges) []graphquery.Target {
	targets := make([]graphquery.Target, 0, len(changes.Connections)+1)
	if root := changes.Root; root != nil {
		targets = append(targets, root.Target)
	}
	for i := range changes.Connections {
		targets = append(targets, graphquery.Target{PluginID: changes.Connections[i].PluginID, Route: resourcev2.AccessRoute{Connection: changes.Connections[i].Connection}, Reference: nil})
	}
	if len(targets) == 0 {
		targets = append(targets, graphquery.Target{PluginID: "", Route: resourcev2.AccessRoute{Connection: ""}, Reference: nil})
	}
	return targets
}

// WatchNext reads what changed in what a watch follows after a cursor: the cursor the watch was given by [GraphQueryService.Watch], or the one the last delta gave, and an empty one
// reads from where the watch was taken. It never waits: the window reads when it is told by [EventGraphWatchChanged], and nothing holds a call open for a change. A delta holds at most
// one page of what changed, in the reach of the window at this moment, and the cursor to read from next; one that says a reset holds no change and says that the window should read again
// what it follows. A token that names no watch, and one that another window holds, are refused alike. It is a read of the history, as the reads of this service are, and takes a slot.
func (s *GraphQueryService) WatchNext(ctx context.Context, token, cursor string) (graphquery.Delta, error) {
	var delta graphquery.Delta
	err := s.read(ctx, operationWatchNext, graphquery.Target{PluginID: "", Route: resourcev2.AccessRoute{Connection: ""}, Reference: nil}, graphquery.TargetOptional, s.readTimeout,
		func(ctx context.Context, principal invocation.Principal) error {
			var err error
			delta, err = s.hub.Next(ctx, principal, token, cursor, 0)
			return err
		})
	return delta, err
}

// Unwatch lets go of a watch. A token that names none, or that another window holds, is no error and has no effect. It takes no slot, so that a window that cannot let go of what it
// asked has no way to be refused for want of one.
func (s *GraphQueryService) Unwatch(ctx context.Context, token string) error {
	return s.serveFree(ctx, operationUnwatch, graphquery.Target{PluginID: "", Route: resourcev2.AccessRoute{Connection: ""}, Reference: nil}, func(ctx context.Context, _ *graphHistoryCall) error {
		return s.hub.Unwatch(ctx, principalOf(ctx), token)
	})
}
