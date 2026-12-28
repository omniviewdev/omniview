// FORK of packages/kit/src/components/DataTable/TableBody.tsx at 9b0c1155b, for the resize prototypes of bench/table, without the placeholder rows
// (`pending`), the group rule (`groupStart`) and the row menu: the bench uses none of them. The windowed rows between two spacers are the kit's.
import type { MouseEventHandler } from 'react';
import type { VirtualRow } from '../../../../packages/kit/src/table/useVirtualRows';
import styles from './DataTable.module.css';
import { Row, type Pins } from './Row';
import type { DataTableColumn, DataTableSelection, Style } from './types';
import type { SortedRow } from './useRowModel';

type BodyProps<TRow> = {
  readonly rows: ReadonlyArray<SortedRow<TRow>>;
  /** The mounted window: indexes into `rows` and their offsets. */
  readonly items: readonly VirtualRow[];
  readonly totalSize: number;
  readonly rowHeight: number;
  readonly columns: ReadonlyArray<DataTableColumn<TRow>>;
  readonly selection: DataTableSelection<TRow> | undefined;
  readonly reason: string | undefined;
  readonly reasonId: string;
  readonly pins: Pins;
  /** The count of cell slots: the columns, and the selection column when there is one. */
  readonly span: number;
  /** The table's one click handler. */
  readonly onClick: MouseEventHandler<HTMLTableSectionElement>;
};

/** The rows in the window, in normal flow between two spacer rows that stand for the rows above and below it. */
export function TableBody<TRow>({
  rows,
  items,
  totalSize,
  rowHeight,
  columns,
  selection,
  reason,
  reasonId,
  pins,
  span,
  onClick,
}: BodyProps<TRow>) {
  const first = items[0];
  const last = items.at(-1);
  const above = first === undefined ? 0 : first.start;
  const below = last === undefined ? 0 : Math.max(0, totalSize - last.start - rowHeight);
  return (
    <tbody onClick={onClick}>
      {above > 0 ? <Spacer height={above} span={span} /> : null}
      {items.map((item) => {
        const row = rows[item.index];
        if (row === undefined) {
          return null;
        }

        return (
          <Row
            key={row.id}
            row={row.original}
            index={item.index}
            selected={selection === undefined ? undefined : selection.selected.has(row.id)}
            selectLabel={selection === undefined ? '' : selection.label(row.original)}
            selectReason={reason}
            selectReasonId={reasonId}
            columns={columns}
            pins={pins}
          />
        );
      })}
      {below > 0 ? <Spacer height={below} span={span} /> : null}
    </tbody>
  );
}

function Spacer({ height, span }: { readonly height: number; readonly span: number }) {
  return (
    <tr className={styles.spacer} aria-hidden="true">
      <td colSpan={span} style={{ '--_height': `${height}px` } as Style} />
    </tr>
  );
}
