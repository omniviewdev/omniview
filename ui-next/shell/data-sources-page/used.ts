// Which source was made of what was found, kept where every window and the next start find it. The address may be one that a person typed (what is reached only from the inside is found with none), so no answer of a connection says it.
const USED = 'ov.sources.used:';

/** What is kept of a source that was made of something found: a source that is gone, or that has another address now, is not it. */
export const usedAs = (source: string, address: string): string => `${source}\n${address}`;

/** By what was found (`Found.key`), what it became. */
export function readUsed(): ReadonlyMap<string, string> {
  try {
    return new Map(Object.entries({ ...window.localStorage }).filter(([key]) => key.startsWith(USED)).map(([key, value]) => [key.slice(USED.length), value]));
  } catch {
    return new Map();
  }
}

export function writeUsed(found: string, as: string): void {
  try {
    window.localStorage.setItem(USED + found, as);
  } catch {
    // A window that keeps nothing offers it again after a restart, and that is all.
  }
}
