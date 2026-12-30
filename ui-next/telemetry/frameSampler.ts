// rAF frame-time sampler: `omniview.ui.frame.duration` and `omniview.ui.long_frame.count` (contract 7).
//
// It runs only while the window is visible, focused and *active* (input or a DOM change in the last `idleMs`). An idle
// page still gets rAF at the display's refresh rate; sampling it would fill the histogram with perfect 16.7 ms frames
// and cost a wake-up per vsync for nothing. Where Long Animation Frames exist (WebView2/Chromium), long frames come from
// LoAF entries, which also name the script that blocked, so a long frame is attributed to a plugin by the host's own
// module map. WKWebView and WebKitGTK have neither LoAF nor Event Timing: there the rAF gap is the measure.

import type { DisplayRefreshClass } from '../../telemetry/gen/ts/telemetry.gen';
import type { PageEnv, PerfEntryLike, PerfObserverLike } from './env';
import { supports } from './env';
import type { Attrs, Recorder } from './types';
import { ATTR, isPluginId, LONG_FRAME_MS, METRIC } from './registry';

export type FrameSamplerOptions = {
  readonly env: PageEnv;
  readonly recorder: Recorder;
  /** Current route surface (already an `omniview.ui.surface` enum value). Called once per long frame and per frame; keep it a variable read. */
  readonly getSurface: () => string;
  /** Stop sampling this long after the last input or DOM mutation. */
  readonly idleMs?: number;
  /** Gaps above this are suspensions (sleep, occlusion), not frames. */
  readonly maxGapMs?: number;
  /** Mean self time per frame above which the sampler duty-cycles. */
  readonly budgetMs?: number;
  readonly dutyOnMs?: number;
  readonly dutyOffMs?: number;
  /** Host-owned: maps a LoAF script URL to a plugin id (from the module loader), `undefined` for host code. */
  readonly resolvePlugin?: (scriptUrl: string) => string | undefined;
  /** Force the rAF path even when LoAF exists (tests, A/B). */
  readonly disableLoaf?: boolean;
};

export type FrameSamplerStats = {
  frames: number;
  longFrames: number;
  droppedGaps: number;
  selfMsTotal: number;
  selfMsMax: number;
  ticks: number;
  running: boolean;
  degraded: boolean;
  source: 'raf' | 'loaf';
};

const BUDGET_WINDOW = 120;

// Estimate effective cadence, not panel hardware. A missed vsync can double a gap exactly:
// do not accept a slower band without a display signal. Reject late callbacks and throttling.
class RefreshEstimate {
  value: DisplayRefreshClass = 'unknown';
  #fastestHz = 0;
  #mean = 0;
  #samples = 0;
  #misses = 0;

  reset(): void {
    this.value = 'unknown';
    this.#fastestHz = 0;
    this.#samples = 0;
    this.#misses = 0;
  }

  observe(gap: number, lag: number): void {
    const usable = gap >= 2 && gap <= 18 && lag < gap / 4;
    if (!usable || (this.#samples && Math.abs(gap - this.#mean) > this.#mean * 0.06)) {
      this.#samples = 0;
    }

    if (usable) {
      this.#samples = Math.min(24, this.#samples + 1);
      this.#mean += (gap - this.#mean) / this.#samples;
    }

    if (this.#samples < 24) {
      // Preserve the class on isolated stalls, including the very frames measured as long.
      if (usable && this.value !== 'unknown' && Math.abs(gap * this.#fastestHz - 1000) <= 60) {
        this.#misses = 0;
      } else if (++this.#misses >= 8) {
        this.value = 'unknown';
      }

      return;
    }

    this.#misses = 0;
    const hz = 1000 / this.#mean;
    this.#fastestHz = Math.max(this.#fastestHz, hz);
    if (hz < this.#fastestHz * 0.94) {
      this.value = 'unknown';
    } else {
      this.value = hz >= 139 ? 'r144+' : hz >= 85 ? 'r90-120' : 'r60';
    }
  }
}

export class FrameSampler {
  readonly #o: Required<Omit<FrameSamplerOptions, 'resolvePlugin' | 'disableLoaf'>> &
    Pick<FrameSamplerOptions, 'resolvePlugin' | 'disableLoaf'>;
  readonly #cleanups: Array<() => void> = [];
  #rafId: number | undefined;
  #lastT: number | undefined;
  #lastActivity = -Infinity;
  #started = false;
  #loaf: PerfObserverLike | undefined;
  #degraded = false;
  #offPhase = false;
  #phaseStart = 0;
  #offTimer: unknown;
  #windowTicks = 0;
  #windowSelf = 0;
  #flushTicks = 0;
  #flushSelf = 0;
  /** Frozen attribute sets per surface: the aggregator keys a frozen object once (metrics.ts), so a tick allocates nothing. */
  readonly #attrsBySurface = new Map<string, Attrs>();
  readonly #refresh = new RefreshEstimate();
  readonly #stats: FrameSamplerStats = {
    frames: 0,
    longFrames: 0,
    droppedGaps: 0,
    selfMsTotal: 0,
    selfMsMax: 0,
    ticks: 0,
    running: false,
    degraded: false,
    source: 'raf',
  };

  constructor(opts: FrameSamplerOptions) {
    this.#o = {
      idleMs: 2000,
      maxGapMs: 10_000,
      budgetMs: 0.05,
      dutyOnMs: 1000,
      dutyOffMs: 4000,
      ...opts,
    };
  }

  start(): void {
    if (this.#started) {
      return;
    }

    this.#started = true;
    const { env } = this.#o;
    const activity = () => {
      this.noteActivity();
    };

    const update = () => {
      this.#update();
    };

    const recalibrate = () => {
      this.#refresh.reset();
    };

    if (env.onScreenChange) {
      this.#cleanups.push(env.onScreenChange(recalibrate));
    }

    const opts = { capture: true, passive: true };
    this.#cleanups.push(
      env.on('document', 'visibilitychange', update),
      env.on('window', 'resize', recalibrate),
      env.on('window', 'focus', activity),
      env.on('window', 'blur', update),
      env.on('window', 'pointerdown', activity, opts),
      env.on('window', 'pointermove', activity, opts),
      env.on('window', 'keydown', activity, opts),
      env.on('window', 'wheel', activity, opts),
      env.on('document', 'scroll', activity, opts),
    );
    if (env.observeMutations) {
      this.#cleanups.push(env.observeMutations(activity));
    }

    if (!this.#o.disableLoaf && supports(env, 'long-animation-frame') && env.PerformanceObserver) {
      this.#stats.source = 'loaf';
      this.#loaf = new env.PerformanceObserver((list) => {
        this.#onLoaf(list.getEntries());
      });
      this.#loaf.observe({ type: 'long-animation-frame', buffered: false });
    }

    this.noteActivity();
  }

  stop(): void {
    if (!this.#started) {
      return;
    }

    this.#started = false;
    for (const c of this.#cleanups.splice(0)) {
      c();
    }

    this.#loaf?.disconnect();
    this.#loaf = undefined;
    if (this.#offTimer !== undefined) {
      this.#o.env.clearTimeout(this.#offTimer);
    }

    this.#offTimer = undefined;
    this.#offPhase = false; // the cancelled timer would have cleared it: a restart must be able to sample
    this.#halt();
    // Not drained by now (a final figure is drained before stopping): it belongs to the period that just ended.
    this.#flushTicks = 0;
    this.#flushSelf = 0;
  }

  /** Input or DOM change: (re)arms sampling. Hot path (pointermove): one clock read and a compare. */
  noteActivity(): void {
    this.#lastActivity = this.#o.env.now();
    if (this.#rafId === undefined) {
      this.#update();
    }
  }

  stats(): Readonly<FrameSamplerStats> {
    return { ...this.#stats, running: this.#rafId !== undefined, degraded: this.#degraded };
  }

  /** Emits the sampler's own mean cost per frame since the last drain (`omniview.telemetry.self.duration`). */
  drainSelf(): void {
    if (this.#flushTicks === 0) {
      return;
    }

    this.#o.recorder.histogram(METRIC.TELEMETRY_SELF, this.#flushSelf / this.#flushTicks, {
      [ATTR.TELEMETRY_COMPONENT]: 'frame_sampler',
    });
    this.#flushTicks = 0;
    this.#flushSelf = 0;
  }

  #wantRun(): boolean {
    const { env, idleMs } = this.#o;
    return (
      this.#started &&
      !this.#offPhase &&
      env.visible() &&
      env.focused() &&
      env.now() - this.#lastActivity < idleMs
    );
  }

  #update(): void {
    if (this.#wantRun()) {
      if (this.#rafId === undefined) {
        this.#lastT = undefined;
        this.#phaseStart = this.#o.env.now();
        this.#rafId = this.#o.env.raf(this.#tick);
      }
    } else {
      this.#halt();
    }
  }

  #halt(): void {
    if (this.#rafId !== undefined) {
      this.#o.env.cancelRaf(this.#rafId);
    }

    this.#rafId = undefined;
    this.#lastT = undefined;
    this.#refresh.reset();
  }

  readonly #tick = (t: number): void => {
    const { env, recorder } = this.#o;
    const s0 = env.now();
    this.#rafId = undefined;
    const last = this.#lastT;
    this.#lastT = t;
    if (last !== undefined) {
      const gap = t - last;
      if (gap > this.#o.maxGapMs || gap <= 0) {
        this.#stats.droppedGaps++;
        this.#refresh.reset();
      } else {
        this.#refresh.observe(gap, s0 - t);
        const surface = this.#o.getSurface();
        let attrs = this.#attrsBySurface.get(surface);
        if (attrs?.[ATTR.REFRESH_CLASS] !== this.#refresh.value) {
          const cache = attrs !== undefined || this.#attrsBySurface.size < 64;
          attrs = Object.freeze({
            [ATTR.UI_SURFACE]: surface,
            [ATTR.MEASURE_SOURCE]: 'raf',
            [ATTR.REFRESH_CLASS]: this.#refresh.value,
          });
          if (cache) {
            this.#attrsBySurface.set(surface, attrs);
          }
        }

        recorder.histogram(METRIC.FRAME_DURATION, gap, attrs);
        this.#stats.frames++;
        if (gap > LONG_FRAME_MS && !this.#loaf) {
          recorder.count(METRIC.LONG_FRAME_COUNT, 1, attrs);
          this.#stats.longFrames++;
        }
      }
    }

    if (this.#degraded && s0 - this.#phaseStart >= this.#o.dutyOnMs) {
      this.#enterOffPhase();
    } else if (this.#wantRun()) {
      this.#rafId = env.raf(this.#tick);
    } else {
      this.#halt();
    }

    const self = env.now() - s0;
    this.#account(self);
  };

  #account(self: number): void {
    const st = this.#stats;
    st.ticks++;
    st.selfMsTotal += self;
    if (self > st.selfMsMax) {
      st.selfMsMax = self;
    }

    this.#flushTicks++;
    this.#flushSelf += self;
    this.#windowTicks++;
    this.#windowSelf += self;
    if (this.#windowTicks >= BUDGET_WINDOW) {
      const mean = this.#windowSelf / this.#windowTicks;
      if (!this.#degraded && mean > this.#o.budgetMs) {
        this.#degraded = true;
      } else if (this.#degraded && mean < this.#o.budgetMs / 2) {
        this.#degraded = false;
      }

      this.#windowTicks = 0;
      this.#windowSelf = 0;
    }
  }

  #enterOffPhase(): void {
    this.#halt();
    this.#offPhase = true;
    this.#offTimer = this.#o.env.setTimeout(() => {
      this.#offTimer = undefined;
      this.#offPhase = false;
      this.#update();
    }, this.#o.dutyOffMs);
  }

  #onLoaf(entries: readonly PerfEntryLike[]): void {
    const { env, recorder } = this.#o;
    // The rAF path's rule: a visible, focused, active window. The observer stays connected while rAF sleeps, so it is
    // applied here too; activity is judged at the frame's start (an input inside the frame counts for it).
    if (!env.visible() || !env.focused()) {
      return;
    }

    for (const e of entries) {
      if (e.duration <= LONG_FRAME_MS || e.startTime - this.#lastActivity >= this.#o.idleMs) {
        continue;
      }

      const attrs: Record<string, string> = {
        [ATTR.UI_SURFACE]: this.#o.getSurface(),
        [ATTR.MEASURE_SOURCE]: 'loaf',
        [ATTR.REFRESH_CLASS]: this.#refresh.value,
      };
      if (this.#o.resolvePlugin && e.scripts?.length) {
        let worst = e.scripts[0];
        for (const s of e.scripts) {
          if ((s.duration ?? 0) > (worst.duration ?? 0)) {
            worst = s;
          }
        }

        const id = worst.sourceURL ? this.#o.resolvePlugin(worst.sourceURL) : undefined;
        attrs[ATTR.ATTRIBUTED_PLUGIN] = isPluginId(id) ? id : 'host';
      }

      recorder.count(METRIC.LONG_FRAME_COUNT, 1, attrs);
      this.#stats.longFrames++;
    }
  }
}
