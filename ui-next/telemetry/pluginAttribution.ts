// Plugin frontends never see the host recorder. Each plugin gets a scoped `PluginTelemetry` from the host's module
// loader at activation (`ctx.telemetry`), which:
//  - stamps `omniview.plugin.id` from the loader's own record of which module it activated (the plugin cannot set or
//    override it: any `omniview.*` key it passes is dropped);
//  - accepts only span / event / metric names the plugin's manifest declares, exported under `plugin.<id>.<name>` so no
//    plugin can collide with a host name or another plugin; attribute values must match their declared enum / int range /
//    bool (no free strings: plugin text never becomes telemetry);
//  - rate-limits per plugin (token bucket, host-capped whatever the manifest asks);
//  - parents plugin spans on the active context, so a plugin's work joins the interaction that caused it.
//
// It also models the fix for the research finding that any plugin can call the runtime's `setFrontendSpanRecorder(null)`
// (silencing the host) or install its own (observing every host span): a sealable recorder slot, and a plugin-facing
// runtime export whose setter is a stub that only counts the attempt. Pending integration: the runtime's setter still
// assigns its recorder directly and window boot installs neither (plan 04 §2.7), so that protection is not active yet.

import type { Attrs, AttrValue, Clock, Recorder } from './types';
import { ATTR, isPluginId, METRIC } from './registry';
import type { MetricDef } from './registry';
import type { ContextManager, IdGenerator, TraceContext } from './traceContext';

export type AttrSpec =
  | { readonly type: 'enum'; readonly values: readonly string[] }
  | { readonly type: 'int'; readonly min: number; readonly max: number }
  | { readonly type: 'bool' };

type Declared = { readonly attributes?: Readonly<Record<string, AttrSpec>> };

export type PluginTelemetryManifest = {
  readonly spans?: Readonly<Record<string, Declared>>;
  readonly events?: Readonly<Record<string, Declared>>;
  readonly counters?: Readonly<Record<string, Declared>>;
  readonly histograms?: Readonly<Record<string, Declared & { readonly bounds: readonly number[]; readonly unit?: string }>>;
  readonly rate?: { readonly perSecond: number; readonly burst: number };
};

export type SpanHandle = { end(failed?: boolean, attrs?: Attrs): void };

/** The whole telemetry surface a plugin frontend gets. */
export type PluginTelemetry = {
  readonly pluginId: string;
  startSpan(name: string, attrs?: Attrs): SpanHandle;
  recordSpan(name: string, attrs: Attrs, startMs: number, endMs: number, failed: boolean): void;
  count(name: string, inc?: number, attrs?: Attrs): void;
  observe(name: string, value: number, attrs?: Attrs): void;
  event(name: string, attrs?: Attrs): void;
};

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
  /** Registers a plugin histogram's bounds with the aggregator (exported name → def). */
  readonly defineMetric: (name: string, def: MetricDef) => void;
  /** Host cap on any plugin's rate, whatever its manifest says. */
  readonly maxPerSecond?: number;
  readonly maxBurst?: number;
};

const NAME_RE = /^[a-z][a-z0-9_]*(?:\.[a-z0-9_]+){0,5}$/;
// The host's plugin id shape (`frontendIDPattern`) without `.`: names are `plugin.<id>.<name>` and a name may hold dots, so a
// dotted id would make two plugins' names collide (`a` + `b.work` and `a.b` + `work`). No plugin id in use has a dot.
const ID_RE = /^[a-z0-9][a-z0-9_-]{0,63}$/;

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

function checkAttrs(declared: Declared | undefined, attrs: Attrs | undefined): Record<string, AttrValue> | undefined {
  const out: Record<string, AttrValue> = {};
  if (!attrs) {
    return out;
  }

  const specs = declared?.attributes ?? {};
  for (const [k, v] of Object.entries(attrs)) {
    if (k.startsWith('omniview.')) {
      continue;
    } // host-owned keys: silently not the plugin's to set

    const spec = Object.hasOwn(specs, k) ? specs[k] : undefined;
    if (!spec) {
      return undefined;
    }

    if (spec.type === 'enum' && !(typeof v === 'string' && spec.values.includes(v))) {
      return undefined;
    }

    if (spec.type === 'int' && !(typeof v === 'number' && Number.isInteger(v) && v >= spec.min && v <= spec.max)) {
      return undefined;
    }

    if (spec.type === 'bool' && typeof v !== 'boolean') {
      return undefined;
    }

    out[`plugin.${k}`] = v;
  }

  return out;
}

const INERT_SPAN: SpanHandle = Object.freeze({
  end() {
    /* begun while collection was off */
  },
});

export type PluginStats = { accepted: number; rejected: Partial<Record<RejectReason, number>> };

export function createPluginTelemetryFactory(host: PluginHost) {
  const stats = new Map<string, PluginStats>();
  const issued = new Set<string>();

  /** Called by the host's module loader, never by plugin code: `pluginId` is the loader's record of what it activated. */
  function forPlugin(pluginId: string, manifest: PluginTelemetryManifest | undefined): PluginTelemetry {
    if (!ID_RE.test(pluginId)) {
      throw new Error('invalid plugin id');
    }

    if (issued.has(pluginId)) {
      throw new Error(`telemetry already issued for ${pluginId}`);
    }

    issued.add(pluginId);
    const st: PluginStats = { accepted: 0, rejected: {} };
    stats.set(pluginId, st);
    const m = manifest ?? {};
    const rate = Math.min(m.rate?.perSecond ?? 20, host.maxPerSecond ?? 50);
    const burst = Math.min(m.rate?.burst ?? 100, host.maxBurst ?? 200);
    const bucket = new TokenBucket(rate, burst, () => host.clock.now());
    const prefix = `plugin.${pluginId}.`;
    const stamp = { [ATTR.PLUGIN_ID]: pluginId };

    const valid = (kind: Record<string, Declared> | undefined, name: string) => kind && NAME_RE.test(name) && Object.hasOwn(kind, name);

    for (const [name, h] of Object.entries(m.histograms ?? {})) {
      if (NAME_RE.test(name) && Array.isArray(h.bounds) && h.bounds.length <= 20) {
        host.defineMetric(prefix + name, { instrument: 'histogram', unit: h.unit ?? '1', bounds: [...h.bounds].sort((a, b) => a - b) });
      }
    }

    for (const name of Object.keys(m.counters ?? {})) {
      if (NAME_RE.test(name)) {
        host.defineMetric(prefix + name, { instrument: 'counter', unit: '1' });
      }
    }

    const reject = (reason: RejectReason): void => {
      st.rejected[reason] = (st.rejected[reason] ?? 0) + 1;
      host.recorder.count(METRIC.PLUGIN_REJECTED, 1, { [ATTR.ATTRIBUTED_PLUGIN]: pluginId, [ATTR.TELEMETRY_REASON]: reason });
    };

    /** Common gate: enabled, declared, rate, attributes. Returns the attributes to record or undefined. */
    const admit = (kind: Record<string, Declared> | undefined, name: string, attrs: Attrs | undefined): Record<string, AttrValue> | undefined => {
      if (!host.enabled()) {
        return undefined;
      }

      if (!valid(kind, name)) {
        reject('undeclared');
        return undefined;
      }

      if (!bucket.take()) {
        reject('rate_limited');
        return undefined;
      }

      const a = checkAttrs(kind![name], attrs);
      if (!a) {
        reject('bad_attribute');
        return undefined;
      }

      st.accepted++;
      return Object.assign(a, stamp);
    };

    // `parent` is passed by every caller: `undefined` means the span has no parent, never "whatever is active now".
    const recordSpan = (name: string, attrs: Attrs, startMs: number, endMs: number, failed: boolean, parent: TraceContext | undefined): void => {
      const a = admit(m.spans, name, attrs);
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

            recordSpan(name, { ...attrs, ...more }, start, host.clock.now(), failed ?? false, parent);
          },
        };
      },
      recordSpan: (name, attrs, startMs, endMs, failed) => {
        recordSpan(name, attrs, startMs, endMs, failed, host.contexts.active()?.ctx);
      },
      count(name, inc, attrs) {
        const a = admit(m.counters, name, attrs);
        if (a) {
          host.recorder.count(prefix + name, inc ?? 1, a);
        }
      },
      observe(name, value, attrs) {
        const a = admit(m.histograms, name, attrs);
        if (a) {
          host.recorder.histogram(prefix + name, value, a);
        }
      },
      event(name, attrs) {
        const a = admit(m.events, name, attrs);
        if (a) {
          host.recorder.event(prefix + name, a);
        }
      },
    };
    return Object.freeze(api);
  }

  return {
    forPlugin,
    stats: (pluginId: string): PluginStats | undefined => stats.get(pluginId),
  };
}

// ---------------------------------------------------------------- the runtime's global recorder

/** The runtime's existing recorder signature (packages/omniviewdev-runtime/src/telemetry/frontendSpans.ts). */
export type RuntimeSpanRecorder = (name: string, attrs: Record<string, unknown>, startMs: number, endMs: number, failed: boolean) => void;

/**
 * Model of the proposed runtime change: `setFrontendSpanRecorder` writes a slot that the host seals once it has installed
 * its adapter. After `seal()`, every set is refused and reported. Not yet in the runtime: its frontendSpans.ts setter
 * still assigns directly (plan 04 §2.7, `sealFrontendSpanRecorder`).
 */
export function createSealedRecorderSlot(onViolation: (attempt: 'replace' | 'clear') => void) {
  let current: RuntimeSpanRecorder | null = null;
  let sealed = false;
  return {
    set(value: RuntimeSpanRecorder | null): void {
      if (sealed) {
        onViolation(value === null ? 'clear' : 'replace');
        return;
      }

      current = value;
    },
    seal(): void {
      sealed = true;
    },
    get sealed(): boolean {
      return sealed;
    },
    record(name: string, attrs: Record<string, unknown>, startMs: number, endMs: number, failed: boolean): void {
      try {
        current?.(name, attrs, startMs, endMs, failed);
      } catch {
        /* telemetry must not alter the operation */
      }
    },
  };
}

/** The runtime module as the vite-plugin shim hands it to plugins: the recorder setter is a no-op that reports the attempt. */
export function pluginFacingRuntime<T extends Record<string, unknown>>(runtime: T, onViolation: (attempt: 'replace' | 'clear') => void): T {
  const copy: Record<string, unknown> = { ...runtime };
  if ('setFrontendSpanRecorder' in copy) {
    copy.setFrontendSpanRecorder = (value: unknown) => {
      onViolation(value === null ? 'clear' : 'replace');
    };
  }

  return Object.freeze(copy) as T;
}

const OUTCOME_MAP: Readonly<Record<string, string>> = { success: 'success', failure: 'error', canceled: 'canceled' };
const ERROR_CLASS_MAP: Readonly<Record<string, string>> = {
  NOT_FOUND: 'not_found', UNAUTHORIZED: 'unauthorized', FORBIDDEN: 'forbidden', CONFLICT: 'conflict', ALREADY_EXISTS: 'conflict',
  RESET_REQUIRED: 'conflict', INVALID_REQUEST: 'invalid', UNSUPPORTED: 'invalid', UNAVAILABLE: 'unavailable', RESOURCE_LIMIT: 'unavailable',
  TIMEOUT: 'timeout', timeout: 'timeout', CANCELLED: 'canceled', canceled: 'canceled', INTERNAL: 'internal', PROVIDER_ERROR: 'internal',
};

/**
 * Adapter for the runtime's recorder slot (sealable once the runtime has the change above): turns the runtime hooks' 17 `frontend.*` spans into hub records.
 * `plugin_id` in those spans is passed by the caller (self-asserted); the host's `currentPlugin()` (the plugin whose
 * surface/placement is executing, from the loader) wins, and a disagreement is counted.
 */
export function adaptRuntimeSpans(opts: {
  recorder: Recorder;
  contexts: ContextManager;
  ids: IdGenerator;
  enabled: () => boolean;
  currentPlugin?: () => string | undefined;
}): RuntimeSpanRecorder {
  return (name, attrs, startMs, endMs, failed) => {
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
      opts.recorder.count(METRIC.PLUGIN_REJECTED, 1, { [ATTR.ATTRIBUTED_PLUGIN]: host, [ATTR.TELEMETRY_REASON]: 'plugin_id_mismatch' });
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
}
