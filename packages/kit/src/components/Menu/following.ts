import type { MenuItem, MenuSource } from './items';

// An open menu of one object, kept while the object gets newer versions: its items say what the newest one allows, and act on it.

const same = (id: string) => id;

function entryWith(items: readonly MenuItem[], is: (id: string) => boolean): MenuItem | undefined {
  for (const item of items) {
    const found = is(item.id) ? item : item.kind === 'submenu' || item.kind === 'group' ? entryWith(item.items, is) : undefined;
    if (found !== undefined) {
      return found;
    }
  }

  return undefined;
}

/** The entry of a menu with this id, wherever it stands; else the one that `alike` reads as the same. */
const entryOf = (items: readonly MenuItem[], id: string, alike: (id: string) => string) => entryWith(items, (other) => other === id) ?? entryWith(items, (other) => alike(other) === alike(id));

/** `items` with each one that `newer` has as it has it now (under the id the menu knows it by); the same array while none differs. */
function stated(items: readonly MenuItem[], newer: readonly MenuItem[], alike: (id: string) => string): readonly MenuItem[] {
  let changed = false;
  const next = items.map((item): MenuItem => {
    const found = item.kind === 'separator' ? undefined : entryOf(newer, item.id, alike);
    if (found !== undefined) {
      // What an entry says, without what it does: functions are not written.
      const now = { ...found, id: item.id };
      if (JSON.stringify(now) === JSON.stringify(item)) {
        return item;
      }

      changed = true;
      return now;
    }

    if (item.kind === 'group' || item.kind === 'submenu') {
      const inner = stated(item.items, newer, alike);
      changed ||= inner !== item.items;
      return inner === item.items ? item : { ...item, items: inner };
    }

    return item;
  });
  return changed ? next : items;
}

/**
 * The items of an open menu, which act on their object as it is when one is chosen: `changed` answers the items then, or nothing while the object is the one these were made of. Where the newer items do not offer the chosen one, or offer it
 * as unavailable, nothing is done and `refused` is told. `alike` gives the part of an id that stays when an item moves.
 */
export function latestItems(items: readonly MenuItem[], changed: () => readonly MenuItem[] | undefined, refused: () => void, alike: (id: string) => string = same): readonly MenuItem[] {
  const newest = <T extends MenuItem>(made: T): T | undefined => {
    const now = changed();
    const found = now === undefined ? made : entryOf(now, made.id, alike) as T | undefined;
    if (found === undefined || ('disabled' in found && found.disabled !== undefined && found.disabled !== false)) {
      refused();
      return undefined;
    }

    return found;
  };

  return items.map((item) => {
    switch (item.kind) {
      case 'submenu':
      case 'group':
        return { ...item, items: latestItems(item.items, changed, refused, alike) };
      case 'action':
        return { ...item, onSelect: () => newest(item)?.onSelect() };
      case 'checkbox':
        return { ...item, onChange: (checked: boolean) => newest(item)?.onChange(checked) };
      case 'radio':
        return { ...item, onChange: (value: string) => newest(item)?.onChange(value) };
      case 'separator':
        return item;
    }
  });
}

/** What an open followed menu is told: the items as its object has them now, or that it ends. */
export type MenuFollow = {
  /** Those shown take their newer form in place; one that the newer items lack stays, and `latestItems` refuses it. */
  readonly restate: (newer: readonly MenuItem[]) => void;
  readonly dismiss: () => void;
};

/**
 * A menu that stays open while its object gets newer versions. `menu` is what it opens with, `opened` is called when it is shown, tells it what follows, and answers what stops that. What a source in `menu` publishes is drawn as it comes,
 * with what was restated kept.
 */
export function followedMenu(menu: readonly MenuItem[] | MenuSource, opened: (follow: MenuFollow) => (() => void), alike: (id: string) => string = same): MenuSource {
  const items = 'subscribe' in menu ? menu.items : menu;
  return {
    items,
    subscribe(update, upward) {
      let shown = items;
      let drawn = shown;
      let newer: readonly MenuItem[] | undefined;
      const publish = () => {
        const next = newer === undefined ? shown : stated(shown, newer, alike);
        if (next !== drawn) {
          drawn = next;
          update(next);
        }
      };

      const stop = opened({
        restate(now) {
          newer = now;
          publish();
        },
        dismiss() {
          update(null);
        },
      });
      const unsubscribe = 'subscribe' in menu ? menu.subscribe((next) => {
        if (next === null) {
          update(null);
        } else {
          shown = next;
          publish();
        }
      }, upward) : undefined;
      return (selected) => {
        stop();
        unsubscribe?.(selected);
      };
    },
  };
}
