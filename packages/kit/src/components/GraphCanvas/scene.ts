import type { GraphPoint, GraphRect, GraphScene, GraphSceneEdge, GraphSceneIcon, GraphSceneNode, GraphSceneRing, GraphSceneSlot } from './engine';
import { CHAR_WIDTH, onEllipse, overlaps, unite } from './geometry';
import type { GraphLayout, PlacedRing } from './layout';
import type { GraphModel } from './model';
import type { GraphKind, GraphSlot } from './types';

// The scene: the laid-out graph with every decision about how a node and a connection look already made, as plain data. The baseline draws it and an engine is given it, so both draw the same thing. It does not hold what
// changes often (the selection, the focus, the hover, the viewport): those come beside it, so that moving the pointer never builds a scene.

/** The glyph and hue of a node whose kind the caller did not name: a box in the muted hue, so that nothing is left undrawn. */
const UNKNOWN_KIND: GraphKind = { label: '', hue: 'gray', glyph: 'box' };

/** How far from a node's centre a slot's centre is, above or below it (clear of the node's own label), and the gap beside it for left and right. */
const SLOT_DISTANCE = 108;
const SLOT_GAP = 44;
const SLOT_HEIGHT = 24;
const RING_LABEL_HEIGHT = 16;
/** How far a ring's word keeps from the room of a node, a slot and another ring's word. */
const RING_WORD_GAP = 2;
/** The places tried for a ring's word, evenly round its ellipse, besides the one the layout chose. */
const RING_WORD_PLACES = 120;

/** The room a ring's word takes when it is centred on a point: its text, with the halo that keeps a line from cutting it. */
function wordBox(label: string, at: GraphPoint): GraphRect {
  const half = Math.ceil(label.length * CHAR_WIDTH) / 2;
  return { x0: at.x - half, y0: at.y - RING_LABEL_HEIGHT / 2, x1: at.x + half, y1: at.y + RING_LABEL_HEIGHT / 2 };
}

/** The place on a ring's ellipse for its word: the one the layout chose when nothing is there, else the nearest round the ellipse (on either side of it) where nothing is, or none. */
function clearPlace(ring: PlacedRing, label: string, taken: readonly GraphRect[]): GraphPoint | undefined {
  const clear = (at: GraphPoint): boolean => {
    const box = wordBox(label, at);
    return taken.every((other) => !overlaps(box, other, RING_WORD_GAP));
  };

  if (clear(ring.labelAt)) {
    return ring.labelAt;
  }

  // The place the layout chose is at an angle of the ellipse; the others are the same distance apart each side of it, nearest first.
  const start = Math.atan2((ring.labelAt.y - ring.cy) / ring.ry, (ring.labelAt.x - ring.cx) / ring.rx);
  for (let near = 1; near <= RING_WORD_PLACES / 2; near += 1) {
    for (const side of [1, -1]) {
      const there = onEllipse(ring.rx, ring.ry, start + (side * near * 2 * Math.PI) / RING_WORD_PLACES);
      // Rounded to a hundredth, as the layout rounds its positions.
      const at = { x: Math.round((ring.cx + there.x) * 100) / 100, y: Math.round((ring.cy + there.y) * 100) / 100 };
      if (clear(at)) {
        return at;
      }
    }
  }

  return undefined;
}

/**
 * The words of the rings. The layout puts a ring's word in the widest gap between the nodes on that ring, which keeps it off those nodes but not off the label of a node on another ring, or of one on this ring whose long name reaches across the ellipse, so
 * the word keeps that place only when it is clear of the room of every node (body, label and pill), of every slot and of the words of the rings inside it, and otherwise takes the nearest place round its ellipse that is. A ring with no such place is drawn
 * without its word: the rings are decoration, and a word over a name is worse than none.
 */
function ringsOf(layout: GraphLayout, ringLabel: (step: number) => string, avoid: readonly GraphRect[]): GraphSceneRing[] {
  const taken: GraphRect[] = [...layout.nodes.map((node) => node.box), ...avoid];
  return layout.rings.map((ring) => {
    const shape = { step: ring.step, cx: ring.cx, cy: ring.cy, rx: ring.rx, ry: ring.ry };
    const label = ringLabel(ring.step);
    if (label === '') {
      return { ...shape, label, labelAt: ring.labelAt };
    }

    const at = clearPlace(ring, label, taken);
    if (at === undefined) {
      return { ...shape, label: '', labelAt: ring.labelAt };
    }

    taken.push(wordBox(label, at));
    return { ...shape, label, labelAt: at };
  });
}

export function kindOf(kinds: Readonly<Record<string, GraphKind>>, key: string): GraphKind {
  return kinds[key] ?? UNKNOWN_KIND;
}

/**
 * The scene of a graph: the nodes in reading order with their kind's hue and the icon they draw (the kind's glyph unless `icons` has one resolved for the node), the connections with their lines, the rings with their words
 * (`ringLabel` gives each its label) and the slots, placed on their side of their node. The bounds include the slots, so that a fit shows them.
 */
export function buildScene(model: GraphModel, layout: GraphLayout, kinds: Readonly<Record<string, GraphKind>>, icons: ReadonlyMap<string, GraphSceneIcon>, ringLabel: (step: number) => string, slots: readonly GraphSlot[] = []): GraphScene {
  const nodes: GraphSceneNode[] = [];
  for (const placed of layout.nodes) {
    const node = model.byId.get(placed.id);
    if (node === undefined) {
      continue;
    }

    const kind = kindOf(kinds, node.kind);
    nodes.push({
      id: node.id,
      x: placed.x,
      y: placed.y,
      radius: placed.radius,
      centre: placed.centre,
      label: placed.label,
      sublabel: placed.sublabel,
      labelSide: placed.side,
      labelled: placed.labelled,
      hue: kind.hue,
      state: node.state,
      mark: node.mark,
      dimmed: node.dimmed === true,
      hiddenConnections: placed.hidden,
      icon: icons.get(node.id) ?? { glyph: kind.glyph, src: undefined, mode: undefined, tone: undefined },
    });
  }

  const edges: GraphSceneEdge[] = [];
  const edgeOf = new Map(model.edges.map((edge) => [edge.id, edge] as const));
  for (const placed of layout.edges) {
    const edge = edgeOf.get(placed.id);
    if (edge === undefined) {
      continue;
    }

    const { route } = placed;
    edges.push({
      id: edge.id,
      from: edge.from,
      to: edge.to,
      x1: route.x1,
      y1: route.y1,
      x2: route.x2,
      y2: route.y2,
      cx: route.cx,
      cy: route.cy,
      arrow: edge.state === 'unavailable' ? undefined : route.arrow,
      label: placed.label,
      labelAt: route.labelAt,
      state: edge.state,
      mark: edge.mark,
      dimmed: edge.dimmed === true,
    });
  }

  const placedSlots: GraphSceneSlot[] = [];
  const slotBoxes: GraphRect[] = [];
  let bounds = layout.bounds;
  let content = layout.content;
  for (const slot of slots) {
    const at = layout.byId.get(slot.nodeId);
    if (at === undefined) {
      continue;
    }

    const width = Math.max(64, Math.ceil(slot.label.length * CHAR_WIDTH) + 28);
    const x = slot.side === 'left' ? at.x - at.radius - SLOT_GAP - width / 2 : slot.side === 'right' ? at.x + at.radius + SLOT_GAP + width / 2 : at.x;
    const y = slot.side === 'above' ? at.y - SLOT_DISTANCE : slot.side === 'below' ? at.y + SLOT_DISTANCE : at.y;
    placedSlots.push({ id: slot.id, nodeId: slot.nodeId, x, y, width, label: slot.label });
    const slotBox = { x0: x - width / 2, y0: y - SLOT_HEIGHT / 2, x1: x + width / 2, y1: y + SLOT_HEIGHT / 2 };
    slotBoxes.push(slotBox);
    bounds = unite(bounds, slotBox);
    content = unite(content, slotBox);
  }

  const rings = ringsOf(layout, ringLabel, slotBoxes);
  for (const [index, ring] of rings.entries()) {
    if (ring.label !== '' && layout.rings[index]?.populated) {
      // The word of a ring that has nodes on it is drawn on its ellipse, centred on `labelAt`: it is part of what a fit shows, though the ellipse is not. The word of an empty ring is not: it would pull the picture of the nodes off the middle.
      content = unite(content, wordBox(ring.label, ring.labelAt));
    }
  }

  return { nodes, edges, rings, slots: placedSlots, centreId: model.centre?.id, bounds, content };
}
