// One call from ui-next/main.tsx wires the page's telemetry: wrapped bindings, frame sampler, interaction latency, error
// capture, plugin-scoped recorders and the batcher that hands everything to the host hub through one Wails binding.

import type { Clock, ConsentLevel, LocalFields, Recorder, StartupRecord, Timers } from './types';
import { realClock, realTimers } from './types';
import { inEnum, UI_SURFACES, METRIC, ATTR, type MetricDef } from './registry';
import { ContextManager, IdGenerator, ratioSampler, type RandomBytes } from './traceContext';
import { MetricAggregator } from './metrics';
import {
  wrapBindings,
  wrapCallByID,
  type BindingAllowList,
  type BindingTracerOptions,
  type Classified,
} from './bindingTracer';
import {
  createRequestScopeTransport,
  type FetchHost,
  type TraceTransport,
  type RequestScopeTransport,
} from './traceTransport';
import { FrameSampler } from './frameSampler';
import { InteractionLatency } from './interactionLatency';
import {
  boundaryReporter,
  createErrorReporter,
  installGlobalErrorHandlers,
  type BoundaryScope,
  type ErrorReport,
} from './errorCapture';
import { recordQueryFailure } from './queryFailure';
import { Batcher, type IngestFn } from './batcher';
import {
  adaptRuntimeSpans,
  createPluginTelemetryFactory,
  type PluginRate,
  type PluginTelemetry,
  type PluginTelemetryManifest,
  type RuntimeSpanRecorder,
} from './pluginAttribution';
import { browserEnv, type PageEnv } from './env';

export type InstallOptions<B extends Record<string, unknown>> = {
  /**
   * `@omniviewdev/runtime/api`-shaped object to wrap: `{ ResourceClient: {…}, ExecClient: {…}, … }`. ui-next passes none: its
   * bindings are traced at `Call.ByID` (`traceCallByID`, wailsCall.ts), which also covers the calls api.ts's wrappers make.
   */
  readonly bindings?: B;
  /** The one ingest binding (`TelemetryClient.IngestFrontend`), unwrapped. */
  readonly ingest: IngestFn;
  /** ui-next's current route surface; mapped onto `UI_SURFACES` (unknown → `other`). */
  readonly getSurface: () => string;
  /** Effective level from the host (settings + env + policy). Change it later with `setLevel`. */
  readonly level: ConsentLevel;
  readonly allow?: BindingAllowList;
  readonly transport?: TraceTransport;
  /** Where the request-scope transport intercepts `fetch` (default `globalThis`). */
  readonly fetchHost?: FetchHost;
  readonly env?: PageEnv;
  readonly clock?: Clock;
  readonly timers?: Timers;
  readonly random?: RandomBytes;
  /**
   * Head sampling of new traces. Default 0.1: at ~10 binding calls/s a span per call is ~3 KB/s (~10 MB/h) into the local
   * store; errors and slow calls/interactions keep their span whatever the draw, and metrics are never sampled. The relay
   * tail-samples again before anything is stored upstream.
   */
  readonly sampleRatio?: number;
  readonly classify?: (error: unknown) => Classified;
  /** Host module map: script URL → plugin id. */
  readonly resolvePlugin?: (scriptUrl: string) => string | undefined;
  /** The plugin whose code is executing now, from the host's placement/loader bookkeeping. */
  readonly currentPlugin?: () => string | undefined;
  /** Only aliases declared by the loaded provider; never record native type keys. */
  readonly sourceTelemetryKind?: (pluginId: string, resourceType: string) => string | undefined;
  readonly onError?: (report: ErrorReport) => void;
  /** Services not wrapped. Default: the telemetry and diagnostics bindings themselves. */
  readonly exclude?: readonly string[];
  readonly batcher?: {
    flushIntervalMs?: number;
    maxQueueCount?: number;
    maxQueueBytes?: number;
    maxBatchBytes?: number;
  };
};

export type UiTelemetry<B extends Record<string, unknown>> = {
  readonly bindings: B;
  readonly recorder: Recorder;
  readonly contexts: ContextManager;
  /** Pass to `setFrontendSpanRecorder` once, then seal (INTEGRATION.md): ui-next/telemetry/start.ts does both. */
  readonly runtimeRecorder: RuntimeSpanRecorder;
  /** Told by the runtime's seal each time something tries to clear or replace the sealed recorder; counted in `stats().recorderAttempts`. */
  recorderAttempt(attempt: 'replace' | 'clear'): void;
  /** React boundary hook: `onError={telemetry.boundary({ source: 'placement', pluginId })}`. */
  boundary(
    scope?: BoundaryScope,
  ): (error: unknown, info?: { componentStack?: string | null }) => void;
  /** The QueryClient's `QueryCache({ onError })`: counts `omniview.ui.query.failure` by error class and key category; never the key or the message. */
  queryFailure(error: unknown, queryKey: readonly unknown[] | undefined): void;
  /**
   * Wraps Wails' `Call.ByID` (the one function every generated binding calls) with the same tracer options as `bindings`.
   * `names` is the generated methodID → "Service.Method" table (tools/genBindingNames.ts). INTEGRATION.md §1.
   */
  traceCallByID(
    byID: (methodID: number, ...args: unknown[]) => unknown,
    names: Readonly<Record<number, string>>,
  ): (methodID: number, ...args: unknown[]) => unknown;
  /**
   * For the module loader only: the telemetry of one load of a plugin's page, from the `telemetry.ui` block of its manifest. A later call for the same plugin
   * (its page loaded again) supersedes the handle, which records nothing more.
   */
  forPlugin(
    pluginId: string,
    manifest?: PluginTelemetryManifest | null,
    rate?: PluginRate,
  ): PluginTelemetry;
  /** The window's startup marks (startup.ts), once per document: queued and flushed at once, so the host's startup join has them, and sent once more if that send fails (`Batcher.pushRetained`). Nothing at `off`. */
  startup(record: StartupRecord): void;
  setLevel(level: ConsentLevel): void;
  flush(): Promise<void>;
  dispose(): Promise<void>;
  stats(): Record<string, unknown>;
};

export const DEFAULT_EXCLUDE = ['TelemetryClient'] as const;

export function installUiTelemetry<B extends Record<string, unknown>>(
  opts: InstallOptions<B>,
): UiTelemetry<B> {
  const env = opts.env ?? browserEnv();
  const clock = opts.clock ?? realClock;
  const timers = opts.timers ?? realTimers;
  let level: ConsentLevel = opts.level;
  // Set when `dispose` begins: producers stop at once; the queue stays up for the final drain.
  let disposed = false;
  const on = (): boolean => level !== 'off' && !disposed;
  // Bumped on every switch to off (and on dispose): work begun before it records nothing after it (bindingTracer).
  let epoch = 0;

  const contexts = new ContextManager(() => clock.now());
  const ids = new IdGenerator(opts.random);
  const sample = ratioSampler(opts.sampleRatio ?? 0.1);
  const agg = new MetricAggregator({ clock });

  let lastRaw: string | undefined;
  let lastSurface = 'other';
  const getSurface = (): string => {
    const raw = opts.getSurface();
    if (raw !== lastRaw) {
      lastRaw = raw;
      lastSurface = inEnum(UI_SURFACES, raw, 'other');
    }

    return lastSurface;
  };

  let batcher!: Batcher;
  const recorder: Recorder = {
    span(s) {
      if (on()) {
        batcher.push({ kind: 'span', ...s });
      }
    },
    histogram(name, value, attrs, exemplar) {
      if (!on()) {
        return;
      }

      agg.histogram(name, value, attrs, exemplar);
      batcher.markDirty();
    },
    count(name, inc, attrs) {
      if (!on()) {
        return;
      }

      agg.count(name, inc, attrs);
      batcher.markDirty();
    },
    event(name, attrs, local?: LocalFields, ctx?) {
      if (on()) {
        batcher.push({
          kind: 'event',
          name,
          atMs: clock.now(),
          attrs,
          local,
          traceId: ctx?.traceId,
          spanId: ctx?.spanId,
        });
      }
    },
  };

  const transport =
    opts.transport ??
    createRequestScopeTransport(() => {
      recorder.count(METRIC.PROPAGATION_MISS, 1, { [ATTR.TELEMETRY_COMPONENT]: 'binding_tracer' });
    });
  // The fetch interceptor is installed with the collectors, so that at `off` the page's `fetch` is its own.
  const installFetch = (): (() => void) | undefined =>
    transport.name === 'request-scope'
      ? (transport as RequestScopeTransport).installFetchInterceptor(
          opts.fetchHost ?? (globalThis as unknown as FetchHost),
        )
      : undefined;

  const frames = new FrameSampler({ env, recorder, getSurface, resolvePlugin: opts.resolvePlugin });
  const interactions = new InteractionLatency({
    env,
    recorder,
    getSurface,
    clock,
    contexts,
    ids,
    sample,
  });
  const errors = createErrorReporter({
    recorder,
    clock,
    getSurface,
    contexts,
    resolvePlugin: opts.resolvePlugin,
    onReport: opts.onError,
  });

  let droppedSeen = 0;
  batcher = new Batcher({
    ingest: opts.ingest,
    level: () => level,
    clock,
    timers,
    ...opts.batcher,
    beforeFlush: () => {
      frames.drainSelf();
      const dropped = batcher.stats().dropped;
      if (dropped > droppedSeen) {
        agg.count(METRIC.TELEMETRY_DROPPED, dropped - droppedSeen, {
          [ATTR.TELEMETRY_REASON]: 'queue_full',
        });
        droppedSeen = dropped;
      }

      for (const point of agg.drain()) {
        batcher.push(point);
      }
    },
  });

  const tracerOptions: BindingTracerOptions = {
    allow: opts.allow ?? {},
    transport,
    contexts,
    ids,
    clock,
    enabled: on,
    epoch: () => epoch,
    sample,
    classify: opts.classify,
    exclude: opts.exclude ?? DEFAULT_EXCLUDE,
  };
  // With no bindings given (ui-next traces at `Call.ByID` instead), `bindings` is an empty object.
  const bindings: B =
    opts.bindings === undefined
      ? (Object.freeze({}) as B)
      : wrapBindings(opts.bindings, recorder, tracerOptions);

  const plugins = createPluginTelemetryFactory({
    recorder,
    clock,
    contexts,
    ids,
    enabled: on,
    epoch: () => epoch,
    defineMetric: (name: string, def: MetricDef) => {
      agg.define(name, def);
    },
  });

  const runtimeRecorder = adaptRuntimeSpans({
    recorder,
    contexts,
    ids,
    enabled: on,
    currentPlugin: opts.currentPlugin,
    tracer: tracerOptions,
    sourceTelemetryKind: opts.sourceTelemetryKind,
    retainInteraction: (parent) => {
      interactions.retainOnError(parent);
    },
  });

  const recorderAttempts = { replace: 0, clear: 0 };

  let detachers: Array<() => void> = [];
  const startCollectors = () => {
    if (detachers.length || disposed) {
      return;
    }

    frames.start();
    interactions.start();
    detachers = [
      installGlobalErrorHandlers(env, errors),
      batcher.attach(env),
      () => {
        frames.stop();
      },
      () => {
        interactions.stop();
      },
    ];
    const uninstallFetch = installFetch();
    if (uninstallFetch) {
      detachers.push(uninstallFetch);
    }
  };

  const stopCollectors = () => {
    for (const d of detachers.splice(0)) {
      d();
    }
  };

  if (on()) {
    startCollectors();
  }

  return {
    bindings,
    recorder,
    contexts,
    runtimeRecorder,
    recorderAttempt: (attempt) => {
      recorderAttempts[attempt]++;
    },
    boundary: (scope) => {
      const report = boundaryReporter(errors, scope);
      // Checked on every catch, not when the hook is made: at `off` an error must not reach the reporter's dedupe and
      // rate-limit state, or it would suppress the same error's report once collection is back on.
      return (error, info) => {
        if (on()) {
          report(error, info);
        }
      };
    },
    queryFailure: (error, queryKey) => {
      recordQueryFailure(recorder, error, queryKey, opts.classify);
    },
    traceCallByID: (byID, names) => wrapCallByID(byID, names, recorder, tracerOptions),
    forPlugin: (pluginId, manifest, rate) => plugins.forPlugin(pluginId, manifest, rate),
    startup(record) {
      if (!on()) {
        return;
      }

      batcher.pushRetained(record);
      void batcher.flush('manual');
    },
    setLevel(next) {
      if (next === level) {
        return;
      }

      level = next;
      if (next === 'off') {
        epoch++;
        stopCollectors();
        agg.drain(); // discard
        batcher.levelChanged();
      } else {
        startCollectors();
      }
    },
    flush: async () => batcher.flush('manual'),
    async dispose() {
      if (disposed) {
        return;
      }

      // Before the first await: no new recording, no restart, and the collectors' listeners go now. What is already
      // queued or aggregated still goes out in the drain (its `beforeFlush` pushes straight to the batcher).
      frames.drainSelf(); // the sampler's last self-cost figure, while recording is still open
      disposed = true;
      epoch++;
      stopCollectors();
      await batcher.drain('manual');
      batcher.dispose();
    },
    stats: () => ({
      level,
      batcher: batcher.stats(),
      frames: frames.stats(),
      interactions: interactions.stats(),
      errors: errors.stats(),
      recorderAttempts: { ...recorderAttempts },
      transport:
        transport.name === 'request-scope'
          ? (transport as RequestScopeTransport).stats()
          : transport.name,
    }),
  };
}

export * from './types';
export * from './registry';
export { ContextManager, IdGenerator, formatTraceparent, parseTraceparent } from './traceContext';
export { wrapBindings, classifyBindingError } from './bindingTracer';
export type { BoundaryScope, ErrorReport } from './errorCapture';
export {
  createRequestScopeTransport,
  createSetNextTransport,
  createTrailingArgTransport,
} from './traceTransport';
export { scrubMessage } from './scrub';
