import { ageTip } from '@omniviewdev/kit';
import { describe, expect, it } from 'vitest';

import { keyValueRows, listRows, tableColumns } from './sectionCells';

describe('an id', () => {
  const ids = [`${'x'.repeat(600)}a`, `${'x'.repeat(600)}b`];

  it('is never cut, so two ids never become one', () => {
    expect(
      listRows(ids.map((id) => ({ id, title: { kind: 'text', text: 't' } }))).map((row) => row.id),
    ).toEqual(ids);
    expect(
      keyValueRows(ids.map((id) => ({ id, label: 'l', cell: { kind: 'text', text: 't' } }))).map(
        (row) => row.id,
      ),
    ).toEqual(ids);
    expect(
      tableColumns(ids.map((id) => ({ id, header: 'h', cell: () => undefined }))).map(
        (column) => column.id,
      ),
    ).toEqual(ids);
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
    for (const row of listRows([
      { id: 'a', lead: state, title },
      { id: 'b', title, meta: at },
    ])) {
      expect(row).not.toHaveProperty('panel');
    }
  });
});

describe('a list row that is a link and has a time', () => {
  const at = Date.parse('2026-12-25T01:00:00Z');
  const row = {
    id: 'a',
    title: { kind: 'text', text: 'Back-off' },
    meta: { kind: 'age', at },
    to: { page: 'things' },
  };
  const tipOf = (more: Record<string, unknown> = {}): string | undefined =>
    listRows([{ ...row, ...more }])[0]?.tip;

  // The link lies over the time, whose own tip the pointer then never reaches.
  it('says when it was in the tip of the row, under what the row says of its own', () => {
    const when = ageTip(new Date(at), Date.now());
    expect(when).toMatch(/2026|Dec/);
    expect(tipOf()).toBe(when);
    expect(tipOf({ tip: 'The whole message' })).toBe(`The whole message\n${when}`);
  });

  it('says in the tip of the row why its value is not told', () => {
    expect(tipOf({ meta: { kind: 'none', state: 'forbidden' } })).toBe('No access');
    expect(
      tipOf({
        meta: { kind: 'none', state: 'refused', reason: 'Ask for it' },
        tip: 'The whole message',
      }),
    ).toBe('The whole message\nNot shared: Ask for it');
    expect(tipOf({ meta: { kind: 'none', reason: 'No selector' } })).toBeUndefined();
  });

  it.each([
    [
      'mark',
      { kind: 'mark', state: 'some', tip: 'Only two of the yards' },
      'Only two of the yards',
    ],
    [
      'status',
      { kind: 'status', label: '1/3', role: 'attention', tip: '1 of 3 ready' },
      '1 of 3 ready',
    ],
    ['text', { kind: 'text', text: 'a, b +2', tip: 'a, b, c, d' }, 'a, b, c, d'],
    [
      'ref',
      { kind: 'ref', text: 'api', to: { page: 'things' }, tip: 'api in the north yard' },
      'api in the north yard',
    ],
    ['tags', { kind: 'tags', items: [{ text: 'blue' }, { text: 'green' }] }, 'blue, green'],
    ['ratio', { kind: 'ratio', value: 0.7, label: 'Disk used' }, 'Disk used 70%'],
    [
      'stackbar',
      {
        kind: 'stackbar',
        label: 'Kinds',
        parts: [
          { label: 'North', value: 3 },
          { label: 'South', value: 1 },
        ],
      },
      'North 3 (75%)\nSouth 1 (25%)',
    ],
  ])('says in the tip of the row what its value says in its own: %s', (_, meta, said) => {
    expect(tipOf({ meta })).toBe(said);
  });

  it("says what the state before the title says too, after the row's own words", () => {
    const lead = { kind: 'status', label: 'Waiting', role: 'progress', tip: 'Waits for a yard' };
    expect(tipOf({ lead, tip: 'The whole message', meta: { kind: 'mark', state: 'all' } })).toBe(
      'The whole message\nWaits for a yard\nAll',
    );
  });

  it('leaves the tip alone where there is no time, or no link over it', () => {
    expect(tipOf({ meta: { kind: 'text', text: '3' }, tip: 'The whole message' })).toBe(
      'The whole message',
    );
    expect(tipOf({ to: undefined, tip: 'The whole message' })).toBe('The whole message');
    expect(tipOf({ to: undefined })).toBeUndefined();
  });
});

describe('the title of a list row that is only words', () => {
  const titleOf = (title: Record<string, unknown>): unknown =>
    listRows([{ id: 'a', title }])[0]?.title;

  // A cell of its own says its words in a tip wherever the pointer rests on it, over the row below. The row's title line clips the words and says them only where they are cut.
  it('is given to the row as its words, which the row says in a tip only where they are cut', () => {
    expect(titleOf({ kind: 'text', text: 'A long name' })).toBe('A long name');
  });

  it('stays a cell where it says something of its own: a tip, or the code face', () => {
    for (const title of [
      { kind: 'text', text: 'v1', tip: 'v1.2.3-build' },
      { kind: 'text', text: 'a/b', mono: true },
      { kind: 'ref', text: 'api' },
    ]) {
      expect(typeof titleOf(title)).toBe('object');
    }
  });
});

describe('a list row of a kind of thing', () => {
  const title = { kind: 'text', text: 'Instances' };

  it('has its tile before the title, and a state takes its place', () => {
    const [tiled, stated, odd, later] = listRows([
      { id: 'a', title, tile: { icon: 'server', tone: 'orange' } },
      {
        id: 'b',
        title,
        tile: { icon: 'server' },
        lead: { kind: 'status', label: 'Ready', role: 'healthy' },
      },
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
    const half = new Proxy(
      { icon: 'server', tone: 'orange' },
      {
        getOwnPropertyDescriptor: (target, key) => {
          if (key === 'tone') {
            throw new Error('no');
          }

          return Reflect.getOwnPropertyDescriptor(target, key);
        },
      },
    );
    for (const row of listRows([
      { id: 'a', title, tile: revoked.proxy },
      { id: 'b', title, tile: half },
    ])) {
      expect(row.icon).toBeUndefined();
      expect(row.title).toBe('Instances');
    }
  });
});
