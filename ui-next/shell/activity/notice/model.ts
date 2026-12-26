import type { Operation } from '../../panel/operations/types';
import { faceOf, isOpenFailure, middle, nameOf, troubleOf, workedSince } from '../model';

// Which runs are worth a notice while a person looks elsewhere, and what the one notice of a window says. Facts in, a decision out.

export const NOTICE_TIMES = {
  /** Work that failed sooner failed under the eyes of the person who started it, unless it is an action: nothing on screen says that one's end. */
  failure: 5000,
  /** A question has a window of its own: the notice is for the one that was left. */
  asks: 30_000,
  /** Work that stalls may go on by itself soon. */
  stalled: 30_000,
  /** A success is told by the bar alone, unless it took so long that the person went on to something else. */
  success: 3 * 60_000,
  /** How long a success stays. */
  shown: 8000,
  /** What ends within this time of each other is told at once. */
  gather: 1000,
  /** After how long it is asked again for a run that another window may tell of first. The last time is after the host has stopped to wait for that one. */
  again: [500, 1500, 3000, 3000, 3000],
  /** The most runs that the host takes in one call. */
  most: 256,
} as const;

/** How many of several runs are named. */
const NAMED = 5;

export type NoticeClass = 'failed' | 'unknown' | 'asks' | 'look' | 'ended';
const WORST_FIRST = ['failed', 'unknown', 'asks', 'look', 'ended'] as const satisfies readonly NoticeClass[];

const isPerson = ({ actorLabel }: Operation): boolean => actorLabel === 'You';
const isAgent = ({ actorLabel }: Operation): boolean => actorLabel?.startsWith('Agent') === true;

/** What a run is told as, or `undefined` for one that only the bar tells of. A member of a batch is told by its batch, unless it went on after it. */
export function classOf(row: Operation): NoticeClass | undefined {
  if (row.batch?.kind === 'child' && !row.batch.outlived) {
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
  // A batch that nothing of was run has failed at nothing: who stopped it was told why where that happened.
  const states = row.batch?.kind === 'parent' ? row.batch.states : undefined;
  const ran = states === undefined || states.failed + states.denied + states.unknown > 0;
  if (ran && isOpenFailure(row) && (row.state === 'failed' || row.state === 'unknown')) {
    return took >= NOTICE_TIMES.failure || (isPerson(row) && row.ofAction) ? row.state : undefined;
  }

  return row.state === 'succeeded' && isPerson(row) && took >= NOTICE_TIMES.success ? 'ended' : undefined;
}

export type RunNotice = {
  readonly class: NoticeClass;
  readonly rows: readonly Operation[];
  /** What it is about: the run by its name, or how many of each kind. */
  readonly title: string;
  /** What the run is on, as a word of its name. */
  readonly object?: string | undefined;
  /** The plugin whose own work it is: nobody started it. */
  readonly plugin?: string | undefined;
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

const COUNT_WORDS = { failed: 'failed', unknown: 'unknown', asks: 'need an answer', look: 'stalled', ended: 'succeeded' } as const;

function stateOf(row: Operation): string {
  const { batch } = row;
  return batch?.kind === 'parent' && batch.states.failed > 0 ? `${String(batch.states.failed)} of ${String(batch.total)} failed` : faceOf(row).word.toLowerCase();
}

/** The one notice of these runs, what failed first. A success says nothing beside what a person has to look at. */
export function noticeOf(rows: readonly Operation[]): RunNotice | undefined {
  const told = rows.flatMap((row) => {
    const kind = classOf(row);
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
    return { ...base, title: nameOf(row), object: row.object, plugin: row.own ? row.source.name : undefined, place: row.target, word: stateOf(row), cause: first.kind === 'asks' ? undefined : row.message, raw: row.raw };
  }

  const counts = WORST_FIRST.flatMap((kind) => {
    const count = shown.filter((entry) => entry.kind === kind).length;
    return count === 0 ? [] : [`${String(count)} ${kind === 'asks' && count === 1 ? 'needs an answer' : COUNT_WORDS[kind]}`];
  });
  // One plugin's own work names it once.
  const plugin = shown.every(({ row }) => row.own && row.source.id === first.row.source.id) ? first.row.source.name : undefined;
  const all = [...new Set(shown.map(({ row }) => (row.own && plugin === undefined ? `${nameOf(row)} (${row.source.name})` : nameOf(row))))];
  const names = `${all.slice(0, NAMED).join(', ')}${all.length > NAMED ? ` and ${String(all.length - NAMED)} more` : ''}`;
  // A reason that all of them share is said once, before the names.
  const reason = first.kind !== 'asks' && first.kind !== 'ended' && shown.every(({ row }) => row.message === first.row.message) ? first.row.message : undefined;
  return { ...base, title: counts.join(', '), plugin, cause: reason === undefined ? names : `${reason.replace(/[\s.]+$/u, '')} · ${names}` };
}

const placeOf = (plugin = '', place = ''): string => [plugin, place].filter((part) => part !== '').join(' · ');

/** What is drawn of a notice, part by part. */
export type Line = { readonly before: string; readonly object: string; readonly after: string; readonly place: string; readonly word: string; readonly cause: string };

/** About what a line of the widest notice holds, in characters. The name stays on the first, and the cause has the rest of both. The stylesheet cuts what is still too long, at its end. */
const ROOM = 80;
const LEAST = 16;

/** A sentence that is too long loses its end, after a whole word. */
function sentence(text: string, most: number): string {
  if (text.length <= most) {
    return text;
  }

  const kept = text.slice(0, most);
  const at = kept.lastIndexOf(' ');
  return `${(at > most / 2 ? kept.slice(0, at) : kept.slice(0, -1)).replace(/[\s.,:;]+$/u, '')}…`;
}

/** The object of a run stays whole longest, then the connection. Names keep both their ends, and what is done to the object gives way first. */
export function fit({ title, object = '', plugin = '', place = '', word = '', cause = '' }: RunNotice): Line {
  const at = object === '' ? -1 : ` ${title} `.indexOf(` ${object} `);
  const [first, on, after] = at < 0 ? [title, '', ''] : [title.slice(0, at), middle(object, 48), title.slice(at + object.length)];
  const where = placeOf(middle(plugin, 20), middle(place, on.length > 24 ? 16 : 24));
  const rest = on.length + after.length + where.length + word.length;
  const before = middle(first, Math.max(LEAST, ROOM - rest));
  return { before, object: on, after, place: where, word, cause: sentence(cause, (2 * ROOM) - rest - before.length) };
}

/** A line that a toast has no room for. The width is chosen by the words, not measured, so that it never changes while the notice stands. */
export const isWide = (notice: RunNotice): boolean => lineOf(notice).length > (notice.class === 'asks' ? 40 : 52);

/** The words of a notice, read as one line. */
export const lineOf = ({ title, plugin, place, word, cause }: RunNotice): string => [[title, placeOf(plugin, place), word].filter((part) => part !== undefined && part !== '').join(' '), cause].filter((part) => part !== undefined).join(': ');
