import { errorMessage } from '../../shared/values';

/** How a query is read. */
export type MatchMode = {
  /** Letters must match in case. */
  readonly caseSensitive: boolean;
  /** A match must not touch a letter, digit or underscore on either side. */
  readonly wholeWord: boolean;
  /** The query is a regular expression (JavaScript, Unicode mode) rather than literal text. */
  readonly regex: boolean;
};

/** A start (inclusive) and an end (exclusive), as UTF-16 offsets into the text given. */
export type MatchRange = readonly [start: number, end: number];

/** A query compiled once, asked of many texts. It keeps no state between calls. */
export type Matcher = {
  /** Whether the text holds a match. An empty query holds one in every text. */
  test(text: string): boolean;
  /** The non-empty matches of the text, in order and apart. The same frozen empty array when there are none, so a row without a match allocates nothing. */
  ranges(text: string): readonly MatchRange[];
};

export type MatcherError = { readonly error: string };

const NO_RANGES: readonly MatchRange[] = Object.freeze([]);

/** The matcher of an empty query: every text matches, nothing is marked. One instance for every mode. */
const EVERYTHING: Matcher = Object.freeze({ test: () => true, ranges: () => NO_RANGES });

const SYNTAX = /[.*+?^${}()|[\]\\]/g;
const NOT_WORD_BEFORE = String.raw`(?<![\p{L}\p{N}_])`;
const NOT_WORD_AFTER = String.raw`(?![\p{L}\p{N}_])`;

/**
 * Compile a query once. An empty query gives the shared matcher that matches everything; an invalid regular expression gives `{ error }` (the engine's message) and never throws.
 * `test` and `ranges` use two compiled expressions, so neither depends on the `lastIndex` the other left behind.
 */
export function createMatcher(query: string, mode?: Partial<MatchMode>): Matcher | MatcherError {
  if (query === '') {
    return EVERYTHING;
  }

  const source = mode?.regex === true ? query : query.replace(SYNTAX, '\\$&');
  const body =
    mode?.wholeWord === true ? `${NOT_WORD_BEFORE}(?:${source})${NOT_WORD_AFTER}` : source;
  const flags = mode?.caseSensitive === true ? 'u' : 'iu';

  let once: RegExp;
  let each: RegExp;
  try {
    once = new RegExp(body, flags);
    each = new RegExp(body, `${flags}g`);
  } catch (failure) {
    return { error: errorMessage(failure) };
  }

  return {
    test: (text) => once.test(text),
    ranges(text) {
      let found: MatchRange[] | undefined;
      each.lastIndex = 0;
      for (let hit = each.exec(text); hit !== null; hit = each.exec(text)) {
        const start = hit.index;
        const end = start + hit[0].length;
        if (end === start) {
          // An empty match marks nothing; step over one code point so the scan ends.
          each.lastIndex = start + ((text.codePointAt(start) ?? 0) > 0xffff ? 2 : 1);
          continue;
        }

        (found ??= []).push([start, end]);
      }

      return found ?? NO_RANGES;
    },
  };
}
