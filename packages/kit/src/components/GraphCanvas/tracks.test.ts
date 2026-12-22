import { describe, expect, it } from 'vitest';
import type { GraphPoint, GraphRect } from './engine';
import { chainGraph, compareGraph, generatedGraph, graphScenarios, hubGraph, neighbourhoodGraph, networkGraph, nodeFormsGraph, reachGraph, statesGraph, trustGraph, type FlowGraph } from './exampleGraphs';
import { unite } from './geometry';
import { layoutGraph, type FlowOptions, type GraphLayout, type PlacedEdge } from './layout';
import { buildModel } from './model';
import { pathPolyline } from './path';
import { routeFlow } from './route';
import { shapeGraph } from './shape';
import { card, clusterBatches, line } from './steadyFixtures';
import type { CanvasEdge, CanvasNode, GraphFlowDirection, GraphGroup } from './types';

/** Two painted lines this close cannot be told apart at any zoom that Fit gives. */
const SAME = 1.5;
const ASPECT = 1280 / 746;

type Leg = { readonly edge: PlacedEdge; readonly axis: 'x' | 'y'; readonly at: number; readonly low: number; readonly high: number };

function legsOf(layout: GraphLayout): Leg[] {
  const legs: Leg[] = [];
  for (const edge of layout.edges) {
    const { kind, points } = edge.route.path;
    for (let i = 1; kind === 'elbow' && i < points.length; i += 1) {
      const a = points.at(i - 1)!;
      const b = points.at(i)!;
      const axis = a.x === b.x ? 'x' : 'y';
      const along = axis === 'x' ? 'y' : 'x';
      legs.push({ edge, axis, at: a[axis], low: Math.min(a[along], b[along]), high: Math.max(a[along], b[along]) });
    }
  }

  return legs.sort((a, b) => a.at - b.at);
}

/** Pairs of rank lines with neither a common source nor a common target that lie on each other for some of their way. */
function falseJoins(layout: GraphLayout): string[] {
  const legs = legsOf(layout);
  const pairs = new Set<string>();
  legs.forEach((a, i) => {
    for (let j = i + 1; j < legs.length && legs.at(j)!.at - a.at < SAME; j += 1) {
      const b = legs.at(j)!;
      if (a.axis === b.axis && a.edge.from !== b.edge.from && a.edge.to !== b.edge.to && Math.min(a.high, b.high) - Math.max(a.low, b.low) > 0.01) {
        pairs.add([a.edge.id, b.edge.id].sort().join(' on '));
      }
    }
  });
  return [...pairs];
}

function draw({ nodes, edges, groups = [] }: Partial<FlowGraph> & Pick<FlowGraph, 'nodes' | 'edges'>, direction: GraphFlowDirection): GraphLayout {
  const shaped = shapeGraph({ nodes, edges, groups });
  const { bundles, docked, groupForSummary } = shaped;
  return layoutGraph(buildModel(shaped.nodes, shaped.edges, undefined, false), 'flow', 2, undefined, { direction, groups: shaped.groups, bundles, docked, groupForSummary, aspect: ASPECT });
}

/** Fourteen pairs and twelve cards of their own: the pairs wrap into rows, and each line has to pass the rows between its two cards. */
function pairsGraph(): FlowGraph {
  const pairs = Array.from({ length: 14 }, (_, i) => i);
  return {
    nodes: [...pairs.flatMap((i) => [card(`svc-${i}`), card(`db-${i}`)]), ...Array.from({ length: 12 }, (_, i) => card(`orphan-${i}`))],
    edges: pairs.map((i) => line(`svc-${i}`, `db-${i}`)),
    groups: [],
  };
}

const examples: Readonly<Record<string, () => Partial<FlowGraph> & Pick<FlowGraph, 'nodes' | 'edges'>>> = {
  ...graphScenarios,
  networkGraph,
  trustGraph,
  nodeFormsGraph,
  chainGraph,
  compareGraph,
  neighbourhoodGraph,
  reachGraph,
  statesGraph,
  hub: () => hubGraph(6, 40),
  generated50: () => generatedGraph(50),
  generated250: () => generatedGraph(250),
  pairs: pairsGraph,
};

/** The Park-Miller generator, so that a failure names a graph that can be made again. */
function numbers(seed: number): () => number {
  let state = seed;
  return () => (state = (state * 48271) % 2147483647) / 2147483647;
}

function expectPartialIsFull(layout: GraphLayout, options: FlowOptions, edges: readonly CanvasEdge[], what: string): void {
  const drawn = edges.filter(({ from, to }) => layout.byId.has(from) && layout.byId.has(to));
  expect(new Map(layout.routing!.routes), what).toEqual(routeFlow({ edges: drawn, byId: layout.byId, flow: layout.flow!, options }).routes);
}

function expectNothingMoved(before: GraphLayout, after: GraphLayout): void {
  for (const { id, x, y } of after.nodes) {
    const old = before.byId.get(id);
    if (old !== undefined) {
      expect([x, y], id).toEqual([old.x, old.y]);
    }
  }
}

describe.each(['right', 'down'] as const)('lines on tracks of their own, direction %s', (direction) => {
  it.each(Object.keys(examples))('%s: no line lies on one that it shares no end with', (name) => {
    expect(falseJoins(draw(examples[name]!(), direction))).toEqual([]);
  });

  it.each(['cluster60', 'cluster250'] as const)('%s: ten live updates keep them apart, move no card and route as a full drawing does', (name) => {
    const initial = graphScenarios[name]();
    const options = { direction, groups: initial.groups };
    let layout = layoutGraph(buildModel(initial.nodes, initial.edges, undefined, false), 'flow', 2, undefined, options);
    let step = 0;
    for (const { nodes, edges } of clusterBatches(initial)) {
      const next = layoutGraph(buildModel(nodes, edges, undefined, false), 'flow', 2, layout, options);
      step += 1;
      expect(falseJoins(next), `step ${step}`).toEqual([]);
      expectNothingMoved(layout, next);
      expectPartialIsFull(next, options, edges, `step ${step}`);
      layout = next;
    }

    expect(step).toBe(10);
  });

  it('holds for graphs of any shape, drawn whole and updated', () => {
    const random = numbers(direction === 'right' ? 5 : 77);
    const pick = (count: number) => Math.floor(random() * count);
    for (let graph = 0; graph < 30; graph += 1) {
      const groups: GraphGroup[] = Array.from({ length: pick(5) }, (_, i) => ({ id: `g${i}`, label: `g${i}`, arrange: random() < 0.3 ? 'packed' : undefined }));
      const make = (id: string): CanvasNode => card(id, { form: random() < 0.15 ? 'dot' : random() < 0.15 ? 'pill' : 'card', groupId: random() < 0.8 ? groups.at(pick(5))?.id : undefined });
      let nodes = Array.from({ length: 10 + pick(60) }, (_, i) => make(`n${i}`));
      let edges: CanvasEdge[] = [];
      const connect = (to: string) => {
        const from = nodes.at(pick(nodes.length))!.id;
        if (from !== to) {
          edges.push(line(from, to, { id: `${from}>${to}/${edges.length}`, role: random() < 0.8 ? 'flow' : 'reference' }));
        }
      };

      nodes.forEach(({ id }, i) => {
        connect(id);
        if (i % 2 === 1) {
          connect(id);
        }
      });

      const options = { direction, groups, aspect: [1.6, 0.6, 3].at(graph % 3) };
      let layout = layoutGraph(buildModel(nodes, edges, undefined, false), 'flow', 2, undefined, options);
      expect(falseJoins(layout), `graph ${graph}`).toEqual([]);
      for (let step = 0; step < 3; step += 1) {
        const gone = new Set(nodes.filter(() => random() < 0.08).map(({ id }) => id));
        nodes = nodes.filter(({ id }) => !gone.has(id));
        edges = edges.filter(({ from, to }) => !gone.has(from) && !gone.has(to));
        for (let i = 0; i < 4; i += 1) {
          const node = make(`new-${step}-${i}`);
          nodes.push(node);
          connect(node.id);
        }

        const next = layoutGraph(buildModel(nodes, edges, undefined, false), 'flow', 2, layout, options);
        expect(falseJoins(next), `graph ${graph}, step ${step}`).toEqual([]);
        expectNothingMoved(layout, next);
        expectPartialIsFull(next, options, edges, `graph ${graph}, step ${step}`);
        layout = next;
      }
    }
  });

  it.each([['trust map', trustGraph], ['pairs', pairsGraph]] as const)('%s: gives the same lines however the connections are listed', (_, make) => {
    const graph = make();
    const paths = (edges: readonly CanvasEdge[]) => draw({ ...graph, edges }, direction).edges.map(({ id, route }) => [id, route.path.points]);
    const expected = paths(graph.edges);
    const random = numbers(11);
    for (let i = 0; i < 20; i += 1) {
      const order = graph.edges.map((edge) => [random(), edge] as const).sort(([a], [b]) => a - b).map(([, edge]) => edge);
      expect(paths(order)).toEqual(expected);
    }
  });

  it('leaves the lines of one source on the track they share, round the same cards', () => {
    const leaves = Array.from({ length: 18 }, (_, i) => `leaf-${String(i)}`);
    const model = buildModel([card('root'), ...leaves.map((id) => card(id))], leaves.map((id) => line('root', id)), undefined, false);
    const layout = layoutGraph(model, 'flow', 2, undefined, { direction, groups: [], aspect: direction === 'right' ? 4 : 0.25 });
    // The router alone puts them there, and nothing moves them.
    for (const { id, route } of layout.edges) {
      expect(route.path, id).toBe(layout.routing!.paths.get(id));
    }

    const legs = legsOf(layout).filter(({ high, low }) => high - low > 1);
    expect(legs.some((a) => legs.some((b) => a.edge !== b.edge && a.edge.to !== b.edge.to && a.axis === b.axis && a.at === b.at && a.low < b.high && b.low < a.high))).toBe(true);
  });

  it.each(['cluster60', 'cluster250', 'release4096'] as const)('%s: no detour goes far outside the frames, and Fit holds the painted lines and no more', (name) => {
    const { bounds, edges, groups, nodes } = draw(graphScenarios[name](), direction);
    const boxes = [...nodes, ...groups!].map(({ box }) => box);
    const frames = boxes.reduce<GraphRect>((a, b) => unite(a, b), boxes.at(0)!);
    const painted = edges.flatMap(({ route }): readonly GraphPoint[] => [...pathPolyline(route.path), ...route.arrow]);
    // Two rows of cards: the most a detour may pass what it goes round.
    for (const { x, y } of painted) {
      expect(x).toBeGreaterThan(frames.x0 - 120.01);
      expect(x).toBeLessThan(frames.x1 + 120.01);
      expect(y).toBeGreaterThan(frames.y0 - 120.01);
      expect(y).toBeLessThan(frames.y1 + 120.01);
    }

    const whole = painted.reduce<GraphRect>((box, { x, y }) => unite(box, { x0: x, y0: y, x1: x, y1: y }), frames);
    // The sampled line can stop a quarter of a unit short of the true one, and a rounded corner inside its point.
    expect(Math.abs(bounds.x0 - whole.x0)).toBeLessThan(3);
    expect(Math.abs(bounds.x1 - whole.x1)).toBeLessThan(3);
    expect(Math.abs(bounds.y0 - whole.y0)).toBeLessThan(3);
    expect(Math.abs(bounds.y1 - whole.y1)).toBeLessThan(3);
  });
});
