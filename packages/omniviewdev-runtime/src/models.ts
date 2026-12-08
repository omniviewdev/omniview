export * from './bindings/github.com/omniviewdev/omniview/models';
export {
  Capability as PluginCapability,
  Connection,
  ConnectionAutoConnect,
  ConnectionAutoConnectRetry,
  ConnectionAutoConnectTrigger,
  ConnectionLifecycle,
  ConnectionStatus,
  ConnectionStatusCode,
} from './bindings/github.com/omniviewdev/plugin-sdk/pkg/types/models';
export { PluginInfo } from './bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/types/models';
export * from './bindings/github.com/omniviewdev/plugin-sdk/pkg/config/models';
export * from './resource/v2/domain';
export * from './resource/v2/ancillary';
export * from './resource/v2/host';
export * from './resource/v2/graph';
export * from './resource/v2/graph-history';
export * as ResourceQuery from './resource/v2/query';
export * as QueryLease from './resource/v2/query-lease';
export type { SourceSessionState, SourceMode, SourceContinuity, SourceCoverage } from './types/source';
export type { LogSessionRequest } from './logs';
export type { MetricQueryRequest, SubscribeRequest } from './metric';
export type { PortForwardSessionRequest, ResourcePortForwardTarget } from './networker';

// exec: selectively re-export to avoid Handler/ActionTargetBuilder collisions
// with logs and metric packages. The UI only uses exec's Handler.
export {
  ActionTargetBuilder,
  Handler,
  Session,
  SessionOptions,
} from './bindings/github.com/omniviewdev/plugin-sdk/pkg/v1/exec/models';

// logs: re-export everything except Handler and ActionTargetBuilder (collide with exec)
export {
  LogSession,
  LogSessionOptions,
  LogSessionStatus,
  LogSource,
  LogStreamCommand,
} from './bindings/github.com/omniviewdev/plugin-sdk/pkg/v1/logs/models';

// metric: re-export everything except Handler (collides with exec)
export {
  AggregateValue,
  ColorRange,
  CurrentValue,
  DataPoint,
  MetricDescriptor,
  MetricResult,
  MetricShape,
  MetricUnit,
  QueryResponse,
  TimeSeries,
} from './bindings/github.com/omniviewdev/plugin-sdk/pkg/v1/metric/models';
export {
  MetricSourceRef,
  FiniteMetricDescriptor,
  ResourceMetricTarget,
  ResourceMetricPoint,
  ResourceMetricResult,
  ResourceMetricsResponse,
  ResourceMetricsCatalog,
  MetricDefinition,
  MetricOwnerCatalog,
  MetricScopeField,
  MetricDefinitionOverride,
  MetricFieldBinding,
  MetricFieldTransform,
  MetricBinding,
  MetricSourceDefaults,
  MetricViewSourceSelection,
  ProviderConnection,
  ProviderConnectionInput,
  MetricDataSource,
  MetricValidationIssue,
  MetricValidationResult,
  MetricDiscoveryRequest,
  MetricDiscoveryResult,
} from './bindings/github.com/omniviewdev/plugin-sdk/pkg/v1/metric/models';
export {
  MetricsObservationSpec,
  MetricsObservationSnapshot,
  OpenMetricsObservationRequest,
  MetricViewPreferences,
  ResourceMetricsCatalogRequest,
} from './bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/metric/models';

// networker: re-export everything except Connection (collides with types)
export {
  FindPortForwardSessionRequest,
  PortForwardConnectionType,
  PortForwardProtocol,
  PortForwardSession,
  PortForwardSessionEncryption,
  SessionState,
} from './bindings/github.com/omniviewdev/plugin-sdk/pkg/v1/networker/models';

export * from './bindings/github.com/omniviewdev/plugin-sdk/settings/models';

// devserver: re-export everything except LogEntry (collides with pluginlog)
export {
  DevProcessStatus,
  LifecycleStage,
  DevServerMode,
  DevServerProblemsPayload,
  DevServerState,
  LogEntry as DevServerLogEntry,
  Problem as DevServerProblem,
} from './bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/devserver/models';

// pluginlog: only LogEntry remains (re-aliased to avoid collision with devserver)
export {
  LogEntry as PluginLogEntry,
} from './bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/pluginlog/models';

export * from './bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/ui/models';

// ---------------------------------------------------------------------------
// Namespace exports (back-compat with the Wails v2 bindings)
//
// Plugins are compiled against the published runtime, which exposed the Go
// packages as namespaces (`types.Connection`, `exec.SessionOptions`, ...). The
// v3 bindings are one module per package with flat exports, so the host has to
// keep handing plugins the namespace objects or their imports resolve to
// undefined at runtime.
// ---------------------------------------------------------------------------
export * as types from './compat/types';
export * as config from './bindings/github.com/omniviewdev/plugin-sdk/pkg/config/models';
export * as exec from './bindings/github.com/omniviewdev/plugin-sdk/pkg/v1/exec/models';
export * as logs from './bindings/github.com/omniviewdev/plugin-sdk/pkg/v1/logs/models';
export * as metric from './bindings/github.com/omniviewdev/plugin-sdk/pkg/v1/metric/models';
export * as networker from './bindings/github.com/omniviewdev/plugin-sdk/pkg/v1/networker/models';
export * as settings from './bindings/github.com/omniviewdev/plugin-sdk/settings/models';
export * as devserver from './bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/devserver/models';
export * as pluginlog from './bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/pluginlog/models';
export * as mcprelay from './bindings/github.com/omniviewdev/omniview/internal/mcprelay/models';
export * as registry from './bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/registry/models';
export * as ui from './bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/ui/models';
export * as utils from './bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/utils/models';
export * as terminal from './bindings/github.com/omniviewdev/omniview/backend/pkg/terminal/models';
export * as time from './bindings/time/models';
export * as window from './bindings/github.com/omniviewdev/omniview/backend/window/models';
