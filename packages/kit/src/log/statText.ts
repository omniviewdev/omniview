// The words of the status strip (the mock's `statText`, S120): how many lines, how fast, where the list is, and what was dropped. A pure function of
// numbers; the strip is its only reader.
import type { LogFeedSource } from './types';
import { WRAP_MAX_ROWS } from './wrapRows';

export type StatInput = {
  /** Lines the view shows (after the level filter). */
  readonly shown: number;
  /** Lines the view holds. */
  readonly total: number;
  /** Lines a second over the last few seconds; undefined when the feed has no count to tell it from (its sources are replaying, or it never says): the strip says so, and not 0.0. */
  readonly rate: number | undefined;
  /** Whether the stream is still going: a log that is over has no rate and no end to follow. */
  readonly live: boolean;
  readonly paused: boolean;
  /** Lines the feed holds while it is paused. */
  readonly held: number;
  readonly following: boolean;
  /** Lines that came while the list was scrolled back. */
  readonly unseen: number;
  /** Lines that were dropped and are not in the view: the ones the view evicted to stay within its bound and the ones the feed dropped before the view read them. */
  readonly dropped: number;
  /** Of `dropped`, the lines the feed dropped before the view read them: only the note says it. */
  readonly unread: number;
  /** The most lines the view keeps: only the note says it. */
  readonly capacity: number;
  /** The most characters of text the view holds, where that is what pushed the lines out: only the note says it. */
  readonly charBound?: number | undefined;
};

const NUMBER = new Intl.NumberFormat('en-US');
const RATE = new Intl.NumberFormat('en-US', { minimumFractionDigits: 1, maximumFractionDigits: 1 });

const plural = (count: number, word: string): string =>
  `${NUMBER.format(count)} ${word}${count === 1 ? '' : 's'}`;

/**
 * What the strip says where the rate would be when none is known: the mock's words for a rate that is absent (cat-msg-c-eventbridge4.js:91, `['Rate', r.rate ? `${M.nf(r.rate)}/s` : EB.none('No rate')]`, the dash of
 * its `H.none` named "No rate"). A source that writes nothing reads 0.0 lines/s, and that is a known rate; this is the rate nobody has said.
 */
export const NO_RATE = 'No rate';

/**
 * What the one number of dropped lines is made of, for the tooltip and the accessible description of the strip's text; undefined while nothing was dropped. The strip says one
 * total in the mock's words ("N older lines dropped"); a person who wants to know whether the lines were ever on screen finds it here: the lines the feed dropped never were, and the ones
 * the view evicted had been.
 */
export function droppedNote({
  dropped,
  unread,
  capacity,
  charBound,
}: Pick<StatInput, 'dropped' | 'unread' | 'capacity' | 'charBound'>): string | undefined {
  if (dropped <= 0) {
    return undefined;
  }

  const evicted = dropped - unread;
  const sentences: string[] = [];
  if (unread > 0) {
    sentences.push(
      `${plural(unread, 'line')} never reached the view: the feed held too many while the view was not reading.`,
    );
  }

  if (evicted > 0) {
    sentences.push(
      `${plural(evicted, 'older line')} ${evicted === 1 ? 'was' : 'were'} pushed out of the view, which keeps ${charBound === undefined ? `the latest ${NUMBER.format(capacity)}` : `at most ${NUMBER.format(charBound)} characters of text`}.`,
    );
  }

  return sentences.join(' ');
}

/** The numbers in parts, for a place that gives each its own box, so that none moves the others: where the list is, how many lines, how fast, and what was dropped. */
export function statParts({
  shown,
  total,
  rate,
  live,
  paused,
  following,
  dropped,
}: StatInput): Record<'state' | 'lines' | 'rate' | 'dropped', string> {
  return {
    state: paused ? 'Paused' : !following ? 'Scrolled back' : live ? 'Following' : '',
    lines:
      shown === total
        ? plural(total, 'line')
        : `${NUMBER.format(shown)} of ${plural(total, 'line')}`,
    rate: !live ? '' : rate === undefined ? NO_RATE : `${RATE.format(rate)}/s`,
    dropped: dropped > 0 ? `${plural(dropped, 'older line')} dropped` : '',
  };
}

/** What waits behind a pause or a list that is scrolled back: undefined at the live end of the log. */
export function behindText({
  paused,
  held,
  following,
  unseen,
}: Pick<StatInput, 'paused' | 'held' | 'following' | 'unseen'>): string | undefined {
  if (paused) {
    return held > 0 ? `Paused · ${plural(held, 'new line')}` : 'Paused';
  }

  return following ? undefined : unseen > 0 ? plural(unseen, 'new line') : 'Scrolled back';
}

/** The strip's text: parts separated by a middle dot, from the count to what was dropped. */
export function statText({
  shown,
  total,
  rate,
  live,
  paused,
  held,
  following,
  unseen,
  dropped,
}: StatInput): string {
  const parts = [
    shown === total ? plural(total, 'line') : `${NUMBER.format(shown)} of ${plural(total, 'line')}`,
  ];
  if (live) {
    parts.push(rate === undefined ? NO_RATE : `${RATE.format(rate)} lines/s`);
  }

  if (paused) {
    parts.push(held > 0 ? `Paused, ${plural(held, 'new line')} waiting` : 'Paused');
  } else if (!following) {
    parts.push(unseen > 0 ? `Scrolled back, ${plural(unseen, 'new line')}` : 'Scrolled back');
  } else if (live) {
    parts.push('Following');
  }

  if (dropped > 0) {
    parts.push(`${plural(dropped, 'older line')} dropped`);
  }

  return parts.join(' · ');
}

/**
 * What the strip's note says when a list that wraps shows fewer rows of a line that is cut than it would (LOGS-MS D11): the log would be taller than an engine scrolls, so each line shows fewer than 50 rows, and the reader who sees a line stop short
 * is told why. Undefined at 50 rows, which is what a line shows while the log fits, and for a list that does not wrap (`cap` undefined).
 */
export function wrapCapNote(cap: number | undefined): string | undefined {
  return cap === undefined || cap >= WRAP_MAX_ROWS
    ? undefined
    : `Long lines show ${plural(cap, 'row')}: the log is too tall for more`;
}

/** What is said of the sources a session follows: whether none of them is read, and the sentence the strip says (none while all of them are). */
export type SourcesRead = { readonly none: boolean; readonly sentence: string | undefined };

/**
 * Which of the sources a session follows are read. One that is only available (in the catalog and not selected) or was removed is not followed; one the feed says nothing of the state of is taken to be read.
 * Undefined when the feed lists no source; when it lists some and follows none of them, none is read, and the sentence says why. While none is read the sentence is what they wait for, where each of them says that it waits to start (the label `waiting`), and else what they are doing, the most hopeful first; else it says how many are not read, which a source that ended is not: its lines are all in.
 */
export function sourcesRead(
  sources: readonly LogFeedSource[] | undefined,
): SourcesRead | undefined {
  let followed = 0;
  let ended = 0;
  let unread = 0;
  let available = false;
  let reconnecting = false;
  let connecting = false;
  let waiting = false;
  /** How many of the unread say what they wait for before they start, and the words for it. */
  let notStarted = 0;
  const reasons = new Set<string>();
  for (const { state, labels } of sources ?? []) {
    if (state === 'available' || state === 'removed') {
      available ||= state === 'available';
      continue;
    }

    followed += 1;
    if (state === 'ended') {
      ended += 1;
    } else if (state !== undefined && state !== 'streaming') {
      unread += 1;
      reconnecting ||= state === 'reconnecting';
      connecting ||= state === 'connecting';
      waiting ||= state === 'waiting' || state === 'pending';
      const reason = state === 'failed' ? undefined : labels?.waiting;
      if (reason !== undefined && reason !== '') {
        notStarted += 1;
        reasons.add(reason);
      }
    }
  }

  if (followed === 0) {
    return sources === undefined || sources.length === 0
      ? undefined
      : { none: true, sentence: available ? 'No source is selected' : 'No source is left' };
  }

  if (ended + unread < followed) {
    return {
      none: false,
      sentence:
        unread === 0
          ? undefined
          : `${NUMBER.format(unread)} of ${plural(followed, 'source')} ${unread === 1 ? 'is' : 'are'} not read`,
    };
  }

  // A container between two runs is tried again and again, and reconnects to nothing: it waits to be started.
  if (unread > 0 && notStarted === unread) {
    return { none: true, sentence: `Waiting to start: ${[...reasons].join(', ')}` };
  }

  const sentence = reconnecting
    ? 'Reconnecting…'
    : connecting
      ? 'Connecting…'
      : waiting
        ? 'Waiting…'
        : unread === 0
          ? 'Every source has ended'
          : ended === 0
            ? 'Every source has failed'
            : 'Every source has ended or failed';
  return { none: true, sentence };
}
