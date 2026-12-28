import { describe, expect, it } from 'vitest';
import type { GraphPoint, GraphRect } from './engine';
import { graphScenarios, networkGraph, trustGraph, type FlowGraph } from './exampleGraphs';
import { flowBox, flowDockBoxes, flowPillBox } from './geometry';
import { layoutGraph, type GraphLayout, type PlacedNode } from './layout';
import { buildModel } from './model';
import { shapeGraph } from './shape';
import type { CanvasEdge, CanvasNode, GraphFlowDirection, GraphGroup } from './types';

const scenarios = {
  ...graphScenarios,
  network: networkGraph,
  trust: (): FlowGraph => ({ ...trustGraph(), groups: [] }),
};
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
const flow = (graph: FlowGraph, direction: GraphFlowDirection, aspect = 1.6): GraphLayout =>
  layoutGraph(buildModel(graph.nodes, graph.edges, undefined, false), 'flow', 0, undefined, {
    direction,
    groups: graph.groups,
    aspect,
  });

function shuffle<T>(input: readonly T[], seed: number): T[] {
  const result = [...input];
  for (let index = result.length - 1; index > 0; index -= 1) {
    seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
    const pick = Math.floor((seed / 0x100000000) * (index + 1));
    [result[index], result[pick]] = [result.at(pick)!, result.at(index)!];
  }

  return result;
}

function drawing(layout: GraphLayout) {
  return {
    nodes: layout.nodes.map(({ id, x, y, box }) => ({ id, x, y, box })),
    edges: layout.edges,
    groups: layout.groups,
    groupPaths: layout.groupPaths,
    bounds: layout.bounds,
    flow: layout.flow,
  };
}

const contains = (outer: GraphRect, inner: GraphRect) =>
  outer.x0 <= inner.x0 && outer.x1 >= inner.x1 && outer.y0 <= inner.y0 && outer.y1 >= inner.y1;
const intersects = (a: GraphRect, b: GraphRect) =>
  a.x0 < b.x1 && a.x1 > b.x0 && a.y0 < b.y1 && a.y1 > b.y0;

function expectDisjoint(
  entries: ReadonlyArray<{ readonly id: string; readonly box: GraphRect }>,
): void {
  const sorted = [...entries].sort((a, b) => a.box.x0 - b.box.x0);
  for (const [index, a] of sorted.entries()) {
    for (let next = index + 1; next < sorted.length; next += 1) {
      const b = sorted.at(next)!;
      if (b.box.x0 >= a.box.x1) {
        break;
      }

      if (intersects(a.box, b.box)) {
        throw new Error(`${a.id} and ${b.id} overlap`);
      }
    }
  }
}

function expectFrames(graph: FlowGraph, layout: GraphLayout): void {
  const groups = new Map(graph.groups.map((group) => [group.id, group]));
  const placedGroups = new Map((layout.groups ?? []).map((group) => [group.id, group]));
  const siblings = new Map<string | undefined, Array<{ id: string; box: GraphRect }>>();
  for (const frame of placedGroups.values()) {
    const group = groups.get(frame.id)!;
    const peers = siblings.get(group.parentId) ?? [];
    peers.push(frame);
    siblings.set(group.parentId, peers);
    if (group.parentId !== undefined) {
      const parent = placedGroups.get(group.parentId);
      expect(
        parent !== undefined && contains(parent.box, frame.box),
        `nested frame ${frame.id}`,
      ).toBe(true);
    }
  }

  for (const peers of siblings.values()) {
    expectDisjoint(peers);
  }

  for (const member of graph.nodes) {
    const box = layout.byId.get(member.id)!.box;
    const ancestors = new Set<string>();
    for (let id = member.groupId; id !== undefined; id = groups.get(id)?.parentId) {
      ancestors.add(id);
      const frame = placedGroups.get(id);
      expect(frame !== undefined && contains(frame.box, box), `${member.id} belongs to ${id}`).toBe(
        true,
      );
    }

    for (const frame of placedGroups.values()) {
      if (!ancestors.has(frame.id) && intersects(box, frame.box)) {
        throw new Error(`${member.id} intersects unrelated frame ${frame.id}`);
      }
    }
  }
}

function expectContiguousChildren(
  graph: FlowGraph,
  layout: GraphLayout,
  direction: GraphFlowDirection,
): void {
  const input = new Map(graph.nodes.map((member) => [member.id, member]));
  const { rank, parent } = layout.flow!;
  const main = direction === 'right' ? 'x' : 'y';
  const cross = direction === 'right' ? 'y' : 'x';
  const rows = new Map<string, PlacedNode[]>();
  for (const placed of layout.nodes) {
    // Wrapped siblings may occupy more than one physical row in the same logical rank.
    const key = JSON.stringify([input.get(placed.id)!.groupId, rank.get(placed.id), placed[main]]);
    const row = rows.get(key) ?? [];
    row.push(placed);
    rows.set(key, row);
  }

  for (const row of rows.values()) {
    row.sort((a, b) => a[cross] - b[cross]);
    const runs = new Set<string>();
    let previous: string | undefined;
    for (const { id } of row) {
      const candidate = parent.get(id);
      const owner =
        candidate !== undefined && input.get(candidate)?.groupId === input.get(id)?.groupId
          ? candidate
          : undefined;
      if (owner !== undefined && owner !== previous) {
        if (runs.has(owner)) {
          throw new Error(`The children of ${owner} split in rank ${rank.get(id)}`);
        }

        runs.add(owner);
      }

      previous = owner;
    }
  }
}

function axes(direction: GraphFlowDirection) {
  return direction === 'right'
    ? ({ main: 'x', cross: 'y', start: 'x0', end: 'x1', low: 'y0', high: 'y1' } as const)
    : ({ main: 'y', cross: 'x', start: 'y0', end: 'y1', low: 'x0', high: 'x1' } as const);
}

describe.each(['right', 'down'] as const)('flow structure, direction %s', (direction) => {
  for (const [name, make] of Object.entries(scenarios)) {
    it(`${name}: places the shaped graph without overlaps and keeps all positions and paths through 20 shuffles`, () => {
      // Shuffle after shaping so normalization in the shaper cannot mask layout order dependence.
      const { nodes, edges, groups } = shapeGraph(make());
      const graph = { nodes, edges, groups };
      expect(nodes.length).toBeLessThanOrEqual(250);
      const initial = flow(graph, direction);
      expect(initial.nodes.map(({ id }) => id).sort()).toEqual(nodes.map(({ id }) => id).sort());
      expect(initial.edges.map(({ id, from, to }) => [id, from, to])).toEqual(
        edges.map(({ id, from, to }) => [id, from, to]),
      );
      for (const { id, box } of initial.nodes) {
        expect(
          Object.values(box).every(Number.isFinite) && box.x0 < box.x1 && box.y0 < box.y1,
          `${id} has a drawable box`,
        ).toBe(true);
      }

      expectDisjoint(initial.nodes);
      expectFrames(graph, initial);
      expectContiguousChildren(graph, initial, direction);

      const expected = drawing(initial);
      for (let index = 0; index < 20; index += 1) {
        const seed = Math.imul(index + 1, 0x9e3779b9);
        const shuffled = {
          nodes: shuffle(nodes, seed ^ 0x17ad0000),
          edges: shuffle(edges, seed ^ 0xe6490000),
          groups: shuffle(groups, seed ^ 0x72170000),
        };
        expect(drawing(flow(shuffled, direction)), `shuffle ${index + 1}`).toEqual(expected);
      }
    });
  }

  it('keeps common-frame subtrees intact and centres parents over their children', () => {
    const groupId = 'shared';
    const graph = {
      groups: [{ id: groupId, label: 'Shared frame', arrange: 'aligned' }] as const,
      nodes: ['p', 'q', 'a', 'b', 'c', 'd', 'w', 'x', 'y', 'z'].map((id) => node(id, { groupId })),
      edges: [
        line('p', 'a'),
        line('p', 'c'),
        line('q', 'b'),
        line('q', 'd'),
        line('a', 'z'),
        line('b', 'w'),
        line('c', 'x'),
        line('d', 'y'),
        line('d', 'z'),
        line('c', 'w'),
      ],
    };
    const layout = flow(graph, direction);
    const { cross } = axes(direction);
    const at = (id: string) => layout.byId.get(id)![cross];
    const ownersInOrder = (ids: string[], owners: Readonly<Record<string, string>>) =>
      ids.sort((a, b) => at(a) - at(b)).map((id) => owners[id]);
    expectContiguousChildren(graph, layout, direction);
    const children = ownersInOrder(['a', 'b', 'c', 'd'], { a: 'p', b: 'q', c: 'p', d: 'q' });
    expect(children).toEqual(at('p') < at('q') ? ['p', 'p', 'q', 'q'] : ['q', 'q', 'p', 'p']);
    expect(ownersInOrder(['w', 'x', 'y', 'z'], { w: 'q', x: 'p', y: 'q', z: 'p' })).toEqual(
      children,
    );
    expect(at('p')).toBeCloseTo((at('a') + at('c')) / 2, 1);
    expect(at('q')).toBeCloseTo((at('b') + at('d')) / 2, 1);
  });

  it('wraps a shallow fan to suit the viewport without changing its ranks', () => {
    const children = Array.from({ length: 32 }, (_, index) => node(`leaf-${index}`));
    const graph = {
      nodes: [node('root'), ...children],
      edges: children.map(({ id }) => line('root', id)),
      groups: [],
    };
    const wideAcross = direction === 'right' ? 0.2 : 25;
    const narrowAcross = direction === 'right' ? 4 : 0.25;
    const unwrapped = flow(graph, direction, wideAcross);
    const wrapped = flow(graph, direction, narrowAcross);
    const { main, low, high } = axes(direction);
    const rows = (layout: GraphLayout) =>
      new Set(children.map(({ id }) => layout.byId.get(id)![main])).size;
    expect(rows(unwrapped)).toBe(1);
    expect(rows(wrapped)).toBeGreaterThan(1);
    expect(wrapped.bounds[high] - wrapped.bounds[low]).toBeLessThan(
      unwrapped.bounds[high] - unwrapped.bounds[low],
    );
    expect(wrapped.flow!.rank).toEqual(unwrapped.flow!.rank);
    expect(wrapped.nodes.map(({ id }) => id).sort()).toEqual(
      graph.nodes.map(({ id }) => id).sort(),
    );
    expectDisjoint(wrapped.nodes);
  });

  it('keeps up to three cards of a rank abreast in a pane of any shape: folded, they would stand in line with the next rank', () => {
    // Two owners with one part each and a card that a part refers to, in one frame, and other lines between them.
    const inFrame = (id: string) => node(id, { groupId: 'frame' });
    const graph = {
      nodes: [
        inFrame('part'),
        inFrame('entry'),
        inFrame('route'),
        inFrame('owner'),
        inFrame('account'),
        node('host'),
      ],
      edges: [
        line('entry', 'route'),
        line('owner', 'part'),
        line('entry', 'part', 'reference'),
        line('route', 'part', 'reference'),
        line('host', 'part', 'reference'),
        line('account', 'part'),
      ],
      groups: [{ id: 'frame', label: 'frame' }],
    };
    const { main } = axes(direction);
    for (const aspect of [0.1, 1, 1.6, 4.4, 10]) {
      const at = (id: string) => flow(graph, direction, aspect).byId.get(id)![main];
      expect(at('owner')).toBe(at('entry'));
      expect(at('account')).toBe(at('entry'));
      expect(at('part')).toBe(at('route'));
      expect(at('part')).toBeGreaterThan(at('entry'));
    }
  });

  it('shares rank coordinates in aligned frames and sizes packed frames independently', () => {
    const nodes = [
      ...['a', 'b'].map((id) => node(id, { groupId: 'small', form: 'dot' })),
      ...Array.from({ length: 9 }, (_, index) =>
        node(`large-${index}`, { groupId: 'large', form: 'stack' }),
      ),
    ];
    const internal = [
      line('a', 'b'),
      ...Array.from({ length: 8 }, (_, index) => line(`large-${index}`, `large-${index + 1}`)),
    ];
    const groups: readonly GraphGroup[] = [
      { id: 'small', label: 'Small' },
      { id: 'large', label: 'Large' },
    ];
    const arranged = (edges: readonly CanvasEdge[], arrange?: GraphGroup['arrange']) =>
      flow({ nodes, edges, groups: groups.map((group) => ({ ...group, arrange })) }, direction);
    const packed = arranged(internal, 'packed');
    const aligned = arranged(internal, 'aligned');
    const { main } = axes(direction);
    const at = (layout: GraphLayout, id: string) => layout.byId.get(id)![main];
    const distance = (layout: GraphLayout) => at(layout, 'b') - at(layout, 'a');
    expect(at(aligned, 'a')).toBe(at(aligned, 'large-0'));
    expect(at(aligned, 'b')).toBe(at(aligned, 'large-1'));
    expect(distance(packed)).toBeGreaterThan(0);
    expect(distance(packed)).toBeLessThan(distance(aligned));
    expectFrames({ nodes, edges: internal, groups }, packed);
    expectFrames({ nodes, edges: internal, groups }, aligned);

    const reference = [...internal, line('a', 'large-1', 'reference')];
    expect(drawing(arranged(reference))).toEqual(drawing(arranged(reference, 'packed')));
    // Exactly one spine line in ten crosses frames: the automatic mode must align them.
    const shared = [...internal, line('a', 'large-1')];
    expect(drawing(arranged(shared))).toEqual(drawing(arranged(shared, 'aligned')));
  });

  it('encloses rank boxes in their bands and reserves a clear track across each intervening band', () => {
    const nodes = [
      node('start'),
      node('one', { form: 'stack' }),
      node('two'),
      node('end'),
      node('branch', { form: 'dot' }),
    ];
    const edges = [
      line('start', 'one'),
      line('one', 'two'),
      line('two', 'end'),
      line('start', 'branch'),
      line('start', 'end'),
      line('end', 'branch', 'reference'),
    ];
    const layout = flow({ nodes, edges, groups: [] }, direction);
    const { bands, corridors, rank } = layout.flow!;
    const { main, cross, start, end, low, high } = axes(direction);
    expect(bands.map((band) => band.rank)).toEqual([0, 1, 2, 3]);
    for (const [index, band] of bands.entries()) {
      expect(band.start).toBeLessThan(band.end);
      if (index > 0) {
        expect(bands.at(index - 1)!.end).toBeLessThan(band.start);
      }

      for (const { id, box } of layout.nodes) {
        if (rank.get(id) === band.rank) {
          expect(box[start]).toBeGreaterThanOrEqual(band.start);
          expect(box[end]).toBeLessThanOrEqual(band.end);
        }
      }
    }

    const track = corridors.get('start>end') ?? [];
    expect([...corridors.keys()]).toEqual(['start>end']);
    const spans = (a: GraphPoint, b: GraphPoint, from: number, to: number) =>
      a[cross] === b[cross] &&
      Math.min(a[main], b[main]) <= from &&
      Math.max(a[main], b[main]) >= to;
    for (const band of bands.slice(1, -1)) {
      const obstructions = layout.nodes.filter(({ id }) => rank.get(id) === band.rank);
      expect(
        track.some((to, index) => {
          const from = track[index - 1];
          return (
            from !== undefined &&
            spans(from, to, band.start, band.end) &&
            obstructions.every(({ box }) => from[cross] < box[low] || from[cross] > box[high])
          );
        }),
        `clear track across rank ${band.rank}`,
      ).toBe(true);
    }
  });
});

describe('flow frames', () => {
  it('keeps a docked row and the count pill below it apart without resizing the body', () => {
    const nodes = [node('upper'), node('lower', { hiddenConnections: 99 })];
    const docked = new Map([
      ['upper', ['leaf-a']],
      ['lower', ['leaf-b']],
    ]);
    const placed = layoutGraph(buildModel(nodes, [], undefined, false), 'flow', 0, undefined, {
      direction: 'right',
      groups: [],
      docked,
    }).nodes;
    const sorted = [...placed].sort((a, b) => a.y - b.y);
    const upper = sorted.at(0)!;
    const lower = sorted.at(1)!;
    const body = flowBox(node('upper'));
    for (const { box } of sorted) {
      expect(box.y1 - box.y0).toBe(body.y1 - body.y0);
    }

    const dock = flowDockBoxes(upper.box, 1).at(0)!;
    const pill = flowPillBox(lower.box, 99, true);
    expect(dock.y1).toBeLessThanOrEqual(pill.y0);
  });

  it('never draws a frame heading past a budget under six characters, in a frame as narrow as one short pill flowing right', () => {
    const nodes = [node('i', { form: 'pill', groupId: 'g' })];
    const label = flow(
      { nodes, edges: [], groups: [{ id: 'g', label: 'production' }] },
      'right',
    ).groups!.at(0)!.label;
    expect(Array.from(label).length).toBeLessThanOrEqual(5);
    expect(label.startsWith('prod')).toBe(true);
  });

  it.each(['right', 'down'] as const)(
    'never draws the heading of a frame that a live update made past that budget either, flowing %s',
    (direction) => {
      // A frame made by an update is as wide as its first member, and not as wide as the card it would close into.
      const groups = [{ id: 'g', label: 'production' }];
      const options = { direction, groups };
      const before = layoutGraph(
        buildModel(
          [node('i', { form: 'pill' }), node('other', { form: 'pill' })],
          [],
          undefined,
          false,
        ),
        'flow',
        0,
        undefined,
        options,
      );
      const update = layoutGraph(
        buildModel(
          [node('i', { form: 'pill', groupId: 'g' }), node('other', { form: 'pill' })],
          [],
          undefined,
          false,
        ),
        'flow',
        0,
        before,
        options,
      );
      const frame = update.groups!.at(0)!;
      expect(frame.id).toBe('g');
      expect(frame.box.x1 - frame.box.x0).toBeLessThan(70);
      expect(Array.from(frame.label).length).toBeLessThanOrEqual(5);
      expect(frame.label.startsWith('prod')).toBe(true);
    },
  );

  it('never draws a frame narrower than the card it closes into, so that its neighbours stay clear when it closes in place', () => {
    // Two frames side by side with one pill each, flowing down: they stand 16 apart and neither can grow into the other.
    const nodes = [
      node('i', { form: 'pill', groupId: 'g' }),
      node('j', { form: 'pill', groupId: 'h' }),
    ];
    const layout = flow(
      {
        nodes,
        edges: [],
        groups: [
          { id: 'g', label: 'production' },
          { id: 'h', label: 'staging' },
        ],
      },
      'down',
    );
    expect(layout.groups!.map(({ box }) => box.x1 - box.x0)).toEqual([184, 184]);
    expect(layout.groups!.map(({ label }) => label)).toEqual(['production', 'staging']);
  });
});
