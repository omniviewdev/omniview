import { isPlainObject } from './json';
import type { ContextIdentity, VisualSubject } from './types';

// What a tab or a session is about, as far as its glyph is concerned (the visual engine's surfaces): the keys the window's visual store knows the resource by, and the glyph to draw while the store has nothing for either.
// The model keeps the keys as text and never reads them: how they are built, and what they map to, is the host's (the store is fed by the backend, the UI never evaluates a rule). Data from outside (a plugin's description,
// a saved session) goes through `normaliseSubject`, so what a tab keeps is bounded, one line, and frozen.

/**
 * The bounds of a subject: a key is cut at 4096 bytes of UTF-8, which is what the host takes of one (it refuses a longer key, and a request holding one), and a glyph name at 64 UTF-16 units. A key is built from a host address (the
 * JSON of its provider, authority, type, scope and id), which a provider's own ids and a long object name can make long.
 */
export const SUBJECT_LIMITS = Object.freeze({ key: 4096, fallback: 64 });

/** Characters no key or glyph name holds: controls (C0, DEL, C1) and the line and paragraph separators. */
const NOT_IN_A_KEY = /[\p{Cc}\u2028\u2029]/u;

/** Whether a text is within `limit` bytes of UTF-8, counted without making the bytes: a UTF-16 unit is at least one byte, so a text of more units than the limit is over it, and is not counted. */
export function withinBytes(text: string, limit: number): boolean {
  if (text.length > limit) {
    return false;
  }

  let bytes = 0;
  for (let at = 0; at < text.length; at += 1) {
    const unit = text.charCodeAt(at);
    if (unit < 0x80) {
      bytes += 1;
    } else if (unit < 0x800) {
      bytes += 2;
    } else if (unit >= 0xd800 && unit <= 0xdbff && (text.charCodeAt(at + 1) & 0xfc00) === 0xdc00) {
      // A surrogate pair is one character of four bytes.
      bytes += 4;
      at += 1;
    } else {
      bytes += 3;
    }
  }

  return bytes <= limit;
}

/** A member of a subject: a trimmed, non-empty line that `fits`, or nothing. */
export function member(value: unknown, fits: (text: string) => boolean): string | undefined {
  if (typeof value !== 'string') {
    return undefined;
  }

  const text = value.trim();
  return text === '' || NOT_IN_A_KEY.test(text) || !fits(text) ? undefined : text;
}

export const keyFits = (text: string): boolean => withinBytes(text, SUBJECT_LIMITS.key);
const nameFits = (text: string): boolean => text.length <= SUBJECT_LIMITS.fallback;

/** The identity of a connection as the model keeps it, frozen: its key and its name, each a line. The key is the host's to read. */
export function normaliseIdentity(input: unknown): ContextIdentity | undefined {
  if (!isPlainObject(input)) {
    return undefined;
  }

  const visual = member(input.visual, keyFits);
  const name = member(input.name, keyFits);
  return visual === undefined || name === undefined ? undefined : Object.freeze({ visual, name });
}

export const sameIdentity = (
  a: ContextIdentity | undefined,
  b: ContextIdentity | undefined,
): boolean => a === b || (a?.visual === b?.visual && a?.name === b?.name);

/**
 * A subject as the model keeps it: `identity`, and only `visual`, `type` and `fallback`, each a non-empty line within its bound (a member that is not one is dropped alone), and `marked` when it is true, frozen, in that order. `undefined` for what is not an object and for
 * a subject that holds nothing.
 */
export function normaliseSubject(input: unknown): VisualSubject | undefined {
  if (!isPlainObject(input)) {
    return undefined;
  }

  const visual = member(input.visual, keyFits);
  const type = member(input.type, keyFits);
  const fallback = member(input.fallback, nameFits);
  const identity = normaliseIdentity(input.identity);
  if (
    identity === undefined &&
    visual === undefined &&
    type === undefined &&
    fallback === undefined
  ) {
    return undefined;
  }

  return Object.freeze({
    ...(identity === undefined ? {} : { identity }),
    ...(visual === undefined ? {} : { visual }),
    ...(type === undefined ? {} : { type }),
    ...(fallback === undefined ? {} : { fallback }),
    ...(input.marked === true ? { marked: true } : {}),
  });
}

/** Whether two subjects say the same: a selector that compares them keeps its old answer, so what draws the glyph renders only when the glyph's identity changed. */
export const sameSubject = (a: VisualSubject | undefined, b: VisualSubject | undefined): boolean =>
  a === b ||
  (a?.visual === b?.visual &&
    a?.type === b?.type &&
    a?.fallback === b?.fallback &&
    a?.marked === b?.marked &&
    sameIdentity(a?.identity, b?.identity));
