import {
  fieldColumn,
  type DataTableColumn,
  type DataTableLayout,
  type FieldColumnValue,
} from '@omniviewdev/kit';
import { useCallback, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { ListFilterCatalog, ListFilterField } from '@omniviewdev/runtime/ui/pages/v1';
import { MAX_ID } from './columnLayout';
import { allowedKeyMode } from './FilterListToolbar';
import { compareText } from '../shell/core/values';

// The columns a list's keyed fields offer (a `ListFilterField` of kind `keyed`: the keys a row holds, a reader for the value of one key, and the owner's policy for a
// key). One column for each key the person chooses, named `<field>:<key>` in their layout and drawn from the field's own reader: the owner has said which keys exist
// (`keys`), which of them may be shown and how (`keyMode`) and what a row holds for one (`read`), and the host adds nothing to that.
//
// The cost of a column is the cost of the table's own (one `read` of a row for its text, its sort key and its cell together: `fieldColumn`), and the cost of FINDING the
// keys is a pass over the rows that only the Columns chooser asks for, when it opens (`available`). A column the person already has is built from its id in their
// layout, with no pass over any rows, and the same column object is handed to the table for as long as it is the same key of the same field (T-17, T-32).

type KeyedField<TRow> = Extract<ListFilterField<TRow>, { readonly kind: 'keyed' }>;
type KeyMode = 'presence' | 'values';

/** The most keys of one field the chooser is offered: a person chooses among them, and a field that holds more (a key for each row) is cut here and says so (`more`). */
export const MAX_OFFERED_KEYS = 500;

/** The id of the column of one key of a field, as the person's layout names it. */
export function fieldColumnId(field: string, key: string): string {
  return `${field}:${key}`;
}

/** One key a column could be made for, in the words the chooser draws it by. */
export type OfferedFieldColumn = {
  /** The id the column has in the layout: `<field>:<key>`. */
  readonly id: string;
  /** The id of the field the key belongs to. */
  readonly field: string;
  readonly key: string;
  /** The words of the field the key belongs to: the group the chooser files the key under. */
  readonly group: string;
  /** The owner allows the key as present only: the column draws a mark, never the value. */
  readonly presence: boolean;
};

/** What the rows could offer as columns. */
export type AvailableFieldColumns = {
  /** The keys, field by field in the order the catalog declares them and in natural order within a field. */
  readonly columns: readonly OfferedFieldColumn[];
  /** Some row could not tell which keys it holds (it was read in part, or its reader failed): a key may be missing from the list. */
  readonly partial: boolean;
  /** A field holds more keys than the chooser is offered (`MAX_OFFERED_KEYS`): the list is cut. */
  readonly more: boolean;
};

const NOTHING: AvailableFieldColumns = Object.freeze({
  columns: Object.freeze([]),
  partial: false,
  more: false,
});
const EMPTY: readonly never[] = Object.freeze([]);
const NOT_TAKEN: ReadonlySet<string> = new Set();

/** What a keyed field says of the keys of one row: its names, and whether they are all of them; `null` when the row cannot say. */
type Projection = { readonly names: Iterable<string>; readonly complete: boolean } | null;

const isKeyed = <TRow>(field: ListFilterField<TRow>): field is KeyedField<TRow> =>
  field.kind === 'keyed';

/** A field's reader is the plugin's code: one that throws, or answers what is not a value, is said once for the field, and its rows read as not known. */
const said = new WeakSet();

function report(field: WeakKey, label: string, reason: unknown): void {
  if (!said.has(field)) {
    said.add(field);
    console.error(
      `[page] ${label}: its reader failed, so the value of its columns is not available`,
      reason,
    );
  }
}

/** What a field reads for one key of a row: a value, `true` for presence, `undefined` for absent, `null` for not known (which is what a reader that fails is). */
function readKey<TRow>(
  field: KeyedField<TRow>,
  row: TRow,
  key: string,
): string | true | null | undefined {
  let value: unknown;
  try {
    value = field.read(row, key);
  } catch (error) {
    report(field, field.label, error);
    return null;
  }

  if (value === undefined || value === null || value === true || typeof value === 'string') {
    return value;
  }

  report(
    field,
    field.label,
    new TypeError(
      'A keyed field answered a value that is neither text, presence, absence nor unknown',
    ),
  );
  return null;
}

/** The column of one key of a field. A key allowed as present only is drawn as a mark and never as its value, whatever the field reads. */
function build<TRow>(field: KeyedField<TRow>, key: string, mode: KeyMode): DataTableColumn<TRow> {
  const read = (row: TRow & WeakKey): FieldColumnValue => {
    const value = readKey(field, row, key);
    return mode === 'presence' && typeof value === 'string' ? true : value;
  };

  return fieldColumn<TRow & WeakKey>({
    id: fieldColumnId(field.id, key),
    header: key,
    read,
    defaultHidden: true,
  }) as DataTableColumn<TRow>;
}

// One column for each key of each field, made when first asked for and never again: the table is handed the same object for as long as the field is the owner's same
// declaration, so a list that is built again from the same ids (a width changed, a column was added beside it) keeps what the table remembers for each column
// (its sort definition, what the fit measured, what each row read). A key the owner does not allow is remembered as none.
const built = new WeakMap<WeakKey, Map<string, DataTableColumn<never> | null>>();

function columnFor<TRow>(field: KeyedField<TRow>, key: string): DataTableColumn<TRow> | undefined {
  let byKey = built.get(field);
  if (byKey === undefined) {
    byKey = new Map();
    built.set(field, byKey);
  }

  let column = byKey.get(key);
  if (column === undefined) {
    const mode = allowedKeyMode(field, key);
    column = mode === undefined ? null : build(field, key, mode);
    byKey.set(key, column);
  }

  return column === null ? undefined : (column as DataTableColumn<TRow>);
}

/** The field a column id belongs to, and its key: the field with the LONGEST id that starts it, so that a field id may extend another's and a key may hold a colon. */
function ownerOf<TRow>(
  fields: ReadonlyArray<KeyedField<TRow>>,
  id: string,
): { readonly field: KeyedField<TRow>; readonly key: string } | undefined {
  for (const field of fields) {
    const end = field.id.length;
    if (id.length > end + 1 && id.charCodeAt(end) === 58 && id.startsWith(field.id)) {
      return { field, key: id.slice(end + 1) };
    }
  }

  return undefined;
}

/**
 * The field columns the person's layout names, in the order it names them: for each id of `order` that is not one of the page's own columns and is the column of a key
 * a keyed field allows, the column for that key. Built from the ids alone: no key is listed and no row is read. An id that names nothing (a key the owner now hides, a field
 * the page no longer declares) is not a column here; the layout keeps it.
 */
export function namedFieldColumns<TRow>(
  declared: ReadonlyArray<DataTableColumn<TRow>>,
  catalog: ListFilterCatalog<TRow> | undefined,
  order: readonly string[] | undefined,
): ReadonlyArray<DataTableColumn<TRow>> {
  if (catalog === undefined || order === undefined || order.length === 0) {
    return EMPTY;
  }

  const fields = catalog.fields.filter(isKeyed).sort((a, b) => b.id.length - a.id.length);
  if (fields.length === 0) {
    return EMPTY;
  }

  const taken = new Set(declared.map((column) => column.id));
  const named: Array<DataTableColumn<TRow>> = [];
  for (const id of order) {
    if (taken.has(id)) {
      continue;
    }

    taken.add(id);
    const owner = ownerOf(fields, id);
    const column = owner === undefined ? undefined : columnFor(owner.field, owner.key);
    if (column !== undefined) {
      named.push(column);
    }
  }

  return named;
}

/** Natural order, so that `zone-2` comes before `zone-10`, with the code units to settle what the collator calls equal. */
const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });
const naturally = (a: string, b: string) => collator.compare(a, b) || compareText(a, b);

/**
 * The columns the rows could offer: the keys they hold in each keyed field, minus the keys the owner hides, the columns `taken` (the ones the table has) and the keys too long
 * for a layout to keep a choice of (`MAX_ID`: it would drop the column). A pass over the names of every row's keys and nothing else: no value is read. It runs when the Columns
 * chooser opens and never for a render. A row whose keys are not known, or not all known, makes the answer `partial`, and a field with more keys than `MAX_OFFERED_KEYS` is
 * cut there (`more`), its list of keys closed.
 */
export function availableFieldColumns<TRow>(
  catalog: ListFilterCatalog<TRow> | undefined,
  rows: readonly TRow[],
  taken: ReadonlySet<string> = NOT_TAKEN,
): AvailableFieldColumns {
  const fields = catalog === undefined ? EMPTY : catalog.fields.filter(isKeyed);
  if (fields.length === 0) {
    return NOTHING;
  }

  const columns: OfferedFieldColumn[] = [];
  let partial = false;
  let more = false;
  for (const field of fields) {
    // The mode of each name the rows hold, asked of the owner once for each name and not once for each row.
    const modes = new Map<string, KeyMode | undefined>();
    let offered = 0;
    let capped = false;
    for (const row of rows) {
      let projection: Projection;
      try {
        projection = field.keys(row);
      } catch (error) {
        report(field, field.label, error);
        partial = true;
        continue;
      }

      if (projection === null || typeof projection !== 'object') {
        partial = true;
        continue;
      }

      partial ||= !projection.complete;
      try {
        for (const name of projection.names) {
          if (typeof name !== 'string' || name === '' || modes.has(name)) {
            continue;
          }

          // A key the table has, and one whose id is longer than a layout keeps (the person's choice of it would be dropped), are not offered.
          const id = fieldColumnId(field.id, name);
          const mode =
            id.length > MAX_ID || taken.has(id) ? undefined : allowedKeyMode(field, name);
          modes.set(name, mode);
          if (mode !== undefined) {
            offered += 1;
            if (offered === MAX_OFFERED_KEYS) {
              capped = true;
              // Leaving the loop closes the owner's list of names.
              break;
            }
          }
        }
      } catch (error) {
        report(field, field.label, error);
        partial = true;
      }

      if (capped) {
        break;
      }
    }

    more ||= capped;
    const keys = [...modes]
      .flatMap(([key, mode]) => (mode === undefined ? [] : [key]))
      .sort(naturally);
    for (const key of keys) {
      columns.push({
        id: fieldColumnId(field.id, key),
        field: field.id,
        key,
        group: field.label,
        presence: modes.get(key) === 'presence',
      });
    }
  }

  return { columns, partial, more };
}

function sameMembers<TRow>(
  a: ReadonlyArray<DataTableColumn<TRow>>,
  b: ReadonlyArray<DataTableColumn<TRow>>,
): boolean {
  return a.length === b.length && a.every((column, index) => column === b[index]);
}

/**
 * The columns a table declares with more named after its own, the page's commands column (the last declared, fixed, with no word to show and nothing to sort by: the table's own rule for the buttons that end a row) still the last.
 * That is `declared` itself when none is named.
 */
export function beforeCommands<TRow>(
  declared: ReadonlyArray<DataTableColumn<TRow>>,
  named: ReadonlyArray<DataTableColumn<TRow>>,
): ReadonlyArray<DataTableColumn<TRow>> {
  if (named.length === 0) {
    return declared;
  }

  const tail = declared.at(-1);
  const end =
    tail?.fit === 'fixed' && tail.hideHeader === true && tail.sortKey === undefined
      ? declared.length - 1
      : declared.length;
  return [...declared.slice(0, end), ...named, ...declared.slice(end)];
}

/**
 * The page's own columns, the field columns the layout names after them and its commands column last ([`beforeCommands`]). `previous` when it holds the same columns, so that what is built from the list (every row in view)
 * is not built again for a layout that makes the same choice.
 */
function declare<TRow>(
  declared: ReadonlyArray<DataTableColumn<TRow>>,
  named: ReadonlyArray<DataTableColumn<TRow>>,
  previous: ReadonlyArray<DataTableColumn<TRow>> | undefined,
): ReadonlyArray<DataTableColumn<TRow>> {
  const next = beforeCommands(declared, named);
  return previous !== undefined && sameMembers(previous, next) ? previous : next;
}

export type FieldColumns<TRow> = {
  /** The columns the table declares: the page's own and the field columns the layout names. */
  readonly columns: ReadonlyArray<DataTableColumn<TRow>>;
  /**
   * The keys the rows hold that have no column yet, for the Columns chooser to offer: a pass over the rows as they are when it is called. It is one function for the life of the
   * page and reads no row until it is called, so a row patch never costs it.
   */
  readonly available: () => AvailableFieldColumns;
};

/**
 * The columns of a list with keyed fields, from the person's layout: the page's own columns and the field columns the layout names, and the function that lists the keys the rows
 * could offer. A page without a keyed field draws the columns it declares. The list is the same array while the choice of columns is the same, whatever else the layout or the rows do.
 */
export function useFieldColumns<TRow>(
  declared: ReadonlyArray<DataTableColumn<TRow>>,
  catalog: ListFilterCatalog<TRow> | undefined,
  layout: DataTableLayout | undefined,
  rows: readonly TRow[],
): FieldColumns<TRow> {
  const order = layout?.order;
  const [kept, setKept] = useState(() =>
    declare(declared, namedFieldColumns(declared, catalog, order), undefined),
  );
  const columns = useMemo(
    () => declare(declared, namedFieldColumns(declared, catalog, order), kept),
    [declared, catalog, order, kept],
  );
  // A new choice replaces what is kept in this render (React's way to derive state from the last render), so that the table never draws a list the layout no longer holds.
  if (columns !== kept) {
    setKept(columns);
  }

  // The chooser's function reads the rows and columns the page has when it is called, through refs the page writes after each commit: it is the same function for the page's life.
  const liveRows = useRef(rows);
  const liveColumns = useRef(columns);
  useLayoutEffect(() => {
    liveRows.current = rows;
    liveColumns.current = columns;
  });
  const available = useCallback(
    () =>
      availableFieldColumns(
        catalog,
        liveRows.current,
        new Set(liveColumns.current.map((column) => column.id)),
      ),
    [catalog],
  );
  return { columns, available };
}
