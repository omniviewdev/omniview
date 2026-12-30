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

it('draws the glyphs of a group when all its items have one, and none when one has not', () => {
  expect(
    drawn([
      action('open'),
      action('copy', { icon: 'copy' }),
      { kind: 'separator', id: 'line' },
      action('edit', { icon: 'pencil' }),
      action('delete', { icon: 'trash' }),
      {
        kind: 'group',
        id: 'more',
        label: 'More',
        items: [action('one', { icon: 'copy' }), action('two')],
      },
    ]),
  ).toEqual([
    ['open', false],
    ['copy', false],
    ['edit', true],
    ['delete', true],
    ['one', false],
    ['two', false],
  ]);
});

it('keeps the look of a thing beside an item that stands for none, and no room where nothing is drawn', () => {
  expect(drawn([action('none'), action('mine', { brand: 'github' })])).toEqual([
    ['none', false],
    ['mine', true],
  ]);
  expect(buildMenu([action('open'), action('copy', { icon: 'copy' })]).icon).toBe(false);
});
