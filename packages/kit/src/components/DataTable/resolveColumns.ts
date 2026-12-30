import type { DataTableColumn, DataTableLayout } from './types';

/**
 * The trailing commands column: the last column declared, when it is `fixed` and has no word to show or sort by. It is the row's buttons, and
 * the table keeps them at the end edge while it scrolls, so a layout neither hides it nor moves it.
 */
function isCommands<TRow>(column: DataTableColumn<TRow>): boolean {
  return column.fit === 'fixed' && column.hideHeader === true && column.sortKey === undefined;
}

function sameMembers<T>(a: readonly T[], b: readonly T[]): boolean {
  if (a.length !== b.length) {
    return false;
  }

  for (let index = 0; index < a.length; index += 1) {
    if (a[index] !== b[index]) {
      return false;
    }
  }

  return true;
}

/** Every column of `columns`, in the order of the person's list of the columns they have seen, the ones they have not joining after the column declared before them. */
function inOrder<TRow>(
  columns: ReadonlyArray<DataTableColumn<TRow>>,
  order: readonly string[],
): ReadonlyArray<DataTableColumn<TRow>> {
  const byId = new Map(columns.map((column) => [column.id, column]));
  const placed: Array<DataTableColumn<TRow>> = [];
  const used = new Set<DataTableColumn<TRow>>();
  for (const id of order) {
    const column = byId.get(id);
    if (column !== undefined && !used.has(column)) {
      placed.push(column);
      used.add(column);
    }
  }

  // A column the person has not seen takes its place among the ones they have: after the column declared before it, which is placed by now
  // (they have seen it, or it joined a turn ago). A declared first column that is new goes first.
  for (const [index, column] of columns.entries()) {
    if (!used.has(column)) {
      const before = columns[index - 1];
      placed.splice(before === undefined ? 0 : placed.indexOf(before) + 1, 0, column);
      used.add(column);
    }
  }

  return placed;
}

function arrange<TRow>(
  columns: ReadonlyArray<DataTableColumn<TRow>>,
  order: readonly string[] | undefined,
  hidden: readonly string[] | undefined,
): ReadonlyArray<DataTableColumn<TRow>> {
  const seen = new Set(order);
  const hiding = new Set(hidden);
  const identity = columns.findIndex((column) => column.fit === 'id');
  const identityColumn = identity < 0 ? undefined : columns[identity];
  const tail = columns.at(-1);
  const commands = tail !== undefined && isCommands(tail) ? tail : undefined;
  // What is declared before the identity is its lead: it stays in front of it, as declared (the plan pins it with the identity).
  const lead = new Set(identity > 0 ? columns.slice(0, identity) : []);
  const shown = (column: DataTableColumn<TRow>) =>
    column.required === true ||
    column === identityColumn ||
    column === commands ||
    (seen.has(column.id) ? !hiding.has(column.id) : column.defaultHidden !== true);

  const arranged: Array<DataTableColumn<TRow>> = [];
  for (const column of lead) {
    if (shown(column)) {
      arranged.push(column);
    }
  }

  if (identityColumn !== undefined) {
    arranged.push(identityColumn);
  }

  for (const column of order === undefined || order.length === 0
    ? columns
    : inOrder(columns, order)) {
    if (column !== identityColumn && column !== commands && !lead.has(column) && shown(column)) {
      arranged.push(column);
    }
  }

  if (commands !== undefined) {
    arranged.push(commands);
  }

  return arranged;
}

/**
 * The columns a table draws, in order, from the columns it declares and the person's layout: the visible list. Pure, and it reads the `order` and
 * the `hidden` list of the layout and nothing else (a width does not change what is drawn).
 *
 * - A column the person has seen (it is in `order`) is drawn unless `hidden` names it; a column they have not seen has the default its declaration gives
 *   (`defaultHidden`), so a column a plugin adds later does not undo what they chose.
 * - The columns of `order` come in that order. A column that is not in it joins after the column declared before it.
 * - The identity column (the first with `fit: 'id'`) is first and never hidden, and what is declared before it stays before it; a `required` column
 *   is never hidden; the trailing commands column is last and never hidden.
 *
 * The result holds the caller's own column objects. It is `previous` when it has the same columns in the same order, and the declared list itself
 * when that is what it holds, so what is built from the list (the rows that draw it) is not built again for a layout that makes the same choice.
 */
export function resolveColumns<TRow>(
  columns: ReadonlyArray<DataTableColumn<TRow>>,
  layout: DataTableLayout | undefined,
  previous?: ReadonlyArray<DataTableColumn<TRow>>,
): ReadonlyArray<DataTableColumn<TRow>> {
  const next = arrange(columns, layout?.order, layout?.hidden);
  if (previous !== undefined && sameMembers(previous, next)) {
    return previous;
  }

  return sameMembers(columns, next) ? columns : next;
}
