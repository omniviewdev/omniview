// The page side of the IPC heartbeat (plans/04 section 2.4). While the main window is visible, the host sends
// `telemetry/ping {seq, hostMonoNs}` every 5 s; the page answers at once, in the event handler, with
// `TelemetryClient.Pong(seq, pageVisible)`. The host times the round trip on its own clock: the page measures nothing and
// sends nothing else. `Pong` is a TelemetryClient method, so the binding tracer leaves it out of `binding.duration`.
//
// At `off` the page holds no ping listener at all (plans/04 section 2.9); it subscribes at `local` and above.

import type { ConsentLevel } from './types';

/** Subscribes to the host's ping event; the returned function unsubscribes. */
export type PingSource = (handler: (data: unknown) => void) => () => void;

export type HeartbeatOptions = {
  readonly pings: PingSource;
  /** `TelemetryClient.Pong`. */
  readonly pong: (seq: number, pageVisible: boolean) => unknown;
  /** Whether the page is visible now (`document.visibilityState === 'visible'`). */
  readonly visible: () => boolean;
};

export type PageHeartbeat = {
  setLevel(level: ConsentLevel): void;
  /** Whether the page holds a ping listener now. */
  listening(): boolean;
  dispose(): void;
};

/** The sequence number of a ping, or undefined when the data is not a ping. */
export function pingSeq(data: unknown): number | undefined {
  if (typeof data !== 'object' || data === null) {
    return undefined;
  }

  const seq = (data as { seq?: unknown }).seq;
  return typeof seq === 'number' && Number.isSafeInteger(seq) && seq > 0 ? seq : undefined;
}

export function createPageHeartbeat(opts: HeartbeatOptions): PageHeartbeat {
  let unsubscribe: (() => void) | undefined;
  let disposed = false;

  const answer = (data: unknown): void => {
    const seq = pingSeq(data);
    if (seq === undefined || unsubscribe === undefined) {
      return;
    }

    try {
      // Called synchronously, before the handler returns: the round trip includes nothing of the page's but this.
      const sent = opts.pong(seq, opts.visible());
      if (typeof (sent as { catch?: unknown } | undefined)?.catch === 'function') {
        (sent as Promise<unknown>).catch(() => undefined);
      }
    } catch {
      // A failed pong is a missed sample; the host forgets the ping after 30 s.
    }
  };

  const stop = (): void => {
    const off = unsubscribe;
    unsubscribe = undefined;
    off?.();
  };

  return {
    setLevel(level) {
      if (disposed) {
        return;
      }

      if (level === 'off') {
        stop();
      } else {
        unsubscribe ??= opts.pings(answer);
      }
    },
    listening: () => unsubscribe !== undefined,
    dispose() {
      disposed = true;
      stop();
    },
  };
}
