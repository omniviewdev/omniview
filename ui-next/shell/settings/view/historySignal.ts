import { useGraphBinding, type GraphBinding } from '@omniviewdev/runtime/api';
import { useEffect, useRef, useState } from 'react';
import { outageOf, type Outage } from './recordedAccess';

// What tells the views of Resource history in Settings that what the host says of the history changed: a read of the hub that the host keeps current (`useGraphBinding`), as every page of the host follows the graph. The host holds the watch for the window, reads again when what the
// read depends on changed, and tells the view only an answer that differs from the last; the views read nothing by the clock. What a view does with the word is its own: it reads again what it shows (the list of what is recorded, how much the history holds, the record of what a
// person chose). A view that makes a choice reads again for it as well, so a change of its own is never waited for.
//
// The hub tells what it holds of the history as a whole (its size, its pace, whether it can be read), which moves when the host expires or compacts history and when a person chooses another pace. What the host records of one connection, and what a person's choices about its history
// say, are in the hub's answer for that connection, and are not in this one: a view that shows them reads them for each connection when it is told, and when its own choice changes them.

/**
 * What the hub says of every history: the read names no connection, which is the whole of the history, as far as the window may read it. Its answer holds neither what a connection records nor the host's record of one,
 * and carries how many times the hub told the window that either changed (`heard`), so that it moves with both: recording of a connection, and how far the removal of older details or a clearing has gone.
 */
const OF_EVERY_HISTORY = {
  source: 'graph',
  read: 'info',
  request: { pluginID: '' },
} satisfies GraphBinding;

export type HistoryChanges = {
  /** How many times the host told another answer since the view began to follow: a view reads again when it changes. */
  readonly serial: number;
  /** Whether the host keeps the view current: it answered, and follows what the answer depends on. Not live is drawn as the page's mark says it. */
  readonly live: boolean;
  /** Why the history records nothing at all now, and nothing when it can or the host has not said. */
  readonly outage: Outage | undefined;
};

/** Follows what the hub says of the history, for as long as the view is drawn: the one binding of the window that every view of the page shares. */
export function useHistoryChanges(): HistoryChanges {
  const { data, state } = useGraphBinding(OF_EVERY_HISTORY);
  const [serial, setSerial] = useState(0);
  const seen = useRef<unknown>(undefined);
  useEffect(() => {
    // What the host says first is what it holds now: nothing changed. A later answer that differs is a change.
    if (data === undefined) {
      return;
    }

    if (seen.current !== undefined && seen.current !== data) {
      setSerial((count) => count + 1);
    }

    seen.current = data;
  }, [data]);
  return {
    serial,
    live: state.phase === 'ready' && state.freshness !== 'stale',
    outage: data === undefined ? undefined : outageOf(data),
  };
}
