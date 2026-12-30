// The page's telemetry names, taken from the constants that telemetry-codegen generates from `telemetry/registry.yaml`
// (`task telemetry:gen`, checked by `task check:telemetry`). The host's IngestFrontend validates every record against the
// same registry: a name or attribute that is not declared there is refused or dropped, so nothing here is a literal.

import {
  Attr,
  ErrorTypeValues,
  Event,
  Metric,
  Metrics,
  OpDomainValues,
  OutcomeValues,
  Span,
  UIErrorTypeValues,
  UISurfaceValues,
  type ErrorSource as RegistryErrorSource,
  type ErrorType as RegistryErrorType,
  type OpDomain as RegistryOpDomain,
  type Outcome as RegistryOutcome,
  type QueryCategory as RegistryQueryCategory,
  type UIErrorType,
  type UISurface,
} from '../../telemetry/gen/ts/telemetry.gen';

export const ATTR = {
  OP_DOMAIN: Attr.OpDomain,
  OP_NAME: Attr.OpName,
  OUTCOME: Attr.Outcome,
  ERROR_TYPE: Attr.ErrorType,
  UI_ERROR_TYPE: Attr.UIErrorType,
  UI_SURFACE: Attr.UISurface,
  /** On a plugin's own records only (`plugin.<id>.*`, `forPlugin`): the host's IngestFrontend refuses it on any other name. */
  PLUGIN_ID: Attr.PluginID,
  /** The plugin the host attributes a host record to (an error caught in a placement, a long frame of its script). */
  ATTRIBUTED_PLUGIN: Attr.PluginIDSnake,
  INTERACTION_TYPE: Attr.UIInteractionType,
  MEASURE_SOURCE: Attr.UIMeasureSource,
  REFRESH_CLASS: Attr.DisplayRefreshClass,
  ERROR_SOURCE: Attr.ErrorSource,
  ERROR_FINGERPRINT: Attr.ErrorFingerprint,
  ERROR_MESSAGE: Attr.ErrorMessage,
  SAMPLING_REASON: Attr.SamplingReason,
  TELEMETRY_COMPONENT: Attr.TelemetryComponent,
  TELEMETRY_REASON: Attr.TelemetryReason,
  TELEMETRY_OVERFLOW: Attr.TelemetryOverflow,
  PROPAGATION: Attr.TracePropagation,
  QUERY_CATEGORY: Attr.QueryCategory,
} as const;

/** Data class `local` (contract 5): the hub keeps these in the local store and never uploads them. */
export const LOCAL = {
  ERROR_RAW_MESSAGE: Attr.ErrorRawMessage,
  ERROR_RAW_STACK: Attr.ErrorRawStack,
  ERROR_COMPONENT_STACK: Attr.ErrorComponentStack,
} as const;

/** `omniview.op.domain`; `other` is a binding the allow-list does not place. */
export const OP_DOMAINS = OpDomainValues;
export type OpDomain = RegistryOpDomain;

export const OUTCOMES = OutcomeValues;
export type Outcome = RegistryOutcome;

/** `error.type`: the host's `Classify(err)` classes. */
export const ERROR_TYPES = ErrorTypeValues;
export type ErrorType = RegistryErrorType;

/** `omniview.ui.error.type`: the class of an error thrown in the page. */
export const UI_ERROR_TYPES = UIErrorTypeValues;
export type UiErrorType = UIErrorType;

/** `omniview.error.source`. */
export type ErrorSource = RegistryErrorSource;

/** `omniview.ui.surface`: route surfaces of ui-next. The host maps its route to one of these; unknown is `other`. */
export const UI_SURFACES = UISurfaceValues;
export type UiSurface = UISurface;

/** `omniview.query.category`: the closed category of a failed query's key (queryFailure.ts). */
export type QueryCategory = RegistryQueryCategory;

export const SPAN = { INTERACTION: Span.UIInteraction, BINDING: Span.BindingCall } as const;

export const EVENT = { UI_ERROR: Event.UIError } as const;

export const METRIC = {
  BINDING_DURATION: Metric.BindingDuration,
  FRAME_DURATION: Metric.UIFrameDuration,
  LONG_FRAME_COUNT: Metric.UILongFrameCount,
  INTERACTION_LATENCY: Metric.UIInteractionLatency,
  UI_ERROR_COUNT: Metric.UIErrorCount,
  QUERY_FAILURE: Metric.UIQueryFailure,
  TELEMETRY_DROPPED: Metric.TelemetryDropped,
  TELEMETRY_SELF: Metric.TelemetrySelfDuration,
  PROPAGATION_MISS: Metric.TelemetryPropagationMiss,
  PLUGIN_REJECTED: Metric.TelemetryPluginRejected,
} as const;

export type MetricDef = {
  readonly instrument: 'histogram' | 'counter';
  readonly unit: string;
  readonly bounds?: readonly number[];
};

/**
 * The page's metrics with their registry instrument, unit and buckets. The host refuses a histogram whose bounds are not the registry's
 * buckets exactly, so they are read from the generated module, never written here. Only counters and histograms are aggregated in the page.
 */
export const METRICS: Readonly<Record<string, MetricDef>> = Object.freeze(
  Object.fromEntries(
    Object.values(METRIC).flatMap((name): Array<[string, MetricDef]> => {
      const info = Metrics[name];
      if (info.instrument === 'histogram') {
        return [[name, { instrument: 'histogram', unit: info.unit, bounds: info.buckets ?? [] }]];
      }

      if (info.instrument === 'counter') {
        return [[name, { instrument: 'counter', unit: info.unit }]];
      }

      return [];
    }),
  ),
);

/** Long frame threshold (contract 7). */
export const LONG_FRAME_MS = 50;

/** Span/event name prefixes a plugin may never declare: they belong to the host. */
export const HOST_RESERVED_PREFIXES = [
  'omniview.',
  'ui.',
  'binding.',
  'frontend.',
  'telemetry.',
] as const;

/** The plugin id shape the host's IngestFrontend accepts for `plugin_id` (`frontendIDPattern`); a record with any other value is refused whole. */
const PLUGIN_ID_RE = /^[a-z0-9][a-z0-9._-]{0,63}$/;

export function isPluginId(value: unknown): value is string {
  return typeof value === 'string' && PLUGIN_ID_RE.test(value);
}

export function inEnum<T extends string>(values: readonly T[], v: unknown, fallback: T): T {
  return typeof v === 'string' && (values as readonly string[]).includes(v) ? (v as T) : fallback;
}
