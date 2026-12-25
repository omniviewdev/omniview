import type { Cell } from '@omniviewdev/kit';
import type { DetailKvRow, DetailListRow, DetailSection } from '@omniviewdev/runtime/ui/pages/v1';
import type { ConditionsHint, ResourceAddress, TypePresentation, Value } from '@omniviewdev/runtime/ui/v2';
import { CELL_LIMITS } from '../../../../packages/omniviewdev-runtime/src/ui/contract/cell';
import { clipText } from '../../../page/sectionClip';
import { nameWords } from './words';
import { cellAt, conditionRole, conditionWord, hasStatus, own, scalarText, statusCell, valueAt } from './cells';

// What the Overview of the host's page of one object holds: the sections of cells, which are those of every detail page, and the fields that each get a tree. The members of a record that the page names are those the type's presentation names, which the
// host serves only while it can tell that their values are not secret.

/** A value the page has a place for and cannot draw: the dash. */
const DASH: Cell = Object.freeze({ kind: 'none' });

const textCell = (text: string): Cell => (text === '' ? DASH : { kind: 'text', text: clipText(text, CELL_LIMITS.text) });

/** What identifies the object, then its age and its status where the type says where they are and the body was read. */
function identity(address: ResourceAddress, displayName: string | undefined, body: Value | undefined, presentation: TypePresentation | undefined): DetailSection {
  const named = displayName === undefined || displayName === '' ? address.id : displayName;
  const rows: DetailKvRow[] = [
    { id: 'name', label: 'Name', cell: textCell(named) },
    ...(named === address.id ? [] : [{ id: 'id', label: 'ID', cell: textCell(address.id) }]),
    ...address.scope.map(({ dimension, value }) => ({ id: `scope:${dimension}`, label: clipText(nameWords(dimension), CELL_LIMITS.word), cell: textCell(value) })),
  ];
  if (body !== undefined && presentation?.createdField !== undefined) {
    rows.push({ id: 'age', label: 'Age', cell: cellAt(valueAt(body, presentation.createdField), 'age') ?? DASH });
  }

  if (body !== undefined && hasStatus(presentation)) {
    rows.push({ id: 'status', label: 'Status', cell: statusCell((path) => valueAt(body, path), presentation) ?? DASH });
  }

  // What the type's list shows of an object is what a person asks of it first. A column the rows above already say is not said twice.
  const said = [presentation?.createdField, presentation?.statusField].filter((path) => path !== undefined).map((path) => JSON.stringify(path));
  for (const { id, title, path, cell, priority } of body === undefined ? [] : presentation?.columns ?? []) {
    if (priority === 0 && !said.includes(JSON.stringify(path))) {
      rows.push({ id: `field:${id}`, label: clipText(title, CELL_LIMITS.word), cell: cellAt(valueAt(body, path), cell, presentation?.statusRoles) ?? DASH });
    }
  }

  return { id: 'identity', kind: 'kv', title: 'Identity', rows };
}

/**
 * The conditions where the type says they are, as a list of one line each: nothing for a record that has none, a dash for a value that is no list. The message is in the row's tip and in its card, so a message that comes or goes moves nothing.
 */
function conditions(body: Value, presentation: TypePresentation, hint: ConditionsHint): DetailSection | undefined {
  const value = valueAt(body, hint.path);
  if (value === undefined || own(value, 'kind') === 'null') {
    return undefined;
  }

  const items = own(value, 'kind') === 'list' ? own(value, 'value') : undefined;
  if (!Array.isArray(items)) {
    return { id: 'conditions', kind: 'kv', title: 'Conditions', rows: [{ label: 'Conditions', cell: DASH }] };
  }

  // A row is named by its type and by how many of that type came before it, so that a condition that comes or goes renames no other: what a person has open stays about the same one.
  const seen = new Map<string, number>();
  const rows = (items as readonly unknown[]).map((item): DetailListRow => {
    const read = (member: string | undefined) => (member === undefined ? '' : scalarText(valueAt(item, [member])) ?? '');
    const type = read(hint.type);
    const status = read(hint.status);
    const reason = read(hint.reason);
    const message = read(hint.message);
    const nth = seen.get(type) ?? 0;
    seen.set(type, nth + 1);
    // What the row may cut and the card holds whole.
    const note = message || reason;
    const time = hint.time === undefined ? undefined : cellAt(valueAt(item, [hint.time]), 'age');
    // A condition with no status member is listed while it holds: its name is what there is to say, with no verdict and no colour of the host's.
    const said = hint.withoutStatus === true
      ? { title: textCell(type), ...(reason === '' ? {} : { detail: clipText(reason, CELL_LIMITS.text) }) }
      : { lead: { kind: 'status', label: type || '\u2014', role: conditionRole(presentation, type, status) } as const, title: textCell([status, reason].filter(Boolean).join(' \u00b7 ')) };
    return {
      id: `${String(nth)}:${type}`,
      ...said,
      ...(time === undefined ? {} : { meta: time }),
      ...(message === '' ? {} : { tip: message }),
      ...(note === '' ? {} : { note }),
    };
  });
  const bad = rows.filter((row) => row.lead?.kind === 'status' && (row.lead.role === 'attention' || row.lead.role === 'error')).length;
  return { id: 'conditions', kind: 'list', title: 'Conditions', count: rows.length, ...(bad === 0 ? {} : { meta: `${String(bad)} not OK` }), rows };
}

/** The sections of cells. A body that is `undefined` was not read, or not whole: the address alone says what the object is. */
export function overviewSections(address: ResourceAddress, displayName: string | undefined, body: Value | undefined, presentation: TypePresentation | undefined): readonly DetailSection[] {
  const listed = body === undefined || presentation?.conditionsField === undefined ? undefined : conditions(body, presentation, presentation.conditionsField);
  return [identity(address, displayName, body, presentation), ...(listed === undefined ? [] : [listed])];
}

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
  const bookkeeping = presentation?.createdField !== undefined && presentation.createdField.length > 1 ? presentation.createdField[0] : undefined;
  const hidden = (path: readonly string[], member: Value): boolean => !isCovered(path)
    && (owned.has(JSON.stringify(path)) || path[0] === bookkeeping && path.length === 2 && member.kind === 'string' && said.includes(member.value));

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
