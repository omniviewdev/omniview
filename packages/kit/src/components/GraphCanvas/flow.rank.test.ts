import { describe, expect, it } from 'vitest';
import { layoutGraph, type FlowOptions, type GraphLayout } from './layout';
import { buildModel } from './model';
import type { CanvasEdge, CanvasNode, GraphFlowDirection, GraphGroup } from './types';

const node = (id: string, more: Partial<CanvasNode> = {}): CanvasNode => ({
  id,
  kind: 'item',
  label: id,
  step: 1,
  state: 'present',
  ...more,
});
const line = (from: string, to: string, role: CanvasEdge['role'] = 'flow'): CanvasEdge => ({
  id: `${from}>${to}`,
  from,
  to,
  role,
  state: 'present',
});

function flow(
  direction: GraphFlowDirection,
  nodes: readonly CanvasNode[],
  edges: readonly CanvasEdge[],
  options: Partial<Omit<FlowOptions, 'direction'>> = {},
): GraphLayout {
  return layoutGraph(buildModel(nodes, edges, undefined, false), 'flow', 0, undefined, {
    direction,
    groups: [],
    ...options,
  });
}

const ranksIn = (layout: GraphLayout, ids: readonly string[]) =>
  ids.map((id) => layout.flow!.rank.get(id));

const cycles = [
  {
    name: 'three-node ring',
    ids: ['a', 'b', 'c'],
    pairs: [
      ['a', 'b'],
      ['b', 'c'],
      ['c', 'a'],
    ],
    back: 'c>a',
    groups: [],
  },
  { name: 'self loop', ids: ['a'], pairs: [['a', 'a']], back: 'a>a', groups: [] },
  {
    name: 'reciprocal pair',
    ids: ['a', 'b'],
    pairs: [
      ['a', 'b'],
      ['b', 'a'],
    ],
    back: 'b>a',
    groups: [],
  },
  {
    name: 'cycle across frames',
    ids: ['a', 'b', 'c', 'd'],
    pairs: [
      ['a', 'b'],
      ['b', 'c'],
      ['c', 'd'],
      ['d', 'a'],
    ],
    back: 'd>a',
    groups: [
      { id: 'outer-a', label: 'Frame A', arrange: 'aligned' },
      { id: 'outer-b', label: 'Frame B', arrange: 'aligned' },
    ],
  },
] as const satisfies ReadonlyArray<{
  readonly name: string;
  readonly ids: readonly string[];
  readonly pairs: ReadonlyArray<readonly [string, string]>;
  readonly back: string;
  readonly groups: readonly GraphGroup[];
}>;

describe.each(['right', 'down'] as const)('flow ranks, direction %s', (direction) => {
  const main = direction === 'right' ? 'x' : 'y';

  it('ranks by longest spine path and picks the parent by rank, then canonical ID', () => {
    const nodes = [
      node('join'),
      node('a', { label: 'First by label' }),
      node('Z', { label: 'Last by label' }),
      node('root'),
      node('A'),
      node('tail'),
    ];
    const edges = [
      line('a', 'join'),
      line('A', 'join'),
      line('join', 'tail'),
      line('Z', 'join', 'hierarchy'),
      line('root', 'A'),
    ];
    const layout = flow(direction, nodes, edges);
    expect(ranksIn(layout, ['a', 'Z', 'root', 'A', 'join', 'tail'])).toEqual([0, 0, 0, 1, 2, 3]);
    expect(Object.fromEntries(layout.flow!.parent)).toEqual({ A: 'root', join: 'Z', tail: 'join' });
    expect(layout.byId.get('A')![main]).toBeLessThan(layout.byId.get('join')![main]);
    expect(layout.byId.get('join')![main]).toBeLessThan(layout.byId.get('tail')![main]);
  });

  it('uses lens roles, never labels, to choose which lines advance ranks', () => {
    const ids = ['owner', 'middle', 'leaf', 'dependency', 'implicit', 'place'];
    const nodes = ids.map((id) => node(id));
    const edges: readonly CanvasEdge[] = [
      { ...line('owner', 'middle', 'hierarchy'), label: 'reads' },
      line('middle', 'leaf'),
      line('leaf', 'dependency', 'reference'),
      { id: 'untyped', from: 'dependency', to: 'implicit', state: 'present', label: 'owns' },
      line('leaf', 'place', 'placement'),
    ];
    expect(ranksIn(flow(direction, nodes, edges), ids)).toEqual([0, 1, 2, 0, 0, 0]);
    expect(ranksIn(flow(direction, nodes, edges, { spine: ['reference'] }), ids)).toEqual([
      0, 0, 0, 1, 2, 0,
    ]);
    expect(ranksIn(flow(direction, nodes, edges, { spine: ['placement'] }), ids)).toEqual([
      0, 0, 0, 0, 0, 1,
    ]);
    expect(ranksIn(flow(direction, nodes, edges, { spine: [] }), ids)).toEqual([0, 0, 0, 0, 0, 0]);
  });

  it.each(cycles)(
    'marks the back line in a $name without reversing the drawn relationship',
    ({ ids, pairs, back, groups }) => {
      const nodes = [...ids]
        .reverse()
        .map((id) =>
          node(id, {
            groupId:
              groups.length === 0 ? undefined : id === 'a' || id === 'd' ? 'outer-a' : 'outer-b',
          }),
        );
      const edges = [...pairs].reverse().map(([from, to]) => line(from, to));
      const layout = flow(direction, nodes, edges, { groups });
      expect(layout.nodes.map(({ id }) => id).sort()).toEqual([...ids]);
      expect([...layout.flow!.reversed]).toEqual([back]);
      expect(ranksIn(layout, ids)).toEqual(ids.map((_, index) => index));
      const drawn = new Map(layout.edges.map((edge) => [edge.id, edge]));
      for (const edge of edges) {
        if (edge.from !== edge.to) {
          expect(drawn.get(edge.id)).toMatchObject({ from: edge.from, to: edge.to });
          const from = layout.byId.get(edge.from)![main];
          const to = layout.byId.get(edge.to)![main];
          if (edge.id === back) {
            expect(to).toBeLessThan(from);
          } else {
            expect(from).toBeLessThan(to);
          }
        }
      }
    },
  );

  it('honours feasible lane pins and reports conflicting pins without breaking the spine', () => {
    const nodes = [
      node('start', { tier: 0 }),
      node('pinned', { tier: 4 }),
      node('too-low', { tier: 2 }),
      node('end'),
    ];
    const edges = [
      line('start', 'pinned'),
      line('pinned', 'too-low'),
      line('start', 'too-low'),
      line('too-low', 'end'),
    ];
    const ids = ['start', 'pinned', 'too-low', 'end'];
    const pinned = flow(direction, nodes, edges, {
      lanes: [
        { tier: 0, label: 'Start' },
        { tier: 2, label: 'Early' },
        { tier: 4, label: 'Late' },
      ],
    });
    expect(ranksIn(pinned, ids)).toEqual([0, 4, 5, 6]);
    expect(pinned.flow!.conflicts).toEqual(['too-low']);
    const coordinates = ids.map((id) => pinned.byId.get(id)![main]);
    for (const [index, coordinate] of coordinates.entries()) {
      if (index > 0) {
        expect(coordinate).toBeGreaterThan(coordinates.at(index - 1)!);
      }
    }

    for (const options of [{}, { lanes: [] }] as const) {
      const unpinned = flow(direction, nodes, edges, options);
      expect(ranksIn(unpinned, ids)).toEqual([0, 1, 2, 3]);
      expect(unpinned.flow!.conflicts).toEqual([]);
    }
  });

  it('uses tiers only to break sibling order ties without lanes', () => {
    const nodes = [node('parent'), node('a', { tier: 7 }), node('z', { tier: 2 })];
    const layout = flow(direction, nodes, [line('parent', 'a'), line('parent', 'z')]);
    const cross = direction === 'right' ? 'y' : 'x';
    expect(ranksIn(layout, ['a', 'z'])).toEqual([1, 1]);
    expect(layout.byId.get('z')![cross]).toBeLessThan(layout.byId.get('a')![cross]);
  });

  it('keeps rank bands sparse across a billion-tier gap', () => {
    const far = 1_000_000_000;
    const ids = ['start', 'near', 'far', 'end'];
    const nodes = [node('start'), node('near'), node('far', { tier: far }), node('end')];
    const edges = [
      line('start', 'near'),
      line('near', 'far'),
      line('far', 'end'),
      line('start', 'far'),
    ];
    const layout = flow(direction, nodes, edges, { lanes: [{ tier: far, label: 'Far' }] });
    const occupied = [0, 1, far, far + 1];
    expect(ranksIn(layout, ids)).toEqual(occupied);
    expect(layout.flow!.bands.map(({ rank }) => rank)).toEqual(occupied);
    expect(layout.flow!.conflicts).toEqual([]);
    const coordinates = ids.map((id) => layout.byId.get(id)![main]);
    expect(coordinates.every(Number.isFinite)).toBe(true);
    expect(coordinates[2]).toBeGreaterThan(coordinates.at(1)!);
    expect(coordinates[3]).toBeGreaterThan(coordinates.at(2)!);
  });
});
