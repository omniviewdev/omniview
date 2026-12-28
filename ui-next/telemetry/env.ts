// The slice of the page the collectors use, so tests can drive frames, visibility, focus and observers by hand.

export type PerfEntryLike = {
  readonly entryType: string;
  readonly name: string;
  readonly startTime: number;
  readonly duration: number;
  readonly interactionId?: number;
  readonly blockingDuration?: number;
  readonly scripts?: ReadonlyArray<{ readonly sourceURL?: string; readonly duration?: number }>;
};

export type PerfObserverLike = { observe(opts: Record<string, unknown>): void; disconnect(): void };
export type PerfObserverCtor = {
  readonly supportedEntryTypes?: readonly string[];
  new (cb: (list: { getEntries(): readonly PerfEntryLike[] }) => void): PerfObserverLike;
};

export type Listener = (event: any) => void;

export type PageEnv = {
  readonly PerformanceObserver?: PerfObserverCtor;
  /** performance.now(): ms since timeOrigin. Same time base as Event.timeStamp and PerformanceEntry.startTime. */
  now(): number;
  raf(cb: (t: number) => void): number;
  cancelRaf(id: number): void;
  visible(): boolean;
  focused(): boolean;
  on(
    target: 'window' | 'document',
    type: string,
    fn: Listener,
    opts?: { capture?: boolean; passive?: boolean },
  ): () => void;
  observeMutations?(cb: () => void): () => void;
  onScreenChange?(cb: () => void): () => void;
  setTimeout(fn: () => void, ms: number): unknown;
  clearTimeout(handle: unknown): void;
};

export function supports(env: PageEnv, entryType: string): boolean {
  return !!env.PerformanceObserver?.supportedEntryTypes?.includes(entryType);
}

/** The real page. Not exercised by the Node tests (no DOM); kept tiny so review is easy. */
export function browserEnv(): PageEnv {
  const w = globalThis as unknown as Window & typeof globalThis;
  return {
    now: () => w.performance.now(),
    raf: (cb) => w.requestAnimationFrame(cb),
    cancelRaf: (id) => {
      w.cancelAnimationFrame(id);
    },
    visible: () => w.document.visibilityState === 'visible',
    focused: () => w.document.hasFocus(),
    on(target, type, fn, opts) {
      const t = target === 'window' ? w : w.document;
      t.addEventListener(type, fn, opts);
      return () => {
        t.removeEventListener(type, fn, opts);
      };
    },
    onScreenChange(cb) {
      const screen = w.screen;
      if (screen instanceof EventTarget) {
        screen.addEventListener('change', cb);
      }

      return () => {
        if (screen instanceof EventTarget) {
          screen.removeEventListener('change', cb);
        }
      };
    },
    observeMutations(cb) {
      // childList + characterData only: attribute churn (hover classes, aria) is not "the page changed".
      const mo = new w.MutationObserver(cb);
      mo.observe(w.document.body ?? w.document.documentElement, {
        subtree: true,
        childList: true,
        characterData: true,
      });
      return () => {
        mo.disconnect();
      };
    },
    PerformanceObserver: (w as { PerformanceObserver?: PerfObserverCtor }).PerformanceObserver,
    setTimeout: (fn, ms) => w.setTimeout(fn, ms),
    clearTimeout: (h) => {
      w.clearTimeout(h as number);
    },
  };
}
