import type { Cell } from '@omniviewdev/kit';
import type { DetailKvRow, DetailListRow, DetailSection } from '@omniviewdev/runtime/ui/pages/v1';
import type {
  ConditionsHint,
  FieldPath,
  ResourceAddress,
  TypePresentation,
  Value,
} from '@omniviewdev/runtime/ui/v2';
import { CELL_LIMITS } from '../../../../packages/omniviewdev-runtime/src/ui/contract/cell';
import { clipText, HIDDEN_CELL } from '../../../page/sectionClip';
import { COVERED } from './conceal';
import { nameWords } from './words';
import {
  cellAt,
  conditionRole,
  conditionWord,
  hasStatus,
  leavingSince,
  leavingWords,
  own,
  scalarText,
  statusCell,
  valueAt,
} from './cells';

// The host's own sections of the Overview of one object, which a view places (`view/lower.ts`): what identifies it, and its conditions. The members of a record that they name are those the type's presentation names, which the host serves only while it
// can tell that their values are not secret.

/** A value the page has a place for and cannot draw: the dash. */
const DASH: Cell = Object.freeze({ kind: 'none' });

const textCell = (text: string): Cell =>
  text === '' ? DASH : { kind: 'text', text: clipText(text, CELL_LIMITS.text) };

/**
 * What identifies the object, then its age and its status where the type says where they are and the body was read. With `stands`, what a row holds while the body cannot be read, its rows are those the type says, whatever the body holds: none
 * appears or goes with what the object holds.
 */
export function identity(
  address: ResourceAddress,
  displayName: string | undefined,
  body: Value | undefined,
  presentation: TypePresentation | undefined,
  stands?: Cell,
): DetailSection {
  const named = displayName === undefined || displayName === '' ? address.id : displayName;
  const rows: DetailKvRow[] = [
    { id: 'name', label: 'Name', cell: textCell(named) },
    ...(named === address.id ? [] : [{ id: 'id', label: 'ID', cell: textCell(address.id) }]),
    ...address.scope.map(({ dimension, value }) => ({
      id: `scope:${dimension}`,
      label: clipText(nameWords(dimension), CELL_LIMITS.word),
      cell: textCell(value),
    })),
  ];
  const read = body === undefined ? undefined : (path: FieldPath) => valueAt(body, path);
  if (presentation?.createdField !== undefined && (read !== undefined || stands !== undefined)) {
    // A row that stands shows the dots for a covered value: a dash says that there is none.
    const made =
      read === undefined
        ? (stands ?? DASH)
        : stands !== undefined && scalarText(read(presentation.createdField)) === COVERED.value
          ? HIDDEN_CELL
          : (cellAt(read(presentation.createdField), 'age') ?? DASH);
    rows.push({ id: 'age', label: 'Age', cell: made });
  }

  const status = read === undefined ? undefined : statusCell(read, presentation);
  const since = read === undefined ? undefined : leavingSince(read, presentation);
  const leaves = stands !== undefined && presentation?.leavingField !== undefined;
  if (
    (read !== undefined && (hasStatus(presentation) || status !== undefined)) ||
    (stands !== undefined && (hasStatus(presentation) || leaves))
  ) {
    const said =
      status?.kind === 'status' && since !== undefined
        ? { ...status, tip: leavingWords(since) }
        : (status ?? DASH);
    const covered = stands !== undefined && said.kind === 'status' && said.label === COVERED.value;
    rows.push({
      id: 'status',
      label: 'Status',
      cell: read === undefined ? (stands ?? DASH) : covered ? HIDDEN_CELL : said,
    });
  }

  // What the type's list shows of an object is what a person asks of it first. A column the rows above already say is not said twice.
  // The status field is said by the status only where no condition's word stands for it. In rows that stand, which may not come and go, the type alone says which are said twice.
  const stated =
    stands !== undefined
      ? presentation?.statusConditions?.length
        ? undefined
        : presentation?.statusField
      : read !== undefined && since === undefined && conditionWord(read, presentation) === undefined
        ? presentation?.statusField
        : undefined;
  const said = [presentation?.createdField, stated]
    .filter((path) => path !== undefined)
    .map((path) => JSON.stringify(path));
  for (const { id, title, path, cell, priority } of read === undefined && stands === undefined
    ? []
    : (presentation?.columns ?? [])) {
    if (priority !== 0 || said.includes(JSON.stringify(path))) {
      continue;
    }

    const value = read?.(path);
    const covered = read !== undefined && scalarText(value) === COVERED.value;
    // A covered value is said once, in its tree, which is where it can be revealed. A row that stands keeps its place with the dots.
    if (stands !== undefined || !covered) {
      rows.push({
        id: `field:${id}`,
        label: clipText(title, CELL_LIMITS.word),
        cell:
          read === undefined
            ? (stands ?? DASH)
            : covered
              ? HIDDEN_CELL
              : (cellAt(value, cell, presentation?.statusRoles) ?? DASH),
      });
    }
  }

  return { id: 'identity', kind: 'kv', title: 'Identity', rows };
}

/**
 * The conditions where the type says they are, as a list of one line each: nothing for a record that has none, a dash for a value that is no list. The message is in the row's tip and in its card, so a message that comes or goes moves nothing.
 */
export function conditions(
  body: Value,
  presentation: TypePresentation,
  hint: ConditionsHint,
): DetailSection | undefined {
  const value = valueAt(body, hint.path);
  if (value === undefined || own(value, 'kind') === 'null') {
    return undefined;
  }

  const items = own(value, 'kind') === 'list' ? own(value, 'value') : undefined;
  if (!Array.isArray(items)) {
    return {
      id: 'conditions',
      kind: 'kv',
      title: 'Conditions',
      rows: [{ label: 'Conditions', cell: DASH }],
    };
  }

  // A row is named by its type and by how many of that type came before it, so that a condition that comes or goes renames no other: what a person has open stays about the same one.
  const seen = new Map<string, number>();
  const rows = (items as readonly unknown[]).map((item): DetailListRow => {
    const read = (member: string | undefined) =>
      member === undefined ? '' : (scalarText(valueAt(item, [member])) ?? '');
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
    const said =
      hint.withoutStatus === true
        ? {
            title: textCell(type),
            ...(reason === '' ? {} : { detail: clipText(reason, CELL_LIMITS.text) }),
          }
        : {
            lead: {
              kind: 'status',
              label: type || '\u2014',
              role: conditionRole(presentation, type, status),
            } as const,
            title: textCell([status, reason].filter(Boolean).join(' \u00b7 ')),
          };
    return {
      id: `${String(nth)}:${type}`,
      ...said,
      ...(time === undefined ? {} : { meta: time }),
      ...(message === '' ? {} : { tip: message }),
      ...(note === '' ? {} : { note }),
    };
  });
  const bad = rows.filter(
    (row) =>
      row.lead?.kind === 'status' && (row.lead.role === 'attention' || row.lead.role === 'error'),
  ).length;
  return {
    id: 'conditions',
    kind: 'list',
    title: 'Conditions',
    count: rows.length,
    ...(bad === 0 ? {} : { meta: `${String(bad)} not OK` }),
    rows,
  };
}
