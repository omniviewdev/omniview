// The page's telemetry as ui-next/main.tsx starts it, before the first binding call: the recorder, the binding tracer at
// `Call.ByID` (wailsCall.ts), and the level, which starts `off` and follows the host.
//
// The level: the page has no boot data for it, so it asks the host once (`TelemetryClient.Level()`) and then follows the
// `telemetry/level` event. Until an answer comes, and whenever an answer is missing or not a level this page knows, the level
// is `off`: no collectors, no rAF or timers, no fetch interceptor, nothing sent. The traced `Call.ByID` then calls straight
// through. An event that arrives before the first read answers wins over that answer, which is older.

import { BINDING_NAMES } from './bindingNames.gen';
import { BINDING_ALLOW_LIST } from './bindingOps';
import type { IngestFn } from './batcher';
import { installUiTelemetry, type InstallOptions, type UiTelemetry } from './index';
import type { ConsentLevel } from './types';
import { installCallTracer } from './wailsCall';

const LEVELS: readonly ConsentLevel[] = ['off', 'local', 'crash', 'error', 'all'];

/** A level the host published, as this page can use it: anything else is `off`. */
export function consentLevelOf(state: unknown): ConsentLevel {
  const level = typeof state === 'object' && state !== null ? (state as { level?: unknown }).level : state;
  return typeof level === 'string' && (LEVELS as readonly string[]).includes(level) ? (level as ConsentLevel) : 'off';
}

/** Where the level comes from: the host's binding for the first read, its event after that (shell/settings/view/telemetryLevel.ts). */
export type LevelFeed = {
  readonly read: () => Promise<unknown>;
  readonly subscribe: (listener: (state: unknown) => void) => () => void;
};

export type BootOptions = {
  readonly ingest: IngestFn;
  readonly levels: LevelFeed;
  /** The surface the window shows now; `other` until the shell says more. */
  readonly getSurface?: () => string;
  /** Tests only: what installUiTelemetry gets besides the above. */
  readonly install?: Partial<Omit<InstallOptions<Record<string, unknown>>, 'ingest' | 'level' | 'getSurface'>>;
};

export type BootedTelemetry = {
  readonly telemetry: UiTelemetry<Record<string, unknown>>;
  /** False when another install already held `Call.ByID` (bindings stay traced by that one). */
  readonly tracing: boolean;
  dispose(): Promise<void>;
};

export function bootUiTelemetry(opts: BootOptions): BootedTelemetry {
  const telemetry = installUiTelemetry<Record<string, unknown>>({
    allow: BINDING_ALLOW_LIST,
    ...opts.install,
    ingest: opts.ingest,
    level: 'off',
    getSurface: opts.getSurface ?? (() => 'other'),
  });

  const tracer = installCallTracer((byID) => telemetry.traceCallByID(byID, BINDING_NAMES));

  let heard = false;
  let disposed = false;
  const unsubscribe = opts.levels.subscribe((state) => {
    heard = true;
    if (!disposed) {
      telemetry.setLevel(consentLevelOf(state));
    }
  });
  void opts.levels
    .read()
    .then(
      (state) => {
        if (!heard && !disposed) {
          telemetry.setLevel(consentLevelOf(state));
        }
      },
      () => undefined,
    );

  return {
    telemetry,
    tracing: tracer.installed,
    async dispose() {
      disposed = true;
      unsubscribe();
      tracer.uninstall();
      await telemetry.dispose();
    },
  };
}
