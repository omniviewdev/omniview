import { useLayoutEffect, useRef, type KeyboardEvent, type ReactElement } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { fallbackOf, type VisualRef } from '../../shared/visualRef';
import { Icon } from '../Icon';
import type { PipelineStage } from '../Pipeline';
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

type Line = {
  readonly row: PipelineTreeRow;
  readonly parent?: string | undefined;
  readonly level: number;
  readonly index: number;
  readonly siblings: number;
  open?: boolean;
  hidden: number;
};

// A collapsed branch still contributes issues. Keep only the visible lines for keyboard navigation.
function outline(rows: readonly PipelineTreeRow[], collapsed: readonly string[], selected: string) {
  const lines: Line[] = [];
  const closed = new Set(collapsed);
  let stop = 0;
  function visit(items: readonly PipelineTreeRow[], level: number, parent?: string) {
    let issues = 0;
    for (const [index, row] of items.entries()) {
      const at = lines.length;
      if (row.id === selected) {
        stop = at;
      }

      const line: Line = { row, parent, level, index, siblings: items.length, hidden: 0 };
      lines.push(line);
      if (row.issue) {
        issues++;
      }

      if (row.children?.length) {
        const below = visit(row.children, level + 1, row.id);
        issues += below;
        line.open = !closed.has(row.id) || stop > at;
        if (!line.open) {
          line.hidden = below;
          lines.length = at + 1;
        }
      }
    }

    return issues;
  }

  visit(rows, 1);
  return { lines, stop };
}

/**
 * Expand a stage into the work it contains. The caller owns selection and disclosure across views. Arrow keys move among
 * visible steps; left and right close, open or traverse a branch. The selection follows the keyboard, not the converse.
 * @category Tables & lists
 * @icon folder-tree
 */
export function PipelineTree({ label, rows, selectedId, onSelect, collapsedIds, onCollapsedIdsChange, live, ...rest }: PipelineTreeProps): ReactElement {
  const { lines, stop } = outline(rows, collapsedIds, selectedId);
  const tree = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const viewport = tree.current;
    const row = viewport?.children[stop];
    if (!viewport || !row) {
      return;
    }

    const y = row.getBoundingClientRect().top - viewport.getBoundingClientRect().top;
    if (y < 0 || y + row.clientHeight > viewport.clientHeight) {
      viewport.scrollTop += y - viewport.clientHeight / 2;
    }
  }, [selectedId, stop]);

  function toggle(line: Line) {
    onSelect(line.row.id);
    if (line.open === undefined) {
      return;
    }

    const next = collapsedIds.filter(id => id !== line.row.id);
    if (line.open) {
      next.push(line.row.id);
    }

    onCollapsedIdsChange(next);
  }

  function navigate(event: KeyboardEvent<HTMLButtonElement>, line: Line, at: number) {
    let target = -1;
    switch (event.key) {
      case 'ArrowDown': target = at + 1; break;
      case 'ArrowUp': target = at - 1; break;
      case 'Home': target = 0; break;
      case 'End': target = lines.length - 1; break;
      case 'ArrowRight':
        if (line.open === false) {
          toggle(line);
        } else if (line.open) {
          target = at + 1;
        }

        break;
      case 'ArrowLeft':
        if (line.open) {
          toggle(line);
        } else if (line.parent) {
          target = lines.findIndex(item => item.row.id === line.parent);
        }

        break;
      default: return;
    }

    event.preventDefault();
    const next = lines[target];
    if (!next) {
      return;
    }

    const button = tree.current?.children[target];
    if (button instanceof HTMLElement) {
      button.focus();
    }

    onSelect(next.row.id);
  }

  return (
    <div {...dataAttributes(rest)} ref={tree} role="tree" aria-label={label} data-ov-part="pipeline-tree" className={styles.root}>
      {lines.map((line, index) => {
        const { row, open, level, hidden } = line;
        const selected = selectedId === row.id;
        return (
          <button type="button" role="treeitem" key={row.id} tabIndex={index === stop ? 0 : -1}
            data-ov-id={row.id} aria-level={level} aria-setsize={line.siblings} aria-posinset={line.index + 1}
            aria-selected={selected} aria-expanded={open} className={styles.row}
            onClick={() => {
              toggle(line); 
            }} onKeyDown={event => {
              navigate(event, line, index); 
            }}>
            <span className={styles.indent} style={{ '--_depth': level - 1 }} />
            <span className={styles.arrow}>{open === undefined ? null : <Icon name={open ? 'chevron-down' : 'chevron-right'} size={12} />}</span>
            <ResourceGlyph visual={row.visual?.visual} type={row.visual?.type} fallback={row.visual ? fallbackOf(row.visual) : 'workflow'}
              size={20} tone={level === 1 ? 'blue' : 'neutral'} label={row.label} />
            <span className={styles.name} data-ov-clip="">{row.label}</span>
            {hidden ? <span className={styles.issues}>{hidden} {hidden === 1 ? 'issue' : 'issues'}</span> : null}
            <span className={statusPaintClass(styles.status, row.role)} data-ov-role={row.role}>
              <StatusGlyph role={row.role} queued={row.queued} motion={live && selected ? 'auto' : 'still'} />
              {row.status}
            </span>
            {row.elapsed === undefined ? null : <span className={styles.time}>{row.elapsed}</span>}
          </button>
        );
      })}
    </div>
  );
}
