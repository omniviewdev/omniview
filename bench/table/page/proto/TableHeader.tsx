// FORK of packages/kit/src/components/DataTable/TableHeader.tsx at 9b0c1155b, for the resize prototypes of bench/table. What differs:
//   - a header cell carries its column's id (`data-ov-column`), for the runner, and
//   - a resizable table puts a handle at the end edge of every column's header cell: a native button, a Tab stop (AGENTS 19), with the mock's
//     accessible name (core.js: "Resize <label> column"). Pointer, mouse and touch handlers are the strategy's (`onResize`).
// There is no keyboard resize and no fit-on-double-click: the prototypes are measured by a pointer drag, and the rest is the same for every strategy.
import type { MouseEvent, PointerEvent, TouchEvent } from 'react';
import { Icon } from '@omniviewdev/kit';
import styles from './DataTable.module.css';
import type { Pins } from './Row';
import type { DataTableColumn, DataTableSelection, DataTableSort, ResizeStrategy } from './types';

export type ResizeStart = (
  id: string,
  event: PointerEvent<HTMLElement> | MouseEvent<HTMLElement> | TouchEvent<HTMLElement>,
) => void;

type HeaderProps<TRow> = {
  readonly columns: ReadonlyArray<DataTableColumn<TRow>>;
  readonly selection: DataTableSelection<TRow> | undefined;
  readonly reason: string | undefined;
  readonly reasonId: string;
  readonly sort: DataTableSort | undefined;
  /** Present only when the table can change its sort: a header then holds a button. */
  readonly onSort: ((column: string) => void) | undefined;
  readonly pins: Pins;
  readonly resize: ResizeStrategy;
  readonly onResize: ResizeStart;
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

export function TableHeader<TRow>({
  columns,
  selection,
  reason,
  reasonId,
  sort,
  onSort,
  pins,
  resize,
  onResize,
}: HeaderProps<TRow>) {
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
            {selection.all === undefined ? null : (
              <SelectAll
                state={selection.all.state}
                label={selection.all.label}
                onToggle={selection.all.onToggle}
                reason={reason}
                reasonId={reasonId}
              />
            )}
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
              data-ov-column={column.id}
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
                  {direction === undefined ? null : (
                    <Icon name={direction === 'ascending' ? 'arrow-up' : 'arrow-down'} size={12} />
                  )}
                </button>
              ) : column.hideHeader === true ? (
                <span className={styles.hidden} data-ov-hidden="">
                  {column.header}
                </span>
              ) : (
                column.header
              )}
              {resize === 'none' ? null : resize === 'tanstack' ? (
                <button
                  type="button"
                  className={styles.resize}
                  data-ov-resize=""
                  aria-label={`Resize ${column.header} column`}
                  onMouseDown={(event) => {
                    onResize(column.id, event);
                  }}
                  onTouchStart={(event) => {
                    onResize(column.id, event);
                  }}
                />
              ) : (
                <button
                  type="button"
                  className={styles.resize}
                  data-ov-resize=""
                  aria-label={`Resize ${column.header} column`}
                  onPointerDown={(event) => {
                    onResize(column.id, event);
                  }}
                />
              )}
            </th>
          );
        })}
      </tr>
    </thead>
  );
}
