import { describe, expect, it } from 'vitest';
import { graphScenarios } from './exampleGraphs';
import { layoutGraph, type FlowOptions, type GraphLayout } from './layout';
import { buildModel, type GraphModel } from './model';
import { buildScene, type SceneBefore } from './scene';
import { shapeGraph, type ShapeInput } from './shape';
import { graphStatus } from './status';
import type { CanvasNode, GraphKind } from './types';

const KINDS: Readonly<Record<string, GraphKind>> = {};

/** A drawing as the canvas makes it: shaped, placed from the drawing before it, painted, and its scene, with and without the scene before it. */
function draw(input: ShapeInput, seed?: { readonly layout: GraphLayout; readonly model: GraphModel; readonly scene: SceneBefore['scene'] }) {
  const shaped = shapeGraph(input);
  const model = buildModel(shaped.nodes, shaped.edges, undefined, false);
  const originals = new Map(input.nodes.map((node) => [node.id, node]));
  const flow: FlowOptions = { direction: 'right', groups: shaped.groups, docked: shaped.docked, groupForSummary: shaped.groupForSummary, bundles: shaped.bundles };
  const layout = layoutGraph(model, 'flow', 2, seed?.layout, flow);
  const paint = graphStatus(buildModel(input.nodes, input.edges, undefined, false), shaped, undefined);
  const make = (before?: SceneBefore) => buildScene(model, layout, KINDS, new Map(), String, [], shaped, originals, paint, undefined, before);
  return { model, layout, scene: make(), reused: make(seed) };
}

describe('a scene made from the one before it', () => {
  const { nodes, edges, groups } = graphScenarios.cluster60();
  const input: ShapeInput = { nodes, edges, groups };
  const first = draw(input);
  const change = (update: (node: CanvasNode, index: number) => CanvasNode | undefined): ShapeInput => ({
    ...input, nodes: nodes.map(update).filter((node) => node !== undefined),
  });

  it.each([
    ['a node that left', change((node, i) => i === 7 ? undefined : node)],
    ['new words, states and statuses', change((node, i) => i % 5 === 0 ? { ...node, label: `${node.label}!`, activity: 'error', status: { role: 'error', label: 'Failing' } } : node)],
    ['a renamed frame', { ...input, groups: groups.map((group) => ({ ...group, label: `${group.label} (new)` })) }],
    ['a closed frame', { ...input, groups: groups.map((group, i) => i === 0 ? { ...group, collapsed: true } : group) }],
    ['another word on a line', { ...input, edges: edges.map((edge, i) => i % 3 === 0 ? { ...edge, label: 'uses' } : edge) }],
  ])('is the scene made afresh after %s', (_, next) => {
    const { scene, reused } = draw(next, first);
    expect(reused).toEqual(scene);
    expect(reused.nodes.some((node) => first.scene.nodes.includes(node)) || reused.edges.some((edge) => first.scene.edges.includes(edge))).toBe(true);
  });
});
