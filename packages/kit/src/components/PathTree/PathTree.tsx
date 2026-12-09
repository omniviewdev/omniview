import type { ReactElement, ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { MiddleEllipsis } from '../MiddleEllipsis';
import { tip } from '../TooltipHost';
import styles from './PathTree.module.css';
import { treeOf, type TreeNode } from './tree';

export type PathTreeRow = {
  /** The absolute path the row stands at ("/etc/app"); "/" is the root. Doubled and trailing slashes change nothing, and rows with the same path share a line's place, one after another. */
  readonly path: string;
  /** Before the path: a glyph or a mark of what is there. Drawn only for a row, never for a directory that only leads to rows. */
  readonly lead?: ReactNode;
  /** At the end of the row, after the path: what is there, and how. Its place is the end of the row, so the trails of rows end at one edge. */
  readonly trail?: ReactNode;
  /** What to say of the row beyond what it draws (the reason of a mark), under the whole path, in the tip of the path. */
  readonly tip?: string | undefined;
};

export type PathTreeProps = {
  /** What the paths are ("Mounts"): the name of the list. */
  readonly label: string;
  /** The rows, by path. The tree is the order of the rows: a directory stands where the first row that reaches it does, so pass them sorted by path to have the tree sorted. */
  readonly rows: readonly PathTreeRow[];
} & DataAttributes;

/** A slot that holds something to draw: not `undefined`, `null`, `false` or an empty string (what `condition && <Mark />` leaves behind). */
const drawn = (slot: ReactNode) => slot !== undefined && slot !== null && slot !== false && slot !== '';

type LineProps = { readonly node: TreeNode; readonly depth: number };

/** The lines of one path: one for each row that names it, or one for the directory when none does; what is under the path hangs from the last of them. */
function Lines({ node, depth }: LineProps) {
  const rows: ReadonlyArray<PathTreeRow | undefined> = node.rows.length === 0 ? [undefined] : node.rows;
  return rows.map((row, index) => {
    // The tip of the path: the whole path when the label is only its end or the row says something more; none when the label is the whole path (a cut one still has its own).
    const words = row?.tip === undefined || row.tip.trim() === '' ? (node.label === node.path ? undefined : node.path) : `${node.path}\n${row.tip}`;
    return (
      <li key={index} className={styles.item} data-ov-part="item">
        <div className={styles.row} data-ov-part="row" data-ov-structural={row === undefined ? 'true' : undefined} style={{ '--_depth': depth }}>
          <span className={styles.indent} data-ov-part="indent" aria-hidden="true" />
          {row !== undefined && drawn(row.lead) ? (
            <span className={styles.lead} data-ov-part="lead">
              {row.lead}
            </span>
          ) : null}
          <span className={styles.label} data-ov-part="label">
            <MiddleEllipsis path {...dataAttributes(tip(words))}>
              {node.label}
            </MiddleEllipsis>
          </span>
          {row !== undefined && drawn(row.trail) ? (
            <span className={styles.trail} data-ov-part="trail">
              {row.trail}
            </span>
          ) : null}
        </div>
        {index === rows.length - 1 && node.children.length > 0 ? (
          <ul className={styles.group} role="list" data-ov-part="group">
            {node.children.map((child) => (
              <Lines key={child.path} node={child} depth={depth + 1} />
            ))}
          </ul>
        ) : null}
      </li>
    );
  });
}

/**
 * Absolute paths as a tree: a line for each path a row names and for each directory that leads to two or more of them, nested by path, with a guide for each level of nesting. A run of directories that lead one way is one label
 * ("/var/lib/data"), and a label under a line is the path from it, whole in its tip. Each row has two slots, `lead` before the path and `trail` at the end of the line; they hold what the caller draws (a glyph, a chip, a state), and a
 * directory that no row names has none. The list is not a tree widget: nothing in it is selected or opened, so what the slots hold stays in the Tab order and the list has no keys of its own. A long path is cut in the middle
 * and read whole. Props are closed: no `className`, no `style`; `data-*` passes through.
 */
export function PathTree({ label, rows, ...rest }: PathTreeProps): ReactElement | null {
  const nodes = treeOf(rows);
  if (nodes.length === 0) {
    return null;
  }

  return (
    <ul {...dataAttributes(rest)} className={styles.root} role="list" aria-label={label} data-ov-part="path-tree">
      {nodes.map((node) => (
        <Lines key={node.path} node={node} depth={0} />
      ))}
    </ul>
  );
}
