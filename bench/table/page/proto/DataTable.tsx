// FORK of packages/kit/src/components/DataTable/DataTable.tsx at 9b0c1155b: the table the resize strategies of bench/table are measured in. Keep it
// the kit's, line for line, wherever the strategies do not need it to differ, so that what a strategy costs is the strategy's. What differs:
//   - the widths the person gave (`overrides`) are state of the table, applied to the planner's inputs (`useTableFit`, `planFit`: the forks beside this file);
//   - a handle on every header cell (`TableHeader`), and per strategy (`resize.ts`) what a drag does while the pointer moves and when React commits;
//   - `content-visibility` on the rows or the cells, as a data attribute of the region (`contentVisibility`);
//   - cut, because the bench uses none of it: `rowMenu`, `pending` (the placeholder rows), `groupStart`, `onRowActivate`, `onRowFocus`, `rowGlyph`,
//     `maxHeight`. The always-on handlers of the region (focus covering, the press flag, the scrolled flag) and the one click handler of the body stay.
import {
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type FocusEvent,
  type MouseEvent,
  type PointerEvent as ReactPointerEvent,
  type TouchEvent as ReactTouchEvent,
} from 'react';
import { dataAttributes } from '../../../../packages/kit/src/shared/dataAttributes';
import {
  heightOf,
  useMeasure,
  widthOf,
} from '../../../../packages/kit/src/components/DataTable/useMeasure';
import { useVirtualRows } from '../../../../packages/kit/src/table/useVirtualRows';
import styles from './DataTable.module.css';
import {
  applySizing,
  connectTanstack,
  resizeAtEnd,
  resizeByColumns,
  resizeByDom,
  resizeByState,
  resizeByTanstack,
  takeBackDomWrites,
  type Live,
  type ResizeEnv,
  type SizingTable,
} from './resize';
import type { Pins } from './Row';
import { TableBody } from './TableBody';
import { TableHeader } from './TableHeader';
import type { DataTableColumn, ProtoTableProps, Style } from './types';
import { type FitColumn, useTableFit } from './useTableFit';
import { useRowModel, type SortedRow } from './useRowModel';
import { NO_WIDTHS } from './widths';

/** Rows mounted beyond the viewport on each side. Measured, not assumed (plan 3.3 item 3). */
const OVERSCAN = 8;
/** The window moves in steps of this many rows (the old table's measured value). */
const RANGE_STEP = 4;
/** What a row is until the probe has been measured: the density tokens at 100% text size. */
const ONE_LINE = 24;
const TWO_LINES = 40;

/** Controls inside a row keep their own clicks: a click on one of these is never a row activation. */
const INTERACTIVE =
  'button, a[href], input, select, textarea, label, summary, [role="button"], [role="link"], [role="checkbox"], [role="switch"], [role="menuitem"], [role="textbox"], [role="combobox"], [contenteditable]:not([contenteditable="false"]), [tabindex]';

function nextDirection(
  sort: { readonly column: string; readonly direction: 'ascending' | 'descending' } | undefined,
  column: string,
): 'ascending' | 'descending' {
  // The first press sorts ascending, a press on the active column turns it round and back: there is no third state (the mock's rule).
  return sort?.column === column && sort.direction === 'ascending' ? 'descending' : 'ascending';
}

/** The declared columns, in the form the fit takes; the selection column leads the table when there is one. */
function fitColumns<TRow>(
  columns: ReadonlyArray<DataTableColumn<TRow>>,
  hasSelection: boolean,
  sortable: boolean,
): Array<FitColumn<SortedRow<TRow>>> {
  // The fit samples the sorted rows (the rows in view are rows of the sorted order); a column reads its text from the caller's row.
  const declared: Array<FitColumn<SortedRow<TRow>>> = columns.map((column, index) => {
    const sorts = sortable && column.sortKey !== undefined;
    return {
      id: column.id,
      kind: column.fit,
      // A hidden word takes no room: the planner keeps a column no narrower than its header text, and a word that is not drawn is not text.
      header: column.hideHeader === true && !sorts ? '' : column.header,
      sortable: sorts,
      width: column.width,
      lead: column.lead,
      trail: column.trail,
      // The last column, when it is fixed and has no word to show or sort by, is the row's commands: they stay at the end edge while the table scrolls.
      trailing:
        index === columns.length - 1 &&
        column.fit === 'fixed' &&
        column.hideHeader === true &&
        !sorts,
      text: (item: SortedRow<TRow>) => column.text?.(item.original) ?? '',
      tail:
        column.keepEnd === undefined
          ? undefined
          : (item: SortedRow<TRow>) => column.keepEnd?.(item.original) ?? 0,
    };
  });
  return hasSelection
    ? [
        {
          id: 'selection',
          kind: 'fixed',
          header: '',
          sortable: false,
          width: 46,
          utility: true,
          text: () => '',
        },
        ...declared,
      ]
    : declared;
}

export function DataTable<TRow>({
  label,
  rows,
  getRowKey,
  columns,
  lines = 1,
  sort,
  onSortChange,
  selection,
  rowsAreImmutable = false,
  resize,
  flush = 'async',
  contentVisibility,
  onColumnWidth,
  ...rest
}: ProtoTableProps<TRow>) {
  const regionRef = useRef<HTMLDivElement>(null);
  const probeRef = useRef<HTMLSpanElement>(null);
  const tableRef = useRef<HTMLTableElement>(null);
  const colgroupRef = useRef<HTMLTableColElement>(null);
  const guideRef = useRef<HTMLDivElement>(null);
  const liveRef = useRef<Live | null>(null);
  const releasedRef = useRef(false);
  const [scrolled, setScrolled] = useState(false);
  const scrolledRef = useRef(false);
  const pressedRef = useRef(false);
  const [overrides, setOverrides] = useState<ReadonlyMap<string, number>>(NO_WIDTHS);

  const { rows: sorted, table } = useRowModel({
    rows,
    getRowKey,
    columns,
    sort,
    rowsAreImmutable,
    sizing: resize === 'tanstack',
  });
  const rowHeight = useMeasure(probeRef, heightOf, lines === 2 ? TWO_LINES : ONE_LINE);
  const width = useMeasure(regionRef, widthOf, 0);
  const windowed = useVirtualRows({
    count: sorted.length,
    getScrollElement: () => regionRef.current,
    rowHeight,
    overscan: OVERSCAN,
    rangeStep: RANGE_STEP,
  });

  const hasSelection = selection !== undefined;
  // The selection is unavailable for a reason: its column stays, its checkboxes say why and do nothing. A blank reason is no reason, as a command reads its own.
  const reasonId = useId();
  const unavailable = selection?.disabledReason;
  const selectReason =
    unavailable !== undefined && unavailable.trim() !== '' ? unavailable : undefined;
  const canSort = onSortChange !== undefined;
  const fitted = useMemo(
    () => fitColumns(columns, hasSelection, canSort),
    [columns, hasSelection, canSort],
  );
  const first = windowed.items[0];
  const last = windowed.items.at(-1);
  const { plan, base } = useTableFit({
    columns: fitted,
    rows: sorted,
    window:
      first === undefined || last === undefined
        ? undefined
        : { first: first.index, last: last.index },
    available: width,
    scope: regionRef,
    epoch: rowHeight,
    overrides,
  });

  // The pins are one object for the table, with the same identity until the pinned set changes.
  const pinKey = plan.pinned.map((pinned) => (pinned ? '1' : '0')).join('');
  const pins = useMemo<Pins>(
    () => ({
      pinned: pinKey.split('').map((bit) => bit === '1'),
      edge: pinKey.lastIndexOf('1'),
      end: plan.end,
    }),
    [pinKey, plan.end],
  );

  const offset = (slot: number) => `${plan.offsets[slot] ?? 0}px`;
  // What the pinned columns cover at each edge, while the table scrolls. The browser scrolls a focused control into the region, and only a scroll padding keeps it from stopping under them.
  const lastPinned = plan.scroll ? plan.pinned.lastIndexOf(true) : -1;
  const coverStart =
    lastPinned < 0 ? 0 : (plan.offsets[lastPinned] ?? 0) + (plan.widths[lastPinned] ?? 0);
  const coverEnd = plan.end < 0 ? 0 : (plan.widths[plan.end] ?? 0);

  // ---- the resize strategies ----

  // What a drag reads of the table as the last commit left it (the refs, and a layout effect that writes the facts).
  const env = useMemo<ResizeEnv>(
    () => ({
      live: liveRef,
      table: tableRef,
      colgroup: colgroupRef,
      guide: guideRef,
      released: releasedRef,
      setOverrides,
    }),
    [],
  );
  useLayoutEffect(() => {
    liveRef.current = { fitted, columns, base, available: width, plan, overrides };
  });
  // `dom`: the commit that follows a drag takes the hand-written widths back (the plan is a new one for every set of widths, so it is the effect's key).
  useLayoutEffect(() => {
    if (resize === 'dom') {
      takeBackDomWrites(env, plan);
    }
  }, [env, resize, plan]);
  // `tanstack`: TanStack's sizing state is the source of widths while a drag lasts; the table has no state to render from, so a layout effect writes the variables.
  const sizing = resize === 'tanstack' ? (table as unknown as SizingTable) : undefined;
  const sizingRef = useRef<SizingTable | undefined>(undefined);
  useLayoutEffect(() => {
    sizingRef.current = sizing;
  });
  // The table object is a new one for every render and its atoms are not: the subscription follows the atoms, and reads the table of the last commit.
  const atoms = sizing?.atoms;
  useLayoutEffect(() => {
    const current = sizingRef.current;
    return current === undefined ? undefined : connectTanstack(env, current);
  }, [env, atoms]);
  useLayoutEffect(() => {
    if (sizing !== undefined) {
      applySizing(env, sizing);
    }
  });

  const startResize = (
    id: string,
    event: ReactPointerEvent<HTMLElement> | MouseEvent<HTMLElement> | ReactTouchEvent<HTMLElement>,
  ) => {
    switch (resize) {
      case 'state':
        resizeByState(env, flush)(id, event as ReactPointerEvent<HTMLElement>);
        break;
      case 'dom':
        resizeByDom(env)(id, event as ReactPointerEvent<HTMLElement>);
        break;
      case 'end':
        resizeAtEnd(env)(id, event as ReactPointerEvent<HTMLElement>);
        break;
      case 'columns':
        if (onColumnWidth !== undefined) {
          resizeByColumns(env, onColumnWidth)(id, event as ReactPointerEvent<HTMLElement>);
        }

        break;
      case 'tanstack':
        if (sizing !== undefined) {
          resizeByTanstack(env, sizing)(
            id,
            event as MouseEvent<HTMLElement> | ReactTouchEvent<HTMLElement>,
          );
        }

        break;
      default:
        break;
    }
  };

  // WebKit counts a control inside the region as in view while a pinned column covers it, so a control that takes the focus is moved clear of the pins by hand, as the scroll padding does where an engine honours it.
  const onFocus = (event: FocusEvent<HTMLDivElement>) => {
    const { currentTarget: region, target } = event;
    if (
      pressedRef.current ||
      coverStart + coverEnd === 0 ||
      target === region ||
      !(target instanceof Element) ||
      target.closest('[data-ov-pin]') !== null
    ) {
      return;
    }

    const box = target.getBoundingClientRect();
    const left = region.getBoundingClientRect().left;
    const end = left + region.clientWidth - coverEnd;
    region.scrollLeft +=
      box.right > end
        ? Math.min(Math.ceil(box.right - end), box.left - left - coverStart)
        : Math.min(box.left - left - coverStart, 0);
  };

  // A press gives its control the focus in the same task as its mousedown, so the flag lasts that long.
  const onPress = () => {
    pressedRef.current = true;
    setTimeout(() => {
      pressedRef.current = false;
    });
  };

  const onBodyClick = (event: MouseEvent<HTMLTableSectionElement>) => {
    const target = event.target;
    if (event.defaultPrevented || !(target instanceof Element)) {
      return;
    }

    const element = target.closest('tr[data-ov-index]');
    const original =
      element === null
        ? undefined
        : sorted[Number(element.getAttribute('data-ov-index'))]?.original;
    if (element === null || original === undefined || !event.currentTarget.contains(element)) {
      return;
    }

    const control = target.closest(INTERACTIVE);
    if (
      control !== null &&
      element.contains(control) &&
      control.hasAttribute('data-ov-select') &&
      selectReason === undefined
    ) {
      // The row's own checkbox is the one control the table handles: one handler for every row's.
      selection?.onToggle(original);
    }
  };

  const tableStyle: Style | undefined =
    resize === 'tanstack'
      ? undefined
      : {
          '--_table-width': `${plan.total}px`,
          '--_pin-0': offset(0),
          '--_pin-1': offset(1),
          '--_pin-2': offset(2),
          '--_pin-3': offset(3),
          '--_pin-4': offset(4),
        };

  return (
    <div
      {...dataAttributes(rest)}
      ref={regionRef}
      className={styles.region}
      role="region"
      aria-label={label}
      tabIndex={0}
      data-ov-lines={lines}
      data-ov-cv={contentVisibility}
      style={
        {
          '--_cover-start': coverStart === 0 ? undefined : `${coverStart}px`,
          '--_cover-end': coverEnd === 0 ? undefined : `${coverEnd}px`,
        } as Style
      }
      data-ov-scrolled={scrolled ? '' : undefined}
      onScroll={(event) => {
        // Only a change is state: a scroll event that leaves it as it is must not ask React to render.
        const next = event.currentTarget.scrollLeft > 0;
        if (next !== scrolledRef.current) {
          scrolledRef.current = next;
          setScrolled(next);
        }
      }}
      onFocus={onFocus}
      onMouseDownCapture={onPress}
    >
      <span ref={probeRef} className={styles.probe} aria-hidden="true" />
      {selectReason === undefined ? null : (
        <span id={reasonId} hidden>
          {selectReason}
        </span>
      )}
      <table
        ref={tableRef}
        className={styles.table}
        style={tableStyle}
        aria-rowcount={sorted.length + 1}
      >
        <colgroup ref={colgroupRef}>
          {plan.widths.map((columnWidth, slot) => {
            const id = fitted[slot]?.id ?? slot;
            return resize === 'tanstack' ? (
              <col
                key={id}
                className={styles.col}
                style={{ width: `calc(var(--col-${id}-size) * 1px)` }}
              />
            ) : (
              <col
                key={id}
                className={styles.col}
                style={{ '--_width': `${columnWidth}px` } as Style}
              />
            );
          })}
        </colgroup>
        <TableHeader
          columns={columns}
          selection={selection}
          reason={selectReason}
          reasonId={reasonId}
          sort={sort}
          onSort={
            onSortChange === undefined
              ? undefined
              : (column) => {
                  onSortChange({ column, direction: nextDirection(sort, column) });
                }
          }
          pins={pins}
          resize={resize}
          onResize={startResize}
        />
        <TableBody
          rows={sorted}
          items={windowed.items}
          totalSize={windowed.totalSize}
          rowHeight={rowHeight}
          columns={columns}
          selection={selection}
          reason={selectReason}
          reasonId={reasonId}
          pins={pins}
          span={fitted.length}
          onClick={onBodyClick}
        />
      </table>
      {resize === 'end' ? (
        <div ref={guideRef} className={styles.guide} hidden aria-hidden="true" />
      ) : null}
    </div>
  );
}
