import { describe, expect, it } from 'vitest';
import type { PlacedNode } from './layout';
import { routeFlow, type RoutingInput, type RoutingResult } from './route';
import type { CanvasEdge, GraphFlowDirection } from './types';

const RANK_SPACING = 160;
const HALF_BOX = 20;
const edge = (
  id: string,
  from: string,
  to: string,
  role: CanvasEdge['role'] = 'flow',
): CanvasEdge => ({ id, from, to, role, state: 'present' });

function placed(
  id: string,
  rank: number,
  cross: number,
  direction: GraphFlowDirection,
): PlacedNode {
  const main = rank * RANK_SPACING;
  const [x, y] = direction === 'right' ? [main, cross] : [cross, main];
  return {
    id,
    x,
    y,
    radius: 15,
    centre: false,
    ring: 1,
    side: 'below',
    labelled: true,
    label: id,
    sublabel: undefined,
    hidden: 0,
    box: { x0: x - HALF_BOX, y0: y - HALF_BOX, x1: x + HALF_BOX, y1: y + HALF_BOX },
  };
}

function fixture(direction: GraphFlowDirection): RoutingInput {
  const sites = [
    ['a0', 0, 0],
    ['a1', 1, 80],
    ['b0', 0, 180],
    ['b1', 1, 240],
    ['c1', 1, 400],
    ['c2', 2, 480],
    ['hub', 0, 130],
  ] as const;
  return {
    edges: [
      edge('moving', 'a0', 'a1'),
      edge('rail-peer', 'b0', 'b1'),
      edge('untouched', 'c1', 'c2'),
    ],
    byId: new Map(sites.map(([id, rank, cross]) => [id, placed(id, rank, cross, direction)])),
    options: { direction, groups: [] },
    flow: {
      rank: new Map(sites.map(([id, rank]) => [id, rank])),
      parent: new Map([
        ['a1', 'a0'],
        ['b1', 'b0'],
        ['c2', 'c1'],
      ]),
      reversed: new Set(),
      conflicts: [],
      bands: [0, 1, 2].map((rank) => ({
        rank,
        start: rank * RANK_SPACING - HALF_BOX,
        end: rank * RANK_SPACING + HALF_BOX,
      })),
      corridors: new Map(),
    },
  };
}

function routeOf(result: RoutingResult, id: string) {
  const route = result.routes.get(id);
  if (route === undefined) {
    throw new Error(`Missing route for ${id}`);
  }

  return route;
}

function expectMatchesFull(partial: RoutingResult, input: RoutingInput): void {
  const full = routeFlow(input);
  expect(partial.routes).toEqual(full.routes);
  expect(partial.gaps).toEqual(full.gaps);
}

describe.each(['right', 'down'] as const)('partial flow routing, direction %s', (direction) => {
  it('reroutes a moved end and its gap peers but reuses a route in another gap', () => {
    const input = fixture(direction);
    const before = routeFlow(input);
    const oldMoving = routeOf(before, 'moving');
    const oldPeer = routeOf(before, 'rail-peer');
    const untouched = routeOf(before, 'untouched');
    const byId = new Map(input.byId).set('a1', placed('a1', 1, 300, direction));
    const next = { ...input, byId };
    // The moved line now overlaps the unchanged peer's cross interval in the first gap.
    const after = routeFlow(next, before, new Set(['a1']));
    expectMatchesFull(after, next);
    expect(routeOf(after, 'moving').path.points.at(-1)).not.toEqual(oldMoving.path.points.at(-1));
    expect(routeOf(after, 'rail-peer')).not.toBe(oldPeer);
    expect(routeOf(after, 'untouched')).toBe(untouched);
    expect(routeOf(before, 'moving')).toBe(oldMoving);
  });

  it('keeps the routes of a gap whose rails stay where they were when another connection joins it', () => {
    const input = fixture(direction);
    const before = routeFlow(input);
    // Nothing overlaps the new connection's interval across the gap, so it shares the one track of the others.
    const far = [placed('d0', 0, 640, direction), placed('d1', 1, 700, direction)];
    const next = {
      ...input,
      edges: [...input.edges, edge('far', 'd0', 'd1')],
      byId: new Map([...input.byId, ...far.map((site) => [site.id, site] as const)]),
      flow: {
        ...input.flow,
        rank: new Map([...input.flow.rank, ['d0', 0], ['d1', 1]]),
        parent: new Map([...input.flow.parent, ['d1', 'd0']]),
      },
    };
    const after = routeFlow(next, before, new Set(['d0', 'd1']));
    expectMatchesFull(after, next);
    expect(after.routes.has('far')).toBe(true);
    for (const id of ['moving', 'rail-peer', 'untouched']) {
      expect(routeOf(after, id), id).toBe(routeOf(before, id));
    }
  });

  it('updates a curve whose stationary port group changes order', () => {
    const input = fixture(direction);
    const { flow } = input;
    const seed = {
      ...input,
      edges: [
        edge('curve-a', 'hub', 'a1', 'reference'),
        edge('curve-b', 'hub', 'b1', 'reference'),
        edge('untouched', 'c1', 'c2'),
      ],
      flow: { ...flow, parent: new Map([['c2', 'c1']]) },
    };
    const before = routeFlow(seed);
    const moved = placed('a1', 1, 300, direction);
    const next = { ...seed, byId: new Map(input.byId).set(moved.id, moved) };
    const after = routeFlow(next, before, new Set([moved.id]));
    expectMatchesFull(after, next);
    expect(routeOf(after, 'curve-b').path.points.at(0)).not.toEqual(
      routeOf(before, 'curve-b').path.points.at(0),
    );
    expect(routeOf(after, 'untouched')).toBe(routeOf(before, 'untouched'));
  });

  it('detours around a new blocker and restores the direct curve when it leaves', () => {
    const input = fixture(direction);
    const ends = placed('far', 2, 0, direction);
    const clear = {
      ...input,
      edges: [edge('curve', 'a0', ends.id, 'reference'), edge('untouched', 'c1', 'c2')],
      byId: new Map(input.byId).set(ends.id, ends),
      flow: {
        ...input.flow,
        rank: new Map(input.flow.rank).set(ends.id, 2),
        parent: new Map([['c2', 'c1']]),
      },
    };
    const blocker = placed('blocker', 1, 0, direction);
    const blocked = {
      ...clear,
      byId: new Map(clear.byId).set(blocker.id, blocker),
      flow: { ...clear.flow, rank: new Map(clear.flow.rank).set(blocker.id, 1) },
    };
    const changed = new Set([blocker.id]);
    const before = routeFlow(clear);
    const detour = routeFlow(blocked, before, changed);
    expectMatchesFull(detour, blocked);
    expect(routeOf(detour, 'curve').path).not.toEqual(routeOf(before, 'curve').path);
    expect(routeOf(detour, 'untouched')).toBe(routeOf(before, 'untouched'));

    const restored = routeFlow(clear, detour, changed);
    expectMatchesFull(restored, clear);
    expect(routeOf(restored, 'curve').path).toEqual(routeOf(before, 'curve').path);
    expect(routeOf(restored, 'untouched')).toBe(routeOf(before, 'untouched'));
  });

  it('adds and removes connections between stationary nodes without discarding unrelated routes', () => {
    const input = fixture(direction);
    const before = routeFlow(input);
    const oldMoving = routeOf(before, 'moving');
    const parent = new Map(input.flow.parent);
    parent.delete('a1');
    parent.set('b1', 'a0');
    const next = {
      ...input,
      edges: [...input.edges.filter(({ id }) => id !== 'moving'), edge('new', 'a0', 'b1')],
      flow: { ...input.flow, parent },
    };
    const after = routeFlow(next, before, new Set<string>());
    expectMatchesFull(after, next);
    expect(after.routes.has('moving')).toBe(false);
    expect(routeOf(before, 'moving')).toBe(oldMoving);
    expect(routeOf(after, 'untouched')).toBe(routeOf(before, 'untouched'));
  });
});
