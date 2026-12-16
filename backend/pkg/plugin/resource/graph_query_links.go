package resource

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// operationRefreshLinks is what a request to list the keys of a connection again goes by in the host's traces and in what it admits.
const operationRefreshLinks = "graphquery.RefreshLinks"

// GraphRefreshLinksRequest names the connection whose keys a window asks to be listed again.
type GraphRefreshLinksRequest struct {
	PluginID string                 `json:"pluginID"`
	Route    resourcev2.AccessRoute `json:"route"`
}

// RefreshLinks asks a connection to list again the types whose keys it lists when it connects and never otherwise (the polled ones), so that the links that its keys make are as of now: a
// person's refresh of what the section of a resource says is as old as its last list. Only a window of the host may ask, and the connection is admitted as for a read of it. It never waits
// for a list: it says what it did, and the change that the list makes when it lands is told as any change of what a window reads is.
//
// A connection is listed at most once in an interval, whoever asks, and a request that comes while a list of it is under way is one with that list: the answer says which of the two
// it was, and, for a request that was refused, when it may come again. It says nothing of what the host holds of the keys of the connection, and it takes no slot, for it reads nothing.
func (s *GraphQueryService) RefreshLinks(ctx context.Context, request GraphRefreshLinksRequest) (GraphRefreshLinksResult, error) {
	target := graphquery.Target{PluginID: request.PluginID, Route: request.Route, Reference: nil}
	if err := graphquery.ValidateTarget(target, graphquery.TargetConnection); err != nil {
		return GraphRefreshLinksResult{Outcome: GraphRefreshNone, RetryAt: ""}, err
	}
	result := GraphRefreshLinksResult{Outcome: GraphRefreshNone, RetryAt: ""}
	err := s.serveWith(ctx, s.realm, operationRefreshLinks, target, nil, s.readTimeout, false, s.requireHost, func(ctx context.Context, _ *graphHistoryCall) error {
		if !s.settings.Active() {
			return s.hub.Words(ctx, operationRefreshLinks, graphhistory.Unavailable(graphhistory.ReasonOff))
		}
		if s.ingest == nil || s.ingest.keyFeed() == nil {
			return s.hub.Words(ctx, operationRefreshLinks, graphhistory.ErrUnavailable)
		}
		result = s.ingest.RefreshLinks(request.PluginID, request.Route.Connection)
		return nil
	})
	return result, err
}
