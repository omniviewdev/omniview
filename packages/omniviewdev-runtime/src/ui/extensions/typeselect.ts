// The SDK's one grammar of a selector of resource types (`pkg/typeselect`), for the window: an exact type, `<prefix>/*` for every type that begins with the prefix
// and a slash, or `*` for every type. The provider of a selector is named beside it and has no wildcard. The compare is exact, byte for byte. It reads the grammar
// only: a reader of untrusted text bounds its length and refuses control characters itself. `typeselect.cases.json` holds it to the SDK's Go.

/** The types of one provider that something is about. */
export type Selector = { readonly provider: string; readonly type: string };

const EVERYTHING = '*';

/** What every type of a `<prefix>/*` selector begins with, the slash included. */
function prefixOf(pattern: string): string | undefined {
  return pattern.length > 2 && pattern.endsWith('/*') ? pattern.slice(0, -1) : undefined;
}

/** Whether `pattern` is a selector. A prefix is not empty and holds no `*`, and neither does an exact type. */
export function valid(pattern: string): boolean {
  if (pattern === EVERYTHING) return true;
  const exact = prefixOf(pattern) ?? pattern;
  return exact !== '' && !exact.includes(EVERYTHING);
}

/** Whether the selector holds the type. */
export function matches(pattern: string, type: string): boolean {
  if (pattern === EVERYTHING || pattern === type) return true;
  const begins = prefixOf(pattern);
  return begins !== undefined && type.startsWith(begins);
}

/** Whether `a` matches every type that `b` matches. Both are selectors. */
export function covers(a: string, b: string): boolean {
  if (a === EVERYTHING || a === b) return true;
  if (b === EVERYTHING) return false;
  const inner = prefixOf(b);
  if (inner === undefined) return matches(a, b);
  const outer = prefixOf(a);
  return outer !== undefined && inner.startsWith(outer);
}

/** Whether some type is matched by both selectors. Two selectors share a type only when one covers the other. */
export function overlaps(a: string, b: string): boolean {
  return covers(a, b) || covers(b, a);
}

/** The length of a text in UTF-8, as Go counts it. This module names no encoder of a platform. */
function bytesOf(text: string): number {
  let bytes = 0;
  for (const character of text) {
    const point = character.codePointAt(0)!;
    bytes += point < 0x80 ? 1 : point < 0x800 ? 2 : point < 0x10000 ? 3 : 4;
  }
  return bytes;
}

/** The kind of a selector, the most exact first, and the length of its prefix in bytes. */
function exactness(pattern: string): readonly [number, number] {
  if (pattern === EVERYTHING) return [2, 0];
  const begins = prefixOf(pattern);
  return begins === undefined ? [0, 0] : [1, bytesOf(begins)];
}

/** Orders selectors with the more exact one first: an exact type, then the longer prefix, then `*`. It is 0 for two that are equally exact, which different selectors can be. */
export function compare(a: string, b: string): number {
  const [rankA, lengthA] = exactness(a);
  const [rankB, lengthB] = exactness(b);
  return rankA - rankB || lengthB - lengthA;
}
