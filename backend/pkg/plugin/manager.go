package plugin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/devserver"
	pluginexec "github.com/omniviewdev/omniview/backend/pkg/plugin/exec"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	pluginlogs "github.com/omniviewdev/omniview/backend/pkg/plugin/logs"
	pluginmetric "github.com/omniviewdev/omniview/backend/pkg/plugin/metric"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/networker"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/pluginlog"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/rail"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/settings"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	hostsettings "github.com/omniviewdev/omniview/backend/pkg/settings"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/views"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/releasechannel"
	"github.com/omniviewdev/omniview/internal/telemetry"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

const (
	MaxPluginSize = 1024 * 1024 * 1024 // 1GB
)

// TelemetryEnvConfig contains only plugin-facing settings and receiver capability.
type TelemetryEnvConfig struct {
	// Level is the host's effective consent level (off, local, crash, error or
	// all); empty passes none.
	Level             string
	Enabled           bool
	OTLPEndpoint      string
	AuthToken         string
	ClientID          string
	Profiling         bool
	PyroscopeEndpoint string
	Cleanup           func()
	// LogLevel is the minimum plugin log level (debug|info|warn|error); empty
	// leaves the plugin default. A plugin restart is required to apply a change.
	LogLevel string
}

// sensitivePattern matches tokens, long hex/base64 strings, and other
// potentially sensitive values that should not appear in crash reports.
var sensitivePattern = regexp.MustCompile(
	`(?i)` +
		`(?:token|password|secret|key|auth|credential|bearer)\s*[:=]\s*\S+` + // key=value pairs
		`|[A-Za-z0-9+/]{40,}={0,2}` + // long base64 strings
		`|[0-9a-f]{32,}`, // long hex strings
)

// sanitizeLogMessage redacts sensitive-looking patterns in a log message.
func sanitizeLogMessage(msg string) string {
	return sensitivePattern.ReplaceAllString(msg, "[REDACTED]")
}

// Manager manages the lifecycle and registration of plugins.
type Manager interface {
	Initialize(ctx context.Context) error
	Run(ctx context.Context)
	Shutdown()
	// KillProcesses ends every plugin process of this host at once, for a quit that is abandoned: none of them outlives the app.
	KillProcesses()

	InstallInDevMode() (*config.PluginMeta, error)
	InstallDevPluginFromPath(path string) (plugintypes.PluginInfo, error)
	UnlinkDevPlugin(id string) (plugintypes.PluginInfo, error)
	InstallFromPathPrompt(context.Context, InstallApproval) (*config.PluginMeta, error)
	InstallPluginFromPath(path string) (*config.PluginMeta, error)
	InstallPluginVersion(pluginID string, version string) (*config.PluginMeta, error)
	InstallRegistryRelease(pluginID string, selection RegistryRelease) (*config.PluginMeta, error)
	PickNewLocalPlugin() (*LocalPluginPreview, error)
	InstallNewLocalPlugin(token string) error

	LoadPlugin(id string, opts *LoadPluginOptions) (plugintypes.PluginInfo, error)
	ReloadPlugin(id string) (plugintypes.PluginInfo, error)
	UnloadPlugin(id string) error
	StopDevPlugin(id string) error
	ReloadManagedPlugin(ctx context.Context, id, source, generation string) error
	RetryFailedPlugin(id string) (plugintypes.PluginInfo, error)
	UninstallPlugin(id string) (plugintypes.PluginInfo, error)

	// ListKeptPluginFiles is what recoveries of interrupted installations set aside and that is still there.
	ListKeptPluginFiles() ([]plugintypes.KeptPluginFiles, error)
	// DeleteKeptPluginFiles deletes what was set aside of one plugin, on a person's word.
	DeleteKeptPluginFiles(id string) error
	// ResolveInterruptedInstall ends an installation that was cut off and that the start held the plugin back on, as a person chose: restore puts back the version
	// it replaced, and otherwise the plugin is removed. Its files are kept either way.
	ResolveInterruptedInstall(id string, restore bool) (plugintypes.PluginInfo, error)
	SetPluginEnabled(id string, enabled bool) (plugintypes.PluginInfo, error)

	GetPlugin(id string) (plugintypes.PluginInfo, error)
	// PluginEnabled says whether the plugin is turned on, and whether it is installed. It reads no file.
	PluginEnabled(id string) (bool, bool)
	ListPlugins() []plugintypes.PluginInfo
	ListThemeFamilies() ThemeFamiliesSnapshot
	PreviewRegistryTheme(ctx context.Context, pluginID string, selection RegistryThemeSelection) ([]json.RawMessage, error)
	// ThemeAppearance reads the confirmed policy without copying colors.
	ThemeAppearance(id string) ThemeMaterialPolicy
	// BuiltinTheme is the built-in theme that stands for id where only those can be drawn, of the scheme if it is set.
	BuiltinTheme(id, scheme string) string
	ConfirmThemeAppearance(id, revision string, selection hostsettings.ThemeSelection, admitted bool) bool
	ReportThemeRefusals(ownerID, revision string, refusals []ThemeVariantRefusal)
	// GetRailLayout, MoveRailEntry and SetRailEntryHidden are the order of the window's rail (manager_rail.go): one for every window, kept by the host.
	GetRailLayout() (rail.Layout, error)
	MoveRailEntry(id, before string) (rail.Layout, error)
	SetRailEntryHidden(id string, hidden bool) (rail.Layout, error)
	GetInstalledPluginReadme(id string, revision string) (string, error)
	ReadExtensionAsset(id, generation, role string) (string, error)
	actions.CommandResolver
	// PluginIcon is the image a plugin declares for itself, for the host's asset handler; never a Wails method.
	PluginIcon(id string) (IconImage, error)
	GetPluginMeta(id string) (config.PluginMeta, error)
	// Installed says whether a plugin of the id is installed, also one that this launch did not load; never a Wails method.
	Installed(id string) bool
	// HasUnbackedUI reports whether an enabled plugin runs window code with no backend of its own.
	HasUnbackedUI() bool
	// RefusedPluginIDs are the ids of the installed plugins that the ID rule refuses, for the MCP relay's quarantine of saved grants; never a Wails method.
	RefusedPluginIDs() ([]string, error)
	// SettleRefusedIDs is the MCP relay saying that the grants these refused IDs could have owned are quarantined in its saved document; never a Wails method.
	SettleRefusedIDs(ids []string)
	// NotRunning are the plugins that are turned on and held back because they do not fit this build, or wait for one that does not, for the MCP relay; never a Wails method.
	NotRunning() map[string]plugintypes.Held
	ListPluginMetas() []config.PluginMeta
	GetPluginProfilingStatuses() []PluginProfilingStatus
	// PluginProfilingURL returns the base URL of one running plugin's profiler, or an error that
	// says why it has none (the slowness capture fetches the plugin's profiles from it).
	PluginProfilingURL(ctx context.Context, pluginID string) (string, error)
	GetPluginProcesses() []PluginProcessInfo
	DiagnosticsTargets() []telemetry.PluginDiagnosticsTarget
	// SensitiveLiterals gathers the literals running plugins have seen, for the report scrubber only; never a Wails method.
	SensitiveLiterals(ctx context.Context) []string
	// UITelemetry is a running plugin's validated telemetry.ui declaration, for the host's frontend ingest; never a Wails method.
	UITelemetry(id string) *config.UITelemetrySpec

	ListAvailablePlugins() ([]registry.AvailablePlugin, error)
	SearchPlugins(query, category, sort string) ([]registry.AvailablePlugin, error)
	GetPluginReadme(pluginID string) (string, error)
	GetPluginVersions(pluginID string) ([]registry.VersionInfo, error)
	GetPluginReleaseState(pluginID string) (PluginReleaseState, error)
	GetPluginChannelVersions(pluginID, channel string) ([]registry.VersionInfo, error)
	InstallPluginChannelVersion(pluginID, channel, version string) (*config.PluginMeta, error)
	ListPluginUpdates(ctx context.Context) PluginUpdates
	TakeUnreadSetups() map[string]string
	// WindowLoadRefusal says why a window may not load the plugin by itself; nil when it may.
	WindowLoadRefusal(id string) error
	GetPluginReviews(pluginID string, page int) ([]registry.Review, error)
	GetPluginDownloadStats(pluginID string) (*registry.DownloadStats, error)
	GetPluginReleaseHistory(pluginID string) ([]registry.VersionInfo, error)
	GetBuiltinRegistryReleaseHistory(ctx context.Context, pluginID, channel string, page int) (RegistryReleaseHistory, error)

	HandlePluginCrash(pluginID string, backend plugintypes.PluginBackend)

	SetDevServerChecker(checker DevServerChecker)
	SetDevServerManager(mgr *devserver.DevServerManager)
	SetPluginLogManager(mgr *pluginlog.Manager)
	SetPluginStateReleaser(release func(pluginID string))
	SetPrepareReplace(prepare func(ctx context.Context, pluginID, verb, do string) (func(), error), whenIdle func(pluginID string) (func(), int, int, <-chan struct{}))
	AddUninstallObserver(observer UninstallObserver)
	// SetVisualPacks loads every running plugin's declared visual packs into the derived store. Native composition only.
	SetVisualPacks(engine *derived.Engine)
	// SetCheckPacks loads running plugins' declared checks into the checks engine, and tells changed of each plugin whose
	// checks were loaded or unloaded. Native composition only.
	SetCheckPacks(engine *checks.Engine, changed func(pluginID string))
	// SetViewFiles loads the view files of running plugins into store, and tells changed of each revision of it.
	SetViewFiles(store *views.Store, changed func(revision uint64))
	// CheckPackReport answers why checks of a plugin were not loaded and the documents of the ones that were.
	CheckPackReport(id string) CheckPackReport
	// SetCredentialRecords wires the registry of every bind to the credentials that users enter by hand, which are kept in
	// these records; StoredCredentials is the host-internal API of them, nil before.
	SetCredentialRecords(records *CredentialRecords)
	StoredCredentials() *StoredCredentials
	// IssuedCredentials is the host-internal API of the credentials that plugins issue (credential_issued.go), nil before
	// SetCredentialRecords; the credential service reads it, and it is not a Wails method.
	IssuedCredentials() *IssuedCredentials
	// CredentialFactsSource is the value-free facts of the credentials, which the writers of the host graph read.
	resource.CredentialFactsSource
	// SetCredentialBinding, ClearCredentialBinding and CredentialBindings are the host-internal API of the bindings of a plugin's
	// connections to the credentials that its slots take (credential_binding.go): none of them is a Wails method.
	SetCredentialBinding(
		ctx context.Context, pluginID, connectionID, slot string, id credentialhost.CredentialID, apply BindingApply,
	) (BindingOutcome, error)
	ClearCredentialBinding(ctx context.Context, pluginID, connectionID, slot string, apply BindingApply) (BindingOutcome, error)
	CredentialBindings(ctx context.Context, pluginID, connectionID string) ([]CredentialBinding, error)
	// CheckCredentialBinding says whether a binding of the plugin's slot to the host's credential would be admitted now, as
	// SetCredentialBinding admits it, and changes nothing: the credential service asks it before it puts a grant to a person, so that nobody
	// is asked for a binding that the host would refuse (credential_binding.go).
	CheckCredentialBinding(ctx context.Context, pluginID, slot string, id credentialhost.CredentialID) error
	// CredentialDeclarations is what the plugin's bind pinned of the credential types that a user enters for it and of the slots of its
	// connections, as a form needs them: the credential service reads it (credential_declarations.go), and it is not a Wails method.
	CredentialDeclarations(pluginID string) CredentialDeclarations
	// VisitConnections calls visit with each connection that the plugins list, which the credential service computes its
	// suggestions from (credential_suggest.go): it is not a Wails method.
	VisitConnections(visit func(pluginID string, connection *types.Connection))
	// CredentialIssuers is what the plugins that run declare of issuers, with whether the host serves each (credential_declarations.go):
	// the credential service reads it, and it is not a Wails method.
	CredentialIssuers() []CredentialIssuer
	// ResetCredentialStore erases every stored credential and every binding of every plugin, with the files that the host keeps beside
	// the store (credential_reset.go), and answers whether the reset began, which is whether anything may have changed, and the leases of
	// issuers that revoke that it could not confirm revoked first, and the error. The credential service is its one caller, and it is not a
	// Wails method.
	ResetCredentialStore(ctx context.Context) (CredentialStoreReset, error)
}

// NewManager returns a new plugin manager.
func NewManager(
	logger logging.Logger,
	stateRoot *appstate.ScopedRoot,
	pluginsRoot *appstate.ScopedRoot,
	resourceController resource.Controller,
	settingsController settings.Controller,
	execController pluginexec.Controller,
	networkerController networker.Controller,
	logsController pluginlogs.Controller,
	logsV2Controller plugintypes.Controller,
	metricController pluginmetric.Controller,
	signalsController plugintypes.Controller,
	boundary *invocation.Boundary,
	managers map[string]plugintypes.PluginManager,
	settingsProvider pkgsettings.Provider,
	registryClient *registry.Client,
	telemetryConfigFn func(string) (TelemetryEnvConfig, error),
	catalog *Catalog,
) Manager {
	pluginPprofEnabled := false
	if settingsProvider != nil {
		enabled, err := settingsProvider.GetBool("developer.plugin_pprof_enabled")
		pluginPprofEnabled = err == nil && enabled
	}
	pm := &pluginManager{
		catalog:       catalog,
		ctx:           nil, // set by Initialize or Run
		logger:        logger,
		stateRoot:     stateRoot,
		pluginsRoot:   pluginsRoot,
		extensionsOff: extensionStartupDisabled(),
		recordsMu:     sync.RWMutex{},
		records:       make(map[string]*plugintypes.PluginRecord),
		connlessControllers: map[capability.Capability]plugintypes.Controller{ //nolint:exhaustive // The capabilities whose controllers start by name, with no connection; the others have no controller here.
			capability.Settings:  settingsController,
			capability.Exec:      execController,
			capability.Networker: networkerController,
			capability.Log:       logsController,
			capability.LogV2:     logsV2Controller,
			capability.Metric:    metricController,
			capability.Signals:   signalsController,
		},
		connfullControllers: map[capability.Capability]plugintypes.LifecycleController{ //nolint:exhaustive // Resource is the one capability whose controller owns connections.
			capability.Resource: resourceController,
		},
		managers:           managers,
		settingsProvider:   settingsProvider,
		registryClient:     registryClient,
		devServerCheck:     nil, // set by SetDevServerChecker
		devServerMgr:       nil, // set by SetDevServerManager
		pidTracker:         NewPIDTracker(stateRoot),
		healthChecker:      nil, // set by Run
		pluginLogMgr:       nil, // set by SetPluginLogManager
		pluginStateRelease: nil, // set by SetPluginStateReleaser
		prepareReplace:     nil, // set by SetPrepareReplace
		replaceWhenIdle:    nil, // set by SetPrepareReplace
		startupEraseBudget: 0,   // zero: defaultStartupUninstallBudget
		uninstallObservers: nil, // set by AddUninstallObserver
		boundSecretChanged: nil, // set by OnBoundSecretChange
		backendFactory:     nil, // tests only
		telemetryConfigFn:  telemetryConfigFn,
		pluginPprofEnabled: pluginPprofEnabled,
		emitter:            resource.NoopEmitter{},
		pluginOpsMu:        sync.Mutex{},
		pluginOpsLocks:     make(map[string]*sync.Mutex),
		localSelectionsMu:  sync.Mutex{},
		localSelections:    nil,
		registrySettingsMu: sync.Mutex{},
		railOnce:           sync.Once{},
		rail:               nil, // made by railStore
		railSettled:        atomic.Bool{},
	}
	if source, ok := resourceController.(interface {
		SetFatalTransportCallback(func(string, plugintypes.PluginBackend, func(func()) bool))
	}); ok {
		source.SetFatalTransportCallback(pm.markFatalSourceTransport)
	}
	if logger != nil {
		lifecycle.SetLogger(logger.Named("lifecycle"))
	}
	if reading, ok := resourceController.(resourceReading); ok {
		pm.resources = reading
	}
	pm.configureConnectionSharing(resourceController, boundary)
	pm.configureCredentialSources(resourceController)
	return pm
}

// DevServerChecker allows the plugin manager to check if a plugin is managed
// by the dev server system.
type DevServerChecker interface {
	IsManaged(pluginID string) bool
}

// pluginManager is the concrete implementation.
type pluginManager struct {
	// lent holds the grants between running plugins (lentBetween), by the ids of the borrower and the owner.
	lent      sync.Map
	ctx       context.Context
	logger    logging.Logger
	stateRoot *appstate.ScopedRoot // scoped to ~/.omniview (for state files)
	// safeStart is set for one launch after a crash loop (SetSafeStart): Initialize loads no plugin.
	safeStart   atomic.Bool
	pluginsRoot *appstate.ScopedRoot // scoped to ~/.omniview/plugins
	// unbackedSeen says that a plugin with window code and no backend has been enabled since the app started.
	unbackedSeen        atomic.Bool
	recordsMu           sync.RWMutex
	records             map[string]*plugintypes.PluginRecord
	catalog             *Catalog
	icons               iconCache                                 // the icons the host has described; its own lock
	extensionInstalls   map[string]*extensionInstall              // recordsMu; bound to one runtime state machine
	resources           resourceReading                           // the host's own reading of the resources its windows show
	extensionsOff       bool                                      // startup-only emergency override
	pendingArchiveState map[string]*plugintypes.PluginStateRecord // recordsMu protects durable preimages until archive commit

	// recordsMu protects running family sources and renderer admission.
	themeOwners          map[string]*runningThemeOwner
	themeCatalogRevision string
	retiredThemePaint    map[string]struct{} // recordsMu; revoke these variant and parent receipts before publishing new paint
	themePaintMu         sync.RWMutex        // serializes receipt I/O across stores; never acquire while holding recordsMu

	linkedThemeWatches   map[string]*linkedThemeWatch // recordsMu protects linked theme lifetimes
	themeWatchesClosed   bool                         // recordsMu; shutdown does not admit new watchers
	themeProblemsChanged func(string)                 // set with the dev server manager before the host starts
	connlessControllers  map[capability.Capability]plugintypes.Controller
	connfullControllers  map[capability.Capability]plugintypes.LifecycleController
	settingsProvider     pkgsettings.Provider
	registryClient       *registry.Client
	registries           *registrySet
	syncResults          pluginSyncResults
	noUpdateCheck        sync.Map // registry source stamps without the batch update check, for this run
	managers             map[string]plugintypes.PluginManager
	devServerCheck       DevServerChecker
	devServerMgr         managedDevServers
	refusedIDs           map[string]struct{} // ids the ID rule refuses: installed, found before any plugin loads, and pending in the ledger; guarded by recordsMu
	refusedPending       map[string]struct{} // the ledger: ids of uninstalled refused plugins the relay has not settled; guarded by recordsMu
	refusedScanned       bool                // the ledger was read and the plugin directories listed; until then the refused ids are unknown; guarded by recordsMu
	refusedLedgerRead    bool                // the ledger was read, so writing it loses no id; guarded by recordsMu
	refusedLedgerErr     error               // non-nil while the ledger of refused ids cannot be read: the ids are unknown and the ledger is not written; guarded by recordsMu
	syncLedgerDir        func() error        // syncs the directory that holds the ledger after it is renamed into place; nil: the state root
	pidTracker           *PIDTracker
	healthChecker        *HealthChecker
	// leftoverBound bounds the wait of a start for a plugin process that a host which died left (recoverOnceGone); nil is leftoverProcessGrace. leftoverWaits counts those waits.
	leftoverBound      func(context.Context) (context.Context, context.CancelFunc)
	leftoverWaits      sync.WaitGroup
	leftoverEnd        func(context.Context, devcontract.ProcessIdentity) error // waits for such a process to end; nil: devsession.AwaitProcessEnd
	pluginLogMgr       *pluginlog.Manager
	stderrRings        sync.Map              // plugin id -> *stderrRing of its running process (stderr_ring.go)
	pluginStateRelease func(pluginID string) // set by SetPluginStateReleaser
	prepareReplace     func(ctx context.Context, pluginID, verb, do string) (func(), error)
	replaceWhenIdle    func(pluginID string) (func(), int, int, <-chan struct{})
	startupEraseBudget time.Duration // zero: defaultStartupUninstallBudget; tests shorten it
	uninstallObservers []UninstallObserver
	// boundSecretChanged is told of each place whose bound secret is another now; see OnBoundSecretChange.
	boundSecretChanged func(pluginID, connectionID, datasource string)
	backendFactory     func(meta config.PluginMeta, location string) (plugintypes.PluginBackend, error)
	crashReported      func() // tests only: a controller's report is about to wait for the plugin's lock
	emitter            resource.EventEmitter
	telemetryConfigFn  func(string) (TelemetryEnvConfig, error)
	pluginPprofEnabled bool // immutable startup snapshot; changes require a host restart
	sharing            *sharingState
	activities         *activityBinding
	hostGraph          *hostGraphBinding
	telemetry          telemetryPush // the level each running plugin is sent (telemetry_push.go); its own lock
	credentialBinds    credentialBinds
	packs              packQueue
	visualPacks        *visualPacks
	checkPacks         *checkPacks
	viewFiles          *viewFiles
	phases             phaseWatch // who is told when the phase of a plugin changed (phase_watch.go); its own lock

	// pluginOpsMu serializes load/reload/unload operations per plugin to
	// prevent concurrent lifecycle transitions for the same plugin (e.g.
	// two file-change events triggering simultaneous reloads).
	pluginOpsMu        sync.Mutex
	pluginOpsLocks     map[string]*sync.Mutex
	installOpsLocks    map[string]*sync.Mutex
	localSelectionsMu  sync.Mutex
	localSelections    map[string]*localPluginSelection
	registrySettingsMu sync.Mutex

	// rail is the order of the window's rail (manager_rail.go), made on its first use. railSettled is set when Initialize has listed every plugin the host starts
	// with: no plugin is placed on the rail before.
	railOnce    sync.Once
	rail        *rail.Store
	railSettled atomic.Bool

	// lifecycleCtxs maps a plugin ID to the span context of the lifecycle
	// operation currently running for it, so nested steps become child spans.
	lifecycleCtxs sync.Map

	// startTimeout is how long a plugin's process may take to start. Zero is the loader's own timeout (pluginStartTimeout): only a test holds another.
	startTimeout time.Duration

	quit pluginQuit

	// borrowerStarts are the loads of plugins that waited for an owner to have an update (loadWaiting). Shutdown joins them.
	borrowerStarts sync.WaitGroup
	// ownersToStartFor are owners whose waiting borrowers are still to be looked for: one that a borrower's load started, and one that ran already when a borrower was stored as waiting for it. The next loadWaiting takes
	// them. Guarded by recordsMu.
	ownersToStartFor []string

	// devTicker is the clock of the watchers of development links (extension_dev.go). Nil is a time.Ticker of devExtensionInterval: only a test holds another.
	devTicker func() (<-chan time.Time, func())
	// devFirstWait is how long a load waits for the dev server of a development link. Zero is devExtensionFirstWait: only a test holds another.
	devFirstWait time.Duration
	// devPollWait is how long a watcher waits for each answer. Zero is devExtensionPollWait: only a test holds another.
	devPollWait time.Duration
}

// managedDevServers is the process boundary used by initialization and install
// transactions. The existing devserver manager remains the sole process owner.
type managedDevServers interface {
	SupervisorOwnsStartup() bool
	IsManaged(pluginID string) bool
	StartDevServerForPath(pluginID, path string) (devserver.DevServerState, error)
	StopDevServer(pluginID string) error
	// GetDevServerState is the host's record of the dev server it leased to a plugin, which is where a development link's
	// extension snapshot is fetched from (extension_dev.go).
	GetDevServerState(pluginID string) devserver.DevServerState
}

// pluginOpsLock returns a per-plugin mutex that serializes load/reload/unload
// operations. This prevents concurrent lifecycle transitions for the same
// plugin (e.g. two file-change events triggering simultaneous reloads).
func (pm *pluginManager) pluginOpsLock(pluginID string) *sync.Mutex {
	pm.pluginOpsMu.Lock()
	if pm.pluginOpsLocks == nil {
		pm.pluginOpsLocks = make(map[string]*sync.Mutex)
	}
	mu, ok := pm.pluginOpsLocks[pluginID]
	if !ok {
		mu = &sync.Mutex{}
		pm.pluginOpsLocks[pluginID] = mu
	}
	pm.pluginOpsMu.Unlock()
	return mu
}

// holds reports whether the manager has a record of the plugin: a plugin it holds is one a window may hold an interface of, so the stops of it are told to the window.
func (pm *pluginManager) holds(id string) bool {
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	_, ok := pm.records[id]
	return ok
}

// Run starts the plugin manager's background tasks.
func (pm *pluginManager) Run(ctx context.Context) {
	if pm.ctx == nil {
		pm.ctx = ctx
	}

	// Start the periodic health checker in the background.
	pm.healthChecker = NewHealthChecker(pm.logger, pm)
	// Wails cancels the application before running its synchronous quit hooks.
	// Start the remote deadline there, not after those hooks have drained.
	context.AfterFunc(ctx, pm.quit.begin)
	go pm.healthChecker.Start(ctx)
}

// crashContextLogLines is how many recent log lines are captured for crash diagnostics.
const crashContextLogLines = 20

// HandlePluginCrash takes a controller's report that the process behind backend crashed, and recovers the plugin with
// exponential backoff. The report is taken under the plugin's lifecycle lock, as a failed probe's is (handleProbedCrash):
// one made while the process is still being started waits for the start to end, and one of a process that has been
// replaced, or of a plugin that no longer runs, changes nothing. A start that failed with its process is recovered too,
// unless a recovery already owns the plugin and retries it.
func (pm *pluginManager) HandlePluginCrash(pluginID string, backend plugintypes.PluginBackend) {
	pm.takeCrashReport(pluginID, backend, true)
}

// watchProcessExit hands a running plugin to recovery as soon as its process ends, which ended says: the health probe
// finds it up to healthCheckInterval later. A start that dies is not its concern: the load says so itself. go-plugin says
// that a process exited only once its output is closed, so one whose helper holds that output open is still the probe's.
func (pm *pluginManager) watchProcessExit(pluginID string, backend plugintypes.PluginBackend, ended <-chan struct{}) {
	done := pm.quit.processContext().Done()
	for {
		select {
		case <-ended:
		case <-done:
			return
		}
		// go-plugin says that the process exited just before it records it. The plugin's own lines reach the same logger, so
		// the words alone end nothing: the process is asked.
		for deadline := time.Now().Add(endedReapBound); !processBackendExited(backend) && time.Now().Before(deadline); {
			time.Sleep(refusedReapPoll)
		}
		if processBackendExited(backend) {
			pm.takeCrashReport(pluginID, backend, false)
			return
		}
	}
}

// takeCrashReport is HandlePluginCrash. Only with failedStarts does it take the report of a start that failed.
func (pm *pluginManager) takeCrashReport(pluginID string, backend plugintypes.PluginBackend, failedStarts bool) {
	// The recovery of a lost bind may hold the lock for as long as it takes to start a process, and this report is of the
	// same crash, so it does not wait for it.
	if pm.recoveringLostBind(pluginID) || (backend != nil && !reflect.TypeOf(backend).Comparable()) {
		return
	}
	lock := pm.pluginOpsLock(pluginID)
	if pm.crashReported != nil {
		pm.crashReported()
	}
	lock.Lock()
	pm.recordsMu.RLock()
	record := pm.records[pluginID]
	var running, failedStart bool
	var held plugintypes.PluginBackend
	if record != nil {
		held = record.Backend
		running = record.Phase == lifecycle.PhaseRunning && held == backend
		failedStart = failedStarts && record.Phase == lifecycle.PhaseFailed && backend != nil && record.FailedBackend == backend
	}
	pm.recordsMu.RUnlock()
	if failedStart && pm.healthChecker != nil && pm.healthChecker.recovering(pluginID) {
		failedStart = false
	}
	// A plugin whose credential bind was lost is being recovered already, by the report that the loss made
	// (watchCredential): the controller's report is the same crash, which is told once. This is asked before anything else,
	// the span of the crash included, so that a report that is dropped has changed nothing of the plugin.
	if (!running && !failedStart) || pm.quit.started.Load() || pm.retireCredential(pluginID) {
		lock.Unlock()
		return
	}
	pm.handlePluginCrash(pluginID, &probedCrash{record: record, backend: held, reported: true}, lock.Unlock)
}

// noteConnections has the resource controller note the connections of a plugin that are on, before they end with it. They are started
// again when it is up. died says that its process died, else a load follows.
func (pm *pluginManager) noteConnections(pluginID string, died bool) {
	if ctrl, ok := pm.controllerFor(capability.Resource).(interface {
		PluginGone(pluginID string, died bool)
	}); ok {
		ctrl.PluginGone(pluginID, died)
	}
}

// noteTurnedOff says that a person ends the plugin: its connections do not come back by themselves.
func (pm *pluginManager) noteTurnedOff(pluginID string) {
	if ctrl, ok := pm.controllerFor(capability.Resource).(interface{ PluginTurnedOff(pluginID string) }); ok {
		ctrl.PluginTurnedOff(pluginID)
	}
}

// handlePluginCrash retires what the crashed process owned and hands the plugin to recovery. The caller holds the
// plugin's lifecycle lock, which unlock releases, and expected is the generation that crashed.
func (pm *pluginManager) handlePluginCrash(pluginID string, expected *probedCrash, unlock func()) {
	if pm.quit.started.Load() {
		unlock()
		return
	}
	pm.noteConnections(pluginID, true)
	// The bind, if the plugin still has one, is retired before the stops of the binds below, any of which may wait for a
	// process that does not answer.
	pm.retireCredential(pluginID)
	crashSpan, endCrash := pm.lifecycleScope("plugin.Crash", pluginID)
	var crashErr error
	defer func() { endCrash(crashErr) }()
	pm.retireExtension(pluginID)
	pm.retireConnectionSharing(pluginID)
	pm.retireActivities(pluginID)
	pm.retireHostGraph(pluginID)
	pm.retireSignalsProvider(pluginID)
	pm.retirePortForwards(pluginID)
	// Capture the last few log entries before the crash for diagnostics.
	// These are pulled from the in-memory ring buffer that captures all
	// plugin stderr output (including panic stack traces).
	var crashContext []string
	var crashError string
	if pm.pluginLogMgr != nil {
		recent := pm.pluginLogMgr.GetLogs(pluginID, crashContextLogLines)
		for _, entry := range recent {
			sanitized := sanitizeLogMessage(entry.Message)
			line := fmt.Sprintf("[%s] %s %s", entry.Level, entry.Timestamp, sanitized)
			crashContext = append(crashContext, line)
			// Keep track of the last error-level message as the crash reason.
			if entry.Level == "error" {
				crashError = sanitized
			}
		}
	}

	if crashError == "" {
		crashError = "plugin process exited unexpectedly"
	}
	pm.recordsMu.RLock()
	record := pm.records[pluginID]
	source := ""
	exitClass := "unknown"
	if record != nil {
		source = record.DevPath
		if record.Backend != nil {
			// A probe can fail on a live process: how that one ends is not known.
			if record.Backend.Exited() {
				exitClass = "exited"
			}
		}
	}
	pm.recordsMu.RUnlock()
	// The process is dead (a probe failure on a live one leaves its report to the next start): its crash report, if its SDK
	// wrote one, says what the exit was. The span gets the class, the kind and the fingerprint, and no text.
	if outcome := pm.collectPluginCrash(pluginID); outcome != nil {
		if outcome.ExitClass != "unknown" {
			exitClass = outcome.ExitClass
		}
		crashSpan.SetAttributes(
			telemetrykeys.AttrCrashKind.String(outcome.Kind),
			telemetrykeys.AttrCrashFingerprint.String(outcome.Fingerprint),
		)
	}
	pm.observeManagedLifecycle(pluginID, source, pm.managedRuntimeGeneration(pluginID, source), false, false, fmt.Errorf("%s", crashError))

	// The plugin's own lines (its last error and the lines before the crash) are its log
	// text, which can name clusters, paths and resources: they stay in the local log, at
	// Debug and under local keys the shipping core drops. The Error line carries only
	// what classifies the crash.
	pm.logger.Errorw(trace.ContextWithSpan(context.Background(), crashSpan), "plugin process crashed — attempting recovery",
		telemetry.LogKeyEvent, telemetrykeys.EventPluginCrash,
		"pluginID", pluginID,
		string(telemetrykeys.AttrExitClass), exitClass,
	)
	pm.logger.Debugw(pm.ctx, "plugin crash context (last log entries)",
		"pluginID", pluginID,
		"contextLines", len(crashContext),
		telemetryutil.LogKeyCrashReason, crashError,
		telemetryutil.LogKeyCrashContext, crashContext,
	)

	// Only emit the user-facing "plugin/crash" notification on the FIRST crash.
	// If the plugin is already in a crash-recover-crash loop (budget window active),
	// suppress repeated notifications — the health checker will emit a single
	// "crash_recovery_failed" when it gives up.
	inCrashCycle := pm.healthChecker != nil && pm.healthChecker.IsInCrashCycle(pluginID)
	crashSpan.SetAttributes(attribute.Bool("in_crash_cycle", inCrashCycle), attribute.String("exit_class", exitClass))
	if !inCrashCycle {
		pm.emitter.Emit(EventCrash, PluginErrorPayload{
			PluginID: pluginID,
			Error:    crashError,
		})
	}

	// Every crash takes the plugin away from the window, the first of a cycle and each one after it, so the window is told each time, with the cause and no text. "plugin/crash" above carries
	// the plugin's last log line for the readers that want it, and is sent for the first crash of a cycle only.
	emitUnloaded(pm.emitter, pluginID, UnloadCrashed)

	// Transition state machine to Recovering and set Phase so the health
	// checker skips this plugin (it only checks Phase == PhaseRunning).
	var notice lifecycle.TransitionNotice
	pm.recordsMu.Lock()
	themesChanged := pm.retireThemeFamiliesLocked(pluginID)
	if record, ok := pm.records[pluginID]; ok {
		record.Phase = lifecycle.PhaseRecovering
		if record.StateMachine != nil {
			var transitionErr error
			notice, transitionErr = record.StateMachine.CollectTransition(lifecycle.PhaseRecovering, "crash detected")
			if transitionErr != nil {
				pm.logger.Warnw(pm.ctx, "plugin crash state transition failed", "pluginID", pluginID,
					"errorClass", telemetryutil.ErrorClass(transitionErr))
			}
		}
	}
	pm.recordsMu.Unlock()
	unlock()
	notice.Notify()
	pm.emitThemesChanged(pluginID, themesChanged)

	// Delegate to the health checker's backoff-based recovery if available.
	if pm.healthChecker != nil {
		pm.healthChecker.handleCrashWithBackoff(pluginID, expected)
		return
	}

	// Fallback: simple single retry with context-aware sleep.
	timer := time.NewTimer(1 * time.Second)
	select {
	case <-timer.C:
	case <-pm.ctx.Done():
		timer.Stop()
		return
	}
	current, err := pm.reloadProbedCrash(pluginID, expected)
	if !current {
		return
	}
	if err != nil {
		crashErr = err
		telemetryutil.LogError(pm.ctx, pm.logger, logging.LevelError, "plugin crash recovery failed", err, "pluginID", pluginID)
		pm.emitter.Emit(EventCrashRecoveryFailed, PluginErrorPayload{
			PluginID: pluginID,
			Error:    err.Error(),
		})
		return
	}
	pm.logger.Infow(pm.ctx, "plugin recovered after crash", "pluginID", pluginID)
	pm.emitter.Emit(EventRecovered, PluginErrorPayload{PluginID: pluginID})
}

// retireSignalsProvider takes the provider of a plugin whose process is no longer served (it crashed, its transport
// failed, or it requires recovery) from the signals controller, so that the hub finds none until the plugin is started
// again: none of those paths stops the plugin's controllers. The caller holds the plugin's lifecycle lock, or has
// refused every other lifecycle operation of the plugin.
func (pm *pluginManager) retireSignalsProvider(pluginID string) {
	ctrl := pm.connlessControllers[capability.Signals]
	if ctrl == nil {
		return
	}
	if err := ctrl.OnPluginStop(pluginID, config.PluginMeta{}); err != nil {
		pm.logger.Warnw(context.Background(), "the signals provider of a retired plugin did not close",
			"pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
	}
}

// retirePortForwards ends the port forwards of a plugin whose process is no longer served, as retireSignalsProvider takes
// its signals: a person is told of them now, and not when the plugin is stopped to start again, if it ever is.
func (pm *pluginManager) retirePortForwards(pluginID string) {
	if ctrl, ok := pm.controllerFor(capability.Networker).(interface{ OnPluginLost(string) }); ok {
		ctrl.OnPluginLost(pluginID)
	}
}

// registerStateObserver records successful activation and follows subsequent
// lifecycle transitions for diagnostics and frontend events. Call once per runtime.
// Phase subscribers may read the committed record and the state machine.
func (pm *pluginManager) registerStateObserver(pluginID string, sm *lifecycle.PluginStateMachine) {
	pm.retireDeclared(pluginID, nil)
	pm.recordPluginActivation(pluginID)
	sm.AddObserver(func(pluginID string, t lifecycle.Transition) {
		pm.recordPluginTransition(pluginID, t)
		pm.observePacks(pluginID, sm, t)
		emitStateChange(pm.emitter, pluginID, t)
		pm.phases.notify(pm.logger)
	})
	// Archive rollback can resume a live backend with an already-running machine.
	if sm.Phase() == lifecycle.PhaseRunning {
		pm.queuePacks(pluginID)
	}
}

// KillProcesses ends the processes without a word to them.
func (pm *pluginManager) KillProcesses() { pm.pidTracker.KillOwn() }

// Shutdown stops all plugins and persists state. The plugins are stopped side by side, so that each has all of the quit's one bound on
// remote work (remoteQuitBudget).
func (pm *pluginManager) Shutdown() {
	pm.quit.begin()
	defer pm.quit.finish()
	pm.recordsMu.Lock()
	pm.themeWatchesClosed = true
	for id := range pm.linkedThemeWatches {
		pm.stopLinkedThemeWatchLocked(id)
	}
	snapshot := make(map[string]struct{}, len(pm.records))
	for id := range pm.records {
		snapshot[id] = struct{}{}
	}
	pm.recordsMu.Unlock()

	// A load may own a process but not yet have published its record. Join
	// those operations too, then re-read each record under its lifecycle lock.
	pm.pluginOpsMu.Lock()
	for id := range pm.pluginOpsLocks {
		snapshot[id] = struct{}{}
	}
	pm.pluginOpsMu.Unlock()
	if pm.healthChecker != nil {
		for id := range snapshot {
			pm.healthChecker.CancelRecovery(id)
		}
	}

	// The leases of the issuers that revoke are ended while the issuers still run.
	pm.credentialBinds.drainIssued(revokeShutdownBudget)
	if stored := pm.credentialBinds.stored; stored != nil {
		stored.records.stopChanges()
	}
	pm.quit.retiring.Store(true)

	shutdownCtx, shutdownSpan := tracer.Start(context.Background(), "plugin.ShutdownAll",
		trace.WithAttributes(attribute.Int("plugin_count", len(snapshot))))
	var shutdownFailures atomic.Int32
	var stopping sync.WaitGroup
	for id := range snapshot {
		stopping.Go(func() {
			lock := pm.pluginOpsLock(id)
			lock.Lock()
			defer lock.Unlock()
			pm.recordsMu.RLock()
			record := pm.records[id]
			pm.recordsMu.RUnlock()
			if record == nil {
				return
			}
			unbind := pm.lifecycleBind(shutdownCtx, id)
			defer unbind()
			if err := pm.shutdownPlugin(id, record); err != nil {
				shutdownFailures.Add(1)
				telemetryutil.LogError(pm.ctx, pm.logger, logging.LevelWarn, "failed to shut down plugin", err, "pluginID", id)
			}
		})
	}
	stopping.Wait()
	shutdownSpan.SetAttributes(attribute.Int("failed_count", int(shutdownFailures.Load())))
	if shutdownFailures.Load() > 0 {
		shutdownSpan.SetAttributes(attribute.String("outcome", "failure"))
	} else {
		shutdownSpan.SetAttributes(attribute.String("outcome", "success"))
	}
	shutdownSpan.End()
	// A borrower's load that was under way has ended with its process; one that had not begun is refused by the quit.
	pm.borrowerStarts.Wait()

	// The lease cache of the recipes ends when the plugins have: nothing asks it for a lease any more, and its timers and attempts end.
	pm.credentialBinds.closeIssued()

	if err := pm.pidTracker.Save(); err != nil {
		telemetryutil.LogError(pm.ctx, pm.logger, logging.LevelWarn, "failed to save plugin PID file", err)
	}

	if pm.pluginLogMgr != nil {
		if err := pm.pluginLogMgr.Close(); err != nil {
			telemetryutil.LogError(pm.ctx, pm.logger, logging.LevelWarn, "failed to close plugin log manager", err)
		}
	}
}

// SetDevServerChecker sets the dev server checker.
func (pm *pluginManager) SetDevServerChecker(checker DevServerChecker) {
	pm.devServerCheck = checker
}

// SetDevServerManager sets the dev server manager.
func (pm *pluginManager) SetDevServerManager(mgr *devserver.DevServerManager) {
	if mgr == nil {
		pm.devServerMgr = nil
		pm.themeProblemsChanged = nil
		return
	}
	pm.devServerMgr = mgr
	pm.themeProblemsChanged = mgr.ConnectThemeProblems(pm.linkedThemeProblems)
}

// SetPluginLogManager sets the per-plugin log manager.
func (pm *pluginManager) SetPluginLogManager(mgr *pluginlog.Manager) {
	pm.pluginLogMgr = mgr
}

// SetPluginStateReleaser sets the function the manager calls with a plugin's ID
// once the plugin's installation was disposed of for good (an uninstall, or a
// first installation that was rolled back), so that whoever caches handles on
// the plugin's state directories can close them. The application passes
// appstate.Service.ReleasePluginRoots. It must be set before plugin operations
// begin.
func (pm *pluginManager) SetPluginStateReleaser(release func(pluginID string)) {
	pm.pluginStateRelease = release
}

// SetPrepareReplace sets the function that asks, once a checked package is about to replace a running plugin, about the operations that this
// cuts off, and stops them. An error means that the plugin must stay; the returned function follows the replacement. An automatic update,
// which nobody asked for, asks nobody: whenIdle gives that function only while no such operation runs and no page holds unsaved changes, and
// else how many operations run, how many tabs hold changes, and a channel that closes when that may have changed. It must be called before plugin operations begin.
func (pm *pluginManager) SetPrepareReplace(
	prepare func(ctx context.Context, pluginID, verb, do string) (func(), error), whenIdle func(pluginID string) (func(), int, int, <-chan struct{}),
) {
	pm.prepareReplace, pm.replaceWhenIdle = prepare, whenIdle
}

// AddUninstallObserver registers an observer of plugin uninstalls that is not a controller: something that keeps
// state for a plugin outside every controller, the credential store's records. An uninstall calls each one after
// the controllers, in the order they were added, under the contract of UninstallObserver. It must be called before
// plugin operations begin, as SetPluginStateReleaser must; the manager holds no lock of its own while it calls an
// observer.
func (pm *pluginManager) AddUninstallObserver(observer UninstallObserver) {
	pm.uninstallObservers = append(pm.uninstallObservers, observer)
}

// Initialize discovers and loads all installed plugins.
func (pm *pluginManager) Initialize(ctx context.Context) error {
	pm.ctx = ctx

	// The Wails app does not exist yet when the manager is constructed. Initialize
	// runs from the bootstrap service's ServiceStartup, so it is available now.
	if _, isNoop := pm.emitter.(resource.NoopEmitter); isNoop {
		if app := application.Get(); app != nil {
			pm.emitter = resource.NewAppEmitter(app)
		}
	}

	// Wire real-time emission via Wails events for the plugin log manager.
	if pm.pluginLogMgr != nil {
		pm.pluginLogMgr.OnEmit(func(entry pluginlog.LogEntry) {
			pm.emitter.Emit(EventProcessLog, entry)
		})
	}

	// Kill any orphaned plugin processes from a previous unclean shutdown.
	pm.pidTracker.CleanupStale(pm.logger)

	pluginDir := pm.pluginsRoot.ResolvePath("")

	states, err := pm.startupStates(pluginDir)
	if err != nil {
		return err
	}
	// Catalog collisions stay visible, but must not block unrelated startup.
	builtinErr := pm.discoverBuiltins(states)
	blockedUninstalls, err := pm.restoreUninstallRecoveries()
	if err != nil {
		return errors.Join(builtinErr, fmt.Errorf("validate pending plugin uninstalls: %w", err))
	}
	pm.removeUnnamedStages()
	// An install or update that was cut off is ended here; what it restores is what the plugins are loaded from.
	// Also where one did not get to its end: the state read before it may be of an installation that it has undone.
	tried, leftRunning := pm.finishArchiveRecoveries(blockedUninstalls)
	if tried {
		if states, err = pm.startupStates(pluginDir); err != nil {
			return errors.Join(builtinErr, err)
		}
	}
	blockedArchives, err := pm.reconcileArchiveRecoveries()
	if err != nil {
		var builtinRecovery builtinArchiveRecoveryError
		if !errors.As(err, &builtinRecovery) {
			return errors.Join(builtinErr, fmt.Errorf("validate pending plugin archive replacements: %w", err))
		}
		builtinErr = errors.Join(builtinErr, err)
	}
	for id := range blockedArchives {
		pm.keepSavedState(id, states)
		if blockedUninstalls == nil {
			blockedUninstalls = make(map[string]bool)
		}
		blockedUninstalls[id] = true
	}

	if len(blockedUninstalls) != 0 {
		allowedStates := states[:0]
		for _, state := range states {
			if !blockedUninstalls[state.ID] {
				allowedStates = append(allowedStates, state)
			}
		}
		states = allowedStates
	}

	pm.logger.Debugw(pm.ctx, "Loading plugins states from disk", "states", states)

	if _, err = os.ReadDir(pluginDir); err != nil {
		return errors.Join(builtinErr, fmt.Errorf("error reading plugin directory: %w", err))
	}

	// Reverse migration: rename <id>-dev → <id> if needed.
	pm.migrateDevPluginDirs(states)

	// Re-read directory after potential renames so subsequent code sees migrated names.
	files, err := os.ReadDir(pluginDir)
	if err != nil {
		return errors.Join(builtinErr, fmt.Errorf("error re-reading plugin directory after migration: %w", err))
	}
	// Every directory counts, also one that a pending recovery blocks below: its plugin is still installed.
	pm.discoverRefusedIDs(files)

	// A recovery marker owns the original inode, not whatever now occupies its
	// canonical name. Do not migrate, load or start those incomplete transactions.
	if len(blockedUninstalls) != 0 {
		allowedFiles := files[:0]
		for _, file := range files {
			if !blockedUninstalls[file.Name()] {
				allowedFiles = append(allowedFiles, file)
			}
		}
		files = allowedFiles
	}

	// Phase 1: Load all plugins using existing binaries on disk.
	toLoad, devPlugins := pm.planPluginLoads(files, states)
	if pm.safeStart.Load() {
		pm.logger.Infow(pm.ctx, "safe start: no plugins are loaded this launch")
		toLoad, devPlugins = nil, nil
	}

	// Second pass: load plugins concurrently with a bounded worker pool.
	pm.loadPluginsConcurrently(toLoad)

	// Phase 2: Start dev servers not owned by the outer workspace supervisor.
	if len(devPlugins) > 0 && pm.devServerMgr != nil {
		go pm.startDevServers(devPlugins)
	}

	// Merge loaded plugin state with persisted state so that plugins which
	// failed to load this time (e.g. missing binary) are not lost.
	if err = pm.mergeAndWritePluginState(states); err != nil {
		telemetryutil.LogError(pm.ctx, pm.logger, logging.LevelError, "failed to merge and persist plugin state", err)
	}

	pm.awaitLeftovers(ctx, leftRunning)

	pm.railSettled.Store(true)
	pm.emitter.Emit(EventInitComplete)
	if builtinErr == nil && !pm.safeStart.Load() {
		go pm.syncHostChannelPlugins(ctx)
	}

	return builtinErr
}

// devPluginEntry is a dev-mode plugin whose dev server Initialize starts.
type devPluginEntry struct {
	pluginID string
	devPath  string
	dataOnly bool
}

// pluginLoadEntry is a plugin Initialize loads, with its load options.
type pluginLoadEntry struct {
	pluginID string
	opts     *LoadPluginOptions
}

// planPluginLoads decides, for each plugin directory in files, whether and how
// to load it, using the persisted states. It returns the plugins to load and
// the dev-mode plugins whose dev servers should be started. Dev plugins whose
// binary is missing get a stub record and are not loaded.
func (pm *pluginManager) planPluginLoads(
	files []os.DirEntry,
	states []plugintypes.PluginStateRecord,
) ([]pluginLoadEntry, []devPluginEntry) {
	// Build a lookup for persisted state.
	stateByID := make(map[string]plugintypes.PluginStateRecord)
	for _, s := range states {
		stateByID[s.ID] = s
	}

	var devPlugins []devPluginEntry
	supervisorOwnsStartup := pm.devServerMgr != nil && pm.devServerMgr.SupervisorOwnsStartup()
	// Workspace selection is authoritative before any cached dev executable or
	// old source watcher starts. Preserve every dev binding, even if its old
	// repository/directory was removed; rebind only through the install transaction.
	workspaceDev := make(map[string]bool)
	for _, state := range states {
		if _, owned := pm.builtin(state.ID); owned {
			continue
		}
		if !state.DevMode {
			continue
		}
		constrained, selectionErr := pm.validateManagedSource(state.ID, state.DevPath, nil)
		if !constrained {
			continue
		}
		workspaceDev[state.ID] = true
		reason := ""
		if selectionErr != nil {
			reason = selectionErr.Error()
		}
		idErr := checkPluginID(state.ID)
		if refusal, refused := idRefusalOf(idErr); refused {
			// A plugin whose ID the rule refuses keeps its inventory as a failed record that says so, and gets no dev server: nothing of it is built or run.
			record := plugintypes.NewPluginRecord(state.ID, state.Metadata, lifecycle.PhaseFailed)
			record.Enabled, record.DevMode, record.DevPath = state.Enabled, true, state.DevPath
			record.InstalledAt, record.ReleaseChannel = state.InstalledAt, state.ReleaseChannel
			pm.storeRefusedRecord(state.ID, record, refusal, &state)
			continue
		}
		pm.retainStoppedDevInventory(state, reason)
		// A supervised host restores inventory only. Its supervisor links each
		// selected source after host readiness through the canonical transaction.
		if selectionErr == nil && state.Enabled && !supervisorOwnsStartup {
			devPlugins = append(devPlugins, devPluginEntry{pluginID: state.ID, devPath: state.DevPath, dataOnly: state.Metadata.IsDataOnly()})
		}
	}

	// First pass: collect dev plugin entries and stub records (lightweight, sequential).
	// Also build a list of plugins that need LoadPlugin called.
	var toLoad []pluginLoadEntry

	for _, file := range files {
		if _, owned := pm.builtin(file.Name()); owned {
			continue
		}
		// A dot name is never a plugin's: it is the staging of a transaction, or what a recovery set aside.
		if !file.IsDir() || strings.HasPrefix(file.Name(), ".") {
			continue
		}
		if workspaceDev[file.Name()] {
			continue
		}

		var opts *LoadPluginOptions
		if state, ok := stateByID[file.Name()]; ok {
			opts = &LoadPluginOptions{
				DevMode:       false,
				DevModePath:   "",
				ExistingState: &state,
			}
			if state.Enabled && state.DevMode && state.DevPath != "" && checkPluginID(file.Name()) == nil {
				devPlugins = append(devPlugins, devPluginEntry{
					pluginID: state.ID,
					devPath:  state.DevPath,
					dataOnly: state.Metadata.IsDataOnly(),
				})

				// If the dev binary doesn't exist (and the plugin has a backend;
				// UI-only plugins never have one), create a stub record
				// and skip LoadPlugin. Phase 2 will start the dev server,
				// build the binary, and call ReloadPlugin.
				if pm.stubMissingDevBinary(file.Name(), state) {
					continue
				}
			}
		}

		toLoad = append(toLoad, pluginLoadEntry{pluginID: file.Name(), opts: opts})
	}

	return toLoad, devPlugins
}

// startupStates is the plugin state the host starts from: what the state file holds, or, where it cannot be read, what the plugin folders say.
func (pm *pluginManager) startupStates(pluginDir string) ([]plugintypes.PluginStateRecord, error) {
	states, err := pm.readPluginStateJSON()
	if err != nil {
		copyName, copyErr := pm.keepUnreadableState()
		if copyErr != nil {
			return nil, fmt.Errorf("keep a copy of the plugin state that cannot be read: %w", errors.Join(err, copyErr))
		}
		telemetryutil.LogError(pm.ctx, pm.logger, logging.LevelWarn, "failed to read plugin state file; a copy is kept beside it, and the plugin folders are read instead", err,
			"copy", copyName)
		states = pm.reconcileStatesFromFilesystem(pluginDir, states)
	}
	return states, nil
}

// keepUnreadableState copies the state file beside itself under a name of its contents, so that what replaces it destroys nothing, and answers that name.
func (pm *pluginManager) keepUnreadableState() (string, error) {
	data, err := pm.stateRoot.ReadFile(stateFileName)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	name := stateFileName + ".unreadable-" + hex.EncodeToString(sum[:4])
	return name, pm.stateRoot.WriteFile(name, data, stateFilePerm)
}

// reconcileStatesFromFilesystem rebuilds plugin state records from the plugin
// directory. If reconciliation fails, states is returned unchanged.
func (pm *pluginManager) reconcileStatesFromFilesystem(
	pluginDir string,
	states []plugintypes.PluginStateRecord,
) []plugintypes.PluginStateRecord {
	reconciler := NewReconciler(pm.logger)
	result, reconErr := reconciler.ReconcileFromFilesystem(pm.ctx, pluginDir)
	if reconErr != nil {
		telemetryutil.LogError(pm.ctx, pm.logger, logging.LevelError, "filesystem reconciliation failed", reconErr)
		return states
	}
	states = make([]plugintypes.PluginStateRecord, 0, len(result.Records))
	for _, r := range result.Records {
		states = append(states, r.ToStateRecord())
	}
	pm.logger.Infow(pm.ctx, "recovered plugin state from filesystem", "count", len(states))
	return states
}

// migrateDevPluginDirs renames <id>-dev plugin directories to <id> when only
// the dev directory exists.
func (pm *pluginManager) migrateDevPluginDirs(states []plugintypes.PluginStateRecord) {
	for _, state := range states {
		if _, owned := pm.builtin(state.ID); owned {
			continue
		}
		devName := state.ID + "-dev"

		devExists := false
		if info, statErr := pm.pluginsRoot.Stat(devName); statErr == nil && info.IsDir() {
			devExists = true
		}
		canonExists := false
		if info, statErr := pm.pluginsRoot.Stat(state.ID); statErr == nil && info.IsDir() {
			canonExists = true
		}

		if devExists && !canonExists {
			pm.logger.Infow(pm.ctx, "migrating dev plugin directory to canonical ID",
				"from", devName, "to", state.ID)
			if renameErr := pm.pluginsRoot.Rename(devName, state.ID); renameErr != nil {
				telemetryutil.LogError(pm.ctx, pm.logger, logging.LevelError, "failed to rename dev plugin directory", renameErr,
					"from", devName, "to", state.ID)
			}
		}
	}
}

// stubMissingDevBinary handles a dev-mode backend plugin whose binary has not
// been built yet: it stores a build-failed stub record (when the metadata is
// readable) and reports true so the caller skips LoadPlugin. It reports false
// when the binary exists or the plugin has no backend.
func (pm *pluginManager) stubMissingDevBinary(name string, state plugintypes.PluginStateRecord) bool {
	pluginLocation := pm.pluginsRoot.ResolvePath(name)
	binPath := filepath.Join(pluginLocation, "bin", plugintypes.BinaryName())
	if _, statErr := os.Stat(binPath); !os.IsNotExist(statErr) || !state.Metadata.HasBackendCapabilities() {
		return false
	}

	meta, metaErr := pm.installedMetadata(name)
	if metaErr != nil {
		telemetryutil.LogError(pm.ctx, pm.logger, logging.LevelWarn, "dev plugin binary missing and metadata unreadable", metaErr, "pluginID", name)
		return true
	}
	record := plugintypes.NewPluginRecord(name, meta, lifecycle.PhaseBuildFailed)
	record.Enabled = state.Enabled
	record.DevMode = true
	record.DevPath = state.DevPath
	record.InstalledAt = state.InstalledAt
	pm.recordsMu.Lock()
	pm.records[name] = record
	pm.recordsMu.Unlock()
	pm.logger.Infow(pm.ctx, "dev plugin binary missing, deferring to dev server",
		"pluginID", name)
	return true
}

// loadPluginsConcurrently loads the given plugins with a bounded worker pool
// and waits for all of them.
func (pm *pluginManager) loadPluginsConcurrently(toLoad []pluginLoadEntry) {
	const maxConcurrentLoads = 4
	sem := make(chan struct{}, maxConcurrentLoads)
	var loadWg sync.WaitGroup

	for _, entry := range toLoad {
		loadWg.Add(1)
		sem <- struct{}{} // acquire semaphore slot
		go func(pluginID string, opts *LoadPluginOptions) {
			defer loadWg.Done()
			defer func() { <-sem }() // release semaphore slot
			if _, loadErr := pm.LoadPlugin(pluginID, opts); loadErr != nil {
				telemetryutil.LogError(pm.ctx, pm.logger, logging.LevelError, "error loading plugin", loadErr, "pluginID", pluginID)
			}
		}(entry.pluginID, entry.opts)
	}
	loadWg.Wait()
}

// startDevServers starts the dev servers for devPlugins concurrently and waits for them.
func (pm *pluginManager) startDevServers(devPlugins []devPluginEntry) {
	var wg sync.WaitGroup
	for _, dp := range devPlugins {
		wg.Add(1)
		go func(pluginID, devPath string, dataOnly bool) {
			defer wg.Done()
			pm.logger.Infow(pm.ctx, "starting dev server (background)", "pluginID", pluginID)
			constrained, selectionErr := pm.validateManagedSource(pluginID, devPath, nil)
			if selectionErr != nil {
				telemetryutil.LogError(pm.ctx, pm.logger, logging.LevelWarn, "development source is outside workspace selection", selectionErr,
					"pluginID", pluginID)
				return
			}
			var startErr error
			if constrained && !dataOnly {
				_, startErr = pm.InstallDevPluginFromPath(devPath)
			} else {
				_, startErr = pm.devServerMgr.StartDevServerForPath(pluginID, devPath)
				if constrained && startErr == nil {
					// Restore the admitted data lease without relinking a changed manifest.
					_, startErr = pm.LoadPlugin(pluginID, nil)
				}
			}
			if startErr != nil {
				telemetryutil.LogError(pm.ctx, pm.logger, logging.LevelWarn, "failed to start selected dev source", startErr, "pluginID", pluginID)
			}
		}(dp.pluginID, dp.devPath, dp.dataOnly)
	}
	wg.Wait()
	pm.logger.Infow(pm.ctx, "all dev servers started")
}

// PluginEnabled says whether the plugin is turned on and installed, from its record alone.
func (pm *pluginManager) PluginEnabled(id string) (bool, bool) {
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	record, ok := pm.records[id]
	return ok && record.Enabled, ok
}

// GetPlugin returns the plugin with the given ID.
func (pm *pluginManager) GetPlugin(id string) (plugintypes.PluginInfo, error) {
	pm.recordsMu.RLock()
	record, ok := pm.records[id]
	if !ok {
		pm.recordsMu.RUnlock()
		return plugintypes.PluginInfo{}, apperror.PluginNotFound(id)
	}
	info, install := pm.extensionInfoLocked(record)
	pm.recordsMu.RUnlock()
	pm.addExtensionManifest(&info, install)
	pm.addIcon(&info)
	info.RefusedRequirements, info.ConnectionAccess = pm.refusedRequirements(info.Metadata), pm.connectionAccess(info.Metadata)
	return info, nil
}

// Installed says whether a plugin of the id is installed: the manager holds a record of it, or its directory is there, as
// for one that a safe start did not load.
func (pm *pluginManager) Installed(id string) bool {
	pm.recordsMu.RLock()
	_, loaded := pm.records[id]
	pm.recordsMu.RUnlock()
	if loaded {
		return true
	}
	if ident.CheckPluginID(id) != nil {
		// No directory is read by a name that is not one; the host holds refused plugins apart.
		refused, err := pm.RefusedPluginIDs()
		return err != nil || slices.Contains(refused, id)
	}
	info, err := pm.pluginsRoot.Stat(id)
	return err == nil && info.IsDir()
}

// NotRunning are the plugins that are turned on and that the host holds back for this build of the app, with why.
func (pm *pluginManager) NotRunning() map[string]plugintypes.Held {
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	held := map[string]plugintypes.Held{}
	for id, record := range pm.records {
		if record.Enabled && record.Phase == lifecycle.PhaseFailed && record.Incompatible != nil {
			held[id] = plugintypes.Held{
				Why: *record.Incompatible, Connections: slices.Contains(record.Metadata.Capabilities, string(capability.Resource)),
			}
		}
	}
	return held
}

// ListPlugins returns all loaded plugins. It reads each plugin's phase from its state machine, so it must not be called
// from a state machine observer (see registerStateObserver).
func (pm *pluginManager) ListPlugins() []plugintypes.PluginInfo {
	pm.recordsMu.RLock()
	plugins := make([]plugintypes.PluginInfo, 0, len(pm.records))
	installs := make([]*extensionInstall, 0, len(pm.records))
	for _, record := range pm.records {
		info, install := pm.extensionInfoLocked(record)
		plugins = append(plugins, info)
		installs = append(installs, install)
	}
	pm.recordsMu.RUnlock()
	for i, install := range installs {
		pm.addExtensionManifest(&plugins[i], install)
		pm.addIcon(&plugins[i])
		plugins[i].RefusedRequirements, plugins[i].ConnectionAccess = pm.refusedRequirements(plugins[i].Metadata), pm.connectionAccess(plugins[i].Metadata)
	}
	return plugins
}

// HasUnbackedUI reports whether an enabled plugin runs code in the window and has no backend of its own. Such code has no access of its own, so the host asks what it asks apart while one is there.
func (pm *pluginManager) HasUnbackedUI() bool {
	// Once true it stays so until the app starts again: a plugin that is turned off can leave its script in a window that has not reloaded.
	if pm.unbackedSeen.Load() {
		return true
	}
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	for _, record := range pm.records {
		if record.Enabled && runsInWindows(record.Metadata) && !record.Metadata.HasBackendCapabilities() {
			pm.unbackedSeen.Store(true)
			return true
		}
	}
	return false
}

// GetPluginMeta returns the metadata for a plugin.
func (pm *pluginManager) GetPluginMeta(id string) (config.PluginMeta, error) {
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	record, ok := pm.records[id]
	if !ok {
		return config.PluginMeta{}, fmt.Errorf("plugin '%s' not found", id)
	}
	return record.Metadata, nil
}

// ListPluginMetas returns metadata for all loaded plugins.
func (pm *pluginManager) ListPluginMetas() []config.PluginMeta {
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	var metas []config.PluginMeta
	for _, record := range pm.records {
		metas = append(metas, record.Metadata)
	}
	return metas
}

// GetPluginVersions fetches version info for a registry plugin.
func (pm *pluginManager) GetPluginVersions(pluginID string) ([]registry.VersionInfo, error) {
	pm.syncRegistryURL()
	versions, err := pm.registryClient.GetPluginVersions(context.Background(), pluginID, pm.effectiveReleaseChannel(pluginID))
	return pm.markUnfit(pluginID, versions), err
}

// syncRegistryURL checks if registry URL or public key settings have changed.
func (pm *pluginManager) syncRegistryURL() {
	pm.registrySettingsMu.Lock()
	defer pm.registrySettingsMu.Unlock()
	pm.syncRegistryURLLocked()
}

func (pm *pluginManager) syncRegistryURLLocked() {
	if pm.settingsProvider == nil {
		return
	}
	developer, err := pm.settingsProvider.GetCategoryValues("developer")
	if err != nil {
		return
	}
	endpoint, ok := developer["registry_url"].(string)
	if !ok {
		endpoint = pm.registryClient.BaseURL()
	}
	if key, hasKey := developer["registry_public_key"].(string); hasKey {
		pm.registryClient.Configure(endpoint, key)
	} else {
		pm.registryClient.SetBaseURL(endpoint)
	}
}

// ListAvailablePlugins returns all available registry plugins.
func (pm *pluginManager) ListAvailablePlugins() ([]registry.AvailablePlugin, error) {
	pm.syncRegistryURL()
	return pm.registryClient.ListPlugins(context.Background())
}

// SearchPlugins searches the registry with filters.
func (pm *pluginManager) SearchPlugins(query, category, sort string) ([]registry.AvailablePlugin, error) {
	pm.syncRegistryURL()
	return pm.registryClient.SearchPlugins(context.Background(), query, category, sort)
}

// GetPluginReadme fetches the README for a registry plugin.
func (pm *pluginManager) GetPluginReadme(pluginID string) (string, error) {
	pm.syncRegistryURL()
	return pm.registryClient.GetPluginReadme(context.Background(), pluginID)
}

// GetPluginReviews fetches reviews for a registry plugin.
func (pm *pluginManager) GetPluginReviews(pluginID string, page int) ([]registry.Review, error) {
	pm.syncRegistryURL()
	return pm.registryClient.GetPluginReviews(context.Background(), pluginID, page)
}

// GetPluginDownloadStats fetches download statistics for a registry plugin.
func (pm *pluginManager) GetPluginDownloadStats(pluginID string) (*registry.DownloadStats, error) {
	pm.syncRegistryURL()
	return pm.registryClient.GetPluginDownloadStats(context.Background(), pluginID)
}

// GetPluginReleaseHistory fetches version history for a registry plugin.
func (pm *pluginManager) GetPluginReleaseHistory(pluginID string) ([]registry.VersionInfo, error) {
	pm.syncRegistryURL()
	versions, err := pm.registryClient.GetPluginVersions(context.Background(), pluginID, pm.effectiveReleaseChannel(pluginID))
	return pm.markUnfit(pluginID, versions), err
}

// RegistryReleaseHistory keeps effective selection policy independent of channel discovery.
type RegistryReleaseHistory struct {
	Versions            []registry.VersionInfo `json:"versions"`
	EffectiveChannel    string                 `json:"effectiveChannel"`
	ShowFeatureChannels bool                   `json:"showFeatureChannels"`
	More                bool                   `json:"more"`
}

// GetBuiltinRegistryReleaseHistory reads the built-in registry; RegistryService.GetRegistryReleaseHistory reads any configured source.
func (pm *pluginManager) GetBuiltinRegistryReleaseHistory(ctx context.Context, pluginID, channel string, page int) (RegistryReleaseHistory, error) {
	pm.syncRegistryURL()
	return pm.registryReleaseHistory(ctx, pm.registryClient, pluginID, channel, page)
}

func (pm *pluginManager) registryReleaseHistory(ctx context.Context, client *registry.Client, pluginID, channel string, page int) (RegistryReleaseHistory, error) {
	if page < 0 {
		return RegistryReleaseHistory{}, errors.New("invalid registry release page")
	}
	effective := pm.effectiveReleaseChannel(pluginID)
	showFeatures := false
	if pm.settingsProvider != nil {
		showFeatures, _ = pm.settingsProvider.GetBool("developer.show_feature_channels")
	}
	switch {
	case channel == "":
		channel = effective
	case channel != releasechannel.Stable && (!showFeatures || !releasechannel.IsFeature(channel)):
		return RegistryReleaseHistory{}, errors.New("invalid registry release channel")
	}
	versions, more, err := client.GetPluginVersionsPage(ctx, pluginID, channel, page)
	return RegistryReleaseHistory{Versions: pm.markUnfit(pluginID, versions), EffectiveChannel: effective, ShowFeatureChannels: showFeatures, More: more}, err
}
