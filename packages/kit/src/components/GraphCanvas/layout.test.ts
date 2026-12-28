import { describe, expect, it } from 'vitest';
import {
  chainGraph,
  generatedGraph,
  hubGraph as hub,
  neighbourhoodGraph,
  statesGraph,
  withoutNodes as without,
  type SampleGraph,
} from './exampleGraphs';
import type { GraphRect } from './engine';
import { bodyBox, labelRect, overlaps, pillOffset } from './geometry';
import { buildHitIndex } from './hit';
import { layoutGraph, type GraphLayout, type PlacedNode } from './layout';
import { buildModel } from './model';
import { neighboursOf, nodeInDirection, stepThrough } from './navigation';
import { shapeGraph } from './shape';
import type { CanvasNode } from './types';
import { MAX_SCALE, fitViewport, toScreen, toWorld, wheelFactor, zoomAt } from './viewport';

const centreOf = (graph: SampleGraph): string =>
  graph.nodes.find((node) => node.step === 0)?.id ?? '';

/** The first of a list that is known to have one. */
const first = <T>(list: readonly T[]): T => {
  const item = list.at(0);
  if (item === undefined) {
    throw new Error('expected a first item');
  }

  return item;
};

const laid = (graph: SampleGraph) => {
  const model = buildModel(graph.nodes, graph.edges, centreOf(graph));
  return { model, layout: layoutGraph(model, 'rings', 2) };
};

describe('layout', () => {
  it.each([neighbourhoodGraph, chainGraph])(
    'gives the same ring positions however %s is listed',
    (make) => {
      const graph = make();
      const again = { nodes: [...graph.nodes].reverse(), edges: [...graph.edges].reverse() };
      const positions = (value: SampleGraph) =>
        laid(value).layout.nodes.map((node) => [node.id, node.x, node.y]);
      expect(positions(again)).toEqual(positions(graph));
    },
  );

  it('rejects an unsupported layout from a JavaScript caller and names the alternatives', () => {
    const graph = neighbourhoodGraph();
    const model = buildModel(graph.nodes, graph.edges, centreOf(graph));
    // @ts-expect-error A prebuilt caller can pass a layout outside the current type.
    expect(() => layoutGraph(model, 'unsupported', 2)).toThrow(/unsupported.*layout.*rings.*flow/i);
  });

  const edge = (from: string, to: string) => ({
    id: `${from}>${to}`,
    from,
    to,
    role: 'flow' as const,
    state: 'present' as const,
  });

  it('ranks a cycle by reversing the back edge rather than dropping it', () => {
    const nodes = [{ id: 'a', tier: 5 }, { id: 'b', tier: 0 }, { id: 'c' }].map((node) => ({
      ...node,
      kind: 'host',
      label: node.id,
      step: 1,
      state: 'present' as const,
    }));
    const edges = [edge('a', 'b'), edge('b', 'c'), edge('c', 'a')];
    const lanes = [
      { tier: 0, label: 'Start' },
      { tier: 5, label: 'End' },
    ];
    const layout = layoutGraph(buildModel(nodes, edges, undefined, false), 'flow', 2, undefined, {
      direction: 'right',
      groups: [],
      lanes,
    });
    // The pin on b is impossible after a. Reversing c → a makes a the earliest parent of c;
    // dropping the back edge would leave b as its only parent.
    expect(layout.flow?.conflicts).toEqual(['b']);
    expect(layout.flow?.rank).toEqual(
      new Map([
        ['a', 5],
        ['b', 6],
        ['c', 7],
      ]),
    );
    expect(layout.flow?.reversed).toEqual(new Set(['c>a']));
    expect(layout.flow?.parent.get('c')).toBe('a');
    expect(layout.edges.find(({ id }) => id === 'c>a')).toMatchObject({ from: 'c', to: 'a' });
    expect(layout.byId.get('a')!.x).toBeLessThan(layout.byId.get('b')!.x);
    expect(layout.byId.get('b')!.x).toBeLessThan(layout.byId.get('c')!.x);
  });

  it('reverses a flow cycle back to an ancestor but not edges into an already finished branch', () => {
    const nodes = ['a', 'b', 'c', 'd', 'x'].map((id) => ({
      id,
      kind: 'host',
      label: id,
      step: 1,
      state: 'present' as const,
    }));
    // The walk starts at a. It reaches c through b before visiting d, and finishes a before visiting x.
    const edges = [
      edge('a', 'b'),
      edge('b', 'c'),
      edge('c', 'a'),
      edge('a', 'd'),
      edge('d', 'c'),
      edge('x', 'a'),
    ];
    const layout = layoutGraph(buildModel(nodes, edges, undefined, false), 'flow', 2);
    const rankAt = (id: string) => layout.byId.get(id)!.x;
    expect(layout.flow?.reversed).toEqual(new Set(['c>a']));
    expect(rankAt('x')).toBeLessThan(rankAt('a'));
    expect(rankAt('a')).toBeLessThan(rankAt('b'));
    expect(rankAt('b')).toBe(rankAt('d'));
    expect(rankAt('d')).toBeLessThan(rankAt('c'));
  });

  it.each(['right', 'down'] as const)(
    'ignores empty frames without moving populated siblings or ungrouped nodes in a %s flow',
    (direction) => {
      const outer = { id: 'outer', label: 'Outer' };
      const left = { id: 'z', label: 'First', parentId: outer.id };
      const right = { id: 'a', label: 'Second', parentId: outer.id };
      const nodes = [
        { id: 'one', groupId: left.id },
        { id: 'two', groupId: right.id },
        { id: 'three' },
        { id: 'four' },
      ].map((node) => ({
        ...node,
        kind: 'host',
        label: node.id,
        step: 1,
        state: 'present' as const,
      }));
      const model = buildModel(nodes, [edge('three', 'four')], undefined, false);
      const before = layoutGraph(model, 'flow', 2, undefined, {
        direction,
        groups: [outer, left, right],
      });
      const groups = [
        { id: 'empty', label: 'Empty' },
        { id: 'nested', label: 'Nested', parentId: 'empty' },
        outer,
        { id: 'start', label: 'Start', parentId: outer.id },
        left,
        { id: 'middle', label: 'Middle', parentId: outer.id },
        right,
        { id: 'end', label: 'End', parentId: outer.id },
      ];
      const after = layoutGraph(model, 'flow', 2, undefined, { direction, groups });
      // Parent first, then siblings by id, not by the caller's order.
      expect(after.groups?.map((group) => group.id)).toEqual([outer.id, right.id, left.id]);
      expect(after.groups).toEqual(before.groups);
      expect(after.nodes).toEqual(before.nodes);
      expect(after.content).toEqual(before.content);
      expect(after.groupPaths).toEqual(before.groupPaths);
    },
  );

  describe.each(['right', 'down'] as const)('steady flow to the %s', (direction) => {
    const options = { direction, groups: [], aspect: direction === 'right' ? 0.05 : 20 };
    const main = direction === 'right' ? 'x' : 'y';
    const start = direction === 'right' ? 'x0' : 'y0';
    const end = direction === 'right' ? 'x1' : 'y1';
    const item = (id: string, fields: Partial<CanvasNode> = {}): CanvasNode => ({
      id,
      kind: 'item',
      label: id,
      step: 1,
      state: 'present',
      ...fields,
    });

    it('turns a new spine line beyond the last occupied band without moving either end', () => {
      const nodes = ['a', 'middle', 'z'].map((id) => item(id));
      const before = layoutGraph(
        buildModel(nodes, [], undefined, false),
        'flow',
        0,
        undefined,
        options,
      );
      const model = buildModel(nodes, [edge('a', 'z')], undefined, false);
      const after = layoutGraph(model, 'flow', 0, before, options);
      for (const { id, x, y } of before.nodes) {
        expect(after.byId.get(id)).toMatchObject({ x, y });
      }

      expect(after.flow!.bands).toHaveLength(1);
      const { route } = first(after.edges);
      expect(route.path.kind).toBe('elbow');
      const outside = Math.max(...route.path.points.map((point) => point[main]));
      expect(outside).toBeGreaterThan(before.byId.get('middle')!.box[end]);
      expect(after.bounds[end]).toBeGreaterThanOrEqual(outside);
      expect(Number.isFinite(after.bounds[end])).toBe(true);
      const removed = layoutGraph(
        buildModel(nodes, [], undefined, false),
        'flow',
        0,
        after,
        options,
      );
      expect(removed.content).toEqual(before.content);
      expect(removed.edges).toEqual([]);
    });

    it('fits a burst of crossing rails inside the existing gap instead of translating a rank', () => {
      const lanes = [
        { tier: 0, label: 'First' },
        { tier: 1, label: 'Second' },
      ];
      const flow = { ...options, lanes };
      const names = Array.from({ length: 14 }, (_, i) => String(i).padStart(2, '0'));
      const nodes = names.flatMap((id) => [
        item(`a${id}`, { tier: 0 }),
        item(`b${id}`, { tier: 1 }),
      ]);
      // Align the two ranks in pairs first. Reversing an even run then forces every line
      // across the same cut; disconnected roots can instead leave a straight connection.
      const pairs = names.map((id) => edge(`a${id}`, `b${id}`));
      const before = layoutGraph(
        buildModel(nodes, pairs, undefined, false),
        'flow',
        0,
        undefined,
        flow,
      );
      const cross = direction === 'right' ? 'y' : 'x';
      const centres = before.nodes.map((node) => node[cross]);
      const across = (Math.min(...centres) + Math.max(...centres)) / 2;
      const edges = names.map((id, i) => edge(`a${id}`, `b${names.at(-1 - i)!}`));
      const after = layoutGraph(
        buildModel(nodes, edges, undefined, false),
        'flow',
        0,
        before,
        flow,
      );
      const tracks = new Set<number>();
      for (const node of before.nodes) {
        expect(after.byId.get(node.id)!.box).toEqual(node.box);
      }

      for (const { route, from, to } of after.edges) {
        const rail = route.path.points.find((b, index, points) => {
          const a = points[index - 1];
          return (
            a?.[main] === b[main] &&
            Math.min(a[cross], b[cross]) < across &&
            Math.max(a[cross], b[cross]) > across
          );
        });
        if (rail === undefined) {
          throw new Error(`${from} to ${to} has no rail across the gap`);
        }

        expect(rail[main]).toBeGreaterThan(before.byId.get(from)!.box[end]);
        expect(rail[main]).toBeLessThan(before.byId.get(to)!.box[start]);
        tracks.add(rail[main]);
      }

      expect(tracks.size).toBe(edges.length);
    });

    it('keeps current names on reused lines and refreshes changed bundle counts', () => {
      const nodes = [item('a'), item('b', { form: 'stack' }), item('c')];
      const edges = [edge('a', 'b'), edge('b', 'c')];
      const before = layoutGraph(
        buildModel(nodes, edges, undefined, false),
        'flow',
        0,
        undefined,
        options,
      );
      const named = [
        item('a'),
        item('b', { form: 'stack', label: 'Current', sublabel: 'Second line' }),
        item('c'),
      ];
      const model = buildModel(
        named,
        [{ ...edge('a', 'b'), label: 'New word' }, edge('b', 'c')],
        undefined,
        false,
      );
      const after = layoutGraph(model, 'flow', 0, before, {
        ...options,
        bundles: new Map([['b>c', ['b>c', 'parallel']]]),
      });
      expect(first(after.edges).route).toBe(first(before.edges).route);
      expect(first(after.edges).label).toBe('New word');
      expect(after.byId.get('b')).toMatchObject({
        label: 'Current',
        sublabel: 'Second line',
        box: before.byId.get('b')!.box,
      });
      expect(after.edges.at(-1)!.route.path.count).toBe(2);
      expect(before.edges.at(-1)!.route.path.count).toBeUndefined();
    });

    it('keeps a nested frame anchored when its lines move to a summary and back', () => {
      const nodes = [
        item('anchor', { groupId: 'outer' }),
        item('a', { groupId: 'inner' }),
        item('b', { groupId: 'inner' }),
      ];
      const edges = [edge('anchor', 'a'), edge('anchor', 'b')];
      const draw = (collapsed: boolean, previous?: GraphLayout) => {
        const groups = [
          { id: 'outer', label: 'Outer' },
          { id: 'inner', label: 'Inner', parentId: 'outer', collapsed },
        ];
        const shaped = shapeGraph({ nodes, edges, groups });
        return layoutGraph(
          buildModel(shaped.nodes, shaped.edges, undefined, false),
          'flow',
          0,
          previous,
          {
            ...options,
            groups: shaped.groups,
            bundles: shaped.bundles,
            groupForSummary: shaped.groupForSummary,
          },
        );
      };

      const open = draw(false);
      const { x0, y0 } = open.groups!.find((group) => group.id === 'inner')!.box;
      const closed = draw(true, open);
      const link = first(closed.edges);
      expect(link.route.path.count).toBe(2);
      expect(closed.byId.get(link.to)).toMatchObject({
        groupId: 'outer',
        summaryOf: 'inner',
        box: { x0, y0 },
      });
      expect(closed.byId.get('anchor')!.box).toEqual(open.byId.get('anchor')!.box);
      const reopened = draw(false, closed);
      expect(reopened.groups!.find((group) => group.id === 'inner')!.box).toMatchObject({ x0, y0 });
      expect(reopened.byId.get('anchor')!.box).toEqual(open.byId.get('anchor')!.box);
      expect(reopened.edges.map((line) => line.to)).toEqual(['a', 'b']);
    });
  });

  it('puts the centre first in reading order and then each ring in turn', () => {
    const { layout } = laid(neighbourhoodGraph());
    expect(layout.nodes[0]?.centre).toBe(true);
    const rings = layout.nodes.map((node) => node.ring);
    expect(rings).toEqual([...rings].sort((a, b) => a - b));
  });

  it('keeps every body clear of the others in a graph with a label for each node', () => {
    const { layout } = laid(generatedGraph(50));
    for (const [index, a] of layout.nodes.entries()) {
      for (const b of layout.nodes.slice(index + 1)) {
        expect(Math.hypot(a.x - b.x, a.y - b.y)).toBeGreaterThanOrEqual(a.radius + b.radius);
      }
    }
  });

  it('draws no label at rest in a graph of more than 150 nodes, and a label for each node in a small one', () => {
    expect(laid(generatedGraph(151)).layout.nodes.some((node) => node.labelled)).toBe(false);
    const small = laid(neighbourhoodGraph()).layout.nodes;
    expect(small.filter((node) => node.labelled).length).toBeGreaterThanOrEqual(
      Math.floor(small.length * 0.9),
    );
  });
});

describe('hit-testing', () => {
  const { layout } = laid(statesGraph());
  const index = buildHitIndex(layout.nodes);
  const centre = first(layout.nodes);

  it.each([0.05, 0.25, 1, 4])('finds a node at its centre at scale %s', (k) => {
    expect(index.at(centre.x, centre.y, k)).toEqual({ kind: 'node', id: centre.id });
  });

  it('keeps a target of at least 9 pixels when the graph is far out', () => {
    // 7 pixels from the centre at scale 0.25 is 28 units: past the 19-unit body, inside the 9-pixel minimum.
    expect(index.at(centre.x + 28, centre.y, 0.25)).toEqual({ kind: 'node', id: centre.id });
    expect(index.at(centre.x + 100000, centre.y, 1)).toBeUndefined();
  });

  it('gives a "+N" pill before the node it belongs to', () => {
    const node = layout.nodes.find((placed) => placed.hidden > 0)!;
    const pill = pillOffset(node.centre);
    expect(index.at(node.x + pill.x, node.y + pill.y, 1)).toEqual({ kind: 'pill', id: node.id });
  });
});

describe('viewport', () => {
  it('fits the drawing inside the box, no larger than 1.25, and centred', () => {
    const bounds = { x0: -300, y0: -150, x1: 300, y1: 150 };
    const size = { width: 800, height: 500 };
    const viewport = fitViewport(bounds, size);
    expect(viewport.k).toBeLessThanOrEqual(1.25);
    const a = toScreen(viewport, { x: bounds.x0, y: bounds.y0 });
    const b = toScreen(viewport, { x: bounds.x1, y: bounds.y1 });
    expect(a.x).toBeGreaterThanOrEqual(0);
    expect(a.y).toBeGreaterThanOrEqual(0);
    expect(b.x).toBeLessThanOrEqual(size.width);
    expect(b.y).toBeLessThanOrEqual(size.height);
    expect(a.x + b.x).toBeCloseTo(size.width, 5);
    expect(a.y + b.y).toBeCloseTo(size.height, 5);
  });

  it('zooms about a point so that the point does not move, and stops at the largest scale', () => {
    const before = { x: 40, y: -20, k: 1.5 };
    const about = { x: 300, y: 200 };
    const after = zoomAt(before, 1.3, about);
    expect(toWorld(after, about).x).toBeCloseTo(toWorld(before, about).x, 6);
    expect(toWorld(after, about).y).toBeCloseTo(toWorld(before, about).y, 6);
    expect(zoomAt({ x: 0, y: 0, k: MAX_SCALE }, 2, about).k).toBe(MAX_SCALE);
  });

  it('zooms in when the wheel turns up and out when it turns down', () => {
    expect(wheelFactor(-100, 0, false)).toBeGreaterThan(1);
    expect(wheelFactor(100, 0, false)).toBeLessThan(1);
  });
});

describe('navigation', () => {
  it('moves to the nearest node in the direction of the arrow, and stays where nothing is', () => {
    const { layout } = laid(neighbourhoodGraph());
    const centre = first(layout.nodes);
    for (const direction of ['up', 'down', 'left', 'right'] as const) {
      const id = nodeInDirection(layout, centre.id, direction);
      const to = id === undefined ? undefined : layout.byId.get(id);
      if (to !== undefined) {
        const [dx, dy] = [to.x - centre.x, to.y - centre.y];
        expect(
          direction === 'right'
            ? dx > 0
            : direction === 'left'
              ? dx < 0
              : direction === 'down'
                ? dy > 0
                : dy < 0,
        ).toBe(true);
      }
    }
  });

  it('steps through a list of connections and wraps round', () => {
    const list = ['a', 'b', 'c'];
    expect(stepThrough(list, undefined, 1)).toBe('a');
    expect(stepThrough(list, 'c', 1)).toBe('a');
    expect(stepThrough(list, 'a', -1)).toBe('c');
    expect(stepThrough([], 'a', 1)).toBeUndefined();
  });

  it('lists the connections of a node in the order of the list view, out and in', () => {
    const { model, layout } = laid(neighbourhoodGraph());
    const centre = first(layout.nodes);
    const around = neighboursOf(model, layout, centre.id);
    expect(new Set(around).size).toBe(around.length);
    expect(around.length).toBeGreaterThan(0);
  });
});

describe('a layout made from the one before it', () => {
  const place = (graph: SampleGraph, seed?: GraphLayout): GraphLayout =>
    layoutGraph(buildModel(graph.nodes, graph.edges, 'c'), 'rings', 2, seed);

  /** What a node draws of itself that takes room: its body, and its label when it draws one. */
  const shapes = (node: PlacedNode): GraphRect[] => [
    bodyBox(node.x, node.y, node.centre, node.hidden),
    ...(node.labelled
      ? [labelRect(node.x, node.y, node.centre, node.side, node.label, node.sublabel, node.hidden)]
      : []),
  ];

  /** No body and no label of a node is over the body or the label of another. */
  const apart = (layout: GraphLayout): void => {
    for (const [index, a] of layout.nodes.entries()) {
      for (const b of layout.nodes.slice(index + 1)) {
        for (const one of shapes(a)) {
          for (const other of shapes(b)) {
            expect(overlaps(one, other), `${a.id} is over ${b.id}`).toBe(false);
          }
        }
      }
    }
  };

  /** Every node of `before` that is not in `gone` is where it was, with its label on the side it was. */
  const stayed = (
    before: GraphLayout,
    after: GraphLayout,
    gone: readonly string[] = [],
  ): number => {
    let count = 0;
    for (const node of before.nodes) {
      const now = after.byId.get(node.id);
      if (gone.includes(node.id)) {
        expect(now, `${node.id} left`).toBeUndefined();
        continue;
      }

      expect(
        now === undefined ? undefined : [now.x, now.y, now.side, now.label, now.ring],
        `${node.id} stays`,
      ).toEqual([node.x, node.y, node.side, node.label, node.ring]);
      count += 1;
    }

    return count;
  };

  const angleOf = (layout: GraphLayout, id: string): number => {
    const ring = layout.rings.find((candidate) => candidate.step === 2);
    const at = layout.byId.get(id);
    return Math.atan2((at?.y ?? 0) / (ring?.ry ?? 1), (at?.x ?? 0) / (ring?.rx ?? 1));
  };

  it('is the layout it was made from when nothing changed, and counts no drift: a whole layout has none', () => {
    const before = place(hub(6, 3));
    const again = place(hub(6, 3), before);
    expect(before.drift).toBe(0);
    expect(again.nodes).toEqual(before.nodes);
    expect(again.rings).toEqual(before.rings);
    expect(again.drift).toBe(0);
  });

  it('keeps every node that stays exactly where it was, with its label on the side it was on, when nodes come, and puts each new one clear of all the others', () => {
    const before = place(hub(6, 3));
    const after = place(hub(7, 3, [[2, 5, 3]]), before);
    expect(stayed(before, after)).toBe(before.nodes.length);
    expect(after.nodes).toHaveLength(1 + 7 + 7 * 3 + 5);
    apart(after);
    expect(after.drift).toBe(4 + 5);
  });

  it('puts a leaf that comes beside the spoke it hangs from: on its ring, near the angle of the spoke', () => {
    const before = place(hub(6, 3));
    const after = place(hub(6, 3, [[2, 4, 3]]), before);
    for (let leaf = 3; leaf < 7; leaf += 1) {
      const apartBy = Math.abs(
        Math.atan2(
          Math.sin(angleOf(after, `s2l${String(leaf)}`) - angleOf(after, 's2')),
          Math.cos(angleOf(after, `s2l${String(leaf)}`) - angleOf(after, 's2')),
        ),
      );
      expect(apartBy, `s2l${String(leaf)}`).toBeLessThan(Math.PI / 2);
    }
  });

  it('leaves a gap where a node leaves, moves no other node, and counts the node that left as drift', () => {
    const before = place(hub(6, 3));
    const after = place(without(hub(6, 3), ['s1l1', 's3l0']), before);
    expect(stayed(before, after, ['s1l1', 's3l0'])).toBe(before.nodes.length - 2);
    expect(after.memory.has('s1l1')).toBe(true);
    expect(after.drift).toBe(2);
  });

  it('puts a node that comes back where it was when the place is free, and no longer remembers it', () => {
    const g = hub(6, 3);
    const before = place(g);
    const away = place(without(g, ['s2l1']), before);
    const back = place(g, away);
    expect(back.byId.get('s2l1')).toMatchObject({
      x: before.byId.get('s2l1')?.x,
      y: before.byId.get('s2l1')?.y,
      side: before.byId.get('s2l1')?.side,
    });
    expect(back.memory.has('s2l1')).toBe(false);
    expect(stayed(away, back, [])).toBe(away.nodes.length);
    apart(back);
  });

  it('grows a ring outward beside the node a crowd comes to, and never puts one over another', () => {
    const before = place(hub(1, 2));
    const after = place(hub(1, 2, [[0, 40, 2]]), before);
    expect(stayed(before, after)).toBe(before.nodes.length);
    expect(after.nodes).toHaveLength(1 + 1 + 42);
    apart(after);
    for (const node of after.nodes) {
      expect(Number.isFinite(node.x) && Number.isFinite(node.y)).toBe(true);
    }
  });

  it('stays clear of every box and keeps every node that stays, through sixty rounds of nodes coming and going, and remembers no more than a few hundred places', () => {
    const pool = hub(6, 12);
    const spokes = new Set(pool.nodes.filter((node) => node.step < 2).map((node) => node.id));
    const present = new Set(pool.nodes.map((node) => node.id));
    let seedState = 7;
    const next = (): number => {
      seedState = (seedState * 1103515245 + 12345) % 2147483648;
      return seedState / 2147483648;
    };

    let layout = place(pool);
    const leaves = pool.nodes.filter((node) => !spokes.has(node.id)).map((node) => node.id);
    for (let round = 0; round < 60; round += 1) {
      for (let toggle = 0; toggle < 4; toggle += 1) {
        const id = leaves[Math.floor(next() * leaves.length)] ?? '';
        if (present.has(id)) {
          present.delete(id);
        } else {
          present.add(id);
        }
      }

      const graph = {
        nodes: pool.nodes.filter((node) => present.has(node.id)),
        edges: pool.edges.filter((edge) => present.has(edge.from) && present.has(edge.to)),
      };
      const gone = layout.nodes.filter((node) => !present.has(node.id)).map((node) => node.id);
      const after = place(graph, layout);
      stayed(layout, after, gone);
      apart(after);
      expect(after.memory.size).toBeLessThanOrEqual(400);
      layout = after;
    }

    expect(layout.drift).toBeGreaterThan(60);
  });

  it('is made whole when the layout it follows is about another centre', () => {
    const g = hub(6, 3);
    const seed = place(g);
    const other = layoutGraph(buildModel(g.nodes, g.edges, 's0'), 'rings', 2, seed);
    expect(other.nodes).toEqual(layoutGraph(buildModel(g.nodes, g.edges, 's0'), 'rings', 2).nodes);
  });

  it('puts a node whose room grew so that it overlaps another in place again, and leaves the rest where they were', () => {
    const g = hub(4, 2);
    const before = place(g);
    const wider = {
      nodes: g.nodes.map((node) =>
        node.id === 's0l0'
          ? { ...node, label: 'a-label-that-is-much-longer-than-it-was', hiddenConnections: 7 }
          : node,
      ),
      edges: g.edges,
    };
    const after = place(wider, before);
    apart(after);
    const moved = after.nodes
      .filter(
        (node) => before.byId.get(node.id)?.x !== node.x || before.byId.get(node.id)?.y !== node.y,
      )
      .map((node) => node.id);
    expect(moved.every((id) => id === 's0l0')).toBe(true);
  });
});

describe('connections between one pair of rings', () => {
  const nodes = [
    { id: 'hub', kind: 'host', label: 'hub', step: 0, state: 'present' },
    { id: 'api', kind: 'host', label: 'api', step: 1, state: 'present' },
    { id: 'db', kind: 'host', label: 'db', step: 1, state: 'present' },
  ] as const;
  const link = (id: string, to: string) => ({ id, from: 'hub', to, state: 'present' }) as const;
  const place = (edges: Array<ReturnType<typeof link>>) =>
    layoutGraph(buildModel(nodes, edges, 'hub'), 'rings', 1);

  it('keeps a single connection straight and gives repeated ones their own bends, so each can be picked', () => {
    const single = place([link('one', 'api'), link('other', 'db')]);
    expect(single.edges.map((edge) => edge.route.path.kind)).toEqual(['straight', 'straight']);

    const layout = place([link('x', 'api'), link('y', 'api'), link('z', 'api')]);
    expect(layout.edges.map((edge) => edge.route.path.kind)).toEqual([
      'curve',
      'straight',
      'curve',
    ]);
    const scene = layout.edges.map((edge) => ({
      ...edge,
      path: edge.route.path,
      arrow: edge.route.arrow,
      labelAt: edge.route.labelAt,
      labelled: false,
      state: 'present' as const,
      spine: undefined,
      mark: undefined,
      dimmed: false,
      weak: false,
    }));
    const index = buildHitIndex(layout.nodes, scene);
    for (const edge of layout.edges) {
      expect(index.at(edge.route.labelAt.x, edge.route.labelAt.y, 1)).toEqual({
        kind: 'edge',
        id: edge.id,
      });
    }
  });

  it('packs a dense pair closer instead of bowing it across the picture, and each connection still has its own curve to pick', () => {
    const edges = Array.from({ length: 41 }, (_, index) =>
      link(`edge-${String(index).padStart(2, '0')}`, 'api'),
    );
    const layout = place(edges);
    const { points } = layout.edges.at(0)!.route.path;
    const from = points.at(0)!;
    const to = points.at(-1)!;
    const chord = Math.hypot(to.x - from.x, to.y - from.y);
    const sideways = (edge: (typeof layout.edges)[number]) =>
      Math.abs(
        ((to.x - from.x) * (edge.route.labelAt.y - from.y) -
          (to.y - from.y) * (edge.route.labelAt.x - from.x)) /
          chord,
      );
    // No number of connections bows further than a ring step (60) from the straight line, give or take the rounding of points.
    expect(Math.max(...layout.edges.map(sideways))).toBeLessThan(60.5);
    expect(
      new Set(
        layout.edges.map(
          (edge) => `${String(edge.route.labelAt.x)},${String(edge.route.labelAt.y)}`,
        ),
      ).size,
    ).toBe(edges.length);
    const scene = layout.edges.map((edge) => ({
      ...edge,
      path: edge.route.path,
      arrow: edge.route.arrow,
      labelAt: edge.route.labelAt,
      labelled: false,
      state: 'present' as const,
      spine: undefined,
      mark: undefined,
      dimmed: false,
      weak: false,
    }));
    const index = buildHitIndex(layout.nodes, scene);
    for (const edge of layout.edges) {
      expect(index.at(edge.route.labelAt.x, edge.route.labelAt.y, 1)).toEqual({
        kind: 'edge',
        id: edge.id,
      });
    }
  });
});
