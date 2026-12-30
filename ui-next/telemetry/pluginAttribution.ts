// Plugin frontends never see the host recorder. Each plugin gets a scoped `PluginTelemetry` from the host's module
// loader when its page loads (`telemetry()` on its owner runtime, plugins/loader/importBundle.ts), which:
//  - stamps `omniview.plugin.id` from the loader's own record of which plugin it loaded (the plugin cannot set or
//    override it: any `omniview.*` key it passes is dropped);
//  - accepts only the span, event and metric names the `telemetry.ui` block of the plugin's manifest declares
//    (plugin-sdk `config.UITelemetrySpec`, plans/03 section 2.13), exported under `plugin.<id>.<name>` so no plugin can
//    collide with a host name or another plugin; attributes are the declared `plugin.*` keys, and each value must match its
//    declared enum / int range / bool (no free strings: plugin text never becomes telemetry);
//  - rate-limits per plugin (token bucket, host-capped);
//  - parents plugin spans on the active context, so a plugin's work joins the interaction that caused it.
//
// The host validated the block when it loaded the plugin (and dropped an invalid one, so the page gets none). The page
// checks it again here, entry by entry: a declaration it cannot use is left out, and recording under it is `undeclared`.
//
//
// The runtime recorder (`setFrontendSpanRecorder`) is the runtime's own sealable slot (packages/omniviewdev-runtime/src/telemetry/frontendSpans.ts):
// the window installs `adaptRuntimeSpans` into it and seals it (telemetry/start.ts). `ui/v2` does not export the setter; a later call changes nothing and is counted.

import type { FrontendSpanRecorder } from '@omniviewdev/runtime/api';
import { wrapBinding, type BindingTracerOptions } from './bindingTracer';
import type { PluginTelemetry, PluginTelemetrySpan } from '@omniviewdev/runtime/ui/v2';
import type { Attrs, AttrValue, Clock, Recorder } from './types';
import { ATTR, isPluginId, METRIC } from './registry';
import type { MetricDef } from './registry';
import type { ContextManager, IdGenerator, TraceContext } from './traceContext';

/** One declared attribute, as the manifest has it: `key` is the recorded key and starts with `plugin.`. */
export type ManifestAttribute = {
  readonly key: string;
  readonly type: string;
  readonly values?: readonly string[] | null;
  readonly min?: number | null;
  readonly max?: number | null;
};

/** One declared span or event: a name relative to `plugin.<id>.`. */
export type ManifestDeclaration = {
  readonly name: string;
  readonly attributes?: readonly ManifestAttribute[] | null;
};

/** One declared metric. Unit is a short UCUM unit (`1` when absent). A histogram without bounds gets the default bounds of its unit. */
export type ManifestMetric = ManifestDeclaration & {
  readonly instrument: string;
  readonly unit?: string | null;
  readonly bounds?: readonly number[] | null;
};

/** The manifest's `telemetry.ui` block (plugin-sdk `config.UITelemetrySpec`, plans/03 section 2.13), as the host's inventory gives it. */
export type PluginTelemetryManifest = {
  readonly spans?: readonly ManifestDeclaration[] | null;
  readonly metrics?: readonly ManifestMetric[] | null;
  readonly events?: readonly ManifestDeclaration[] | null;
};

/** The host's own limit on a plugin's rate: never the manifest's to set. */
export type PluginRate = { readonly perSecond: number; readonly burst: number };

/** The whole telemetry surface a plugin frontend gets: the type `@omniviewdev/runtime/ui/v2` gives it. */
export type { PluginTelemetry };

export type RejectReason = 'undeclared' | 'bad_attribute' | 'rate_limited' | 'disabled_manifest';

export type PluginHost = {
  readonly recorder: Recorder;
  readonly clock: Clock;
  readonly contexts: ContextManager;
  readonly ids: IdGenerator;
  readonly enabled: () => boolean;
  /**
   * Bumped each time collection switches off. A span records only if it is unchanged at `end()`, so a span begun before
   * an off → on switch does not record under the new enabled period (bindingTracer's fence).
   */
  readonly epoch?: () => number;
  /** Registers a plugin metric with the aggregator (exported name → def). */
  readonly defineMetric: (name: string, def: MetricDef) => void;
  /** Host cap on any plugin's rate. */
  readonly maxPerSecond?: number;
  readonly maxBurst?: number;
};

// The manifest's grammar (plugin-sdk pkg/config/telemetry.go), checked again on the page.
const NAME_RE = /^[a-z][a-z0-9_]*(?:\.[a-z0-9_]+){0,5}$/;
const NAME_MAX = 64;
const ENUM_VALUE_RE = /^[a-z0-9][a-z0-9_.+-]{0,63}$/;
const ENUM_VALUES_MAX = 32;
const ATTRIBUTES_MAX = 16;
const DECLARATIONS_MAX = 64;
const BOUNDS_MAX = 20;
const UNIT_RE = /^(?:1|%|ms|s|By|\{[a-z_]{1,32}\})$/;
const ATTRIBUTE_PREFIX = 'plugin.';
// The host's plugin id shape (`frontendIDPattern`) without `.`: names are `plugin.<id>.<name>` and a name may hold dots, so a
// dotted id would make two plugins' names collide (`a` + `b.work` and `a.b` + `work`). No plugin id in use has a dot.
const ID_RE = /^[a-z0-9][a-z0-9_-]{0,63}$/;

/**
 * A histogram's bounds when its manifest gives none, by unit. `ms` and `s` follow the host registry's latency buckets
 * (`omniview.plugin.load_duration`); a count (`1` or `{annotation}`) the same 1-2-5 series.
 */
export const DEFAULT_BOUNDS: Readonly<Record<string, readonly number[]>> = Object.freeze({
  ms: Object.freeze([1, 2, 5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000, 10000, 30000]),
  s: Object.freeze([0.001, 0.002, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30]),
  By: Object.freeze([256, 1024, 4096, 16384, 65536, 262144, 1048576, 4194304, 16777216, 67108864]),
  '%': Object.freeze([1, 5, 10, 25, 50, 75, 90, 95, 99, 100]),
  '1': Object.freeze([1, 2, 5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000, 10000]),
});

/** The default bounds of a unit: an `{annotation}` counts things, like `1`. */
export const defaultBounds = (unit: string): readonly number[] =>
  DEFAULT_BOUNDS[unit] ?? DEFAULT_BOUNDS['1'];

type AttrSpec =
  | { readonly type: 'enum'; readonly values: readonly string[] }
  | { readonly type: 'int'; readonly min: number; readonly max: number }
  | { readonly type: 'bool' };

type Declared = { readonly attributes: ReadonlyMap<string, AttrSpec> };
type DeclaredHistogram = Declared & { readonly unit: string; readonly bounds: readonly number[] };

/** The declarations the page records under, keyed by relative name; attributes keyed by their full `plugin.*` key. */
type Declarations = {
  readonly spans: ReadonlyMap<string, Declared>;
  readonly events: ReadonlyMap<string, Declared>;
  readonly counters: ReadonlyMap<string, Declared & { readonly unit: string }>;
  readonly histograms: ReadonlyMap<string, DeclaredHistogram>;
};

/** A relative name: the page's grammar, and not under a host prefix (the host prepends `plugin.<id>.`). */
function declaredName(name: unknown): name is string {
  if (typeof name !== 'string' || name.length > NAME_MAX || !NAME_RE.test(name)) {
    return false;
  }

  const first = name.split('.', 1)[0];
  return first !== 'plugin' && first !== 'omniview';
}

const list = <T>(value: readonly T[] | null | undefined, max: number): readonly T[] =>
  Array.isArray(value) ? value.slice(0, max) : [];

function attributeSpec(a: ManifestAttribute): AttrSpec | undefined {
  switch (a.type) {
    case 'enum': {
      const values = a.values;
      if (
        !Array.isArray(values) ||
        values.length === 0 ||
        values.length > ENUM_VALUES_MAX ||
        new Set(values).size !== values.length ||
        !values.every((v) => typeof v === 'string' && ENUM_VALUE_RE.test(v))
      ) {
        return undefined;
      }

      return Object.freeze({ type: 'enum', values: Object.freeze([...values]) });
    }

    case 'int': {
      const { min, max } = a;
      // A safe integer is within ±(2^53-1), the SDK's bound.
      if (
        typeof min !== 'number' ||
        typeof max !== 'number' ||
        !Number.isSafeInteger(min) ||
        !Number.isSafeInteger(max) ||
        min > max
      ) {
        return undefined;
      }

      return Object.freeze({ type: 'int', min, max });
    }

    case 'bool':
      return Object.freeze({ type: 'bool' });
    default:
      return undefined;
  }
}

/** A declaration's attributes, or undefined when one of them is unusable: the page then leaves the whole declaration out. */
function attributesOf(
  attributes: readonly ManifestAttribute[] | null | undefined,
): ReadonlyMap<string, AttrSpec> | undefined {
  if (Array.isArray(attributes) && attributes.length > ATTRIBUTES_MAX) {
    return undefined;
  }

  const out = new Map<string, AttrSpec>();
  for (const a of list(attributes, ATTRIBUTES_MAX)) {
    if (
      typeof a !== 'object' ||
      a === null ||
      typeof a.key !== 'string' ||
      !a.key.startsWith(ATTRIBUTE_PREFIX) ||
      !declaredName(a.key.slice(ATTRIBUTE_PREFIX.length)) ||
      out.has(a.key)
    ) {
      return undefined;
    }

    const spec = attributeSpec(a);
    if (!spec) {
      return undefined;
    }

    out.set(a.key, spec);
  }

  return out;
}

function boundsOf(
  bounds: readonly number[] | null | undefined,
  unit: string,
): readonly number[] | undefined {
  if (bounds === undefined || bounds === null || (Array.isArray(bounds) && bounds.length === 0)) {
    return defaultBounds(unit);
  }

  if (
    !Array.isArray(bounds) ||
    bounds.length > BOUNDS_MAX ||
    !bounds.every(
      (b, i) => typeof b === 'number' && Number.isFinite(b) && (i === 0 || b > bounds[i - 1]),
    )
  ) {
    return undefined;
  }

  return Object.freeze([...bounds]);
}

/**
 * The manifest's `telemetry.ui` block as the page records under it. Each entry is checked again (the host validated the
 * block at load): one the page cannot use is left out, so recording under its name is `undeclared`; the first of two
 * entries with one name wins.
 */
export function declarationsOf(manifest: PluginTelemetryManifest | null | undefined): Declarations {
  const spans = new Map<string, Declared>();
  const events = new Map<string, Declared>();
  const counters = new Map<string, Declared & { readonly unit: string }>();
  const histograms = new Map<string, DeclaredHistogram>();
  const m = typeof manifest === 'object' && manifest !== null ? manifest : {};

  const declare = (
    into: Map<string, Declared>,
    entries: readonly ManifestDeclaration[] | null | undefined,
  ) => {
    for (const d of list(entries, DECLARATIONS_MAX)) {
      if (typeof d !== 'object' || d === null || !declaredName(d.name) || into.has(d.name)) {
        continue;
      }

      const attributes = attributesOf(d.attributes);
      if (attributes) {
        into.set(d.name, Object.freeze({ attributes }));
      }
    }
  };

  declare(spans, m.spans);
  declare(events, m.events);
  for (const d of list(m.metrics, DECLARATIONS_MAX)) {
    // Counters and histograms share one name space in the aggregator.
    if (
      typeof d !== 'object' ||
      d === null ||
      !declaredName(d.name) ||
      counters.has(d.name) ||
      histograms.has(d.name)
    ) {
      continue;
    }

    const unit = d.unit === undefined || d.unit === null || d.unit === '' ? '1' : d.unit;
    const attributes = attributesOf(d.attributes);
    if (!attributes || typeof unit !== 'string' || !UNIT_RE.test(unit)) {
      continue;
    }

    if (d.instrument === 'counter') {
      if (
        d.bounds === undefined ||
        d.bounds === null ||
        (Array.isArray(d.bounds) && d.bounds.length === 0)
      ) {
        counters.set(d.name, Object.freeze({ attributes, unit }));
      }
    } else if (d.instrument === 'histogram') {
      const bounds = boundsOf(d.bounds, unit);
      if (bounds) {
        histograms.set(d.name, Object.freeze({ attributes, unit, bounds }));
      }
    }
  }

  return { spans, events, counters, histograms };
}

class TokenBucket {
  #tokens: number;
  #last: number;
  readonly #rate: number;
  readonly #burst: number;
  readonly #now: () => number;
  constructor(rate: number, burst: number, now: () => number) {
    this.#rate = rate;
    this.#burst = burst;
    this.#tokens = burst;
    this.#now = now;
    this.#last = now();
  }

  take(): boolean {
    const t = this.#now();
    this.#tokens = Math.min(this.#burst, this.#tokens + ((t - this.#last) / 1000) * this.#rate);
    this.#last = t;
    if (this.#tokens < 1) {
      return false;
    }

    this.#tokens -= 1;
    return true;
  }
}

function checkAttrs(
  declared: Declared,
  attrs: Attrs | undefined,
): Record<string, AttrValue> | undefined {
  const out: Record<string, AttrValue> = {};
  if (!attrs) {
    return out;
  }

  for (const [k, v] of Object.entries(attrs)) {
    if (k.startsWith('omniview.')) {
      continue;
    } // host-owned keys: silently not the plugin's to set

    const spec = declared.attributes.get(k);
    if (!spec) {
      return undefined;
    }

    if (spec.type === 'enum' && !(typeof v === 'string' && spec.values.includes(v))) {
      return undefined;
    }

    if (
      spec.type === 'int' &&
      !(typeof v === 'number' && Number.isInteger(v) && v >= spec.min && v <= spec.max)
    ) {
      return undefined;
    }

    if (spec.type === 'bool' && typeof v !== 'boolean') {
      return undefined;
    }

    out[k] = v;
  }

  return out;
}

const INERT_SPAN: PluginTelemetrySpan = Object.freeze({
  end() {
    /* begun while collection was off */
  },
});

export type PluginStats = { accepted: number; rejected: Partial<Record<RejectReason, number>> };

const DEFAULT_RATE: PluginRate = { perSecond: 20, burst: 100 };

export function createPluginTelemetryFactory(host: PluginHost) {
  const stats = new Map<string, PluginStats>();
  // The handle each plugin holds now. A page loaded again (a new generation, a retry) gets a new handle, and the old one
  // records nothing more.
  const current = new Map<string, symbol>();

  /**
   * Called by the host's module loader, never by plugin code: `pluginId` is the loader's record of what it loaded, and
   * `manifest` the `telemetry.ui` block of that plugin's manifest as the host's inventory gives it. `rate` is the host's.
   */
  function forPlugin(
    pluginId: string,
    manifest: PluginTelemetryManifest | null | undefined,
    rate?: PluginRate,
  ): PluginTelemetry {
    if (!ID_RE.test(pluginId)) {
      throw new Error('invalid plugin id');
    }

    const issue = Symbol(pluginId);
    current.set(pluginId, issue);
    const live = (): boolean => current.get(pluginId) === issue;
    const st: PluginStats = { accepted: 0, rejected: {} };
    stats.set(pluginId, st);
    const d = declarationsOf(manifest);
    const perSecond = Math.min(rate?.perSecond ?? DEFAULT_RATE.perSecond, host.maxPerSecond ?? 50);
    const burst = Math.min(rate?.burst ?? DEFAULT_RATE.burst, host.maxBurst ?? 200);
    const bucket = new TokenBucket(perSecond, burst, () => host.clock.now());
    const prefix = `plugin.${pluginId}.`;
    const stamp = { [ATTR.PLUGIN_ID]: pluginId };

    for (const [name, h] of d.histograms) {
      host.defineMetric(prefix + name, { instrument: 'histogram', unit: h.unit, bounds: h.bounds });
    }

    for (const [name, c] of d.counters) {
      host.defineMetric(prefix + name, { instrument: 'counter', unit: c.unit });
    }

    const reject = (reason: RejectReason): void => {
      st.rejected[reason] = (st.rejected[reason] ?? 0) + 1;
      host.recorder.count(METRIC.PLUGIN_REJECTED, 1, {
        [ATTR.ATTRIBUTED_PLUGIN]: pluginId,
        [ATTR.TELEMETRY_REASON]: reason,
      });
    };

    /** Common gate: enabled, current, declared, rate, attributes. Returns the attributes to record or undefined. */
    const admit = (
      kind: ReadonlyMap<string, Declared>,
      name: string,
      attrs: Attrs | undefined,
    ): Record<string, AttrValue> | undefined => {
      if (!host.enabled() || !live()) {
        return undefined;
      }

      const declared = typeof name === 'string' ? kind.get(name) : undefined;
      if (!declared) {
        reject('undeclared');
        return undefined;
      }

      if (!bucket.take()) {
        reject('rate_limited');
        return undefined;
      }

      const a = checkAttrs(declared, attrs);
      if (!a) {
        reject('bad_attribute');
        return undefined;
      }

      st.accepted++;
      return Object.assign(a, stamp);
    };

    // `parent` is passed by every caller: `undefined` means the span has no parent, never "whatever is active now".
    const recordSpan = (
      name: string,
      attrs: Attrs,
      startMs: number,
      endMs: number,
      failed: boolean,
      parent: TraceContext | undefined,
    ): void => {
      const a = admit(d.spans, name, attrs);
      if (!a) {
        return;
      }

      host.recorder.span({
        name: prefix + name,
        traceId: parent?.traceId ?? host.ids.traceId(),
        spanId: host.ids.spanId(),
        parentSpanId: parent?.spanId,
        startMs,
        endMs: Math.max(startMs, endMs),
        status: failed ? 'error' : 'ok',
        attrs: a,
      });
    };

    const api: PluginTelemetry = {
      pluginId,
      startSpan(name, attrs) {
        if (!host.enabled()) {
          return INERT_SPAN; // begun while off: nothing captured, nothing recorded whenever it ends
        }

        const start = host.clock.now();
        const parent = host.contexts.active()?.ctx; // captured now: the span's parent is what was active when it began
        const epoch = host.epoch?.();
        let ended = false;
        return {
          end(failed, more) {
            if (ended) {
              return;
            }

            ended = true;
            if (host.epoch?.() !== epoch) {
              return; // collection switched off since the span began (and maybe on again): not this period's span
            }

            recordSpan(
              name,
              { ...attrs, ...more },
              start,
              host.clock.now(),
              failed ?? false,
              parent,
            );
          },
        };
      },
      recordSpan: (name, attrs, startMs, endMs, failed) => {
        recordSpan(name, attrs, startMs, endMs, failed, host.contexts.active()?.ctx);
      },
      count(name, inc, attrs) {
        const a = admit(d.counters, name, attrs);
        if (a) {
          host.recorder.count(prefix + name, inc ?? 1, a);
        }
      },
      observe(name, value, attrs) {
        const a = admit(d.histograms, name, attrs);
        if (a) {
          host.recorder.histogram(prefix + name, value, a);
        }
      },
      event(name, attrs) {
        const a = admit(d.events, name, attrs);
        if (a) {
          host.recorder.event(prefix + name, a);
        }
      },
    };
    return Object.freeze(api);
  }

  return { forPlugin, stats: (pluginId: string): PluginStats | undefined => stats.get(pluginId) };
}

/** What a page gets where the host gives it no telemetry (no recorder yet, or a runtime used outside a plugin's load): it records nothing. */
export function noPluginTelemetry(pluginId: string): PluginTelemetry {
  return Object.freeze({
    pluginId,
    startSpan: () => Object.freeze({ end: () => undefined }),
    recordSpan: () => undefined,
    count: () => undefined,
    observe: () => undefined,
    event: () => undefined,
  });
}

// ---------------------------------------------------------------- the runtime's global recorder

/** The runtime's recorder signature (packages/omniviewdev-runtime/src/telemetry/frontendSpans.ts). */
export type RuntimeSpanRecorder = FrontendSpanRecorder;

const OUTCOME_MAP: Readonly<Record<string, string>> = {
  success: 'success',
  failure: 'error',
  canceled: 'canceled',
};
const ERROR_CLASS_MAP: Readonly<Record<string, string>> = {
  NOT_FOUND: 'not_found',
  UNAUTHORIZED: 'unauthorized',
  FORBIDDEN: 'forbidden',
  CONFLICT: 'conflict',
  ALREADY_EXISTS: 'conflict',
  RESET_REQUIRED: 'conflict',
  INVALID_REQUEST: 'invalid',
  UNSUPPORTED: 'invalid',
  UNAVAILABLE: 'unavailable',
  RESOURCE_LIMIT: 'unavailable',
  TIMEOUT: 'timeout',
  timeout: 'timeout',
  CANCELLED: 'canceled',
  canceled: 'canceled',
  INTERNAL: 'internal',
  PROVIDER_ERROR: 'internal',
};

/**
 * Adapter for the runtime's recorder slot (the window seals it once installed): turns the runtime hooks' 17 `frontend.*` spans into hub records.
 * `plugin_id` in those spans is passed by the caller (self-asserted); the host's `currentPlugin()` (the plugin whose
 * surface/placement is executing, from the loader) wins, and a disagreement is counted.
 */
export function adaptRuntimeSpans(opts: {
  recorder: Recorder;
  contexts: ContextManager;
  ids: IdGenerator;
  enabled: () => boolean;
  currentPlugin?: () => string | undefined;
  tracer?: BindingTracerOptions;
  sourceTelemetryKind?: (pluginId: string, resourceType: string) => string | undefined;
  retainInteraction?: (parent: TraceContext) => void;
}): RuntimeSpanRecorder {
  const record: RuntimeSpanRecorder = (name, attrs, startMs, endMs, failed) => {
    if (!opts.enabled()) {
      return;
    }

    const out: Record<string, AttrValue> = {};
    for (const [k, v] of Object.entries(attrs)) {
      if (k === 'outcome') {
        out[ATTR.OUTCOME] = OUTCOME_MAP[String(v)] ?? 'error';
      } else if (k === 'error_class') {
        if (v !== 'none') {
          out[ATTR.ERROR_TYPE] = ERROR_CLASS_MAP[String(v)] ?? 'unknown';
        }
      } else if (k === 'resource_type' || k === 'plugin_id') {
        // A resource type is a plugin's word: the host keeps no class of it (it is never recorded), and the plugin id is attributed below.
        continue;
      } else if (typeof v === 'string' || typeof v === 'number' || typeof v === 'boolean') {
        out[`omniview.frontend.${k}`] = v;
      }
    }

    const host = opts.currentPlugin?.();
    const claimed = typeof attrs.plugin_id === 'string' ? attrs.plugin_id : undefined;
    // A runtime span is the host's (`frontend.*`), so the plugin it ran for is host attribution (`plugin_id`), not `omniview.plugin.id`.
    if (isPluginId(host)) {
      out[ATTR.ATTRIBUTED_PLUGIN] = host;
    }

    if (claimed && isPluginId(host) && claimed !== host) {
      opts.recorder.count(METRIC.PLUGIN_REJECTED, 1, {
        [ATTR.ATTRIBUTED_PLUGIN]: host,
        [ATTR.TELEMETRY_REASON]: 'plugin_id_mismatch',
      });
    }

    const parent = opts.contexts.active()?.ctx;
    opts.recorder.span({
      name,
      traceId: parent?.traceId ?? opts.ids.traceId(),
      spanId: opts.ids.spanId(),
      parentSpanId: parent?.spanId,
      startMs,
      endMs,
      status: failed ? 'error' : 'ok',
      attrs: out,
    });
  };

  // ByName bypasses the generated ByID wrappers. Scope each synchronous dispatch,
  // never the await: concurrent views must not inherit one another's parent.
  record.beginSourceView = (pluginId, resourceType) => {
    if (!opts.enabled()) {
      return undefined;
    }

    const { tracer, contexts } = opts;
    const epoch = tracer?.epoch?.();
    const current = () => opts.enabled() && tracer?.epoch?.() === epoch;
    const parent = contexts.active()?.ctx;
    const traceId = parent?.traceId ?? opts.ids.traceId();
    const ctx: TraceContext = { traceId, spanId: opts.ids.spanId(), sampled: true };
    return {
      traceId,
      resourceKind: opts.sourceTelemetryKind?.(pluginId, resourceType),
      call<T>(method: 'Open' | 'Sync' | 'Refresh', invoke: () => T): T {
        if (!current()) {
          return invoke();
        }

        return contexts.with(ctx, () =>
          tracer
            ? (wrapBinding('_viewdata_service', method, invoke, opts.recorder, tracer)() as T)
            : invoke(),
        );
      },
      finish(name, attrs, startMs, endMs, failed) {
        if (current()) {
          if (failed && parent && !parent.sampled) {
            opts.retainInteraction?.(parent);
          }

          // The private view store already emits registry keys, not the legacy runtime dialect.
          opts.recorder.span({
            name,
            traceId,
            spanId: ctx.spanId,
            parentSpanId: parent?.spanId,
            startMs,
            endMs,
            status: failed ? 'error' : 'ok',
            attrs,
          });
        }
      },
    };
  };

  return record;
}
