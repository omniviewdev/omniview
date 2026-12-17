import { describe, expect, it } from 'vitest';
import { SAMPLE_KINDS, chainGraph, generatedGraph, neighbourhoodGraph, type SampleGraph } from './exampleGraphs';
import { buildHitIndex } from './hit';
import { layoutGraph } from './layout';
import { buildModel } from './model';
import { buildScene } from './scene';

const centreOf = (graph: SampleGraph): string => graph.nodes.find((node) => node.step === 0)?.id ?? '';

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

/** A graph whose names are long, so that no ring has room for them at full length. */
const longNames = (count: number): SampleGraph => {
  const graph = generatedGraph(count);
  return { ...graph, nodes: graph.nodes.map((node) => ({ ...node, label: `${node.label}-with-a-very-long-resource-name` })) };
};

describe('labels', () => {
  it.each([50, 100, 149])('draws the label of every node of a graph of %i nodes', (count) => {
    expect(laid(generatedGraph(count)).layout.nodes.filter((node) => !node.labelled)).toEqual([]);
  });

  it('shortens long names in a crowded graph instead of leaving a label out', () => {
    const { layout } = laid(longNames(120));
    expect(layout.nodes.filter((node) => !node.labelled)).toEqual([]);
    expect(Math.max(...layout.nodes.map((node) => node.label.length))).toBeLessThanOrEqual(26);
  });

  it('thins a graph of more than 150 nodes by drawing no label at rest, never a node', () => {
    const { layout } = laid(generatedGraph(151));
    expect(layout.nodes.length).toBe(151);
    expect(layout.nodes.some((node) => node.labelled)).toBe(false);
  });
});

describe('rings', () => {
  it('are drawn round the centre', () => {
    const { layout } = laid(neighbourhoodGraph());
    const centre = first(layout.nodes);
    expect(layout.rings.length).toBeGreaterThan(0);
    for (const ring of layout.rings) {
      expect([ring.cx, ring.cy]).toEqual([centre.x, centre.y]);
    }
  });
});

describe('connections under a point', () => {
  const { model, layout } = laid(neighbourhoodGraph());
  const scene = buildScene(model, layout, SAMPLE_KINDS, new Map(), String);
  const index = buildHitIndex(layout.nodes, scene.edges);
  const edge = first(layout.edges);
  const middle = edge.route.labelAt;

  it('are found only where the caller can pick them, on the line or on its word', () => {
    const words = { selectedId: undefined, selectedEdgeId: undefined, hoveredEdgeId: undefined };
    expect(buildHitIndex(layout.nodes).at(middle.x, middle.y, 1, words)).toBeUndefined();
    expect(index.at(middle.x, middle.y, 1, words)?.kind).toBe('edge');
    expect(index.at(middle.x + 5000, middle.y + 5000, 1, words)).toBeUndefined();
  });

  it('are found within six pixels of the line at any zoom, and a node beside the line wins', () => {
    for (const k of [0.25, 1, 4]) {
      const at = index.at(middle.x, middle.y + 4 / k, k);
      expect(at?.kind).toBe('edge');
    }

    const centre = first(layout.nodes);
    expect(index.at(centre.x, centre.y, 1)).toEqual({ kind: 'node', id: centre.id });
  });
});

describe('slots', () => {
  it('extends the content used by Fit to the bottom of a slot below a lone centre', () => {
    const { model, layout } = laid(generatedGraph(1));
    const centre = first(layout.nodes);
    const scene = buildScene(model, layout, SAMPLE_KINDS, new Map(), String, [{ id: 'none', nodeId: centre.id, side: 'below', label: 'No dependants' }]);
    const bottom = first(scene.slots).y + 12;
    expect(layout.content.y1).toBeLessThan(bottom);
    expect(scene.content.y1).toBe(bottom);
  });

  it('are placed on their side of their node and are inside the bounds a fit shows', () => {
    const { model, layout } = laid(chainGraph());
    const centre = first(layout.nodes);
    const scene = buildScene(model, layout, SAMPLE_KINDS, new Map(), (step) => String(step), [{ id: 'none', nodeId: centre.id, side: 'below', label: 'No dependants' }]);
    const [slot] = scene.slots;
    expect(slot?.x).toBe(centre.x);
    expect(slot?.y).toBeGreaterThan(centre.y + 60);
    expect(scene.bounds.y1).toBeGreaterThanOrEqual((slot?.y ?? 0) + 12);
    expect(buildScene(model, layout, SAMPLE_KINDS, new Map(), String, [{ id: 'x', nodeId: 'missing', side: 'above', label: 'None' }]).slots).toEqual([]);
  });
});
