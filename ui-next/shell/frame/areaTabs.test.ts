import { describe, expect, it } from 'vitest';
import type { TabId } from '../core/tabs';
import { boot, dest } from '../core/tabs/testing';
import { areaTabs } from './areaTabs';

const services = (cluster: string, name: string) =>
  dest('stack', 'service', { connection: cluster, name });

function world() {
  const h = boot({ home: false });
  const ids: Record<string, TabId> = {};
  for (const [cluster, name] of [
    ['a', 'a1'],
    ['b', 'b1'],
    ['a', 'a2'],
    ['b', 'b2'],
    ['a', 'a3'],
  ]) {
    ids[name] = h.open(services(cluster, name), { how: 'new' });
  }

  // They stand mixed, as a person may have put them.
  h.store.reorder(ids.b1, 1);
  h.store.reorder(ids.b2, 3);
  const of = (id: TabId) => h.store.areaOf(id) ?? '';
  const names = (order: readonly TabId[]) =>
    order.map((id) => Object.keys(ids).find((name) => ids[name] === id));
  const row = areaTabs(h.store, of, () => of(h.store.getSnapshot().active ?? ''));
  return { h, ids, row, drawn: () => names(row.getSnapshot().order), all: () => names(h.ids()) };
}

describe('the tabs of the place on screen', () => {
  it('are those of its area, and the same answer while nothing changes', () => {
    const { ids, row, drawn, h } = world();
    expect(drawn()).toEqual(['a1', 'a2', 'a3']);
    expect(row.getSnapshot()).toBe(row.getSnapshot());
    h.store.activate(ids.b1);
    expect(drawn()).toEqual(['b1', 'b2']);
  });

  it('are what a number and the next and previous tab count', () => {
    const { ids, row, h } = world();
    row.goto(2);
    expect(h.active()).toBe(ids.a2);
    row.next();
    row.next();
    expect(h.active()).toBe(ids.a1);
    row.previous();
    expect(h.active()).toBe(ids.a3);
    expect(row.goto(4).status).toBe('refused');
  });

  it('move among themselves, and leave the others in their order', () => {
    const { ids, row, drawn, all } = world();
    row.reorder(ids.a3, 0);
    expect(drawn()).toEqual(['a3', 'a1', 'a2']);
    expect(all()).toEqual(['a3', 'a1', 'b1', 'a2', 'b2']);
    row.reorder(ids.a3, 2);
    expect(drawn()).toEqual(['a1', 'a2', 'a3']);
    expect(all()).toEqual(['a1', 'b1', 'a2', 'a3', 'b2']);
  });
});
