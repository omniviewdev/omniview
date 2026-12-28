import { describe, expect, it } from 'vitest';
import type { PlacedNode } from './layout';
import { routeFlow, type RoutingInput, type RoutingResult } from './route';
import type { CanvasEdge, GraphFlowDirection } from './types';

const RANK_SPACING = 160;
const HALF_BOX = 20;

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

/** One line for each entry between two ranks, from `<name>-a` at rank 0 to `<name>-b` at rank 1: its rail spans the cross coordinates of its two ends. */
function gap(
  direction: GraphFlowDirection,
  lines: ReadonlyArray<readonly [name: string, from: number, to: number]>,
): RoutingInput {
  const nodes = lines.flatMap(([name, from, to]) => [
    placed(`${name}-a`, 0, from, direction),
    placed(`${name}-b`, 1, to, direction),
  ]);
  const edges: CanvasEdge[] = lines.map(([name]) => ({
    id: name,
    from: `${name}-a`,
    to: `${name}-b`,
    role: 'flow',
    state: 'present',
  }));
  return {
    edges,
    byId: new Map(nodes.map((node) => [node.id, node])),
    options: { direction, groups: [] },
    flow: {
      rank: new Map(nodes.map(({ id }) => [id, id.endsWith('-a') ? 0 : 1])),
      parent: new Map(lines.map(([name]) => [`${name}-b`, `${name}-a`])),
      reversed: new Set(),
      conflicts: [],
      bands: [0, 1].map((rank) => ({
        rank,
        start: rank * RANK_SPACING - HALF_BOX,
        end: rank * RANK_SPACING + HALF_BOX,
      })),
      corridors: new Map(),
    },
  };
}

const trackOf = (result: RoutingResult, name: string): number => {
  const [track] = result.assignment.byEdge.get(name) ?? [];
  if (track === undefined) {
    throw new Error(`Missing track for ${name}`);
  }

  return track;
};

describe.each(['right', 'down'] as const)('rails in a gap, direction %s', (direction) => {
  it('gives overlapping rails separate tracks and no more tracks than overlap at one point', () => {
    // a and b overlap, b and c overlap, a and c do not, d stands apart: two tracks.
    const result = routeFlow(
      gap(direction, [
        ['a', 0, 100],
        ['b', 50, 150],
        ['c', 120, 220],
        ['d', 300, 400],
      ]),
    );
    expect(trackOf(result, 'a')).not.toBe(trackOf(result, 'b'));
    expect(trackOf(result, 'b')).not.toBe(trackOf(result, 'c'));
    expect(new Set(['a', 'b', 'c', 'd'].map((name) => trackOf(result, name))).size).toBe(2);
    // The lowest track that no rail still being swept holds.
    expect(trackOf(result, 'c')).toBe(trackOf(result, 'a'));
    expect(trackOf(result, 'd')).toBe(trackOf(result, 'a'));
  });

  it('keeps the tracks of rails that no changed rail overlaps, whatever order the changed rails end in', () => {
    const before = routeFlow(
      gap(direction, [
        ['a', 0, 100],
        ['b', 50, 150],
        ['d', 300, 400],
        ['f', 350, 450],
      ]),
    );
    // a now outlasts b, so the one that ends last is the other. Taking the track that was freed last would give d and f each other's.
    const input = gap(direction, [
      ['a', 0, 160],
      ['b', 50, 150],
      ['d', 300, 400],
      ['f', 350, 450],
    ]);
    const after = routeFlow(input, before, new Set(['a-b']));
    expect(after.routes).toEqual(routeFlow(input).routes);
    expect(after.gaps).toEqual(routeFlow(input).gaps);
    expect(trackOf(after, 'd')).toBe(trackOf(before, 'd'));
    expect(trackOf(after, 'f')).toBe(trackOf(before, 'f'));
    expect(after.routes.get('d')).toBe(before.routes.get('d'));
    expect(after.routes.get('f')).toBe(before.routes.get('f'));
    expect(after.routes.get('a')).not.toBe(before.routes.get('a'));
  });
});
