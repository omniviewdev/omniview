import { describe, expect, it } from 'vitest';

import { listRows } from './sectionCells';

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
