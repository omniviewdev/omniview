package exec

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	internaltypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/reveal"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/terminal"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	"github.com/omniviewdev/omniview/internal/shellenv"
	"github.com/omniviewdev/omniview/internal/telemetry"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/omniviewdev/plugin-sdk/pkg/v1/exec"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

var tracer = otel.Tracer("omniview.exec")

type Controller interface {
	internaltypes.Controller
	resourceShellController
	ServiceStartup(ctx context.Context, options application.ServiceOptions) error
	ServiceShutdown() error
	SetReferenceAdmitter(resource.ReferenceAdmitter)
	// SetWriteGate gives the gate that every session on a connection is asked of. Without one none is opened.
	SetWriteGate(gate *writegate.Gate)
	// WriteGate is the gate that was given, or nil.
	WriteGate() *writegate.Gate
	GetPluginHandlers(plugin string) map[string]exec.Handler
	GetHandlers() map[string]map[string]exec.Handler
	GetHandler(plugin, resource string) *exec.Handler
	OpenNativeSession(ctx context.Context, plugin, connectionID string, opts exec.SessionOptions) error
	GetNativeTerminalSupport() bool
	// CreateTerminal starts a shell on this machine. The answer carries the capability that reaches it.
	CreateTerminal(ctx context.Context, opts terminal.Options) (*terminal.Session, error)
	// ListTerminalShells says which shells of this machine a terminal can be started with, and which one starts when the caller names none.
	ListTerminalShells() []shellenv.Shell
	// ServeTerminalChannel serves one stream of the terminal channel until it ends (terminal.Manager.ServeChannel). The
	// stream names its terminal by a capability.
	ServeTerminalChannel(ch terminal.Channel)
	// CloseChannelTerminal, ChannelTerminalBusy, ChannelTerminalCwd, ChannelTerminalCommands, ChannelTerminalResolveLink, ChannelTerminalRevealFile, ListChannelTerminals and DismissChannelTerminal are
	// the calls that name a terminal by its capability. Each answers one not-found for a capability that opens
	// nothing, whatever the reason.
	CloseChannelTerminal(capability string) error
	ChannelTerminalBusy(capability string) (terminal.Foreground, error)
	ChannelTerminalCwd(capability string) (terminal.Directory, error)
	// ChannelTerminalCommands reads the record of the commands the shell of a terminal told of (its integration's marks).
	ChannelTerminalCommands(capability string) (terminal.Commands, error)
	// ChannelTerminalResolveLink says what a candidate link in a terminal's output names on this machine (terminal.Manager.ChannelResolveLink).
	ChannelTerminalResolveLink(capability, rowDirectory, text string) (terminal.LinkResolution, error)
	// ChannelTerminalRevealFile shows a file that the host resolved for a terminal in the system's file manager (terminal.Manager.ChannelRevealPath, then package reveal).
	ChannelTerminalRevealFile(capability, rowDirectory, path string) (terminal.RevealResult, error)
	ListChannelTerminals(capabilities []string) ([]terminal.ChannelListed, error)
	DismissChannelTerminal(capability string) error
	// RunningTerminals names every terminal that runs, so that a person can tell them apart: the shells of this machine, each with the
	// program in it, and then those inside resources, each with its target and connection.
	RunningTerminals() []terminal.Named
	// CountSessions is how many shells run or start on a connection, with no connection named how many run on those of the plugin, and with neither
	// named how many terminals run in all.
	CountSessions(pluginID, connectionID string) int
	// CountBusySessions is how many of all terminals have more than a shell at its prompt. A shell inside a resource counts: the host does
	// not see what runs in it.
	CountBusySessions() int
	// CloseSessionsOf closes every shell of a connection.
	CloseSessionsOf(pluginID, connectionID string)
	// SetMovedConnections says which connections reach another system now, for what a shell that ends is told. Set before the first shell.
	SetMovedConnections(moved func(pluginID, connectionID string) string)
	// SetEnds gives it refuses, which says why nothing that would end now can be opened on a connection, and changed, which is told when a shell
	// opened or ended. Set before the first one.
	SetEnds(refuses func(pluginID, connectionID string) error, changed func())
}

const localPluginID = "local"

func NewController(
	logger logging.Logger,
	sp pkgsettings.Provider,
	resourceClient resource.ConnectionReader,
) Controller {
	return &controller{
		ctx:              nil,
		logger:           logger.Named("ExecController"),
		settingsProvider: sp,
		mu:               sync.RWMutex{},
		clients:          nil,
		channelMaking:    make(map[string]bool),
		resourceShells:   make(map[string]*resourceShell),
		inChans:          make(map[string]chan exec.StreamInput),
		outputMux:        make(chan execProviderOutput),
		resourceClient:   resourceClient,
		handlerMap:       make(map[string]map[string]exec.Handler),
		terminalManager:  nil,
		revealer:         reveal.New(),
	}
}

var _ Controller = (*controller)(nil)

type controller struct {
	ctx              context.Context
	logger           logging.Logger
	settingsProvider pkgsettings.Provider

	mu      sync.RWMutex
	clients map[string]Provider
	// The ids of the resource shells and of the terminals are one namespace (idHeldLocked).
	resourceShells map[string]*resourceShell
	// channelMaking holds the id of each terminal whose shell is being started: the manager does not hold it yet and the id is
	// not free (see idHeldLocked). Guarded by mu.
	channelMaking map[string]bool
	inChans       map[string]chan exec.StreamInput
	handlerMap    map[string]map[string]exec.Handler
	streams       map[string]execProviderStream

	// Publication and retirement share this outer lock. Never acquire it with mu held.
	outputMu sync.Mutex

	outputMux chan execProviderOutput

	resourceClient    resource.ConnectionReader
	referenceAdmitter resource.ReferenceAdmitter
	gate              *writegate.Gate
	terminalManager   *terminal.Manager
	// revealer shows a file in the system's file manager (package reveal); a test replaces it with one that records what it was asked.
	revealer       *reveal.Revealer
	nativeLauncher nativeTerminalLauncher

	// closes counts CloseSessionsOf by plugin and connection, so that a shell that was admitted before one is not started after it. mu guards it.
	closes map[[2]string]uint64
	// moved is SetMovedConnections's.
	moved func(pluginID, connectionID string) string
	// starting is the shells that were asked for and are not in resourceShells yet.
	starting map[*startingShell]struct{}
	// refuses and changed are SetEnds's.
	refuses func(pluginID, connectionID string) error
	changed func()
	// shellEndWait is how long a launch waits for the frames in which a provider says why it ended a shell's process (zero: resourceShellEndWait); a test makes it short.
	shellEndWait time.Duration
}

type execProviderStream struct {
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	// Protect a blocking resource-shell input send against channel closure on retirement.
	inputLock *sync.RWMutex
}

type execProviderOutput struct {
	exec.StreamOutput
	pluginID string
	done     <-chan struct{}
}

// SetReferenceAdmitter is configured by native composition before startup.
func (c *controller) SetReferenceAdmitter(admit resource.ReferenceAdmitter) {
	c.referenceAdmitter = admit
}

// SetWriteGate is configured by native composition before startup.
func (c *controller) SetWriteGate(gate *writegate.Gate) { c.gate = gate }

func (c *controller) WriteGate() *writegate.Gate { return c.gate }

func (c *controller) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	c.ctx = ctx

	// Initialize the terminal manager synchronously so c.terminalManager is
	// safe to read before any goroutine starts.
	c.startTerminals(ctx)

	go c.runMux() // plugin mux
	return nil
}

// ServiceShutdown runs after Wails has cancelled the application context, which already begins to end the
// local terminals; it ends them the way a close does (SIGHUP, then SIGKILL after the grace) and returns when
// they are gone, so that the jobs of a shell that passes the hangup on end with their terminal instead of
// outliving the host.
func (c *controller) ServiceShutdown() error {
	if c.terminalManager != nil {
		c.terminalManager.Shutdown()
	}
	return nil
}

func (c *controller) runMux() {
	for {
		select {
		case <-c.ctx.Done():
			return
		case output := <-c.outputMux:
			c.dispatchProviderOutput(output)
		}
	}
}

// dispatchProviderOutput gives a frame of a plugin's stream to the resource shell whose process it names. The host starts no other
// process in a plugin, so a frame that names none is nobody's.
func (c *controller) dispatchProviderOutput(output execProviderOutput) {
	if isResourceProcessID(output.SessionID) {
		if id, _, wellFormed := strings.Cut(output.SessionID[len(resourceProcessPrefix):], "/"); wellFormed {
			c.dispatchResourceOutput(output, id)
			return
		}
	}
	c.logger.Debugw(context.Background(), "dropped output of a session the host did not start", "pluginID", output.pluginID)
	telemetry.RecordPluginStreamEvent(context.Background(), output.pluginID, "exec", "dropped")
}

func (c *controller) OnPluginInit(pluginID string, _ config.PluginMeta) {
	ctx, end := telemetryutil.StartOp(context.Background(), tracer, "exec.OnPluginInit", attribute.String("plugin_id", pluginID))
	var err error
	defer end(&err)
	logger := c.logger.With(logging.Any("pluginID", pluginID))
	logger.Debugw(ctx, "OnPluginInit")

	c.mu.Lock()
	if c.clients == nil {
		c.clients = make(map[string]Provider)
	}
	c.mu.Unlock()
}

// dispenseProvider extracts the exec provider from the backend,
// wrapping it in the version-appropriate adapter.
func dispenseProvider(pluginID string, backend internaltypes.PluginBackend) (Provider, error) {
	raw, err := backend.Dispense("exec")
	if err != nil {
		return nil, err
	}

	version := backend.NegotiatedVersion()
	switch version {
	case 1:
		v1, ok := raw.(exec.Provider)
		if !ok {
			return nil, apperror.New(
				apperror.TypePluginLoadFailed, http.StatusInternalServerError,
				"Plugin type mismatch",
				fmt.Sprintf("Expected exec.Provider for v1, got %T", raw),
			)
		}
		return NewAdapterV1(v1), nil
	default:
		return nil, apperror.New(
			apperror.TypePluginLoadFailed, http.StatusInternalServerError,
			"Unsupported SDK protocol version",
			fmt.Sprintf("Plugin '%s' negotiated v%d for exec, engine supports v1", pluginID, version),
		)
	}
}

func (c *controller) OnPluginStart(pluginID string, _ config.PluginMeta, backend internaltypes.PluginBackend) error {
	ctx, span := tracer.Start(context.Background(), "exec.OnPluginStart")
	defer span.End()
	span.SetAttributes(attribute.String("plugin_id", pluginID))

	logger := c.logger.With(logging.Any("pluginID", pluginID))
	logger.Debugw(ctx, "OnPluginStart")

	provider, err := dispenseProvider(pluginID, backend)
	if err != nil {
		telemetryutil.RecordError(span, err)
		logger.Errorw(ctx, "error dispensing provider", "errorClass", telemetryutil.ErrorClass(err))
		return err
	}

	// Get the handlers before acquiring the lock (this makes an RPC call).
	handlers := provider.GetSupportedResources(c.getUnconnectedCtx(ctx, ""))
	if stopErr := c.OnPluginStop(pluginID, config.PluginMeta{}); stopErr != nil {
		logger.Warnw(ctx, "failed to stop previous exec provider before restart",
			"errorClass", telemetryutil.ErrorClass(stopErr))
	}
	base := c.ctx
	if base == nil {
		base = context.Background()
	}
	streamCtx, cancel := context.WithCancel(base)
	done := make(chan struct{})

	inchan := make(chan exec.StreamInput)

	// Start the stream before registering state so a Stream failure doesn't
	// leave stale entries in clients/inChans/handlerMap.
	stream, err := provider.Stream(streamCtx, inchan)
	if err != nil {
		cancel()
		provider.Close()
		telemetryutil.RecordError(span, err)
		close(inchan)
		logger.Errorw(ctx, "error starting stream", "errorClass", telemetryutil.ErrorClass(err))
		return err
	}

	c.mu.Lock()
	if c.streams == nil {
		c.streams = make(map[string]execProviderStream)
	}
	c.streams[pluginID] = execProviderStream{ctx: streamCtx, cancel: cancel, done: done, inputLock: &sync.RWMutex{}}
	c.clients[pluginID] = provider
	// Installation ownership is separate from the handler's canonical selector.
	c.handlerMap[pluginID] = make(map[string]exec.Handler, len(handlers))
	for i := range handlers {
		c.handlerMap[pluginID][handlers[i].Resource] = handlers[i]
	}
	c.inChans[pluginID] = inchan
	c.mu.Unlock()

	go func() {
		defer close(done)
		defer c.endResourceShellStream(pluginID, done)
		defer cancel() // an unexpectedly closed stream cannot admit a new shell during retirement
		first := true
		for {
			select {
			case <-streamCtx.Done():
				logger.Debugw(streamCtx, "exec provider stream closed", "closeReason", "canceled")
				return
			case output, ok := <-stream:
				if !ok {
					if streamCtx.Err() == nil {
						logger.Warnw(streamCtx, "exec provider stream closed unexpectedly", "closeReason", "provider")
						telemetry.RecordPluginStreamEvent(streamCtx, pluginID, "exec", "closed_error")
					} else {
						logger.Debugw(streamCtx, "exec provider stream closed", "closeReason", "canceled")
					}
					return
				}
				if first {
					logger.Debugw(streamCtx, "exec provider stream first event")
					first = false
				}
				select {
				case c.outputMux <- (execProviderOutput{StreamOutput: output, pluginID: pluginID, done: done}):
				case <-streamCtx.Done():
					return
				}
			}
		}
	}()

	return nil
}

// cleanupPluginLocked removes all state and returns its provider and worker.
// Must NOT be called with outputMu or mu held — it acquires both internally.
func (c *controller) cleanupPluginLocked(pluginID string) (Provider, bool, execProviderStream) {
	c.outputMu.Lock()
	defer c.outputMu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()

	stream := c.streams[pluginID]
	delete(c.streams, pluginID)
	if stream.cancel != nil {
		stream.cancel()
	}
	if ch, ok := c.inChans[pluginID]; ok {
		if stream.inputLock != nil {
			// cancel above wakes blocked sends before taking the exclusive lock.
			stream.inputLock.Lock()
			defer stream.inputLock.Unlock()
		}
		close(ch)
		delete(c.inChans, pluginID)
	}
	provider, ok := c.clients[pluginID]
	delete(c.clients, pluginID)
	delete(c.handlerMap, pluginID)
	return provider, ok, stream
}

func (c *controller) OnPluginStop(pluginID string, _ config.PluginMeta) error {
	ctx, span := tracer.Start(context.Background(), "exec.OnPluginStop")
	defer span.End()
	span.SetAttributes(attribute.String("plugin_id", pluginID))

	logger := c.logger.With(logging.Any("pluginID", pluginID))
	logger.Debugw(ctx, "OnPluginStop")

	provider, ok, stream := c.cleanupPluginLocked(pluginID)
	if ok {
		provider.Close()
	}
	if stream.done != nil {
		<-stream.done
	}
	return nil
}

func (c *controller) OnPluginShutdown(pluginID string, meta config.PluginMeta) error {
	return c.OnPluginStop(pluginID, meta)
}

func (c *controller) OnPluginDestroy(pluginID string, _ config.PluginMeta) error {
	ctx, end := telemetryutil.StartOp(context.Background(), tracer, "exec.OnPluginDestroy", attribute.String("plugin_id", pluginID))
	var err error
	defer end(&err)
	logger := c.logger.With(logging.Any("pluginID", pluginID))
	logger.Debugw(ctx, "OnPluginDestroy")

	// nil action
	return nil
}

func (c *controller) ListPlugins() ([]string, error) {
	var err error
	_, end := telemetryutil.StartOp(context.Background(), tracer, "exec.ListPlugins")
	defer end(&err)
	c.logger.Debugw(context.Background(), "ListPlugins")
	c.mu.RLock()
	defer c.mu.RUnlock()
	plugins := make([]string, 0, len(c.clients))
	for k := range c.clients {
		plugins = append(plugins, k)
	}
	return plugins, nil
}

func (c *controller) HasPlugin(pluginID string) bool {
	var err error
	_, end := telemetryutil.StartOp(context.Background(), tracer, "exec.HasPlugin", attribute.String("plugin_id", pluginID))
	defer end(&err)
	c.mu.RLock()
	defer c.mu.RUnlock()
	_, ok := c.clients[pluginID]
	return ok
}

// ==================================== Session Management ============================= //

func (c *controller) getConnectedCtx(
	ctx context.Context,
	plugin string,
	connectionID string,
) *sdktypes.PluginContext {
	// get the connection from the right resource
	connection, err := c.resourceClient.GetConnection(ctx, plugin, connectionID)
	if err != nil {
		c.logger.Errorw(ctx, "error getting connection", "errorClass", telemetryutil.ErrorClass(err))
		return nil
	}

	return sdktypes.NewPluginContextWithConnection(
		ctx,
		"exec",
		nil,
		nil,
		&connection,
	)
}

func (c *controller) getUnconnectedCtx(
	ctx context.Context,
	_ string,
) *sdktypes.PluginContext {
	return sdktypes.NewPluginContext(
		ctx,
		"exec",
		nil,
		nil,
		nil,
	)
}

func (c *controller) GetPluginHandlers(plugin string) map[string]exec.Handler {
	var err error
	_, end := telemetryutil.StartOp(context.Background(), tracer, "exec.GetPluginHandlers", attribute.String("plugin_id", plugin))
	defer end(&err)
	c.mu.RLock()
	defer c.mu.RUnlock()
	src := c.handlerMap[plugin]
	if src == nil {
		return nil
	}
	cp := make(map[string]exec.Handler, len(src))
	for k, v := range src {
		cp[k] = v
	}
	return cp
}

func (c *controller) GetHandlers() map[string]map[string]exec.Handler {
	var err error
	_, end := telemetryutil.StartOp(context.Background(), tracer, "exec.GetHandlers")
	defer end(&err)
	c.mu.RLock()
	defer c.mu.RUnlock()
	cp := make(map[string]map[string]exec.Handler, len(c.handlerMap))
	for plugin, inner := range c.handlerMap {
		innerCp := make(map[string]exec.Handler, len(inner))
		for k, v := range inner {
			innerCp[k] = v
		}
		cp[plugin] = innerCp
	}
	return cp
}

func (c *controller) GetHandler(
	plugin string,
	resource string,
) *exec.Handler {
	var err error
	_, end := telemetryutil.StartOp(context.Background(), tracer, "exec.GetHandler",
		attribute.String("plugin_id", plugin), attribute.String("resource_type", resource))
	defer end(&err)
	c.mu.RLock()
	defer c.mu.RUnlock()
	p, ok := c.handlerMap[plugin]
	if !ok {
		return nil
	}
	h, ok := p[resource]
	if !ok {
		return nil
	}
	return &h
}

// idHeldLocked is the one predicate of both kinds of terminal that take an id the page chose, taken under mu: a resource shell has
// the id, or a terminal of this machine, whose shell may still be starting. Of two creates of one id there is one winner, because
// each decides here, under the same lock.
func (c *controller) idHeldLocked(id string) bool {
	return c.resourceShells[id] != nil || c.channelMaking[id] || (c.terminalManager != nil && c.terminalManager.HoldsID(id))
}

func (c *controller) RunningTerminals() []terminal.Named {
	var named []terminal.Named
	if c.terminalManager != nil {
		named = c.terminalManager.Running()
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	var shells []*resourceShell
	for _, shell := range c.resourceShells {
		if shell.running() {
			shells = append(shells, shell)
		}
	}
	slices.SortFunc(shells, func(a, b *resourceShell) int { return a.created.Compare(b.created) })
	for _, shell := range shells {
		named = append(named, terminal.Named{ID: shell.id, Name: shell.name()})
	}
	return named
}

// running says the shell's attachment was published and its lifetime has not ended. The caller holds controller.mu.
func (s *resourceShell) running() bool { return !s.created.IsZero() && s.lifetime.Err() == nil }

func (c *controller) CountSessions(pluginID, connectionID string) int {
	count := c.countResourceShells(pluginID, connectionID)
	if pluginID == "" && connectionID == "" && c.terminalManager != nil {
		count += c.terminalManager.CountRunning()
	}
	return count
}

func (c *controller) CountBusySessions() int {
	count := c.countResourceShells("", "")
	if c.terminalManager != nil {
		count += c.terminalManager.CountBusy()
	}
	return count
}

// countResourceShells is the shells inside resources that CountSessions counts.
func (c *controller) countResourceShells(pluginID, connectionID string) int {
	all := pluginID == "" && connectionID == ""
	count := 0
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, shell := range c.resourceShells {
		if (all || shell.plugin == pluginID && (connectionID == "" || shell.route.Connection == connectionID)) && shell.lifetime.Err() == nil {
			count++
		}
	}
	for shell := range c.starting {
		if all || shell.plugin == pluginID && (connectionID == "" || shell.connection == connectionID) {
			count++
		}
	}
	return count
}

// SetMovedConnections keeps the word of the resource controller on which connections moved.
func (c *controller) SetMovedConnections(moved func(pluginID, connectionID string) string) {
	c.moved = moved
}

// notMoved refuses a connection that waits for a person because it reaches another system, in the words that say so.
func (c *controller) notMoved(pluginID, connectionID string) error {
	if c.moved == nil {
		return nil
	}
	if words := c.moved(pluginID, connectionID); words != "" {
		return resourcev2.NewError("CONFLICT", words)
	}
	return nil
}

// closesOf counts how often the shells of a connection were closed for a move.
func (c *controller) closesOf(pluginID, connectionID string) uint64 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.closes[[2]string{pluginID, connectionID}]
}

// sameSystem refuses a connection that was found to reach another system since closes was read. A person may have answered that move already.
func (c *controller) sameSystem(pluginID, connectionID string, connection *sdktypes.Connection, closes uint64) error {
	// Asked first: the host notes a move before it closes the sessions of the connection.
	if err := c.notMoved(pluginID, connectionID); err != nil {
		return err
	}
	if c.closesOf(pluginID, connectionID) != closes {
		return resourcev2.NewError("CONFLICT", resource.MovedSentence(*connection))
	}
	return nil
}

// SetEnds keeps what an end of the plugin or its connection has to know and to say.
func (c *controller) SetEnds(refuses func(pluginID, connectionID string) error, changed func()) {
	c.refuses, c.changed = refuses, changed
}

// CloseSessionsOf closes the shells of a connection, as the connection that now reaches another system takes its with it, and any that
// is being made.
func (c *controller) CloseSessionsOf(pluginID, connectionID string) {
	var shells []*resourceShell
	// Asked without the lock: the resource controller answers under its own.
	words := ""
	if c.moved != nil {
		words = c.moved(pluginID, connectionID)
	}
	c.mu.Lock()
	if c.closes == nil {
		c.closes = map[[2]string]uint64{}
	}
	c.closes[[2]string{pluginID, connectionID}]++
	for _, s := range c.resourceShells {
		if s.plugin != pluginID || s.route.Connection != connectionID {
			continue
		}
		// The cause stays with the shell: the person may have answered the move by the time its window reads the last frame.
		s.moved = cmp.Or(words, s.elsewhere)
		if s.created.IsZero() {
			// Its launch finds it gone, and ends what it made.
			c.forgetResourceShellLocked(s)
		} else if s.output.final == "" {
			c.finishResourceShellLocked(s, shellEnded)
			shells = append(shells, s)
		}
	}
	c.mu.Unlock()
	for _, s := range shells {
		c.cleanupResourceProcess(s, s.created)
	}
}
