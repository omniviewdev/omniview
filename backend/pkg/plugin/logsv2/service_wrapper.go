package logsv2

import (
	"context"
	"errors"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/transportjson"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
)

// ServiceWrapper is the Wails service of the controller: an explicit delegation wrapper around Controller. A request that carries structure is a string of JSON that the host decodes strictly; an answer is a
// value. The package comment is the contract of every call.
// Excluded: OnPluginInit, OnPluginStart, OnPluginStop, OnPluginShutdown, OnPluginDestroy.
type ServiceWrapper struct {
	Ctrl Controller
	// Realm issues the windows the host serves and tells when one is gone, which ends the sessions it made.
	Realm *invocation.WindowRealm
	// retireOnce subscribes the wrapper to the realm's signal that a window is gone, before the first session of a window is made.
	retireOnce sync.Once
}

func (s *ServiceWrapper) ServiceStartup(ctx context.Context, options application.ServiceOptions) error {
	if s.Ctrl == nil {
		return errors.New("logsv2: ServiceWrapper.Ctrl is nil")
	}
	return s.Ctrl.ServiceStartup(ctx, options)
}

func (s *ServiceWrapper) ServiceShutdown() error {
	return s.Ctrl.ServiceShutdown()
}

// realm is the context of a call as the window that made it: the realm the host issued it.
func (s *ServiceWrapper) realm(ctx context.Context) context.Context {
	if s.Realm != nil {
		return s.Realm.Context(ctx)
	}
	return ctx
}

// decode reads a request of JSON text into out. A request the host cannot read is recorded as the operation that failed, and the error says INVALID_REQUEST.
func decode(ctx context.Context, operation, encoded string, out any, routing ...string) error {
	err := transportjson.Decode(encoded, out, routing...)
	if err != nil {
		_, end := startOp(ctx, operation)
		end(&err)
	}
	return err
}

// GetSupportedResources lists what a plugin supports logs for. A plugin that serves no log contract v2 supports nothing.
func (s *ServiceWrapper) GetSupportedResources(pluginID string) []Resource {
	return resourcesOf(s.Ctrl.GetSupportedResources(pluginID))
}

func (s *ServiceWrapper) HasPlugin(pluginID string) bool { return s.Ctrl.HasPlugin(pluginID) }

func (s *ServiceWrapper) ListPlugins() ([]string, error) { return s.Ctrl.ListPlugins() }

// CreateSession opens a session for the window that calls. The request is a string of JSON.
func (s *ServiceWrapper) CreateSession(ctx context.Context, plugin, connectionID, encoded string) (*Session, error) {
	var request createRequest
	if err := decode(ctx, "logs.v2.CreateSession", encoded, &request, plugin, connectionID); err != nil {
		return nil, err
	}
	window, ctx, err := s.admitWindow(ctx)
	if err != nil {
		return nil, err
	}
	session, err := s.Ctrl.CreateSession(ctx, plugin, connectionID, request.options())
	if err != nil {
		return nil, err
	}
	// The realm may have retired the window after it admitted it and before the session was indexed: the retirement found no session to close, and nothing would ever close this one.
	if _, err = s.Realm.AdmitWindow(window); err != nil {
		_ = s.Ctrl.CloseSession(ctx, plugin, connectionID, session.ID)
		return nil, windowRefusal(err)
	}
	return sessionOf(session, plugin, connectionID), nil
}

// admitWindow is the window that calls, admitted by the realm, and the context of the call as that window. A call that no window made, and a window the realm has no slot for or has retired, make no session.
func (s *ServiceWrapper) admitWindow(ctx context.Context) (application.Window, context.Context, error) {
	window, ok := ctx.Value(application.WindowKey).(application.Window)
	if !ok || window == nil || s.Realm == nil {
		return nil, ctx, noWindowError()
	}
	// The wrapper hears of the retirement of a window from before the first session of one is made, so that no session outlives its window.
	s.retireOnce.Do(func() {
		s.Realm.OnRetire(s.Ctrl.RetireWindow)
		s.Realm.OnPageEnd(func(window invocation.WindowIdentity, _ *invocation.Scope) { s.Ctrl.EndPage(window) })
	})
	scope, err := s.Realm.AdmitWindow(window)
	if err != nil {
		return nil, ctx, windowRefusal(err)
	}
	return window, scope.Context(ctx), nil
}

// windowRefusal is the error of a window that cannot make a session: the realm's own for a window it has no slot for, and cancelled for one that is gone.
func windowRefusal(err error) error {
	if errors.Is(err, invocation.ErrWindowLimit) {
		return err
	}
	return resourcev2.NewError("CANCELLED", "Log window is unavailable.")
}

// UpdateSelection replaces the selection of a session, and its limit unless it is zero.
func (s *ServiceWrapper) UpdateSelection(ctx context.Context, plugin, connectionID, sessionID, encoded string) (*SelectionResult, error) {
	var request updateSelectionRequest
	if err := decode(ctx, "logs.v2.UpdateSelection", encoded, &request, plugin, connectionID, sessionID); err != nil {
		return nil, err
	}
	result, err := s.Ctrl.UpdateSelection(s.realm(ctx), plugin, connectionID, sessionID, request.Selection.selection(), request.Limit)
	if err != nil {
		return nil, err
	}
	return &SelectionResult{Revision: result.Revision, Limit: result.Limit}, nil
}

// ListSources pages the catalog of a session.
func (s *ServiceWrapper) ListSources(ctx context.Context, plugin, connectionID, sessionID, encoded string) (*SourcePage, error) {
	var request listSourcesRequest
	if err := decode(ctx, "logs.v2.ListSources", encoded, &request, plugin, connectionID, sessionID); err != nil {
		return nil, err
	}
	req, err := request.request()
	if err != nil {
		return nil, err
	}
	page, err := s.Ctrl.ListSources(s.realm(ctx), plugin, connectionID, sessionID, req)
	if err != nil {
		return nil, err
	}
	return sourcePageOf(page), nil
}

// ListFacetValues pages the values of one dimension of a session's catalog.
func (s *ServiceWrapper) ListFacetValues(ctx context.Context, plugin, connectionID, sessionID, encoded string) (*FacetValuePage, error) {
	var request facetValuesRequest
	if err := decode(ctx, "logs.v2.ListFacetValues", encoded, &request, plugin, connectionID, sessionID); err != nil {
		return nil, err
	}
	page, err := s.Ctrl.ListFacetValues(s.realm(ctx), plugin, connectionID, sessionID,
		sdklogs.FacetValuesRequest{Key: request.Key, Text: request.Text, Cursor: request.Cursor, Limit: request.Limit})
	if err != nil {
		return nil, err
	}
	return &FacetValuePage{Values: facetValuesOf(page.Values), Next: page.Next}, nil
}

// GetSession returns a snapshot of a session.
func (s *ServiceWrapper) GetSession(ctx context.Context, plugin, connectionID, sessionID string) (*Session, error) {
	session, err := s.Ctrl.GetSession(s.realm(ctx), plugin, connectionID, sessionID)
	if err != nil {
		return nil, err
	}
	return sessionOf(session, plugin, connectionID), nil
}

// ListSessions returns the snapshots of the sessions of the caller's plugin and connection, without their sources.
func (s *ServiceWrapper) ListSessions(ctx context.Context, plugin, connectionID string) ([]*Session, error) {
	sessions, err := s.Ctrl.ListSessions(s.realm(ctx), plugin, connectionID)
	if err != nil {
		return nil, err
	}
	out := make([]*Session, 0, len(sessions))
	for _, session := range sessions {
		out = append(out, sessionOf(session, plugin, connectionID))
	}
	return out, nil
}

// CloseSession ends a session and forgets it.
func (s *ServiceWrapper) CloseSession(ctx context.Context, plugin, connectionID, sessionID string) error {
	return s.Ctrl.CloseSession(s.realm(ctx), plugin, connectionID, sessionID)
}

// AckLines tells the host that the window has taken in the payloads of lines of a session up to seq, the highest it has seen: the host bounds what it sends for a window that does not acknowledge. A session that is
// not the caller's is no error.
func (s *ServiceWrapper) AckLines(ctx context.Context, plugin, connectionID, sessionID string, seq uint64) {
	s.Ctrl.AckLines(ctx, plugin, connectionID, sessionID, seq)
}
