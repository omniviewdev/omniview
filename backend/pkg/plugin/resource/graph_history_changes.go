package resource

import (
	"context"
	"strings"
	"unicode"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// GraphHistorySubscribeRequest says what a window asks to be told of, and by which page load: see [GraphQueryService.Subscribe].
type GraphHistorySubscribeRequest struct {
	// Target names the connection whose changes the window wants to hear of. It names none for a window that follows the recording and the
	// record of every connection, as the settings of the history do: such a window never hears data, and its request leaves the target out. A
	// route is decoded as a route of the host, which has a connection, so `route: { connection: "" }` is refused as an invalid request before the
	// call is made, as it is for [GraphHistoryInfoRequest].
	Target graphquery.Target `json:"target"`
	// Data says that the window reads the history of the connection, and so wants to hear when what a read returns changed. Without it the
	// window hears only what Info and the host's record of the connection say. It needs a connection.
	Data bool `json:"data"`
	// Load names the page load that asks: an identifier the page made when it loaded and keeps until it is gone. The interests of one load are
	// let go together, when the page lets go of the last or when the host is told that the load was replaced.
	Load string `json:"load"`
	// Replaces names the load this one took the place of, when the page knows it: the same tab, loaded again. The interests that load left
	// behind are let go, so that a window that is reloaded does not leave a listener per reload.
	Replaces string `json:"replaces"`
}

// Subscribe asks to be told, through [EventGraphHistoryChanged], when something a window that shows the history of a connection reads again
// changed. It answers an identifier to give to Unsubscribe. Nothing is recorded differently for it: the history is written as promptly whether
// a window follows it or not, and what an interest changes is whether the host raises the signal, never what the history holds.
//
// The connection is admitted as for a read of its history, so a window that may not read it cannot ask to hear of it. An interest is of one
// window and ends when its window's scope is retired, when it is let go, or when the page load that took it is replaced; a window holds a
// bounded number of them, and the earliest of its other page loads' are let go to make room.
func (s *GraphQueryService) Subscribe(ctx context.Context, request GraphHistorySubscribeRequest) (string, error) {
	var id string
	err := s.serveFree(ctx, "graphquery.Subscribe", request.Target, func(ctx context.Context, _ *graphHistoryCall) error {
		if err := validSubscription(request); err != nil {
			return err
		}
		if s.ingest == nil {
			return noGraphHistoryError()
		}
		taken, err := s.ingest.signals.subscribe(ownerOf(ctx), subscribeRequest{
			key:    ingestConnectionKey{pluginID: request.Target.PluginID, connection: request.Target.Route.Connection},
			global: request.Target.PluginID == "", data: request.Data, load: request.Load, replaces: request.Replaces,
		})
		id = taken
		return err
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

// Unsubscribe lets go of an interest. An identifier that is none, or another window's, is no error and has no effect. It is admitted against
// the interest's own connection, before the window is compared, so a policy that refuses the connection refuses letting go of it too; the
// identifiers are random.
func (s *GraphQueryService) Unsubscribe(ctx context.Context, id string) error {
	if s.ingest == nil {
		return nil
	}
	key, global, found := s.ingest.signals.targetOf(id)
	if !found {
		return nil
	}
	target := graphquery.Target{PluginID: key.pluginID, Route: resourcev2.AccessRoute{Connection: key.connection}, Reference: nil}
	if global {
		target = graphquery.Target{PluginID: "", Route: resourcev2.AccessRoute{Connection: ""}, Reference: nil}
	}
	return s.serveFree(ctx, "graphquery.Unsubscribe", target, func(ctx context.Context, _ *graphHistoryCall) error {
		s.ingest.signals.unsubscribe(ownerOf(ctx), id)
		return nil
	})
}

// ownerOf names the window an admitted call came from.
func ownerOf(ctx context.Context) string {
	request, _ := invocation.FromContext(ctx)
	return request.Principal().Owner()
}

// validSubscription refuses a request that no page makes: a connection that is named by its plugin only, data without a connection, and a page
// load that has no identifier or one that is not a short printable text.
func validSubscription(request GraphHistorySubscribeRequest) error {
	named := request.Target.PluginID != "" || request.Target.Route.Connection != ""
	switch {
	case named && (request.Target.PluginID == "" || request.Target.Route.Connection == ""):
		return resourcev2.NewError("INVALID_REQUEST", "plugin and connection are both required")
	case !named && request.Data:
		return resourcev2.NewError("INVALID_REQUEST", "data needs a connection")
	case request.Target.Reference != nil:
		return resourcev2.NewError("INVALID_REQUEST", "a subscription names no resource")
	case !validLoad(request.Load) || (request.Replaces != "" && !validLoad(request.Replaces)):
		return resourcev2.NewError("INVALID_REQUEST", "page load is not valid")
	}
	return nil
}

// validLoad reports whether text can name a page load: not empty, short, and printable.
func validLoad(text string) bool {
	return text != "" && len(text) <= maxGraphHistoryLoad && !strings.ContainsFunc(text, func(r rune) bool { return !unicode.IsPrint(r) })
}
