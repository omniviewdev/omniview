import type { DataTableRowButton, MenuItem, MenuSource } from '@omniviewdev/kit';
import { ROW_BUTTON_LIMIT } from './pageButtons';
import { unplaced } from './unplaced';

// The buttons a person added to the rows of a list. A button is an item of the row's own menu, drawn on every row: a press asks that menu for it, so what runs, what is asked first and why something cannot run are the menu's.

/** A button a person can add: `id` is what their choice keeps, `item` the item of the row's menu that a press runs (`page:<id>` for one of the page's own, whatever place the menu gives it). */
export type OfferedRowButton = Omit<DataTableRowButton, 'disabled'> & {
  readonly item: string;
  /** The item the menu shows in its place while what the item is made from is still read. */
  readonly waits?: string | undefined;
  /** Whose it is, where it is not the list's own: what it is chosen under. */
  readonly group?: string | undefined;
  /** Whether the list can have this item, asked when a person opens the list of what can be added; absent: it can. One already added is drawn whatever this says. */
  readonly listed?: (() => boolean) | undefined;
};

/** The offered buttons the person chose, in their order. A choice that is not offered now is kept in the layout and not drawn. */
export function chosenButtons(offered: readonly OfferedRowButton[], chosen: readonly string[] | undefined): readonly OfferedRowButton[] {
  return (chosen ?? []).flatMap((id) => offered.find((button) => button.id === id) ?? []).slice(0, ROW_BUTTON_LIMIT);
}

type Menu = readonly MenuItem[] | MenuSource;

const NOT_OFFERED = 'Not available for this row.';

function itemIn(items: readonly MenuItem[], id: string): MenuItem | undefined {
  for (const item of items) {
    const found = unplaced(item.id) === id ? item : item.kind === 'group' ? itemIn(item.items, id) : undefined;
    if (found !== undefined) {
      return found;
    }
  }

  return undefined;
}

/**
 * Runs the button's item of a row's menu where it can run now, and answers whether it did. A menu that follows its subject is followed while it is asked, as when it is open, so that what it learns on opening (whether the person may) is
 * heard: an item that waits for that does not run.
 */
export function runRowButton(menu: Menu, button: OfferedRowButton): boolean {
  let items = 'subscribe' in menu ? menu.items : menu;
  const stop = 'subscribe' in menu ? menu.subscribe((next) => {
    items = next ?? [];
  }) : undefined;
  const item = itemIn(items, button.item);
  const runs = item?.kind === 'action' && (item.disabled === undefined || item.disabled === false);
  stop?.(runs ? item.id : undefined);
  if (runs) {
    item.onSelect();
  }

  return runs;
}

/** The part of a row's menu that is one button's: the item, its choices where it has some, or one line that says the row does not offer it. */
export function rowButtonMenu(menu: Menu, button: OfferedRowButton): Menu {
  // Why it cannot is written over it: a press opened this menu to say so, and a tip would need pointing at. The group stays when the reason goes, so that the item under the pointer is the same element.
  const said = (item: MenuItem): readonly MenuItem[] => [{ kind: 'group', id: 'why', label: 'disabled' in item && typeof item.disabled === 'string' ? item.disabled : undefined, items: [item] }];
  const only = (items: readonly MenuItem[]): readonly MenuItem[] => {
    const item = itemIn(items, button.item) ?? (button.waits === undefined ? undefined : itemIn(items, button.waits));
    if (item === undefined) {
      return said({ kind: 'action', id: button.item, label: button.label, disabled: NOT_OFFERED, onSelect: () => undefined });
    }

    return item.kind === 'submenu' ? item.items : said(item);
  };

  if (!('subscribe' in menu)) {
    return only(menu);
  }

  return { items: only(menu.items), subscribe: (update, upward) => menu.subscribe((next) => {
    update(next && only(next));
  }, upward) };
}

/** Why each of the buttons cannot run on a row, as the row's menu says it now; one that can, or whose item is still being read, is not named. */
export function offButtons(items: readonly MenuItem[], buttons: readonly OfferedRowButton[]): Readonly<Record<string, string>> {
  const why: Record<string, string> = {};
  for (const button of buttons) {
    const item = itemIn(items, button.item);
    if (item === undefined) {
      if (button.waits === undefined || itemIn(items, button.waits) === undefined) {
        why[button.id] = NOT_OFFERED;
      }
    } else if (item.kind === 'action' && typeof item.disabled === 'string') {
      why[button.id] = item.disabled;
    }
  }

  return why;
}
