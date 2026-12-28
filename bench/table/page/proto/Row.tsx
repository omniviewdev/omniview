// FORK of packages/kit/src/components/DataTable/Row.tsx at 9b0c1155b (without `menu`, `selectReason` stays), for the resize prototypes of bench/table.
// Nothing differs but what is cut: the row menu the bench never gives the table.
import { memo } from 'react';
import styles from './DataTable.module.css';
import type { DataTableColumn } from './types';

/** Which columns stick to the start edge, and which to the end. One object for the table: a row is asked to render again only when the pins change. */
export type Pins = {
  /** Per column slot, the selection column first when there is one. */
  readonly pinned: readonly boolean[];
  /** The slot of the last pinned column, which draws the edge line while the region is scrolled sideways; -1 when nothing is pinned. */
  readonly edge: number;
  /** The slot of the column that sticks to the end edge (the row's commands), or -1. */
  readonly end: number;
};

type RowProps<TRow> = {
  readonly row: TRow;
  /** The position among the sorted rows, from 0. */
  readonly index: number;
  /** Whether the row is selected; undefined when the table has no selection column. */
  readonly selected: boolean | undefined;
  /** The accessible name of the row's checkbox. */
  readonly selectLabel: string;
  readonly selectReason: string | undefined;
  readonly selectReasonId: string;
  readonly columns: ReadonlyArray<DataTableColumn<TRow>>;
  readonly pins: Pins;
};

const noop = () => undefined;

function RowImpl<TRow>({
  row,
  index,
  selected,
  selectLabel,
  selectReason,
  selectReasonId,
  columns,
  pins,
}: RowProps<TRow>) {
  const shift = selected === undefined ? 0 : 1;
  return (
    <tr
      className={styles.row}
      aria-rowindex={index + 2}
      data-ov-index={index}
      data-ov-selected={selected === true ? 'true' : undefined}
    >
      {selected === undefined ? null : (
        <td
          className={styles.cell}
          data-ov-kind="select"
          data-ov-pin={pins.pinned[0] ? 0 : undefined}
          data-ov-edge={pins.edge === 0 ? '' : undefined}
        >
          <input
            type="checkbox"
            className={styles.check}
            checked={selected}
            onChange={noop}
            aria-label={selectLabel}
            aria-disabled={selectReason === undefined ? undefined : 'true'}
            aria-describedby={selectReason === undefined ? undefined : selectReasonId}
            data-ov-tip={selectReason}
            data-ov-select=""
          />
        </td>
      )}
      {columns.map((column, position) => {
        const slot = position + shift;
        return (
          <td
            key={column.id}
            className={styles.cell}
            data-ov-align={column.align === 'end' ? 'end' : undefined}
            data-ov-flexible={column.fit === 'fixed' ? undefined : ''}
            data-ov-pin={slot === pins.end ? 'end' : pins.pinned[slot] ? slot : undefined}
            data-ov-edge={pins.edge === slot ? '' : undefined}
          >
            {column.cell(row)}
          </td>
        );
      })}
    </tr>
  );
}

/** One mounted row: it renders again only when its own row object, its position, its selection, the columns or the pins change. */
export const Row = memo(RowImpl) as typeof RowImpl;
