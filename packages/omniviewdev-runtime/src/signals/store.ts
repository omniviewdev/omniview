/**
 * What equal signal reads share: one entry for each request that somebody is reading, started by its first reader and stopped by its last, which keeps nothing of it. A document that is hidden is told to the entries that watch.
 */

import { useCallback, useSyncExternalStore } from 'react';
import { endingSignal } from '../hooks/boundPlugin';

/** What an entry runs while it is read. */
export interface Running {
  readonly stop: () => void;
  readonly refresh: () => void;
  /** Told when the document is hidden or seen again, by an entry that does something else then. */
  readonly seen?: (seen: boolean) => void;
}

interface Entry {
  snapshot: unknown;
  readonly listeners: Set<() => void>;
  running: Running;
}

const entries = new Map<string, Entry>();

export const documentSeen = (): boolean =>
  typeof document === 'undefined' || document.visibilityState !== 'hidden';

const seenChanged = (): void => {
  const seen = documentSeen();
  for (const { running } of entries.values()) {
    running.seen?.(seen);
  }
};

/** Starts what `key` names: the key says all of the request, so that it is all an entry is made of. A constant of its module. */
export type Open<Snapshot> = (key: string, publish: (snapshot: Snapshot) => void) => Running;

function start<Snapshot>(key: string, initial: Snapshot, open: Open<Snapshot>): Entry {
  const entry: Entry = {
    snapshot: initial,
    listeners: new Set(),
    running: { stop: () => undefined, refresh: () => undefined },
  };
  if (entries.size === 0 && typeof document !== 'undefined') {
    document.addEventListener('visibilitychange', seenChanged);
  }

  entries.set(key, entry);
  entry.running = open(key, (snapshot) => {
    entry.snapshot = snapshot;
    for (const listener of [...entry.listeners]) {
      listener();
    }
  });
  return entry;
}

/** Stops an entry that nobody reads any more. Asked a turn after its last reader left, so that a reader which leaves and comes back in one commit finds it. */
function release(key: string, entry: Entry): void {
  if (entry.listeners.size > 0 || entries.get(key) !== entry) {
    return;
  }

  entries.delete(key);
  entry.running.stop();
  if (entries.size === 0 && typeof document !== 'undefined') {
    document.removeEventListener('visibilitychange', seenChanged);
  }
}

/**
 * The snapshot of the entry that `key` names, which `open` starts where there is none; `initial` without a key. A reader whose load has ended (`endingWith`) leaves then.
 */
export function useShared<Snapshot>(
  key: string | undefined,
  initial: Snapshot,
  open: Open<Snapshot>,
  heard?: (snapshot: Snapshot) => void,
): readonly [Snapshot, () => void] {
  const ends = endingSignal();
  const subscribe = useCallback(
    (changed: () => void) => {
      if (key === undefined || ends?.aborted) {
        return () => undefined;
      }

      const entry = entries.get(key) ?? start(key, initial, open);
      const listener = (): void => {
        // Told as it is published, before anything is rendered of it: a later demand may be rendered in its place.
        heard?.(entry.snapshot as Snapshot);
        changed();
      };
      // A reader that unmounts may be mounted again in the same commit, as StrictMode does; a load that has ended is not, and the next load must find nothing of it.
      // The load is still listened to until the release: it may end in the turn between.
      const leave = (): void => {
        if (entry.listeners.delete(listener)) {
          queueMicrotask(() => {
            ends?.removeEventListener('abort', ended);
            release(key, entry);
          });
        }
      };
      const ended = (): void => {
        entry.listeners.delete(listener);
        release(key, entry);
      };

      entry.listeners.add(listener);
      ends?.addEventListener('abort', ended, { once: true });
      return leave;
    },
    [key, ends, open, initial, heard],
  );
  const snapshot = useSyncExternalStore(
    subscribe,
    () =>
      ((key === undefined || ends?.aborted ? undefined : entries.get(key)?.snapshot) as
        | Snapshot
        | undefined) ?? initial,
  );
  const refresh = useCallback(() => {
    if (key !== undefined) {
      entries.get(key)?.running.refresh();
    }
  }, [key]);

  return [snapshot, refresh];
}
