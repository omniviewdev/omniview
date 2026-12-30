import { sortableStep, type MenuItem } from '@omniviewdev/kit';
import type { ShellRailEntry } from './registration';

// The two menus of the rail, as data (a kit `useMenu` definition is a function of these, called when the menu opens): the overflow menu that its last button opens, and the menu an entry opens with a right
// click or the Menu key. Every item says what the person did and nothing more: the host keeps the order and the visibility, and registers the rail again.

/** What the person can do from a menu: choose an entry, and, where the host lets them arrange the rail, move an entry and take it off the rail or put it back. */
export type RailMenuActions = {
  readonly select: (id: string) => void;
  readonly move?: ((id: string, before: string | undefined) => void) | undefined;
  readonly hide?: ((id: string, hidden: boolean) => void) | undefined;
};

/**
 * What the two menus are made from, as one value: an open menu is a snapshot of the entries it was opened on (the kit's `useMenu` takes this as its `revision` and dismisses the menu when it changes). It holds what the menus show, the
 * name and glyph of each entry and whether it is on the rail, in the order of the rail, which is what Move up and Move down act on, and which entries the overflow menu lists. What the rail draws and the menus do not (a badge, a tip) is not in it.
 */
export function menuRevision(
  entries: readonly ShellRailEntry[],
  more: readonly ShellRailEntry[],
): string {
  const each = ({ id, label, icon, brand, hidden }: ShellRailEntry) =>
    `${id}\u0000${label}\u0000${icon}\u0000${brand ?? ''}\u0000${hidden === true ? '1' : '0'}`;
  return `${entries.map(each).join('\u0001')}\u0002${more.map(({ id }) => id).join('\u0001')}`;
}

/**
 * The overflow menu: the entries that are not on the rail (`more`, in the order of the rail) to choose from, and, when the rail can be arranged, a checkbox for each entry of the rail that says whether it is on it
 * (checked: on the rail, unless there is no room for it). An entry that does not fit the column is checked and in the first list: it is the window's size that keeps it off the rail, not the person.
 */
export function overflowItems(
  entries: readonly ShellRailEntry[],
  more: readonly ShellRailEntry[],
  actions: RailMenuActions,
): readonly MenuItem[] {
  const items: MenuItem[] = [];
  if (more.length > 0) {
    items.push({
      kind: 'group',
      id: 'more',
      items: more.map((entry) => ({
        kind: 'action',
        id: `open:${entry.id}`,
        label: entry.label,
        icon: entry.icon,
        brand: entry.brand,
        onSelect: () => {
          actions.select(entry.id);
        },
      })),
    });
  }

  const { hide } = actions;
  if (hide !== undefined && entries.length > 0) {
    if (items.length > 0) {
      items.push({ kind: 'separator', id: 'rule' });
    }

    items.push({
      kind: 'group',
      id: 'show',
      label: 'Show on rail',
      items: entries.map((entry) => ({
        kind: 'checkbox',
        id: `show:${entry.id}`,
        label: entry.label,
        icon: entry.icon,
        brand: entry.brand,
        checked: entry.hidden !== true,
        onChange: (checked) => {
          hide(entry.id, !checked);
        },
      })),
    });
  }

  return items;
}

/**
 * The menu of one entry that is on the rail: move it one place up or down among the entries on the rail (the keyboard's way to what the pointer does by dragging), and take it off the rail. An entry at an end
 * has no place to move to, and says so.
 */
export function entryItems(
  entries: readonly ShellRailEntry[],
  id: string,
  actions: RailMenuActions,
): readonly MenuItem[] {
  const items: MenuItem[] = [];
  const { move, hide } = actions;
  if (move !== undefined) {
    const drawn = entries.filter((entry) => entry.hidden !== true).map((entry) => entry.id);
    const up = sortableStep(drawn, id, -1);
    const down = sortableStep(drawn, id, 1);
    items.push(
      {
        kind: 'action',
        id: 'up',
        label: 'Move up',
        icon: 'arrow-up',
        disabled: up === undefined ? 'Already first on the rail.' : undefined,
        onSelect: () => {
          if (up !== undefined) {
            move(id, up.before);
          }
        },
      },
      {
        kind: 'action',
        id: 'down',
        label: 'Move down',
        icon: 'arrow-down',
        disabled: down === undefined ? 'Already last on the rail.' : undefined,
        onSelect: () => {
          if (down !== undefined) {
            move(id, down.before);
          }
        },
      },
    );
  }

  if (hide !== undefined) {
    if (items.length > 0) {
      items.push({ kind: 'separator', id: 'rule' });
    }

    items.push({
      kind: 'action',
      id: 'hide',
      label: 'Hide from rail',
      icon: 'eye-off',
      onSelect: () => {
        hide(id, true);
      },
    });
  }

  return items;
}
