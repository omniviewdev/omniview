import { describe, expect, it } from 'vitest';
import type { GraphPoint, GraphRect, GraphScenePath } from './engine';
import { graphScenarios } from './exampleGraphs';
import { layoutGraph, type FlowOptions, type GraphLayout } from './layout';
import { buildModel } from './model';
import { pathPoint, pathPolyline } from './path';
import { routeFlow } from './route';
import { buildScene } from './scene';
import { shapeGraph } from './shape';
import type { CanvasEdge, CanvasNode, GraphGroup } from './types';

const EPS = 1e-6;

const node = (id: string, more: Partial<CanvasNode> = {}): CanvasNode => ({
  id,
  kind: 'item',
  label: id,
  step: 1,
  state: 'present',
  ...more,
});
const line = (
  from: string,
  to: string,
  role: CanvasEdge['role'] = 'flow',
  id = `${from}>${to}`,
): CanvasEdge => ({ id, from, to, role, state: 'present' });

function layOut(
  nodes: readonly CanvasNode[],
  edges: readonly CanvasEdge[],
  options: FlowOptions,
): GraphLayout {
  return layoutGraph(buildModel(nodes, edges, undefined, false), 'flow', 0, undefined, options);
}

function pathOf(layout: GraphLayout, id: string): GraphScenePath {
  const edge = layout.edges.find((edge) => edge.id === id);
  if (edge === undefined) {
    throw new Error(`Missing route for ${id}`);
  }

  return edge.route.path;
}

/** Clip the segment parameter to the open interior on both axes. Touching a box edge is not cutting it. */
function cutsBox(a: GraphPoint, b: GraphPoint, box: GraphRect): boolean {
  const x0 = box.x0 + EPS;
  const x1 = box.x1 - EPS;
  const y0 = box.y0 + EPS;
  const y1 = box.y1 - EPS;
  if (
    Math.max(a.x, b.x) <= x0 ||
    Math.min(a.x, b.x) >= x1 ||
    Math.max(a.y, b.y) <= y0 ||
    Math.min(a.y, b.y) >= y1
  ) {
    return false;
  }

  const dx = b.x - a.x;
  const dy = b.y - a.y;
  const tx0 = dx === 0 ? -Infinity : ((dx > 0 ? x0 : x1) - a.x) / dx;
  const tx1 = dx === 0 ? Infinity : ((dx > 0 ? x1 : x0) - a.x) / dx;
  const ty0 = dy === 0 ? -Infinity : ((dy > 0 ? y0 : y1) - a.y) / dy;
  const ty1 = dy === 0 ? Infinity : ((dy > 0 ? y1 : y0) - a.y) / dy;
  return Math.max(0, tx0, ty0) < Math.min(1, tx1, ty1);
}

function expectClearSpine(layout: GraphLayout, edges: readonly CanvasEdge[]): void {
  const input = new Map(edges.map((edge) => [edge.id, edge]));
  expect(layout.edges.map(({ id }) => id).sort()).toEqual(edges.map(({ id }) => id).sort());
  for (const { id, from, to, route } of layout.edges) {
    const { role } = input.get(id)!;
    if (role !== 'hierarchy' && role !== 'flow') {
      continue;
    }

    const points = pathPolyline(route.path);
    if (
      points.length < 2 ||
      points.some(({ x, y }) => !Number.isFinite(x) || !Number.isFinite(y))
    ) {
      throw new Error(`${id} has no drawable path`);
    }

    for (let i = 1; i < points.length; i += 1) {
      const a = points.at(i - 1)!;
      const b = points.at(i)!;
      for (const obstacle of layout.nodes) {
        if (obstacle.id !== from && obstacle.id !== to && cutsBox(a, b, obstacle.box)) {
          throw new Error(
            `${id} cuts ${obstacle.id} between (${a.x}, ${a.y}) and (${b.x}, ${b.y})`,
          );
        }
      }
    }
  }
}

function expectPort(point: GraphPoint, box: GraphRect): void {
  expect(point.x).toBeGreaterThanOrEqual(box.x0 - EPS);
  expect(point.x).toBeLessThanOrEqual(box.x1 + EPS);
  expect(point.y).toBeGreaterThanOrEqual(box.y0 - EPS);
  expect(
    Math.min(
      Math.abs(point.x - box.x0),
      Math.abs(point.x - box.x1),
      Math.abs(point.y - box.y0),
      Math.abs(point.y - box.y1),
    ),
  ).toBeLessThan(EPS);
}

describe.each(['right', 'down'] as const)('flow routing, direction %s', (direction) => {
  const { main, cross, start, end, low, high } =
    direction === 'right'
      ? ({ main: 'x', cross: 'y', start: 'x0', end: 'x1', low: 'y0', high: 'y1' } as const)
      : ({ main: 'y', cross: 'x', start: 'y0', end: 'y1', low: 'x0', high: 'x1' } as const);
  const wideAcross = direction === 'right' ? 0.1 : 24;
  const narrowAcross = direction === 'right' ? 4 : 0.25;

  for (const [name, make] of Object.entries(graphScenarios)) {
    it(`${name}: routes every shaped spine line clear of unrelated boxes`, () => {
      const { nodes, edges, groups, bundles } = shapeGraph(make());
      const layout = layOut(nodes, edges, { direction, groups, bundles });
      expectClearSpine(layout, edges);
    });
  }

  it('shares the trunk and the owning port for both a fan-out and a fan-in', () => {
    const nodes = ['root', 'leaf-a', 'leaf-b', 'branch-a', 'branch-b', 'sink'].map((id) =>
      node(id),
    );
    const edges = [
      line('root', 'leaf-a', 'hierarchy'),
      line('root', 'leaf-b', 'hierarchy'),
      line('branch-a', 'sink'),
      line('branch-b', 'sink'),
    ];
    const model = buildModel(nodes, edges, undefined, false);
    const layout = layoutGraph(model, 'flow', 0, undefined, {
      direction,
      groups: [],
      aspect: wideAcross,
    });
    const fanOut = pathOf(layout, 'root>leaf-a');
    const otherLeaf = pathOf(layout, 'root>leaf-b');
    const fanIn = pathOf(layout, 'branch-a>sink');
    const otherBranch = pathOf(layout, 'branch-b>sink');
    expect(fanOut.kind).toBe('elbow');
    expect(fanIn.kind).toBe('elbow');
    expect(fanOut.trunk).toEqual(expect.any(String));
    expect(fanIn.trunk).toEqual(expect.any(String));
    expect(fanOut.trunk).not.toBe(fanIn.trunk);
    expect(otherLeaf.trunk).toBe(fanOut.trunk);
    expect(otherBranch.trunk).toBe(fanIn.trunk);
    expect(otherLeaf.points.slice(0, 2)).toEqual(fanOut.points.slice(0, 2));
    expect(otherBranch.points.at(-1)).toEqual(fanIn.points.at(-1));
    expectClearSpine(layout, edges);

    const scene = buildScene(model, layout, {}, new Map(), String);
    expect(scene.edges.find(({ id }) => id === 'root>leaf-a')!.arrow).toBeUndefined();
    expect(scene.edges.find(({ id }) => id === 'branch-a>sink')!.arrow?.at(0)).toEqual(
      fanIn.points.at(-1),
    );
  });

  it('orders distinct ports on both faces by the opposite node, not by edge ID', () => {
    const entries = ['entry-a', 'entry-b', 'entry-c'];
    const exits = ['exit-a', 'exit-b', 'exit-c'];
    const nodes = [
      ...entries.map((id) => node(id, { tier: 0 })),
      node('hub', { tier: 1 }),
      ...exits.map((id) => node(id, { tier: 2 })),
    ];
    const edges = [
      ...entries.map((id, i) => line(id, 'hub', 'reference', `in-${entries.length - i}`)),
      ...exits.map((id, i) => line('hub', id, 'reference', `out-${exits.length - i}`)),
    ];
    const lanes = [
      { tier: 0, label: 'Entry' },
      { tier: 1, label: 'Middle' },
      { tier: 2, label: 'Exit' },
    ];
    const layout = layOut(nodes, edges, { direction, groups: [], lanes, aspect: wideAcross });
    const hub = layout.byId.get('hub')!;
    for (const [prefix, partners, at, face] of [
      ['in', entries, -1, start],
      ['out', exits, 0, end],
    ] as const) {
      const ordered = partners
        .map((id, i) => {
          const path = pathOf(layout, `${prefix}-${partners.length - i}`);
          expect(path.kind).toBe('curve');
          const port = path.points.at(at)!;
          expectPort(port, hub.box);
          expect(port[main]).toBeCloseTo(hub.box[face]);
          return { otherCross: layout.byId.get(id)![cross], portCross: port[cross] };
        })
        .sort((a, b) => a.otherCross - b.otherCross);

      for (let i = 1; i < ordered.length; i += 1) {
        expect(ordered.at(i)!.portCross).toBeGreaterThan(ordered.at(i - 1)!.portCross);
      }
    }
  });

  it('bows a same-rank placement line around the card in its way', () => {
    const nodes = ['a', 'middle', 'z'].map((id) => node(id));
    const edges = [line('a', 'z', 'placement')];
    const layout = layOut(nodes, edges, { direction, groups: [], aspect: wideAcross });
    const obstacle = layout.byId.get('middle')!;
    expect(obstacle[cross]).toBeGreaterThan(layout.byId.get('a')![cross]);
    expect(obstacle[cross]).toBeLessThan(layout.byId.get('z')![cross]);
    const path = pathOf(layout, 'a>z');
    expect(path.kind).toBe('curve');
    const points = pathPolyline(path);
    expect(
      points.some(
        (point) => point[main] < obstacle.box[start] - EPS || point[main] > obstacle.box[end] + EPS,
      ),
    ).toBe(true);
    expect(points.some((b, i) => i > 0 && cutsBox(points.at(i - 1)!, b, obstacle.box))).toBe(false);
  });

  it('takes long and back edges past intermediate ranks without reversing their arrows', () => {
    const nodes = ['a', 'b', 'c', 'd'].map((id) => node(id));
    const edges = [line('a', 'b'), line('b', 'c'), line('c', 'd'), line('a', 'd'), line('d', 'a')];
    const layout = layOut(nodes, edges, { direction, groups: [] });
    expect(layout.flow!.reversed).toEqual(new Set(['d>a']));
    const middle = layout.flow!.bands.slice(1, -1);
    expect(middle.map(({ rank }) => rank)).toEqual([1, 2]);
    for (const [from, to] of [
      ['a', 'd'],
      ['d', 'a'],
    ] as const) {
      const id = `${from}>${to}`;
      const { route } = layout.edges.find((edge) => edge.id === id)!;
      expect(route.path.kind).toBe('elbow');
      expectPort(route.path.points.at(0)!, layout.byId.get(from)!.box);
      expectPort(route.path.points.at(-1)!, layout.byId.get(to)!.box);
      expect(route.arrow.at(0)).toEqual(route.path.points.at(-1));
      for (const band of middle) {
        const crossesBand = route.path.points.some((b, i, points) => {
          if (i === 0) {
            return false;
          }

          const a = points.at(i - 1)!;
          return (
            Math.abs(a[cross] - b[cross]) < EPS &&
            Math.min(a[main], b[main]) <= band.start + EPS &&
            Math.max(a[main], b[main]) >= band.end - EPS
          );
        });
        expect(crossesBand, `${id} traverses rank ${band.rank}`).toBe(true);
      }
    }

    expectClearSpine(layout, edges);
  });

  it('keeps a self-loop outside the card with two trailing ports', () => {
    const item = node('item');
    const layout = layOut([item], [line(item.id, item.id)], { direction, groups: [] });
    const path = pathOf(layout, 'item>item');
    const placed = layout.byId.get(item.id)!;
    const from = path.points.at(0)!;
    const to = path.points.at(-1)!;
    expect(path.kind).toBe('curve');
    expect(from).not.toEqual(to);
    for (const point of [from, to]) {
      expectPort(point, placed.box);
      expect(point[main]).toBeGreaterThan(placed[main]);
    }

    const points = pathPolyline(path);
    expect(points.some((point) => point[main] > placed.box[end] + EPS)).toBe(true);
    expect(points.some((b, i) => i > 0 && cutsBox(points.at(i - 1)!, b, placed.box))).toBe(false);
  });

  it('gives each of several self-loops on one card its own enclosing path', () => {
    const item = node('item');
    const alone = pathOf(
      layOut([item], [line(item.id, item.id, 'flow', 'a')], { direction, groups: [] }),
      'a',
    );
    const layout = layOut(
      [item],
      [
        line(item.id, item.id, 'flow', 'a'),
        { ...line(item.id, item.id, 'flow', 'b'), state: 'removed' },
      ],
      { direction, groups: [] },
    );
    const first = pathOf(layout, 'a');
    const second = pathOf(layout, 'b');
    expect(first).toEqual(alone);
    expect(second.points).not.toEqual(first.points);
    const reach = (path: GraphScenePath) =>
      Math.max(...pathPolyline(path).map((point) => point[main]));
    expect(reach(second)).toBeGreaterThan(reach(first));
  });

  it('keeps every endpoint of five nested self-loops on the card face', () => {
    const item = node('item');
    const ids = ['a', 'b', 'c', 'd', 'e'];
    const layout = layOut(
      [item],
      ids.map((id) => line(item.id, item.id, 'flow', id)),
      { direction, groups: [] },
    );
    const { box } = layout.byId.get(item.id)!;
    const paths = ids.map((id) => pathOf(layout, id));
    for (const path of paths) {
      expectPort(path.points.at(0)!, box);
      expectPort(path.points.at(-1)!, box);
    }

    const reach = paths.map((path) => Math.max(...pathPolyline(path).map((point) => point[main])));
    expect(new Set(reach.map((value) => value.toFixed(3))).size).toBe(ids.length);
  });

  it('attaches a dot self-loop to its circle, not to the label room', () => {
    const dot = node('dot', { form: 'dot', label: 'a-long-dot-label-of-26-chars' });
    const layout = layOut([dot], [line(dot.id, dot.id)], { direction, groups: [] });
    const placed = layout.byId.get(dot.id)!;
    expect(placed.box.x1 - placed.x).toBeGreaterThan(100);
    const path = pathOf(layout, 'dot>dot');
    for (const point of [path.points.at(0)!, path.points.at(-1)!]) {
      expect(Math.hypot(point.x - placed.x, point.y - placed.y)).toBeCloseTo(18, 6);
    }
  });

  it('routes a reference around a whole row of cards when each single-side detour hits a sibling', () => {
    const nodes = ['a', 'b1', 'b2', 'b3', 't'].map((id) => node(id));
    const edges = [
      line('a', 'b1', 'flow', 'a1'),
      line('a', 'b2', 'flow', 'a2'),
      line('a', 'b3', 'flow', 'a3'),
      line('b2', 't', 'flow', 'z'),
      line('a', 't', 'reference', 'm'),
    ];
    const layout = layOut(nodes, edges, { direction, groups: [], aspect: 4 });
    const row = ['b1', 'b2', 'b3'].map((id) => layout.byId.get(id)!);
    expect(new Set(row.map((card) => card[main])).size).toBe(1);
    const points = pathPolyline(pathOf(layout, 'm'));
    for (const card of row) {
      expect(points.some((b, i) => i > 0 && cutsBox(points.at(i - 1)!, b, card.box))).toBe(false);
    }
  });

  it('meets a dot at its circle, not at the label room around it', () => {
    const nodes = [
      node('start'),
      node('dot', { form: 'dot', label: 'a-long-dot-label-of-26-chars' }),
    ];
    const layout = layOut(nodes, [line('start', 'dot')], { direction, groups: [] });
    const placed = layout.byId.get('dot')!;
    const path = pathOf(layout, 'start>dot');
    const end = path.points.at(-1)!;
    expect(placed.box.x0).toBeLessThan(placed.x - 100);
    expect(end[main]).toBeCloseTo(placed[main] - 18, 6);
    expect(Math.abs(end[cross] - placed[cross])).toBeLessThanOrEqual(18);
  });

  it('keeps reciprocal connections distinguishable with arrowheads on opposite cards', () => {
    const nodes = [node('a'), node('b')];
    const edges = [line('a', 'b'), line('b', 'a')];
    const model = buildModel(nodes, edges, undefined, false);
    const layout = layoutGraph(model, 'flow', 0, undefined, { direction, groups: [] });
    const scene = buildScene(model, layout, {}, new Map(), String);
    expect(scene.edges.map(({ id }) => id).sort()).toEqual(['a>b', 'b>a']);
    for (const { id, from, to, path, arrow } of scene.edges) {
      expectPort(path.points.at(0)!, layout.byId.get(from)!.box);
      expectPort(path.points.at(-1)!, layout.byId.get(to)!.box);
      expect(arrow?.at(0), id).toEqual(path.points.at(-1));
    }

    const forward = pathOf(layout, 'a>b');
    const backward = pathOf(layout, 'b>a');
    const separate = [0.25, 0.5, 0.75].some((share) => {
      const a = pathPoint(forward, share);
      const b = pathPoint(backward, 1 - share);
      return Math.hypot(a.x - b.x, a.y - b.y) > EPS;
    });
    expect(separate).toBe(true);
    expectClearSpine(layout, edges);
  });

  it('routes across packed frames whose physical order differs from their rank order', () => {
    const groups = [
      { id: 'first', label: 'First', arrange: 'packed' },
      { id: 'second', label: 'Second', arrange: 'packed' },
    ] as const;
    const nodes = [
      node('a', { groupId: 'first' }),
      node('b', { groupId: 'first' }),
      node('u', { groupId: 'second' }),
      node('v', { groupId: 'second' }),
    ];
    const edges = [line('a', 'b'), line('u', 'v'), line('v', 'a')];
    const layout = layOut(nodes, edges, {
      direction,
      groups,
      aspect: direction === 'right' ? 20 : 0.05,
    });
    expect(layout.flow!.rank.get('v')!).toBeLessThan(layout.flow!.rank.get('a')!);
    expect(layout.byId.get('v')![main]).toBeGreaterThan(layout.byId.get('a')![main]);
    expectClearSpine(layout, edges);
  });

  it('reaches children on later wrapped rows without running through earlier rows', () => {
    const leaves = Array.from({ length: 18 }, (_, i) => node(`leaf-${i}`));
    const edges = leaves.map(({ id }) => line('root', id));
    const layout = layOut([node('root'), ...leaves], edges, {
      direction,
      groups: [],
      aspect: narrowAcross,
    });
    expect(new Set(leaves.map(({ id }) => layout.flow!.rank.get(id)))).toEqual(new Set([1]));
    expect(new Set(leaves.map(({ id }) => layout.byId.get(id)![main])).size).toBeGreaterThan(1);
    expectClearSpine(layout, edges);
  });

  it('carries the number of original bundled connections on the one drawn path', () => {
    const shaped = shapeGraph({
      nodes: ['a', 'b', 'c'].map((id) => node(id)),
      edges: [
        line('a', 'b', 'flow', 'first'),
        line('a', 'b', 'flow', 'second'),
        line('a', 'b', 'flow', 'third'),
        line('a', 'c'),
      ],
    });
    const { nodes, edges, groups, bundles } = shaped;
    const model = buildModel(nodes, edges, undefined, false);
    const layout = layoutGraph(model, 'flow', 0, undefined, { direction, groups, bundles });
    const scene = buildScene(model, layout, {}, new Map(), String);
    expect(scene.edges.map(({ to, path }) => [to, path.count ?? 1]).sort()).toEqual([
      ['b', 3],
      ['c', 1],
    ]);
  });

  it('widens a congested gap and gives its overlapping rails at least 8 px of separation', () => {
    const groups: readonly GraphGroup[] = [
      { id: 'first', label: 'First', arrange: 'aligned' },
      { id: 'second', label: 'Second', arrange: 'aligned' },
    ];
    const sources = Array.from({ length: 14 }, (_, i) =>
      node(`source-${i}`, { groupId: 'first', tier: 0 }),
    );
    const targets = Array.from({ length: 14 }, (_, i) =>
      node(`target-${i}`, { groupId: 'second', tier: 1 }),
    );
    const anchors = [
      node('first-anchor', { groupId: 'first', tier: 1 }),
      node('second-anchor', { groupId: 'second', tier: 0 }),
    ];
    const nodes = [...sources, ...targets, ...anchors];
    const edges = sources.map(({ id }, i) => line(id, targets.at(i)!.id));
    const lanes = [
      { tier: 0, label: 'First' },
      { tier: 1, label: 'Second' },
    ];
    const options = { direction, groups, lanes, aspect: wideAcross };
    const light = layOut(nodes, edges.slice(0, 1), options);
    const crowded = layOut(nodes, edges, options);
    const lightGap = light.flow!.bands.at(1)!.start - light.flow!.bands.at(0)!.end;
    const gapStart = crowded.flow!.bands.at(0)!.end;
    const gapEnd = crowded.flow!.bands.at(1)!.start;
    expect(gapEnd - gapStart).toBeGreaterThan(lightGap);

    const first = crowded.groups!.at(0)!.box;
    const second = crowded.groups!.at(1)!.box;
    expect(first[high]).toBeLessThanOrEqual(second[low]);
    const across = (first[high] + second[low]) / 2;
    const tracks = edges
      .map(({ id, from, to }) => {
        const { points } = pathOf(crowded, id);
        expectPort(points.at(0)!, crowded.byId.get(from)!.box);
        expectPort(points.at(-1)!, crowded.byId.get(to)!.box);
        const rail = points.find((b, i) => {
          if (i === 0) {
            return false;
          }

          const a = points.at(i - 1)!;
          return (
            a[main] === b[main] &&
            b[main] > gapStart &&
            b[main] < gapEnd &&
            Math.min(a[cross], b[cross]) < across &&
            Math.max(a[cross], b[cross]) > across
          );
        });
        if (rail === undefined) {
          throw new Error(`${id} has no rail in the widened gap`);
        }

        return rail[main];
      })
      .sort((a, b) => a - b);

    for (let i = 1; i < tracks.length; i += 1) {
      expect(tracks.at(i)! - tracks.at(i - 1)!).toBeGreaterThanOrEqual(8 - EPS);
    }

    expectClearSpine(crowded, edges);
  });

  it('reopens a failed curve track, then the original curve at a fractional clearance boundary', () => {
    const edges = [line('a', 'z', 'reference')];
    const options = {
      direction,
      groups: [],
      lanes: [
        { tier: 0, label: 'Start' },
        { tier: 1, label: 'Middle' },
        { tier: 2, label: 'End' },
      ],
    };
    const layout = layOut(
      [
        node('a', { tier: 0 }),
        node('first', { tier: 1 }),
        node('second', { tier: 1 }),
        node('z', { tier: 2 }),
      ],
      edges,
      options,
    );
    const placed = (id: string, along: number, across: number) => {
      const x = direction === 'right' ? along : across;
      const y = direction === 'right' ? across : along;
      return {
        ...layout.byId.get(id)!,
        x,
        y,
        box: { x0: x - 16, y0: y - 16, x1: x + 16, y1: y + 16 },
      };
    };

    // (31.8 + 1) - 1 rounds below 31.8. The open boundary belongs to the
    // obstacle, so a line at 31.8 + 1 must still take the direct route.
    const centre = 31.8 + 1;
    const drawing = (face: number, second: number) => {
      const cards = [
        placed('a', 24, centre),
        placed('first', 100, face - 16),
        placed('second', 200, second),
        placed('z', 376, centre),
      ];
      return {
        edges,
        options,
        flow: layout.flow!,
        byId: new Map(cards.map((card) => [card.id, card])),
      };
    };

    const tangent = drawing(31.8, 62);
    const direct = routeFlow(tangent);
    expect(direct.routes.get('a>z')!.path.points.at(1)![cross]).toBe(centre);

    // The first card blocks the line, the second only its nearer alternative.
    const blocked = drawing(31.81, 62);
    const far = routeFlow(blocked, direct);
    expect(far.routes).toEqual(routeFlow(blocked).routes);
    expect(far.routes.get('a>z')!.path.points.at(1)![cross]).toBeLessThan(centre);

    const reopened = drawing(31.81, 106);
    const near = routeFlow(reopened, far);
    expect(near.routes).toEqual(routeFlow(reopened).routes);
    expect(near.routes.get('a>z')!.path.points.at(1)![cross]).toBeGreaterThan(centre);

    const clear = drawing(31.8, 106);
    expect(routeFlow(clear, near).routes).toEqual(direct.routes);
  });
});
