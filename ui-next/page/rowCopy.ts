import { rowCells, type MenuItem } from '@omniviewdev/kit';

/** How much of a value an item of the Copy menu shows beside its column; the whole value is what is copied. */
const SHOWN = 40;

/**
 * What a row's menu offers to copy: "Copy", with what each column of the row on screen says (`trigger` is the row's, or a control of it), and, when the row is one of several selected, their names, a line each. Nothing where the row says
 * nothing. `after` is whether items stand before these, which a separator then parts them from.
 */
export function rowCopyItems(trigger: Element, names: readonly string[] | undefined, copy: (text: string) => void, after: boolean): readonly MenuItem[] {
  const values = rowCells(trigger).map(({ header, text }, index): MenuItem => ({
    kind: 'action',
    id: `omniview.copy:${String(index)}`,
    label: header,
    metadata: text.length > SHOWN ? `${text.slice(0, SHOWN - 1)}\u2026` : text,
    onSelect: () => {
      copy(text);
    },
  }));
  const items: MenuItem[] = values.length === 0 ? [] : [{ kind: 'submenu', id: 'omniview.copy', label: 'Copy', icon: 'copy', items: values }];
  if (names !== undefined) {
    items.push({
      kind: 'action',
      id: 'omniview.copy-names',
      label: `Copy ${String(names.length)} names`,
      icon: 'copy',
      onSelect: () => {
        copy(names.join('\n'));
      },
    });
  }

  return after && items.length !== 0 ? [{ kind: 'separator', id: 'omniview.copy-separator' }, ...items] : items;
}
