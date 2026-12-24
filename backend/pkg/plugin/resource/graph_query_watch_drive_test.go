package resource

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// How the tests take, read and let go of a watch of the hub for a window, over the same admission the graph's views use: no page calls these, and the service binds none of them.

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
		var err error
		watched, err = s.hub.Watch(ctx, principalOf(ctx), graphquery.WatchRequest{
			Changes: request.Changes, State: request.State, Notify: true, Load: request.Load, Replaces: request.Replaces, Cursor: request.Cursor,
		}, s.actionDetail(ctx))
		if err == nil && request.State != nil {
			// The registry took the baseline under the reservation. Catch anything that changed while it admitted the watch.
			feed.state.touch()
		}
		return err
	})
	return watched, err
}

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

func (s *GraphQueryService) Unwatch(ctx context.Context, token string) error {
	return s.serveFree(ctx, operationUnwatch, graphquery.Target{PluginID: "", Route: resourcev2.AccessRoute{Connection: ""}, Reference: nil}, func(ctx context.Context, _ *graphHistoryCall) error {
		return s.hub.Unwatch(ctx, principalOf(ctx), token)
	})
}
