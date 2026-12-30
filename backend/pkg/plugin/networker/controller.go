package networker

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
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
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	"github.com/omniviewdev/omniview/internal/telemetry"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/omniviewdev/plugin-sdk/pkg/v1/networker"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

var tracer = otel.Tracer("omniview.networker")

func finishNetworkerOp(span trace.Span, err *error) {
	if *err == nil {
		span.SetAttributes(attribute.String("outcome", "success"))
	} else {
		outcome := "failure"
		if telemetryutil.ErrorClass(*err) == "canceled" {
			outcome = "canceled"
		}
		span.SetAttributes(attribute.String("outcome", outcome))
		telemetryutil.RecordError(span, *err)
	}
}

// Wails event keys for port-forward session lifecycle.
const (
	PortForwardSessionCreated = "core/networker/portforward/created"
	PortForwardSessionClosed  = "core/networker/portforward/closed"
)

func init() {
	application.RegisterEvent[*networker.PortForwardSession](PortForwardSessionCreated)
	application.RegisterEvent[*networker.PortForwardSession](PortForwardSessionClosed)
}

type Controller interface {
	internaltypes.Controller

	// ServiceStartup initialises the controller during application startup.
	ServiceStartup(ctx context.Context, options application.ServiceOptions) error
	// ServiceShutdown cleans up resources during application shutdown.
	ServiceShutdown() error
	SetReferenceAdmitter(admit resource.ReferenceAdmitter, current func(admitted context.Context) error)
	// SetWriteGate gives the gate that every forward on a connection is asked of. Without one none is started.
	SetWriteGate(gate *writegate.Gate)
	// WriteGate is the gate that was given, or nil.
	WriteGate() *writegate.Gate

	// GetSupportedPortForwardTargets returns the supported targets for port forwarding
	GetSupportedPortForwardTargets(pluginID string) ([]string, error)

	// GetPortForwardSession returns a port forward session by ID
	GetPortForwardSession(sessionID string) (*networker.PortForwardSession, error)

	// ListPortForwardSessions returns a list of port forward sessions for a plugin
	ListPortForwardSessions(pluginID, connectionID string) ([]*networker.PortForwardSession, error)

	// ListAllPortForwardSessions returns all port forward sessions across all plugins
	ListAllPortForwardSessions() ([]*networker.PortForwardSession, error)
	// RunningPortForwardSessions is those of ListAllPortForwardSessions that run. CountSessions also counts those that are being made.
	RunningPortForwardSessions() ([]*networker.PortForwardSession, error)
	// CountSessions is how many port forwards run or are being made on a connection, with no connection named how many run on those of the plugin, and with
	// neither named how many run in all.
	CountSessions(pluginID, connectionID string) int

	// FindPortForwardSessions returns a list of port forward sessions for a plugin
	FindPortForwardSessions(
		pluginID, connectionID string,
		request networker.FindPortForwardSessionRequest,
	) ([]*networker.PortForwardSession, error)

	// StartResourcePortForwardingSession starts a port forwarding session
	StartResourcePortForwardingSession(
		ctx context.Context,
		pluginID, connectionID string,
		opts networker.PortForwardSessionOptions,
	) (*networker.PortForwardSession, error)

	// RestartPortForwardSession starts a forward that ended again. created is as for ClosePortForwardSession.
	RestartPortForwardSession(ctx context.Context, sessionID string, created int64) (*networker.PortForwardSession, error)

	// ClosePortForwardSession closes the port forward of the id that was created at created (Unix milliseconds; 0 is any of the id)
	ClosePortForwardSession(sessionID string, created int64) (*networker.PortForwardSession, error)

	// CloseSessionsOf closes every port forward of a connection, and says when one did not close.
	CloseSessionsOf(pluginID, connectionID string) error
	// SetEnds gives it refuses, which says why nothing that would end now can be opened on a connection, and changed, which is told when a port forward
	// opened or ended. Set before the first one.
	SetEnds(refuses func(pluginID, connectionID string) error, changed func())
}

// make it easy for us to lookup sessions by ID, without having to know
// the plugin or connection ID.
type sessionIndex struct {
	pluginID     string
	connectionID string
}

func NewController(
	logger logging.Logger,
	sp pkgsettings.Provider,
	resourceClient resource.ConnectionReader,
) Controller {
	return &controller{
		app:              nil,
		ctx:              nil,
		logger:           logger.Named("NetworkerController"),
		settingsProvider: sp,
		resourceClient:   resourceClient,
		mu:               sync.RWMutex{},
		clients:          nil,
		sessionIndex:     make(map[string]sessionIndex),
		stops:            make(map[string]chan struct{}),
		closes:           nil,
		held:             nil,
		watching:         nil,
		told:             nil,
		making:           nil,
		refuses:          nil,
		changed:          nil,
	}
}

var _ Controller = (*controller)(nil)

type controller struct {
	app               *application.App
	ctx               context.Context
	logger            logging.Logger
	settingsProvider  pkgsettings.Provider
	resourceClient    resource.ConnectionReader
	referenceAdmitter resource.ReferenceAdmitter
	gate              *writegate.Gate
	// referenceCurrent says whether what admitted a reference is still there.
	referenceCurrent func(admitted context.Context) error

	mu           sync.RWMutex
	clients      map[string]Provider
	sessionIndex map[string]sessionIndex
	stops        map[string]chan struct{}
	// closes counts CloseSessionsOf by connection, so that a forward that was being made meanwhile is not kept. mu guards it.
	closes map[sessionIndex]uint64
	// held is what the host keeps of each forward it started, and watching the plugins that are asked for theirs (ends.go). mu guards both.
	held     map[string]*held
	watching map[string]bool
	// told is a seam of the tests: what windows are told.
	told func(event string, session *networker.PortForwardSession)
	// making is the forwards that were asked for and are not made yet, one entry for each start.
	making map[*sessionIndex]struct{}
	// refuses and changed are SetEnds's.
	refuses func(pluginID, connectionID string) error
	changed func()
}

// SetReferenceAdmitter is configured by native composition before startup.
func (c *controller) SetReferenceAdmitter(admit resource.ReferenceAdmitter, current func(admitted context.Context) error) {
	c.referenceAdmitter, c.referenceCurrent = admit, current
}

// SetWriteGate is configured by native composition before startup.
func (c *controller) SetWriteGate(gate *writegate.Gate) { c.gate = gate }

func (c *controller) WriteGate() *writegate.Gate { return c.gate }

// ServiceStartup initialises the controller during application startup.
func (c *controller) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	c.app = application.Get()
	c.ctx = ctx
	return nil
}

// ServiceShutdown cleans up resources during application shutdown.
func (c *controller) ServiceShutdown() error {
	c.mu.RLock()
	plugins := make([]string, 0, len(c.clients))
	for id := range c.clients {
		plugins = append(plugins, id)
	}
	c.mu.RUnlock()
	for _, id := range plugins {
		if err := c.OnPluginStop(id, config.PluginMeta{}); err != nil {
			c.logger.Warnw(context.Background(), "port-forward provider stop failed during shutdown",
				"pluginID", id, "errorClass", telemetryutil.ErrorClass(err))
		}
	}
	return nil
}

// ====================================== Controller Implementation ====================================== //

func (c *controller) OnPluginInit(pluginID string, _ config.PluginMeta) {
	ctx, span := tracer.Start(context.Background(), "networker.OnPluginInit")
	defer span.End()
	span.SetAttributes(attribute.String("plugin_id", pluginID))
	logger := c.logger.With(logging.Any("pluginID", pluginID))
	logger.Debugw(ctx, "OnPluginInit")

	c.mu.Lock()
	if c.clients == nil {
		c.clients = make(map[string]Provider)
	}
	if c.stops == nil {
		c.stops = make(map[string]chan struct{})
	}
	c.mu.Unlock()
}

// dispenseProvider extracts the networker provider from the backend,
// wrapping it in the version-appropriate adapter.
func dispenseProvider(pluginID string, backend internaltypes.PluginBackend) (Provider, error) {
	raw, err := backend.Dispense("networker")
	if err != nil {
		return nil, err
	}

	version := backend.NegotiatedVersion()
	switch version {
	case 1:
		v1, ok := raw.(networker.Provider)
		if !ok {
			return nil, apperror.New(
				apperror.TypePluginLoadFailed, http.StatusInternalServerError,
				"Plugin type mismatch",
				fmt.Sprintf("Expected networker.Provider for v1, got %T", raw),
			)
		}
		return NewAdapterV1(v1), nil
	default:
		return nil, apperror.New(
			apperror.TypePluginLoadFailed, http.StatusInternalServerError,
			"Unsupported SDK protocol version",
			fmt.Sprintf("Plugin '%s' negotiated v%d for networker, engine supports v1", pluginID, version),
		)
	}
}

func (c *controller) OnPluginStart(pluginID string, _ config.PluginMeta, backend internaltypes.PluginBackend) error {
	ctx, span := tracer.Start(context.Background(), "networker.OnPluginStart")
	defer span.End()
	span.SetAttributes(attribute.String("plugin_id", pluginID))

	logger := c.logger.With(logging.Any("pluginID", pluginID))
	logger.Debugw(ctx, "OnPluginStart")

	provider, err := dispenseProvider(pluginID, backend)
	if err != nil {
		telemetryutil.RecordError(span, err)
		logger.Errorw(ctx, "error", "errorClass", telemetryutil.ErrorClass(err))
		return err
	}

	c.retire(pluginID)
	c.mu.Lock()
	c.clients[pluginID] = provider
	c.mu.Unlock()
	return nil
}

func (c *controller) OnPluginStop(pluginID string, _ config.PluginMeta) error {
	ctx, span := tracer.Start(context.Background(), "networker.OnPluginStop")
	defer span.End()
	span.SetAttributes(attribute.String("plugin_id", pluginID))

	logger := c.logger.With(logging.Any("pluginID", pluginID))
	logger.Debugw(ctx, "OnPluginStop")

	if provider := c.retire(pluginID); provider != nil {
		provider.StopAll()
	}
	return nil
}

func (c *controller) OnPluginShutdown(pluginID string, meta config.PluginMeta) error {
	return c.OnPluginStop(pluginID, meta)
}

func (c *controller) OnPluginDestroy(pluginID string, _ config.PluginMeta) error {
	ctx, span := tracer.Start(context.Background(), "networker.OnPluginDestroy")
	defer span.End()
	span.SetAttributes(attribute.String("plugin_id", pluginID))
	logger := c.logger.With(logging.Any("pluginID", pluginID))
	logger.Debugw(ctx, "OnPluginDestroy")

	// nil action
	return nil
}

func (c *controller) ListPlugins() ([]string, error) {
	_, span := tracer.Start(context.Background(), "networker.ListPlugins")
	defer span.End()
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
	_, span := tracer.Start(context.Background(), "networker.HasPlugin")
	defer span.End()
	span.SetAttributes(attribute.String("plugin_id", pluginID))
	c.mu.RLock()
	defer c.mu.RUnlock()
	_, ok := c.clients[pluginID]
	return ok
}

// ====================================== Port Forwarding Implementation ====================================== //

func (c *controller) getConnectedCtx(
	ctx context.Context,
	plugin string,
	connectionID string,
) *sdktypes.PluginContext {
	// get the connection from the right resource
	connection, err := c.resourceClient.GetConnection(ctx, plugin, connectionID)
	if err != nil {
		c.logger.Errorw(ctx, "getConnectedCtx: failed to get connection",
			"pluginID", plugin,
			"connection_id", connectionID,
			"errorClass", telemetryutil.ErrorClass(err),
		)
		return nil
	}

	c.logger.Debugw(ctx, "getConnectedCtx: resolved connection",
		"pluginID", plugin,
		"connectionID", connectionID,
	)

	return sdktypes.NewPluginContextWithConnection(
		ctx,
		"networker",
		nil,
		nil,
		&connection,
	)
}

//nolint:nonamedreturns // The deferred span records the returned error.
func (c *controller) GetSupportedPortForwardTargets(plugin string) (_ []string, resultErr error) {
	ctx, span := tracer.Start(context.Background(), "networker.GetSupportedPortForwardTargets")
	defer span.End()
	defer finishNetworkerOp(span, &resultErr)
	span.SetAttributes(attribute.String("plugin_id", plugin))

	c.mu.RLock()
	provider, ok := c.clients[plugin]
	c.mu.RUnlock()
	if !ok {
		err := apperror.PluginNotFound(plugin)
		telemetryutil.RecordError(span, err)
		return nil, err
	}
	return provider.GetSupportedPortForwardTargets(
		sdktypes.NewPluginContextWithConnection(
			ctx,
			"networker",
			nil,
			nil,
			nil,
		),
	)
}

//nolint:nonamedreturns // The deferred span records the returned error.
func (c *controller) GetPortForwardSession(
	sessionID string,
) (_ *networker.PortForwardSession, resultErr error) {
	ctx, span := tracer.Start(context.Background(), "networker.GetPortForwardSession")
	defer span.End()
	defer finishNetworkerOp(span, &resultErr)
	span.SetAttributes(attribute.String("session_id", sessionID))

	c.mu.RLock()
	index, ok := c.sessionIndex[sessionID]
	if !ok {
		c.mu.RUnlock()
		err := apperror.SessionNotFound(sessionID)
		telemetryutil.RecordError(span, err)
		return nil, err
	}
	if kept := c.held[sessionID]; kept != nil && kept.gone {
		session := kept.session
		c.mu.RUnlock()
		return &session, nil
	}
	provider, ok := c.clients[index.pluginID]
	c.mu.RUnlock()
	if !ok {
		err := apperror.PluginNotFound(index.pluginID)
		telemetryutil.RecordError(span, err)
		return nil, err
	}

	span.SetAttributes(
		attribute.String("plugin_id", index.pluginID),
		telemetryutil.ConnectionID(index.connectionID),
	)

	session, err := provider.GetPortForwardSession(
		c.getConnectedCtx(invocation.HostContext(ctx), index.pluginID, index.connectionID),
		sessionID,
	)
	if err != nil {
		return nil, inHostWords(err)
	}
	return session, nil
}

//nolint:nonamedreturns // The deferred span records the returned error.
func (c *controller) ListPortForwardSessions(
	pluginID, connectionID string,
) (_ []*networker.PortForwardSession, resultErr error) {
	ctx, span := tracer.Start(context.Background(), "networker.ListPortForwardSessions")
	defer span.End()
	defer finishNetworkerOp(span, &resultErr)
	span.SetAttributes(
		attribute.String("plugin_id", pluginID),
		telemetryutil.ConnectionID(connectionID),
	)

	c.mu.RLock()
	provider, ok := c.clients[pluginID]
	c.mu.RUnlock()
	if !ok {
		err := apperror.PluginNotFound(pluginID)
		telemetryutil.RecordError(span, err)
		return nil, err
	}

	return provider.ListPortForwardSessions(
		c.getConnectedCtx(invocation.HostContext(ctx), pluginID, connectionID),
	)
}

func (c *controller) CountSessions(pluginID, connectionID string) int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	count := 0
	for id, session := range c.sessionIndex {
		if !c.runsLocked(id) {
			continue
		}
		if pluginID == "" && connectionID == "" || session.pluginID == pluginID && (connectionID == "" || session.connectionID == connectionID) {
			count++
		}
	}
	for of := range c.making {
		if pluginID == "" && connectionID == "" || of.pluginID == pluginID && (connectionID == "" || of.connectionID == connectionID) {
			count++
		}
	}
	return count
}

// makingCounts is how long a forward counts before it is made. Nothing ends a start that hangs in the plugin, and no list shows it.
const makingCounts = 2 * time.Minute

// beginMaking counts a forward from now on, or refuses it: an end that was let through before it, as an automatic update is, would take it.
func (c *controller) beginMaking(of *sessionIndex) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.refuses != nil {
		if ending := c.refuses(of.pluginID, of.connectionID); ending != nil {
			return ending
		}
	}
	if c.making == nil {
		c.making = make(map[*sessionIndex]struct{})
	}
	c.making[of] = struct{}{}
	return nil
}

// endMaking takes a forward off the count that is not made, and does nothing for one that is off it.
func (c *controller) endMaking(of *sessionIndex) {
	c.mu.Lock()
	_, counted := c.making[of]
	delete(c.making, of)
	c.mu.Unlock()
	if counted {
		c.tellChanged()
	}
}

func (c *controller) tellChanged() {
	if c.changed != nil {
		c.changed()
	}
}

// runsLocked is whether a forward runs: it is listed, and has not ended. c.mu is held.
func (c *controller) runsLocked(sessionID string) bool {
	if _, listed := c.sessionIndex[sessionID]; !listed {
		return false
	}
	kept := c.held[sessionID]
	return kept == nil || !kept.ended
}

func (c *controller) RunningPortForwardSessions() ([]*networker.PortForwardSession, error) {
	all, err := c.ListAllPortForwardSessions()
	if err != nil {
		return nil, err
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return slices.DeleteFunc(all, func(session *networker.PortForwardSession) bool {
		return session == nil || !c.runsLocked(session.ID)
	}), nil
}

//nolint:nonamedreturns // The deferred span records the returned error.
func (c *controller) ListAllPortForwardSessions() (_ []*networker.PortForwardSession, resultErr error) {
	ctx, span := tracer.Start(context.Background(), "networker.ListAllPortForwardSessions")
	defer span.End()
	defer finishNetworkerOp(span, &resultErr)

	c.mu.RLock()
	type pair struct{ pluginID, connectionID string }
	seen := make(map[pair]struct{})
	for id, idx := range c.sessionIndex {
		if kept := c.held[id]; kept == nil || !kept.gone {
			seen[pair(idx)] = struct{}{}
		}
	}
	// Snapshot clients we need
	type providerPair struct {
		pair
		provider Provider
	}
	var pairs []providerPair
	for p := range seen {
		provider, ok := c.clients[p.pluginID]
		if !ok {
			c.logger.Debugw(ctx, "port forward provider unavailable", "pluginID", p.pluginID,
				"connectionID", p.connectionID, "errorClass", "NOT_FOUND")
			continue
		}
		pairs = append(pairs, providerPair{p, provider})
	}
	c.mu.RUnlock()

	span.SetAttributes(attribute.Int("provider_count", len(pairs)))

	all := c.listKept(func(_ sessionIndex, kept *held) bool { return kept.gone })
	for _, pp := range pairs {
		provider := pp.provider
		sessions, err := provider.ListPortForwardSessions(
			c.getConnectedCtx(invocation.HostContext(ctx), pp.pluginID, pp.connectionID),
		)
		if err != nil {
			c.logger.Warnw(ctx, "ListAllPortForwardSessions: error listing sessions",
				"pluginID", pp.pluginID, "connection_id", pp.connectionID, "errorClass", telemetryutil.ErrorClass(err))
			// It says nothing of them, so they stand as they were known.
			all = append(all, c.listKept(func(of sessionIndex, kept *held) bool { return !kept.gone && of == sessionIndex(pp.pair) })...)
			continue
		}
		all = append(all, sessions...)
	}
	return all, nil
}

//nolint:nonamedreturns // The deferred span records the returned error.
func (c *controller) FindPortForwardSessions(
	pluginID string,
	connectionID string,
	request networker.FindPortForwardSessionRequest,
) (_ []*networker.PortForwardSession, resultErr error) {
	ctx, span := tracer.Start(context.Background(), "networker.FindPortForwardSessions")
	defer span.End()
	defer finishNetworkerOp(span, &resultErr)
	span.SetAttributes(
		attribute.String("plugin_id", pluginID),
		telemetryutil.ConnectionID(connectionID),
	)

	c.mu.RLock()
	provider, ok := c.clients[pluginID]
	c.mu.RUnlock()
	if !ok {
		err := apperror.PluginNotFound(pluginID)
		telemetryutil.RecordError(span, err)
		return nil, err
	}

	return provider.FindPortForwardSessions(
		c.getConnectedCtx(invocation.HostContext(ctx), pluginID, connectionID),
		request,
	)
}

// StartResourcePortForwardingSession starts a port forwarding session.
func (c *controller) StartResourcePortForwardingSession(
	ctx context.Context,
	pluginID, connectionID string,
	opts networker.PortForwardSessionOptions,
) (*networker.PortForwardSession, error) {
	return c.startForward(ctx, pluginID, connectionID, opts, nil)
}

// startForward starts a forward and files it. attempt is the start again it is part of, or nil.
func (c *controller) startForward(
	ctx context.Context,
	pluginID, connectionID string,
	opts networker.PortForwardSessionOptions,
	attempt *restart,
) (_ *networker.PortForwardSession, resultErr error) {
	ctx, span := tracer.Start(ctx, "networker.StartResourcePortForwardingSession")
	defer span.End()
	defer func() {
		if resultErr != nil {
			telemetryutil.RecordError(span, resultErr)
			span.SetAttributes(attribute.String("outcome", "failure"))
		} else {
			span.SetAttributes(attribute.String("outcome", "success"))
		}
	}()
	span.SetAttributes(
		attribute.String("plugin_id", pluginID),
		telemetryutil.ConnectionID(connectionID),
		attribute.String("connection_type", string(opts.ConnectionType)),
		attribute.String("protocol", string(opts.Protocol)),
		attribute.Int("local_port", int(opts.LocalPort)),
		attribute.Int("remote_port", int(opts.RemotePort)),
	)
	// Everything from here on can take long on a slow cluster.
	of := &sessionIndex{pluginID: pluginID, connectionID: connectionID}
	if err := c.beginMaking(of); err != nil {
		return nil, err
	}
	defer c.endMaking(of)
	defer time.AfterFunc(makingCounts, func() { c.endMaking(of) }).Stop()
	// Read before anything is looked up: what is admitted or found from here on may be of the connection as it was before a move.
	closes := c.closesOf(pluginID, connectionID)
	ctx, opts, err := c.admitted(ctx, pluginID, connectionID, opts)
	if err != nil {
		if attempt != nil && apperror.ForResource(err, "").Code == "RESET_REQUIRED" {
			err = connectionChanging()
		}
		return nil, err
	}

	c.logger.Infow(ctx, "StartResourcePortForwardingSession: request received",
		"pluginID", pluginID,
		"connectionID", connectionID,
		"connectionType", opts.ConnectionType,
		"protocol", opts.Protocol,
		"localPort", opts.LocalPort,
		"remotePort", opts.RemotePort,
	)

	c.mu.RLock()
	provider, ok := c.clients[pluginID]
	c.mu.RUnlock()
	if !ok {
		c.logger.Errorw(ctx, "StartResourcePortForwardingSession: plugin not found",
			"pluginID", pluginID,
		)
		err := apperror.PluginNotFound(pluginID)
		if attempt != nil {
			err.Code = string(ReasonPluginStopped)
		}
		telemetryutil.RecordError(span, err)
		return nil, err
	}

	pctx := c.getConnectedCtx(ctx, pluginID, connectionID)
	if pctx == nil {
		c.logger.Errorw(ctx, "StartResourcePortForwardingSession: nil plugin context (connection lookup failed)",
			"pluginID", pluginID,
			"connection_id", connectionID,
		)
		err := apperror.New(apperror.TypeConnectionNotFound, http.StatusNotFound,
			"Connection lookup failed",
			fmt.Sprintf("Could not resolve connection '%s' for plugin '%s'", connectionID, pluginID),
		)
		telemetryutil.RecordError(span, err)
		return nil, err
	}

	c.logger.Infow(ctx, "StartResourcePortForwardingSession: dispatching to plugin",
		"pluginID", pluginID,
	)

	// Providers retain this context for the session, beyond binding completion.
	pctx.Context = context.WithoutCancel(pctx.Context)
	pass, err := c.gate.Ask(ctx, pluginID, connectionID, writegate.Session)
	if err != nil {
		return nil, err
	}
	// Asked once the provider is known and the gate has answered, which can take a while: a plugin that starts again after this is another provider, which file sees.
	if c.closesOf(pluginID, connectionID) != closes {
		return nil, connectionMoved(*pctx.Connection)
	}
	if _, named := resource.AdmittedReferenceOf(ctx); named && c.referenceCurrent(ctx) != nil {
		return nil, connectionChanging()
	}
	session, err := startProviderForward(pctx, pass, provider, pluginID, opts)
	if err != nil {
		telemetryutil.RecordError(span, err)
		c.logger.Errorw(ctx, "StartResourcePortForwardingSession: plugin returned error",
			"pluginID", pluginID,
			"connection_id", connectionID,
			"errorClass", telemetryutil.ErrorClass(err),
		)
		// The page of a first start shows the sentence of its own plugin, but where that gave a reason: the window has the words for it.
		if attempt != nil || reasonOf(err) != networker.ReasonUnspecified {
			return nil, inHostWords(err)
		}
		return nil, err
	}
	if session == nil {
		return nil, resourcev2.NewError("PROVIDER_ERROR", "The plugin did not say which port forward it started.")
	}

	c.logger.Infow(ctx, "StartResourcePortForwardingSession: session created",
		"pluginID", pluginID,
		"sessionID", session.ID,
		"localPort", session.LocalPort,
		"remotePort", session.RemotePort,
		"state", session.State,
	)

	span.SetAttributes(attribute.String("session_id", session.ID))
	if err = c.file(pctx, provider, of, session, opts, closes, attempt); err != nil {
		return nil, err
	}

	c.tell(PortForwardSessionCreated, session)

	return session, nil
}

// startProviderForward makes the call that starts a forward in a plugin.
func startProviderForward(
	pctx *sdktypes.PluginContext, pass writegate.Pass, provider Provider, pluginID string, opts networker.PortForwardSessionOptions,
) (*networker.PortForwardSession, error) {
	if err := pass.Take(pluginID, pctx.Connection.ID); err != nil {
		return nil, err
	}
	return provider.StartPortForwardSession(pctx, opts)
}

// connectionMoved is a start on a connection that was found to reach another system meanwhile.
func connectionMoved(connection sdktypes.Connection) error {
	return resourcev2.NewError("CONFLICT", resource.MovedSentence(connection))
}

// connectionChanging is a start that met a plugin that starts again, or a connection that goes elsewhere.
func connectionChanging() error {
	return resourcev2.NewError("RESET_REQUIRED", "The connection is changing. Try again.")
}

// admitted is ctx with what the resource that is forwarded was admitted for, where the start names one by its reference, and the options with the reference as admitted.
func (c *controller) admitted(
	ctx context.Context,
	pluginID, connectionID string,
	opts networker.PortForwardSessionOptions,
) (context.Context, networker.PortForwardSessionOptions, error) {
	var target networker.PortForwardResourceConnection
	addressed := false
	switch connection := opts.Connection.(type) {
	case networker.PortForwardStaticConnection, *networker.PortForwardStaticConnection:
		addressed = true
	case networker.PortForwardResourceConnection:
		target = connection
	case *networker.PortForwardResourceConnection:
		if connection != nil {
			target = *connection
		}
	}
	if target.Reference == nil {
		// Older plugins send none. The gate still asks for the connection. A forward to an address can have none, and says nothing of them.
		if !addressed {
			telemetry.RecordUnreferencedForward(ctx, pluginID)
		}
		return ctx, opts, nil
	}
	if c.referenceAdmitter == nil {
		return nil, opts, resourcev2.NewError("UNSUPPORTED", "Resource reference admission is unavailable.")
	}
	if target.Route == nil || target.Route.Connection != connectionID {
		return nil, opts, resourcev2.NewError("INVALID_REQUEST", "Resource route does not match the selected connection.")
	}
	ctx, err := c.referenceAdmitter(ctx, "networker.StartResourcePortForwardingSession", pluginID, *target.Route, *target.Reference)
	if err != nil {
		return nil, opts, err
	}
	if admitted, ok := resource.AdmittedReferenceOf(ctx); ok {
		target.Reference = &admitted.Reference
		opts.Connection = target
	}
	return ctx, opts, nil
}

// file keeps a forward that the plugin made. One that is not wanted any more is closed instead, before a window hears of it: its connection moved (closes counts
// the closes of the connection when the start began), or it was stopped while it started.
func (c *controller) file(
	pctx *sdktypes.PluginContext,
	provider Provider,
	making *sessionIndex,
	session *networker.PortForwardSession,
	opts networker.PortForwardSessionOptions,
	closes uint64,
	attempt *restart,
) error {
	of := *making
	c.mu.Lock()
	if c.clients[of.pluginID] != provider {
		// The process that made it is not served any more. It may still run, and would listen with no row.
		c.mu.Unlock()
		go c.closeUnfiled(provider, of.pluginID, session.ID)
		return apperror.PluginNotFound(of.pluginID)
	}
	if c.closes[of] != closes {
		// The connection was found to reach another system while the plugin made this one: it forwards to the old address.
		c.mu.Unlock()
		if _, closeErr := provider.ClosePortForwardSession(pctx, session.ID); closeErr != nil {
			c.logger.Errorw(pctx.Context, "a port forward made for a moved connection could not be closed",
				"pluginID", of.pluginID, "sessionID", session.ID, "errorClass", telemetryutil.ErrorClass(closeErr))
		}
		return connectionMoved(*pctx.Connection)
	}
	if attempt != nil && attempt.withdrawn {
		c.mu.Unlock()
		_, closeErr := provider.ClosePortForwardSession(pctx, session.ID)
		if closeErr == nil {
			return conflict("Forward was stopped", "The forward was stopped while it started.")
		}
		// It runs all the same, so it is listed: a person can see it and stop it.
		c.logger.Errorw(pctx.Context, "a port forward that was stopped while it started could not be closed",
			"pluginID", of.pluginID, "sessionID", session.ID, "errorClass", telemetryutil.ErrorClass(closeErr))
		c.mu.Lock()
	}
	c.sessionIndex[session.ID] = of
	delete(c.making, making)
	if attempt != nil {
		attempt.started = session.ID
	}
	admitted, _ := resource.AdmittedReferenceOf(pctx.Context)
	c.keepLocked(of.pluginID, *session, opts, admitted)
	c.mu.Unlock()
	return nil
}

// closeUnfiled closes a forward at the process that made it, which the host does not serve any more.
func (c *controller) closeUnfiled(provider Provider, pluginID, sessionID string) {
	ctx, cancel := context.WithTimeout(invocation.HostContext(context.Background()), endCheckTimeout)
	defer cancel()
	// Its connection may be gone with the plugin. A close needs the id alone.
	if _, err := provider.ClosePortForwardSession(sdktypes.NewPluginContextWithConnection(ctx, "networker", nil, nil, nil), sessionID); err != nil {
		c.logger.Debugw(ctx, "a port forward of a plugin that stopped could not be closed",
			"pluginID", pluginID, "sessionID", sessionID, "errorClass", telemetryutil.ErrorClass(err))
	}
}

// ClosePortForwardSession closes the forward of the id that was created at created (Unix milliseconds), or any of the id for 0. A later one is not closed for an earlier.
func (c *controller) ClosePortForwardSession(sessionID string, created int64) (*networker.PortForwardSession, error) {
	// The close wins over a start again of the same forward, whichever of the two the host hears of first.
	if started := c.withdraw(sessionID, created); started != "" {
		return c.closeForward(started, 0)
	}
	return c.closeForward(sessionID, created)
}

//nolint:nonamedreturns // The deferred span records the returned error.
func (c *controller) closeForward(
	sessionID string,
	created int64,
) (_ *networker.PortForwardSession, resultErr error) {
	ctx, span := tracer.Start(context.Background(), "networker.ClosePortForwardSession")
	defer span.End()
	defer finishNetworkerOp(span, &resultErr)
	span.SetAttributes(attribute.String("session_id", sessionID))

	c.mu.RLock()
	index, ok := c.sessionIndex[sessionID]
	kept := c.held[sessionID]
	if !ok || !kept.is(created) {
		c.mu.RUnlock()
		err := apperror.SessionNotFound(sessionID)
		telemetryutil.RecordError(span, err)
		return nil, err
	}
	provider, ok := c.clients[index.pluginID]
	c.mu.RUnlock()
	if session := c.removeGone(sessionID, kept); session != nil {
		return session, nil
	}
	if !ok {
		err := apperror.PluginNotFound(index.pluginID)
		telemetryutil.RecordError(span, err)
		return nil, err
	}

	span.SetAttributes(
		attribute.String("plugin_id", index.pluginID),
		telemetryutil.ConnectionID(index.connectionID),
	)

	session, err := provider.ClosePortForwardSession(
		c.getConnectedCtx(invocation.HostContext(ctx), index.pluginID, index.connectionID),
		sessionID,
	)
	if err != nil {
		// Its process ended before it could answer, and the forward with it.
		if gone := c.removeGone(sessionID, kept); gone != nil {
			return gone, nil
		}
		telemetryutil.RecordError(span, err)
		c.logger.Errorw(ctx, "port forward close failed", "pluginID", index.pluginID,
			"sessionID", sessionID, "errorClass", telemetryutil.ErrorClass(err))
		return nil, inHostWords(err)
	}

	c.mu.Lock()
	if c.held[sessionID] == kept {
		delete(c.sessionIndex, sessionID)
		delete(c.held, sessionID)
	}
	c.mu.Unlock()
	c.logger.Infow(ctx, "port forward session closed", "pluginID", index.pluginID,
		"sessionID", sessionID, "closeReason", "requested")

	c.tell(PortForwardSessionClosed, session)

	return session, nil
}

// SetEnds keeps what an end of the plugin or its connection has to know and to say.
func (c *controller) SetEnds(refuses func(pluginID, connectionID string) error, changed func()) {
	c.refuses, c.changed = refuses, changed
}

func (c *controller) closesOf(pluginID, connectionID string) uint64 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.closes[sessionIndex{pluginID: pluginID, connectionID: connectionID}]
}

// CloseSessionsOf ends every port forward of a connection. A forward keeps the address it was started with, so those of a connection that now
// reaches another system would go on at the old one. A close that fails is logged by the close, keeps its session and is returned.
func (c *controller) CloseSessionsOf(pluginID, connectionID string) error {
	c.mu.Lock()
	if c.closes == nil {
		c.closes = map[sessionIndex]uint64{}
	}
	c.closes[sessionIndex{pluginID: pluginID, connectionID: connectionID}]++
	var ids []string
	for id, session := range c.sessionIndex {
		if session.pluginID == pluginID && session.connectionID == connectionID {
			ids = append(ids, id)
		}
	}
	c.mu.Unlock()
	var failed error
	for _, id := range ids {
		// One that another close took meanwhile is closed, whatever this one says of it.
		if _, err := c.ClosePortForwardSession(id, 0); err != nil && c.holds(id) {
			failed = errors.Join(failed, err)
		}
	}
	return failed
}

func (c *controller) holds(sessionID string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	_, held := c.sessionIndex[sessionID]
	return held
}
