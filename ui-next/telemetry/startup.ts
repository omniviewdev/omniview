// The page's startup marks (plan 04 §2.8, plans/06 §2.3), relative to `performance.timeOrigin`:
//
// - `js.main.start`: main.tsx's first line (this module is main.tsx's first import, and takes it when it is evaluated);
// - `js.first.commit`: React's first commit (`StartupCommit`, a layout effect in the root);
// - `ui_interactive`: the first frame painted (a double rAF) after the shell's navigation and its first page mounted with
//   data or with an empty state: the first `useReportSettled(true)` of the window (shell/tabs/settle.ts), or the window's
//   no-tab state once the plugins have settled; or that settle itself, when it came before the host gave the level.
//
// They go to the host once, as one `app.startup` record carrying the time origin as epoch milliseconds; the host joins them
// with its own marks on the wall clock (internal/telemetry/frontend_startup.go).
//
// Consent (§2.9): until the host gives the level, the two script marks are held in memory and nothing else runs. At `off`,
// held marks are dropped and nothing more is done: no rAF, no listener, no IPC, for the rest of the document. The double rAF
// starts only once the level is known and is not `off`. A page that settles before the level is known has its settle time
// held in memory instead (one `performance.now()`, no rAF), and that time is its `ui_interactive` once the level arrives and
// is not `off` (in practice the level answers long before the first page settles).

import type { ConsentLevel, StartupRecord } from './types';

export type { StartupRecord } from './types';

export const STARTUP_RECORD_NAME = 'app.startup';

export type StartupMarkName = keyof StartupRecord['marks'];

/** The slice of the page the marks use. `now` is `performance.now()`; `timeOrigin` is `performance.timeOrigin`. */
export type StartupEnv = {
  readonly timeOrigin: number;
  now(): number;
  raf(cb: (t: number) => void): number;
  cancelRaf(id: number): void;
};

export class PageStartup {
  readonly #env: StartupEnv;
  #marks: Partial<Record<StartupMarkName, number>> = {};
  /** The level the host gave; `undefined` until it gives one. */
  #level: ConsentLevel | undefined;
  #settled = false;
  /** When the page settled, if it settled before the level was known: its `ui_interactive` once the level arrives. */
  #settledAt: number | undefined;
  #frame: number | undefined;
  #send: ((record: StartupRecord) => void) | undefined;
  /** Sent, or dropped at `off`: nothing more happens. */
  #done = false;

  constructor(env: StartupEnv) {
    this.#env = env;
  }

  /** Takes a script mark now, or at `at` (ms after the time origin). Only the first of each counts; nothing at `off`. */
  mark(name: 'js.main.start' | 'js.first.commit', at?: number): void {
    if (this.#done || this.#level === 'off' || this.#marks[name] !== undefined) {
      return;
    }

    this.#marks[name] = at ?? this.#env.now();
  }

  /** The shell's first page, or its empty state, has mounted. Only the first call counts. */
  settled(): void {
    if (this.#done || this.#settled || this.#level === 'off') {
      return;
    }

    this.#settled = true;
    if (this.#level === undefined) {
      // No rAF before the level is known: hold the settle time, which is the mark if the level is not `off`.
      this.#settledAt = this.#env.now();
      return;
    }

    this.#waitForPaint();
  }

  /** Where the record goes once it is complete (the page's telemetry). */
  connect(send: (record: StartupRecord) => void): void {
    this.#send = send;
    this.#trySend();
  }

  /** The level the host gave. `off` drops what is held and ends the marks for this document. */
  setLevel(level: ConsentLevel): void {
    if (this.#done) {
      return;
    }

    this.#level = level;
    if (level === 'off') {
      this.#stop();
      return;
    }

    if (this.#settledAt !== undefined && this.#marks.ui_interactive === undefined) {
      this.#marks.ui_interactive = this.#settledAt;
    }

    this.#waitForPaint();
    this.#trySend();
  }

  /** For tests and stats: the marks held now and whether the record went. */
  state(): {
    readonly marks: Readonly<Partial<Record<StartupMarkName, number>>>;
    readonly done: boolean;
    readonly waiting: boolean;
  } {
    return { marks: { ...this.#marks }, done: this.#done, waiting: this.#frame !== undefined };
  }

  #waitForPaint(): void {
    if (
      !this.#settled ||
      this.#level === undefined ||
      this.#level === 'off' ||
      this.#frame !== undefined ||
      this.#marks.ui_interactive !== undefined
    ) {
      return;
    }

    // The first rAF runs before the frame that paints the settled page; the second runs once that frame has painted.
    this.#frame = this.#env.raf(() => {
      this.#frame = this.#env.raf(() => {
        this.#frame = undefined;
        this.#marks.ui_interactive = this.#env.now();
        this.#trySend();
      });
    });
  }

  #trySend(): void {
    if (
      this.#done ||
      this.#send === undefined ||
      this.#level === undefined ||
      this.#level === 'off' ||
      this.#marks.ui_interactive === undefined
    ) {
      return;
    }

    this.#done = true;
    this.#send({
      kind: 'startup',
      name: STARTUP_RECORD_NAME,
      timeOriginMs: this.#env.timeOrigin,
      marks: { ...this.#marks },
    });
  }

  #stop(): void {
    if (this.#frame !== undefined) {
      this.#env.cancelRaf(this.#frame);
      this.#frame = undefined;
    }

    this.#marks = {};
    this.#settledAt = undefined;
    this.#done = true;
  }
}

/** The real page; `undefined` where there is no `performance` (Node tests that import this module). */
function browserStartupEnv(): StartupEnv | undefined {
  const w = globalThis as unknown as Partial<Window & typeof globalThis>;
  const perf = w.performance;
  if (perf === undefined || typeof w.requestAnimationFrame !== 'function') {
    return undefined;
  }

  return {
    timeOrigin: perf.timeOrigin,
    now: () => perf.now(),
    raf: (cb) => w.requestAnimationFrame!(cb),
    cancelRaf: (id) => {
      w.cancelAnimationFrame?.(id);
    },
  };
}

const MAIN_START = typeof performance === 'undefined' ? undefined : performance.now();
const pageEnv = browserStartupEnv();

/** This window's startup marks: `js.main.start` is taken as main.tsx's first import is evaluated. */
export const pageStartup: PageStartup | undefined =
  pageEnv === undefined ? undefined : new PageStartup(pageEnv);
if (MAIN_START !== undefined) {
  pageStartup?.mark('js.main.start', MAIN_START);
}
