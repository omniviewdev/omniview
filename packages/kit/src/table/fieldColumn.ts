import { createElement, type ReactNode } from 'react';
import type { DataTableColumn } from '../components/DataTable/types';
import { MissingValue } from '../components/MissingValue';

/**
 * What a field's reader answers for a row: the text (`string`) or the number it holds, `true` when it is there and has nothing to show (a mark of presence), `null`
 * when it is not known (the row was read in part: the dash, with its reason), `undefined` when it is known not to be there (the dash).
 */
export type FieldColumnValue = string | number | true | null | undefined;

type FieldColumnBase = {
  /** Names the column in the sort state and in the person's layout; unique in the table. */
  readonly id: string;
  /** One noun or short noun phrase: the header, and the accessible name of the column. */
  readonly header: string;
  /** The column is not drawn until the person shows it (`DataTableColumn.defaultHidden`). */
  readonly defaultHidden?: true | undefined;
};

/** Text, in natural order (`item-2` before `item-10`), at the start of the cell. */
type TextField<TRow> = {
  readonly kind?: 'text' | undefined;
  readonly read: (row: TRow) => FieldColumnValue;
};

/** Numbers, aligned to the end and sorted as numbers. */
type NumberField<TRow> = {
  readonly kind: 'number';
  readonly read: (row: TRow) => number | null | undefined;
};

/** A flexible column is as wide as its text asks, and shares what is left (the table measures a sample of the text of its rows). */
type FlexFit = { readonly fit?: 'flex' | undefined; readonly width?: undefined };

/** A fixed column is `width` px wide, its padding included, and the table does not measure it. */
type FixedFit = { readonly fit: 'fixed'; readonly width: number };

export type FieldColumnOptions<TRow extends WeakKey> = FieldColumnBase &
  (TextField<TRow> | NumberField<TRow>) &
  (FlexFit | FixedFit);

// What the three kinds of cell that are not text draw. Each is one element, made once for the module: a cell that returns the same element as it did before
// costs React no work to compare, and no row allocates one. The mark of presence is one span (a glyph and a name, as the dash of `MissingValue` is), not an icon, which is an
// svg and a path: a row has at most 40 elements (docs/ui-next/optimisations.md MNR-T1).
const PRESENT = createElement('span', { role: 'img', 'aria-label': 'Present' }, '\u2713');
const ABSENT = createElement(MissingValue, { name: 'No value' });
const UNKNOWN = createElement(MissingValue, {
  name: 'Not available',
  reason: 'It was not read for this row',
});

/** What was answered for a row that has no value: `undefined` is kept as this, so that a row read once and found to have none is not read again. */
const NONE = Symbol('no value');
type Held = string | number | true | null | typeof NONE;

/**
 * The column of one field of a row: a flexible or fixed column of plain text (or numbers), a mark where the value is only there, and the dash where it is not
 * there or not known. `read` answers for a row (a `FieldColumnValue`); the text of the sample the table measures its width by, the key it sorts the rows by and the cell
 * it draws are all made from that one answer, and it is asked ONCE for each row object, however many questions follow (the width of the column samples the text
 * of every row, the sort reads the key of every row, and each row in view draws its cell). The caller never changes a row after giving it, as `rowsAreImmutable`
 * says: a changed row is a new object, and is read again. A cell is the text itself or one element, so a row of fields stays within the budget of a row's elements.
 *
 * The column keeps its identity as a column does: build it once, outside the component, or memoize it, and give the table the same object each time. A row is an object
 * (what the answers are remembered by).
 */
export function fieldColumn<TRow extends WeakKey>(
  options: FieldColumnOptions<TRow>,
): DataTableColumn<TRow> {
  const { id, header, defaultHidden } = options;
  const read: (row: TRow) => FieldColumnValue = options.read;
  const held = new WeakMap<TRow, Held>();

  const valueOf = (row: TRow): Held => {
    let value = held.get(row);
    if (value === undefined) {
      const answer = read(row);
      // A number that is not a number has no digits to draw and no place in an order: it is no value.
      value =
        answer === undefined || (typeof answer === 'number' && !Number.isFinite(answer))
          ? NONE
          : answer;
      held.set(row, value);
    }

    return value;
  };

  const cell = (row: TRow): ReactNode => {
    const value = valueOf(row);
    if (typeof value === 'string') {
      return value;
    }

    if (typeof value === 'number') {
      return String(value);
    }

    if (value === true) {
      return PRESENT;
    }

    return value === null ? UNKNOWN : ABSENT;
  };

  const numbers = options.kind === 'number';
  // A value that is not there has no key (`undefined`), and the table puts such a row last in either direction. A mark has an empty one, so the rows that have the
  // field come before the ones that have not.
  const sortKey = numbers
    ? (row: TRow): number | undefined => {
        const value = valueOf(row);
        return typeof value === 'number' ? value : undefined;
      }
    : (row: TRow): string | number | undefined => {
        const value = valueOf(row);
        return typeof value === 'string' || typeof value === 'number'
          ? value
          : value === true
            ? ''
            : undefined;
      };

  const fixed = options.fit === 'fixed';
  return {
    id,
    header,
    fit: fixed ? 'fixed' : 'flex',
    width: options.width,
    defaultHidden,
    align: numbers ? 'end' : undefined,
    sortKey,
    sortKind: numbers ? 'number' : undefined,
    // The text of a fixed column is never measured: its width is declared.
    text: fixed
      ? undefined
      : (row: TRow): string => {
          const value = valueOf(row);
          return typeof value === 'string' ? value : typeof value === 'number' ? String(value) : '';
        },
    cell,
  };
}
