import { describe, expect, it } from 'vitest';
import { FLOW_KINDS } from './exampleGraphs';
import { graphRows } from './rows';
import type { CanvasEdge, CanvasNode } from './types';

const member = (id: string, groupId?: string): CanvasNode => ({ id, groupId, kind: 'host', label: id, step: 1, state: 'present' });

describe('flow list', () => {
  it.each([false, true])('keeps the original frame paths and private reference when a deeper frame is collapsed: %s', (collapsed) => {
    const rows = graphRows({
      layout: 'flow',
      kinds: FLOW_KINDS,
      nodes: [member('owner', 'inner'), member('target', 'leaf')],
      edges: [{ id: 'read', from: 'owner', to: 'target', role: 'reference', state: 'present' }],
      groups: [
        { id: 'child', label: 'Child', parentId: 'inner', collapsed },
        { id: 'outer', label: 'Outer' },
        { id: 'leaf', label: 'Leaf', parentId: 'child' },
        { id: 'inner', label: 'Inner', parentId: 'outer' },
      ],
    });
    expect(rows.map(({ node }) => node.id).sort()).toEqual(['owner', 'target']);
    const owner = rows.find(({ node }) => node.id === 'owner')!;
    const target = rows.find(({ node }) => node.id === 'target')!;
    expect(owner.group).toBe('Outer / Inner');
    expect(target.node.groupId).toBe('leaf');
    expect(target.group).toBe('Outer / Inner / Child / Leaf');
    expect(target.reduction).toBe(collapsed ? 'Collapsed group: Outer / Inner / Child (1 member)' : undefined);
    expect(owner.connections).toMatchObject([{ edge: { id: 'read' }, direction: 'out', other: { id: 'target' } }]);
    expect(target.connections).toMatchObject([{ edge: { id: 'read' }, direction: 'in', other: { id: 'owner' } }]);
  });

  it('reads each original link from both ends with its own state, mark and compatible bundle count', () => {
    const link = { from: 'client', to: 'server', label: 'calls', role: 'flow', state: 'present' } as const;
    const edges: CanvasEdge[] = [
      { ...link, id: 'active-a' },
      { ...link, id: 'active-b' },
      { ...link, id: 'added', mark: 'added' },
      { ...link, id: 'changed', state: 'last-seen', mark: 'changed' },
      { ...link, id: 'gone', state: 'removed' },
      { ...link, id: 'marked', mark: 'removed' },
      { ...link, id: 'unavailable', state: 'unavailable' },
    ];
    const rows = graphRows({ layout: 'flow', kinds: FLOW_KINDS, nodes: [member('client'), member('server')], edges });
    expect(rows.map(({ node }) => node.id).sort()).toEqual(['client', 'server']);
    for (const { connections } of rows) {
      expect(connections.map(({ edge }) => edge)).toEqual(edges);
      expect(connections.map(({ text }) => text)).toEqual([
        expect.stringMatching(/, one of 2 merged$/i),
        expect.stringMatching(/, one of 2 merged$/i),
        expect.stringMatching(/, marked added$/i),
        expect.stringMatching(/, last seen, marked changed$/i),
        expect.stringMatching(/, removed$/i),
        expect.stringMatching(/, marked removed$/i),
        expect.stringMatching(/, not shown yet$/i),
      ]);
    }
  });
});
