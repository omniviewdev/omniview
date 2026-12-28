import { describe, expect, it } from 'vitest';
import type { GraphPoint, GraphRect } from './engine';
import {
  chainGraph,
  compareGraph,
  generatedGraph,
  graphScenarios,
  hubGraph,
  neighbourhoodGraph,
  networkGraph,
  nodeFormsGraph,
  reachGraph,
  statesGraph,
  trustGraph,
  type FlowGraph,
} from './exampleGraphs';
import { BOLD_CHAR_WIDTH, CHAR_WIDTH, unite } from './geometry';
import {
  layoutGraph,
  tidyGraph,
  type FlowOptions,
  type GraphLayout,
  type PlacedEdge,
} from './layout';
import { buildModel } from './model';
import { pathPolyline } from './path';
import { routeFlow } from './route';
import { shapeGraph } from './shape';
import { card, clusterBatches, line } from './steadyFixtures';
import type { CanvasEdge, CanvasNode, GraphFlowDirection, GraphGroup } from './types';

/** Two painted lines this close cannot be told apart at any zoom that Fit gives. */
const SAME = 1.5;
const ASPECT = 1280 / 746;

type Leg = {
  readonly edge: PlacedEdge;
  readonly axis: 'x' | 'y';
  readonly at: number;
  readonly low: number;
  readonly high: number;
};

function legsOf(layout: GraphLayout): Leg[] {
  const legs: Leg[] = [];
  for (const edge of layout.edges) {
    const { kind, points } = edge.route.path;
    for (let i = 1; kind === 'elbow' && i < points.length; i += 1) {
      const a = points.at(i - 1)!;
      const b = points.at(i)!;
      const axis = a.x === b.x ? 'x' : 'y';
      const along = axis === 'x' ? 'y' : 'x';
      legs.push({
        edge,
        axis,
        at: a[axis],
        low: Math.min(a[along], b[along]),
        high: Math.max(a[along], b[along]),
      });
    }
  }

  return legs.sort((a, b) => a.at - b.at);
}

/** Below this two lines are one band at the zoom that shows a large graph. */
const READABLE = 4 - 1e-6;
/** A line this near the border of a frame, along it, is lost in it. */
const BORDER = 4 - 1e-6;

/** Rank lines that run along the border of a frame, or that gave way into its name. */
function onFrames(layout: GraphLayout): string[] {
  const routed = new Set(
    layout.edges.flatMap(({ id }) =>
      layout.routing!.paths.get(id)!.points.flatMap(({ x, y }) => [`x${x}`, `y${y}`]),
    ),
  );
  const found = new Set<string>();
  for (const { edge, axis, at, low, high } of legsOf(layout)) {
    for (const { id, box, label, sublabel = '', labelAt } of layout.groups!) {
      const [near, far, start, end] =
        axis === 'x' ? [box.x0, box.x1, box.y0, box.y1] : [box.y0, box.y1, box.x0, box.x1];
      if (
        Math.min(high, end) - Math.max(low, start) > 20 &&
        Math.min(Math.abs(at - near), Math.abs(at - far)) < BORDER
      ) {
        found.add(`${edge.id} along ${id}`);
      }

      const name = {
        x0: labelAt.x,
        x1: Math.min(
          box.x1,
          labelAt.x +
            label.length * BOLD_CHAR_WIDTH +
            (sublabel === '' ? 0 : 8 + sublabel.length * CHAR_WIDTH),
        ),
        y0: box.y0 + 4,
        y1: box.y0 + 21,
      };
      const inName =
        axis === 'x'
          ? at > name.x0 && at < name.x1 && low < name.y1 && high > name.y0
          : at > name.y0 && at < name.y1 && low < name.x1 && high > name.x0;
      if (inName && !routed.has(`${axis}${at}`)) {
        found.add(`${edge.id} over the name of ${id}`);
      }
    }
  }

  return [...found];
}

/** Pairs of rank lines with neither a common source nor a common target that lie on each other for some of their way. */
function falseJoins(layout: GraphLayout, closer = SAME): string[] {
  const legs = legsOf(layout);
  const pairs = new Set<string>();
  legs.forEach((a, i) => {
    for (let j = i + 1; j < legs.length && legs.at(j)!.at - a.at < closer; j += 1) {
      const b = legs.at(j)!;
      if (
        a.axis === b.axis &&
        a.edge.from !== b.edge.from &&
        a.edge.to !== b.edge.to &&
        Math.min(a.high, b.high) - Math.max(a.low, b.low) > 0.01
      ) {
        pairs.add([a.edge.id, b.edge.id].sort().join(' on '));
      }
    }
  });
  return [...pairs];
}

function draw(
  { nodes, edges, groups = [] }: Partial<FlowGraph> & Pick<FlowGraph, 'nodes' | 'edges'>,
  direction: GraphFlowDirection,
): GraphLayout {
  const shaped = shapeGraph({ nodes, edges, groups });
  const { bundles, docked, groupForSummary } = shaped;
  return layoutGraph(
    buildModel(shaped.nodes, shaped.edges, undefined, false),
    'flow',
    2,
    undefined,
    { direction, groups: shaped.groups, bundles, docked, groupForSummary, aspect: ASPECT },
  );
}

/** Fourteen pairs and twelve cards of their own: the pairs wrap into rows, and each line has to pass the rows between its two cards. */
function pairsGraph(): FlowGraph {
  const pairs = Array.from({ length: 14 }, (_, i) => i);
  return {
    nodes: [
      ...pairs.flatMap((i) => [card(`svc-${i}`), card(`db-${i}`)]),
      ...Array.from({ length: 12 }, (_, i) => card(`orphan-${i}`)),
    ],
    edges: pairs.map((i) => line(`svc-${i}`, `db-${i}`)),
    groups: [],
  };
}

const examples: Readonly<
  Record<string, () => Partial<FlowGraph> & Pick<FlowGraph, 'nodes' | 'edges'>>
> = {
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

function expectPartialIsFull(
  layout: GraphLayout,
  options: FlowOptions,
  edges: readonly CanvasEdge[],
  what: string,
): void {
  const drawn = edges.filter(({ from, to }) => layout.byId.has(from) && layout.byId.has(to));
  expect(new Map(layout.routing!.routes), what).toEqual(
    routeFlow({
      edges: drawn,
      byId: layout.byId,
      flow: layout.flow!,
      options,
      groups: layout.groups,
    }).routes,
  );
}

function expectNothingMoved(before: GraphLayout, after: GraphLayout): void {
  for (const { id, x, y } of after.nodes) {
    const old = before.byId.get(id);
    if (old !== undefined) {
      expect([x, y], id).toEqual([old.x, old.y]);
    }
  }
}

describe.each(['right', 'down'] as const)(
  'lines on tracks of their own, direction %s',
  (direction) => {
    it.each(Object.keys(examples))('%s: no line lies on one that it shares no end with', (name) => {
      expect(falseJoins(draw(examples[name]!(), direction))).toEqual([]);
    });

    it.each(['release', 'cluster60', 'cluster250', 'release4096', 'networkPath'] as const)(
      '%s: a line that gives way keeps off the borders and names of the frames',
      (name) => {
        expect(onFrames(draw(graphScenarios[name](), direction))).toEqual([]);
      },
    );

    it.each(['cluster60', 'cluster250'] as const)(
      '%s: ten live updates keep them apart, move no card and route as a full drawing does',
      (name) => {
        const initial = graphScenarios[name]();
        const options = { direction, groups: initial.groups };
        let layout = layoutGraph(
          buildModel(initial.nodes, initial.edges, undefined, false),
          'flow',
          2,
          undefined,
          options,
        );
        let step = 0;
        for (const { nodes, edges } of clusterBatches(initial)) {
          const next = layoutGraph(
            buildModel(nodes, edges, undefined, false),
            'flow',
            2,
            layout,
            options,
          );
          step += 1;
          expect(falseJoins(next), `step ${step}`).toEqual([]);
          expect(onFrames(next), `step ${step}`).toEqual([]);
          expectNothingMoved(layout, next);
          expectPartialIsFull(next, options, edges, `step ${step}`);
          layout = next;
        }

        expect(step).toBe(10);
      },
    );

    it('holds for graphs of any shape, drawn whole and updated', () => {
      const random = numbers(direction === 'right' ? 5 : 77);
      const pick = (count: number) => Math.floor(random() * count);
      for (let graph = 0; graph < 30; graph += 1) {
        const groups: GraphGroup[] = Array.from({ length: pick(5) }, (_, i) => ({
          id: `g${i}`,
          label: `g${i}`,
          arrange: random() < 0.3 ? 'packed' : undefined,
        }));
        const make = (id: string): CanvasNode =>
          card(id, {
            form: random() < 0.15 ? 'dot' : random() < 0.15 ? 'pill' : 'card',
            groupId: random() < 0.8 ? groups.at(pick(5))?.id : undefined,
          });
        let nodes = Array.from({ length: 10 + pick(60) }, (_, i) => make(`n${i}`));
        let edges: CanvasEdge[] = [];
        const connect = (to: string) => {
          const from = nodes.at(pick(nodes.length))!.id;
          if (from !== to) {
            edges.push(
              line(from, to, {
                id: `${from}>${to}/${edges.length}`,
                role: random() < 0.8 ? 'flow' : 'reference',
              }),
            );
          }
        };

        nodes.forEach(({ id }, i) => {
          connect(id);
          if (i % 2 === 1) {
            connect(id);
          }
        });

        const options = { direction, groups, aspect: [1.6, 0.6, 3].at(graph % 3) };
        let layout = layoutGraph(
          buildModel(nodes, edges, undefined, false),
          'flow',
          2,
          undefined,
          options,
        );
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

          const next = layoutGraph(
            buildModel(nodes, edges, undefined, false),
            'flow',
            2,
            layout,
            options,
          );
          expect(falseJoins(next), `graph ${graph}, step ${step}`).toEqual([]);
          expectNothingMoved(layout, next);
          expectPartialIsFull(next, options, edges, `graph ${graph}, step ${step}`);
          layout = next;
        }
      }
    });

    it('makes room for lines that a live update drew too close, in Tidy and not before', () => {
      const random = numbers(direction === 'right' ? 3 : 8);
      const pick = (count: number) => Math.floor(random() * count);
      let crowded = 0;
      for (let graph = 0; graph < 8; graph += 1) {
        const nodes = Array.from({ length: 40 }, (_, i) => card(`n${i}`));
        const edges = nodes
          .map(({ id }, i) => line(nodes.at(pick(nodes.length))!.id, id, { id: `e${i}` }))
          .filter(({ from, to }) => from !== to);
        const options = { direction, groups: [], aspect: 1.6 };
        const drawn = layoutGraph(
          buildModel(nodes, edges, undefined, false),
          'flow',
          2,
          undefined,
          options,
        );
        expect(falseJoins(drawn, READABLE), `graph ${graph}`).toEqual([]);
        const more = Array.from({ length: 90 }, (_, i) =>
          line(nodes.at(pick(nodes.length))!.id, nodes.at(i % nodes.length)!.id, {
            id: `more-${i}`,
          }),
        ).filter(({ from, to }) => from !== to);
        const model = buildModel(nodes, [...edges, ...more], undefined, false);
        const live = layoutGraph(model, 'flow', 2, drawn, options);
        expectNothingMoved(drawn, live);
        crowded += falseJoins(live, READABLE).length;
        expect(
          falseJoins(tidyGraph(model, live, options), READABLE),
          `graph ${graph}, after Tidy`,
        ).toEqual([]);
      }

      // The updates did fill aisles: otherwise Tidy had nothing to widen.
      expect(crowded).toBeGreaterThan(0);
    });

    it.each([
      ['trust map', trustGraph],
      ['pairs', pairsGraph],
    ] as const)('%s: gives the same lines however the connections are listed', (_, make) => {
      const graph = make();
      const paths = (edges: readonly CanvasEdge[]) =>
        draw({ ...graph, edges }, direction).edges.map(({ id, route }) => [id, route.path.points]);
      const expected = paths(graph.edges);
      const random = numbers(11);
      for (let i = 0; i < 20; i += 1) {
        const order = graph.edges
          .map((edge) => [random(), edge] as const)
          .sort(([a], [b]) => a - b)
          .map(([, edge]) => edge);
        expect(paths(order)).toEqual(expected);
      }
    });

    it('leaves the lines of one source on the track they share, round the same cards', () => {
      const leaves = Array.from({ length: 18 }, (_, i) => `leaf-${String(i)}`);
      const model = buildModel(
        [card('root'), ...leaves.map((id) => card(id))],
        leaves.map((id) => line('root', id)),
        undefined,
        false,
      );
      const layout = layoutGraph(model, 'flow', 2, undefined, {
        direction,
        groups: [],
        aspect: direction === 'right' ? 4 : 0.25,
      });
      // The router alone puts them there, and nothing moves them.
      for (const { id, route } of layout.edges) {
        expect(route.path, id).toBe(layout.routing!.paths.get(id));
      }

      const legs = legsOf(layout).filter(({ high, low }) => high - low > 1);
      expect(
        legs.some((a) =>
          legs.some(
            (b) =>
              a.edge !== b.edge &&
              a.edge.to !== b.edge.to &&
              a.axis === b.axis &&
              a.at === b.at &&
              a.low < b.high &&
              b.low < a.high,
          ),
        ),
      ).toBe(true);
    });

    it.each(['cluster60', 'cluster250', 'release4096'] as const)(
      '%s: no detour goes far outside the frames, and Fit holds the painted lines and no more',
      (name) => {
        const { bounds, edges, groups, nodes } = draw(graphScenarios[name](), direction);
        const boxes = [...nodes, ...groups!].map(({ box }) => box);
        const frames = boxes.reduce<GraphRect>((a, b) => unite(a, b), boxes.at(0)!);
        const painted = edges.flatMap(({ route }): readonly GraphPoint[] => [
          ...pathPolyline(route.path),
          ...route.arrow,
        ]);
        // Two rows of cards: the most a detour may pass what it goes round.
        for (const { x, y } of painted) {
          expect(x).toBeGreaterThan(frames.x0 - 120.01);
          expect(x).toBeLessThan(frames.x1 + 120.01);
          expect(y).toBeGreaterThan(frames.y0 - 120.01);
          expect(y).toBeLessThan(frames.y1 + 120.01);
        }

        const whole = painted.reduce<GraphRect>(
          (box, { x, y }) => unite(box, { x0: x, y0: y, x1: x, y1: y }),
          frames,
        );
        // The sampled line can stop a quarter of a unit short of the true one, and a rounded corner inside its point.
        expect(Math.abs(bounds.x0 - whole.x0)).toBeLessThan(3);
        expect(Math.abs(bounds.x1 - whole.x1)).toBeLessThan(3);
        expect(Math.abs(bounds.y0 - whole.y0)).toBeLessThan(3);
        expect(Math.abs(bounds.y1 - whole.y1)).toBeLessThan(3);
      },
    );
  },
);

it.each([2, 42, 391])(
  'widens an aisle between wrapped cards that has no room for its lines (graph %d)',
  (seed) => {
    const random = numbers(seed);
    const pick = (count: number) => Math.floor(random() * count);
    const groups: GraphGroup[] = ['a', 'b', 'c'].map((id) => ({ id, label: id }));
    const nodes = Array.from({ length: 12 }, (_, i) =>
      card(`n${i}`, { groupId: groups.at(i % 3)!.id }),
    );
    const edges = Array.from({ length: 48 }, (_, i) =>
      line(`n${pick(12)}`, `n${i % 12}`, { id: `e${i}` }),
    ).filter(({ from, to }) => from !== to);
    const layout = layoutGraph(buildModel(nodes, edges, undefined, false), 'flow', 2, undefined, {
      direction: 'down',
      groups,
      aspect: 0.3,
    });
    expect(falseJoins(layout, READABLE)).toEqual([]);
    // The rows and frames keep their order, and every card stays inside its frame.
    for (const { box, groupId } of layout.nodes) {
      const frame = layout.groups!.find(({ id }) => id === groupId)!.box;
      expect(box.x0 > frame.x0 && box.x1 < frame.x1 && box.y0 > frame.y0 && box.y1 < frame.y1).toBe(
        true,
      );
    }
  },
);

/** Up to 210 cards, pills and dots in frames that wrap, pack or nest, with lines of every role: some of their aisles are full. */
function mixedGraph(seed: number, sublabel?: string) {
  const random = numbers((seed * 7919 + 12345) % 2147483647);
  for (let i = 0; i < 8; i += 1) {
    random();
  }

  const pick = (count: number) => Math.floor(random() * count);
  const groups: GraphGroup[] = Array.from({ length: pick(6) }, (_, i) => ({
    id: `g${i}`,
    label: `g${i}`,
    sublabel,
    arrange: ([undefined, 'packed', 'aligned'] as const)[pick(3)],
    parentId: i > 1 && random() < 0.3 ? `g${pick(i - 1)}` : undefined,
  }));
  const lanes =
    random() < 0.25 ? [0, 1, 2, 3].map((tier) => ({ label: `l${tier}`, tier })) : undefined;
  const nodes = Array.from({ length: 10 + pick(seed % 3 === 0 ? 200 : 70) }, (_, i) =>
    card(`n${i}`, {
      step: pick(5),
      form: random() < 0.12 ? 'dot' : random() < 0.15 ? 'pill' : 'card',
      groupId: groups.length > 0 && random() < 0.8 ? groups[pick(groups.length)]!.id : undefined,
      tier: random() < 0.3 ? pick(4) : undefined,
    }),
  );
  const edges: CanvasEdge[] = [];
  const hub = random() < 0.3;
  const ranked = 0.5 + 0.5 * random();
  const connect = (to: string) => {
    const from =
      hub && random() < 0.4
        ? nodes[pick(3)]!.id
        : random() < 0.03
          ? to
          : nodes[pick(nodes.length)]!.id;
    edges.push(
      line(from, to, {
        id: `e${edges.length}/${from}>${to}`,
        role: random() < ranked ? (random() < 0.5 ? 'flow' : 'hierarchy') : 'reference',
        label: random() < 0.2 ? 'calls' : undefined,
      }),
    );
  };

  for (const { id } of nodes) {
    if (random() < 0.9) {
      connect(id);
    }

    if (random() < 0.5) {
      connect(id);
    }
  }

  return { nodes, edges, groups, lanes, aspect: [1.6, 0.6, 3, undefined][pick(4)] };
}

/** The number of the last of ten presses of Tidy that moved a card or changed a line. */
function lastChange(
  nodes: readonly CanvasNode[],
  edges: readonly CanvasEdge[],
  options: FlowOptions,
): number {
  const model = buildModel(nodes, edges, undefined, false);
  const drawn = ({ nodes: cards, edges: lines, bounds }: GraphLayout) =>
    JSON.stringify([
      bounds,
      cards.map(({ id, x, y }) => [id, x, y]),
      lines.map(({ id, route }) => [id, route.path.points]),
    ]);
  let layout = layoutGraph(model, 'flow', 2, undefined, options);
  let before = drawn(layout);
  let last = 0;
  for (let press = 1; press <= 10; press += 1) {
    layout = tidyGraph(model, layout, options);
    const after = drawn(layout);
    last = after === before ? last : press;
    before = after;
  }

  return last;
}

describe.each(['right', 'down'] as const)('Tidy pressed ten times, direction %s', (direction) => {
  it.each(Object.keys(examples))('%s: the first press settles it', (name) => {
    const { nodes, edges, groups = [] } = examples[name]!();
    const { bundles, docked, groupForSummary, ...shaped } = shapeGraph({ nodes, edges, groups });
    expect(
      lastChange(shaped.nodes, shaped.edges, {
        direction,
        groups: shaped.groups,
        bundles,
        docked,
        groupForSummary,
        aspect: ASPECT,
      }),
    ).toBeLessThanOrEqual(1);
  });

  it.each(
    direction === 'right'
      ? [102, 108, 114, 277, 303, 339, 369]
      : [36, 108, 132, 171, 174, 233, 241, 277, 414],
  )('graph %d, with full aisles, settles at the first or second press', (seed) => {
    const { nodes, edges, ...options } = mixedGraph(seed);
    expect(lastChange(nodes, edges, { ...options, direction })).toBeLessThanOrEqual(2);
  });
});

it.each([
  ['right', 145],
  ['right', 187],
  ['down', 171],
  ['down', 210],
  ['down', 233],
] as const)(
  'keeps a line that gives way out of the second line of a frame name, direction %s, graph %d',
  (direction, seed) => {
    const { nodes, edges, ...options } = mixedGraph(seed, 'a second line of words');
    const layout = layoutGraph(buildModel(nodes, edges, undefined, false), 'flow', 2, undefined, {
      ...options,
      direction,
    });
    expect(layout.groups!.some(({ sublabel }) => sublabel !== undefined)).toBe(true);
    expect(onFrames(layout).filter((what) => what.includes('name'))).toEqual([]);
  },
);
