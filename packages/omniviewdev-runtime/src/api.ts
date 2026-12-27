// Handwritten resource boundaries hide generated transport DTOs from consumers.
export * as ExecClient from './exec';
export * as NetworkerClient from './networker';
export * as PluginManager from './bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/servicewrapper';
export * as ResourceClient from './resource/v2/client';
export { QueryLeaseObserver } from './resource/v2/query-observer';
export type { ObserverAction, ObserverSnapshot } from './resource/v2/query-observer';
// The key of an address, the bytes Go writes for it, and the address a key names: the one key function of a window (`HostRecord.addressKey` and a hub `Resource.addressKey` are the same bytes).
export { addressKey, addressOfKey } from './resource/v2/addressKey';
// Opening the page that shows a resource: `openResource` asks the window, and the window says how it opens one with `provideResourceOpener` (the host calls it once, when it has its plugins and its tabs).
export { openResource, provideResourceOpener } from './ui/openResource';
export type { OpenedResource, ResourceOpener } from './ui/openResource';
export * as GraphQueryClient from './resource/v2/graph-query-client';
export * as GraphHistoryAdminClient from './resource/v2/graph-history-admin-client';
export * as PluginGraphClient from './resource/v2/plugin-graph-client';
export { withCurrentAuthority } from './resource/v2/graph-history-authority';
export type { AuthorityClient, Cancellable, GraphHistoryReads, ResolvedAuthority } from './resource/v2/graph-history-authority';
// The reads of the graph history that a window makes, built once: `GraphQueryClient`'s calls with the authority that is current applied.
export { createGraphReads } from './resource/v2/graph-reads';
export type { GraphReads } from './resource/v2/graph-reads';
// The host's own sections read the graph hub through a binding, with every read and the window's own answer (its links, its stubs, its detail). That hook is not exported through `ui/v2`. A plugin's page reads four reads of its own plugin through `useBinding`
// (`PluginGraphBinding`), which the host narrows: the plugin name on such a binding is an attribution and no proof, and `useBinding` refuses a graph binding outside a plugin's page.
export { useGraphBinding } from './viewdata/useGraphBinding';
export type { GraphData } from './viewdata/useGraphBinding';
// The host's surfaces tell the bindings that are drawn in them whether their panel is shown (the host closes the view of a panel that stays hidden). It is no part of `ui/v2`: the signal comes from the surface that knows where a panel is.
export { PanelVisibility, usePanelVisible } from './context/visibility/PanelVisibilityContext';
export type { GraphAnswers, GraphBinding, GraphFeed, GraphFeedRead, GraphRead, GraphRequests } from './viewdata/binding';
// The envelope of the answer to a statement, version 3, read into what a window draws: the one parser of it (`@omniviewdev/runtime/api`, for the host's own pages), which reads the files that the hub's own tests pin.
export { boundsIn, ENVELOPE_VERSION, instantOfWire, readEnvelope } from './resource/v2/statement-envelope';
export type { Bound, Cell, Column, Envelope, EnvelopeEdge, EnvelopeNode, EnvelopePopulation, Meta as EnvelopeMeta } from './resource/v2/statement-envelope';
// What a window and a plugin share of drawing the history's graph: the scene of a neighbourhood, the rows and comparisons of the versions of a resource, and what a read made again does with what a page holds. The names `@omniviewdev/runtime/ui/v2` serves a plugin.
export * from './graph';
export * as SettingsService from './bindings/github.com/omniviewdev/omniview/backend/pkg/settings/binding';
export type { AppearanceSnapshot, ConnectionResult } from './bindings/github.com/omniviewdev/omniview/backend/pkg/settings/models';
export * as HostProfiling from './bindings/github.com/omniviewdev/omniview/internal/profiling/servicewrapper';
export * as ProcessInventory from './bindings/github.com/omniviewdev/omniview/internal/processinfo/service';
export type { Process as InventoryProcess } from './bindings/github.com/omniviewdev/omniview/internal/processinfo/models';
export * as UiInspection from './bindings/github.com/omniviewdev/omniview/internal/uiinspection/service';
// The MCP relay binding is deliberately not exported: this module is shared with plugins, and the
// relay manages policy and can copy its bearer token. See ui/hooks/mcp/hostRelayClient.ts.
export * as UtilsClient from './bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/utils/client';
export * as DiagnosticsClient from './bindings/github.com/omniviewdev/omniview/backend/diagnostics/diagnosticsclient';
export * as TelemetryClient from './bindings/github.com/omniviewdev/omniview/internal/telemetry/telemetrybinding';
export * as LogsClient from './logs';
export * as MetricClient from './metric';
// The finite metric hooks of the host's own graph. Not part of `ui/v2`: a plugin reads signals.
export { useMetricCatalog, useMetricObservation } from './hooks/metric/useMetricObservation';
export type { MetricObservation, PreparedMetricResult, UseMetricCatalogOptions } from './hooks/metric/useMetricObservation';
export { useGraphSignalDemand } from './hooks/metric/useGraphSignalDemand';
export type { GraphSignalSubject } from './hooks/metric/useGraphSignalDemand';
export type { MetricCatalog, MetricSource, MetricTarget, PreparedMetricUnit } from './hooks/metric/types';
export * as DataClient from './bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/data/servicewrapper';
export * as WindowClient from './bindings/github.com/omniviewdev/omniview/backend/window/service';
export * as ExtensionDiagnosticsClient from './bindings/github.com/omniviewdev/omniview/backend/extensiondiagnostics/host/service';
export * as Diagnostics from './bindings/github.com/omniviewdev/omniview/internal/diagnostics/host/service';
export type { Snapshot, Metric, MetricDescriptor, Capture, CaptureSummary, Comparison, Catalog as DiagnosticsCatalog, Health as DiagnosticsHealth } from './bindings/github.com/omniviewdev/omniview/internal/diagnostics/models';

export * as DevServerManager from './bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/devserver/servicewrapper';
export * as PluginLogManager from './bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/pluginlog/servicewrapper';

export * from './bindings/github.com/omniviewdev/omniview/appservice';
export { ExternalURLRefusedError, openExternalURL } from './openExternal';
// The host's window installs its own span recorder once and seals it before any plugin loads (ui-next/telemetry/start.ts). Not part of `ui/v2`: a plugin never reaches either.
export { reportFrontendRecorderAttempt, sealFrontendSpanRecorder, setFrontendSpanRecorder } from './telemetry/frontendSpans';
export type { FrontendRecorderAttempt, FrontendSpanRecorder } from './telemetry/frontendSpans';
