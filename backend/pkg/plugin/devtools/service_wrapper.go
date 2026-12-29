package devtools

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/devserver"
)

// watchedEvents are the host's events after which a development plugin may
// read differently: its dev server or its problems changed, or the plugin
// manager loaded, stopped, linked or unlinked a plugin.
func watchedEvents() []string {
	return []string{
		devserver.EventDevServerStatus,
		devserver.EventDevServerProblems,
		plugin.EventStateChange,
		plugin.EventUnloaded,
		plugin.EventInventoryChanged,
		plugin.EventDevInstallComplete,
		plugin.EventDevInstallError,
		plugin.EventInitComplete,
	}
}

// ServiceWrapper is the window's binding to the development plugins: what it asks for, a person pressed. The relay's tools call the Service. It is
// the host's own: the runtime package shared with plugins does not export it.
type ServiceWrapper struct {
	Service *Service
	offs    []func()
}

// ServiceStartup follows the host's events for the life of the application.
func (w *ServiceWrapper) ServiceStartup(context.Context, application.ServiceOptions) error {
	app := application.Get()
	for _, name := range watchedEvents() {
		w.offs = append(w.offs, app.Event.On(name, func(*application.CustomEvent) { w.Service.Changed() }))
	}
	return nil
}

// ServiceShutdown stops following them.
func (w *ServiceWrapper) ServiceShutdown() error {
	for _, off := range w.offs {
		off()
	}
	w.offs = nil
	w.Service.Close()
	return nil
}

// List returns every development plugin.
func (w *ServiceWrapper) List() Snapshot { return w.Service.List() }

// Start starts a development plugin that is stopped or whose start failed, and waits until it is ready.
func (w *ServiceWrapper) Start(ctx context.Context, id string) (Plugin, error) {
	return w.Service.Start(ctx, id)
}

// Stop stops a development plugin and keeps it linked.
func (w *ServiceWrapper) Stop(ctx context.Context, id string) (Plugin, error) {
	return w.Service.Stop(invocation.ByPerson(ctx), id)
}

// Restart stops a development plugin and starts it again.
func (w *ServiceWrapper) Restart(ctx context.Context, id string) (Plugin, error) {
	return w.Service.Restart(invocation.ByPerson(ctx), id)
}

// Rebuild builds a development plugin's backend again and reloads it.
func (w *ServiceWrapper) Rebuild(ctx context.Context, id string) (Plugin, error) {
	return w.Service.Rebuild(invocation.ByPerson(ctx), id)
}

// Reload loads a development plugin again from what is built.
func (w *ServiceWrapper) Reload(ctx context.Context, id string) (Plugin, error) {
	return w.Service.Reload(invocation.ByPerson(ctx), id)
}

// Logs returns at most limit lines of a plugin's development output written
// after the line numbered after.
func (w *ServiceWrapper) Logs(id string, after uint64, limit int) (LogPage, error) {
	return w.Service.Logs(id, after, limit)
}

// Tail returns the last limit lines of a plugin's development output.
func (w *ServiceWrapper) Tail(id string, limit int) (LogPage, error) {
	return w.Service.Tail(id, limit)
}
