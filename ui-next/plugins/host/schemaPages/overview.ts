import type { Cell } from '@omniviewdev/kit';
import type { DetailKvRow, DetailSection, DetailTableColumn } from '@omniviewdev/runtime/ui/pages/v1';
import type { ConditionsHint, ResourceAddress, TypePresentation, Value } from '@omniviewdev/runtime/ui/v2';
import { CELL_LIMITS } from '../../../../packages/omniviewdev-runtime/src/ui/contract/cell';
import { clipText } from '../../../page/sectionClip';
import { cellAt, conditionWord, hasStatus, own, statusCell, valueAt } from './cells';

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
    ...address.scope.map(({ dimension, value }) => ({ id: `scope:${dimension}`, label: clipText(dimension, CELL_LIMITS.word), cell: textCell(value) })),
  ];
  if (body !== undefined && presentation?.createdField !== undefined) {
    rows.push({ id: 'age', label: 'Age', cell: cellAt(valueAt(body, presentation.createdField), 'age') ?? DASH });
  }

  if (body !== undefined && hasStatus(presentation)) {
    rows.push({ id: 'status', label: 'Status', cell: statusCell((path) => valueAt(body, path), presentation) ?? DASH });
  }

  return { id: 'identity', kind: 'kv', title: 'Identity', rows };
}

type Condition = { readonly key: string; readonly item: unknown };

/** The list of conditions where the type says they are: nothing for a record that has none, a dash for a value that is no list. */
function conditions(body: Value, hint: ConditionsHint): DetailSection | undefined {
  const value = valueAt(body, hint.path);
  if (value === undefined || own(value, 'kind') === 'null') {
    return undefined;
  }

  const items = own(value, 'kind') === 'list' ? own(value, 'value') : undefined;
  if (!Array.isArray(items)) {
    return { id: 'conditions', kind: 'kv', title: 'Conditions', rows: [{ label: 'Conditions', cell: DASH }] };
  }

  const column = (id: string, header: string, member: string | undefined, cell: 'text' | 'time'): ReadonlyArray<DetailTableColumn<Condition>> =>
    member === undefined ? [] : [{ id, header, cell: (row) => cellAt(valueAt(row.item, [member]), cell) ?? DASH }];
  return {
    id: 'conditions', kind: 'table', title: 'Conditions',
    columns: [
      ...column('type', 'Type', hint.type, 'text'),
      ...column('status', 'Status', hint.status, 'text'),
      ...column('reason', 'Reason', hint.reason, 'text'),
      ...column('message', 'Message', hint.message, 'text'),
      ...column('time', 'Time', hint.time, 'time'),
    ],
    rows: (items as readonly unknown[]).map((item, at) => ({ key: String(at), item })),
    getRowKey: (row: Condition) => row.key,
  };
}

/** The sections of cells. A body that is `undefined` was not read, or not whole: the address alone says what the object is. */
export function overviewSections(address: ResourceAddress, displayName: string | undefined, body: Value | undefined, presentation: TypePresentation | undefined): readonly DetailSection[] {
  const listed = body === undefined || presentation?.conditionsField === undefined ? undefined : conditions(body, presentation.conditionsField);
  return [identity(address, displayName, body, presentation), ...(listed === undefined ? [] : [listed])];
}

/** The top-level fields of the body that no section of cells draws whole, in the order the record holds them. */
export function treeFields(body: Value | undefined, presentation: TypePresentation | undefined): ReadonlyArray<readonly [string, Value]> {
  if (body?.kind !== 'map') {
    return [];
  }

  // A status field that a condition's word stands in for is drawn by no section of cells.
  const status = conditionWord((path) => valueAt(body, path), presentation) === undefined ? presentation?.statusField : undefined;
  const drawn = [presentation?.createdField, status, presentation?.conditionsField?.path];
  return Object.entries(body.value).filter(([name]) => !drawn.some((path) => path?.length === 1 && path[0] === name));
}
