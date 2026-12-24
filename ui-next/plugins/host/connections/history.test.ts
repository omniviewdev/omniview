import type { GraphHistoryConnectionClear } from '@omniviewdev/runtime/models';
import { describe, expect, it } from 'vitest';
import { clearOffered } from './history';

// When the removal of a connection offers to clear its history: only a history no other connection has, so that a removal never deletes what another connection recorded.

const entry = (rest: Partial<GraphHistoryConnectionClear>): GraphHistoryConnectionClear => ({
  pluginID: 'acme',
  connection: 'east',
  state: 'idle',
  clearable: true,
  histories: 1,
  also: [],
  removed: 0,
  begun: false,
  finished: '',
  stoppable: false,
  stopping: false,
  compacted: false,
  gone: false,
  name: '',
  ...rest,
});

describe('clearOffered', () => {
  it('offers the history a connection recorded alone, whether or not it is recording now', () => {
    expect(clearOffered([entry({})], 'acme', 'east')).toBe(true);
  });

  it('offers a history that was cleared before and recorded again', () => {
    expect(clearOffered([entry({ state: 'cleared', finished: '1772366400000000', removed: 40 })], 'acme', 'east')).toBe(true);
  });

  it('offers nothing when another connection has the same history', () => {
    const shared = entry({ also: [{ pluginID: 'acme', connection: 'west' }] });
    expect(clearOffered([shared], 'acme', 'east')).toBe(false);
  });

  it('offers nothing when the connection that has the same history was removed: the history is cleared from the settings, where the removed connection is listed by the name it had and named', () => {
    const east = entry({ also: [{ pluginID: 'acme', connection: 'gone' }] });
    const gone = entry({ connection: 'gone', gone: true, name: 'Old cluster', also: [{ pluginID: 'acme', connection: 'east' }] });
    expect(clearOffered([east, gone], 'acme', 'east')).toBe(false);
  });

  it('offers nothing of a history that is being cleared already, or that the host knows none of', () => {
    expect(clearOffered([entry({ state: 'clearing', removed: 100 })], 'acme', 'east')).toBe(false);
    expect(clearOffered([entry({ clearable: false, state: 'cleared' })], 'acme', 'east')).toBe(false);
    expect(clearOffered([], 'acme', 'east')).toBe(false);
  });

  it('reads the entry of the connection it is asked about, of its plugin', () => {
    const entries = [entry({ connection: 'west', also: [{ pluginID: 'acme', connection: 'north' }] }), entry({ pluginID: 'other', clearable: false }), entry({})];
    expect(clearOffered(entries, 'acme', 'east')).toBe(true);
    expect(clearOffered(entries, 'acme', 'west')).toBe(false);
    expect(clearOffered(entries, 'other', 'east')).toBe(false);
  });
});
