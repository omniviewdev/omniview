import { sameReference } from './availability';
import type { ActionItemV1 } from './types';
import type { Typed } from './run';

/** Opens a form anew on the object, with what was typed in the one it takes the place of. */
export type Open = (typed: Typed, preview: boolean) => void;
/** Takes the object as a page has it now, at the press: how to open the form on it, or nothing where it cannot after all, and the lapsed form stays. */
export type Take = () => Open | undefined;
/** A page's answer to whether it offers the action of a lapsed form on the same object now. */
type Find = (item: ActionItemV1) => Take | undefined;

// A form outlives the page it was opened on (a plugin started again has new pages), so it asks whichever pages stand now.
const standing = new Set<Find>();
const watching = new Set<() => void>();

const changed = (): void => {
  for (const notify of watching) {
    notify();
  }
};

export const places = {
  changed,
  /** A page stands: it can be asked until the returned function is called. */
  stand(find: Find): () => void {
    standing.add(find);
    changed();
    return () => {
      standing.delete(find);
      changed();
    };
  },
  watch(notify: () => void): () => void {
    watching.add(notify);
    return () => {
      watching.delete(notify);
    };
  },
  find(item: ActionItemV1): Take | undefined {
    for (const find of standing) {
      const take = find(item);
      if (take !== undefined) {
        return take;
      }
    }

    return undefined;
  },
};

/** Whether two items are one action of one object in one connection. */
export function sameAction(one: ActionItemV1, other: ActionItemV1): boolean {
  const [a, b] = [one.ref.target, other.ref.target];
  return one.ref.action === other.ref.action && a.pluginID === b.pluginID && a.route.connection === b.route.connection &&
    (a.reference === undefined || b.reference === undefined ? a.reference === b.reference : sameReference(a.reference, b.reference));
}
