import type { LogFeedSourceState } from '../../log/types';
import type { StatusIndicator } from '../Status/roles';

/** What a chip draws for a source that is in a state worth a mark: the glyph of its role (the kit's `Status` table, one glyph for one meaning) and the word, which the tooltip and the description say. */
export type SourceMark = StatusIndicator & { readonly word: string };

/**
 * A source that streams, and one that is only in the catalog, have no mark: the chip says it by being pressed or not. Connecting and reconnecting are work in motion (the loader), waiting and pending are work that
 * has not started (the clock), ended and removed are over and nothing is wrong (stopped), failed is an error.
 */
const MARKS: Readonly<Partial<Record<LogFeedSourceState, SourceMark>>> = {
  connecting: { role: 'progress', word: 'Connecting' },
  reconnecting: { role: 'progress', word: 'Reconnecting' },
  waiting: { role: 'progress', queued: true, word: 'Waiting' },
  pending: { role: 'progress', queued: true, word: 'Pending' },
  ended: { role: 'stopped', word: 'Ended' },
  failed: { role: 'error', word: 'Failed' },
  removed: { role: 'stopped', word: 'Removed' },
};

export function markOf(state: LogFeedSourceState | undefined): SourceMark | undefined {
  return state === undefined ? undefined : MARKS[state];
}
