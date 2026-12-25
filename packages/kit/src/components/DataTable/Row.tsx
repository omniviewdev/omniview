import { memo } from 'react';
import { Icon } from '../Icon';
import { menuTrigger } from '../Menu';
import styles from './DataTable.module.css';
import type { DataTableColumn, DataTableRowButton } from './types';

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
  /** Why the row's checkbox cannot be used, when it cannot: it is `aria-disabled` with this as its description and its tip, and does nothing. */
  readonly selectReason: string | undefined;
  /** The id of the table's one element that holds the reason, for `aria-describedby`. */
  readonly selectReasonId: string;
  readonly columns: ReadonlyArray<DataTableColumn<TRow>>;
  readonly pins: Pins;
  /** The id of the view's menu, when rows open one: the row is its context trigger, keyed by the row's identity. */
  readonly menu: string | undefined;
  /** The name of the button that ends the row and opens its menu; undefined when rows end in none. */
  readonly menuLabel: string | undefined;
  /** The button stands in the last column's cell, with the row's commands. */
  readonly sharesMenu: boolean;
  /** The buttons before the menu's, the same array for every row. */
  readonly buttons: readonly DataTableRowButton[] | undefined;
  /** Why buttons of this row cannot run now (`DataTableRowButtons.off`). */
  readonly buttonsOff: Readonly<Record<string, string>> | undefined;
  /** What the row is called in the names of those buttons. */
  readonly buttonRowName: string | undefined;
  /** The row's identity (`getRowKey`), the context key of the menu. */
  readonly rowKey: string;
  /** The first row of a group (`groupStart` of the table): it draws a rule above itself. */
  readonly start: boolean;
};

// A controlled checkbox needs a change handler to be valid, and the table has one handler for every row: the body's. One shared function
// is a function that is not made again for each row.
const noop = () => undefined;

function RowImpl<TRow>({ row, index, selected, selectLabel, selectReason, selectReasonId, columns, pins, menu, menuLabel, sharesMenu, buttons, buttonsOff, buttonRowName, rowKey, start }: RowProps<TRow>) {
  const shift = selected === undefined ? 0 : 1;
  const more = menu === undefined || menuLabel === undefined ? null : (
    <button type="button" tabIndex={0} className={styles.menu} aria-label={menuLabel} data-ov-tip="Actions" {...menuTrigger(menu, rowKey)}>
      <Icon name="ellipsis" />
    </button>
  );
  const button = more === null || buttons === undefined ? more : (
    <div className={styles.commands}>
      {buttons.map((item) => {
        const off = item.disabled === undefined ? buttonsOff?.[item.id] : undefined;
        const why = item.disabled ?? off;
        return (
          <button
            key={item.id}
            type="button"
            tabIndex={0}
            className={styles.menu}
            aria-label={`${item.label} for ${buttonRowName ?? ''}`}
            // One that is off for this row alone is not disabled: it is pressed to hear why, and a menu opens at no disabled control.
            aria-disabled={item.disabled === undefined ? undefined : 'true'}
            aria-description={why}
            data-ov-tip={why ?? item.label}
            data-ov-row-button={item.id}
            data-ov-row-off={off === undefined ? undefined : ''}
            data-ov-destructive={item.destructive === true ? '' : undefined}
          >
            <Icon name={item.icon ?? 'circle-dot'} />
          </button>
        );
      })}
      {more}
    </div>
  );
  const cells = (
    <>
      {selected === undefined ? null : (
        <td className={styles.cell} data-ov-kind="select" data-ov-pin={pins.pinned[0] ? 0 : undefined} data-ov-edge={pins.edge === 0 ? '' : undefined}>
          <input
            type="checkbox"
            tabIndex={0}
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
            // The cell of a flexible column takes the width the planner gives it and clips (the mock's `.fx`). This is NOT `data-ov-clip`: that is
            // the cut signal the tip host reads (a part that cuts its own text names the text a tip may show), and a cell is not such a part.
            data-ov-flexible={column.fit === 'fixed' ? undefined : ''}
            data-ov-pin={slot === pins.end ? 'end' : pins.pinned[slot] ? slot : undefined}
            data-ov-edge={pins.edge === slot ? '' : undefined}
          >
            {sharesMenu && position === columns.length - 1 ? <div className={styles.commands}>{column.cell(row)}{button}</div> : column.cell(row)}
          </td>
        );
      })}
      {button === null || sharesMenu ? null : (
        <td className={styles.cell} data-ov-kind="menu" data-ov-pin={pins.end === columns.length + shift ? 'end' : undefined}>
          {button}
        </td>
      )}
    </>
  );
  const group = start ? 'start' : undefined;
  return menu === undefined ? (
    <tr className={styles.row} aria-rowindex={index + 2} data-ov-index={index} data-ov-selected={selected === true ? 'true' : undefined} data-ov-group={group}>
      {cells}
    </tr>
  ) : (
    <tr
      className={styles.row}
      aria-rowindex={index + 2}
      data-ov-index={index}
      data-ov-selected={selected === true ? 'true' : undefined}
      data-ov-group={group}
      {...menuTrigger(menu, rowKey, 'context')}
    >
      {cells}
    </tr>
  );
}

/**
 * One mounted row. It renders again only when its own row object, its position, its selection, the columns or the pins change: a patch to
 * one record renders one row, a selection click two at most, a change of the parent none (register T-06). The props are primitives and
 * stable references, so React's own comparison is enough, and nothing here reads a context.
 */
export const Row = memo(RowImpl) as typeof RowImpl;
