// The text of the wrap cells (bench/log/README.md): lines of mixed length, 80 to 2,000 characters, and one line of a mebibyte. The feed makes lines of a few dozen characters (a
// few hundred for one in 500), which a list that wraps lays out in one row: a wrapped list is measured with lines that take rows. A line is the text the feed made, so the words
// a search looks for are where they were, padded to a length drawn from its number, so that the same run is the same run. Printable ASCII only: the arithmetic of the rows is what
// is measured, and not the DOM's measure of a tab or a wide character.
import type { LogFeedLine } from '../../../packages/kit/src/log/types';

export const MIN_LENGTH = 80;
export const MAX_LENGTH = 2000;
/** What a line that is a mebibyte starts with: the harness finds its row by it. */
export const GIANT_MARK = 'giant-line ';

/** A number in [0, 1) from a line's number: an integer hash, so the length of a line does not depend on the lines before it. */
function unit(seq: number): number {
  let hash = Math.imul(seq ^ 0x9e3779b9, 0x85ebca6b);
  hash ^= hash >>> 13;
  hash = Math.imul(hash, 0xc2b2ae35);
  hash ^= hash >>> 16;
  return (hash >>> 0) / 2 ** 32;
}

/** The length of line `seq`: log-uniform from `MIN_LENGTH` to `MAX_LENGTH`, so that short lines (one row) and long ones (up to 17 rows at 120 columns) are both a good part of the log. */
export function mixedLength(seq: number): number {
  return Math.round(MIN_LENGTH * (MAX_LENGTH / MIN_LENGTH) ** unit(seq));
}

/** Key=value words, the shape of a structured line: more than a line can be padded with, and a line takes a slice of it from a place of its own. */
const FILLER = (() => {
  const words: string[] = [];
  let length = 0;
  for (let index = 0; length < MAX_LENGTH + 128; index += 1) {
    const word = `${['alpha', 'bravo', 'charlie', 'delta', 'echo', 'foxtrot', 'golf', 'hotel'][index % 8] ?? ''}${String(index)}=${(Math.imul(index + 1, 0x9e3779b1) >>> 8).toString(16).padStart(6, '0')}`;
    words.push(word);
    length += word.length + 1;
  }

  return words.join(' ');
})();

/** The text of line `seq` when the feed made `base`: `base` and then key=value words up to the line's length; a `base` that is longer than that is left as it is. */
export function mixedText(base: string, seq: number): string {
  const need = mixedLength(seq) - base.length - 1;
  if (need <= 0) {
    return base;
  }

  const from = seq % 97;
  return `${base} ${FILLER.slice(from, from + need)}`;
}

/** A line of `bytes` characters, all ASCII, with `GIANT_MARK` at its head and spaces where the rows can break. */
export function giantText(bytes: number): string {
  return `${GIANT_MARK}${FILLER}`
    .repeat(Math.ceil(bytes / (GIANT_MARK.length + FILLER.length)))
    .slice(0, bytes);
}

/**
 * Makes a feed's lines the lines of `mixedText`. The feed's own `makeLine` is private (it is the one place a line's text is made), and what is replaced here is the instance's, so the feed and the line numbers are the ones it had. A feed that has
 * none is an error, which says so: a bench that quietly measured short lines would be measuring another cell.
 */
export function lengthenLines(feed: object): void {
  const target = feed as { makeLine?: (at: number) => LogFeedLine };
  const make = target.makeLine;
  if (typeof make !== 'function') {
    throw new TypeError(
      'the feed has no makeLine(): the wrap cells make its lines longer by it (bench/log/page/mixedText.ts), and the synthetic feed has changed',
    );
  }

  const original = make.bind(feed);
  target.makeLine = (at) => {
    const line = original(at);
    return { ...line, text: mixedText(line.text, line.seq) };
  };
}
