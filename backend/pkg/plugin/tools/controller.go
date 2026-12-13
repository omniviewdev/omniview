package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/telemetryutil"
	internaltypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdktools "github.com/omniviewdev/plugin-sdk/pkg/v1/tools"
)

var tracer = otel.Tracer("omniview.tools")

const defaultToolDeadline = 600 * time.Second

// Provider is the SDK tools provider dispensed from a plugin backend.
type Provider = sdktools.Provider

// PluginTools is the cached tool list of one running plugin.
type PluginTools struct {
	Meta       config.PluginMeta
	Tools      []sdkaction.Descriptor
	Generation uint64
}

type admittedTool struct {
	descriptor sdkaction.Descriptor
	digest     string
	input      *sdkaction.Validator
}

type toolCatalog struct {
	meta       config.PluginMeta
	tools      []admittedTool
	generation uint64
}

// CallResult carries host evidence independently of the provider's reply.
// Dispatched reports whether the execution RPC or in-process provider was
// called, even if no result was received. Discovery does not count.
type CallResult struct {
	Result     *sdktools.Result
	Dispatched bool
}

// Controller caches every running plugin's tools and dispatches calls.
type Controller interface {
	internaltypes.Controller

	// ListAll returns a copy of the cached tools of every running plugin.
	ListAll() map[string]PluginTools

	// CallTool invokes a plugin tool. connection is nil for plugin-scoped tools.
	CallTool(
		ctx context.Context,
		pluginID string,
		connection *sdktypes.Connection,
		name string,
		arguments json.RawMessage,
	) (CallResult, error)

	// OnChange registers fn to run (outside the controller lock) after every
	// cache change: plugin start, stop or shutdown.
	OnChange(fn func())
}

func NewController(logger logging.Logger, boundary *invocation.Boundary) Controller {
	return &controller{
		logger:   logger.Named("ToolsController"),
		boundary: boundary,
		clients:  make(map[string]Provider),
		cache:    make(map[string]toolCatalog),
	}
}

var _ Controller = (*controller)(nil)

type controller struct {
	logger   logging.Logger
	boundary *invocation.Boundary

	mu             sync.RWMutex
	clients        map[string]Provider
	cache          map[string]toolCatalog
	listeners      []func()
	generations    map[string]*toolGeneration
	nextGeneration uint64
	delegator      func(context.Context, string, sdkaction.Descriptor, string) ([]byte, func(), error)
}

type toolGeneration struct {
	id     uint64
	ctx    context.Context
	cancel context.CancelFunc
}

type expectedGenerationKey struct{}

func WithGeneration(ctx context.Context, generation uint64) context.Context {
	return context.WithValue(ctx, expectedGenerationKey{}, generation)
}

type expectedDescriptorDigestKey struct{}

// WithDescriptorDigest pins dispatch to the tool declaration the caller approved.
func WithDescriptorDigest(ctx context.Context, digest string) context.Context {
	return context.WithValue(ctx, expectedDescriptorDigestKey{}, digest)
}

func (c *controller) SetDelegator(fn func(context.Context, string, sdkaction.Descriptor, string) ([]byte, func(), error)) {
	c.mu.Lock()
	c.delegator = fn
	c.mu.Unlock()
}

// InvocationBoundary returns the shared native admission boundary.
func (c *controller) InvocationBoundary() *invocation.Boundary { return c.boundary }

// ====================================== Controller Implementation ====================================== //

func (c *controller) OnPluginInit(pluginID string, _ config.PluginMeta) {
	_, span := tracer.Start(context.Background(), "tools.OnPluginInit")
	defer span.End()
	span.SetAttributes(attribute.String("plugin_id", pluginID), attribute.String("outcome", "success"))
	c.logger.With(logging.Any("pluginID", pluginID)).Debugw(context.Background(), "OnPluginInit")
}

func dispenseProvider(pluginID string, backend internaltypes.PluginBackend) (Provider, error) {
	raw, err := backend.Dispense(sdktools.PluginID)
	if err != nil {
		return nil, err
	}

	provider, ok := raw.(sdktools.Provider)
	if !ok {
		return nil, apperror.New(
			apperror.TypePluginLoadFailed, http.StatusInternalServerError,
			"Plugin type mismatch",
			fmt.Sprintf("Expected tools.v%d Provider for plugin %s, got %T", sdktools.ContractVersion, pluginID, raw),
		)
	}
	// The SDK's ListTools handshake negotiates the independent tools contract.
	return provider, nil
}

//nolint:gocognit,funlen // Startup coordinates provider registration and deferred error tracing.
func (c *controller) OnPluginStart(
	pluginID string, meta config.PluginMeta, backend internaltypes.PluginBackend,
) (resultErr error) {
	c.forget(pluginID)
	c.mu.Lock()
	if c.generations == nil {
		c.generations = make(map[string]*toolGeneration)
	}
	c.nextGeneration++
	generationCtx, generationCancel := context.WithCancel(context.Background())
	generation := &toolGeneration{id: c.nextGeneration, ctx: generationCtx, cancel: generationCancel}
	c.generations[pluginID] = generation
	c.mu.Unlock()
	ctx, cancel := context.WithTimeout(generationCtx, 10*time.Second)
	defer cancel()
	committed := false
	defer func() {
		if !committed {
			generationCancel()
			c.mu.Lock()
			if c.generations[pluginID] == generation {
				delete(c.generations, pluginID)
			}
			c.mu.Unlock()
		}
	}()
	ctx, span := tracer.Start(ctx, "tools.OnPluginStart")
	defer span.End()
	defer func() {
		if resultErr != nil {
			telemetryutil.RecordError(span, resultErr)
			span.SetAttributes(attribute.String("outcome", "failure"))
		} else {
			span.SetAttributes(attribute.String("outcome", "success"))
		}
	}()
	span.SetAttributes(attribute.String("plugin_id", pluginID))

	logger := c.logger.With(logging.Any("pluginID", pluginID))
	logger.Debugw(ctx, "OnPluginStart")

	type providerResult struct {
		provider Provider
		err      error
	}
	dispensed := make(chan providerResult, 1)
	go func() {
		provider, err := dispenseProvider(pluginID, backend)
		dispensed <- providerResult{provider, err}
	}()
	var provider Provider
	var err error
	select {
	case <-ctx.Done():
		return ctx.Err()
	case result := <-dispensed:
		provider, err = result.provider, result.err
	}
	if err != nil {
		telemetryutil.RecordError(span, err)
		return err
	}

	type discoveryResult struct {
		descriptors []sdkaction.Descriptor
		err         error
	}
	discovered := make(chan discoveryResult, 1)
	go func() {
		descriptors, err := provider.ListTools(sdktypes.NewPluginContext(ctx, "mcp", nil, nil, nil))
		discovered <- discoveryResult{descriptors, err}
	}()
	var descriptors []sdkaction.Descriptor
	select {
	case <-ctx.Done():
		return ctx.Err()
	case result := <-discovered:
		descriptors, err = result.descriptors, result.err
	}
	if err != nil {
		telemetryutil.RecordError(span, err)
		logger.Errorw(ctx, "failed to list plugin tools", "errorClass", telemetryutil.ErrorClass(err))
		return err
	}
	tools, err := admitTools(meta, descriptors)
	if err != nil {
		return err
	}

	c.mu.Lock()
	if c.generations[pluginID] != generation || ctx.Err() != nil {
		c.mu.Unlock()
		generationCancel()
		return context.Canceled
	}
	c.clients[pluginID] = provider
	c.cache[pluginID] = toolCatalog{meta: meta, tools: tools, generation: generation.id}
	listeners := append([]func(){}, c.listeners...)
	c.mu.Unlock()

	logger.Infow(ctx, "registered plugin tools", "count", len(tools))
	committed = true
	notify(listeners)
	return nil
}

func admitTools(meta config.PluginMeta, descriptors []sdkaction.Descriptor) ([]admittedTool, error) {
	if err := sdktools.ValidateCatalog(descriptors); err != nil {
		return nil, err
	}
	out := make([]admittedTool, len(descriptors))
	for i, descriptor := range descriptors {
		if !declaresToolOwner(meta, descriptor.ConnectionOwner) {
			// Keep the host's reason intact at the plugin page.
			return nil, apperror.New(apperror.TypePluginLoadFailed, http.StatusForbidden, "Cross-plugin connection access is not permitted",
				fmt.Sprintf("The tool %q names a connection owner that this plugin does not declare in requires.connections.", descriptor.ID))
		}
		descriptor = descriptor.Clone()
		digest, err := sdkaction.DescriptorDigest(descriptor)
		if err != nil {
			return nil, err
		}
		input, err := sdkaction.CompileSchema(*descriptor.ParamsSchema)
		if err != nil {
			return nil, err
		}
		out[i] = admittedTool{descriptor: descriptor, digest: digest, input: input}
	}
	return out, nil
}

func declaresToolOwner(meta config.PluginMeta, owner string) bool {
	if owner == "" {
		return true
	}
	if meta.Requires != nil {
		for _, requirement := range meta.Requires.Connections {
			if requirement.Plugin == owner {
				return true
			}
		}
	}
	return false
}

func (c *controller) OnPluginStop(pluginID string, _ config.PluginMeta) error {
	_, span := tracer.Start(context.Background(), "tools.OnPluginStop")
	defer span.End()
	span.SetAttributes(attribute.String("plugin_id", pluginID), attribute.String("outcome", "success"))
	c.logger.With(logging.Any("pluginID", pluginID)).Debugw(context.Background(), "OnPluginStop")
	c.forget(pluginID)
	return nil
}

func (c *controller) OnPluginShutdown(pluginID string, _ config.PluginMeta) error {
	_, span := tracer.Start(context.Background(), "tools.OnPluginShutdown")
	defer span.End()
	span.SetAttributes(attribute.String("plugin_id", pluginID), attribute.String("outcome", "success"))
	c.logger.With(logging.Any("pluginID", pluginID)).Debugw(context.Background(), "OnPluginShutdown")
	c.forget(pluginID)
	return nil
}

func (c *controller) OnPluginDestroy(pluginID string, _ config.PluginMeta) error {
	_, span := tracer.Start(context.Background(), "tools.OnPluginDestroy")
	defer span.End()
	span.SetAttributes(attribute.String("plugin_id", pluginID), attribute.String("outcome", "success"))
	c.logger.With(logging.Any("pluginID", pluginID)).Debugw(context.Background(), "OnPluginDestroy")
	c.forget(pluginID)
	return nil
}

func (c *controller) forget(pluginID string) {
	c.mu.Lock()
	_, known := c.clients[pluginID]
	delete(c.clients, pluginID)
	if generation := c.generations[pluginID]; generation != nil {
		generation.cancel()
		delete(c.generations, pluginID)
	}
	delete(c.cache, pluginID)
	listeners := append([]func(){}, c.listeners...)
	c.mu.Unlock()
	if known {
		notify(listeners)
	}
}

func notify(listeners []func()) {
	for _, fn := range listeners {
		if fn != nil {
			fn()
		}
	}
}

// Refresh notifies observers after plugin lifecycle publication.
func (c *controller) Refresh() {
	c.mu.RLock()
	listeners := append([]func(){}, c.listeners...)
	c.mu.RUnlock()
	notify(listeners)
}

func (c *controller) ListPlugins() ([]string, error) {
	_, span := tracer.Start(context.Background(), "tools.ListPlugins")
	defer span.End()
	c.mu.RLock()
	defer c.mu.RUnlock()
	plugins := make([]string, 0, len(c.clients))
	for k := range c.clients {
		plugins = append(plugins, k)
	}
	return plugins, nil
}

func (c *controller) HasPlugin(pluginID string) bool {
	_, span := tracer.Start(context.Background(), "tools.HasPlugin")
	defer span.End()
	span.SetAttributes(attribute.String("plugin_id", pluginID))
	c.mu.RLock()
	defer c.mu.RUnlock()
	_, ok := c.clients[pluginID]
	return ok
}

// ====================================== Tools ====================================== //

func (c *controller) ListAll() map[string]PluginTools {
	_, span := tracer.Start(context.Background(), "tools.ListAll")
	defer span.End()
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make(map[string]PluginTools, len(c.cache))
	for id, entry := range c.cache {
		var descriptors []sdkaction.Descriptor
		if len(entry.tools) != 0 {
			descriptors = make([]sdkaction.Descriptor, len(entry.tools))
			for i, tool := range entry.tools {
				descriptors[i] = tool.descriptor.Clone()
			}
		}
		out[id] = PluginTools{Meta: entry.meta, Tools: descriptors, Generation: entry.generation}
	}
	return out
}

func (c *controller) CallTool(
	ctx context.Context,
	pluginID string,
	connection *sdktypes.Connection,
	name string,
	arguments json.RawMessage,
) (CallResult, error) {
	ctx, span := tracer.Start(ctx, "tools.CallTool")
	defer span.End()
	span.SetAttributes(attribute.String("plugin_id", pluginID), attribute.String("tool", name))
	if connection != nil {
		span.SetAttributes(attribute.String("connection_id", connection.ID))
	}
	reply, err := c.callTool(ctx, pluginID, connection, name, arguments)
	outcome := "success"
	if err != nil {
		outcome = "failure"
		if telemetryutil.ErrorClass(err) == "canceled" {
			outcome = "canceled"
		}
		telemetryutil.RecordError(span, err)
	}
	span.SetAttributes(attribute.String("outcome", outcome))
	return reply, err
}

func (c *controller) callTool(
	ctx context.Context,
	pluginID string,
	connection *sdktypes.Connection,
	name string,
	arguments json.RawMessage,
) (CallResult, error) {
	c.mu.RLock()
	provider, ok := c.clients[pluginID]
	generation := c.generations[pluginID]
	entry := c.cache[pluginID]
	delegator := c.delegator
	c.mu.RUnlock()
	if !ok {
		return CallResult{}, apperror.PluginNotFound(pluginID)
	}
	if generation == nil {
		return CallResult{}, context.Canceled
	}
	if expected, ok := ctx.Value(expectedGenerationKey{}).(uint64); ok && expected != generation.id {
		return CallResult{}, context.Canceled
	}
	if c.boundary != nil {
		target := invocation.Target{Provider: pluginID, Action: name}
		if connection != nil {
			target.Connection = connection.ID
		}
		var admitErr error
		ctx, admitErr = c.boundary.Admit(ctx, "tools.call", target)
		if admitErr != nil {
			return CallResult{}, admitErr
		}
	}
	selected, err := entry.eligibleTool(ctx, name)
	if err != nil {
		return CallResult{}, err
	}
	descriptor := selected.descriptor
	timeout := defaultToolDeadline
	if descriptor.DeadlineSeconds != 0 {
		timeout = time.Duration(descriptor.DeadlineSeconds) * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	stop := context.AfterFunc(generation.ctx, cancel)
	defer stop()
	defer cancel()

	borrowed := descriptor.ConnectionOwner != ""
	if borrowed && (connection == nil || connection.ID == "" || delegator == nil) {
		return CallResult{}, resourcev2.NewError("DELEGATION_NOT_ACTIVE", "The delegated tool call is not active.")
	}
	if selected.input.ValidateJSON(arguments) != nil {
		return CallResult{}, resourcev2.NewError("INVALID_REQUEST", "Tool arguments do not match the declared schema.")
	}

	var token []byte
	if borrowed {
		var release func()
		token, release, err = delegator(ctx, pluginID, descriptor, connection.ID)
		if err != nil {
			return CallResult{}, err
		}
		defer release()
		connection = &sdktypes.Connection{ID: connection.ID}
	}

	input := sdktools.CallInput{
		Name: name, Arguments: arguments, Route: nil, DelegationToken: token, ExpectedDescriptorDigest: selected.digest,
	}
	return c.dispatchTool(ctx, pluginID, generation, provider, connection, input)
}

func (entry toolCatalog) eligibleTool(ctx context.Context, name string) (*admittedTool, error) {
	for i := range entry.tools {
		selected := &entry.tools[i]
		if selected.descriptor.ID != name {
			continue
		}
		if expected, pinned := ctx.Value(expectedDescriptorDigestKey{}).(string); pinned && expected != selected.digest {
			return nil, resourcev2.NewError("RESET_REQUIRED", "Tool descriptor changed.")
		}
		if !selected.descriptor.AgentEligible() {
			return nil, resourcev2.NewError("UNSUPPORTED", "The tool is not available for agent calls.")
		}
		return selected, nil
	}
	return nil, sdktools.ErrToolNotFound
}

func (c *controller) dispatchTool(
	ctx context.Context, pluginID string, generation *toolGeneration, provider Provider,
	connection *sdktypes.Connection, input sdktools.CallInput,
) (CallResult, error) {
	// The lifetime watcher is asynchronous. Check both lifetimes again after
	// host admission. The SDK client also checks before the execution RPC.
	if err := generation.ctx.Err(); err != nil {
		return CallResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return CallResult{}, err
	}
	var pluginCtx *sdktypes.PluginContext
	if connection != nil {
		pluginCtx = sdktypes.NewPluginContextWithConnection(ctx, "mcp", nil, nil, connection)
		input.Route = &resourcev2.AccessRoute{Connection: connection.ID}
	} else {
		pluginCtx = sdktypes.NewPluginContext(ctx, "mcp", nil, nil, nil)
	}

	reply := CallResult{Result: nil, Dispatched: true}
	var result *sdktools.Result
	var err error
	if client, ok := provider.(*sdktools.PluginClient); ok {
		result, reply.Dispatched, err = client.CallToolWithDispatch(pluginCtx, input)
	} else {
		result, err = provider.CallTool(pluginCtx, input)
	}
	if cancelErr := ctx.Err(); cancelErr != nil {
		return reply, cancelErr
	}
	c.mu.RLock()
	current := c.generations[pluginID] == generation
	c.mu.RUnlock()
	if !current {
		return reply, context.Canceled
	}
	if err != nil {
		return reply, err
	}
	reply.Result = result
	return reply, nil
}

func (c *controller) OnChange(fn func()) { c.Subscribe(fn) }

func (c *controller) Subscribe(fn func()) func() {
	c.mu.Lock()
	index := len(c.listeners)
	c.listeners = append(c.listeners, fn)
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		c.listeners[index] = nil
		c.mu.Unlock()
	}
}
