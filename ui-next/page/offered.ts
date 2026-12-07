import type { ListSelectionAction } from './selection';

// What the page of a list offered on its rows the last time it was ready (the selection actions), so that while the rows load or are read again the table keeps the selection column it will have and
// no header or cell moves when they arrive. Only a fact about the page is kept: no row, no source, no evidence. It lives in memory, is keyed by plugin, generation, connection, page and scope (so a plugin
// that reloads, or another connection, never reads another's), and is bounded.

/** Most lists remembered; the oldest go first. */
export const MAX_OFFERED_LISTS = 48;

export type OfferedAction = Pick<ListSelectionAction<unknown>, 'id' | 'label' | 'icon' | 'tone'>;

const offered = new Map<string, readonly OfferedAction[]>();

/** What the page of this list offered when it was last ready; undefined when it has not been seen. */
export function recallOffered(key: string | undefined): readonly OfferedAction[] | undefined {
  return key === undefined ? undefined : offered.get(key);
}

export function rememberOffered(key: string, actions: readonly OfferedAction[]): void {
  offered.delete(key);
  offered.set(key, actions);
  if (offered.size > MAX_OFFERED_LISTS) {
    offered.delete(offered.keys().next().value!);
  }
}

/** Forgets every list, for tests. */
export function forgetOffered(): void {
  offered.clear();
}

/** How many lists are remembered, for tests. */
export function offeredCount(): number {
  return offered.size;
}
