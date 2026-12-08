import type { GraphScene, GraphSceneEdge, GraphSceneIcon, GraphSceneNode, GraphSceneRing, GraphSceneSlot } from './engine';
import { CHAR_WIDTH, unite } from './geometry';
import type { GraphLayout } from './layout';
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

  const rings: GraphSceneRing[] = layout.rings.map((ring) => ({ step: ring.step, label: ringLabel(ring.step), cx: ring.cx, cy: ring.cy, rx: ring.rx, ry: ring.ry, labelAt: ring.labelAt }));
  const placedSlots: GraphSceneSlot[] = [];
  let bounds = layout.bounds;
  let content = layout.content;
  for (const placed of layout.rings) {
    const label = ringLabel(placed.step);
    if (label !== '' && placed.populated) {
      // The label of a ring that has nodes on it is drawn on its ellipse, centred on `labelAt`: it is part of what a fit shows, though the ellipse is not. The label of an empty ring is not: it would pull the picture of the nodes off the middle.
      const half = Math.ceil(label.length * CHAR_WIDTH) / 2;
      content = unite(content, { x0: placed.labelAt.x - half, y0: placed.labelAt.y - RING_LABEL_HEIGHT / 2, x1: placed.labelAt.x + half, y1: placed.labelAt.y + RING_LABEL_HEIGHT / 2 });
    }
  }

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
    bounds = unite(bounds, slotBox);
    content = unite(content, slotBox);
  }

  return { nodes, edges, rings, slots: placedSlots, centreId: model.centre?.id, bounds, content };
}
