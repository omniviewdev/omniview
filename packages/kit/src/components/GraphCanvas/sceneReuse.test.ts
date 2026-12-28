import { describe, expect, it } from 'vitest';
import type { GraphSceneIcon, GraphSceneNode } from './engine';
import { graphScenarios } from './exampleGraphs';
import { flowDockBoxes, flowPillBox } from './geometry';
import { layoutGraph, type FlowOptions, type GraphLayout } from './layout';
import { buildModel, type GraphModel } from './model';
import { buildScene, flowWordPlaces, type SceneBefore } from './scene';
import { shapeGraph, type ShapedGraph, type ShapeInput } from './shape';
import { graphStatus, type GraphStatus } from './status';
import type { CanvasEdge, CanvasNode, GraphKind } from './types';

const KINDS: Readonly<Record<string, GraphKind>> = {};

/** A drawing as the canvas makes it: shaped, placed from the drawing before it, painted, and its scene, with and without the scene before it. */
function draw(
  input: ShapeInput,
  seed?: {
    readonly layout: GraphLayout;
    readonly model: GraphModel;
    readonly scene: SceneBefore['scene'];
  },
) {
  const shaped = shapeGraph(input);
  const model = buildModel(shaped.nodes, shaped.edges, undefined, false);
  const originals = new Map(input.nodes.map((node) => [node.id, node]));
  const flow: FlowOptions = {
    direction: 'right',
    groups: shaped.groups,
    docked: shaped.docked,
    groupForSummary: shaped.groupForSummary,
    bundles: shaped.bundles,
  };
  const layout = layoutGraph(model, 'flow', 2, seed?.layout, flow);
  const paint = graphStatus(
    buildModel(input.nodes, input.edges, undefined, false),
    shaped,
    undefined,
  );
  const make = (before?: SceneBefore) =>
    buildScene(
      model,
      layout,
      KINDS,
      new Map(),
      String,
      [],
      shaped,
      originals,
      paint,
      undefined,
      before,
    );
  return { model, layout, scene: make(), reused: make(seed) };
}

describe('a scene made from the one before it', () => {
  const { nodes, edges, groups } = graphScenarios.cluster60();
  const input: ShapeInput = { nodes, edges, groups };
  const first = draw(input);
  const change = (
    update: (node: CanvasNode, index: number) => CanvasNode | undefined,
  ): ShapeInput => ({ ...input, nodes: nodes.map(update).filter((node) => node !== undefined) });

  it.each([
    ['a node that left', change((node, i) => (i === 7 ? undefined : node))],
    [
      'new words, states and statuses',
      change((node, i) =>
        i % 5 === 0
          ? {
              ...node,
              label: `${node.label}!`,
              activity: 'error',
              status: { role: 'error', label: 'Failing' },
            }
          : node,
      ),
    ],
    [
      'a renamed frame',
      { ...input, groups: groups.map((group) => ({ ...group, label: `${group.label} (new)` })) },
    ],
    [
      'a closed frame',
      {
        ...input,
        groups: groups.map((group, i) => (i === 0 ? { ...group, collapsed: true } : group)),
      },
    ],
    [
      'another word on a line',
      {
        ...input,
        edges: edges.map((edge, i) => (i % 3 === 0 ? { ...edge, label: 'uses' } : edge)),
      },
    ],
  ])('is the scene made afresh after %s', (_, next) => {
    const { scene, reused } = draw(next, first);
    expect(reused).toEqual(scene);
    expect(
      reused.nodes.some((node) => first.scene.nodes.includes(node)) ||
        reused.edges.some((edge) => first.scene.edges.includes(edge)),
    ).toBe(true);
  });

  const kept = first.scene.nodes.find(
    ({ form, members, docked, failures }) =>
      form === 'card' && members === undefined && docked === undefined && failures === undefined,
  )!;
  const only = (update: Partial<CanvasNode>) =>
    change((node) => (node.id === kept.id ? { ...node, ...update } : node));

  it.each<[string, Partial<CanvasNode>, Partial<GraphSceneNode>]>([
    [
      'chips',
      { chips: [{ id: 'c', text: 'New fact' }] },
      { chips: [{ id: 'c', text: 'New fact' }] },
    ],
    [
      'findings',
      { findings: { count: 2, severity: 'error' } },
      { findings: { count: 2, severity: 'error' } },
    ],
    [
      'status',
      { status: { role: 'healthy', label: 'Ready' } },
      { status: { role: 'healthy', label: 'Ready' } },
    ],
  ])('draws a card whose %s alone changed, in the same place', (_, update, drawn) => {
    const next = draw(only(update), first);
    expect(next.layout.byId.get(kept.id)).toBe(first.layout.byId.get(kept.id));
    expect(next.reused.nodes.find(({ id }) => id === kept.id)).toMatchObject(drawn);
    expect(next.reused).toEqual(next.scene);
  });

  /** The same layout and model again, but for one thing beside them. */
  const again = ({
    layout = first.layout,
    icons = new Map<string, GraphSceneIcon>(),
    shaped,
    originals,
    paint,
    before = first,
  }: {
    readonly layout?: GraphLayout;
    readonly icons?: ReadonlyMap<string, GraphSceneIcon>;
    readonly shaped?: ShapedGraph;
    readonly originals?: ReadonlyMap<string, CanvasNode>;
    readonly paint?: GraphStatus;
    readonly before?: SceneBefore;
  }) =>
    buildScene(
      first.model,
      layout,
      KINDS,
      icons,
      String,
      [],
      shaped,
      originals,
      paint,
      undefined,
      before,
    );

  it.each<[string, Partial<GraphSceneIcon>]>([
    ['glyph', { glyph: 'clock' }],
    ['picture', { src: 'data:image/png;base64,AA==' }],
    ['mode', { mode: 'mask' }],
    ['tone', { tone: 'neutral' }],
  ])('draws a card whose icon has another %s', (_, change) => {
    const icon: GraphSceneIcon = { ...kept.icon, ...change };
    expect(
      again({ icons: new Map([[kept.id, icon]]) }).nodes.find(({ id }) => id === kept.id)?.icon,
    ).toEqual(icon);
  });

  it('draws the leaves that come to a card that kept its place, and takes them away', () => {
    const leaf: CanvasNode = { id: 'leaf', label: 'leaf', kind: 'item', step: 1, state: 'present' };
    const shaped = { ...shapeGraph(input), docked: new Map([[kept.id, ['leaf']]]) };
    const docked = again({
      shaped,
      originals: new Map([...nodes, leaf].map((node) => [node.id, node])),
    });
    const leaves = (scene: typeof docked) => scene.nodes.find(({ id }) => id === kept.id)?.docked;
    expect(leaves(docked)).toEqual([leaf]);
    expect(leaves(again({ before: { ...first, scene: docked } }))).toBeUndefined();
  });

  it('draws a line whose route or status alone changed', () => {
    const [placed] = first.layout.edges;
    const path = { ...placed!.route.path };
    const rerouted = again({
      layout: {
        ...first.layout,
        edges: [{ ...placed!, route: { ...placed!.route, path } }, ...first.layout.edges.slice(1)],
      },
    });
    expect(rerouted.edges[0]!.path).toBe(path);
    const status = { role: 'error' as const };
    const failing = again({
      paint: {
        rollups: new Map(),
        failures: new Map(),
        originalEdges: new Map(),
        edges: new Map([[placed!.id, status]]),
        stackLeaves: undefined,
      },
    });
    expect(failing.edges[0]!.status).toBe(status);
  });
});

describe('a part of a scene that is made again beside the same layout', () => {
  it('draws the members of a closed frame as they are now', () => {
    const { nodes, edges, groups } = graphScenarios.cluster60();
    const input: ShapeInput = {
      nodes,
      edges,
      groups: groups.map((group, i) => (i === 0 ? { ...group, collapsed: true } : group)),
    };
    const shaped = shapeGraph(input);
    const before = draw(input);
    const summary = before.scene.nodes.find(({ form }) => form === 'summary')!;
    const failing = { ...summary.members![0]!, activity: 'error' as const };
    const originals = new Map(
      nodes.map((node) => [node.id, node.id === failing.id ? failing : node]),
    );
    const next = buildScene(
      before.model,
      before.layout,
      KINDS,
      new Map(),
      String,
      [],
      shaped,
      originals,
      undefined,
      undefined,
      before,
    );
    expect(next.nodes.find(({ id }) => id === summary.id)?.members?.[0]).toBe(failing);
  });

  const ends = ['a', 'b'].map((id, step): CanvasNode => ({
    id,
    label: id,
    kind: 'item',
    step,
    state: 'present',
    form: 'card',
  }));
  const uses: CanvasEdge = {
    id: 'l',
    from: 'a',
    to: 'b',
    role: 'flow',
    state: 'present',
    label: 'uses',
  };
  const model = buildModel(ends, [uses], undefined, false);

  it('draws a line that goes back against the ranks as no spine', () => {
    const drawn = layoutGraph(model, 'flow', 2, undefined, { direction: 'right', groups: [] });
    const [line] = drawn.edges;
    const curved = {
      ...drawn,
      edges: [
        {
          ...line!,
          route: { ...line!.route, path: { ...line!.route.path, kind: 'curve' as const } },
        },
      ],
    };
    const before = {
      model,
      layout: curved,
      scene: buildScene(model, curved, KINDS, new Map(), String),
    };
    const reversed = { ...curved, flow: { ...curved.flow!, reversed: new Set(['l']) } };
    expect(before.scene.edges[0]!.spine).toBe(false);
    expect(
      buildScene(
        model,
        reversed,
        KINDS,
        new Map(),
        String,
        [],
        undefined,
        undefined,
        undefined,
        undefined,
        before,
      ).edges[0]!.spine,
    ).toBe(true);
  });

  it.each(['flow', 'rings'] as const)(
    'puts the word of a line of a %s drawing where it is clear now, or takes it away',
    (kind) => {
      const model = buildModel(ends, [uses], 'a', kind === 'rings');
      const layout = layoutGraph(model, kind, 2, undefined, { direction: 'right', groups: [] });
      const { labelAt } = layout.edges[0]!.route;
      const make = (words: Float64Array, before?: SceneBefore) =>
        buildScene(
          model,
          layout,
          KINDS,
          new Map(),
          String,
          [],
          undefined,
          undefined,
          undefined,
          words,
          before,
        );
      const clear = Float64Array.of(labelAt.x, labelAt.y);
      const before = { model, layout, scene: make(clear) };
      for (const words of [
        Float64Array.of(labelAt.x + 9, labelAt.y),
        Float64Array.of(labelAt.x, labelAt.y + 9),
        Float64Array.of(NaN, NaN),
      ]) {
        expect(make(words, before).edges).toEqual(make(words).edges);
      }

      expect(make(Float64Array.of(NaN, NaN), before).edges[0]!.labelled).toBe(false);
    },
  );
});

describe('the places of the words of a flow', () => {
  const card = (id: string): CanvasNode => ({
    id,
    label: id,
    kind: 'item',
    step: 1,
    state: 'present',
    form: 'card',
  });
  const line: CanvasEdge = {
    id: 'l',
    from: 'a',
    to: 'b',
    role: 'flow',
    state: 'present',
    label: 'uses',
  };
  const model = buildModel(
    [{ ...card('a'), hiddenConnections: 4 }, card('b')],
    [line],
    undefined,
    false,
  );
  const layout = layoutGraph(model, 'flow', 2, undefined, { direction: 'right', groups: [] });
  const placed = layout.byId.get('a')!;
  const docked = new Map([['a', ['leaf']]]);

  it.each([
    ['the count of the hidden connections of a card', flowPillBox(placed.box, 4, false), undefined],
    ['the leaves docked on a card', flowDockBoxes(placed.box, 1)[0]!, docked],
  ])('keep clear of %s', (_, box, held) => {
    // Just under the box, clear of the card itself.
    const labelAt = { x: (box.x0 + box.x1) / 2, y: box.y1 + 9 };
    const stays = (hidden: number, docks: typeof held) => {
      const nodes = layout.nodes.map((node) => (node.id === 'a' ? { ...node, hidden } : node));
      const words = flowWordPlaces(
        model,
        {
          ...layout,
          nodes,
          edges: [{ ...layout.edges[0]!, route: { ...layout.edges[0]!.route, labelAt } }],
        },
        docks,
      );
      return words[0] === labelAt.x && words[1] === labelAt.y;
    };

    expect(stays(0, undefined)).toBe(true);
    expect(stays(held === undefined ? 4 : 0, held)).toBe(false);
  });
});
