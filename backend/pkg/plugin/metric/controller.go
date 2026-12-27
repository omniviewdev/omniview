package metric

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	internaltypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/omniviewdev/plugin-sdk/pkg/v1/metric"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

var tracer = otel.Tracer("omniview.metric")

// resourceMetricsTimeout bounds one headless reference-bound metric query.
const resourceMetricsTimeout = 30 * time.Second

// MetricProviderSummary is a lightweight summary of a metric provider,
// exposed to the frontend.
type MetricProviderSummary struct {
	PluginID            string           `json:"plugin_id"`
	ProviderID          string           `json:"provider_id"`
	Name                string           `json:"name"`
	Icon                string           `json:"icon"`
	Description         string           `json:"description"`
	Handlers            []metric.Handler `json:"handlers"`
	SupportsConnections bool             `json:"supports_connections"`
}

// Controller manages metric providers across all plugins.
type Controller interface {
	internaltypes.Controller
	ServiceStartup(ctx context.Context, options application.ServiceOptions) error
	ServiceShutdown() error
	SetReferenceAdmitter(resource.ReferenceAdmitter)
	SetUIReferenceAdmitter(resource.ReferenceAdmitter)

	// Discovery
	GetProviders() []MetricProviderSummary
	GetProvidersForResource(resourceKey string) []MetricProviderSummary

	// Querying
	Query(ctx context.Context, pluginID, connectionID string, req metric.QueryRequest) (*metric.QueryResponse, error)
	QueryAll(ctx context.Context, connectionID string, req metric.QueryRequest) (map[string]*metric.QueryResponse, error)
	ReadResourceMetrics(ctx context.Context, pluginID string, req metric.QueryRequest) (*metric.QueryResponse, error)

	// Streaming
	Subscribe(ctx context.Context, pluginID, connectionID string, req SubscribeRequest) (string, error)
	Unsubscribe(subscriptionID string) error
	BeginConnectionChange(pluginID, connectionID string) func()
	// EndConnection forgets the data sources a person gave a connection and every use of it as one: the connection reaches another system.
	EndConnection(pluginID, connectionID string) error
	// HasDataSources says that a data source was given to a connection, or that it is one.
	HasDataSources(pluginID, connectionID string) bool

	// Finite metrics share one authority-partitioned coordinator.
	GetResourceMetricsCatalog(context.Context, ResourceMetricsCatalogRequest) (*metric.ResourceMetricsCatalog, error)
	ReadFiniteResourceMetrics(context.Context, MetricsObservationSpec) (*metric.ResourceMetricsResponse, error)
	OpenMetricsObservation(context.Context, OpenMetricsObservationRequest, func(MetricsObservationSnapshot)) (MetricsObservationSnapshot, error)
	AttachMetricsObservation(context.Context, string) error
	CloseMetricsObservation(context.Context, string) error
	RefreshMetricsObservation(context.Context, string) error
	RetireMetricsSession(context.Context)
	SetMetricPreferencesStore(*settingsstore.Store)
	GetMetricViewPreferences(string, string) (MetricViewPreferences, error)
	SaveMetricViewPreferences(string, string, MetricViewPreferences) error
	MetricConfigurationController
}

// SubscribeRequest contains parameters for subscribing to a metric stream.
type SubscribeRequest struct {
	ResourceKey       string                        `json:"resource_key"`
	ResourceID        string                        `json:"resource_id"`
	ResourceNamespace string                        `json:"resource_namespace"`
	ResourceData      *resourcev2.Value             `json:"resource_data,omitempty"`
	Reference         *resourcev2.ResourceReference `json:"reference,omitempty"`
	Route             *resourcev2.AccessRoute       `json:"route,omitempty"`
	MetricIDs         []string                      `json:"metric_ids"`
	Interval          time.Duration                 `json:"interval"`
	Params            map[string]string             `json:"params,omitempty"`
}

type subscriptionIndex struct {
	stream *metricStream
	wireID string
}

var _ Controller = (*controller)(nil)

type controller struct {
	emitter               resource.EventEmitter
	ctx                   context.Context
	logger                logging.Logger
	settingsProvider      pkgsettings.Provider
	clients               map[string]Provider
	providerInfos         map[string]*metric.ProviderInfo // pluginID -> provider info
	handlerMap            map[string][]metric.Handler     // pluginID -> handlers
	resourceIndex         map[string][]string             // resource key -> []pluginID
	subscriptions         map[string]subscriptionIndex    // subscriptionID -> index
	streams               map[metricStreamKey]*metricStream
	streamErrors          map[metricStreamKey]error
	streamBlocked         map[metricStreamKey]int
	resourceClient        resource.ConnectionReader
	referenceAdmitter     resource.ReferenceAdmitter
	uiReferenceAdmitter   resource.ReferenceAdmitter
	metricResourceReader  MetricResourceReader
	resourceIdentityGuard ResourceIdentityGuard
	metricState           *metricState
	mux                   sync.RWMutex
	finiteOnce            sync.Once
	finite                atomic.Pointer[finiteCoordinator]
	preferencesMu         sync.Mutex
	preferencesStore      *settingsstore.Store
}

// SetReferenceAdmitter binds native admission without changing invocation identity.
func (c *controller) SetReferenceAdmitter(admit resource.ReferenceAdmitter) {
	c.referenceAdmitter = admit
}

// SetUIReferenceAdmitter binds the UI-only entry points to their host-issued realm.
func (c *controller) SetUIReferenceAdmitter(admit resource.ReferenceAdmitter) {
	c.uiReferenceAdmitter = admit
}

func NewController(
	logger logging.Logger,
	sp pkgsettings.Provider,
	resourceClient resource.ConnectionReader,
) Controller {
	return &controller{
		ctx:              nil,
		logger:           logger.Named("MetricController"),
		settingsProvider: sp,
		clients:          make(map[string]Provider),
		providerInfos:    make(map[string]*metric.ProviderInfo),
		handlerMap:       make(map[string][]metric.Handler),
		resourceIndex:    make(map[string][]string),
		subscriptions:    make(map[string]subscriptionIndex),
		streams:          make(map[metricStreamKey]*metricStream),
		streamErrors:     make(map[metricStreamKey]error),
		streamBlocked:    make(map[metricStreamKey]int),
		resourceClient:   resourceClient,
		mux:              sync.RWMutex{},
	}
}

func (c *controller) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	c.emitter = resource.NewAppEmitter(application.Get())
	c.ctx = ctx
	return nil
}

func (c *controller) ServiceShutdown() error {
	if finite := c.finite.Load(); finite != nil {
		finite.shutdown()
	}
	c.mux.RLock()
	plugins := make([]string, 0, len(c.clients))
	for id := range c.clients {
		plugins = append(plugins, id)
	}
	c.mux.RUnlock()
	for _, id := range plugins {
		c.removePlugin(id)
	}
	return nil
}

// ================================ Controller Lifecycle ================================ //

func (c *controller) OnPluginInit(pluginID string, _ config.PluginMeta) {
	ctx, end := startOp(context.Background(), "metric.OnPluginInit", attribute.String("plugin_id", pluginID))
	defer end(nil)
	c.logger.Debug(ctx, "OnPluginInit", logging.Any("pluginID", pluginID))
}

// dispenseProvider retains the negotiated SDK provider directly. Optional
// finite and canonical legacy capabilities are selected at the call site.
func dispenseProvider(pluginID string, backend internaltypes.PluginBackend) (Provider, error) {
	raw, err := backend.Dispense("metric")
	if err != nil {
		return nil, err
	}

	version := backend.NegotiatedVersion()
	switch version {
	case 1:
		v1, ok := raw.(Provider)
		if !ok {
			return nil, apperror.New(
				apperror.TypePluginLoadFailed, http.StatusInternalServerError,
				"Plugin type mismatch",
				fmt.Sprintf("Expected metric discovery provider for v1, got %T", raw),
			)
		}
		return v1, nil
	default:
		return nil, apperror.New(
			apperror.TypePluginLoadFailed, http.StatusInternalServerError,
			"Unsupported SDK protocol version",
			fmt.Sprintf("Plugin '%s' negotiated v%d for metric, engine supports v1", pluginID, version),
		)
	}
}

//nolint:nonamedreturns // The deferred span records the returned error.
func (c *controller) OnPluginStart(
	pluginID string, _ config.PluginMeta, backend internaltypes.PluginBackend,
) (err error) {
	ctx, end := startOp(context.Background(), "metric.OnPluginStart", attribute.String("plugin_id", pluginID))
	defer end(&err)
	logger := c.logger.With(logging.Any("pluginID", pluginID))
	logger.Debugw(ctx, "OnPluginStart")

	provider, err := dispenseProvider(pluginID, backend)
	if err != nil {
		logger.Errorw(ctx, "error", "errorClass", telemetryutil.ErrorClass(err))
		return err
	}

	// Get supported resources before acquiring the lock (this makes an RPC call).
	info, handlers := provider.GetSupportedResources(c.getUnconnectedCtx(ctx))

	// Query discovery is independent of stream capability. A trusted connection
	// profile and canonical readiness are resolved lazily at first subscription.
	c.removePlugin(pluginID)
	c.mux.Lock()
	c.clients[pluginID] = provider
	c.providerInfos[pluginID] = info
	c.handlerMap[pluginID] = handlers
	for _, h := range handlers {
		c.resourceIndex[h.Resource] = append(c.resourceIndex[h.Resource], pluginID)
	}
	c.mux.Unlock()

	return nil
}

func (c *controller) OnPluginStop(pluginID string, _ config.PluginMeta) error {
	ctx, end := startOp(context.Background(), "metric.OnPluginStop", attribute.String("plugin_id", pluginID))
	defer end(nil)
	c.logger.Debug(ctx, "OnPluginStop", logging.Any("pluginID", pluginID))
	c.removePlugin(pluginID)
	return nil
}

func (c *controller) OnPluginShutdown(pluginID string, _ config.PluginMeta) error {
	ctx, end := startOp(context.Background(), "metric.OnPluginShutdown", attribute.String("plugin_id", pluginID))
	defer end(nil)
	c.logger.Debug(ctx, "OnPluginShutdown", logging.Any("pluginID", pluginID))
	c.removePlugin(pluginID)
	return nil
}

func (c *controller) OnPluginDestroy(pluginID string, _ config.PluginMeta) error {
	ctx, end := startOp(context.Background(), "metric.OnPluginDestroy", attribute.String("plugin_id", pluginID))
	defer end(nil)
	c.logger.Debug(ctx, "OnPluginDestroy", logging.Any("pluginID", pluginID))
	return nil
}

func (c *controller) ListPlugins() ([]string, error) {
	_, end := startOp(context.Background(), "metric.ListPlugins")
	defer end(nil)
	c.mux.RLock()
	defer c.mux.RUnlock()
	plugins := make([]string, 0, len(c.clients))
	for k := range c.clients {
		plugins = append(plugins, k)
	}
	return plugins, nil
}

func (c *controller) HasPlugin(pluginID string) bool {
	_, end := startOp(context.Background(), "metric.HasPlugin", attribute.String("plugin_id", pluginID))
	defer end(nil)
	c.mux.RLock()
	defer c.mux.RUnlock()
	_, ok := c.clients[pluginID]
	return ok
}

// ================================ Internal Helpers ================================ //

func (c *controller) removePlugin(pluginID string) {
	c.mux.Lock()
	finite := c.finite.Load()
	var retired []*metricStream
	for key, state := range c.streams {
		if key.plugin == pluginID {
			retired = append(retired, state)
			delete(c.streams, key)
		}
	}
	for key := range c.streamErrors {
		if key.plugin == pluginID {
			delete(c.streamErrors, key)
		}
	}

	delete(c.clients, pluginID)
	delete(c.providerInfos, pluginID)
	delete(c.handlerMap, pluginID)

	// Clean resource index
	for key, pluginIDs := range c.resourceIndex {
		filtered := make([]string, 0)
		for _, id := range pluginIDs {
			if id != pluginID {
				filtered = append(filtered, id)
			}
		}
		if len(filtered) == 0 {
			delete(c.resourceIndex, key)
		} else {
			c.resourceIndex[key] = filtered
		}
	}

	c.mux.Unlock()
	if finite != nil {
		finite.retire(pluginID, "", false)
	}
	for _, state := range retired {
		c.endStream(state, closedStreamError())
	}
	for _, state := range retired {
		if state.drained != nil {
			<-state.drained
		}
	}
}

func (c *controller) handleStreamOutput(output metric.StreamOutput) {
	data, err := json.Marshal(output)
	if err != nil {
		c.logger.Errorw(context.Background(), "failed to marshal metric stream output",
			"errorClass", telemetryutil.ErrorClass(err))
		return
	}

	if output.Error != "" || output.OperationError != nil {
		eventKey := "core/metrics/error/" + output.SubscriptionID
		c.emitter.Emit(eventKey, string(data))
	} else {
		eventKey := "core/metrics/data/" + output.SubscriptionID
		c.emitter.Emit(eventKey, string(data))
	}
}

func (c *controller) getConnectedCtx(
	ctx context.Context,
	pluginID string,
	connectionID string,
) (*sdktypes.PluginContext, error) {
	connection, err := c.resourceClient.GetConnection(ctx, pluginID, connectionID)
	if err != nil {
		c.logger.Errorw(ctx, "error getting connection", "errorClass", telemetryutil.ErrorClass(err))
		return nil, err
	}

	return sdktypes.NewPluginContextWithConnection(
		ctx,
		"metric",
		nil,
		nil,
		&connection,
	), nil
}

func (c *controller) getUnconnectedCtx(ctx context.Context) *sdktypes.PluginContext {
	return sdktypes.NewPluginContext(
		ctx,
		"metric",
		nil,
		nil,
		nil,
	)
}

// ================================ Discovery ================================ //

func (c *controller) GetProviders() []MetricProviderSummary {
	_, end := startOp(context.Background(), "metric.GetProviders")
	defer end(nil)
	c.mux.RLock()
	defer c.mux.RUnlock()

	result := make([]MetricProviderSummary, 0)
	for pluginID, info := range c.providerInfos {
		_, supportsConnections := c.clients[pluginID].(metric.ProviderConfiguration)
		result = append(result, MetricProviderSummary{
			PluginID:            pluginID,
			ProviderID:          info.ID,
			Name:                info.Name,
			Icon:                info.Icon,
			Description:         info.Description,
			Handlers:            c.handlerMap[pluginID],
			SupportsConnections: supportsConnections,
		})
	}
	return result
}

func (c *controller) GetProvidersForResource(resourceKey string) []MetricProviderSummary {
	_, end := startOp(context.Background(), "metric.GetProvidersForResource",
		attribute.String("resource_type", resourceKey))
	defer end(nil)
	c.mux.RLock()
	defer c.mux.RUnlock()

	pluginIDs, ok := c.resourceIndex[resourceKey]
	if !ok {
		return nil
	}

	result := make([]MetricProviderSummary, 0, len(pluginIDs))
	for _, pluginID := range pluginIDs {
		info := c.providerInfos[pluginID]
		if info == nil {
			c.logger.Debugw(context.Background(), "metric provider metadata missing", "pluginID", pluginID)
			continue
		}
		_, supportsConnections := c.clients[pluginID].(metric.ProviderConfiguration)
		result = append(result, MetricProviderSummary{
			PluginID:            pluginID,
			ProviderID:          info.ID,
			Name:                info.Name,
			Icon:                info.Icon,
			Description:         info.Description,
			Handlers:            c.handlerMap[pluginID],
			SupportsConnections: supportsConnections,
		})
	}
	return result
}

// ================================ Querying ================================ //

//nolint:nonamedreturns // The deferred span records the returned error.
func (c *controller) Query(
	ctx context.Context,
	pluginID, connectionID string,
	req metric.QueryRequest,
) (_ *metric.QueryResponse, retErr error) {
	ctx, span := tracer.Start(ctx, "metric.Query")
	defer finishOp(span, &retErr)
	span.SetAttributes(
		attribute.String("plugin_id", pluginID),
		telemetryutil.ConnectionID(connectionID),
		telemetryutil.KindClass(req.ResourceKey),
	)
	if req.Reference != nil {
		if c.uiReferenceAdmitter == nil {
			return nil, resourcev2.NewError("UNSUPPORTED", "Resource reference admission is unavailable.")
		}
		if req.Route == nil || req.Route.Connection != connectionID {
			return nil, resourcev2.NewError("INVALID_REQUEST", "Resource route does not match the selected connection.")
		}
		admitted, err := c.uiReferenceAdmitter(ctx, "metric.Query", pluginID, *req.Route, *req.Reference)
		if err != nil {
			return nil, err
		}
		ctx = admitted
	}

	c.mux.RLock()
	client, ok := c.clients[pluginID]
	c.mux.RUnlock()
	if !ok {
		err := apperror.PluginNotFound(pluginID)
		telemetryutil.RecordError(span, err)
		return nil, err
	}

	pc, err := c.getConnectedCtx(ctx, pluginID, connectionID)
	if err != nil {
		return nil, err
	}
	resp, err := queryLegacyProvider(client, pc, req)
	if err != nil {
		telemetryutil.RecordError(span, err)
		return nil, err
	}
	return resp, nil
}

// ReadResourceMetrics answers one finite reference-bound query. Authorization
// receives the original invocation principal, not a UI wrapper.
//
//nolint:nonamedreturns // The deferred span records the returned error.
func (c *controller) ReadResourceMetrics(
	ctx context.Context, pluginID string, req metric.QueryRequest,
) (_ *metric.QueryResponse, retErr error) {
	ctx, end := startOp(ctx, "metric.ReadResourceMetrics",
		attribute.String("plugin_id", pluginID), attribute.String("resource_type", req.ResourceKey))
	defer end(&retErr)
	if req.Reference == nil || req.Route == nil {
		return nil, resourcev2.NewError("INVALID_REQUEST", "Resource reference and route are required.")
	}
	if c.referenceAdmitter == nil {
		return nil, resourcev2.NewError("UNSUPPORTED", "Resource reference admission is unavailable.")
	}
	ctx, cancel := context.WithTimeout(ctx, resourceMetricsTimeout)
	defer cancel()
	admitted, err := c.referenceAdmitter(ctx, "metric.Query", pluginID, *req.Route, *req.Reference)
	if err != nil {
		return nil, err
	}
	c.mux.RLock()
	client, ok := c.clients[pluginID]
	c.mux.RUnlock()
	if !ok {
		return nil, apperror.PluginNotFound(pluginID)
	}
	pc, err := c.getConnectedCtx(admitted, pluginID, req.Route.Connection)
	if err != nil {
		return nil, err
	}
	return queryLegacyProvider(client, pc, req)
}

//nolint:nonamedreturns // The deferred span records the returned error.
func (c *controller) QueryAll(
	ctx context.Context,
	connectionID string, req metric.QueryRequest,
) (_ map[string]*metric.QueryResponse, retErr error) {
	ctx, span := tracer.Start(ctx, "metric.QueryAll")
	defer finishOp(span, &retErr)
	span.SetAttributes(
		telemetryutil.ConnectionID(connectionID),
		telemetryutil.KindClass(req.ResourceKey),
	)

	c.mux.RLock()
	pluginIDs, ok := c.resourceIndex[req.ResourceKey]
	c.mux.RUnlock()

	if !ok || len(pluginIDs) == 0 {
		return nil, nil
	}

	results := make(map[string]*metric.QueryResponse)
	var mu sync.Mutex
	var wg sync.WaitGroup
	var referenceErr error

	for _, pluginID := range pluginIDs {
		wg.Add(1)
		go func(pid string) {
			defer wg.Done()
			resp, err := c.Query(ctx, pid, connectionID, req)
			if err != nil {
				if req.Reference != nil {
					mu.Lock()
					if referenceErr == nil {
						referenceErr = err
					}
					mu.Unlock()
				}
				c.logger.Warnw(ctx, "error querying metric provider", "pluginID", pid, "errorClass", telemetryutil.ErrorClass(err))
				return
			}
			mu.Lock()
			results[pid] = resp
			mu.Unlock()
		}(pluginID)
	}

	wg.Wait()
	// A denied or failed reference-bearing operation is not successful partial
	// metric availability. Preserve ordinary nonresource aggregation behavior.
	if referenceErr != nil {
		return nil, referenceErr
	}
	return results, nil
}

// ================================ Streaming ================================ //

//nolint:gocognit,nonamedreturns // Admission and lifecycle share a deferred error span.
func (c *controller) Subscribe(
	ctx context.Context, pluginID, connectionID string, req SubscribeRequest,
) (_ string, retErr error) {
	ctx, span := tracer.Start(ctx, "metric.Subscribe")
	defer finishOp(span, &retErr)
	subscriptionID := uuid.NewString()
	wireID := uuid.NewString()
	span.SetAttributes(attribute.String("plugin_id", pluginID), telemetryutil.ConnectionID(connectionID),
		telemetryutil.KindClass(req.ResourceKey),
		attribute.String("subscription_id", subscriptionID))
	input := metric.StreamInput{
		SubscriptionID: wireID, Command: metric.StreamCommandSubscribe,
		ResourceKey: req.ResourceKey, ResourceID: req.ResourceID, ResourceNamespace: req.ResourceNamespace,
		ResourceData: req.ResourceData, Reference: req.Reference, Route: req.Route,
		MetricIDs: req.MetricIDs, Interval: req.Interval, Params: req.Params,
	}
	if req.Reference != nil {
		if c.uiReferenceAdmitter == nil {
			return "", apperror.ForResource(resourcev2.NewError("UNSUPPORTED", "Resource reference admission is unavailable."), subscriptionID)
		}
		if req.Route == nil || req.Route.Connection != connectionID {
			return "", apperror.ForResource(resourcev2.NewError("INVALID_REQUEST", "Resource route does not match the selected connection."), subscriptionID)
		}
		admitted, err := c.uiReferenceAdmitter(ctx, "metric.Subscribe", pluginID, *req.Route, *req.Reference)
		if err != nil {
			return "", err
		}
		revision, ok := resourcev2.CatalogRevisionFromContext(admitted)
		if !ok || revision == "" {
			return "", apperror.ForResource(resourcev2.NewError("UNSUPPORTED", "Resource catalog admission is unavailable."), subscriptionID)
		}
		ctx = admitted
		input.CatalogRevision = revision
	}
	// Admit the complete canonical frame before it can affect the shared lane.
	if err := metric.ValidateStreamInput(input); err != nil {
		return "", apperror.ForResource(err, subscriptionID)
	}
	if req.Route != nil && req.Route.Connection != connectionID {
		return "", apperror.ForResource(resourcev2.NewError("INVALID_REQUEST", "Metric route does not match the selected connection."), subscriptionID)
	}
	state, err := c.ensureStream(ctx, pluginID, connectionID)
	if err != nil {
		var missing *apperror.AppError
		if errors.As(err, &missing) && missing != nil && missing.Type == apperror.TypePluginNotFound {
			classified := *missing
			classified.RequestID = subscriptionID
			return "", &classified
		}
		return "", apperror.ForResource(err, subscriptionID)
	}
	c.mux.Lock()
	if c.streams[state.key] != state || c.streamBlocked[state.key] > 0 {
		c.mux.Unlock()
		return "", apperror.ForResource(profileChangingError(), subscriptionID)
	}
	c.subscriptions[subscriptionID] = subscriptionIndex{stream: state, wireID: wireID}
	state.wireSubscriptions[wireID] = subscriptionID
	c.mux.Unlock()
	select {
	case state.input <- input:
		select {
		case <-state.done:
			c.forgetInterest(subscriptionID, wireID, state)
			return "", apperror.ForResource(closedStreamError(), subscriptionID)
		default:
			return subscriptionID, nil
		}
	case <-state.done:
		c.forgetInterest(subscriptionID, wireID, state)
		return "", apperror.ForResource(closedStreamError(), subscriptionID)
	}
}

//nolint:nonamedreturns // The deferred span records the returned error.
func (c *controller) Unsubscribe(subscriptionID string) (err error) {
	_, end := startOp(context.Background(), "metric.Unsubscribe", attribute.String("session_id", subscriptionID))
	defer end(&err)
	c.mux.Lock()
	sub, ok := c.subscriptions[subscriptionID]
	if ok {
		delete(c.subscriptions, subscriptionID)
		delete(sub.stream.wireSubscriptions, sub.wireID)
	}
	c.mux.Unlock()
	if !ok {
		missing := apperror.SessionNotFound(subscriptionID)
		missing.RequestID = uuid.NewString()
		return missing
	}
	// No blocking send holds the controller lock and no input channel is closed
	// beneath senders. Retirement always releases this wait.
	select {
	case <-sub.stream.done:
		return apperror.ForResource(closedStreamError(), uuid.NewString())
	default:
	}
	select {
	case sub.stream.input <- metric.StreamInput{SubscriptionID: sub.wireID, Command: metric.StreamCommandUnsubscribe}:
		return nil
	case <-sub.stream.done:
		return apperror.ForResource(closedStreamError(), uuid.NewString())
	}
}
