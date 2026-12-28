import type { MouseEventHandler } from 'react';
import type { VirtualRow } from '../../table/useVirtualRows';
import reveal from '../../shared/reveal.module.css';
import bars from '../../shared/placeholder.module.css';
import styles from './DataTable.module.css';
import { LoadingRow, Row, type Pins } from './Row';
import type { NestEntry } from './useNestRows';
import type { DataTableColumn, DataTableRowButtons, DataTableSelection } from './types';
import type { SortedRow } from './useRowModel';

/** The placeholder rows of a table that is loading: the mock's eight (core.js `H.skeleton`). */
const PLACEHOLDER_ROWS = 8;

/** The width of one bar in percent: the mock's own formula, so a placeholder is the same every time. */
const barWidth = (row: number, column: number) => 40 + ((row * 37 + column * 53) % 51);

type BodyProps<TRow> = {
  readonly rows: ReadonlyArray<SortedRow<TRow>>;
  /** The mounted window, or undefined when every row is in flow without spacers. */
  readonly items: readonly VirtualRow[] | undefined;
  readonly totalSize: number;
  readonly rowHeight: number;
  readonly columns: ReadonlyArray<DataTableColumn<TRow>>;
  readonly selection: DataTableSelection<TRow> | undefined;
  /** Why the selection cannot be used, when it cannot: each row's checkbox says so and does nothing. */
  readonly reason: string | undefined;
  /** The id of the element that holds the reason, for `aria-describedby`. */
  readonly reasonId: string;
  readonly pins: Pins;
  /** The id of the view's row menu, when rows open one. */
  readonly menu: string | undefined;
  /** What the button that ends a row is named, when rows end in one. */
  readonly menuLabel: ((row: TRow) => string) | undefined;
  /** The menu button stands in the cell of the commands that end a row, not in a column of its own. */
  readonly sharesMenu: boolean;
  readonly buttons: DataTableRowButtons<TRow> | undefined;
  /** Whether a row is the first of a group: it draws a rule above itself. Undefined when the rows are not grouped (or are sorted, which scatters the groups). */
  readonly groupStart: ((row: TRow) => boolean) | undefined;
  /** The count of cell slots: the columns, and the selection column when there is one. */
  readonly span: number;
  /** Draw placeholder rows in place of rows (`DataTableProps.pending`). */
  readonly placeholder: boolean;
  readonly placeholderRows: number | undefined;
  readonly current: string | undefined;
  /** The lines of a nested table, those of `rows`, with what each says of its place. */
  readonly nest: ReadonlyArray<NestEntry<TRow>> | undefined;
  /** The column that draws a nested table's chevron and indent; -1 in a flat one. */
  readonly identity: number;
  /** The table's one click handler. */
  readonly onClick: MouseEventHandler<HTMLTableSectionElement>;
};

/**
 * The rows in the window, in normal flow between two spacer rows that stand for the rows above and below it (plan 3.3 item 2; the
 * layout the measurement chose, `docs/ui-next/baseline/`). The body has one click handler for all rows.
 */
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
  menu,
  menuLabel,
  sharesMenu,
  buttons,
  groupStart,
  span,
  placeholder,
  placeholderRows = PLACEHOLDER_ROWS,
  current,
  nest,
  identity,
  onClick,
}: BodyProps<TRow>) {
  const first = items?.[0];
  const last = items?.at(-1);
  const above = first === undefined ? 0 : first.start;
  const below = last === undefined ? 0 : Math.max(0, totalSize - last.start - rowHeight);
  if (placeholder) {
    return (
      <tbody className={reveal.reveal} aria-hidden="true">
        {Array.from({ length: placeholderRows }, (_, index) => (
          <tr key={index} className={styles.row} data-ov-placeholder="">
            {selection === undefined ? null : <td className={styles.cell} data-ov-kind="select" />}
            {columns.map((column, position) => (
              <td
                key={column.id}
                className={styles.cell}
                data-ov-align={column.align === 'end' ? 'end' : undefined}
                data-ov-flexible={column.fit === 'fixed' ? undefined : ''}
              >
                {column.hideHeader === true && column.sortKey === undefined ? null : (
                  <span
                    className={bars.bar}
                    data-ov-bar=""
                    style={{ '--_w': `${String(barWidth(index, position))}%` }}
                  />
                )}
              </td>
            ))}
            {menuLabel === undefined || sharesMenu ? null : (
              <td className={styles.cell} data-ov-kind="menu" />
            )}
          </tr>
        ))}
      </tbody>
    );
  }

  // Keys are unique in a tree by contract; two that are not, under different parents, must still be two rows.
  const taken = nest === undefined ? undefined : new Set<string>();

  return (
    <tbody onClick={onClick}>
      {above > 0 ? <Spacer height={above} span={span} /> : null}
      {(items ?? rows).map((_, position) => {
        const index = items?.[position]?.index ?? position;
        const row = rows[index];
        if (row === undefined) {
          return null;
        }

        const line = nest?.[index];
        let key = row.id;
        if (taken !== undefined) {
          while (taken.has(key)) {
            key += '\u0000';
          }

          taken.add(key);
        }

        if (line?.loading === true) {
          return (
            <LoadingRow
              key={key}
              index={index}
              level={line.level}
              identity={identity}
              columns={columns}
              pins={pins}
              selects={selection !== undefined}
              menu={menuLabel !== undefined && !sharesMenu}
            />
          );
        }

        return (
          <Row
            key={key}
            level={line?.level}
            setSize={line?.setSize}
            position={line?.position}
            expanded={line?.expandable === true ? line.expanded : undefined}
            identity={identity}
            row={row.original}
            index={index}
            selected={selection === undefined ? undefined : selection.selected.has(row.id)}
            current={current === undefined ? undefined : row.id === current}
            selectLabel={selection === undefined ? '' : selection.label(row.original)}
            selectReason={reason}
            selectReasonId={reasonId}
            columns={columns}
            pins={pins}
            menu={menu}
            menuLabel={menuLabel?.(row.original)}
            sharesMenu={sharesMenu}
            buttons={buttons?.items}
            buttonRowName={buttons?.rowName(row.original)}
            rowKey={row.id}
            // The first row of the table has the header above it: the rule is for the rows that follow a row of another group.
            start={index > 0 && groupStart?.(row.original) === true}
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
      <td colSpan={span} style={{ '--_height': `${height}px` }} />
    </tr>
  );
}
