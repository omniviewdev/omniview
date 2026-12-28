import { describe, expect, it } from 'vitest';
import { NODE_GAP } from './contours';
import type { GraphPoint, GraphRect } from './engine';
import { graphScenarios, type FlowGraph } from './exampleGraphs';
import { dockPad } from './flowFrames';
import {
  bodyBox,
  flowDockBoxes,
  flowLabel,
  flowPillBox,
  labelRect,
  nodeSublabel,
  overlaps,
} from './geometry';
import { layoutGraph, tidyGraph, type FlowOptions, type GraphLayout } from './layout';
import { buildModel } from './model';
import { pathPolyline } from './path';
import { buildScene } from './scene';
import { shapeGraph, type ShapedGraph } from './shape';
import {
  boxedFamily,
  card,
  clusterBatches,
  line,
  removeNodes,
  withChildren,
} from './steadyFixtures';
import type { GraphFlowDirection } from './types';

const EPS = 1e-6;
const roomChild = (id: string) => card(id, { groupId: 'room' });

function place(
  graph: FlowGraph,
  direction: GraphFlowDirection,
  seed?: GraphLayout,
  spareSlots?: FlowOptions['spareSlots'],
): GraphLayout {
  const model = buildModel(graph.nodes, graph.edges, undefined, false);
  const options =
    spareSlots === undefined
      ? { direction, groups: graph.groups }
      : { direction, groups: graph.groups, spareSlots };
  // Snapshot before the call so an in-place update cannot hide movement.
  const pinned = seed?.nodes.map(({ id, x, y, box }) => ({ id, x, y, box: { ...box } })) ?? [];
  const result = layoutGraph(model, 'flow', 0, seed, options);
  for (const { id, x, y, box } of pinned) {
    if (!model.byId.has(id)) {
      continue;
    }

    const now = result.byId.get(id);
    if (now === undefined) {
      throw new Error(`Surviving card ${id} left the drawing`);
    }

    if (
      now.x !== x ||
      now.y !== y ||
      now.box.x0 !== box.x0 ||
      now.box.x1 !== box.x1 ||
      now.box.y0 !== box.y0 ||
      now.box.y1 !== box.y1
    ) {
      throw new Error(
        `Surviving card ${id} moved from (${x}, ${y}) to (${now.x}, ${now.y}) or changed footprint`,
      );
    }
  }

  return result;
}

const contains = (outer: GraphRect, inner: GraphRect) =>
  outer.x0 <= inner.x0 + EPS &&
  outer.x1 >= inner.x1 - EPS &&
  outer.y0 <= inner.y0 + EPS &&
  outer.y1 >= inner.y1 - EPS;
const inside = (box: GraphRect, { x, y }: GraphPoint) =>
  box.x0 - EPS <= x && x <= box.x1 + EPS && box.y0 - EPS <= y && y <= box.y1 + EPS;

type Boxed = { readonly id: string; readonly box: GraphRect };

function expectDisjoint(entries: readonly Boxed[]): void {
  const sorted = [...entries].sort((a, b) => a.box.x0 - b.box.x0);
  for (const [index, a] of sorted.entries()) {
    for (let next = index + 1; next < sorted.length; next += 1) {
      const b = sorted.at(next)!;
      if (b.box.x0 >= a.box.x1 - EPS) {
        break;
      }

      if (a.box.y0 < b.box.y1 - EPS && b.box.y0 < a.box.y1 - EPS) {
        throw new Error(`${a.id} overlaps ${b.id}`);
      }
    }
  }
}

function expectDrawing(input: FlowGraph, layout: GraphLayout): void {
  const ids = layout.nodes.map(({ id }) => id);
  const waiting = [...(layout.steady?.waiting.values() ?? [])].flat();
  expect([...ids, ...waiting].sort()).toEqual(input.nodes.map(({ id }) => id).sort());

  const drawn = new Set(ids);
  const drawable = input.edges.filter(({ from, to }) => drawn.has(from) && drawn.has(to));
  expect(layout.edges.map(({ id, from, to }) => [id, from, to]).sort()).toEqual(
    drawable.map(({ id, from, to }) => [id, from, to]).sort(),
  );

  const frames = new Map(layout.groups?.map((frame) => [frame.id, frame]));
  const definitions = new Map(input.groups.map((group) => [group.id, group]));
  const siblingFrames = new Map<string | undefined, Boxed[]>();
  for (const frame of frames.values()) {
    const parentId = definitions.get(frame.id)?.parentId;
    const parent = parentId === undefined ? undefined : frames.get(parentId);
    if (
      !contains(layout.bounds, frame.box) ||
      (parentId !== undefined && (parent === undefined || !contains(parent.box, frame.box)))
    ) {
      throw new Error(`Frame ${frame.id} is clipped`);
    }

    const peers = siblingFrames.get(parentId) ?? [];
    peers.push(frame);
    siblingFrames.set(parentId, peers);
  }

  for (const peers of siblingFrames.values()) {
    expectDisjoint(peers);
  }

  const inputs = new Map(input.nodes.map((node) => [node.id, node]));
  for (const { id, box } of layout.nodes) {
    if (
      !Object.values(box).every(Number.isFinite) ||
      box.x0 >= box.x1 ||
      box.y0 >= box.y1 ||
      !contains(layout.bounds, box)
    ) {
      throw new Error(`Card ${id} is clipped or has no drawable box`);
    }

    const groupId = inputs.get(id)?.groupId;
    if (groupId !== undefined) {
      const enclosing = frames.get(groupId);
      if (enclosing === undefined || !contains(enclosing.box, box)) {
        throw new Error(`Card ${id} escapes frame ${groupId}`);
      }
    }
  }

  expectDisjoint(layout.nodes);
  for (const { id, route } of layout.edges) {
    const points = pathPolyline(route.path);
    if (
      points.length < 2 ||
      points.some((point) => !inside(layout.bounds, point)) ||
      route.arrow.some((point) => !inside(layout.bounds, point))
    ) {
      throw new Error(`Line ${id} is clipped or has no drawable path`);
    }
  }
}

function cardAt(layout: GraphLayout, id: string) {
  const node = layout.byId.get(id);
  if (node === undefined) {
    throw new Error(`Missing card ${id}`);
  }

  return node;
}

function edgeAt(layout: GraphLayout, id: string) {
  const edge = layout.edges.find((candidate) => candidate.id === id);
  if (edge === undefined) {
    throw new Error(`Missing line ${id}`);
  }

  return edge;
}

function expectPort(point: GraphPoint, box: GraphRect): void {
  expect(inside(box, point)).toBe(true);
  expect(
    Math.min(
      Math.abs(point.x - box.x0),
      Math.abs(point.x - box.x1),
      Math.abs(point.y - box.y0),
      Math.abs(point.y - box.y1),
    ),
  ).toBeLessThan(EPS);
}

/** Clip to the open box so riding along its border does not count as cutting the card. */
function cutsBox(a: GraphPoint, b: GraphPoint, box: GraphRect): boolean {
  let enter = 0;
  let leave = 1;
  for (const [start, end, min, max] of [
    [a.x, b.x, box.x0, box.x1],
    [a.y, b.y, box.y0, box.y1],
  ] as const) {
    if (Math.max(start, end) <= min + EPS || Math.min(start, end) >= max - EPS) {
      return false;
    }

    if (start !== end) {
      const first = (min + EPS - start) / (end - start);
      const last = (max - EPS - start) / (end - start);
      enter = Math.max(enter, Math.min(first, last));
      leave = Math.min(leave, Math.max(first, last));
    }
  }

  return enter < leave;
}

function expectLongLine(layout: GraphLayout, id: string, from: string, to: string): void {
  const { route } = edgeAt(layout, id);
  const path = pathPolyline(route.path);
  expect(route.path.kind).toBe('elbow');
  expectPort(path.at(0)!, cardAt(layout, from).box);
  expectPort(path.at(-1)!, cardAt(layout, to).box);
  expect(route.arrow[0]).toEqual(path.at(-1));
  for (const node of layout.nodes) {
    if (
      node.id !== from &&
      node.id !== to &&
      path.some((point, i) => i > 0 && cutsBox(path.at(i - 1)!, point, node.box))
    ) {
      throw new Error(`${id} cuts through ${node.id}`);
    }
  }
}

describe.each(['right', 'down'] as const)('steady flow, direction %s', (direction) => {
  it('keeps every surviving card pinned over ten 20-node batches on cluster250', () => {
    const initial = graphScenarios.cluster250();
    let layout = place(initial, direction);
    expect(layout.nodes).toHaveLength(250);
    expect(layout.edges).toHaveLength(500);
    expectDrawing(initial, layout);
    for (const graph of clusterBatches(initial)) {
      layout = place(graph, direction, layout);
      expectDrawing(graph, layout);
    }
  });

  it('keeps the returning child’s own hole and recycles another sibling hole for a new child', () => {
    const first = card('first');
    const second = card('second');
    const base = withChildren(
      { nodes: [card('parent')], edges: [], groups: [] },
      'parent',
      first,
      second,
      card('third'),
    );
    const initial = place(base, direction, undefined, 0);
    const cut = removeNodes(base, first.id, second.id);
    const vacant = place(cut, direction, initial, 0);
    expect(vacant.steady?.score).toBe(2 / 2);

    const returning = withChildren(cut, 'parent', second);
    const restored = place(returning, direction, vacant, 0);
    expect(cardAt(restored, second.id).box).toEqual(cardAt(initial, second.id).box);
    expect(restored.steady?.score).toBe(1 / 3);

    const replacement = card('replacement', {
      label: 'Replacement instance',
      sublabel: 'Ready to serve',
    });
    const next = withChildren(returning, 'parent', replacement);
    const recycled = place(next, direction, restored, 0);
    expectDrawing(next, recycled);
    const placed = cardAt(recycled, replacement.id);
    expect(placed.box).toEqual(cardAt(initial, first.id).box);
    expect(placed.label).toBe(flowLabel(replacement.label, 'card'));
    expect(placed.sublabel).toBe(replacement.sublabel);
    const scene = buildScene(
      buildModel(next.nodes, next.edges, undefined, false),
      recycled,
      {},
      new Map(),
      String,
    );
    expect(scene.nodes.find(({ id }) => id === placed.id)).toMatchObject({
      id: replacement.id,
      fullLabel: replacement.label,
    });
    expect(recycled.steady?.score).toBe(0);
  });

  it('grows a free frame to fit a child outside its old box', () => {
    const base = boxedFamily(false);
    const initial = place(base, direction, undefined, 0);
    const child = roomChild('new-child');
    const graph = withChildren(base, 'room-0', child);
    const grown = place(graph, direction, initial, 0);
    expectDrawing(graph, grown);
    const oldBox = initial.groups!.find(({ id }) => id === 'room')!.box;
    const newBox = grown.groups!.find(({ id }) => id === 'room')!.box;
    expect(contains(newBox, oldBox)).toBe(true);
    expect(contains(oldBox, cardAt(grown, child.id).box)).toBe(false);
  });

  it('uses the configured spare siblings before waiting, with one slot by default', () => {
    const base = boxedFamily(true);
    const children = ['new-a', 'new-b', 'new-c'].map(roomChild);
    const graph = withChildren(base, 'room-0', ...children);
    for (const spareSlots of [0, undefined, 2] as const) {
      const initial = place(base, direction, undefined, spareSlots);
      const next = place(graph, direction, initial, spareSlots);
      expectDrawing(graph, next);
      expect(children.filter(({ id }) => next.byId.has(id))).toHaveLength(spareSlots ?? 1);
      expect(next.steady?.waiting.get('room-0')).toHaveLength(3 - (spareSlots ?? 1));
    }
  });

  it('counts blocked children at and above the Tidy threshold, then fills a hole independent of input order', () => {
    const base = boxedFamily(true);
    const initial = place(base, direction, undefined, 0);
    const three = withChildren(
      base,
      'room-0',
      ...['queued-c', 'queued-a', 'queued-b'].map(roomChild),
    );
    const threshold = place(three, direction, initial, 0);
    expectDrawing(three, threshold);
    expect(threshold.steady?.waiting.get('room-0')).toEqual(['queued-a', 'queued-b', 'queued-c']);
    expect(threshold.steady?.score).toBe(0.15);

    const four = withChildren(three, 'room-0', roomChild('queued-d'));
    const blocked = place(four, direction, threshold, 0);
    expectDrawing(four, blocked);
    expect(blocked.steady?.waiting.get('room-0')).toEqual([
      'queued-a',
      'queued-b',
      'queued-c',
      'queued-d',
    ]);
    expect(blocked.steady?.score).toBe(0.2);

    const opening = removeNodes(four, 'room-2', 'queued-b');
    const reordered = {
      nodes: opening.nodes.toReversed(),
      edges: opening.edges.toReversed(),
      groups: opening.groups.toReversed(),
    };
    const next = place(opening, direction, blocked, 0);
    const other = place(reordered, direction, blocked, 0);
    expectDrawing(opening, next);
    expect(other.nodes).toEqual(next.nodes);
    expect(other.edges).toEqual(next.edges);
    expect(other.groups).toEqual(next.groups);
    expect(other.steady?.waiting).toEqual(next.steady?.waiting);
    const queued = ['queued-a', 'queued-c', 'queued-d'];
    const occupants = queued.filter((id) => next.byId.has(id));
    expect(occupants).toHaveLength(1);
    const occupant = occupants.at(0)!;
    expect(cardAt(next, occupant).box).toEqual(cardAt(initial, 'room-2').box);
    const survivors = initial.nodes.map(({ id }) => id).filter((id) => id !== 'room-2');
    expect(next.nodes.map(({ id }) => id).sort()).toEqual([...survivors, occupant].sort());
    expect(next.steady?.waiting.get('room-0')).toEqual(queued.filter((id) => id !== occupant));
    expect(next.steady?.holes).toHaveLength(0);
    expect(next.steady?.score).toBe(2 / next.nodes.length);
  });

  it('tidies packed frames, admits waiting children and keeps the drawn siblings in order', () => {
    const boxed = boxedFamily(true);
    const base: FlowGraph = {
      ...boxed,
      nodes: [...boxed.nodes, card('detached-card', { groupId: 'detached' })],
      groups: [
        { id: 'scope', label: 'Scope', arrange: 'packed' },
        { id: 'detached', label: 'Detached', arrange: 'packed' },
        ...boxed.groups.map((group) => ({ ...group, parentId: 'scope' })),
      ],
    };
    const initial = place(base, direction, undefined, 0);
    const replaced = withChildren(removeNodes(base, 'room-1'), 'room-0', roomChild('room-z'));
    const seeded = place(replaced, direction, initial, 0);
    const pressure = withChildren(
      removeNodes(replaced, 'a-wall-7'),
      'room-0',
      roomChild('waiting-a'),
      roomChild('waiting-b'),
    );
    const untidy = place(pressure, direction, seeded, 0);
    expect(untidy.steady?.holes.map(({ id }) => id)).toContain('a-wall-7');
    expect(untidy.steady?.waiting.get('room-0')).toEqual(['waiting-a', 'waiting-b']);

    const siblings: Readonly<Record<string, true>> = {
      'room-z': true,
      'room-2': true,
      'room-3': true,
    };
    const siblingCards = (layout: GraphLayout) => layout.nodes.filter(({ id }) => siblings[id]);
    const cross = direction === 'right' ? 'y' : 'x';
    const physicalOrder = (layout: GraphLayout) =>
      siblingCards(layout)
        .sort((a, b) => a[cross] - b[cross])
        .map(({ id }) => id);
    const readingOrder = siblingCards(untidy).map(({ id }) => id);
    const crossOrder = physicalOrder(untidy);
    const ranks = untidy.nodes.map(({ id }) => [id, untidy.flow!.rank.get(id)] as const);

    const model = buildModel(pressure.nodes, pressure.edges, undefined, false);
    const tidy = tidyGraph(model, untidy, { direction, groups: pressure.groups, spareSlots: 0 });
    expectDrawing(pressure, tidy);
    expect(tidy.nodes).toHaveLength(pressure.nodes.length);
    expect(tidy.steady?.score).toBe(0);
    expect(physicalOrder(place(pressure, direction, undefined, 0))).not.toEqual(crossOrder);
    expect(physicalOrder(tidy)).toEqual(crossOrder);
    expect(siblingCards(tidy).map(({ id }) => id)).toEqual(readingOrder);
    for (const [id, rank] of ranks) {
      expect(tidy.flow?.rank.get(id), id).toBe(rank);
    }
  });

  it('adds, retargets and removes a long edge without replacing routes in a different gap', () => {
    const ids = ['start', 'relay-a', 'relay-b', 'target-a', 'target-b', 'quiet-a', 'quiet-b'];
    const chain = ids.slice(1).map((id, index) => line(ids.at(index)!, id));
    const base: FlowGraph = { nodes: ids.map((id) => card(id)), edges: chain, groups: [] };
    const initial = place(base, direction);
    const quiet = edgeAt(initial, 'quiet-a>quiet-b').route;
    const id = 'shortcut';
    const first = {
      ...base,
      edges: [...chain, line('start', 'target-a', { id, role: 'flow', label: 'Direct request' })],
    };
    const added = place(first, direction, initial);
    expectDrawing(first, added);
    expectLongLine(added, id, 'start', 'target-a');
    expect(edgeAt(added, 'quiet-a>quiet-b').route).toBe(quiet);

    const second = {
      ...base,
      edges: [
        ...chain,
        line('start', 'target-b', { id, role: 'flow', label: 'Redirected request' }),
      ],
    };
    const retargeted = place(second, direction, added);
    expectDrawing(second, retargeted);
    expectLongLine(retargeted, id, 'start', 'target-b');
    expect(edgeAt(retargeted, id).label).toBe('Redirected request');
    expect(edgeAt(retargeted, id).route).not.toBe(edgeAt(added, id).route);
    expect(edgeAt(retargeted, 'quiet-a>quiet-b').route).toBe(quiet);

    const removed = place(base, direction, retargeted);
    expectDrawing(base, removed);
    expect(edgeAt(removed, 'quiet-a>quiet-b').route).toBe(quiet);
  });
});

describe('docked cards in a live flow', () => {
  // A docked card stands taller than its body: the row of its leaves hangs past it, and its count pill stands inside its upper left corner. A full layout
  // pads each such member by what the 20 units between neighbours do not already give (4 above and 4 below), and a card that is placed again in a live
  // flow has to keep the same room. One that keeps its place needs only what it draws to be clear.
  const dockedBy = (...ids: readonly string[]): FlowOptions['docked'] =>
    new Map(ids.map((id) => [id, [`${id}-leaf`]]));
  const modelOf = (graph: Pick<FlowGraph, 'nodes' | 'edges'>) =>
    buildModel(graph.nodes, graph.edges, undefined, false);
  const family = (ids: readonly string[], groupId?: string): FlowGraph => ({
    nodes: [card('hub', { groupId }), ...ids.map((id) => card(id, { groupId }))],
    edges: ids.map((id) => line('hub', id)),
    groups: groupId === undefined ? [] : [{ id: groupId, label: groupId }],
  });
  const rowOf = (layout: GraphLayout, id: string) =>
    flowDockBoxes(layout.byId.get(id)!.box, 1).at(0)!;

  // Cards stacked on the cross axis of a flow to the right: each one's row has to end before the next one's pill begins.
  function expectRowsClearOfPills(layout: GraphLayout, ids: readonly string[]): void {
    const stacked = ids.map((id) => layout.byId.get(id)!).sort((a, b) => a.y - b.y);
    for (let i = 1; i < stacked.length; i += 1) {
      const above = stacked.at(i - 1)!;
      const below = stacked.at(i)!;
      expect(rowOf(layout, above.id).y1, `${above.id} above ${below.id}`).toBeLessThanOrEqual(
        flowPillBox(below.box, 99, true).y0 + EPS,
      );
    }
  }

  // What a full layout reserves between two docked cards: the gap between neighbours and the padding of each.
  function expectReservedGaps(layout: GraphLayout, ids: readonly string[]): void {
    const stacked = ids.map((id) => layout.byId.get(id)!).sort((a, b) => a.y - b.y);
    for (let i = 1; i < stacked.length; i += 1) {
      const above = stacked.at(i - 1)!;
      const below = stacked.at(i)!;
      expect(below.box.y0 - above.box.y1, `${above.id} above ${below.id}`).toBeGreaterThanOrEqual(
        NODE_GAP + dockPad(above.box, 1) - EPS,
      );
    }
  }

  it('leaves a new docked card the room that its neighbour needs for its row, as a full layout does', () => {
    const options: FlowOptions = {
      direction: 'right',
      groups: [],
      docked: dockedBy('a', 'b', 'c'),
    };
    const whole = layoutGraph(modelOf(family(['a', 'b', 'c'])), 'flow', 0, undefined, options);
    expectRowsClearOfPills(whole, ['a', 'b', 'c']);
    expectReservedGaps(whole, ['a', 'b', 'c']);

    // One new card takes the spare place after the last, the next one extends the family: each is placed against what the one before reserved.
    const initial = layoutGraph(modelOf(family(['a'])), 'flow', 0, undefined, options);
    const next = layoutGraph(modelOf(family(['a', 'b', 'c'])), 'flow', 0, initial, options);
    expect(['b', 'c'].map((id) => next.byId.has(id))).toEqual([true, true]);
    expectRowsClearOfPills(next, ['a', 'b', 'c']);
    expectReservedGaps(next, ['a', 'b', 'c']);
  });

  it('does not draw the row of a card that gained docks into the pill of the card below it', () => {
    // Two leaves 20 apart that both gain a docked card: the row of the first reaches 14 below its body, and the pill of the second stands inside its
    // top. The two clear each other where they are, so neither moves, and what each reserves is no more than what it draws.
    const graph = family(['a', 'b']);
    const counted: FlowGraph = {
      ...graph,
      nodes: graph.nodes.map((node) =>
        node.id === 'b' ? { ...node, hiddenConnections: 3 } : node,
      ),
    };
    const plain: FlowOptions = { direction: 'right', groups: [] };
    const initial = layoutGraph(modelOf(counted), 'flow', 0, undefined, plain);
    const next = layoutGraph(modelOf(counted), 'flow', 0, initial, {
      ...plain,
      docked: dockedBy('a', 'b'),
    });
    expect(next.byId.has('b')).toBe(true);
    expectRowsClearOfPills(next, ['a', 'b']);
    expect(['a', 'b'].map((id) => next.byId.get(id)!.y)).toEqual(
      ['a', 'b'].map((id) => initial.byId.get(id)!.y),
    );
  });

  it('encloses a new docked card in its frame with room for its row', () => {
    const options: FlowOptions = {
      direction: 'right',
      groups: family([], 'g').groups,
      spareSlots: 0,
      docked: dockedBy('a', 'b', 'c'),
    };
    const initial = layoutGraph(modelOf(family(['a', 'b'], 'g')), 'flow', 0, undefined, options);
    const next = layoutGraph(modelOf(family(['a', 'b', 'c'], 'g')), 'flow', 0, initial, options);
    expect(next.byId.has('c')).toBe(true);
    const frame = next.groups!.find(({ id }) => id === 'g')!.box;
    expect(frame.y1 - rowOf(next, 'c').y1).toBeGreaterThan(EPS);
  });

  it('keeps the bands of the drawing that it continues, so that the first update does not move a rail', () => {
    const options: FlowOptions = {
      direction: 'down',
      groups: [],
      spareSlots: 0,
      docked: dockedBy('a', 'b', 'c'),
    };
    const full = layoutGraph(modelOf(family(['a', 'b', 'c'])), 'flow', 0, undefined, options);
    const next = layoutGraph(modelOf(family(['a', 'b'])), 'flow', 0, full, options);
    const bands = (layout: GraphLayout) =>
      layout.flow!.bands.map(({ rank, start, end }) => [rank, start, end]);
    expect(bands(next)).toEqual(bands(full));
  });

  it('keeps the cards that Tidy admits clear of the rows and pills of their neighbours', () => {
    const base = boxedFamily(true);
    const owners = ['room-1', 'room-2', 'room-3', 'queued-a', 'queued-b'];
    const options: FlowOptions = {
      direction: 'right',
      groups: base.groups,
      spareSlots: 0,
      docked: dockedBy(...owners),
    };
    const initial = layoutGraph(modelOf(base), 'flow', 0, undefined, options);
    const queued = withChildren(base, 'room-0', roomChild('queued-a'), roomChild('queued-b'));
    const waiting = layoutGraph(modelOf(queued), 'flow', 0, initial, options);
    expect(waiting.steady?.waiting.get('room-0')).toEqual(['queued-a', 'queued-b']);

    const tidy = tidyGraph(modelOf(queued), waiting, options);
    expect(tidy.steady?.waiting.size).toBe(0);
    expectRowsClearOfPills(tidy, owners);
    expectReservedGaps(tidy, owners);
  });

  it.each(['right', 'down'] as const)(
    'keeps the places of a closed frame’s members through Tidy, so that opening it puts them back, flowing %s',
    (direction) => {
      const group = { id: 'batch', label: 'Batch' };
      const open: FlowGraph = {
        nodes: [
          card('source'),
          card('m1', { groupId: 'batch' }),
          card('m2', { groupId: 'batch' }),
          card('other'),
        ],
        edges: [line('source', 'm1'), line('source', 'm2'), line('source', 'other')],
        groups: [group],
      };
      const drawn = (shaped: ShapedGraph, seed?: GraphLayout) => {
        const options: FlowOptions = {
          direction,
          groups: shaped.groups,
          bundles: shaped.bundles,
          groupForSummary: shaped.groupForSummary,
          spareSlots: 0,
        };
        const model = modelOf(shaped);
        return { options, model, layout: layoutGraph(model, 'flow', 0, seed, options) };
      };

      const first = drawn(shapeGraph(open));
      const closed = drawn(
        shapeGraph({ ...open, groups: [{ ...group, collapsed: true }] }),
        first.layout,
      );
      expect(closed.layout.steady?.folded?.map(({ hole }) => hole.id).sort()).toEqual(['m1', 'm2']);

      const tidy = tidyGraph(closed.model, closed.layout, closed.options);
      expect(tidy.steady?.folded?.map(({ hole }) => hole.id).sort()).toEqual(['m1', 'm2']);

      const reopened = drawn(shapeGraph(open), tidy).layout;
      for (const id of ['m1', 'm2']) {
        const before = first.layout.byId.get(id)!;
        expect(reopened.byId.get(id), id).toMatchObject({ x: before.x, y: before.y });
      }
    },
  );
});

describe('survivors that change in a live flow', () => {
  const modelOf = (graph: Pick<FlowGraph, 'nodes' | 'edges'>) =>
    buildModel(graph.nodes, graph.edges, undefined, false);
  const accounted = (layout: GraphLayout) =>
    [
      ...layout.nodes.map(({ id }) => id),
      ...[...(layout.steady?.waiting.values() ?? [])].flat(),
    ].sort();

  function expectNoOverlap(layout: GraphLayout): void {
    for (const [index, a] of layout.nodes.entries()) {
      for (const b of layout.nodes.slice(index + 1)) {
        expect(overlaps(a.box, b.box), `${a.id} over ${b.id}`).toBe(false);
      }
    }
  }

  // Two pills side by side in a flow down, 20 apart: a longer name makes the first one wider about the same centre.
  const pills = (label: string): FlowGraph => ({
    nodes: [card('a', { form: 'pill', label }), card('b', { form: 'pill' })],
    edges: [],
    groups: [],
  });
  const down: FlowOptions = { direction: 'down', groups: [] };

  it('keeps a card that grew where it was while it still fits', () => {
    const initial = layoutGraph(modelOf(pills('a')), 'flow', 0, undefined, down);
    const next = layoutGraph(modelOf(pills('abcd')), 'flow', 0, initial, down);
    const before = initial.byId.get('a')!;
    const now = next.byId.get('a')!;
    expect(now).toMatchObject({ x: before.x, y: before.y });
    expect(now.box.x1 - now.box.x0).toBeGreaterThan(before.box.x1 - before.box.x0);
    expectNoOverlap(next);
  });

  it('places a card that grew into its neighbour again, instead of drawing it over the neighbour', () => {
    const initial = layoutGraph(modelOf(pills('a')), 'flow', 0, undefined, down);
    const next = layoutGraph(modelOf(pills('abcdefghijklmnop')), 'flow', 0, initial, down);
    expectNoOverlap(next);
    expect(next.byId.get('b')).toMatchObject({
      x: initial.byId.get('b')!.x,
      y: initial.byId.get('b')!.y,
    });
    expect(accounted(next)).toEqual(['a', 'b']);
  });

  it('places a card that moved to another frame again when that frame cannot hold the place it had', () => {
    const groups = [
      { id: 'A', label: 'A' },
      { id: 'B', label: 'B' },
    ];
    const options: FlowOptions = { direction: 'right', groups, spareSlots: 0 };
    const frames = (second: 'A' | 'B'): FlowGraph => ({
      nodes: [
        card('a1', { groupId: 'A' }),
        card('a2', { groupId: second }),
        card('b1', { groupId: 'B' }),
      ],
      edges: [],
      groups,
    });
    const initial = layoutGraph(modelOf(frames('A')), 'flow', 0, undefined, options);
    const next = layoutGraph(modelOf(frames('B')), 'flow', 0, initial, options);
    const frame = (id: string) => next.groups!.find((group) => group.id === id)!.box;
    expect(accounted(next)).toEqual(['a1', 'a2', 'b1']);
    for (const placed of next.nodes) {
      expect(
        contains(frame(placed.groupId!), placed.box),
        `${placed.id} in ${placed.groupId}`,
      ).toBe(true);
    }

    expect(overlaps(frame('A'), frame('B'))).toBe(false);
    expectNoOverlap(next);
  });

  // Two dots side by side in a flow down. A dot draws its label to the right, in the room that its footprint reserves on that side.
  const dots = (status: string | undefined): FlowGraph => ({
    nodes: [
      card('a', status === undefined ? { form: 'dot' } : { form: 'dot', sublabel: status }),
      card('b', { form: 'dot' }),
    ],
    edges: [],
    groups: [],
  });

  it('places a dot again when its longer label would run over a neighbour', () => {
    const status = 'Passed at the third attempt in 0:01';
    const initial = layoutGraph(modelOf(dots(undefined)), 'flow', 0, undefined, down);
    const next = layoutGraph(modelOf(dots(status)), 'flow', 0, initial, down);
    const a = next.byId.get('a')!;
    const b = next.byId.get('b')!;
    expect(
      overlaps(
        labelRect(a.x, a.y, false, 'right', 'a', nodeSublabel(status, 'dot')),
        bodyBox(b.x, b.y, false, 0),
      ),
    ).toBe(false);
    expect(accounted(next)).toEqual(['a', 'b']);
  });

  it('keeps the reading order of the survivors, whichever of them had to be checked', () => {
    const initial = layoutGraph(modelOf(pills('a')), 'flow', 0, undefined, down);
    const next = layoutGraph(modelOf(pills('abcd')), 'flow', 0, initial, down);
    expect(initial.nodes.map(({ id }) => id)).toEqual(['a', 'b']);
    expect(next.nodes.map(({ id }) => id)).toEqual(['a', 'b']);
  });

  it('keeps the reading order across frames when the card of the first frame is the one that had to be checked', () => {
    // A card that gains docks grows only upward and downward, so it fits beside the other frame: it is checked, and recorded after the card of that frame.
    const groups = [
      { id: 'A', label: 'A' },
      { id: 'B', label: 'B' },
    ];
    const options: FlowOptions = { direction: 'right', groups };
    const frames: FlowGraph = {
      nodes: [card('a', { form: 'pill', groupId: 'A' }), card('b', { form: 'pill', groupId: 'B' })],
      edges: [],
      groups,
    };
    const initial = layoutGraph(modelOf(frames), 'flow', 0, undefined, options);
    const next = layoutGraph(modelOf(frames), 'flow', 0, initial, {
      ...options,
      docked: new Map([['a', ['a-leaf']]]),
    });
    expect(initial.nodes.map(({ id }) => id)).toEqual(['a', 'b']);
    expect(next.nodes.map(({ id }) => id)).toEqual(['a', 'b']);
  });
});
