import { expect, it } from 'vitest';
import { buildMenu, type MenuEntry, type MenuItem } from './items';

const action = (id: string, more: Partial<MenuEntry> = {}): MenuItem => ({
  kind: 'action',
  id,
  label: id,
  onSelect: () => undefined,
  ...more,
});
const drawn = (items: readonly MenuItem[]) =>
  buildMenu(items).rows.map((row) => [row.entry.id, row.glyph]);

it('draws the glyphs of a menu when all its items have one, across its lines and groups, and none when one has not', () => {
  const all = [
    action('copy', { icon: 'copy' }),
    { kind: 'separator', id: 'line' },
    action('edit', { icon: 'pencil' }),
    { kind: 'group', id: 'more', label: 'More', items: [action('delete', { icon: 'trash' })] },
  ] as const;
  expect(drawn(all)).toEqual([
    ['copy', true],
    ['edit', true],
    ['delete', true],
  ]);
  expect(drawn([...all, action('open')])).toEqual([
    ['copy', false],
    ['edit', false],
    ['delete', false],
    ['open', false],
  ]);
});

it('keeps the look of a thing beside an item that stands for none, and no room where nothing is drawn', () => {
  expect(drawn([action('none'), action('mine', { brand: 'github' })])).toEqual([
    ['none', false],
    ['mine', true],
  ]);
  expect(buildMenu([action('open'), action('copy', { icon: 'copy' })]).icon).toBe(false);
});
