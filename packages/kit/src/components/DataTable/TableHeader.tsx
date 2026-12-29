import type { MouseEvent } from 'react';
import { dataAttributes } from '../../shared/dataAttributes';
import hidden from '../../shared/visuallyHidden.module.css';
import { Icon } from '../Icon';
import { PluginIcon } from '../PluginIcon';
import { sortableItem, useSortable } from '../Sortable';
import styles from './DataTable.module.css';
import type { HeaderReorder } from './headerReorder';
import { RESIZE_HINT } from './resize';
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
  /** Present only when the table can keep a width: for each column, whether the person may size it, and so whether its header ends in a handle. */
  readonly sizable: readonly boolean[] | undefined;
  /** Present only when the table can keep an order: which headers the person may drag to another place, and what a drop says. */
  readonly reorder: HeaderReorder | undefined;
  /** Rows end in a button for their menu: the column has its header. */
  readonly menu: boolean;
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
      tabIndex={0}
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
 * A column the person may size ends in a handle, a native button after the word and its sort button: it is a Tab stop with a name and a hint of its own
 * keys, and what it does is done from the table's one listener (`resize.ts`), not from here.
 * Where the table can keep an order, the row is a sortable list along the inline axis and each header the person may move is an item of it (`headerReorder.ts`): a drag of 6 px or more
 * lifts the header, which then follows the pointer with one write of its `translate` and nothing else moves, and the release tells the owner once. A press on a handle is the handle's own, and
 * one that does not travel is a click on the sort button. A header has no key to move it and is no new Tab stop.
 */
export function TableHeader<TRow>({
  columns,
  selection,
  reason,
  reasonId,
  sort,
  onSort,
  pins,
  sizable,
  reorder,
  menu,
}: HeaderProps<TRow>) {
  const shift = selection === undefined ? 0 : 1;
  const dragRef = useSortable({
    axis: 'inline',
    // The edge handle has a drag of its own, and a header has no key to move it: the column chooser is the keyboard's way, and Alt with the arrows is left to the page.
    ignore: '[data-ov-resize]',
    keys: false,
    onMove: (id, before) => {
      reorder?.onMove(id, before);
    },
  });
  return (
    <thead>
      <tr ref={reorder === undefined ? undefined : dragRef} aria-rowindex={1}>
        {selection === undefined ? null : (
          <th
            scope="col"
            className={styles.head}
            data-ov-kind="select"
            data-ov-pin={pins.pinned[0] ? 0 : undefined}
            data-ov-edge={pins.edge === 0 ? '' : undefined}
          >
            {selection.all === undefined ? (
              <span className={hidden.root}>Selection</span>
            ) : (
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
          const sortable = onSort !== undefined && column.sortKey !== undefined && !column.head;
          const direction = sort?.column === column.id ? sort.direction : undefined;
          const sized = sizable?.[position] === true;
          // Whose the column is, said with its word: one name and one tip.
          const said = column.note === undefined ? undefined : `${column.header}, ${column.note}`;
          const mark =
            column.mark === undefined || column.head ? null : (
              <PluginIcon
                src={column.mark.image}
                fallback={column.mark.icon}
                brand={column.mark.brand}
                tone={column.mark.tone}
                size={16}
              />
            );
          return (
            <th
              key={column.id}
              data-ov-column={column.id}
              scope="col"
              className={styles.head}
              data-ov-align={column.align === 'end' ? 'end' : undefined}
              data-ov-sortable={sortable ? '' : undefined}
              data-ov-pin={slot === pins.end ? 'end' : pins.pinned[slot] ? slot : undefined}
              data-ov-edge={pins.edge === slot ? '' : undefined}
              aria-sort={sortable ? (direction ?? 'none') : undefined}
              // The handle is in the cell, and a cell is named from what is in it: the cell keeps the name of its column, not "Group Resize Group column".
              aria-label={said ?? (sized || column.head ? column.header : undefined)}
              data-ov-tip={said}
              {...dataAttributes(
                reorder?.draggable.has(column.id) === true ? sortableItem(column.id) : {},
              )}
            >
              {column.head ??
                (sortable ? (
                  <button
                    type="button"
                    tabIndex={0}
                    className={styles.sort}
                    aria-description={column.note}
                    onClick={() => {
                      onSort(column.id);
                    }}
                  >
                    {mark}
                    {column.header}
                    {direction === undefined ? null : (
                      <Icon
                        name={direction === 'ascending' ? 'arrow-up' : 'arrow-down'}
                        size={12}
                      />
                    )}
                  </button>
                ) : column.hideHeader === true ? (
                  <span className={styles.hidden} data-ov-hidden="">
                    {column.header}
                  </span>
                ) : mark === null ? (
                  column.header
                ) : (
                  <span className={styles.marked}>
                    {mark}
                    {column.header}
                  </span>
                ))}
              {sized ? (
                <button
                  type="button"
                  tabIndex={0}
                  className={styles.resize}
                  data-ov-resize={column.id}
                  aria-label={`Resize ${column.header} column`}
                  aria-description={RESIZE_HINT}
                />
              ) : null}
            </th>
          );
        })}
        {menu ? (
          <th
            scope="col"
            className={styles.head}
            data-ov-kind="menu"
            data-ov-pin={pins.end === columns.length + shift ? 'end' : undefined}
          >
            <span className={styles.hidden} data-ov-hidden="">
              Actions
            </span>
          </th>
        ) : null}
      </tr>
    </thead>
  );
}
