import type { MenuItem } from '@omniviewdev/kit';
import type { ChromeBar } from './types';

// The two menus of the status bar, as data (a kit `useMenu` definition is a function of these, called when the menu opens): the menu of an item or of the bar itself (a right click, or the menu key on a focused control), and the menu of the More control.

/**
 * The menu of an item (`key`: its id) or, with no key, of the bar itself: Hide, for an item, and Customize layout. Hide is unavailable, with its reason, while the person's choices cannot be kept. It does not turn the item off anywhere else: that is
 * the Extensions page's switch.
 */
export function barMenu(
  bar: ChromeBar,
  key: string | undefined,
  customize: () => void,
): readonly MenuItem[] {
  const items: MenuItem[] = [];
  if (key !== undefined && bar.entry(key) !== undefined) {
    items.push({
      kind: 'action',
      id: 'hide',
      label: 'Hide',
      icon: 'eye-off',
      disabled: bar.arrangement.getSnapshot().unwritable,
      onSelect: () => {
        bar.hide(key);
      },
    });
  }

  items.push({
    kind: 'action',
    id: 'customize',
    label: 'Customize layout',
    icon: 'sliders-horizontal',
    onSelect: customize,
  });
  return items;
}

/**
 * The menu of More: the items that left the bar, in the order the bar draws them, each with its glyph and its text. Choosing one does what pressing it in the bar does: an item that acts acts, one that draws information opens it beside More, and one that only
 * shows a value does nothing. `open` is told which item to open.
 */
export function moreMenu(
  bar: ChromeBar,
  ids: readonly string[],
  open: (id: string) => void,
): readonly MenuItem[] {
  const rows: MenuItem[] = [];
  for (const id of ids) {
    const entry = bar.entry(id);
    if (entry !== undefined) {
      const text = entry.face?.text;
      rows.push({
        kind: 'action',
        id: `more:${id}`,
        label: text === undefined || text === '' ? entry.label : text,
        icon: entry.face?.icon,
        metadata: text === undefined || text === '' ? undefined : entry.label,
        onSelect: () => {
          if (entry.press === 'press') {
            bar.activate(id);
          } else if (entry.press === 'popover') {
            open(id);
          }
        },
      });
    }
  }

  return [{ kind: 'group', id: 'more', items: rows }];
}
