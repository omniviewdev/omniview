import { isIconName, type DataTableRowButton, type MenuItem, type MenuSource } from '@omniviewdev/kit';
import { unplaced } from './unplaced';

// The buttons a person added to the rows of a list. A button is an item of the row's own menu, drawn on every row: a press asks that menu for it, so what runs, what is asked first and why something cannot run are the menu's.

/** A button a person can add: `id` is what their choice keeps, `item` the item of the row's menu that a press runs (`page:<id>` for one of the page's own, whatever place the menu gives it). */
export type OfferedRowButton = Omit<DataTableRowButton, 'disabled'> & { readonly item: string };

export const ROW_BUTTON_LIMIT = 4;
const DECLARED_LIMIT = 32;

/** The buttons of the items a page declares (`ListPageDefinition.rowActions`). What is declared is the plugin's: an entry with no id or label is left out. */
export function pageButtons(declared: unknown): readonly OfferedRowButton[] {
  return (Array.isArray(declared) ? declared.slice(0, DECLARED_LIMIT) as readonly unknown[] : []).flatMap((entry) => {
    const { id, label, icon } = (entry ?? {}) as { readonly id?: unknown; readonly label?: unknown; readonly icon?: unknown };
    return typeof id === 'string' && id !== '' && typeof label === 'string' && label !== ''
      ? [{ id: `page:${id}`, item: `page:${id}`, label, ...(typeof icon === 'string' && isIconName(icon) ? { icon } : {}) }] : [];
  });
}

/** The offered buttons the person chose, in their order. A choice that is not offered now is kept in the layout and not drawn. */
export function chosenButtons(offered: readonly OfferedRowButton[], chosen: readonly string[] | undefined): readonly OfferedRowButton[] {
  return (chosen ?? []).flatMap((id) => offered.find((button) => button.id === id) ?? []).slice(0, ROW_BUTTON_LIMIT);
}

type Menu = readonly MenuItem[] | MenuSource;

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
  const only = (items: readonly MenuItem[]): readonly MenuItem[] => {
    const item = itemIn(items, button.item);
    if (item === undefined) {
      return [{ kind: 'action', id: button.item, label: button.label, disabled: 'Not available for this row.', onSelect: () => undefined }];
    }

    return item.kind === 'submenu' ? item.items : [item];
  };

  if (!('subscribe' in menu)) {
    return only(menu);
  }

  return { items: only(menu.items), subscribe: (update, upward) => menu.subscribe((next) => {
    update(next && only(next));
  }, upward) };
}
