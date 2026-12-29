import { useId, useState, type ReactElement, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Icon, type IconName } from '../Icon';
import { MiddleEllipsis } from '../MiddleEllipsis';
import { tip } from '../TooltipHost';
import styles from './PathTree.module.css';
import { treeOf, type TreeNode } from './tree';

export type PathTreeColumn = {
  /** Keys the cell of a row: `cells` holds what a row has in this column, by this id. Unique among the columns. */
  readonly id: string;
  /** What the column holds ("Source", "Access"). The head of the column where the cells stand beside the names, the word before a cell where they stand under them, and the name of the cell's group for a screen reader. */
  readonly label: string;
  /** Align at the start (default) or end. Where the cells stand under the names, a trailing end-aligned cell stays beside its name without a visible label, for self-describing values such as an access chip. */
  readonly align?: 'start' | 'end' | undefined;
};

export type PathTreeRow = {
  /** The absolute path the row stands at ("/etc/app"); "/" is the root. Doubled and trailing slashes change nothing, and rows with the same path stand one after another on the line of that path. */
  readonly path: string;
  /** Decorative glyph before the name. Defaults to a folder for branches and a document for leaves. */
  readonly icon?: IconName | undefined;
  /** After the name: what is there, a glyph and a word or a chip. Drawn only for a row, never for a directory that only leads to rows. */
  readonly type?: ReactNode;
  /** The facts of the row, by the id of the column each is in. Every column is one track for the whole tree, so the cells of a column line up whatever the depth of their lines. A cell the row has no value for leaves its place empty. */
  readonly cells?: Readonly<Record<string, ReactNode>> | undefined;
  /** What to say of the row beyond what it draws (the reason of a mark), under the whole path, in the tip of the name. */
  readonly tip?: string | undefined;
  /** What is under the row once it is opened: the contents of what the row stands for, drawn under its line, from the place of its name. A row that has it opens and closes with a toggle, and is closed to begin with. */
  readonly details?: ReactNode;
};

export type PathTreeProps = {
  /** What the paths are ("Mounts"): the name of the list. */
  readonly label: string;
  /** The columns of the facts at the end of a line, in order, one track each for the whole tree. */
  readonly columns?: readonly PathTreeColumn[] | undefined;
  /** The rows, by path. The tree is the order of the rows: a directory stands where the first row that reaches it does, so pass them sorted by path to have the tree sorted. */
  readonly rows: readonly PathTreeRow[];
} & DataAttributes;

const NO_COLUMNS: readonly PathTreeColumn[] = [];

/** A slot that holds something to draw: not `undefined`, `null`, `false` or an empty string (what `condition && <Mark />` leaves behind). */
const drawn = (slot: ReactNode) =>
  slot !== undefined && slot !== null && slot !== false && slot !== '';

/** What the lines share: the columns, the base of the ids, and which lines are open. */
type Shared = {
  readonly columns: readonly PathTreeColumn[];
  readonly base: string;
  readonly isOpen: (key: string, closed: boolean) => boolean;
  readonly toggle: (key: string, open: boolean) => void;
};

type LinesProps = { readonly node: TreeNode; readonly depth: number; readonly shared: Shared };

/** The lines of one path: one for each row that names it, or one for the directory when none does; what is under the path hangs from the last of them. */
function Lines({ node, depth, shared }: LinesProps) {
  const rows: ReadonlyArray<PathTreeRow | undefined> =
    node.rows.length === 0 ? [undefined] : node.rows;
  return rows.map((row, index) => {
    // A line is told apart by its path, and by its place among the lines of that path when there are several.
    const key = index === 0 ? node.path : `${node.path}\u0000${String(index)}`;
    const id = `${shared.base}-${encodeURIComponent(key)}`;
    const hasChildren = index === rows.length - 1 && node.children.length > 0;
    const hasDetails = row !== undefined && drawn(row.details);
    // A line that has details is closed to begin with, and one that only has lines under it is open.
    const open = (hasChildren || hasDetails) && shared.isOpen(key, hasDetails);
    const controls = [
      open && hasDetails ? `${id}-details` : undefined,
      open && hasChildren ? `${id}-group` : undefined,
    ]
      .filter((entry) => entry !== undefined)
      .join(' ');
    // The tip of the name: the whole path when the name is only its end or the row says something more; none when the name is the whole path.
    const words =
      row?.tip === undefined || row.tip.trim() === ''
        ? node.name === node.path
          ? undefined
          : node.path
        : `${node.path}\n${row.tip}`;
    const name = (
      <span className={styles.label} data-ov-part="label">
        <Icon name={row?.icon ?? (hasChildren ? 'folder' : 'file-text')} size={12} />
        <MiddleEllipsis {...dataAttributes(tip(words))}>{node.name}</MiddleEllipsis>
      </span>
    );
    return (
      <li key={index} className={styles.item} data-ov-part="item" style={{ '--_depth': depth }}>
        <div
          className={styles.row}
          data-ov-part="row"
          data-ov-structural={row === undefined ? 'true' : undefined}
        >
          <div className={styles.name} data-ov-part="name">
            <span className={styles.indent} data-ov-part="indent" aria-hidden="true" />
            {hasChildren || hasDetails ? (
              <button
                type="button"
                tabIndex={0}
                id={`${id}-toggle`}
                className={styles.toggle}
                data-ov-part="toggle"
                aria-expanded={open}
                aria-controls={controls === '' ? undefined : controls}
                onClick={() => {
                  shared.toggle(key, !open);
                }}
              >
                <Icon name="chevron-right" />
                {name}
              </button>
            ) : (
              <>
                <span className={styles.gutter} data-ov-part="gutter" aria-hidden="true" />
                {name}
              </>
            )}
            {row !== undefined && drawn(row.type) ? (
              <span className={styles.type} data-ov-part="type">
                {row.type}
              </span>
            ) : null}
          </div>
          {shared.columns.map((column, at) => {
            const cell = row?.cells?.[column.id];
            return row !== undefined && drawn(cell) ? (
              <div
                key={column.id}
                className={styles.cell}
                data-ov-part="cell"
                data-ov-column={column.id}
                data-ov-align={column.align === 'end' ? 'end' : undefined}
                role="group"
                aria-label={column.label}
                style={{ '--_at': at + 2 }}
              >
                {cell}
              </div>
            ) : null;
          })}
        </div>
        {open && hasDetails ? (
          <div
            id={`${id}-details`}
            className={styles.details}
            role="group"
            aria-labelledby={`${id}-toggle`}
            data-ov-part="details"
          >
            {row.details}
          </div>
        ) : null}
        {open && hasChildren ? (
          <ul id={`${id}-group`} className={styles.group} role="list" data-ov-part="group">
            {node.children.map((child) => (
              <Lines key={child.path} node={child} depth={depth + 1} shared={shared} />
            ))}
          </ul>
        ) : null}
      </li>
    );
  });
}

/**
 * Absolute paths as a filesystem tree: a line for each segment of each path, nested by path and indented a level for each, with a guide for each level. A line starts with the name of its segment and, after it, the type of what
 * is there (`type`); the facts of a row stand at the end of the line in columns (`columns`, `cells`), under one line of the columns' names, each column one track for the whole tree so that its cells line up whatever the depth of their lines. A directory that no row names
 * only leads on: it is muted, and has no type and no cells. A line with lines under it opens and closes them with a toggle before its name (open to begin with), and a row that has `details` opens and closes what is under it the same
 * way (closed to begin with); the toggles are Tab stops, and the tree remembers what was opened and closed when its rows change. Where the tree is narrow the cells of a line stand under its name instead of beside it. The list is not a
 * tree widget: nothing in it is selected, so what the slots hold stays in the Tab order and the list has no keys of its own. A long name is cut in the middle and read whole. Props are closed: no `className`, no `style`;
 * `data-*` passes through.
 * @category Tables & lists
 * @icon folder-tree
 */
export function PathTree({
  label,
  columns = NO_COLUMNS,
  rows,
  ...rest
}: PathTreeProps): ReactElement | null {
  const base = useId();
  // The lines that were opened or closed by hand, by their keys: the rest are as they begin.
  const [opened, setOpened] = useState<ReadonlyMap<string, boolean>>(() => new Map());
  const nodes = treeOf(rows);
  if (nodes.length === 0) {
    return null;
  }

  const shared: Shared = {
    columns,
    base,
    isOpen: (key, closed) => opened.get(key) ?? !closed,
    toggle: (key, open) => {
      setOpened((current) => new Map(current).set(key, open));
    },
  };
  const facts = columns.length === 0 ? undefined : columns.length > 2 ? 'many' : 'few';
  return (
    <div className={styles.frame}>
      <ul
        {...dataAttributes(rest)}
        className={styles.root}
        role="list"
        aria-label={label}
        data-ov-part="path-tree"
        data-ov-facts={facts}
        style={{ '--_columns': columns.length }}
      >
        {facts === undefined ? null : (
          <li className={styles.head} aria-hidden="true" data-ov-part="head">
            {columns.map((column, at) => (
              <span
                key={column.id}
                className={styles.headCell}
                data-ov-part="head-cell"
                data-ov-label={column.label}
                data-ov-align={column.align === 'end' ? 'end' : undefined}
                style={{ '--_at': at + 2 }}
              />
            ))}
          </li>
        )}
        {nodes.map((node) => (
          <Lines key={node.path} node={node} depth={0} shared={shared} />
        ))}
      </ul>
    </div>
  );
}
