// Package mcprelay serves one Streamable HTTP MCP endpoint on loopback. It
// relays tool calls to the connection and plugin actions that plugins offer
// agents and to the host's own tool families, and it serves the resources and prompts that
// host providers register, with completion of their arguments, and tells a
// client, with no content, when a resource it subscribed to changed. Every call
// is admitted against the relay's policy by the authority.
package mcprelay

import (
	"bytes"
	"cmp"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	"github.com/omniviewdev/omniview/internal/devsession"
	"github.com/omniviewdev/omniview/internal/ownservers"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

const (
	toolCallTimeout   = 2 * time.Minute
	readHeaderTimeout = 5 * time.Second
	shutdownTimeout   = 5 * time.Second
	listenHost        = "127.0.0.1"
	mcpPath           = "/mcp"
	maxRequestBytes   = 1 << 20
	bodyReadTimeout   = 5 * time.Second
	discoveryTimeout  = 10 * time.Second
)

// sessionIdle is how long the relay keeps a session that nothing is open of: it serves no request of it, and its client
// listens to no stream. The Python and Ruby SDKs of the protocol take as long; the Go and TypeScript ones set no end.
const sessionIdle = 30 * time.Minute

// maxSessions is how many sessions of clients the relay keeps. When one more begins, the one that has been idle longest ends;
// one that serves a request or is listened to is never ended for it.
const maxSessions = 1024

// methodPing is the request by which a client looks whether the relay is there.
const methodPing = "ping"

// ConfigStore persists the relay document.
type ConfigStore interface {
	SaveMCPRelayConfig(cfg, earlier any) error
	LoadMCPRelayConfig(out any) (bool, error)
	LoadEarlierMCPRelayConfig(out, written any) (bool, error)
}

var _ ConfigStore = (*settingsstore.Store)(nil)

// Options are the relay dependencies.
type Options struct {
	// sessionIdle is the time of the same name, which a test shortens.
	sessionIdle time.Duration
	Log         logging.Logger
	Store       ConfigStore
	Connections resource.Service
	Version     string
	Authority   *Authority
	Broker      *actions.Broker
	Recorder    *actions.AgentRecorder
	Logs        ResourceLogsReader
	LogsV2      ResourceLogsV2Reader
	Metrics     ResourceMetricsReader
	// Facts describes returned records from the derived store (nil: records only).
	Facts               ResourceFactsReader
	BorrowedConnections func(context.Context, string, string, bool) ([]sdktypes.Connection, error)
	// BorrowedChanged subscribes changed to the changes of what BorrowedConnections answers that the connections' own inventory does not tell (Connections.OnInventoryChange does): a plugin that a grant joins started,
	// stopped or was replaced. It answers the function that stops the calls. nil: none.
	BorrowedChanged func(changed func()) (stop func())
	// WatchBorrowedRoute answers a context that ends with its context, or when the consumer (second) can no longer borrow the connection
	// (fourth) of the owner (third): the connection changes or stops, the owner or the consumer stops. A call of a tool that borrows a
	// connection is bound to it while the person decides. nil: no tool borrows a connection.
	WatchBorrowedRoute func(context.Context, string, string, string) context.Context
	// HostTools are the families of tools the host serves itself beside the plugins' (host_tools.go, toolcatalog.HostTools).
	HostTools []toolcatalog.HostTools
	// Installed says whether a plugin is installed, whether or not it runs: the saved rules of one that is not are shown as
	// rules of a plugin that is gone. A nil func holds every plugin to be installed.
	Installed func(pluginID string) bool
	// RefusedPluginIDs are the ids of the installed plugins that the host refuses for their id (ident.CheckPluginID). A saved grant that one of them could have owned is quarantined (Config.quarantine). nil: none.
	RefusedPluginIDs func() ([]string, error)
	// QuarantineSettled tells the application that the grants that these refused ids could have owned are quarantined in the saved document, so that it may forget the ids once their plugins are gone. nil: nobody is told.
	QuarantineSettled func(ids []string)
	// NotRunning are the plugins that are turned on and that the host holds back for this build of the app, with why. The list of connections names those that an agent may hear of. nil: none.
	NotRunning func() map[string]plugintypes.Held
	// Names says a plugin's name as a person reads it, for the tools the host builds over its resources; nil or "": its ID.
	Names func(pluginID string) string
	// Resources and Prompts are the providers of the resources and prompts the host serves to agents (providers.go). The
	// relay advertises a kind only when a provider of it is registered, and New panics on a fault of the host's own code (an
	// area that does not exist or that two providers claim, a fault in an entry of the host's or in one with no plugin); a fault in the entry
	// of a plugin is logged and the entry left out.
	Resources []ResourceProvider
	Prompts   []PromptProvider
	// Access is the policy for what a caller may read of the graph, which a provider asks through its BoundRead; nil: nothing.
	Access *access.Policy
	// ContextWants is told how much of what the person has open may be shared now: the person's level, and off while the
	// relay is off. The relay calls it when it reads its document and at each change of the policy, under its own lock, so
	// it must not block and must not call the relay. nil: nobody is told.
	ContextWants func(agentcontext.Sharing)
	// Clock is the time the relay reads for the notifications of subscriptions (subscriptions.go); nil: the wall clock.
	Clock Clock
	// Notifier is the application the relay tells about its status, its tools and its settings, and asks for the
	// clipboard and for the window of a call. nil: none, the relay runs headless (notifier.go).
	Notifier Notifier
	// Instructions supplies plugin text for composition. A change of the composed text makes a new server generation:
	// new sessions are served the newest text, and a session keeps the text it started with (generations.go).
	Instructions InstructionSource
}

// errWindowsAddressInUse is what Windows says of a port that is taken, which syscall.EADDRINUSE there is not.
const errWindowsAddressInUse = syscall.Errno(10048)

// Relay owns the MCP server, the policy document and the HTTP listener.
type Relay struct {
	// progressEvery is progressInterval, which a test shortens.
	progressEvery time.Duration
	// after runs a function once a duration has passed, and answers what calls it off.
	after func(time.Duration, func()) (stop func())
	// stopCopied calls off the wait for the copied credential's removal, and removeCopied removes it now.
	stopCopied, removeCopied func()
	// copied is the last credential that was put on the clipboard.
	copied string
	// unsaved says that a change in force could not be saved, so the stored document is behind.
	unsaved bool
	// owedUninstalls are the plugins whose uninstall changed the rules and is not saved (OnPluginUninstalled).
	owedUninstalls       map[string]bool
	log                  logging.Logger
	store                ConfigStore
	connections          resource.Service
	version              string
	gens                 *generations // the servers that sessions are served by, newest last (generations.go)
	listing              toolListing  // the tools that the live generations list: one change is made to each, which a test may look at
	notifier             Notifier
	authority            *Authority
	broker               *actions.Broker
	requests             requests
	recorder             *actions.AgentRecorder
	logs                 ResourceLogsReader
	logsV2               ResourceLogsV2Reader
	metrics              ResourceMetricsReader
	facts                ResourceFactsReader
	borrowedConnections  func(context.Context, string, string, bool) ([]sdktypes.Connection, error)
	watchBorrowedRoute   func(context.Context, string, string, string) context.Context
	hostTools            []toolcatalog.HostTools
	names                func(pluginID string) string
	notRunning           func() map[string]plugintypes.Held
	installed            func(pluginID string) bool
	refusedPluginIDs     func() ([]string, error)
	quarantineSettled    func(ids []string)
	quarantineUnsaved    bool // the saved document does not yet hold a quarantine that is in effect in memory
	access               *access.Policy
	contextWants         func(agentcontext.Sharing) // see Options.ContextWants
	resourceProviders    []ResourceProvider
	promptProviders      []PromptProvider
	unsubscribeProviders []func()
	refresh              listRefresh    // runs the passes that read the providers' lists
	subs                 *subscriptions // the subscriptions to resources (subscriptions.go); its lock is taken with mu held, never the other way
	readTimeout          time.Duration
	discoveryTimeout     time.Duration
	clock                Clock // the time the relay reads for the trust in its inventory (discovery.go) and for its notifications (subscriptions.go)
	transitionMu         sync.Mutex
	stopped              bool
	listenerCancel       context.CancelFunc
	unsubscribeInventory func()
	unsubscribeRetired   func()
	lifecycleCtx         context.Context
	lifecycleCancel      context.CancelFunc
	unsubscribeBorrowed  func()

	instructionSource       InstructionSource
	unsubscribeInstructions func()
	// instructionsDirty says the source changed since the instructions were composed last.
	instructionsDirty   atomic.Bool
	instructionsReading atomic.Bool // a snapshot can outlive the discovery that asked for it
	instructionsText    string      // guarded by mu: the composed instructions

	// builder keeps the tool catalog that the relay publishes: it reads the plugins, the connections and the families, and
	// the relay projects each of its generations (project).
	builder *toolcatalog.Builder

	loading        sync.Mutex // one reading of the saved rules at a time (ensureLoaded)
	mu             sync.Mutex // guards cfg, catalog, registered, lists, surface, listener state
	cfg            Config
	loaded         bool
	catalog        []ToolInfo
	configRevision uint64
	projected      uint64 // the last generation of the builder that was projected
	// projectedHostRead is the read of the host families that was projected last (project).
	projectedHostRead uint64
	// releaseHold ends the hold of the resource entries; nil while none is held (reconcileHoldLocked).
	releaseHold           func()
	projectedReads        uint64 // the builds of the builder whose read of the connections was taken
	settingsCtx           context.Context
	settingsCancel        context.CancelFunc
	inventoryReady        bool
	inventoryPartial      bool      // the last published discovery could not read every connection input
	inventoryUntil        time.Time // the instant of the relay's clock after which a request asks for a discovery: the last one is trusted no longer (discovery.go)
	discoveredConnections map[string][]string
	configuredConnections map[string][]string
	discoveredBorrowed    map[string][]string
	registered            map[string]bool // true: listed; false: withdrawn; absent: never offered
	published             map[string]ToolInfo
	lists                 providerLists // the providers' lists as last asked (provider_projection.go)
	// hostCalls runs each host tool of the catalog, by MCP name.
	hostCalls map[string]hostCall
	listener  net.Listener
	// drain stops a detached HTTP server; a field so that a test can look at the relay while it drains.
	drain      func(context.Context, *http.Server, func()) error
	unlisten   func() // removes the listener's address from the host's own servers (ownservers)
	httpServer *http.Server
	gate       *listenerGate // the shutdown state of the handler of httpServer (generations.go)
	listenErr  string
	listenAddr string // tests set "127.0.0.1:0"; empty means the configured port
}

// New builds the relay and subscribes to tool changes. Call Start before
// serving.
func New(o Options) *Relay {
	r := &Relay{
		log:              o.Log.Named("MCPRelay"),
		store:            o.Store,
		connections:      o.Connections,
		version:          o.Version,
		gens:             newGenerations(),
		registered:       map[string]bool{},
		drain:            drainHTTPServer,
		readTimeout:      defaultReadTimeout,
		discoveryTimeout: discoveryTimeout,
		progressEvery:    progressInterval,
		after: func(wait time.Duration, run func()) func() {
			timer := time.AfterFunc(wait, run)
			return func() { timer.Stop() }
		},
	}
	r.gens.idleFor = cmp.Or(o.sessionIdle, sessionIdle)
	r.notifier = o.Notifier
	if r.notifier == nil {
		r.notifier = headless{}
	}
	r.authority = o.Authority
	if r.authority == nil {
		r.authority = NewAuthority()
	}
	if starts, ok := r.connections.(interface{ AgentRightsChanged() }); ok {
		r.authority.OnRightsChanged(starts.AgentRightsChanged)
	}
	r.broker = o.Broker
	r.recorder = o.Recorder
	r.logs = o.Logs
	r.logsV2 = o.LogsV2
	r.metrics = o.Metrics
	r.facts = o.Facts
	r.borrowedConnections = o.BorrowedConnections
	r.watchBorrowedRoute = o.WatchBorrowedRoute
	r.hostTools = o.HostTools
	r.names = o.Names
	r.refusedPluginIDs, r.installed = o.RefusedPluginIDs, o.Installed
	r.quarantineSettled = o.QuarantineSettled
	r.notRunning = o.NotRunning
	r.access = o.Access
	r.contextWants = o.ContextWants
	r.resourceProviders = o.Resources
	r.promptProviders = o.Prompts
	clock := o.Clock
	if clock == nil {
		clock = wallClock{}
	}
	r.clock = clock
	r.subs = newSubscriptions(clock, r.sendResourceUpdated, func(err error) {
		r.log.Warnw(r.lifecycleCtx, "mcp relay: a provider's watch did not stop cleanly", providerFailureFields(err)...)
	}, func(calls int) {
		r.log.Warnw(r.lifecycleCtx, "mcp relay: calls of a provider's watch had not returned when the relay stopped", "calls", calls)
	}, r.readmitSubscription, r.authority.policyRevision)
	for _, family := range r.hostTools {
		if gated, ok := family.(toolcatalog.PluginGated); ok {
			gated.SetPluginGate(r.pluginReachable)
		}
	}
	r.lifecycleCtx, r.lifecycleCancel = context.WithCancel(context.Background())
	r.authority.SetAudit(func(event AuditEvent) {
		r.log.Infow(context.Background(), "MCP invocation audit", "event", event)
	})
	r.authority.OnSessionEnd(r.sessionEnded)
	r.builder = toolcatalog.New(toolcatalog.Options{
		Context: invocation.HostContext(r.lifecycleCtx), Source: catalogSource{relay: r}, Families: r.hostTools,
		Timeout: r.discoveryTimeout,
	})
	r.instructionsText = hostText()
	r.instructionSource = o.Instructions
	if r.instructionSource != nil {
		r.unsubscribeInstructions = r.instructionSource.Subscribe(r.instructionsChanged)
		// Start with the host text. The first discovery pass reads the source under its own deadline.
		r.instructionsDirty.Store(true)
	}
	r.listing = generationListing{gens: r.gens}
	// The first generation has the text that the relay starts with; the first discovery pass makes another if the source says more.
	r.gens.install(r.newGeneration(r.currentInstructions()))
	if source, ok := o.Connections.(interface{ OnInventoryChange(func()) func() }); ok {
		r.unsubscribeInventory = source.OnInventoryChange(r.inventoryChanged)
	}
	if source, ok := o.Connections.(interface {
		OnCatalogRetired(func(plugin, connection string)) func()
	}); ok {
		r.unsubscribeRetired = source.OnCatalogRetired(r.builder.Invalidate)
	}
	if o.BorrowedChanged != nil {
		r.unsubscribeBorrowed = o.BorrowedChanged(r.builder.Request)
	}
	r.wireProviders()
	r.builder.Subscribe(func(toolcatalog.Snapshot) { r.project() })
	return r
}

// Catalog is the builder of the tool catalog that the relay publishes. The relay owns it and closes it when it stops.
func (r *Relay) Catalog() *toolcatalog.Builder { return r.builder }

// Start loads the document, registers tools and starts the listener
// when enabled. It starts nothing that runs on its own: discovery follows the
// changes that its inputs tell (discovery.go).
func (r *Relay) Start(_ context.Context) error {
	if err := r.ensureLoaded(); err != nil {
		return err
	}
	r.resync()
	r.restartListener()
	return nil
}

// ServiceShutdown stops the listener.
func (r *Relay) ServiceShutdown() error {
	r.lifecycleCancel()
	r.mu.Lock()
	r.stopped = true
	if r.unsaved {
		// The last chance to save what is in force: a restart would undo it.
		if err := r.save(r.cfg); err != nil {
			r.log.Errorw(context.Background(), "mcp relay: a change that takes access away could not be saved", errorLogFields(err)...)
		}
	}
	r.authority.Retire()
	r.reconcileHoldLocked()
	stopCopied, removeCopied := r.stopCopied, r.removeCopied
	r.mu.Unlock()
	if removeCopied != nil {
		stopCopied()
		removeCopied()
	}
	r.builder.Close()
	if r.unsubscribeInventory != nil {
		r.unsubscribeInventory()
	}
	if r.unsubscribeRetired != nil {
		r.unsubscribeRetired()
	}
	if r.unsubscribeBorrowed != nil {
		r.unsubscribeBorrowed()
	}
	if r.unsubscribeInstructions != nil {
		r.unsubscribeInstructions()
	}
	for _, unsubscribe := range r.unsubscribeProviders {
		unsubscribe()
	}
	r.refresh.close()
	r.stopListener()
	r.subs.close()
	return nil
}

// loadConfig reads the document or creates the default one. Without a
// settings store (persistence disabled app-wide) the relay runs in memory.
func (r *Relay) loadConfig() error {
	cfg := configBase() // The saved document is decoded over it: a key it does not have takes the default.
	found := false
	if r.store != nil {
		var err error
		found, err = r.store.LoadMCPRelayConfig(&cfg)
		if err != nil {
			return fmt.Errorf("mcp relay: %w", err)
		}
	} else {
		r.log.Warnw(context.Background(), "mcp relay: settings persistence disabled; changes are not saved")
	}
	if !found {
		token, err := devsession.GenerateToken()
		if err != nil {
			return fmt.Errorf("mcp relay: generate token: %w", err)
		}
		cfg = DefaultConfig(string(token))
		if err = r.save(cfg); err != nil {
			return err
		}
	}
	cfg.normalize()
	earlierSaved := r.store != nil && r.takeEarlier(&cfg)
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("mcp relay: stored config is invalid: %w", err)
	}
	// Saved at once, so that the next start finds it taken over. A save that fails leaves it in effect, to be taken again.
	if earlierSaved {
		if err := r.save(cfg); err != nil {
			r.unsaved = true
			r.log.Warnw(context.Background(), "mcp relay: could not save what was taken over from an earlier version", "errorClass", telemetryutil.ErrorClass(err))
		}
	}
	r.mu.Lock()
	r.cfg = cfg
	r.loaded = true
	r.authority.UpdatePolicy(cfg)
	r.tellContextWantsLocked()
	r.mu.Unlock()
	return nil
}

// takeEarlier narrows cfg to what a person restricted in v0.36.0 since this build last saved, and says whether that build
// saved anything. A document of it that cannot be read or does not hold turns the server off and leaves the policy as it is.
func (r *Relay) takeEarlier(cfg *Config) bool {
	earlier, written := configBase(), configBase()
	saved, err := r.store.LoadEarlierMCPRelayConfig(&earlier, &written)
	if err == nil && !saved {
		return false
	}
	if err == nil {
		earlier.normalize()
		written.normalize()
		err = earlier.Validate()
	}
	before := cfg.clone()
	if err != nil {
		// Class only: the decoder error can describe file content.
		r.log.Warnw(context.Background(), "mcp relay: the document of an earlier version cannot be read", "errorClass", telemetryutil.ErrorClass(err))
		cfg.Enabled, cfg.fromEarlier = false, true
		return true
	}
	cfg.takeRestrictions(&earlier, &written)
	cfg.fromEarlier = !reflect.DeepEqual(before, cfg.clone())
	return true
}

func (r *Relay) save(cfg Config) error {
	if r.store == nil {
		return nil
	}
	if err := r.store.SaveMCPRelayConfig(cfg, cfg.earlierView()); err != nil {
		return fmt.Errorf("mcp relay: save config: %w", err)
	}
	r.unsaved = false // the document holds all that is in force
	clear(r.owedUninstalls)
	return nil
}

func (r *Relay) emit(name string, payload any) {
	r.notifier.Emit(name, payload)
}

// ---- listener ----

func (r *Relay) startListenerLocked() {
	if r.listener != nil {
		return
	}
	addr := r.listenAddr
	if addr == "" {
		addr = net.JoinHostPort(listenHost, strconv.Itoa(r.cfg.Port))
	}
	listener, err := net.Listen("tcp4", addr)
	if err != nil {
		r.listenErr = err.Error()
		if errors.Is(err, syscall.EADDRINUSE) || errors.Is(err, errWindowsAddressInUse) {
			r.listenErr = fmt.Sprintf("Another program uses port %d.", r.cfg.Port)
		}
		r.log.Errorw(context.Background(), "mcp relay listen failed", errorLogFields(err, "port", r.cfg.Port)...)
		return
	}
	mux := http.NewServeMux()
	gate := newListenerGate()
	r.gate = gate
	mux.Handle(mcpPath, r.auth(boundErrors(r.gens.serving(gate, mcp.NewStreamableHTTPHandler(
		r.gens.serverFor,
		&mcp.StreamableHTTPOptions{Stateless: false},
	)))))
	listenerCtx, listenerCancel := context.WithCancel(context.Background())
	server := &http.Server{Handler: mux, ReadHeaderTimeout: readHeaderTimeout,
		BaseContext: func(net.Listener) context.Context { return listenerCtx }}
	r.listenerCancel = listenerCancel
	r.listener = listener
	r.unlisten = ownservers.Add(listener.Addr().String())
	r.httpServer = server
	r.listenErr = ""
	go func() {
		if serveErr := server.Serve(listener); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			r.log.Errorw(context.Background(), "mcp relay server stopped", errorLogFields(serveErr)...)
			r.mu.Lock()
			if r.httpServer != server {
				r.mu.Unlock()
				return
			}
			if r.unlisten != nil { // the loop stopped: nothing answers on the address any more, and no one who sees the relay stopped sees it listed
				r.unlisten()
				r.unlisten = nil
			}
			r.listener = nil
			r.httpServer = nil
			r.listenErr = serveErr.Error()
			listenerCancel()
			r.listenerCancel = nil
			r.authority.Retire()
			r.reconcileHoldLocked()
			status := r.statusLocked()
			r.mu.Unlock()
			r.emit(EventStatus, status)
		}
	}()
	r.log.Infow(context.Background(), "mcp relay listening", "endpoint", r.endpointLocked())
}

// stopListener detaches the HTTP server under the lock and shuts it down
// outside it, so in-flight handlers that need the lock can finish.
func (r *Relay) stopListener() {
	r.transitionMu.Lock()
	defer r.transitionMu.Unlock()
	r.stopListenerOwned()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reconcileHoldLocked()
}

// reconcileHoldLocked holds the resource entries of the catalog exactly while the relay listens and is not stopped, so
// that a relay that is off reads no resource type. It is called once a change of the listener is complete, never between
// the two halves of a restart, which keeps what was read. Caller holds mu; the builder's release is safe under it.
func (r *Relay) reconcileHoldLocked() {
	switch listens := r.listener != nil && !r.stopped; {
	case listens && r.releaseHold == nil:
		r.releaseHold = r.builder.HoldResources()
	case !listens && r.releaseHold != nil:
		r.releaseHold()
		r.releaseHold = nil
	}
}

func (r *Relay) stopListenerOwned() {
	r.mu.Lock()
	server := r.httpServer
	gate := r.gate
	r.gate = nil
	cancel := r.listenerCancel
	r.listenerCancel = nil
	r.httpServer = nil
	r.listener = nil
	unlisten := r.unlisten
	r.unlisten = nil
	status := r.statusLocked()
	r.authority.Retire()
	// A relay that does not listen again holds nothing while the last requests drain.
	if !r.cfg.Enabled || r.stopped {
		r.reconcileHoldLocked()
	}
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if server == nil {
		if unlisten != nil {
			unlisten()
		}
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if unlisten != nil {
		defer unlisten() // the address is an own server until the server has stopped answering
	}
	// Fence the handler before the sessions are listed, and list them once no request that may be creating one is running:
	// the SDK publishes a session before it has finished setting it up, and a close that meets it there races its set-up.
	// Every request that may create a session holds a lease, so none is left. The sessions are closed even when a request
	// outlasts the drain (a write that the client does not read): the drain then forces the listener closed, which ends the
	// request, and the close follows. Only this listener's sessions are closed: a listener started since has its own.
	r.gens.fence(gate)
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		<-gate.drained
		var sessions sync.WaitGroup
		for _, session := range r.gens.sessionsOf(gate) {
			sessions.Add(1)
			go func() { defer sessions.Done(); _ = session.Close() }()
		}
		sessions.Wait()
	}()
	if err := r.drain(ctx, server, func() {
		select {
		case <-closed:
		case <-ctx.Done():
		}
	}); err != nil {
		r.log.Warnw(ctx, "mcp relay shutdown", errorLogFields(err)...)
	}
	r.emit(EventStatus, status)
}

// restartListener applies the current Enabled/Port/Token state.
func (r *Relay) restartListener() {
	r.transitionMu.Lock()
	defer r.transitionMu.Unlock()
	r.stopListenerOwned()
	r.mu.Lock()
	if r.cfg.Enabled && !r.stopped {
		r.startListenerLocked()
	} else {
		r.listenErr = ""
	}
	r.reconcileHoldLocked()
	status := r.statusLocked()
	r.mu.Unlock()
	r.emit(EventStatus, status)
}

func (r *Relay) endpointLocked() string {
	if r.listener == nil {
		return "http://" + net.JoinHostPort(listenHost, strconv.Itoa(r.cfg.Port)) + mcpPath
	}
	return "http://" + r.listener.Addr().String() + mcpPath
}

func (r *Relay) statusLocked() Status {
	return Status{
		Enabled:  r.cfg.Enabled,
		Running:  r.listener != nil,
		Endpoint: r.endpointLocked(),
		Error:    r.listenErr,
	}
}

// auth enforces loopback peer, no Origin header and one matching bearer token.
func (r *Relay) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		peer, _, err := net.SplitHostPort(req.RemoteAddr)
		if err != nil || peer != listenHost || len(req.Header.Values("Origin")) != 0 {
			reason := "origin"
			if err != nil || peer != listenHost {
				reason = "peer"
			}
			r.logAuthRejected(req.Context(), reason)
			unauthorized(w)
			return
		}
		r.mu.Lock()
		expected := "Bearer " + r.cfg.Token
		authorization := req.Header.Get("Authorization")
		if len(req.Header.Values("Authorization")) != 1 ||
			subtle.ConstantTimeCompare([]byte(authorization), []byte(expected)) != 1 {
			r.mu.Unlock()
			r.logAuthRejected(req.Context(), "bearer")
			unauthorized(w)
			return
		}
		req = req.WithContext(r.authority.Authenticate(req.Context()))
		r.mu.Unlock()
		if len(req.Header.Values("Mcp-Session-Id")) > 1 {
			http.Error(w, "multiple session selectors are not permitted", http.StatusBadRequest)
			return
		}
		if req.Method == http.MethodDelete {
			// The header only selects an existing SDK-owned native session.
			// Bearer verification and the authority epoch still authorize closure.
			selected := req.Header.Get("Mcp-Session-Id")
			if selected != "" {
				for _, session := range r.gens.allSessions() {
					if session.ID() == selected {
						if err := r.authority.CloseSession(req.Context(), session); err != nil {
							r.logAuthRejected(req.Context(), "session_close")
							unauthorized(w)
							return
						}
						break
					}
				}
			}
		}
		if req.Method == http.MethodPost {
			controller := http.NewResponseController(w)
			_ = controller.SetReadDeadline(time.Now().Add(bodyReadTimeout))
			body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, maxRequestBytes))
			_ = req.Body.Close()
			_ = controller.SetReadDeadline(time.Time{})
			if err != nil {
				var oversized *http.MaxBytesError
				if errors.As(err, &oversized) {
					http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
				} else {
					http.Error(w, "request body unavailable", http.StatusRequestTimeout)
				}
				return
			}
			req.Body = io.NopCloser(bytes.NewReader(body))
		}
		next.ServeHTTP(w, req)
	})
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("WWW-Authenticate", "Bearer")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
}

// ---- tool registration ----

// readyConnections always reads the host. Cached readiness is for listing only.
func (r *Relay) readyConnections(parent context.Context, pluginID string) []string {
	if r.connections == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(invocation.HostContext(parent), 10*time.Second)
	defer cancel()
	all, err := r.connectionStates(ctx, pluginID)
	if err != nil {
		r.log.Warnw(parent, "mcp relay: list connections", errorLogFields(err)...)
		return nil
	}
	return readyIDs(all[pluginID])
}

// listedConnections retains configured borrowed routes even when stopped.
func (r *Relay) listedConnections(ctx context.Context, cfg *Config, tool ToolInfo, local []string) []string {
	if tool.ConnectionOwner == "" || r.borrowedConnections == nil {
		return local
	}
	connections, err := r.borrowedConnections(ctx, tool.PluginID, tool.ConnectionOwner, false)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(connections))
	for _, connection := range connections {
		if cfg.BorrowAllowed(tool.PluginID, tool.ConnectionOwner, connection.ID) {
			out = append(out, connection.ID)
		}
	}
	return out
}

// lentConnection is one connection of owner that consumer may be granted: the manifests grant it and the person shares it.
type lentConnection struct {
	consumer, owner string
	connection      sdktypes.Connection
	started         bool
}

// lentKey is the key of what owner lends consumer in the relay's inventory of loans.
func lentKey(consumer, owner string) string { return consumer + "\x00" + owner }

// grantInventory is every connection that a plugin may be granted of another plugin's: what BorrowedConnections answers for each
// pair of running plugins, whatever actions the borrower has now. Discovery keeps it, the settings list it, and a call and its
// callbacks are admitted on what BorrowedConnections answers for the tool's own owner. A pair it cannot read lends nothing.
// The plugins are the running ones: a plugin that only borrows may have no resources of its own.
func (r *Relay) grantInventory(ctx context.Context) []lentConnection {
	if r.borrowedConnections == nil {
		return nil
	}
	plugins := r.inventoryPlugins(ctx)
	var out []lentConnection
	for _, consumer := range plugins {
		for _, owner := range plugins {
			if owner != consumer {
				out = append(out, r.lentBy(ctx, consumer, owner)...)
			}
		}
	}
	return out
}

// inventoryPlugins is every plugin that may lend or borrow: the running plugins, which include the owner that a connection action
// of another plugin borrows from.
func (r *Relay) inventoryPlugins(ctx context.Context) []string {
	known := map[string]bool{}
	if r.connections != nil {
		if running, err := r.connections.ListPlugins(ctx); err == nil {
			for _, id := range running {
				known[id] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(known))
}

// carryLegacyLocked gives each lent connection that has no row of its own under its owner, and whose id has a row saved under the
// borrower alone (a document from before borrowed connections were decided for their owner), its first owner-scoped row: the
// restrictions of the old row, and nothing of an allowance. The row is saved once, the first time the inventory sees the loan. A
// borrowed connection is reached only on an explicit allowance under its owner, so the row opens nothing. Caller holds mu.
func (r *Relay) carryLegacyLocked(lent []toolcatalog.Loan) {
	var next *Config
	for _, loan := range lent {
		scope := Scope{PluginID: loan.Consumer, OwnerID: loan.Owner, ConnectionID: loan.Connection}
		if r.cfg.hasRow(scope) {
			continue
		}
		// Only what restricts is carried: a row with nothing to carry is not written, so the policy in force, its revision and the
		// question the person may be answering stay as they are.
		carried, restricts := r.cfg.carriedPolicy(scope)
		if !restricts {
			continue
		}
		if next == nil {
			cloned := r.cfg.clone()
			next = &cloned
		}
		next.connectionPolicies(scope)[scope.ConnectionID] = carried
	}
	if next == nil || next.Validate() != nil {
		return
	}
	if err := r.save(*next); err != nil {
		r.log.Warnw(context.Background(), "mcp relay: carried connection decisions could not be saved", errorLogFields(err)...)
		return
	}
	r.cfg = *next
	r.configRevision++
	if r.settingsCancel != nil {
		r.settingsCancel()
		r.settingsCtx, r.settingsCancel = nil, nil
	}
	r.authority.UpdatePolicy(*next)
}

// lentBy is what owner lends consumer, each connection with whether it is started. A pair it cannot read lends nothing.
func (r *Relay) lentBy(ctx context.Context, consumer, owner string) []lentConnection {
	configured, err := r.borrowedConnections(ctx, consumer, owner, false)
	if err != nil || len(configured) == 0 {
		return nil
	}
	started := map[string]bool{}
	if running, startedErr := r.borrowedConnections(ctx, consumer, owner, true); startedErr == nil {
		for _, connection := range running {
			started[connection.ID] = true
		}
	}
	out := make([]lentConnection, 0, len(configured))
	for _, connection := range configured {
		out = append(out, lentConnection{consumer: consumer, owner: owner, connection: connection, started: started[connection.ID]})
	}
	return out
}

// resync provides synchronous initial discovery and explicit refreshes: it builds the catalog on this goroutine and
// publishes it before it returns. While subscribers of the builder are told and another build is under way, it asks for a
// build instead, which the relay publishes when it ends.
func (r *Relay) resync() {
	if !r.ready() {
		return
	}
	r.builder.Build(invocation.HostContext(r.lifecycleCtx))
	r.project()
}

// project publishes the last generation of the tool catalog as the relay's catalog, and projects the policy over it. A
// generation is taken once, and never after a newer one. One that no read of the loaded host is behind publishes nothing.
// The connections are taken from a generation whose builds read them anew; one that a change of a family published has
// those that are taken already.
func (r *Relay) project() {
	snapshot := r.builder.Snapshot()
	// Asked before the catalog is made of it, and again when it is published: another publication may run meanwhile.
	r.mu.Lock()
	wanted := r.wantsLocked(snapshot)
	r.mu.Unlock()
	if !wanted {
		return
	}
	hosted, hostCalls := hostCatalog(snapshot.Families)
	stampOfferings(hosted, snapshot)
	refused, refusedErr := r.refusedIDs()
	catalog := slices.Concat(hosted, r.resourceGroupCatalog(snapshot.Inventory.Configured), r.agentActionCatalog(snapshot.Actions))
	catalog = withListConnections(catalog)
	unlistable := refuseUnlistable(catalog)
	finalizeCatalog(catalog)
	refuseHostCalls(catalog, hostCalls)

	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.wantsLocked(snapshot) {
		return
	}
	r.projected, r.projectedHostRead = snapshot.Generation, snapshot.HostRead
	r.quarantineLocked(refused, refusedErr)
	read := snapshot.Reads > r.projectedReads
	if read {
		r.carryLegacyLocked(snapshot.Inventory.Lent)
	}
	catalogChanged := !sameCatalog(r.catalog, catalog)
	r.catalog = catalog
	r.hostCalls = hostCalls
	if catalogChanged {
		for _, name := range slices.Sorted(maps.Keys(unlistable)) {
			r.log.Warnw(r.lifecycleCtx, "mcp relay: a tool is not offered", "tool", name, "reason", unlistable[name])
		}
		r.authority.UpdateCatalog(catalog)
	}
	if read {
		r.takeInventoryLocked(snapshot)
		r.advanceGenerationLocked()
	}
	r.projectPolicyLocked(r.configRevision, catalogChanged)
}

// wantsLocked says that snapshot is to be published: the relay runs, a read of the loaded host is behind it, nothing as
// new is published and it has a read of the source or of the families that was not projected. A generation that only
// changed resource entries has neither: no tool of the relay is made of them. Caller holds mu.
func (r *Relay) wantsLocked(snapshot toolcatalog.Snapshot) bool {
	return r.loaded && !r.stopped && snapshot.Reads > 0 && !snapshot.Inventory.Unread && snapshot.Generation > r.projected &&
		(snapshot.Reads != r.projectedReads || snapshot.HostRead != r.projectedHostRead)
}

// takeInventoryLocked takes the connections and loans that a build read, and how long they are trusted. Caller holds mu.
func (r *Relay) takeInventoryLocked(snapshot toolcatalog.Snapshot) {
	inventory := snapshot.Inventory
	borrowed := map[string][]string{}
	for _, loan := range inventory.Lent {
		key := lentKey(loan.Consumer, loan.Owner)
		borrowed[key] = append(borrowed[key], loan.Connection)
	}
	r.projectedReads = snapshot.Reads
	r.inventoryReady = true
	r.inventoryPartial = !inventory.Complete
	r.discoveredConnections = inventory.Connected
	r.configuredConnections = inventory.Configured
	r.discoveredBorrowed = borrowed
	r.inventoryUntil = r.clock.Now().Add(inventoryTrust(inventory.Complete))
}

// resourceGroupCatalog is the grouped resource tools of every plugin that has
// a configured connection: the tools are offered before the connection is
// connected, and their first call starts it.
func (r *Relay) resourceGroupCatalog(configured map[string][]string) []ToolInfo {
	pluginIDs := make([]string, 0, len(configured))
	for pluginID, connections := range configured {
		if len(connections) > 0 {
			pluginIDs = append(pluginIDs, pluginID)
		}
	}
	sort.Strings(pluginIDs)
	var catalog []ToolInfo
	for _, pluginID := range pluginIDs {
		catalog = append(catalog, resourceGroupTools(pluginID, r.pluginName(pluginID))...)
	}
	return catalog
}

// pluginName is what a person calls a plugin: the name the host knows, else
// its ID.
func (r *Relay) pluginName(pluginID string) string {
	if r.names != nil {
		if name := r.names(pluginID); name != "" {
			return name
		}
	}
	return pluginID
}

// withListConnections adds the list_connections tool of every plugin whose
// grouped resource tools or connection actions the catalog holds and that has none yet.
func withListConnections(catalog []ToolInfo) []ToolInfo {
	listed := map[string]bool{}
	for _, tool := range catalog {
		if tool.BuiltIn {
			listed[tool.PluginID] = true
		}
	}
	for _, tool := range catalog {
		// A connection action of the hub is named by the connection the agent picks, as a grouped resource tool is.
		hubConnectionAction := tool.actionPin != nil && tool.Scope == ScopeConnection
		if (tool.Group != "" || hubConnectionAction) && !listed[tool.PluginID] {
			listed[tool.PluginID] = true
			catalog = append(catalog, listConnectionsInfo(tool.PluginID, tool.PluginName))
		}
	}
	return catalog
}

// ownerOfLocked is the plugin that owns the tool named mcpName in the catalog now, or "" when no tool has the name.
func (r *Relay) ownerOfLocked(mcpName string) string {
	for _, tool := range r.catalog {
		if tool.MCPName == mcpName && tool.Status == StatusOK {
			return tool.PluginID
		}
	}
	return ""
}

// runsOnNoConnectionLocked says that the tool named mcpName in the catalog now is a plugin's own: it takes no connection, so no connection's choice reaches it.
func (r *Relay) runsOnNoConnectionLocked(mcpName string) bool {
	return slices.ContainsFunc(r.catalog, func(tool ToolInfo) bool {
		return tool.MCPName == mcpName && tool.Status == StatusOK && tool.Scope != ScopeConnection
	})
}

// refusedIDs are the ids of the installed plugins that the host refuses for their id, as the application says now.
func (r *Relay) refusedIDs() ([]string, error) {
	if r.refusedPluginIDs == nil {
		return nil, nil
	}
	return r.refusedPluginIDs()
}

// quarantineLocked keeps the saved grants that a refused plugin could have owned out of the active document, before a catalog that may hold another plugin's tool of the same name is published. It saves the
// document when it moved any. A save that fails leaves the move in effect in memory, which only restricts, and the relay owes the save until one succeeds. The refused ids also ride the policy, so that a grant
// that one of them could have owned applies to nothing whether or not it has been moved yet; and when the application cannot say which ids it refuses (unknown), no grant without an owner applies at all.
//
// A change of what applies is a new revision of the policy, as an edit of the settings is: a question that was asked of the revision before is withdrawn, so that a yes to it cannot write back the document
// as it was before the quarantine, and the agents' list is projected anew by the caller.
//
// The application is told which refused ids are settled, so that it may forget them, only when their grants are quarantined in the durable store: the save was acknowledged, or nothing needed saving since the
// document was read from it. Never while the store is missing (the document lives in memory and a restart reads the store's own), a save is owed, or the ids are unknown.
func (r *Relay) quarantineLocked(refused []string, unknown error) {
	if !r.loaded {
		return
	}
	next := r.cfg.clone()
	next.refused, next.refusedUnknown = slices.Clone(refused), unknown != nil
	moved := next.quarantine(refused)
	if moved || r.quarantineUnsaved {
		if err := r.save(next); err != nil {
			r.quarantineUnsaved = true
			r.log.Warnw(context.Background(), "mcp relay: could not save the quarantine of saved grants", "errorClass", telemetryutil.ErrorClass(err))
		} else {
			r.quarantineUnsaved = false
		}
	}
	if moved || next.refusedUnknown != r.cfg.refusedUnknown || !slices.Equal(next.refused, r.cfg.refused) {
		r.adoptPolicyLocked(next)
		r.emit(EventConfigChanged, "")
	}
	if r.store != nil && !r.quarantineUnsaved && !next.refusedUnknown && r.quarantineSettled != nil && len(refused) > 0 {
		r.quarantineSettled(refused)
	}
}

// adoptPolicyLocked makes next the policy in force as a new revision: it withdraws every settings question asked of the revision before, and the caller projects the new one.
func (r *Relay) adoptPolicyLocked(next Config) {
	r.cfg = next
	r.configRevision++
	if r.settingsCancel != nil {
		r.settingsCancel()
		r.settingsCtx, r.settingsCancel = nil, nil
	}
	r.authority.UpdatePolicy(next)
	r.tellContextWantsLocked()
}

// tellContextWantsLocked says how much of what the person has open may be shared under the policy in force. r.mu is held.
func (r *Relay) tellContextWantsLocked() {
	if r.contextWants == nil {
		return
	}
	level := r.cfg.sharing()
	if !r.cfg.Enabled {
		level = SharingOff
	}
	r.contextWants(level)
}

// finalizeCatalog sorts the catalog and resolves each name as a unit. A host
// family takes precedence over generated tools, which in turn take precedence
// over a plugin's own tools. It is the only code that gives a tool the conflict
// status.
func finalizeCatalog(catalog []ToolInfo) {
	// The order is found on the entries' places and the entries are moved to it once: an entry is large, and a stable sort of the entries themselves moves each of them many times. The place decides a tie, as a stable sort does.
	order := make([]int, len(catalog))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int {
		if c := strings.Compare(catalog[a].MCPName, catalog[b].MCPName); c != 0 {
			return c
		}
		if c := strings.Compare(catalog[a].PluginID, catalog[b].PluginID); c != 0 {
			return c
		}
		return a - b
	})
	for i := range order {
		if order[i] == i {
			continue
		}
		// One cycle of the order: each place takes its entry from the place that the order names, and is marked as done.
		held, to := catalog[i], i
		for from := order[to]; from != i; from = order[to] {
			catalog[to], order[to] = catalog[from], to
			to = from
		}
		catalog[to], order[to] = held, to
	}
	for first := 0; first < len(catalog); {
		end := first + 1
		for end < len(catalog) && catalog[end].MCPName == catalog[first].MCPName {
			end++
		}
		finalizeToolName(catalog[first:end])
		first = end
	}
}

// The switch and the whole MCP prefix stay reserved even when every host
// family is idle. Overrides and user presets outlive the tools they name.
// Two host tools of one name are both refused, and a refused name is not
// offered by a plugin's tool either. A group tool kept from an earlier pass
// may carry the conflict status already; it still holds its claim.
func finalizeToolName(entries []ToolInfo) {
	reserved := strings.HasPrefix(entries[0].MCPName, ident.HostPlugin+"_")
	claims, hostClaims := 0, 0
	for i := range entries {
		tool := &entries[i]
		reserved = reserved || tool.Host
		if tool.Host && tool.Status == StatusOK {
			hostClaims++
		}
		if tool.Status == StatusOK || tool.Status == StatusConflict {
			claims++
		}
	}
	for i := range entries {
		tool := &entries[i]
		if tool.Host {
			if tool.Status == StatusOK && (hostClaims > 1 || isCatalogTool(tool.MCPName)) {
				tool.Status = StatusConflict
			}
			continue
		}
		if tool.Status != StatusOK {
			continue
		}
		if reserved || tool.PluginID == ident.HostPlugin || (claims > 1 && !tool.BuiltIn && tool.Group == "") {
			tool.Status = StatusConflict
		}
	}
}

// projectPolicyLocked performs no discovery or external inventory reads.
// Holding mu through registration prevents stale publications after retirement.
func (r *Relay) projectPolicyLocked(revision uint64, catalogChanged bool) {
	if r.stopped || revision != r.configRevision {
		return
	}
	r.projectProvidersLocked()
	desired := map[string]ToolInfo{}
	// The connections a tool may be listed on, by the route they come from: the plugin's connected ones, its configured ones (the
	// grouped tools), or the ones that an owner lends it. The owner is a member of its own, so no owner id stands for another route.
	type route struct {
		plugin, owner string
		configured    bool
	}
	allowedByRoute := map[route][]string{}
	for _, tool := range r.catalog {
		if tool.Status != StatusOK {
			continue
		}
		key := route{plugin: tool.PluginID, owner: "", configured: false}
		ids := r.discoveredConnections[tool.PluginID]
		if tool.Group != "" {
			key.configured = true
			ids = r.configuredConnections[tool.PluginID]
		}
		if tool.ConnectionOwner != "" {
			key = route{plugin: tool.PluginID, owner: tool.ConnectionOwner, configured: false}
			ids = r.discoveredBorrowed[lentKey(tool.PluginID, tool.ConnectionOwner)]
		}
		allowed, exists := allowedByRoute[key]
		if !exists {
			allowed = make([]string, 0, len(ids))
			for _, id := range ids {
				if r.cfg.connectionAllowed(Scope{PluginID: tool.PluginID, OwnerID: tool.ConnectionOwner, ConnectionID: id}) {
					allowed = append(allowed, id)
				}
			}
			allowedByRoute[key] = allowed
		}
		if r.cfg.Listed(tool, allowed) {
			desired[tool.MCPName] = tool
		}
	}
	if r.published == nil {
		r.published = make(map[string]ToolInfo)
	}
	var removed []string
	for name := range r.published {
		if _, ok := desired[name]; !ok {
			removed = append(removed, name)
			r.registered[name] = false
			delete(r.published, name)
		}
	}
	var added []ToolInfo
	for name, tool := range desired {
		r.registered[name] = true
		prior, exists := r.published[name]
		if exists && (!catalogChanged || sameTool(prior, tool)) {
			continue
		}
		// The server tells every session that the list changed whenever a tool is added, so a tool is added only when what a client lists of it is new. One that differs in what only the host uses (the
		// generation of its plugin, its consent) is published as it is now, and listedHandler serves it so.
		r.published[name] = tool
		if !exists || !sameListing(prior, tool) {
			added = append(added, tool)
		}
	}
	sort.Slice(added, func(i, j int) bool { return added[i].MCPName < added[j].MCPName })
	if len(removed) > 0 {
		r.listing.RemoveTools(removed...)
	}
	for _, tool := range added {
		r.listing.AddTool(mcpTool(tool), r.listedHandler(tool.MCPName))
	}
	if catalogChanged || len(removed) > 0 || len(added) > 0 {
		r.emit(EventToolsChanged, "")
	}
}

func mcpTool(t ToolInfo) *mcp.Tool {
	tool := &mcp.Tool{
		Name:        t.MCPName,
		Description: t.Description,
		InputSchema: t.InputSchema,
		Annotations: &mcp.ToolAnnotations{
			Title:           t.Title,
			ReadOnlyHint:    t.ReadOnly,
			DestructiveHint: new(t.Destructive),
			IdempotentHint:  t.Idempotent,
			OpenWorldHint:   new(t.OpenWorld),
		},
	}
	if t.OutputSchema != nil {
		tool.OutputSchema = t.OutputSchema
	}
	return tool
}

func errorResult(message string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: message}}}
}

// ---- tool calls ----

// calledAs is what the refusals of a call name: what the agent called, and the tool that lists the connections it may name.
// A call of the catalog carries it in its context, for the refusals that are made after it is bound.
type calledAs struct {
	name string
	// connections is empty for the plugin's own list of connections.
	connections string
	// digest is that of the entry that a call of the catalog is of, and empty for a direct call.
	digest string
	// entry is the id of that entry, which the audit events of the call name; title is what its question and its record
	// say it does, and is empty where the entry has no words that can be shown.
	entry, title string
}

type calledAsKey struct{}

// calledFrom is what the call of ctx was called as where it is one of the catalog, and the zero value otherwise.
func calledFrom(ctx context.Context) calledAs {
	as, _ := ctx.Value(calledAsKey{}).(calledAs)
	return as
}

// said is a refusal of the call as its caller reads it: a call of the catalog is told to look the entry up again, not to
// list tools.
func (c calledAs) said(refusal string) string {
	if c.digest != "" && refusal == targetChanged {
		return entryChanged
	}
	return refusal
}

const sessionUnavailable = "authenticated session is unavailable"

func (c calledAs) connectionsTool(tool ToolInfo) string {
	if c.connections != "" {
		return c.connections
	}
	return tool.PluginID + "_" + listConnectionsTool
}

func (r *Relay) handler(tool ToolInfo) mcp.ToolHandler {
	return func(requestCtx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return r.callTool(requestCtx, req, tool, req.Params.Arguments,
			calledAs{name: tool.MCPName, connections: "", digest: "", entry: "", title: ""})
	}
}

// callTool runs one call of a tool with the arguments raw, for the session of req. It is the one way to a tool: every
// refusal, question, record and audit event of a call is made on it.
func (r *Relay) callTool(
	requestCtx context.Context, req *mcp.CallToolRequest, tool ToolInfo, raw json.RawMessage, as calledAs,
) (*mcp.CallToolResult, error) {
	defer r.tellProgress(requestCtx, req)()
	if as.digest != "" {
		requestCtx = context.WithValue(requestCtx, calledAsKey{}, as)
	}
	ctx, err := r.authority.Session(requestCtx, req.Session)
	if err != nil {
		return errorResult(sessionUnavailable), nil
	}
	args, err := parseToolArguments(tool, raw)
	if err != nil {
		r.authority.refuseTool(ctx, tool)
		return nil, err
	}
	id, connection, refusal := r.selectToolConnection(ctx, tool, args, as)
	if refusal != "" {
		r.authority.refuseTool(ctx, tool)
		return r.refusalResult(refusal), nil
	}
	argsJSON, err := json.Marshal(args)
	if err != nil {
		r.authority.refuseTool(ctx, tool)
		return nil, err
	}
	var pin *hubPin
	if tool.actionPin != nil {
		// What the person is asked about is pinned before the question: the plugin instance, the descriptor and the owner's connection.
		var pinRefusal string
		if pin, pinRefusal = r.pinHubAction(ctx, tool, connection); pinRefusal != "" {
			r.authority.refuseTool(ctx, tool)
			return r.refusalResult(as.said(pinRefusal)), nil
		}
		ctx = context.WithValue(ctx, hubPinKey{}, pin)
	}
	listens, leave := r.gens.whileItListens(ctx, req.Extra)
	defer leave()
	// A write that is sent goes on without its agent, as one of a window does without its window.
	ctx, end := actions.FollowCaller(listens)
	defer end()
	ctx = context.WithValue(ctx, callerKey{}, listens)
	// A client that hears that the call goes on stays, and one that has gone ends the question.
	ctx = context.WithValue(ctx, agentClientKey{}, agentClient{name: clientName(req.Session), stays: req.Params.GetProgressToken() != nil})
	ctx, err = r.authority.Bind(ctx, tool, id, argsJSON)
	if err != nil {
		return toolResponse(requestCtx, tool, argsJSON, nil, errAuthority)
	}
	if pin != nil {
		r.authority.WatchLifetimes(ctx, pin.lifetimes...)
	}

	result, err := r.runToolAttempt(ctx, tool, connection, argsJSON)
	return toolResponse(requestCtx, tool, argsJSON, result, err)
}

func parseToolArguments(tool ToolInfo, raw json.RawMessage) (map[string]any, error) {
	args := map[string]any{}
	if len(raw) == 0 {
		return args, nil
	}
	validate := sdkaction.ValidateJSON
	if tool.BuiltIn || tool.Group != "" || tool.Resource != nil {
		validate = resourcev2.ValidateJSON
	}
	// Validate before decoding or routing can conceal invalid wire arguments.
	if err := validate(raw); err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&args); err != nil {
		return nil, fmt.Errorf("arguments must be a JSON object: %w", err)
	}
	if args == nil {
		return nil, errors.New("arguments must be a JSON object")
	}
	return args, nil
}

// selectToolConnection is the connection that a call runs on, or why it is refused.
func (r *Relay) selectToolConnection(ctx context.Context, tool ToolInfo, args map[string]any, as calledAs) (string, *sdktypes.Connection, string) {
	// Asked before the choice, as for the lists: a list that comes in between is then said to have been still to come.
	reading := tool.Scope == ScopeConnection && r.stillReading(ctx, cmp.Or(tool.ConnectionOwner, tool.PluginID))
	id, connection, refusal := r.chooseToolConnection(ctx, tool, args, as)
	if refusal != "" && reading {
		return "", nil, refusalStillReading
	}
	return id, connection, refusal
}

func (r *Relay) chooseToolConnection(ctx context.Context, tool ToolInfo, args map[string]any, as calledAs) (string, *sdktypes.Connection, string) {
	r.mu.Lock()
	cfg := r.cfg
	var allowed []string
	if tool.Group != "" {
		allowed = r.configuredConnections[tool.PluginID]
	}
	r.mu.Unlock()
	id, _ := args[actions.MCPConnectionID].(string)
	if tool.Scope == ScopeConnection && tool.ConnectionOwner == "" && tool.Group == "" {
		allowed = r.readyConnections(ctx, tool.PluginID)
		if id != "" && !slices.Contains(allowed, id) {
			return "", nil, unknownConnection(ctx, tool, id)
		}
	}
	if !cfg.Listed(tool, r.listedConnections(ctx, &cfg, tool, allowed)) {
		return "", nil, disabledTool(as.name)
	}
	if tool.Scope != ScopeConnection {
		return "", nil, ""
	}
	if id == "" {
		return "", nil, fmt.Sprintf("%s is required; call %s", actions.MCPConnectionID, as.connectionsTool(tool))
	}
	// A connection whose id cannot be shown as it is was never offered, and is not one to call.
	if !agentout.ShownAsIs(id, agentout.IdentifierBytes) {
		return "", nil, unknownConnection(ctx, tool, id)
	}
	if tool.ConnectionOwner != "" && !cfg.BorrowAllowed(tool.PluginID, tool.ConnectionOwner, id) {
		// Checked before the lookup and answered as the lookup answers a connection that does not exist, so that the agent learns
		// nothing of a connection that the person blocked, or never shared.
		_, refusal := r.lookupToolConnection(ctx, tool, "")
		return "", nil, refusal
	}
	connection, refusal := r.lookupToolConnection(ctx, tool, id)
	if refusal != "" {
		return "", nil, refusal
	}
	if !cfg.ConnectionEnabled(tool.PluginID, id, tool) {
		// Do not disclose a blocked connection's display name.
		// The name is what a person or a plugin wrote: it is data, in the envelope, and not a word of the sentence.
		subject := echoedName(id)
		if cfg.connectionAllowed(Scope{PluginID: tool.PluginID, OwnerID: tool.ConnectionOwner, ConnectionID: id}) {
			subject = echoed(tool.PluginID, fmt.Sprintf("%s (%s)", r.shownName(ctx, tool, connection), id))
		}
		return "", nil, fmt.Sprintf("tool %s is not permitted on connection %s by the Omniview AI Tools policy", as.name, subject)
	}
	delete(args, actions.MCPConnectionID)
	return id, &connection, ""
}

func disabledTool(name string) string {
	return fmt.Sprintf("tool %s is disabled in Omniview AI Tools settings", name)
}

func unknownConnection(ctx context.Context, tool ToolInfo, id string) string {
	if calledFrom(ctx).digest != "" {
		// As a connection that the person blocked is answered: in one sentence that does not say the id.
		return catalogNoConnection
	}
	return fmt.Sprintf("unknown connection %s for plugin %s", echoedName(id), tool.PluginID)
}

// Consent may outlive the connection. Re-read the target, including the
// owner's grant for borrowed tools. Groups may start a configured profile.
func (r *Relay) recheckToolConnection(ctx context.Context, tool ToolInfo, attempt *agentAttempt) string {
	id := attempt.connection.ID
	if tool.Group == "" && tool.ConnectionOwner == "" && !slices.Contains(r.readyConnections(ctx, tool.PluginID), id) {
		return unknownConnection(ctx, tool, id)
	}
	if !r.stillListed(ctx, tool, id) {
		return unknownConnection(ctx, tool, id)
	}
	connection, refusal := r.lookupToolConnection(invocation.HostContext(ctx), tool, id)
	if refusal == "" {
		attempt.connection = &connection
	}
	return refusal
}

// stillListed says that the host lists the connection that tool works on. The list it stood on can have failed while a person
// decided: what is behind its id then is not known, and nothing is done on a connection that the host does not list.
func (r *Relay) stillListed(ctx context.Context, tool ToolInfo, id string) bool {
	listed, err := r.connections.ListConnections(invocation.HostContext(ctx), cmp.Or(tool.ConnectionOwner, tool.PluginID))
	return err == nil && slices.ContainsFunc(listed, func(c sdktypes.Connection) bool { return c.ID == id })
}

func (r *Relay) lookupToolConnection(ctx context.Context, tool ToolInfo, id string) (sdktypes.Connection, string) {
	if tool.ConnectionOwner == "" {
		connection, err := r.connections.GetConnection(ctx, tool.PluginID, id)
		if err != nil {
			return sdktypes.Connection{}, unknownConnection(ctx, tool, id)
		}
		return connection, ""
	}
	if r.borrowedConnections == nil {
		return sdktypes.Connection{}, ownerUnavailable
	}
	ready, err := r.borrowedConnections(ctx, tool.PluginID, tool.ConnectionOwner, true)
	if err != nil {
		return sdktypes.Connection{}, ownerUnavailable
	}
	for _, connection := range ready {
		if connection.ID == id {
			return connection, ""
		}
	}
	return sdktypes.Connection{}, grantDenied
}

// writeOnlyMarks is what a resource service that reads schemas knows of their marks, without a read of a schema.
type writeOnlyMarks interface {
	KnowsWriteOnly(ctx context.Context, pluginID, connection, typ string) bool
}

func (r *Relay) dispatchTool(ctx context.Context, tool ToolInfo, attempt *agentAttempt, args []byte) (*mcp.CallToolResult, error) {
	ctx, end := attempt.limited(ctx)
	defer end()
	var result *mcp.CallToolResult
	err := r.authority.Dispatch(ctx, func(callCtx context.Context) error {
		var dispatchErr error
		// The size of a reply is the person's setting in the policy this call was admitted under; a host handler reads it from here.
		callCtx = agentout.WithResponseBytes(callCtx, r.authority.responseBytes(callCtx))
		result, dispatchErr = r.callAdmittedTool(callCtx, tool, attempt, args)
		return dispatchErr
	})
	return result, err
}

func (r *Relay) callAdmittedTool(ctx context.Context, tool ToolInfo, attempt *agentAttempt, args []byte) (*mcp.CallToolResult, error) {
	switch {
	case ctx.Value(askOnlyKey{}) != nil:
		// The call was made to ask its question (catalog_describe.go): the person said yes, and nothing is dispatched.
		return new(mcp.CallToolResult), nil
	case tool.Group != "":
		return checkedToolResult(r.dispatchResourceGroup(ctx, tool, attempt.connection, args))
	case tool.BuiltIn:
		policy, err := r.authority.Policy(ctx)
		if err != nil {
			return nil, err
		}
		return checkedToolResult(r.listConnections(ctx, &policy, tool))
	case tool.Host:
		// The family cuts its answer to the room that is left of the size when the frame of the reply is taken out.
		ctx = agentout.WithFrameBytes(ctx, hostFrameBytes(ctx, tool))
		ctx = agentcontext.WithGate(ctx, r.authority.callGate(ctx, r.access))
		reply, err := r.callHost(ctx, tool, args)
		attempt.hostOutcome = reply.Outcome
		return relayToolResult(ctx, tool, reply.Reply, err)
	case tool.actionPin != nil:
		return r.dispatchHubAction(ctx, tool, attempt, args)
	default:
		// No other tool is in the catalog: a call that reaches here is for something that was not listed.
		return nil, errAuthority
	}
}

// preflightProviderAccess asks the provider about an armed action, once, within the one preflight that the call's authority opens for
// the action and incarnation it resolved and closes when the question is answered.
func (r *Relay) preflightProviderAccess(ctx context.Context, tool ToolInfo, exact resourceInvocation) error {
	if tool.Resource.Operation != opResourceAction {
		return nil
	}
	request, err := tool.Resource.actionRequest(exact.args, exact.target)
	if err != nil || request.ExpectedDescriptor == nil || request.ExpectedDescriptor.Availability == nil ||
		request.ExpectedDescriptor.Availability.Provider == nil {
		return nil
	}
	end, err := r.authority.beginAccessPreflight(ctx, request)
	if err != nil {
		return err
	}
	defer end()
	return r.connections.CheckProviderAccess(ctx, tool.PluginID, request)
}

// dispatchResolvedResource passes the exact, separately approved binding to
// native admission, where the retained observation and descriptor are checked.
func (r *Relay) dispatchResolvedResource(ctx context.Context, tool ToolInfo, args []byte, again func() (ToolInfo, error)) (*mcp.CallToolResult, error) {
	exact, confirm, err := r.authority.resolveResourceGroup(ctx, tool, args)
	if err != nil {
		return nil, err
	}
	attempt, ok := ctx.Value(agentAttemptKey{}).(*agentAttempt)
	if !ok {
		return nil, errAuthority
	}
	action := attempt.unresolved
	attempt.unresolved = false
	if action && !tool.ReadOnly {
		if refusal := r.refusedHidden(attempt.written); refusal != nil {
			return refusal, nil
		}
	}
	// Both recording and dispatch use the catalog observed before exact consent.
	ctx = resource.WithObservation(ctx, tool.Resource.Observation)
	// A plugin that says its credential cannot do the action is asked before the person is, and before any record of the
	// attempt. The refusal an agent reads is the host's own sentence; the plugin's reason goes to no agent.
	if err = r.preflightProviderAccess(ctx, tool, exact); err != nil {
		return nil, err
	}
	if confirm {
		if err = r.observeTarget(ctx, tool, &exact); err != nil {
			attempt.say(ctx, tool, &exact)
			if attempt.run == nil {
				ctx, _ = r.beginAgentAttempt(ctx, attempt, r.authority.confirmation(ctx, false)) // The person sees what was refused.
			}
			return nil, r.explained(ctx, attempt, err)
		}
	}
	exact.tool, exact.again = tool, again
	attempt.say(ctx, tool, &exact)
	ctx, err = r.prepareAgentAttempt(ctx, attempt, tool, &exact, confirm, r.authority.approveResolvedResource)
	if err != nil {
		return nil, err
	}
	if err = r.authority.verifyResolvedResource(ctx); err != nil {
		return nil, err
	}

	tool = exact.tool // As it is offered after the yes.
	value, err := r.dispatchHeld(ctx, tool, &exact)
	// Keep native admission evidence even if retirement fences the reply.
	attempt.dispatched = err == nil || !attestedNotDispatched(err)
	if err != nil {
		return nil, r.explained(ctx, attempt, err)
	}
	return resourceReply(ctx, tool, value)
}

type connectionListing struct {
	ID string `json:"id"`
	// Owner is the plugin whose connection a borrowing plugin is lent; empty for the plugin's own. Two rows of one id differ by it.
	Owner        string         `json:"owner,omitempty"`
	Name         string         `json:"name"`
	Description  string         `json:"description,omitempty"`
	Labels       map[string]any `json:"labels,omitempty"`
	EnabledTools []string       `json:"enabled_tools"`
}

// shownNames is what a person called the connections of a plugin, by connection ID: the names the host says in every list a window
// reads. The source's name is the plugin's own, and goes only to its backend; a person, and their own AI client, are told what the person
// called the connection. A plugin the host cannot list says nothing, and the caller keeps the name it has.
func (r *Relay) shownNames(ctx context.Context, pluginID string) map[string]string {
	if r.connections == nil {
		return nil
	}
	listed, err := r.connections.ListConnections(invocation.HostContext(ctx), pluginID)
	if err != nil {
		return nil
	}
	names := make(map[string]string, len(listed))
	for _, connection := range listed {
		names[connection.ID] = connection.Name
	}
	return names
}

// shownPluginName is a plugin's name as the host holds it: the catalog's, else the host's names, else its id.
func (r *Relay) shownPluginName(pluginID string) string {
	r.mu.Lock()
	for _, tool := range r.catalog {
		if tool.PluginID == pluginID && tool.PluginName != "" {
			r.mu.Unlock()
			return tool.PluginName
		}
	}
	r.mu.Unlock()
	if r.names != nil {
		if name := r.names(pluginID); name != "" {
			return name
		}
	}
	return pluginID
}

// shownName is the name a person gave connection, which t works on (a borrowed one is the owner's), or the name it has when they gave
// none.
func (r *Relay) shownName(ctx context.Context, t ToolInfo, connection sdktypes.Connection) string {
	owner := t.PluginID
	if t.ConnectionOwner != "" {
		owner = t.ConnectionOwner
	}
	if name, named := r.shownNames(ctx, owner)[connection.ID]; named {
		return name
	}
	return connection.Name
}

// askedName is what a question calls a connection, and whether its id must stand beside that ([actions.ConnectionLabel]). One that the
// owner's list does not have, or a list that cannot be read, leaves the name it came with and the id.
func (r *Relay) askedName(ctx context.Context, t ToolInfo, connection sdktypes.Connection) (string, bool) {
	owner := t.PluginID
	if t.ConnectionOwner != "" {
		owner = t.ConnectionOwner
	}
	names := r.shownNames(ctx, owner)
	if _, listed := names[connection.ID]; !listed {
		label, _ := actions.ConnectionLabel(connection.ID, map[string]string{connection.ID: connection.Name})
		return label, true
	}
	return actions.ConnectionLabel(connection.ID, names)
}

// listConnections lists the plugin's own connections and the connections it borrows, each row with its owner. A borrowed row is
// listed only for an owner that a listed tool of the plugin borrows from: the rest of what the manifests lend is the person's
// settings, not the agent's. A row's tools are the tools that run on it: on a borrowed row, the tools whose descriptor names that
// owner; on an own row, the tools that borrow nothing. A connection the person blocked, or that is not lent, is no row, and changes
// no other row.
func (r *Relay) listConnections(ctx context.Context, cfg *Config, t ToolInfo) (*mcp.CallToolResult, error) {
	r.mu.Lock()
	catalog := r.catalog
	listed := make(map[string]bool, len(r.registered))
	for name, enabled := range r.registered {
		listed[name] = enabled
	}
	r.mu.Unlock()
	borrowedFrom := map[string]bool{}
	for _, candidate := range catalog {
		if candidate.PluginID == t.PluginID && candidate.ConnectionOwner != "" && candidate.Status == StatusOK && listed[candidate.MCPName] {
			borrowedFrom[candidate.ConnectionOwner] = true
		}
	}
	owners := slices.Sorted(maps.Keys(borrowedFrom))
	// Asked before the rows are read, as for the catalog's list.
	reading := r.stillReading(ctx, append(owners, t.PluginID)...)
	own, err := r.connections.ListConnections(ctx, t.PluginID)
	if err != nil {
		return nil, err
	}

	type row struct {
		owner      string
		connection sdktypes.Connection
	}
	rows := make([]row, 0, len(own))
	for _, connection := range own {
		rows = append(rows, row{owner: "", connection: connection})
	}
	for _, owner := range owners {
		borrowed, borrowErr := r.borrowedConnections(ctx, t.PluginID, owner, true)
		if borrowErr != nil {
			continue // an owner that lends nothing now has no rows, as one that never lent
		}
		names := r.shownNames(ctx, owner)
		for _, connection := range borrowed {
			if name, named := names[connection.ID]; named {
				connection.Name = name
			}
			rows = append(rows, row{owner: owner, connection: connection})
		}
	}

	// No row says nothing of a plugin whose first list has not come.
	if len(rows) == 0 && reading {
		return errorResult(refusalStillReading), nil
	}

	listings := make([]connectionListing, 0, len(rows))
	for _, entry := range rows {
		connection := entry.connection
		if !cfg.connectionAllowed(Scope{PluginID: t.PluginID, OwnerID: entry.owner, ConnectionID: connection.ID}) {
			continue
		}
		enabled := []string{}
		for _, candidate := range catalog {
			if !listed[candidate.MCPName] || (candidate.Resource != nil && candidate.Resource.Route.Connection != connection.ID) {
				continue
			}
			if candidate.PluginID != t.PluginID || candidate.BuiltIn || candidate.ConnectionOwner != entry.owner ||
				candidate.Scope != ScopeConnection || candidate.Status != StatusOK {
				continue
			}
			if cfg.ConnectionEnabled(t.PluginID, connection.ID, candidate) {
				enabled = append(enabled, candidate.MCPName)
			}
		}
		listings = append(listings, connectionListing{
			ID:           connection.ID,
			Owner:        entry.owner,
			Name:         connection.Name,
			Description:  connection.Description,
			Labels:       connection.Labels,
			EnabledTools: enabled,
		})
	}
	return connectionsResult(ctx, t.PluginID, listings)
}

func (r *Relay) inventoryChanged() {
	r.builder.Request()
	r.mu.Lock()
	active := r.loaded && !r.stopped
	r.mu.Unlock()
	if active {
		r.emit(EventToolsChanged, "")
	}
}

// Session.Close waits for handlers; its drain shares the HTTP shutdown deadline.
func drainHTTPServer(ctx context.Context, server *http.Server, closeSessions func()) error {
	sessionsDone := make(chan struct{})
	go func() { closeSessions(); close(sessionsDone) }()
	shutdownDone := make(chan error, 1)
	go func() { shutdownDone <- server.Shutdown(ctx) }()
	var shutdownErr error
	for sessionsDone != nil || shutdownDone != nil {
		select {
		case <-ctx.Done():
			_ = server.Close()
			return ctx.Err()
		case <-sessionsDone:
			sessionsDone = nil
		case err := <-shutdownDone:
			shutdownErr = err
			shutdownDone = nil
		}
	}
	if shutdownErr != nil {
		_ = server.Close()
	}
	return shutdownErr
}
