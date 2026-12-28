import type { IconName, StatusRole } from '@omniviewdev/kit';
import type { ActivitySeverity } from '../activity';
import type { Operation, OperationState } from './types';

// The words and glyphs of the Operations table (ch16 S122; the mock's `stateWords` and `STATE_FACE`, shell-panel.js:2258-2266). One glyph carries one meaning (X2): work under way is the loader, work that waits is the clock, a
// finished outcome is a check, a cross or a warning, and a task that was cancelled or paused is the neutral minus. The word is the platform's own and keeps its spelling; the role chooses the glyph.

/** What the State column draws: the kit's role for the glyph, and the word. Work that has not started is `progress` with `queued`: the clock, because waiting is not moving (design 13 SR1). */
export type StateFace =
  | { readonly role: 'progress'; readonly queued: boolean; readonly word: string }
  | { readonly role: Exclude<StatusRole, 'progress'>; readonly word: string };

export const STATE_FACES: Readonly<Record<OperationState, StateFace>> = {
  starting: { role: 'progress', queued: true, word: 'Starting' },
  running: { role: 'progress', queued: false, word: 'Running' },
  paused: { role: 'stopped', word: 'Paused' },
  succeeded: { role: 'healthy', word: 'Succeeded' },
  failed: { role: 'error', word: 'Failed' },
  denied: { role: 'stopped', word: 'Denied' },
  cancelled: { role: 'stopped', word: 'Stopped' },
  unknown: { role: 'attention', word: 'Outcome unknown' },
};

/** How bad a message says it is. */
export const TOLD_FACES: Readonly<Record<ActivitySeverity, StateFace>> = {
  error: { role: 'error', word: 'Error' },
  warning: { role: 'attention', word: 'Warning' },
  success: { role: 'healthy', word: 'Success' },
  info: { role: 'info', word: 'Information' },
};

/** What became of the members of a batch, in the order they are said. */
export const BATCH_WORDS = [
  ['succeeded', 'succeeded'],
  ['failed', 'failed'],
  ['denied', 'denied'],
  ['cancelled', 'stopped'],
  ['skipped', 'skipped'],
  ['unknown', 'unknown'],
  ['running', 'running'],
  ['paused', 'paused'],
  ['starting', 'waiting'],
] as const;

/** S84: a request to stop is "Stopping…" until the producer acknowledges it, and never claims a rollback. A change is in motion, so the loader, whatever state the work was in. */
export const CANCELING = 'Stopping…';
/** While a window of the host's asks whether to stop it: nothing stops yet. */
export const ASKING_STOP = 'Waiting for your answer';
/** Why Stop cannot be pressed now, if it cannot. */
export const stopHeld = (cancel: Operation['cancel']): string | undefined =>
  cancel === 'asking' ? ASKING_STOP : cancel === 'requested' ? CANCELING : undefined;
/** The person asked to stop it, and its plugin is not known to have heard of it. */
export const STOP_ASKED_FACE: StateFace = { role: 'progress', queued: true, word: 'Stop asked' };
export const CANCELING_FACE: StateFace = { role: 'progress', queued: false, word: CANCELING };

export const ASKS_FACE: StateFace = { role: 'attention', word: 'Needs an answer' };
export const UNANSWERED_FACE: StateFace = { role: 'stopped', word: 'Not answered' };
export const DECLINED_FACE: StateFace = { role: 'stopped', word: 'Canceled' };
export const UNFOLLOWED_FACE: StateFace = { role: 'stopped', word: 'Not watched' };
export const PARTIAL_FACE: StateFace = { role: 'error', word: 'Partially succeeded' };
/** Brings the question of a run to the front. */
export const ANSWER = 'Answer';
export const OPENING_RETRY = 'Opening retry…';
/** Why the outcome of a run is unknown: nobody was left to say it. */
export const CONTACT_LOST = 'Contact lost.';
export const STOP = 'Stop…';

/** The glyph of Open: the mock's `LuExternalLink`, by name: the kit's registry has it since G3. */
export const OPEN_ICON: IconName = 'external-link';

/** Whether Stop ends only the watching: what it started goes on by itself, and of a batch every member was sent. The host finds the same for itself before it stops without a question. */
export const onlyWatches = ({ leavesWork, batch }: Operation): boolean =>
  leavesWork === true &&
  (batch?.kind !== 'parent' || (batch.observed === batch.total && batch.states.starting === 0));
export const stopLabel = (row: Operation): string => (onlyWatches(row) ? 'Stop watching' : 'Stop');
/** The words of the button: `…` is of a stop that asks first. */
export const stopCommand = (row: Operation): string => (onlyWatches(row) ? stopLabel(row) : STOP);

/** What a run that a fix made says of where it came from: the chip of its row, and the button of the run that opens the finding. */
export const ORIGIN_CHIPS = { fix: 'Fix', rollback: 'Rollback' } as const;
export const ORIGIN_WORDS = {
  fix: 'Fix for a finding',
  rollback: 'Rollback for a finding',
} as const;
