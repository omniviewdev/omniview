import {
  memo,
  useImperativeHandle,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type FocusEvent,
  type KeyboardEvent,
  type MouseEvent,
  type PointerEvent,
  type ReactElement,
  type ReactNode,
  type Ref,
  type UIEvent,
} from 'react';
import {
  allGroupIds,
  flatten,
  hasNode,
  press,
  revealed,
  stopOf,
  toggled,
  typeahead,
  type TreeRow,
} from '../../tree';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { IdentityRef } from '../../shared/identityRef';
import { fallbackOf, type VisualRef } from '../../shared/visualRef';
import { isTyping, TYPING_MS, type Typed } from '../../shared/typeahead';
import { Avatar } from '../Avatar';
import { countText } from '../Count/Count';
import type { FacetVisual } from '../FacetLabel';
import { Highlight, type Matcher } from '../Highlight';
import { Icon } from '../Icon';
import { PluginIcon } from '../PluginIcon';
import { tip } from '../TooltipHost';
import { menuTrigger, useMenu, type MenuItem } from '../Menu';
import { ResourceGlyph } from '../ResourceGlyph';
import type { StatusIndicator, StatusRole } from '../Status/roles';
import { StatusGlyph, statusPaintClass } from '../Status/StatusGlyph';
import { rangeOf, scrollFor, topRowOf } from './window';
import styles from './Tree.module.css';

/** The time of a key press: read by a handler, never by a render. */
function clock(): number {
  return Date.now();
}

export type TreeNode = {
  /** Names the node to the caller: every callback reports it. Unique in the tree. */
  readonly id: string;
  /** The row's words. A search marks its matches here. */
  readonly label: string;
  /** The nodes under this one. A node that has any is a group: it opens and closes, and a tree that has a group in it draws the chevron slot on every row. */
  readonly children?: readonly TreeNode[];
  /** The group says it starts open. The tree itself opens only what `open` holds: `startingOpen` of `@omniviewdev/kit/tree` turns this into an open set. */
  readonly expanded?: boolean | undefined;
  /** The glyph of what the row stands for, as the window's visual store has it, with the registry glyph to draw until it has one. When any node in the tree has one, every row reserves the glyph slot, so labels of one level line up. */
  readonly visual?: VisualRef | undefined;
  /** The connection the row is: its tile stands in the glyph's slot, in place of `visual`. */
  readonly identity?: IdentityRef | undefined;
  /** The connection of `identity` is connected: a dot in the tile's corner, and the word in the row's name. */
  readonly connected?: boolean | undefined;
  /** Whose the row is, where it is another's than the tree's: that owner's mark in the glyph's slot, in place of `visual`. Decoration: the label says what the row is. */
  readonly mark?: Exclude<FacetVisual, StatusIndicator> | undefined;
  /** @deprecated Since 0.39 nothing is drawn for it: a row's glyph has the ink of icons. */
  readonly tone?: 'blue' | 'green' | 'amber' | 'red' | 'purple' | 'cyan' | 'gray' | undefined;
  /** What the row's name does not say of it (whose it is): its tip, and its description for assistive technology. */
  readonly note?: string | undefined;
  /** `strong`: a top-level entry of a navigation, in semibold (the settings navigation's categories). */
  readonly emphasis?: 'strong' | undefined;
  /** Muted words after the label ("inherited from Default"), clipped on their own line before the label is. */
  readonly detail?: string | undefined;
  /** How many the row holds, in the count column at its end. `null`: not known yet; the column is held, empty, so a number that arrives moves no label. */
  readonly count?: number | null | undefined;
  /** The count is an estimate: drawn "~89" and named "89 approximately" (the name keeps the count right after the label, as the row shows them, so that a speech-input user's "Label 89" is in it). */
  readonly countApproximate?: boolean | undefined;
  /** The row's state, the role's glyph in the status column. The label is its word: read, and the glyph's tip. */
  readonly status?:
    | { readonly role: StatusRole; readonly label: string; readonly queued?: boolean | undefined }
    | undefined;
  /** The row has a change that is not saved or not the default: a dot in the modified column. */
  readonly modified?: boolean | undefined;
  /** The row is shown and focusable but cannot be selected or activated. */
  readonly disabled?: boolean | undefined;
  /** Words a reader hears after the row's other facts and nothing draws: what the trailing slot shows in glyphs (the spoken words of its shortcuts). */
  readonly spoken?: string | undefined;
};

export type TreeHandle = {
  /** Moves focus to the row (the one that holds the Tab stop when none is named), opening the groups above it and scrolling it into view. */
  readonly focus: (id?: string) => void;
  /** Opens the groups above the row and scrolls it into view, without moving focus. */
  readonly reveal: (id: string) => void;
  /** Opens every group. */
  readonly expandAll: () => void;
  /** Closes every group. */
  readonly collapseAll: () => void;
};

export type TreeProps<Node extends TreeNode = TreeNode> = {
  /** What the tree is ("Settings"): its name to a reader. */
  readonly label: string;
  readonly nodes: readonly Node[];
  /** The ids of the groups that are open. Controlled: the tree reports each change and draws what it is given. */
  readonly open: ReadonlySet<string>;
  readonly onOpenChange: (open: ReadonlySet<string>) => void;
  /** @deprecated Since 0.39 nothing is drawn for it: a row's glyph has the ink of icons. */
  readonly accent?: 'orange' | 'green' | 'blue' | 'purple' | 'pink' | 'red' | 'teal' | undefined;
  /** The selected row. Absent, no row is selected and none says `aria-selected`. */
  readonly selected?: string | undefined;
  /** A row was chosen: a click, or Enter or Space on the focused row. Not called again for the row that is selected. A tree without it is not selectable. */
  readonly onSelect?: ((id: string, node: Node, click?: MouseEvent) => void) | undefined;
  /** A typed word jumps to the row that starts with it (default). `false`: the letters are left to the page. */
  readonly typeahead?: boolean | undefined;
  /** A row that is already selected is chosen again by a click or a key, as any other: what choosing opens may differ each time (a modifier picks where). */
  readonly selectAgain?: boolean | undefined;
  /** A group row opens and closes on a click anywhere on it, not on its chevron alone (and is not selected by it). */
  readonly expandOnClick?: boolean | undefined;
  /** The middle button was released on a row. */
  readonly onAuxSelect?: ((id: string, node: Node, event: MouseEvent) => void) | undefined;
  /** A press on a row that opens elsewhere and must not take the focus from where it is: when this says so, the press is cancelled. */
  readonly holdFocus?: ((node: Node, event: MouseEvent) => boolean) | undefined;
  /** The pointer (a mouse or a pen, never a touch) rests on a row or leaves it, or the focus arrives at it or leaves it. Told as it happens; nothing is drawn. */
  readonly onIntent?:
    | ((id: string, node: Node, phase: 'on' | 'off', how: 'pointer' | 'focus') => void)
    | undefined;
  /** A row was activated: Enter or Space on a leaf, or a double click on any row. */
  readonly onActivate?: ((id: string, node: Node) => void) | undefined;
  /** The search whose matches are marked in the labels. The rows are the caller's to filter (`filterTree` of `@omniviewdev/kit/tree`). */
  readonly matcher?: Matcher | undefined;
  /** What stands at the end of a row, after the badges (keycaps, a button). Called only for a row that is drawn, and again only when the row is: keep the function stable. Its content is part of the row, not of its name. */
  readonly trailing?: ((node: Node) => ReactNode) | undefined;
  /** The menu of a row, opened by the context click and by Shift+F10 or the menu key on the focused row. Needs a `MenuHost` above the tree; called only when a menu is opened. */
  readonly contextMenu?: ((node: Node) => readonly MenuItem[]) | undefined;
  /** Draw only the rows in view and a few more. Default: when the tree has more than 200 rows on screen. Only a tree that is `fill` height scrolls, so a `content` tree always draws every row. */
  readonly virtual?: boolean | undefined;
  /** `fill` (default): as tall as its place, scrolling inside. `content`: as tall as its rows. */
  readonly height?: 'fill' | 'content' | undefined;
  /** The rows stand one indent step in, as the children of a group do: under a header whose words start past a mark. Their levels, as a reader hears them, stay. */
  readonly inset?: boolean | undefined;
  /** `pane` (default): edge to edge in a pane that owns its edges. `bordered`: a box of its own with an edge and a radius. */
  readonly surface?: 'pane' | 'bordered' | undefined;
  /** Receives the handle that moves the tree from outside. */
  readonly handle?: Ref<TreeHandle> | undefined;
} & DataAttributes;

/** More rows than this on screen are windowed unless the caller says otherwise. */
const WINDOW_FROM = 200;

/** The height of a row when the document does not give one (the comfortable density's). */
const ROW_HEIGHT = 24;

type RowProps = {
  readonly node: TreeNode;
  readonly index: number;
  readonly level: number;
  readonly expandable: boolean;
  readonly expanded: boolean;
  readonly setSize: number;
  readonly position: number;
  readonly selectable: boolean;
  readonly selected: boolean;
  readonly stop: boolean;
  readonly glyphs: boolean;
  readonly matcher: Matcher | undefined;
  readonly trailing: ((node: TreeNode) => ReactNode) | undefined;
  readonly menu: string;
  readonly inset: boolean;
};

/** What a screen reader says of a row: its words, then each fact the row shows. The trailing slot is left out: it is the caller's and may be interactive. */
function nameOf(node: TreeNode): string {
  const count =
    node.count === undefined || node.count === null
      ? undefined
      : `${countText(node.count)}${node.countApproximate === true ? ' approximately' : ''}`;
  const facts = [
    node.label,
    node.detail,
    count,
    node.connected === true ? 'Connected' : undefined,
    node.status?.label,
    node.modified === true ? 'Modified' : undefined,
    node.spoken,
  ];
  return facts.filter((fact) => fact !== undefined).join(', ');
}

/**
 * One row. Every prop is a primitive or an object that only changes when the row's own data does, so the row draws again only when it
 * gains or loses the Tab stop or the selection, opens or closes, moves, or is given other data: an arrow key draws two rows.
 */
const Row = memo(function Row({
  node,
  index,
  level,
  expandable,
  expanded,
  setSize,
  position,
  selectable,
  selected,
  stop,
  glyphs,
  matcher,
  trailing,
  menu,
  inset,
}: RowProps): ReactElement {
  const end = trailing?.(node);
  return (
    <div
      {...menuTrigger(menu, node.id, 'context')}
      role="treeitem"
      className={styles.row}
      aria-level={level}
      aria-setsize={setSize}
      aria-posinset={position}
      aria-expanded={expandable ? expanded : undefined}
      aria-selected={selectable ? selected : undefined}
      aria-disabled={node.disabled === true ? true : undefined}
      aria-label={nameOf(node)}
      aria-description={node.note}
      data-ov-tip={node.note}
      tabIndex={stop ? 0 : -1}
      data-ov-part="row"
      data-ov-id={node.id}
      data-ov-index={index}
      data-ov-depth={level - 1}
      data-ov-chosen={selected ? '' : undefined}
      data-ov-emphasis={node.emphasis}
      style={{ '--_depth': inset ? level : level - 1, '--_row': index }}
    >
      <span className={styles.disclosure} data-ov-part="disclosure" aria-hidden="true">
        {expandable ? <Icon name="chevron-right" size={12} /> : null}
      </span>
      {glyphs ? (
        <span className={styles.glyph} data-ov-part="glyph" aria-hidden="true">
          {node.mark !== undefined ? (
            <PluginIcon
              src={node.mark.image}
              fallback={node.mark.icon}
              brand={node.mark.brand}
              tone={node.mark.tone ?? 'inherit'}
              size={16}
            />
          ) : node.identity !== undefined ? (
            <Avatar identity={node.identity} connected={node.connected} size={16} />
          ) : node.visual === undefined ? null : (
            <ResourceGlyph
              visual={node.visual.visual}
              type={node.visual.type}
              fallback={fallbackOf(node.visual)}
              marked={node.visual.marked}
              size={16}
            />
          )}
        </span>
      ) : null}
      <span className={styles.label} data-ov-part="label" data-ov-clip="">
        <Highlight text={node.label} matcher={matcher} />
      </span>
      {node.detail === undefined ? null : (
        <span className={styles.detail} data-ov-part="detail">
          {node.detail}
        </span>
      )}
      {node.count === undefined ? null : (
        <span className={styles.count} data-ov-part="count" aria-hidden="true">
          {/* The leading space is not drawn (the first space of a flex item collapses); it keeps the row's visible text, which a checker reads as one string, from running the label into the count: "Entry 89", not "Entry89". */}
          {node.count === null
            ? null
            : ` ${node.countApproximate === true ? '~' : ''}${countText(node.count)}`}
        </span>
      )}
      {node.status === undefined ? null : (
        <span
          className={statusPaintClass(styles.status, node.status.role)}
          data-ov-part="status"
          data-ov-role={node.status.role}
          aria-hidden="true"
          {...dataAttributes(tip(node.status.label))}
        >
          <StatusGlyph role={node.status.role} queued={node.status.queued} />
        </span>
      )}
      {node.modified === true ? (
        <span className={styles.modified} data-ov-part="modified" aria-hidden="true" />
      ) : null}
      {end === undefined || end === null || end === false ? null : (
        <span className={styles.end} data-ov-part="end">
          {end}
        </span>
      )}
    </div>
  );
});

const hasVisual = (nodes: readonly TreeNode[]): boolean =>
  nodes.some(
    (node) =>
      node.visual !== undefined ||
      node.identity !== undefined ||
      node.mark !== undefined ||
      (node.children !== undefined && hasVisual(node.children)),
  );

/** The row an event came from, and whether the event was on the row itself rather than on something the caller put inside it. */
function rowOf(event: {
  readonly target: EventTarget;
  readonly currentTarget: Element;
}): { readonly element: HTMLElement; readonly own: boolean } | undefined {
  const target = event.target as Element;
  const element = target.closest<HTMLElement>('[role="treeitem"]');
  return element === null || !event.currentTarget.contains(element)
    ? undefined
    : { element, own: element === target };
}

/**
 * A tree you choose from: rows nested by level, one selected, one Tab stop that the arrow keys move (a roving tabindex), and the keys of the WAI-ARIA tree view: Down and Up, Home and End, Right and Left to
 * open, close and go in or out, `*` to open the siblings, Enter and Space to select (a group also opens or closes), a typed word to jump to the row that starts with it, Shift+F10 or the menu key for the row's menu.
 * Every row starts at the row inset plus its depth times the indent step; a chevron slot is reserved on every row and a leaf's label lines up with its siblings'. The rows are fixed-height and only the ones in view
 * (and a few more) are in the document, so ten thousand rows cost what sixty do; an arrow key draws two rows. A row carries, after its label: muted detail, a count, a status glyph, a modified dot, and a trailing slot of
 * the caller's. The open groups, the selection and the filter are the caller's: the tree draws what it is given and reports what the user did. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Tables & lists
 * @icon folder-tree
 */
export function Tree<Node extends TreeNode = TreeNode>({
  label,
  nodes,
  open,
  onOpenChange,
  selected,
  onSelect,
  typeahead: typeaheadOn = true,
  selectAgain,
  expandOnClick,
  onAuxSelect,
  holdFocus,
  onIntent,
  onActivate,
  matcher,
  trailing,
  contextMenu,
  virtual,
  height = 'fill',
  surface = 'pane',
  inset = false,
  handle,
  ...rest
}: TreeProps<Node>): ReactElement {
  const viewport = useRef<HTMLDivElement>(null);
  const [rowHeight, setRowHeight] = useState(ROW_HEIGHT);
  const [inView, setInView] = useState(0);
  const [topRow, setTopRow] = useState(0);
  const [stopId, setStopId] = useState<string | undefined>(undefined);
  // Counts the moves asked for, so that the layout effect that makes them runs for one that changes nothing else (a reveal).
  const [seek, setSeek] = useState(0);
  const typed = useRef<Typed | undefined>(undefined);
  // A row to move to once it is drawn: the keys that move the Tab stop, and the handle, say where, and the layout effect below gets there.
  const pending = useRef<{ readonly id: string; readonly focus: boolean } | undefined>(undefined);

  // The row the focus is on, and its place. The element that has the focus may leave the document, which is told of by no event.
  const focused = useRef<
    { readonly id: string; readonly index: number; readonly element: HTMLElement } | undefined
  >(undefined);

  const base: readonly TreeNode[] = nodes;
  const rows = useMemo(() => flatten(base, open), [base, open]);
  const stop = useMemo(() => stopOf(rows, stopId, selected), [rows, stopId, selected]);
  const glyphs = useMemo(() => hasVisual(base), [base]);
  const windowed = height === 'fill' && (virtual ?? rows.length > WINDOW_FROM);
  const range = windowed ? rangeOf(rows.length, topRow, inView) : { start: 0, end: rows.length };

  const menu = useMenu((key) => {
    const row = key === undefined ? undefined : rows.find((candidate) => candidate.id === key);
    return row === undefined ? null : (contextMenu?.(row.node as Node) ?? null);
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
    // Test runtimes without layout have no observer.
    // A resize is measured on the next frame: measuring inside the observer changes the rows, which can add the scrollbar, which resizes what is observed (the engine reports a loop).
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

  // Gets to the row the keys or the handle chose: scrolls it whole into view, then focuses it once it is drawn (it may be outside the window until the scroll is seen).
  useLayoutEffect(() => {
    const goal = pending.current;
    const element = viewport.current;
    if (goal === undefined || element === null) {
      return;
    }

    const index = rows.findIndex((row) => row.id === goal.id);
    if (index < 0) {
      return;
    }

    // A tree as tall as its rows stands in what scrolls: every row is drawn, and the row itself is brought into view.
    if (height === 'content') {
      element
        .querySelector(`[data-ov-index="${String(index)}"]`)
        ?.scrollIntoView({ block: 'nearest' });
    }

    const top = scrollFor(index, rowHeight, element.scrollTop, element.clientHeight);
    if (height === 'fill' && top !== element.scrollTop) {
      element.scrollTop = top;
      setTopRow(topRowOf(top, rowHeight));
    }

    if (!goal.focus) {
      pending.current = undefined;
      return;
    }

    const drawn = element.querySelector<HTMLElement>(`[data-ov-index="${String(index)}"]`);
    if (drawn !== null) {
      pending.current = undefined;
      drawn.focus({ preventScroll: true });
    }
  }, [rows, rowHeight, topRow, seek, height]);

  // A row that is scrolled out of what is drawn takes the focus with it, and is still a row: the person went away from it, so it is no more followed.
  useLayoutEffect(() => {
    const last = focused.current;
    const index = last === undefined ? -1 : rows.findIndex((row) => row.id === last.id);
    if (last !== undefined && index >= 0) {
      // Rows may have come in above it: its place is the one it has now.
      focused.current = last.element.isConnected ? { ...last, index } : undefined;
    }
  });

  // The row that has the focus may leave with the next nodes: the focus goes to the row that has its place then, else to the last, and stays on the tree while there is none.
  useLayoutEffect(() => {
    const last = focused.current;
    const element = viewport.current;
    if (
      last === undefined ||
      element === null ||
      (document.activeElement !== document.body && document.activeElement !== element) ||
      rows.some((row) => row.id === last.id)
    ) {
      return;
    }

    const index = Math.min(last.index, rows.length - 1);
    const next = rows[index];
    if (next === undefined) {
      element.focus({ preventScroll: true });
      return;
    }

    pending.current = { id: next.id, focus: true };
    setStopId(next.id);
    setSeek((count) => count + 1);
  }, [rows]);

  const go = (id: string, focus = true) => {
    // A row on its way to the focus is reached before anything else is brought into sight.
    if (!focus && pending.current?.focus === true && hasNode(base, pending.current.id)) {
      return;
    }

    pending.current = { id, focus };
    setSeek((count) => count + 1);
    if (focus) {
      setStopId(id);
    }
  };

  /** Opens the groups above `id` so that it is a row. Returns whether anything changed. */
  const unfold = (id: string): boolean => {
    const next = revealed(base, open, id);
    const changed = [...next].some((entry) => !open.has(entry));
    if (changed) {
      onOpenChange(new Set([...open, ...next]));
    }

    return changed;
  };

  useImperativeHandle(handle, () => ({
    focus: (id) => {
      const target = id ?? stop;
      if (target !== undefined) {
        unfold(target);
        go(target);
      }
    },
    reveal: (id) => {
      unfold(id);
      go(id, false);
    },
    expandAll: () => {
      onOpenChange(allGroupIds(base));
    },
    collapseAll: () => {
      onOpenChange(new Set());
    },
  }));

  const choose = (row: TreeRow<TreeNode>, click?: MouseEvent) => {
    if (
      onSelect !== undefined &&
      row.node.disabled !== true &&
      (selectAgain === true || row.id !== selected)
    ) {
      onSelect(row.id, row.node as Node, click);
    }
  };

  const onMouseDown = (event: MouseEvent<HTMLDivElement>) => {
    const found = rowOf(event);
    const row = found === undefined ? undefined : rowAt(found.element);
    if (row !== undefined && holdFocus?.(row.node as Node, event) === true) {
      event.preventDefault();
    }
  };

  const onAuxClick = (event: MouseEvent<HTMLDivElement>) => {
    const found = rowOf(event);
    const row = found === undefined ? undefined : rowAt(found.element);
    if (row !== undefined && event.button === 1 && row.node.disabled !== true) {
      onAuxSelect?.(row.id, row.node as Node, event);
    }
  };

  // A pointer that moves between the parts of one row is still on that row: only a change of row is told.
  const onPointer = (phase: 'on' | 'off') => (event: PointerEvent<HTMLDivElement>) => {
    if (onIntent === undefined || event.pointerType === 'touch') {
      return;
    }

    const found = rowOf(event);
    const row = found === undefined ? undefined : rowAt(found.element);
    const other =
      event.relatedTarget instanceof Element
        ? event.relatedTarget.closest('[role="treeitem"]')
        : null;
    if (row !== undefined && other !== found?.element) {
      onIntent(row.id, row.node as Node, phase, 'pointer');
    }
  };

  const onBlur = (event: FocusEvent<HTMLDivElement>) => {
    const found = rowOf(event);
    const row = found?.own === true ? rowAt(found.element) : undefined;
    // A window that loses the focus keeps the element that has it.
    if (document.activeElement !== event.target) {
      focused.current = undefined;
    }

    if (row !== undefined) {
      onIntent?.(row.id, row.node as Node, 'off', 'focus');
    }
  };

  const activate = (row: TreeRow<TreeNode>) => {
    if (onActivate !== undefined && row.node.disabled !== true) {
      onActivate(row.id, row.node as Node);
    }
  };

  const rowAt = (element: HTMLElement): TreeRow<TreeNode> | undefined =>
    rows[Number(element.getAttribute('data-ov-index'))];

  const onClick = (event: MouseEvent<HTMLDivElement>) => {
    const found = rowOf(event);
    const row = found === undefined ? undefined : rowAt(found.element);
    if (found === undefined || row === undefined) {
      return;
    }

    const chevron =
      row.expandable && (event.target as Element).closest('[data-ov-part="disclosure"]') !== null;
    const interactive =
      !found.own &&
      (event.target as Element).closest('button, a, input, select, textarea') !== null;
    if (chevron || (expandOnClick === true && row.expandable && !interactive)) {
      onOpenChange(toggled(open, row.id));
    } else if (!interactive) {
      choose(row, event);
    }
  };

  const onDoubleClick = (event: MouseEvent<HTMLDivElement>) => {
    const found = rowOf(event);
    const row = found === undefined ? undefined : rowAt(found.element);
    if (
      row !== undefined &&
      (event.target as Element).closest('[data-ov-part="disclosure"], [data-ov-part="end"]') ===
        null
    ) {
      activate(row);
    }
  };

  const onFocus = (event: FocusEvent<HTMLDivElement>) => {
    const found = rowOf(event);
    const row = found?.own === true ? rowAt(found.element) : undefined;
    if (found !== undefined) {
      focused.current =
        row === undefined
          ? undefined
          : { id: row.id, index: rows.indexOf(row), element: found.element };
    }

    if (row !== undefined && row.id !== stopId) {
      setStopId(row.id);
    }

    if (row !== undefined) {
      onIntent?.(row.id, row.node as Node, 'on', 'focus');
    }
  };

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const found = rowOf(event);
    const row = found?.own === true ? rowAt(found.element) : undefined;
    if (row === undefined) {
      return;
    }

    if (event.key === '*' && !event.ctrlKey && !event.metaKey && !event.altKey) {
      const siblings = rows
        .filter((candidate) => candidate.parent === row.parent && candidate.expandable)
        .map((candidate) => candidate.id);
      onOpenChange(new Set([...open, ...siblings]));
      event.preventDefault();
      return;
    }

    const now = clock();
    if (typeaheadOn && isTyping(event, typed.current, now)) {
      const text =
        typed.current !== undefined && now - typed.current.at <= TYPING_MS
          ? `${typed.current.text}${event.key}`
          : event.key;
      typed.current = { text, at: now };
      const at = typeahead(rows, rows.indexOf(row), text, (node) => node.label);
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

    const result = press(rows, open, row.id, event.key);
    if (!result.handled) {
      return;
    }

    event.preventDefault();
    if (result.open !== open) {
      onOpenChange(result.open);
    }

    if (result.stop !== undefined && result.stop !== row.id) {
      go(result.stop);
    }

    if (event.key === 'Enter' || event.key === ' ') {
      choose(row);
      if (result.activate !== undefined) {
        activate(row);
      }
    }
  };

  const onScroll = (event: UIEvent<HTMLDivElement>) => {
    setTopRow(topRowOf(event.currentTarget.scrollTop, rowHeight));
  };

  const selectable = onSelect !== undefined;
  return (
    // The viewport is the tree: it owns the rows, handles their events once, and scrolls them.
    <div
      {...dataAttributes(rest)}
      ref={viewport}
      className={styles.root}
      role="tree"
      aria-label={label}
      data-ov-part="tree"
      data-ov-chooser=""
      tabIndex={rows.length === 0 ? -1 : undefined}
      data-ov-height={height}
      data-ov-scrolls={height === 'fill' ? 'rows' : undefined}
      data-ov-surface={surface}
      data-ov-area={surface === 'bordered' ? 'group' : undefined}
      onMouseDown={onMouseDown}
      onAuxClick={onAuxClick}
      onPointerOver={onPointer('on')}
      onPointerOut={onPointer('off')}
      onBlur={onBlur}
      onClick={onClick}
      onDoubleClick={onDoubleClick}
      onFocus={onFocus}
      onKeyDown={onKeyDown}
      onScroll={onScroll}
    >
      <div
        className={styles.canvas}
        role="presentation"
        data-ov-part="canvas"
        style={{ '--_total': rows.length }}
      >
        {rows.slice(range.start, range.end).map((row, offset) => (
          <Row
            key={row.id}
            node={row.node}
            index={range.start + offset}
            level={row.level}
            expandable={row.expandable}
            expanded={row.expanded}
            setSize={row.setSize}
            position={row.position}
            selectable={selectable}
            inset={inset}
            selected={row.id === selected}
            stop={row.id === stop}
            glyphs={glyphs}
            matcher={matcher}
            trailing={trailing as ((node: TreeNode) => ReactNode) | undefined}
            menu={menu}
          />
        ))}
      </div>
    </div>
  );
}
