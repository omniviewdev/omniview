import type { GraphLabelSide, GraphPoint, GraphRect } from './engine';
import type { CanvasNode } from './types';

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
export const LABEL_MAX_CHARS = 26;
export const SUBLABEL_MAX_CHARS = 32;
/** Label budgets at successive levels of shortening. Only the first two keep a second line. */
export const LABEL_LEVELS = [LABEL_MAX_CHARS, 18, 12, 8] as const;
export const SUBLABEL_LEVELS = 2;
export const EDGE_LABEL_MAX_CHARS = 18;
/** A graph of more nodes than this draws no label but those of the centre, the selection, the focus and the hover, and its layout leaves no room for them. */
export const LABELLED_NODE_LIMIT = 150;
export const ARROW_LENGTH = 9;
export const ARROW_HALF_WIDTH = 4.2;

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
export function labelAnchor(centre: boolean, side: GraphLabelSide, hasSublabel: boolean, hidden = 0): { readonly x: number; readonly y: number; readonly subY: number; readonly anchor: 'start' | 'middle' | 'end' } {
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
export function labelRect(x: number, y: number, centre: boolean, side: GraphLabelSide, label: string, sublabel: string | undefined, hidden = 0): GraphRect {
  const anchor = labelAnchor(centre, side, sublabel !== undefined, hidden);
  const width = labelWidth(centre, label, sublabel);
  const x0 = anchor.anchor === 'start' ? x + anchor.x : anchor.anchor === 'end' ? x + anchor.x - width : x + anchor.x - width / 2;
  return { x0, y0: y + anchor.y - 11, x1: x0 + width, y1: y + (sublabel === undefined ? anchor.y : anchor.subY) + 4 };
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

const CARD = centredBox(184, 44);
const ROLLUP = centredBox(184, 64);

/** The footprint about a flow node's centre, independent of zoom and of which labels are currently visible. */
export function flowBox(node: CanvasNode): GraphRect {
  switch (node.form) {
    case 'summary':
    case 'stack':
      return ROLLUP;
    case 'pill':
      // The glyph and padding use 28 units. The name takes the remaining room.
      return centredBox(Math.min(120, 28 + Math.ceil(lengthOf(node.label) * CHAR_WIDTH)), 22);
    case 'dot': {
      // Leave room for a side label on either side of the anchor, including the bold centre and its ring.
      const width = textWidth(true, Math.min(lengthOf(node.label), LABEL_MAX_CHARS), node.sublabel === undefined ? 0 : Math.min(lengthOf(node.sublabel), SUBLABEL_MAX_CHARS));
      const count = node.hiddenConnections ?? 0;
      const body = bodyBox(0, 0, true, Number.isFinite(count) ? Math.floor(count) : 0);
      return centredBox(2 * Math.max(body.x1, LABEL_GAP + width), 2 * body.y1);
    }

    case 'card':
    case undefined:
      return CARD;
  }
}

/** The room a node takes: its body and, when labels are drawn, its label. A large graph names the nodes that matter (the centre, the selection, the focus) and not the rest, so its layout leaves no room for names. */
export function nodeBox(x: number, y: number, centre: boolean, side: GraphLabelSide, label: string, sublabel: string | undefined, hidden: number, labels: boolean): GraphRect {
  const body = bodyBox(x, y, centre, hidden);
  return labels ? unite(body, labelRect(x, y, centre, side, label, sublabel)) : body;
}

export function overlaps(a: GraphRect, b: GraphRect, pad = 0): boolean {
  return a.x0 < b.x1 + pad && b.x0 < a.x1 + pad && a.y0 < b.y1 + pad && b.y0 < a.y1 + pad;
}

export function unite(a: GraphRect | undefined, b: GraphRect): GraphRect {
  return a === undefined ? b : { x0: Math.min(a.x0, b.x0), y0: Math.min(a.y0, b.y0), x1: Math.max(a.x1, b.x1), y1: Math.max(a.y1, b.y1) };
}

/** The line between two nodes, as the scene draws it: the ends are on the nodes' rings, a bend turns it into a quadratic curve through `(cx, cy)`, and the arrow is the head at the end. */
export type Route = {
  readonly x1: number;
  readonly y1: number;
  readonly x2: number;
  readonly y2: number;
  readonly cx: number | undefined;
  readonly cy: number | undefined;
  readonly arrow: readonly [GraphPoint, GraphPoint, GraphPoint];
  readonly labelAt: GraphPoint;
};

/**
 * The route of one connection from the centre of one node to the centre of another. `bend` is how far a curve leaves the straight line (0 is straight; connections that join the same pair take different bends so that
 * they do not lie on each other). Two nodes too close for the line and its head to fit get a zero-length route in the middle.
 */
export function routeBetween(from: GraphPoint, fromCentre: boolean, to: GraphPoint, toCentre: boolean, bend: number): Route {
  const dx = to.x - from.x;
  const dy = to.y - from.y;
  const distance = Math.hypot(dx, dy);
  const startGap = lineRadius(fromCentre);
  const endGap = lineRadius(toCentre) + 3;
  if (distance <= startGap + endGap + ARROW_LENGTH) {
    const middle = { x: (from.x + to.x) / 2, y: (from.y + to.y) / 2 };
    return { x1: middle.x, y1: middle.y, x2: middle.x, y2: middle.y, cx: undefined, cy: undefined, arrow: [middle, middle, middle], labelAt: middle };
  }

  const ux = dx / distance;
  const uy = dy / distance;
  let control: GraphPoint | undefined;
  let start: GraphPoint;
  let end: GraphPoint;
  let tangent: GraphPoint;
  if (bend === 0) {
    start = { x: from.x + ux * startGap, y: from.y + uy * startGap };
    end = { x: to.x - ux * endGap, y: to.y - uy * endGap };
    tangent = { x: ux, y: uy };
  } else {
    control = { x: (from.x + to.x) / 2 - uy * bend, y: (from.y + to.y) / 2 + ux * bend };
    const startLength = Math.hypot(control.x - from.x, control.y - from.y);
    const endLength = Math.hypot(to.x - control.x, to.y - control.y);
    start = { x: from.x + ((control.x - from.x) / startLength) * startGap, y: from.y + ((control.y - from.y) / startLength) * startGap };
    end = { x: to.x - ((to.x - control.x) / endLength) * endGap, y: to.y - ((to.y - control.y) / endLength) * endGap };
    tangent = { x: (to.x - control.x) / endLength, y: (to.y - control.y) / endLength };
  }

  const base = { x: end.x - tangent.x * ARROW_LENGTH, y: end.y - tangent.y * ARROW_LENGTH };
  const arrow: readonly [GraphPoint, GraphPoint, GraphPoint] = [
    end,
    { x: base.x - tangent.y * ARROW_HALF_WIDTH, y: base.y + tangent.x * ARROW_HALF_WIDTH },
    { x: base.x + tangent.y * ARROW_HALF_WIDTH, y: base.y - tangent.x * ARROW_HALF_WIDTH },
  ];
  const labelAt = control === undefined ? { x: (start.x + end.x) / 2, y: (start.y + end.y) / 2 } : { x: (start.x + 2 * control.x + end.x) / 4, y: (start.y + 2 * control.y + end.y) / 4 };
  return { x1: start.x, y1: start.y, x2: end.x, y2: end.y, cx: control?.x, cy: control?.y, arrow, labelAt };
}

/** The point of an ellipse at the angle `angle` (radians, clockwise from the right, as the screen counts). */
export function onEllipse(rx: number, ry: number, angle: number): GraphPoint {
  return { x: rx * Math.cos(angle), y: ry * Math.sin(angle) };
}

/** The squared distance from a point to a segment, and the segment's parameter of the nearest point. */
export function distanceToSegmentSquared(px: number, py: number, x1: number, y1: number, x2: number, y2: number): number {
  const dx = x2 - x1;
  const dy = y2 - y1;
  const length = dx * dx + dy * dy;
  const t = length === 0 ? 0 : Math.max(0, Math.min(1, ((px - x1) * dx + (py - y1) * dy) / length));
  const nx = x1 + t * dx - px;
  const ny = y1 + t * dy - py;
  return nx * nx + ny * ny;
}
