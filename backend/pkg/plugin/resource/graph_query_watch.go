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
	// Changes says what the window follows of the graph: the populations that it may read of some connections, or the neighbourhood of one resource. A window that follows the state alone,
	// as the Settings pages do, leaves it out.
	Changes *graphquery.WatchChanges `json:"changes,omitempty"`
	// State says that the window follows what the host says of the history of a connection, which is whether it records and what the host's record says of it, or, with no connection
	// named, of every connection it may read. It never carries data, and it is told with the same nudge. A request leaves it out for a window that reads no state.
	State *graphquery.WatchState `json:"state,omitempty"`
	// Load names the page load that asks: an identifier the page made when it loaded and keeps until it is gone, which every watch of a page carries. The watches of one load are let go
	// together, when the page lets go of the last or when the host is told that the load was replaced.
	Load string `json:"load"`
	// Replaces names the load this one took the place of, when the page knows it: the same tab, loaded again. The watches that load left behind are let go, so that a window that is
	// reloaded does not leave a watch for each reload.
	Replaces string `json:"replaces"`
	// Cursor continues a watch that ended, or one that another page held: the cursor that a delta of a watch of the same changes gave. The watch then begins where that watch left
	// off, and its first nudge says so at once. It is empty for a watch that begins now, and for one that follows no changes.
	Cursor string `json:"cursor"`
}

// Watch asks to be told, through [EventGraphWatchChanged], when something the window reads of what it names changed, or, for the state part, when what the host says of the history of a
// connection changed. It answers the token of the watch, which names it in every later
// call, and the cursor it begins at. The event carries nothing of what changed: the window reads that with [GraphQueryService.WatchNext], under its own principal and its reach of
// that moment, so that a window that may not read a connection is never told anything of it, and a reach that lapsed shows in the next read. Nothing is recorded differently for it:
// the history is written as promptly whether a window follows it or not, and what a watch changes is whether the host tells the window, never what the history holds.
//
// It is granted before a connection observes anything, and while the history is off: the watch is told when there is something to read. Every connection and the resource it names are
// admitted as for a read of the history, so that a window that may not read one cannot ask to be told of it. A watch is of one window and ends when its window's scope is retired,
// when it is let go of, or when the page load that took it is replaced; a window holds a bounded number of them (see [graphquery.MaxWatchesWindow]), and the earliest of its other page
// loads' are let go to make room, each told by an event of its own. Computing the reach and reading the initial cursor take a place and a slot as other reads do.
func (s *GraphQueryService) Watch(ctx context.Context, request GraphWatchRequest) (graphquery.Watch, error) {
	var watched graphquery.Watch
	empty := graphquery.Target{PluginID: "", Route: resourcev2.AccessRoute{Connection: ""}, Reference: nil}
	err := s.serveFree(ctx, graphquery.OperationWatch, empty, func(ctx context.Context, call *graphHistoryCall) error {
		if request.Load == "" {
			return resourcev2.NewError("INVALID_REQUEST", "A watch names the page load that takes it.")
		}
		feed := s.ingest.watchFeed()
		if request.State != nil && feed == nil {
			return noGraphHistoryError()
		}
		if err := s.admitWatch(ctx, call.operation, &request); err != nil {
			return err
		}
		// A watch of state alone computes no reach and reads no history, so it waits for no slot: a window that holds none can still ask to be told what the host says of a connection.
		if request.Changes != nil {
			release, err := s.takeSlot(ctx, principalOf(ctx), s.readTimeout)
			if err != nil {
				return err
			}
			defer release()
		}
		// The window is known before the watch is held: a watch that continues one that ended is told at once, and the nudge must find the window it is told to.
		if feed != nil {
			window, _ := ctx.Value(application.WindowKey).(application.Window)
			feed.windows.remember(principalOf(ctx), window)
		}
		// What the host says of the connection is taken before the watch is, so that a change between the two is told, and nothing that was already so is.
		if request.State != nil {
			feed.state.adopt(request.State)
		}
		var err error
		watched, err = s.hub.Watch(ctx, principalOf(ctx), graphquery.WatchRequest{
			Changes: request.Changes, State: request.State, Notify: true, Load: request.Load, Replaces: request.Replaces, Cursor: request.Cursor,
		}, s.actionDetail(ctx))
		if request.State != nil {
			if err != nil {
				feed.state.settle()
			} else {
				feed.state.touch(request.State)
			}
		}
		return err
	})
	return watched, err
}

// admitWatch admits every connection and the resource that a watch names, as for a read of the history, before anything is held for it: the bound on what it names first, so that a request is refused
// before any of its targets is visited.
func (s *GraphQueryService) admitWatch(ctx context.Context, operation string, request *GraphWatchRequest) error {
	if request.Changes != nil {
		if err := s.admitChanges(ctx, operation, request.Changes); err != nil {
			return err
		}
	}
	if state := request.State; state != nil && state.Connection != "" {
		_, err := s.admitTarget(ctx, operation, graphquery.Target{PluginID: state.PluginID, Route: resourcev2.AccessRoute{Connection: state.Connection}, Reference: nil}, nil)
		return err
	}
	return nil
}

// admitChanges admits the resource and the connections that the changes part of a watch names.
func (s *GraphQueryService) admitChanges(ctx context.Context, operation string, changes *graphquery.WatchChanges) error {
	if err := changes.CheckTargetLimit(); err != nil {
		return err
	}
	if root := changes.Root; root != nil {
		if _, err := s.admitTarget(ctx, operation, root.Target, nil); err != nil {
			return err
		}
	}
	for i := range changes.Connections {
		connection := &changes.Connections[i]
		target := graphquery.Target{PluginID: connection.PluginID, Route: resourcev2.AccessRoute{Connection: connection.Connection}, Reference: nil}
		if _, err := s.admitTarget(ctx, operation, target, nil); err != nil {
			return err
		}
	}
	return nil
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
			delta, err = s.hub.Next(ctx, principal, token, cursor, 0, s.actionDetail(ctx))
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
