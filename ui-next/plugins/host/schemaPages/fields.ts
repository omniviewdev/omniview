import type { TypePresentation, Value } from '@omniviewdev/runtime/ui/v2';
import { cellAt, conditionWord, leavingSince, valueAt } from './cells';

// Which fields of a record the Overview of the host's page of one object draws as trees, in what order and without what.

/** What the identity says of an object, by the name a member of its bookkeeping has for it. */
export type Said = readonly [name: string, value: string];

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

const size = (value: Value): number =>
  value.kind === 'map'
    ? Object.keys(value.value).length
    : value.kind === 'list'
      ? value.value.length
      : 1;

/**
 * `value` at `at` without what the server owns that a person does not read, and without what is said above: all of it is in the Raw tab. A member that is covered stays, so that it can be revealed. A group that this empties goes too.
 */
function without(
  value: Value,
  at: readonly string[],
  hidden: (path: readonly string[], member: Value) => boolean,
): Value {
  if (value.kind !== 'map') {
    return value;
  }

  const kept = Object.entries(value.value).flatMap(([name, member]) => {
    const path = [...at, name];
    if (hidden(path, member)) {
      return [];
    }

    const narrowed = without(member, path, hidden);
    return size(narrowed) === 0 && size(member) > 0 ? [] : [[name, narrowed] as const];
  });
  return { kind: 'map', value: Object.fromEntries(kept) };
}

/**
 * The top-level fields of the body that no section of cells draws whole. The fields a person writes come first, then those the server owns, and last the field that holds the object's creation time, which is its bookkeeping. A bare value at
 * the top that the server owns says nothing that the page's header does not, and is left out; the other bare values are one tree together. Within a tree, what the server owns is left out, and so is a member that has the name and the value of something the identity says. A field of
 * `covered` paths is kept whatever draws it: a cell says only that a value is hidden, and the tree is where it is revealed.
 */
export function treeFields(
  body: Value | undefined,
  presentation: TypePresentation | undefined,
  covered: ReadonlyArray<readonly string[]> = [],
  said: readonly Said[] = [],
): readonly TreeField[] {
  if (body?.kind !== 'map') {
    return [];
  }

  // A status field that a condition's word, or the word for an object that is leaving, stands in for is drawn by no section of cells.
  const status =
    leavingSince((path) => valueAt(body, path), presentation) === undefined &&
    conditionWord((path) => valueAt(body, path), presentation) === undefined
      ? presentation?.statusField
      : undefined;
  const drawn = [presentation?.createdField, status, presentation?.conditionsField?.path];
  // What the identity and the header say already is not said again below in the same words.
  // Only what a cell draws of a value is said: a value its cell cannot draw stays in its tree.
  const shown = [
    ...(status === undefined ? [] : [{ path: status, cell: 'status' as const }]),
    ...(presentation?.columns ?? []).filter((column) => (column.priority ?? 0) === 0),
  ];
  const above = new Set(
    shown.flatMap(({ path, cell }) =>
      cellAt(valueAt(body, path), cell) === undefined ? [] : [JSON.stringify(path)],
    ),
  );
  const owned = new Set((presentation?.readOnlyPaths ?? []).map((path) => JSON.stringify(path)));
  const isCovered = (path: readonly string[]) =>
    covered.some((found) => path.every((step, at) => found[at] === step));
  // The conditions have a section of their own wherever they lie.
  const listed =
    presentation?.conditionsField === undefined
      ? undefined
      : JSON.stringify(presentation.conditionsField.path);
  const bookkeeping =
    presentation?.createdField !== undefined && presentation.createdField.length > 1
      ? presentation.createdField[0]
      : undefined;
  const hidden = (path: readonly string[], member: Value): boolean =>
    !isCovered(path) &&
    (owned.has(JSON.stringify(path)) ||
      above.has(JSON.stringify(path)) ||
      JSON.stringify(path) === listed ||
      (path[0] === bookkeeping &&
        path.length === 2 &&
        member.kind === 'string' &&
        said.some(([name, value]) => name === path[1] && value === member.value)));

  const bare: Array<readonly [string, Value]> = [];
  const written: TreeField[] = [];
  const server: TreeField[] = [];
  const aside: TreeField[] = [];
  for (const [name, value] of Object.entries(body.value)) {
    const at = [name];
    if (
      !isCovered(at) &&
      (drawn.some((path) => path?.length === 1 && path[0] === name) ||
        (!isGroup(value) && owned.has(JSON.stringify(at))))
    ) {
      continue;
    }

    if (!isGroup(value)) {
      bare.push([name, value]);
      continue;
    }

    const kept = without(value, at, hidden);
    if (size(kept) === 0) {
      continue;
    }

    const into =
      name === bookkeeping
        ? aside
        : owned.has(JSON.stringify(at)) || name === status?.[0]
          ? server
          : written;
    into.push({ name, value: kept, at, aside: name === bookkeeping });
  }

  const together: TreeField[] =
    bare.length === 0
      ? []
      : [
          {
            name: 'fields',
            value: { kind: 'map', value: Object.fromEntries(bare) },
            at: [],
            aside: false,
          },
        ];
  return [...written, ...together, ...server, ...aside];
}
