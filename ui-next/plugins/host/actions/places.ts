import { sameObject } from './availability';
import type { ActionItemV1 } from './types';
import type { Typed } from './run';
import { addListener } from '../../../listen';

/** Opens a form anew on the object, with what was typed in the one it takes the place of. */
export type Open = (typed: Typed, preview: boolean) => void;
/** Takes the object as a page has it now, at the press: how to open the form on it, or nothing where it cannot after all, and the lapsed form stays. */
export type Take = () => Open | undefined;
/** A page's answer to whether it offers the action of a lapsed form on the same object now: `gone` where it can tell that the object is no longer there. */
type Find = (item: ActionItemV1) => Take | 'gone' | undefined;

// A form outlives the page it was opened on (a plugin started again has new pages), so it asks whichever pages stand now.
const standing = new Set<Find>();
const watching = new Set<() => void>();

export const places = {
  /** A page stands, or what it shows changed: it can be asked until the returned function is called. */
  stand(find: Find): () => void {
    standing.add(find);
    watching.forEach((notify) => {
      notify();
    });

    return () => {
      standing.delete(find);
    };
  },
  watch(notify: () => void): () => void {
    return addListener(watching, notify);
  },
  find(item: ActionItemV1): Take | 'gone' | undefined {
    let answer: 'gone' | undefined;
    for (const find of standing) {
      const found = find(item);
      if (typeof found === 'function') {
        return found;
      }

      answer ??= found;
    }

    return answer;
  },
};

/** Whether two items are one action of one object in one connection. */
export function sameAction(one: ActionItemV1, other: ActionItemV1): boolean {
  const [a, b] = [one.ref.target, other.ref.target];
  return (
    one.ref.action === other.ref.action &&
    a.pluginID === b.pluginID &&
    a.route.connection === b.route.connection &&
    (a.reference === undefined || b.reference === undefined
      ? a.reference === b.reference
      : sameObject(a.reference, b.reference))
  );
}
