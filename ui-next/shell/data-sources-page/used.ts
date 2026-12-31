import { ownKey } from '../ownKey';

// Which source was made of what was found, kept where every window and the next start find it: the address may be typed, or changed later, so no answer of a connection says it. Both are said by their keys, and nothing of the source is kept.
const USED = ownKey('ov.sources.used:');

/** By what was found (`Found.keys`), the source it became (`Source.key`). */
export function readUsed(): ReadonlyMap<string, string> {
  try {
    return new Map(
      Object.entries({ ...window.localStorage })
        .filter(([key]) => key.startsWith(USED))
        .map(([key, value]) => [key.slice(USED.length), value]),
    );
  } catch {
    return new Map();
  }
}

/** Keeps the source that was made of what was found; `undefined` forgets it. A window that keeps nothing offers it again after a restart. */
export function writeUsed(found: string, source: string | undefined): void {
  try {
    if (source === undefined) {
      window.localStorage.removeItem(USED + found);
    } else {
      window.localStorage.setItem(USED + found, source);
    }
  } catch {
    // The window holds it itself, for as long as it lives.
  }
}
