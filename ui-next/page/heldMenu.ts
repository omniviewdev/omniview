import { withheldMenuItems, type MenuItem, type MenuSource } from '@omniviewdev/kit';

// A row's menu while the rows of its list may be out of date: every item stays where it was, and what acts is unavailable for the list's mark. What only shows or copies stays usable.

/** Marks an item that only shows or copies. A symbol survives the copies a menu makes of its items, and no page can set it. */
const ONLY_SHOWS = Symbol('only shows');
const MARK = { [ONLY_SHOWS]: true };

export const onlyShows = (item: MenuItem): MenuItem => Object.assign({}, item, MARK);

const withheld = (items: readonly MenuItem[], reason: string): readonly MenuItem[] =>
  items.flatMap((item) => {
    if (ONLY_SHOWS in item) {
      return item;
    }

    return item.kind === 'group'
      ? { ...item, items: withheld(item.items, reason) }
      : withheldMenuItems([item], reason);
  });

/** Why nothing may be done to the rows now, as an open menu follows it. */
export type Held = {
  readonly now: () => string | undefined;
  readonly publish: (reason: string | undefined) => void;
  readonly subscribe: (changed: () => void) => () => void;
};

export function createHeld(): Held {
  let held: string | undefined;
  const listeners = new Set<() => void>();
  return {
    now: () => held,
    publish(reason) {
      if (reason !== held) {
        held = reason;
        for (const changed of listeners) {
          changed();
        }
      }
    },
    subscribe(changed) {
      listeners.add(changed);
      return () => {
        listeners.delete(changed);
      };
    },
  };
}

type Menu = readonly MenuItem[] | MenuSource;

const itemsIn = (menu: Menu) => ('subscribe' in menu ? menu.items : menu);

/**
 * What others add to a row's menu, which is not taken from an open one while its rows may be out of date: a connection that is lost ends what was placed in it, and the menu would go with it.
 */
export function lasting(menu: MenuSource, held: Held): MenuSource {
  return {
    items: menu.items,
    subscribe: (update, upward) =>
      menu.subscribe((next) => {
        if (next !== null || held.now() === undefined) {
          update(next);
        }
      }, upward),
  };
}

/**
 * `menu` as it stands under `held`, for a new menu and for an open one. When the rows are current again, the open menu is made anew by `again`: what was made of rows that nothing may be done to does not act. Nothing from `again` ends it.
 */
export function heldMenu(menu: Menu, held: Held, again: () => Menu | null | undefined): MenuSource {
  const under = (items: readonly MenuItem[]) => {
    const reason = held.now();
    return reason === undefined ? items : withheld(items, reason);
  };

  return {
    items: under(itemsIn(menu)),
    subscribe(update, upward) {
      let shown = itemsIn(menu);
      let was = held.now();
      let ended = false;
      const follow = (of: Menu) =>
        'subscribe' in of
          ? of.subscribe((next) => {
              if (next === null) {
                ended = true;
                update(null);
              } else {
                shown = next;
                update(under(next));
              }
            }, upward)
          : undefined;
      let inner = follow(menu);
      const stop = held.subscribe(() => {
        const before = was;
        was = held.now();
        if (ended) {
          return;
        }

        if (was === undefined && before !== undefined) {
          const next = again();
          if (next === null || next === undefined) {
            update(null);
            return;
          }

          inner?.();
          shown = itemsIn(next);
          inner = follow(next);
        }

        update(under(shown));
      });
      return (selected) => {
        stop();
        inner?.(selected);
      };
    },
  };
}
