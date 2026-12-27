package networker

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/transportjson"
	"github.com/wailsapp/wails/v3/pkg/application"
	"go.opentelemetry.io/otel/attribute"

	networkersdk "github.com/omniviewdev/plugin-sdk/pkg/v1/networker"
)

// ServiceWrapper is an explicit delegation wrapper around networker.Controller.
// Excluded: OnPluginInit, OnPluginStart, OnPluginStop, OnPluginShutdown,
//
//	OnPluginDestroy
type ServiceWrapper struct {
	Ctrl  Controller
	Realm invocation.ContextScope
}

func (s *ServiceWrapper) realmContext(ctx context.Context) context.Context {
	if s.Realm == nil {
		return ctx
	}
	return s.Realm.Context(ctx)
}

func (s *ServiceWrapper) ServiceStartup(ctx context.Context, options application.ServiceOptions) error {
	if ss, ok := s.Ctrl.(interface {
		ServiceStartup(context.Context, application.ServiceOptions) error
	}); ok {
		return ss.ServiceStartup(ctx, options)
	}
	return nil
}
func (s *ServiceWrapper) ServiceShutdown() error {
	if ss, ok := s.Ctrl.(interface{ ServiceShutdown() error }); ok {
		return ss.ServiceShutdown()
	}
	return nil
}
func (s *ServiceWrapper) GetSupportedPortForwardTargets(pluginID string) ([]string, error) {
	return s.Ctrl.GetSupportedPortForwardTargets(pluginID)
}
func (s *ServiceWrapper) GetPortForwardSession(sessionID string) (*networkersdk.PortForwardSession, error) {
	return s.Ctrl.GetPortForwardSession(sessionID)
}
func (s *ServiceWrapper) ListPortForwardSessions(
	pluginID, connectionID string,
) ([]*networkersdk.PortForwardSession, error) {
	return s.Ctrl.ListPortForwardSessions(pluginID, connectionID)
}
func (s *ServiceWrapper) ListAllPortForwardSessions() ([]*networkersdk.PortForwardSession, error) {
	return s.Ctrl.ListAllPortForwardSessions()
}
func (s *ServiceWrapper) RunningPortForwardSessions() ([]*networkersdk.PortForwardSession, error) {
	return s.Ctrl.RunningPortForwardSessions()
}
func (s *ServiceWrapper) FindPortForwardSessions(
	pluginID, connectionID string,
	request networkersdk.FindPortForwardSessionRequest,
) ([]*networkersdk.PortForwardSession, error) {
	return s.Ctrl.FindPortForwardSessions(pluginID, connectionID, request)
}
func (s *ServiceWrapper) StartResourcePortForwardingSession(
	ctx context.Context,
	pluginID, connectionID string,
	encoded string,
) (*networkersdk.PortForwardSession, error) {
	var opts networkersdk.PortForwardSessionOptions
	if err := transportjson.Decode(encoded, &opts, pluginID, connectionID); err != nil {
		_, span := tracer.Start(ctx, "networker.StartResourcePortForwardingSession")
		span.SetAttributes(attribute.String("plugin_id", pluginID), telemetryutil.ConnectionID(connectionID))
		finishNetworkerOp(span, &err)
		span.End()
		return nil, err
	}
	return s.Ctrl.StartResourcePortForwardingSession(s.realmContext(ctx), pluginID, connectionID, opts)
}

// ClosePortForwardSession closes a forward: the one of the id that was created at created (Unix milliseconds), so that a caller that is late never closes a later forward
// that was given the id again. That is refused as a forward the host does not have. 0 is any of the id.
func (s *ServiceWrapper) ClosePortForwardSession(sessionID string, created int64) (*networkersdk.PortForwardSession, error) {
	return s.Ctrl.ClosePortForwardSession(sessionID, created)
}

// RestartPortForwardSession starts a forward that ended again, on the port it had, and takes the ended one off the list. created is as for ClosePortForwardSession.
func (s *ServiceWrapper) RestartPortForwardSession(ctx context.Context, sessionID string, created int64) (*networkersdk.PortForwardSession, error) {
	return s.Ctrl.RestartPortForwardSession(s.realmContext(ctx), sessionID, created)
}
func (s *ServiceWrapper) ListPlugins() ([]string, error) {
	return s.Ctrl.ListPlugins()
}
func (s *ServiceWrapper) HasPlugin(pluginID string) bool {
	return s.Ctrl.HasPlugin(pluginID)
}
