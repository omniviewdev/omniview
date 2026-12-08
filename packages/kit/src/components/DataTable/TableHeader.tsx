import type { MouseEvent } from 'react';
import { Icon } from '../Icon';
import styles from './DataTable.module.css';
import type { Pins } from './Row';
import type { DataTableColumn, DataTableSelection, DataTableSort } from './types';

type HeaderProps<TRow> = {
  readonly columns: ReadonlyArray<DataTableColumn<TRow>>;
  readonly selection: DataTableSelection<TRow> | undefined;
  /** Why the selection cannot be used, when it cannot: the checkbox of the header says so and does nothing. */
  readonly reason: string | undefined;
  /** The id of the element that holds the reason, for `aria-describedby`. */
  readonly reasonId: string;
  readonly sort: DataTableSort | undefined;
  /** Present only when the table can change its sort: a header then holds a button. */
  readonly onSort: ((column: string) => void) | undefined;
  readonly pins: Pins;
};

type AllProps = {
  readonly state: boolean | 'mixed';
  readonly label: string;
  readonly onToggle: () => void;
  readonly reason: string | undefined;
  readonly reasonId: string;
};

// A controlled checkbox needs a change handler, and one that is unavailable has nothing to do with the press.
const noop = () => undefined;

// A press on an unavailable checkbox is cancelled, so that the browser puts back both what it flipped: its checked state and the dash of a mixed one, which React does not hold.
const cancel = (event: MouseEvent<HTMLInputElement>) => {
  event.preventDefault();
};

// The mixed state of a checkbox is a property of the element, not an attribute.
function setMixed(element: HTMLInputElement | null, state: boolean | 'mixed') {
  if (element !== null) {
    element.indeterminate = state === 'mixed';
  }
}

function SelectAll({ state, label, onToggle, reason, reasonId }: AllProps) {
  return (
    <input
      ref={(element) => {
        setMixed(element, state);
      }}
      type="checkbox"
      className={styles.check}
      checked={state === true}
      onChange={reason === undefined ? onToggle : noop}
      onClick={reason === undefined ? undefined : cancel}
      aria-label={label}
      aria-disabled={reason === undefined ? undefined : 'true'}
      aria-describedby={reason === undefined ? undefined : reasonId}
      data-ov-tip={reason}
    />
  );
}

/**
 * The header row, sticky to the top of the region: one cell a column, a native button in each sortable one, the sort state in `aria-sort`.
 * A column that has `hideHeader` and cannot be sorted names itself in a visually hidden word: no ink, and the name stays for assistive technology.
 */
export function TableHeader<TRow>({ columns, selection, reason, reasonId, sort, onSort, pins }: HeaderProps<TRow>) {
  const shift = selection === undefined ? 0 : 1;
  return (
    <thead>
      <tr aria-rowindex={1}>
        {selection === undefined ? null : (
          <th
            scope="col"
            className={styles.head}
            data-ov-kind="select"
            data-ov-pin={pins.pinned[0] ? 0 : undefined}
            data-ov-edge={pins.edge === 0 ? '' : undefined}
            aria-label={selection.all === undefined ? 'Selection' : undefined}
          >
            {selection.all === undefined ? null : <SelectAll state={selection.all.state} label={selection.all.label} onToggle={selection.all.onToggle} reason={reason} reasonId={reasonId} />}
          </th>
        )}
        {columns.map((column, position) => {
          const slot = position + shift;
          const sortable = onSort !== undefined && column.sortKey !== undefined;
          const direction = sort?.column === column.id ? sort.direction : undefined;
          return (
            <th
              key={column.id}
              scope="col"
              className={styles.head}
              data-ov-align={column.align === 'end' ? 'end' : undefined}
              data-ov-sortable={sortable ? '' : undefined}
              data-ov-pin={slot === pins.end ? 'end' : pins.pinned[slot] ? slot : undefined}
              data-ov-edge={pins.edge === slot ? '' : undefined}
              aria-sort={sortable ? (direction ?? 'none') : undefined}
            >
              {sortable ? (
                <button
                  type="button"
                  className={styles.sort}
                  onClick={() => {
                    onSort(column.id);
                  }}
                >
                  {column.header}
                  {direction === undefined ? null : <Icon name={direction === 'ascending' ? 'arrow-up' : 'arrow-down'} size={12} />}
                </button>
              ) : column.hideHeader === true ? (
                <span className={styles.hidden} data-ov-hidden="">
                  {column.header}
                </span>
              ) : (
                column.header
              )}
            </th>
          );
        })}
      </tr>
    </thead>
  );
}
