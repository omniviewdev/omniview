import { describe, expect, it } from 'vitest';
import { emptyGrid, put } from './boxGrid';
import type { GraphRect, GraphScenePath } from './engine';
import {
  SAMPLE_KINDS,
  basicGraph,
  compareGraph,
  generatedGraph,
  neighbourhoodGraph,
  reachGraph,
  statesGraph,
  type SampleGraph,
} from './exampleGraphs';
import { CHAR_WIDTH, overlaps } from './geometry';
import { buildHitIndex } from './hit';
import { layoutGraph } from './layout';
import { buildModel } from './model';
import { pathPoint } from './path';
import { buildScene, placeEdgeWord } from './scene';
import type { CanvasEdge, CanvasNode, GraphSlot } from './types';
import { WORDS } from './words';

// The word on a connection ("owns", "uses") is drawn at the middle of its line. A name that lies there, the end of another line, a slot or another word would be cut or covered by it, so the scene keeps it clear of all of them, as it does the words of the rings:
// the word moves along its line to the nearest place where nothing is, or is not drawn at rest when there is none, and is drawn while its connection is hovered, selected or focused. It is still the connection's label: the list and what a screen reader hears have it.

const boxes = (...taken: readonly GraphRect[]) => {
  const grid = emptyGrid();
  for (const box of taken) {
    put(grid, box);
  }

  return grid;
};

const centreOf = (graph: SampleGraph): string =>
  graph.nodes.find((node) => node.step === 0)?.id ?? '';

function sceneOf(graph: SampleGraph, steps: number, slots: readonly GraphSlot[] = []) {
  const model = buildModel(graph.nodes, graph.edges, centreOf(graph));
  const layout = layoutGraph(model, 'rings', steps);
  return {
    model,
    layout,
    scene: buildScene(model, layout, SAMPLE_KINDS, new Map(), (step) => WORDS.ring(step), slots),
  };
}

/** The room a word takes, as the scene measures it: its text, 16 high. */
const wordBox = (label: string, at: { readonly x: number; readonly y: number }): GraphRect => {
  const half = Math.ceil(label.length * CHAR_WIDTH) / 2;
  return { x0: at.x - half, y0: at.y - 8, x1: at.x + half, y1: at.y + 8 };
};

/** What a word must keep clear of: every node's room (its body, name and pill), and every slot. */
const roomsOf = ({ layout, scene }: ReturnType<typeof sceneOf>): GraphRect[] => [
  ...layout.nodes.map((node) => node.box),
  ...scene.slots.map((slot) => ({
    x0: slot.x - slot.width / 2,
    y0: slot.y - 12,
    x1: slot.x + slot.width / 2,
    y1: slot.y + 12,
  })),
];

/** The words that are drawn at rest, with the room each takes. */
const drawn = ({ scene }: ReturnType<typeof sceneOf>) =>
  scene.edges
    .filter((edge) => edge.label !== undefined && edge.labelled)
    .map((edge) => ({ edge, box: wordBox(edge.label ?? '', edge.labelAt) }));

/** An application with two releases whose names are as long as a hostname, and the instances of one of them: the words of the lines between long names are the ones that lie on a name. */
function longNames(): SampleGraph {
  const nodes: CanvasNode[] = [
    { id: 'app', kind: 'application', label: 'checkout-api', step: 0, state: 'present' },
    {
      id: 'a',
      kind: 'release',
      label: 'checkout-api-bf88945f4-long-release-name',
      step: 1,
      state: 'present',
    },
    {
      id: 'b',
      kind: 'release',
      label: 'checkout-api-5cc67f44f4-long-release-name',
      step: 1,
      state: 'present',
    },
    {
      id: 'p1',
      kind: 'instance',
      label: 'checkout-api-5cc6…f4-2h7g8-with-a-long-name',
      step: 2,
      state: 'present',
    },
    {
      id: 'p2',
      kind: 'instance',
      label: 'checkout-api-5cc6…f4-4xw5g-with-a-long-name',
      step: 2,
      state: 'present',
    },
  ];
  const edges: CanvasEdge[] = [
    { id: 'e1', from: 'app', to: 'a', label: 'owns', state: 'present' },
    { id: 'e2', from: 'app', to: 'b', label: 'owns', state: 'present' },
    { id: 'e3', from: 'b', to: 'p1', label: 'owns', state: 'present' },
    { id: 'e4', from: 'b', to: 'p2', label: 'owns', state: 'present' },
  ];
  return { nodes, edges };
}

describe('the words of the connections', () => {
  it('lie on no name, no slot and no other word in any example graph, at one to four steps', () => {
    const graphs: ReadonlyArray<readonly [string, SampleGraph]> = [
      ['basic', basicGraph()],
      ['states', statesGraph()],
      ['neighbourhood', neighbourhoodGraph()],
      ['three steps', reachGraph()],
      ['comparison', compareGraph()],
      ['crowded', generatedGraph(60)],
      ['long names', longNames()],
    ];
    for (const [name, graph] of graphs) {
      for (const steps of [1, 2, 3, 4]) {
        const made = sceneOf(graph, steps);
        const rooms = roomsOf(made);
        const words = drawn(made);
        for (const [index, { edge, box }] of words.entries()) {
          expect(
            rooms.some((room) => overlaps(box, room)),
            `${name}, ${String(steps)} steps: the word of ${edge.id} lies on a name or a slot`,
          ).toBe(false);
          expect(
            words.slice(index + 1).some((other) => overlaps(box, other.box)),
            `${name}, ${String(steps)} steps: the word of ${edge.id} lies on another word`,
          ).toBe(false);
        }
      }
    }
  });

  it('keep every connection’s label, drawn or not: the word that is left out at rest is still the label of its connection', () => {
    const crowded = generatedGraph(100);
    const made = sceneOf(
      { nodes: crowded.nodes, edges: crowded.edges.map((edge) => ({ ...edge, label: 'owns' })) },
      3,
    );
    expect(made.scene.edges.length).toBeGreaterThan(0);
    for (const edge of made.scene.edges) {
      expect(edge.label, edge.id).toBeDefined();
    }

    expect(made.scene.edges.some((edge) => !edge.labelled)).toBe(true);
  });

  it('stay at the middle of the line when nothing is there', () => {
    const { scene, layout } = sceneOf(basicGraph(), 1);
    const placed = new Map(layout.edges.map((edge) => [edge.id, edge.route.labelAt] as const));
    const kept = scene.edges.filter(
      (edge) =>
        edge.labelled &&
        edge.labelAt.x === placed.get(edge.id)?.x &&
        edge.labelAt.y === placed.get(edge.id)?.y,
    );
    expect(kept.length).toBeGreaterThan(0);
  });

  it('keep clear of a slot', () => {
    const graph = statesGraph();
    const free = sceneOf(graph, 2);
    const first = free.scene.edges.find((edge) => edge.labelled && edge.label !== undefined);
    if (first === undefined) {
      throw new Error('expected a word');
    }

    // A slot that lies on the word of a line: one of the nodes, on one of its sides.
    const candidates = free.layout.nodes.flatMap((node) =>
      (['above', 'below', 'left', 'right'] as const).map((side): GraphSlot => ({
        id: `${node.id}-${side}`,
        nodeId: node.id,
        side,
        label: 'None',
      })),
    );
    const slot = candidates.find((candidate) =>
      sceneOf(graph, 2, [candidate]).scene.slots.some((placed) =>
        overlaps(wordBox(first.label ?? '', first.labelAt), {
          x0: placed.x - placed.width / 2,
          y0: placed.y - 12,
          x1: placed.x + placed.width / 2,
          y1: placed.y + 12,
        }),
      ),
    );
    if (slot === undefined) {
      throw new Error('expected a slot on the word of a line');
    }

    const slotted = sceneOf(graph, 2, [slot]);
    const rooms = roomsOf(slotted);
    for (const { box } of drawn(slotted)) {
      expect(rooms.some((room) => overlaps(box, room))).toBe(false);
    }
  });
});

describe('the place of a word along its line', () => {
  const line: GraphScenePath = {
    kind: 'straight',
    points: [
      { x: 0, y: 0 },
      { x: 200, y: 0 },
    ],
  };
  const middle = { x: 100, y: 0 };

  it('is the middle when nothing is there', () => {
    expect(placeEdgeWord(line, middle, 'owns', boxes())).toEqual(middle);
  });

  it('is the nearest stop along the line that is clear, when a name lies on the middle', () => {
    const name: GraphRect = { x0: 80, y0: -12, x1: 120, y1: 12 };
    const at = placeEdgeWord(line, middle, 'owns', boxes(name));
    expect(at).toBeDefined();
    expect(at).not.toEqual(middle);
    expect(at?.y).toBe(0);
    expect(overlaps(wordBox('owns', at ?? middle), name, 2)).toBe(false);
    // The nearest side of the middle: a quarter of the line is further than one stop away.
    expect(Math.abs((at?.x ?? 0) - 100)).toBeLessThan(40);
  });

  it('follows a cubic line instead of the chord between its ends', () => {
    const curved: GraphScenePath = {
      kind: 'curve',
      points: [
        { x: 0, y: 0 },
        { x: 80, y: 120 },
        { x: 160, y: 40 },
        { x: 240, y: 0 },
      ],
    };
    const name: GraphRect = { x0: 100, y0: 48, x1: 140, y1: 72 };
    const at = placeEdgeWord(curved, { x: 120, y: 60 }, 'owns', boxes(name))!;
    expect(overlaps(wordBox('owns', at), name, 2)).toBe(false);
    // The control points are evenly spaced on x, so x / 240 is the cubic's parameter.
    const t = at.x / 240;
    const y = 3 * t * (1 - t) * ((1 - t) * 120 + t * 40);
    expect(Math.abs(at.y - y)).toBeLessThan(0.5);
  });

  it('moves a blocked word along the rail of an elbow', () => {
    const path: GraphScenePath = {
      kind: 'elbow',
      points: [
        { x: 0, y: 0 },
        { x: 0, y: 100 },
        { x: 160, y: 100 },
        { x: 160, y: 200 },
      ],
    };
    const name: GraphRect = { x0: 65, y0: 90, x1: 95, y1: 110 };
    const at = placeEdgeWord(path, { x: 80, y: 100 }, 'owns', boxes(name))!;
    expect(overlaps(wordBox('owns', at), name, 2)).toBe(false);
    expect(at.y).toBe(100);
    expect(at.x).toBeGreaterThan(0);
    expect(at.x).toBeLessThan(160);
  });

  it('picks a bundle count at rest but not the hidden part of its word', () => {
    const edge = {
      ...sceneOf(basicGraph(), 1).scene.edges.at(0)!,
      path: { ...line, count: 3 },
      labelAt: middle,
      label: 'relates to ×3',
      labelled: false,
    };
    const index = buildHitIndex([], [edge]);
    const target = { kind: 'edge', id: edge.id };
    const words = { selectedId: undefined, selectedEdgeId: undefined, hoveredEdgeId: undefined };
    // Above the line's hit region but still inside the text.
    expect(index.at(105, 8, 2)).toEqual(target);
    expect(index.at(130, 8, 2, words)).toBeUndefined();
    expect(index.at(130, 8, 2, { ...words, hoveredEdgeId: edge.id })).toEqual(target);
    expect(index.at(130, 8, 2, { ...words, selectedEdgeId: edge.id })).toEqual(target);
  });

  it('is none when the whole line is covered, and the word is then not drawn at rest', () => {
    const covered: GraphRect = { x0: -10, y0: -20, x1: 210, y1: 20 };
    expect(placeEdgeWord(line, middle, 'owns', boxes(covered))).toBeUndefined();
  });

  it('puts the count of a line where no line with the same end runs, and on the shared stretch only when there is no other place', () => {
    const elbow = (y: number): GraphScenePath => ({
      kind: 'elbow',
      points: [
        { x: 0, y },
        { x: 40, y },
        { x: 40, y: 0 },
        { x: 80, y: 0 },
      ],
    });
    const own = elbow(160);
    const other = elbow(80);
    const middle = pathPoint(own, 0.5);
    // The middle is where the shorter line turns into the stretch that both run along.
    expect(placeEdgeWord(own, middle, '×13', boxes())).toEqual(middle);
    const at = placeEdgeWord(own, middle, '×13', boxes(), [other])!;
    expect(at.x).toBe(40);
    expect(at.y).toBeGreaterThan(80 + 8);
    expect(placeEdgeWord(own, middle, '×13', boxes(), [own])).toEqual(middle);
  });
});
