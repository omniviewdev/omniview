import type { DataTableColumn, DataTableFit, DataTableLayout } from '../DataTable';
import type { IconName } from '../Icon';

/**
 * A column as the chooser sees it. A `DataTableColumn` is one: pass the table's own columns. The chooser reads `fit`, `hideHeader` and `sortKey` only to tell, as the table does, the identity column (the first with
 * `fit: 'id'`) and the trailing commands column (the last, when it is `fixed`, has no word to show and cannot be sorted) from the rest; the table keeps the first at the start and the second at the end whatever the layout says.
 */
export type ColumnChooserColumn = {
  readonly id: string;
  /** What the row says, and its accessible name: the column's header. */
  readonly header: string;
  /** A glyph beside the name, for a list of things that are known by one. */
  readonly icon?: IconName | undefined;
  /** The person cannot hide it: its row has no switch. The identity column is required without saying so. */
  readonly required?: boolean | undefined;
  /** Not drawn until the person shows it, as the table reads it (`DataTableColumn.defaultHidden`). */
  readonly defaultHidden?: true | undefined;
  readonly fit?: DataTableFit | undefined;
  readonly hideHeader?: boolean | undefined;
  readonly sortKey?: ((row: never) => unknown) | undefined;
  /**
   * What kind of column it is, in the caller's words ("Fields"): the chooser lists the columns with the same group under one heading, the ungrouped ones first and then each group in the order the columns declare them,
   * and a column moves among those of its group. The kit names no group. Absent for all: one list, no heading.
   */
  readonly group?: string | undefined;
  /** Whose the columns of its group are (`DataTableColumn.mark`): drawn once, before the group's heading. */
  readonly mark?: DataTableColumn<never>['mark'];
};

/**
 * What a row of the chooser is to the table: `lead` is declared before the identity column and stays before it; `identity` is first and never hidden; `movable` is the rest, in the person's order; `missing` is a column the person has seen whose
 * id the table does not declare now (it is not offered any more): the layout keeps it, and it comes back where it was when the table declares it again.
 */
export type ChoiceKind = 'lead' | 'identity' | 'movable' | 'missing';

export type Choice = {
  readonly id: string;
  /** The column's header; the id for a column that is missing. */
  readonly name: string;
  readonly icon?: IconName | undefined;
  readonly mark?: ColumnChooserColumn['mark'];
  readonly group: string | undefined;
  readonly kind: ChoiceKind;
  /** No switch: the person cannot hide it. */
  readonly required: boolean;
  /** The table draws it now. */
  readonly shown: boolean;
};

/** The chooser's reading of a layout: the rows in the order the table keeps them, and the whole choice as a layout would write it. */
export type Choices = {
  /** Lead, identity, the movable columns, then the missing ones. The trailing commands column is not a row: nobody can move or hide it. */
  readonly rows: readonly Choice[];
  /** The ids the person has seen, in order, the ones the table does not declare in the places they held: what `order` is once the person changes anything. */
  readonly order: readonly string[];
  /** The ids of `order` that are not drawn now: what `hidden` is once the person changes anything. */
  readonly hidden: readonly string[];
  /** The groups the columns name, in the order the columns declare them. */
  readonly groups: readonly string[];
};

/** The last column declared, when it is the row's commands: the one the table keeps at the end edge. The table's own rule (`resolveColumns`). */
function isCommands(column: ColumnChooserColumn): boolean {
  return column.fit === 'fixed' && column.hideHeader === true && column.sortKey === undefined;
}

/** The columns the table declares with the ones the caller offers, and the ids of the offered ones the table does not declare. */
export type Offering = {
  readonly columns: readonly ColumnChooserColumn[];
  readonly extra: ReadonlySet<string>;
};

const NO_IDS: ReadonlySet<string> = new Set();

/**
 * The columns the table declares and the ones the caller offers that it does not declare (yet): the offered ones stand where the table would put a column it has not seen, before the trailing commands column, and are not drawn
 * until the person shows them (a column that is not on the table has no default but hidden). An offered column the table declares already, or that is offered twice, is the table's own.
 */
export function withOffered(
  columns: readonly ColumnChooserColumn[],
  offered: readonly ColumnChooserColumn[] | undefined,
): Offering {
  if (offered === undefined || offered.length === 0) {
    return { columns, extra: NO_IDS };
  }

  const taken = new Set(columns.map((column) => column.id));
  const extra: ColumnChooserColumn[] = [];
  for (const column of offered) {
    if (!taken.has(column.id)) {
      taken.add(column.id);
      extra.push({ ...column, defaultHidden: true });
    }
  }

  if (extra.length === 0) {
    return { columns, extra: NO_IDS };
  }

  const tail = columns.at(-1);
  const end = tail !== undefined && isCommands(tail) ? columns.length - 1 : columns.length;
  return {
    columns: [...columns.slice(0, end), ...extra, ...columns.slice(end)],
    extra: new Set(extra.map((column) => column.id)),
  };
}

/**
 * The layout a change says, without the offered columns the person has not chosen: the whole choice names every column, and a list that offers hundreds of keys must not write every one of them as hidden. An offered column is
 * kept when the layout named it before or when it is shown now. Nothing when what is left says what `layout` says already (a column that is not drawn was moved among others that are not).
 */
export function chosenOnly(
  next: DataTableLayout,
  extra: ReadonlySet<string>,
  layout: DataTableLayout | undefined,
): DataTableLayout | undefined {
  if (extra.size === 0) {
    return next;
  }

  const seen = new Set(layout?.order);
  const unchosen = new Set(next.hidden?.filter((id) => extra.has(id) && !seen.has(id)));
  const order = next.order?.filter((id) => !unchosen.has(id));
  const hidden = next.hidden?.filter((id) => !unchosen.has(id));
  if (
    order !== undefined &&
    layout?.order !== undefined &&
    sameIds(layout.order, order) &&
    sameIds(layout.hidden ?? [], hidden ?? [])
  ) {
    return undefined;
  }

  return {
    ...next,
    ...(order === undefined ? {} : { order }),
    ...(hidden === undefined ? {} : { hidden }),
  };
}

function sameIds(a: readonly string[], b: readonly string[]): boolean {
  return a.length === b.length && a.every((id, index) => id === b[index]);
}

/** Every id of the person's `order` once, then each declared column it does not name after the column declared before it: the table's own placement of a column the person has not seen (`resolveColumns`). */
function sealed(
  columns: readonly ColumnChooserColumn[],
  order: readonly string[] | undefined,
): string[] {
  const list = [...new Set(order)];
  if (list.length === 0) {
    return columns.map((column) => column.id);
  }

  const placed = new Set(list);
  for (const [index, column] of columns.entries()) {
    if (!placed.has(column.id)) {
      const before = columns[index - 1];
      list.splice(before === undefined ? 0 : list.indexOf(before.id) + 1, 0, column.id);
      placed.add(column.id);
    }
  }

  return list;
}

/**
 * Reads a layout the way the table does, and gives the rows of the chooser: which column is drawn (a column the person has seen is drawn unless `hidden` names it, one they have not has the default its declaration gives, and a
 * required, identity or commands column is always drawn), in which order, and what the whole choice is as a layout writes it. A column the person has not seen takes its place in `order` as it would in the table, so the first
 * change a person makes writes every id: the columns that are default-hidden stay hidden and a column a plugin adds later is not mistaken for one they chose.
 */
export function readChoices(
  columns: readonly ColumnChooserColumn[],
  layout: DataTableLayout | undefined,
): Choices {
  const seen = new Set(layout?.order);
  const hiding = new Set(layout?.hidden);
  const identityAt = columns.findIndex((column) => column.fit === 'id');
  const identity = columns[identityAt];
  const tail = columns.at(-1);
  const commands = tail !== undefined && isCommands(tail) ? tail : undefined;
  const lead = identityAt > 0 ? columns.slice(0, identityAt) : [];
  const byId = new Map(columns.map((column) => [column.id, column]));
  const front = new Set(
    [...lead, ...(identity === undefined ? [] : [identity])].map((column) => column.id),
  );
  const shown = (column: ColumnChooserColumn) =>
    column.required === true ||
    column === identity ||
    column === commands ||
    (seen.has(column.id) ? !hiding.has(column.id) : column.defaultHidden !== true);

  // Without the commands column, which is always last and never listed: its id may be in the person's `order`, and it is not a row.
  const kept = sealed(columns, layout?.order).filter((id) => id !== commands?.id);
  const movable = kept.filter((id) => !front.has(id) && byId.has(id));
  const missing = kept.filter((id) => !byId.has(id));
  const rows: Choice[] = [];
  for (const column of [
    ...lead,
    ...(identity === undefined ? [] : [identity]),
    ...movable.map((id) => byId.get(id)),
  ]) {
    if (column !== undefined) {
      const kind = column === identity ? 'identity' : lead.includes(column) ? 'lead' : 'movable';
      rows.push({
        id: column.id,
        name: column.header,
        ...(column.icon === undefined ? {} : { icon: column.icon }),
        ...(column.mark === undefined ? {} : { mark: column.mark }),
        group: column.group,
        kind,
        required: column.required === true || column === identity,
        shown: shown(column),
      });
    }
  }

  for (const id of missing) {
    rows.push({
      id,
      name: id,
      group: undefined,
      kind: 'missing',
      required: false,
      shown: !hiding.has(id),
    });
  }

  // The order a layout writes: what stays in front, then the rest where the person's list has it, the missing ones among them.
  const order = [...front, ...kept.filter((id) => !front.has(id))];
  const drawn = new Set(rows.filter((row) => row.shown).map((row) => row.id));
  const groups = [
    ...new Set(columns.flatMap((column) => (column.group === undefined ? [] : [column.group]))),
  ];
  return { rows, order, hidden: order.filter((id) => !drawn.has(id)), groups };
}

/** The layout with a new `order` and `hidden`: everything else it holds (the widths) stays, and a list that says what the layout's already says is that list, so nothing that compares it sees a change. */
function written(
  layout: DataTableLayout | undefined,
  order: readonly string[],
  hidden: readonly string[],
): DataTableLayout {
  return {
    ...layout,
    order: layout?.order !== undefined && sameIds(layout.order, order) ? layout.order : order,
    hidden: layout?.hidden !== undefined && sameIds(layout.hidden, hidden) ? layout.hidden : hidden,
  };
}

/**
 * The layout after the person sizes columns: the `widths`, with the whole choice of what is drawn and in which order written beside them, as a toggle or a move writes it. A width is never a place. A layout that names a column
 * only by its width tells the owner that column is the first the person has seen, and the table draws the columns a layout names before the ones it does not: sizing two columns would move both.
 */
export function sized(
  choices: Choices,
  layout: DataTableLayout | undefined,
  widths: Readonly<Record<string, number>>,
): DataTableLayout {
  return { ...written(layout, choices.order, choices.hidden), widths };
}

/**
 * The layout after the person shows a column that is hidden, or hides one that is shown; nothing for a column that has no switch, one that is not in the list, and one that is missing and hidden (it cannot be shown: it is not
 * offered). The whole choice is written, so that what the person has not seen yet keeps its default.
 */
export function toggled(
  choices: Choices,
  layout: DataTableLayout | undefined,
  id: string,
): DataTableLayout | undefined {
  const row = choices.rows.find((one) => one.id === id);
  if (row === undefined || row.required || (row.kind === 'missing' && !row.shown)) {
    return undefined;
  }

  const hidden = new Set(choices.hidden);
  if (row.shown) {
    hidden.add(id);
  } else {
    hidden.delete(id);
  }

  return written(
    layout,
    choices.order,
    choices.order.filter((one) => hidden.has(one)),
  );
}

/** Where a column goes: before another column, or after one (what `onMove` of a sortable list says of a drop at the end of what it holds). */
export type Place = { readonly before: string } | { readonly after: string };

/**
 * The layout after the person moves a column to `place`; nothing when the column cannot move (the identity, what is declared before it, a column that is missing), when the place is not in the list, when it would put the column in front
 * of the identity or between it and what is declared before it (the table keeps those in front, so no column passes them), and when the column is already where it goes among the columns the table declares (a move past an id
 * that is not offered changes what the table draws in no way, so it writes nothing). The trailing commands column is not in the list, so it is never a place.
 */
export function moved(
  choices: Choices,
  layout: DataTableLayout | undefined,
  id: string,
  place: Place,
): DataTableLayout | undefined {
  if (choices.rows.find((one) => one.id === id)?.kind !== 'movable') {
    return undefined;
  }

  const list = choices.order.filter((one) => one !== id);
  const anchor = 'before' in place ? place.before : place.after;
  const at = list.indexOf(anchor);
  if (at < 0 || anchor === id) {
    return undefined;
  }

  list.splice('before' in place ? at : at + 1, 0, id);
  const front = choices.rows.filter((one) => one.kind === 'lead' || one.kind === 'identity').length;
  const offered = new Set(
    choices.rows.filter((one) => one.kind !== 'missing').map((one) => one.id),
  );
  const stays = sameIds(
    list.filter((one) => offered.has(one)),
    choices.order.filter((one) => offered.has(one)),
  );
  return sameIds(list.slice(0, front), choices.order.slice(0, front)) && !stays
    ? written(layout, list, choices.hidden)
    : undefined;
}

/**
 * Whether the layout holds a choice of what is drawn or in which order: there is something to reset. A width is not one, and neither is the declared choice written out in full, which is what a width writes with itself (`sized`):
 * the layout is read as the table reads it and compared with what the declarations say.
 */
export function canReset(
  columns: readonly ColumnChooserColumn[],
  layout: DataTableLayout | undefined,
): boolean {
  const chosen = readChoices(columns, layout);
  const declared = readChoices(columns, undefined);
  return !sameIds(chosen.order, declared.order) || !sameIds(chosen.hidden, declared.hidden);
}

/**
 * The layout with no choice of what is drawn or in which order, and the widths the person set kept (resetting the widths is not resetting the columns, as in the mock). The widths are kept with the declared order and the
 * columns that are hidden by default written beside them, as a width is (`sized`): a width alone would make the owner file its column as the first the person has seen, and draw it when the column is hidden by default.
 * With no width to keep the layout says nothing.
 */
export function reset(
  columns: readonly ColumnChooserColumn[],
  layout: DataTableLayout | undefined,
): DataTableLayout {
  const widths = layout?.widths;
  // The row buttons are not columns: a reset of the columns leaves them.
  const kept = layout?.rowButtons === undefined ? {} : { rowButtons: layout.rowButtons };
  if (widths === undefined || Object.keys(widths).length === 0) {
    return kept;
  }

  const declared = readChoices(columns, undefined);
  return { ...kept, order: declared.order, hidden: declared.hidden, widths };
}

/** Whether the layout holds a width: there is one to reset. */
export function hasWidths(layout: DataTableLayout | undefined): boolean {
  return Object.keys(layout?.widths ?? {}).length > 0;
}

/** The layout with no width of the person's, so that the table sizes every column again; what is drawn and in which order stays. */
export function resetWidths(layout: DataTableLayout | undefined): DataTableLayout {
  const next = { ...layout };
  delete next.widths;
  return next;
}
