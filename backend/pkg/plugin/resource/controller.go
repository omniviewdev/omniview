package resource

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"golang.org/x/sync/singleflight"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/leftopen"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/telemetry"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

const PluginName = "resource"

// Event constants for resource controller events.
const (
	EventConnectionStatus = "connection/status"
	// EventConnectionHeld says that a person's disconnect holds a connection, or that the disconnect failed (connection_held.go).
	EventConnectionHeld = "connection/held"
	EventSourceState    = "source/STATE"
	// EventScopeValuesChanged says that the values of a scope dimension of a connection changed, so a window that shows them reads again (ScopeValuesChangedPayload).
	EventScopeValuesChanged = "resource/scope-values/changed"
	// EventEstateInventoryChanged says that the index of names a window searches changed: a listing of its estate landed, or the entries of a connection went. It carries nothing, and a
	// window that shows results searches again (estate_inventory_notice.go).
	EventEstateInventoryChanged = "resource/estate-inventory/changed"
)

// ConnectionStatusPayload is emitted when a connection's status changes.
type ConnectionStatusPayload struct {
	PluginID     string `json:"pluginID"`
	ConnectionID string `json:"connectionID"`
	Status       string `json:"status"`
	Name         string `json:"name"`
	// Error is why the start of the connection failed, in the form every provider error is handed
	// to a user: the class's own words, with the provider's sentence only after apperror.PublicText
	// has cleaned it. It is set on the event of a start that failed, and on no other: on the FAILED
	// event of a start whose provider call returned an error, and on the event of a start that ended
	// without an error and answered a status that is a failure (UNAUTHORIZED, FORBIDDEN, FAILED and
	// the like), which keeps the status the provider answered. For such a status it is the error of
	// the status's class alone: the status's own text is never in it.
	Error *apperror.AppError `json:"error,omitempty"`
	// Since is when the host found a started connection no longer answering (connection_health.go); set only on that event.
	Since *time.Time `json:"since,omitempty"`
}

func init() {
	application.RegisterEvent[ConnectionStatusPayload](EventConnectionStatus)
	application.RegisterEvent[ConnectionHeldPayload](EventConnectionHeld)
	application.RegisterEvent[HostSourceStateEvent](EventSourceState)
	application.RegisterEvent[ScopeValuesChangedPayload](EventScopeValuesChanged)
	application.RegisterEvent[application.Void](EventEstateInventoryChanged)
	application.RegisterEvent[LinkedChangedPayload](EventLinkedChanged)
	application.RegisterEvent[graphquery.Nudge](EventGraphWatchChanged)
	application.RegisterEvent[viewdata.Batch](viewdata.EventViewData)
}

var tracer = otel.Tracer("omniview.resource")

const (
	// connectionInventoryTimeout is shared by all providers in one state read.
	connectionInventoryTimeout = 10 * time.Second
	// connectionReadTimeout is what one provider has of it, so that what the others said is still answered.
	connectionReadTimeout = 5 * time.Second
	// changingPause is how often a window's read asks again for a connection that is changing.
	changingPause = 100 * time.Millisecond
	// pluginSilent is what a connection says whose plugin did not say its state in time.
	pluginSilent = "The plugin did not answer in time."
	// silenceFollowTimeout is how long a plugin that did not answer a window is asked for once more.
	silenceFollowTimeout = time.Minute
	// connectionAdmissionTimeout bounds required support/authority admission.
	connectionAdmissionTimeout = 30 * time.Second
	// featureReadyTimeout bounds feature discovery during plugin startup.
	featureReadyTimeout = 10 * time.Second
	// streamChannelBuffer is the buffer size of connection streams.
	streamChannelBuffer = 16
)

// Controller is the lifecycle + service interface for the resource capability.
type Controller interface {
	plugintypes.LifecycleController
	Run(context.Context)
	// WriteGate is what every write and every session on a connection is asked of, in this controller and in the others.
	WriteGate() *writegate.Gate
	// OnConnectionMoved ends what the host itself runs on a connection that reaches another system now.
	OnConnectionMoved(end func(pluginID, connectionID string) error)
	// OnConnectionStopped tells of each connection that was disconnected.
	OnConnectionStopped(stopped func(pluginID, connectionID string))
	// CancelStart ends the start of a connection that runs now.
	CancelStart(pluginID, connectionID string)
	// StartRuns says that a start of the connection runs now.
	StartRuns(pluginID, connectionID string) bool
	// ConnectionStarted says that the host takes the connection to be running.
	ConnectionStarted(pluginID, connectionID string) bool
	// FirstStartRuns says that a start runs of a connection that is not up.
	FirstStartRuns(pluginID, connectionID string) bool
	// MayStartByItself says whether the connection may be started now that nobody pressed. An AppError is the failure that stands.
	MayStartByItself(pluginID, connectionID string) error
	// StandingFailure is the failure that stays while a start runs that nobody pressed.
	StandingFailure(pluginID, connectionID string) *apperror.AppError
	// ExpectStart says that a start of a connection follows, and answers what ends that.
	ExpectStart(pluginID, connectionID string) func()
	// LoginPending says that a connection waits for its login.
	LoginPending(pluginID, connectionID string) bool
	// LoginRefused is why a connection needs a person to sign in. Nil: it does not.
	LoginRefused(pluginID, connectionID string) *apperror.AppError
	// OnConnectionAccepted revokes what was given for the system a moved connection reached before.
	OnConnectionAccepted(revoke func(pluginID, connectionID string) error)
	// OnMoveAnswered has each answered move of a connection kept elsewhere, before anything runs on the system it reaches now.
	OnMoveAnswered(note func(pluginID, connectionID string) error)
	// SetGivenConnections says which connections something was given to (agent access rules, data sources).
	SetGivenConnections(given func(pluginID, connectionID string) bool)
	// MovedWords is what is said of a connection that waits for a person because it reaches another system, or may; nothing of another.
	MovedWords(pluginID, connectionID string) string
	Service
	// ReadingConnections are the plugins whose first list of connections has not come yet.
	ReadingConnections(ctx context.Context) ([]string, error)
	StartResourceAction(context.Context, sdkactivity.StartResourceActionRequest) (sdkactivity.Record, error)
	// SetBroker installs the consent broker during native composition.
	SetBroker(*actions.Broker)
	// SetPluginNames installs what a question about a plugin itself calls it.
	SetPluginNames(func(pluginID string) string)
	// SetUnbackedUI installs how to know that an enabled plugin runs window code with no backend ([actions.Hub.SetUnbackedUI]).
	SetUnbackedUI(func() bool)
	// SetWindowFocused installs how to know that the person is at a call's window, and ForgetAllReads drops every yes to a read that stands for more
	// ([actions.Hub.SetWindowFocused]).
	SetWindowFocused(func(context.Context) bool)
	ForgetReads(invocation.Principal)
	ForgetAllReads()
	// FormStands says whether a press on a form of the host's own may be taken as the person's yes ([actions.Hub.FormStands]).
	FormStands(invocation.Principal) bool
	// Stops asks the person at a window before a run is stopped ([actions.Hub.Stops]).
	Stops() *actions.Stops
	// Endings asks, in the window, about the runs that the end of the host, a plugin or a connection would cut off.
	Endings(actions.EndWindow) *actions.Endings
	// RunPlanned runs an action that accepts chosen objects: the plugin plans it, the person is asked, and the host writes it (apply.go).
	RunPlanned(context.Context, string, resource.ActionRequest) (actions.PlannedOutcome, error)
	// PlannedForm answers what stands in the chosen objects for the fields of such an action's form.
	PlannedForm(context.Context, string, resource.ActionRequest) (resource.Value, error)
	// SetTraceStageFilter configures action stage tracing during native composition.
	SetTraceStageFilter(actions.TraceStageFilter)
	// SetDependents installs the counter of what depends on the target of a destructive action, which the delete review and the confirmations of the actions read, during native composition.
	SetDependents(actions.DependentCounter)
	// VisitConnections calls visit with each connection that the plugins list, with what no window reads (controller.go).
	VisitConnections(visit func(pluginID string, connection *types.Connection))
	// GetDisplayedConnection is GetConnection as a window reads it: the connection says the name a person gave it. GetConnection, which the
	// plugin contexts are built from, says the source's name.
	GetDisplayedConnection(context.Context, string, string) (types.Connection, error)
	// Withheld is a record of a type as it may be lent to another plugin (lending.go).
	Withheld(context.Context, string, resource.AccessRoute, string, string, []resource.Record) ([]resource.Record, bool, error)
	// SetLending installs what lends between the windows of plugins, during native composition (lent_view.go).
	SetLending(LentPolicy)
	// RevokeLent ends the lent views that a plugin is a party to, when it stops or is replaced.
	RevokeLent(pluginID string)
	SetCrashCallback(cb func(pluginID string, backend plugintypes.PluginBackend))
	// RediscoverConnections runs the plugin's connection discovery again and tells every window the result: new connections
	// appear, and ones the plugin no longer finds are retired as for any other discovery change. It is what a setting that declares
	// the connection discovery effect asks for.
	RediscoverConnections(ctx context.Context, pluginID string) error
	// RetireSourceOwner releases a native window's sources and scope value watches without exposing a browser binding.
	RetireSourceOwner(owner string)
	// EndSourcePage closes what the page of a native window held open, while the window and its owner stay.
	EndSourcePage(owner string)
	ValidateReference(context.Context, string, resource.AccessRoute, resource.ResourceReference) error
	SetConnectionChangeHook(func(pluginID, connectionID string) func())
	// OnConnectionRemoved adds who is told of the removal of a connection, which a rename is not (connection_change.go).
	OnConnectionRemoved(func(pluginID, connectionID string) func() error)
	// OnConnectionsListed and OnSystemSeen register who is told which system is behind each connection (organization_port.go).
	OnConnectionsListed(listed func(pluginID string, listed []Listed))
	OnConnectionsUnread(unread func(pluginID string))
	OnConnectionRenamed(renamed func(pluginID string))
	OnSystemSeen(seen func(pluginID, connectionID string, keys []link.ConnectionKey))
	// OnCatalogRetired subscribes to the retirements of a connection, or of a plugin, for cause, which no change hook
	// surrounds (retirement_notifications.go).
	OnCatalogRetired(callback func(plugin, connection string)) func()
	// ReferenceCurrent says whether what admitted a context of AdmitReference is still there.
	ReferenceCurrent(admitted context.Context) error
	// BorrowableConnections reads local lifecycle bookkeeping, not provider health.
	BorrowableConnections(pluginID string) []BorrowableConnection
	AdmitReference(context.Context, string, string, resource.AccessRoute, resource.ResourceReference) (context.Context, error)
	// AdmitExtensionRoot binds one live collection member to the invoking window. It is not a Wails method.
	AdmitExtensionRoot(context.Context, string, ExtensionRootProof) (resource.ResourceReference, resource.AccessRoute, func(context.Context) error, error)
	GuardExtensionRootRoute(context.Context, string, ExtensionRootProof) (func(context.Context) error, error)
	ReadObservedResource(context.Context, string, resource.AccessRoute, resource.ResourceReference, []string) (*resource.Value, func(context.Context) error, error)
	GuardObservedReference(context.Context, string, string, resource.AccessRoute, resource.ResourceReference) (func(context.Context) error, error)
	// SetDerived installs the derived-metadata store every source session feeds. Native composition only.
	SetDerived(*derived.Engine)
	// SetViewWindows installs the windows that the controller tells its events of a window to: the events of the source views, and the estate inventory's (EventEstateInventoryChanged). Each
	// window is told those of its own, and no other. Native composition only.
	SetViewWindows(viewdata.Windows)
	// ViewArm is the arm of the data plane that reads source sessions: the service through which a window opens data (viewdata.Service) is composed over it. Native composition only.
	ViewArm() *ViewArm
	// SchemaArm is the arm of the data plane that reads the schemas of the resource catalog: the bindings of the source schema. The service through which a window opens data is composed
	// over it as well. Native composition only.
	SchemaArm() *viewdata.SchemaArm
	// CountsArm is the arm of the data plane that counts the resources of types, from the source sessions that hold them: the bindings of the source counts. Native composition only.
	CountsArm() *viewdata.CountsArm
	// ProblemsArm makes the arm of the data plane that reads the list of problems, over its owner, on the one delivery. Native composition only, once, before a window
	// opens a view.
	ProblemsArm(viewdata.ProblemsOwner) *viewdata.ProblemsArm
	// OrganizationArm makes the arm of the data plane that reads what a person organized, as ProblemsArm makes its own.
	OrganizationArm(viewdata.OrganizationOwner) *viewdata.OrganizationArm
	// ReadArm is the arm of the data plane that reads read bindings: it runs a read action, and follows what the action follows through the graph hub's watches. Native composition only.
	ReadArm(*graphquery.Hub) *viewdata.ReadArm
	// GraphViewArm is the arm of the data plane that reads the graph hub (the source graph): a window's views of one binding share an upstream that reads as that window. It is made over the service that
	// reads the graph for a window, joins the arms that are told when a window is gone or missed what its views made, and tells its windows on the delivery that the source views are told on. Native composition
	// only.
	GraphViewArm(queries *GraphQueryService) *GraphViewArm
	// RefreshAfterRuns is the history of action runs that refreshes the sources that read what a run changed, when the run ends (source_run_refresh.go). It is composed with the other
	// histories of runs by actions.JoinRunHistories. Native composition only.
	RefreshAfterRuns() actions.RunHistory
	// ConfigureEstateInventory installs the shared native inventory worker at startup.
	ConfigureEstateInventory(EstateInventoryPolicy, ...EstateInventoryOptions) *EstateInventory
	ConfigureEstateSearch(*os.File, EstateSearchOptions) error
	CloseEstateSearch() error
}

// pluginState holds per-plugin runtime state.
type pluginState struct {
	provider      ResourceProvider
	backend       plugintypes.PluginBackend
	version       int
	release       string // the version of the plugin itself
	cancel        context.CancelFunc
	ctx           context.Context
	generationID  string
	features      resource.FeatureSet
	featuresReady bool
	// listed says that a listing of the plugin's connections has succeeded in this generation.
	listed atomic.Bool
	// reading says that the first listing of this generation has not come to an end yet (ReadingConnections).
	reading atomic.Bool
	// published is closed when a list is published for the first time in this generation, whoever asked the plugin for it.
	published chan struct{}
	// silenceFollowed says that a window's read went unanswered and the plugin was asked once more, which is not done again
	// until a read of it is answered in full.
	silenceFollowed atomic.Bool
	// follows is when the death happened that this generation's start follows (comingBack). Guarded by comebacks.mu.
	follows time.Time
	// asking is the asking for the first list that runs, or nil.
	asking atomic.Pointer[firstList]
	// laid is the overlay last applied to the list of this process, nil before one is and after one failed
	// (connection_former.go). It holds sign-ins, and goes with the process. Guarded by the plugin's profile lock.
	laid                     *resource.ConnectionOverlay
	sourceEpoch              map[string]uint64
	sourceChanging           map[string]bool
	sourceAuthorityRetiring  map[string]uint64
	borrowableStarts         map[string]uint64
	connectionLifecycleEpoch map[string]uint64
	// toldConnected holds the connections that the windows were last told are connected. Any other status takes one out
	// (noteToldStatus). Guarded by pluginsMu.
	toldConnected map[string]bool
	// clientConfigs is, by connection, what the plugin answered when it was last taken to have made a client
	// (clientReplaced). Guarded by pluginsMu.
	clientConfigs map[string]types.Connection
	// clientIDs is, by connection, the ID of the client that the last start to succeed answered for. It is empty for a
	// plugin that names none (saysNothingOfTheClient). Guarded by pluginsMu.
	clientIDs map[string]string
	// refused is, by connection, when what it refused was last asked (askRefused). Guarded by pluginsMu.
	refused                  map[string]refusedAsking
	catalogBindings          map[string]catalogBindingState
	catalogEpochReservations int
	crashOnce                sync.Once
	closeOnce                sync.Once
	closeErr                 error
	metadata                 map[string]HostConnectionMetadata
	metadataAvailable        bool
	metadataEpoch            uint64
	suppressAutoConnect      bool
	// credentialConfigs is the client configuration that the credential sources of each connection were attached under, as
	// the first connected answer of a start since they were attached says, for a connection attached a set that binds a
	// credential, until its sources are revoked or the generation ends (credential_hook.go). Guarded by pluginsMu.
	credentialConfigs map[string]types.Connection
	// routeBindings keeps what the catalog of each connection says of the resources of the graph history while it is current
	// (route_binding.go). Guarded by pluginsMu.
	routeBindings map[string]*routeBinding
}

// Caller holds pluginsMu. Profile edits and durable authority removal own
// separate fences so completing either cannot open the other's route early.
func (s *pluginState) sourceTransitioning(connection string) bool {
	return s.sourceChanging[connection] || s.sourceAuthorityRetiring[connection] != 0
}

func (s *pluginState) closeSource(provider ResourceProvider) error {
	closer, ok := provider.(resource.Closer)
	if s == nil || !ok {
		return nil
	}
	s.closeOnce.Do(func() { s.closeErr = closer.Close() })
	return s.closeErr
}

// controller manages resource plugins on the engine side.
type controller struct {
	generations
	*actions.Hub
	// ownershipWait is how long a delete's question waits for the ownership walk; zero is [actions.CountWait].
	ownershipWait    time.Duration
	app              *application.App
	logger           logging.Logger
	settingsProvider pkgsettings.Provider
	emitter          EventEmitter
	// connectionsObserver is told as the windows are, see [OnConnectionsChange].
	connectionsObserver atomic.Pointer[func()]
	// heldObserver is told when the types held of a connection may be others, see [PageContext.Observe].
	heldObserver atomic.Pointer[func()]

	// previewMarks keeps the sensitive places of the types whose dry runs were answered.
	previewMarks keptPlaces

	// presentationNotices holds, for each route, the dropped presentation blocks that the log last told of.
	presentationNotices sync.Map
	// hintRoutes holds what the host keeps of each route's hints (see routeHints). presentationMu guards it and is
	// taken after pluginsMu. hintOrder orders the catalog reads and retirements that replace a route's record.
	presentationMu sync.Mutex
	hintRoutes     map[schemaRoute]*routeHints
	hintOrder      atomic.Uint64
	catalogReads   int // under presentationMu: while there are any, retired hint records are kept

	// lifecycleMu fences admission against the entire previous generation's
	// retirement. Take it before subordinate state locks; never hold pluginsMu
	// across cancellation, action delivery retirement, or graph cleanup.
	lifecycleMu sync.Mutex

	connsMu     sync.RWMutex
	connections map[string][]types.Connection
	// lostConnections is, by plugin and connection, what the host listed when a refresh or a load failed and emptied the
	// list: what was read is of it, so the next list that is listed successfully is compared with it (connection_change.go).
	// Guarded by connsMu.
	lostConnections map[string]map[string][]types.Connection
	// stoppedOwners are, by plugin, the ids of the connections that it listed when it stopped. Guarded by connsMu.
	stoppedOwners map[string]map[string]struct{}
	// publishedConnections are, by plugin, the ids that a publication has listed, and whether the last one did. The map is guarded
	// by connsMu, and the ids of a plugin by its profile lock.
	publishedConnections map[string]map[string]bool
	// profiles orders the profile transactions of each plugin (connection_calls.go).
	profiles profileLocks
	// profileNative is what each plugin listed itself at its last publication (connection_identity.go). Written under connsMu, with
	// the list that was made of it.
	profileNative nativeLists
	// hooks is what native composition installs (connection_change.go).
	hooks nativeHooks
	// leftOpen watches the objects that are left open (LeftOpen).
	leftOpen leftopen.Watcher
	// connectionRemovedHooks are told of each connection that is removed (OnConnectionRemoved).
	connectionRemovedHooks []func(pluginID, connectionID string) func() error
	// evidence is who is told which system is behind each connection (organization_port.go).
	evidence             evidenceObservers
	connectionRetireHook func(pluginID, connectionID string)
	// retirements carries every source retirement to connectionRetireHook outside the resource locks (connection_change.go).
	retirements routeRetirements
	// catalogRetired tells its subscribers of the action catalogs retired for cause (retirement_notifications.go).
	catalogRetired catalogRetirements
	// startFailures holds, for each connection in a plugin's list, why its last start failed, in
	// public form and without the raw error, until a later start answers, the connection is stopped
	// or it leaves the list. It is guarded by connsMu and bounded by the lists. See
	// connection_start_failures.go.
	startFailures map[string]map[string]*apperror.AppError
	// refusedLogins holds, by plugin and connection, what only a person starts, and why, also while it is not listed (keepRefusedLogins).
	// Guarded by connsMu.
	refusedLogins map[string]map[string]keptRefusal
	// startPauses are how long no start is made by itself of a connection whose last one failed. Guarded by connsMu.
	startPauses map[healthKey]startPause
	// agentStarts are the starts that run for agents (startForAgent).
	agentStarts agentStarts
	// comebacks are the connections that are started again with their plugin (connection_comeback.go).
	comebacks comebacks
	proofs    signInProofs

	// health watches the connections that are started (connection_health.go).
	health healthMonitor

	// calls registers connection starts and stops. They run their plugin calls
	// without the profile lock; see beginConnectionCall.
	calls connectionCalls

	// held are the connections a person disconnected (connection_held.go).
	held connectionHolds
	// expected holds each connection whose start follows and did not begin yet, by its connectionCallKey (ExpectStart).
	expected sync.Map
	// starting holds each start that runs (runningStart), by its connectionCallKey.
	starting            sync.Map
	autoConnectMu       sync.Mutex
	autoConnectAttempts map[string]string

	sources *sourceCoordinator
	// viewOwners are the arms of the data plane, besides the source sessions, that keep views of their own (view_owner_hooks.go).
	viewOwners viewOwners
	// unobserveSources ends the sampling of the source sessions by the metrics, which the service registers when it starts (source_diagnostics.go).
	unobserveSources func()
	actionWarmups    chan struct{}
	finite           finiteState
	inventory        inventorySubscriptions
	estateInventory  atomic.Pointer[EstateInventory]
	// live is the walk of the live graph, which the review of a deletion asks what a resource owns. NewGraphLive sets it.
	live atomic.Pointer[GraphLive]
	// estateNotices tells a window that the index it searches changed (estate_inventory_notice.go). Its mutex is a leaf lock: never call into the controller or the search store while holding it.
	estateNotices estateInventoryNotices

	searchObservations observedSearchStore

	// scopeWatches keeps one watch of each scope dimension a window shows (scope_values_watch.go). Its mutex is a leaf lock: never call
	// into the controller while holding it.
	scopeWatches *scopeValuesWatches

	// Optional graph work has controller-wide bounds, independent of sources.
	graphRetained sourceMemberLedger
	graphScratch  sourceTransientLedger
	graphMetadata sourceMemberLedger
	graphResults  sourceMemberLedger

	onFatalTransport func(string, plugintypes.PluginBackend, func(func()) bool)
	// targets is what the connections reach (connection_target.go).
	targets connectionTargets
	// background is what the host started by itself (background.go).
	background    ownedWork
	pluginStoreFn func(pluginID string) (*appstate.ScopedRoot, error)
	// lastKnown is the host's copy of what each plugin's connections last answered as metadata, kept across restarts. Its mutex is a
	// leaf lock: take it after pluginsMu and a profile lock, never before them, and never call into the controller while holding it.
	lastKnown *lastKnownMetadata
	// identities is what the host keeps of who each connection is, its name and its look (connection_identities.go).
	identities *connectionIdentities
	redaction  connectionRedaction
	// syncMu orders the events that carry a plugin's list of connections, whose payload is built as they are emitted
	// (emitConnectionSync). Take it before connsMu and the names' locks, and never while holding either.
	syncMu sync.Mutex
	// statusMu orders what is noted as told of a connection's status with its event (emitConnectionStatus). It is taken
	// before pluginsMu.
	statusMu sync.Mutex
	// schemas is the authoritative schema catalog. Its mutex is a leaf lock:
	// never call into the controller while holding it.
	schemas *resourcecatalog.Catalog
	// schemaViews is the owner of the schemas that the schema arm shares, and schemaArm the arm: the data plane's reader of the bindings of the source schema
	// (schema_view_owner.go).
	schemaViews *schemaViewOwner
	schemaArm   *viewdata.SchemaArm
	// countViews is the owner of the counts that the counts arm shares (counts_view_owner.go).
	countViews *countsViewOwner
	countsArm  *viewdata.CountsArm
	// authoring holds the per-document completion supersession state (P16).
	authoring authoringState
	// rechecks are the catalog reads made for windows that hold a catalog (catalog_revision.go).
	rechecks catalogRechecks
	// shownAsks are what the windows asked about the resources they show (shown_resource.go).
	shownAsks shownAsks
	// visuals is the derived-metadata store (nil: none); visualDemand keeps the
	// owners and releases its entities name observed.
	visuals      *derived.Engine
	visualDemand *visualDemand
	// graphIngest records what the host observes of the connections whose history a person turned on (graph_ingest.go). It is
	// empty until the host installs it, and every hook on it is safe to call then.
	graphIngest atomic.Pointer[GraphIngest]
	// checkHost runs the checks of the connected connections (check_host.go).
	checkHost atomic.Pointer[CheckHost]
	// lending says what a contributor may read of another plugin's connection (lent_view.go).
	lending atomic.Pointer[LentPolicy]
	// bindingFlights makes the reads that wait for the binding of one route share the one fetch of its catalog.
	bindingFlights singleflight.Group
}

// compile-time assertions.
var (
	_ Controller = (*controller)(nil)
	_ Service    = (*controller)(nil)
)

// NewController creates a new resource Controller.
// pluginStoreFn returns a ScopedRoot for the given plugin's store directory.
func NewController(
	logger logging.Logger,
	sp pkgsettings.Provider,
	pluginStoreFn func(string) (*appstate.ScopedRoot, error),
	boundary *invocation.Boundary,
) Controller {
	c := &controller{
		app:                 nil,
		logger:              logger.Named("ResourceController"),
		settingsProvider:    sp,
		emitter:             nil,
		connsMu:             sync.RWMutex{},
		connections:         make(map[string][]types.Connection),
		autoConnectMu:       sync.Mutex{},
		autoConnectAttempts: make(map[string]string),
		actionWarmups:       make(chan struct{}, actionWarmupWorkers),
		pluginStoreFn:       pluginStoreFn,
		lastKnown:           newLastKnownMetadata(logger.Named("ResourceController"), pluginStoreFn),
		schemas:             resourcecatalog.NewCatalog(resourcecatalog.DefaultPolicy()),
		schemaViews:         nil,
		schemaArm:           nil,
		countViews:          nil,
		countsArm:           nil,
	}
	// The names keep their file in the same store as the profiles: the function is read when it is called.
	c.identities = newConnectionIdentities(c, logger.Named("ResourceController"))
	c.generations = generations{
		logger:          c.logger,
		boundary:        boundary,
		failedCalls:     c,
		onProcessLost:   func(pluginID string) { c.PluginGone(pluginID, false) },
		onCrashCallback: nil,
		pluginsMu:       sync.RWMutex{},
		plugins:         make(map[string]*pluginState),
	}
	c.sources = newSourceCoordinator(c)
	c.schemas.OnResolved(c.schemaResolved)
	c.schemaViews = newSchemaViewOwner(c)
	c.schemaArm = viewdata.NewSchemaArm(c.schemaViews, c.sources.delivery)
	c.countViews = newCountsViewOwner(c)
	c.countsArm = viewdata.NewCountsArm(c.countViews, c.sources.delivery)
	c.joinViewOwners(viewOwnerHooks{
		retire:   func(owner string) { c.countsArm.RetireOwner(owner) },
		viewsOf:  func(owner string) []func() { return c.countsArm.ViewsOf(owner) },
		resync:   func(owner string) { c.countsArm.Resync(owner) },
		announce: func(owner string) { c.countsArm.Announce(owner) },
	})
	c.scopeWatches = newScopeValuesWatches(c)
	c.Hub = actions.New(actionHost{c}, func(id string, _ actions.ActionSnapshot) {
		c.emitter.Emit("action/stream/" + id)
	})
	c.WriteGate().Follow(c.reach)
	return c
}

// ProblemsArm is the arm of the data plane that reads the list of problems: the list is the host's and none of the controller's, which lends it the one delivery.
func (c *controller) ProblemsArm(owner viewdata.ProblemsOwner) *viewdata.ProblemsArm {
	return joined(c, viewdata.NewProblemsArm(owner, c.sources.delivery))
}

// OrganizationArm is the arm of the data plane that reads what a person organized, lent the one delivery as [controller.ProblemsArm] is.
func (c *controller) OrganizationArm(owner viewdata.OrganizationOwner) *viewdata.OrganizationArm {
	return joined(c, viewdata.NewOrganizationArm(owner, c.sources.delivery))
}

// joined has the views of an arm of whole answers follow the windows that hold them.
func joined[B viewdata.Binding, P any](c *controller, arm *viewdata.AnswerArm[B, P]) *viewdata.AnswerArm[B, P] {
	c.joinViewOwners(viewOwnerHooks{
		retire:   func(owner string) { arm.RetireOwner(owner) },
		viewsOf:  func(owner string) []func() { return arm.ViewsOf(owner) },
		resync:   func(owner string) { arm.Resync(owner) },
		announce: func(owner string) { arm.Announce(owner) },
	})
	return arm
}

// SetCrashCallback sets the function called when a plugin crash is detected, with the backend of the process that crashed.
func (g *generations) SetCrashCallback(cb func(pluginID string, backend plugintypes.PluginBackend)) {
	g.onCrashCallback = cb
}

// ============================================================================
// Plugin Lifecycle
// ============================================================================

// Run starts the controller's background tasks.
// Native lifecycle startup; prefer ServiceStartup for Wails v3.
func (c *controller) Run(_ context.Context) {
	if c.emitter == nil {
		c.emitter = NoopEmitter{}
	}
}

// ServiceStartup is called by the Wails v3 runtime when the application starts.
func (c *controller) ServiceStartup(_ context.Context, _ application.ServiceOptions) error {
	c.app = application.Get()
	c.emitter = newAppEmitter(c.app)
	c.unobserveSources = c.sources.observeSourceViews()
	return nil
}

const actionDrainTimeout = 5 * time.Second

// ServiceShutdown is called by the Wails v3 runtime when the application shuts down.
func (c *controller) ServiceShutdown() error {
	if c.unobserveSources != nil {
		c.unobserveSources()
	}
	// Nothing is started by the host itself from here on, and what it did start is ended.
	c.background.close()
	c.estateNotices.close()
	c.searchObservations.stopNotices()
	c.estateInventory.Load().Close()
	ctx, cancel := context.WithTimeout(context.Background(), actionDrainTimeout)
	// The checks' followers and engine end before what they read through does.
	err := errors.Join(c.ShutdownActions(ctx), c.checkHost.Load().Close())
	c.catalogRetired.close(ctx)
	// Before the state directory closes, which follows the services.
	c.background.wait(ctx)
	cancel()
	c.Registry().Clear()
	c.scopeWatches.stopAll()
	c.lastKnown.shutdown()
	c.visualDemand.stop()
	return err
}

// dispenseProvider admits only the canonical resource boundary. The shared
// go-plugin cohort version is independent of resource wire negotiation.
func dispenseProvider(pluginID string, backend plugintypes.PluginBackend) (ResourceProvider, int, error) {
	raw, err := backend.Dispense(PluginName)
	if err != nil {
		return nil, 0, err
	}
	provider, ok := raw.(resource.Provider)
	if !ok {
		return nil, 0, apperror.New(apperror.TypePluginLoadFailed, http.StatusInternalServerError,
			"Plugin type mismatch", fmt.Sprintf("Plugin %q does not expose resource wire v3", pluginID))
	}
	return provider, backend.NegotiatedVersion(), nil
}

func (c *controller) OnPluginInit(pluginID string, _ config.PluginMeta) {
	logger := c.logger.With(logging.Any("pluginID", pluginID))
	logger.Debugw(context.Background(), "OnPluginInit")
	c.lifecycleMu.Lock()
	defer c.lifecycleMu.Unlock()
	c.graphIngest.Load().pluginInstalled(pluginID)
	c.keepRefusedLogins(pluginID)

	// The legacy mixed cache is passive review/import data, not source truth.
	// Leave its bytes untouched so failed discovery and restarts cannot erase it.
	c.connsMu.Lock()
	c.connections[pluginID] = make([]types.Connection, 0)
	delete(c.lostConnections, pluginID)
	c.pruneStartFailuresLocked(pluginID)
	c.connsMu.Unlock()
}

func (c *controller) OnPluginStart(pluginID string, meta config.PluginMeta, backend plugintypes.PluginBackend) error {
	return c.onPluginStart(pluginID, meta.Version, backend, true)
}

// OnPluginStartWithoutAutoConnect starts a required owner backend without starting connections.
func (c *controller) OnPluginStartWithoutAutoConnect(pluginID string, meta config.PluginMeta, backend plugintypes.PluginBackend) error {
	return c.onPluginStart(pluginID, meta.Version, backend, false)
}

//nolint:gocognit,gocyclo,cyclop,funlen // One start in its order, under the locks that each part of it needs.
func (c *controller) onPluginStart(pluginID, release string, backend plugintypes.PluginBackend, autoConnect bool) (retErr error) {
	defer c.notifyInventory()
	logger := c.logger.With(logging.Any("pluginID", pluginID))
	logger.Debugw(context.Background(), "OnPluginStart")

	provider, version, err := dispenseProvider(pluginID, backend)
	if err != nil {
		return err
	}
	// A plugin that starts has its names and looks read before its connections are listed.
	c.identities.start(pluginID)
	c.rereadTargets(pluginID)
	c.lifecycleMu.Lock()
	c.Runs().StopPlugin(pluginID)

	generationID := uuid.NewString()
	watchCtx, watchCancel := context.WithCancel(actions.WithProviderGeneration(context.Background(), generationID))

	state := &pluginState{
		version: version, backend: backend, cancel: watchCancel, ctx: watchCtx, generationID: generationID,
		suppressAutoConnect: !autoConnect, release: release, published: make(chan struct{}),
	}
	c.pluginsMu.RLock()
	existing := c.plugins[pluginID]
	var previousProvider ResourceProvider
	if existing != nil {
		previousProvider = existing.provider
	}
	c.pluginsMu.RUnlock()
	if existing != nil {
		existing.cancel()
		c.retireMetadata(pluginID, existing)
	}
	c.pluginsMu.Lock()
	if existing != nil {
		c.dropSchemasLocked(pluginID, "")
		c.searchObservations.dropRoute(pluginID, "")
	}
	c.plugins[pluginID] = state
	c.pluginsMu.Unlock()
	c.evidence.tellShown(pluginID)
	c.viewOwners.connectionsChanged()
	c.Registry().Invalidate(pluginID, "")
	c.queueCatalogRetirement(pluginID, "")
	c.Runs().StartPlugin(pluginID)
	c.sources.invalidate(pluginID, "")
	defer func() {
		if retErr == nil {
			return
		}
		watchCancel()
		c.retireMetadata(pluginID, state)
		// The dispensed source is owned even before publication/readiness.
		// Close after lifecycle retirement, preserving the original startup error.
		defer func() {
			if closeErr := state.closeSource(provider); closeErr != nil {
				logger.Warnw(
					context.Background(),
					"failed resource source teardown failed",
					"errorClass",
					telemetryutil.ErrorClass(closeErr),
				)
			}
		}()
		c.lifecycleMu.Lock()
		defer c.lifecycleMu.Unlock()
		c.pluginsMu.Lock()
		owned := c.plugins[pluginID] == state
		if owned {
			// Retain generation ownership until all of its state is retired.
			state.provider = nil
			c.dropSchemasLocked(pluginID, "")
			c.searchObservations.dropRoute(pluginID, "")
		}
		c.pluginsMu.Unlock()
		if !owned {
			return
		}
		c.Runs().StopPlugin(pluginID)
		c.Registry().Invalidate(pluginID, "")
		c.queueCatalogRetirement(pluginID, "")
		c.clearAutoConnectAttempts(pluginID)
		c.sources.invalidate(pluginID, "")
		c.pluginsMu.Lock()
		delete(c.plugins, pluginID)
		c.pluginsMu.Unlock()
	}()
	c.clearAutoConnectAttempts(pluginID)

	c.lifecycleMu.Unlock()
	if existing != nil {
		if err := existing.closeSource(previousProvider); err != nil {
			logger.Warnw(watchCtx, "previous resource source teardown failed", "errorClass", telemetryutil.ErrorClass(err))
		}
	}
	featureCtx, featureCancel := context.WithTimeout(watchCtx, featureReadyTimeout)
	features, featureErr := resource.DetectFeatures(featureCtx, provider)
	featureCancel()
	if featureErr != nil {
		return c.featureRefusal(watchCtx, pluginID, version, featureErr)
	}
	if features.Has(resource.FeatureConnectionMetadata) {
		if _, ok := provider.(resource.ConnectionMetadataProvider); !ok {
			return resource.NewError("INVALID_REQUEST", "Provider advertised an unavailable metadata trait.")
		}
	}

	// Before anybody can ask the plugin.
	back, stopped, pause := c.comingBack(pluginID, state)
	defer func() {
		for _, one := range back {
			one.expected.end()
		}
	}()

	c.pluginsMu.Lock()
	if c.plugins[pluginID] != state || watchCtx.Err() != nil {
		c.pluginsMu.Unlock()
		return context.Canceled
	}
	// Before the generation answers anything: a plugin that runs has either listed its connections or says that it is at it.
	state.reading.Store(features.Has(resource.FeatureConnections))
	// Keep concurrent resource calls from starting sources during registration.
	state.provider = provider
	state.features, state.featuresReady = features, true
	state.metadata = make(map[string]HostConnectionMetadata)
	state.metadataAvailable = !features.Has(resource.FeatureConnectionMetadata)
	c.emitMetadata(metadataEnvelope(pluginID, state))
	c.pluginsMu.Unlock()
	c.startMetadata(pluginID, state, provider)

	// Connections and their event source are independently optional.
	if features.Has(resource.FeatureConnections) {
		// The plugin runs before its connections are listed, if the list takes longer than listingStartWait: no window, and no other
		// plugin, waits for it. What the host does once it has it waits for it: the auto connect, and the connections that are
		// started again with the plugin.
		owed := back
		back = nil
		ask := func(ctx context.Context) error {
			asking := &firstList{over: make(chan struct{}), ranOut: false}
			state.asking.Store(asking)
			_, loadErr := c.loadConnections(invocation.HostContext(ctx), pluginID, false, c.loadConfiguredConnections)
			state.ended(asking, false)
			if loadErr != nil {
				if ctx.Err() == nil {
					logger.Errorw(ctx, "failed to load connections", "errorClass", telemetryutil.ErrorClass(loadErr))
				}
				return loadErr
			}
			return ctx.Err()
		}
		// asked is what becomes of the first list: what waits for it runs once it is published, whoever asked for it, and a
		// plugin whose list will not come is not at it any more, which the windows read.
		asked := func(err error) {
			if watchCtx.Err() != nil || (err != nil && !state.listed.Load()) {
				state.reading.Store(false)
				c.emitConnectionSync(pluginID)
				for _, one := range owed {
					one.expected.end()
				}
				return
			}
			// The list the source gave and not the one a window reads: a name a person gave is no change of the connection, and
			// what decides to start one again is its signature.
			held := c.getConnections(pluginID)
			// The plugin listed its connections, which may be none: the host knows them, and the host environment records them.
			c.graphIngest.Load().connectionsListed(pluginID)
			if len(held) == 0 {
				// The windows are told nothing of an empty list, and what the host words of connections reads it.
				c.connectionsChanged()
			}
			c.emitConnectionSync(pluginID)
			if len(held) != 0 {
				// A start that nobody wants to connect anything with is judged there, as one that was promoted meanwhile is.
				c.scheduleAutoConnect(pluginID, held, types.ConnectionAutoConnectTriggerPluginStart)
			}
			c.holdStopped(pluginID, state, stopped)
			c.bringBack(pluginID, state, owed, pause)
		}
		first := make(chan struct{})
		go func() {
			firstErr := ask(watchCtx)
			if !errors.Is(firstErr, errListingTimeout) {
				asked(firstErr)
				close(first)
				return
			}
			close(first)
			// Nothing else asks for the first list again, and the plugin may only be slow. An ask that waited for the lock while
			// another brought the list takes that one.
			asked(c.profiles.askAgain(watchCtx, state.published, func(ctx context.Context) error {
				return ask(context.WithValue(ctx, waitedKey{}, state))
			}))
		}()
		// A list that is there at once is there when the start returns. One that takes longer is read while the plugin runs.
		select {
		case <-first:
		case <-watchCtx.Done():
		case <-time.After(cmp.Or(c.profiles.startWait, listingStartWait)):
		}
	}
	if features.Has(resource.FeatureConnectionBrowser) {
		browser, ok := provider.(resource.ConnectionBrowser)
		if !ok {
			return resource.NewError("INVALID_REQUEST", "Provider advertised an unavailable connection browser.")
		}
		go c.listenForConnectionEvents(watchCtx, pluginID, browser, state)
	}

	return watchCtx.Err()
}

// featureRefusal is the error of a start whose features the provider would not say. A provider built for another resource wire refuses that first question, as UNSUPPORTED or as gRPC's Unimplemented: the plugin needs
// an update, which is the host's typed incompatibility, and its own words go to the log. Every other failure is itself.
func (c *controller) featureRefusal(ctx context.Context, pluginID string, protocol int, err error) error {
	if resource.ErrorCode(err) != scopeCodeUnsupported && status.Code(err) != codes.Unimplemented {
		return err
	}
	c.logger.Warnw(ctx, "plugin refused the resource wire; it needs an update", "pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
	return &plugintypes.IncompatibleError{Incompatibility: plugintypes.Incompatibility{
		PluginProtocol: protocol, Accepted: plugintypes.AcceptedProtocols(), Wire: true, WaitsFor: "", MinOmniview: nil,
	}}
}

func (c *controller) OnPluginStop(pluginID string, _ config.PluginMeta) error {
	// What is pending for the plugin is written before the stop returns, and after the lifecycle lock is released: a write that
	// fired later could hold a file under the plugin's store while the manager moves or removes it.
	defer c.lastKnown.settle(pluginID)
	// So are the names and the looks of the plugin's connections.
	defer c.identities.settle(pluginID)
	defer c.notifyInventory()
	logger := c.logger.With(logging.Any("pluginID", pluginID))
	logger.Debugw(context.Background(), "OnPluginStop")
	c.lifecycleMu.Lock()
	c.Runs().StopPlugin(pluginID)
	// What the ingest wrote of the plugin's connections is reset as stopped, before the plugin's sources are invalidated.
	c.graphIngest.Load().pluginStopped(pluginID)

	// Cancel watch goroutines.
	c.pluginsMu.RLock()
	stopped := c.plugins[pluginID]
	c.pluginsMu.RUnlock()
	if stopped != nil {
		stopped.cancel()
		c.retireMetadata(pluginID, stopped)
	}
	// Cancel first so a concurrent readiness acknowledgement cannot republish
	// the retiring provider after invalidation.
	c.pluginsMu.Lock()
	c.dropSchemasLocked(pluginID, "")
	c.searchObservations.dropRoute(pluginID, "")
	var retired ResourceProvider
	// Make calls unavailable now; release ownership only after retirement.
	if stopped != nil {
		retired = stopped.provider
		stopped.provider = nil
	}
	c.pluginsMu.Unlock()
	// After the generation is retired under the lock above, so that a start that says it is ready late says it to
	// nothing (CheckHost.connectionReady).
	c.checkHost.Load().pluginStopped(pluginID)
	c.Registry().Invalidate(pluginID, "")
	c.queueCatalogRetirement(pluginID, "")
	c.sources.invalidate(pluginID, "")

	c.keepRefusedLogins(pluginID)
	c.connsMu.Lock()
	c.rememberOwnedLocked(pluginID)
	delete(c.connections, pluginID)
	delete(c.lostConnections, pluginID)
	c.pruneStartFailuresLocked(pluginID)
	c.connsMu.Unlock()
	c.connectionsChanged()
	c.clearAutoConnectAttempts(pluginID)

	c.pluginsMu.Lock()
	delete(c.plugins, pluginID)
	c.pluginsMu.Unlock()
	c.evidence.tellShown(pluginID)
	c.viewOwners.connectionsChanged()
	c.lifecycleMu.Unlock()
	// Closed with neither lock held: the call waits for the plugin, and no other plugin is to wait with it.
	return stopped.closeSource(retired)
}

func (c *controller) OnPluginShutdown(pluginID string, meta config.PluginMeta) error {
	return c.OnPluginStop(pluginID, meta)
}

func (c *controller) OnPluginDestroy(pluginID string, _ config.PluginMeta) error {
	logger := c.logger.With(logging.Any("pluginID", pluginID))
	logger.Debugw(context.Background(), "OnPluginDestroy")
	c.forgetPlugin(pluginID)
	if storeRoot, err := c.pluginStoreFn(pluginID); err != nil {
		logger.Errorw(
			context.Background(),
			"failed to resolve plugin store root",
			"errorClass",
			telemetryutil.ErrorClass(err),
		)
	} else if err = removeLocalStore(storeRoot); err != nil {
		logger.Errorw(context.Background(), "failed to remove local store", "errorClass", telemetryutil.ErrorClass(err))
	}
	return nil
}

//nolint:nonamedreturns // Deferred span completion observes the returned error.
func (g *generations) ListPlugins(ctx context.Context) (_result []string, retErr error) {
	ctx, end := h3StartOperation(ctx, "resource.ListPlugins")
	defer end(&retErr)
	ctx, admissionErr := g.admit(ctx, "resource.ListPlugins", invocation.Target{Provider: "", Connection: "", ResourceType: "", Object: "", Action: "", Scope: nil})
	if admissionErr != nil {
		return _result, admissionErr
	}
	defer finishResource(ctx, &retErr)
	g.pluginsMu.RLock()
	defer g.pluginsMu.RUnlock()
	plugins := make([]string, 0, len(g.plugins))
	for id := range g.plugins {
		plugins = append(plugins, id)
	}
	return plugins, nil

}

//nolint:nonamedreturns // Deferred span completion observes the returned error.
func (g *generations) HasPlugin(ctx context.Context, pluginID string) (_result bool, retErr error) {
	ctx, end := h3StartOperation(ctx, "resource.HasPlugin", attribute.String("plugin_id", pluginID))
	defer end(&retErr)
	ctx, admissionErr := g.admit(ctx, "resource.HasPlugin", invocation.Target{Provider: pluginID, Connection: "", ResourceType: "", Object: "", Action: "", Scope: nil})
	if admissionErr != nil {
		return _result, admissionErr
	}
	defer finishResource(ctx, &retErr)
	g.pluginsMu.RLock()
	defer g.pluginsMu.RUnlock()
	ps, ok := g.plugins[pluginID]
	return ok && ps.provider != nil, nil

}

// ============================================================================
// Provider Access
// ============================================================================

func (g *generations) getProvider(pluginID string) (ResourceProvider, error) {
	g.pluginsMu.RLock()
	defer g.pluginsMu.RUnlock()
	ps, ok := g.plugins[pluginID]
	if !ok || ps.provider == nil {
		return nil, apperror.PluginNotFound(pluginID)
	}
	return ps.provider, nil
}

func (g *generations) providerFeatures(ctx context.Context, pluginID string, provider ResourceProvider) (resource.FeatureSet, error) {
	g.pluginsMu.RLock()
	state := g.plugins[pluginID]
	if state != nil && state.featuresReady {
		features := state.features
		g.pluginsMu.RUnlock()
		return features, nil
	}
	g.pluginsMu.RUnlock()
	return resource.DetectFeatures(ctx, provider)
}

// ============================================================================
// Connection Management
// ============================================================================

func (c *controller) getConnections(pluginID string) []types.Connection {
	c.connsMu.RLock()
	defer c.connsMu.RUnlock()
	return c.connections[pluginID]
}

// VisitConnections calls visit with each connection that the plugins list, as the host holds it: with the keys and the
// sign-ins that no window reads. It is the host's own read, so it admits no one. visit keeps no pointer, changes nothing
// and calls nothing that lists.
func (c *controller) VisitConnections(visit func(pluginID string, connection *types.Connection)) {
	c.connsMu.RLock()
	defer c.connsMu.RUnlock()
	for pluginID, connections := range c.connections {
		for i := range connections {
			visit(pluginID, &connections[i])
		}
	}
}

func (c *controller) StartConnection(ctx context.Context, pluginID, connectionID string) (types.ConnectionStatus, error) {
	return c.startConnection(ctx, pluginID, connectionID, nil)
}

// startConnection is StartConnection, and the restart that a change of a connection's bindings asks for (RestartRunningConnection:
// restart is not nil, and the start is made only if the host still takes the connection to be running).
//
//nolint:funlen,gocognit,nonamedreturns // The start keeps the order of StartConnection, and its deferred completion observes the returned error.
func (c *controller) startConnection(
	ctx context.Context, pluginID, connectionID string, restart *restartGuard,
) (_result types.ConnectionStatus, retErr error) {
	defer c.notifyInventory()
	ctx, admissionErr := c.admit(ctx, "resource.StartConnection", invocation.Target{Provider: pluginID, Connection: connectionID})
	if admissionErr != nil {
		return _result, admissionErr
	}
	defer finishResource(ctx, &retErr)
	removals := c.comebacks.removalsOf(pluginID)
	// A start of the host follows a proof of a sign-in and is none.
	if !startsByItself(ctx) && (startsByPress(ctx) || c.LoginRefused(pluginID, connectionID) != nil) {
		defer func() {
			if retErr == nil && _result.Status == types.ConnectionStatusConnected {
				c.proveSignIn(pluginID, connectionID)
			}
		}()
	}
	if !isAgents(ctx) {
		defer c.agentStarts.waits(connectionCallKey{plugin: pluginID, connection: connectionID})()
	} else if agentStartOf(ctx) == nil && insideConnectionCall(ctx) == nil {
		return c.startForAgent(ctx, pluginID, connectionID)
	}
	// An agent does not sign in for a person: each try can run a login program.
	if isAgents(ctx) {
		if refusal := c.LoginRefused(pluginID, connectionID); refusal != nil && !c.loginGoodAgain(ctx, pluginID, connectionID) {
			return types.ConnectionStatus{}, resource.NewError(refusal.Code, "")
		}
	}
	// The host's bindings of the connection are read before the call is registered, with no lock held: the credential records are
	// called, and the registration is what every start and stop of this connection, and every profile transaction of its plugin,
	// waits for. What the read answered is kept for the attach step, which refuses the start with it (credential_hook.go).
	bindingsErr := c.loadCredentialBindings(ctx, pluginID, connectionID)
	known := c.LoginRefused(pluginID, connectionID)
	ctx, call, err := c.beginConnectionCall(ctx, pluginID, connectionID)
	if err != nil {
		return types.ConnectionStatus{}, err
	}
	// A window that heard that the start is under way asks again at a word of the host, and not every failure tells a status. It is told once the start is over.
	isUnderWay := false
	defer func() {
		if isUnderWay && (retErr != nil || !c.connectionStarted(pluginID, connectionID)) {
			c.emitConnectionSync(pluginID)
		}
	}()
	defer call.end()
	pressed := c.pressExpected(call.key)
	if pressed && restart == nil && !startsByPress(ctx) && !c.connectionStarted(pluginID, connectionID) {
		if refusal := c.LoginRefused(pluginID, connectionID); refusal != nil && refusal != known {
			return types.ConnectionStatus{}, resource.NewError(refusal.Code, "")
		}
		// A person's start follows, such as Start over once it ended the one before, and is for all that waited.
		return types.ConnectionStatus{Connection: nil, Status: types.ConnectionStatusPending, Error: "", Details: "", WaitsFor: "", ClientID: ""}, nil
	}
	// It is not cancelled when the start ends: what the provider made of it can live on.
	ctx, cancel := context.WithCancel(ctx)
	var standing *apperror.AppError
	if !pressed {
		standing = c.lastStartFailure(pluginID, connectionID)
	}
	run := runningStart{cancel: cancel, failed: standing, waits: new(atomic.Bool), login: new(atomic.Bool), answered: new(atomic.Bool)}
	// It runs before it is no longer expected: a page that asks between the two would hear that the connection is stopped.
	c.starting.Store(call.key, run)
	defer c.starting.Delete(call.key)
	_, isUnderWay = c.expected.LoadAndDelete(call.key)
	if restart != nil && !c.connectionStarted(pluginID, connectionID) {
		// A stop that was asked for since the change that wants this restart was applied wins: the connection is not started
		// again, and the caller is told so.
		restart.declined = true
		return _result, nil
	}
	if refusal := c.LoginRefused(pluginID, connectionID); refusal != nil && refusal != known && restart == nil {
		// A start that this one waited for was refused its login. Every window asks for one, and one answer is for all of them.
		return types.ConnectionStatus{}, resource.NewError(refusal.Code, "")
	}
	if refused := c.mayStart(pluginID, connectionID); refused != nil {
		return types.ConnectionStatus{}, refused
	}
	switch {
	case startsByItself(ctx):
		if refused := c.mayStartByItself(pluginID, connectionID); refused != nil {
			return types.ConnectionStatus{}, refused
		}
	case isAgents(ctx):
		if refused := c.mayStartForAgent(ctx, pluginID, connectionID); refused != nil {
			return types.ConnectionStatus{}, refused
		}
	case restart == nil && !startsByPress(ctx):
		// It says nothing of who asks, such as a call of a plugin, whose Retry goes past the pause and past no login.
		if refused := c.refusedOnce(pluginID, connectionID); refused != nil {
			return types.ConnectionStatus{}, refused
		}
		c.endStartPause(pluginID, connectionID)
	default:
		c.endStartPause(pluginID, connectionID)
	}
	isUnderWay = true
	reached := c.listedTarget(pluginID, connectionID)
	// Whether the start makes a client or joins the one that the host takes to be running is asked here, once. A start
	// that joins is no start to what is kept of a client: everything that a new client is owed asks joins.
	joins := c.connectionStarted(pluginID, connectionID)
	if !joins && standing == nil {
		c.tellStarting(pluginID, connectionID)
	}
	credentials, changing := c.hooks.installed()
	var changes []func()
	defer func() {
		for _, end := range changes {
			end()
		}
	}()
	// change ends what is kept of the connection's client: the metric streams, the signal sources and the questions.
	change := func() {
		if changing != nil {
			if release := changing(pluginID, connectionID); release != nil {
				changes = append(changes, release)
			}
		}
	}
	if !joins {
		change()
	}
	// endJoin is for a start that meant to join and finds the client gone or going: what is kept of it ends, and no start
	// joins it until one has made another.
	endJoin := func() {
		if !joins {
			return
		}
		joins = false
		c.forgetRunningClient(pluginID, connectionID)
		change()
	}
	ctx, span := tracer.Start(ctx, "resource.StartConnection")
	defer span.End()
	span.SetAttributes(attribute.String("plugin_id", pluginID), telemetryutil.ConnectionID(connectionID))
	startGeneration, startEpoch, err := c.captureBorrowableStart(pluginID, connectionID)
	if err != nil {
		if _, lifecycleErr := c.getLifecycle(ctx, pluginID); lifecycleErr != nil {
			return types.ConnectionStatus{}, lifecycleErr
		}
		return types.ConnectionStatus{}, err
	}
	provider, err := c.getLifecycle(ctx, pluginID)
	if err != nil {
		telemetryutil.RecordError(span, err)
		return types.ConnectionStatus{}, err
	}
	if err := c.checkBorrowableStart(ctx, pluginID, connectionID, startGeneration, startEpoch); err != nil {
		return types.ConnectionStatus{}, err
	}
	// Both plugin calls, the start below and the catalog admission after it, run
	// without the profile lock. A profile transaction of this plugin waits for call.end.
	// ctx is marked with this call, so a provider that issues such a transaction
	// with it gets an error instead of a wait for the very call it is inside.
	call.releaseProfiles()

	// The plugin holds the credential sources of the connection, and has acknowledged them, before it is asked to start
	// the connection, when it holds any and the connection is one that this controller lists or has sources for. A client of
	// the connection that runs on sources the attach replaces is stopped first, which moves the lifecycle epoch the start
	// goes on under. The step runs under this call's registration with no lock held (credential_hook.go).
	attachment := CredentialAttachmentNone
	if credentials != nil {
		var attachErr error
		startEpoch, attachment, attachErr = c.attachCredentialSources(
			ctx, credentials, startGeneration, provider, pluginID, connectionID, startEpoch, bindingsErr,
			// The attach is about to stop the client to replace its sources: what is kept of it ends first.
			endJoin,
		)
		if attachErr != nil {
			telemetryutil.RecordError(span, attachErr)
			c.publishStartFailure(ctx, pluginID, connectionID, startGeneration, startEpoch, attachErr)
			return types.ConnectionStatus{}, attachErr
		}
	}
	believed := attachment == CredentialAttachmentCurrent

	// held is the client that the start is to join, where the plugin names its clients.
	held := ""
	if joins {
		held = c.heldClient(pluginID, connectionID)
	}
	if agentStartOf(ctx) != nil {
		defer c.endAgentLogin(ctx, provider, pluginID, connectionID)
	}
	watching, watched := context.WithCancel(ctx)
	if readiness, ok := provider.(resource.ConnectionReadinessProvider); ok && !joins {
		go c.watchLogin(watching, readiness, pluginID, connectionID, run)
	}
	conn, err := provider.StartConnection(ctx, connectionID)
	watched()
	loginOpen := run.waits.Load()
	run.login.Store(false)
	run.answered.Store(err == nil && conn.Status == types.ConnectionStatusConnected)
	if ctx.Err() == nil && saysNothingOfTheClient(held, conn, err) {
		// Nothing is ended for an answer that may be older than the client that runs, or that never arrived: the plugin says
		// which client it has.
		conn, err = askWhichClient(ctx, provider, connectionID, conn, err)
	}
	if held != "" && conn.ClientID != "" && conn.ClientID != held {
		endJoin()
	}
	code := answeredFailureCode(conn.Status)
	if err != nil {
		code = resource.ErrorCode(err)
	}
	if (err != nil || conn.Status != types.ConnectionStatusConnected) && ctx.Err() == nil {
		// A client that a start was to join and that does not answer as connected is taken to be gone.
		endJoin()
	}
	if told := refusedTarget(credentials, pluginID, connectionID, code); told != "" {
		// The host refused the credential for the server that the connection points at, which the plugin knows as the access that is
		// denied, whether it fails the start with an error or answers a status: the start fails as an error does, and the person is told
		// what happened and what to do about it, in the host's words.
		err, code = resource.NewError(told, ""), told
	} else if refusedUnusable(credentials, pluginID, connectionID, code) {
		// The host could not serve a credential of the connection, which the plugin knows as a credential or an access that is required
		// and fails its start as unauthorized or forbidden: asked to sign in to the connection, the person would be told to do what
		// cannot help. The start fails as an error of the host's class does, which sends them to the credential. The class of the plugin's
		// own failure stays what the steps below read: that the plugin has no sources is what it said.
		err = resource.NewError(apperror.CodeCredentialUnusable, "")
	}
	if err != nil {
		c.dropBelievedCredentialSources(credentials, believed, startGeneration, pluginID, connectionID, code)
		telemetryutil.RecordError(span, err)
		// The plugin said nothing of the login itself, and the host is still asked for the start.
		if loginOpen && ctx.Err() == nil && code != unauthorizedCode && code != applyConflictCode && startGeneration.gone() {
			c.comebacks.unlessRemoved(pluginID, removals, func() { err = c.keepOpenLogin(pluginID, connectionID) })
		}
		c.publishStartFailure(ctx, pluginID, connectionID, startGeneration, startEpoch, err)
		c.distrustAttachedCredentialSources(attachment, startGeneration, pluginID, connectionID, code)
		return types.ConnectionStatus{}, err
	}
	// A start can end without an error and answer a status that is a failure (UNAUTHORIZED, FORBIDDEN,
	// FAILED and the like). It is a failed start like the one above: admitted, kept and announced in the
	// same place, with the public error of the status's class and nothing of the status's own text. The
	// host's refusal is its answer when the start is no longer admitted, as for any other result of a start.
	if code != "" {
		c.dropBelievedCredentialSources(credentials, believed, startGeneration, pluginID, connectionID, code)
		if refusal := c.publishAnsweredFailure(ctx, pluginID, connectionID, startGeneration, startEpoch, conn, code); refusal != nil {
			return types.ConnectionStatus{}, refusal
		}
		c.distrustAttachedCredentialSources(attachment, startGeneration, pluginID, connectionID, code)
		return c.displayedStatus(pluginID, conn), nil
	}
	if err := c.checkBorrowableStart(ctx, pluginID, connectionID, startGeneration, startEpoch); err != nil {
		return types.ConnectionStatus{}, err
	}

	if conn.Status == types.ConnectionStatusConnected && conn.Connection != nil {
		// Asked before the answer is written anywhere. A plugin that changes a connection by itself ends its client and says
		// nothing, so the client that the start was to join may be gone and this one new.
		if conn.Connection.ID == connectionID && c.clientReplaced(pluginID, connectionID, *conn.Connection, joins) &&
			(held == "" || conn.ClientID != held) {
			// The same ID is the same client, whatever it answers as its configuration.
			endJoin()
		}
		// A start that attached the credential sources of the connection, or found them current, says what the plugin holds
		// them under: the configuration of the client it made, which the plugin may have changed before the host was told. The
		// host's own list entry says what the host last heard, and is not that. It is recorded where the host has no record,
		// and never over one (rememberCredentialAttachment).
		if attachment != CredentialAttachmentNone && conn.Connection.ID == connectionID {
			c.rememberCredentialAttachment(pluginID, startGeneration, *conn.Connection)
		}
		// Stamp the refresh time so the frontend TTL check reflects the real state.
		conn.Connection.LastRefresh = time.Now()
		if conn.Connection.ExpiryTime == 0 {
			conn.Connection.ExpiryTime = types.ConnectionDefaultExpiryTime
		}
		c.connsMu.Lock()
		c.connections[pluginID] = upsertEffectiveConnectionStatus(c.connections[pluginID], *conn.Connection)
		c.connsMu.Unlock()
		c.connectionListChanged(pluginID)
	}

	if conn.Status == types.ConnectionStatusConnected {
		if _, _, err := c.admitConnectionCatalog(ctx, pluginID, resource.AccessRoute{Connection: connectionID}); err != nil {
			return types.ConnectionStatus{}, err
		}
		if conn.Connection != nil && conn.Connection.ID == connectionID {
			if err := c.commitBorrowableStart(ctx, pluginID, connectionID, startGeneration, startEpoch); err != nil {
				return types.ConnectionStatus{}, err
			}
			c.holdClient(pluginID, connectionID, conn.ClientID)
		}
	}
	// Required admission can retire persisted authority and advance its epoch.
	// Publish readiness before optional explicit connection-policy interests.
	connName := connectionID
	if conn.Connection != nil && conn.Connection.Name != "" {
		connName = conn.Connection.Name
	}
	// A start that answered without a failure ends the failure of an earlier one, before the event that
	// says so: CONNECTED, and also PENDING (a start in progress), DISCONNECTED and UNKNOWN (no client is
	// registered), which are not failures, record nothing and are published as they always were. The
	// connection then reads as its provider reports it, as it does after every start that answers.
	c.forgetStartFailure(pluginID, connectionID)
	var lost *ConnectionStatusPayload
	if conn.Status == types.ConnectionStatusConnected {
		lost = c.healthTrack(pluginID, connectionID)
	} else {
		c.healthUntrack(pluginID, connectionID)
	}
	if lost != nil {
		// The start joined the live client and asked nothing of the server: the loss stands until a check says otherwise.
		lost.Name = connName
		c.emitConnectionStatus(*lost)
		// The answer says so too: a window that takes the returned status as the state must not turn the connection green.
		conn.Status = types.ConnectionStatusFailed
	} else if joins && conn.Status == types.ConnectionStatusConnected && c.windowsToldConnected(pluginID, connectionID) {
		// The start joined the client that the windows were told of, as every call of an agent's does. A status would have
		// them drop what they show of it. They read their list again.
		c.emitConnectionSync(pluginID)
	} else {
		c.emitConnectionStatus(ConnectionStatusPayload{
			PluginID:     pluginID,
			ConnectionID: connectionID,
			Status:       string(conn.Status),
			Name:         connName,
			Error:        nil,
			Since:        nil,
		})
	}
	if conn.Status == types.ConnectionStatusConnected {
		c.keepFirstTarget(pluginID, connectionID, reached)
		if joins {
			c.askRefused(pluginID, connectionID, false)
		} else {
			c.newClientReady(pluginID, connectionID, startGeneration)
		}
	}

	return c.displayedStatus(pluginID, conn), nil

}

// clientReplaced says that a start that was to join answers a connection configured otherwise than the one its client was
// made for: the start made another client. A start that joins none, and one whose client was replaced, keep what they
// answered for the next to compare with. It is kept here and not read from the host's list, which a failed load empties and
// which may have been read again since the client was made.
func (g *generations) clientReplaced(pluginID, connectionID string, answered types.Connection, joins bool) bool {
	g.pluginsMu.Lock()
	defer g.pluginsMu.Unlock()
	state := g.plugins[pluginID]
	if state == nil {
		return false
	}
	made, known := state.clientConfigs[connectionID]
	replaced := joins && known && !resource.SameConnectionClientConfig(made, answered)
	if !joins || replaced {
		if state.clientConfigs == nil {
			state.clientConfigs = make(map[string]types.Connection)
		}
		state.clientConfigs[connectionID] = resource.CloneConnection(answered)
	}
	return replaced
}

// saysNothingOfTheClient says that what a start answered is no word about the client that runs: no answer of the plugin
// arrived, the plugin says that the start was overtaken, or the answer names another client than held, the one that the
// start was to join. A failure that the plugin answers for the client that runs, as a refused login, is a word about it,
// and so is an answer of a plugin that names no client.
func saysNothingOfTheClient(held string, answer types.ConnectionStatus, startErr error) bool {
	if startErr == nil {
		return held != "" && answer.ClientID != "" && answer.ClientID != held
	}
	var answered *resource.ResourceOperationError
	return !errors.As(startErr, &answered) || answered.Code == hostGraphCancelledCode
}

// startingAskedEvery is how often the plugin is asked for a client that it still starts.
const startingAskedEvery = 250 * time.Millisecond

// askWhichClient is what stands for such an answer once the plugin's state is read, under a time limit of its own. A
// client that the plugin names as running stands, unless the answer is of that very client. Where the plugin says that
// none is connected, that stands for an answer that says one is. A read that fails, and a plugin that names no client,
// leave the answer as it was. While the plugin starts one it is asked again: a start that it does not end in that time failed.
func askWhichClient(
	ctx context.Context, provider resource.ConnectionLifecycle, connectionID string, answer types.ConnectionStatus, startErr error,
) (types.ConnectionStatus, error) {
	readiness, ok := provider.(resource.ConnectionReadinessProvider)
	if !ok {
		return answer, startErr
	}
	reading, cancel := context.WithTimeout(ctx, healthProbeTimeout)
	defer cancel()
	running, err := readiness.GetConnectionStatus(reading, connectionID)
	for err == nil && running.Status == types.ConnectionStatusPending {
		select {
		case <-reading.Done():
		case <-time.After(startingAskedEvery):
			running, err = readiness.GetConnectionStatus(reading, connectionID)
		}
		if err != nil || reading.Err() != nil {
			if startErr == nil {
				startErr = resource.NewError("TIMEOUT", "")
			}
			return answer, startErr
		}
	}
	switch {
	case err != nil:
		return answer, startErr
	case running.Status != types.ConnectionStatusConnected:
		if startErr == nil {
			return running, nil
		}
		return answer, startErr
	case running.ClientID == "" || startErr == nil && running.ClientID == answer.ClientID:
		return answer, startErr
	}
	return running, nil
}

// heldClient is the ID of the client that the host takes to run for a connection, empty where the plugin named none.
func (g *generations) heldClient(pluginID, connectionID string) string {
	g.pluginsMu.RLock()
	defer g.pluginsMu.RUnlock()
	if state := g.plugins[pluginID]; state != nil {
		return state.clientIDs[connectionID]
	}
	return ""
}

func (g *generations) holdClient(pluginID, connectionID, clientID string) {
	g.pluginsMu.Lock()
	defer g.pluginsMu.Unlock()
	state := g.plugins[pluginID]
	if state == nil {
		return
	}
	if state.clientIDs == nil {
		state.clientIDs = make(map[string]string)
	}
	state.clientIDs[connectionID] = clientID
}

// forgetRunningClient takes a connection out of those the host takes to have a client that runs: the next start makes one.
func (g *generations) forgetRunningClient(pluginID, connectionID string) {
	g.pluginsMu.Lock()
	defer g.pluginsMu.Unlock()
	if state := g.plugins[pluginID]; state != nil {
		delete(state.borrowableStarts, connectionID)
	}
}

// newClientReady opens for a connection's new client what waited for one.
func (c *controller) newClientReady(pluginID, connectionID string, generation *pluginState) {
	// A new client is asked for everything: what it refuses is asked again from now.
	c.forgetRefusedAsking(pluginID, connectionID)
	c.refusedDue(pluginID, connectionID, false)
	c.startConnectionUpdatesAfterReady(pluginID, resource.AccessRoute{Connection: connectionID})
	// A scope watch the plugin refused for want of a started connection opens again now.
	c.scopeWatches.connectionReady(pluginID, connectionID)
	// So does a source that failed while the connection was stopped. The start does not wait for the sessions: one is locked while its stream closes.
	go func() {
		if c.healthNow(pluginID, connectionID) == healthAnswers {
			c.sources.connectionHeard(pluginID, connectionID, true, false, false)
		}
	}()
	// What is recorded of the connection is decided now that it is connected.
	c.graphIngest.Load().connectionReady(pluginID, connectionID)
	c.checkHost.Load().connectionReady(pluginID, connectionID, generation)
}

func (c *controller) Endings(ask actions.EndWindow) *actions.Endings {
	return actions.NewEndings(c.Hub, ask)
}

func (c *controller) StopConnection(ctx context.Context, pluginID, connectionID string) (types.Connection, error) {
	conn, err := c.stopConnection(ctx, pluginID, connectionID)
	if err == nil {
		c.tellStopped(pluginID, connectionID)
	}
	return conn, err
}

// stopConnection is StopConnection, and the end of a connection that moved, which is told as that.
//
//nolint:nonamedreturns // Its deferred completion observes the returned error.
func (c *controller) stopConnection(ctx context.Context, pluginID, connectionID string) (_ types.Connection, retErr error) {
	defer c.notifyInventory()
	ctx, admissionErr := c.admit(ctx, "resource.StopConnection", invocation.Target{Provider: pluginID, Connection: connectionID})
	if admissionErr != nil {
		return types.Connection{}, admissionErr
	}
	defer finishResource(ctx, &retErr)
	c.retireConnectionCalls(pluginID, connectionID)
	stops := c.credentialStops()
	ctx, call, err := c.beginConnectionCall(ctx, pluginID, connectionID)
	if err != nil {
		return types.Connection{}, err
	}
	defer call.end()
	if release := c.beginMetricConnectionChange(pluginID, connectionID); release != nil {
		defer release()
	}
	ctx, span := tracer.Start(ctx, "resource.StopConnection")
	defer span.End()
	span.SetAttributes(attribute.String("plugin_id", pluginID), telemetryutil.ConnectionID(connectionID))
	provider, err := c.getLifecycle(ctx, pluginID)
	if err != nil {
		telemetryutil.RecordError(span, err)
		return types.Connection{}, err
	}
	releaseObservation, err := c.fenceStoppedRoute(nil, pluginID, connectionID, call.releaseProfiles)
	if err != nil {
		return types.Connection{}, err
	}
	defer releaseObservation()

	conn, err := c.stopNative(ctx, provider, pluginID, connectionID)
	if err != nil {
		telemetryutil.RecordError(span, err)
		return types.Connection{}, err
	}
	if stops != nil {
		stops.ConnectionStopped(pluginID, connectionID)
	}
	return conn, nil
}

// stopNative is what a stop does once the route is fenced and the profile lock is let go: it closes the source interests of
// the connection, asks the provider to stop it, and tells the list and the windows that it is disconnected. A start that
// replaces the sources of a running client runs it too (stopFromStart).
func (c *controller) stopNative(
	ctx context.Context, provider resource.ConnectionLifecycle, pluginID, connectionID string,
) (types.Connection, error) {
	// What the ingest wrote of the connection is reset as stopped before its sources close, so that the history says why.
	c.graphIngest.Load().connectionStopped(pluginID, connectionID)
	c.checkHost.Load().connectionStopped(pluginID, connectionID)
	c.sources.closeConnectionInterests(pluginID, connectionID)

	conn, err := provider.StopConnection(ctx, connectionID)
	if err != nil {
		return types.Connection{}, err
	}

	// Clear LastRefresh so the frontend TTL check shows disconnected.
	conn.LastRefresh = time.Time{}
	c.connsMu.Lock()
	c.connections[pluginID] = upsertEffectiveConnectionStatus(c.connections[pluginID], conn)
	c.connsMu.Unlock()
	// The connection was told to the writers when it stopped, before the plugin said what it is now: they list it as it is now.
	c.connectionListChanged(pluginID)

	c.forgetStartFailure(pluginID, connectionID)
	c.healthUntrack(pluginID, connectionID)
	status := types.ConnectionStatusDisconnected
	if c.FirstStartRuns(pluginID, connectionID) && !c.connectionHeld(pluginID, connectionID) {
		status = types.ConnectionStatusPending // It is stopped for the start that this is of, or that follows.
	}
	c.emitConnectionStatus(ConnectionStatusPayload{
		PluginID:     pluginID,
		ConnectionID: connectionID,
		Status:       string(status),
		Name:         cmp.Or(conn.Name, c.connectionNameOf(pluginID, connectionID), connectionID),
		Error:        nil,
	})

	return c.shown(pluginID, conn), nil
}

func (c *controller) CheckConnection(ctx context.Context, pluginID, connectionID string) (_result types.ConnectionStatus, retErr error) {
	ctx, admissionErr := c.admit(ctx, "resource.CheckConnection", invocation.Target{Provider: pluginID, Connection: connectionID})
	if admissionErr != nil {
		return _result, admissionErr
	}
	defer finishResource(ctx, &retErr)
	ctx, span := tracer.Start(ctx, "resource.CheckConnection",
		trace.WithAttributes(telemetrykeys.AttrProbeWorkload.String(telemetrykeys.ProbeWorkloadInteractive)))
	defer span.End()
	span.SetAttributes(attribute.String("plugin_id", pluginID), telemetryutil.ConnectionID(connectionID))
	generation, provider, err := c.lifecycleGeneration(ctx, pluginID)
	if err != nil {
		telemetryutil.RecordError(span, err)
		return types.ConnectionStatus{}, err
	}

	asked := c.healthEntryOf(pluginID, connectionID)
	// As long as the host's own check. A login that waits for a person is told by then, and one that waited longer would count as a server that does not answer.
	probing, cancel := context.WithTimeout(ctx, healthProbeTimeout)
	status, err := provider.CheckConnection(probing, connectionID)
	cancel()
	status, err = c.duringLogin(healthKey{pluginID, connectionID}, status, err)
	c.healthObserveCheck(pluginID, connectionID, asked, status, err)
	// "Not found" of a started connection is a lookup that failed (healthFindingOf): a window that was told so would drop what it read.
	if asked != nil && status.Status == types.ConnectionStatusNotFound {
		status.Status = types.ConnectionStatusUnavailable
	}
	c.noteReplaced(pluginID, connectionID, err)
	if asked == nil && err == nil && status.Status == types.ConnectionStatusConnected && c.LoginRefused(pluginID, connectionID) != nil {
		c.forgetRefusal(pluginID, connectionID) // The list lost it for a while, and its client takes the login.
		c.proveSignIn(pluginID, connectionID)
	}
	if err != nil {
		telemetryutil.RecordError(span, err)
		c.logger.Errorw(
			ctx,
			"RPC failed",
			"op",
			"CheckConnection",
			"pluginID",
			pluginID,
			"connection_id",
			connectionID,
			"errorClass",
			telemetryutil.ErrorClass(err),
		)
		c.checkConnectionError(pluginID, generation, err)
		return types.ConnectionStatus{}, err
	}
	return c.displayedStatus(pluginID, status), nil

}

func (c *controller) LoadConnections(ctx context.Context, pluginID string) ([]types.Connection, error) {
	return c.loadConnections(ctx, pluginID, false, loadForPerson(c, c.loadConfiguredConnections))
}

// loadConnections is LoadConnections, with the choice of what a failed load does to the list the host holds (see
// loadConfiguredConnections), and of load, which reads the list.
//
//nolint:nonamedreturns // Deferred finishResource classifies the returned error.
func (c *controller) loadConnections(
	ctx context.Context, pluginID string, keepList bool,
	load func(context.Context, string) ([]types.Connection, error),
) (_result []types.Connection, retErr error) {
	defer c.notifyInventory()
	ctx, admissionErr := c.admit(ctx, "resource.LoadConnections", invocation.Target{Provider: pluginID})
	if admissionErr != nil {
		return nil, admissionErr
	}
	defer finishResource(ctx, &retErr)
	ctx, span := tracer.Start(ctx, "resource.LoadConnections")
	defer span.End()
	span.SetAttributes(attribute.String("plugin_id", pluginID))
	if keepList {
		ctx = context.WithValue(ctx, keepListKey{}, true)
	}
	conns, err := load(ctx, pluginID)
	if err != nil {
		telemetryutil.RecordError(span, err)
		return nil, err
	}
	c.retainLastKnownMetadata(pluginID, conns)
	return c.displayed(pluginID, conns), nil
}

func (c *controller) ListConnections(ctx context.Context, pluginID string) (_result []types.Connection, retErr error) {
	ctx, end := h3StartOperation(ctx, "resource.ListConnections", attribute.String("plugin_id", pluginID))
	defer end(&retErr)
	ctx, admissionErr := c.admit(ctx, "resource.ListConnections", invocation.Target{Provider: pluginID})
	if admissionErr != nil {
		return _result, admissionErr
	}
	defer finishResource(ctx, &retErr)
	// The cache may not exist yet during plugin startup. An empty collection
	// is valid both before discovery and when no connections are configured.
	conns := c.displayed(pluginID, c.getConnections(pluginID))
	slices.SortFunc(conns, func(a, b types.Connection) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
	return conns, nil

}

func (c *controller) ListAllConnections(ctx context.Context) (_result map[string][]types.Connection, retErr error) {
	ctx, end := h3StartOperation(ctx, "resource.ListAllConnections")
	defer end(&retErr)
	ctx, admissionErr := c.admit(ctx, "resource.ListAllConnections", invocation.Target{})
	if admissionErr != nil {
		return _result, admissionErr
	}
	defer finishResource(ctx, &retErr)
	c.connsMu.RLock()
	listed := maps.Clone(c.connections)
	c.connsMu.RUnlock()
	// Each list is a copy that says the names a person gave: a reader cannot race the cache.
	result := make(map[string][]types.Connection, len(listed))
	for pluginID, connections := range listed {
		result[pluginID] = c.displayed(pluginID, connections)
	}
	return result, nil

}

// ReadingConnections are the running plugins whose first list of connections has not come yet. A window says so of them, and
// not that they have none.
//
//nolint:nonamedreturns // Deferred finishResource classifies the returned error.
func (c *controller) ReadingConnections(ctx context.Context) (_ []string, retErr error) {
	var target invocation.Target
	ctx, admissionErr := c.admit(ctx, "resource.ReadingConnections", target)
	if admissionErr != nil {
		return nil, admissionErr
	}
	defer finishResource(ctx, &retErr)
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	reading := []string{}
	for pluginID, state := range c.plugins {
		if state.reading.Load() {
			reading = append(reading, pluginID)
		}
	}
	slices.Sort(reading)
	return reading, nil
}

func (c *controller) GetAllConnectionStates(ctx context.Context) (map[string][]ConnectionState, error) {
	return c.readConnectionStates(ctx, "", false)
}

// DiscoverConnectionStates is the host's availability view, not the window's
// inventory, which says of each connection without a state why. A plugin that cannot report its states contributes
// no ready connections. A call may ask about just its own plugin.
func (c *controller) DiscoverConnectionStates(ctx context.Context, pluginID string) (map[string][]ConnectionState, error) {
	return c.readConnectionStates(ctx, pluginID, true)
}

func (c *controller) readConnectionStates(ctx context.Context, only string, discovery bool) (map[string][]ConnectionState, error) {
	ctx, cancel := context.WithTimeout(ctx, connectionInventoryTimeout)
	defer cancel()
	ctx, end := h3StartOperation(ctx, "resource.GetAllConnectionStates",
		telemetrykeys.AttrProbeWorkload.String(telemetrykeys.ProbeWorkloadInventory))
	var target invocation.Target
	ctx, err := c.admit(ctx, "resource.GetAllConnectionStates", target)
	defer end(&err)
	if err != nil {
		return nil, err
	}
	states, err := c.collectConnectionStates(ctx, only, discovery)
	if err == nil {
		err = ctx.Err()
	}
	finishResource(ctx, &err)
	if err != nil {
		return nil, err
	}
	return states, nil
}

// collectConnectionStates reads the plugins beside each other, each under its own time: one that does not answer, or answers an
// error, costs its own rows. A window then reads them as failed, and the host's availability view does without that plugin, as
// without any that could not say its states. A caller that the host refuses fails the whole read.
func (c *controller) collectConnectionStates(ctx context.Context, only string, discovery bool) (map[string][]ConnectionState, error) {
	var lists map[string]connectionList
	if only != "" {
		held := c.getConnections(only)
		lists = map[string]connectionList{only: {connections: held, unread: false}}
	} else {
		lists = c.knownConnectionLists()
	}

	read := connectionRead{ctrl: c, discovery: discovery, limit: connectionReadTimeout}
	read.leaveOut(ctx, lists)
	if only != "" {
		read.limit = connectionInventoryTimeout - time.Second // It holds up nobody, so the plugin has nearly all of the read.
	}
	// A failure of the whole read ends the reads of the other plugins: it is told at once.
	ctx, giveUp := context.WithCancel(ctx)
	defer giveUp()
	var (
		reads   sync.WaitGroup
		mu      sync.Mutex
		failure error
	)
	result := make(map[string][]ConnectionState, len(lists))
	for pluginID, list := range lists {
		reads.Go(func() {
			states, err := read.plugin(ctx, pluginID, list)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				result[pluginID] = states
			case failure == nil && (!discovery || ctx.Err() != nil):
				failure = err
				giveUp()
			}
		})
	}
	reads.Wait()
	if failure != nil {
		return nil, failure
	}
	for pluginID := range result {
		// A stop ends the process long before it lets go of the plugin.
		if generation := read.generation(pluginID); generation == nil || generation.ctx.Err() != nil {
			delete(result, pluginID) // It was stopped, or is being stopped, since it was read.
		}
	}
	return result, nil
}

// leaveOut takes from lists the plugins that a read of the states asks nothing. A plugin that is still reading its
// connections has said none yet: the host's availability view (data sources, agents) does without it, as without any that could
// not say its states. A row of a plugin that no longer runs, which a start or a stop that is answered after the plugin's end
// can write, is nobody's: it would fail the read of every other plugin, so it is taken from the list of the host, and said.
func (read connectionRead) leaveOut(ctx context.Context, lists map[string]connectionList) {
	c := read.ctrl
	var left []string
	// A plugin cannot start while this is held, so what is taken from the list is none of a new one.
	c.pluginsMu.RLock()
	for pluginID := range lists {
		switch state := c.plugins[pluginID]; {
		case state == nil:
			c.connsMu.Lock()
			for _, row := range c.connections[pluginID] {
				left = append(left, pluginID, row.ID)
			}
			// An empty list is the one that a plugin's init made: its start goes on with it.
			if len(c.connections[pluginID]) != 0 {
				delete(c.connections, pluginID)
			}
			c.connsMu.Unlock()
			delete(lists, pluginID)
		case read.discovery && state.reading.Load():
			delete(lists, pluginID)
		}
	}
	c.pluginsMu.RUnlock()
	for i := 0; i < len(left); i += 2 {
		c.logger.Warnw(ctx, "a connection of a plugin that no longer runs was still listed", "pluginID", left[i], "connection_id", left[i+1])
	}
}

// connectionRead is one read of the states: a window's, or the host's availability view (discovery).
type connectionRead struct {
	ctrl      *controller
	discovery bool
	// limit is what one plugin has of the read.
	limit time.Duration
}

// plugin is the states of what the host lists of one plugin. A plugin that does not say them in time fails a discovery, and for
// a window has its rows say so.
func (read connectionRead) plugin(ctx context.Context, pluginID string, list connectionList) ([]ConnectionState, error) {
	c := read.ctrl
	reading, cancel := context.WithTimeout(ctx, read.limit)
	defer cancel()
	process := read.generation(pluginID)
	conns := c.displayed(pluginID, list.connections)
	states := make([]ConnectionState, 0, len(conns))
	isSilent := false
	var unanswered types.Connection

	// conns is the list with the names people gave said (displayed), index for index: where a name differs, the source's is
	// the one a window offers to give back.
	for i, conn := range conns {
		cs, isAnswered, err := read.ask(ctx, reading, pluginID, conn, isSilent)
		if !isAnswered && !isSilent {
			isSilent, unanswered = true, conn
			// A start that began while the plugin was asked is answered without it.
			cs, isAnswered, err = read.ask(ctx, reading, pluginID, conn, isSilent)
		}
		// What a process that has ended, or is ending, answers is no word of the plugin.
		if !isAnswered || err != nil && !read.discovery && ctx.Err() == nil && read.isOver(pluginID, process) {
			cs, err = read.silent(pluginID, conn), nil
		}
		// A window is told on the row why it has no state, so that one connection that fails hides no other one.
		if err != nil && !read.discovery && ctx.Err() == nil {
			cs, err = read.failed(ctx, pluginID, conn, err)
		}
		if err != nil {
			return nil, err
		}
		if !read.isKnown(pluginID, conn.ID) && !read.isOver(pluginID, process) {
			continue // A list that came during the read is without it. The end of the process, which empties the list, says nothing of it.
		}
		if source := list.connections[i].Name; source != conn.Name {
			cs.SourceName = source
		}

		cs.Held = c.connectionHeld(pluginID, conn.ID)
		cs.ListUnread = list.unread
		states = append(states, cs)
	}
	if isSilent {
		read.followSilence(pluginID, unanswered)
	} else if !read.discovery {
		read.followErrors(pluginID, states)
	}
	return states, nil
}

// errorPause is the first pause before the rows that a plugin answered an error for are asked again; each next one is twice as long.
const errorPause = time.Second

// followErrors asks a plugin again for the rows that say that it did not say their state, all of them in one pass after the
// other for silenceFollowTimeout, and has the windows read again when a pass is answered for one of them. A read without such a
// row is answered in full: it ends the asking, and the next error is followed again.
func (read connectionRead) followErrors(pluginID string, states []ConnectionState) {
	c := read.ctrl
	generation := read.generation(pluginID)
	if generation == nil {
		return
	}
	var failed []types.Connection
	for i := range states {
		if states[i].Unanswered {
			failed = append(failed, states[i].Connection)
		}
	}
	if failed == nil {
		generation.silenceFollowed.Store(false)
		return
	}
	read.follow(generation, func(ctx context.Context) {
		isAnswered := func(conn types.Connection) bool {
			one, done := context.WithTimeout(ctx, connectionReadTimeout)
			defer done()
			_, err := read.state(one, pluginID, conn)
			return err == nil
		}
		for pause := time.Duration(0); len(failed) != 0; pause = max(pause+pause, errorPause) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(pause):
			}
			if !generation.silenceFollowed.Load() {
				return
			}
			asked := len(failed)
			if failed = slices.DeleteFunc(failed, isAnswered); len(failed) < asked {
				c.emitConnectionSync(pluginID)
			}
		}
	})
}

// follow runs ask in the background, under the plugin's process and for silenceFollowTimeout at most, unless the plugin is
// followed already.
func (read connectionRead) follow(generation *pluginState, ask func(context.Context)) {
	if !generation.silenceFollowed.CompareAndSwap(false, true) {
		return
	}
	read.ctrl.background.start(func(quit context.Context) {
		ctx, cancel := context.WithTimeout(invocation.HostContext(generation.ctx), silenceFollowTimeout)
		defer cancel()
		defer context.AfterFunc(quit, cancel)()
		ask(ctx)
	})
}

// failed is what a window is told of a connection whose plugin answered an error for its state: the error, unless the host knows
// a failure that says more. Of one that starts the host knows it itself. An error says that the host refuses the caller.
func (read connectionRead) failed(ctx context.Context, pluginID string, conn types.Connection, cause error) (ConnectionState, error) {
	c := read.ctrl
	target := invocation.Target{Provider: pluginID, Connection: conn.ID, ResourceType: "", Object: "", Action: "", Scope: nil}
	if _, refused := c.admit(ctx, "resource.GetConnectionStatus", target); refused != nil {
		var none ConnectionState
		return none, refused
	}
	request, _ := invocation.FromContext(ctx)
	state := ConnectionState{ //nolint:exhaustruct // Nothing more is known.
		Connection: conn, Readiness: types.ConnectionStatusFailed, Unanswered: true, ReadinessError: apperror.ForResource(cause, request.ID()),
		Resources: map[string]string{}, ResourceCounts: map[string]resource.Count{},
	}
	if c.startIsOpen(pluginID, conn.ID) {
		state.Unanswered = false
		c.withStart(pluginID, &state)
		return state, nil
	}
	// A failure that is known says more, such as that a person has to sign in.
	c.withStartFailure(pluginID, &state)
	if refused := c.LoginRefused(pluginID, conn.ID); refused != nil {
		state.ReadinessError = refused
	}
	if c.lastStartFailure(pluginID, conn.ID) != nil && !c.connectionStarted(pluginID, conn.ID) {
		state.Unanswered = false // The start failed, whatever the plugin would say: nothing of it runs.
	}
	// A loss that is known says more than the error.
	if c.connectionStarted(pluginID, conn.ID) && !c.connectionHeld(pluginID, conn.ID) {
		running := ConnectionState{Connection: conn, Readiness: types.ConnectionStatusConnected} //nolint:exhaustruct // Only its health is asked.
		if c.withHealth(pluginID, &running); running.ReadinessError != nil {
			state.ReadinessError, state.ReadinessSince, state.Unanswered = running.ReadinessError, running.ReadinessSince, false
		}
	}
	state.MoveID, state.Moved = c.move(pluginID, conn.ID)
	state.MoveCause, state.Reaches = c.moveCause(pluginID, conn.ID), reachedNoun(conn)
	return state, nil
}

// ask asks for the state of a connection within reading, the plugin's time, of which isSilent says that it is used up.
// The second result is false where the plugin did not say the state in time. A first start is answered without asking the
// plugin, so it is also where that time is used up: with a moment of its own, so that a start that ended meanwhile is not
// waited for.
func (read connectionRead) ask(
	ctx, reading context.Context, pluginID string, conn types.Connection, isSilent bool,
) (ConnectionState, bool, error) {
	c := read.ctrl
	asking, done := reading, context.CancelFunc(func() {})
	if isSilent {
		var unasked ConnectionState
		if !c.startIsOpen(pluginID, conn.ID) {
			return unasked, false, nil
		}
		asking, done = context.WithTimeout(ctx, changingPause)
	}
	defer done()
	state, err := read.state(asking, pluginID, conn)
	until, _ := asking.Deadline()
	// By the clock: a plugin that was told the deadline can report it before the timer of the host has fired.
	return state, err == nil || read.discovery || ctx.Err() != nil || time.Now().Before(until), err
}

// state is the state of a connection. One that is changing, which for a load lasts until the list has come, cannot be read:
// a window's read asks again, so that a change that ends in time costs no row, and one that does not costs no more than a
// plugin that says nothing.
func (read connectionRead) state(ctx context.Context, pluginID string, conn types.Connection) (ConnectionState, error) {
	for {
		state, err := read.ctrl.connectionState(ctx, pluginID, conn)
		if read.discovery || !errors.Is(err, errRouteChanging) && !errors.Is(err, errRouteChanged) {
			return state, err
		}
		select {
		case <-ctx.Done():
			return state, err
		case <-time.After(changingPause):
		}
	}
}

// isOver says that the process of the plugin that was asked has ended or is ending.
func (read connectionRead) isOver(pluginID string, process *pluginState) bool {
	c := read.ctrl
	c.pluginsMu.RLock()
	isRetired := process == nil || c.plugins[pluginID] != process || process.provider == nil || process.ctx.Err() != nil
	c.pluginsMu.RUnlock()
	return isRetired || process.backend != nil && process.backend.Exited()
}

// isKnown says that the connection is in the host's list, or was in the one that a failure emptied.
func (read connectionRead) isKnown(pluginID, connectionID string) bool {
	c := read.ctrl
	c.connsMu.RLock()
	defer c.connsMu.RUnlock()
	return slices.ContainsFunc(c.lastListedLocked(pluginID, c.connections[pluginID]), hasID(connectionID))
}

// silent is what the host says of a connection whose plugin did not say its state: what it knows itself. One that it takes to
// be running says that the plugin did not answer, unless a loss is known of it; one that is not in
// the host's list is not known; any other is not connected. Both say why their last start failed.
func (read connectionRead) silent(pluginID string, conn types.Connection) ConnectionState {
	c := read.ctrl
	var state ConnectionState
	state.Connection, state.Readiness = conn, types.ConnectionStatusDisconnected
	state.Resources, state.ResourceCounts = make(map[string]string), make(map[string]resource.Count)
	switch {
	case !c.connectionListed(pluginID, conn.ID):
		state.Readiness = types.ConnectionStatusUnknown
		c.withStartFailure(pluginID, &state)
	case c.connectionStarted(pluginID, conn.ID) && !c.connectionHeld(pluginID, conn.ID):
		state.Readiness = types.ConnectionStatusConnected
		c.withHealth(pluginID, &state)
		if state.Readiness == types.ConnectionStatusConnected {
			failure := apperror.ForResource(resource.NewError(providerErrorCode, ""), "")
			failure.Detail, failure.Err = pluginSilent, nil
			state.Readiness, state.ReadinessError, state.Unanswered = types.ConnectionStatusFailed, failure, true
		}
	default:
		c.withStartFailure(pluginID, &state)
	}
	state.MoveID, state.Moved = c.move(pluginID, conn.ID)
	state.MoveCause, state.Reaches = c.moveCause(pluginID, conn.ID), reachedNoun(conn)
	return state
}

// generation is the process of the plugin that runs now, or nil.
func (read connectionRead) generation(pluginID string) *pluginState {
	c := read.ctrl
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	return c.plugins[pluginID]
}

// followSilence asks a plugin that did not answer a window once more, with longer to do it, and has the windows read again when
// it does: a connection that is well is checked without a word, so nothing else would correct the rows. It is done once until a
// read of the plugin is answered in full, so that one that is always slow is not read over and over.
func (read connectionRead) followSilence(pluginID string, conn types.Connection) {
	c := read.ctrl
	generation := read.generation(pluginID)
	if generation == nil {
		return
	}
	read.follow(generation, func(ctx context.Context) {
		// A change is waited out: the load that makes it need not tell the windows when it is over.
		if _, err := read.state(ctx, pluginID, conn); err == nil {
			c.emitConnectionSync(pluginID)
		}
	})
}

// connectionList is what the host knows of the connections of a plugin: those in its list, then those of
// the one that a failure emptied. unread: no list stands that the plugin gave, so that there may be others.
type connectionList struct {
	connections []types.Connection
	unread      bool
}

// knownConnectionLists leaves out a plugin of which the host has read no list and knows no connection: an empty list would
// tell a window that every connection its tabs name is gone.
func (c *controller) knownConnectionLists() map[string]connectionList {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	c.connsMu.RLock()
	defer c.connsMu.RUnlock()
	lists := make(map[string]connectionList, len(c.connections))
	for pluginID, held := range c.connections {
		_, lost := c.lostConnections[pluginID]
		state := c.plugins[pluginID]
		list := connectionList{
			connections: c.lastListedLocked(pluginID, held),
			unread:      lost || state == nil || state.unlistedLocked(),
		}
		if len(list.connections) != 0 || !list.unread {
			lists[pluginID] = list
		}
	}
	return lists
}

// connectionState snapshots registration before attempting any active-source
// catalog/watch work. The outer generation fence covers both observations. The plugin is not asked of a connection that
// is not in the host's list: nothing is done on it until it is listed again, so it is not said to be connected.
func (c *controller) connectionState(ctx context.Context, pluginID string, conn types.Connection) (ConnectionState, error) {
	var state ConnectionState
	state.Connection, state.Readiness = conn, types.ConnectionStatusUnknown
	state.Resources, state.ResourceCounts = make(map[string]string), make(map[string]resource.Count)
	ctx, err := c.admit(ctx, "resource.GetConnectionStatus", invocation.Target{Provider: pluginID, Connection: conn.ID})
	if err != nil {
		return state, err
	}
	provider, generation, ctx, cleanup, err := c.operationGeneration(ctx, pluginID, resource.AccessRoute{Connection: conn.ID})
	if err != nil {
		return state, err
	}
	defer cleanup()
	// A plugin can be silent until the start is over. The list is read now: a change that a read waited out can have taken the
	// connection from it.
	if c.connectionListed(pluginID, conn.ID) && !c.startIsOpen(pluginID, conn.ID) {
		if err = c.observeConnection(ctx, pluginID, provider, generation, &state); err != nil {
			return state, err
		}
	}
	if err = c.currentGeneration(ctx, pluginID, generation); err != nil {
		return state, err
	}
	c.withStart(pluginID, &state)
	return state, nil
}

func (c *controller) startIsOpen(pluginID, connectionID string) bool {
	return c.FirstStartRuns(pluginID, connectionID) && !c.connectionHeld(pluginID, connectionID)
}

// withStart says what the host itself knows of the connection: its start, the last failure, its health and its move.
func (c *controller) withStart(pluginID string, state *ConnectionState) {
	id := state.Connection.ID
	if c.startIsOpen(pluginID, id) {
		// The plugin may know nothing of the start yet, and why the last one failed is no word of this one.
		state.Readiness, state.ReadinessError = types.ConnectionStatusPending, nil
		if failed := c.StandingFailure(pluginID, id); failed != nil {
			state.Readiness, state.ReadinessError = types.ConnectionStatusFailed, failed
		}
		if c.startWaitsForLogin(pluginID, id) {
			state.Pending = pendingLogin
		}
	} else {
		c.withStartFailure(pluginID, state)
		c.withHealth(pluginID, state)
	}
	state.MoveID, state.Moved = c.move(pluginID, id)
	state.MoveCause, state.Reaches = c.moveCause(pluginID, id), reachedNoun(state.Connection)
}

// observeConnection asks the plugin how the connection stands, and what it reads in it once it is connected.
func (c *controller) observeConnection(ctx context.Context, pluginID string, provider ResourceProvider, generation *pluginState, state *ConnectionState) error {
	features, err := c.providerFeatures(ctx, pluginID, provider)
	if err != nil {
		return err
	}
	unavailable := func(err error) {
		request, _ := invocation.FromContext(ctx)
		state.ReadinessError = apperror.ForResource(err, request.ID())
	}
	if !features.Has(resource.FeatureConnectionReadiness) {
		unavailable(resource.NewError("UNSUPPORTED", "Registered connection state is unavailable."))
		return nil
	}
	readiness, ok := provider.(resource.ConnectionReadinessProvider)
	if !ok {
		return resource.NewError("INVALID_REQUEST", "Provider advertised an unavailable connection readiness trait.")
	}
	status, err := readiness.GetConnectionStatus(ctx, state.Connection.ID)
	if err != nil {
		if resource.ErrorCode(err) == "UNSUPPORTED" {
			unavailable(err)
			return nil
		}
		return err
	}
	switch status.Status {
	case types.ConnectionStatusDisconnected, types.ConnectionStatusPending, types.ConnectionStatusConnected, types.ConnectionStatusFailed:
		state.Readiness = status.Status
	default:
		return resource.NewError("INVALID_REQUEST", "Provider returned an invalid registered connection state.")
	}
	if err := c.currentGeneration(ctx, pluginID, generation); err != nil {
		return err
	}
	if state.Readiness != types.ConnectionStatusConnected || !features.Has(resource.FeatureSourceSessions) {
		return nil
	}
	summary, err := c.GetSourceStates(ctx, pluginID, resource.AccessRoute{Connection: state.Connection.ID})
	if err != nil {
		return err
	}
	for resourceType, source := range summary.Types {
		state.Resources[resourceType] = source.State
		state.ResourceCounts[resourceType] = source.Count
		state.TotalResources++
		switch source.State {
		case "following", "finished":
			state.SyncedCount++
		case "failed":
			state.ErrorCount++
		}
	}
	return nil
}

func (c *controller) GetConnection(ctx context.Context, pluginID, connectionID string) (_result types.Connection, retErr error) {
	ctx, end := h3StartOperation(
		ctx,
		"resource.GetConnection",
		attribute.String("plugin_id", pluginID),
		telemetryutil.ConnectionID(connectionID),
	)
	defer end(&retErr)
	ctx, admissionErr := c.admit(ctx, "resource.GetConnection", invocation.Target{Provider: pluginID, Connection: connectionID})
	if admissionErr != nil {
		return _result, admissionErr
	}
	defer finishResource(ctx, &retErr)
	c.connsMu.RLock()
	conns, ok := c.connections[pluginID]
	c.connsMu.RUnlock()
	if !ok {
		return types.Connection{}, apperror.New(apperror.TypeConnectionNotFound, http.StatusNotFound,
			"No connections", fmt.Sprintf("Plugin '%s' has no connections configured.", pluginID))
	}
	for _, conn := range conns {
		if conn.ID == connectionID {
			// The list keeps what a connection reaches, and what it says of its sign-in, for the host to compare; nothing else reads them.
			conn.Target, conn.UnpromptedSignIn = "", ""
			return conn, nil
		}
	}
	return types.Connection{}, apperror.ConnectionNotFound(pluginID, connectionID)

}

func (c *controller) ScopeValues(ctx context.Context, pluginID string, route resource.AccessRoute, dimension string) (_result []string, retErr error) {
	ctx, end := h3StartOperation(
		ctx,
		"resource.ScopeValues",
		attribute.String("plugin_id", pluginID),
		telemetryutil.ConnectionID(route.Connection),
	)
	defer end(&retErr)
	ctx, err := c.admit(ctx, "resource.ScopeValues", scopeValuesInvocationTarget(pluginID, route, dimension))
	if err != nil {
		return nil, err
	}
	defer finishResource(ctx, &retErr)
	provider, generation, ctx, cleanup, err := c.operationGeneration(ctx, pluginID, route)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	browser, ok := provider.(resource.ScopeValuesProvider)
	if !ok {
		return nil, resource.NewError("UNSUPPORTED", "Scope value discovery is not supported.")
	}
	_, catalog, err := c.routeCatalog(ctx, pluginID, route)
	if err != nil {
		return nil, err
	}
	return c.readScopeValues(ctx, pluginID, route, dimension, browser, generation, catalog, nil)
}

func scopeValuesInvocationTarget(pluginID string, route resource.AccessRoute, dimension string) invocation.Target {
	var target invocation.Target
	target.Provider, target.Connection = pluginID, route.Connection
	target.Scope = map[string]string{"dimension": dimension}
	return target
}

// A matching revision alone does not establish matching catalog capabilities.
func (c *controller) readScopeValues(ctx context.Context, pluginID string, route resource.AccessRoute, dimension string, browser resource.ScopeValuesProvider, generation *pluginState, catalog resource.Catalog, plan *estateInventoryCatalog) ([]string, error) {
	if !declaresScopeDimension(catalog, dimension) {
		return nil, resource.NewError("UNSUPPORTED", "Scope discovery dimension is not declared on this route.")
	}
	ctx = resource.WithCatalogRevision(ctx, catalog.Revision)
	var share *estateInventoryShare
	var key estateInventoryValuesKey
	if plan != nil && plan.share != nil && plan.mark.fingerprinted {
		if grant, ok := estateInventoryGrant(ctx, browser, route); ok {
			share = plan.share
			key.estateInventoryCatalogKey = estateInventoryCatalogKey{generation: generation.generationID, epoch: plan.admission.epoch.Epoch, grant: grant}
			key.catalog, key.dimension = plan.mark.digest, dimension
		}
	}
	values, err := share.readValues(ctx, generation.ctx, key, func(ctx context.Context) ([]string, error) {
		return browser.ScopeValues(ctx, route, dimension)
	})
	if err != nil {
		return nil, err
	}
	if err := c.currentGeneration(ctx, pluginID, generation); err != nil {
		return nil, err
	}
	return values, nil
}

// ============================================================================

// ============================================================================
// Background Listeners
// ============================================================================

// listenForConnectionEvents watches for external connection changes.
//
// NOTE: No span wraps the entire stream — it runs for the plugin lifetime.
// Instead, each refresh a notification triggers gets a short-lived span
// (syncWatchedConnections) so that connection discovery is observable
// without bloating Tempo.
func (c *controller) listenForConnectionEvents(ctx context.Context, pluginID string, provider resource.ConnectionBrowser, generation *pluginState) {
	c.logger.Infow(ctx, "connection event listener started", "pluginID", pluginID)
	connStream := make(chan []types.Connection, streamChannelBuffer)

	errCh := make(chan error, 1)
	go func() {
		errCh <- provider.WatchConnections(ctx, connStream)
	}()

	// A change whose list did not come in time is not told again, so it is asked again here.
	pace := listingPace{first: c.profiles.wait(ctx), last: 0}
	asking, pause := ctx, time.Duration(0)
	var again <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			c.logger.Infow(ctx, "connection event listener stopped", "pluginID", pluginID, "reason", "shutdown")
			return
		case err := <-errCh:
			if err != nil && ctx.Err() == nil {
				telemetry.RecordPluginStreamEvent(ctx, pluginID, "watch", "closed_error")
				c.logger.Warnw(ctx, "connection watch failed", "pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
				c.triggerCrashRecovery(pluginID, generation, err, "connection")
			}
			return
		case _, ok := <-connStream:
			if !ok {
				if ctx.Err() == nil {
					telemetry.RecordPluginStreamEvent(ctx, pluginID, "watch", "closed_error")
					c.logger.Warnw(ctx, "connection watch closed", "pluginID", pluginID)
				}
				return
			}
			pace.last, asking = 0, ctx
		case <-again:
		}
		again = nil
		sync := func(ctx context.Context) error {
			return c.syncWatchedConnections(ctx, pluginID, provider, generation)
		}
		var (
			gaveWay bool
			err     error
		)
		if pace.last == 0 {
			err = sync(asking)
		} else {
			gaveWay, err = pace.try(asking, sync) // Asked again, with longer to answer than any other has.
		}
		if !gaveWay && errors.Is(err, errListingTimeout) {
			pause, asking = pace.again(ctx)
		}
		if gaveWay || errors.Is(err, errListingTimeout) {
			again = time.After(pause)
		}
	}
}

// syncWatchedConnections refreshes a plugin's connections after a watch
// notification, under one short-lived resource.ConnectionSync span for the
// refresh: the span is a ListConnections round trip and its publication, not
// a watch frame.
func (c *controller) syncWatchedConnections(ctx context.Context, pluginID string, provider resource.ConnectionBrowser, generation *pluginState) error {
	_, span := tracer.Start(ctx, "resource.ConnectionSync",
		trace.WithAttributes(
			attribute.String("plugin_id", pluginID),
		))
	defer span.End()
	// Queued frames are notifications, not current configuration proof.
	// Fetch current source facts under the same profile transaction fence.
	conns, err := c.refreshWatchedConnections(ctx, pluginID, provider, generation)
	if err != nil {
		c.logger.Errorw(
			ctx,
			"connection snapshot refresh failed",
			"pluginID",
			pluginID,
			"errorClass",
			telemetryutil.ErrorClass(err),
		)
		telemetryutil.RecordError(span, err)
		return err
	}
	span.SetAttributes(attribute.Int("connection_count", len(conns)))
	return nil
}

// PromoteDependencyStart restores the user's normal auto-connect policy once
// an explicitly requested plugin adopts an already-running dependency backend.
func (c *controller) PromoteDependencyStart(pluginID string) {
	c.pluginsMu.Lock()
	state := c.plugins[pluginID]
	promote := state != nil && state.suppressAutoConnect && state.ctx != nil && state.ctx.Err() == nil
	if promote {
		state.suppressAutoConnect = false
	}
	c.pluginsMu.Unlock()
	if !promote {
		return
	}
	c.connsMu.RLock()
	connections := append([]types.Connection(nil), c.connections[pluginID]...)
	c.connsMu.RUnlock()
	c.scheduleAutoConnect(pluginID, connections, types.ConnectionAutoConnectTriggerPluginStart)
}

func (c *controller) scheduleAutoConnect(
	pluginID string,
	conns []types.Connection,
	trigger types.ConnectionAutoConnectTrigger,
) {
	c.pluginsMu.RLock()
	state := c.plugins[pluginID]
	suppressed := state != nil && state.suppressAutoConnect
	c.pluginsMu.RUnlock()
	if suppressed {
		return
	}
	for _, conn := range conns {
		conn := conn
		auto := conn.Lifecycle.AutoConnect
		if auto == nil {
			continue
		}
		if !auto.Enabled {
			continue
		}
		if !slices.Contains(auto.Triggers, trigger) {
			continue
		}

		if trigger == types.ConnectionAutoConnectTriggerPluginStart &&
			c.FirstStartRuns(pluginID, conn.ID) {
			continue // The host brings it back already.
		}

		signature := autoConnectConnectionSignature(conn)
		if !c.shouldAttemptAutoConnect(pluginID, conn.ID, signature, auto.Retry) {
			continue
		}

		c.background.start(func(quit context.Context) {
			c.logger.Infow(quit, "auto-connect attempt starting",
				"pluginID", pluginID,
				"connectionID", conn.ID,
				"trigger", string(trigger),
			)

			status, err := c.startByItself(quit, pluginID, conn.ID)
			if quit.Err() != nil {
				return // The quit ended it: nothing to tell of.
			}
			if err != nil {
				telemetryutil.LogError(context.Background(), c.logger, logging.LevelWarn, "auto-connect attempt failed", err,
					"pluginID", pluginID, "connection_id", conn.ID, "trigger", string(trigger))
				return
			}
			if status.Status != types.ConnectionStatusConnected {
				c.logger.Warnw(quit, "auto-connect attempt did not connect",
					"pluginID", pluginID,
					"connection_id", conn.ID,
					"trigger", string(trigger),
					"status", string(status.Status),
					"details", status.Details,
					"error", status.Error,
				)
				return
			}
			c.logger.Infow(quit, "auto-connect attempt succeeded",
				"pluginID", pluginID,
				"connectionID", conn.ID,
				"trigger", string(trigger),
			)
		})
	}
}

func (c *controller) shouldAttemptAutoConnect(
	pluginID string,
	connectionID string,
	signature string,
	retry types.ConnectionAutoConnectRetry,
) bool {
	c.autoConnectMu.Lock()
	defer c.autoConnectMu.Unlock()

	if retry == "" {
		retry = types.ConnectionAutoConnectRetryNone
	}

	key := pluginID + "::" + connectionID
	prevSig, ok := c.autoConnectAttempts[key]

	switch retry {
	case types.ConnectionAutoConnectRetryOnChange:
		if ok && prevSig == signature {
			return false
		}
	case types.ConnectionAutoConnectRetryNone:
		fallthrough
	default:
		if ok {
			return false
		}
	}

	c.autoConnectAttempts[key] = signature
	return true
}

func (c *controller) clearAutoConnectAttempts(pluginID string) {
	prefix := pluginID + "::"
	c.autoConnectMu.Lock()
	defer c.autoConnectMu.Unlock()
	for key := range c.autoConnectAttempts {
		if strings.HasPrefix(key, prefix) {
			delete(c.autoConnectAttempts, key)
		}
	}
}

func autoConnectConnectionSignature(conn types.Connection) string {
	payload := struct {
		Name        string                    `json:"name"`
		Description string                    `json:"description"`
		Avatar      string                    `json:"avatar"`
		Data        map[string]any            `json:"data"`
		Labels      map[string]any            `json:"labels"`
		Lifecycle   types.ConnectionLifecycle `json:"lifecycle"`
	}{
		Name:        conn.Name,
		Description: conn.Description,
		Avatar:      conn.Avatar,
		Data:        conn.Data,
		Labels:      conn.Labels,
		Lifecycle:   conn.Lifecycle,
	}

	b, err := json.Marshal(payload)
	if err != nil {
		return conn.ID
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ============================================================================
// Error Handling
// ============================================================================

// isConnectionError returns true if the error indicates the plugin process is unreachable.
func isConnectionError(err error) bool {
	// A ResourceOperationError means the plugin responded over gRPC.
	// The error describes a downstream problem (e.g. cluster unreachable),
	// NOT a plugin process crash.
	var roe *resource.ResourceOperationError
	if errors.As(err, &roe) {
		return false
	}

	s, ok := status.FromError(err)
	if !ok {
		msg := err.Error()
		return strings.Contains(msg, "connection refused") || strings.Contains(msg, "EOF")
	}
	return s.Code() == codes.Unavailable || s.Code() == codes.Internal
}

// checkConnectionError triggers crash recovery if the error is a connection error. generation is the plugin state that
// the failed call was made on.
func (g *generations) checkConnectionError(pluginID string, generation *pluginState, err error) {
	if isConnectionError(err) {
		g.triggerCrashRecovery(pluginID, generation, err, "rpc")
	}
}

// triggerCrashRecovery invokes the crash callback once for each generation of a plugin, with the backend of the
// generation that failed, which may no longer be the one the plugin runs.
// The "plugin/crash" event is emitted by HandlePluginCrash (the callback)
// to avoid duplicate notifications when multiple listeners detect the same crash.
func (g *generations) triggerCrashRecovery(pluginID string, generation *pluginState, err error, listener string) {
	g.logger.Errorw(context.Background(), "plugin event stream died — plugin process may have crashed",
		"pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err), "listener", listener)

	if generation != nil && g.onCrashCallback != nil {
		generation.crashOnce.Do(func() {
			g.pluginsMu.RLock()
			current := g.plugins[pluginID] == generation
			g.pluginsMu.RUnlock()
			if current {
				g.onProcessLost(pluginID) // Now, before a start that joins finds the client gone. The death itself is the manager's to tell.
			}
			go g.onCrashCallback(pluginID, generation.backend)
		})
	}
}
