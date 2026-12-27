package logsv2

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hostlogs "github.com/omniviewdev/omniview/backend/pkg/plugin/logs"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	internaltypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
)

const (
	// uiSessionCreateTimeout bounds the creation of a session a window asks for, as it does for contract v1.
	uiSessionCreateTimeout = 90 * time.Second
	// cleanupTimeout bounds the calls that undo a creation or close a session. They are not cancelled with the caller they serve: a window that went away still wants its session gone. It is longer than the 10 s the
	// SDK's manager waits for the goroutines of a session before its CloseSession returns, so that a close that was slow is not an error although it happened.
	cleanupTimeout = 15 * time.Second
	// contextSource names the capability in the plugin contexts the controller makes.
	contextSource = "log"
)

// Controller manages the log sessions of every plugin that serves log contract v2 (the capability log.v2).
//
// A session belongs to the window that made it. Every call on an existing session takes the plugin and the connection of its caller beside the session's ID, and refuses a session that is not that window's, or a call
// that no window made, with the error of a session that does not exist: knowing the ID of a session is not enough to touch it.
type Controller interface {
	internaltypes.Controller
	ServiceStartup(ctx context.Context, options application.ServiceOptions) error
	ServiceShutdown() error
	// SetReferenceAdmitter binds the admission of the headless read, which keeps the invocation identity of its caller.
	SetReferenceAdmitter(resource.ReferenceAdmitter)
	// SetUIReferenceAdmitter binds the admission of the references a window sends, to the realm the host issued the window.
	SetUIReferenceAdmitter(resource.ReferenceAdmitter)
	GetSupportedResources(pluginID string) []sdklogs.ResourceInfo
	CreateSession(ctx context.Context, pluginID, connectionID string, opts sdklogs.CreateSessionOptions) (*sdklogs.Session, error)
	UpdateSelection(
		ctx context.Context, pluginID, connectionID, sessionID string, selection sdklogs.SourceSelection, limit int32,
	) (sdklogs.SelectionResult, error)
	ListSources(ctx context.Context, pluginID, connectionID, sessionID string, req sdklogs.ListSourcesRequest) (*sdklogs.SourcePage, error)
	ListFacetValues(
		ctx context.Context, pluginID, connectionID, sessionID string, req sdklogs.FacetValuesRequest,
	) (*sdklogs.FacetValuePage, error)
	GetSession(ctx context.Context, pluginID, connectionID, sessionID string) (*sdklogs.Session, error)
	ListSessions(ctx context.Context, pluginID, connectionID string) ([]*sdklogs.Session, error)
	CloseSession(ctx context.Context, pluginID, connectionID, sessionID string) error
	// AckLines tells that the window has taken in the payloads of lines of a session up to seq. A session that is not the caller's is no error.
	AckLines(ctx context.Context, pluginID, connectionID, sessionID string, seq uint64)
	// RetireWindow closes the sessions of a window that is gone, as CloseSession closes one.
	RetireWindow(window invocation.WindowIdentity)
	// EndPage closes the sessions of a window whose page is over, and returns before the plugins have answered: the next page of the window waits for it.
	EndPage(window invocation.WindowIdentity)
	ReadResourceLogs(ctx context.Context, pluginID string, request HeadlessRequest) (*hostlogs.HeadlessResult, error)
}

type controller struct {
	logger      logging.Logger
	connections resource.ConnectionReader
	// clock and limits are fixed when the controller is made; a test gives it its own.
	clock  clock
	limits limits

	mu                  sync.RWMutex
	emitter             resource.EventEmitter
	ctx                 context.Context
	referenceAdmitter   resource.ReferenceAdmitter
	uiReferenceAdmitter resource.ReferenceAdmitter
	plugins             map[string]*pluginStream
	// sessions is the index of every session of every plugin, by ID.
	sessions map[string]*session
}

var _ Controller = (*controller)(nil)

// NewController returns the controller of log contract v2.
func NewController(logger logging.Logger, connections resource.ConnectionReader) Controller {
	return &controller{
		logger:              logger.Named("LogControllerV2"),
		connections:         connections,
		clock:               wallClock{},
		limits:              defaultLimits(),
		mu:                  sync.RWMutex{},
		emitter:             resource.NoopEmitter{},
		ctx:                 nil,
		referenceAdmitter:   nil,
		uiReferenceAdmitter: nil,
		plugins:             make(map[string]*pluginStream),
		sessions:            make(map[string]*session),
	}
}

func (c *controller) SetReferenceAdmitter(admit resource.ReferenceAdmitter) {
	c.mu.Lock()
	c.referenceAdmitter = admit
	c.mu.Unlock()
}

func (c *controller) SetUIReferenceAdmitter(admit resource.ReferenceAdmitter) {
	c.mu.Lock()
	c.uiReferenceAdmitter = admit
	c.mu.Unlock()
}

func (c *controller) uiAdmitter() resource.ReferenceAdmitter {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.uiReferenceAdmitter
}

// ServiceStartup gives the controller the application it emits to, and the context its streams live in.
func (c *controller) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	c.mu.Lock()
	c.emitter = resource.NewAppEmitter(application.Get())
	c.ctx = ctx
	c.mu.Unlock()
	return nil
}

// ServiceShutdown stops every plugin the controller holds, which ends every session.
func (c *controller) ServiceShutdown() error {
	c.mu.RLock()
	ids := make([]string, 0, len(c.plugins))
	for id := range c.plugins {
		ids = append(ids, id)
	}
	c.mu.RUnlock()
	for _, id := range ids {
		if err := c.OnPluginStop(id, config.PluginMeta{}); err != nil {
			c.logger.Warnw(context.Background(), "log provider stop failed during shutdown",
				"pluginID", id, "errorClass", telemetryutil.ErrorClass(err))
		}
	}
	return nil
}

// emit sends one event to the window.
func (c *controller) emit(topic, payload string) {
	c.mu.RLock()
	emitter := c.emitter
	c.mu.RUnlock()
	emitter.Emit(topic, payload)
}

func (c *controller) baseContext() context.Context {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.ctx == nil {
		return context.Background()
	}
	return c.ctx
}

// ================================ Controller lifecycle ================================ //

func (c *controller) OnPluginInit(pluginID string, _ config.PluginMeta) {
	ctx, end := startOp(context.Background(), "logs.v2.OnPluginInit", attribute.String("plugin_id", pluginID))
	var err error
	defer end(&err)
	c.logger.Debug(ctx, "OnPluginInit", logging.Any("pluginID", pluginID))
}

// dispenseProvider takes the provider of contract v2 out of the backend.
func dispenseProvider(backend internaltypes.PluginBackend) (sdklogs.Provider, error) {
	raw, err := backend.Dispense(sdklogs.PluginID)
	if err != nil {
		return nil, err
	}
	provider, ok := raw.(sdklogs.Provider)
	if !ok {
		return nil, apperror.New(
			apperror.TypePluginLoadFailed, http.StatusInternalServerError,
			"Plugin type mismatch",
			fmt.Sprintf("Expected a log provider of contract v2, got %T", raw),
		)
	}
	return provider, nil
}

// OnPluginStart takes the plugin's provider, learns what it supports and opens its one stream. A plugin that is started again is retired first.
func (c *controller) OnPluginStart(pluginID string, meta config.PluginMeta, backend internaltypes.PluginBackend) error {
	ctx, span := startSpan(context.Background(), "logs.v2.OnPluginStart")
	defer span.End()
	span.SetAttributes(attribute.String("plugin_id", pluginID))
	logger := c.logger.With(logging.Any("pluginID", pluginID))
	logger.Debugw(ctx, "OnPluginStart")

	provider, err := dispenseProvider(backend)
	if err != nil {
		telemetryutil.RecordError(span, err)
		logger.Errorw(ctx, "error", "errorClass", telemetryutil.ErrorClass(err))
		return err
	}
	// The call is made before the controller's lock is taken, and before the previous generation is retired.
	resources, err := provider.GetSupportedResources(sdktypes.NewPluginContext(ctx, contextSource, nil, nil, nil))
	if err != nil {
		telemetryutil.RecordError(span, err)
		logger.Errorw(ctx, "log provider could not say what it supports", "errorClass", telemetryutil.ErrorClass(err))
		return c.startFailed(pluginID, meta, backend, err)
	}
	// Retire the previous generation before publishing its replacement: a plugin has one stream, and its sessions do not outlive it.
	if stopErr := c.OnPluginStop(pluginID, config.PluginMeta{}); stopErr != nil {
		logger.Warnw(ctx, "failed to stop previous log provider before restart", "errorClass", telemetryutil.ErrorClass(stopErr))
	}

	streamCtx, cancel := context.WithCancel(trace.ContextWithSpan(c.baseContext(), span))
	in := make(chan sdklogs.StreamInput)
	out, err := provider.Stream(streamCtx, in)
	if err != nil {
		cancel()
		telemetryutil.RecordError(span, err)
		logger.Errorw(ctx, "error opening log stream", "errorClass", telemetryutil.ErrorClass(err))
		return c.startFailed(pluginID, meta, backend, err)
	}
	stream := &pluginStream{
		id: pluginID, provider: provider, resources: resources, cancel: cancel, in: in, done: make(chan struct{}), down: false,
		retry: nil, release: sync.Once{},
	}
	c.mu.Lock()
	c.plugins[pluginID] = stream
	c.mu.Unlock()
	go c.readStream(streamCtx, stream, out)
	return nil
}

// startFailed is the answer to a start of contract v2 that failed after the plugin's provider was found. A plugin that serves contract v1 as well keeps its start: it runs as a plugin of contract v1, without this
// controller, and whatever generation of v2 it had is retired. A plugin that serves only v2 has nothing to run as, and its start fails.
func (c *controller) startFailed(pluginID string, meta config.PluginMeta, backend internaltypes.PluginBackend, err error) error {
	if !servesV1(meta, backend) {
		return err
	}
	c.retirePlugin(pluginID)
	return nil
}

// servesV1 says whether contract v1 of the logs runs beside contract v2: the host starts a capability only when the
// manifest declares it and the process reports it, so v1 is a fallback only for a plugin that does both. A plugin
// that reports `log` and does not declare it has no v1 running.
func servesV1(meta config.PluginMeta, backend internaltypes.PluginBackend) bool {
	if !slices.Contains(meta.Capabilities, capability.Log.String()) {
		return false
	}
	detector, ok := backend.(internaltypes.CapabilityDetector)
	if !ok {
		return false
	}
	capabilities, err := detector.DetectCapabilities()
	return err == nil && slices.Contains(capabilities, capability.Log.String())
}

// OnPluginStop retires the plugin: its stream ends and its sessions leave the index.
func (c *controller) OnPluginStop(pluginID string, _ config.PluginMeta) error {
	ctx, end := startOp(context.Background(), "logs.v2.OnPluginStop", attribute.String("plugin_id", pluginID))
	var err error
	defer end(&err)
	c.logger.Debug(ctx, "OnPluginStop", logging.Any("pluginID", pluginID))
	c.retirePlugin(pluginID)
	return nil
}

func (c *controller) OnPluginShutdown(pluginID string, meta config.PluginMeta) error {
	return c.OnPluginStop(pluginID, meta)
}

func (c *controller) OnPluginDestroy(pluginID string, _ config.PluginMeta) error {
	ctx, end := startOp(context.Background(), "logs.v2.OnPluginDestroy", attribute.String("plugin_id", pluginID))
	var err error
	defer end(&err)
	c.logger.Debug(ctx, "OnPluginDestroy", logging.Any("pluginID", pluginID))
	return nil
}

// takeSessionsLocked takes the sessions of a plugin out of the index and returns them.
func (c *controller) takeSessionsLocked(pluginID string) []*session {
	var taken []*session
	for id, s := range c.sessions {
		if s.pluginID == pluginID {
			taken = append(taken, s)
			delete(c.sessions, id)
		}
	}
	return taken
}

// retirePlugin takes the plugin and its sessions out of the controller, tells the window its sessions ended, and ends the plugin's stream. The window is told before the stream is waited for, and what is sent to it is
// not waited for at all.
func (c *controller) retirePlugin(pluginID string) {
	c.mu.Lock()
	stream := c.plugins[pluginID]
	delete(c.plugins, pluginID)
	retired := c.takeSessionsLocked(pluginID)
	// A stream that is down is not opened again for a plugin that is gone.
	if stream != nil && stream.retry != nil {
		stream.retry.Stop()
	}
	c.mu.Unlock()
	for _, s := range retired {
		s.sink.end(sdklogs.EndPluginStopped, messagePluginStopped)
	}
	if stream != nil {
		stream.stop()
	}
}

func (c *controller) ListPlugins() ([]string, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	plugins := make([]string, 0, len(c.plugins))
	for id, stream := range c.plugins {
		if !stream.down {
			plugins = append(plugins, id)
		}
	}
	slices.Sort(plugins)
	return plugins, nil
}

func (c *controller) HasPlugin(pluginID string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	stream, ok := c.plugins[pluginID]
	return ok && !stream.down
}

// GetSupportedResources is what the plugin said it supports when it started.
func (c *controller) GetSupportedResources(pluginID string) []sdklogs.ResourceInfo {
	c.mu.RLock()
	defer c.mu.RUnlock()
	stream, ok := c.plugins[pluginID]
	if !ok {
		return nil
	}
	return slices.Clone(stream.resources)
}

// ================================ Context helpers ================================ //

// connectedContext is the plugin context of the creation of a session: the connection it runs on, as the host knows it.
func (c *controller) connectedContext(ctx context.Context, pluginID, connectionID string) (*sdktypes.PluginContext, error) {
	connection, err := c.connections.GetConnection(ctx, pluginID, connectionID)
	if err != nil {
		c.logger.Errorw(ctx, "error getting connection", "errorClass", telemetryutil.ErrorClass(err))
		return nil, err
	}
	return sdktypes.NewPluginContextWithConnection(ctx, contextSource, nil, nil, &connection), nil
}

// sessionContext is the plugin context of a call on a session that exists: the plugin knows the connection from the session, so the context names it and carries nothing else. The request ID, when the caller
// has one, is correlation data and never an authority.
func sessionContext(ctx context.Context, connectionID string) *sdktypes.PluginContext {
	pc := sdktypes.NewPluginContextWithConnection(ctx, contextSource, nil, nil, &sdktypes.Connection{ID: connectionID})
	if request, ok := invocation.FromContext(ctx); ok {
		pc.RequestID = request.ID()
	}
	return pc
}

// ================================ Sessions ================================ //

// CreateSession opens a session of a plugin on a connection, for a window. The session is in the index before the plugin is called, because the frames of a session can reach the host on the stream before
// the reply to its creation does.
func (c *controller) CreateSession(
	ctx context.Context, pluginID, connectionID string, opts sdklogs.CreateSessionOptions,
) (*sdklogs.Session, error) {
	ctx, cancel := context.WithTimeout(ctx, uiSessionCreateTimeout)
	defer cancel()
	return c.createSession(ctx, pluginID, connectionID, opts)
}

//nolint:nonamedreturns // The deferred span records the returned error.
func (c *controller) createSession(
	ctx context.Context, pluginID, connectionID string, opts sdklogs.CreateSessionOptions,
) (_ *sdklogs.Session, err error) {
	ctx, end := startOp(ctx, "logs.v2.CreateSession",
		attribute.String("plugin_id", pluginID),
		telemetryutil.ConnectionID(connectionID),
	)
	defer end(&err)
	started := time.Now()

	// A session belongs to the window that makes it: without one it would belong to no one, and outlive everything.
	window, windowed := windowOf(ctx)
	if !windowed {
		return nil, noWindowError()
	}
	// What the SDK would refuse never reaches the index or the plugin.
	if err = opts.Validate(); err != nil {
		return nil, err
	}
	ctx, err = c.admitOrigins(ctx, pluginID, connectionID, opts.Origins)
	if err != nil {
		return nil, err
	}
	stream, err := c.openStream(pluginID)
	if err != nil {
		return nil, err
	}
	// The window may choose the ID to subscribe to the session before the call is made. It is correlation and never an authority.
	if opts.SessionID, err = sessionIDFor(opts.SessionID); err != nil {
		return nil, err
	}
	trace.SpanFromContext(ctx).SetAttributes(attribute.String("session_id", opts.SessionID))
	// A window never asks for replay markers: the lane asks for them for every session it makes.
	opts.Options.ReplayMarkers = true

	s := &session{
		id: opts.SessionID, pluginID: pluginID, connectionID: connectionID, window: window, headless: false,
		sink: newWindowSink(c, pluginID, opts.SessionID),
	}
	if err = c.reserve(s, stream); err != nil {
		return nil, err
	}
	pctx, err := c.connectedContext(ctx, pluginID, connectionID)
	if err != nil {
		c.release(s)
		return nil, err
	}
	reply, err := stream.provider.CreateSession(pctx, opts)
	if err == nil {
		err = ctx.Err()
	}
	if err == nil && (reply == nil || reply.ID != opts.SessionID) {
		err = resourcev2.NewError("PROVIDER_ERROR", "Log provider returned an invalid session.")
	}
	// A close, a stop of the plugin or a break of its stream may have come while the plugin made the session: none of them reaches a session that the plugin has not registered yet, so the reply is no success
	// when the host let go of the session meanwhile, and the plugin is asked to close what it made.
	if err == nil && !c.holds(s) {
		err = apperror.SessionNotFound(opts.SessionID)
	}
	if err != nil {
		c.abandon(ctx, stream.provider, s)
		c.logger.Errorw(ctx, "log session create failed", "pluginID", pluginID, "connection_id", connectionID,
			"sessionID", opts.SessionID, "errorClass", telemetryutil.ErrorClass(err))
		return nil, err
	}
	c.logger.Infow(ctx, "log session created", "pluginID", pluginID, "connectionID", connectionID,
		"sessionID", opts.SessionID, "durationMs", time.Since(started).Milliseconds())
	return reply, nil
}

// admitOrigins admits the reference of every origin that has one, as the window's own entry point does for contract v1: the route must be the selected connection, and the admission is the realm's. The context it
// returns is the last admission's.
func (c *controller) admitOrigins(
	ctx context.Context, pluginID, connectionID string, origins []sdklogs.SourceOrigin,
) (context.Context, error) {
	admit := c.uiAdmitter()
	for i := range origins {
		origin := &origins[i]
		if origin.Reference == nil {
			continue
		}
		if admit == nil {
			return ctx, resourcev2.NewError("UNSUPPORTED", "Resource reference admission is unavailable.")
		}
		if origin.Route == nil || origin.Route.Connection != connectionID {
			return ctx, resourcev2.NewError("INVALID_REQUEST", "Resource route does not match the selected connection.")
		}
	}
	for i := range origins {
		origin := &origins[i]
		if origin.Reference == nil {
			continue
		}
		admitted, err := admit(ctx, "logs.CreateSession", pluginID, *origin.Route, *origin.Reference)
		if err != nil {
			c.logger.Warnw(ctx, "log session reference admission rejected", "pluginID", pluginID,
				"connection_id", connectionID, "errorClass", telemetryutil.ErrorClass(err))
			return ctx, err
		}
		ctx = admitted
	}
	return ctx, nil
}

// windowOf is the window a call is made for: the one the binding put in its context. A call that no window made has none.
func windowOf(ctx context.Context) (invocation.WindowIdentity, bool) {
	window, ok := ctx.Value(application.WindowKey).(application.Window)
	if !ok || window == nil {
		return invocation.WindowIdentity{}, false
	}
	return invocation.IdentityOf(window), true
}

func noWindowError() error {
	return resourcev2.NewError("FORBIDDEN", "Log sessions require an authenticated frontend window.")
}

// sessionIDFor is the ID of a session: the one the window chose, which must be a UUID, or a new one.
func sessionIDFor(requested string) (string, error) {
	if requested == "" {
		return uuid.NewString(), nil
	}
	if _, err := uuid.Parse(requested); err != nil {
		return "", resourcev2.NewError("INVALID_REQUEST", "Log session ID must be a UUID.")
	}
	return requested, nil
}

// reserve puts a session in the index, or refuses it: an ID that is in use, or a plugin whose stream is not the one the caller found. A plugin that stopped, started again or lost its stream since then would never
// carry a line of the session.
func (c *controller) reserve(s *session, stream *pluginStream) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.plugins[s.pluginID] != stream || stream.down {
		s.sink.discard()
		return streamClosedError()
	}
	if _, taken := c.sessions[s.id]; taken {
		s.sink.discard()
		return resourcev2.NewError("INVALID_REQUEST", "Log session ID is already in use.")
	}
	c.sessions[s.id] = s
	return nil
}

// holds says whether the index holds the session still: a close, a stop of its plugin and a break of its stream take it out.
func (c *controller) holds(s *session) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.sessions[s.id] == s
}

func streamClosedError() error {
	return resourcev2.NewError("CONNECTION_ERROR", "Log stream of the plugin is closed.")
}

// release takes a session out of the index and stops its sink. A session that was replaced by another of the same ID is not the one released.
func (c *controller) release(s *session) {
	c.mu.Lock()
	if c.sessions[s.id] == s {
		delete(c.sessions, s.id)
	}
	c.mu.Unlock()
	s.sink.discard()
}

// abandon undoes a creation that failed: the reply may have been lost after the plugin made the session, so the plugin is asked to close it, and the session leaves the index.
func (c *controller) abandon(ctx context.Context, provider sdklogs.Provider, s *session) {
	if err := closeAtPlugin(ctx, provider, s); err != nil {
		c.logger.Errorw(ctx, "log session cleanup failed", "sessionID", s.id, "errorClass", telemetryutil.ErrorClass(err))
	}
	c.release(s)
}

// closeAtPlugin asks the plugin to close a session that the host has let go of, or is about to. The call is bounded and is not cancelled with the caller it serves, and a plugin that does not know the session has
// nothing to close.
func closeAtPlugin(ctx context.Context, provider sdklogs.Provider, s *session) error {
	closeCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer stop()
	if err := provider.CloseSession(sessionContext(closeCtx, s.connectionID), s.id); err != nil && resourcev2.ErrorCode(err) != classNotFound {
		return err
	}
	return nil
}

// stream is the plugin a call goes to.
func (c *controller) stream(pluginID string) (*pluginStream, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	stream, ok := c.plugins[pluginID]
	if !ok {
		return nil, apperror.PluginNotFound(pluginID)
	}
	return stream, nil
}

// openStream is the plugin a session is created on: one whose stream is open, since a session of a plugin that cannot send a line would never show one.
func (c *controller) openStream(pluginID string) (*pluginStream, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	stream, ok := c.plugins[pluginID]
	if !ok {
		return nil, apperror.PluginNotFound(pluginID)
	}
	if stream.down {
		return nil, streamClosedError()
	}
	return stream, nil
}

// owned is the session of a caller and the plugin that runs it. A window owns the sessions it made, on the plugin and the connection it made them for; a session of any other window, a headless one, and any call that
// no window made, are refused with the error of a session that does not exist, so that the answer says nothing about who has what.
func (c *controller) owned(ctx context.Context, pluginID, connectionID, sessionID string) (*session, *pluginStream, error) {
	window, _ := windowOf(ctx)
	c.mu.RLock()
	defer c.mu.RUnlock()
	s, ok := c.sessions[sessionID]
	if !ok || !s.belongsTo(window, pluginID, connectionID) {
		return nil, nil, apperror.SessionNotFound(sessionID)
	}
	stream, ok := c.plugins[pluginID]
	if !ok {
		return nil, nil, apperror.PluginNotFound(pluginID)
	}
	return s, stream, nil
}

// AckLines is the window telling that it has taken in the payloads of lines of a session up to seq, which the host counts against what it sends for a window that does not acknowledge. A window does it a few times a
// second, so it makes no span, and a session that is not the caller's, or is not held any more, is no error: an acknowledgement can reach the host after the session was closed.
func (c *controller) AckLines(ctx context.Context, pluginID, connectionID, sessionID string, seq uint64) {
	window, _ := windowOf(ctx)
	c.mu.RLock()
	s := c.sessions[sessionID]
	c.mu.RUnlock()
	if s == nil || !s.belongsTo(window, pluginID, connectionID) {
		return
	}
	if sink, ok := s.sink.(*windowSink); ok {
		sink.ack(seq)
	}
}

// UpdateSelection replaces the selection of a session, and its limit unless it is zero.
//
//nolint:nonamedreturns // The deferred span records the returned error.
func (c *controller) UpdateSelection(
	ctx context.Context, pluginID, connectionID, sessionID string, selection sdklogs.SourceSelection, limit int32,
) (_ sdklogs.SelectionResult, err error) {
	ctx, end := startOp(ctx, "logs.v2.UpdateSelection", attribute.String("session_id", sessionID))
	defer end(&err)
	_, stream, err := c.owned(ctx, pluginID, connectionID, sessionID)
	if err != nil {
		return sdklogs.SelectionResult{}, err
	}
	return stream.provider.UpdateSelection(sessionContext(ctx, connectionID), sessionID, selection, limit)
}

// ListSources pages the catalog of a session.
//
//nolint:nonamedreturns // The deferred span records the returned error.
func (c *controller) ListSources(
	ctx context.Context, pluginID, connectionID, sessionID string, req sdklogs.ListSourcesRequest,
) (_ *sdklogs.SourcePage, err error) {
	ctx, end := startOp(ctx, "logs.v2.ListSources", attribute.String("session_id", sessionID))
	defer end(&err)
	_, stream, err := c.owned(ctx, pluginID, connectionID, sessionID)
	if err != nil {
		return nil, err
	}
	return stream.provider.ListSources(sessionContext(ctx, connectionID), sessionID, req)
}

// ListFacetValues pages the values of one dimension of a session's catalog.
//
//nolint:nonamedreturns // The deferred span records the returned error.
func (c *controller) ListFacetValues(
	ctx context.Context, pluginID, connectionID, sessionID string, req sdklogs.FacetValuesRequest,
) (_ *sdklogs.FacetValuePage, err error) {
	ctx, end := startOp(ctx, "logs.v2.ListFacetValues", attribute.String("session_id", sessionID))
	defer end(&err)
	_, stream, err := c.owned(ctx, pluginID, connectionID, sessionID)
	if err != nil {
		return nil, err
	}
	return stream.provider.ListFacetValues(sessionContext(ctx, connectionID), sessionID, req)
}

// GetSession returns a snapshot of a session.
//
//nolint:nonamedreturns // The deferred span records the returned error.
func (c *controller) GetSession(ctx context.Context, pluginID, connectionID, sessionID string) (_ *sdklogs.Session, err error) {
	ctx, end := startOp(ctx, "logs.v2.GetSession", attribute.String("session_id", sessionID))
	defer end(&err)
	_, stream, err := c.owned(ctx, pluginID, connectionID, sessionID)
	if err != nil {
		return nil, err
	}
	return stream.provider.GetSession(sessionContext(ctx, connectionID), sessionID)
}

// ListSessions returns the snapshots of the sessions of the caller's window, plugin and connection, without their sources. The plugin lists every session it has, and the controller keeps the ones the caller owns.
//
//nolint:nonamedreturns // The deferred span records the returned error.
func (c *controller) ListSessions(ctx context.Context, pluginID, connectionID string) (_ []*sdklogs.Session, err error) {
	ctx, end := startOp(ctx, "logs.v2.ListSessions", attribute.String("plugin_id", pluginID))
	defer end(&err)
	stream, err := c.stream(pluginID)
	if err != nil {
		return nil, err
	}
	all, err := stream.provider.ListSessions(sessionContext(ctx, connectionID))
	if err != nil {
		return nil, err
	}
	window, _ := windowOf(ctx)
	c.mu.RLock()
	defer c.mu.RUnlock()
	sessions := make([]*sdklogs.Session, 0, len(all))
	for _, listed := range all {
		if s, ok := c.sessions[listed.ID]; ok && s.belongsTo(window, pluginID, connectionID) {
			sessions = append(sessions, listed)
		}
	}
	return sessions, nil
}

// CloseSession ends a session and forgets it. The host lets go of the session first, and then asks the plugin to close it: whatever the plugin sends for the session from then on, the ended event of its close included,
// is not the window's, which asked for the close and is told nothing of it. The index is cleared whatever the plugin answers: a plugin that errors, or no longer knows the session, leaves nothing for the host to
// hold. The plugin is asked to close the session even when the window that asked has gone.
//
//nolint:nonamedreturns // The deferred span records the returned error.
func (c *controller) CloseSession(ctx context.Context, pluginID, connectionID, sessionID string) (err error) {
	ctx, end := startOp(ctx, "logs.v2.CloseSession", attribute.String("session_id", sessionID))
	defer end(&err)
	s, stream, err := c.owned(ctx, pluginID, connectionID, sessionID)
	if err != nil {
		return err
	}
	c.release(s)
	if err = closeAtPlugin(ctx, stream.provider, s); err != nil {
		c.logger.Warnw(ctx, "log session close failed", "pluginID", pluginID, "sessionID", sessionID, "errorClass", telemetryutil.ErrorClass(err))
		return err
	}
	c.logger.Infow(ctx, "log session closed", "pluginID", pluginID, "sessionID", sessionID, "closeReason", "requested")
	return nil
}

// RetireWindow closes the sessions of a window that is gone. The host forgets them and asks the plugin to close each, as CloseSession does for one that the window closes itself; nobody is told, since the window
// the sessions were for is the one that went. A close that fails does not keep the others from being asked.
func (c *controller) RetireWindow(window invocation.WindowIdentity) {
	c.closeOf(window, "logs.v2.RetireWindow", "window-retired").Wait()
}

// EndPage closes the sessions of a window whose page is over while the window stays. No later page can take them over: the table of the sources of a session is sent once. The host has forgotten them, and
// sends nothing more of them, when EndPage returns; the plugins are asked to close them meanwhile.
func (c *controller) EndPage(window invocation.WindowIdentity) {
	c.closeOf(window, "logs.v2.EndPage", "page-ended")
}

// closeOf forgets the sessions of a window at once, and asks the plugin to close each: the group is done when every plugin has answered.
func (c *controller) closeOf(window invocation.WindowIdentity, operation, reason string) *sync.WaitGroup {
	ctx, end := startOp(c.baseContext(), operation)
	var err error
	defer end(&err)
	var closed []*session
	var providers []sdklogs.Provider
	c.mu.Lock()
	for id, s := range c.sessions {
		if s.headless || s.window != window {
			continue
		}
		delete(c.sessions, id)
		closed = append(closed, s)
		providers = append(providers, c.plugins[s.pluginID].provider)
	}
	c.mu.Unlock()
	closing := new(sync.WaitGroup)
	for i, s := range closed {
		s.sink.discard()
		closing.Add(1)
		go func() {
			defer closing.Done()
			if closeErr := closeAtPlugin(ctx, providers[i], s); closeErr != nil {
				c.logger.Warnw(ctx, "log session close failed", "pluginID", s.pluginID, "sessionID", s.id, "errorClass", telemetryutil.ErrorClass(closeErr))
				return
			}
			c.logger.Infow(ctx, "log session closed", "pluginID", s.pluginID, "sessionID", s.id, "closeReason", reason)
		}()
	}
	return closing
}
