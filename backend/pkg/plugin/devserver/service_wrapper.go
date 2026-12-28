package devserver

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// ServiceWrapper exposes only frontend-safe methods of devserver.DevServerManager.
// The DevServerManager implements ServiceStartup/ServiceShutdown directly,
// but registering it raw causes service/model shadowing. This wrapper separates
// the service identity from the model type.
type ServiceWrapper struct {
	Mgr *DevServerManager
}

func (s *ServiceWrapper) ServiceStartup(ctx context.Context, options application.ServiceOptions) error {
	return s.Mgr.ServiceStartup(ctx, options)
}
func (s *ServiceWrapper) ServiceShutdown() error {
	return s.Mgr.ServiceShutdown()
}
func (s *ServiceWrapper) RebuildPlugin(pluginID string) error {
	return s.Mgr.RebuildPlugin(pluginID)
}
func (s *ServiceWrapper) GetDevServerState(pluginID string) DevServerState {
	return s.Mgr.GetDevServerState(pluginID)
}
func (s *ServiceWrapper) GetDevServerLogs(pluginID string, count int) []LogEntry {
	return s.Mgr.GetDevServerLogs(pluginID, count)
}
