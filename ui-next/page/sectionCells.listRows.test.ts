import { ageTip } from '@omniviewdev/kit';
import { describe, expect, it, vi } from 'vitest';

import { keyValueRows, listRows, tableColumns } from './sectionCells';

describe('an id', () => {
  const ids = [`${'x'.repeat(600)}a`, `${'x'.repeat(600)}b`];

  it('is never cut, so two ids never become one', () => {
    expect(listRows(ids.map((id) => ({ id, title: { kind: 'text', text: 't' } }))).map((row) => row.id)).toEqual(ids);
    expect(keyValueRows(ids.map((id) => ({ id, label: 'l', cell: { kind: 'text', text: 't' } }))).map((row) => row.id)).toEqual(ids);
    expect(tableColumns(ids.map((id) => ({ id, header: 'h', cell: () => undefined }))).map((column) => column.id)).toEqual(ids);
  });
});

describe('a list row with a state and a time', () => {
  const state = { kind: 'status', label: 'Ready', role: 'healthy' };
  const at = { kind: 'age', at: Date.parse('2026-12-25T01:00:00Z') };
  const title = { kind: 'text', text: 'True' };

  it('has a card for its exact time where it has nothing else to say', () => {
    expect(listRows([{ id: 'a', lead: state, title, meta: at }])[0]).toHaveProperty('panel');
  });

  it('has none without a time, or without a state', () => {
    for (const row of listRows([{ id: 'a', lead: state, title }, { id: 'b', title, meta: at }])) {
      expect(row).not.toHaveProperty('panel');
    }
  });
});

describe('the title of a list row that is only words', () => {
  const titleOf = (title: Record<string, unknown>): unknown => listRows([{ id: 'a', title }])[0]?.title;

  // A cell of its own says its words in a tip wherever the pointer rests on it, over the row below. The row's title line clips the words and says them only where they are cut.
  it('is given to the row as its words, which the row says in a tip only where they are cut', () => {
    expect(titleOf({ kind: 'text', text: 'A long name' })).toBe('A long name');
  });

  it('stays a cell where it says something of its own: a tip, or the code face', () => {
    for (const title of [{ kind: 'text', text: 'v1', tip: 'v1.2.3-build' }, { kind: 'text', text: 'a/b', mono: true }, { kind: 'ref', text: 'api' }]) {
      expect(typeof titleOf(title)).toBe('object');
    }
  });
});

describe('a list row of a kind of thing', () => {
  const title = { kind: 'text', text: 'Instances' };

  it('has its tile before the title, and a state takes its place', () => {
    const [tiled, stated, odd, later] = listRows([
      { id: 'a', title, tile: { icon: 'server', tone: 'orange' } },
      { id: 'b', title, tile: { icon: 'server' }, lead: { kind: 'status', label: 'Ready', role: 'healthy' } },
      { id: 'c', title, tile: { tone: 'orange' } },
      { id: 'd', title, tile: { icon: 'a-glyph-of-a-later-kit' } },
    ]);
    expect(tiled.icon).toMatchObject({ props: { icon: 'server', tone: 'orange', size: 20 } });
    expect(stated.icon).not.toMatchObject({ props: { icon: 'server' } });
    expect(odd.icon).toBeUndefined();
    expect(later.icon).toBeUndefined();
  });

  it('is drawn without a tile where the tile cannot be read', () => {
    const revoked = Proxy.revocable({ icon: 'server' }, {});
    revoked.revoke();
    const half = new Proxy({ icon: 'server', tone: 'orange' }, {
      getOwnPropertyDescriptor: (target, key) => {
        if (key === 'tone') {
          throw new Error('no');
        }

        return Reflect.getOwnPropertyDescriptor(target, key);
      },
    });
    for (const row of listRows([{ id: 'a', title, tile: revoked.proxy }, { id: 'b', title, tile: half }])) {
      expect(row.icon).toBeUndefined();
      expect(row.title).toBe('Instances');
    }
  });
});

describe('a linked list row that ends in an age', () => {
  // The link lies over the age, whose own tip the pointer then cannot reach.
  it('says when it was in the row\'s tip, after the plugin\'s words', () => {
    vi.useFakeTimers({ now: Date.parse('2026-12-25T04:00:00Z') });
    const at = Date.parse('2026-12-25T01:00:00Z');
    const to = { page: 'item', params: { name: 'a' } };
    const [plain, worded, text] = listRows([
      { id: 'a', title: { kind: 'text', text: 't' }, meta: { kind: 'age', at }, to },
      { id: 'b', title: { kind: 'text', text: 't' }, meta: { kind: 'age', at }, to, tip: 'Why' },
      { id: 'c', title: { kind: 'text', text: 't' }, meta: { kind: 'text', text: '3' }, to },
    ]);
    expect(plain.tip).toBe(ageTip(new Date(at), Date.now()));
    expect(worded.tip).toBe(`Why\n${ageTip(new Date(at), Date.now())}`);
    expect(text.tip).toBeUndefined();
    vi.useRealTimers();
  });
});
