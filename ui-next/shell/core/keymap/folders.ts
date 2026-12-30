// The Keyboard page's tree: the host commands in folders by the prefix of their id, and the actions plugins contribute under `Plugins › <plugin>` (by the category the action declares). A folder is a command id prefix and
// a title (`folders` of the root built-in scheme, `./schemes.ts`); a command goes in the folder of the longest prefix it has (`host.tab.close` in `host.tab`; `host.search` is its own prefix), and one that has none in
// `Other`. Plain data and pure functions: the page draws the nodes (the kit's `Tree` takes `id`, `label` and `children`).

/** A command or an action the page lists. */
export type FolderRow = {
  readonly id: string;
  readonly title: string;
  /** The plugin an action belongs to. Absent for a host command. */
  readonly pluginID?: string | undefined;
  /** The category an action declares in the palette; it groups the plugin's actions below the plugin's folder. */
  readonly category?: string | undefined;
};

export type FolderNode<R extends FolderRow = FolderRow> = {
  readonly id: string;
  readonly label: string;
  /** A folder has children; a leaf has the row it stands for. */
  readonly children?: ReadonlyArray<FolderNode<R>>;
  readonly row?: R;
};

export const OTHER_FOLDER = 'Other';
export const PLUGINS_FOLDER = 'Plugins';

/** The folder of a host command: the title of the longest prefix in `folders` that is the command's id or ends where a segment of it does. */
function prefixOf(command: string, folders: Readonly<Record<string, string>>): string | undefined {
  let found: string | undefined;
  for (const prefix of Object.keys(folders)) {
    if (
      (command === prefix || command.startsWith(`${prefix}.`)) &&
      (found === undefined || prefix.length > found.length)
    ) {
      found = prefix;
    }
  }

  return found;
}

const leaf = <R extends FolderRow>(row: R): FolderNode<R> => ({
  id: `row:${row.id}`,
  label: row.title,
  row,
});

const byLabel = <R extends FolderRow>(left: FolderNode<R>, right: FolderNode<R>): number =>
  left.label.localeCompare(right.label);

/**
 * The tree for a list of rows. Folders come in the order of `folders` and then `Other`, `Plugins` last; a folder with nothing in it is not drawn. Rows keep the order they were given in inside a host folder; a plugin's
 * folders and their rows are sorted by name. `plugins` names a plugin by its id (an id that is not in it names itself).
 */
export function folderTree<R extends FolderRow>(
  rows: readonly R[],
  folders: Readonly<Record<string, string>>,
  plugins: ReadonlyMap<string, string> = new Map(),
): ReadonlyArray<FolderNode<R>> {
  const hosted = new Map<string, Array<FolderNode<R>>>();
  const others: Array<FolderNode<R>> = [];
  const owned = new Map<string, R[]>();
  for (const row of rows) {
    if (row.pluginID !== undefined) {
      const held = owned.get(row.pluginID);
      if (held === undefined) {
        owned.set(row.pluginID, [row]);
      } else {
        held.push(row);
      }

      continue;
    }

    const prefix = prefixOf(row.id, folders);
    if (prefix === undefined) {
      others.push(leaf(row));
    } else {
      const held = hosted.get(prefix);
      if (held === undefined) {
        hosted.set(prefix, [leaf(row)]);
      } else {
        held.push(leaf(row));
      }
    }
  }

  const tree: Array<FolderNode<R>> = [];
  for (const [prefix, label] of Object.entries(folders)) {
    const children = hosted.get(prefix);
    if (children !== undefined) {
      tree.push({ id: `folder:${prefix}`, label, children });
    }
  }

  if (others.length > 0) {
    tree.push({ id: 'folder:other', label: OTHER_FOLDER, children: others });
  }

  const owners = [...owned].map(([pluginID, held]): FolderNode<R> => {
    const categories = new Map<string, Array<FolderNode<R>>>();
    const direct: Array<FolderNode<R>> = [];
    for (const row of held) {
      if (row.category === undefined || row.category === '') {
        direct.push(leaf(row));
        continue;
      }

      const group = categories.get(row.category);
      if (group === undefined) {
        categories.set(row.category, [leaf(row)]);
      } else {
        group.push(leaf(row));
      }
    }

    const nested = [...categories]
      .map(([category, children]): FolderNode<R> => ({
        id: `folder:plugin:${pluginID}:${category}`,
        label: category,
        children: children.toSorted(byLabel),
      }))
      .toSorted(byLabel);
    return {
      id: `folder:plugin:${pluginID}`,
      label: plugins.get(pluginID) ?? pluginID,
      children: [...nested, ...direct.toSorted(byLabel)],
    };
  });
  if (owners.length > 0) {
    tree.push({ id: 'folder:plugins', label: PLUGINS_FOLDER, children: owners.toSorted(byLabel) });
  }

  return tree;
}
