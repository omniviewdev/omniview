package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/updater"

	"github.com/omniviewdev/omniview/backend/diagnostics"
	"github.com/omniviewdev/omniview/backend/extensiondiagnostics"
	extensiondiagnosticshost "github.com/omniviewdev/omniview/backend/extensiondiagnostics/host"
	"github.com/omniviewdev/omniview/backend/menus"
	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/activity/notices"
	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
	agentcontextdesktop "github.com/omniviewdev/omniview/backend/pkg/agentcontext/desktop"
	contexttools "github.com/omniviewdev/omniview/backend/pkg/agentcontext/tools"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/causes"
	checksdesktop "github.com/omniviewdev/omniview/backend/pkg/checks/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/checks/factsource"
	checkfix "github.com/omniviewdev/omniview/backend/pkg/checks/fix"
	"github.com/omniviewdev/omniview/backend/pkg/checks/healthsource"
	"github.com/omniviewdev/omniview/backend/pkg/checks/hostactions"
	"github.com/omniviewdev/omniview/backend/pkg/checks/problemsource"
	checksettings "github.com/omniviewdev/omniview/backend/pkg/checks/settings"
	"github.com/omniviewdev/omniview/backend/pkg/credentials"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/graphtools"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/leftopen"
	leftopendesktop "github.com/omniviewdev/omniview/backend/pkg/leftopen/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	"github.com/omniviewdev/omniview/backend/pkg/opener"
	organizationdesktop "github.com/omniviewdev/omniview/backend/pkg/organization/desktop"
	organizationhost "github.com/omniviewdev/omniview/backend/pkg/organization/host"
	organizationviews "github.com/omniviewdev/omniview/backend/pkg/organization/views"
	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/data"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/devserver"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/devtools"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/exec"
	pluginlogs "github.com/omniviewdev/omniview/backend/pkg/plugin/logs"
	pluginlogsv2 "github.com/omniviewdev/omniview/backend/pkg/plugin/logsv2"
	pluginmetric "github.com/omniviewdev/omniview/backend/pkg/plugin/metric"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/networker"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/pluginlog"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resourceinventory"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/settings"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/settingseffects"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	problemsdesktop "github.com/omniviewdev/omniview/backend/pkg/problems/desktop"
	problemshistory "github.com/omniviewdev/omniview/backend/pkg/problems/history"
	problemsources "github.com/omniviewdev/omniview/backend/pkg/problems/sources"
	problemstools "github.com/omniviewdev/omniview/backend/pkg/problems/tools"
	problemviews "github.com/omniviewdev/omniview/backend/pkg/problems/views"
	"github.com/omniviewdev/omniview/backend/pkg/quit"
	settingsservice "github.com/omniviewdev/omniview/backend/pkg/settings"
	"github.com/omniviewdev/omniview/backend/pkg/signals/contextsource"
	signalsdesktop "github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/signalshost"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	"github.com/omniviewdev/omniview/backend/pkg/update"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/omniview/backend/pkg/views"
	"github.com/omniviewdev/omniview/backend/pkg/visualassets"
	"github.com/omniviewdev/omniview/backend/window"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/atscreen"
	"github.com/omniviewdev/omniview/internal/auditgate"
	"github.com/omniviewdev/omniview/internal/bootstrap"
	"github.com/omniviewdev/omniview/internal/builtinplugins/grafana"
	"github.com/omniviewdev/omniview/internal/consent"
	"github.com/omniviewdev/omniview/internal/devcontract"
	controlhost "github.com/omniviewdev/omniview/internal/devcontrol/host"
	"github.com/omniviewdev/omniview/internal/devsession"
	appdiagnostics "github.com/omniviewdev/omniview/internal/diagnostics"
	"github.com/omniviewdev/omniview/internal/diskspace"
	"github.com/omniviewdev/omniview/internal/hostcli"
	"github.com/omniviewdev/omniview/internal/hostruntime"
	"github.com/omniviewdev/omniview/internal/instance"
	"github.com/omniviewdev/omniview/internal/keymap"
	"github.com/omniviewdev/omniview/internal/mcprelay"
	"github.com/omniviewdev/omniview/internal/netconfig"
	"github.com/omniviewdev/omniview/internal/osnotice"
	"github.com/omniviewdev/omniview/internal/ownservers"
	hostperf "github.com/omniviewdev/omniview/internal/perf"
	"github.com/omniviewdev/omniview/internal/perfemulate"
	"github.com/omniviewdev/omniview/internal/processinfo"
	"github.com/omniviewdev/omniview/internal/profiling"
	coresettings "github.com/omniviewdev/omniview/internal/settings"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
	"github.com/omniviewdev/omniview/internal/shellenv"
	"github.com/omniviewdev/omniview/internal/telemetry"
	"github.com/omniviewdev/omniview/internal/telemetry/bindingtrace"
	"github.com/omniviewdev/omniview/internal/telemetry/crashcapture"
	"github.com/omniviewdev/omniview/internal/telemetry/crashsend"
	telemetryhub "github.com/omniviewdev/omniview/internal/telemetry/hub"
	telemetryidentity "github.com/omniviewdev/omniview/internal/telemetry/hub/identity"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/report"
	"github.com/omniviewdev/omniview/internal/telemetry/stall"
	"github.com/omniviewdev/omniview/internal/telemetry/startup"
	"github.com/omniviewdev/omniview/internal/uiinspection"
	feed "github.com/omniviewdev/omniview/internal/updater"
	"github.com/omniviewdev/omniview/internal/version"
	"github.com/omniviewdev/omniview/internal/wailslog"
	"github.com/omniviewdev/omniview/internal/windowmaterial"
	"github.com/omniviewdev/omniview/internal/wkperf"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	sdkprofiling "github.com/omniviewdev/plugin-sdk/pkg/profiling"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/crash"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

const (
	DefaultWebviewWidth  = 1920
	DefaultWebviewHeight = 1080
	MinWebviewWidth      = 1280
	MinWebviewHeight     = 800

	appName = "Omniview"

	// developmentKind is the Kind of a development instance's descriptor (instance.ResolveEnvironment).
	developmentKind = "development"

	// Main window background colour #0D1117 (dark theme), fully opaque.
	backgroundRed   = 13
	backgroundGreen = 17
	backgroundBlue  = 23
	backgroundAlpha = 255
)

//go:embed all:dist
var assets embed.FS

//go:embed build/appicon.png
var icon []byte

func newUICapabilityControllers(
	log logging.Logger,
	settingsProvider pkgsettings.Provider,
	resourceController resource.Controller,
	resourceUIRealm invocation.ContextScope,
) (exec.Controller, networker.Controller, pluginlogs.Controller, pluginlogsv2.Controller, pluginmetric.Controller) {
	admitReference := signalshost.UIReferenceAdmitter(resourceController, resourceUIRealm)
	execController := exec.NewController(log, settingsProvider, resourceController)
	networkerController := networker.NewController(log, settingsProvider, resourceController)
	logsController := pluginlogs.NewController(log, settingsProvider, resourceController)
	logsV2Controller := pluginlogsv2.NewController(log, resourceController)
	metricController := pluginmetric.NewController(log, settingsProvider, resourceController)
	execController.SetReferenceAdmitter(admitReference)
	networkerController.SetReferenceAdmitter(admitReference, resourceController.ReferenceCurrent)
	execController.SetWriteGate(resourceController.WriteGate())
	networkerController.SetWriteGate(resourceController.WriteGate())
	logsController.SetReferenceAdmitter(resourceController.AdmitReference)
	logsController.SetUIReferenceAdmitter(admitReference)
	logsV2Controller.SetReferenceAdmitter(resourceController.AdmitReference)
	logsV2Controller.SetUIReferenceAdmitter(admitReference)
	metricController.SetUIReferenceAdmitter(admitReference)
	metricController.SetReferenceAdmitter(resourceController.AdmitReference)
	metricController.SetMetricResourceReader(resourceController.ReadObservedResource)
	metricController.SetResourceIdentityGuard(resourceController.GuardObservedReference)
	return execController, networkerController, logsController, logsV2Controller, metricController
}

// checkPackReports reads the manager that the composition makes after the services that read it.
type checkPackReports struct{ manager *plugin.Manager }

func (r checkPackReports) CheckPackReport(pluginID string) plugin.CheckPackReport {
	return (*r.manager).CheckPackReport(pluginID)
}

// pageWindows asks the window service, which the composition makes after what asks it: page context answers no call
// before the application runs.
type pageWindows struct{ service **window.Service }

func (w pageWindows) Workspaces() []agentcontext.Workspace {
	return window.Workspaces(*w.service).Workspaces()
}

// checkWake is what a change of the findings of a connection wakes: what shows its badges, and the windows.
func checkWake(badges func(pluginID, connection string), windows *checksdesktop.Events) func(pluginID, connection string) {
	return func(pluginID, connection string) {
		badges(pluginID, connection)
		windows.Changed()
	}
}

// boundServiceTypes lists, as typed nil pointers, the type of every service
// that main registers with the Wails app. Wails binds every exported method of
// these types to the page, so each one must be classified in the audit gateway
// allowlist (internal/auditgate/policy.json). Keep this list next to the
// registration code in main: the drift tests reflect over it, and
// verifyAuditPolicy checks the instances that are actually registered.
func boundServiceTypes() []any {
	return []any{
		(*actions.Service)(nil),
		(*activity.FrontendService)(nil),
		(*resource.ServiceWrapper)(nil),
		(*viewdata.Service)(nil),
		(*signalsdesktop.Service)(nil),
		(*checksdesktop.Service)(nil),
		(*problemsdesktop.Service)(nil),
		(*leftopendesktop.Service)(nil),
		(*organizationdesktop.Service)(nil),
		(*views.Service)(nil),
		(*problemshistory.Service)(nil),
		(*resource.ObservedResourceSearch)(nil),
		(*resource.EstateInventoryBinding)(nil),
		(*resource.GraphQueryService)(nil),
		(*resource.PluginGraphService)(nil),
		(*resource.GraphHistoryAdminService)(nil),
		(*derived.ResourceVisuals)(nil),
		(*exec.ServiceWrapper)(nil),
		(*networker.ServiceWrapper)(nil),
		(*pluginlogs.ServiceWrapper)(nil),
		(*pluginlogsv2.ServiceWrapper)(nil),
		(*pluginmetric.ServiceWrapper)(nil),
		(*data.ServiceWrapper)(nil),
		(*devserver.ServiceWrapper)(nil),
		(*devtools.ServiceWrapper)(nil),
		(*bootstrap.Service)(nil),
		(*opener.Service)(nil),
		(*window.SaveService)(nil),
		(*update.UpdateService)(nil),
		(*extensiondiagnosticshost.Service)(nil),
		(*telemetry.TelemetryBinding)(nil),
		(*profiling.ServiceWrapper)(nil),
		(*processinfo.Service)(nil),
		(*settingsservice.Binding)(nil),
		(*plugin.ServiceWrapper)(nil),
		(*plugin.RegistryService)(nil), // next UI only
		(*plugin.ThemeService)(nil),
		(*plugin.CredentialService)(nil),
		(*mcprelay.ServiceWrapper)(nil),
		(*agentcontextdesktop.Service)(nil),
		(*window.Service)(nil),
		(*report.Binding)(nil),
		(*crashsend.Binding)(nil),
		(*wkperf.Service)(nil), // registered only by a build with the wkperf tag, and only for opt-in profiling
	}
}

// checkAuditPolicy reports the first reason the audit gateway allowlist does
// not cover every method Wails would bind for the given service instances.
func checkAuditPolicy(instances ...any) error {
	policy, err := auditgate.Default()
	if err != nil {
		return err
	}
	return policy.Verify(instances...)
}

// compareServiceTypes reports every service type that is registered but not
// declared in boundServiceTypes, declared but not registered, or registered
// twice. Services that are conditional on the build or runtime may be absent.
func compareServiceTypes(declared, registered []any) error {
	return compareServiceTypesWith(declared, registered, []any{
		(*plugin.RegistryService)(nil), (*wkperf.Service)(nil),
	})
}

// compareServiceTypesWith is compareServiceTypes with an explicit list of
// declared types that may be absent from the registered instances.
func compareServiceTypesWith(declared, registered, optional []any) error {
	declaredSet := make(map[reflect.Type]bool, len(declared))
	var problems []string
	for _, service := range declared {
		kind := reflect.TypeOf(service)
		if declaredSet[kind] {
			problems = append(problems, fmt.Sprintf("%v is declared twice", kind))
		}
		declaredSet[kind] = true
	}
	optionalSet := make(map[reflect.Type]bool, len(optional))
	for _, service := range optional {
		optionalSet[reflect.TypeOf(service)] = true
	}
	seen := make(map[reflect.Type]bool, len(registered))
	for _, service := range registered {
		kind := reflect.TypeOf(service)
		switch {
		case !declaredSet[kind]:
			problems = append(problems, fmt.Sprintf("%v is registered but not declared in boundServiceTypes", kind))
		case seen[kind]:
			problems = append(problems, fmt.Sprintf("%v is registered twice", kind))
		}
		seen[kind] = true
	}
	for _, service := range declared {
		kind := reflect.TypeOf(service)
		if !seen[kind] && !optionalSet[kind] {
			problems = append(problems, fmt.Sprintf("%v is declared in boundServiceTypes but not registered", kind))
		}
	}
	if len(problems) == 0 {
		return nil
	}
	sort.Strings(problems)
	return fmt.Errorf("registered services differ from boundServiceTypes: %s", strings.Join(problems, "; "))
}

// handleAuditFailure applies the startup policy to an audit check failure. A
// development host is the only profile an audit gateway can front, so only
// there does a stale allowlist stop startup; elsewhere remote audit access is
// simply unavailable and the host keeps running.
func handleAuditFailure(err error, strict bool, warn, fatal func(error)) {
	if err == nil {
		return
	}
	if strict {
		fatal(err)
		return
	}
	warn(err)
}

// auditStartupCheck carries the strictness and reporting for the startup
// audit checks.
type auditStartupCheck struct {
	strict bool
	warn   func(error)
}

func (c auditStartupCheck) fail(err error) {
	handleAuditFailure(err, c.strict, c.warn, func(err error) {
		fmt.Fprintf(os.Stderr, "fatal: %v\n", err)
		os.Exit(1)
	})
}

// verifyAuditPolicy checks that every method of the service instances about
// to be registered is classified by the audit gateway allowlist. It inspects
// the instances actually registered, so conditional services are covered even
// when the drift tests do not build them.
func (c auditStartupCheck) verifyAuditPolicy(instances ...any) {
	c.fail(checkAuditPolicy(instances...))
}

// verifyServiceTypes checks the registered instances against boundServiceTypes.
func (c auditStartupCheck) verifyServiceTypes(registered ...any) {
	c.fail(compareServiceTypes(boundServiceTypes(), registered))
}

// Only the packaged UI Next desktop sets this linker value. Neither a development
// flag nor a channel selected through the environment can turn on hosted delivery.
var fieldGateway string //nolint:gochecknoglobals // set at link time

// unbackedUI reads the manager when it is asked, and not when it is wired: the manager is made after the resource controller. With no manager yet there is no plugin.
func unbackedUI(manager *plugin.Manager) func() bool {
	return func() bool { return *manager != nil && (*manager).HasUnbackedUI() }
}

// main resolves instance identity, initializes services and runs the host.
//
//nolint:funlen // main function is expected to be long
func main() {
	// The environment the host was launched with, before the host adds to it: a terminal's shell starts from it. The first statement of main (main_launch_environment_test.go).
	shellenv.RememberLaunchEnvironment()
	// The runtime_ready startup phase: the loader, Go's runtime and every package init are behind us (plans/06 section 2.3).
	hostperf.Mark(hostperf.MainEntry)
	perfControls, ended := runEarlyModes()
	if ended {
		return
	}
	perf, err := wkperf.Start(perfControls.TracePath, perfControls.ReadyPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fatal: cannot start wkperf: %v\n", err)
		os.Exit(1)
	}
	if perf != nil {
		defer perf.Close()
	}
	profile, releaseProfile, copyFailed := resolveProfile(perf)
	inspectorRequested := profile.Descriptor.Kind == developmentKind && perfControls.InspectorEndpointPath != ""
	var pluginAssets, defaultAssets http.Handler
	var loadThemeBoot func(*http.Request) any
	options := application.Options{
		Name:        profile.Descriptor.DisplayName,
		Description: appName + " " + version.Version,
		Icon:        icon,
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Server: application.ServerOptions{Host: ownservers.ServerHost, Port: ownservers.ServerPort},
		Mac:    window.MacApplicationOptions(),
		Linux:  application.LinuxOptions{ProgramName: appName},
	}
	// Wails logs every error a bound method returns at Error level. A declined confirmation and a cancelled call are the person's
	// answers, so they are logged below it; everything else goes to Wails' own logger as before.
	options.Logger = slog.New(wailslog.New(application.DefaultLogger(options.LogLevel).Handler()))
	// A channel whose copy for a switch failed opens no state. A person is offered to start without the copy; a server has nobody to ask.
	if copyFailed != nil {
		fmt.Fprintf(os.Stderr, "fatal: copy profile for channel switch: %v\n", copyFailed)
		if !application.System.IsServer() {
			hostruntime.AskAboutFailedCopy(application.New(options), profile.Descriptor.DisplayName, copyFailed, func() error {
				return hostruntime.StartWithoutCopy(profile.Descriptor.StateRoot, releaseProfile, func() error {
					var notStarted error
					quit.LaunchSelf(os.Environ(), func(failed error) { notStarted = failed })
					return notStarted
				})
			})
		}
		os.Exit(1)
	}
	options.Assets.Middleware = assetMiddleware(&profile, perf, inspectorRequested, &pluginAssets, &defaultAssets, &loadThemeBoot)
	serverMode := application.System.IsServer()
	nativeQuit := supervisedNativeQuit(&options, profile, serverMode)
	// AppKit runs Wails shutdown synchronously on the main thread. Keep its
	// event loop alive until plugin RPCs and their WebKit callers have drained.
	desktopQuit := quit.InstallGate(&options)
	var bindingTraceHub atomic.Pointer[telemetryhub.Hub]
	browserSockets := chainRequestMiddleware(&options, serverMode, &bindingTraceHub)
	if serverMode {
		hostruntime.LimitServerAnswers(&options)
	}
	if policy := hostruntime.DevelopmentServerMiddleware(profile); policy != nil {
		options.Assets.Middleware = application.ChainMiddleware(policy, options.Assets.Middleware)
	}
	second := quit.NewSecondStart(func() bool { return desktopQuit != nil && desktopQuit.Leaving() }, os.Environ())
	sayNotStarted := func(failed error) {
		fmt.Fprintln(os.Stderr, "could not start again:", telemetryutil.ErrorClass(failed))
	}
	allowOneInstance(&options, profile, second)
	if err := hostruntime.ConfigureNativeProfile(&options, profile); err != nil {
		fmt.Fprintf(os.Stderr, "fatal: native profile storage unavailable: %v\n", err)
		os.Exit(1)
	}
	profile, releaseProfile = lockDevelopmentProfile(&options, profile, releaseProfile)
	publishChildEnvironment(profile)
	stateDir, err := appstate.New(appstate.WithRoot(profile.Descriptor.StateRoot))
	// The app that holds the state is asked to show itself. Wails does that in application.New, which needs no state.
	if errors.Is(err, appstate.ErrHeld) && options.SingleInstance != nil {
		quit.HandOver(func() { application.New(options) }, func(said string) { fmt.Fprintln(os.Stderr, said) }, os.Exit)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "fatal: failed to initialize state directory: %v\n", err)
		os.Exit(1)
	}
	// Deferred before the state's own end, so that it runs after it: the app that starts finds nothing held.
	defer second.LaunchAgain(func() { quit.LaunchSelf(second.Environment(), sayNotStarted) })
	defer stateDir.Close()

	hostCrashDir, hostCrash, hostCrashErr := startCrashCapture(stateDir, profile.Descriptor.Channel, options.SingleInstance)
	atQuitEnd := quit.InstallEnd(&options, hostCrash)
	if desktopQuit != nil {
		// A signal that ends a start is no crash for the next start to tell of.
		desktopQuit.BeforeExit(atQuitEnd.CloseMarker)
	}
	if nativeQuit != nil {
		atQuitEnd.Confirm = nativeQuit.PostShutdown
	}
	// A development build crashes here on purpose when OMNIVIEW_TEST_CRASH says so (internal/telemetry/crashcapture/crash_trigger_dev.go).
	crashcapture.FireTestCrash(os.Getenv)

	// Wails decides the production-channel singleton before writable settings
	// open, even for two explicit roots in one channel. The canonical root
	// flock above remains authoritative for every profile; duplicate-root
	// launches fail early and do not promise focus/activation.
	perf.Mark("host.wails.new.entry")
	app := application.New(options)
	perf.Mark("host.wails.new.return")
	prepareRuntime(profile, releaseProfile)

	// Open bbolt settings store. The store learns which core settings are
	// credentials from their definitions, so that clearing or replacing one removes
	// its old bytes from the database file.
	logDir := stateDir.Logs().ResolvePath("")

	fieldInstall := fieldGateway != "" && profile.Descriptor.Kind == "production" && profile.Descriptor.Channel == "feature-ui-next"
	telemetryDev := version.IsDevelopment() && !fieldInstall
	settingsStore, coreDefinitions := openSettingsStore(stateDir, telemetryDev)
	if settingsStore != nil {
		defer settingsStore.Close()
		if migrateErr := settingsstore.MigrateFromGOB(stateDir.Root(), settingsStore); migrateErr != nil {
			fmt.Fprintf(os.Stderr, "warning: settings migration had errors: %v\n", migrateErr)
		}
	}

	visualAssets, coreSettings := loadCoreSettings(stateDir, settingsStore, coreDefinitions)
	networkController, networkTransport := installNetwork(coreSettings)
	settingsProvider := coreSettings.Provider()
	artworkHold, visualArtwork := openArtwork(stateDir, settingsStore, coreSettings, settingsProvider, visualAssets, networkTransport)
	telemetryCfg, levelInputs, policyErr := telemetryConfig(telemetryDev, coreSettings)
	applicationDiagnostics, diagnosticsHTTP := openDiagnostics(profile, perf, telemetryCfg)
	atQuitEnd.CloseDiagnostics = func() {
		if diagnosticsHTTP != nil {
			_ = diagnosticsHTTP.Close()
		}
		_ = applicationDiagnostics.Close()
	}

	telemetrySvc := startTelemetry(app, telemetryCfg, fieldInstall, applicationDiagnostics, stateDir, logDir)
	bindingTraceHub.Store(telemetrySvc.Hub())
	startupJoin, stalls, appState, procSampler := startSampling(app, telemetrySvc, serverMode)
	// The diagnostics endpoint serves the hub's status and local store (plan 02 §2.9).
	diagnosticsHTTP.SetTelemetry(appdiagnostics.HubSource(telemetrySvc.Hub))
	log := newHostLogger(telemetrySvc, hostCrashErr)
	crashReportGateway, crashFlow := startCrashFlow(telemetrySvc, stateDir, hostCrashDir, levelInputs, policyErr, log)
	settingsStore.SetLogger(log.Named("settings"))

	audit := auditStartupCheck{
		strict: profile.Descriptor.Kind == developmentKind,
		warn: func(err error) {
			telemetryutil.LogError(context.Background(), log, logging.LevelWarn, "remote audit access is unavailable until the audit allowlist is fixed", err)
		},
	}

	if settingsStore == nil {
		log.Warnw(
			context.Background(),
			"settings persistence disabled; all settings will use defaults",
		)
	}

	hostProfiling := startHostProfiling(settingsProvider, coreSettings, log)
	defer hostProfiling.Close()

	// Setup the plugin systems
	mcpAuthority := mcprelay.NewAuthority()
	resourceBoundary := invocation.NewBoundary(mcpAuthority)
	// Without a settings store the rules applied are defaults, not the saved ones:
	// the images saved rules use are then never released.
	visualEngine := derived.NewEngine(derived.Options{Assets: visualAssets, Artwork: visualArtwork,
		UnsavedRules: settingsStore == nil, Logger: log.Named("visuals")})
	resourceController := resource.NewController(log, settingsProvider, stateDir.PluginStore, resourceBoundary)
	actionTraceFilter := telemetrySvc.TraceExportFilter()
	resourceController.SetTraceStageFilter(actionTraceFilter)
	var pluginManager plugin.Manager
	presenter := consent.NewPresenter(app, func() consent.Theme {
		return consent.ThemeOf(coreSettings.CategoryValues("appearance"), pluginManager.BuiltinTheme)
	}, resource.ConnectionTiles(resourceController, visualAssets.Small))
	presenter, openQuestions := quit.CountQuestions(presenter)
	// A page's question names its plugin as the plugin manager knows it; without a name it says the id.
	broker := actions.NewBroker(presenter, actions.WithPluginNames(func(id string) string {
		meta, _ := pluginManager.GetPluginMeta(id)
		return meta.Name
	}), actions.WithPresence(atscreen.Here, atscreen.Awake))
	endings := resourceController.Endings(presenter)
	resourceController.SetBroker(broker)
	resourceController.SetDerived(visualEngine)
	// Before a plugin starts: the image store collects nothing until it knows which pictures connections have.
	if picturesErr := resource.KeepConnectionPictures(resourceController, stateDir.Plugins()); picturesErr != nil {
		log.Warnw(context.Background(), "saved connection looks could not all be read; no stored image is collected until they can be, which is tried every hour", "errorClass", telemetryutil.ErrorClass(picturesErr))
	}
	windowLog := invocation.WithLogger(log.Named("window-realm"))
	var resourceUIRealm *invocation.WindowRealm
	if browserSockets == nil {
		resourceUIRealm = invocation.NewWindowRealm(resourceController.RetireSourceOwner,
			windowLog, invocation.WithNativeWindowCreation(app.Window.OnCreate))
	} else {
		// Server-mode registry windows never emit a native close event.
		resourceUIRealm = invocation.NewWindowRealm(resourceController.RetireSourceOwner, windowLog)
	}
	resourceUIRealm.OnPageEnd(func(_ invocation.WindowIdentity, scope *invocation.Scope) {
		resourceController.EndSourcePage(scope.Principal().Owner())
	})
	// Each window is told the events of its own source views through the window that the realm names for it when they are sent, and through no other.
	resourceController.SetViewWindows(resourceUIRealm)
	authenticatedWindows := invocation.NewAuthenticatedWindows(resourceUIRealm)
	attachInventory, closeInventory := resourceinventory.Configure(stateDir, resourceController, log)
	if closeInventory != nil {
		defer closeInventory()
		app.OnShutdown(closeInventory)
	}
	inventoryBinding := resource.NewEstateInventoryBinding(authenticatedWindows, attachInventory)
	resourceVisuals := derived.NewResourceVisuals(visualEngine, resourceUIRealm, visualAssets)
	// Only a window the realm saw the host create is shown the session of an agent that made an action, in the snapshot it is answered with: a page of a browser, and a session of
	// the audit gateway, are not. No event carries it: in server mode the broadcast below reaches every page and every socket, whichever subscription the change was built for.
	var broadcastActivity func(string, activity.Change)
	if browserSockets != nil {
		broadcastActivity = func(topic string, change activity.Change) { app.Event.Emit(topic, change) }
	}
	activityFeeds := activity.NewWindowFeeds(broadcastActivity)
	activityService, err := activity.NewService(stateDir.RootDir(), activityFeeds.Deliver, activity.WithHostWindows(resourceUIRealm))
	if err != nil {
		fmt.Fprintf(os.Stderr, "fatal: cannot open activity history: %v\n", err)
		os.Exit(1)
	}
	if failure := activityService.LoadFailure(); failure != nil {
		// Class only: the decoder error can describe file content.
		log.Errorw(context.Background(), "activity history unreadable; starting empty",
			"file", failure.File, "quarantine", failure.Quarantine,
			"errorClass", telemetryutil.ErrorClass(failure.Cause), "errorType", fmt.Sprintf("%T", failure.Cause))
	}

	// The graph history of this build: the one a build that includes it provides, and for every other build the backend
	// that says it is not here. It creates nothing on disk until it records; the service closes it at shutdown.
	graphHistoryBackend, graphHistoryErr := graphhistory.Open(graphhistory.Config{
		Directory: resource.GraphHistoryDirectory(stateDir.RootDir()),
		Options:   graphhistory.Options{Now: nil},
		Logger:    log.Named("graph-history"),
	})
	if graphHistoryErr != nil {
		// Class only: the text of a file error names a path.
		log.Errorw(context.Background(), "graph history unavailable", "errorClass", telemetryutil.ErrorClass(graphHistoryErr))
	}
	graphHistorySettings := coresettings.NewGraphHistoryReader(settingsProvider)
	// The host's record of how it recorded the details of each type, and of what a person decided about the older ones: the history
	// cannot say whether a version ever held details, so only this can.
	graphDetails := resource.NewGraphHistoryDetailsRecord(stateDir.RootDir(), log.Named("graph-history"))
	graphIngest := resource.NewGraphIngest(resourceController, graphHistoryBackend, graphHistorySettings, log.Named("graph-history"), graphDetails)
	// The values of the keys of a sensitive kind are stored as a keyed hash, under a key of the instance's custody. The key, and the record of its scope in the state root, are made when a plan, a walk or a pass
	// that holds a kind that is sensitive first asks for them, and not before: while no kind that is held is sensitive nothing touches the custody and nothing is written. The ingest, the live walk and the keys of the
	// connections take one policy, which says which kinds are sensitive and what hashes their values; it is made here, and given to each.
	graphKeys := credentials.GraphKeys(profile.Descriptor, stateDir.RootDir())
	defer graphKeys.Close()
	// The host's own list of sensitive kinds goes here, and nowhere else. It has none yet, and the SDK marks no core kind sensitive, so no kind is sensitive today and nothing touches the custody.
	graphKeyPolicy := resource.NewGraphKeyPolicy(graphKeys, nil)
	graphIngest.SetKeyPolicy(graphKeyPolicy)
	// What follows the runs of actions that the host tracks: the graph records a run when its history is in this build, and the sources that read what a run changed are read again when it ends.
	var runHistories []actions.RunHistory
	if graphHistoryErr == nil && graphhistory.InBuild() {
		// The history's live index holds key digests in memory, so the hub can join a resource that is not recorded to one that is.
		// Without an open history there is no reader, and installing the feed would start unnecessary plugin reads.
		graphLinks := links.New(links.DefaultLimits())
		defer graphLinks.Close()
		graphIngest.SetLinks(graphLinks)
		runHistories = append(runHistories, graphIngest)
	}
	// What is paused, suspended, cordoned or stopped through this host and still so (backend/pkg/leftopen).
	leftOpenConnections, watchLeftOpen, err := resource.LeftOpen(resourceController)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fatal: %v\n", err)
		os.Exit(1)
	}
	declarations, ok := resourceController.(interface {
		Declared(plugin string, route resourcev2.AccessRoute, typ, id string) (sdkaction.Descriptor, bool)
	})
	if !ok {
		fmt.Fprintln(os.Stderr, "fatal: the resource controller does not answer declarations")
		os.Exit(1)
	}
	var leftOpenDatabase leftopen.Database
	if settingsStore != nil {
		leftOpenDatabase = settingsStore
	}
	leftOpen := leftopen.Open(leftopen.Config{
		Now:      time.Now,
		Database: leftOpenDatabase, Descriptors: declarations.Declared, Connections: leftOpenConnections,
		Changed: func(revision uint64) {
			app.Event.Emit(leftopendesktop.ChangedEvent, map[string]uint64{"revision": revision})
		},
	})
	defer leftOpen.Close()
	watchLeftOpen(leftOpen)
	actionHistory := actions.JoinRunHistories(append(runHistories, resourceController.RefreshAfterRuns(), leftOpen)...)
	// The history's files are in the state root, so the disk that holds the root is the one a compaction needs room on. References are
	// checked against the binding of their route, which asks the plugin for its catalog once and not for each resource of a read.
	graphHistoryAdmission := resource.NewGraphHistoryAdmission(graphIngest.ValidateReference, resourceUIRealm, resourceBoundary,
		graphHistorySettings, graphIngest, log.Named("graph-history"))
	// One policy says what a caller may read of the recorded graph: the ingest says what each connection observes and what the host records of itself, the person's switches
	// which connections are recorded, and the transport which windows it authenticated. An agent reads the connections that the relay's settings allow its session, which the relay's
	// authority says for each call, and every other rule of the policy holds for it as it holds for any caller: the tools of the graph family are what asks.
	// The plugin manager, which is built below, knows the manifests that the windows and the checks of one plugin are lent
	// another's types by.
	pluginLending := func(consumer, owner string) resource.PluginLending {
		return plugin.LendingOf(pluginManager, consumer, owner)
	}
	lenders := resource.NewLenders(pluginLending, resourceController)
	graphAccess := access.New(graphIngest, access.WithRecording(graphHistorySettings.Enabled), access.WithWindows(authenticatedWindows), access.WithHost(graphIngest),
		access.WithHostWindows(authenticatedWindows), access.WithAgents(mcpAuthority), access.WithLending(lenders))
	// The same policy says what a contributor's view reads of the page's plugin.
	resourceController.SetLending(graphAccess)
	// The hub is the one reader of the history: the service that reads the graph for a window, and the one that maintains the history, ask it.
	graphLive := resource.NewGraphLive(resourceController, resourceBoundary)
	graphLive.SetKeyPolicy(graphKeyPolicy)
	graphHub := resource.NewGraphHub(graphHistoryBackend, graphHistoryAdmission, graphAccess, graphLive)
	// A confirmation of a destructive action counts what depends on its target through the hub, as the window of the person who is asked.
	graphReads := resource.NewGraphReadPool(graphHistoryAdmission)
	resourceController.SetDependents(resource.NewGraphDependents(resourceBoundary, graphHub, graphReads))
	graphHistoryAdmin := resource.NewGraphHistoryAdminService(graphHistoryAdmission, graphHub, graphquery.NewPresence(graphHistoryBackend), graphHistoryBackend,
		resource.NewGraphHistoryActivity(activityService),
		resource.WithDiskSpace(func() (uint64, error) { return diskspace.Available(stateDir.Root()) }))

	settingsController := settings.NewController(log, settingsStore)
	coreSettings.AttachPlugins(settingsController)
	settingsController.OnConnectionSettingsChange(coreSettings.ConnectionChanged)
	defer settingseffects.Wire(settingsController, resourceController, log.Named("settings-effects"))()

	execController, networkerController, logsController, logsV2Controller, metricController := newUICapabilityControllers(
		log, settingsProvider, resourceController, resourceUIRealm,
	)
	var windowService *window.Service
	raiseMainWindow := func() error {
		if windowService == nil {
			return errors.New("the window service is not ready")
		}
		return windowService.Focus(window.MainWindowName)
	}
	// Who answers a grant and a question of datasource settings: a development instance's approver says yes, and every other instance asks a person in the consent window.
	approver := signalshost.CredentialApprover(credentials.DevelopmentInstance(profile.Descriptor), broker, func(ctx context.Context) (invocation.Principal, error) {
		_, scope, admitErr := authenticatedWindows.AdmitCaller(ctx)
		if admitErr != nil {
			return invocation.Principal{}, admitErr
		}
		return scope.Principal(), nil
	})
	// The question about a binding names plugins as the plugin manager knows them.
	pluginName := func(id string) (string, error) {
		meta, metaErr := pluginManager.GetPluginMeta(id)
		return meta.Name, metaErr
	}
	resourceController.SetPluginNames(func(id string) string {
		name, _ := pluginName(id) // Without a name the question says the id.
		return name
	})
	resourceController.SetUnbackedUI(unbackedUI(&pluginManager))
	resourceController.SetWindowFocused(signalshost.WindowFocused)
	names := signalshost.ConnectionNames(resourceController, resourceUIRealm, pluginName)
	// The one signals hub reads under the same policy as the graph, and reads nothing as the host of a connection that is
	// not connected. It is told of each plugin stop and crash by the controller the manager runs, and here of each
	// connection change and source retirement. The checks, which are built below, say what is connected.
	var checkHost *resource.CheckHost
	connected := func(key access.Key) bool { return checkHost.Connected(key.Plugin, key.Connection) }
	sourceQuestions := signalshost.ConfigApproverFor(approver, broker, func(open bool) { app.Event.Emit(signalshost.AskingTopic, strconv.FormatBool(open)) })
	signals, err := signalshost.NewHostSignals(log, graphAccess, signalshost.SignalLending{Policy: graphAccess, BorrowersOf: func(owner string) []string {
		return plugin.BorrowersOf(pluginManager, owner)
	}}, connected, authenticatedWindows,
		signalshost.UIReferenceAdmitter(resourceController, resourceUIRealm), resourceController.ReferenceCurrent,
		// Every window and socket is sent every event: a session's topic says which session a payload is of.
		func(topic, payload string) { app.Event.Emit(topic, payload) }, signalshost.ScopeRetirements(resourceUIRealm), sourceQuestions, settingsStore, names, pluginName, signalshost.FormPress(resourceController.FormStands))
	if err != nil {
		fmt.Fprintf(os.Stderr, "fatal: %v\n", err)
		os.Exit(1)
	}
	// A grant's question about a connection goes with the connection.
	closed := signalshost.NewClosings()
	resourceController.OnCatalogRetired(closed.Closed)
	resourceController.OnCatalogRetired(activityService.EndRunLogs)
	signals.RetireOnConnectionChanges(resourceController, func(pluginID, connectionID string) func() {
		closed.Closed(pluginID, connectionID)
		return metricController.BeginConnectionChange(pluginID, connectionID)
	})
	// Evidence of which system is behind each connection is kept from the first listing on.
	organized := organizationhost.Open(stateDir.Root(), profile.Descriptor.Channel, settingsStore, organizationhost.Names{
		App: func(id string) string {
			name, _ := pluginName(id) // One that is not loaded has the name that it had.
			return name
		},
		Connection: func(pluginID, connectionID, source string) string {
			return resource.DisplayedConnectionName(resourceController, pluginID, connectionID, source)
		},
	}, log.Named("organization"))
	organizationhost.Follow(resourceController, organized, log.Named("organization"))
	if organized != nil {
		defer organized.Close()
	}
	app.OnShutdown(signals.Close)
	app.OnShutdown(visualArtwork.Close)
	// Checks read the connected connections through followers of their own, whether or not their history is recorded.
	var checkDatabase checksettings.Database
	if settingsStore != nil {
		checkDatabase = settingsStore
	}
	// Every window and socket is told that findings changed, and reads again what it shows.
	checkEvents := checksdesktop.NewEvents(func(topic, payload string) { app.Event.Emit(topic, payload) })
	var checkHostErr error
	checkStore := checksettings.Open(checkDatabase)
	// The list of problems keeps what a person snoozed beside the other settings.
	var problemDatabase problems.Database
	if settingsStore != nil {
		problemDatabase = settingsStore
	}
	problemList := problems.New(problemDatabase)
	defer problemList.Close()
	checksInBackground := func() bool {
		on, _ := coreSettings.CategoryValues(coresettings.Checks.ID)["background"].(bool)
		return on
	}
	checkHost, checkHostErr = resource.NewCheckHost(resourceController, resource.CheckHostOptions{
		Settings: checkStore,
		// A removed connection leaves no snooze, and an uninstalled plugin, told with no connection, none of its own. One
		// that could not be written is ended here all the same.
		Removed: func(pluginID, connection string) {
			leftOpen.Forget(pluginID, connection)
			if connection == "" {
				_ = problemList.ForgetPlugin(pluginID)
				return
			}
			_ = problemList.Forget(pluginID, connection)
		},
		Background:  checksInBackground,
		Development: profile.Descriptor.Kind == developmentKind,
		Clock:       checks.SystemClock(),
		Log:         log.Named("checks"),
		Wake:        checkWake(graphIngest.FindingsChanged, checkEvents),
		Covered:     checkEvents.Changed,
		Sinks:       nil,
		Signals:     signals.Checks,
		Lending:     pluginLending,
	})
	if checkHostErr != nil {
		fmt.Fprintf(os.Stderr, "fatal: %v\n", checkHostErr)
		os.Exit(1)
	}
	// Fixes judge with the checks and run through the hub, which asks a person before each. Only the window service asks
	// for one.
	checkFixes := checkfix.New(checkHost, checkHost.Actions(), checkfix.Options{
		Clock: checks.SystemClock(), Published: checkEvents.Changed,
		PluginName: func(id string) string {
			name, _ := pluginName(id)
			return name
		},
	})
	checkHost.SetFixes(checkFixes)
	app.OnShutdown(checkFixes.Close)
	// Links findings to their causes, which the source of the checks waits for a moment.
	var checkProblems *problemsource.Source
	checkCauses := causes.New(context.Background(), causes.Config{
		Host: checkHost, Checks: checkHost.Engine(), Graph: resource.NewGraphCauses(resourceBoundary, graphHub, graphReads), Links: problemList,
		Read: func(pluginID, connection string) { checkProblems.Changed(pluginID, connection) },
	})
	checkProblems = problemsource.New(problemsource.Config{
		Host: checkHost, Registry: problemList, Checks: checkHost.Engine().Checks, Damaged: checkStore.Damaged,
		Holding:    checkCauses.Holding,
		Background: checksInBackground,
	})
	defer checkProblems.Close()
	defer checkCauses.Close()
	checkHost.OnChange(checkProblems.Changed)
	checkHost.OnChange(checkCauses.Changed)
	// Visual rules read the worst finding of an object and how many it has.
	checkFacts := factsource.New(checkHost, visualEngine)
	defer checkFacts.Close()
	checkHost.OnChange(checkFacts.Changed)
	checkProblems.Changed("", "")
	// What a person has open, as far as an agent may be told it: the store holds what the windows send, and the view
	// answers of it, of what the host holds of its plugins and of what the checks found.
	pageStore := agentcontext.NewStore()
	pageHost, pageHostErr := resource.NewPageContext(resourceController, func(id string) (string, bool) {
		name, nameErr := pluginName(id)
		return name, nameErr == nil
	})
	if pageHostErr != nil {
		fmt.Fprintf(os.Stderr, "fatal: %v\n", pageHostErr)
		os.Exit(1)
	}
	pageHealth := healthsource.New(healthsource.Config{
		Host: checkHost, Registry: problemList, Published: checkProblems, Checks: checkHost.Engine().Checks,
		Causes: healthsource.CausesOf(func() func(*problems.Record) bool { return problemsdesktop.AccessOf(checkHost).Record }),
	})
	pageSignals := contextsource.New(contextsource.Config{
		Hub: signals.Hub, Serves: signals.Checks.Serves, Now: time.Now,
		AfterFunc: func(wait time.Duration, run func()) { time.AfterFunc(wait, run) },
	})
	pageView := agentcontext.NewView(pageStore, pageHost, pageHost, pageHealth, pageSignals, pageWindows{&windowService}, time.Now)
	app.OnShutdown(pageView.Close)
	pageHost.Observe(pageView.Changed)
	pageEvents := agentcontextdesktop.NewEvents(pageStore, func(topic, payload string) { app.Event.Emit(topic, payload) })
	// What the host itself knows is wrong. The alerts name connections as the connections' source read them, and are
	// worded again after each of its reads.
	problemPlugin := func(id string) string {
		if name, nameErr := pluginName(id); nameErr == nil && name != "" {
			return name
		}
		return id
	}
	var alertProblems atomic.Pointer[problemsources.Alerts]
	var runProblems atomic.Pointer[problemsources.Actions]
	connectionProblems := problemsources.NewConnections(problemsources.ConnectionsConfig{
		Registry: problemList, PluginName: problemPlugin,
		TurnedOff: func(id string) (bool, bool) {
			enabled, installed := pluginManager.PluginEnabled(id)
			return installed && !enabled, !installed
		},
		Listed:  func() map[string][]string { return resource.ListedConnections(resourceController) },
		SignIns: func() map[string]map[string]resource.SignInValues { return resource.ListedSignIns(resourceController) },
		States: func(ctx context.Context, plugin string) ([]resource.ConnectionState, error) {
			return resource.PluginConnectionStates(invocation.HostContext(ctx), resourceController, plugin)
		},
		Read: func() {
			if alerts := alertProblems.Load(); alerts != nil {
				alerts.Changed()
			}
			if runs := runProblems.Load(); runs != nil {
				runs.Changed()
			}
		},
	})
	defer connectionProblems.Close()
	// A plugin that had stopped by itself changes no connection when it is turned off.
	app.Event.On("plugin/enablement_changed", func(*application.CustomEvent) { connectionProblems.Changed() })
	if observeErr := resource.OnConnectionsChange(resourceController, func() {
		connectionProblems.Changed()
		pageView.Changed()
	}); observeErr != nil {
		fmt.Fprintf(os.Stderr, "fatal: %v\n", observeErr)
		os.Exit(1)
	}
	alerts := problemsources.NewAlerts(problemsources.AlertsConfig{
		Registry: problemList, PluginName: problemPlugin, ConnectionName: connectionProblems.Name,
		Records: func() []activity.Record { return activityService.Snapshot().Records },
	})
	defer alerts.Close()
	activityService.OnAlertsChange(alerts.Changed)
	alertProblems.Store(alerts)
	alerts.Changed()
	// The runs of actions that failed or are stalled. A row of a fix names its finding.
	runs := problemsources.NewActions(problemsources.ActionsConfig{
		Registry: problemList, PluginName: problemPlugin, ConnectionName: connectionProblems.Name,
		Runs: activityService.TroubledRuns, TypeNames: checkHost.TypeNames,
		CheckTitle: func(id string) string {
			for _, loaded := range checkHost.Engine().Checks() {
				if loaded.Data.ID == id {
					return loaded.Data.Title
				}
			}
			return ""
		},
	})
	defer runs.Close()
	activityService.OnTroubleChange(runs.Changed)
	runProblems.Store(runs)
	runs.Changed()
	// A row names its plugin as the manager knows it, and a plugin that is not loaded is named by its id: what was read meanwhile is worded again once it runs, and once
	// its load has failed, which sends no state change.
	for _, event := range []string{plugin.EventStateChange, plugin.EventUnloaded} {
		app.Event.On(event, func(*application.CustomEvent) {
			alerts.Changed()
			runs.Changed()
		})
	}
	// The connections that the checks read, and whether the list may lack what they first find of one: the window service and the views say it.
	problemReads := func() ([]problemsdesktop.Read, bool) {
		// Asked first: what waits for a rebuild of the list is not in it yet.
		checking := checkProblems.Behind("", "")
		reads := checkHost.Reads()
		read := make([]problemsdesktop.Read, len(reads))
		for i, one := range reads {
			read[i] = problemsdesktop.Read{Plugin: one.PluginID, Connection: one.Connection, Answered: one.Answered, Off: one.Off}
			checking = checking || !one.Answered
		}
		return read, checking
	}
	problemService, problemServiceErr := problemsdesktop.New(problemsdesktop.Config{
		Registry: problemList, Windows: authenticatedWindows, Host: checkHost,
		Checks: problemReads,
		// The list's rebuild follows every change of what the checks of a connection hold, one that adds no row among them.
		FollowChecks: checkProblems.Follow,
		Behind:       checkProblems.Behind,
		Emit:         func(topic, payload string) { app.Event.Emit(topic, payload) },
	})
	if problemServiceErr != nil {
		fmt.Fprintf(os.Stderr, "fatal: %v\n", problemServiceErr)
		os.Exit(1)
	}
	// The service of actions is made below, and no press reaches the checks' before the application runs.
	var actionService *actions.Service
	checkService, checkServiceErr := checksdesktop.New(checksdesktop.Config{
		Engine: checkHost.Engine(), Host: checkHost, Windows: authenticatedWindows, Events: checkEvents,
		Settings: checkStore, Packs: checkPackReports{manager: &pluginManager}, Fixes: checkFixes, Health: pageHealth,
		Press: func(ctx context.Context, pluginID, token string) (context.Context, func(), error) {
			return actions.FollowPress(ctx, actionService, pluginID, token)
		},
		Snoozed: func(pluginID, connection, finding string) bool {
			return problemsource.Snoozed(problemList, pluginID, connection, finding, time.Now())
		},
	})
	if checkServiceErr != nil {
		fmt.Fprintf(os.Stderr, "fatal: %v\n", checkServiceErr)
		os.Exit(1)
	}
	graphQuery := resource.NewGraphQueryService(graphHistoryAdmission, graphHub, graphAccess, checkHost)
	metricController.SetMetricPreferencesStore(settingsStore)
	metricController.SetMetricStateRoot(stateDir.RootDir())

	kept := organizationhost.NewKept(organized, log.Named("organization"))
	dataController := data.NewController(log, stateDir, func(change data.Changed) {
		app.Event.Emit(data.ChangedEvent, change)
		kept.Changed(change)
		if change.Key == derived.FoldersDataKey {
			visualEngine.ReloadFolders(change.PluginID)
		}
	})
	kept.ReadFrom(dataController)
	// Connection folders live in each plugin's data; folder rules read their names.
	visualEngine.SetFolderSource(func(plugin string) []derived.NamedInput {
		document, readErr := dataController.Get(plugin, derived.FoldersDataKey)
		if readErr != nil {
			return nil
		}
		return derived.ParseFolders(document)
	})

	pluginLogManager := openPluginLogs(logDir, telemetrySvc, log)

	pluginRegistryClient := registry.NewClient("").WithLogger(log.Named("registry")).WithHostReleaseChannel(profile.Descriptor.Channel)
	// Product-owned providers are selected at compile time, never by installed metadata.
	builtinCatalog, err := plugin.NewCatalog([]plugin.CatalogEntry{
		grafana.CatalogEntry(func() (*os.Root, error) {
			const statePath = "builtin/grafana"
			if err := stateDir.RootDir().MkdirAll(statePath, 0700); err != nil {
				return nil, err
			}
			return stateDir.RootDir().OpenRoot(statePath)
		}),
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "fatal: invalid built-in plugin catalog: %v\n", err)
		os.Exit(1)
	}
	pluginManager = plugin.NewManager(
		log,
		stateDir.RootDir(),
		stateDir.Plugins(),
		resourceController,
		settingsController,
		execController,
		networkerController,
		logsController,
		logsV2Controller,
		metricController,
		signals.Controller,
		resourceBoundary,
		nil,
		settingsProvider,
		pluginRegistryClient,
		func(id string) (plugin.TelemetryEnvConfig, error) {
			return pluginTelemetryConfig(telemetrySvc, id)
		},
		builtinCatalog,
	)
	// An uninstall releases the plugin's cached store and data roots, so that a
	// plugin installed again under the same ID gets roots on its new directories.
	pluginManager.SetPluginStateReleaser(stateDir.ReleasePluginRoots)
	pluginManager.SetPrepareReplace(endings.PreparePlugin, endings.EndPluginIdle)
	// After a crash loop the person may have asked for one launch with no plugins (plans/05 section 2.5).
	plugin.SetSafeStart(pluginManager, crashsend.ConsumeSafeStart(stateDir.RootDir().ResolvePath("telemetry")))
	pluginManager.SetVisualPacks(visualEngine)
	// A run of a fix names its check by the title that its pack gives it.
	pluginManager.SetCheckPacks(checkHost.Engine(), func(pluginID string) {
		checkHost.PacksChanged(pluginID)
		runs.Changed()
	})
	viewStore := new(views.Store)
	pluginManager.SetViewFiles(viewStore, func(revision uint64) {
		app.Event.Emit(views.ChangedEvent, map[string]uint64{"revision": revision})
	})
	// The credential store opens with the key custody of this instance, and an uninstall erases the plugin's records
	// from it as one of its last steps. A store that cannot be opened, or is locked, does not stop the host.
	credentials.Wire(context.Background(), pluginManager, profile.Descriptor, stateDir.RootDir(), log)
	// The graph history records the credentials and their issuers, with no label and nothing they are made of.
	graphIngest.SetCredentialFacts(pluginManager)
	// A plugin that is uninstalled is erased from the saved connections of signals, so that a new one under its id is told nothing.
	pluginManager.AddUninstallObserver(signals.Uninstalls)
	pluginManager.AddUninstallObserver(organizationhost.NewPlugins(organized, kept))
	for _, changed := range []string{plugin.EventStateChange, plugin.EventUnloaded, "plugin/enablement_changed", plugin.EventInventoryChanged} {
		app.Event.On(changed, func(*application.CustomEvent) { organizationhost.NewPlugins(organized, kept).Stand(pluginManager) })
	}
	// The hub lends and binds the sign-ins of datasources, and removes what an earlier run left of set-ups that did not finish, before any plugin starts.
	signals.Hub.SetSignIns(context.Background(), plugin.NewDatasourceSignIns(pluginManager))
	// A token that a person binds, replaces or removes is used at the next read, and nothing read with the one before is kept.
	plugin.OnBoundSecretChange(pluginManager, signals.Hub.SignInChanged)
	plugin.ConfigureActivities(pluginManager, resourceController, activityService, actionHistory)
	// A plugin's backend reads the graph of its own connections through the hub, as the principal the host issues for each generation of its process. Every call is audited with who made it and what
	// it was, and nothing of its parameters or its answer.
	plugin.ConfigureHostGraph(pluginManager, resource.NewHostGraphServer(graphHistoryAdmission, graphHub, func(event resource.HostGraphEvent) {
		log.Infow(context.Background(), "plugin graph call audit", "event", event)
	}))
	// Running plugins follow the consent level with no restart (plan 03 §2.4).
	telemetrySvc.OnLevel(func(state telemetry.LevelState) { plugin.SetTelemetryLevel(pluginManager, state.Level) })
	telemetry.RegisterPluginProcessSource(func() []telemetry.PluginProcess {
		var processes []telemetry.PluginProcess
		for _, info := range pluginManager.GetPluginProcesses() {
			// Only verified, separately owned child processes; in-process plugins share the host.
			if info.Ownership == "verified" && info.Identity != nil && info.Error == "" {
				processes = append(processes, telemetry.PluginProcess{PluginID: info.PluginID, PID: info.Identity.PID})
			}
		}
		return processes
	})

	telemetry.RegisterPluginDiagnosticsSource(pluginManager.DiagnosticsTargets)

	// Wire crash recovery: when a plugin crash is detected by the resource
	// controller's event listeners, the manager will attempt to reload it.
	resourceController.SetCrashCallback(pluginManager.HandlePluginCrash)

	devServerManager := devserver.NewDevServerManager(
		log,
		stateDir.RootDir(),
		stateDir.Plugins(),
		&plugin.PluginRefAdapter{Mgr: pluginManager},
		&plugin.PluginReloaderAdapter{Mgr: pluginManager},
		settingsProvider,
	)
	if profile.Descriptor.Kind == "development" {
		home, err := os.UserHomeDir()
		if err != nil {
			fmt.Fprintf(os.Stderr, "fatal: cannot locate workspace session registry: %v\n", err)
			os.Exit(1)
		}
		err = devServerManager.ConfigureWorkspace(profile, filepath.Join(home, ".omniview-dev", "sessions"))
		if err != nil {
			fmt.Fprintf(os.Stderr, "fatal: cannot configure managed workspace: %v\n", err)
			os.Exit(1)
		}
		bridgeEndpoint, bridgeTokenFile := os.Getenv("OMNIVIEW_PROCESS_BRIDGE_ENDPOINT"), os.Getenv("OMNIVIEW_PROCESS_BRIDGE_TOKEN_FILE")
		if (bridgeEndpoint == "") != (bridgeTokenFile == "") {
			fmt.Fprintln(os.Stderr, "fatal: incomplete managed process supervisor capability")
			os.Exit(1)
		}
		if bridgeEndpoint != "" {
			source, err := profile.Workspace.RepositoryPath("omniview")
			if err != nil {
				fmt.Fprintln(os.Stderr, "fatal: cannot resolve managed host source")
				os.Exit(1)
			}
			host, err := devsession.CaptureProcess(os.Getpid(), devsession.ProcessOwner{WorkspaceID: profile.Descriptor.WorkspaceID, Generation: profile.Descriptor.Generation, Role: "host", Source: source})
			if err != nil {
				fmt.Fprintln(os.Stderr, "fatal: cannot capture managed host identity")
				os.Exit(1)
			}
			profile.Descriptor.Process = host
			config := devsession.ProcessBridgeConfig{Endpoint: bridgeEndpoint, TokenFile: bridgeTokenFile, WorkspaceFile: profile.Workspace.ManifestPath, WorkspaceID: profile.Descriptor.WorkspaceID, Generation: profile.Descriptor.Generation, Host: host}
			if nativeQuit != nil {
				app.Event.RegisterApplicationEventHook(events.Common.ApplicationStarted, func(_ *application.ApplicationEvent) {
					nativeQuit.Start(config)
				})
				defer nativeQuit.Close()
			}
			if err = devServerManager.ConfigureProcessSupervisor(config); err != nil {
				fmt.Fprintf(os.Stderr, "fatal: cannot configure managed process supervisor: %v\n", err)
				os.Exit(1)
			}
		}
		if raw := os.Getenv("OMNIVIEW_PLUGIN_PNPM_COMMANDS"); raw != "" {
			var commands map[string]devserver.PNPMCommand
			decoder := json.NewDecoder(strings.NewReader(raw))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&commands); err != nil {
				fmt.Fprintln(os.Stderr, "fatal: invalid workspace package-manager command map")
				os.Exit(1)
			}
			if decoder.Decode(new(any)) != io.EOF {
				fmt.Fprintln(os.Stderr, "fatal: workspace package-manager command map must contain one JSON value")
				os.Exit(1)
			}
			if err := devServerManager.ConfigurePNPMCommands(commands); err != nil {
				fmt.Fprintln(os.Stderr, "fatal: cannot configure source-bound workspace package managers")
				os.Exit(1)
			}
		}
		if os.Getenv("OMNIVIEW_WORKSPACE_GRAPH_WATCH") == "1" {
			if err := devServerManager.ConfigureDependencyWatching(false); err != nil {
				fmt.Fprintf(os.Stderr, "fatal: cannot configure workspace watch ownership: %v\n", err)
				os.Exit(1)
			}
		}
	}

	// Wire the dev server checker into the plugin manager so the old watcher
	// skips plugins managed by DevServerManager.
	pluginManager.SetDevServerChecker(devServerManager)
	pluginManager.SetDevServerManager(devServerManager)
	// The plugins linked for development: one service that the window's developer page and the agent tools of the MCP relay
	// both read and drive.
	var devProblems atomic.Pointer[problemsources.Devtools]
	devTools := devtools.New(pluginManager, devServerManager, func(name string, data any) {
		app.Event.Emit(name, data)
		if source := devProblems.Load(); source != nil && name == devtools.EventChanged {
			source.Changed()
		}
	})
	devTools.PrepareEnd = endings.PreparePlugin
	developmentProblems := problemsources.NewDevtools(problemsources.DevtoolsConfig{
		Registry: problemList, Plugins: func() []devtools.Plugin { return devTools.List().Plugins },
	})
	defer developmentProblems.Close()
	devProblems.Store(developmentProblems)
	developmentProblems.Changed()

	if pluginLogManager != nil {
		pluginManager.SetPluginLogManager(pluginLogManager)
	}

	liveInstance := instance.NewLive(profile.Descriptor)
	// The page opens addresses and saves files through these; the URL opener is told of the host's own servers below.
	urlOpener := opener.New()
	saveService := &window.SaveService{}
	// The Report a problem window's binding; the window service drops its draft when the window closes.
	// Report slowness: the flight snapshot, goroutine and window profiles of the host and of the plugin behind the active
	// surface, for the diagnostics bundle (plans/05 section 2.8). The window starts it through TelemetryBinding and the
	// report service builds the bundle from it.
	slowness := telemetrySvc.NewSlownessCapture(stalls, pluginManager.PluginProfilingURL)
	// Triggered profiling windows (plans/06 section 2.5): a stall, a slow binding p95 or slow interactions profile the host and
	// the plugin whose spans dominate, for 30 s, into the local profiles directory. A member of the profiling cohort also
	// tells its plugins to profile.
	profilingWindows := telemetrySvc.NewProfilingWindows(slowness, plugin.WindowGranter{Mgr: pluginManager})
	telemetrySvc.OnProfilingCohort(func(on bool) { plugin.SetTelemetryProfilingCohort(pluginManager, on) })
	reportService := newReportService(profile.Descriptor.StateRoot, profile.Descriptor.Channel, telemetrySvc, coreSettings, saveService, pluginManager, slowness)
	// A quit on macOS asks only where something runs, and so does the restart for an update.
	onlyRunning := runtime.GOOS == "darwin"
	updateService := update.NewUpdateService(app, profile.Descriptor.Channel, stateDir.Root(), version.Version, func() string {
		mode, _ := coreSettings.CategoryValues("general")["update_mode"].(string)
		return mode
	}, update.ActiveWorkLister(execController, logsController, networkerController, activityService, endings, onlyRunning))
	endings.AlsoEnds = update.EndsWith(execController, networkerController, openQuestions, onlyRunning)
	execController.SetMovedConnections(resourceController.MovedWords)
	execController.SetEnds(endings.Refuses, endings.LossesChanged)
	networkerController.SetEnds(endings.Refuses, endings.LossesChanged)
	endings.PluginName = func(id string) string {
		name, _ := pluginName(id) // Without a name the question says the id.
		return name
	}
	// Nothing is started again where the update's helper starts the app, or where the system asked for the quit.
	second.ReplacedBy(func() bool { return update.Replaces(updateService) || desktopQuit != nil && desktopQuit.BySystem() })
	update.Wire(updateService, func(ctx context.Context, said actions.AlsoEnds) (func(), error) {
		return endings.PrepareNamed(ctx, actions.Ending{Scope: actions.EndScope{PluginID: "", ConnectionID: "", Removes: false}, Verb: "Restart", Do: "restart", Certain: false}, said)
	}, func() time.Duration { return update.CheckIntervalOf(coreSettings.CategoryValues("general")) }, raiseMainWindow)

	// Create the bootstrap service that wraps startup/shutdown logic
	// The native menu follows the keyboard bindings: it is built once the window service is ready, and rebuilt from here after.
	var rebuildMenu atomic.Pointer[func(keymap.Selection)]
	bootstrapSvc := &bootstrap.Service{
		Log:                  log,
		Settings:             coreSettings,
		TelemetrySvc:         telemetrySvc,
		PluginManager:        pluginManager,
		PluginRegistryClient: pluginRegistryClient,
		ResourceVisuals:      visualEngine,
		ArtworkHold:          artworkHold,
		GraphHistory:         graphIngest,
		Checks:               checkHost,
		InstalledPlugins: func(ids []string) {
			graphIngest.PluginsInstalled(ids)
			organizationhost.NewPlugins(organized, kept).Installed(pluginManager.Installed)
		},
		PluginsTried:   func() { organizationhost.NewPlugins(organized, kept).Settled(pluginManager) },
		PluginsSettled: func() { startupJoin.Observe(startup.PluginsReady, time.Now()) },
		Network:        networkController,
		Keymap: func(selection keymap.Selection) {
			if rebuild := rebuildMenu.Load(); rebuild != nil {
				(*rebuild)(selection)
			}
		},
	}

	// Set up plugin asset handler middleware; visual images are served under /_visuals/.
	pluginAssetHandler := plugin.NewPluginAssetHandler(log, stateDir.RootDir(), pluginManager)
	served := visualAssets.Middleware(pluginAssetHandler.Middleware(defaultAssets))
	// A development build has the pictures of release notes in its tree, and its dev server answers for them.
	if !version.IsDevelopment() {
		mayFetch := func() bool { return update.MayFetchPictures(updateService) }
		served = feed.NewPictures(filepath.Join(stateDir.Root(), "release-media"), mayFetch).Middleware(served)
	}
	// Held signal payloads come first: the plugin handler answers every other path under /_/.
	pluginAssets = signals.Payloads(served)

	// Wrap the plugin manager interface in a concrete struct for v3 service
	// registration (NewService requires a concrete pointer type).
	pluginManagerSvc := &plugin.ServiceWrapper{
		Mgr: pluginManager, AuthorizePrivateRegistry: nil, AuthorizeLocalInstall: nil,
		ApproveInstall: plugin.InstallConsent(authenticatedWindows, broker), AuthorizeMainWindow: window.FromMainWindow,
		PrepareEnd: endings.PreparePlugin,
	}
	// A plugin page's telemetry is accepted only under the names its running plugin's manifest declares.
	telemetryBinding := telemetry.NewTelemetryBinding(telemetrySvc)
	telemetry.WirePluginUITelemetry(telemetryBinding, pluginManager.UITelemetry)
	telemetry.WireSlowness(telemetryBinding, slowness)
	telemetry.WireSharing(telemetryBinding, fieldInstall, levelInputs.Policy, crashReportGateway)
	diagnosticsHTTP.SetTools(appdiagnostics.Tools{
		Flight:              stalls,
		Profiler:            slowness,
		Bundle:              localBundleOptions(profile.Descriptor.StateRoot, profile.Descriptor.Channel, coreSettings, slowness),
		CurrentCrashSession: telemetryidentity.SessionID(),
	})
	appearanceService := &settingsservice.Binding{Service: coreSettings}
	if !serverMode {
		appearanceService.ChoosePath = window.PathChooser(func(ctx context.Context) bool {
			_, _, admitErr := authenticatedWindows.AdmitCaller(ctx)
			return admitErr == nil
		}, window.Present, window.PromptForPath)
	}
	themeService := new(plugin.ThemeService)
	themeService.Mgr = pluginManager
	themeService.Cache = plugin.NewCompiledThemeStore(pluginManager, coreSettings.MatchesThemeSelection)
	authorizeLocalWindow := func(ctx context.Context) bool { return hostruntime.AuthorizeUserThemeCaller(ctx, app) }
	// Who may install a plugin from this computer and reach private registries.
	pluginManagerSvc.AuthorizePrivateRegistry = authorizeLocalWindow
	pluginManagerSvc.AuthorizeLocalInstall = func(ctx context.Context) bool {
		return ctx.Value(hostruntime.LoopbackToolCallerKey{}) == true
	}
	registryService := wireThemes(themeService, appearanceService, pluginManager, authorizeLocalWindow, &loadThemeBoot, serverMode, log)
	extensionDiagnostics := extensiondiagnostics.NewBroker()

	// A nil *Store must stay a nil interface: the relay then runs in memory.
	var mcpRelayStore mcprelay.ConfigStore
	if settingsStore != nil {
		mcpRelayStore = settingsStore
	}
	// The credential service is what the frontend reaches of the credential records that credentials.Wire gave the manager, and
	// tells the windows what changes in them. It asks a person before a plugin may read a credential that it has no grant of: a
	// development instance's approver says yes, and every other instance's asks in the consent window (signalshost.CredentialApprover).
	if grants, isGrants := approver.(*signalshost.GrantApprover); isGrants {
		watch := closed.Watch
		if plugins, told := pluginManager.(signalshost.PluginPhases); told {
			ends := signalshost.PluginEnds(plugins)
			watch = func(pluginID, connectionID string, gone func()) func() {
				endWatch, closeWatch := ends(pluginID, connectionID, gone), closed.Watch(pluginID, connectionID, gone)
				return func() {
					endWatch()
					closeWatch()
				}
			}
		}
		grants.Wire(signalshost.GrantAbout(names, signals.Service), watch)
	}
	credentialService := plugin.NewCredentialService(
		pluginManager, resource.NewAppEmitter(app), approver,
		// The address of a sign-in is opened as every address of the page is: by the host's opener, with its checks.
		func(address string) bool {
			result, openErr := urlOpener.OpenExternalURL(address)
			return openErr == nil && result.Opened
		})
	// A question about a data source names the credential that its slot holds.
	if asked, isSignals := sourceQuestions.(*signalshost.SignalsApprover); isSignals {
		asked.SetBound(signalshost.BoundCredential(credentialService, plugin.NewDatasourceSignIns(pluginManager).Lends))
	}
	// What a plugin may borrow follows which plugins run, so the relay lists its tools by the connections the manager answers and is told when a plugin's phase changes: its tool list follows changes and no clock.
	var borrowedConnections func(context.Context, string, string, bool) ([]sdktypes.Connection, error)
	var borrowedChanged func(changed func()) (stop func())
	var watchBorrowedRoute func(context.Context, string, string, string) context.Context
	if borrower, ok := pluginManager.(interface {
		BorrowedConnections(context.Context, string, string, bool) ([]sdktypes.Connection, error)
		OnPluginPhaseChange(changed func()) (stop func())
		WatchBorrowedRoute(context.Context, string, string, string) context.Context
	}); ok {
		borrowedConnections = borrower.BorrowedConnections
		borrowedChanged = borrower.OnPluginPhaseChange
		watchBorrowedRoute = borrower.WatchBorrowedRoute
	}
	agentRecorder := actions.NewAgentRecorder(activityService, actionHistory)
	agentRecorder.SetTraceStageFilter(actionTraceFilter)
	// An agent reads the graph through the hub, as a window does, with the tools of one host family: its calls are admitted by the same boundary, bounded by the pool the graph services
	// share, and read under their session's reach.
	graphTools := graphtools.New(graphtools.Config{Hub: graphHub, Reads: graphReads, Boundary: resourceBoundary})
	// One list holds the host's own entries: the delete the hub runs and every tool of the families below. The relay serves the same families to agents; a window reads the list through
	// the action service.
	// An agent reads the list of problems as a window does, of what it may see.
	problemTools := problemstools.New(problemstools.Config{
		Registry: problemList, Host: checkHost, Connections: pageHost, Types: pageHost, Reads: problemReads, Checks: checkHost.Engine().Checks,
		Listed: func() map[string][]string { return resource.ListedConnections(resourceController) },
	})
	hostFamilies := []toolcatalog.HostTools{devTools.MCPTools(), graphTools, contexttools.New(pageView), problemTools}
	hostCatalog := actions.NewHostCatalog(hostFamilies...)
	defer hostCatalog.Close()
	// A window reads the list again when it changes: the event carries nothing.
	stopHostCatalogEvents := actions.AnnounceHostCatalogChanges(hostCatalog, func(name string, data any) { app.Event.Emit(name, data) })
	defer stopHostCatalogEvents()
	hubEntries := []actions.HubEntry{actions.DeleteHubEntry(), actions.ApplyHubEntry()}
	// Every change of check settings is a host action, which a person is asked about.
	checkEntries, checkEntriesErr := hostactions.Entries(hostactions.Config{
		Store: checkStore, Host: checkHost, Engine: checkHost.Engine(), Clock: checks.SystemClock(),
	})
	if checkEntriesErr != nil {
		fmt.Fprintf(os.Stderr, "fatal: %v\n", checkEntriesErr)
		os.Exit(1)
	}
	hubEntries = append(hubEntries, checkEntries...)
	hubEntries = append(hubEntries, problemsdesktop.SnoozeEntry(problemService))
	leftOpenService := leftopendesktop.New(leftOpen, authenticatedWindows)
	checkBackground := coresettings.Checks.ID + ".background"
	hubEntries = append(hubEntries, hostactions.BackgroundOffEntry(func() error {
		_, commitErr := coreSettings.Commit(settingsservice.Scope{Kind: "host", PluginID: ""}, map[string]any{checkBackground: false})
		return commitErr
	}))
	for _, entry := range hubEntries {
		if registerErr := hostCatalog.RegisterHub(entry); registerErr != nil {
			fmt.Fprintf(os.Stderr, "fatal: host catalog: %v\n", registerErr)
			os.Exit(1)
		}
	}
	mcpRelay := mcprelay.New(mcprelay.Options{
		Log:                 log,
		Store:               mcpRelayStore,
		Connections:         resourceController,
		BorrowedConnections: borrowedConnections,
		BorrowedChanged:     borrowedChanged,
		WatchBorrowedRoute:  watchBorrowedRoute,
		Version:             version.Version,
		Authority:           mcpAuthority,
		Logs:                logsController,
		LogsV2:              logsV2Controller,
		Metrics:             metricController,
		Facts:               visualEngine,
		Broker:              broker,
		Recorder:            agentRecorder,
		HostTools:           hostFamilies,
		Access:              graphAccess,
		Notifier:            mcprelay.NewWailsNotifier(),
		ContextWants:        pageEvents.SetSharing,
		Resources:           []mcprelay.ResourceProvider{mcprelay.NewContextResources(pageView)},
		Installed:           pluginManager.Installed,
		RefusedPluginIDs:    pluginManager.RefusedPluginIDs,
		QuarantineSettled:   pluginManager.SettleRefusedIDs,
		NotRunning:          pluginManager.NotRunning,
		// A plugin's name as a person reads it, from the manager's records alone (GetPlugin also reads the disk).
		Names: func(pluginID string) string {
			if meta, metaErr := pluginManager.GetPluginMeta(pluginID); metaErr == nil {
				return meta.Name
			}
			return ""
		},
	})
	// What a person let agents do with a plugin ends with its uninstall: one installed under its id again starts at the default.
	pluginManager.AddUninstallObserver(mcpRelay)

	// The opener refuses an address of the host's own servers: the application server (server build), the diagnostics endpoint, the Vite servers and the listeners that register themselves (the MCP relay, the trace receivers, the control server).
	urlOpener.SetOwn(func() []string {
		return ownservers.Host(ownservers.Sources(diagnosticsHTTP.Address, func() string {
			status := hostProfiling.GetStatus()
			return ownservers.ProfilerAddress(status.Running, status.URL)
		}, devServerManager.ListenAddresses))
	})

	uiInspectionEnabled, _ := coreSettings.CategoryValues("developer")["ui_inspection_enabled"].(bool)
	uiinspection.Install(app, uiInspectionEnabled)
	processInventory := processinfo.New(app, pluginManager)

	// One service opens the data of every window's panels. The sources of resources and objects are the resource controller's source sessions, and the source graph is the graph hub's;
	// a window's pull reads the one delivery that every arm gives its events to.
	resourceViews := resourceController.ViewArm()
	readViews := resourceController.ReadArm(graphHub)
	graphViews := resourceController.GraphViewArm(graphQuery)
	problemViews := resourceController.ProblemsArm(problemviews.New(problemviews.Config{
		Registry: problemList, Host: checkHost, Checks: problemReads, FollowChecks: checkProblems.Follow, Boundary: resourceBoundary,
		Listed: func() map[string][]string { return resource.ListedConnections(resourceController) },
	}))
	organizationViews := resourceController.OrganizationArm(organizationviews.New(organized, resourceBoundary))
	viewData := viewdata.NewService(authenticatedWindows, resourceViews, resourceViews, resourceController.SchemaArm(), resourceController.CountsArm(), readViews, graphViews, problemViews, organizationViews)

	// What a person gave a connection was given for the system it reached then.
	resourceController.OnConnectionMoved(func(pluginID, connectionID string) error {
		mcpRelay.ConnectionMoved(pluginID, connectionID, resourceController.MovedWords(pluginID, connectionID))
		execController.CloseSessionsOf(pluginID, connectionID)
		return networkerController.CloseSessionsOf(pluginID, connectionID)
	})
	resourceController.OnConnectionStopped(mcpRelay.ConnectionStopped)
	resourceController.SetGivenConnections(func(pluginID, connectionID string) bool {
		return mcpRelay.HasConnectionGrants(pluginID, connectionID) || metricController.HasDataSources(pluginID, connectionID)
	})
	resourceController.OnConnectionAccepted(func(pluginID, connectionID string) error {
		return errors.Join(mcpRelay.EndConnectionGrants(context.Background(), pluginID, connectionID), metricController.EndConnection(pluginID, connectionID))
	})
	resourceController.OnMoveAnswered(activityService.ConnectionMoved)
	relayService := &mcprelay.ServiceWrapper{Relay: mcpRelay, Windows: authenticatedWindows}
	if desktopQuit != nil {
		desktopQuit.Guard(endings)
		desktopQuit.SetSteps(quit.Steps{
			Declined: func() { update.AbandonRestart(updateService) },
			Tell:     activityService.Tell,
			// The window keeps its web views working through the drain. Left to the services' shutdown, it would run on the main
			// thread, which the answers to the web views need.
			Drain: func() {
				desktopQuit.At("stopping the MCP server")
				// The terminals end beside the plugins, each in its own bound.
				var terminals sync.WaitGroup
				defer terminals.Wait()
				bootstrap.DrainPlugins(bootstrapSvc, func() error {
					stopped := relayService.ServiceShutdown()
					desktopQuit.At("stopping the plugins and the terminals")
					terminals.Go(func() {
						if failed := execController.ServiceShutdown(); failed != nil {
							log.Warnw(context.Background(), "terminals did not end cleanly", "errorClass", telemetryutil.ErrorClass(failed))
						}
					})
					return stopped
				})
			},
			Abandon: func(during string) {
				quit.EndNow(func() {
					log.Errorw(context.Background(), "the quit that a signal asked for did not end in time; the process ends now",
						"heldBy", during, "limit", quit.SignalLimit.String())
					// The line above is what is true of this end. The marker would have the next start tell of a crash.
					if failed := hostCrash.Close(); failed != nil {
						log.Warnw(context.Background(), "crash capture did not close cleanly", "errorClass", telemetryutil.ErrorClass(failed))
					}
				}, pluginManager.KillProcesses, func() { os.Exit(1) })
			},
			Resume: app.Quit,
		})
		app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) { desktopQuit.Running() })
	}

	// Register controllers before bootstrap: bootstrap loads plugins and their
	// controllers need initialized contexts. Registration remains before Run.
	// Service registration order matters: Wails calls ServiceStartup in order.
	// Controllers must be initialized (receive ctx + app) BEFORE the bootstrap
	// service, because bootstrap calls pluginManager.Initialize() which triggers
	// OnPluginStart on all controllers — they need ctx for gRPC streams.
	actionService = actions.NewService(resourceController, authenticatedWindows, pluginManager, hostCatalog)
	// Turning the background checks off narrows what is checked: the person is asked, as for every other narrowing.
	appearanceService.Before = hostactions.AskBeforeBackgroundOff(checkBackground, checksInBackground, func(ctx context.Context) error {
		_, runErr := actionService.Run(ctx, ident.HostPlugin, "host", `{"action":"`+hostactions.BackgroundOffID+`","input":{}}`)
		return runErr
	})
	systemNotices := wireSystemNotices(app, coreSettings, appearanceService, activityService, connectionProblems, presenter, resourceUIRealm, &windowService)
	services := []application.Service{
		// 1. Controllers — need ctx before plugin loading
		application.NewService(actionService),
		application.NewService(&activity.FrontendService{Service: activityService, Realm: resourceUIRealm, Feeds: activityFeeds, Front: consent.FrontOf(presenter), Stops: resourceController.Stops()}),
		// Wails shuts services down in reverse order. The relay and resource
		// controller settle action observations before graph history closes,
		// and only the admin service closes it.
		application.NewService(graphHistoryAdmin),
		application.NewService(graphQuery),
		application.NewService(resource.NewPluginGraphService(graphQuery, func(id string) bool { return plugin.ShowsPages(pluginManager, id) })),
		application.NewService(&resource.ServiceWrapper{
			Ctrl:            resourceController,
			Realm:           resourceUIRealm,
			MutationWindows: authenticatedWindows,
			PrepareEnd:      endings.PrepareConnection,
			PrepareRestart:  endings.PrepareRestart,
			RaiseQuestion:   endings.Raise,
			AlsoEnds: func(id, connection string) string {
				if connection == "" {
					return endings.NameForUninstall(id).String() // What goes on without the app is not said to end.
				}
				return append(endings.AlsoEnds(id, connection), actions.AlsoEnd{Noun: "running action", Count: endings.GoesOn(id, connection)}).String()
			},
		}),
		application.NewService(viewData),
		application.NewService(signals.Service),
		application.NewService(checkService),
		application.NewService(problemService),
		application.NewService(leftOpenService),
		application.NewService(organizationdesktop.New(organized, authenticatedWindows)),
		application.NewService(views.NewService(viewStore, authenticatedWindows)),
		application.NewService(problemshistory.New(problemList, authenticatedWindows, checkHost)),
		application.NewService(resource.NewObservedResourceSearch(resourceController, authenticatedWindows)),
		application.NewService(inventoryBinding),
		application.NewService(resourceVisuals),
		application.NewService(&exec.ServiceWrapper{Ctrl: execController, Realm: resourceUIRealm}),
		application.NewService(&networker.ServiceWrapper{Ctrl: networkerController, Realm: resourceUIRealm}),
		application.NewService(&pluginlogs.ServiceWrapper{Ctrl: logsController, Realm: resourceUIRealm}),
		application.NewService(&pluginlogsv2.ServiceWrapper{Ctrl: logsV2Controller, Realm: resourceUIRealm}),
		application.NewService(&pluginmetric.ServiceWrapper{Ctrl: metricController, Realm: resourceUIRealm}),
		application.NewService(&data.ServiceWrapper{Ctrl: dataController}),
		application.NewService(&devserver.ServiceWrapper{Mgr: devServerManager, PrepareEnd: endings.PreparePlugin}),
		// Follows the plugin and dev server events from before the bootstrap loads the plugins.
		application.NewService(&devtools.ServiceWrapper{Service: devTools}),
		// 2. Bootstrap — attaches live settings effects and loads plugins.
		application.NewService(bootstrapSvc),
		// 3. Frontend-facing services (no startup order dependency)
		application.NewService(opener.NewService(urlOpener)),
		application.NewService(saveService),
		application.NewService(updateService),
		application.NewService(extensiondiagnosticshost.NewService(extensionDiagnostics)),
		application.NewService(telemetryBinding),
		application.NewService(&profiling.ServiceWrapper{Service: hostProfiling}),
		application.NewService(processInventory),
		application.NewService(appearanceService),
		application.NewService(themeService),
		application.NewService(pluginManagerSvc),
		application.NewService(credentialService),
		application.NewService(relayService),
		application.NewService(agentcontextdesktop.New(authenticatedWindows, pageStore)),
		application.NewService(report.NewBinding(reportService, func(ctx context.Context) bool {
			if version.ServerBuild || !window.OwnsReportPage(ctx, windowService) {
				return false
			}
			_, scope, admitErr := authenticatedWindows.AdmitCaller(ctx)
			return admitErr == nil && authenticatedWindows.HostWindow(scope.Principal())
		})),
		application.NewService(crashsend.NewBinding(crashFlow)),
		application.NewService(registryService),
	}

	if perf != nil {
		services = append(services, application.NewService(perf.Service()))
	}

	registered := make([]any, 0, len(services))
	for _, service := range services {
		registered = append(registered, service.Instance())
	}
	audit.verifyAuditPolicy(registered...)
	for _, service := range services {
		app.RegisterService(service)
	}
	// The terminal channel: one stream for each terminal, named by the capability its first frame shows. The same handler
	// serves the native build (a held poll) and the server build (a WebSocket on the application's port), because GoStream
	// is one programming model on both (docs/ui-next/terminal-channel-protocol.md).
	app.HandleStream(exec.TerminalStreamName, exec.TerminalStreamHandler(execController))
	runtimeReady, err := controlhost.Register(
		app, profile,
		liveInstance.Info, liveInstance.Update,
		pluginManager, devServerManager, coreSettings, extensionDiagnostics, credentialService, resourceController,
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fatal: cannot register development control: %v\n", err)
		os.Exit(1)
	}

	windowTemplate := newWindowTemplate(app, coreSettings, pluginManager, profile, themeService)

	// Create the main window
	mainWindowOptions := windowTemplate
	mainWindowOptions.Name = window.MainWindowName
	mainWindowOptions.Width = DefaultWebviewWidth
	mainWindowOptions.Height = DefaultWebviewHeight
	mainWindowOptions.MinWidth = MinWebviewWidth
	mainWindowOptions.MinHeight = MinWebviewHeight
	perf.Mark("host.window.new.entry")
	mainWindow := window.NewWebviewWindow(app, mainWindowOptions)
	perf.Mark("host.window.new.return")
	app.OnShutdown(startupJoin.Close)
	app.OnShutdown(stalls.Close)
	app.OnShutdown(slowness.Close)
	if profilingWindows != nil {
		app.OnShutdown(profilingWindows.Close)
	}
	app.OnShutdown(procSampler.Close)
	// A stall across a system sleep is the sleep, not the host (plans/06 section 2.4).
	app.Event.OnApplicationEvent(events.Common.SystemWillSleep, func(_ *application.ApplicationEvent) { stalls.SystemSleep() })
	// The list of problems claims nothing of what was not read while the machine slept.
	app.Event.OnApplicationEvent(events.Common.SystemWillSleep, func(_ *application.ApplicationEvent) { problemList.Slept() })
	// A yes to a read that stands for more ends when the machine sleeps. Wails tells a locked screen on phones alone.
	app.Event.OnApplicationEvent(events.Common.SystemWillSleep, func(_ *application.ApplicationEvent) { resourceController.ForgetAllReads() })
	app.Event.OnApplicationEvent(events.Common.SystemDidWake, func(_ *application.ApplicationEvent) { stalls.SystemWake() })
	// What came due while the machine slept is settled now, and the connections are read again.
	app.Event.OnApplicationEvent(events.Common.SystemDidWake, func(_ *application.ApplicationEvent) {
		problemList.Woke()
		connectionProblems.Changed()
	})
	// The detectors pause while no window is on screen, from the main window's first show on.
	visibility := window.NewVisibility(app.Window.GetAll, stalls.SetVisible)
	// The IPC heartbeat pings the main window's page every 5 s while that window is on screen and the level is local or
	// above; TelemetryBinding.Pong records the round trip, and drops one across a system sleep as the stall detectors drop
	// such a stall (plans/04 section 2.4). It follows the main window through the same visibility reads, from the window's
	// first show on. The server build has no native page to ping. A nil heartbeat does nothing.
	var ipcHeartbeat *telemetry.Heartbeat
	if !serverMode {
		visibility.Watch(mainWindow)
		app.Window.OnCreate(visibility.Watch)
		// WKWebView and WebView2 report the end of their webview process (window event, Wails log), and WebKitGTK's own signal does
		// (WatchWindow). On Linux a page that misses three heartbeats in a row is told besides, for one that hangs (plans/05 section 2.4).
		crashFlow.SetNotifier(func(n crashsend.Notice) {
			mainWindow.DispatchWailsEvent(&application.CustomEvent{Name: crashsend.NoticeEvent, Data: n, Sender: ""})
		})
		webviewHealth := telemetrySvc.StartWebviewHealth(telemetry.NewWailsWebviewNotifier(mainWindow))
		// What a page held is gone with it, and what was typed there unsaved is named in Activity.
		endPage := func(w application.Window) {
			if lost := window.DropUnsaved(windowService, w.Name()); len(lost) != 0 {
				if told := activityService.Tell(resourcev2.ActivityPresentation{
					Title: window.Called(windowService, w.Name()) + " stopped", Message: window.UnsavedNames(lost),
					Details: "", Progress: nil, Metrics: nil, Actions: nil, Run: nil,
				}); told != nil {
					log.Warnw(context.Background(), "cannot tell what a page lost", "error.type", telemetryutil.ErrorClass(told))
				}
			}
			// The heartbeat is the main window's: a page that is gone does not hang.
			if w.Name() == window.MainWindowName {
				ipcHeartbeat.PageGone()
			}
			resourceUIRealm.EndPage(w)
		}
		watchPage := func(w application.Window) {
			webviewHealth.WatchWindow(w, func() string { return window.Called(windowService, w.Name()) }, endPage)
		}
		watchPage(mainWindow)
		app.Window.OnCreate(watchPage)
		wailslog.OnProcessFailed(webviewHealth.ProcessFailed)
		var onUnresponsive func()
		if runtime.GOOS == "linux" {
			onUnresponsive = webviewHealth.Unresponsive
		}
		ipcHeartbeat = telemetrySvc.StartHeartbeat(telemetry.NewWailsHeartbeatWindow(mainWindow), stalls.Slept, onUnresponsive)
		visibility.FollowMain(mainWindow, func(visible bool) {
			ipcHeartbeat.SetVisible(visible)
			appState.SetVisible(visible)
		})
		mainWindow.OnWindowEvent(events.Common.WindowFocus, func(_ *application.WindowEvent) { appState.SetFocused(true) })
		mainWindow.OnWindowEvent(events.Common.WindowLostFocus, func(_ *application.WindowEvent) { appState.SetFocused(false) })
	}
	app.OnShutdown(ipcHeartbeat.Close)
	if organized != nil {
		// Once more besides the end of main, to which AppKit may not return.
		app.OnShutdown(organized.Close)
	}
	if perf != nil {
		wkperf.StartStatus(app, perf)
		if profile.Descriptor.Kind == developmentKind {
			stopSampling := wkperf.StartProcessSampling(mainWindow, perf, wkperfPluginsOf(pluginManager))
			defer stopSampling()
			app.OnShutdown(stopSampling)
			if perfControls.Presentation {
				wkperf.RegisterPresentation(app, mainWindow, perf)
			}
		}
		app.Event.RegisterApplicationEventHook(events.Common.ApplicationStarted, func(_ *application.ApplicationEvent) {
			perf.Mark("host.wails.application.started")
		})
		mainWindow.RegisterHook(events.Mac.WebViewDidStartProvisionalNavigation, func(_ *application.WindowEvent) {
			perf.Mark("host.wails.navigation.provisional")
		})
		mainWindow.RegisterHook(events.Mac.WebViewDidCommitNavigation, func(_ *application.WindowEvent) {
			perf.Mark("host.wails.navigation.commit")
		})
		mainWindow.RegisterHook(events.Mac.WebViewDidFinishNavigation, func(_ *application.WindowEvent) {
			perf.Mark("host.wails.navigation.finish")
		})
		mainWindow.RegisterHook(events.Common.WindowRuntimeReady, func(_ *application.WindowEvent) {
			perf.Mark("host.wails.runtime.ready")
		})
	}
	if inspectorRequested {
		defer wkperf.StopInspector()
		app.OnShutdown(wkperf.ShutdownInspector)
		mainWindow.OnWindowEvent(events.Common.WindowRuntimeReady, func(_ *application.WindowEvent) {
			wkperf.StartInspector(mainWindow, perfControls.InspectorEndpointPath, perfControls.InspectorAllowScript, perf)
		})
	}
	if perf != nil {
		// AppKit may terminate the process without returning to main.
		app.OnShutdown(perf.Close)
	}
	if runtimeReady != nil {
		mainWindow.OnWindowEvent(events.Common.WindowRuntimeReady, func(_ *application.WindowEvent) {
			runtimeReady()
		})
	}

	// The window service keeps main hide-on-close, restores the saved
	// secondary windows and coordinates cross-window tab drags.
	// macOS brings a hidden window back from the Dock, and its main window hides on close. Linux and Windows have no such way: there the
	// close of the last window on screen is a quit, which asks as any quit of a person does.
	var quitOnLastClose func()
	if desktopQuit != nil && runtime.GOOS != "darwin" {
		quitOnLastClose = app.Quit
	}
	windowService = window.NewService(app, mainWindow, window.ServiceOptions{
		WindowTemplate: windowTemplate,
		SessionPath:    stateDir.RootDir().ResolvePath(window.SessionFileName),
		Log:            log.Named("window"),
		ReportClosed:   reportService.Discard,
		Quit:           quitOnLastClose,
		PageStarted:    resourceUIRealm.StartPage,
		// The window_shown startup phase: the main window's first show to the user. The new UI keeps the window hidden
		// until its page has drawn, so the window service reports the reveal, not Wails' show (plans/06 section 2.3).
		MainWindowShown: func(at time.Time) {
			hostperf.MarkAt(hostperf.WindowShown, at)
			startupJoin.Observe(startup.WindowShown, at)
			// The main thread is watched from its window's first show to the user, the detectors run while a window is on
			// screen and the IPC heartbeat while the main window is.
			stalls.WatchMainThread(application.InvokeAsync)
			stalls.SetVisible(true)
			ipcHeartbeat.SetVisible(true)
			appState.SetVisible(true)
			go visibility.Run(app.Context())
		},
	})
	systemNotices.WindowsReady()
	guardUnsavedWork(app, windowService, endings, pageView, pageEvents, log)
	audit.verifyAuditPolicy(windowService)
	app.RegisterService(application.NewService(windowService))
	audit.verifyServiceTypes(append(registered, windowService)...)

	installAppMenu(app, mainWindow, windowService, updateService, coreSettings, profile, &rebuildMenu, log)

	// Run the application
	perf.Mark("host.wails.run.entry")
	second.Shows(func() {
		if failed := window.ComeBack(windowService); failed != nil {
			log.Warnw(context.Background(), "no window came back for a second start", "errorClass", telemetryutil.ErrorClass(failed))
		}
	})
	if desktopQuit != nil {
		desktopQuit.SetSave(func() {
			if failed := window.FlushSession(windowService); failed != nil {
				log.Warnw(context.Background(), "the session file was not written at the signal", "errorClass", telemetryutil.ErrorClass(failed))
			}
		})
		// Before app.Run: a signal while the plugins load quits once the application runs.
		desktopQuit.Stand()
	}
	if runErr := app.Run(); runErr != nil {
		if closeInventory != nil {
			closeInventory()
		}
		// The logger ships the error type only; its text stays at Debug in the local log. A user at a terminal sees the text here.
		telemetryutil.LogError(context.Background(), log, logging.LevelError, "wails app exited with error", runErr)
		fmt.Fprintf(os.Stderr, "fatal: wails app exited with error: %v\n", runErr)
		if nativeQuit != nil {
			// A framework failure must override even a completed shutdown hook.
			os.Exit(1)
		}
	}
	perf.Mark("host.wails.run.return")
	// Wails has not run it when app.Run failed, when the last window closed on Windows, or in the server build.
	atQuitEnd.Run()
}

// runEarlyModes answers the runs that end before the app starts, in the order in which they must be asked, and takes the profiling controls out
// of the environment. True says that the run is over and main returns.
func runEarlyModes() (instance.WKPerfControls, bool) {
	// The consent child must never enter desktop or server startup.
	if handled, exit := consent.RunChild(os.Args[1:], assets); handled {
		os.Exit(exit)
	}
	// A picture of a stranger is drawn in a process of its own, which must never start the application.
	if handled, exit := visualassets.DrawChild(os.Args[1:], os.Stdin, os.Stdout); handled {
		os.Exit(exit)
	}
	// `omniview --telemetry-catalog` prints the telemetry catalogue and ends before anything starts (internal/hostcli/telemetry_catalog.go).
	if handled, exit := hostcli.TelemetryCatalog(os.Args[1:], os.Stdout, os.Stderr); handled {
		os.Exit(exit)
	}
	// `omniview telemetry sent` prints the sent ledger and ends before anything starts (internal/hostcli/telemetry_sent.go).
	if handled, exit := hostcli.TelemetrySent(os.Args[1:], os.Stdout, os.Stderr, hostcli.ProfileStateRoot); handled {
		os.Exit(exit)
	}
	// `omniview diagnostics bundle` writes a diagnostics zip from the state directory and ends before anything starts (internal/hostcli/diagnostics_bundle.go).
	if handled, exit := hostcli.DiagnosticsBundle(os.Args[1:], os.Stdout, os.Stderr); handled {
		os.Exit(exit)
	}
	// A build that links a history provider asks the binary whether it has a history, to prove that the provider registered itself: the answer ends the run before anything starts (backend/pkg/graphhistory/history_selfcheck.go).
	if graphhistory.SelfCheck(os.Getenv, os.Stdout) {
		var none instance.WKPerfControls
		return none, true
	}
	// `task run:lowend` emulates a slower machine: a development host takes the emulated processor count even when started without GOMAXPROCS in its environment (plans/06 section 2.8). A release host ignores it.
	perfemulate.LimitHost()
	// The profiling controls are host-only and leave the environment next, before anything can start a child, so neither the login shell nor a plugin inherits them. The record above keeps
	// them, and a terminal's shell never gets them from it: OMNIVIEW_* is host-private (shellenv.HostPrivate).
	perfControls, err := instance.ConsumeWKPerfEnvironment()
	if err != nil {
		fmt.Fprintf(os.Stderr, "fatal: cannot consume wkperf controls: %v\n", err)
		os.Exit(1)
	}
	// The swap helper of a channel switch starts the other channel's app with its own environment.
	instance.LeaveProfileInSwapHelper()
	updater.HandleHelperMode()
	if handled, exit := hostruntime.HandleNativeProfileRemoval(os.Args[1:]); handled {
		os.Exit(exit)
	}
	return perfControls, false
}

// resolveProfile says which instance this run is, takes a production profile's startup guard and restores the login environment. copyFailed
// is why the copy for a switch of channels did not happen.
func resolveProfile(perf *wkperf.Recorder) (instance.Profile, func() error, error) {
	// Identity and native availability must be resolved before any state,
	// migration, telemetry, or plugin side effect.
	profile, err := instance.ResolveEnvironment(version.Version, version.GitCommit)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fatal: invalid runtime profile: %v\n", err)
		os.Exit(1)
	}
	perf.Mark("host.profile.resolved")
	var releaseProfile func() error
	// main says it in a dialog, once the options of an app exist.
	var copyFailed error
	if profile.Descriptor.Kind == "production" {
		releaseProfile, err = instance.LockSwitchProfile(context.Background(), profile.Descriptor.StateRoot)
		if err != nil {
			var held *devcontract.Error
			if errors.As(err, &held) && held.Code == "profile_busy" {
				fmt.Fprintln(os.Stderr, "Omniview is already starting.")
				os.Exit(1)
			}
			fmt.Fprintf(os.Stderr, "fatal: cannot acquire profile guard: %v\n", err)
			os.Exit(1)
		}
		copyFailed = instance.ApplySwitchSeed(profile.Descriptor.StateRoot, organizationhost.Stage)
	}
	// Finder does not inherit a terminal's login PATH. Resolve it before any
	// plugin or executable starts, while preserving host isolation authority.
	if restoreErr := shellenv.Restore(context.Background()); restoreErr != nil {
		fmt.Fprintln(os.Stderr, "warning: login environment unavailable; keeping inherited environment")
	}
	perf.Mark("host.shell.environment.ready")
	return profile, releaseProfile, copyFailed
}

// assetMiddleware serves the page: the boot script, the plugins' files once there is a handler for them, and the embedded assets. It reads the
// profile and the handlers as they are when Wails asks, after main has set them.
func assetMiddleware(
	profile *instance.Profile, perf *wkperf.Recorder, inspectorRequested bool,
	pluginAssets, defaultAssets *http.Handler, loadThemeBoot *func(*http.Request) any,
) application.Middleware {
	// The outer wrapper sees embedded assets and the internal Vite proxy alike.
	return func(next http.Handler) http.Handler {
		*defaultAssets = next
		dispatch := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if *pluginAssets != nil {
				(*pluginAssets).ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
		identity := profile.Descriptor.BootIdentity()
		theme := func(r *http.Request) any {
			if *loadThemeBoot == nil {
				return nil
			}
			return (*loadThemeBoot)(r)
		}
		if perf == nil {
			return instance.BootMiddlewareWithTheme(identity, theme)(dispatch)
		}
		serve := instance.BootMiddlewareWithTheme(identity, theme, perf.BootScript(inspectorRequested))(dispatch)
		return perf.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/" {
				perf.Mark("host.asset.root.entry")
				defer perf.Mark("host.asset.root.return")
			}
			serve.ServeHTTP(w, r)
		}))
	}
}

// supervisedNativeQuit joins the quit of a supervised development host to its supervisor; not in a startup measurement.
func supervisedNativeQuit(options *application.Options, profile instance.Profile, serverMode bool) *instance.NativeQuit {
	var nativeQuit *instance.NativeQuit
	// A startup measurement calls app.Quit programmatically, not from the desktop.
	if !serverMode && profile.Descriptor.Kind == developmentKind &&
		os.Getenv("OMNIVIEW_PROCESS_BRIDGE_ENDPOINT") != "" && os.Getenv(diagnostics.StartupExitEnv) != "1" {
		nativeQuit = &instance.NativeQuit{}
		options.ShouldQuit = nativeQuit.ShouldQuit
	}
	return nativeQuit
}

// chainRequestMiddleware puts around the assets, from the inside out, what tells who calls and what traces a binding call. It returns the
// middleware of the events socket, which only the server build has.
func chainRequestMiddleware(options *application.Options, serverMode bool, bindingTraceHub *atomic.Pointer[telemetryhub.Hub]) application.Middleware {
	options.Assets.Middleware = application.ChainMiddleware(hostruntime.UserThemeCallerMiddleware(serverMode), options.Assets.Middleware)
	// Inside the policy, so a refused request is never held.
	browserSockets := hostruntime.EventsSocketMiddleware()
	if browserSockets != nil {
		options.Assets.Middleware = application.ChainMiddleware(browserSockets, options.Assets.Middleware)
	} else {
		options.Assets.Middleware = application.ChainMiddleware(hostruntime.NativeWindowIdentityMiddleware(), options.Assets.Middleware)
	}
	// Inside the policy, so a request it refuses gets no span; outside the rest, so binding.handle
	// covers the whole dispatch of a traced binding call (plan 04 §2.2). Wails' own runtime checks
	// (POST, Origin; server builds only) run in its transport, inside every asset middleware; the
	// policy, where installed, refuses all that they would, and the middleware itself skips
	// non-POST and cross-site requests. The hub exists only once the telemetry service has
	// started and main has stored it; until then, and whenever the level is off, the middleware passes every
	// request through unread. The tracer is looked up per traced request, so the service's
	// provider, and every later swap of it, records.
	options.Assets.Middleware = application.ChainMiddleware(bindingtrace.Middleware(bindingtrace.Options{
		Level:  bindingtrace.HubLevel(bindingTraceHub.Load),
		Tracer: bindingtrace.GlobalTracer,
	}), options.Assets.Middleware)
	return browserSockets
}

// allowOneInstance has a second start of a channel's app handed to the first. A development instance has no such limit.
func allowOneInstance(options *application.Options, profile instance.Profile, second *quit.SecondStart) {
	if profile.Descriptor.Kind != "development" {
		options.SingleInstance = &application.SingleInstanceOptions{
			UniqueID:               "com.omniview." + profile.Descriptor.Channel,
			ExitCode:               0,
			OnSecondInstanceLaunch: second.Heard,
		}
		// Only the native-next task treats an already-running channel as
		// failure. Normal desktop activation must still exit successfully.
		if os.Getenv("NATIVE_NEXT_LAUNCH_CHANNEL") == profile.Descriptor.Channel && strings.HasPrefix(profile.Descriptor.Channel, "feature-") {
			options.SingleInstance.ExitCode = 73
		}
	}
}

// lockDevelopmentProfile takes a development profile's startup guard and reads the profile again under it. Any other instance is returned as it is.
func lockDevelopmentProfile(
	options *application.Options, profile instance.Profile, releaseProfile func() error,
) (instance.Profile, func() error) {
	// This stable guard lives outside the purgable profile. Acquire it before
	// creating/opening state so purge/seed cannot replace the held root-lock
	// inode and permit a concurrent writer through a newly created .lock.
	// Production acquired the same guard before applying a switch seed.
	if profile.Descriptor.Kind != developmentKind {
		return profile, releaseProfile
	}
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintf(os.Stderr, "fatal: cannot locate profile guard: %v\n", err)
		os.Exit(1)
	}
	releaseProfile, err = devcontract.LockProfile(context.Background(), home, profile.Descriptor.WorkspaceID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fatal: cannot acquire profile guard: %v\n", err)
		os.Exit(1)
	}
	// Re-read the binding while holding the same guard used by profile
	// rebinding. Never launch an old root selected before a concurrent edit.
	selected, resolveErr := instance.ResolveEnvironment(version.Version, version.GitCommit)
	if resolveErr != nil || selected.Descriptor.WorkspaceID != profile.Descriptor.WorkspaceID {
		_ = releaseProfile()
		fmt.Fprintln(os.Stderr, "fatal: workspace profile changed during startup; resolve it again before launch")
		os.Exit(1)
	}
	profile = selected
	options.Name = profile.Descriptor.DisplayName
	if storageErr := hostruntime.ConfigureNativeProfile(options, profile); storageErr != nil {
		_ = releaseProfile()
		fmt.Fprintf(os.Stderr, "fatal: native profile storage unavailable: %v\n", storageErr)
		os.Exit(1)
	}
	if ownershipErr := devcontract.EnsureDefaultProfileOwnership(home, profile.Descriptor.WorkspaceID); ownershipErr != nil {
		_ = releaseProfile()
		fmt.Fprintln(os.Stderr, "fatal: development profile namespace is not owned by this workspace")
		os.Exit(1)
	}
	return profile, releaseProfile
}

// publishChildEnvironment sets in this process what every child of the host is to inherit.
func publishChildEnvironment(profile instance.Profile) {
	childEnvironment, err := profile.ChildEnvironment(nil, "")
	if err != nil {
		fmt.Fprintf(os.Stderr, "fatal: invalid child environment: %v\n", err)
		os.Exit(1)
	}
	for _, entry := range childEnvironment {
		key, value, _ := strings.Cut(entry, "=")
		if setErr := os.Setenv(key, value); setErr != nil {
			fmt.Fprintf(os.Stderr, "fatal: cannot publish runtime environment: %v\n", setErr)
			os.Exit(1)
		}
	}
}

// startCrashCapture has a crash from here on leave a report in the state directory. single is nil for an instance that may run twice.
func startCrashCapture(
	stateDir *appstate.Service, channel string, single *application.SingleInstanceOptions,
) (string, *crashcapture.Capture, error) {
	// Crash capture starts as soon as the state directory is known (plans/05 section 2.2, file mode: the runtime writes the crash text to a file): a crash from here on leaves a report in
	// <state>/telemetry/crashes for the next start to collect. It is closed at the end of a clean quit only, so a crash, a kill, a hang
	// of the shutdown or a log.Fatal leaves its marker. The error is logged once the logger exists.
	hostCrashDir := crashcapture.Root(stateDir.RootDir().ResolvePath(""))
	hostCrash, hostCrashErr := crashcapture.Start(hostCrashDir, crash.Meta{ //nolint:exhaustruct // the kit fills the rest
		SessionID:  telemetryidentity.SessionID(),
		Service:    crashcapture.Service,
		AppVersion: version.Version,
		Channel:    channel,
		Commit:     version.GitCommit,
	})
	if single != nil {
		if discardErr := quit.DiscardFinished(hostCrashDir, telemetryidentity.SessionID(), single.UniqueID); discardErr != nil {
			fmt.Fprintln(os.Stderr, "crash marker of the previous session not checked:", telemetryutil.ErrorClass(discardErr))
		}
	}
	return hostCrashDir, hostCrash, hostCrashErr
}

// prepareRuntime lets the startup guard go, now that the state and the app's name are held, and makes the runtime directories.
func prepareRuntime(profile instance.Profile, releaseProfile func() error) {
	// The root flock and the app's single-instance name are held now, and only now is the guard let go: a second start before this could
	// take the name, and both would end. Purge may acquire the parent guard from here on and contends on the held root flock.
	if releaseProfile != nil {
		if releaseErr := releaseProfile(); releaseErr != nil {
			fmt.Fprintf(os.Stderr, "fatal: release profile startup guard: %v\n", releaseErr)
			os.Exit(1)
		}
	}
	if err := hostruntime.PrepareProfileRuntime(profile); err != nil {
		fmt.Fprintf(os.Stderr, "fatal: cannot prepare runtime directories: %v\n", err)
		os.Exit(1)
	}
}

// openSettingsStore opens the settings file with the definitions of the core settings. A store that cannot be opened is nil, and the host runs on.
func openSettingsStore(stateDir *appstate.Service, telemetryDev bool) (*settingsstore.Store, []pkgsettings.Category) {
	// A build without a graph history draws no category for it.
	var unavailableCategories []string
	if !graphhistory.InBuild() {
		unavailableCategories = append(unavailableCategories, coresettings.GraphHistory.ID)
	}
	coreDefinitions := coresettings.Definitions(telemetryDev, unavailableCategories...)
	settingsStore, err := settingsstore.Open(stateDir.RootDir().ResolvePath("settings.db"),
		settingsstore.WithCredentialSettings(coreDefinitions),
		settingsstore.WithRetiredCredentials(coresettings.RetiredCredentials()))
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: failed to open settings store: %v\n", err)
	}
	return settingsStore, coreDefinitions
}

// loadCoreSettings opens the store of visual images and then the core settings, whose migrations and guards use it.
func loadCoreSettings(
	stateDir *appstate.Service, settingsStore *settingsstore.Store, coreDefinitions []pkgsettings.Category,
) (*visualassets.Disk, *settingsservice.Service) {
	// Visual images are stored before settings load: the rule migration moves
	// inline images into the store, and the commit guard checks references.
	visualAssets, err := visualassets.Open(filepath.Join(stateDir.Root(), "visuals"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "fatal: cannot open visual assets: %v\n", err)
		os.Exit(1)
	}
	coreSettings, err := settingsservice.Initialize(settingsservice.Options{
		Store:      settingsStore,
		Categories: coreDefinitions,
		Migrations: map[string]settingsservice.Migration{
			coresettings.Appearance.ID:      coresettings.MigrateAppearanceValues,
			coresettings.Terminal.ID:        coresettings.MigrateTerminalValues,
			coresettings.ResourceVisuals.ID: coresettings.MigrateResourceVisuals(visualAssets),
			coresettings.GraphHistory.ID:    coresettings.MigrateGraphHistoryValues,
			coresettings.Telemetry.ID:       coresettings.MigrateTelemetryValues,
		},
		Guards: map[string]settingsservice.Guard{
			coresettings.ResourceVisualsConfiguration: coresettings.GuardResourceVisuals(visualAssets),
			coresettings.ResourceVisualsOverrides:     coresettings.GuardVisualOverrides(visualAssets),
			coresettings.LayoutDocument:               coresettings.GuardLayout(),
			coresettings.KeymapBindings:               coresettings.GuardKeymap,
		},
		Logger: nil,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "fatal: cannot initialize core settings: %v\n", err)
		os.Exit(1)
	}
	for _, diagnostic := range coreSettings.Diagnostics() {
		fmt.Fprintf(os.Stderr, "settings: %s (%s.%s)\n", diagnostic.Message, diagnostic.CategoryID, diagnostic.SettingID)
	}
	return visualAssets, coreSettings
}

// installNetwork applies the proxy and the certificate authorities to the default transport.
func installNetwork(coreSettings *settingsservice.Service) (*netconfig.Controller, *http.Transport) {
	// The proxy and the extra certificate authorities apply to every client that starts from the default transport, so they go in
	// before any of them is made. A certificate file that cannot be used is skipped, and the system roots stay in force.
	var networkController *netconfig.Controller
	networkTransport, _ := http.DefaultTransport.(*http.Transport)
	if networkTransport != nil {
		var certificateErrors []error
		networkController, certificateErrors = netconfig.Install(networkTransport, netconfig.FromValues(coreSettings.CategoryValues(coresettings.Network.ID)))
		for _, certificateErr := range certificateErrors {
			fmt.Fprintf(os.Stderr, "network: %v\n", certificateErr)
		}
	}
	return networkController, networkTransport
}

// openArtwork opens the cache of chart icons, and keeps them from being downloaded where the settings cannot be read.
func openArtwork(
	stateDir *appstate.Service, settingsStore *settingsstore.Store, coreSettings *settingsservice.Service, settingsProvider pkgsettings.Provider,
	visualAssets *visualassets.Disk, networkTransport *http.Transport,
) (*coresettings.ArtworkHold, *visualassets.Remote) {
	artworkHold, err := coresettings.HoldArtwork(filepath.Join(stateDir.Root(), "visuals", "download-held"), settingsStore != nil, settingsStore, coreSettings.RejectedSettingIDs())
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: cannot keep chart icons from being downloaded after a restart: %v\n", err)
	}
	if artworkHold.Held() {
		// The switch says what is so, and the person can turn it on. Nothing is saved.
		if _, err = settingsProvider.CommitSettings(context.Background(), map[string]any{coresettings.ResourceVisualsRemoteArtwork: false}, nil); err != nil {
			fmt.Fprintf(os.Stderr, "warning: chart icons are not downloaded, but the setting does not show it: %v\n", err)
		}
	}
	visualArtwork, err := visualassets.NewRemote(visualassets.RemoteOptions{
		Store: visualAssets, Dir: filepath.Join(stateDir.Root(), "visuals", "remote"),
		Enabled: func() bool {
			enabled, _ := settingsProvider.GetBool(coresettings.ResourceVisualsRemoteArtwork)
			return enabled && !artworkHold.Held()
		},
		Shown:   artworkHold.Held, // off is off, but for a hold
		Network: networkTransport,
		Client:  nil, // the hardened artwork client
		Now:     nil, // time.Now
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "fatal: cannot open chart icon cache: %v\n", err)
		os.Exit(1)
	}
	return artworkHold, visualArtwork
}

// telemetryConfig is the configuration of the host's telemetry: the defaults, the settings and what the machine and the environment say of the level.
func telemetryConfig(telemetryDev bool, coreSettings *settingsservice.Service) (telemetry.Config, telemetry.LevelInputs, error) {
	telemetryCfg := telemetry.DefaultConfig(telemetryDev).WithSettings(coreSettings.CategoryValues("telemetry"))
	levelInputs, policyErr := telemetry.SystemLevelInputs()
	if policyErr != nil {
		fmt.Fprintf(os.Stderr, "warning: telemetry machine policy ignored: %v\n", policyErr)
	}
	telemetryCfg = telemetryCfg.WithInputs(levelInputs)
	return telemetryCfg, levelInputs, policyErr
}

// openDiagnostics opens the captures of this run and the endpoint that an agent reads them by. The endpoint is nil where it cannot listen.
func openDiagnostics(
	profile instance.Profile, perf *wkperf.Recorder, telemetryCfg telemetry.Config,
) (*appdiagnostics.Service, *appdiagnostics.HTTPServer) {
	diagnosticsSource := ""
	var err error
	if profile.Workspace != nil {
		diagnosticsSource, err = profile.Workspace.RepositoryPath("omniview")
		if err != nil {
			fmt.Fprintf(os.Stderr, "fatal: diagnostics source: %v\n", err)
			os.Exit(1)
		}
	}
	// What diagnostics.New is given, which fills in ConfigScope; the profiling trace records exactly this.
	// SessionID is the process's telemetry session id, so captures join the launch's traces.
	diagnosticsIdentity := appdiagnostics.Identity{
		InstanceID:  profile.Descriptor.InstanceID,
		Version:     version.Version,
		Revision:    version.GitCommit,
		ConfigID:    telemetry.DiagnosticsConfigID(telemetryCfg),
		SessionID:   telemetryidentity.SessionID(),
		Generation:  profile.Descriptor.Generation,
		SourceState: appdiagnostics.SourceState(),
		BuildDate:   version.BuildDate,
		ConfigScope: "",
	}
	perf.MarkDetail("host.diagnostics.identity", diagnosticsIdentity)
	applicationDiagnostics, err := appdiagnostics.New(appdiagnostics.Options{
		Directory: filepath.Join(profile.Descriptor.StateRoot, "diagnostics", "captures"),
		Identity:  diagnosticsIdentity,
		Interval:  0, RemoteInterval: 0, HistoryLimit: 0, // the defaults
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "fatal: diagnostics initialization: %v\n", err)
		os.Exit(1)
	}
	diagnosticsHTTP, err := appdiagnostics.StartHTTP(context.Background(), applicationDiagnostics, appdiagnostics.HTTPOptions{RuntimeDirectory: profile.RuntimeRoot, WorkspaceID: profile.Descriptor.WorkspaceID, StateRoot: profile.Descriptor.StateRoot, Source: diagnosticsSource})
	if err != nil {
		// A stale or invalid discovery file must not keep the IDE from starting.
		// In-app diagnostics keep working; only the agent endpoint is unavailable.
		fmt.Fprintf(os.Stderr, "warning: diagnostics endpoint disabled: %v\n", err)
	}
	return applicationDiagnostics, diagnosticsHTTP
}

// startTelemetry starts tracing, metrics, log shipping and profiling. A failure leaves the host running without telemetry.
func startTelemetry(
	app *application.App, telemetryCfg telemetry.Config, fieldInstall bool, applicationDiagnostics *appdiagnostics.Service,
	stateDir *appstate.Service, logDir string,
) *telemetry.Service {
	// Bootstrap telemetry (tracing, metrics, log shipping, profiling).
	telemetrySvc := telemetry.New(
		telemetryCfg,
		version.Version,
		version.GitCommit,
		version.BuildDate,
		version.IsDevelopment(),
		logDir,
	)
	if fieldInstall {
		telemetrySvc.SetFieldGateway(fieldGateway)
	}
	telemetrySvc.SetDiagnostics(applicationDiagnostics)
	// The hub keeps the local store and the upload selection under <state>/telemetry (plan 02).
	telemetrySvc.SetHubDir(stateDir.RootDir().ResolvePath("telemetry"))
	telemetrySvc.PublishLevel(func(name string, data any) { app.Event.Emit(name, data) })
	if initErr := telemetrySvc.Init(context.Background()); initErr != nil {
		fmt.Fprintf(os.Stderr, "telemetry init failed, continuing without telemetry: %v\n", initErr)
	}
	return telemetrySvc
}

// startSampling times the startup phases, detects stalls and samples what the processes use.
func startSampling(
	app *application.App, telemetrySvc *telemetry.Service, serverMode bool,
) (*startup.Join, *stall.Monitor, *telemetry.AppStateTracker, *telemetry.ProcSampler) {
	// Time this launch's startup phases from OS process creation (plans/06 section 2.3). ui-next's page reports
	// ui_interactive through IngestFrontend. A nil join does nothing.
	expectedPhases := startup.Reported()
	startupJoin := telemetrySvc.StartStartup(expectedPhases...)
	// Stall detection runs while the level is local or above and a window is on screen: none is until the main window is
	// first shown, except in the server build, which has no native window. The flight recorder is armed at ui_interactive,
	// so it records none of the launch's own work; in a build whose page does not report it, the channel closes once
	// startup has finished (not when the join is closed at shutdown) (plans/06 section 2.4). A nil monitor does nothing.
	stalls := telemetrySvc.StartStalls(serverMode)
	// Resident memory and CPU of the host, the plugins and the webview, every 30 s and 60 s while the level is local or
	// above (plans/06 section 2.1). The CPU sample carries the state the main window was in for most of it, or
	// that a connection had just opened; the server build has no window and is always active. A nil sampler does nothing.
	appState := telemetry.NewAppStateTracker(serverMode, true)
	procSampler := telemetrySvc.StartProcSampler(appState.Take)
	app.Event.On(resource.EventConnectionStatus, func(event *application.CustomEvent) {
		if change, ok := event.Data.(resource.ConnectionStatusPayload); ok {
			appState.SetConnected(change.PluginID+"/"+change.ConnectionID, change.Status == string(sdktypes.ConnectionStatusConnected))
		}
	})
	go func() {
		<-startupJoin.Reaching(startup.UIInteractive)
		if armErr := stalls.Arm(); armErr != nil && !errors.Is(armErr, stall.ErrFlightOff) {
			fmt.Fprintf(os.Stderr, "telemetry: %v\n", armErr)
		}
	}()
	// scripts/perf/coldstart.sh reads ui-next's startup from the hub's store, so once the startup trace is out a launch with
	// OMNIVIEW_STARTUP_EXIT=1 quits.
	if startupJoin != nil && slices.Contains(expectedPhases, startup.UIInteractive) {
		go func() {
			<-startupJoin.Done()
			diagnostics.QuitIfStartupExit()
		}()
	}
	return startupJoin, stalls, appState, procSampler
}

// newHostLogger is the host's logger: telemetry's, or one to stderr with the same redaction. It says whether crash capture is on.
func newHostLogger(telemetrySvc *telemetry.Service, hostCrashErr error) logging.Logger {
	zapLogger := telemetrySvc.ZapLogger()
	if zapLogger == nil {
		// Telemetry did not start, or could not open its log file: log to stderr, with
		// the same redaction as the logger it would have given, and the sampling of zap's
		// production logger (telemetry.NewFallbackLogger).
		zapLogger, _ = telemetry.NewFallbackLogger()
	}
	log := logging.New(logging.Config{
		Name:    "omniview",
		Backend: telemetry.NewZapBackend(zapLogger),
		Level:   logging.NewLevelController(logging.LevelDebug),
		Fields:  nil,
		Now:     nil,
	})
	// The raw error of a failed capture is not logged above Debug (privacy rules): it holds a path under the home directory.
	if hostCrashErr != nil {
		log.Debugw(context.Background(), "crash capture unavailable", "errorClass", telemetryutil.ErrorClass(hostCrashErr))
	} else {
		log.Debugw(context.Background(), "crash capture on")
	}
	return log
}

// startCrashFlow collects what earlier launches left behind and then tells the person of it, or sends it, as the level says.
func startCrashFlow(
	telemetrySvc *telemetry.Service, stateDir *appstate.Service, hostCrashDir string,
	levelInputs telemetry.LevelInputs, policyErr error, log logging.Logger,
) (string, *crashsend.Service) {
	// What earlier launches left behind becomes local events, once the hub runs. Then the next-start flow (plans/05 section 2.5)
	// tells the person, or sends the summaries, as the level and telemetry.crash_auto_send say. Reports stay on disk until they are
	// sent, counted or dismissed.
	crashReportGateway := crashsend.Gateway(levelInputs.Policy, policyErr)
	crashFlow := crashsend.NewFlow(telemetrySvc, stateDir.RootDir().ResolvePath("telemetry"), hostCrashDir, crashReportGateway)
	if hub := telemetrySvc.Hub(); hub != nil {
		go func() {
			ledger := crashcapture.LedgerPath(stateDir.RootDir().ResolvePath(""))
			if collectErr := crashcapture.Process(hostCrashDir, ledger, telemetryidentity.SessionID(), log); collectErr != nil {
				log.Debugw(context.Background(), "crash collection failed", "errorClass", telemetryutil.ErrorClass(collectErr))
			}
			if flowErr := crashFlow.Start(context.Background()); flowErr != nil {
				log.Debugw(context.Background(), "crash notice flow failed", "errorClass", telemetryutil.ErrorClass(flowErr))
			}
		}()
	}
	return crashReportGateway, crashFlow
}

// startHostProfiling starts the pprof listener that the settings and the environment ask for.
func startHostProfiling(settingsProvider pkgsettings.Provider, coreSettings *settingsservice.Service, log logging.Logger) *sdkprofiling.Service {
	profilingConfig, profilingSource, err := profiling.ResolveConfig(
		settingsProvider, coreSettings.RejectedSettingIDs(), os.Getenv("OMNIVIEW_PPROF_PORT"),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fatal: invalid profiling environment: %v\n", err)
		os.Exit(1)
	}
	hostProfiling := sdkprofiling.New(profilingConfig, profilingSource)
	if startErr := hostProfiling.Start(); startErr != nil {
		telemetryutil.LogError(context.Background(), log, logging.LevelWarn, "host profiling unavailable", startErr)
	}
	if status := hostProfiling.GetStatus(); status.Running {
		log.Infow(context.Background(), "host pprof listening", "url", status.URL, "source", status.Source)
	}
	return hostProfiling
}

// openPluginLogs opens the files that hold what each plugin process writes to stderr, and ships them where the level says. Nil where they cannot be opened.
func openPluginLogs(logDir string, telemetrySvc *telemetry.Service, log logging.Logger) *pluginlog.Manager {
	// Initialize per-plugin log manager for capturing plugin process stderr.
	pluginLogManager, pluginLogErr := pluginlog.NewManager(
		logDir,
		pluginlog.DefaultRotation(),
	)
	if pluginLogErr != nil {
		telemetryutil.LogError(context.Background(), log, logging.LevelWarn, "failed to initialize plugin log manager", pluginLogErr)
	} else if provider := telemetrySvc.LoggerProvider(); provider != nil {
		pluginLogManager.OnRemote(pluginlog.RemoteSink(provider.Logger("omniview.plugin.process"), func() (bool, string) {
			cfg := telemetrySvc.Config()
			return cfg.Exporting() && cfg.LogsShip, cfg.LogsShipLevel
		}))
	}
	return pluginLogManager
}

// wireThemes makes the registry service, gives the theme service the user's themes, which only a local window may read or change, and sets what the
// page boots with.
func wireThemes(
	themeService *plugin.ThemeService, appearanceService *settingsservice.Binding, pluginManager plugin.Manager,
	authorizeLocalWindow func(context.Context) bool, loadThemeBoot *func(*http.Request) any, serverMode bool, log logging.Logger,
) *plugin.RegistryService {
	registryService := plugin.NewRegistryService(pluginManager, authorizeLocalWindow)
	userThemes, themeErr := plugin.NewUserThemeStore(pluginManager)
	if themeErr != nil {
		telemetryutil.LogError(context.Background(), log, logging.LevelWarn, "could not load user themes", themeErr)
	}
	themeService.UserThemes = userThemes
	themeService.AuthorizeUserThemes = authorizeLocalWindow
	if !serverMode {
		themeService.ChooseUserThemeExportDirectory = hostruntime.ChooseUserThemeExportDirectory
	}
	*loadThemeBoot = func(r *http.Request) any {
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		appearance, appearanceErr := appearanceService.GetAppearance(ctx)
		if appearanceErr != nil {
			return nil
		}
		return themeService.Cache.Boot(appearance)
	}
	return registryService
}

// wireSystemNotices tells of finished runs through the system's notifications. The window service is made later: it is read when a notice needs it.
func wireSystemNotices(
	app *application.App, coreSettings *settingsservice.Service, appearanceService *settingsservice.Binding, activityService *activity.Service,
	connectionProblems *problemsources.Connections, presenter consent.Presenter, resourceUIRealm *invocation.WindowRealm, windowService **window.Service,
) *notices.System {
	systemNotices := notices.New(osnotice.NewCenter, notices.Host{
		Runs: activityService,
		IsOn: func() bool {
			on, _ := coreSettings.CategoryValues(coresettings.Notifications.ID)[coresettings.SettingSystemNotifications].(bool)
			return on
		},
		TurnOff: func() error {
			_, commitErr := coreSettings.Commit(settingsservice.Scope{Kind: "host", PluginID: ""}, map[string]any{notices.Setting: false})
			return commitErr
		},
		Place: func(plugin, connection string) string {
			name, _ := connectionProblems.Name(plugin, connection)
			return name
		},
		Question: consent.FrontOf(presenter),
		WindowOf: func(run string) string {
			starter, windowErr := resourceUIRealm.WindowOf(activityService.StarterOf(run).Owner())
			if windowErr != nil {
				return window.MainWindowName
			}
			return notices.WorkspaceOf(starter.Name(), (*windowService).List(context.Background()))
		},
		Focus: func(name string) error { return (*windowService).Focus(name) },
		Tell:  func(event string) { app.Event.Emit(event) },
	})
	app.OnShutdown(systemNotices.Close)
	app.Event.On(bootstrap.SettingsChangedEvent, func(*application.CustomEvent) { systemNotices.Changed() })
	appearanceService.Before = systemNotices.Before(appearanceService.Before)
	return systemNotices
}

// newWindowTemplate is what every window of the app shares.
func newWindowTemplate(
	app *application.App, coreSettings *settingsservice.Service, pluginManager plugin.Manager, profile instance.Profile, themeService *plugin.ThemeService,
) application.WebviewWindowOptions {
	windowTitle := appName
	if profile.Descriptor.Kind == "development" {
		windowTitle = appName + " — DEV · " + profile.Descriptor.DisplayName
	}

	// Every window shares the main window's title and appearance; the window
	// service overrides name, URL, size and position for secondary windows.
	windowTemplate := application.WebviewWindowOptions{
		Title: windowTitle,
		BackgroundColour: application.NewRGBA(
			backgroundRed,
			backgroundGreen,
			backgroundBlue,
			backgroundAlpha,
		),
		Hidden:             true,
		UseApplicationMenu: true,
		Mac: application.MacWindow{
			TitleBar:           window.MacTitleBar(),
			Backdrop:           application.MacBackdropTranslucent,
			WebviewPreferences: window.MacWebviewPreferences(),
		},
	}
	themeService.ConfirmAppearance = windowmaterial.Configure(app, coreSettings, &windowTemplate, pluginManager)
	return windowTemplate
}

// guardUnsavedWork has a window, and the end of the host, ask before unsaved changes are lost.
func guardUnsavedWork(
	app *application.App, windowService *window.Service, endings *actions.Endings, pageView *agentcontext.View, pageEvents *agentcontextdesktop.Events,
	log logging.Logger,
) {
	// A window with unsaved changes asks before it closes, and so does the end of the host, in the one question it has.
	draftsOf := func(tabs []window.UnsavedTab) []actions.Draft {
		drafts := make([]actions.Draft, len(tabs))
		for i, tab := range tabs {
			drafts[i] = actions.Draft{Key: tab.ID, Title: tab.Title, Plugin: tab.Plugin, Owner: tab.Owner, Kept: tab.Kept, Stays: tab.Stays}
		}
		return drafts
	}
	unsaved := window.GuardUnsaved(windowService, func(name string, held func() []window.UnsavedTab) (bool, error) {
		return endings.ConfirmDiscard(app.Context(), name, func() []actions.Draft { return draftsOf(held()) })
	})
	endings.Unsaved = func() []actions.Draft { return draftsOf(unsaved()) }
	// A window that loses what a person agreed to lose does not tell them of it again.
	endings.Agreed = func(drafts []actions.Draft) {
		ids := make([]string, len(drafts))
		for i, draft := range drafts {
			ids[i] = draft.Key
		}
		window.DraftsAgreed(windowService, ids)
	}
	// An automatic update waits for the drafts of its plugin's pages.
	window.WatchUnsaved(windowService, endings.LossesChanged)
	endings.Warn = func(message string) {
		log.Warnw(context.Background(), message)
	}
	// A page that loads says nothing of what the one before it showed.
	window.Observe(windowService, pageView.Changed, pageEvents.PageLoaded)
}

// installAppMenu builds the native menu from the keyboard bindings and keeps the way to rebuild it.
func installAppMenu(
	app *application.App, mainWindow *application.WebviewWindow, windowService *window.Service, updateService *update.UpdateService,
	coreSettings *settingsservice.Service, profile instance.Profile, rebuildMenu *atomic.Pointer[func(keymap.Selection)], log logging.Logger,
) {
	// Install menus only after their backend window service is ready.
	// Decision A18: packaged builds drop View > Reload (Cmd+R); a development instance keeps it.
	keyboardBindings, _ := coreSettings.CategoryValues(coresettings.Keymap.ID)["bindings"].(string)
	rebuild := menus.SetupAppMenu(app, mainWindow, func() {
		if _, err := windowService.OpenSettings(""); err != nil {
			telemetryutil.LogError(context.Background(), log, logging.LevelError, "failed to open settings", err)
		}
	}, menus.AppMenuOptions{
		Reload: profile.Descriptor.Kind == "development",
		OwnWindowMenus: func(add func() (*application.Menu, func())) {
			window.SetWindowMenus(windowService, add)
		},
		ReportProblem: func(category string) {
			if _, openErr := windowService.OpenReport(window.ReportLaunch{RequestID: 0, Category: category, Plugin: "", CrashID: ""}); openErr != nil {
				telemetryutil.LogError(context.Background(), log, logging.LevelError, "failed to open the report window", openErr)
			}
		},
		CheckForUpdates: func() {
			if checkErr := update.CheckForUpdatesFromMenu(updateService); checkErr != nil {
				telemetryutil.LogError(context.Background(), log, logging.LevelWarn, "update check from menu failed", checkErr)
			}
		},
	}, keymap.ParseSelection(keyboardBindings))
	rebuildMenu.Store(&rebuild)
}

func pluginTelemetryConfig(svc *telemetry.Service, id string) (plugin.TelemetryEnvConfig, error) {
	cfg := svc.Config()
	level := cfg.Level().Level
	logLevel := ""
	if cfg.Exporting() && cfg.LogsShip {
		logLevel = cfg.LogsShipLevel
	}
	var disabled plugin.TelemetryEnvConfig
	disabled.Level = level
	disabled.LogLevel = logLevel
	// A plugin sends its telemetry to the host's loopback receiver only; the hub there applies
	// consent and the upload policy. Without a hub, or at level off, the plugin sends nothing.
	if svc.Hub() == nil || privacy.Level(level) == privacy.LevelOff {
		return disabled, nil
	}
	receiver, err := svc.StartPluginReceiver(id)
	if err != nil {
		var failed plugin.TelemetryEnvConfig
		return failed, err
	}
	env := plugin.TelemetryEnvConfig{
		Level:        level,
		Enabled:      true,
		OTLPEndpoint: receiver.TracesEndpoint,
		AuthToken:    receiver.Token,
		ClientID:     svc.ClientID(),
		Profiling:    cfg.Profiling,
		Cleanup:      receiver.Close,
		LogLevel:     logLevel,

		PyroscopeEndpoint: "",
	}
	if cfg.Profiling {
		env.PyroscopeEndpoint = receiver.ProfilesEndpoint
	}
	return env, nil
}
