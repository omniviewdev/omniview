import type { MenuAction, MenuCheckbox, MenuGroup, MenuItem } from '@omniviewdev/kit';
import { describe, expect, it, vi } from 'vitest';
import type { ShellRailEntry } from './registration';
import { entryItems, menuRevision, overflowItems } from './railMenus';

const entry = (id: string, hidden?: boolean): ShellRailEntry => ({
  id,
  label: `Entry ${id}`,
  icon: 'box',
  ...(hidden === undefined ? {} : { hidden }),
});
const list = [entry('a'), entry('b', true), entry('c'), entry('d')];
const group = (items: readonly MenuItem[], id: string) =>
  items.find((item): item is MenuGroup => item.kind === 'group' && item.id === id);
const action = (items: readonly MenuItem[], id: string) =>
  items.find((item): item is MenuAction => item.kind === 'action' && item.id === id);

describe('overflowItems', () => {
  it('lists the entries that are not on the rail to choose from, then a checkbox for every entry that says whether it is on it', () => {
    const select = vi.fn();
    const hide = vi.fn();
    const items = overflowItems(list, [list[1], list[3]], { select, hide });
    expect(items.map((item) => item.kind)).toEqual(['group', 'separator', 'group']);
    const more = group(items, 'more');
    expect(more?.items.map((item) => (item.kind === 'action' ? item.label : item.kind))).toEqual([
      'Entry b',
      'Entry d',
    ]);
    (more?.items[1] as MenuAction).onSelect();
    expect(select).toHaveBeenCalledWith('d');

    const show = group(items, 'show');
    expect(show?.label).toBe('Show on rail');
    const boxes = show?.items as MenuCheckbox[];
    expect(boxes.map((box) => [box.label, box.checked])).toEqual([
      ['Entry a', true],
      ['Entry b', false],
      ['Entry c', true],
      ['Entry d', true],
    ]);
    // Un-checking an entry takes it off the rail; checking one puts it back.
    boxes[0]?.onChange(false);
    expect(hide).toHaveBeenLastCalledWith('a', true);
    boxes[1]?.onChange(true);
    expect(hide).toHaveBeenLastCalledWith('b', false);
  });

  it('says the brand of each entry in both lists, so that the menu draws the mark the rail draws', () => {
    const branded = [{ ...entry('a'), brand: 'postgresql' }, entry('b', true)];
    const items = overflowItems(branded, [branded[1], branded[0]], {
      select: vi.fn(),
      hide: vi.fn(),
    });
    expect(((group(items, 'more')?.items ?? []) as MenuAction[]).map((item) => item.brand)).toEqual(
      [undefined, 'postgresql'],
    );
    expect(
      ((group(items, 'show')?.items ?? []) as MenuCheckbox[]).map((item) => item.brand),
    ).toEqual(['postgresql', undefined]);
  });

  it('has only the checkboxes when every entry fits, and only the choices where the rail cannot be arranged', () => {
    const select = vi.fn();
    expect(overflowItems(list, [], { select, hide: vi.fn() }).map((item) => item.kind)).toEqual([
      'group',
    ]);
    expect(overflowItems(list, [list[3]], { select }).map((item) => item.kind)).toEqual(['group']);
    expect(group(overflowItems(list, [list[3]], { select }), 'more')).toBeDefined();
    expect(overflowItems([], [], { select, hide: vi.fn() })).toEqual([]);
  });
});

describe('entryItems', () => {
  it('moves an entry one place among those on the rail, past the ones that were taken off it', () => {
    const move = vi.fn();
    const items = entryItems(list, 'c', { select: vi.fn(), move, hide: vi.fn() });
    expect(items.map((item) => item.kind)).toEqual(['action', 'action', 'separator', 'action']);
    // On the rail: a, c, d. c moves before a (up) and before the end (down).
    action(items, 'up')?.onSelect();
    expect(move).toHaveBeenLastCalledWith('c', 'a');
    action(items, 'down')?.onSelect();
    expect(move).toHaveBeenLastCalledWith('c', undefined);
  });

  it('says that an entry at an end has no place to move to, and moves nothing', () => {
    const move = vi.fn();
    const first = entryItems(list, 'a', { select: vi.fn(), move });
    expect(action(first, 'up')?.disabled).toBe('Already first on the rail.');
    expect(action(first, 'down')?.disabled).toBeUndefined();
    action(first, 'up')?.onSelect();
    expect(move).not.toHaveBeenCalled();
    const last = entryItems(list, 'd', { select: vi.fn(), move });
    expect(action(last, 'down')?.disabled).toBe('Already last on the rail.');
  });

  it('takes the entry off the rail', () => {
    const hide = vi.fn();
    const items = entryItems(list, 'a', { select: vi.fn(), hide });
    expect(items.map((item) => item.kind)).toEqual(['action']);
    action(items, 'hide')?.onSelect();
    expect(hide).toHaveBeenCalledWith('a', true);
  });

  it('has no items where the rail cannot be arranged', () => {
    expect(entryItems(list, 'a', { select: vi.fn() })).toEqual([]);
  });
});

describe('menuRevision', () => {
  const [a, b, c, d] = [entry('a'), entry('b', true), entry('c'), entry('d')] as const;
  const first = menuRevision([a, b, c, d], [b]);

  it('is the same for the same entries drawn again, and for what the menus do not show', () => {
    expect(
      menuRevision(
        [a, b, c, d].map((one) => ({ ...one })),
        [{ ...b }],
      ),
    ).toBe(first);
    expect(
      menuRevision(
        [a, b, c, d].map((one) => ({
          ...one,
          status: 'error' as const,
          problem: 'It did not load.',
        })),
        [b],
      ),
    ).toBe(first);
  });

  it('changes with the order, a name, a glyph, a brand, whether an entry is on the rail, and which entries the overflow menu lists', () => {
    expect(menuRevision([c, a, b, d], [b])).not.toBe(first);
    expect(menuRevision([{ ...a, label: 'Another' }, b, c, d], [b])).not.toBe(first);
    expect(menuRevision([{ ...a, icon: 'layers' }, b, c, d], [b])).not.toBe(first);
    expect(menuRevision([{ ...a, brand: 'postgresql' }, b, c, d], [b])).not.toBe(first);
    expect(menuRevision([a, { ...b, hidden: false }, c, d], [b])).not.toBe(first);
    expect(menuRevision([a, b, c, d], [b, d])).not.toBe(first);
  });

  it('does not take two lists for one when a name ends where another begins', () => {
    expect(menuRevision([{ id: 'a', label: 'b', icon: 'box' }], [])).not.toBe(
      menuRevision([{ id: 'ab', label: '', icon: 'box' }], []),
    );
  });
});
