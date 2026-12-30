// The page's telemetry as ui-next/main.tsx starts it, before the first binding call: the recorder, the binding tracer at
// `Call.ByID` (wailsCall.ts), and the level, which starts `off` and follows the host.
//
// The level: the page has no boot data for it, so it asks the host once (`TelemetryClient.Level()`) and then follows the
// `telemetry/level` event. Until an answer comes, and whenever an answer is missing or not a level this page knows, the level
// is `off`: no collectors, no rAF or timers, no fetch interceptor, nothing sent. The traced `Call.ByID` then calls straight
// through. An event that arrives before the first read answers wins over that answer, which is older.
//
// The IPC heartbeat (heartbeat.ts) follows the same level: at `off` the page holds no ping listener.

import { BINDING_NAMES } from './bindingNames.gen';
import { BINDING_ALLOW_LIST } from './bindingOps';
import type { IngestFn } from './batcher';
import { createPageHeartbeat, type HeartbeatOptions } from './heartbeat';
import { installUiTelemetry, type InstallOptions, type UiTelemetry } from './index';
import type { ConsentLevel } from './types';
import { installCallTracer } from './wailsCall';

const LEVELS: readonly ConsentLevel[] = ['off', 'local', 'crash', 'error', 'all'];

/** A level the host published, as this page can use it: anything else is `off`. */
export function consentLevelOf(state: unknown): ConsentLevel {
  const level =
    typeof state === 'object' && state !== null ? (state as { level?: unknown }).level : state;
  return typeof level === 'string' && (LEVELS as readonly string[]).includes(level)
    ? (level as ConsentLevel)
    : 'off';
}

/** Where the level comes from: the host's binding for the first read, its event after that (shell/settings/view/telemetryLevel.ts). */
export type LevelFeed = {
  readonly read: () => Promise<unknown>;
  readonly subscribe: (listener: (state: unknown) => void) => () => void;
};

export type BootOptions = {
  readonly ingest: IngestFn;
  readonly levels: LevelFeed;
  /** The host's heartbeat pings and the Pong binding; without them the page answers no pings. `visible` defaults to the
   * document's visibility. */
  readonly heartbeat?: Omit<HeartbeatOptions, 'visible'> & {
    readonly visible?: HeartbeatOptions['visible'];
  };
  /** The surface the window shows now; `other` until the shell says more. */
  readonly getSurface?: () => string;
  /** Told each level the host gives, after the telemetry has it: the first answer or event, and each change after it. Not told the `off` the page starts at. */
  readonly onLevel?: (level: ConsentLevel) => void;
  /** Tests only: what installUiTelemetry gets besides the above. */
  readonly install?: Partial<
    Omit<InstallOptions<Record<string, unknown>>, 'ingest' | 'level' | 'getSurface'>
  >;
};

export type BootedTelemetry = {
  readonly telemetry: UiTelemetry<Record<string, unknown>>;
  /** False when another install already held `Call.ByID` (bindings stay traced by that one). */
  readonly tracing: boolean;
  dispose(): Promise<void>;
};

function documentVisible(): boolean {
  return (
    (globalThis as { document?: { visibilityState?: string } }).document?.visibilityState ===
    'visible'
  );
}

export function bootUiTelemetry(opts: BootOptions): BootedTelemetry {
  const telemetry = installUiTelemetry<Record<string, unknown>>({
    allow: BINDING_ALLOW_LIST,
    ...opts.install,
    ingest: opts.ingest,
    level: 'off',
    getSurface: opts.getSurface ?? (() => 'other'),
  });

  const tracer = installCallTracer((byID) => telemetry.traceCallByID(byID, BINDING_NAMES));

  const heartbeat = opts.heartbeat
    ? createPageHeartbeat({ ...opts.heartbeat, visible: opts.heartbeat.visible ?? documentVisible })
    : undefined;
  const setLevel = (level: ConsentLevel): void => {
    telemetry.setLevel(level);
    heartbeat?.setLevel(level);
  };

  let heard = false;
  let disposed = false;
  const apply = (state: unknown) => {
    const level = consentLevelOf(state);
    setLevel(level);
    opts.onLevel?.(level);
  };

  const unsubscribe = opts.levels.subscribe((state) => {
    heard = true;
    if (!disposed) {
      apply(state);
    }
  });
  void opts.levels.read().then(
    (state) => {
      if (!heard && !disposed) {
        apply(state);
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
      heartbeat?.dispose();
      tracer.uninstall();
      await telemetry.dispose();
    },
  };
}
