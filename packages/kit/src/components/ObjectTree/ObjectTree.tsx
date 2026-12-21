import { memo, useDeferredValue, useLayoutEffect, useMemo, useRef, useState, type ClipboardEvent, type FocusEvent, type KeyboardEvent, type MouseEvent, type ReactElement, type UIEvent } from 'react';
import { press, stopOf, toggled, typeahead } from '../../tree';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { isTyping, TYPING_MS, type Typed } from '../../shared/typeahead';
import { createMatcher, Highlight, type Matcher } from '../Highlight';
import { Icon } from '../Icon';
import { menuTrigger, useMenu, type MenuItem } from '../Menu';
import { SearchField } from '../SearchField';
import { tip } from '../TooltipHost';
import { rangeOf, scrollFor, topRowOf } from '../Tree/window';
import {
  clipText,
  flattenRows,
  openToDepth,
  rootsOf,
  scalarText,
  searchOf,
  summaryText,
  tipText,
  typeText,
  valueText,
  type Describe,
  type ObjectCopy,
  type ObjectEntry,
  type ObjectField,
  type ObjectPath,
  type ObjectRow,
  type ObjectValue,
} from './model';
import styles from './ObjectTree.module.css';

export type { ObjectCopy, ObjectField, ObjectKind, ObjectPath, ObjectValue } from './model';

export type ObjectTreeProps = {
  /** What the object is ("Container settings"): the tree's name to a reader, and the name of a top-level array that is drawn as a table. */
  readonly label: string;
  /** The object to draw. The tree reads it and never changes it; a new value draws a new tree, keeping the groups that are open at the same paths. */
  readonly value: ObjectValue;
  /**
   * The field model: what is known of the field at a path, or `undefined` where nothing is. Array positions in the path are numbers, so a model written for "any element" ignores them. Keep the function stable: a new one draws the tree again.
   * Absent, the tree draws values only. Given, a field it describes shows its type, its tip (description and choices), a mark when it is required and a lock when it is read-only, and a field it does not describe carries a quiet mark.
   */
  readonly field?: ((path: ObjectPath) => ObjectField | undefined) | undefined;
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
  readonly level: number;
  readonly expandable: boolean;
  readonly expanded: boolean;
  readonly setSize: number;
  readonly position: number;
  readonly stop: boolean;
  readonly described: boolean;
  readonly matcher: Matcher | undefined;
  readonly menu: string;
};

type Scalar = null | boolean | number | string;

const scalar = (value: ObjectValue | undefined): value is Scalar => value === null || typeof value !== 'object';

/** What a screen reader says of a row: the name, then what the row shows of the value, then each fact it has about the field. */
function nameOf(entry: ObjectEntry, described: boolean): string {
  const { field } = entry;
  const columns = entry.inCells === undefined ? [] : [...entry.inCells];
  let words: string;
  if (entry.cells !== undefined) {
    words = entry.cells.flatMap((cell, index) => (scalar(cell) ? [`${columns[index] ?? ''}: ${scalarText(cell)}`] : [])).join(', ');
  } else if (entry.columns !== undefined) {
    words = `${summaryText(entry.value)}, columns ${entry.columns.join(', ')}`;
  } else {
    words = scalar(entry.value) ? scalarText(entry.value) : summaryText(entry.value);
  }

  const type = typeText(field);
  const facts = [
    field?.required === true ? 'required' : undefined,
    type,
    field?.readOnly === true ? 'read-only' : undefined,
    described && field === undefined ? 'not in the schema' : undefined,
    field?.description === undefined ? undefined : clipText(field.description, 300),
  ];
  return [entry.key, words, ...facts].filter((part) => part !== undefined && part !== '').join(', ');
}

/** The value of a row, in the part of the row that lines up from row to row. */
function ValueArea({ entry, expanded, matcher }: { readonly entry: ObjectEntry; readonly expanded: boolean; readonly matcher: Matcher | undefined }): ReactElement {
  const { value } = entry;
  if (entry.cells !== undefined) {
    return (
      <span className={styles.cells} data-ov-part="cells" style={{ '--_columns': entry.cells.length }}>
        {entry.cells.map((cell, index) => (
          <span key={index} className={styles.cell} data-ov-part="cell" data-ov-kind={scalar(cell) ? (cell === null ? 'null' : typeof cell) : undefined}>
            {scalar(cell) ? <Highlight text={scalarText(cell)} matcher={matcher} /> : null}
          </span>
        ))}
      </span>
    );
  }

  if (entry.columns !== undefined && expanded) {
    return (
      <span className={styles.cells} data-ov-part="columns" aria-hidden="true" style={{ '--_columns': entry.columns.length }}>
        {entry.columns.map((column) => (
          <span key={column} className={styles.column} data-ov-part="column">
            {column}
          </span>
        ))}
      </span>
    );
  }

  if (scalar(value)) {
    const text = scalarText(value);
    const whole = typeof value === 'string' ? value : text;
    const cut = text.endsWith('…') && whole.length > text.length - 1;
    return (
      <span className={styles.value} data-ov-part="value" data-ov-kind={value === null ? 'null' : typeof value} {...dataAttributes(tip(cut ? clipText(whole, 600) : undefined))}>
        <Highlight text={text} matcher={matcher} />
      </span>
    );
  }

  return (
    <span className={styles.value} data-ov-part="summary">
      {summaryText(value)}
    </span>
  );
}

/**
 * One row. Every prop is a primitive or an entry that is kept until the value changes, and a row does not know where it is on screen (the rows are in the flow, after the padding of those that are scrolled away),
 * so it draws again only when it gains or loses the Tab stop, opens or closes, or is given other data: opening a group draws that group's row and the rows that appear under it.
 */
const Row = memo(function Row({ entry, level, expandable, expanded, setSize, position, stop, described, matcher, menu }: RowProps): ReactElement {
  const { field } = entry;
  const type = typeText(field);
  const note = tipText(field);
  return (
    <div
      {...menuTrigger(menu, entry.id, 'context')}
      role="treeitem"
      className={styles.row}
      aria-level={level}
      aria-setsize={setSize}
      aria-posinset={position}
      aria-expanded={expandable ? expanded : undefined}
      aria-label={nameOf(entry, described)}
      tabIndex={stop ? 0 : -1}
      data-ov-part="row"
      data-ov-id={entry.id}
      data-ov-depth={level - 1}
      data-ov-kind={entry.kind}
      style={{ '--_depth': level - 1 }}
    >
      <span className={styles.disclosure} data-ov-part="disclosure" aria-hidden="true">
        {expandable ? <Icon name="chevron-right" size={12} /> : null}
      </span>
      <span className={styles.key} data-ov-part="key" data-ov-clip="" {...dataAttributes(tip(note))}>
        <Highlight text={entry.key} matcher={matcher} />
      </span>
      {field?.required === true ? (
        <span className={styles.required} data-ov-part="required" aria-hidden="true">
          *
        </span>
      ) : null}
      <ValueArea entry={entry} expanded={expanded} matcher={matcher} />
      {type === undefined ? null : (
        <span className={styles.type} data-ov-part="type" aria-hidden="true">
          {type}
        </span>
      )}
      {field?.readOnly === true ? (
        <span className={styles.mark} data-ov-part="read-only" aria-hidden="true" {...dataAttributes(tip('Read-only'))}>
          <Icon name="lock" size={12} />
        </span>
      ) : null}
      {described && field === undefined ? (
        <span className={styles.mark} data-ov-part="undescribed" data-ov-quiet="" aria-hidden="true" {...dataAttributes(tip('Not in the schema'))}>
          <Icon name="circle-help" size={12} />
        </span>
      ) : null}
    </div>
  );
});

/** Whether a row is the one the event came from, and the row element. */
function rowOf(event: { readonly target: EventTarget; readonly currentTarget: Element }): { readonly element: HTMLElement; readonly own: boolean } | undefined {
  const target = event.target as Element;
  const element = target.closest<HTMLElement>('[role="treeitem"]');
  return element === null || !event.currentTarget.contains(element) ? undefined : { element, own: element === target };
}

/**
 * An object, as a tree of its fields: a name, then the value (a group says how many it holds), then what the field model knows (its type, a mark when it is required, a lock when it is read-only, a quiet mark when the model
 * has nothing to say of it). Groups open and close; the keys are the WAI-ARIA tree view's (Down and Up, Home and End, Right and Left to open, close and go in or out, `*` to open the siblings, a typed word to jump to the next
 * name that starts with it, Shift+F10 or the menu key for the row's menu, the copy key to copy the row's value). A search above the tree finds a name or a value anywhere in the object, opens the groups above each hit and
 * leaves out what did not hit. An array of objects whose field has list keys is drawn as a table: a column for each member that is a scalar (the list keys first, at most six), the names of the columns on the array's row,
 * and the other members of an element under its row. A value is one line, cut with `…` after 160 characters; copying a value gives all of it, and copying a path gives its JSON Pointer. Only the rows in view are in the document when
 * there are many: ten thousand rows cost what sixty do. The part fetches nothing, keeps nothing between values and reaches no clipboard. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Tables & lists
 * @icon braces
 */
export function ObjectTree({ label, value, field, onCopy, expandDepth = 1, search = true, height = 'fill', surface = 'pane', ...rest }: ObjectTreeProps): ReactElement {
  const viewport = useRef<HTMLDivElement>(null);
  const [rowHeight, setRowHeight] = useState(ROW_HEIGHT);
  const [inView, setInView] = useState(0);
  const [topRow, setTopRow] = useState(0);
  const [stopId, setStopId] = useState<string | undefined>(undefined);
  // Counts the moves asked for, so that the layout effect that makes them runs for one that changes nothing else.
  const [seek, setSeek] = useState(0);
  const typed = useRef<Typed | undefined>(undefined);
  const pending = useRef<string | undefined>(undefined);

  const describe: Describe = field;
  const roots = useMemo(() => rootsOf(value, describe, label), [value, describe, label]);
  const [open, setOpen] = useState<ReadonlySet<string>>(() => openToDepth(roots, expandDepth));

  const [query, setQuery] = useState('');
  const asked = useDeferredValue(query);
  const matcher = useMemo(() => (asked === '' ? undefined : (createMatcher(asked) as Matcher)), [asked]);
  const found = useMemo(() => (matcher === undefined ? undefined : searchOf(roots, matcher)), [roots, matcher]);
  // A group the person closed while a search had it open stays closed until the search changes.
  const [shut, setShut] = useState<{ readonly asked: string; readonly ids: ReadonlySet<string> }>({ asked: '', ids: NONE });
  const closed = shut.asked === asked ? shut.ids : NONE;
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

  const rows = useMemo(() => flattenRows(roots, shown, found), [roots, shown, found]);
  const stop = useMemo(() => stopOf(rows, stopId, undefined), [rows, stopId]);
  const windowed = height === 'fill' && rows.length > WINDOW_FROM;
  const range = windowed ? rangeOf(rows.length, topRow, inView) : { start: 0, end: rows.length };

  const rowById = (id: string | undefined): ObjectRow | undefined => (id === undefined ? undefined : rows.find((row) => row.id === id));

  const menu = useMenu((key) => {
    const row = rowById(key);
    if (row === undefined) {
      return null;
    }

    const { path, id, value: whole } = row.node;
    const items: readonly MenuItem[] = [
      {
        kind: 'action',
        id: 'copy-path',
        label: 'Copy path',
        icon: 'copy',
        onSelect: () => {
          onCopy({ kind: 'path', text: id, path });
        },
      },
      {
        kind: 'action',
        id: 'copy-value',
        label: 'Copy value',
        icon: 'copy',
        onSelect: () => {
          onCopy({ kind: 'value', text: valueText(whole), path });
        },
      },
    ];
    return items;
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
    const resize = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(() => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(measure);
    });
    resize?.observe(element);
    const density = new MutationObserver(measure);
    density.observe(document.documentElement, { attributes: true, attributeFilter: ['data-ov-density'] });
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

    const drawn = [...element.querySelectorAll<HTMLElement>('[role="treeitem"]')].find((candidate) => candidate.getAttribute('data-ov-id') === goal);
    if (drawn !== undefined) {
      pending.current = undefined;
      drawn.focus({ preventScroll: true });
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
    setShut({ asked, ids: shutNow });
  };

  const onClick = (event: MouseEvent<HTMLDivElement>) => {
    const hit = rowOf(event);
    const row = hit === undefined ? undefined : rowById(hit.element.getAttribute('data-ov-id') ?? undefined);
    if (row !== undefined && row.expandable && (event.target as Element).closest('[data-ov-part="disclosure"]') !== null) {
      changeOpen(toggled(shown, row.id));
    }
  };

  const onFocus = (event: FocusEvent<HTMLDivElement>) => {
    const hit = rowOf(event);
    const id = hit?.own === true ? (hit.element.getAttribute('data-ov-id') ?? undefined) : undefined;
    if (id !== undefined && id !== stopId) {
      setStopId(id);
    }
  };

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const hit = rowOf(event);
    const row = hit?.own === true ? rowById(hit.element.getAttribute('data-ov-id') ?? undefined) : undefined;
    if (row === undefined) {
      return;
    }

    if (event.key === '*' && !event.ctrlKey && !event.metaKey && !event.altKey) {
      const siblings = rows.filter((candidate) => candidate.parent === row.parent && candidate.expandable).map((candidate) => candidate.id);
      changeOpen(new Set([...shown, ...siblings]));
      event.preventDefault();
      return;
    }

    const now = clock();
    if (isTyping(event, typed.current, now)) {
      const text = typed.current !== undefined && now - typed.current.at <= TYPING_MS ? `${typed.current.text}${event.key}` : event.key;
      typed.current = { text, at: now };
      const at = typeahead(rows, rows.indexOf(row), text, (entry) => entry.key);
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
    const row = hit?.own === true ? rowById(hit.element.getAttribute('data-ov-id') ?? undefined) : undefined;
    if (row !== undefined && window.getSelection()?.isCollapsed !== false) {
      event.preventDefault();
      onCopy({ kind: 'value', text: valueText(row.node.value), path: row.node.path });
    }
  };

  const onScroll = (event: UIEvent<HTMLDivElement>) => {
    setTopRow(topRowOf(event.currentTarget.scrollTop, rowHeight));
  };

  const described = field !== undefined;
  return (
    <div {...dataAttributes(rest)} className={styles.root} data-ov-part="object-tree" data-ov-height={height} data-ov-surface={surface}>
      {search ? (
        <div className={styles.search} data-ov-part="search">
          <SearchField
            label={`Search ${label}`}
            size="row"
            value={query}
            onValueChange={setQuery}
            count={found === undefined ? undefined : `${String(found.hits)} ${found.hits === 1 ? 'match' : 'matches'}`}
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
        <div className={styles.canvas} role="none" data-ov-part="canvas" style={{ '--_total': rows.length, '--_start': range.start }}>
          <div className={styles.window} role="none" data-ov-part="window">
            {rows.slice(range.start, range.end).map((row) => (
              <Row
                key={row.id}
                entry={row.node}
                level={row.level}
                expandable={row.expandable}
                expanded={row.expanded}
                setSize={row.setSize}
                position={row.position}
                stop={row.id === stop}
                described={described}
                matcher={matcher}
                menu={menu}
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
