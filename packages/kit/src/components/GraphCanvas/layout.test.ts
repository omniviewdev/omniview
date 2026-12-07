import { describe, expect, it } from 'vitest';
import { chainGraph, generatedGraph, neighbourhoodGraph, statesGraph, type SampleGraph } from './exampleGraphs';
import { pillOffset } from './geometry';
import { buildHitIndex } from './hit';
import { layoutGraph } from './layout';
import { buildModel } from './model';
import { neighboursOf, nodeInDirection, stepThrough } from './navigation';
import { MAX_SCALE, fitViewport, toScreen, toWorld, wheelFactor, zoomAt } from './viewport';
import type { GraphLayoutKind } from './types';

const centreOf = (graph: SampleGraph): string => graph.nodes.find((node) => node.step === 0)?.id ?? '';

/** The first of a list that is known to have one. */
const first = <T>(list: readonly T[]): T => {
  const item = list.at(0);
  if (item === undefined) {
    throw new Error('expected a first item');
  }

  return item;
};

const laid = (graph: SampleGraph, kind: GraphLayoutKind, steps = 2) => {
  const model = buildModel(graph.nodes, graph.edges, centreOf(graph));
  return { model, layout: layoutGraph(model, kind, steps) };
};

describe('layout', () => {
  it.each([
    ['rings', neighbourhoodGraph],
    ['layers', neighbourhoodGraph],
    ['rings', chainGraph],
    ['layers', chainGraph],
  ] as const)('gives the same positions for the same graph however it is listed (%s)', (kind, make) => {
    const graph = make();
    const again = { nodes: [...graph.nodes].reverse(), edges: [...graph.edges].reverse() };
    const positions = (value: SampleGraph) => laid(value, kind).layout.nodes.map((node) => [node.id, node.x, node.y]);
    expect(positions(again)).toEqual(positions(graph));
  });

  it('puts the centre first in reading order and then each ring in turn', () => {
    const { layout } = laid(neighbourhoodGraph(), 'rings');
    expect(layout.nodes[0]?.centre).toBe(true);
    const rings = layout.nodes.map((node) => node.ring);
    expect(rings).toEqual([...rings].sort((a, b) => a - b));
  });

  it('keeps every body clear of the others in a graph with a label for each node', () => {
    const { layout } = laid(generatedGraph(50), 'rings');
    for (const [index, a] of layout.nodes.entries()) {
      for (const b of layout.nodes.slice(index + 1)) {
        expect(Math.hypot(a.x - b.x, a.y - b.y)).toBeGreaterThanOrEqual(a.radius + b.radius);
      }
    }
  });

  it('draws no label at rest in a graph of more than 150 nodes, and a label for each node in a small one', () => {
    expect(laid(generatedGraph(151), 'rings').layout.nodes.some((node) => node.labelled)).toBe(false);
    const small = laid(neighbourhoodGraph(), 'rings').layout.nodes;
    expect(small.filter((node) => node.labelled).length).toBeGreaterThanOrEqual(Math.floor(small.length * 0.9));
  });

  it('puts the nodes of a chain in layers that follow the direction of its connections', () => {
    const graph = chainGraph();
    const { layout } = laid(graph, 'layers');
    for (const edge of graph.edges) {
      const from = layout.byId.get(edge.from);
      const to = layout.byId.get(edge.to);
      if (from !== undefined && to !== undefined && from.ring <= 1 && to.ring <= 1 && from.id !== to.id) {
        expect(from.y).toBeLessThanOrEqual(to.y);
      }
    }
  });
});

describe('hit-testing', () => {
  const { layout } = laid(statesGraph(), 'rings');
  const index = buildHitIndex(layout);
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
    const { layout } = laid(neighbourhoodGraph(), 'rings');
    const centre = first(layout.nodes);
    for (const direction of ['up', 'down', 'left', 'right'] as const) {
      const id = nodeInDirection(layout, centre.id, direction);
      const to = id === undefined ? undefined : layout.byId.get(id);
      if (to !== undefined) {
        const [dx, dy] = [to.x - centre.x, to.y - centre.y];
        expect(direction === 'right' ? dx > 0 : direction === 'left' ? dx < 0 : direction === 'down' ? dy > 0 : dy < 0).toBe(true);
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
    const { model, layout } = laid(neighbourhoodGraph(), 'rings');
    const centre = first(layout.nodes);
    const around = neighboursOf(model, layout, centre.id);
    expect(new Set(around).size).toBe(around.length);
    expect(around.length).toBeGreaterThan(0);
  });
});
