// Fake clock, timers, page and recorder for the tests. Time is fully manual: nothing here reads the real clock.

import type { Attrs, Clock, LocalFields, Recorder, SpanRecord, Timers } from '../types';
import type { Listener, PageEnv, PerfEntryLike, PerfObserverCtor } from '../env';

/** One manual time source shared by the clock (epoch), the page (performance.now) and the timers. */
export class FakeTime implements Clock, Timers {
  perf = 1000; // performance.now()
  #seq = 0;
  readonly #timers = new Map<number, { at: number; fn: () => void; seq: number }>();

  /** timeOrigin (epoch ms). */
  get origin(): number {
    return 1_700_000_000_000;
  }

  now(): number {
    return this.origin + this.perf;
  }

  setTimeout(fn: () => void, ms: number): unknown {
    const id = ++this.#seq;
    this.#timers.set(id, { at: this.perf + Math.max(0, ms), fn, seq: id });
    return id;
  }

  clearTimeout(handle: unknown): void {
    this.#timers.delete(handle as number);
  }

  pendingTimers(): number {
    return this.#timers.size;
  }

  /** Advances time, running due timers in order (timers scheduled while running run too if due). */
  advance(ms: number): void {
    const target = this.perf + ms;
    for (;;) {
      let next: [number, { at: number; fn: () => void; seq: number }] | undefined;
      for (const e of this.#timers) {
        if (
          e[1].at <= target &&
          (!next || e[1].at < next[1].at || (e[1].at === next[1].at && e[1].seq < next[1].seq))
        ) {
          next = e;
        }
      }

      if (!next) {
        break;
      }

      this.#timers.delete(next[0]);
      this.perf = Math.max(this.perf, next[1].at);
      next[1].fn();
    }

    this.perf = target;
  }
}

export class FakePerformanceObserver {
  static supportedEntryTypes: readonly string[] = [];
  static instances: FakePerformanceObserver[] = [];

  static deliver(type: string, entries: PerfEntryLike[]): void {
    for (const o of FakePerformanceObserver.instances) {
      if (o.observing?.type === type) {
        o.cb({ getEntries: () => entries });
      }
    }
  }

  static reset(types: readonly string[]): void {
    FakePerformanceObserver.supportedEntryTypes = types;
    FakePerformanceObserver.instances = [];
  }

  observing: Record<string, unknown> | undefined;

  constructor(readonly cb: (list: { getEntries(): readonly PerfEntryLike[] }) => void) {
    FakePerformanceObserver.instances.push(this);
  }

  observe(opts: Record<string, unknown>): void {
    this.observing = opts;
  }

  disconnect(): void {
    this.observing = undefined;
  }
}

export class FakeEnv implements PageEnv {
  isVisible = true;
  isFocused = true;
  rafRequests = 0;
  PerformanceObserver?: PerfObserverCtor;
  #rafSeq = 0;
  readonly #raf = new Map<number, (t: number) => void>();
  readonly #listeners = new Map<string, Set<Listener>>();
  readonly #mutation = new Set<() => void>();

  constructor(
    readonly time: FakeTime,
    opts: { perfObserverTypes?: readonly string[] } = {},
  ) {
    if (opts.perfObserverTypes) {
      FakePerformanceObserver.reset(opts.perfObserverTypes);
      this.PerformanceObserver = FakePerformanceObserver;
    }
  }

  now(): number {
    return this.time.perf;
  }

  raf(cb: (t: number) => void): number {
    this.rafRequests++;
    const id = ++this.#rafSeq;
    this.#raf.set(id, cb);
    return id;
  }

  cancelRaf(id: number): void {
    this.#raf.delete(id);
  }

  visible(): boolean {
    return this.isVisible;
  }

  focused(): boolean {
    return this.isFocused;
  }

  on(target: 'window' | 'document', type: string, fn: Listener): () => void {
    const key = `${target}:${type}`;
    let set = this.#listeners.get(key);
    if (!set) {
      this.#listeners.set(key, (set = new Set()));
    }

    set.add(fn);
    return () => set.delete(fn);
  }

  observeMutations(cb: () => void): () => void {
    this.#mutation.add(cb);
    return () => this.#mutation.delete(cb);
  }

  setTimeout(fn: () => void, ms: number): unknown {
    return this.time.setTimeout(fn, ms);
  }

  clearTimeout(h: unknown): void {
    this.time.clearTimeout(h);
  }

  // ---- drivers
  listenerCount(): number {
    let n = 0;
    for (const s of this.#listeners.values()) {
      n += s.size;
    }

    return n + this.#mutation.size;
  }

  emit(target: 'window' | 'document', type: string, event: Record<string, unknown> = {}): void {
    for (const fn of [...(this.#listeners.get(`${target}:${type}`) ?? [])]) {
      fn({ type, timeStamp: this.time.perf, ...event });
    }
  }

  mutate(): void {
    for (const cb of [...this.#mutation]) {
      cb();
    }
  }

  pendingRaf(): number {
    return this.#raf.size;
  }

  /** Advances time by `ms`, then runs the rAF callbacks queued before this frame with the frame timestamp. */
  frame(ms: number): void {
    this.time.advance(ms);
    const due = [...this.#raf.values()];
    this.#raf.clear();
    for (const cb of due) {
      cb(this.time.perf);
    }
  }

  setVisible(v: boolean): void {
    this.isVisible = v;
    this.emit('document', 'visibilitychange');
  }
}

export type Hist = {
  name: string;
  value: number;
  attrs: Attrs;
  exemplar?: { traceId: string; spanId: string };
};

export class RecordingRecorder implements Recorder {
  spans: SpanRecord[] = [];
  hist: Hist[] = [];
  counts: Hist[] = [];
  events: Array<{
    name: string;
    attrs: Attrs;
    local?: LocalFields;
    ctx?: { traceId: string; spanId: string };
  }> = [];
  span(s: Omit<SpanRecord, 'kind'>): void {
    this.spans.push({ kind: 'span', ...s });
  }

  histogram(
    name: string,
    value: number,
    attrs: Attrs,
    exemplar?: { traceId: string; spanId: string },
  ): void {
    this.hist.push({ name, value, attrs, exemplar });
  }

  count(name: string, inc: number, attrs: Attrs): void {
    this.counts.push({ name, value: inc, attrs });
  }

  event(
    name: string,
    attrs: Attrs,
    local?: LocalFields,
    ctx?: { traceId: string; spanId: string },
  ): void {
    this.events.push({ name, attrs, local, ctx });
  }

  countOf(name: string, pred: (a: Attrs) => boolean = () => true): number {
    return this.counts
      .filter((c) => c.name === name && pred(c.attrs))
      .reduce((s, c) => s + c.value, 0);
  }
}

/** Deterministic random bytes. */
export function seqRandom(seed = 1): (out: Uint8Array) => void {
  let x = seed;
  return (out) => {
    for (let i = 0; i < out.length; i++) {
      x = (x * 1103515245 + 12345) & 0x7fffffff;
      out[i] = x & 0xff;
    }
  };
}

export const tick = async (): Promise<void> => new Promise((r) => setImmediate(r));
