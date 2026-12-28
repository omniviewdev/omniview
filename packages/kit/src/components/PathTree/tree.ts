import type { PathTreeRow } from './PathTree';

/** One line of the tree: a segment of a path, whether or not a row names the path that ends there. */
export type TreeNode = {
  /** What the line shows: the name of its segment ("grafana.ini"), or "/" for the root when a row names it. */
  readonly name: string;
  /** The absolute path the line stands for, the whole of it: for a tip. */
  readonly path: string;
  /** The rows whose path is exactly this one, in the order they were given. None: the line is a directory that no row names. */
  readonly rows: readonly PathTreeRow[];
  readonly children: readonly TreeNode[];
};

/** A directory while the tree is being built: its name, the rows that name it, and the directories under it in the order the rows first reached them (a Map keeps it). */
type Draft = {
  readonly name: string;
  readonly rows: PathTreeRow[];
  readonly children: Map<string, Draft>;
};

const draft = (name: string): Draft => ({ name, rows: [], children: new Map() });

/** The names a path goes through: doubled and trailing slashes name nothing, and a path with no leading slash is the same path. The names are taken as they are (`.` and `..` are names). */
const namesOf = (path: string) => path.split('/').filter((name) => name !== '');

/** A line of the tree from a directory, and the lines under it. `above` is the absolute path of the line above ("" at the top of the tree). */
function lineOf(start: Draft, above: string): TreeNode {
  const path = `${above}/${start.name}`;
  return {
    name: start.name,
    path,
    rows: start.rows,
    children: [...start.children.values()].map((child) => lineOf(child, path)),
  };
}

/**
 * The tree the rows make: a line for each segment of each path, nested by path, so that a path under another is under it and is drawn from it. Nothing is folded: a run of directories that no row names is a line for each of them.
 * The order is the order of the rows: a directory stands where the first row that reaches it does, siblings keep the order they were first reached in, and what is under a directory is drawn with it. When a row names the
 * root ("/") the whole tree is under it; otherwise the tree starts at the top-level directories. The rows are not changed.
 */
export function treeOf(rows: readonly PathTreeRow[]): readonly TreeNode[] {
  const root = draft('');
  for (const row of rows) {
    let node = root;
    for (const name of namesOf(row.path)) {
      let next = node.children.get(name);
      if (next === undefined) {
        next = draft(name);
        node.children.set(name, next);
      }

      node = next;
    }

    node.rows.push(row);
  }

  if (root.rows.length > 0) {
    return [
      {
        name: '/',
        path: '/',
        rows: root.rows,
        children: [...root.children.values()].map((child) => lineOf(child, '')),
      },
    ];
  }

  return [...root.children.values()].map((child) => lineOf(child, ''));
}
