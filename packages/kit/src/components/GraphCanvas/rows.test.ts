import { describe, expect, it } from 'vitest';
import { FLOW_KINDS } from './exampleGraphs';
import { graphRows, type GraphRowsInput } from './rows';
import { NODE_LIMIT } from './shape';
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

const input: GraphRowsInput = {
  layout: 'flow',
  kinds: {},
  nodes: [
    { id: 'a', kind: 'item', label: 'A', step: 1, state: 'present', tier: 1 },
    { id: 'b', kind: 'item', label: 'B', step: 1, state: 'present', tier: 0 },
  ],
  edges: [
    { id: 'parent', from: 'a', to: 'b', role: 'hierarchy', state: 'present' },
    { id: 'send', from: 'b', to: 'a', role: 'flow', state: 'present' },
    { id: 'retry', from: 'b', to: 'a', role: 'flow', state: 'present' },
    { id: 'loop', from: 'b', to: 'b', role: 'flow', state: 'present' },
  ],
  spine: ['hierarchy'],
};
const lanes = [{ tier: 0, label: 'First' }, { tier: 1, label: 'Second' }];

it.each([false, true])('reads inferred lanes for an unpinned flow, including a folded target: %s', (collapsed) => {
  const rows = graphRows({
    layout: 'flow',
    kinds: FLOW_KINDS,
    nodes: [member('B', 'target'), member('A')],
    edges: [{ id: 'send', from: 'A', to: 'B', role: 'flow', state: 'present' }],
    groups: [{ id: 'target', label: 'Target', collapsed }],
    lanes,
  });
  expect(rows.map(({ node, context }) => [node.id, context])).toEqual([
    ['A', 'Lane: First'],
    ['B', 'Lane: Second'],
  ]);
});

it('keeps all originals, both ends of loops and explicit lanes when raw input exceeds the drawing limit', () => {
  const nodes = [...input.nodes, ...Array.from({ length: NODE_LIMIT - 1 }, (_, i) => member(`extra-${i}`))];
  const rows = graphRows({ ...input, lanes, nodes });
  expect(rows.map(({ node }) => node.id)).toEqual(nodes.map(({ id }) => id).sort());
  expect(rows.slice(0, 2).map(({ context }) => context)).toEqual(['Lane: Second', 'Parent: A · Lane: First']);
  expect(rows.slice(0, 2).map(({ connections }) => connections.map(({ edge, direction }) => [edge.id, direction]))).toEqual([
    [['parent', 'out'], ['retry', 'in'], ['send', 'in']],
    [['retry', 'out'], ['send', 'out'], ['parent', 'in'], ['loop', 'out'], ['loop', 'in']],
  ]);
});

it('reads the chosen spine when tiers only break ties', () => {
  expect(graphRows(input).map(({ node }) => node.id)).toEqual(['a', 'b']);
  expect(graphRows({ ...input, spine: ['flow'] }).map(({ node }) => node.id)).toEqual(['b', 'a']);
});

it('reads feasible lanes without a spine, keeping each end of the loop and both merged connections', () => {
  const rows = graphRows({ ...input, spine: [], lanes });
  expect(rows.map(({ node, context }) => [node.id, context])).toEqual([
    ['b', 'Parent: A · Lane: First'],
    ['a', 'Lane: Second'],
  ]);
  expect(rows.map(({ connections }) => connections.map(({ edge, direction }) => [edge.id, direction]))).toEqual([
    [['loop', 'out'], ['loop', 'in'], ['retry', 'out'], ['send', 'out'], ['parent', 'in']],
    [['parent', 'out'], ['retry', 'in'], ['send', 'in']],
  ]);
  expect(rows.map(({ connections }) => connections.filter(({ text }) => text.includes('one of 2 merged')).map(({ edge }) => edge.id))).toEqual([
    ['retry', 'send'],
    ['retry', 'send'],
  ]);
});

it('pins an independent root after a flow child only when lanes are on', () => {
  const flow: GraphRowsInput = {
    ...input,
    spine: ['flow'],
    nodes: [...input.nodes, { id: 'c', kind: 'item', label: 'C', step: 1, state: 'present', tier: 2 }],
  };
  expect(graphRows(flow).map(({ node }) => node.id)).toEqual(['b', 'c', 'a']);
  const rows = graphRows({ ...flow, lanes: [...lanes, { tier: 2, label: 'Third' }] });
  expect(rows.map(({ node, context }) => [node.id, context])).toEqual([
    ['b', 'Parent: A · Lane: First'],
    ['a', 'Lane: Second'],
    ['c', 'Lane: Third'],
  ]);
});

it('follows the hierarchy when lane pins conflict, retaining the requested lane context', () => {
  const rows = graphRows({ ...input, lanes });
  expect(rows.map(({ node, context }) => [node.id, context])).toEqual([
    ['a', 'Lane: Second'],
    ['b', 'Parent: A · Lane: First'],
  ]);
  expect(rows.map(({ connections }) => connections.map(({ edge, direction }) => [edge.id, direction]))).toEqual([
    [['parent', 'out'], ['retry', 'in'], ['send', 'in']],
    [['retry', 'out'], ['send', 'out'], ['parent', 'in'], ['loop', 'out'], ['loop', 'in']],
  ]);
});

it('reads packed frames in the order of the canvas pane when given its aspect', () => {
  const ids = ['a', 'b', 'c', 'd'];
  const input: GraphRowsInput = {
    layout: 'flow',
    kinds: FLOW_KINDS,
    nodes: ids.map((id) => member(id, `frame-${id}`)),
    edges: [],
    groups: ids.map((id) => ({ id: `frame-${id}`, label: id })),
  };
  const order = (aspect?: number) => graphRows({ ...input, aspect }).map(({ node }) => node.id);
  expect(order()).toEqual(['a', 'c', 'b', 'd']);
  expect(order(400 / 800)).toEqual(['a', 'b', 'c', 'd']);
});

it('reads packed frames in the order of a canvas whose cards dock leaves, which need room under them', () => {
  const ids = ['a', 'b', 'c', 'd'];
  const input: GraphRowsInput = {
    layout: 'flow',
    kinds: FLOW_KINDS,
    nodes: ids.flatMap((id) => [member(id, `frame-${id}`), member(`${id}-key`, `frame-${id}`)]),
    // A leaf that is only read by its card docks on it and is no node of the drawing.
    edges: ids.map((id) => ({ id: `${id}-reads`, from: id, to: `${id}-key`, role: 'reference', state: 'present' })),
    groups: ids.map((id) => ({ id: `frame-${id}`, label: id })),
    aspect: 4,
  };
  expect(graphRows(input).map(({ node }) => node.id)).toEqual(['a', 'a-key', 'b', 'b-key', 'c', 'c-key', 'd', 'd-key']);
});

it.each([false, true])('rejects an unsupported layout before choosing rings, with the graph over the drawing limit: %s', (overloaded) => {
  const nodes = [member('a'), member('b'), ...(overloaded ? Array.from({ length: NODE_LIMIT }, (_, i) => member(`extra-${i}`)) : [])];
  // @ts-expect-error A prebuilt caller can pass a layout outside the current type.
  expect(() => graphRows({ layout: 'layers', kinds: FLOW_KINDS, nodes, edges: [] })).toThrow(TypeError);
  expect(graphRows({ kinds: FLOW_KINDS, nodes, edges: [] })).toHaveLength(nodes.length);
});
