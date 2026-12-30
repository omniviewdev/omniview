// The sidebar's tree as plain functions over data: which rows are visible, which row holds the one tab stop, and what a key does.
// No React and no DOM: every rule is a unit test, and a renderer only draws the answers.
//
// Shape of the answers, from the design: a flat list of rows with a level (the mock's `H.tree`, ch12 SB1), the WAI-ARIA tree view keys
// (the mock's controller, shell-widgets.js), one tab stop (a roving tabindex), and a state that is the same object when nothing changed.
// Not built yet: PageUp and PageDown, and the windowing and chunked expand-all a catalog of thousands of nodes needs
// (docs/ui-next/optimisations.md LIB-10 to LIB-15). Rows are plain data and `flatten` is O(visible rows), so none of it is foreclosed.

/** What the core needs of a node: an id, children when it is a group, and `expanded` when a group says it starts open. A screen's own node type is richer; each row hands it back untouched. */
export type TreeShape<Node> = {
  readonly id: string;
  readonly children?: readonly Node[];
  readonly expanded?: boolean | undefined;
};
export type TreeLike = {
  readonly id: string;
  readonly children?: readonly TreeLike[];
  readonly expanded?: boolean | undefined;
};

/** One visible row, with what a tree item announces. */
export type TreeRow<Node extends TreeShape<Node> = TreeLike> = {
  readonly node: Node;
  readonly id: string;
  /** 1 for a root: `aria-level`. */
  readonly level: number;
  readonly parent: string | undefined;
  /** A group: a node with children. Only groups open and close. */
  readonly expandable: boolean;
  readonly expanded: boolean;
  /** Size of the row's set of siblings, and its 1-based place in it: `aria-setsize` and `aria-posinset`. */
  readonly setSize: number;
  readonly position: number;
};

/** How `walk` reads a tree of any shape, and what it tells of it. */
export type Walk<Node> = {
  readonly id: (node: Node) => string;
  /** A node with one child or more is a group, and so is one whose children are still loading. */
  readonly children: (node: Node) => readonly Node[] | 'loading' | undefined;
  /** The siblings under `parent` in the order to draw them. Asked for the roots and for an open group only. */
  readonly order?:
    | ((siblings: readonly Node[], parent: string | undefined) => readonly Node[])
    | undefined;
  readonly row: (
    node: Node,
    id: string,
    level: number,
    parent: string | undefined,
    expandable: boolean,
    expanded: boolean,
    setSize: number,
    position: number,
  ) => void;
  /** An open group whose children are loading, told right after its row. */
  readonly loading?: ((id: string, level: number) => void) | undefined;
};

/** The one walk of the rows on screen: every root, and the children of each open group, in order. One pass over what is visible. */
export function walk<Node>(
  nodes: readonly Node[],
  open: ReadonlySet<string>,
  tree: Walk<Node>,
): void {
  // The groups above the node at hand. A node whose id is among them (data that holds itself) is not opened, or the walk would never end.
  const above = new Set<string>();
  const visit = (given: readonly Node[], level: number, parent: string | undefined): void => {
    const siblings = tree.order === undefined ? given : tree.order(given, parent);
    for (let index = 0; index < siblings.length; index++) {
      const node = siblings[index];
      if (node === undefined) {
        continue;
      }

      const id = tree.id(node);
      const children = tree.children(node);
      const expandable = !above.has(id) && (children === 'loading' || (children?.length ?? 0) > 0);
      const expanded = expandable && open.has(id);
      tree.row(node, id, level, parent, expandable, expanded, siblings.length, index + 1);
      if (!expanded || children === undefined) {
        continue;
      }

      if (children === 'loading') {
        tree.loading?.(id, level);
      } else {
        above.add(id);
        visit(children, level + 1, id);
        above.delete(id);
      }
    }
  };

  visit(nodes, 1, undefined);
}

const idOf = (node: TreeLike) => node.id;
const childrenOf = <Node extends TreeShape<Node>>(node: Node) => node.children;

/**
 * The rows on screen, in order: every root, and the children of each open group. One pass over what is visible. With `out`, the rows are written
 * into that array (emptied first) and it is returned, so a caller that re-flattens on every change allocates the list once.
 */
export function flatten<Node extends TreeShape<Node>>(
  nodes: readonly Node[],
  open: ReadonlySet<string>,
  out: Array<TreeRow<Node>> = [],
): Array<TreeRow<Node>> {
  out.length = 0;
  walk<Node>(nodes, open, {
    id: idOf,
    children: childrenOf,
    row: (node, id, level, parent, expandable, expanded, setSize, position) => {
      out.push({ node, id, level, parent, expandable, expanded, setSize, position });
    },
  });
  return out;
}

/** The rows on screen, in order (`flatten` into a new array). */
export function visibleRows<Node extends TreeShape<Node>>(
  nodes: readonly Node[],
  open: ReadonlySet<string>,
): Array<TreeRow<Node>> {
  return flatten(nodes, open);
}

/** Every group in the tree, at any depth: the open set that expands all. */
export function allGroupIds<Node extends TreeShape<Node>>(
  nodes: readonly Node[],
): ReadonlySet<string> {
  const ids = new Set<string>();
  const walk = (siblings: readonly Node[]): void => {
    for (const node of siblings) {
      if (node.children !== undefined && node.children.length > 0) {
        ids.add(node.id);
        walk(node.children);
      }
    }
  };

  walk(nodes);
  return ids;
}

/**
 * The nodes that `keep` accepts and the groups above them, with the open set that shows every hit: the groups that lead to a hit. A group that
 * hits and has no hit below it keeps all its children and is not opened. The given nodes are not changed; a node with filtered children is a copy.
 */
export function filterTree<Node extends TreeShape<Node>>(
  nodes: readonly Node[],
  keep: (node: Node) => boolean,
): { readonly nodes: readonly Node[]; readonly open: ReadonlySet<string> } {
  const open = new Set<string>();
  const walk = (siblings: readonly Node[]): Node[] => {
    const kept: Node[] = [];
    for (const node of siblings) {
      const below = node.children === undefined ? [] : walk(node.children);
      if (below.length > 0) {
        open.add(node.id);
        kept.push({ ...node, children: below });
      } else if (keep(node)) {
        kept.push(node);
      }
    }

    return kept;
  };

  return { nodes: walk(nodes), open };
}

/**
 * The index of the row a type-ahead text selects, or -1. The match is a case-insensitive prefix of `labelOf(row.node)`, searched from the row
 * after `from` and wrapping round. A text that is one letter repeated cycles through the rows that start with it; any other text starts at `from`,
 * so typing on keeps the row that already matches.
 */
export function typeahead<Node extends TreeShape<Node>>(
  rows: ReadonlyArray<TreeRow<Node>>,
  from: number,
  text: string,
  labelOf: (node: Node) => string,
): number {
  if (text === '' || rows.length === 0) {
    return -1;
  }

  const needle = text.toLowerCase();
  const cycling = [...needle].every((letter) => letter === needle[0]);
  const prefix = cycling ? (needle[0] ?? '') : needle;
  const first = cycling ? from + 1 : Math.max(from, 0);
  for (let step = 0; step < rows.length; step++) {
    const index = (first + step) % rows.length;
    const row = rows[index];
    if (row !== undefined && labelOf(row.node).toLowerCase().startsWith(prefix)) {
      return index;
    }
  }

  return -1;
}

/** The groups that are open on screen, sorted: the open groups of `visibleRows`, which are those whose ancestors are all open too. The same list whatever order they were opened in. */
export function expandedIds<Node extends TreeShape<Node>>(
  rows: ReadonlyArray<TreeRow<Node>>,
): readonly string[] {
  return rows
    .filter((row) => row.expanded)
    .map((row) => row.id)
    .sort();
}

/**
 * The groups open at first: the ones the screen asked for that are groups, and every ancestor of `current`, so the current entry is
 * never hidden at load. Runs once per tree, not per render.
 */
export function revealed<Node extends TreeShape<Node>>(
  nodes: readonly Node[],
  open: Iterable<string>,
  current: string | undefined,
): ReadonlySet<string> {
  const groups = new Set<string>();
  let ancestors: readonly string[] = [];
  const visit = (siblings: readonly Node[], path: readonly string[]): void => {
    for (const node of siblings) {
      if (node.id === current) {
        ancestors = path;
      }

      if (node.children !== undefined && node.children.length > 0) {
        groups.add(node.id);
        visit(node.children, [...path, node.id]);
      }
    }
  };

  visit(nodes, []);

  const result = new Set<string>();
  for (const id of open) {
    if (groups.has(id)) {
      result.add(id);
    }
  }

  for (const id of ancestors) {
    result.add(id);
  }

  return result;
}

/**
 * The groups that say they start open (`expanded`, KL7) and have not been given that start yet (`seeded`), settled in ONE walk of what is on screen: the open set with each of them opened and `seeded` with each of them added, or `undefined` when there is none. A group is on screen when
 * every group above it is open, so one inside a closed group is given its start when it first comes into view, and a chain of groups that all say `expanded` is opened to its end in this walk, whatever its depth: a caller that opened one level for each render would meet React's limit
 * on the updates of a render (25) at the 26th. A group that is open already is added to `seeded` too: it has had its start. A group the user closed is in `seeded`, so it is not opened again, and nothing below it is walked. The walk is as long as what is on screen, as `visibleRows` is.
 */
export function startingOpen<Node extends TreeShape<Node>>(
  nodes: readonly Node[],
  open: ReadonlySet<string>,
  seeded: ReadonlySet<string>,
): { readonly open: ReadonlySet<string>; readonly seeded: ReadonlySet<string> } | undefined {
  const found: { given?: Set<string> | undefined; opened?: Set<string> | undefined } = {};
  const walk = (siblings: readonly Node[]): void => {
    for (const node of siblings) {
      // Only a group has a start.
      if (node.children === undefined || node.children.length === 0) {
        continue;
      }

      let on = open.has(node.id);
      if (node.expanded === true && !seeded.has(node.id)) {
        found.given ??= new Set<string>();
        found.given.add(node.id);
        if (!on) {
          found.opened ??= new Set<string>();
          found.opened.add(node.id);
          on = true;
        }
      }

      if (on) {
        walk(node.children);
      }
    }
  };

  walk(nodes);
  return found.given === undefined
    ? undefined
    : {
        open: found.opened === undefined ? open : new Set([...open, ...found.opened]),
        seeded: new Set([...seeded, ...found.given]),
      };
}

/** Whether an entry or a group with this id is anywhere in the tree. */
export function hasNode<Node extends TreeShape<Node>>(nodes: readonly Node[], id: string): boolean {
  return nodes.some(
    (node) => node.id === id || (node.children !== undefined && hasNode(node.children, id)),
  );
}

/** The open set after opening or closing one group. The set it was given when nothing changes, so a no-op is no new state. */
export function toggled(
  open: ReadonlySet<string>,
  id: string,
  force?: boolean,
): ReadonlySet<string> {
  const want = force ?? !open.has(id);
  if (want === open.has(id)) {
    return open;
  }

  const next = new Set(open);
  if (want) {
    next.add(id);
  } else {
    next.delete(id);
  }

  return next;
}

/** The row that holds the tree's one tab stop: the stop if it is still a row, else the current entry, else the first row. */
export function stopOf<Node extends TreeShape<Node>>(
  rows: ReadonlyArray<TreeRow<Node>>,
  stop: string | undefined,
  current: string | undefined,
): string | undefined {
  const isRow = (id: string | undefined) => id !== undefined && rows.some((row) => row.id === id);
  if (isRow(stop)) {
    return stop;
  }

  return isRow(current) ? current : rows[0]?.id;
}

/** What a key did. `handled` says whether the tree owns the key (the caller then prevents the browser's default); `activate` is an entry chosen with Enter or Space. */
export type KeyResult = {
  readonly handled: boolean;
  readonly open: ReadonlySet<string>;
  readonly stop: string | undefined;
  readonly activate: string | undefined;
};

/**
 * One key on the tree, with the stop where it is. The keys are the WAI-ARIA tree view's: Down and Up move the stop, Home and End jump,
 * Right opens a group and then enters it, Left closes an open group and then goes to the parent, Enter and Space open or close a group
 * and choose an entry. The opened set is the one given unless a group opened or closed.
 */
export function press<Node extends TreeShape<Node> = TreeLike>(
  rows: ReadonlyArray<Pick<TreeRow<Node>, 'id' | 'parent' | 'expandable' | 'expanded'>>,
  open: ReadonlySet<string>,
  stop: string | undefined,
  key: string,
): KeyResult {
  const at = rows.findIndex((row) => row.id === stop);
  const row = rows[at];
  const ignored: KeyResult = { handled: false, open, stop, activate: undefined };
  if (row === undefined) {
    return ignored;
  }

  const to = (target: Pick<TreeRow<Node>, 'id'> | undefined): KeyResult => ({
    handled: true,
    open,
    stop: (target ?? row).id,
    activate: undefined,
  });
  switch (key) {
    case 'ArrowDown':
      return to(rows[Math.min(at + 1, rows.length - 1)]);
    case 'ArrowUp':
      return to(rows[Math.max(at - 1, 0)]);
    case 'Home':
      return to(rows[0]);
    case 'End':
      return to(rows.at(-1));
    case 'ArrowRight':
      return row.expandable && !row.expanded
        ? { ...to(row), open: toggled(open, row.id, true) }
        : to(row.expandable ? rows[at + 1] : row);
    case 'ArrowLeft':
      return row.expanded
        ? { ...to(row), open: toggled(open, row.id, false) }
        : to(rows.find((candidate) => candidate.id === row.parent));
    case 'Enter':
    case ' ':
      return row.expandable
        ? { ...to(row), open: toggled(open, row.id) }
        : { ...to(row), activate: row.id };
    default:
      return ignored;
  }
}

/**
 * What a tree held when it was last on screen: the groups its user had open (every one they opened and did not close, whether or not the nodes hold it now: a plugin's skeleton comes before its data, and a group that is
 * not there yet must not be lost with the first answer), and the current entry it last made sure was in view (`undefined`: none yet). The second is what tells a tree that comes back whether its current entry
 * changed while it was away: only then is the entry brought into view again, so a group the user closed with the current entry inside it stays closed. `seeded` (KL7) is the groups that were given their start (`startingOpen`): a tree that comes
 * back opens no group the user closed because its node says `expanded`. Absent: none was given one yet.
 */
export type TreeRecord = {
  readonly open: ReadonlySet<string>;
  readonly shown: string | undefined;
  readonly seeded?: ReadonlySet<string> | undefined;
};

/**
 * What a window remembers of its sidebars' trees while a tree is not on screen, by the key of the tree (the rail entry it belongs to and its name): a plugin that stopped and was loaded again, or a rail that went to
 * another entry and came back, shows the tree it left, with its groups as the user left them. It lives as long as the window does and is not saved: a restart still starts with the groups closed (S3a lists them as
 * not restored). A tree keeps its record up to date while it is on screen and recalls it when it mounts.
 */
export type TreeMemory = {
  readonly recall: (key: string) => TreeRecord | undefined;
  readonly keep: (key: string, record: TreeRecord) => void;
};

export function createTreeMemory(): TreeMemory {
  const records = new Map<string, TreeRecord>();
  return {
    recall: (key) => records.get(key),
    keep: (key, record) => {
      records.set(key, record);
    },
  };
}
