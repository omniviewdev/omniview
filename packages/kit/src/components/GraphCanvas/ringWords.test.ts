import { describe, expect, it } from 'vitest';
import type { GraphRect } from './engine';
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
import { CHAR_WIDTH, overlaps, unite } from './geometry';
import { layoutGraph } from './layout';
import { buildModel } from './model';
import { buildScene } from './scene';
import type { CanvasEdge, CanvasNode, GraphSlot } from './types';
import { WORDS } from './words';

// The words of the rings ("1 step", "2 steps") are drawn on the dotted ellipses. The layout puts each in the widest gap between the nodes on its own ring, which keeps it off those nodes and not off the long name of a node on the ring inside it:
// the scene moves a word that would lie on a name, a slot or another word, and leaves out one that has no place.

const centreOf = (graph: SampleGraph): string =>
  graph.nodes.find((node) => node.step === 0)?.id ?? '';

function sceneOf(
  graph: SampleGraph,
  steps: number,
  ringLabel: (step: number) => string = (step) => WORDS.ring(step),
  slots: readonly GraphSlot[] = [],
) {
  const model = buildModel(graph.nodes, graph.edges, centreOf(graph));
  const layout = layoutGraph(model, 'rings', steps);
  return {
    model,
    layout,
    scene: buildScene(model, layout, SAMPLE_KINDS, new Map(), ringLabel, slots),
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

/** The words that are drawn, with the room each takes. */
const drawn = ({ scene }: ReturnType<typeof sceneOf>) =>
  scene.rings
    .filter((ring) => ring.label !== '')
    .map((ring) => ({ ring, box: wordBox(ring.label, ring.labelAt) }));

/** A removed application, the two releases it owned (their names long) and the instances of one of them: the graph of a comparison, 2 steps. The layout puts the word of the second ring on the name of the release on its left. */
function comparison(): SampleGraph {
  const nodes: CanvasNode[] = [
    {
      id: 'app',
      kind: 'application',
      label: 'checkout-api',
      sublabel: 'removed since',
      step: 0,
      state: 'removed',
    },
    {
      id: 'a',
      kind: 'release',
      label: 'checkout-api-bf88945f4',
      sublabel: 'removed since',
      step: 1,
      state: 'removed',
    },
    {
      id: 'b',
      kind: 'release',
      label: 'checkout-api-5cc67f44f4',
      sublabel: 'removed since',
      step: 1,
      state: 'removed',
    },
    {
      id: 'p1',
      kind: 'instance',
      label: 'checkout-api-5cc6…f4-2h7g8',
      sublabel: 'removed since',
      step: 2,
      state: 'removed',
    },
    {
      id: 'p2',
      kind: 'instance',
      label: 'checkout-api-5cc6…f4-4xw5g',
      sublabel: 'removed since',
      step: 2,
      state: 'removed',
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

describe('the words of the rings', () => {
  it('lie on no name, no slot and no other word in any example graph, at one to four steps', () => {
    const graphs: ReadonlyArray<readonly [string, SampleGraph]> = [
      ['basic', basicGraph()],
      ['states', statesGraph()],
      ['neighbourhood', neighbourhoodGraph()],
      ['three steps', reachGraph()],
      ['comparison', compareGraph()],
      ['crowded', generatedGraph(60)],
      ['removed', comparison()],
    ];
    for (const [name, graph] of graphs) {
      for (const steps of [1, 2, 3, 4]) {
        const made = sceneOf(graph, steps);
        const rooms = roomsOf(made);
        const words = drawn(made);
        for (const [index, { ring, box }] of words.entries()) {
          expect(
            rooms.some((room) => overlaps(box, room)),
            `${name}, ${String(steps)} steps: the word of ring ${String(ring.step)} lies on a name or a slot`,
          ).toBe(false);
          expect(
            words.slice(index + 1).some((other) => overlaps(box, other.box)),
            `${name}, ${String(steps)} steps: the word of ring ${String(ring.step)} lies on another word`,
          ).toBe(false);
        }
      }
    }
  });

  it('are all drawn in the three-step example, each clear of every name', () => {
    const made = sceneOf(reachGraph(), 3);
    expect(made.scene.rings.map((ring) => ring.label)).toEqual(['1 step', '2 steps', '3 steps']);
    const rooms = roomsOf(made);
    for (const { box } of drawn(made)) {
      expect(rooms.some((room) => overlaps(box, room))).toBe(false);
    }
  });

  it('stay where the layout put them when nothing is there', () => {
    const { layout, scene } = sceneOf(neighbourhoodGraph(), 2);
    expect(scene.rings.map((ring) => ring.labelAt)).toEqual(
      layout.rings.map((ring) => ring.labelAt),
    );
  });

  it('move to the nearest place on their ellipse that is clear, when the layout put one on a name', () => {
    const made = sceneOf(comparison(), 2);
    const preferred = made.layout.rings[1];
    const second = made.scene.rings[1];
    if (preferred === undefined || second === undefined) {
      throw new Error('expected two rings');
    }

    // The case is real: the place the layout chose for the second ring is on the name of the release on the left.
    expect(
      made.layout.nodes.some((node) => overlaps(wordBox('2 steps', preferred.labelAt), node.box)),
    ).toBe(true);
    expect(second.label).toBe('2 steps');
    expect(second.labelAt).not.toEqual(preferred.labelAt);
    // It is still on the ellipse, and clear of every name.
    expect((second.labelAt.x / second.rx) ** 2 + (second.labelAt.y / second.ry) ** 2).toBeCloseTo(
      1,
      1,
    );
    expect(roomsOf(made).some((room) => overlaps(wordBox('2 steps', second.labelAt), room))).toBe(
      false,
    );
  });

  it('are left out when a ring has no place for its word, and the words that are drawn are clear', () => {
    // A crowded graph and a word as long as a sentence: there is no place round the ellipse of the inner ring where it lies on no name.
    const made = sceneOf(generatedGraph(100), 2, () => 'x'.repeat(80));
    expect(made.scene.rings[0]?.label).toBe('');
    const rooms = roomsOf(made);
    for (const { box } of drawn(made)) {
      expect(rooms.some((room) => overlaps(box, room))).toBe(false);
    }
  });

  it('keep clear of a slot, which is placed before they are', () => {
    const graph = statesGraph();
    const free = sceneOf(graph, 2);
    const preferred = free.layout.rings[1];
    if (preferred === undefined) {
      throw new Error('expected two rings');
    }

    // A slot that lies on the place the layout chose for the second ring's word, and on no name: one of the nodes, on one of its sides.
    const candidates = free.layout.nodes.flatMap((node) =>
      (['above', 'below', 'left', 'right'] as const).map((side): GraphSlot => ({
        id: `${node.id}-${side}`,
        nodeId: node.id,
        side,
        label: 'None',
      })),
    );
    const slot = candidates.find((candidate) =>
      roomsOf(sceneOf(graph, 2, (step) => WORDS.ring(step), [candidate]))
        .slice(free.layout.nodes.length)
        .some((room) => overlaps(wordBox('2 steps', preferred.labelAt), room)),
    );
    if (slot === undefined) {
      throw new Error('expected a slot on the second ring’s word');
    }

    const slotted = sceneOf(graph, 2, (step) => WORDS.ring(step), [slot]);
    const second = slotted.scene.rings[1];
    expect(second?.label).toBe('2 steps');
    expect(second?.labelAt).not.toEqual(preferred.labelAt);
    for (const { box } of drawn(slotted)) {
      expect(roomsOf(slotted).some((room) => overlaps(box, room))).toBe(false);
    }
  });

  it('are part of what a fit shows where they are drawn, and not when they are left out', () => {
    const contentOf = ({ layout, scene }: ReturnType<typeof sceneOf>): GraphRect => {
      let content = layout.content;
      for (const [index, ring] of scene.rings.entries()) {
        if (ring.label !== '' && layout.rings[index]?.populated) {
          content = unite(content, wordBox(ring.label, ring.labelAt));
        }
      }

      return content;
    };

    const moved = sceneOf(comparison(), 2);
    expect(moved.scene.rings.every((ring) => ring.label !== '')).toBe(true);
    expect(moved.scene.content).toEqual(contentOf(moved));
    const left = sceneOf(generatedGraph(100), 2, () => 'x'.repeat(80));
    expect(left.scene.rings.some((ring) => ring.label === '')).toBe(true);
    expect(left.scene.content).toEqual(contentOf(left));
  });
});
