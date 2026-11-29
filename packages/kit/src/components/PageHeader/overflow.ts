import type { MenuAction, MenuItem, MenuSource } from '../Menu';

/**
 * One entry of the header's overflow menu, as a caller gives it (and as a secondary command that did not fit becomes). It reuses the
 * kit Menu's action fields: the 16 px `icon`, and a `disabled` that is a boolean or the reason the entry cannot be used (shown as its tip).
 */
export type OverflowEntry = Pick<MenuAction, 'id' | 'label' | 'icon' | 'disabled' | 'destructive' | 'onSelect'> & {
  /** A separator before the entry, to set a group apart. */
  readonly separatorBefore?: boolean | undefined;
};

/** Whether an entry cannot be used: the Menu reads `true` and any reason the same way. */
export const isDisabled = (entry: Pick<OverflowEntry, 'disabled'>): boolean => entry.disabled === true || typeof entry.disabled === 'string';

/**
 * The items of the overflow menu (design 14 PX1, shell-page-kit.js `menuItems`): no entry that is also a visible command; the
 * destructive ones last, behind one separator; no separator at the start of the menu and none twice in a row.
 */
export function overflowItems(entries: readonly OverflowEntry[], visible: ReadonlySet<string>, select: (id: string) => void): MenuItem[] {
  const kept = entries.filter((entry) => !visible.has(entry.id));
  const plain = kept.filter((entry) => entry.destructive !== true);
  const destructive = kept.filter((entry) => entry.destructive === true);

  const items: MenuItem[] = [];
  for (const [index, entry] of [...plain, ...destructive].entries()) {
    if (index > 0 && (entry.separatorBefore === true || index === plain.length)) {
      items.push({ kind: 'separator', id: `separator:${entry.id}` });
    }

    items.push({
      kind: 'action',
      id: `action:${entry.id}`,
      label: entry.label,
      onSelect: () => {
        select(entry.id);
      },
      icon: entry.icon,
      disabled: entry.disabled ?? false,
      destructive: entry.destructive === true,
    });
  }

  return items;
}

/**
 * The overflow menu and what a caller adds to it: the added items come after every item of the header, the destructive ones too, behind one separator, so that they can neither reorder nor remove the header's own. A source keeps an open menu
 * current: what it publishes replaces the added items and the header's own stay.
 */
export function withAdded(own: readonly MenuItem[], added: readonly MenuItem[] | MenuSource): readonly MenuItem[] | MenuSource {
  const merge = (items: readonly MenuItem[]): readonly MenuItem[] => [...own, { kind: 'separator', id: 'added:separator' }, ...items];

  if ('subscribe' in added) {
    return {
      items: merge(added.items),
      subscribe: (update) => added.subscribe((items) => {
        update(items && merge(items));
      }),
    };
  }

  return merge(added);
}
