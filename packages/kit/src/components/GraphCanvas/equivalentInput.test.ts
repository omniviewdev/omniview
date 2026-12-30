import { describe, expect, it } from 'vitest';
import type { GraphScene, GraphSceneEdge } from './engine';
import { buildHitIndex } from './hit';
import { layoutGraph, type GraphLayout } from './layout';
import { buildModel } from './model';
import { pathPoint } from './path';
import { flowRows } from './rows';
import { buildScene } from './scene';
import { shapeGraph, type ShapeInput, type ShapedGraph } from './shape';
import type { CanvasEdge, CanvasNode, GraphFlowDirection } from './types';

const node = (id: string, props: Partial<CanvasNode> = {}): CanvasNode => ({
  id,
  kind: 'item',
  label: id,
  step: 1,
  state: 'present',
  ...props,
});
const edge = (
  id: string,
  from: string,
  to: string,
  props: Partial<CanvasEdge> = {},
): CanvasEdge => ({ id, from, to, state: 'present', ...props });
const ids = (items: ReadonlyArray<{ readonly id: string }>) => items.map(({ id }) => id).sort();

function permutations(input: ShapeInput) {
  const ordered = <T extends { readonly id: string }>(items: readonly T[]): T[] =>
    [...items].sort((a, b) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
  const nodes = ordered(input.nodes);
  const edges = ordered(input.edges);
  const groups = ordered(input.groups ?? []);
  return [
    { ...input, nodes, edges, groups },
    {
      ...input,
      nodes: [...nodes].reverse(),
      edges: [...edges].reverse(),
      groups: [...groups].reverse(),
    },
    input,
  ] as const;
}

function draw(input: ShapeInput, direction: GraphFlowDirection) {
  const shaped = shapeGraph(input);
  const model = buildModel(shaped.nodes, shaped.edges, input.centreId, false);
  const layout = layoutGraph(model, 'flow', 0, undefined, {
    direction,
    groups: shaped.groups,
    bundles: shaped.bundles,
  });
  const scene = buildScene(model, layout, {}, new Map(), String);
  return { shaped, layout, scene };
}

function holderOf(shaped: ShapedGraph, id: string): string {
  const holder = shaped.holder.get(id);
  if (holder === undefined) {
    throw new Error(`Expected ${id} to have a drawn holder`);
  }

  return holder;
}

function lineOf(scene: GraphScene, id: string): GraphSceneEdge {
  const line = scene.edges.find((candidate) => candidate.id === id);
  if (line === undefined) {
    throw new Error(`Missing drawn line for ${id}`);
  }

  return line;
}

function expectPorts({ from, to, path }: GraphSceneEdge, layout: GraphLayout): void {
  const tolerance = 1e-6;
  for (const [id, point] of [
    [from, path.points.at(0)],
    [to, path.points.at(-1)],
  ] as const) {
    const box = layout.byId.get(id)?.box;
    if (point === undefined || box === undefined) {
      throw new Error(`Missing drawn endpoint for ${id}`);
    }

    expect(point.x).toBeGreaterThanOrEqual(box.x0 - tolerance);
    expect(point.x).toBeLessThanOrEqual(box.x1 + tolerance);
    expect(point.y).toBeGreaterThanOrEqual(box.y0 - tolerance);
    expect(point.y).toBeLessThanOrEqual(box.y1 + tolerance);
    expect(
      Math.min(
        Math.abs(point.x - box.x0),
        Math.abs(point.x - box.x1),
        Math.abs(point.y - box.y0),
        Math.abs(point.y - box.y1),
      ),
    ).toBeLessThan(tolerance);
  }
}

function expectOriginalRows(input: ShapeInput, shaped: ShapedGraph, layout: GraphLayout): void {
  const rows = flowRows({ ...input, kinds: {} }, shaped, layout);
  expect(ids(rows.map((row) => row.node))).toEqual(ids(input.nodes));
  const originals = input.edges.flatMap(({ id, from, to, label }) => [
    JSON.stringify([id, from, to, label, 'out']),
    JSON.stringify([id, to, from, label, 'in']),
  ]);
  const listed = rows.flatMap(({ node, connections }) =>
    connections.map(({ edge, other, direction }) =>
      JSON.stringify([edge.id, node.id, other.id, edge.label, direction]),
    ),
  );
  expect(listed.sort()).toEqual(originals.sort());
}

describe.each(['right', 'down'] as const)('equivalent flow inputs, direction %s', (direction) => {
  it('draws the same stack and lines when node, link, and frame order changes', () => {
    const siblings = ['leaf:💡', 'leaf:a\u0301', 'leaf:"x"', 'leaf:á'] as const;
    const outlier = 'leaf:雪';
    const group = { id: 'inner', label: 'Inner area', parentId: 'outer' };
    const leaves = [...siblings, outlier];
    const input: ShapeInput = {
      nodes: [
        node('reader'),
        ...leaves.map((id) => node(id, { groupId: group.id })),
        node('anchor'),
      ],
      edges: [
        ...leaves.flatMap((id) => [
          edge(`flow:${id}`, 'anchor', id, { role: 'flow', label: 'Sends' }),
          edge(`tree:${id}`, 'anchor', id, { role: 'hierarchy', label: 'Contains' }),
          edge(`ref-a:${id}`, id, 'reader', { role: 'reference', strength: 'weak' }),
          edge(`ref-b:${id}`, id, 'reader', { role: 'reference', strength: 'weak' }),
        ]),
        edge('extra-reference', outlier, 'reader', { role: 'reference', strength: 'weak' }),
      ],
      groups: [{ id: 'outer', label: 'Outer area' }, group],
    };
    const [sorted, ...others] = permutations(input);
    const baseline = draw(sorted, direction).scene;
    for (const variant of others) {
      const { shaped, layout, scene } = draw(variant, direction);
      const stack = holderOf(shaped, siblings[0]);
      expect(scene).toEqual(baseline);
      expect(shaped.members.get(stack)).toEqual([...siblings].sort());
      expect(scene.nodes.find(({ id }) => id === outlier)).toMatchObject({ label: outlier });
      expect(scene.edges.flatMap(({ id }) => shaped.bundles.get(id) ?? []).sort()).toEqual(
        ids(input.edges),
      );
      expectOriginalRows(variant, shaped, layout);
    }
  });

  it('keeps original node, link, and frame ids that collide with folded card ids', () => {
    const workers = ['a', 'b', 'c', 'd'] as const;
    const closed = { id: 'closed', label: 'Closed area', collapsed: true };
    const seed = {
      nodes: [
        node('root'),
        ...workers.map((id) => node(id)),
        node('east', { kind: 'peer' }),
        node('west', { kind: 'peer' }),
        node('inside', { groupId: closed.id }),
        node('nearby', { groupId: closed.id }),
      ],
      edges: [...workers, 'east', 'west', 'inside'].map((id) =>
        edge(`entry:${id}`, 'root', id, { role: 'hierarchy' }),
      ),
      groups: [closed],
      budget: 4,
    } satisfies ShapeInput;
    const folded = shapeGraph(seed);
    const originalGroup = { id: holderOf(folded, 'east'), label: 'Open area' };
    const originalNode = node(holderOf(folded, workers[0]), {
      label: 'Original card',
      groupId: originalGroup.id,
    });
    const originalEdge = edge(holderOf(folded, 'inside'), 'root', originalNode.id, {
      role: 'flow',
      label: 'Sends',
    });
    const input = {
      nodes: [...seed.nodes, originalNode],
      edges: [...seed.edges, originalEdge],
      groups: [closed, originalGroup],
      budget: seed.budget + 1,
    };
    for (const variant of permutations(input)) {
      const { shaped, scene } = draw(variant, direction);
      expect(scene.nodes.find(({ id }) => id === originalNode.id)).toMatchObject({
        label: originalNode.label,
      });
      expect(scene.groups?.find(({ id }) => id === originalGroup.id)).toMatchObject({
        label: originalGroup.label,
      });
      expect(lineOf(scene, originalEdge.id)).toMatchObject({
        from: originalEdge.from,
        to: originalEdge.to,
        label: originalEdge.label,
      });
      for (const [member, reserved] of [
        [workers[0], originalNode.id],
        ['inside', originalEdge.id],
        ['east', originalGroup.id],
      ] as const) {
        const holder = holderOf(shaped, member);
        expect(holder).not.toBe(reserved);
        expect(scene.nodes.some(({ id }) => id === holder)).toBe(true);
      }
    }
  });

  it('picks the same mixed-role bundle and restores its original endpoints when the frame opens', () => {
    const group = { id: 'bay', label: 'Bay', collapsed: true };
    const representative = edge('a\u0301-flow', 'local-b', 'desk', {
      role: 'flow',
      directed: false,
      label: 'Routes',
    });
    const input = {
      groups: [group],
      nodes: [
        node('local-b', { groupId: group.id }),
        node('desk'),
        node('local-a', { groupId: group.id }),
      ],
      edges: [
        edge('0-reference', 'desk', 'local-a', {
          role: 'reference',
          directed: false,
          label: 'Reads',
        }),
        representative,
        edge('á-flow', 'desk', 'local-a', { role: 'flow', directed: false, label: 'Relays' }),
      ],
    };
    const originals = ids(input.edges);
    for (const variant of permutations(input)) {
      const { shaped, layout, scene } = draw(variant, direction);
      const line = lineOf(scene, representative.id);
      expect(line).toMatchObject({
        from: holderOf(shaped, representative.from),
        to: representative.to,
        label: `×${originals.length}`,
      });
      expect(line.arrow).toBeUndefined();
      expect(line.path.count).toBe(originals.length);
      expectPorts(line, layout);
      const { x, y } = pathPoint(line.path, 0.5);
      const target = buildHitIndex(layout.nodes, scene.edges).at(x, y, 1);
      expect(target).toEqual({ kind: 'edge', id: representative.id });
      expect(shaped.bundles.get(line.id)).toEqual(originals);
    }

    const [, reversed] = permutations(input);
    const open = draw({ ...reversed, expandedGroups: new Set([group.id]) }, direction);
    const line = lineOf(open.scene, representative.id);
    expect(line).toMatchObject({
      from: representative.from,
      to: representative.to,
      label: representative.label,
    });
    expectPorts(line, open.layout);
  });

  it('draws a genuine loop and stub connection without losing the folded internal link from the list', () => {
    const group = { id: 'fold', label: 'Folded area', collapsed: true };
    const loop = edge('retry', 'worker', 'worker', { role: 'flow', label: 'Retries' });
    const inner = edge('transfer', 'worker', 'peer', { role: 'flow', label: 'Transfers' });
    const stub = node('deferred', { state: 'unavailable', label: 'Not shown yet' });
    const stubLink = edge('deferred-link', 'peer', stub.id, {
      role: 'flow',
      state: 'unavailable',
      label: 'Continues',
    });
    const input = {
      nodes: [node('worker', { groupId: group.id }), stub, node('peer', { groupId: group.id })],
      edges: [inner, loop, stubLink],
      groups: [group],
    };
    for (const variant of permutations(input)) {
      const { shaped, layout, scene } = draw(variant, direction);
      const summary = holderOf(shaped, 'worker');
      const self = lineOf(scene, loop.id);
      const deferred = lineOf(scene, stubLink.id);
      expect(ids(scene.edges)).toEqual(ids([loop, stubLink]));
      expect(scene.nodes.find(({ id }) => id === stub.id)).toMatchObject({
        state: stub.state,
        label: stub.label,
      });
      expect(self).toMatchObject({ from: summary, to: summary, label: loop.label });
      expect(self.path.points.at(0)).not.toEqual(self.path.points.at(-1));
      expect(self.arrow?.at(0)).toEqual(self.path.points.at(-1));
      expect(deferred).toMatchObject({
        from: summary,
        to: stub.id,
        label: stubLink.label,
        state: stubLink.state,
        arrow: undefined,
      });
      expectPorts(self, layout);
      expectPorts(deferred, layout);
      expectOriginalRows(variant, shaped, layout);
    }
  });
});
