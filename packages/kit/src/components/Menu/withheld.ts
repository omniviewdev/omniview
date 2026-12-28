import type { MenuItem } from './items';

const nothing = () => undefined;

/**
 * The items of a row's menu as the page keeps them while its rows may be out of date and nothing may be done to them: every item stays where it was, unavailable for `reason`, and none can run what it was given. A group keeps its shape; a submenu is
 * unavailable with its items.
 */
export function withheldMenuItems(items: readonly MenuItem[], reason: string): readonly MenuItem[] {
  return items.map((item): MenuItem => {
    switch (item.kind) {
      case 'action':
        return { ...item, disabled: reason, onSelect: nothing };
      case 'checkbox':
        return { ...item, disabled: reason, onChange: nothing };
      case 'radio':
        return {
          ...item,
          onChange: nothing,
          options: item.options.map((option) => ({ ...option, disabled: reason })),
        };
      case 'submenu':
        return { ...item, disabled: reason, items: withheldMenuItems(item.items, reason) };
      case 'group':
        return { ...item, items: withheldMenuItems(item.items, reason) };
      case 'separator':
        return item;
    }
  });
}
