import { drawnWords } from '../CellView/drawnWords';
import { CELL_INSET, FIT_FLOOR } from '../TableFit/fitColumns';
import {
  useLayoutEffect,
  useCallback,
  useId,
  useMemo,
  useRef,
  useState,
  type FocusEvent,
  type MouseEvent,
} from 'react';
import { dataAttributes } from '../../shared/dataAttributes';
import { useVirtualRows } from '../../table/useVirtualRows';
import { useKeepTop } from './useKeepTop';
import { useTableFit, type FitColumn } from '../TableFit/useTableFit';
import { ColumnWidths, InTable } from './columnWidth';
import { toggled } from '../../tree/tree';
import styles from './DataTable.module.css';
import { headerReorder } from './headerReorder';
import type { Pins } from './Row';
import type { Below } from './rowsBelow';
import { bandPlaces, bandsAfter } from './bands';
import { TableBody } from './TableBody';
import { TableHeader } from './TableHeader';
import type {
  DataTableColumn,
  DataTableDirection,
  DataTableLayout,
  DataTableProps,
  DataTableSort,
} from './types';
import { heightOf, useMeasure, viewHeightOf, widthOf } from '../../shared/useMeasure';
import { useDrawnRows } from './useDrawnRows';
import { useNestRows } from './useNestRows';
import { useNestView } from './useNestView';
import { useResize } from './useResize';
import { useRowModel, type SortedRow } from './useRowModel';
import { useRowRange } from './useRowRange';
import { focusAcross, useRowArrows } from './useRowArrows';
import { useRowFocusKept } from './useRowFocusKept';
import { StemDecisions } from '../MiddleEllipsis/stemCuts';
import { useStemCuts } from './useStemCuts';
import { useRowTabStop } from './useRowTabStop';
import { useChoice, useFlatKeys } from './useChoice';
import { useReveal } from './useReveal';
import { useVisibleColumns } from './useVisibleColumns';

/** Rows mounted beyond the viewport on each side. Measured, not assumed (plan 3.3 item 3). */
const OVERSCAN = 8;
/** The window moves in steps of this many rows (the old table's measured value). */
const RANGE_STEP = 4;
/** The most rows whose cells are built only to read their words, for a column that does not say its text. */
const CELLS_READ = 1000;
/** What a row is until the probe has been measured: the density tokens at 100% text size. */
const ONE_LINE = 24;
/** With a tile of 20 px in it (`rowGlyph`). */
const TILE_LINE = 28;
const TWO_LINES = 40;

/** Controls inside a row keep their own clicks: a click on one of these is never a row activation. */
const INTERACTIVE =
  'button, a[href], input, select, textarea, label, summary, [role="button"], [role="link"], [role="checkbox"], [role="switch"], [role="menuitem"], [role="textbox"], [role="combobox"], [contenteditable]:not([contenteditable="false"]), [tabindex]';

const OPEN_DIALOG = 'dialog[open], [role="dialog"][aria-modal="true"]';

/** Native modal focus can pass through the viewport when the invoker becomes inert or the dialog is detached. */
function viewportFocus(doc: Document, target: EventTarget | null | undefined): boolean {
  return target === null || target === doc || target === doc.body || target === doc.documentElement;
}

function nextDirection(sort: DataTableSort | undefined, column: string): DataTableDirection {
  // The first press sorts ascending, a press on the active column turns it round and back: there is no third state (the mock's rule).
  return sort?.column === column && sort.direction === 'ascending' ? 'descending' : 'ascending';
}

/**
 * Whether the column in `index` is the row's commands: the last column, when it is fixed and has no word to show or sort by. They stay at the end
 * edge while the table scrolls, and the person does not size them.
 */
function endsRow<TRow>(
  columns: ReadonlyArray<DataTableColumn<TRow>>,
  index: number,
  sortable: boolean,
): boolean {
  const column = columns[index];
  return (
    column !== undefined &&
    index === columns.length - 1 &&
    column.fit === 'fixed' &&
    column.hideHeader === true &&
    !(sortable && column.sortKey !== undefined)
  );
}

/**
 * The width the layout gives a column, when the table takes it: a column that cannot be resized and the commands that end the row keep the
 * width they have, and a number that is not a width (it is not finite, or not above zero) is none.
 */
function widthGiven<TRow>(
  widths: DataTableLayout['widths'],
  column: DataTableColumn<TRow>,
  trailing: boolean,
): number | undefined {
  if (
    widths === undefined ||
    column.resizable === false ||
    trailing ||
    !Object.hasOwn(widths, column.id)
  ) {
    return undefined;
  }

  const width = widths[column.id];
  return width !== undefined && Number.isFinite(width) && width > 0 ? width : undefined;
}

/** The width the menu button adds to the commands that end a row. */
const MENU_ROOM = 30;
const SELECTION_WIDTH = 30;
/** What the identity column makes room for in a nested table: the chevron, its gap and two levels of indent. A deeper name is cut sooner. */
const NEST_ROOM = 52;
const NO_ROWS: never[] = [];
/** What holds text of its own to select in. */
const TEXT_FIELD =
  'input:not([type="checkbox"]), textarea, [contenteditable]:not([contenteditable="false"])';
/** The place of a row's box, or of a heading's: all of it is the box where the table says so. */
const BOX_PLACE = 'td[data-ov-kind="select"], [data-ov-box-place]';
/** Text that a person selects in a cell. */
const SELECTABLE = '[data-ov-selectable]:not([data-ov-selectable="none"])';
/** What opens a row by its name: the first link or button of the name's cell. */
const nameOf = (row: Element): HTMLElement | null =>
  row.querySelector<HTMLElement>(
    'td[data-ov-name] :is(a[href], button:not([aria-haspopup], [aria-expanded]))',
  );
/** What `count` row buttons add to the column of the menu button: 24 px and a gap of 4 for each. */
const buttonsRoom = (count: number) => count * 28;

/** The narrowest the columns go while a table still fits: what a fixed one declares, and the least text of the others with its cell's insets. */
function leastWidth<TRow>(columns: ReadonlyArray<DataTableColumn<TRow>>): number {
  return columns.reduce(
    (total, column) =>
      total +
      (column.fit === 'fixed' ? (column.width ?? 0) : FIT_FLOOR[column.fit] + 2 * CELL_INSET),
    0,
  );
}

// By column and row: a cell is a function of its row alone, and each patch of a live list measures all its rows again.
const cellWords = new WeakMap<WeakKey, WeakMap<WeakKey, ReturnType<typeof drawnWords>>>();

/** The words of a cell that may be out of view. One that fails says none here: it is the row's to fail, where it is drawn. */
function readCell<TRow>(column: DataTableColumn<TRow>, row: TRow) {
  try {
    return drawnWords(column.cell(row));
  } catch {
    return '';
  }
}

function wordsOfCell<TRow>(column: DataTableColumn<TRow>, row: TRow) {
  if (typeof row !== 'object' || row === null) {
    return readCell(column, row);
  }

  let byRow = cellWords.get(column);
  if (byRow === undefined) {
    byRow = new WeakMap();
    cellWords.set(column, byRow);
  }

  let words = byRow.get(row);
  if (words === undefined) {
    words = readCell(column, row);
    byRow.set(row, words);
  }

  return words;
}

/** The columns drawn, in the form the fit takes; the selection column leads the table when there is one. */
function fitColumns<TRow>(
  columns: ReadonlyArray<DataTableColumn<TRow>>,
  hasSelection: boolean,
  menu: 'none' | 'own' | 'shared',
  sortable: boolean,
  widths: DataTableLayout['widths'],
  buttons: number,
  identity: number,
  readsCells: boolean,
): Array<FitColumn<SortedRow<TRow>>> {
  // The fit samples the sorted rows (the rows in view are rows of the sorted order); a column reads its text from the caller's row.
  const declared: Array<FitColumn<SortedRow<TRow>>> = columns.map((column, index) => {
    const sorts = sortable && column.sortKey !== undefined;
    const trailing = menu !== 'own' && endsRow(columns, index, sortable);
    // What stands at the end of its cell or sorts by size is a number or an age, whose width is what it needs.
    const says =
      !trailing &&
      column.hideHeader !== true &&
      column.align !== 'end' &&
      column.sortKind !== 'number';
    return {
      id: column.id,
      // What the fit remembers about the column is kept under the caller's column, not under this one, which the next list makes again.
      source: column,
      kind: column.fit,
      // A hidden word takes no room: the planner keeps a column no narrower than its header text, and a word that is not drawn is not text.
      header: column.hideHeader === true && !sorts ? '' : column.header,
      sortable: sorts,
      // The row's commands make room for the menu button that stands with them.
      width:
        menu === 'shared' && trailing && column.width !== undefined
          ? column.width + MENU_ROOM + buttonsRoom(buttons)
          : column.width,
      user: widthGiven(widths, column, trailing),
      draws: !!column.head,
      // A header whose word is not drawn draws no mark either.
      mark: column.mark !== undefined && !(column.hideHeader === true && !sorts),
      lead: index === identity ? (column.lead ?? 0) + NEST_ROOM : column.lead,
      trail: column.trail,
      trailing,
      // One with no word, a mark or a switch, is no wider than it says while another is there.
      locked: column.resizable === false || (column.hideHeader === true && !trailing),
      words: column.fit === 'fixed' && says,
      guessed: column.text === undefined,
      // A column of words that gives no text sorts by its words.
      text: (item: SortedRow<TRow>) => {
        if (column.text !== undefined || !says) {
          return column.text?.(item.original) ?? '';
        }

        // One that does neither has the words its cells draw.
        if (column.sortKey === undefined) {
          return readsCells && column.fit !== 'fixed' ? wordsOfCell(column, item.original) : '';
        }

        // The row's own copy of the key: a new order of the same rows is measured again, and must not read every key again.
        const key = item.getValue ? item.getValue(column.id) : column.sortKey(item.original);
        return typeof key === 'string' ? key : '';
      },
      tail:
        column.keepEnd === undefined
          ? undefined
          : (item: SortedRow<TRow>) => column.keepEnd?.(item.original) ?? 0,
    };
  });
  const led: Array<FitColumn<SortedRow<TRow>>> = hasSelection
    ? [
        {
          id: 'selection',
          kind: 'fixed',
          header: '',
          sortable: false,
          width: SELECTION_WIDTH,
          utility: true,
          text: () => '',
        },
        ...declared,
      ]
    : declared;
  return menu === 'own'
    ? [
        ...led,
        {
          id: 'row-menu',
          kind: 'fixed',
          header: '',
          sortable: false,
          width: 46 + buttonsRoom(buttons),
          trailing: true,
          text: () => '',
        },
      ]
    : led;
}

/** `data-ov-scrolled` for each set of scrolled axes (bit 1 sideways, bit 2 down): a word list the stylesheet reads with `~=`. */
const SCROLLED_AXES = [undefined, 'inline', 'block', 'inline block'] as const;

/** Which way a region is scrolled: 1 sideways, 2 down, and 4 where the far side is reached, so no column is behind that edge. */
function scrolledOf({ scrollLeft, scrollTop, scrollWidth, clientWidth }: HTMLElement): number {
  // A region that reads right to left counts its sideways scroll downwards from 0.
  const across = Math.abs(scrollLeft);
  return (
    (across > 0 ? 1 : 0) |
    (scrollTop > 0 ? 2 : 0) |
    (across > 0 && across >= scrollWidth - clientWidth - 1 ? 4 : 0)
  );
}

/**
 * A table of rows: a named scroll region holding a native table, with a sticky header, sortable columns, an optional selection column and
 * rows that are mounted only while they are in view. The controls in the rows are one Tab stop (`useRowTabStop`), and the arrows move between them (`useRowArrows`). It is built on TanStack Table (the row model and the adaptive sort) and TanStack
 * Virtual (the window). Rows have one fixed height from the density tokens, and nothing in a row measures or subscribes: a patch to one
 * record renders one row, a click on a checkbox two at most, hover none, and the table has one click handler however many rows it holds.
 * Column widths come from `TableFit`: declared widths, plus a sampled measurement for text columns, and the widths of the person's `layout`.
 * A table that is given `onLayoutChange` ends each column the person may size in a resize handle: a drag renders no row and commits once, at the release (`resize.ts`).
 * It also lets the person drag a header to another place between the identity and the trailing commands: the drag moves that header alone, renders no row and commits nothing, and the release tells
 * the owner the whole next order once (`headerReorder.ts`).
 * The `layout` also chooses which of the declared columns are drawn and in what order; a column that is not drawn never mounts, and the
 * row model still has it, so a table sorted by a column the person hid stays in that order. Props are closed: no `className`, no `style`;
 * `data-*` passes through.
 * @category Tables & lists
 */
export function DataTable<TRow>({
  label,
  initialFit,
  rows,
  getRowKey,
  columns,
  layout,
  onLayoutChange,
  lines = 1,
  sort,
  onSortChange,
  selection,
  onRowActivate,
  onRowFocus,
  rowsAreImmutable = false,
  maxHeight,
  rowMenu,
  rowMenuKey,
  rowMenuLabel,
  rowMenuShown = 'near',
  rowButtons,
  pending = false,
  pendingRows,
  current,
  rowGlyph,
  keepTop,
  groupStart,
  isSection,
  nest,
  onDrawnRows,
  handle,
  ...rest
}: DataTableProps<TRow>) {
  const regionRef = useRef<HTMLDivElement>(null);
  const probeRef = useRef<HTMLSpanElement>(null);
  useRowTabStop(regionRef, nest !== undefined);
  // Which axes the region is scrolled on, as bits (1 sideways, 2 down): the pinned edge's line shows by it.
  const [scrolled, setScrolled] = useState(0);
  const scrolledRef = useRef(0);
  const pressedRef = useRef(false);
  // The chosen row as it was before the press: what Shift and Command go on from.
  const beforeRef = useRef<string | undefined>(undefined);
  // A cell press can leave the region itself focused. Keep the exact row for that fallback and a dialog's focus return.
  const pressedElementRef = useRef<Element | null>(null);
  const pressedRowRef = useRef<SortedRow<TRow> | undefined>(undefined);
  const restoringRegion = useRef(false);

  // The row model gets every column that is declared, the fit and the parts only the ones that are drawn.
  const flat = useRowModel({
    rows: nest === undefined ? rows : NO_ROWS,
    getRowKey,
    columns,
    sort,
    rowsAreImmutable,
  });
  const nested = useNestRows({ rows, nest, getRowKey, columns, sort, rowsAreImmutable });
  const sorted: ReadonlyArray<SortedRow<TRow>> = nested ?? flat;
  const chosen = useVisibleColumns(columns, layout);
  const rowHeight = useMeasure(
    probeRef,
    heightOf,
    lines === 2 ? TWO_LINES : rowGlyph === 20 ? TILE_LINE : ONE_LINE,
  );
  const width = useMeasure(regionRef, widthOf, initialFit?.width ?? 0);
  const viewHeight = useMeasure(regionRef, viewHeightOf, 0);
  const beside =
    (selection === undefined ? 0 : SELECTION_WIDTH) +
    (rowMenu === undefined || rowMenuLabel === undefined
      ? 0
      : MENU_ROOM + buttonsRoom(rowButtons?.items.length ?? 0));
  const tight = width > 0 && beside + leastWidth(chosen) > width;
  const visible = useMemo(
    () =>
      tight && chosen.some((column) => column.givesWay)
        ? chosen.filter((column) => !column.givesWay)
        : chosen,
    [tight, chosen],
  );
  // One visible row plus overscan covers a short list. Draw it directly but
  // keep observing the viewport so a burst of rows needs no second commit.
  const count = sorted.length;
  const small = count <= OVERSCAN + 1;
  const windowed = useVirtualRows({
    count: small ? 0 : count,
    getScrollElement: () => regionRef.current,
    rowHeight,
    overscan: OVERSCAN,
    rangeStep: RANGE_STEP,
    anticipate: true,
  });
  const items = small ? undefined : windowed.items;
  useKeepTop(regionRef, nested === undefined ? sorted : undefined, rowHeight, keepTop);
  const { choice, choose } = useChoice(current);
  const flatKeys = useFlatKeys(regionRef, nested === undefined ? sorted : undefined, {
    rowHeight,
    choice,
    choose,
    passes: isSection,
  });
  const { keysRef, scrollTopRef } = useNestView(regionRef, nested, {
    rowHeight,
    order: `${sort?.column ?? ''} ${sort?.direction ?? ''}`,
    nest,
    activatable: onRowActivate !== undefined,
    opens: (row) => nameOf(row) !== null,
    ticks: selection?.keys === 'space',
  });
  useReveal(handle, regionRef, probeRef, sorted, rowHeight, keysRef);
  const keysOf = useCallback(() => keysRef.current ?? flatKeys.current, [keysRef, flatKeys]);
  useRowArrows(regionRef, keysOf);
  // A nested table keeps the place of its focus itself (`useNestView`).
  useRowFocusKept(regionRef, nested === undefined ? sorted : NO_ROWS, flatKeys);
  useDrawnRows(onDrawnRows, sorted, items, nested);
  // What a row is called: the identity, or the first column where the table names none. In a nested table it draws the chevron and the indent.
  const name = Math.max(
    0,
    visible.findIndex((column) => column.fit === 'id'),
  );
  const identity = nested === undefined ? -1 : name;

  const hasSelection = selection !== undefined;
  const menuLabel = rowMenu === undefined ? undefined : rowMenuLabel;
  const hasMenu = menuLabel !== undefined;
  const buttons =
    hasMenu && rowButtons !== undefined && rowButtons.items.length > 0 ? rowButtons : undefined;
  const buttonCount = buttons?.items.length ?? 0;
  const placeholder = pending && sorted.length === 0;
  // The selection is unavailable for a reason: its column stays, its checkboxes say why and do nothing. A blank reason is no reason, as a command reads its own.
  const reasonId = useId();
  const unavailable = selection?.disabledReason;
  const selectReason =
    unavailable !== undefined && unavailable.trim() !== '' ? unavailable : undefined;
  const canSort = onSortChange !== undefined;
  // Rows that end in their own commands keep the menu button in the same cell, so that all of them stay at the end edge.
  const sharesMenu = hasMenu && endsRow(visible, visible.length - 1, canSort);
  const widths = layout?.widths;
  // The measurement asks every row for its text, and no cell is asked for a heading.
  const readsCells = sorted.length <= CELLS_READ && nest?.heading === undefined;
  const fitted = useMemo(
    () =>
      fitColumns(
        visible,
        hasSelection,
        sharesMenu ? 'shared' : hasMenu ? 'own' : 'none',
        canSort,
        widths,
        buttonCount,
        identity,
        readsCells,
      ),
    [
      visible,
      hasSelection,
      hasMenu,
      sharesMenu,
      canSort,
      widths,
      buttonCount,
      identity,
      readsCells,
    ],
  );
  const first = items?.[0];
  const last = items?.at(-1);
  const { plan, inputs } = useTableFit({
    columns: fitted,
    rows: sorted,
    window:
      first === undefined || last === undefined
        ? undefined
        : { first: first.index, last: last.index },
    available: width,
    scope: regionRef,
    epoch: rowHeight,
    initialFit,
  });
  // A handle on the end edge of each column the person may size, and only where the table can keep what they do. A drag runs outside React and the keys of a handle do not
  // drag: the controller reads what the last commit drew from a ref (`useResize`), so nothing here depends on it.
  const resizing = onLayoutChange !== undefined;
  const sizable = useMemo(
    () =>
      resizing
        ? visible.map(
            (column, index) => column.resizable !== false && !endsRow(visible, index, canSort),
          )
        : undefined,
    [visible, canSort, resizing],
  );
  const { table: resizeRef, status: statusRef } = useResize({
    declared: columns,
    columns: visible,
    lead: hasSelection ? 1 : 0,
    inputs,
    plan,
    available: width,
    layout,
    onLayoutChange,
  });
  // A header the person may move, where the table can keep the order: the drag is the header row's own and the table holds nothing of it (`headerReorder.ts`).
  const reorder = useMemo(
    () =>
      onLayoutChange === undefined ? undefined : headerReorder(columns, layout, onLayoutChange),
    [columns, layout, onLayoutChange],
  );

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

  // Only a table with a column that draws its own header tells its widths: what stands in such a column reads them.
  const drawsWidths = useMemo(
    () =>
      visible.some((column) => !!column.head)
        ? new Map(fitted.map((column, slot) => [column.id, plan.widths[slot] ?? 0]))
        : undefined,
    [visible, fitted, plan.widths],
  );

  const emRef = useRef<HTMLSpanElement>(null);
  const stemCuts = useStemCuts(
    regionRef,
    emRef,
    visible,
    sorted,
    nested,
    identity,
    hasSelection ? 1 : 0,
    // There are cells to read: not while the table is pending, nor before the window has its first rows, nor without a width.
    width > 0 && !placeholder && (items === undefined || items.length > 0),
  );

  const offset = (slot: number) => `${plan.offsets[slot] ?? 0}px`;
  // Another width of the table or of its columns moves the far side with no scroll: at the end of a table that then narrows, columns are behind that edge again.
  useLayoutEffect(() => {
    const region = regionRef.current;
    const next = region === null ? 0 : scrolledOf(region);
    if (region !== null && next !== scrolledRef.current) {
      scrolledRef.current = next;
      setScrolled(next);
    }
  }, [width, plan.total]);

  // What the pinned columns cover at each edge, while the table scrolls. The browser scrolls a focused control into the region, and only a scroll padding keeps it from stopping under them.
  const lastPinned = plan.scroll ? plan.pinned.lastIndexOf(true) : -1;
  const coverStart =
    lastPinned < 0 ? 0 : (plan.offsets[lastPinned] ?? 0) + (plan.widths[lastPinned] ?? 0);
  const coverEnd = plan.end < 0 ? 0 : (plan.widths[plan.end] ?? 0);

  const reportRowFocus = (
    region: HTMLDivElement,
    target: EventTarget,
    from?: EventTarget | null,
  ) => {
    if (onRowFocus === undefined || !(target instanceof Element) || !region.contains(target)) {
      return;
    }

    // Mousedown is a new interaction. A dialog can already be closed or removed when it sends focus back.
    const fromPress = from === undefined;
    const restoring =
      restoringRegion.current &&
      (viewportFocus(region.ownerDocument, from) ||
        (from instanceof Element &&
          from.closest('dialog, [role="dialog"][aria-modal="true"]') !== null));
    restoringRegion.current = false;
    const pressed = pressedRef.current;
    const fallback = target === region;
    const keep = fallback && !fromPress && (pressed || restoring);
    const element = keep ? pressedElementRef.current : target.closest('tr[data-ov-index]');
    // Only a row of this table supplies evidence, never a nested table's index or an unmounted row.
    const row =
      element?.parentElement?.parentElement?.parentElement === region
        ? sorted[Number(element.getAttribute('data-ov-index'))]
        : undefined;
    const previous = pressedRowRef.current;
    if (
      !fromPress &&
      (pressed || keep) &&
      element === pressedElementRef.current &&
      row !== undefined &&
      row.id === previous?.id &&
      Object.is(row.original, previous.original)
    ) {
      return;
    }

    const focused = fallback ? undefined : row;
    pressedElementRef.current = pressed && focused !== undefined ? element : null;
    pressedRowRef.current = pressed ? focused : undefined;
    if (nested === undefined || focused === undefined) {
      onRowFocus(focused?.original, focused?.id);
    } else {
      const place = nested[Number(element!.getAttribute('data-ov-index'))];
      onRowFocus(focused.original, focused.id, place?.up?.original);
    }
  };

  const onRegionBlur = (event: FocusEvent<HTMLDivElement>) => {
    const { currentTarget: region, target, relatedTarget: next } = event;
    if (
      target !== region ||
      pressedElementRef.current === null ||
      (next instanceof Node && region.contains(next))
    ) {
      return;
    }

    // showModal may blur the now-inert table before focus reaches a control in the dialog.
    restoringRegion.current = viewportFocus(region.ownerDocument, next)
      ? region.ownerDocument.querySelector(OPEN_DIALOG) !== null
      : next instanceof Element && next.closest(OPEN_DIALOG) !== null;
    if (!restoringRegion.current) {
      pressedElementRef.current = null;
      pressedRowRef.current = undefined;
    }
  };

  // A press gives its control the focus in the same task as its mousedown, so the flag lasts that long: a table that moves under the pointer loses the click, and `:focus-visible` does not tell a press from a key on a text field.
  const onPress = (event: MouseEvent<HTMLDivElement>) => {
    const target = event.target as Element;
    beforeRef.current = choice;
    // A Shift press takes rows, not the text between the two presses. The row takes the focus all the same.
    if (
      event.shiftKey &&
      target.closest(selection === undefined ? BOX_PLACE : 'tbody') !== null &&
      target.closest(TEXT_FIELD) === null
    ) {
      event.preventDefault();
      const row = target.closest<HTMLElement>('tr[data-ov-index]');
      if (row !== null) {
        focusAcross(event.currentTarget, row);
      }
    }

    pressedRef.current = true;
    setTimeout(() => {
      pressedRef.current = false;
    });
    reportRowFocus(event.currentTarget, event.target);
  };

  // WebKit counts a control inside the region as in view while a pinned column covers it, so a control that takes the focus is moved clear of the pins by hand, as the scroll padding does where an engine honours it.
  // The region itself has no place to be moved to, the controls of a pinned cell are the pins, and a press is left alone: none of them is scrolled. WebKit scrolls to a whole pixel, so the shift that clears the end pin is rounded up, or a fraction of the control stays under it.
  const onFocus = (event: FocusEvent<HTMLDivElement>) => {
    const { currentTarget: region, target } = event;
    // A row of a nested table is as wide as the table: there is nowhere to move it to.
    if (
      pressedRef.current ||
      coverStart + coverEnd === 0 ||
      target === region ||
      !(target instanceof Element) ||
      target.tagName === 'TR' ||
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

  const headingOf = nest?.heading;
  const childrenOf = nest?.children;
  const selectable = selection?.selectable;
  const below = useMemo<Below<TRow> | undefined>(
    () =>
      headingOf === undefined || childrenOf === undefined
        ? undefined
        : { getRowKey, children: childrenOf, heading: headingOf, selectable },
    [getRowKey, childrenOf, headingOf, selectable],
  );
  // The heading that holds a name field.
  const [editing, setEditing] = useState<string | undefined>(undefined);
  const range = useRowRange(
    regionRef,
    sorted,
    selection,
    selectReason === undefined,
    sort,
    below,
    keysRef,
  );
  const { pick, several } = range;

  // Opens a row: what the owner says, else what a press on its name does.
  const activate = useCallback(
    (row: TRow, event: MouseEvent<HTMLElement>, element: Element) => {
      if (onRowActivate === undefined) {
        nameOf(element)?.click();
      } else {
        onRowActivate(row, event);
      }
    },
    [onRowActivate],
  );
  const boxes = selection?.boxes ?? 'near';
  // Something is selected, and a press on a row then ticks it.
  const pressTicks = selection?.press === 'row' && selection.selected.size > 0;
  const open = nest?.open;
  const onOpenChange = nest?.onOpenChange;
  const onBodyClick = useCallback(
    (event: MouseEvent<HTMLTableSectionElement>) => {
      const target = event.target;
      if (event.defaultPrevented || !(target instanceof Element)) {
        return;
      }

      const element = target.closest('tr[data-ov-index]');
      const line =
        element === null ? undefined : sorted[Number(element.getAttribute('data-ov-index'))];
      const original = line?.original;
      if (element === null || original === undefined || !event.currentTarget.contains(element)) {
        return;
      }

      // The chevron is the pointer's way to open a row (the keys are the row's own), and never an activation.
      const chevron = target.closest('[data-ov-toggle]');
      if (chevron !== null && element.contains(chevron) && open !== undefined) {
        onOpenChange?.(toggled(open, line!.id));
        return;
      }

      const control = target.closest(INTERACTIVE);
      const index = Number(element.getAttribute('data-ov-index'));
      // The row's own checkbox is the one control the table handles: one handler for every row's. With Shift its cell is the box too, and opens nothing.
      if (
        control?.hasAttribute('data-ov-select') === true ||
        ((event.shiftKey || boxes === 'near') && target.closest(BOX_PLACE) !== null)
      ) {
        pick(index, event.shiftKey);
        return;
      }

      // The row of a nested table is focusable itself: that is not a control of it.
      if (control !== null && control !== element && element.contains(control)) {
        // One handler for every row's buttons, as for every row's checkbox.
        const pressed = control.getAttribute('data-ov-row-button');
        if (
          pressed !== null &&
          control instanceof HTMLElement &&
          control.getAttribute('aria-disabled') !== 'true'
        ) {
          buttons?.onPress(original, pressed, control);
        }

        return;
      }

      if (below?.heading(original) !== undefined) {
        // Only a row that has rows below it says whether it is open. The words of a refused name are no part of what folds it.
        if (
          target.closest('[data-ov-part="heading-field"]') === null &&
          open !== undefined &&
          element.hasAttribute('aria-expanded')
        ) {
          onOpenChange?.(toggled(open, line!.id));
        }

        return;
      }

      if (keysOf()?.entering === true) {
        activate(original, event, element);
      } else if (pressTicks) {
        pick(index, event.shiftKey);
      } else if (event.shiftKey || event.metaKey || event.ctrlKey) {
        several(
          index,
          sorted.findIndex((row) => row.id === beforeRef.current),
          event.shiftKey,
        );
      }
    },
    [
      sorted,
      pick,
      several,
      activate,
      buttons,
      open,
      onOpenChange,
      boxes,
      pressTicks,
      below,
      keysOf,
    ],
  );
  // The first press of the two chose the row. A word that can be selected is what a double click selects.
  const onBodyDoubleClick = useCallback(
    (event: MouseEvent<HTMLTableSectionElement>) => {
      const target = event.target as Element;
      const element = target.closest('tr[data-ov-index]');
      const original =
        element === null
          ? undefined
          : sorted[Number(element.getAttribute('data-ov-index'))]?.original;
      const control = target.closest(INTERACTIVE);
      if (
        event.defaultPrevented ||
        event.shiftKey ||
        event.metaKey ||
        event.ctrlKey ||
        pressTicks ||
        element === null ||
        original === undefined ||
        (control !== null && control !== element && element.contains(control)) ||
        target.closest(`${BOX_PLACE}, [data-ov-toggle], ${SELECTABLE}`) !== null ||
        below?.heading(original) !== undefined ||
        isSection?.(original) === true
      ) {
        return;
      }

      activate(original, event, element);
    },
    [sorted, activate, pressTicks, below, isSection],
  );

  const { totalSize } = windowed;
  const places = useMemo(
    () =>
      bandPlaces(
        sorted.length,
        below === undefined
          ? undefined
          : (index) =>
              nested?.[index]?.loading !== true &&
              below.heading(sorted[index]!.original) !== undefined,
      ),
    [sorted, nested, below],
  );
  const bandsBelow = placeholder ? [] : bandsAfter(places, sorted.length, rowHeight, viewHeight);
  const body = useMemo(
    () => (
      <TableBody
        rows={sorted}
        items={items}
        totalSize={totalSize}
        rowHeight={rowHeight}
        columns={visible}
        selection={selection}
        reason={selectReason}
        reasonId={reasonId}
        pins={pins}
        menu={rowMenu}
        menuLabel={menuLabel}
        menuKey={rowMenuKey}
        sharesMenu={sharesMenu}
        buttons={buttons}
        groupStart={sort === undefined ? groupStart : undefined}
        isSection={isSection}
        span={fitted.length}
        placeholder={placeholder}
        placeholderRows={pendingRows}
        current={current}
        choice={choice}
        nest={nested}
        name={name}
        identity={identity}
        below={below}
        places={places}
        editing={editing}
        onEditing={setEditing}
        onClick={onBodyClick}
        onDoubleClick={onBodyDoubleClick}
      />
    ),
    [
      nested,
      name,
      identity,
      sorted,
      items,
      totalSize,
      rowHeight,
      visible,
      selection,
      selectReason,
      reasonId,
      pins,
      rowMenu,
      menuLabel,
      rowMenuKey,
      sharesMenu,
      buttons,
      sort,
      groupStart,
      isSection,
      fitted.length,
      placeholder,
      pendingRows,
      current,
      choice,
      below,
      places,
      editing,
      setEditing,
      onBodyClick,
      onBodyDoubleClick,
    ],
  );

  // Moving the body window changes none of the header controls or their drag bindings.
  const header = useMemo(
    () => (
      <TableHeader
        columns={visible}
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
        sizable={sizable}
        reorder={reorder}
        menu={hasMenu && !sharesMenu}
      />
    ),
    [
      visible,
      selection,
      selectReason,
      reasonId,
      sort,
      onSortChange,
      pins,
      sizable,
      reorder,
      hasMenu,
      sharesMenu,
    ],
  );

  return (
    <div
      {...dataAttributes(rest)}
      ref={regionRef}
      className={styles.region}
      role="region"
      aria-label={label}
      data-ov-area="list"
      data-ov-scroll-region=""
      data-ov-scrolls="view"
      data-ov-chooser=""
      tabIndex={0}
      data-ov-lines={lines}
      data-ov-glyph={rowGlyph}
      data-ov-nest={nest === undefined ? undefined : ''}
      data-ov-headings={below === undefined ? undefined : ''}
      data-ov-boxes={
        selection !== undefined && boxes === 'near'
          ? selection.selected.size > 0
            ? 'all'
            : 'near'
          : undefined
      }
      data-ov-menus={rowMenuShown === 'near' && rowMenuLabel !== undefined ? 'near' : undefined}
      data-ov-ticked={(selection?.selected.size ?? 0) > 0 ? '' : undefined}
      style={{
        '--_max-height': maxHeight === undefined ? undefined : `${maxHeight}px`,
        '--_cover-start': coverStart === 0 ? undefined : `${coverStart}px`,
        '--_cover-end': coverEnd === 0 ? undefined : `${coverEnd}px`,
        '--_heading-width': below !== undefined && plan.scroll ? `${width}px` : undefined,
      }}
      data-ov-scrolled={SCROLLED_AXES[scrolled & 3]}
      onScroll={(event) => {
        // Only a change is state: a scroll event that leaves it as it is must not ask React to render, because a same-value update on a
        // fiber that has just rendered still costs one render (the table counted two commits for every window change).
        scrollTopRef.current = event.currentTarget.scrollTop;
        const next = scrolledOf(event.currentTarget);
        if (next !== scrolledRef.current) {
          scrolledRef.current = next;
          setScrolled(next);
        }
      }}
      onFocusCapture={(event) => {
        // The table's own move to the region is no one leaving a row.
        if (keysOf()?.parking === true) {
          return;
        }

        const region = event.currentTarget;
        const row = event.target.closest('tr[data-ov-index]');
        const line =
          row?.parentElement?.parentElement?.parentElement === region
            ? sorted[Number(row.getAttribute('data-ov-index'))]
            : undefined;
        if (line !== undefined && isSection?.(line.original) !== true) {
          choose(line.id);
        }

        reportRowFocus(region, event.target, event.relatedTarget);
      }}
      onBlurCapture={onRowFocus === undefined ? undefined : onRegionBlur}
      onFocus={onFocus}
      onKeyDown={range.onKeyDown}
      onMouseDownCapture={onPress}
    >
      <span ref={probeRef} className={styles.probe} aria-hidden="true" />
      {visible.some((column) => !!column.stem && column.text !== undefined) ? (
        <span ref={emRef} className={styles.em} aria-hidden="true" />
      ) : null}
      {placeholder ? (
        <span
          className={styles.hidden}
          role="status"
          aria-busy="true"
          aria-label={`Loading ${label}`}
        />
      ) : null}
      {selectReason === undefined ? null : (
        <span id={reasonId} hidden>
          {selectReason}
        </span>
      )}
      {resizing ? (
        <span ref={statusRef} className={styles.hidden} aria-live="polite" aria-atomic="true" />
      ) : null}
      {/* A soft shade at each edge that has columns behind it. It is of no height, so it takes no room. */}
      {plan.scroll && viewHeight > 0 ? (
        <div
          className={styles.shades}
          aria-hidden="true"
          style={{
            '--_table-width': `${plan.total}px`,
            '--_view-width': `${width}px`,
            '--_view-height': `${viewHeight}px`,
          }}
        >
          {/* A box as wide as the table, and in it one as wide as the region that stays put: WebKit holds a box in a region that reads right to left only within what holds it. */}
          <div className={styles.held}>
            {(scrolled & 1) === 0 ? null : <span className={styles.shade} data-ov-shade="start" />}
            {(scrolled & 4) !== 0 ? null : <span className={styles.shade} data-ov-shade="end" />}
          </div>
        </div>
      ) : null}
      <table
        ref={resizeRef}
        className={styles.table}
        style={{
          '--_table-width': `${plan.total}px`,
          '--_pin-0': offset(0),
          '--_pin-1': offset(1),
          '--_pin-2': offset(2),
          '--_pin-3': offset(3),
          '--_pin-4': offset(4),
        }}
        role={nest === undefined ? 'grid' : 'treegrid'}
        aria-label={label}
        aria-rowcount={sorted.length + 1}
        data-ov-fits={(scrolled & 1) === 0 && width > 0 && plan.total <= width ? '' : undefined}
        data-ov-loading={placeholder ? '' : undefined}
        data-ov-stem-group={visible.some((column) => column.stem !== undefined) ? '' : undefined}
      >
        <colgroup>
          {plan.widths.map((columnWidth, slot) => (
            <col
              key={fitted[slot]?.id ?? slot}
              className={styles.col}
              style={{ '--_width': `${columnWidth}px` }}
            />
          ))}
        </colgroup>
        {header}
        <StemDecisions.Provider value={stemCuts}>
          <InTable.Provider value>
            {drawsWidths === undefined ? (
              body
            ) : (
              <ColumnWidths.Provider value={drawsWidths}>{body}</ColumnWidths.Provider>
            )}
          </InTable.Provider>
        </StemDecisions.Provider>
      </table>
      {bandsBelow.length === 0 ? null : (
        <div
          className={styles.below}
          data-ov-part="bands"
          aria-hidden="true"
          style={{ '--_rows': sorted.length, '--_table-width': `${plan.total}px` }}
        >
          {bandsBelow.map((at) => (
            <span key={at} className={styles.band} style={{ '--_at': at }} />
          ))}
        </div>
      )}
    </div>
  );
}
