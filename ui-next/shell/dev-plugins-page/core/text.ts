import { line } from '../../core/notices/text';

// The one rule for text that is not the host's own: a plugin's name, its version, the folder it is linked from and what a compiler or a bundler said about its source is bounded and cleaned BEFORE it enters the page's store, by the shell's own text gate
// (`line`: terminal escapes removed whole, control, format and bidirectional characters gone, white space collapsed, cut with an ellipsis), and is drawn only as text: never as markup, a link, an `id` or a style. A line of a plugin's output is the exception
// the log view is made for: it keeps its colours (the view paints them) and is only bounded (`lineOf`).

/** How much of each text a card, a row of the problem list and a line of output can hold. */
export const BOUNDS = Object.freeze({
  id: 128,
  name: 200,
  version: 64,
  path: 1024,
  address: 128,
  stage: 64,
  sentence: 480,
  message: 1000,
  location: 400,
  tool: 32,
  output: 16_384,
});

/** The most problems the page keeps for a plugin: the host orders them, errors first, and says how many there are in all. */
export const MAX_PROBLEMS = 500;

/** The most stages and actions of a plugin the page keeps: the host has a handful of each. */
export const MAX_FACTS = 16;

/** `value` as one plain line of at most `max` characters; empty for anything that is not text. */
export const plain = (value: unknown, max: number): string => line(value, max);

/** The instant of an RFC 3339 text, in epoch milliseconds; `undefined` for text that is not a time and for the zero time (`0001-01-01`) the host sends where it knows none. */
export function instantOf(value: unknown): number | undefined {
  if (typeof value !== 'string' || value === '') {
    return undefined;
  }

  const time = new Date(value).getTime();
  return Number.isFinite(time) && time > 0 ? time : undefined;
}

/** A number the host promises to be a whole count, or `fallback`. */
export const countOf = (value: unknown, fallback = 0): number =>
  typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value : fallback;

/** A line of output as it was written, with its colours, cut at `BOUNDS.output` characters; empty for anything that is not text. Not cleaned: the log view draws what it is given as text, and paints the escapes it knows. */
export const lineOf = (value: unknown): string =>
  typeof value === 'string'
    ? value.length > BOUNDS.output
      ? value.slice(0, BOUNDS.output)
      : value
    : '';
