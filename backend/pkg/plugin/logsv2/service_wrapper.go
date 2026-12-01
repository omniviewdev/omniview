package logsv2

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// ServiceWrapper is the Wails service of the controller: JSON in, values out.
type ServiceWrapper struct {
	Ctrl  Controller
	Realm invocation.ContextScope
}

// Session is a session as the window receives it.
type Session struct {
	ID           string `json:"id"`
	PluginID     string `json:"plugin_id"`
	ConnectionID string `json:"connection_id"`
}

// Resource is what a plugin supports for one resource kind.
type Resource struct{}

// SelectionResult is what UpdateSelection applied.
type SelectionResult struct{}

// SourcePage is a page of a session's catalog.
type SourcePage struct{}

// FacetValuePage is a page of the values of one dimension.
type FacetValuePage struct{}

func (s *ServiceWrapper) ServiceStartup(ctx context.Context, options application.ServiceOptions) error {
	return errNotImplemented
}

func (s *ServiceWrapper) ServiceShutdown() error { return errNotImplemented }

func (s *ServiceWrapper) GetSupportedResources(string) []Resource { return nil }

func (s *ServiceWrapper) HasPlugin(string) bool { return false }

func (s *ServiceWrapper) ListPlugins() ([]string, error) { return nil, errNotImplemented }

func (s *ServiceWrapper) CreateSession(context.Context, string, string, string) (*Session, error) {
	return nil, errNotImplemented
}

func (s *ServiceWrapper) UpdateSelection(context.Context, string, string, string, string) (*SelectionResult, error) {
	return nil, errNotImplemented
}

func (s *ServiceWrapper) ListSources(context.Context, string, string, string, string) (*SourcePage, error) {
	return nil, errNotImplemented
}

func (s *ServiceWrapper) ListFacetValues(context.Context, string, string, string, string) (*FacetValuePage, error) {
	return nil, errNotImplemented
}

func (s *ServiceWrapper) GetSession(context.Context, string, string, string) (*Session, error) {
	return nil, errNotImplemented
}

func (s *ServiceWrapper) ListSessions(context.Context, string, string) ([]*Session, error) {
	return nil, errNotImplemented
}

func (s *ServiceWrapper) CloseSession(context.Context, string, string, string) error {
	return errNotImplemented
}
