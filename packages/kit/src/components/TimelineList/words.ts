// The words of the two lists that are decisions, not layout: the labels a row draws, and the sentences that keep a gap from being read as "nothing changed",
// which the list does not draw: they are a row's tip and its accessible name. The footer's count, the states. Plain functions of state, so that a test pins each. The
// caller's words (a gap's reason, a headline, a chip) are never rewritten here; only the part's own are.
import { grouped } from '../CollectionFooter/CollectionCount';
import type { HistoryChangeKind, HistoryChip } from './types';
import type { SignName } from './signs';

/** The name of one thing in the list and of several: `change` and `changes`, `version` and `versions`. */
export type Nouns = { readonly noun: string; readonly plural: string };

/** The sign drawn on the rail (`signs.tsx`) and the word that names it. The sign is never the only carrier: the word is spoken and shown in the tip. */
export const KINDS: Readonly<Record<HistoryChangeKind, { readonly sign: SignName; readonly word: string }>> = {
  created: { sign: 'plus', word: 'Created' },
  'first-seen': { sign: 'plus', word: 'First seen' },
  removed: { sign: 'minus', word: 'Removed' },
  updated: { sign: 'not-equal', word: 'Updated' },
  relationship: { sign: 'both-ways', word: 'Relationship' },
};

/** A row draws this many chips, then a count of the rest. */
export const MAX_CHIPS = 3;

export const TIME_UNKNOWN = 'Time unknown';
export const NOT_OBSERVED = 'Not observed';
export const GAP_MEANING = 'Changes in this time are unknown, not absent.';
export const START_MEANING = 'Nothing was recorded before this.';
export const FOUND_AFTER_GAP = 'Found after a gap';
export const LOADING_FOOTER = 'Reading\u2026';
export const LOAD_MORE = 'Load more';
export const RETRY = 'Try again';
/** What the button that opens the cause of a failed read says. */
export const DETAILS = 'Details';
/** The mark of the footer that counts the gaps of a list of one day (its day header carries no count): its name and the sentence of its tip. */
export const GAPS = { label: 'Gaps', detail: GAP_MEANING } as const;

/** What the time column draws for a change whose time is not known: a tilde, for "somewhere about here". The span it lies in is the tip of the column and part of the row's name. */
export const UNDATED_CLOCK = '~';

const SENTENCE_END = /[.!?\u2026]$/;

/** The text as a sentence: trimmed, and ended with a full stop when it has no mark of its own. Nothing for blank text. */
export function sentence(text: string | undefined): string {
  const trimmed = text?.trim() ?? '';
  return trimmed === '' || SENTENCE_END.test(trimmed) ? trimmed : `${trimmed}.`;
}

/** Sentences joined with one space, the blank ones left out. */
export function joinSentences(...parts: ReadonlyArray<string | undefined>): string {
  return parts
    .map((part) => part?.trim() ?? '')
    .filter((part) => part !== '')
    .join(' ');
}

/** Lines joined with a newline, the blank ones left out: what a tooltip shows, a line each. */
export function joinLines(...parts: ReadonlyArray<string | undefined>): string {
  return parts
    .map((part) => part?.trim() ?? '')
    .filter((part) => part !== '')
    .join('\n');
}

/** The tip of the time column of a change found after a gap: that it was, and the span it must have happened in when that is known. */
export function foundAfterGapTip(between: { readonly from: string; readonly to: string } | undefined): string {
  return joinLines(FOUND_AFTER_GAP, between === undefined ? 'When it happened is unknown.' : `Between ${between.from} and ${between.to}`);
}

/** The same, for a screen reader's name of the row: `Found after a gap, between Dec 6, 22:40 and Dec 7, 08:50.` */
export function foundAfterGapName(between: { readonly from: string; readonly to: string } | undefined): string {
  return between === undefined ? 'Found after a gap.' : `Found after a gap, between ${between.from} and ${between.to}.`;
}

/** The gap's title as a sentence reads it: `Not observed · 27 min`. The row draws only the duration (`gapLabel`). */
export function gapTitle(duration: string | undefined): string {
  return duration === undefined ? NOT_OBSERVED : `${NOT_OBSERVED} \u00b7 ${duration}`;
}

/** What a gap draws: how long, and nothing else: the hatch says that it was not observed. A span with no length draws the words. */
export function gapLabel(duration: string | undefined): string {
  return duration ?? NOT_OBSERVED;
}

/** The gap's second line as a sentence reads it: when, why (the caller's sentence) and what it means. It is the row's tip and part of its name, and the row does not draw it. */
export function gapDetail(from: string, to: string, reason: string): string {
  return joinSentences(`${from} to ${to}.`, sentence(reason), GAP_MEANING);
}

/** The tip of a gap, a line each: that it was not observed and how long, from when to when, why, and what it means. */
export function gapTip(span: { readonly from: string; readonly to: string } | undefined, duration: string | undefined, reason: string): string {
  return joinLines(gapTitle(duration), span === undefined ? undefined : `${span.from} to ${span.to}`, sentence(reason), GAP_MEANING);
}

/** A gap read whole: `Not observed from Dec 4, 16:22 to Dec 4, 16:49, 27 min. The connection was lost. Changes in this time are unknown, not absent.` */
export function gapName(from: string, to: string, duration: string | undefined, reason: string): string {
  return joinSentences(`${NOT_OBSERVED} from ${from} to ${to}${duration === undefined ? '' : `, ${duration}`}.`, sentence(reason), GAP_MEANING);
}

export const START_TITLE = 'History starts';

/** The start row's second line as a sentence reads it: the caller's reason, then what it means. It is the row's tip and part of its name, and the row does not draw it. */
export function startDetail(text: string | undefined): string {
  return joinSentences(sentence(text), START_MEANING);
}

/** The tip of the start row, a line each: when it starts, why, and what it means. */
export function startTip(stamp: string | undefined, text: string | undefined): string {
  return joinLines(stamp === undefined ? START_TITLE : `${START_TITLE} ${stamp}`, sentence(text), START_MEANING);
}

export function startName(stamp: string, text: string | undefined): string {
  return joinSentences(`${START_TITLE} ${stamp}.`, startDetail(text));
}

/** The day header's count: `11 changes · 1 gap`, `1 gap`, or nothing for a day that holds only the start of the history. */
export function daySummary(changes: number, gaps: number, { noun, plural }: Nouns): string {
  const parts: string[] = [];
  if (changes > 0) {
    parts.push(`${grouped(changes)} ${changes === 1 ? noun : plural}`);
  }

  if (gaps > 0) {
    parts.push(`${grouped(gaps)} ${gaps === 1 ? 'gap' : 'gaps'}`);
  }

  return parts.join(' \u00b7 ');
}

/**
 * The footer's count. A list that holds everything says `11 changes`; one that holds part says how many it shows and how many exist at least, with the plus of a lower bound:
 * `500 of 1,204+ changes`. It never says "of" a number that is a guess without the plus that says so.
 */
export function footerText(shown: number, atLeast: number | undefined, { noun, plural }: Nouns): string {
  if (atLeast === undefined) {
    return `${grouped(shown)} ${shown === 1 ? noun : plural}`;
  }

  const total = Math.max(atLeast, shown);
  return `${grouped(shown)} of ${grouped(total)}+ ${total === 1 ? noun : plural}`;
}

/** `Changes couldn’t be read.`: the plural noun, capitalised, and the fixed words. */
export const failedTitle = ({ plural }: Nouns) => `${plural.charAt(0).toUpperCase()}${plural.slice(1)} couldn\u2019t be read.`;

export const loadingName = ({ plural }: Nouns) => `Loading ${plural}`;

/** The chips a row draws and the number it leaves out. */
export function visibleChips(chips: readonly HistoryChip[] | undefined): { readonly shown: readonly HistoryChip[]; readonly rest: number } {
  if (chips === undefined) {
    return { shown: [], rest: 0 };
  }

  return chips.length <= MAX_CHIPS ? { shown: chips, rest: 0 } : { shown: chips.slice(0, MAX_CHIPS), rest: chips.length - MAX_CHIPS };
}

/** A chip's words for a screen reader: an arrow is "to". */
export const spoken = (text: string) => text.replaceAll('\u2192', 'to');
