import { line } from '../../core/notices/text';

// The one rule for text that is not the host's own: a plugin's name, a connection's name, a credential's label, a type, slot, issuer or candidate (what a person or a plugin wrote, or what a plugin declared) is bounded and cleaned BEFORE
// it enters the page's store, by the shell's own text gate (`line`: terminal escapes removed whole, control, format and bidirectional characters gone, white space collapsed, cut with an ellipsis), and is drawn only as text: never as markup,
// a link, an `id` or a style. A sentence of the host's is fixed text, and goes through the same gate where it may carry a name.

/** How much of each text a cell, a row and a pane can hold. A type's id is compared whole to find the slots that take a credential, so its bound is the SDK's `MaxTypeIDBytes` (512), never shorter. */
export const BOUNDS = Object.freeze({
  label: 200,
  plugin: 80,
  type: 512,
  slot: 128,
  candidate: 128,
  issuer: 128,
  id: 64,
  sentence: 480,
});

/** `value` as one plain line of at most `max` characters; empty for anything that is not text. */
export const plain = (value: unknown, max: number): string => line(value, max);

/** What cleaning would take out of a value: control and format characters (a terminal escape and a bidirectional mark among them) and the separators of lines and paragraphs. */
const UNPRINTABLE = /[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/u;

/**
 * A text that the page sends back to a plugin as what a person picked (the value of a choice, what a field starts with): as the plugin wrote it when it is printable and within `max` characters, because what is sent must be what was declared and cleaning would change it (two
 * spaces become one, a long text is cut with an ellipsis). A text that is not printable, or is longer, is cleaned as any other, which is as far as the page can read it; one of no more than white space is empty.
 */
export function exactly(value: unknown, max: number): string {
  return typeof value === 'string' &&
    value.length <= max &&
    value.trim() !== '' &&
    !UNPRINTABLE.test(value)
    ? value
    : plain(value, max);
}

/** The instant of an RFC 3339 text, in epoch milliseconds; `undefined` for text that is not a time and for the zero time (`0001-01-01`) the host sends where it knows none. */
export function instantOf(value: unknown): number | undefined {
  if (typeof value !== 'string' || value === '') {
    return undefined;
  }

  const time = new Date(value).getTime();
  return Number.isFinite(time) && time > 0 ? time : undefined;
}

const wallOf = (time: number): string => new Date(time).toLocaleString('sv-SE').slice(0, 16);

/** An instant by the person's own clock, as it is shown: `2026-11-14 12:03`. In the hour that a clock repeats when it goes back, the offset says which of the two it is. */
export function localOf(time: number): string {
  const wall = wallOf(time);
  if (wallOf(time - 3_600_000) !== wall && wallOf(time + 3_600_000) !== wall) {
    return wall;
  }

  const offset = -new Date(time).getTimezoneOffset();
  const two = (part: number): string => String(part).padStart(2, '0');
  return `${wall} UTC${offset < 0 ? '-' : '+'}${two(Math.trunc(Math.abs(offset) / 60))}:${two(Math.abs(offset) % 60)}`;
}

/** An instant in UTC, for the tooltip of a time that is shown: `2026-11-14 11:03 UTC`. */
export const stampOf = (time: number): string =>
  `${new Date(time).toISOString().slice(0, 16).replace('T', ' ')} UTC`;

/** A canonical key for a plugin's credential: a tuple, so that ids which contain each other never run together. */
export const keyOf = (plugin: string, id: string): string => JSON.stringify([plugin, id]);

/** A number the host promises to be a whole count, or `fallback`. */
export const countOf = (value: unknown, fallback = 0): number =>
  typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value : fallback;
