import type { TypePresentation, Value } from '@omniviewdev/runtime/ui/v2';
import { conditionWord, valueAt } from './cells';

// Which fields of a record the Overview of the host's page of one object draws as trees, in what order and without what.

/** One tree of the Overview: a top-level field, or the bare values of the top level together. */
export type TreeField = {
  readonly name: string;
  readonly value: Value;
  /** The steps from the body to the value: none for the bare values together. */
  readonly at: readonly string[];
  /** The object's own bookkeeping, which is drawn last and closed. */
  readonly aside: boolean;
};

const isGroup = (value: Value): boolean => value.kind === 'map' || value.kind === 'list';

/** `value` at `at` without the members the server owns that a person does not read: what it keeps of its own bookkeeping is in the Raw tab. A member that is covered stays, so that it can be revealed. */
function without(value: Value, at: readonly string[], hidden: (path: readonly string[], member: Value) => boolean): Value {
  if (value.kind !== 'map') {
    return value;
  }

  return { kind: 'map', value: Object.fromEntries(Object.entries(value.value).filter(([name, member]) => !hidden([...at, name], member))) };
}

/**
 * The top-level fields of the body that no section of cells draws whole. The fields a person writes come first, then those the server owns, and last the field that holds the object's creation time, which is its bookkeeping. A bare value at
 * the top that the server owns says nothing that the page's header does not, and is left out; the other bare values are one tree together. Within a tree, what the server owns is left out, and so are the words the identity has said. A field of
 * `covered` paths is kept whatever draws it: a cell says only that a value is hidden, and the tree is where it is revealed.
 */
export function treeFields(body: Value | undefined, presentation: TypePresentation | undefined, covered: ReadonlyArray<readonly string[]> = [], said: readonly string[] = []): readonly TreeField[] {
  if (body?.kind !== 'map') {
    return [];
  }

  // A status field that a condition's word stands in for is drawn by no section of cells.
  const status = conditionWord((path) => valueAt(body, path), presentation) === undefined ? presentation?.statusField : undefined;
  const drawn = [presentation?.createdField, status, presentation?.conditionsField?.path];
  const owned = new Set((presentation?.readOnlyPaths ?? []).map((path) => JSON.stringify(path)));
  const isCovered = (path: readonly string[]) => covered.some((found) => path.every((step, at) => found[at] === step));
  // The conditions have a section of their own wherever they lie.
  const listed = presentation?.conditionsField === undefined ? undefined : JSON.stringify(presentation.conditionsField.path);
  const bookkeeping = presentation?.createdField !== undefined && presentation.createdField.length > 1 ? presentation.createdField[0] : undefined;
  const hidden = (path: readonly string[], member: Value): boolean => !isCovered(path)
    && (owned.has(JSON.stringify(path)) || JSON.stringify(path) === listed || path[0] === bookkeeping && path.length === 2 && member.kind === 'string' && said.includes(member.value));

  const bare: Array<readonly [string, Value]> = [];
  const written: TreeField[] = [];
  const server: TreeField[] = [];
  const aside: TreeField[] = [];
  for (const [name, value] of Object.entries(body.value)) {
    const at = [name];
    if (!isCovered(at) && (drawn.some((path) => path?.length === 1 && path[0] === name) || !isGroup(value) && owned.has(JSON.stringify(at)))) {
      continue;
    }

    if (!isGroup(value)) {
      bare.push([name, value]);
      continue;
    }

    const kept = without(value, at, hidden);
    if (kept.kind === 'map' && Object.keys(kept.value).length === 0) {
      continue;
    }

    const into = name === bookkeeping ? aside : owned.has(JSON.stringify(at)) || name === status?.[0] ? server : written;
    into.push({ name, value: kept, at, aside: name === bookkeeping });
  }

  const together: TreeField[] = bare.length === 0 ? [] : [{ name: 'fields', value: { kind: 'map', value: Object.fromEntries(bare) }, at: [], aside: false }];
  return [...written, ...together, ...server, ...aside];
}
