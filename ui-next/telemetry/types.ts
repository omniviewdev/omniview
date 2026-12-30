// Shared shapes for the ui-next telemetry prototype. Dependency-free; runs under `node --experimental-strip-types`.

/** Contract section 2. The frontend only distinguishes `off` (do nothing) from everything else (record into the hub). */
export type ConsentLevel = 'off' | 'local' | 'crash' | 'error' | 'all';

export type AttrValue = string | number | boolean;
export type Attrs = Readonly<Record<string, AttrValue>>;
/** Fields of data class `local` (contract 5): kept in the local store, stripped by the hub before any upload. */
export type LocalFields = Readonly<Record<string, string>>;

export type SpanRecord = {
  readonly kind: 'span';
  readonly name: string;
  readonly traceId: string;
  readonly spanId: string;
  readonly parentSpanId?: string;
  /** Epoch milliseconds (fractional). */
  readonly startMs: number;
  readonly endMs: number;
  readonly status: 'ok' | 'error';
  readonly attrs: Attrs;
  readonly local?: LocalFields;
};

/** The slowest observation of a series in a window that has a trace the host keeps: it links the point to that trace. */
export type Exemplar = {
  readonly traceId: string;
  readonly spanId: string;
  readonly value: number;
  /** When the observation was made, epoch ms. */
  readonly atMs: number;
};

export type MetricPoint = {
  readonly kind: 'metric';
  readonly name: string;
  readonly instrument: 'histogram' | 'counter';
  readonly attrs: Attrs;
  /** Aggregation window, epoch ms. */
  readonly startMs: number;
  readonly endMs: number;
  readonly count: number;
  readonly sum: number;
  readonly min?: number;
  readonly max?: number;
  /** Histogram only: explicit upper bounds (contract buckets) and per-bucket counts (bounds.length + 1, last is +Inf). */
  readonly bounds?: readonly number[];
  readonly buckets?: readonly number[];
  /** Histogram only: one exemplar per series per flush, present only when an observation named a kept trace. */
  readonly exemplar?: Exemplar;
};

export type EventRecord = {
  readonly kind: 'event';
  readonly name: string;
  readonly atMs: number;
  readonly attrs: Attrs;
  readonly traceId?: string;
  readonly spanId?: string;
  readonly local?: LocalFields;
};

/** The page's startup marks, once per document (startup.ts). Marks are milliseconds after `timeOriginMs` (epoch ms). */
export type StartupRecord = {
  readonly kind: 'startup';
  readonly name: 'app.startup';
  readonly timeOriginMs: number;
  readonly marks: Readonly<
    Partial<Record<'js.main.start' | 'js.first.commit' | 'ui_interactive', number>>
  >;
};

export type TelemetryRecord = SpanRecord | MetricPoint | EventRecord;

/** What the batcher sends: the collectors' records, and the one startup record. */
export type QueuedRecord = TelemetryRecord | StartupRecord;

/** What collectors write into. The host owns the one implementation (index.ts); plugins only ever get a scoped facade (pluginAttribution.ts). */
export type Recorder = {
  span(span: Omit<SpanRecord, 'kind'>): void;
  /** `exemplar` names the span of a trace the host keeps; the page keeps the slowest one per series per flush. */
  histogram(
    name: string,
    value: number,
    attrs: Attrs,
    exemplar?: { traceId: string; spanId: string },
  ): void;
  count(name: string, inc: number, attrs: Attrs): void;
  event(
    name: string,
    attrs: Attrs,
    local?: LocalFields,
    ctx?: { traceId: string; spanId: string },
  ): void;
};

/** Wall clock in epoch milliseconds with sub-millisecond precision (timeOrigin + performance.now in a page). */
export type Clock = { now(): number };

export type Timers = {
  setTimeout(fn: () => void, ms: number): unknown;
  clearTimeout(handle: unknown): void;
};

const ORIGIN = typeof performance !== 'undefined' ? performance.timeOrigin : 0;

/** timeOrigin is read once: it is a getter that costs more than performance.now() itself in V8. */
export const realClock: Clock = {
  now: typeof performance !== 'undefined' ? () => ORIGIN + performance.now() : () => Date.now(),
};

export const realTimers: Timers = {
  setTimeout: (fn, ms) => setTimeout(fn, ms),
  clearTimeout: (h) => {
    clearTimeout(h as ReturnType<typeof setTimeout>);
  },
};

/** A recorder that drops everything; used when the level is `off` and in tests. */
export const nullRecorder: Recorder = {
  span: () => undefined,
  histogram: () => undefined,
  count: () => undefined,
  event: () => undefined,
};
