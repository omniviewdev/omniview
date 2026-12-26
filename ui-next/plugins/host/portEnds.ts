import type { PortForwardEndReasonV1 } from '@omniviewdev/runtime/ui/pages/v1';

// How a page hears that its forward ended (`PortForwardSessionV1.ended`) where the host has no event for it. The host says that a forward was closed, and the window knows that a plugin stopped: both reach the ledger (`portLedger.ts`). A tunnel
// that fails, or that goes with its connection, stays in the host's list as Failed or Stopped and nobody is told. So the list is read while a page waits for such a forward: at once when it begins to wait, when the forward's connection goes, and
// every `CHECK_MS`. One timer and one read for all forwards of a plugin in a connection, none for a forward nobody waits for, and none while the window is hidden.

/** How often the host's list is read while a page waits for the end of a forward. */
export const CHECK_MS = 5000;

/** How long one read may take. */
export const READ_TIMEOUT_MS = 10_000;

/** After so many reads in a row that failed, a forward counts as one that nobody can say anything of. */
export const MAX_FAILED_READS = 3;

/** The host's list of a plugin's forwards in a connection, and whether that connection is connected. */
export type TunnelFeed = {
  readonly list: (plugin: string, connection: string) => PromiseLike<ReadonlyArray<{ readonly id: string; readonly state: string } | null> | null>;
  /** `undefined` for a connection the window does not know. */
  readonly connected: (plugin: string, connection: string) => boolean | undefined;
  /** Calls `listener` when a connection may have come or gone. */
  readonly onConnections: (listener: () => void) => () => void;
  /** Whether a person can see the window. */
  readonly visible: () => boolean;
};

export type EndWatch = {
  /** Calls `ended` once if the forward is found to have ended; answers what stops the watch. */
  readonly watch: (plugin: string, connection: string, session: string, ended: (reason: PortForwardEndReasonV1) => void) => () => void;
};

type Watched = { readonly session: string; readonly ended: (reason: PortForwardEndReasonV1) => void; missing: boolean; failed: number };
type Group = { readonly plugin: string; readonly connection: string; readonly watched: Set<Watched>; connected: boolean | undefined; reading: boolean; again: boolean };

const RUNS = new Set(['ACTIVE', 'PAUSED']);

/** The answer, or a rejection when there is none in time. */
async function inTime<T>(answer: PromiseLike<T>): Promise<T> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  try {
    return await Promise.race([answer, new Promise<never>((_, reject) => {
      timer = setTimeout(() => {
        reject(new Error('The host did not answer in time.'));
      }, READ_TIMEOUT_MS);
    })]);
  } finally {
    clearTimeout(timer);
  }
}

export function createEndWatch(feed: TunnelFeed): EndWatch {
  const groups = new Map<string, Group>();
  let timer: ReturnType<typeof setInterval> | undefined;
  let stopConnections: (() => void) | undefined;

  const drop = (key: string, group: Group, watched: Watched): void => {
    if (group.watched.delete(watched) && group.watched.size === 0) {
      groups.delete(key);
    }

    if (groups.size === 0) {
      clearInterval(timer);
      timer = undefined;
      stopConnections?.();
      stopConnections = undefined;
    }
  };

  const end = (key: string, group: Group, watched: Watched, state: string | undefined): void => {
    if (group.watched.has(watched)) {
      drop(key, group, watched);
      watched.ended(state === 'FAILED' ? 'failed' : feed.connected(group.plugin, group.connection) === false ? 'connection' : 'unknown');
    }
  };

  const read = async (key: string, group: Group): Promise<void> => {
    if (group.reading) {
      group.again = true;
      return;
    }

    group.reading = true;
    // Those waited for before the host is asked: an answer says nothing of a forward that was made after it.
    await Promise.resolve();
    const asked = [...group.watched];
    try {
      const states = new Map((await inTime(feed.list(group.plugin, group.connection)) ?? []).flatMap((session) => (session === null ? [] : [[session.id, session.state] as const])));
      for (const watched of asked) {
        watched.failed = 0;
        const state = states.get(watched.session);
        if (state !== undefined && RUNS.has(state)) {
          watched.missing = false;
        } else if (state === undefined && !watched.missing) {
          // Its close may be on its way to the window, and says more.
          watched.missing = true;
        } else {
          end(key, group, watched, state);
        }
      }
    } catch {
      // A list that cannot be read says nothing of a forward, so it is read again, a few times.
      for (const watched of asked) {
        watched.failed += 1;
        if (watched.failed >= MAX_FAILED_READS) {
          end(key, group, watched, undefined);
        }
      }
    } finally {
      group.reading = false;
    }

    if (group.again) {
      group.again = false;
      if (groups.get(key) === group) {
        void read(key, group);
      }
    }
  };

  const check = (): void => {
    if (feed.visible()) {
      for (const [key, group] of groups) {
        void read(key, group);
      }
    }
  };

  const changed = (): void => {
    for (const [key, group] of groups) {
      const before = group.connected;
      group.connected = feed.connected(group.plugin, group.connection);
      if (before === true && group.connected !== true) {
        void read(key, group);
      }
    }
  };

  return {
    watch: (plugin, connection, session, ended) => {
      const key = JSON.stringify([plugin, connection]);
      const group = groups.get(key) ?? { plugin, connection, watched: new Set(), connected: feed.connected(plugin, connection), reading: false, again: false };
      const watched: Watched = { session, ended, missing: false, failed: 0 };
      group.watched.add(watched);
      groups.set(key, group);
      timer ??= setInterval(check, CHECK_MS);
      stopConnections ??= feed.onConnections(changed);
      void read(key, group);
      return () => {
        drop(key, group, watched);
      };
    },
  };
}
