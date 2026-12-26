import { describe, expect, it } from 'vitest';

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
