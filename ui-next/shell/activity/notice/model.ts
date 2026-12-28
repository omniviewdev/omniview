import type { RunRow, Severity } from '../../core/notices';
import type { Operation } from '../../panel/operations/types';
import { faceOf, isOpenFailure, isPartial, nameOf, troubleOf, workedSince } from '../model';
import { rankOf } from '../order';
import { hasRun, isUnseen, sourceOf } from '../unseen';

// Which runs are worth a notice while a person looks elsewhere, and what is said of one. Facts in, a decision out.

export const NOTICE_TIMES = {
  /** Work that failed sooner failed under the eyes of the person who started it, unless it is an action: nothing on screen says that one's end. */
  failure: 5000,
  /** A question has a window of its own: the notice is for the one that was left. */
  asks: 30_000,
  /** Work that stalls may go on by itself soon. */
  stalled: 30_000,
  /** A success is told by the bar alone, unless it took so long that the person went on to something else. */
  success: 3 * 60_000,
  /** What ends within this time of each other is told at once. */
  gather: 1000,
  /** After how long it is asked again for a run that another window may tell of first. The last time is after the host has stopped to wait for that one. */
  again: [500, 1500, 3000, 3000, 3000],
  /** How long a Clear or an Undo may take. */
  write: 10_000,
  /** The most runs that the host takes in one call. */
  most: 256,
} as const;

export type NoticeClass = 'failed' | 'unknown' | 'asks' | 'look' | 'ended';

const isPerson = ({ actorLabel }: Operation): boolean => actorLabel === 'You';
const isAgent = ({ actorLabel }: Operation): boolean => actorLabel?.startsWith('Agent') === true;

/** A member of a batch is told by its batch, unless it went on after it. */
export const isMember = ({ batch }: Operation): boolean =>
  batch?.kind === 'child' && batch.outlived !== true;

/** What a run is in the bell's list, or `undefined` for one that needs nothing. The same runs that the bar counts: the times below are of the toasts alone. */
export const listedAs = (row: Operation): Exclude<NoticeClass, 'look' | 'ended'> | undefined =>
  isMember(row)
    ? undefined
    : row.asks === true
      ? 'asks'
      : isOpenFailure(row) && hasRun(row) && (row.state === 'failed' || row.state === 'unknown')
        ? row.state
        : undefined;

/** What a toast tells of a run as, or `undefined` for one that has none. */
export function classOf(row: Operation): NoticeClass | undefined {
  if (isMember(row)) {
    return undefined;
  }

  if (row.asks) {
    return 'asks';
  }

  if (isAgent(row)) {
    return undefined;
  }

  if (row.active) {
    return troubleOf(row) === 'stalled' ? 'look' : undefined;
  }

  const took = row.endedAt === undefined ? 0 : row.endedAt - workedSince(row);
  if (hasRun(row) && isOpenFailure(row) && (row.state === 'failed' || row.state === 'unknown')) {
    return took >= NOTICE_TIMES.failure || (isPerson(row) && row.ofAction) ? row.state : undefined;
  }

  return row.state === 'succeeded' && isPerson(row) && took >= NOTICE_TIMES.success
    ? 'ended'
    : undefined;
}

const WORDS = {
  failed: 'Failed',
  unknown: 'Outcome unknown',
  asks: 'Needs an answer',
  look: 'Stalled',
  ended: 'Succeeded',
} as const satisfies Record<NoticeClass, string>;
const SEVERITIES = {
  failed: 'error',
  unknown: 'warning',
  asks: 'warning',
  look: 'warning',
  ended: 'success',
} as const satisfies Record<NoticeClass, Severity>;

/** What a message that needs a look is in the bell's list. */
export function saidOf(row: Operation): Omit<RunRow, 'actions'> {
  return {
    id: row.id,
    source: sourceOf(row),
    from: row.source,
    pile: row.told?.pile,
    title: nameOf(row),
    detail: [row.target, row.message]
      .filter((part) => part !== undefined && part !== '')
      .join(': '),
    details: row.raw,
    severity: row.told?.severity,
    initiator: 'system',
    at: row.endedAt ?? row.startedAt,
    read: !isUnseen(row),
    asks: false,
    rank: rankOf(row),
    toastOnly: false,
  };
}

/** What a toast and the list say of a run: its name, how it stands, whose and where it is, and the cause in the words of its producer. */
export function said(row: Operation, kind: NoticeClass): Omit<RunRow, 'actions'> {
  const { batch } = row;
  const partial = isPartial(row) ? faceOf(row) : undefined;
  const word =
    batch?.kind === 'parent' && batch.states.failed > 0
      ? `${String(batch.states.failed)} of ${String(batch.total)} failed`
      : (partial?.word ?? WORDS[kind]);
  const stands = [word, row.source.isHost ? '' : row.source.name, row.target ?? '']
    .filter((part) => part !== '')
    .join(' · ');
  return {
    id: row.attempt?.id ?? row.id,
    source: sourceOf(row),
    title: nameOf(row),
    detail: kind === 'asks' || row.message === undefined ? stands : `${stands}: ${row.message}`,
    details: row.raw,
    severity: partial?.role === 'attention' ? 'warning' : SEVERITIES[kind],
    initiator: isPerson(row) ? 'user' : 'system',
    at: row.active ? row.startedAt : (row.endedAt ?? row.startedAt),
    read: kind !== 'look' && kind !== 'ended' && !isUnseen(row),
    asks: kind === 'asks',
    rank: rankOf(row),
    toastOnly: kind === 'look' || kind === 'ended',
  };
}
