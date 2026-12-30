import {
  Fragment,
  memo,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactElement,
  type RefObject,
} from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { restoreFocus } from '../../shared/restoreFocus';
import { fallbackOf, type VisualRef } from '../../shared/visualRef';
import { Icon } from '../Icon';
import type { PipelineStage } from '../Pipeline';
import { closeAfterBlur } from '../../shared/closeAfterBlur';
import { ResourceGlyph } from '../ResourceGlyph';
import { StatusGlyph, statusPaintClass } from '../Status/StatusGlyph';
import styles from './PipelineTree.module.css';

/** Containment is independent of the edges in a stage diagram. A parent need not share a child's verdict. */
export type PipelineTreeRow = Omit<PipelineStage, 'from'> & {
  readonly visual?: VisualRef | undefined;
  /** Include this row in the count of issues hidden by a collapsed ancestor. */
  readonly issue?: boolean | undefined;
  readonly children?: readonly PipelineTreeRow[] | undefined;
};

export type PipelineTreeProps = {
  readonly label: string;
  /** In display order. IDs are unique across the whole tree. */
  readonly rows: readonly PipelineTreeRow[];
  /** A selected descendant reveals its ancestors without moving keyboard focus. */
  readonly selectedId: string;
  readonly onSelect: (id: string) => void;
  readonly collapsedIds: readonly string[];
  readonly onCollapsedIdsChange: (ids: readonly string[]) => void;
  /** Only the selected progress glyph can turn. Leave off in historical views. */
  readonly live?: boolean | undefined;
} & DataAttributes;

type Rows = PipelineTreeProps['rows'];
type Closed = ReadonlySet<string> | undefined;
type Outline = { readonly parents: ReadonlyMap<string, string | undefined>; readonly folded: Rows };

// Index visible IDs once, not on each keystroke. A folded branch costs one entry regardless of its depth.
function outline(rows: Rows, closed: Closed): Outline {
  const parents = new Map<string, string | undefined>();
  const folded: PipelineTreeRow[] = [];
  function visit(items: Rows, parent?: string) {
    for (const row of items) {
      parents.set(row.id, parent);
      if (row.children?.length) {
        if (closed?.has(row.id)) {
          folded.push(row);
        } else {
          visit(row.children, row.id);
        }
      }
    }
  }

  visit(rows);
  return { parents, folded };
}

// Only a selection outside the visible index needs to search below folds. Allocate just its path.
function selectionPath({ parents, folded }: Outline, selected: string) {
  const path: string[] = [];
  function includesSelection(row: PipelineTreeRow): boolean {
    if (row.id === selected || row.children?.some(includesSelection)) {
      path.push(row.id);
      return true;
    }

    return false;
  }

  if (parents.has(selected)) {
    path.push(selected);
  } else {
    folded.some(includesSelection);
  }

  let id = path.at(-1);
  while (id !== undefined) {
    id = parents.get(id);
    if (id !== undefined) {
      path.push(id);
    }
  }

  return path.reverse();
}

function countIssues(rows: Rows): number {
  let count = 0;
  for (const row of rows) {
    if (row.issue) {
      count++;
    }

    if (row.children) {
      count += countIssues(row.children);
    }
  }

  return count;
}

type ItemProps = {
  readonly row: PipelineTreeRow;
  readonly level: number;
  readonly index: number;
  readonly siblings: number;
  readonly open: boolean | undefined;
  readonly selected: boolean;
  readonly live: boolean;
  readonly stop: RefObject<HTMLButtonElement | null> | undefined;
};

const Item = memo(function Item({
  row,
  level,
  index,
  siblings,
  open,
  selected,
  live,
  stop,
}: ItemProps) {
  const hidden = open === false && row.children ? countIssues(row.children) : 0;
  return (
    <button
      type="button"
      role="treeitem"
      ref={stop}
      tabIndex={stop ? 0 : -1}
      data-ov-id={row.id}
      aria-level={level}
      aria-setsize={siblings}
      aria-posinset={index + 1}
      aria-selected={selected}
      data-ov-chosen={selected ? '' : undefined}
      aria-expanded={open}
      className={styles.row}
    >
      <span className={styles.indent} style={{ '--_depth': level - 1 }} />
      <span className={styles.arrow}>
        {open === undefined ? null : (
          <Icon name={open ? 'chevron-down' : 'chevron-right'} size={12} />
        )}
      </span>
      <ResourceGlyph
        visual={row.visual?.visual}
        type={row.visual?.type}
        fallback={row.visual ? fallbackOf(row.visual) : 'workflow'}
        marked={row.visual?.marked}
        size={16}
        tone={level === 1 ? 'blue' : 'neutral'}
        label={row.label}
      />
      <span className={styles.name} data-ov-clip="">
        {row.label}
      </span>
      {hidden ? (
        <span className={styles.issues}>
          {hidden} {hidden === 1 ? 'issue' : 'issues'}
        </span>
      ) : null}
      <span className={statusPaintClass(styles.status, row.role)} data-ov-role={row.role}>
        <StatusGlyph role={row.role} queued={row.queued} motion={live ? 'auto' : 'still'} />
        {row.status}
      </span>
      {row.elapsed === undefined ? null : <span className={styles.time}>{row.elapsed}</span>}
    </button>
  );
});

type GroupProps = {
  readonly rows: Rows;
  readonly level: number;
  readonly closed: Closed;
  readonly path: readonly string[] | undefined;
  readonly live: boolean;
  readonly preferred: RefObject<HTMLButtonElement | null>;
};

// Keep one flat list of buttons for keyboard navigation, but pass the selection only down its own branch.
const Group = memo(function TreeGroup({
  rows,
  level,
  closed,
  path,
  live,
  preferred,
}: GroupProps): ReactElement[] {
  const next = path?.[level - 1];
  return rows.map((row, index) => {
    const selected = row.id === next && path?.length === level;
    const below = row.id === next && !selected;
    const open = row.children?.length ? below || !closed?.has(row.id) : undefined;
    const stop = selected || (level === 1 && index === 0 && path?.length === 0);
    return (
      <Fragment key={row.id}>
        <Item
          row={row}
          index={index}
          level={level}
          siblings={rows.length}
          selected={selected}
          live={selected && live}
          open={open}
          stop={stop ? preferred : undefined}
        />
        {open && row.children ? (
          <Group
            rows={row.children}
            level={level + 1}
            closed={closed}
            path={below ? path : undefined}
            live={below && live}
            preferred={preferred}
          />
        ) : null}
      </Fragment>
    );
  });
});

function moveStop(from: HTMLElement | null, to: HTMLElement | null) {
  if (from && from !== to && from.tabIndex === 0) {
    from.tabIndex = -1;
  }

  if (to && to.tabIndex !== 0) {
    to.tabIndex = 0;
  }
}

// Reveal only the clipped edge, and only in this scrollport. Scrolling an ancestor can move the other views.
function reveal(row: HTMLElement) {
  const viewport = row.parentElement;
  if (!viewport || viewport.scrollHeight <= viewport.clientHeight) {
    return;
  }

  const top = row.offsetTop;
  const bottom = top + row.offsetHeight;
  if (top < viewport.scrollTop) {
    viewport.scrollTop = top;
  } else if (bottom > viewport.scrollTop + viewport.clientHeight) {
    viewport.scrollTop = bottom - viewport.clientHeight;
  }
}

/**
 * Expand a stage into the work it contains. The caller owns selection and disclosure across views. Arrow keys move among
 * visible steps; left and right close, open or traverse a branch. The selection follows the keyboard, not the converse.
 * @category Tables & lists
 * @icon folder-tree
 */
export function PipelineTree({
  label,
  rows,
  selectedId,
  onSelect,
  collapsedIds,
  onCollapsedIdsChange,
  live,
  ...rest
}: PipelineTreeProps): ReactElement {
  const closed = useMemo(
    () => (collapsedIds.length ? new Set(collapsedIds) : undefined),
    [collapsedIds],
  );
  const index = useMemo(() => outline(rows, closed), [rows, closed]);
  const path = useMemo(() => selectionPath(index, selectedId), [index, selectedId]);
  const found = path.length > 0;
  const preferred = useRef<HTMLButtonElement>(null);
  const focused = useRef<HTMLElement>(null);
  // A saved fold may have opened only to reveal the live selection. Keep its focused descendant mounted
  // when the cursor advances, without changing the caller's saved folds or adding a second tab stop.
  const [heldId, setHeldId] = useState<string>();
  const visibleClosed = useMemo(() => {
    if (!closed || heldId === undefined || index.parents.has(heldId)) {
      return closed;
    }

    const ancestors = selectionPath(index, heldId);
    ancestors.pop();
    const remaining = new Set(closed);
    for (const id of ancestors) {
      remaining.delete(id);
    }

    return remaining;
  }, [closed, heldId, index]);

  // An external selection must not steal focus or put a second step in the Tab sequence. If a live change
  // removed the focused button, recover on the new selection (or the first step while selection is absent).
  useLayoutEffect(() => {
    const current = focused.current;
    if (current?.isConnected) {
      moveStop(preferred.current, current);
    } else if (current) {
      focused.current = null;
      restoreFocus(current.ownerDocument, preferred.current);
      if (preferred.current && preferred.current === current.ownerDocument.activeElement) {
        reveal(preferred.current);
      }
    }
  });

  useEffect(() => {
    if (found && preferred.current && !focused.current) {
      reveal(preferred.current);
    }
  }, [found, selectedId, heldId]);

  function toggle(button: HTMLButtonElement) {
    const id = button.dataset.ovId;
    if (id === undefined) {
      return;
    }

    onSelect(id);
    const expanded = button.getAttribute('aria-expanded');
    if (expanded === null) {
      return;
    }

    const next = collapsedIds.filter((item) => item !== id);
    if (expanded === 'true') {
      next.push(id);
    }

    onCollapsedIdsChange(next);
  }

  function navigate(event: KeyboardEvent<HTMLDivElement>) {
    const button = event.target;
    if (
      !(button instanceof HTMLButtonElement) ||
      event.defaultPrevented ||
      event.nativeEvent.isComposing ||
      event.altKey ||
      event.ctrlKey ||
      event.metaKey ||
      event.shiftKey
    ) {
      return;
    }

    let target: Element | null = null;
    switch (event.key) {
      case 'ArrowDown':
        target = button.nextElementSibling;
        break;
      case 'ArrowUp':
        target = button.previousElementSibling;
        break;
      case 'Home':
        target = event.currentTarget.firstElementChild;
        break;
      case 'End':
        target = event.currentTarget.lastElementChild;
        break;
      case 'ArrowRight':
        if (button.getAttribute('aria-expanded') === 'false') {
          toggle(button);
        } else if (button.hasAttribute('aria-expanded')) {
          target = button.nextElementSibling;
        }

        break;
      case 'ArrowLeft':
        if (button.getAttribute('aria-expanded') === 'true') {
          toggle(button);
        } else {
          const level = Number(button.getAttribute('aria-level'));
          if (level > 1) {
            target = button.previousElementSibling;
            while (target && Number(target.getAttribute('aria-level')) >= level) {
              target = target.previousElementSibling;
            }
          }
        }

        break;
      default:
        return;
    }

    event.preventDefault();
    if (!(target instanceof HTMLButtonElement)) {
      return;
    }

    const id = target.dataset.ovId;
    if (id === undefined) {
      return;
    }

    target.focus({ preventScroll: true });
    reveal(target);
    // Landing on an ancestor revealed by the selection is a move, not a request to close it.
    if (closed?.has(id) && target.getAttribute('aria-expanded') === 'true') {
      onCollapsedIdsChange(collapsedIds.filter((item) => item !== id));
    }

    onSelect(id);
  }

  return (
    <div
      {...dataAttributes(rest)}
      role="tree"
      aria-label={label}
      data-ov-part="pipeline-tree"
      data-ov-chooser=""
      className={styles.root}
      onKeyDown={navigate}
      onClick={(event) => {
        const button =
          event.target instanceof Element &&
          event.target.closest<HTMLButtonElement>('button[role="treeitem"]');
        if (button && button.parentElement === event.currentTarget) {
          toggle(button);
        }
      }}
      onFocus={(event) => {
        focused.current = event.target;
        const id = event.target.dataset.ovId;
        setHeldId(id !== undefined && !index.parents.has(id) ? id : undefined);
        moveStop(preferred.current, event.target);
      }}
      onBlur={(event) => {
        focused.current = null;
        const selected = preferred.current;
        moveStop(event.target, selected);
        // Live selection can advance while the user explores another row. Wait until they leave the tree to scroll.
        if (!event.currentTarget.contains(event.relatedTarget)) {
          if (heldId !== undefined) {
            const tree = event.currentTarget;
            const letGo = () => {
              setHeldId(undefined);
            };

            // The row that is held is drawn only while it has the focus.
            if (event.relatedTarget === null) {
              closeAfterBlur({
                holdsFocus: () => tree.contains(document.activeElement),
                isOpen: () => tree.isConnected,
                close: letGo,
              });
            } else {
              letGo();
            }
          } else if (found && selected && !selected.isSameNode(event.target)) {
            reveal(selected);
          }
        }
      }}
    >
      <Group
        rows={rows}
        level={1}
        closed={visibleClosed}
        path={path}
        live={live === true}
        preferred={preferred}
      />
    </div>
  );
}
