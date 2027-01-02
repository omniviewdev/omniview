import type { MenuItem } from '@omniviewdev/kit';

/** How the keys of a press say where a link opens, as every link of the app reads them. */
const HELD = { tab: { metaKey: true, ctrlKey: true }, window: { shiftKey: true } } as const;

/** What a row's menu offers for the page its name leads to: a tab behind the one on screen, and a window where the app has them. They stand first, apart from what follows (a menu draws no line after its last item). Nothing for a row whose name is no link. */
export function rowOpenItems(trigger: Element, windows: boolean): readonly MenuItem[] {
  const row = trigger.closest<HTMLTableRowElement>('tr[data-ov-index]');
  // The name is the first cell that says something, where a page draws it with no identity cell. Of a card it is the title.
  const name =
    trigger.closest('[data-ov-part="resource-card"]')?.querySelector('[data-ov-part="title"]') ??
    row?.querySelector('[data-ov-part="identity"]') ??
    Array.from(row?.cells ?? []).find(
      (cell) => !cell.hasAttribute('data-ov-kind') && cell.textContent.trim() !== '',
    );
  const link = name?.querySelector<HTMLAnchorElement>('a[href]');
  if (link === null || link === undefined) {
    return [];
  }

  const item = (id: keyof typeof HELD, label: string): MenuItem => ({
    kind: 'action',
    id: `omniview.open:${id}`,
    label,
    onSelect: () => {
      link.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, ...HELD[id] }));
    },
  });
  return [
    item('tab', 'Open in new tab'),
    ...(windows ? [item('window', 'Open in new window')] : []),
    { kind: 'separator', id: 'omniview.open:end' },
  ];
}
