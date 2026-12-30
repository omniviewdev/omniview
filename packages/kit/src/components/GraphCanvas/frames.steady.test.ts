import { describe, expect, it } from 'vitest';
import type { GraphRect } from './engine';
import { layoutGraph, type FlowOptions, type GraphLayout } from './layout';
import { buildModel } from './model';
import { shapeGraph, type ShapeInput } from './shape';
import type { CanvasEdge, CanvasNode, GraphFlowDirection, GraphGroup } from './types';

const node = (id: string, groupId?: string): CanvasNode => ({
  id,
  groupId,
  label: id,
  kind: 'item',
  step: 1,
  state: 'present',
});
const link = (from: string, to: string): CanvasEdge => ({
  id: `${from}:${to}`,
  from,
  to,
  role: 'flow',
  state: 'present',
});
const corner = ({ x0, y0 }: GraphRect) => [x0, y0];
const frame = (layout: GraphLayout, id: string) =>
  layout.groups!.find((group) => group.id === id)!.box;
const waiting = (layout: GraphLayout) => [...(layout.steady?.waiting.values() ?? [])].flat();
const contains = (outer: GraphRect, inner: GraphRect) =>
  outer.x0 <= inner.x0 && outer.y0 <= inner.y0 && outer.x1 >= inner.x1 && outer.y1 >= inner.y1;

const OPEN: GraphGroup[] = [
  { id: 'outer', label: 'Outer', arrange: 'aligned' },
  { id: 'inner', label: 'Inner', parentId: 'outer' },
  { id: 'other', label: 'Other', arrange: 'aligned' },
];
const NODES = [
  node('start'),
  node('a', 'inner'),
  node('b', 'inner'),
  node('c', 'outer'),
  node('d', 'other'),
  node('e', 'other'),
  node('end'),
];
const EDGES = [
  link('start', 'a'),
  link('a', 'b'),
  link('b', 'c'),
  link('c', 'end'),
  link('start', 'd'),
  link('d', 'e'),
  link('e', 'end'),
];

function draw(source: ShapeInput, direction: GraphFlowDirection, seed?: GraphLayout) {
  const shaped = shapeGraph(source);
  const model = buildModel(shaped.nodes, shaped.edges, undefined, false);
  const options: FlowOptions = {
    direction,
    groups: shaped.groups,
    bundles: shaped.bundles,
    docked: shaped.docked,
    groupForSummary: shaped.groupForSummary,
  };
  const layout = layoutGraph(model, 'flow', 0, seed, options);
  const summary = (member: string) => layout.byId.get(shaped.holder.get(member)!)!.box;
  return { shaped, layout, summary };
}

/** The same graph with some frames closed. */
const source = (
  closed: readonly string[],
  nodes: readonly CanvasNode[] = NODES,
  edges: readonly CanvasEdge[] = EDGES,
): ShapeInput => ({
  nodes,
  edges,
  groups: OPEN.map((group) => ({ ...group, collapsed: closed.includes(group.id) })),
});

/** Every card that is not a member of the frames changed keeps the box it had. A closed frame's card is checked by its corner. */
function expectOthersStill(before: GraphLayout, after: GraphLayout, members: readonly string[]) {
  for (const placed of before.nodes) {
    if (placed.summaryOf === undefined && !members.includes(placed.id)) {
      expect(after.byId.get(placed.id)?.box, placed.id).toEqual(placed.box);
    }
  }
}

describe.each(['right', 'down'] as const)(
  'closing and opening a frame, flowing %s',
  (direction) => {
    it('moves only its members: the card takes the corner of the frame and everything else stays', () => {
      const open = draw(source([]), direction);
      const innerBox = frame(open.layout, 'inner');
      const otherBox = frame(open.layout, 'other');
      const inner = draw(source(['inner']), direction, open.layout);
      expect(waiting(inner.layout)).toEqual([]);
      expect(corner(inner.summary('a'))).toEqual(corner(innerBox));
      expectOthersStill(open.layout, inner.layout, ['a', 'b']);
      expect(frame(inner.layout, 'outer')).toEqual(frame(open.layout, 'outer'));
      expect(frame(inner.layout, 'other')).toEqual(otherBox);

      // A second frame closes beside the first, from the drawing that already has one closed.
      const both = draw(source(['inner', 'other']), direction, inner.layout);
      expect(waiting(both.layout)).toEqual([]);
      expect(corner(both.summary('d'))).toEqual(corner(otherBox));
      expect(both.summary('a')).toEqual(inner.summary('a'));
      expectOthersStill(inner.layout, both.layout, ['d', 'e']);

      // Opening puts every member back where it was, in frames that hold them, and moves nothing else.
      const reopened = draw(source([]), direction, both.layout);
      expect(waiting(reopened.layout)).toEqual([]);
      for (const { id, x, y } of open.layout.nodes) {
        expect(reopened.layout.byId.get(id), id).toMatchObject({ x, y });
      }

      for (const { id, box } of reopened.layout.nodes) {
        const group = reopened.shaped.nodes.find((placed) => placed.id === id)?.groupId;
        if (group !== undefined) {
          expect(contains(frame(reopened.layout, group), box), `${id} in ${group}`).toBe(true);
        }
      }
    });

    it('keeps the corner and the survivors through live updates between the changes', () => {
      const open = draw(source([]), direction);
      const cornerOfInner = corner(frame(open.layout, 'inner'));
      const extra = [...NODES, node('f', 'other')];
      const grown = draw(source([], extra, [...EDGES, link('d', 'f')]), direction, open.layout);
      expect(waiting(grown.layout)).toEqual([]);
      expectOthersStill(open.layout, grown.layout, []);

      const closed = draw(
        source(['inner'], extra, [...EDGES, link('d', 'f')]),
        direction,
        grown.layout,
      );
      expect(waiting(closed.layout)).toEqual([]);
      expect(corner(closed.summary('a'))).toEqual(cornerOfInner);
      expectOthersStill(grown.layout, closed.layout, ['a', 'b']);

      // A card leaves while the frame is closed. The others stay, and the closed frame keeps its card.
      const lean = extra.filter(({ id }) => id !== 'e');
      const leanEdges = [
        ...EDGES.filter(({ from, to }) => from !== 'e' && to !== 'e'),
        link('d', 'f'),
      ];
      const leaner = draw(source(['inner'], lean, leanEdges), direction, closed.layout);
      expect(corner(leaner.summary('a'))).toEqual(cornerOfInner);
      expectOthersStill(closed.layout, leaner.layout, ['e']);

      const reopened = draw(source([], lean, leanEdges), direction, leaner.layout);
      for (const id of ['a', 'b']) {
        expect(reopened.layout.byId.get(id), id).toMatchObject({
          x: open.layout.byId.get(id)!.x,
          y: open.layout.byId.get(id)!.y,
        });
      }

      expectOthersStill(leaner.layout, reopened.layout, ['a', 'b']);
    });
  },
);

describe('frame levels and boundaries', () => {
  it('draws two levels of frame however deep the groups nest, and names the rest in the label', () => {
    const groups: GraphGroup[] = ['one', 'two', 'three', 'four', 'five'].map((id, index, all) => ({
      id,
      label: id,
      parentId: index === 0 ? undefined : all[index - 1],
    }));
    const deep = draw(
      { nodes: [node('leaf', 'five'), node('beside', 'one')], edges: [], groups },
      'right',
    );
    expect(Math.max(...deep.layout.groups!.map(({ depth }) => depth))).toBe(1);
    expect(deep.layout.groups!.map(({ id }) => id)).toEqual(['one', 'two']);
    expect(deep.layout.groups!.at(1)!.label).toContain('five');
  });
});
