package resource

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The operations of the calls that follow the graph, besides [graphquery.OperationWatch]: what a watch was told is read with one call, and a watch is let go of with another.
const (
	operationWatchNext = "graphquery.WatchNext"
	operationUnwatch   = "graphquery.Unwatch"
)

// GraphWatchRequest says what a window asks to be told of, and by which page load: what the host watches for a window's views ([GraphViewArm]).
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
