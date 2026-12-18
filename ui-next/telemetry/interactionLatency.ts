// `omniview.ui.interaction.latency`: input → next paint, and the `ui.interaction` root span that binding calls caused by
// the input join (ambient context, traceContext.ts).
//
// Event Timing (WebView2): `event` entries give input→next-paint per event (rounded to 8 ms, only above
// `durationThreshold`). An interaction we saw but that produced no entry within `matchWindowMs` was faster than the
// threshold and is recorded as `threshold / 2`, so the histogram is not biased toward slow interactions.
// rAF fallback (WKWebView, WebKitGTK): from `event.timeStamp` to a `setTimeout(0)` queued inside the next rAF, which runs
// after that frame's paint was submitted. It slightly over-reads (task queue delay) and cannot see compositor time.

import type { PageEnv, PerfEntryLike, PerfObserverLike } from './env';
import { supports } from './env';
import type { Clock, Recorder } from './types';
import { ATTR, METRIC, SPAN } from './registry';
import type { ContextManager, IdGenerator, TraceContext } from './traceContext';

export type InteractionOptions = {
  readonly env: PageEnv;
  readonly recorder: Recorder;
  readonly getSurface: () => string;
  /** Epoch clock for span timestamps. */
  readonly clock: Clock;
  readonly contexts?: ContextManager;
  readonly ids?: IdGenerator;
  readonly sample?: () => boolean;
  /** How long binding calls with no explicit parent join this interaction's trace. */
  readonly ambientMs?: number;
  /** Unsampled interactions this slow still record their span. */
  readonly slowSpanMs?: number;
  readonly disableEventTiming?: boolean;
  readonly eventTimingThreshold?: number;
  readonly matchWindowMs?: number;
  /** Measurements never complete (hidden window, no rAF) are dropped after this. */
  readonly giveUpMs?: number;
};

type Kind = 'pointer' | 'key';

type Pending = {
  readonly kind: Kind;
  readonly t0: number; // performance.now base
  readonly surface: string;
  readonly ctx?: TraceContext;
  readonly seenAt: number;
  interactionId?: number;
  latency?: number;
};

export type InteractionStats = { measured: number; dropped: number; source: 'event_timing' | 'raf'; pending: number };

const ET_NAMES: Readonly<Record<string, Kind>> = { pointerdown: 'pointer', pointerup: 'pointer', click: 'pointer', keydown: 'key', keyup: 'key' };

export class InteractionLatency {
  readonly #o: InteractionOptions & { ambientMs: number; slowSpanMs: number; eventTimingThreshold: number; matchWindowMs: number; giveUpMs: number };
  readonly #cleanups: Array<() => void> = [];
  #observer: PerfObserverLike | undefined;
  #pending: Pending[] = [];
  #rafArmed = false;
  #sweepTimer: unknown;
  #started = false;
  readonly #stats: InteractionStats = { measured: 0, dropped: 0, source: 'raf', pending: 0 };

  constructor(opts: InteractionOptions) {
    this.#o = { ambientMs: 1000, slowSpanMs: 200, eventTimingThreshold: 16, matchWindowMs: 1000, giveUpMs: 2000, ...opts };
  }

  start(): void {
    if (this.#started) {
      return;
    }

    this.#started = true;
    const { env } = this.#o;
    const opts = { capture: true, passive: true };
    this.#cleanups.push(
      env.on('window', 'pointerdown', (e) => {
        this.#onInput('pointer', e);
      }, opts),
      env.on('window', 'keydown', (e) => {
        this.#onInput('key', e);
      }, opts),
    );
    if (!this.#o.disableEventTiming && supports(env, 'event') && env.PerformanceObserver) {
      this.#stats.source = 'event_timing';
      this.#observer = new env.PerformanceObserver((list) => {
        this.#onEntries(list.getEntries());
      });
      this.#observer.observe({ type: 'event', durationThreshold: this.#o.eventTimingThreshold, buffered: false });
    }
  }

  stop(): void {
    if (!this.#started) {
      return;
    }

    this.#started = false;
    for (const c of this.#cleanups.splice(0)) {
      c();
    }

    this.#observer?.disconnect();
    this.#observer = undefined;
    if (this.#sweepTimer !== undefined) {
      this.#o.env.clearTimeout(this.#sweepTimer);
    }

    this.#sweepTimer = undefined;
    this.#pending = [];
  }

  stats(): Readonly<InteractionStats> {
    return { ...this.#stats, pending: this.#pending.length };
  }

  #onInput(kind: Kind, e: { timeStamp?: number; repeat?: boolean }): void {
    if (kind === 'key' && e.repeat) {
      return;
    } // autorepeat is one interaction

    const { env } = this.#o;
    const now = env.now();
    // Event.timeStamp is a DOMHighResTimeStamp on the performance.now() base in every engine we ship; guard against an epoch value.
    const ts = typeof e.timeStamp === 'number' && e.timeStamp > 0 && e.timeStamp <= now + 1 ? e.timeStamp : now;
    let ctx: TraceContext | undefined;
    if (this.#o.contexts && this.#o.ids) {
      ctx = { traceId: this.#o.ids.traceId(), spanId: this.#o.ids.spanId(), sampled: this.#o.sample ? this.#o.sample() : true };
      this.#o.contexts.setAmbient(ctx, this.#o.ambientMs);
    }

    this.#pending.push({ kind, t0: ts, surface: this.#o.getSurface(), ctx, seenAt: now });
    if (this.#observer) {
      this.#armSweep();
    } else {
      this.#armRaf();
    }
  }

  // ---------------------------------------------------------------- rAF fallback

  #armRaf(): void {
    if (this.#rafArmed) {
      return;
    }

    const { env } = this.#o;
    if (!env.visible()) {
      this.#dropAll();
      return;
    }

    this.#rafArmed = true;
    env.raf(() => {
      env.setTimeout(() => {
        this.#rafArmed = false;
        const now = env.now();
        const done = this.#pending;
        this.#pending = [];
        for (const p of done) {
          this.#record(p, now - p.t0, 'raf');
        }
      }, 0);
    });
    this.#armSweep(); // the giveUp guard: a window hidden before the next frame never runs rAF
  }

  // ---------------------------------------------------------------- Event Timing

  #onEntries(entries: readonly PerfEntryLike[]): void {
    for (const e of entries) {
      const kind = ET_NAMES[e.name];
      if (!kind) {
        continue;
      }

      // Same event: the entry's startTime is the event's timeStamp.
      let p = this.#pending.find((x) => x.latency === undefined && x.kind === kind && Math.abs(x.t0 - e.startTime) < 1);
      if (!p && e.interactionId) {
        p = this.#pending.find((x) => x.interactionId === e.interactionId);
      }

      if (!p) {
        continue;
      }

      if (e.interactionId) {
        p.interactionId = e.interactionId;
      }

      p.latency = Math.max(p.latency ?? 0, e.duration);
    }
  }

  #armSweep(): void {
    if (this.#sweepTimer !== undefined) {
      return;
    }

    const wait = this.#observer ? this.#o.matchWindowMs : this.#o.giveUpMs;
    this.#sweepTimer = this.#o.env.setTimeout(() => {
      this.#sweepTimer = undefined;
      this.#sweep();
    }, wait);
  }

  #sweep(): void {
    const { env } = this.#o;
    const now = env.now();
    const keep: Pending[] = [];
    for (const p of this.#pending) {
      const age = now - p.seenAt;
      if (this.#observer) {
        if (age < this.#o.matchWindowMs) {
          keep.push(p);
        } else {
          this.#record(p, p.latency ?? this.#o.eventTimingThreshold / 2, 'event_timing');
        }
      } else if (age >= this.#o.giveUpMs) {
        this.#stats.dropped++;
      } else {
        keep.push(p);
      }
    }

    this.#pending = keep;
    if (!this.#observer && keep.length === 0) {
      this.#rafArmed = false;
    }

    if (keep.length) {
      this.#armSweep();
    }
  }

  #dropAll(): void {
    this.#stats.dropped += this.#pending.length;
    this.#pending = [];
  }

  #record(p: Pending, latency: number, source: 'raf' | 'event_timing'): void {
    const { recorder, clock, env } = this.#o;
    const attrs = { [ATTR.INTERACTION_TYPE]: p.kind, [ATTR.UI_SURFACE]: p.surface, [ATTR.MEASURE_SOURCE]: source };
    recorder.histogram(METRIC.INTERACTION_LATENCY, latency, attrs);
    this.#stats.measured++;
    if (p.ctx && (p.ctx.sampled || latency >= this.#o.slowSpanMs)) {
      const startMs = clock.now() - (env.now() - p.t0);
      recorder.span({
        name: SPAN.INTERACTION,
        traceId: p.ctx.traceId,
        spanId: p.ctx.spanId,
        startMs,
        endMs: startMs + latency,
        status: 'ok',
        attrs: { ...attrs, [ATTR.SAMPLING_REASON]: p.ctx.sampled ? 'head' : 'slow' },
      });
    }
  }
}
