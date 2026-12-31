import type { GraphLabelSide, GraphPoint, GraphRect, GraphScenePath } from './engine';
import { ARROW_LENGTH, pathArrow, pathPoint } from './path';
import type { CanvasNode, GraphNodeForm } from './types';

// The measures of the drawing, in the graph's own units (one unit is one pixel at zoom 1): a node's body, the double ring of the centre, the halo of the selection, the badge and the "+N" pill, and
// the estimates of how much room a label takes. Nothing here measures the DOM: the layout is a pure function of the graph, so the same graph is laid out the same in every browser, font and test.

export const BODY_RADIUS = 15;
export const CENTRE_RADIUS = 19;
/** The outer ring of the centre's double ring. */
export const CENTRE_RING_RADIUS = 23;
/** Between the node's ring and the start of a side label. */
export const LABEL_GAP = 23;
/** What a character of the 12 px label takes, a little over the average of the interface typeface so that an estimate is never short. */
export const CHAR_WIDTH = 6.6;
/** The same for the semibold face of a frame's name, a lane header and a boundary's tag, which text is drawn as long as it is, never stretched to an estimate. */
export const BOLD_CHAR_WIDTH = 7;
export const LABEL_MAX_CHARS = 26;
export const SUBLABEL_MAX_CHARS = 32;
/** Label budgets at successive levels of shortening. Only the first two keep a second line. */
export const LABEL_LEVELS = [LABEL_MAX_CHARS, 18, 12, 8] as const;
export const SUBLABEL_LEVELS = 2;
export const EDGE_LABEL_MAX_CHARS = 18;
/** Rings above this node count reserve no label space and name only the centre, selection, focus and hover. */
export const LABELLED_NODE_LIMIT = 150;

/** The radius of a node's body: the centre is the larger. */
export function bodyRadius(centre: boolean): number {
  return centre ? CENTRE_RADIUS : BODY_RADIUS;
}

/** The radius lines stop at: the outer ring of the centre, or the halo's edge of any other node. */
export function lineRadius(centre: boolean): number {
  return centre ? CENTRE_RING_RADIUS : BODY_RADIUS + 3;
}

/** The radius of the accent halo of a selected node, which clears the centre's double ring. */
export function haloRadius(centre: boolean): number {
  return centre ? CENTRE_RING_RADIUS + 4 : BODY_RADIUS + 6;
}

/** The ring of a comparison mark: a little outside the body (and the centre's double ring). */
export function markRadius(centre: boolean): number {
  return centre ? CENTRE_RING_RADIUS + 1 : BODY_RADIUS + 5;
}

/** The ring of the keyboard focus, outside the halo. */
export function focusRadius(centre: boolean): number {
  return centre ? CENTRE_RING_RADIUS + 9 : BODY_RADIUS + 11;
}

/** Where the corner badge (the sign of a mark, the clock, the "?") sits: up and to the right of the body, on its diagonal. */
export function badgeOffset(centre: boolean): GraphPoint {
  const distance = bodyRadius(centre) + 3;
  return { x: distance * Math.SQRT1_2, y: -distance * Math.SQRT1_2 };
}

/** The width of the "+N" pill for a count: 28 px for "+2" and 7 more for each digit after the first. */
export function pillWidth(count: number): number {
  return 14 + 7 * (String(count).length + 1);
}

/** Where the "+N" pill is centred, relative to its node: below and to the right of the body. */
export function pillOffset(centre: boolean): GraphPoint {
  const radius = bodyRadius(centre);
  return { x: radius + 4.7, y: radius + 0.7 };
}

/** How many characters a text has, counting a pair as one. */
export function lengthOf(text: string): number {
  let count = 0;
  for (const _ of text) {
    count += 1;
  }

  return count;
}

/**
 * A text cut in the middle when it is longer than `max` characters: the start and the end stay, because the end is what tells siblings apart ("checkout-api-7f5b9c6d4-bz8lp" becomes "checkout-api…9c6d4-bz8lp" and not
 * "checkout-api-7f5b9c6d4-b…"). The whole text is always what is read aloud; this is the drawn text only.
 */
export function truncateMiddle(text: string, max: number): string {
  // UTF-16 length is an upper bound. Most names already fit, even at the shorter levels.
  if (text.length <= max) {
    return text;
  }

  const characters = Array.from(text);
  if (characters.length <= max) {
    return text;
  }

  const tail = Math.min(12, Math.max(4, Math.floor(max / 3)));
  const head = Math.max(1, max - tail - 1);
  return `${characters.slice(0, head).join('')}…${characters.slice(-tail).join('')}`;
}

/** How far a name below its node is moved down when the node has the "+N" pill, which hangs below and to the right of the body: the name starts under it. */
const PILL_DROP = 6;

/** Where a node's label is drawn, relative to the node: the baselines of its two lines and which end of the text is at `x`. A node with a second line puts the name above it (beside the node) or the second line next to the node (above it). */
export function labelAnchor(
  centre: boolean,
  side: GraphLabelSide,
  hasSublabel: boolean,
  hidden = 0,
): {
  readonly x: number;
  readonly y: number;
  readonly subY: number;
  readonly anchor: 'start' | 'middle' | 'end';
} {
  const radius = bodyRadius(centre);
  if (side === 'right') {
    return { x: LABEL_GAP, y: hasSublabel ? -3 : 4, subY: 11, anchor: 'start' };
  }

  if (side === 'left') {
    return { x: -LABEL_GAP, y: hasSublabel ? -3 : 4, subY: 11, anchor: 'end' };
  }

  if (side === 'below') {
    const drop = hidden > 0 ? PILL_DROP : 0;
    return { x: 0, y: radius + 15 + drop, subY: radius + 29 + drop, anchor: 'middle' };
  }

  return { x: 0, y: -(radius + 8) - (hasSublabel ? 14 : 0), subY: -(radius + 8), anchor: 'middle' };
}

function textWidth(centre: boolean, first: number, second: number): number {
  return Math.max(first * CHAR_WIDTH * (centre ? 1.06 : 1), second * CHAR_WIDTH);
}

/** How wide a label's text is, estimated from its characters: the wider of its two lines (the centre's name is bold). */
export function labelWidth(centre: boolean, label: string, sublabel: string | undefined): number {
  return textWidth(centre, lengthOf(label), sublabel === undefined ? 0 : lengthOf(sublabel));
}

/** The room a label takes, in the graph's units: its text block, from above the first baseline to below the last. */
export function labelRect(
  x: number,
  y: number,
  centre: boolean,
  side: GraphLabelSide,
  label: string,
  sublabel: string | undefined,
  hidden = 0,
): GraphRect {
  const anchor = labelAnchor(centre, side, sublabel !== undefined, hidden);
  const width = labelWidth(centre, label, sublabel);
  const x0 =
    anchor.anchor === 'start'
      ? x + anchor.x
      : anchor.anchor === 'end'
        ? x + anchor.x - width
        : x + anchor.x - width / 2;
  return {
    x0,
    y0: y + anchor.y - 11,
    x1: x0 + width,
    y1: y + (sublabel === undefined ? anchor.y : anchor.subY) + 4,
  };
}

/** The room a node's body takes: its ring and its pill. */
export function bodyBox(x: number, y: number, centre: boolean, hidden: number): GraphRect {
  const reach = lineRadius(centre) + 2;
  let x1 = x + reach;
  let y1 = y + reach;
  let x0 = x - reach;
  if (hidden > 0) {
    const offset = pillOffset(centre);
    const half = pillWidth(hidden) / 2;
    x0 = Math.min(x0, x + offset.x - half);
    x1 = Math.max(x1, x + offset.x + half);
    y1 = Math.max(y1, y + offset.y + 8);
  }

  return { x0, y0: y - reach, x1, y1 };
}

function centredBox(width: number, height: number): GraphRect {
  return { x0: -width / 2, y0: -height / 2, x1: width / 2, y1: height / 2 };
}

// Every card reserves its third line, even between observations. Zoom and live facts never resize a rank.
const CARD = centredBox(184, 64);
const WIDE_CARD = centredBox(240, 64);
/** The card of a stack or a closed frame: the same box as any card. */
export const ROLLUP = CARD;
const PILL_MAX_WIDTH = 120;
const PILL_HEIGHT = 22;
export const DOCKED_LIMIT = 3;
/** What a card's padding and edge take from the width of its box, on both sides together (8 and 1 on each: `FlowCard.module.css`): its lines are this much narrower than the card. */
export const CARD_INSET = 18;

/** Leave room for the glyph and status mark. A standalone pill has 28 units of padding and glyph. */
export function flowLabel(label: string, form: GraphNodeForm, width?: CanvasNode['width']): string {
  return truncateMiddle(
    label,
    form === 'dot'
      ? LABEL_MAX_CHARS
      : form === 'pill'
        ? Math.floor((PILL_MAX_WIDTH - 28) / CHAR_WIDTH)
        : width === 'wide'
          ? 27
          : 18,
  );
}

export function nodeSublabel(
  sublabel: string | undefined,
  form?: GraphNodeForm,
): string | undefined {
  return sublabel === undefined || sublabel === ''
    ? undefined
    : truncateMiddle(sublabel, form === undefined || form === 'dot' ? SUBLABEL_MAX_CHARS : 21);
}

/** How far in from the left edge the count of a card with leaves starts. The failures pip is centred on the corner and at most "99+" wide (46 units, 24 of them inside the card): this clears it by two. */
const DOCKED_PILL_INSET = 26;

/** With leaves on the lower edge, use the slot above the kind glyph, away from the findings badge on the right corner and the failures pip on the left one. */
export function flowPillBox(box: GraphRect, count: number, docked: boolean): GraphRect {
  const width = pillWidth(count);
  const x0 = docked ? box.x0 + DOCKED_PILL_INSET : box.x1 - width;
  const y0 = docked ? box.y0 + 2 : box.y1 - 8;
  return { x0, y0, x1: x0 + width, y1: y0 + 16 };
}

/** Fit at most three equally wide leaves and one overflow count along the lower edge. Never resize the card. */
export function flowDockBoxes(box: GraphRect, count: number): readonly GraphRect[] {
  if (count === 0) {
    return [];
  }

  const visible = Math.min(count, DOCKED_LIMIT);
  const gap = 4;
  const more = count > visible ? pillWidth(count - visible) + gap : 0;
  const width = Math.min(PILL_MAX_WIDTH, (box.x1 - box.x0 - (visible + 1) * gap - more) / visible);
  const y0 = box.y1 + 3 - PILL_HEIGHT / 2;
  const y1 = y0 + PILL_HEIGHT;
  let x0 = (box.x0 + box.x1 - visible * width - (visible - 1) * gap - more) / 2;
  const boxes: GraphRect[] = [];
  for (let i = 0; i < visible; i += 1) {
    boxes.push({ x0, y0, x1: x0 + width, y1 });
    x0 += width + gap;
  }

  if (more > 0) {
    boxes.push({ x0, y0, x1: x0 + more - gap, y1 });
  }

  return boxes;
}

/** The footprint about a flow node's centre, independent of zoom and of which labels are currently visible. */
export function flowBox(node: CanvasNode): GraphRect {
  switch (node.form) {
    case 'pill':
      // The glyph and padding use 28 units. The name takes the remaining room.
      return centredBox(
        Math.min(PILL_MAX_WIDTH, 28 + Math.ceil(lengthOf(node.label) * CHAR_WIDTH)),
        PILL_HEIGHT,
      );
    case 'dot': {
      // Leave room for a side label on either side of the anchor, including the bold centre and its ring.
      const width = textWidth(
        true,
        Math.min(lengthOf(node.label), LABEL_MAX_CHARS),
        node.sublabel === undefined ? 0 : Math.min(lengthOf(node.sublabel), SUBLABEL_MAX_CHARS),
      );
      const count = node.hiddenConnections ?? 0;
      const body = bodyBox(0, 0, true, Number.isFinite(count) ? Math.floor(count) : 0);
      return centredBox(2 * Math.max(body.x1, LABEL_GAP + width), 2 * body.y1);
    }

    case 'summary':
    case 'stack':
    case 'card':
    case undefined:
      return node.width === 'wide' ? WIDE_CARD : CARD;
  }
}

/** The room a node takes: its body and, when labels are drawn, its label. A large graph names the nodes that matter (the centre, the selection, the focus) and not the rest, so its layout leaves no room for names. */
export function nodeBox(
  x: number,
  y: number,
  centre: boolean,
  side: GraphLabelSide,
  label: string,
  sublabel: string | undefined,
  hidden: number,
  labels: boolean,
): GraphRect {
  const body = bodyBox(x, y, centre, hidden);
  return labels ? unite(body, labelRect(x, y, centre, side, label, sublabel)) : body;
}

export function overlaps(a: GraphRect, b: GraphRect, pad = 0): boolean {
  return a.x0 < b.x1 + pad && b.x0 < a.x1 + pad && a.y0 < b.y1 + pad && b.y0 < a.y1 + pad;
}

export function unite(a: GraphRect | undefined, b: GraphRect): GraphRect {
  return a === undefined
    ? b
    : {
        x0: a.x0 < b.x0 ? a.x0 : b.x0,
        y0: a.y0 < b.y0 ? a.y0 : b.y0,
        x1: a.x1 > b.x1 ? a.x1 : b.x1,
        y1: a.y1 > b.y1 ? a.y1 : b.y1,
      };
}

/** Geometry shared by the renderer, hit testing and label placement. */
export type Route = {
  readonly path: GraphScenePath;
  readonly arrow: readonly [GraphPoint, GraphPoint, GraphPoint];
  readonly labelAt: GraphPoint;
};

/** A straight ring connection, clipped to the two halos. Collapse to the middle when even the head would not fit. */
export function routeBetween(
  from: GraphPoint,
  fromCentre: boolean,
  to: GraphPoint,
  toCentre: boolean,
): Route {
  const dx = to.x - from.x;
  const dy = to.y - from.y;
  const distance = Math.hypot(dx, dy);
  const startGap = lineRadius(fromCentre);
  const endGap = lineRadius(toCentre) + 3;
  let start: GraphPoint;
  let end: GraphPoint;
  if (distance <= startGap + endGap + ARROW_LENGTH) {
    start = { x: (from.x + to.x) / 2, y: (from.y + to.y) / 2 };
    end = start;
  } else {
    const ux = dx / distance;
    const uy = dy / distance;
    start = { x: from.x + ux * startGap, y: from.y + uy * startGap };
    end = { x: to.x - ux * endGap, y: to.y - uy * endGap };
  }

  const path: GraphScenePath = { kind: 'straight', points: [start, end] };
  return { path, arrow: pathArrow(path), labelAt: pathPoint(path, 0.5) };
}

/** The point of an ellipse at the angle `angle` (radians, clockwise from the right, as the screen counts). */
export function onEllipse(rx: number, ry: number, angle: number): GraphPoint {
  return { x: rx * Math.cos(angle), y: ry * Math.sin(angle) };
}

/** The squared distance from a point to a segment, and the segment's parameter of the nearest point. */
export function distanceToSegmentSquared(
  px: number,
  py: number,
  x1: number,
  y1: number,
  x2: number,
  y2: number,
): number {
  const dx = x2 - x1;
  const dy = y2 - y1;
  const length = dx * dx + dy * dy;
  const t = length === 0 ? 0 : Math.max(0, Math.min(1, ((px - x1) * dx + (py - y1) * dy) / length));
  const nx = x1 + t * dx - px;
  const ny = y1 + t * dy - py;
  return nx * nx + ny * ny;
}
