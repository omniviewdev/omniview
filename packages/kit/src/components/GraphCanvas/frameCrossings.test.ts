import { describe, expect, it } from 'vitest';
import type { GraphRect, GraphSceneGroup, GraphScenePath } from './engine';
import { frameCrossings } from './frameCrossings';
import { distanceToSegmentSquared } from './geometry';
import { layoutGraph, type GraphLayout, type PlacedEdge } from './layout';
import { buildModel } from './model';
import { pathArrow, pathPoint, pathPolyline } from './path';
import type { GraphGroup } from './types';

const box = { x0: 0, y0: 0, x1: 100, y1: 100 };
const scope: GraphGroup = { id: 'frame', label: 'Frame', kind: 'scope' };

function frame(id: string, bounds: GraphRect, depth = 0): GraphSceneGroup {
  return {
    id,
    box: bounds,
    depth,
    label: id,
    labelAt: { x: bounds.x0, y: bounds.y0 },
    sublabel: undefined,
    hue: undefined,
  };
}

function edge(id: string, path: GraphScenePath): PlacedEdge {
  return {
    id,
    from: 'a',
    to: 'b',
    label: undefined,
    route: { path, arrow: pathArrow(path), labelAt: pathPoint(path, 0.5) },
  };
}

function drawing(edges: readonly PlacedEdge[], groups: readonly GraphSceneGroup[]): GraphLayout {
  return {
    nodes: [],
    byId: new Map(),
    edges,
    groups,
    rings: [],
    bounds: box,
    content: box,
    memory: new Map(),
    drift: 0,
  };
}

function contacts(path: GraphScenePath, bounds = box) {
  return frameCrossings(drawing([edge('line', path)], [frame(scope.id, bounds)]), [scope]);
}

function reverse(path: GraphScenePath): GraphScenePath {
  return { ...path, points: [...path.points].reverse() };
}

describe('frame crossings', () => {
  it('intersects the trimmed quadratic, not the elbow vertex, endpoint chord or a sampled chord', () => {
    const path: GraphScenePath = {
      kind: 'elbow',
      points: [
        { x: 0, y: 0 },
        { x: 40, y: 0 },
        { x: 40, y: 20 },
      ],
    };
    const bounds = { x0: 36.08, y0: -32, x1: 64, y1: 32 };
    // Q (32,0) (40,0) (40,8) at t = 0.3.
    for (const line of [path, reverse(path)]) {
      const hits = contacts(line, bounds);
      expect(hits).toHaveLength(1);
      expect(hits.at(0)!.x).toBeCloseTo(36.08, 8);
      expect(hits.at(0)!.y).toBeCloseTo(0.72, 8);
    }
  });

  it('keeps all three crossings of one cubic in travel order, including a reversed route', () => {
    const path: GraphScenePath = {
      kind: 'curve',
      points: [
        { x: 0, y: -8 },
        { x: 40, y: 14 },
        { x: 80, y: -14 },
        { x: 120, y: 8 },
      ],
    };
    const bounds = { x0: -24, y0: 0, x1: 144, y1: 120 };
    // y = 100(t - 0.2)(t - 0.5)(t - 0.8).
    for (const line of [path, reverse(path)]) {
      const hits = contacts(line, bounds);
      expect(hits.map(({ x }) => Math.round(x))).toEqual(
        line === path ? [24, 60, 96] : [96, 60, 24],
      );
      for (const hit of hits) {
        expect(hit.y).toBeCloseTo(0, 8);
      }
    }
  });

  it('separates a shallow excursion between samples from a tangent or near miss', () => {
    // y = rise - 144(t - 1/3)², x = 120t.
    const bow = (rise: number): GraphScenePath => ({
      kind: 'curve',
      points: [
        { x: 0, y: rise - 16 },
        { x: 40, y: rise + 16 },
        { x: 80, y: rise },
        { x: 120, y: rise - 64 },
      ],
    });
    expect(contacts(bow(-0.0001))).toEqual([]);
    expect(contacts(bow(0))).toEqual([]);
    const hits = contacts(bow(0.0001));
    expect(hits).toHaveLength(2);
    expect(hits.at(0)!.x).toBeCloseTo(39.9, 7);
    expect(hits.at(1)!.x).toBeCloseTo(40.1, 7);
  });

  it('uses the rounded outline, counting an arc once and ignoring a clipped corner and an arc tangent', () => {
    const hits = contacts({
      kind: 'straight',
      points: [
        { x: -20, y: -20 },
        { x: 120, y: 120 },
      ],
    });
    expect(hits).toHaveLength(2);
    expect(hits.at(0)!.x).toBeCloseTo(8 - 8 * Math.SQRT1_2, 8);
    expect(hits.at(1)!.x).toBeCloseTo(92 + 8 * Math.SQRT1_2, 8);
    for (const hit of hits) {
      expect(hit.y).toBeCloseTo(hit.x, 8);
    }

    for (const sum of [2, 16 - 8 * Math.SQRT2]) {
      expect(
        contacts({
          kind: 'straight',
          points: [
            { x: -4, y: sum + 4 },
            { x: sum + 4, y: -4 },
          ],
        }),
      ).toEqual([]);
    }
  });

  it('locates a quadratic and a cubic on the corner itself', () => {
    const paths: readonly GraphScenePath[] = [
      {
        kind: 'elbow',
        points: [
          { x: -14.8, y: -0.4 },
          { x: 5.2, y: -0.4 },
          { x: 5.2, y: 19.6 },
        ],
      },
      {
        kind: 'curve',
        points: [
          { x: -8.8, y: -1.4 },
          { x: -0.8, y: 4.6 },
          { x: 7.2, y: -1.4 },
          { x: 15.2, y: 4.6 },
        ],
      },
    ];
    for (const path of paths) {
      const hits = contacts(path);
      expect(hits).toHaveLength(1);
      expect(hits.at(0)!.x).toBeCloseTo(3.2, 8);
      expect(hits.at(0)!.y).toBeCloseTo(1.6, 8);
    }
  });

  it('marks a side-to-arc join once, even at repeated vertices, and never marks an endpoint alone', () => {
    const a = { x: 8, y: -24 };
    const joint = { x: 8, y: 0 };
    const b = { x: 8, y: 42 };
    const hits = contacts({ kind: 'elbow', radius: 0, points: [a, joint, joint, b] });
    expect(hits).toEqual([{ edgeId: 'line', groupId: scope.id, kind: 'scope', ...joint }]);
    for (const points of [
      [a, joint],
      [joint, b],
      [a, joint, a],
      [b, joint, b],
      [joint, joint],
      [joint],
      [],
    ]) {
      expect(contacts({ kind: 'elbow', radius: 0, points })).toEqual([]);
    }
  });

  it('requires a change of side across a run on the border and picks its interior end in either direction', () => {
    const a = { x: -12, y: 20 };
    const b = { x: 0, y: 20 };
    const c = { x: 0, y: 80 };
    const d = { x: 50, y: 80 };
    const path: GraphScenePath = { kind: 'elbow', radius: 0, points: [a, b, c, d] };
    for (const line of [path, reverse(path)]) {
      expect(contacts(line)).toEqual([{ edgeId: 'line', groupId: scope.id, kind: 'scope', ...c }]);
    }

    for (const points of [
      [a, b, c, { x: -12, y: 80 }],
      [{ x: 50, y: 20 }, b, c, d],
      [b, c],
      [a, b, c],
    ]) {
      expect(contacts({ ...path, points })).toEqual([]);
    }
  });

  it('draws one marker per shared contact, not one per branch, and keeps both distinct exits', () => {
    const branch = (id: string, y: number) =>
      edge(id, {
        kind: 'elbow',
        trunk: 'shared',
        points: [
          { x: -32, y: 50 },
          { x: 50, y: 50 },
          { x: 50, y },
        ],
      });
    const edges = [branch('b', 132), branch('a', -32)];
    const groups = [frame(scope.id, box)];
    const hits = frameCrossings(drawing(edges, groups), [scope]);
    expect(hits).toEqual([
      { edgeId: 'a', groupId: scope.id, kind: 'scope', x: 0, y: 50 },
      { edgeId: 'a', groupId: scope.id, kind: 'scope', x: 50, y: 0 },
      { edgeId: 'b', groupId: scope.id, kind: 'scope', x: 50, y: 100 },
    ]);
    expect(frameCrossings(drawing([edges.at(1)!, edges.at(0)!], groups), [scope])).toEqual(hits);
  });

  it('does not paint duplicate markers when a route retraces a rail', () => {
    const start = { x: -32, y: 52 };
    const hits = contacts({ kind: 'elbow', points: [start, { x: 132, y: 52 }, start] });
    expect(hits.map(({ x, y }) => [x, y])).toEqual([
      [0, 52],
      [100, 52],
    ]);
  });

  it('only visits drawn scope and network frames, independent of node membership or input order', () => {
    const groups: readonly GraphGroup[] = [
      scope,
      { id: 'net', label: 'Net', kind: 'network', parentId: scope.id },
      { id: 'plain', label: 'Plain' },
      { id: 'other', label: 'Other', kind: 'custom' },
      { id: 'site', label: 'Site', kind: 'placement' },
      { id: 'owner', label: 'Owner', kind: 'ownership' },
      { id: 'closed', label: 'Closed', kind: 'scope', collapsed: true },
    ];
    const frames = [
      frame(scope.id, box),
      frame('net', { x0: 20, x1: 80, y0: 20, y1: 80 }, 1),
      ...['plain', 'other', 'site', 'owner', 'unknown'].map((id) => frame(id, box)),
    ];
    const edges = [
      edge('through', {
        kind: 'straight',
        points: [
          { x: -10, y: 50 },
          { x: 110, y: 50 },
        ],
      }),
      edge('inside', {
        kind: 'straight',
        points: [
          { x: 40, y: 40 },
          { x: 60, y: 60 },
        ],
      }),
    ];
    const hits = frameCrossings(drawing(edges, frames), groups);
    expect(hits.map(({ groupId, kind, x }) => [groupId, kind, x])).toEqual([
      ['frame', 'scope', 0],
      ['frame', 'scope', 100],
      ['net', 'network', 20],
      ['net', 'network', 80],
    ]);
    expect(frameCrossings(drawing(edges, [...frames].reverse()), [...groups].reverse())).toEqual(
      hits,
    );
    expect(frameCrossings(drawing(edges, []), groups)).toEqual([]);
  });

  it.each(['right', 'down'] as const)(
    'follows the original %s flow through both nested frames',
    (direction) => {
      const groups: readonly GraphGroup[] = [
        { ...scope, arrange: 'aligned' },
        { id: 'inner', label: 'Inner', parentId: scope.id, kind: 'network' },
      ];
      const model = buildModel(
        [
          { id: 'a', label: 'A', kind: 'item', step: 1, state: 'present', groupId: 'inner' },
          { id: 'b', label: 'B', kind: 'item', step: 1, state: 'present' },
        ],
        [{ id: 'out', from: 'a', to: 'b', state: 'present', role: 'flow' }],
        undefined,
        false,
      );
      const layout = layoutGraph(model, 'flow', 0, undefined, { direction, groups });
      const hits = frameCrossings(layout, groups);
      expect(hits.map(({ groupId }) => groupId)).toEqual([scope.id, 'inner']);
      const line = pathPolyline(layout.edges.at(0)!.route.path);
      for (const { x, y, groupId } of hits) {
        const bounds = layout.groups!.find(({ id }) => id === groupId)!.box;
        const cx = Math.max(bounds.x0 + 8, Math.min(x, bounds.x1 - 8));
        const cy = Math.max(bounds.y0 + 8, Math.min(y, bounds.y1 - 8));
        expect(Math.hypot(x - cx, y - cy)).toBeCloseTo(8, 6);
        expect(
          line.some((point, i) => {
            const next = line.at(i + 1);
            return (
              next !== undefined &&
              distanceToSegmentSquared(x, y, point.x, point.y, next.x, next.y) <= 0.25 ** 2
            );
          }),
        ).toBe(true);
      }
    },
  );
});
