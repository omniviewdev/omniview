import type { ChipTone, IconName } from '@omniviewdev/kit';
import type {
  GraphHistoryConnectionClear,
  GraphHistoryRemovalFailure,
} from '@omniviewdev/runtime/models';
import { CLEAR } from './historyWords';
import { whenText } from './olderDetailsView';

// What the line of a clearing draws, as plain data over what the host says of a connection's history: the mark and what it says, the count, the bar and the time, and whether the files may still hold what was deleted. No React: a test reads
// it. The glyphs are the ones the older details' removal uses for the same states: a deletion that is under way turns, one that stopped is paused, one that is done is a check, and one whose bytes may stay in the files is half full. A clearing that a person stopped is half full too, as partial is everywhere, in the warning tone since what was left was not deleted.

export type ClearMark = {
  readonly icon: IconName;
  readonly tone: ChipTone;
  /** The glyph turns: a clearing is under way. */
  readonly spin: boolean;
  /** Its accessible name and the first line of its tip: at most three words. */
  readonly label: string;
  /** The one word beside it on the row: what the glyph says, for a person who does not know the glyph yet. */
  readonly word: string;
  /** The words of the state, a tip and a description. */
  readonly detail: string;
};

export type ClearView = {
  readonly state: 'clearing' | 'cleared' | 'stopped';
  readonly mark: ClearMark;
  /** How many records were deleted, so far or in all. Absent until the host has deleted one: it does not know how many there are. */
  readonly deleted: number | undefined;
  /** The one time the line shows, and what it is. */
  readonly time: { readonly text: string; readonly tip: string } | undefined;
  /** A bar is drawn while a clearing is under way, or paused. Its length is never made up: the host does not know how many records are left. */
  readonly bar: 'running' | 'paused' | undefined;
  /** The failure that paused a clearing. */
  readonly failure: GraphHistoryRemovalFailure | undefined;
  /** The clearing has failed so many times that a person may stop it: Stop is offered beside Retry. */
  readonly stoppable: boolean;
  /** The history was cleared but its files may still hold what was deleted. */
  readonly onDisk: boolean;
};

/** The line for what the host says of the history of one connection, or nothing when it is neither being cleared nor was cleared. */
export function clearViewOf(entry: GraphHistoryConnectionClear): ClearView | undefined {
  const deleted = entry.removed > 0 ? entry.removed : undefined;
  switch (entry.state) {
    case 'idle':
      return undefined;
    case 'clearing': {
      const failure = entry.failure;
      return {
        state: 'clearing',
        mark: entry.stopping
          ? {
              icon: 'loader-circle',
              tone: 'info',
              spin: true,
              label: CLEAR.state.stopping,
              word: CLEAR.state.stopping,
              detail: CLEAR.stopping,
            }
          : failure === undefined
            ? {
                icon: 'loader-circle',
                tone: 'info',
                spin: true,
                label: CLEAR.state.clearing,
                word: CLEAR.state.clearing,
                detail: CLEAR.clearing,
              }
            : {
                icon: 'pause',
                tone: 'warning',
                spin: false,
                label: CLEAR.state.paused,
                word: CLEAR.state.paused,
                detail: CLEAR.paused(failure),
              },
        deleted,
        time: undefined,
        // A stop that waits to be delivered is not progress, so no bar: the turning mark says it is under way.
        bar: entry.stopping ? undefined : failure === undefined ? 'running' : 'paused',
        failure,
        onDisk: false,
        stoppable: entry.stoppable,
      };
    }

    case 'cleared': {
      const text = whenText(entry.finished);
      return {
        state: 'cleared',
        mark: {
          icon: entry.compacted ? 'status-success' : 'circle-half',
          tone: 'success',
          spin: false,
          label: entry.compacted ? CLEAR.state.cleared : CLEAR.state.onDisk,
          word: CLEAR.state.cleared,
          detail: CLEAR.done(text, CLEAR.records(entry.removed), entry.compacted),
        },
        deleted: entry.removed,
        time: text === '' ? undefined : { text, tip: CLEAR.time },
        bar: undefined,
        failure: undefined,
        onDisk: !entry.compacted,
        stoppable: false,
      };
    }

    case 'stopped': {
      const text = whenText(entry.finished);
      return {
        state: 'stopped',
        mark: {
          icon: 'circle-half',
          tone: 'warning',
          spin: false,
          label: CLEAR.state.stopped,
          word: CLEAR.state.stopped,
          detail: CLEAR.stopped(text, CLEAR.records(entry.removed), entry.compacted),
        },
        deleted: entry.removed,
        time: text === '' ? undefined : { text, tip: CLEAR.timeStopped },
        bar: undefined,
        failure: undefined,
        stoppable: false,
        onDisk: !entry.compacted,
      };
    }
  }
}
