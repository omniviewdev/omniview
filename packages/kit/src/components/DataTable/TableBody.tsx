import type { MouseEventHandler } from 'react';
import type { VirtualRow } from '../../table/useVirtualRows';
import reveal from '../../shared/reveal.module.css';
import bars from '../../shared/placeholder.module.css';
import styles from './DataTable.module.css';
import { Heading } from './Heading';
import { LoadingRow, Row, type Pins, type Joins } from './Row';
import { isBand, type BandPlaces } from './bands';
import type { Below } from './rowsBelow';
import type { NestEntry } from './useNestRows';
import type {
  DataTableColumn,
  DataTableProps,
  DataTableRowButtons,
  DataTableSelection,
} from './types';
import type { SortedRow } from './useRowModel';

/** The placeholder rows of a table that is loading: the mock's eight (core.js `H.skeleton`). */
const PLACEHOLDER_ROWS = 8;

/** The width of one bar in percent: the mock's own formula, so a placeholder is the same every time. */
const barWidth = (row: number, column: number) => 40 + ((row * 37 + column * 53) % 51);

/** The key of the spacer between the window and a heading that is held beside it: no row has it. */
const GAP = '\u0000gap';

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
  readonly menuLabel: DataTableProps<TRow>['rowMenuLabel'];
  readonly menuKey: DataTableProps<TRow>['rowMenuKey'];
  /** The menu button stands in the cell of the commands that end a row, not in a column of its own. */
  readonly sharesMenu: boolean;
  readonly buttons: DataTableRowButtons<TRow> | undefined;
  /** Whether a row is the first of a group: it draws a rule above itself. Undefined when the rows are not grouped (or are sorted, which scatters the groups). */
  readonly groupStart: ((row: TRow) => boolean) | undefined;
  readonly isSection: ((row: TRow) => boolean) | undefined;
  /** The count of cell slots: the columns, and the selection column when there is one. */
  readonly span: number;
  /** Draw placeholder rows in place of rows (`DataTableProps.pending`). */
  readonly placeholder: boolean;
  readonly placeholderRows: number | undefined;
  readonly current: string | undefined;
  /** The key of the chosen row. */
  readonly choice: string | undefined;
  /** The lines of a nested table, those of `rows`, with what each says of its place. */
  readonly nest: ReadonlyArray<NestEntry<TRow>> | undefined;
  /** The column that draws a nested table's chevron and indent; -1 in a flat one. */
  readonly name: number;
  readonly identity: number;
  /** How headings are drawn and what they hold; undefined in a table that has none. */
  readonly below: Below<TRow> | undefined;
  /** The place of each row under its heading (`bandPlaces`); undefined where the index says it. */
  readonly places: BandPlaces;
  /** The key of the heading that holds a name field: it stays mounted. */
  readonly editing: string | undefined;
  readonly onEditing: (key: string | undefined) => void;
  /** The table's one click handler, and the one of a double click. */
  readonly onClick: MouseEventHandler<HTMLTableSectionElement>;
  readonly onDoubleClick: MouseEventHandler<HTMLTableSectionElement>;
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
  menuKey,
  sharesMenu,
  buttons,
  groupStart,
  isSection,
  span,
  placeholder,
  placeholderRows = PLACEHOLDER_ROWS,
  current,
  choice,
  nest,
  name,
  identity,
  below,
  places,
  editing,
  onEditing,
  onClick,
  onDoubleClick,
}: BodyProps<TRow>) {
  const first = items?.[0];
  const last = items?.at(-1);
  const above = first === undefined ? 0 : first.start;
  const under = last === undefined ? 0 : Math.max(0, totalSize - last.start - rowHeight);
  if (placeholder) {
    return (
      <tbody className={reveal.reveal} aria-hidden="true">
        {Array.from({ length: placeholderRows }, (_, index) => (
          <tr
            key={index}
            className={styles.row}
            data-ov-placeholder=""
            data-ov-band={isBand(undefined, index) ? '' : undefined}
          >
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

  // Only rows of one fill are one shape.
  const fillOf = (index: number): 'full' | 'quiet' | undefined => {
    const id = rows[index]?.id;
    if (id === undefined) {
      return undefined;
    }

    return id === choice || selection?.selected.has(id) === true
      ? 'full'
      : id === current
        ? 'quiet'
        : undefined;
  };

  const joinsOf = (index: number): Joins => {
    const fill = fillOf(index);
    if (fill === undefined) {
      return undefined;
    }

    const before = fillOf(index - 1) === fill;
    const after = fillOf(index + 1) === fill;
    return before ? (after ? 'both' : 'before') : after ? 'after' : undefined;
  };

  const draw = (index: number) => {
    const row = rows[index];
    if (row === undefined) {
      return null;
    }

    const line = nest?.[index];
    // Under headings a row may stand twice: each place is a row of its own, so that one that goes leaves the other, and the focus, alone.
    let key =
      below === undefined || line?.parent === undefined ? row.id : `${line.parent}\u0000${row.id}`;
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
          band={isBand(places, index)}
        />
      );
    }

    if (line !== undefined && below?.heading(row.original) !== undefined) {
      return (
        <Heading
          key={key}
          row={row.original}
          rowKey={row.id}
          index={index}
          below={below}
          selected={selection?.onRange === undefined ? undefined : selection.selected}
          selects={selection !== undefined}
          selectLabel={selection === undefined ? '' : selection.label(row.original)}
          selectReason={reason}
          selectReasonId={reasonId}
          current={row.id === current ? true : undefined}
          choice={row.id === choice ? true : undefined}
          span={span}
          level={line.level}
          setSize={line.setSize}
          position={line.position}
          expanded={line.expandable ? line.expanded : undefined}
          menu={menu}
          menuKey={menuKey?.(row.original, line?.up?.original) ?? row.id}
          menuLabel={menuLabel?.(row.original, line?.up?.original)}
          onEditing={onEditing}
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
        name={name}
        identity={identity}
        row={row.original}
        index={index}
        selected={selection === undefined ? undefined : selection.selected.has(row.id)}
        current={row.id === current ? true : undefined}
        choice={row.id === choice ? true : undefined}
        selectLabel={
          selection === undefined
            ? ''
            : selection.selectable?.(row.original) === false
              ? undefined
              : selection.label(row.original)
        }
        selectReason={reason}
        selectReasonId={reasonId}
        columns={columns}
        pins={pins}
        menu={menu}
        menuKey={menuKey?.(row.original, line?.up?.original) ?? row.id}
        menuLabel={menuLabel?.(row.original, line?.up?.original)}
        sharesMenu={sharesMenu}
        buttons={buttons?.items}
        buttonRowName={buttons?.rowName(row.original)}
        rowKey={row.id}
        // The first row of the table has the header above it: the rule is for the rows that follow a row of another group.
        section={isSection?.(row.original) === true}
        start={index > 0 && groupStart?.(row.original) === true}
        band={isBand(places, index)}
        joins={joinsOf(index)}
      />
    );
  };

  const mounted = (items ?? rows).map((_, position) => draw(items?.[position]?.index ?? position));
  let before = above;
  let after = under;
  // The heading that holds a name field stays where the window has gone from it, or its keys and its text would go: a line of its own, with a spacer to the window.
  const held =
    editing === undefined || first === undefined || last === undefined
      ? -1
      : rows.findIndex((row) => row.id === editing);
  if (first !== undefined && held >= 0 && held < first.index) {
    before = held * rowHeight;
    mounted.unshift(
      draw(held),
      <Spacer key={GAP} height={above - before - rowHeight} span={span} />,
    );
  } else if (last !== undefined && held > last.index) {
    after = totalSize - (held + 1) * rowHeight;
    mounted.push(<Spacer key={GAP} height={under - after - rowHeight} span={span} />, draw(held));
  }

  return (
    <tbody onClick={onClick} onDoubleClick={onDoubleClick}>
      {before > 0 ? <Spacer height={before} span={span} /> : null}
      {mounted}
      {after > 0 ? <Spacer height={after} span={span} /> : null}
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
