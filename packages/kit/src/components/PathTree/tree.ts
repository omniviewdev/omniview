import type { PathTreeRow } from './PathTree';

/** One line of the tree: a path that rows name, a directory that leads to more than one of them, or a run of directories folded into the path that ends it. */
export type TreeNode = {
  /** What the line shows: its path from the line above it. A line at the top of the tree starts with "/", and so does the root when a row names it. */
  readonly label: string;
  /** The absolute path the line stands for, folded segments included: the whole of it, for a tip. */
  readonly path: string;
  /** The rows whose path is exactly this one, in the order they were given. None: the line is a directory that no row names. */
  readonly rows: readonly PathTreeRow[];
  readonly children: readonly TreeNode[];
};

/** A directory while the tree is being built: its name, the rows that name it, and the directories under it in the order the rows first reached them (a Map keeps it). */
type Draft = { readonly name: string; readonly rows: PathTreeRow[]; readonly children: Map<string, Draft> };

const draft = (name: string): Draft => ({ name, rows: [], children: new Map() });

/** The names a path goes through: doubled and trailing slashes name nothing, and a path with no leading slash is the same path. The names are taken as they are (`.` and `..` are names). */
const namesOf = (path: string) => path.split('/').filter((name) => name !== '');

/** The one directory a directory leads to, when no row names the directory itself: what a folded label is made of. */
function soleChild(node: Draft): Draft | undefined {
  return node.rows.length === 0 && node.children.size === 1 ? node.children.values().next().value : undefined;
}

/**
 * A line of the tree from a directory: a run of directories that no row names and that lead one way is folded into one label ("var/lib/data"), because each of them would be a line that says nothing and
 * has one child. A directory that a row names stands on its own, so that the row stays on the line its path says. `above` is the absolute path of the line above ("" at the top of the tree); `top` says that the
 * label starts at the top of the tree and so starts with a slash.
 */
function lineOf(start: Draft, above: string, top: boolean): TreeNode {
  let node = start;
  let name = start.name;
  for (let only = soleChild(node); only !== undefined; only = soleChild(node)) {
    node = only;
    name = `${name}/${only.name}`;
  }

  const path = `${above}/${name}`;
  return { label: top ? `/${name}` : name, path, rows: node.rows, children: [...node.children.values()].map((child) => lineOf(child, path, false)) };
}

/**
 * The tree the rows make: one line for each path that a row names and for each directory that leads to two or more of them, nested by path. The order is the order of the rows: a directory stands where the first row that reaches
 * it does, siblings keep the order they were first reached in, and what is under a directory is drawn with it. When a row names the root ("/") the whole tree is under it; otherwise the tree starts at the top-level directories.
 * The rows are not changed.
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
    return [{ label: '/', path: '/', rows: root.rows, children: [...root.children.values()].map((child) => lineOf(child, '', false)) }];
  }

  return [...root.children.values()].map((child) => lineOf(child, '', true));
}
