//go:build devcontrol

package devcontrol

import (
	"context"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

func (s *Server) dispatchConnection(r devcontract.Request) devcontract.Response {
	connections := s.adapters.Connections
	if connections == nil {
		return s.result(r, nil, devcontract.Fail(5, "dependency_failed", "connection service unavailable"))
	}
	if r.Operation == "connection.list" {
		var p ConnectionListParams
		if strictParams(r.Params, &p) != nil || strings.TrimSpace(p.PluginID) == "" {
			return s.result(r, nil, invalidParams())
		}
		return s.result(r, connections.List(p.PluginID), nil)
	}
	var p ConnectionParams
	if strictParams(r.Params, &p) != nil || strings.TrimSpace(p.PluginID) == "" || strings.TrimSpace(p.ConnectionID) == "" {
		return s.result(r, nil, invalidParams())
	}
	// Check calls the provider and can update host health. Like start, it belongs
	// to the authenticated generation, not to the request waiting for it.
	return s.accept(r, func(ctx context.Context) (any, error) {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if r.Operation == "connection.start" {
			return connections.Start(ctx, p)
		}
		return connections.Check(ctx, p)
	})
}
