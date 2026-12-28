import { describe, expect, it, vi } from 'vitest';
import type { ArrangedItem } from '../../../page/columnLayout';
import { arrangeViews } from './sidebarViews';

const views = ['main', 'orders', 'notes', 'maps'].map((id) => ({ id, title: id }));

function setup(items: readonly ArrangedItem[], most = 16) {
  const write = vi.fn<(items: readonly ArrangedItem[]) => void>();
  return { write, ...arrangeViews(views, items, most, write) };
}

describe('the trees of a sidebar as a person arranged them', () => {
  it("are the plugin's, in its order, until the person chose", () => {
    const { shown, list } = setup([]);
    expect(shown).toEqual(['main', 'orders', 'notes', 'maps']);
    expect(list).toMatchObject({
      layout: undefined,
      items: [{ id: 'main', required: true }, { id: 'orders' }, { id: 'notes' }, { id: 'maps' }],
    });
  });

  it("have the person's order, with one the person has not seen after the one the plugin has before it, and the main one is never hidden", () => {
    const { shown } = setup([
      { id: 'maps' },
      { id: 'main', hidden: true },
      { id: 'orders', hidden: true },
    ]);
    expect(shown).toEqual(['maps', 'main', 'notes']);
  });

  it('keep an id that is not there now, hidden and in its place, through a move and a choice', () => {
    const { list, write } = setup([
      { id: 'main' },
      { id: 'gone', hidden: true },
      { id: 'orders' },
      { id: 'notes' },
      { id: 'maps' },
    ]);
    list.onMove?.('maps', 'main');
    expect(write).toHaveBeenLastCalledWith([
      { id: 'maps' },
      { id: 'gone', hidden: true },
      { id: 'main' },
      { id: 'orders' },
      { id: 'notes' },
    ]);
    list.onChange?.({ order: ['main', 'orders', 'notes', 'maps'], hidden: ['notes'] });
    expect(write).toHaveBeenLastCalledWith([
      { id: 'main' },
      { id: 'gone', hidden: true },
      { id: 'orders' },
      { id: 'notes', hidden: true },
      { id: 'maps' },
    ]);
    expect(list.layout?.order).toEqual(['main', 'orders', 'notes', 'maps']);
  });

  it('a move to the end stands after the last that is shown', () => {
    const { list, write } = setup([
      { id: 'main' },
      { id: 'orders' },
      { id: 'notes' },
      { id: 'maps', hidden: true },
    ]);
    list.onMove?.('orders', undefined);
    expect(write).toHaveBeenLastCalledWith([
      { id: 'main' },
      { id: 'notes' },
      { id: 'orders' },
      { id: 'maps', hidden: true },
    ]);
  });

  it('are the first so many that the person did not hide, and the list says how to show another', () => {
    expect(setup([], 2)).toMatchObject({
      shown: ['main', 'orders', 'notes'],
      list: { note: 'The sidebar shows 2 views under its main one. Hide one to show another.' },
    });
    expect(setup([{ id: 'main' }, { id: 'orders', hidden: true }], 2)).toMatchObject({
      shown: ['main', 'notes', 'maps'],
      list: { note: undefined },
    });
  });

  it('keep as many ids as the document takes: the first of those that nothing has now are forgotten', () => {
    const { list, write } = setup([
      ...Array.from({ length: 512 }, (_, at) => ({ id: `gone ${String(at)}` })),
      { id: 'main' },
    ]);
    list.onMove?.('maps', 'main');
    const kept = write.mock.lastCall?.[0] ?? [];
    expect(kept).toHaveLength(512);
    expect(kept[0]).toEqual({ id: 'gone 4' });
    expect(
      kept
        .slice(-4)
        .map(({ id }) => id)
        .sort(),
    ).toEqual(['main', 'maps', 'notes', 'orders']);
  });

  it('cannot be changed where nothing keeps the choice', () => {
    expect(arrangeViews(views, [], 16, undefined).list).toMatchObject({
      onChange: undefined,
      onMove: undefined,
    });
  });
});

it('puts one that is to stand last at the very end of the person’s order, and leaves one the person placed where it is', () => {
  const views = [
    { id: 'main', title: 'Main' },
    { id: 'releases', title: 'Releases' },
    { id: 'late', title: 'Late' },
  ];
  expect(
    arrangeViews(views, [{ id: 'releases' }, { id: 'main' }], 16, undefined, new Set(['late']))
      .shown,
  ).toEqual(['releases', 'main', 'late']);
  expect(
    arrangeViews(
      views,
      [{ id: 'late' }, { id: 'releases' }, { id: 'main' }],
      16,
      undefined,
      new Set(['late']),
    ).shown,
  ).toEqual(['late', 'releases', 'main']);
});
