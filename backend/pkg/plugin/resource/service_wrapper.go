package resource

import (
	"context"
	"maps"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/resourceauthoring"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/omniview/backend/pkg/transportjson"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/wailsapp/wails/v3/pkg/application"
	"go.opentelemetry.io/otel/attribute"
)

// ServiceWrapper binds only admitted resource operations. Native lifecycle and
// graph reference validation are deliberately not frontend methods.
type ServiceWrapper struct {
	Ctrl  Controller
	Realm invocation.ContextScope

	// Mutations cannot use the read-only gateway's fallback window; neither can the private pull of a page's views (viewdata.Service.Pull).
	MutationWindows invocation.AuthenticatedWindows
	// PrepareEnd asks the person about the operations that the end of a connection would cut off, and stops them. An error means that the
	// connection must stay; the returned function follows the end. The bool says whether operations ran, which is when it asked. Nil asks nothing.
	PrepareEnd func(ctx context.Context, pluginID, connectionID, verb, do string) (func(), bool, error)
	// AlsoEnds words what else the end of a connection ends, empty where that is nothing. Nil: nothing is said.
	AlsoEnds func(pluginID, connectionID string) string
	// ConfirmAlsoEnds asks about that where no operation runs. False: the person said no. Nil asks nothing.
	ConfirmAlsoEnds func(ctx context.Context, pluginID, connectionID, verb, do string) (bool, error)
}

func (s *ServiceWrapper) prepareEnd(ctx context.Context, pluginID, connectionID, verb, do string) (func(), bool, error) {
	if s.PrepareEnd == nil {
		return func() {}, false, nil
	}
	return s.PrepareEnd(ctx, pluginID, connectionID, verb, do)
}

func (s *ServiceWrapper) realmContext(ctx context.Context) context.Context {
	if s.Realm == nil {
		return ctx
	}
	return s.Realm.Context(ctx)
}

// h3DecodeFailure records a rejected transport without recording the input.
func (s *ServiceWrapper) h3DecodeFailure(ctx context.Context, name, pluginID string, err error) {
	_, end := h3StartOperation(s.realmContext(ctx), name, attribute.String("plugin_id", pluginID))
	end(&err)
}
func (s *ServiceWrapper) ServiceStartup(ctx context.Context, options application.ServiceOptions) error {
	if service, ok := s.Ctrl.(interface {
		ServiceStartup(context.Context, application.ServiceOptions) error
	}); ok {
		return service.ServiceStartup(ctx, options)
	}
	return nil
}
func (s *ServiceWrapper) ServiceShutdown() error {
	if service, ok := s.Ctrl.(interface{ ServiceShutdown() error }); ok {
		return service.ServiceShutdown()
	}
	return nil
}
func (s *ServiceWrapper) ListPlugins(ctx context.Context) ([]string, error) {
	return s.Ctrl.ListPlugins(s.realmContext(ctx))
}
func (s *ServiceWrapper) HasPlugin(ctx context.Context, pluginID string) (bool, error) {
	return s.Ctrl.HasPlugin(s.realmContext(ctx), pluginID)
}
func (s *ServiceWrapper) Features(ctx context.Context, pluginID string) (resourcev2.FeatureSet, error) {
	return s.Ctrl.Features(s.realmContext(ctx), pluginID)
}
func (s *ServiceWrapper) Catalog(ctx context.Context, pluginID string, request resourcev2.CatalogRequest) (WindowCatalog, error) {
	ctx = s.realmContext(ctx)
	// The window that is answered is told when what it was served of a presentation no longer holds.
	window, _ := ctx.Value(application.WindowKey).(application.Window)
	answer := &catalogAnswer{window: window, writeOnly: nil}
	catalog, err := s.Ctrl.Catalog(context.WithValue(ctx, catalogAnswerKey{}, answer), pluginID, request)
	if err != nil {
		var none WindowCatalog
		return none, err
	}
	return WindowCatalog{Catalog: catalog, WriteOnly: answer.writeOnly}, nil
}

// CatalogType is Catalog with no type but one, for a window that holds the others and was told that this one changed (EventCatalogPresentation). A type that the catalog does not have leaves none.
func (s *ServiceWrapper) CatalogType(ctx context.Context, pluginID string, route resourcev2.AccessRoute, typ string) (WindowCatalog, error) {
	served, err := s.Catalog(ctx, pluginID, resourcev2.CatalogRequest{Route: route, Refresh: false})
	if err != nil {
		return served, err
	}
	served.Catalog = validatedTypeCatalog(served.Catalog, typ)
	maps.DeleteFunc(served.WriteOnly, func(other string, _ resourcecatalog.WriteOnly) bool { return other != typ })
	return served, nil
}
func (s *ServiceWrapper) ResolveTarget(ctx context.Context, pluginID string, request ResolveTargetRequest) (ResolvedTarget, error) {
	return s.Ctrl.ResolveTarget(s.realmContext(ctx), pluginID, request)
}
func (s *ServiceWrapper) ResolveReference(ctx context.Context, pluginID string, request ResolveReferenceRequest) (ResolvedReference, error) {
	return s.Ctrl.ResolveReference(s.realmContext(ctx), pluginID, request)
}
func (s *ServiceWrapper) Get(ctx context.Context, pluginID string, request HostGetRequest) (viewdata.ReadRecord, error) {
	record, err := s.Ctrl.Get(s.realmContext(ctx), pluginID, request)
	if err != nil {
		return viewdata.ReadRecord{}, err
	}
	return viewdata.NewReadRecord(record)
}
func (s *ServiceWrapper) Enumerate(ctx context.Context, pluginID string, request HostEnumerateRequest) (WindowSourcePage, error) {
	return windowPage(s.Ctrl.Enumerate(s.realmContext(ctx), pluginID, request))
}
func (s *ServiceWrapper) NativeQuery(ctx context.Context, pluginID string, encoded string) (WindowSourcePage, error) {
	var request HostNativeQueryRequest
	if err := transportjson.Decode(encoded, &request, pluginID); err != nil {
		s.h3DecodeFailure(ctx, "resource.NativeQuery", pluginID, err)
		return WindowSourcePage{}, err
	}
	return windowPage(s.Ctrl.NativeQuery(s.realmContext(ctx), pluginID, request))
}
func (s *ServiceWrapper) QueryOnce(ctx context.Context, pluginID string, encoded string) (FiniteQueryResult, error) {
	return s.Ctrl.QueryOnce(s.realmContext(ctx), pluginID, encoded)
}
func (s *ServiceWrapper) Mutate(ctx context.Context, pluginID string, encoded string) (resourcev2.Record, error) {
	var request resourcev2.MutationRequest
	if err := transportjson.Decode(encoded, &request, pluginID); err != nil {
		s.h3DecodeFailure(ctx, "resource.Mutate", pluginID, err)
		return resourcev2.Record{}, err
	}
	if s.MutationWindows.WindowRealm == nil {
		return resourcev2.Record{}, apperror.ForResource(resourcev2.NewError("FORBIDDEN", "Resource mutations require an authenticated window."), "")
	}
	ctx, done := actions.FollowCaller(s.MutationWindows.Context(ctx))
	defer done()
	return s.Ctrl.Mutate(ctx, pluginID, request)
}
func (s *ServiceWrapper) AcceptConnectionTarget(ctx context.Context, pluginID, connectionID, moveID string) error {
	return s.Ctrl.AcceptConnectionTarget(s.realmContext(ctx), pluginID, connectionID, moveID)
}
func (s *ServiceWrapper) StartConnection(ctx context.Context, pluginID string, connectionID string) (types.ConnectionStatus, error) {
	return s.startFresh(ctx, pluginID, connectionID)
}

// startFresh starts a connection. A start joins the client that a started connection has, and that one keeps the login it was made with. So where the
// server refuses that login the connection is stopped first. The person is asked about what that ends, once, and a no leaves it all as it is.
func (s *ServiceWrapper) startFresh(ctx context.Context, pluginID string, connectionID string) (types.ConnectionStatus, error) {
	// A connection that is not started says so without asking its server.
	status, err := s.Ctrl.CheckConnection(s.realmContext(ctx), pluginID, connectionID)
	if err == nil && status.Status == types.ConnectionStatusUnauthorized {
		if stopped, stopErr := s.stopToSignIn(ctx, pluginID, connectionID); stopErr != nil || !stopped {
			return status, stopErr
		}
	}
	return s.Ctrl.StartConnection(s.realmContext(ctx), pluginID, connectionID)
}

// stopToSignIn stops a connection, unless the person keeps what that ends.
func (s *ServiceWrapper) stopToSignIn(ctx context.Context, pluginID string, connectionID string) (bool, error) {
	const verb, do = "Sign in again", "sign in"
	if s.ConfirmAlsoEnds != nil {
		if yes, err := s.ConfirmAlsoEnds(ctx, pluginID, connectionID, verb, do); err != nil || !yes {
			return false, err
		}
	}
	release, _, err := s.prepareEnd(ctx, pluginID, connectionID, verb, do)
	if err != nil {
		if apperror.ForResource(err, "").Code == apperror.CodeDeclined {
			err = nil
		}
		return false, err
	}
	defer release()
	_, err = s.Ctrl.StopConnection(s.realmContext(ctx), pluginID, connectionID)
	return err == nil, err
}
func (s *ServiceWrapper) StopConnection(ctx context.Context, pluginID string, connectionID string) (types.Connection, error) {
	release, _, err := s.prepareEnd(ctx, pluginID, connectionID, "Disconnect", "disconnect")
	if err != nil {
		return types.Connection{}, err
	}
	defer release()
	return s.Ctrl.StopConnection(s.realmContext(ctx), pluginID, connectionID)
}

// StopConnectionInUse stops the connection if operations run on it: the host asks about them, and that is the only question. False: none
// ran, nothing was asked and nothing was done, so the window asks its own question before it calls StopConnection.
func (s *ServiceWrapper) StopConnectionInUse(ctx context.Context, pluginID string, connectionID string) (bool, error) {
	release, ran, err := s.prepareEnd(ctx, pluginID, connectionID, "Disconnect", "disconnect")
	if err != nil {
		return false, err
	}
	defer release()
	if !ran {
		return false, nil
	}
	_, err = s.Ctrl.StopConnection(s.realmContext(ctx), pluginID, connectionID)
	return err == nil, err
}
func (s *ServiceWrapper) CheckConnection(ctx context.Context, pluginID string, connectionID string) (types.ConnectionStatus, error) {
	return s.Ctrl.CheckConnection(s.realmContext(ctx), pluginID, connectionID)
}
func (s *ServiceWrapper) LoadConnections(ctx context.Context, pluginID string) ([]types.Connection, error) {
	return s.Ctrl.LoadConnections(s.realmContext(ctx), pluginID)
}
func (s *ServiceWrapper) ListConnections(ctx context.Context, pluginID string) ([]types.Connection, error) {
	return s.Ctrl.ListConnections(s.realmContext(ctx), pluginID)
}
func (s *ServiceWrapper) ListAllConnections(ctx context.Context) (map[string][]types.Connection, error) {
	return s.Ctrl.ListAllConnections(s.realmContext(ctx))
}
func (s *ServiceWrapper) GetAllConnectionStates(ctx context.Context) (map[string][]ConnectionState, error) {
	return s.Ctrl.GetAllConnectionStates(s.realmContext(ctx))
}
func (s *ServiceWrapper) GetConnection(ctx context.Context, pluginID string, connectionID string) (types.Connection, error) {
	return s.Ctrl.GetDisplayedConnection(s.realmContext(ctx), pluginID, connectionID)
}
func (s *ServiceWrapper) GetConnectionMetadata(ctx context.Context, pluginID, connectionID string) (HostConnectionMetadata, error) {
	return s.Ctrl.GetConnectionMetadata(s.realmContext(ctx), pluginID, connectionID)
}
func (s *ServiceWrapper) RefreshConnectionMetadata(ctx context.Context, pluginID, connectionID string) (HostConnectionMetadata, error) {
	return s.Ctrl.RefreshConnectionMetadata(s.realmContext(ctx), pluginID, connectionID)
}
func (s *ServiceWrapper) ScopeValues(ctx context.Context, pluginID string, route resourcev2.AccessRoute, dimension string) ([]string, error) {
	return s.Ctrl.ScopeValues(s.realmContext(ctx), pluginID, route, dimension)
}
func (s *ServiceWrapper) WatchScopeValues(ctx context.Context, pluginID string, route resourcev2.AccessRoute, dimension string) (string, error) {
	return s.Ctrl.WatchScopeValues(s.realmContext(ctx), pluginID, route, dimension)
}
func (s *ServiceWrapper) CloseScopeValuesWatch(ctx context.Context, pluginID string, watchID string) error {
	return s.Ctrl.CloseScopeValuesWatch(s.realmContext(ctx), pluginID, watchID)
}
func (s *ServiceWrapper) SaveConnectionProfile(ctx context.Context, pluginID string, encoded string, credentials *ConnectionProfileCredentials) (ConnectionProfileResult, error) {
	var connection types.Connection
	if err := transportjson.Decode(encoded, &connection, pluginID); err != nil {
		s.h3DecodeFailure(ctx, "resource.SaveConnectionProfile", pluginID, err)
		return ConnectionProfileResult{}, err
	}
	return s.Ctrl.SaveConnectionProfile(s.realmContext(ctx), pluginID, connection, credentials)
}
func (s *ServiceWrapper) ListConnectionProfiles(ctx context.Context, pluginID string) ([]ConnectionProfile, error) {
	return s.Ctrl.ListConnectionProfiles(s.realmContext(ctx), pluginID)
}
func (s *ServiceWrapper) ImportConnectionProfile(ctx context.Context, pluginID string, connectionID string) (ConnectionProfileResult, error) {
	return s.Ctrl.ImportConnectionProfile(s.realmContext(ctx), pluginID, connectionID)
}
func (s *ServiceWrapper) ResetConnectionProfile(ctx context.Context, pluginID string, connectionID string) (ConnectionProfileResult, error) {
	return s.Ctrl.ResetConnectionProfile(s.realmContext(ctx), pluginID, connectionID)
}
func (s *ServiceWrapper) RemoveConnection(ctx context.Context, pluginID string, connectionID string) error {
	release, _, err := s.prepareEnd(ctx, pluginID, connectionID, "Remove connection", "remove")
	if err != nil {
		return err
	}
	defer release()
	return s.Ctrl.RemoveConnection(s.realmContext(ctx), pluginID, connectionID)
}

// RemoveConnectionInUse is RemoveConnection as StopConnectionInUse is StopConnection.
func (s *ServiceWrapper) RemoveConnectionInUse(ctx context.Context, pluginID string, connectionID string) (bool, error) {
	release, ran, err := s.prepareEnd(ctx, pluginID, connectionID, "Remove connection", "remove")
	if err != nil {
		return false, err
	}
	defer release()
	if !ran {
		return false, nil
	}
	err = s.Ctrl.RemoveConnection(s.realmContext(ctx), pluginID, connectionID)
	return err == nil, err
}
func (s *ServiceWrapper) RenameConnection(ctx context.Context, pluginID string, connectionID string, name string) error {
	return s.Ctrl.RenameConnection(s.realmContext(ctx), pluginID, connectionID, name)
}
func (s *ServiceWrapper) GetSourceStates(ctx context.Context, pluginID string, route resourcev2.AccessRoute) (HostSourceStates, error) {
	return s.Ctrl.GetSourceStates(s.realmContext(ctx), pluginID, route)
}
func (s *ServiceWrapper) RetryConnectionSources(ctx context.Context, pluginID string, route resourcev2.AccessRoute) error {
	return s.Ctrl.RetryConnectionSources(s.realmContext(ctx), pluginID, route)
}
func (s *ServiceWrapper) GetResourceGroups(ctx context.Context, pluginID string, route resourcev2.AccessRoute) ([]resourcev2.ResourceGroup, error) {
	return s.Ctrl.GetResourceGroups(s.realmContext(ctx), pluginID, route)
}
func (s *ServiceWrapper) GetResourceDefinition(ctx context.Context, pluginID string, route resourcev2.AccessRoute, resourceType string) (resourcev2.ResourceDefinition, error) {
	return s.Ctrl.GetResourceDefinition(s.realmContext(ctx), pluginID, route, resourceType)
}
func (s *ServiceWrapper) GetSchemaFields(ctx context.Context, pluginID string, request SchemaFieldsRequest) (SchemaFieldsResult, error) {
	return s.Ctrl.GetSchemaFields(s.realmContext(ctx), pluginID, request)
}

// CompletePredicate is the authoring transport: one cancellable request per call,
// admitted, bounded and identity-checked by the host (omniview.authoring.v1).
func (s *ServiceWrapper) CompletePredicate(ctx context.Context, pluginID string, request resourceauthoring.CompletionRequest) (resourceauthoring.CompletionResponse, error) {
	return s.Ctrl.CompletePredicate(s.realmContext(ctx), pluginID, request)
}
func (s *ServiceWrapper) ResolveEditorSchema(ctx context.Context, pluginID string, request resourcev2.SchemaRequest) (EditorSchemaResult, error) {
	return s.Ctrl.ResolveEditorSchema(s.realmContext(ctx), pluginID, request)
}
func (s *ServiceWrapper) ResolveTargetEditorSchema(ctx context.Context, pluginID string, request TargetEditorSchemaRequest) (TargetEditorSchemaResult, error) {
	return s.Ctrl.ResolveTargetEditorSchema(s.realmContext(ctx), pluginID, request)
}
func (s *ServiceWrapper) ResolveSchema(ctx context.Context, pluginID string, request resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
	return s.Ctrl.ResolveSchema(s.realmContext(ctx), pluginID, request)
}
func (s *ServiceWrapper) GetSchemaDocument(ctx context.Context, pluginID string, request resourcev2.SchemaDocumentRequest) (resourcev2.SchemaDocument, error) {
	return s.Ctrl.GetSchemaDocument(s.realmContext(ctx), pluginID, request)
}
func (s *ServiceWrapper) GetRelationships(ctx context.Context, pluginID string, route resourcev2.AccessRoute, resourceType string) ([]resourcev2.RelationshipDescriptor, error) {
	return s.Ctrl.GetRelationships(s.realmContext(ctx), pluginID, route, resourceType)
}
func (s *ServiceWrapper) GetHealth(ctx context.Context, pluginID string, encoded string) (*resourcev2.ResourceHealth, error) {
	var args struct {
		Request resourcev2.GetRequest `json:"request"`
		Body    resourcev2.Value      `json:"body"`
	}
	if err := transportjson.Decode(encoded, &args, pluginID); err != nil {
		s.h3DecodeFailure(ctx, "resource.GetHealth", pluginID, err)
		return nil, err
	}
	return s.Ctrl.GetHealth(s.realmContext(ctx), pluginID, args.Request, args.Body)
}

// ConcealedValues takes {route, type, body} in the text that keeps the kinds of the body's values.
func (s *ServiceWrapper) ConcealedValues(ctx context.Context, pluginID string, encoded string) (Concealed, error) {
	var args struct {
		Route resourcev2.AccessRoute `json:"route"`
		Type  string                 `json:"type"`
		Body  resourcev2.Value       `json:"body"`
	}
	if err := transportjson.Decode(encoded, &args, pluginID); err != nil {
		s.h3DecodeFailure(ctx, "resource.ConcealedValues", pluginID, err)
		return Concealed{}, err
	}
	return s.Ctrl.ConcealedValues(s.realmContext(ctx), pluginID, args.Route, args.Type, args.Body)
}
func (s *ServiceWrapper) GetResourceEvents(ctx context.Context, pluginID string, request resourcev2.GetRequest, limit uint32) ([]resourcev2.ResourceEvent, error) {
	return s.Ctrl.GetResourceEvents(s.realmContext(ctx), pluginID, request, limit)
}
