import type { IdentityRef } from '../../shared/identityRef';
import type { VisualRef } from '../../shared/visualRef';
import type { FacetVisual } from '../FacetLabel';
import type { StatusIndicator } from '../Status/roles';
import type { IconName } from '../Icon';

export type MenuMetadata = { readonly text: string; readonly icon?: IconName | undefined };

export type MenuKeyHint = {
  /** The displayed chord, in the platform's notation. The menu does not bind the chord. */
  readonly keys: string;
  readonly label: string;
  /** Words for a chord whose displayed glyphs would not read clearly. */
  readonly spokenKeys?: string | undefined;
};

export type MenuEntry = {
  /** Stable and unique among siblings. */
  readonly id: string;
  readonly label: string;
  /** Drawn where every item of its group has a glyph: between two separators all items have one, or none has. */
  readonly icon?: IconName | undefined;
  /** The visual of the thing the item stands for (a resource or one of its parts), drawn in place of `icon`, which stays its fallback. */
  readonly visual?: VisualRef | undefined;
  /** The connection the item stands for: its tile, in place of `icon` and `visual`. */
  readonly identity?: IdentityRef | undefined;
  /** A dot on that tile says that the connection is connected. */
  readonly connected?: boolean | undefined;
  /** The id of the brand the item stands for (`BRAND_MARK_IDS`): its mark is drawn in place of `icon` and `visual`. An id the kit has no mark for is no brand. */
  readonly brand?: string | undefined;
  /** Whose the item is, where it is another's than the menu's: that owner's mark, in place of `icon`, `visual` and `brand`. */
  readonly mark?: Exclude<FacetVisual, StatusIndicator> | undefined;
  /** Display text for a shortcut already owned by the application. */
  readonly shortcut?: string | undefined;
  readonly metadata?: string | MenuMetadata | undefined;
  /** How many the entry stands for (the choices of a filter, with how many things each holds): the kit's count box, after the metadata in the same place, and said in the entry's description. Zero is a count. */
  readonly count?: number | undefined;
  /** Unavailable items never activate. The keyboard can reach them as any other. A reason is also shown as a tip. */
  readonly disabled?: boolean | string | undefined;
  /** A tip for an item whose label cannot say all of it; a disabled item's reason takes its place. */
  readonly tip?: string | undefined;
  readonly destructive?: boolean | undefined;
  /** The pointer rests on the item (a mouse or a pen) or the focus is on it (`on`), or no longer (`off`), for work to begin before it is chosen. An item that goes away says `off` for what it said `on` to. */
  readonly onIntent?: ((phase: 'on' | 'off', how: 'pointer' | 'focus') => void) | undefined;
  /** Key hints shown below the items while this item has focus. */
  readonly hints?: readonly MenuKeyHint[] | undefined;
};

export type MenuAction = MenuEntry & {
  readonly kind: 'action';
  /** Called after the menu closes and gives back focus, so a surface the action opens can take focus. */
  readonly onSelect: () => void;
};

export type MenuCheckbox = MenuEntry & {
  readonly kind: 'checkbox';
  readonly checked: boolean | 'mixed';
  readonly onChange: (checked: boolean) => void;
};

export type MenuRadioOption = MenuEntry;

export type MenuRadioGroup = {
  readonly kind: 'radio';
  readonly id: string;
  readonly label?: string | undefined;
  /** ID of the selected option. */
  readonly value: string;
  readonly options: readonly MenuRadioOption[];
  readonly onChange: (value: string) => void;
};

export type MenuSubmenu = MenuEntry & {
  readonly kind: 'submenu';
  readonly items: readonly MenuItem[];
  /** Its submenu opens, for items that are only worth making then. A menu from a source publishes them as they come. */
  readonly onOpen?: (() => void) | undefined;
};

export type MenuGroup = {
  readonly kind: 'group';
  readonly id: string;
  readonly label?: string | undefined;
  readonly items: readonly MenuItem[];
};

export type MenuSeparator = { readonly kind: 'separator'; readonly id: string };

export type MenuItem =
  | MenuAction
  | MenuCheckbox
  | MenuRadioGroup
  | MenuSubmenu
  | MenuGroup
  | MenuSeparator;

/**
 * A single menu opening. Subscribe after the initial items are visible; publish replacement items or null to dismiss. A menu that opened upward keeps its bottom edge and says so (`upward`): rows that come to it go
 * above the others, so that those do not move, and a row that only stands for them (`Reading…`) is published there at once.
 */
export type MenuSource = {
  readonly items: readonly MenuItem[];
  /** Cleanup runs on every dismissal, before the selected row's callback. Only selection supplies an entry ID. */
  readonly subscribe: (
    update: (items: readonly MenuItem[] | null) => void,
    upward?: boolean,
  ) => (selected?: string) => void;
};

/** A list or a resolver called only on invocation. An array is a snapshot; a source can update only its own opening. */
export type MenuDefinition =
  | readonly MenuItem[]
  | ((
      contextKey: string | undefined,
      trigger: HTMLElement,
    ) => readonly MenuItem[] | MenuSource | null | undefined);

export type MenuRegistry = Readonly<Record<string, MenuDefinition>>;

export type MenuRow = {
  readonly index: number;
  readonly entry: MenuEntry;
  readonly role: 'menuitem' | 'menuitemcheckbox' | 'menuitemradio';
  readonly checked: boolean | 'mixed' | undefined;
  readonly disabled: boolean;
  readonly reason: string | undefined;
  /** The item draws its `icon`, `visual`, `identity`, `brand` or `mark`. */
  readonly glyph: boolean;
} & (
  | { readonly select: () => void; readonly submenu?: never }
  | { readonly select?: never; readonly submenu: readonly MenuItem[] }
);

type MenuNode =
  | { readonly kind: 'row'; readonly row: MenuRow }
  | {
      readonly kind: 'group';
      readonly id: string;
      readonly label: string | undefined;
      readonly children: readonly MenuNode[];
    }
  | MenuSeparator;

export type MenuModel = {
  readonly nodes: readonly MenuNode[];
  readonly rows: readonly MenuRow[];
  readonly mark: boolean;
  readonly icon: boolean;
  readonly arrow: boolean;
  readonly metadataIcon: boolean;
  readonly hinted: readonly MenuRow[];
};

function hasRows(items: readonly MenuItem[]): boolean {
  return items.some((item) => {
    if (item.kind === 'separator') {
      return false;
    }

    if (item.kind === 'group') {
      return hasRows(item.items);
    }

    if (item.kind === 'radio') {
      return item.options.length > 0;
    }

    return true;
  });
}

/** The item is told by the look of a thing, which stands also beside an item that has none. */
const depicts = (entry: MenuEntry): boolean =>
  entry.visual !== undefined ||
  entry.identity !== undefined ||
  entry.brand !== undefined ||
  entry.mark !== undefined;

/** Build only this level. Groups share its navigation order; child menus get their own model when opened. */
export function buildMenu(items: readonly MenuItem[]): MenuModel {
  const rows: MenuRow[] = [];
  const hinted: MenuRow[] = [];
  let mark = false;
  let arrow = false;
  let metadataIcon = false;

  function row(
    entry: MenuEntry,
    role: MenuRow['role'],
    checked: MenuRow['checked'],
    action: (() => void) | readonly MenuItem[],
  ): MenuNode {
    const empty = typeof action !== 'function' && !hasRows(action);
    const reason =
      typeof entry.disabled === 'string'
        ? entry.disabled
        : empty
          ? 'No options available'
          : undefined;
    const item: MenuRow = {
      glyph: depicts(entry) || entry.icon !== undefined,
      index: rows.length,
      entry,
      role,
      checked,
      disabled: entry.disabled === true || reason !== undefined,
      reason,
      ...(typeof action === 'function' ? { select: action } : { submenu: action }),
    };
    rows.push(item);
    if (entry.hints?.length) {
      hinted.push(item);
    }

    mark ||= checked !== undefined;
    arrow ||= typeof action !== 'function';
    metadataIcon ||= typeof entry.metadata === 'object' && entry.metadata.icon !== undefined;
    return { kind: 'row', row: item };
  }

  /** Between two separators every item has a glyph, or no item draws an `icon`: a gap in a column of glyphs reads as a fault. */
  function level(nodes: readonly MenuNode[]): readonly MenuNode[] {
    const next = [...nodes];
    let start = 0;
    for (let end = 0; end <= next.length; end++) {
      if (end < next.length && next[end]?.kind === 'row') {
        continue;
      }

      const section = next.slice(start, end);
      if (section.some((node) => node.kind === 'row' && !node.row.glyph)) {
        for (const [at, node] of section.entries()) {
          if (node.kind === 'row' && node.row.glyph && !depicts(node.row.entry)) {
            const plain = { ...node.row, glyph: false };
            rows[plain.index] = plain;
            next[start + at] = { kind: 'row', row: plain };
          }
        }
      }

      start = end + 1;
    }

    return next;
  }

  function group(entries: readonly MenuItem[]): MenuNode[] {
    const nodes: MenuNode[] = [];
    let separator: MenuSeparator | undefined;
    for (const item of entries) {
      let node: MenuNode;
      switch (item.kind) {
        case 'separator':
          separator ??= item;
          continue;
        case 'group': {
          const children = level(group(item.items));
          if (children.length === 0) {
            continue;
          }

          node = { kind: 'group', id: item.id, label: item.label, children };
          break;
        }

        case 'radio':
          if (item.options.length === 0) {
            continue;
          }

          node = {
            kind: 'group',
            id: item.id,
            label: item.label,
            children: level(
              item.options.map((option) =>
                row(option, 'menuitemradio', item.value === option.id, () => {
                  item.onChange(option.id);
                }),
              ),
            ),
          };
          break;
        case 'checkbox':
          node = row(item, 'menuitemcheckbox', item.checked, () => {
            item.onChange(item.checked !== true);
          });
          break;
        case 'action':
          node = row(item, 'menuitem', undefined, item.onSelect);
          break;
        case 'submenu':
          node = row(item, 'menuitem', undefined, item.items);
          break;
      }

      if (separator !== undefined && nodes.length > 0) {
        nodes.push(separator);
      }

      separator = undefined;
      nodes.push(node);
    }

    return nodes;
  }

  const nodes = level(group(items));
  return { nodes, rows, mark, icon: rows.some((row) => row.glyph), arrow, metadataIcon, hinted };
}
