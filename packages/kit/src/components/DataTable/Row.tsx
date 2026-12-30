import { memo, type ReactNode } from 'react';
import bars from '../../shared/placeholder.module.css';
import { Icon } from '../Icon';
import { menuTrigger } from '../Menu';
import { CellColumn } from './columnWidth';
import { NameStem } from '../MiddleEllipsis/stemCuts';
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

/** The sides on which a chosen row touches another chosen one. */
export type Joins = 'before' | 'after' | 'both' | undefined;

type RowProps<TRow> = {
  readonly row: TRow;
  /** The position among the sorted rows, from 0. */
  readonly index: number;
  /** Whether the row is selected; undefined when the table has no selection column. */
  readonly selected: boolean | undefined;
  /** It is the table's current row; undefined for every other, so that naming a row renders no other. */
  readonly current: true | undefined;
  /** It is the chosen row (`useChoice`); undefined for every other. */
  readonly choice: true | undefined;
  /** The accessible name of the row's checkbox; undefined for a row that cannot be ticked, which has none. */
  readonly selectLabel: string | undefined;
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
  /** What the row is called in the names of those buttons. */
  readonly buttonRowName: string | undefined;
  /** The row's identity (`getRowKey`). */
  readonly rowKey: string;
  /** What the menu's resolver is given: the row's identity, or what the table says in its place. */
  readonly menuKey: string;
  /** The first row of a group (`groupStart` of the table): it draws a rule above itself. */
  readonly start: boolean;
  /** It only names the rows below it (`isSection`). */
  readonly section: boolean;
  /** Every second row of the list has the quiet band. */
  readonly band: boolean;
  /** A chosen row that stands beside other chosen ones makes one shape with them. */
  readonly joins: Joins;
  /** The row's level in a nested table, from 1; undefined in a flat one, as the three below. */
  readonly level: number | undefined;
  readonly setSize: number | undefined;
  readonly position: number | undefined;
  /** Whether the row is open; undefined for a row that does not open. */
  readonly expanded: boolean | undefined;
  /** The column that says what the row is called. */
  readonly name: number;
  /** The column that draws the chevron and the indent; -1 in a flat table. */
  readonly identity: number;
};

/** How deep the indent goes: a row below this stands where the one above it does. */
export const INDENTS = 8;

/** The indent, with its guides, and the chevron's place, before what the identity cell draws. */
function Nested({
  level,
  expandable,
  children,
}: {
  readonly level: number;
  readonly expandable: boolean;
  readonly children: ReactNode;
}) {
  return (
    <div className={styles.nest}>
      {level > 1 ? (
        <span
          className={styles.indent}
          data-ov-part="indent"
          style={{ '--_depth': Math.min(level - 1, INDENTS) }}
          aria-hidden="true"
        />
      ) : null}
      <span
        className={styles.disclosure}
        data-ov-toggle={expandable ? '' : undefined}
        aria-hidden="true"
      >
        {expandable ? <Icon name="chevron-right" size={12} /> : null}
      </span>
      <div className={styles.content} data-ov-part="content">
        {children}
      </div>
    </div>
  );
}

// A controlled checkbox needs a change handler to be valid, and the table has one handler for every row: the body's. One shared function
// is a function that is not made again for each row.
const noop = () => undefined;

function RowImpl<TRow>({
  row,
  index,
  selected,
  current,
  choice,
  selectLabel,
  selectReason,
  selectReasonId,
  columns,
  pins,
  menu,
  menuLabel,
  sharesMenu,
  buttons,
  buttonRowName,
  rowKey,
  menuKey,
  start,
  section,
  band,
  joins,
  level,
  setSize,
  position: place,
  expanded,
  name,
  identity,
}: RowProps<TRow>) {
  const shift = selected === undefined ? 0 : 1;
  const more =
    menu === undefined || menuLabel === undefined ? null : (
      <button
        type="button"
        tabIndex={0}
        className={styles.menu}
        aria-label={menuLabel}
        data-ov-tip="Actions"
        {...menuTrigger(menu, menuKey)}
      >
        <Icon name="ellipsis" />
      </button>
    );
  const button =
    more === null || buttons === undefined ? (
      more
    ) : (
      <div className={styles.commands}>
        {buttons.map((item) => (
          <button
            key={item.id}
            type="button"
            tabIndex={0}
            className={styles.menu}
            aria-label={`${item.label} for ${buttonRowName ?? ''}`}
            aria-disabled={item.disabled === undefined ? undefined : 'true'}
            aria-description={item.disabled}
            data-ov-tip={item.disabled ?? item.label}
            data-ov-row-button={item.id}
            data-ov-destructive={item.destructive === true ? '' : undefined}
          >
            <Icon name={item.icon ?? 'circle-dot'} />
          </button>
        ))}
        {more}
      </div>
    );
  const cells = (
    <>
      {selected === undefined ? null : (
        <td
          className={styles.cell}
          data-ov-kind="select"
          data-ov-pin={pins.pinned[0] ? 0 : undefined}
          data-ov-edge={pins.edge === 0 ? '' : undefined}
        >
          {selectLabel === undefined ? null : (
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
          )}
        </td>
      )}
      {columns.map((column, position) => {
        const slot = position + shift;
        const cell = column.head ? (
          <CellColumn.Provider value={[column.id, rowKey]}>{column.cell(row)}</CellColumn.Provider>
        ) : (
          column.cell(row)
        );
        const own =
          column.stem === undefined ? (
            cell
          ) : (
            <NameStem.Provider value={column}>{cell}</NameStem.Provider>
          );
        const drawn =
          position === identity && level !== undefined ? (
            <Nested level={level} expandable={expanded !== undefined}>
              {own}
            </Nested>
          ) : (
            own
          );
        return (
          <td
            key={column.id}
            className={styles.cell}
            // Not `aria-selected`, which a plain table's cell cannot say and a treegrid's row already says of its checkbox: any element may be the current one.
            aria-current={column.chosen?.(row) === true ? 'true' : undefined}
            data-ov-chosen={column.chosen?.(row) === true ? '' : undefined}
            data-ov-name={position === name ? '' : undefined}
            data-ov-align={column.align === 'end' ? 'end' : undefined}
            // The cell of a flexible column takes the width the planner gives it and clips (the mock's `.fx`). This is NOT `data-ov-clip`: that is
            // the cut signal the tip host reads (a part that cuts its own text names the text a tip may show), and a cell is not such a part.
            data-ov-flexible={column.fit === 'fixed' ? undefined : ''}
            // Another's column has the width its owner gave it and not the width of its values: it clips them, and the tip has the whole of a cut one.
            data-ov-clip={column.mark === undefined ? undefined : ''}
            data-ov-pin={slot === pins.end ? 'end' : pins.pinned[slot] ? slot : undefined}
            data-ov-edge={pins.edge === slot ? '' : undefined}
          >
            {sharesMenu && position === columns.length - 1 ? (
              <div className={styles.commands}>
                {drawn}
                {button}
              </div>
            ) : (
              drawn
            )}
          </td>
        );
      })}
      {button === null || sharesMenu ? null : (
        <td
          className={styles.cell}
          data-ov-kind="menu"
          data-ov-pin={pins.end === columns.length + shift ? 'end' : undefined}
        >
          {button}
        </td>
      )}
    </>
  );
  const group = start ? 'start' : undefined;
  // What is shown beside the table stands back behind the row the person is at. What is ticked is chosen with it.
  const chosen = choice === true || selected === true ? '' : current ? 'quiet' : undefined;
  // A flat row does not say where it stands (an undefined attribute is none).
  return menu === undefined ? (
    <tr
      className={styles.row}
      aria-rowindex={index + 2}
      data-ov-index={index}
      data-ov-chosen={chosen}
      aria-current={current === true ? 'true' : undefined}
      data-ov-group={group}
      data-ov-band={band ? '' : undefined}
      data-ov-touches={joins}
      tabIndex={section ? undefined : -1}
      data-ov-section={section ? '' : undefined}
      data-ov-nest={level === undefined ? undefined : ''}
      aria-level={level}
      aria-setsize={setSize}
      aria-posinset={place}
      aria-expanded={expanded}
      aria-selected={section ? undefined : choice === true}
    >
      {cells}
    </tr>
  ) : (
    <tr
      className={styles.row}
      aria-rowindex={index + 2}
      data-ov-index={index}
      data-ov-chosen={chosen}
      aria-current={current === true ? 'true' : undefined}
      data-ov-group={group}
      data-ov-band={band ? '' : undefined}
      data-ov-touches={joins}
      tabIndex={section ? undefined : -1}
      data-ov-section={section ? '' : undefined}
      data-ov-nest={level === undefined ? undefined : ''}
      aria-level={level}
      aria-setsize={setSize}
      aria-posinset={place}
      aria-expanded={expanded}
      aria-selected={section ? undefined : choice === true}
      {...menuTrigger(menu, menuKey, 'context')}
      // The menu has one name, whichever way it is opened.
      data-ov-menu-label={menuLabel}
    >
      {cells}
    </tr>
  );
}

/** The one line that stands under an open row while its children load: as tall as a row, with a bar in the identity column. It is no row to focus or press. */
export function LoadingRow<TRow>({
  index,
  level,
  identity,
  columns,
  pins,
  selects,
  menu,
  band,
}: {
  readonly index: number;
  readonly level: number;
  readonly identity: number;
  readonly columns: ReadonlyArray<DataTableColumn<TRow>>;
  readonly pins: Pins;
  readonly selects: boolean;
  readonly menu: boolean;
  readonly band: boolean;
}) {
  const shift = selects ? 1 : 0;
  return (
    <tr
      className={styles.row}
      aria-rowindex={index + 2}
      aria-level={level}
      aria-busy="true"
      data-ov-loading=""
      data-ov-band={band ? '' : undefined}
    >
      {selects ? (
        <td
          className={styles.cell}
          data-ov-kind="select"
          data-ov-pin={pins.pinned[0] ? 0 : undefined}
          data-ov-edge={pins.edge === 0 ? '' : undefined}
        />
      ) : null}
      {columns.map((column, position) => {
        const slot = position + shift;
        return (
          <td
            key={column.id}
            className={styles.cell}
            data-ov-flexible={column.fit === 'fixed' ? undefined : ''}
            data-ov-pin={slot === pins.end ? 'end' : pins.pinned[slot] ? slot : undefined}
            data-ov-edge={pins.edge === slot ? '' : undefined}
          >
            {position === identity ? (
              <Nested level={level} expandable={false}>
                <span className={styles.hidden}>Loading</span>
                <span className={bars.bar} data-ov-bar="" />
              </Nested>
            ) : null}
          </td>
        );
      })}
      {menu ? (
        <td
          className={styles.cell}
          data-ov-kind="menu"
          data-ov-pin={pins.end === columns.length + shift ? 'end' : undefined}
        />
      ) : null}
    </tr>
  );
}

/**
 * One mounted row. It renders again only when its own row object, its position, its selection, the columns or the pins change: a patch to
 * one record renders one row, a selection click two at most, a change of the parent none (register T-06). The props are primitives and
 * stable references, so React's own comparison is enough, and nothing here reads a context.
 */
export const Row = memo(RowImpl) as typeof RowImpl;
