package exec

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	internaltypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/reveal"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/terminal"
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
	GetPluginHandlers(plugin string) map[string]exec.Handler
	GetHandlers() map[string]map[string]exec.Handler
	GetHandler(plugin, resource string) *exec.Handler
	CreateSession(ctx context.Context, plugin, connectionID string, opts exec.SessionOptions) (*exec.Session, error)
	OpenNativeSession(ctx context.Context, plugin, connectionID string, opts exec.SessionOptions) error
	GetNativeTerminalSupport() bool
	// CreateTerminal starts a shell on this machine for owner, a comparable value that names the window
	// that opened it: the terminal ends with that window, or, with a page key, is detached when the window
	// goes away (ReleaseOwnedTerminals).
	CreateTerminal(ctx context.Context, owner terminal.Owner, opts terminal.Options) (*terminal.Session, error)
	// WriteTerminal and ResizeTerminal apply input to a local terminal; seq is the caller's sequence
	// number, or zero.
	WriteTerminal(sessionID string, seq uint64, data []byte) error
	ResizeTerminal(sessionID string, seq uint64, rows, cols int) error
	// AckTerminal tells a local terminal that n more bytes of its output were taken in by the caller. A
	// session that is ending, or is one of the last 256 that ended, answers success: there is nothing left to
	// credit.
	AckTerminal(sessionID string, n int) error
	// IsBusy says whether something other than the shell holds a terminal's foreground.
	IsBusy(sessionID string) (terminal.Foreground, error)
	// ListTerminalShells says which shells of this machine a terminal can be started with, and which one starts when the caller names none.
	ListTerminalShells() []shellenv.Shell
	// GetCwd says which directory a terminal's shell is in now.
	GetCwd(sessionID string) (terminal.Directory, error)
	// ReleaseOwnedTerminals is what a window going away does to its local terminals: those with a page key are
	// detached and kept for their lease, any other is ended.
	ReleaseOwnedTerminals(owner terminal.Owner, by terminal.ClosedBy) terminal.Released
	// CloseTerminalUnlessTakenOver ends a local terminal that a call could not hand to owner's window, unless
	// another window took it over meanwhile.
	CloseTerminalUnlessTakenOver(sessionID string, owner terminal.Owner)
	// AttachTerminal takes a local terminal over for owner and hands it the output it lacks, in one step that is
	// ordered with the terminal's events (terminal.Manager.Attach).
	AttachTerminal(ctx context.Context, owner terminal.Owner, sessionID string, request terminal.AttachRequest) (*terminal.Attached, error)
	// DetachTerminal leaves a local terminal waiting for a page for a lease.
	DetachTerminal(ctx context.Context, owner terminal.Owner, sessionID string, request terminal.DetachRequest) (*terminal.Detached, error)
	// ListTerminals says which local terminals the owner, or whoever holds the key, may attach.
	ListTerminals(owner terminal.Owner, pageKey string) []terminal.Listed
	// ServeTerminalChannel serves one stream of the terminal channel until it ends (terminal.Manager.ServeChannel). The
	// stream names its terminal by a capability, never by an id, and uses no window.
	ServeTerminalChannel(ch terminal.Channel)
	// CloseChannelTerminal, ChannelTerminalBusy, ChannelTerminalCwd, ChannelTerminalCommands, ChannelTerminalResolveLink, ChannelTerminalRevealFile, ListChannelTerminals and DismissChannelTerminal are
	// the calls that name a channel terminal by its capability. Each answers one not-found for a capability that opens
	// nothing, whatever the reason.
	CloseChannelTerminal(capability string) error
	ChannelTerminalBusy(capability string) (terminal.Foreground, error)
	ChannelTerminalCwd(capability string) (terminal.Directory, error)
	// ChannelTerminalCommands reads the record of the commands the shell of a channel terminal told of (its integration's marks).
	ChannelTerminalCommands(capability string) (terminal.Commands, error)
	// ChannelTerminalResolveLink says what a candidate link in a channel terminal's output names on this machine (terminal.Manager.ChannelResolveLink).
	ChannelTerminalResolveLink(capability, rowDirectory, text string) (terminal.LinkResolution, error)
	// ChannelTerminalRevealFile shows a file that the host resolved for a channel terminal in the system's file manager (terminal.Manager.ChannelRevealPath, then package reveal).
	ChannelTerminalRevealFile(capability, rowDirectory, path string) (terminal.RevealResult, error)
	ListChannelTerminals(capabilities []string) ([]terminal.ChannelListed, error)
	DismissChannelTerminal(capability string) error
	ListSessions() ([]*exec.Session, error)
	// CountSessions is how many terminals run on a connection.
	CountSessions(pluginID, connectionID string) int
	// CloseSessionsOf closes every session of a connection.
	CloseSessionsOf(pluginID, connectionID string)
	// SetMovedConnections says which connections reach another system now, for what a shell that ends is told. Set before the first shell.
	SetMovedConnections(moved func(pluginID, connectionID string) string)
	GetSession(sessionID string) (*exec.Session, error)
	AttachSession(sessionID string) (*exec.Session, []byte, error)
	DetachSession(sessionID string) (*exec.Session, error)
	WriteSession(sessionID string, data []byte) error
	CloseSession(sessionID string) error
	ResizeSession(sessionID string, rows, cols uint16) error
}

const (
	localPluginID = "local"

	// endedSessionTTL is how long the host keeps the record of a session that ended by itself with nobody attached: longer
	// than the plugin keeps the session's output for the first attach (plugin-sdk v0.22.1: a minute), so that the host never
	// forgets a session whose output is still there.
	endedSessionTTL = 90 * time.Second
	// endedSessionLimit is how many such records it keeps, as many as the plugin keeps outputs: the oldest goes first.
	endedSessionLimit = 32
)

// make it easy for us to lookup sessions by ID, without having to know
// the plugin or connection ID.
type sessionIndex struct {
	pluginID     string
	connectionID string
	local        bool

	// attached says a window has attached to the session and has not detached since: the plugin delivers its output to
	// the window while it is. A session that ends while attached is over for everyone.
	attached bool
	// closing says the host asked the plugin to close the session: the end is the host's, and the plugin keeps no
	// output of it for an attach.
	closing bool
	// ended says the session has sent its CLOSE with nobody attached, so the plugin keeps its output for the first
	// attach: the record stays until then (see ended_session.go). endedAt dates it and endedSeq orders it among the
	// others.
	ended    bool
	endedAt  time.Time
	endedSeq uint64
}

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
		sessionIndex:     make(map[string]sessionIndex),
		channelMaking:    make(map[string]bool),
		resourceShells:   make(map[string]*resourceShell),
		endedFirst:       make(map[endedFirst]time.Time),
		inChans:          make(map[string]chan exec.StreamInput),
		inputMux:         make(chan exec.StreamInput),
		outputMux:        make(chan execProviderOutput),
		resizeMux:        make(chan exec.StreamResize),
		resourceClient:   resourceClient,
		handlerMap:       make(map[string]map[string]exec.Handler),
		terminalManager:  nil,
		revealer:         reveal.New(),
	}
}

var _ Controller = (*controller)(nil)

type controller struct {
	events interface {
		Emit(string, ...any) bool
	}
	ctx              context.Context
	logger           logging.Logger
	settingsProvider pkgsettings.Provider

	mu           sync.RWMutex
	clients      map[string]Provider
	sessionIndex map[string]sessionIndex
	// Resource shell event IDs reserve the same namespace, but never enter the legacy ID-only index.
	resourceShells map[string]*resourceShell
	// channelMaking holds the id of each channel terminal whose shell is being started: the manager does not hold it yet and the
	// index never will, and the id is not free (see idHeldLocked). Guarded by mu.
	channelMaking map[string]bool
	inChans       map[string]chan exec.StreamInput
	handlerMap    map[string]map[string]exec.Handler
	streams       map[string]execProviderStream

	// Publication and retirement share this outer lock. Never acquire it with mu held.
	outputMu sync.Mutex

	// multiplexer channels
	inputMux  chan exec.StreamInput
	outputMux chan execProviderOutput
	resizeMux chan exec.StreamResize

	resourceClient    resource.ConnectionReader
	referenceAdmitter resource.ReferenceAdmitter
	terminalManager   *terminal.Manager
	// revealer shows a file in the system's file manager (package reveal); a test replaces it with one that records what it was asked.
	revealer       *reveal.Revealer
	nativeLauncher nativeTerminalLauncher

	// now is the time the controller reads (nil: the clock of the machine); a test replaces it.
	now func() time.Time
	// endedCount numbers the sessions that ended with nobody attached, in the order they did; c.mu guards it.
	endedCount uint64
	// endedFirst is the CLOSE of each session that had no record when it came (sessionClosed), by the plugin that sent it, and
	// when: CreateSession records the session after its plugin has answered, and a short command can end, and its CLOSE be
	// dispatched, before that. c.mu guards it.
	endedFirst map[endedFirst]time.Time
	// moved is SetMovedConnections's.
	moved func(pluginID, connectionID string) string
	// closes counts CloseSessionsOf by plugin and connection, so that a session that was being made meanwhile is not kept. c.mu guards it.
	closes map[[2]string]uint64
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

// clock is the time of the controller: what the ended sessions' records are dated and expired by.
func (c *controller) clock() time.Time {
	if c.now != nil {
		return c.now()
	}

	return time.Now()
}

func (c *controller) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	if app := application.Get(); app != nil {
		c.events = app.Event
	}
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

// safeSend sends to ch, recovering from a closed-channel panic that can occur
// if OnPluginStop closes the channel between our map lookup and the send.
func (c *controller) safeSend(ch chan exec.StreamInput, input exec.StreamInput) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("send on closed exec input channel for session %s", input.SessionID)
			c.logger.Warnw(context.Background(), "send on closed exec input channel", "sessionID", input.SessionID)
		}
	}()
	ch <- input
	return nil
}

// dispatchOutput emits a legacy session output or signal. Resource shells use their private read lane.
func (c *controller) dispatchOutput(output exec.StreamOutput, pluginID string) {
	if c.events == nil {
		c.logger.Errorw(context.Background(), "event emitter is nil, cannot dispatch output")
		return
	}

	var eventkey string

	switch output.Signal {
	case exec.StreamSignalNone:
		eventkey = "core/exec/stream/" + output.Target.String() + "/" + output.SessionID
	case exec.StreamSignalError:
		eventkey = "core/exec/signal/" + output.Signal.String() + "/" + output.SessionID
		if output.Error != nil {
			c.events.Emit(eventkey, output.Error)
		} else {
			c.events.Emit(eventkey, map[string]interface{}{
				"title":      "Session error",
				"message":    string(output.Data),
				"suggestion": "The session encountered an error.",
				"retryable":  false,
			})
		}
		return
	case exec.StreamSignalClose:
		c.logger.Debugw(context.Background(), "closing session")
		if !c.sessionClosed(output.SessionID, pluginID) {
			return
		}
		eventkey = "core/exec/signal/" + output.Signal.String() + "/" + output.SessionID
	case exec.StreamSignalSigint, exec.StreamSignalSigquit, exec.StreamSignalSigterm,
		exec.StreamSignalSigkill, exec.StreamSignalSighup, exec.StreamSignalSigusr1,
		exec.StreamSignalSigusr2, exec.StreamSignalSigwinch:
		fallthrough
	default:
		c.logger.Debugw(context.Background(), "received signal", "signal", output.Signal.String())
		eventkey = "core/exec/signal/" + output.Signal.String() + "/" + output.SessionID
	}

	c.events.Emit(eventkey, output.Data)
}

func (c *controller) runMux() {
	for {
		select {
		case <-c.ctx.Done():
			return
		case input := <-c.inputMux:
			// Capture the channel under lock, then send outside it to avoid
			// holding RLock during a potentially blocking send.
			var ch chan exec.StreamInput
			c.mu.RLock()
			if idx, found := c.sessionIndex[input.SessionID]; found && !idx.ended {
				ch = c.inChans[idx.pluginID]
			}
			c.mu.RUnlock()
			if ch != nil {
				// safeSend logs the failure itself; nothing else to do here.
				_ = c.safeSend(ch, input)
			}
		case output := <-c.outputMux:
			c.dispatchProviderOutput(output)
		}
	}
}

func (c *controller) dispatchProviderOutput(output execProviderOutput) {
	if isResourceProcessID(output.SessionID) {
		id, _, wellFormed := strings.Cut(output.SessionID[len(resourceProcessPrefix):], "/")
		if wellFormed {
			c.dispatchResourceOutput(output, id)
		}
		return
	}
	c.outputMu.Lock()
	defer c.outputMu.Unlock()

	c.mu.RLock()
	stream, active := c.streams[output.pluginID]
	record, recorded := c.sessionIndex[output.SessionID]
	channelHeld := c.channelHoldsLocked(output.SessionID) || c.resourceShells[output.SessionID] != nil
	c.mu.RUnlock()
	if !active || stream.done != output.done || stream.ctx.Err() != nil {
		// Output from a replaced or stopped provider stream is discarded.
		c.logger.Debugw(context.Background(), "dropped output from stale exec provider stream",
			"pluginID", output.pluginID, "sessionID", output.SessionID, "active", active)
		telemetry.RecordPluginStreamEvent(context.Background(), output.pluginID, "exec", "dropped")
		return
	}
	if heldByAnother(record, recorded, output.pluginID, channelHeld) {
		// The host routes by session id, and this id is held by another session: recorded for a terminal of this host (it
		// has no plugin) or a session of another plugin, or held by a channel terminal (it has no record). A plugin speaks
		// for the sessions it made, so the frame is not that session's.
		c.logger.Warnw(context.Background(), "dropped output of a session id the plugin does not hold",
			"pluginID", output.pluginID, "sessionID", output.SessionID)
		telemetry.RecordPluginStreamEvent(context.Background(), output.pluginID, "exec", "dropped")
		return
	}
	if output.Signal == exec.StreamSignalError {
		telemetry.RecordPluginStreamEvent(context.Background(), output.pluginID, "exec", "closed_error")
		c.logger.Warnw(context.Background(), "exec session signaled error",
			"pluginID", output.pluginID, "sessionID", output.SessionID)
	}
	c.dispatchOutput(output.StreamOutput, output.pluginID)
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
	for sid, idx := range c.sessionIndex {
		if idx.pluginID == pluginID {
			delete(c.sessionIndex, sid)
		}
	}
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

func (c *controller) CreateSession(
	ctx context.Context,
	plugin string,
	connectionID string,
	opts exec.SessionOptions,
) (_ *exec.Session, err error) {
	ctx, end := telemetryutil.StartOp(ctx, tracer, "exec.CreateSession")
	defer end(&err)
	trace.SpanFromContext(ctx).SetAttributes(
		attribute.String("plugin_id", plugin),
		telemetryutil.ConnectionID(connectionID),
	)
	if isResourceProcessID(opts.ID) {
		return nil, invalidShellRequest()
	}
	if plugin == localPluginID {
		// The host's own shell is not a plugin's session. CreateTerminal starts it, for the window that owns
		// it; this route started one that no window owned and nothing would ever end.
		return nil, resourcev2.NewError("INVALID_REQUEST", "A local terminal starts with CreateTerminal.")
	}
	// Read before anything is looked up: what is admitted or found from here on may be of the connection as it was before a move.
	closes := c.closesOf(plugin, connectionID)
	ctx, err = c.admitSessionReference(ctx, plugin, connectionID, opts.Reference, opts.Route)
	if err != nil {
		return nil, err
	}

	var session *exec.Session
	c.mu.RLock()
	client, ok := c.clients[plugin]
	c.mu.RUnlock()
	if !ok {
		return nil, apperror.PluginNotFound(plugin)
	}

	pctx := c.getConnectedCtx(ctx, plugin, connectionID)
	if pctx == nil {
		return nil, resourcev2.NewError("UNAVAILABLE", "The selected resource connection is unavailable. Reconnect and retry.")
	}
	// The host routes a call, an event and an end by the session id, so a session keeps its id: a second session
	// with the id of a terminal of this host or of a session of any plugin would take over its record, as the other
	// way CreateTerminal refuses. The page chose this id, so it is asked before a plugin is asked to start anything;
	// the id the plugin answers is the one that decides, where it is recorded.
	if opts.ID != "" && c.hasSession(opts.ID) {
		return nil, terminal.IDInUse(opts.ID)
	}
	// Providers retain this context for the session, beyond binding completion.
	pctx.Context = context.WithoutCancel(pctx.Context)
	session, err = client.CreateSession(pctx, opts)
	if err != nil {
		return nil, err
	}

	if session == nil || isResourceProcessID(session.ID) {
		// A malformed answer does not grant ownership of the process whose ID it names.
		return nil, resourcev2.NewError("PROVIDER_ERROR", "Invalid exec session identity.")
	}
	c.mu.Lock()
	if held := c.sessionIndex[session.ID]; c.idHeldLocked(session.ID) {
		c.mu.Unlock()
		c.closeRefusedSession(ctx, pctx, client, plugin, held.pluginID, session.ID)
		return nil, terminal.IDInUse(session.ID)
	}
	if c.closes[[2]string{plugin, connectionID}] != closes {
		// The connection was found to reach another system while the plugin made this one.
		c.mu.Unlock()
		if closeErr := client.CloseSession(pctx, session.ID); closeErr != nil {
			c.logger.Warnw(ctx, "a session made for a moved connection could not be closed",
				"sessionID", session.ID, "pluginID", plugin, "errorClass", telemetryutil.ErrorClass(closeErr))
		}
		return nil, resourcev2.NewError("CONFLICT", "This connection now points at another cluster.")
	}
	c.sessionIndex[session.ID] = sessionIndex{
		pluginID:     plugin,
		connectionID: connectionID,
		local:        false,
		attached:     false,
		closing:      false,
		ended:        false,
		endedAt:      time.Time{},
		endedSeq:     0,
	}
	if at, closed := c.endedFirst[endedFirst{pluginID: plugin, sessionID: session.ID}]; closed {
		// The session ended, and its CLOSE was dispatched, before the plugin's answer to this create was read: it is recorded
		// ended, as that CLOSE would have left it had it come after. Only this plugin's CLOSE of the id counts.
		delete(c.endedFirst, endedFirst{pluginID: plugin, sessionID: session.ID})
		c.recordCloseLocked(session.ID, at)
	}
	c.mu.Unlock()
	trace.SpanFromContext(ctx).SetAttributes(attribute.String("session_id", session.ID))
	c.logger.Infow(ctx, "exec session created", "sessionID", session.ID, "pluginID", plugin, "connectionID", connectionID)

	return session, nil
}

// hasSession says the id is not free: the host holds a record for it (a terminal of this host, a session of a plugin, or one that
// ended with nobody attached and waits for its first attach), or a channel terminal holds it.
func (c *controller) hasSession(sessionID string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.idHeldLocked(sessionID)
}

// idHeldLocked is the one predicate of every lane that makes a session or a terminal with an id the page chose, taken under mu:
// the index of the events lane has a record of the id, or a channel terminal holds it. Of two creates of one id there is one
// winner, whatever lanes they come from, because each decides here, under the same lock, from the same places.
func (c *controller) idHeldLocked(id string) bool {
	if _, found := c.sessionIndex[id]; found || c.resourceShells[id] != nil {
		return true
	}
	return c.channelHoldsLocked(id)
}

// channelHoldsLocked says a channel terminal holds the id: its shell is being started, or the manager has it. A channel terminal
// has no record in the index, which is how no call that names a terminal by its id can reach it.
func (c *controller) channelHoldsLocked(id string) bool {
	return c.channelMaking[id] || (c.terminalManager != nil && c.terminalManager.HoldsID(id))
}

// heldByAnother says a frame from plugin names a session id that another session holds: the host recorded it for a terminal of
// this host (its record has no plugin) or for a session of another plugin, or a channel terminal holds it (it has no record: the
// caller asks channelHoldsLocked, under the lock it read the record under). A plugin speaks for the sessions it made. A frame
// whose id nobody holds is nobody's yet and is delivered: output and the end of a session can come before the host has recorded it.
func heldByAnother(record sessionIndex, recorded bool, pluginID string, channelHeld bool) bool {
	return channelHeld || (recorded && record.pluginID != pluginID)
}

// closeRefusedSession ends the session a plugin made with an id the host holds for another session. It is closed with
// the plugin that made it and never through CloseSession, which would find the record of the other session. heldBy is
// the plugin the record names (none, for a terminal of this host). A plugin that answers an id it already holds a
// session for has one session under that id, the recorded one (the SDK refuses a duplicate; a plugin that is not built
// on it may not), and closing by the id would end that one: it is left alone.
func (c *controller) closeRefusedSession(
	ctx context.Context,
	pctx *sdktypes.PluginContext,
	client Provider,
	plugin string,
	heldBy string,
	sessionID string,
) {
	if heldBy == plugin {
		c.logger.Errorw(ctx, "plugin answered the id of a session it already holds", "sessionID", sessionID, "pluginID", plugin)
		return
	}
	c.logger.Warnw(ctx, "closing a session whose id the host holds for another session", "sessionID", sessionID, "pluginID", plugin)
	if err := client.CloseSession(pctx, sessionID); err != nil {
		c.logger.Warnw(ctx, "could not close a session whose id is in use",
			"sessionID", sessionID, "pluginID", plugin, "errorClass", telemetryutil.ErrorClass(err))
	}
}

// closeTerminal closes a local terminal. A close that gave up waiting for the session (a sink that holds its last
// output) is logged here and answered to the caller as it is, typed: the session is ending and its CLOSE may
// still come, so the host keeps its record of it until the CLOSE does.
func (c *controller) closeTerminal(ctx context.Context, sessionID string) error {
	err := c.terminalManager.CloseSession(sessionID)
	if errors.Is(err, terminal.ErrCloseTimeout) {
		c.logger.Warnw(ctx, "a terminal was still ending when its close stopped waiting", "sessionID", sessionID)
	}
	return err
}

func (c *controller) ListSessions() (_ []*exec.Session, err error) {
	ctx, end := telemetryutil.StartOp(context.Background(), tracer, "exec.ListSessions")
	defer end(&err)

	c.logger.Debugw(ctx, "ListSessions")
	pctx := c.getUnconnectedCtx(ctx, "")

	c.mu.RLock()
	clients := make([]Provider, 0, len(c.clients))
	for _, client := range c.clients {
		clients = append(clients, client)
	}
	c.mu.RUnlock()

	sessions := make([]*exec.Session, 0)
	for _, client := range clients {
		clientSessions, listErr := client.ListSessions(pctx)
		if listErr != nil {
			return nil, listErr
		}
		for _, session := range clientSessions {
			if session != nil && !isResourceProcessID(session.ID) {
				sessions = append(sessions, session)
			}
		}
	}

	// add the local terminal sessions
	sessions = append(sessions, c.terminalManager.ListSessions()...)

	return sessions, nil
}

func (c *controller) CountSessions(pluginID, connectionID string) int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	// Naming neither counts all that run, the local shells included.
	all := pluginID == "" && connectionID == ""
	count := 0
	for id, session := range c.sessionIndex {
		of := all || session.pluginID == pluginID && session.connectionID == connectionID && !session.local
		if of && !session.ended && !isResourceProcessID(id) {
			count++
		}
	}
	// The shells of resources are processes of the connection too: each lives from when its attachment is published until its lifetime ends.
	for _, shell := range c.resourceShells {
		if (all || shell.plugin == pluginID && shell.route.Connection == connectionID) && !shell.created.IsZero() && shell.lifetime.Err() == nil {
			count++
		}
	}
	return count
}

// SetMovedConnections keeps the word of the resource controller on which connections moved.
func (c *controller) SetMovedConnections(moved func(pluginID, connectionID string) string) {
	c.moved = moved
}

func (c *controller) closesOf(pluginID, connectionID string) uint64 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.closes[[2]string{pluginID, connectionID}]
}

// CloseSessionsOf closes the sessions of a connection, as the connection that now reaches another system takes its with it: its terminals,
// its resource shells, and any that is being made. A close that fails is logged and keeps its session.
func (c *controller) CloseSessionsOf(pluginID, connectionID string) {
	var ids []string
	var shells []*resourceShell
	// Asked without the lock: the resource controller answers under its own.
	words := ""
	if c.moved != nil {
		words = c.moved(pluginID, connectionID)
	}
	if words == "" {
		words = shellMovedWords
	}
	c.mu.Lock()
	if c.closes == nil {
		c.closes = map[[2]string]uint64{}
	}
	c.closes[[2]string{pluginID, connectionID}]++
	for id, session := range c.sessionIndex {
		if session.pluginID == pluginID && session.connectionID == connectionID && !session.local && !session.ended && !isResourceProcessID(id) {
			ids = append(ids, id)
		}
	}
	for _, s := range c.resourceShells {
		if s.plugin != pluginID || s.route.Connection != connectionID {
			continue
		}
		// The cause stays with the shell: the person may have answered the move by the time its window reads the last frame.
		s.moved = words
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
	for _, id := range ids {
		if err := c.CloseSession(id); err != nil {
			c.logger.Warnw(context.Background(), "a session of a moved connection could not be closed",
				"sessionID", id, "pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
		}
	}
}

// lookupSession reads sessionIndex and clients/inChans in a single RLock.
// Returns the index, client (may be nil for WriteSession callers), and whether
// the session was found at all. Callers must check local separately.
func (c *controller) lookupSession(sessionID string) (sessionIndex, Provider, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	idx, ok := c.sessionIndex[sessionID]
	if !ok || idx.ended {
		var zero sessionIndex
		return zero, nil, false
	}
	client := c.clients[idx.pluginID]
	return idx, client, true
}

func (c *controller) GetSession(
	sessionID string,
) (_ *exec.Session, err error) {
	ctx, end := telemetryutil.StartOp(context.Background(), tracer, "exec.GetSession", attribute.String("session_id", sessionID))
	defer end(&err)

	c.logger.Debugw(ctx, "GetSession")
	index, client, ok := c.lookupSession(sessionID)
	if !ok {
		return nil, apperror.SessionNotFound(sessionID)
	}
	trace.SpanFromContext(ctx).SetAttributes(attribute.String("plugin_id", index.pluginID), telemetryutil.ConnectionID(index.connectionID))
	if index.local {
		return c.terminalManager.GetSession(sessionID)
	}
	if client == nil {
		return nil, apperror.PluginNotFound(index.pluginID)
	}
	return client.GetSession(
		c.getConnectedCtx(invocation.HostContext(ctx), index.pluginID, index.connectionID),
		sessionID,
	)
}

func (c *controller) AttachSession(sessionID string) (_ *exec.Session, _ []byte, err error) {
	ctx, end := telemetryutil.StartOp(context.Background(), tracer, "exec.AttachSession", attribute.String("session_id", sessionID))
	defer end(&err)

	c.logger.Debugw(ctx, "AttachSession")
	index, client, ok := c.lookupSessionOrEnded(sessionID)
	if !ok {
		return nil, nil, apperror.SessionNotFound(sessionID)
	}
	trace.SpanFromContext(ctx).SetAttributes(attribute.String("plugin_id", index.pluginID),
		telemetryutil.ConnectionID(index.connectionID))
	if index.local {
		return c.terminalManager.AttachSession(sessionID)
	}
	if client == nil {
		return nil, nil, apperror.PluginNotFound(index.pluginID)
	}
	session, output, err := client.AttachSession(
		c.getConnectedCtx(invocation.HostContext(ctx), index.pluginID, index.connectionID),
		sessionID,
	)
	c.attachAnswered(sessionID, err)
	if index.ended && sessionGone(err) {
		// What the host said when it forgot the session at its CLOSE. The plugin's own words (an SDK that kept nothing, an
		// output that expired there before it did here) are its business.
		return nil, nil, apperror.SessionNotFound(sessionID)
	}
	return session, output, err
}

func (c *controller) DetachSession(sessionID string) (_ *exec.Session, err error) {
	ctx, end := telemetryutil.StartOp(context.Background(), tracer, "exec.DetachSession", attribute.String("session_id", sessionID))
	defer end(&err)

	c.logger.Debugw(ctx, "DetachSession")
	index, client, ok := c.lookupSessionOrEnded(sessionID)
	if !ok {
		return nil, apperror.SessionNotFound(sessionID)
	}
	trace.SpanFromContext(ctx).SetAttributes(attribute.String("plugin_id", index.pluginID), telemetryutil.ConnectionID(index.connectionID))
	if index.local {
		return c.terminalManager.DetachSession(sessionID)
	}
	if index.ended {
		// A window that never attached has nothing to detach from, as after the CLOSE of any session; it is also done with
		// the output the plugin kept for it.
		c.forgetSession(sessionID)
		return nil, apperror.SessionNotFound(sessionID)
	}
	if client == nil {
		return nil, apperror.PluginNotFound(index.pluginID)
	}
	c.detachStarted(sessionID)
	session, err := client.DetachSession(
		c.getConnectedCtx(invocation.HostContext(ctx), index.pluginID, index.connectionID),
		sessionID,
	)
	if sessionGone(err) {
		c.forgetSession(sessionID)
	}
	return session, err
}

func (c *controller) WriteSession(
	sessionID string,
	data []byte,
) (err error) {
	ctx, end := telemetryutil.StartOp(context.Background(), tracer, "exec.WriteSession", attribute.String("session_id", sessionID))
	defer end(&err)

	c.mu.RLock()
	index, ok := c.sessionIndex[sessionID]
	ok = ok && !index.ended
	var inchan chan exec.StreamInput
	if ok && !index.local {
		inchan = c.inChans[index.pluginID]
	}
	c.mu.RUnlock()
	if !ok {
		return apperror.SessionNotFound(sessionID)
	}
	trace.SpanFromContext(ctx).SetAttributes(attribute.String("plugin_id", index.pluginID), telemetryutil.ConnectionID(index.connectionID))
	if index.local {
		return c.terminalManager.Write(sessionID, 0, data)
	}
	if inchan == nil {
		return apperror.SessionNotFound(sessionID)
	}
	c.logger.Debugw(ctx, "Writing to session")
	return c.safeSend(inchan, exec.StreamInput{
		SessionID: sessionID,
		Data:      data,
	})
}

func (c *controller) CloseSession(
	sessionID string,
) (err error) {
	ctx, end := telemetryutil.StartOp(context.Background(), tracer, "exec.CloseSession", attribute.String("session_id", sessionID))
	defer end(&err)

	index, client, ok := c.lookupSessionOrEnded(sessionID)
	if !ok {
		// The end that a terminal leaves when it ended by itself while no page was attached is not in the index (its
		// CLOSE took the id out) and the terminal manager keeps it: closing it dismisses it. An id that is neither is
		// not found.
		if c.terminalManager != nil {
			return c.closeTerminal(ctx, sessionID)
		}
		return apperror.SessionNotFound(sessionID)
	}
	trace.SpanFromContext(ctx).SetAttributes(attribute.String("plugin_id", index.pluginID), telemetryutil.ConnectionID(index.connectionID))
	if index.local {
		return c.closeTerminal(ctx, sessionID)
	}
	if index.ended {
		// It ended by itself and no window attached: there is nothing to close. The output the plugin kept is for an attach
		// that nobody will make now, and goes with the plugin's own limits.
		c.forgetSession(sessionID)
		return nil
	}
	if client == nil {
		return apperror.PluginNotFound(index.pluginID)
	}
	c.closeStarted(sessionID)
	err = client.CloseSession(
		c.getConnectedCtx(invocation.HostContext(ctx), index.pluginID, index.connectionID),
		sessionID,
	)
	if err == nil || sessionGone(err) {
		// A session that ended by itself in the instant before the host heard of it is closed: plugin-sdk v0.22.1 answers
		// not-found to a close that comes then. That is what the caller asked for, and no failure.
		c.forgetSession(sessionID)
		return nil
	}
	return err
}

func (c *controller) ResizeSession(
	sessionID string,
	rows, cols uint16,
) (err error) {
	ctx, end := telemetryutil.StartOp(context.Background(), tracer, "exec.ResizeSession", attribute.String("session_id", sessionID))
	defer end(&err)

	index, client, ok := c.lookupSession(sessionID)
	if !ok {
		return apperror.SessionNotFound(sessionID)
	}
	trace.SpanFromContext(ctx).SetAttributes(attribute.String("plugin_id", index.pluginID), telemetryutil.ConnectionID(index.connectionID))
	if index.local {
		return c.terminalManager.Resize(sessionID, 0, int(rows), int(cols))
	}
	if client == nil {
		return apperror.PluginNotFound(index.pluginID)
	}
	return client.ResizeSession(
		c.getConnectedCtx(invocation.HostContext(ctx), index.pluginID, index.connectionID),
		sessionID,
		int32(cols),
		int32(rows),
	)
}
