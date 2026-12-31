import { describe, expect, it, vi } from 'vitest';
import { createSets, KEPT } from './sets';

const three = { plugin: 'cloud', connections: ['eu', 'us', 'lab'] };

describe('the sets of connections that a window has a list of', () => {
  it('finds the one of the same connections, whatever their order, and none of another plugin or folder', () => {
    const sets = createSets();
    const find = (of: Parameters<typeof sets.find>[0]) => sets.find(of, () => true);
    const id = sets.make(three);
    expect(find({ plugin: 'cloud', connections: ['lab', 'eu', 'us'] })?.id).toBe(id);
    expect(find({ plugin: 'other', connections: three.connections })).toBeUndefined();
    expect(find({ ...three, folder: { key: 'f', name: 'Store' } })).toBeUndefined();
    const folder = sets.make({ ...three, folder: { key: 'f', name: 'Store' } });
    expect(find({ plugin: 'cloud', connections: [], folder: { key: 'f', name: '' } })?.id).toBe(
      folder,
    );
    // The memory of a place that was closed is none to open again.
    expect(sets.find(three, () => false)).toBeUndefined();
  });

  it('changes a set in place, tells it once, and says nothing for what is so already', () => {
    const sets = createSets();
    const id = sets.make(three);
    const told = vi.fn<() => void>();
    sets.subscribe(told);
    sets.change(id, { connections: ['eu', 'us'] });
    sets.change(id, { connections: ['eu', 'us'] });
    expect(sets.get(id)?.connections).toEqual(['eu', 'us']);
    expect(told).toHaveBeenCalledTimes(1);
  });

  it('comes back from what was saved, and takes nothing of what is damaged', () => {
    const sets = createSets();
    const id = sets.make({
      ...three,
      scope: { zone: ['a'] },
      from: { plugin: 'cloud', contribution: 'items', params: { connection: 'eu' } },
    });
    const saved = JSON.parse(JSON.stringify(sets.getSnapshot())) as unknown[];
    const back = createSets([
      ...saved,
      null,
      { id: 'x' },
      { id: 'y', plugin: 'cloud', connections: [1] },
    ]);
    expect(back.get(id)).toEqual(sets.get(id));
    expect(back.getSnapshot()).toHaveLength(1);
    expect(createSets('no list').getSnapshot()).toEqual([]);
  });

  it('comes back whole where more are open than are kept, and forgets none of them for a new one', () => {
    const saved = Array.from({ length: KEPT + 3 }, (_, at) => ({
      id: `set ${String(at)}`,
      plugin: 'acme',
      connections: ['a', 'b'],
    }));
    const sets = createSets(saved);
    expect(sets.getSnapshot()).toHaveLength(KEPT + 3);
    sets.uses(() => new Set(saved.map(({ id }) => id)));
    sets.make({ plugin: 'acme', connections: ['c', 'd'] });
    expect(sets.getSnapshot()).toHaveLength(KEPT + 4);
  });

  it('forgets the oldest that no tab is of, and none that one is', () => {
    const sets = createSets();
    const first = sets.make(three);
    const second = sets.make({ ...three, connections: ['a', 'b'] });
    sets.uses(() => new Set([first]));
    for (let n = 0; n < KEPT; n += 1) {
      sets.make({ ...three, connections: ['a', String(n)] });
    }

    expect(sets.get(first)).toBeDefined();
    expect(sets.get(second)).toBeUndefined();
    expect(sets.getSnapshot()).toHaveLength(KEPT);
  });
});
