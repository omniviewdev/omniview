import type { Operation } from '../../panel/operations/types';
import { faceOf, isOpenFailure, middle, nameOf } from '../model';

// Which runs are worth a notice while a person looks elsewhere, and what the one notice of a window says. Facts in, a decision out.

export const NOTICE_TIMES = {
  /** Work that failed sooner failed under the eyes of the person who started it. */
  failure: 5000,
  /** A question has a window of its own: the notice is for the one that was left. */
  asks: 5000,
  /** A success is told by the bar alone, unless it took so long that the person went on to something else. */
  success: 3 * 60_000,
  /** How long a success stays. */
  shown: 8000,
  /** What ends within this time of each other is told at once. */
  gather: 1000,
} as const;

export type NoticeClass = 'failed' | 'unknown' | 'asks' | 'ended';
const WORST_FIRST = ['failed', 'unknown', 'asks', 'ended'] as const satisfies readonly NoticeClass[];

const isPerson = ({ actorLabel }: Operation): boolean => actorLabel === 'You';
const isAgent = ({ actorLabel }: Operation): boolean => actorLabel?.startsWith('Agent') === true;

/** What a run is told as, or `undefined` for one that only the bar tells of. A member of a batch is told by its batch. */
export function classOf(row: Operation, now: number): NoticeClass | undefined {
  if (row.batch?.kind === 'child') {
    return undefined;
  }

  if (row.asks) {
    return now - row.startedAt >= NOTICE_TIMES.asks ? 'asks' : undefined;
  }

  if (row.active || isAgent(row)) {
    return undefined;
  }

  const took = (row.endedAt ?? row.startedAt) - row.startedAt;
  if (isOpenFailure(row) && (row.state === 'failed' || row.state === 'unknown')) {
    return took >= NOTICE_TIMES.failure ? row.state : undefined;
  }

  return row.state === 'succeeded' && isPerson(row) && took >= NOTICE_TIMES.success ? 'ended' : undefined;
}

export type RunNotice = {
  readonly class: NoticeClass;
  readonly rows: readonly Operation[];
  /** What it is about: the run by its name, or how many of each kind. */
  readonly title: string;
  readonly place?: string | undefined;
  /** How it stands, for one run. */
  readonly word?: string | undefined;
  /** The cause in the words of its producer, or the names of several runs. */
  readonly cause?: string | undefined;
  /** The text the cause came in, where that is another. */
  readonly raw?: string | undefined;
  /** It stays until the person has seen the runs. */
  readonly stays: boolean;
};

const COUNT_WORDS = { failed: 'failed', unknown: 'unknown', asks: 'need an answer', ended: 'succeeded' } as const;

function stateOf(row: Operation): string {
  const { batch } = row;
  return batch?.kind === 'parent' && batch.states.failed > 0 ? `${String(batch.states.failed)} of ${String(batch.total)} failed` : faceOf(row).word.toLowerCase();
}

/** The one notice of these runs, what failed first. A success says nothing beside what a person has to look at. */
export function noticeOf(rows: readonly Operation[], now: number): RunNotice | undefined {
  const told = rows.flatMap((row) => {
    const kind = classOf(row, now);
    return kind === undefined ? [] : [{ row, kind }];
  });
  const open = told.filter(({ kind }) => kind !== 'ended');
  const shown = (open.length > 0 ? open : told).sort((a, b) => WORST_FIRST.indexOf(a.kind) - WORST_FIRST.indexOf(b.kind) || (b.row.endedAt ?? b.row.startedAt) - (a.row.endedAt ?? a.row.startedAt));
  const [first, second] = shown;
  if (first === undefined) {
    return undefined;
  }

  const base = { class: first.kind, rows: shown.map(({ row }) => row), stays: first.kind !== 'ended' };
  if (second === undefined) {
    const { row } = first;
    const cause = first.kind === 'asks' ? undefined : row.message;
    // The cause needs the room more than the ends of a long name do.
    const [name, place] = cause === undefined ? [40, 24] : [28, 16];
    return { ...base, title: middle(nameOf(row), name), place: row.target === undefined ? undefined : middle(row.target, place), word: stateOf(row), cause, raw: row.raw };
  }

  const counts = WORST_FIRST.flatMap((kind) => {
    const count = shown.filter((entry) => entry.kind === kind).length;
    return count === 0 ? [] : [`${String(count)} ${kind === 'asks' && count === 1 ? 'needs an answer' : COUNT_WORDS[kind]}`];
  });
  return { ...base, title: counts.join(', '), cause: shown.map(({ row }) => nameOf(row)).join(', ') };
}

/** A line that a toast has no room for. The width is chosen by the words, not measured, so that it never changes while the notice stands. */
export const isWide = (notice: RunNotice): boolean => lineOf(notice).length > (notice.class === 'asks' ? 40 : 52);

/** The words of a notice, read as one line. */
export const lineOf = ({ title, place, word, cause }: RunNotice): string => [[title, place, word].filter((part) => part !== undefined).join(' '), cause].filter((part) => part !== undefined).join(': ');
