// In-page pre-aggregation. A histogram observation is a few array writes; one MetricPoint per series leaves the page per
// flush, never one record per frame or per binding call.

import type { Attrs, Clock, Exemplar, MetricPoint } from './types';
import { ATTR, METRICS, type MetricDef } from './registry';

type Series = {
  name: string;
  attrs: Attrs;
  instrument: 'histogram' | 'counter';
  count: number;
  sum: number;
  min: number;
  max: number;
  bounds?: readonly number[];
  buckets?: number[];
  exemplar?: Exemplar;
};

export type AggregatorOptions = {
  readonly clock: Clock;
  /** Series per metric before new attribute sets fold into one `omniview.telemetry.overflow=true` series. */
  readonly maxSeriesPerMetric?: number;
  readonly defs?: typeof METRICS;
};

/** Index of the first bound >= value (bucket i counts (bounds[i-1], bounds[i]]), bounds.length is +Inf. */
export function bucketIndex(bounds: readonly number[], value: number): number {
  let lo = 0;
  let hi = bounds.length;
  while (lo < hi) {
    const mid = (lo + hi) >>> 1;
    if (value <= bounds[mid]) {
      hi = mid;
    } else {
      lo = mid + 1;
    }
  }

  return lo;
}

/**
 * Canonical attribute-set key (order independent, unambiguous). Keys and string values are JSON-quoted, so no value can
 * spell a delimiter (a plugin's declared enum string may hold any character); other values carry their type, so `1` and
 * `'1'` stay apart.
 */
export function attrsKey(attrs: Attrs): string {
  const keys = Object.keys(attrs);
  if (keys.length === 0) {
    return '';
  }

  if (keys.length > 1) {
    keys.sort();
  }

  let k = '';
  for (const key of keys) {
    const v = attrs[key];
    k +=
      JSON.stringify(key) +
      ':' +
      (typeof v === 'string' ? JSON.stringify(v) : typeof v + ':' + String(v)) +
      ',';
  }

  return k;
}

export function seriesKey(name: string, attrs: Attrs): string {
  return name + '\u0000' + attrsKey(attrs);
}

const OVERFLOW: Attrs = Object.freeze({ [ATTR.TELEMETRY_OVERFLOW]: true });

export class MetricAggregator {
  /** Observations for metrics not in the registry (dropped). */
  undeclared = 0;
  /** name → attribute key → series. */
  readonly #series = new Map<string, Map<string, Series>>();
  /** Hot paths pass the same frozen attribute object every time: its key is computed once. */
  readonly #keyCache = new WeakMap<Record<string, unknown>, string>();
  readonly #clock: Clock;
  readonly #maxSeries: number;
  readonly #defs: Map<string, MetricDef>;
  #windowStart: number;
  /** No series since the last drain: the next observation opens the window, so an idle page never sends a window longer than the host accepts (24 h). */
  #idle = true;

  constructor(opts: AggregatorOptions) {
    this.#clock = opts.clock;
    this.#maxSeries = opts.maxSeriesPerMetric ?? 64;
    this.#defs = new Map(Object.entries(opts.defs ?? METRICS));
    this.#windowStart = this.#clock.now();
  }

  /**
   * Observes `value`. A series keeps one exemplar per window: the slowest observation that came with a trace context
   * (callers pass one only for a trace the host keeps), so a slow bucket can be opened as its trace.
   */
  histogram(
    name: string,
    value: number,
    attrs: Attrs,
    exemplar?: { traceId: string; spanId: string },
  ): void {
    if (!Number.isFinite(value)) {
      return;
    }

    const s = this.#get(name, attrs, 'histogram');
    if (!s) {
      return;
    }

    s.count++;
    s.sum += value;
    if (value < s.min) {
      s.min = value;
    }

    if (value > s.max) {
      s.max = value;
    }

    s.buckets![bucketIndex(s.bounds!, value)]++;
    if (exemplar && (!s.exemplar || value > s.exemplar.value)) {
      s.exemplar = {
        traceId: exemplar.traceId,
        spanId: exemplar.spanId,
        value,
        atMs: this.#clock.now(),
      };
    }
  }

  count(name: string, inc: number, attrs: Attrs): void {
    if (!Number.isFinite(inc) || inc < 0) {
      return;
    }

    const s = this.#get(name, attrs, 'counter');
    if (!s) {
      return;
    }

    s.count++;
    s.sum += inc;
  }

  /** Adds a metric at run time (plugin manifests). An existing definition is never replaced. */
  define(name: string, def: MetricDef): boolean {
    if (this.#defs.has(name)) {
      return false;
    }

    this.#defs.set(name, def);
    return true;
  }

  size(): number {
    let n = 0;
    for (const m of this.#series.values()) {
      n += m.size;
    }

    return n;
  }

  /** Returns the window's points (delta temporality) and starts a new window. */
  drain(): MetricPoint[] {
    const end = this.#clock.now();
    const out: MetricPoint[] = [];
    for (const byAttrs of this.#series.values()) {
      for (const s of byAttrs.values()) {
        if (s.count === 0) {
          continue;
        }

        out.push(
          s.instrument === 'histogram'
            ? {
                kind: 'metric',
                name: s.name,
                instrument: s.instrument,
                attrs: s.attrs,
                startMs: this.#windowStart,
                endMs: end,
                count: s.count,
                sum: s.sum,
                min: s.min,
                max: s.max,
                bounds: s.bounds,
                buckets: s.buckets!.slice(),
                ...(s.exemplar && { exemplar: s.exemplar }),
              }
            : {
                kind: 'metric',
                name: s.name,
                instrument: s.instrument,
                attrs: s.attrs,
                startMs: this.#windowStart,
                endMs: end,
                count: s.count,
                sum: s.sum,
              },
        );
      }
    }

    this.#series.clear();
    this.#windowStart = end;
    this.#idle = true;
    return out;
  }

  #get(name: string, attrs: Attrs, instrument: 'histogram' | 'counter'): Series | undefined {
    let byAttrs = this.#series.get(name);
    if (!byAttrs) {
      const def = this.#defs.get(name);
      if (def?.instrument !== instrument) {
        this.undeclared++;
        return undefined;
      }

      byAttrs = new Map();
      this.#series.set(name, byAttrs);
    }

    let key = this.#keyCache.get(attrs);
    if (key === undefined) {
      key = attrsKey(attrs);
      if (Object.isFrozen(attrs)) {
        this.#keyCache.set(attrs, key);
      }
    }

    let s = byAttrs.get(key);
    if (s) {
      return s.instrument === instrument ? s : undefined;
    }

    const def = this.#defs.get(name)!;
    if (def.instrument !== instrument) {
      this.undeclared++;
      return undefined;
    }

    if (byAttrs.size >= this.#maxSeries) {
      attrs = OVERFLOW;
      key = attrsKey(OVERFLOW);
      s = byAttrs.get(key);
      if (s) {
        return s;
      }
    }

    if (this.#idle) {
      this.#idle = false;
      this.#windowStart = this.#clock.now();
    }

    s = { name, attrs, instrument, count: 0, sum: 0, min: Infinity, max: -Infinity };
    if (instrument === 'histogram') {
      s.bounds = def.bounds ?? [];
      s.buckets = new Array(s.bounds.length + 1).fill(0);
    }

    byAttrs.set(key, s);
    return s;
  }
}
