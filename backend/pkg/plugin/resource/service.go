package resource

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/resourceauthoring"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// ConnectionReader is the native connection lookup required by resource utilities.
type ConnectionReader interface {
	GetConnection(ctx context.Context, pluginID string, connectionID string) (types.Connection, error)
}

// Service is the typed native resource boundary. Wails uses explicit transport
// adapters; only host envelopes add row membership.
type Service interface {
	ListPlugins(ctx context.Context) ([]string, error)
	HasPlugin(ctx context.Context, pluginID string) (bool, error)
	Features(ctx context.Context, pluginID string) (resourcev2.FeatureSet, error)
	Catalog(ctx context.Context, pluginID string, request resourcev2.CatalogRequest) (resourcev2.Catalog, error)
	ResolveTarget(ctx context.Context, pluginID string, request ResolveTargetRequest) (ResolvedTarget, error)
	ResolveReference(ctx context.Context, pluginID string, request ResolveReferenceRequest) (ResolvedReference, error)
	ConcealedValues(ctx context.Context, pluginID string, route resourcev2.AccessRoute, typ string, body resourcev2.Value) (Concealed, error)
	Get(ctx context.Context, pluginID string, request HostGetRequest) (viewdata.HostRecord, error)
	Enumerate(ctx context.Context, pluginID string, request HostEnumerateRequest) (HostSourcePage, error)
	NativeQuery(ctx context.Context, pluginID string, request HostNativeQueryRequest) (HostSourcePage, error)
	QueryOnce(ctx context.Context, pluginID string, encoded string) (FiniteQueryResult, error)
	Mutate(ctx context.Context, pluginID string, request resourcev2.MutationRequest) (resourcev2.Record, error)
	Action(ctx context.Context, pluginID string, request resourcev2.ActionRequest) (resourcev2.Value, error)
	// CheckProviderAccess asks the plugin, before a caller asks a person or records a run, whether the person's own
	// credential allows the exact pinned action, when the action declares the provider arm. A denial is FORBIDDEN.
	CheckProviderAccess(ctx context.Context, pluginID string, request resourcev2.ActionRequest) error

	StartConnection(ctx context.Context, pluginID string, connectionID string) (types.ConnectionStatus, error)
	// AcceptConnectionTarget is a person's answer to the notice that a connection reaches another system: the move it named, and no other.
	AcceptConnectionTarget(ctx context.Context, pluginID, connectionID, moveID string) error
	StopConnection(ctx context.Context, pluginID string, connectionID string) (types.Connection, error)
	// HoldConnection keeps every start of the connection from being made until ReleaseConnection (connection_life_held.go). It answers the
	// function that takes this hold back.
	HoldConnection(pluginID, connectionID string) func()
	ReleaseConnection(pluginID, connectionID string)
	CheckConnection(ctx context.Context, pluginID string, connectionID string) (types.ConnectionStatus, error)
	LoadConnections(ctx context.Context, pluginID string) ([]types.Connection, error)
	ListConnections(ctx context.Context, pluginID string) ([]types.Connection, error)
	ListAllConnections(ctx context.Context) (map[string][]types.Connection, error)
	// ListConnectionIdentities is what the agent policy decides connections by. It is never a page's: no wrapper exposes it.
	ListConnectionIdentities(ctx context.Context) (map[string][]ConnectionIdentity, error)
	GetAllConnectionStates(ctx context.Context) (map[string][]ConnectionState, error)
	GetConnection(ctx context.Context, pluginID string, connectionID string) (types.Connection, error)
	GetConnectionMetadata(ctx context.Context, pluginID, connectionID string) (HostConnectionMetadata, error)
	RefreshConnectionMetadata(ctx context.Context, pluginID, connectionID string) (HostConnectionMetadata, error)
	ScopeValues(ctx context.Context, pluginID string, route resourcev2.AccessRoute, dimension string) ([]string, error)
	// WatchScopeValues asks to be told when the values of a scope dimension of a connection change: the host sends EventScopeValuesChanged, with no values, and the window reads ScopeValues again. It answers the id of the
	// window's interest, which CloseScopeValuesWatch ends; the window's own end (its realm scope retiring) ends it too. UNSUPPORTED when the plugin states no watch, or does not declare the dimension on the route.
	WatchScopeValues(ctx context.Context, pluginID string, route resourcev2.AccessRoute, dimension string) (string, error)
	CloseScopeValuesWatch(ctx context.Context, pluginID string, watchID string) error
	SaveConnectionProfile(ctx context.Context, pluginID string, connection types.Connection, credentials *ConnectionProfileCredentials) (ConnectionProfileResult, error)
	ListConnectionProfiles(ctx context.Context, pluginID string) ([]ConnectionProfile, error)
	ImportConnectionProfile(ctx context.Context, pluginID string, connectionID string) (ConnectionProfileResult, error)
	ResetConnectionProfile(ctx context.Context, pluginID string, connectionID string) (ConnectionProfileResult, error)
	RemoveConnection(ctx context.Context, pluginID string, connectionID string) error
	// RenameConnection gives a connection the name a person typed, or the source's own name back when name is empty. The name is kept by
	// the host and told to windows only (connection_book_names.go).
	RenameConnection(ctx context.Context, pluginID string, connectionID string, name string) error

	GetSourceStates(ctx context.Context, pluginID string, route resourcev2.AccessRoute) (HostSourceStates, error)
	RetryConnectionSources(ctx context.Context, pluginID string, route resourcev2.AccessRoute) error

	GetResourceGroups(ctx context.Context, pluginID string, route resourcev2.AccessRoute) ([]resourcev2.ResourceGroup, error)
	GetResourceDefinition(ctx context.Context, pluginID string, route resourcev2.AccessRoute, resourceType string) (resourcev2.ResourceDefinition, error)
	GetSchemaFields(ctx context.Context, pluginID string, request SchemaFieldsRequest) (SchemaFieldsResult, error)
	CompletePredicate(ctx context.Context, pluginID string, request resourceauthoring.CompletionRequest) (resourceauthoring.CompletionResponse, error)
	ResolveEditorSchema(ctx context.Context, pluginID string, request resourcev2.SchemaRequest) (EditorSchemaResult, error)
	ResolveTargetEditorSchema(ctx context.Context, pluginID string, request TargetEditorSchemaRequest) (TargetEditorSchemaResult, error)
	ResolveSchema(ctx context.Context, pluginID string, request resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error)
	GetSchemaDocument(ctx context.Context, pluginID string, request resourcev2.SchemaDocumentRequest) (resourcev2.SchemaDocument, error)
	GetRelationships(ctx context.Context, pluginID string, route resourcev2.AccessRoute, resourceType string) ([]resourcev2.RelationshipDescriptor, error)
	GetHealth(ctx context.Context, pluginID string, request resourcev2.GetRequest, body resourcev2.Value) (*resourcev2.ResourceHealth, error)
	GetResourceEvents(ctx context.Context, pluginID string, request resourcev2.GetRequest, limit uint32) ([]resourcev2.ResourceEvent, error)
	GetActions(ctx context.Context, pluginID string, route resourcev2.AccessRoute, resourceType string) ([]sdkaction.Descriptor, error)
	GetBorrowedActions(ctx context.Context, pluginID, owner string, route resourcev2.AccessRoute) ([]sdkaction.Descriptor, error)
	RunBulk(ctx context.Context, pluginID string, request actions.BulkRequest) (sdkactivity.Record, error)
	RetryAction(ctx context.Context, pluginID string, request actions.RetryRequest) (sdkactivity.Record, error)
	RunDeleteBatch(ctx context.Context, pluginID string, request actions.DeleteBatchRequest) (actions.DeleteBatchResult, error)
	RunApply(ctx context.Context, pluginID string, request actions.ApplyRequest) (sdkactivity.Record, error)
	WithdrawDelete(ctx context.Context, pluginID, token string) (bool, error)
	RunCreate(ctx context.Context, pluginID string, request actions.CreateRequest) (actions.CreateAnswer, error)
	WithdrawCreate(ctx context.Context, pluginID, press, call string) (bool, error)
	PageRuns(ctx context.Context, pluginID string, query actions.PageRunsQuery) ([]actions.PageRun, error)
	DoRun(ctx context.Context, pluginID, run, do string) (actions.PageRun, error)
	DismissRun(ctx context.Context, pluginID, id string) error
	WithdrawPageApply(ctx context.Context, pluginID string, request actions.ApplyRequest, nonce string) (bool, error)
	ConfirmExtensionCommand(ctx context.Context, windows invocation.AuthenticatedWindows, resolver actions.CommandResolver, pluginID string, request actions.CommandRequest) (bool, error)
	Preview(ctx context.Context, pluginID string, request resourcev2.ActionRequest) (sdkaction.Preview, actions.ActionObservation, error)
	PreviewApply(ctx context.Context, pluginID string, request resourcev2.ActionRequest) (actions.ApplyPreview, error)
	Access(ctx context.Context, target actions.Target, actionIDs []string) ([]resourcev2.ActionAccess, actions.ActionObservation, error)
	RunPageAction(ctx context.Context, pluginID string, request resourcev2.ActionRequest) (resourcev2.Value, string, error)
	StreamAction(ctx context.Context, pluginID string, request resourcev2.ActionRequest) (string, error)
	AttachStreamAction(ctx context.Context, handleID string) (actions.ActionSnapshot, error)
	CancelStreamAction(ctx context.Context, handleID string) error
}
