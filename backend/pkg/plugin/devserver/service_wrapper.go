package devserver

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// ServiceWrapper exposes only frontend-safe methods of devserver.DevServerManager.
// The DevServerManager implements ServiceStartup/ServiceShutdown directly,
// but registering it raw causes service/model shadowing. This wrapper separates
// the service identity from the model type.
type ServiceWrapper struct {
	Mgr *DevServerManager
	// PrepareEnd asks the person about what the reload after a rebuild would end. An error means that the plugin is not reloaded; the returned
	// function follows the reload. Nil asks nothing.
	PrepareEnd func(ctx context.Context, pluginID, verb, do string) (func(), error)
}

func (s *ServiceWrapper) ServiceStartup(ctx context.Context, options application.ServiceOptions) error {
	return s.Mgr.ServiceStartup(ctx, options)
}
func (s *ServiceWrapper) ServiceShutdown() error {
	return s.Mgr.ServiceShutdown()
}
func (s *ServiceWrapper) RebuildPlugin(ctx context.Context, pluginID string) error {
	if s.PrepareEnd != nil {
		asking := invocation.ByPerson(ctx)
		// Asked between the build and the reload: a build that fails ends nothing.
		ctx = WithReloadGate(ctx, func() (func(), error) { return s.PrepareEnd(asking, pluginID, "Rebuild plugin", "rebuild") })
	}
	return s.Mgr.RebuildPlugin(ctx, pluginID)
}
func (s *ServiceWrapper) GetDevServerState(pluginID string) DevServerState {
	return s.Mgr.GetDevServerState(pluginID)
}
func (s *ServiceWrapper) GetDevServerLogs(pluginID string, count int) []LogEntry {
	return s.Mgr.GetDevServerLogs(pluginID, count)
}
