// `omniview.ui.interaction.latency`: input → next paint, and the `ui.interaction` root span that binding calls caused by
// the input join (ambient context, traceContext.ts).
//
// Event Timing (WebView2): `event` entries give input→next-paint per event (rounded to 8 ms, only above
// `durationThreshold`). An interaction records the maximum over its events (a pointer interaction's pointerdown, pointerup
// and click; a key's keydown and keyup). A pointerup, click or keyup whose pointerdown or keydown produced no entry joins
// the latest interaction of its kind that started before it. An interaction we saw but that produced no entry within `matchWindowMs` was faster
// than the threshold and is recorded as `threshold / 2`, so the histogram is not biased toward slow interactions.
// rAF fallback (WKWebView, WebKitGTK): from `event.timeStamp` to a `setTimeout(0)` queued inside the next rAF, which runs
// after that frame's paint was submitted. It slightly over-reads (task queue delay) and cannot see compositor time.

import type { PageEnv, PerfEntryLike, PerfObserverLike } from './env';
import { supports } from './env';
import type { Clock, Recorder, SpanRecord } from './types';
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

export type InteractionStats = {
  measured: number;
  dropped: number;
  source: 'event_timing' | 'raf';
  pending: number;
};

const ET_NAMES: Readonly<Record<string, Kind>> = {
  pointerdown: 'pointer',
  pointerup: 'pointer',
  click: 'pointer',
  keydown: 'key',
  keyup: 'key',
};

export class InteractionLatency {
  readonly #o: InteractionOptions & {
    ambientMs: number;
    slowSpanMs: number;
    eventTimingThreshold: number;
    matchWindowMs: number;
    giveUpMs: number;
  };
  readonly #cleanups: Array<() => void> = [];
  #observer: PerfObserverLike | undefined;
  #pending: Pending[] = [];
  #rafArmed = false;
  #rafId: number | undefined;
  readonly #frameTimers = new Set<unknown>();
  #sweepTimer: unknown;
  /** The ambient context this collector set last: cleared on stop, so no call after an off → on switch joins its root. */
  #ambient: TraceContext | undefined;
  // A fast input can finish before the source it opened fails. Hold its span
  // only while a caller still has that input context, never the input event.
  readonly #unsampled = new WeakMap<TraceContext, 'pending' | 'error' | Omit<SpanRecord, 'kind'>>();
  #started = false;
  readonly #stats: InteractionStats = { measured: 0, dropped: 0, source: 'raf', pending: 0 };

  constructor(opts: InteractionOptions) {
    this.#o = {
      ambientMs: 1000,
      slowSpanMs: 200,
      eventTimingThreshold: 16,
      matchWindowMs: 1000,
      giveUpMs: 2000,
      ...opts,
    };
  }

  retainOnError(parent: TraceContext): void {
    const held = this.#unsampled.get(parent);
    if (held === 'pending') {
      this.#unsampled.set(parent, 'error');
    } else if (held && held !== 'error') {
      this.#unsampled.delete(parent);
      this.#o.recorder.span(held);
    }
  }

  start(): void {
    if (this.#started) {
      return;
    }

    this.#started = true;
    const { env } = this.#o;
    const opts = { capture: true, passive: true };
    this.#cleanups.push(
      env.on(
        'window',
        'pointerdown',
        (e) => {
          this.#onInput('pointer', e);
        },
        opts,
      ),
      env.on(
        'window',
        'keydown',
        (e) => {
          this.#onInput('key', e);
        },
        opts,
      ),
    );
    if (!this.#o.disableEventTiming && supports(env, 'event') && env.PerformanceObserver) {
      this.#stats.source = 'event_timing';
      this.#observer = new env.PerformanceObserver((list) => {
        this.#onEntries(list.getEntries());
      });
      this.#observer.observe({
        type: 'event',
        durationThreshold: this.#o.eventTimingThreshold,
        buffered: false,
      });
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
    this.#cancelFrame();
    for (const t of this.#frameTimers) {
      this.#o.env.clearTimeout(t);
    }

    this.#frameTimers.clear();
    this.#pending = [];
    if (this.#ambient) {
      this.#o.contexts?.clearAmbient(this.#ambient); // only if still ours: a context set since by someone else stays
      this.#ambient = undefined;
    }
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
    const ts =
      typeof e.timeStamp === 'number' && e.timeStamp > 0 && e.timeStamp <= now + 1
        ? e.timeStamp
        : now;
    let ctx: TraceContext | undefined;
    if (this.#o.contexts && this.#o.ids) {
      ctx = {
        traceId: this.#o.ids.traceId(),
        spanId: this.#o.ids.spanId(),
        sampled: this.#o.sample ? this.#o.sample() : true,
      };
      if (!ctx.sampled) {
        this.#unsampled.set(ctx, 'pending');
      }

      this.#o.contexts.setAmbient(ctx, this.#o.ambientMs);
      this.#ambient = ctx;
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
    this.#rafId = env.raf(() => {
      this.#rafId = undefined;
      this.#rafArmed = false; // an input from here on waits for the next frame
      const batch = this.#pending; // this frame's inputs; later ones are not measured against this paint
      this.#pending = [];
      if (batch.length === 0) {
        return;
      }

      const t = env.setTimeout(() => {
        this.#frameTimers.delete(t);
        const now = env.now();
        for (const p of batch) {
          this.#record(p, now - p.t0, 'raf');
        }
      }, 0);
      this.#frameTimers.add(t);
    });
    this.#armSweep(); // the giveUp guard: a window hidden before the next frame never runs rAF
  }

  #cancelFrame(): void {
    if (this.#rafId !== undefined) {
      this.#o.env.cancelRaf(this.#rafId);
    }

    this.#rafId = undefined;
    this.#rafArmed = false;
  }

  // ---------------------------------------------------------------- Event Timing

  #onEntries(entries: readonly PerfEntryLike[]): void {
    for (const e of entries) {
      const kind = ET_NAMES[e.name];
      if (!kind) {
        continue;
      }

      // Same event: the entry's startTime is the event's timeStamp.
      let p = this.#pending.find(
        (x) => x.latency === undefined && x.kind === kind && Math.abs(x.t0 - e.startTime) < 1,
      );
      if (!p && e.interactionId) {
        p = this.#pending.find((x) => x.interactionId === e.interactionId);
      }

      if (!p && (e.name === 'pointerup' || e.name === 'click' || e.name === 'keyup')) {
        // Its pointerdown or keydown was below the threshold (no entry, so no interactionId on the pending record): the
        // latest interaction of its kind that started before it and is not linked to another interaction.
        for (let i = this.#pending.length - 1; i >= 0; i--) {
          const x = this.#pending[i];
          if (x.kind === kind && x.interactionId === undefined && x.t0 < e.startTime + 1) {
            p = x;
            break;
          }
        }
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
      this.#cancelFrame(); // every input of the armed frame gave up: that frame's callback has nothing to measure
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
    const attrs = {
      [ATTR.INTERACTION_TYPE]: p.kind,
      [ATTR.UI_SURFACE]: p.surface,
      [ATTR.MEASURE_SOURCE]: source,
    };
    const kept =
      p.ctx !== undefined &&
      (p.ctx.sampled || latency >= this.#o.slowSpanMs || this.#unsampled.get(p.ctx) === 'error');
    // The span below is kept, so the point can name it as its exemplar.
    recorder.histogram(
      METRIC.INTERACTION_LATENCY,
      latency,
      attrs,
      kept ? { traceId: p.ctx.traceId, spanId: p.ctx.spanId } : undefined,
    );
    this.#stats.measured++;
    if (p.ctx) {
      const startMs = clock.now() - (env.now() - p.t0);
      const span: Omit<SpanRecord, 'kind'> = {
        name: SPAN.INTERACTION,
        traceId: p.ctx.traceId,
        spanId: p.ctx.spanId,
        startMs,
        endMs: startMs + latency,
        status: 'ok',
        attrs: {
          ...attrs,
          [ATTR.SAMPLING_REASON]: p.ctx.sampled
            ? 'head'
            : latency >= this.#o.slowSpanMs
              ? 'slow'
              : 'error',
        },
      };
      if (kept) {
        this.#unsampled.delete(p.ctx);
        recorder.span(span);
      } else {
        this.#unsampled.set(p.ctx, span);
      }
    }
  }
}
