import {
  memo,
  useDeferredValue,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ClipboardEvent,
  type FocusEvent,
  type KeyboardEvent,
  type MouseEvent,
  type ReactElement,
  type UIEvent,
} from 'react';
import { press, stopOf, toggled, typeahead } from '../../tree';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { isTyping, TYPING_MS, type Typed } from '../../shared/typeahead';
import { createMatcher, Highlight, type Matcher } from '../Highlight';
import { Icon } from '../Icon';
import { SensitiveValue } from '../SensitiveValue';
import { menuTrigger, useMenu, type MenuItem } from '../Menu';
import { SearchField } from '../SearchField';
import { tip } from '../TooltipHost';
import { rangeOf, scrollFor, topRowOf } from '../Tree/window';
import {
  admit,
  carryIds,
  cellsOf,
  clipText,
  columnsOf,
  fieldOf,
  flattenRows,
  hiddenIn,
  isGroup,
  labelOf,
  leafLine,
  lineText,
  markLimited,
  openToDepth,
  pathOf,
  pointerOf,
  rootsOf,
  searchOf,
  summaryText,
  tipText,
  typeText,
  valueText,
  viewOf,
  type ObjectCopy,
  type ObjectEntry,
  type ObjectField,
  type ObjectPath,
  type ObjectRow,
  type Snapshot,
  type View,
} from './model';
import styles from './ObjectTree.module.css';

export { concealedValue } from './model';
export type {
  ConcealedValue,
  ObjectCopy,
  ObjectField,
  ObjectKind,
  ObjectPath,
  ObjectTreeBudgets,
} from './model';

export type ObjectTreeProps = {
  /** What the object is ("Container settings"): the tree's name to a reader, and the name of a top-level array that is drawn as a table. */
  readonly label: string;
  /**
   * The value to draw: any JavaScript value. The tree reads it once, when it changes, into a snapshot of its own within `OBJECT_TREE_BUDGETS`, and never changes it
   * or reads it again. It reads own enumerable data members only and runs none of the value's code: a getter is drawn as `[accessor]`, a group that holds a group
   * above it as `[circular]`, and what is over a budget as `[not shown: N more]`. A Proxy runs its traps when it is read (no read of a Proxy can avoid them); a member
   * whose trap throws is drawn as `[unreadable]`. The read is kept for the value's identity: pass the same value until it changes (a new object on every render
   * reads it again on every render). A new value draws a new tree, keeping the groups that are open at the same paths.
   */
  readonly value: unknown;
  /**
   * The field model: what is known of the field at a path, or `undefined` where nothing is. Array positions in the path are numbers, so a model written for "any element" ignores them. Keep the function stable: a new one draws the tree again.
   * Absent, the tree draws values only. Given, a field it describes shows its type, its tip (description and choices), a mark when it is required and a lock when it is read-only, and a field it does not describe carries a quiet mark.
   */
  readonly field?: ((path: ObjectPath) => ObjectField | undefined) | undefined;
  /** The words a row says in place of its member's name, or `undefined` for the name. Paths and copies are of the names. Keep the function stable. */
  readonly labelOf?: ((path: ObjectPath) => string | undefined) | undefined;
  /** A person asked to copy a path or a value (the row's menu, or the copy key on a focused row). The kit reaches no clipboard: the caller writes `text` to it. */
  readonly onCopy: (copy: ObjectCopy) => void;
  /** The groups this many levels from the top start open (default 1: the first level of groups). 0: all closed. */
  readonly expandDepth?: number | undefined;
  /** Draw the search field above the tree (default). `false`: the caller has its own place for a search. */
  readonly search?: boolean | undefined;
  /** `fill` (default): as tall as its place, scrolling inside, and only the rows in view are drawn when there are many. `content`: as tall as its rows, all drawn. */
  readonly height?: 'fill' | 'content' | undefined;
  /** `pane` (default): edge to edge in a pane that owns its edges. `bordered`: a box of its own with an edge and a radius. */
  readonly surface?: 'pane' | 'bordered' | undefined;
} & DataAttributes;

/** More rows than this on screen are windowed. */
const WINDOW_FROM = 200;

/** The height of a row when the document does not give one (the comfortable density's). */
const ROW_HEIGHT = 24;

const NONE: ReadonlySet<string> = new Set();

/** The time of a key press: read by a handler, never by a render. */
function clock(): number {
  return Date.now();
}

type RowProps = {
  readonly entry: ObjectEntry;
  readonly view: View;
  readonly level: number;
  readonly expandable: boolean;
  readonly expanded: boolean;
  readonly setSize: number;
  readonly position: number;
  readonly stop: boolean;
  readonly matcher: Matcher | undefined;
  readonly menu: string;
  /** The row holds the Tab stop and is outside the drawn window: its place, in rows from the window's first. */
  readonly outside: number | undefined;
};

/** What a cell or a value shows: a leaf's line, a group's count. */
const shownText = (entry: ObjectEntry): string =>
  isGroup(entry) ? summaryText(entry) : leafLine(entry).line;

/** What a screen reader says of a row: the name, then what the row shows of the value, then each fact it has about the field. */
function nameOf(entry: ObjectEntry, view: View, expanded: boolean, shown: boolean): string {
  const field = fieldOf(view, entry);
  const cells = cellsOf(view, entry);
  let words: string;
  if (cells !== undefined && entry.parent !== undefined) {
    const columns = columnsOf(view, entry.parent) ?? [];
    words = cells
      .flatMap((cell, index) =>
        cell === undefined ? [] : [`${columns[index] ?? ''}: ${shownText(cell)}`],
      )
      .join(', ');
  } else {
    const columns = expanded ? columnsOf(view, entry) : undefined;
    words =
      entry.kind === 'concealed'
        ? shown
          ? 'shown'
          : 'hidden'
        : columns === undefined
          ? shownText(entry)
          : `${summaryText(entry)}, columns ${columns.join(', ')}`;
  }

  const facts = [
    field?.required === true ? 'required' : undefined,
    typeText(field),
    field?.readOnly === true ? 'read-only' : undefined,
    view.describe !== undefined && field === undefined && entry.kind !== 'more'
      ? 'not in the schema'
      : undefined,
    field?.description === undefined ? undefined : clipText(field.description, 300),
  ];
  return [labelOf(view, entry), words, ...facts]
    .filter((part) => part !== undefined && part !== '')
    .join(', ');
}

/** The tip of a cell: its field's type and what the model says of it, or that the model does not describe it. */
function cellTip(view: View, cell: ObjectEntry): string | undefined {
  const field = fieldOf(view, cell);
  if (view.describe !== undefined && field === undefined) {
    return 'Not in the schema';
  }

  const lines = [typeText(field), tipText(field)].filter((line) => line !== undefined);
  return lines.length === 0 ? undefined : lines.join('\n');
}

/** The value of a row, in the part of the row that lines up from row to row. */
type ValueAreaProps = {
  readonly entry: ObjectEntry;
  readonly view: View;
  readonly expanded: boolean;
  readonly matcher: Matcher | undefined;
  readonly onShownChange: (shown: boolean) => void;
};

function ValueArea({
  entry,
  view,
  expanded,
  matcher,
  onShownChange,
}: ValueAreaProps): ReactElement {
  const cells = cellsOf(view, entry);
  if (cells !== undefined) {
    return (
      <span className={styles.cells} data-ov-part="cells" style={{ '--_columns': cells.length }}>
        {cells.map((cell, index) =>
          cell === undefined ? (
            <span key={index} className={styles.cell} data-ov-part="cell" data-ov-absent="" />
          ) : (
            <span
              key={index}
              className={styles.cell}
              data-ov-part="cell"
              data-ov-entry={cell.id}
              data-ov-kind={cell.kind}
              data-ov-undescribed={
                view.describe !== undefined && fieldOf(view, cell) === undefined ? '' : undefined
              }
              {...dataAttributes(tip(cellTip(view, cell)))}
            >
              {cell.secret === undefined ? (
                <Highlight text={shownText(cell)} matcher={matcher} />
              ) : (
                <SensitiveValue
                  label={labelOf(view, cell)}
                  reveal={cell.secret.reveal}
                  resetKey={cell.secret.resetKey}
                  code
                />
              )}
            </span>
          ),
        )}
      </span>
    );
  }

  const columns = expanded ? columnsOf(view, entry) : undefined;
  if (columns !== undefined) {
    return (
      <span
        className={styles.cells}
        data-ov-part="columns"
        aria-hidden="true"
        style={{ '--_columns': columns.length }}
      >
        {columns.map((column) => (
          <span key={column} className={styles.column} data-ov-part="column">
            <Highlight text={lineText(column)} matcher={matcher} />
          </span>
        ))}
      </span>
    );
  }

  const { secret } = entry;
  if (secret !== undefined) {
    return (
      <span className={styles.secret} data-ov-part="value" data-ov-kind={entry.kind}>
        <SensitiveValue
          label={labelOf(view, entry)}
          reveal={secret.reveal}
          resetKey={secret.resetKey}
          onShownChange={onShownChange}
          code
        />
      </span>
    );
  }

  if (!isGroup(entry)) {
    const { line, cut } = leafLine(entry);
    return (
      <span
        className={styles.value}
        data-ov-part="value"
        data-ov-kind={entry.kind}
        {...dataAttributes(tip(cut ? lineText(entry.text, 600) : undefined))}
      >
        <Highlight text={line} matcher={matcher} />
      </span>
    );
  }

  return (
    <span className={styles.value} data-ov-part="summary">
      {summaryText(entry)}
    </span>
  );
}

/**
 * One row. Every prop is a primitive or is kept until the value or the field model changes, and a row does not know where it is on screen (the rows are in the flow, after the padding of those that are scrolled away),
 * so it draws again only when it gains or loses the Tab stop, opens or closes, or is given other data: opening a group draws that group's row and the rows that appear under it.
 * The row that holds the Tab stop stays in the document when it is scrolled out of the window, set at its own place, so that the focus stays in the tree.
 */
const Row = memo(function Row({
  entry,
  view,
  level,
  expandable,
  expanded,
  setSize,
  position,
  stop,
  matcher,
  menu,
  outside,
}: RowProps): ReactElement {
  const field = fieldOf(view, entry);
  const type = typeText(field);
  const note = tipText(field);
  const [shown, setShown] = useState(false);
  return (
    <div
      {...menuTrigger(menu, entry.id, 'context')}
      role="treeitem"
      className={styles.row}
      aria-level={level}
      aria-setsize={setSize}
      aria-posinset={position}
      aria-expanded={expandable ? expanded : undefined}
      aria-label={nameOf(entry, view, expanded, shown)}
      tabIndex={stop ? 0 : -1}
      data-ov-part="row"
      data-ov-entry={entry.id}
      data-ov-index={typeof entry.segment === 'number' ? entry.segment : undefined}
      data-ov-depth={level - 1}
      data-ov-kind={entry.kind}
      data-ov-outside={outside === undefined ? undefined : ''}
      style={{ '--_depth': level - 1, '--_outside': outside }}
    >
      <span className={styles.disclosure} data-ov-part="disclosure" aria-hidden="true">
        {expandable ? <Icon name="chevron-right" size={12} /> : null}
      </span>
      <span
        className={styles.key}
        data-ov-part="key"
        data-ov-clip=""
        {...dataAttributes(tip(note))}
      >
        <Highlight text={labelOf(view, entry)} matcher={matcher} />
      </span>
      {field?.required === true ? (
        <span className={styles.required} data-ov-part="required" aria-hidden="true">
          *
        </span>
      ) : null}
      <ValueArea
        entry={entry}
        view={view}
        expanded={expanded}
        matcher={matcher}
        onShownChange={setShown}
      />
      {type === undefined ? null : (
        <span className={styles.type} data-ov-part="type" aria-hidden="true">
          {type}
        </span>
      )}
      {field?.readOnly === true ? (
        <span
          className={styles.mark}
          data-ov-part="read-only"
          aria-hidden="true"
          {...dataAttributes(tip('Read-only'))}
        >
          <Icon name="lock" size={12} />
        </span>
      ) : null}
      {view.describe !== undefined && field === undefined && entry.kind !== 'more' ? (
        <span
          className={styles.mark}
          data-ov-part="undescribed"
          data-ov-quiet=""
          aria-hidden="true"
          {...dataAttributes(tip('Not in the schema'))}
        >
          <Icon name="circle-help" size={12} />
        </span>
      ) : null}
    </div>
  );
});

/** Whether a row is the one the event came from, the row element, and its entry's id. */
function rowOf(event: {
  readonly target: EventTarget;
  readonly currentTarget: Element;
}):
  | { readonly element: HTMLElement; readonly own: boolean; readonly id: string | undefined }
  | undefined {
  const target = event.target as Element;
  const element = target.closest<HTMLElement>('[role="treeitem"]');
  return element === null || !event.currentTarget.contains(element)
    ? undefined
    : { element, own: element === target, id: element.getAttribute('data-ov-entry') ?? undefined };
}

/** The groups that are open and the row that holds the Tab stop, for one snapshot of the value. */
type Held = {
  readonly of: Snapshot;
  readonly open: ReadonlySet<string>;
  readonly stop: string | undefined;
};

/**
 * An object, as a tree of its fields: a name, then the value (a group says how many it holds), then what the field model knows (its type, a mark when it is required, a lock when it is read-only, a quiet mark when the model
 * has nothing to say of it). Groups open and close; the keys are the WAI-ARIA tree view's (Down and Up, Home and End, Right and Left to open, close and go in or out, `*` to open the siblings, a typed word to jump to the next
 * name that starts with it, Shift+F10 or the menu key for the row's menu, the copy key to copy the row's value). A search above the tree finds a name or a value anywhere in the object, opens the groups above each hit and
 * leaves out what did not hit. An array of objects whose field has list keys is drawn as a table: a column for each member that is a scalar (the list keys first, at most six), the names of the columns on the array's row,
 * and the other members of an element under its row. A value is one line, cut with `…` after 160 characters, with control and bidi formatting characters drawn as escapes; copying a value gives all of it, and copying a path
 * gives its JSON Pointer. The value may be any JavaScript value, untrusted: the tree reads it once into a snapshot of its own within `OBJECT_TREE_BUDGETS`, runs none of its code, and draws, searches and copies the snapshot.
 * Only the rows in view are in the document when there are many: ten thousand rows cost what sixty do. The part fetches nothing, keeps nothing between values and reaches no clipboard. Props are closed: no `className`,
 * no `style`; `data-*` passes through.
 * @category Tables & lists
 * @icon braces
 */
export function ObjectTree({
  label,
  value,
  field,
  labelOf: words,
  onCopy,
  expandDepth = 1,
  search = true,
  height = 'fill',
  surface = 'pane',
  ...rest
}: ObjectTreeProps): ReactElement {
  const viewport = useRef<HTMLDivElement>(null);
  const [rowHeight, setRowHeight] = useState(ROW_HEIGHT);
  const [inView, setInView] = useState(0);
  const [topRow, setTopRow] = useState(0);
  // Counts the moves asked for, so that the layout effect that makes them runs for one that changes nothing else.
  const [seek, setSeek] = useState(0);
  const typed = useRef<Typed | undefined>(undefined);
  const pending = useRef<string | undefined>(undefined);

  const snapshot = useMemo(() => admit(value), [value]);
  const view = useMemo(() => viewOf(field, label, words), [field, label, words]);
  const roots = useMemo(() => rootsOf(snapshot, view), [snapshot, view]);
  const [held, setHeld] = useState<Held>(() => ({
    of: snapshot,
    open: openToDepth(roots, view, expandDepth),
    stop: undefined,
  }));
  let current = held;
  if (held.of !== snapshot) {
    // A new value: the groups open at a path stay open, and the Tab stop stays on its path.
    current = {
      of: snapshot,
      open: carryIds(held.open, held.of, snapshot),
      stop: held.stop === undefined ? undefined : [...carryIds([held.stop], held.of, snapshot)][0],
    };
    setHeld(current);
  }

  const { open, stop: stopId } = current;
  const setOpen = (next: ReadonlySet<string>) => {
    setHeld((before) => ({ ...before, open: next }));
  };

  const setStopId = (next: string) => {
    setHeld((before) => ({ ...before, stop: next }));
  };

  const [query, setQuery] = useState('');
  const asked = useDeferredValue(query);
  const matcher = useMemo(
    () => (asked === '' ? undefined : (createMatcher(asked) as Matcher)),
    [asked],
  );
  const marker = useMemo(
    () => (matcher === undefined ? undefined : markLimited(matcher)),
    [matcher],
  );
  const found = useMemo(
    () => (matcher === undefined ? undefined : searchOf(snapshot, matcher, view)),
    [snapshot, matcher, view],
  );
  // A group the person closed while a search had it open stays closed until the search or the value changes.
  const [shut, setShut] = useState<{
    readonly of: Snapshot;
    readonly asked: string;
    readonly ids: ReadonlySet<string>;
  }>({ of: snapshot, asked: '', ids: NONE });
  const closed = shut.asked === asked && shut.of === snapshot ? shut.ids : NONE;
  const shown = useMemo(() => {
    if (found === undefined) {
      return open;
    }

    const ids = new Set([...open, ...found.opened]);
    for (const id of closed) {
      ids.delete(id);
    }

    return ids;
  }, [open, found, closed]);

  const rows = useMemo(() => flattenRows(roots, shown, view, found), [roots, shown, view, found]);
  const stop = useMemo(() => stopOf(rows, stopId, undefined), [rows, stopId]);
  const windowed = height === 'fill' && rows.length > WINDOW_FROM;
  const range = windowed ? rangeOf(rows.length, topRow, inView) : { start: 0, end: rows.length };
  const stopAt = useMemo(
    () => (windowed && stop !== undefined ? rows.findIndex((row) => row.id === stop) : -1),
    [windowed, rows, stop],
  );
  const outside =
    stopAt >= 0 && (stopAt < range.start || stopAt >= range.end) ? rows[stopAt] : undefined;
  const drawn = rows.slice(range.start, range.end);
  // The row that holds the Tab stop, outside the window, is drawn before or after it in the same list, so that it keeps its element when the window reaches it.
  const list =
    outside === undefined
      ? drawn
      : stopAt < range.start
        ? [outside, ...drawn]
        : [...drawn, outside];

  const rowById = (id: string | undefined): ObjectRow | undefined =>
    id === undefined ? undefined : rows.find((row) => row.id === id);

  const menu = useMenu((key) => {
    const row = rowById(key);
    if (row === undefined) {
      return null;
    }

    const entry = row.node;
    const path = pathOf(entry);
    const items: readonly MenuItem[] = [
      {
        kind: 'action',
        id: 'copy-path',
        label: 'Copy path',
        icon: 'copy',
        onSelect: () => {
          onCopy({ kind: 'path', text: pointerOf(path), path });
        },
      },
    ];
    if (entry.kind === 'concealed') {
      return items;
    }

    return [
      ...items,
      {
        kind: 'action' as const,
        id: 'copy-value',
        label: 'Copy value',
        icon: 'copy' as const,
        onSelect: () => {
          onCopy({ kind: 'value', text: valueText(entry), path, hidden: hiddenIn(entry) });
        },
      },
    ];
  });

  // The row height is the density's token; it changes when the document's density does. The view's height changes with its place.
  useLayoutEffect(() => {
    const element = viewport.current;
    if (element === null) {
      return undefined;
    }

    const measure = () => {
      const parsed = Number.parseFloat(getComputedStyle(element).getPropertyValue('--_row-height'));
      const next = Number.isFinite(parsed) && parsed > 0 ? parsed : ROW_HEIGHT;
      setRowHeight(next);
      setInView(Math.ceil(element.clientHeight / next) + 1);
      setTopRow(topRowOf(element.scrollTop, next));
    };

    measure();
    // A resize is measured on the next frame: measuring inside the observer changes the rows, which can add the scrollbar, which resizes what is observed.
    let frame = 0;
    const resize =
      typeof ResizeObserver === 'undefined'
        ? undefined
        : new ResizeObserver(() => {
            cancelAnimationFrame(frame);
            frame = requestAnimationFrame(measure);
          });
    resize?.observe(element);
    const density = new MutationObserver(measure);
    density.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ['data-ov-density'],
    });
    return () => {
      cancelAnimationFrame(frame);
      resize?.disconnect();
      density.disconnect();
    };
  }, []);

  // Gets to the row the keys chose: scrolls it whole into view, then focuses it once it is drawn (it may be outside the window until the scroll is seen).
  useLayoutEffect(() => {
    const goal = pending.current;
    const element = viewport.current;
    if (goal === undefined || element === null) {
      return;
    }

    const index = rows.findIndex((row) => row.id === goal);
    if (index < 0) {
      return;
    }

    const top = scrollFor(index, rowHeight, element.scrollTop, element.clientHeight);
    if (top !== element.scrollTop) {
      element.scrollTop = top;
      setTopRow(topRowOf(top, rowHeight));
    }

    const target = [...element.querySelectorAll<HTMLElement>('[role="treeitem"]')].find(
      (candidate) => candidate.getAttribute('data-ov-entry') === goal,
    );
    if (target !== undefined) {
      pending.current = undefined;
      target.focus({ preventScroll: true });
    }
  }, [rows, rowHeight, topRow, seek]);

  const go = (id: string) => {
    pending.current = id;
    setSeek((count) => count + 1);
    setStopId(id);
  };

  /** The open set as the person made it: opening and closing are made on what is on screen, which a search may have opened. */
  const changeOpen = (next: ReadonlySet<string>) => {
    if (found === undefined) {
      setOpen(next);
      return;
    }

    const opened = new Set(open);
    const shutNow = new Set(closed);
    for (const id of shown) {
      if (!next.has(id)) {
        opened.delete(id);
        shutNow.add(id);
      }
    }

    for (const id of next) {
      if (!shown.has(id)) {
        opened.add(id);
        shutNow.delete(id);
      }
    }

    setOpen(opened);
    setShut({ of: snapshot, asked, ids: shutNow });
  };

  const onClick = (event: MouseEvent<HTMLDivElement>) => {
    const row = rowById(rowOf(event)?.id);
    if (
      row !== undefined &&
      row.expandable &&
      (event.target as Element).closest('[data-ov-part="disclosure"]') !== null
    ) {
      changeOpen(toggled(shown, row.id));
    }
  };

  const onFocus = (event: FocusEvent<HTMLDivElement>) => {
    const hit = rowOf(event);
    const id = hit?.own === true ? hit.id : undefined;
    if (id !== undefined && id !== stopId) {
      setStopId(id);
    }
  };

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const hit = rowOf(event);
    const row = hit?.own === true ? rowById(hit.id) : undefined;
    if (row === undefined) {
      return;
    }

    if (event.key === '*' && !event.ctrlKey && !event.metaKey && !event.altKey) {
      const siblings = rows
        .filter((candidate) => candidate.parent === row.parent && candidate.expandable)
        .map((candidate) => candidate.id);
      changeOpen(new Set([...shown, ...siblings]));
      event.preventDefault();
      return;
    }

    const now = clock();
    if (isTyping(event, typed.current, now)) {
      const text =
        typed.current !== undefined && now - typed.current.at <= TYPING_MS
          ? `${typed.current.text}${event.key}`
          : event.key;
      typed.current = { text, at: now };
      const at = typeahead(rows, rows.indexOf(row), text, (entry) => labelOf(view, entry));
      const target = rows[at];
      if (target !== undefined) {
        go(target.id);
      }

      event.preventDefault();
      return;
    }

    if (event.ctrlKey || event.metaKey || event.altKey) {
      return;
    }

    const result = press(rows, shown, row.id, event.key);
    if (!result.handled) {
      return;
    }

    event.preventDefault();
    if (result.open !== shown) {
      changeOpen(result.open);
    }

    if (result.stop !== undefined && result.stop !== row.id) {
      go(result.stop);
    }
  };

  // The copy key on a focused row copies the row's value, unless the person has selected words to copy.
  const onCopyKey = (event: ClipboardEvent<HTMLDivElement>) => {
    const hit = rowOf(event);
    const row = hit?.own === true ? rowById(hit.id) : undefined;
    if (row !== undefined && window.getSelection()?.isCollapsed !== false) {
      event.preventDefault();
      onCopy({
        kind: 'value',
        text: valueText(row.node),
        path: pathOf(row.node),
        hidden: hiddenIn(row.node),
      });
    }
  };

  const onScroll = (event: UIEvent<HTMLDivElement>) => {
    setTopRow(topRowOf(event.currentTarget.scrollTop, rowHeight));
  };

  return (
    <div
      {...dataAttributes(rest)}
      className={styles.root}
      data-ov-part="object-tree"
      data-ov-height={height}
      data-ov-surface={surface}
      data-ov-area={surface === 'bordered' ? 'group' : undefined}
    >
      {search ? (
        <div className={styles.search} data-ov-part="search">
          <SearchField
            label={`Search ${label}`}
            size="row"
            value={query}
            onValueChange={setQuery}
            count={
              found === undefined
                ? undefined
                : `${String(found.hits)} ${found.hits === 1 ? 'match' : 'matches'}`
            }
          />
        </div>
      ) : null}
      <div
        ref={viewport}
        className={styles.viewport}
        role={rows.length === 0 ? 'none' : 'tree'}
        aria-label={rows.length === 0 ? undefined : label}
        data-ov-part="tree"
        onClick={onClick}
        onCopy={onCopyKey}
        onFocus={onFocus}
        onKeyDown={onKeyDown}
        onScroll={onScroll}
      >
        <div
          className={styles.canvas}
          role="presentation"
          data-ov-part="canvas"
          style={{ '--_total': rows.length, '--_start': range.start }}
        >
          <div className={styles.window} role="presentation" data-ov-part="window">
            {list.map((row) => (
              <Row
                key={row.id}
                entry={row.node}
                view={view}
                level={row.level}
                expandable={row.expandable}
                expanded={row.expanded}
                setSize={row.setSize}
                position={row.position}
                stop={row.id === stop}
                matcher={marker}
                menu={menu}
                outside={row === outside ? stopAt - range.start : undefined}
              />
            ))}
          </div>
        </div>
        {rows.length === 0 ? (
          <div className={styles.empty} data-ov-part="empty" role="status">
            {found === undefined ? 'Nothing to show' : 'Nothing matches'}
          </div>
        ) : null}
      </div>
    </div>
  );
}
