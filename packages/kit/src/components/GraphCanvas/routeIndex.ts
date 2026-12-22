import type { GraphPoint, GraphRect } from './engine';
import type { PlacedNode } from './layout';

/** The placer leaves at least 16 units between footprints. The extra room also
 * keeps the rounded part of an elbow clear when it follows two sides of a box. */
export const CLEARANCE = 8;
const CURVE_PAD = 1;
const TERMINAL = 4;

/** Pad each footprint once, not at every visit. Keep both open boundaries:
 * subtracting the pad from a query instead can round a tangent into a hit.
 * Branches and leaves share one flat record, with no separate box objects. */
type Bounds = GraphRect & {
  readonly railX0: number;
  readonly railY0: number;
  readonly railX1: number;
  readonly railY1: number;
};
type Leaf = Bounds & { readonly item: PlacedNode; readonly left: undefined; readonly right: undefined };
export type RouteIndex = Leaf | (Bounds & { readonly item: undefined; readonly left: RouteIndex; readonly right: RouteIndex });

/** The spread of the centres of `items[start, end)`: the first four numbers are x0, x1, y0, y1. */
function spreadOf(items: readonly PlacedNode[], start: number, end: number): [number, number, number, number] {
  let x0 = Infinity;
  let x1 = -Infinity;
  let y0 = Infinity;
  let y1 = -Infinity;
  for (let i = start; i < end; i += 1) {
    const { x, y } = items[i]!;
    if (x < x0) {
      x0 = x;
    }

    if (x > x1) {
      x1 = x;
    }

    if (y < y0) {
      y0 = y;
    }

    if (y > y1) {
      y1 = y;
    }
  }

  return [x0, x1, y0, y1];
}

/** Split the wider spread of centres, not the rank: two packed frames can
 * put different ranks at the same world coordinate. The index is built on every live update, and the
 * first runs cold: each level reads its items once, comparing instead of calling Math.min and Math.max,
 * and measures the spread of both halves while it splits. */
export function routeIndex(nodes: Iterable<PlacedNode>): RouteIndex | undefined {
  const items = [...nodes];
  function build(start: number, end: number, x0: number, x1: number, y0: number, y1: number): RouteIndex {
    if (end - start === 1) {
      const item = items[start]!;
      const { box } = item;
      return {
        item, left: undefined, right: undefined,
        x0: box.x0 - CURVE_PAD, y0: box.y0 - CURVE_PAD, x1: box.x1 + CURVE_PAD, y1: box.y1 + CURVE_PAD,
        railX0: box.x0 - CLEARANCE, railY0: box.y0 - CLEARANCE, railX1: box.x1 + CLEARANCE, railY1: box.y1 + CLEARANCE,
      };
    }

    const alongX = x1 - x0 >= y1 - y0;
    const middle = alongX ? (x0 + x1) / 2 : (y0 + y1) / 2;
    let cut = start;
    let lowX0 = Infinity;
    let lowX1 = -Infinity;
    let lowY0 = Infinity;
    let lowY1 = -Infinity;
    let highX0 = Infinity;
    let highX1 = -Infinity;
    let highY0 = Infinity;
    let highY1 = -Infinity;
    for (let i = start; i < end; i += 1) {
      const item = items[i]!;
      const { x, y } = item;
      if ((alongX ? x : y) < middle) {
        items[i] = items[cut]!;
        items[cut] = item;
        cut += 1;
        if (x < lowX0) {
          lowX0 = x;
        }

        if (x > lowX1) {
          lowX1 = x;
        }

        if (y < lowY0) {
          lowY0 = y;
        }

        if (y > lowY1) {
          lowY1 = y;
        }
      } else {
        if (x < highX0) {
          highX0 = x;
        }

        if (x > highX1) {
          highX1 = x;
        }

        if (y < highY0) {
          highY0 = y;
        }

        if (y > highY1) {
          highY1 = y;
        }
      }
    }

    let left: RouteIndex;
    let right: RouteIndex;
    if (cut === start || cut === end) {
      // Old and new footprints in a change index may have the same centre.
      cut = (start + end) >>> 1;
      const [ax0, ax1, ay0, ay1] = spreadOf(items, start, cut);
      const [bx0, bx1, by0, by1] = spreadOf(items, cut, end);
      left = build(start, cut, ax0, ax1, ay0, ay1);
      right = build(cut, end, bx0, bx1, by0, by1);
    } else {
      left = build(start, cut, lowX0, lowX1, lowY0, lowY1);
      right = build(cut, end, highX0, highX1, highY0, highY1);
    }

    return {
      item: undefined, left, right,
      x0: left.x0 < right.x0 ? left.x0 : right.x0, y0: left.y0 < right.y0 ? left.y0 : right.y0,
      x1: left.x1 > right.x1 ? left.x1 : right.x1, y1: left.y1 > right.y1 ? left.y1 : right.y1,
      railX0: left.railX0 < right.railX0 ? left.railX0 : right.railX0, railY0: left.railY0 < right.railY0 ? left.railY0 : right.railY0,
      railX1: left.railX1 > right.railX1 ? left.railX1 : right.railX1, railY1: left.railY1 > right.railY1 ? left.railY1 : right.railY1,
    };
  }

  if (items.length === 0) {
    return undefined;
  }

  const [x0, x1, y0, y1] = spreadOf(items, 0, items.length);
  return build(0, items.length, x0, x1, y0, y1);
}

function overlaps(box: GraphRect, x0: number, y0: number, x1: number, y1: number): boolean {
  return x0 < box.x1 && x1 > box.x0 && y0 < box.y1 && y1 > box.y0;
}

/** Rails and curves each have their own walk: a function that serves both takes the branch it has not seen before at a call
 * from the other, and each of those is a deoptimisation in a first call. Rails stop short of their ports and meet every
 * card; only curves exclude their own two cards.
 *
 * The root already passed. Walk single-child runs without recursing on
 * misses. At a fork both children have passed, even if their bounds are empty
 * of actual crossings. */
function narrowRails(root: RouteIndex, x0: number, y0: number, x1: number, y1: number): RouteIndex | undefined {
  let node = root;
  while (node.item === undefined) {
    const l = node.left;
    const r = node.right;
    const left = x0 < l.railX1 && x1 > l.railX0 && y0 < l.railY1 && y1 > l.railY0;
    const right = x0 < r.railX1 && x1 > r.railX0 && y0 < r.railY1 && y1 > r.railY0;
    if (left && right) {
      break;
    }

    if (!left && !right) {
      return undefined;
    }

    node = left ? l : r;
  }

  return node;
}

/** The same walk for a curve, which leaves out the two cards at its own ends. */
function narrowCurve(root: RouteIndex, x0: number, y0: number, x1: number, y1: number, from: string, to: string): RouteIndex | undefined {
  let node = root;
  while (node.item === undefined) {
    const l = node.left;
    const r = node.right;
    const left = x0 < l.x1 && x1 > l.x0 && y0 < l.y1 && y1 > l.y0 && (l.item === undefined || (l.item.id !== from && l.item.id !== to));
    const right = x0 < r.x1 && x1 > r.x0 && y0 < r.y1 && y1 > r.y0 && (r.item === undefined || (r.item.id !== from && r.item.id !== to));
    if (left && right) {
      break;
    }

    if (!left && !right) {
      return undefined;
    }

    node = left ? l : r;
  }

  return node;
}

/** Start at a leaf or fork returned by narrowRails. Keep left-first ties even
 * when collecting every crossing for a blocked leg. */
function searchRails(root: RouteIndex, x0: number, y0: number, x1: number, y1: number, all: PlacedNode[] | undefined): Leaf | undefined {
  let node = root;
  while (node.item === undefined) {
    const left = narrowRails(node.left, x0, y0, x1, y1);
    if (left !== undefined) {
      const hit = searchRails(left, x0, y0, x1, y1, all);
      if (hit !== undefined) {
        return hit;
      }
    }

    const right = narrowRails(node.right, x0, y0, x1, y1);
    if (right === undefined) {
      return undefined;
    }

    node = right;
  }

  if (all !== undefined) {
    all.push(node.item);
    return undefined;
  }

  return node;
}

/** The same search for a curve, from a leaf or fork returned by narrowCurve. */
function searchCurve(root: RouteIndex, x0: number, y0: number, x1: number, y1: number, from: string, to: string): Leaf | undefined {
  let node = root;
  while (node.item === undefined) {
    const left = narrowCurve(node.left, x0, y0, x1, y1, from, to);
    if (left !== undefined) {
      const hit = searchCurve(left, x0, y0, x1, y1, from, to);
      if (hit !== undefined) {
        return hit;
      }
    }

    const right = narrowCurve(node.right, x0, y0, x1, y1, from, to);
    if (right === undefined) {
      return undefined;
    }

    node = right;
  }

  return node;
}

export function onLeg(index: RouteIndex, a: GraphPoint, b: GraphPoint, all?: PlacedNode[]): PlacedNode | undefined {
  const x0 = a.x < b.x ? a.x : b.x;
  const y0 = a.y < b.y ? a.y : b.y;
  const x1 = a.x < b.x ? b.x : a.x;
  const y1 = a.y < b.y ? b.y : a.y;
  const node = x0 < index.railX1 && x1 > index.railX0 && y0 < index.railY1 && y1 > index.railY0 ? narrowRails(index, x0, y0, x1, y1) : undefined;
  return node === undefined ? undefined : searchRails(node, x0, y0, x1, y1, all)?.item;
}

/** An endpoint inside the open box proves a hit. So does crossing one axis
 * between the endpoints when the entire hull fits inside the other axis. */
function crosses(box: GraphRect, ax: number, ay: number, dx: number, dy: number, x0: number, y0: number, x1: number, y1: number): boolean {
  const { x0: left, x1: right, y0: top, y1: bottom } = box;

  return (ax > left && ax < right && ay > top && ay < bottom)
    || (dx > left && dx < right && dy > top && dy < bottom)
    || (x0 > left && x1 < right && (ay < dy ? ay : dy) < bottom && (ay < dy ? dy : ay) > top)
    || (y0 > top && y1 < bottom && (ax < dx ? ax : dx) < right && (ax < dx ? dx : ax) > left);
}

/** Project onto the chord normal. Both ends project to zero, so the controls
 * bound the whole curve. Keep even near misses counted by a terminal hull:
 * each split at least halves the largest control step, and there are three
 * steps across a hull if the depth limit wins before the size limit. */
function offChord(box: GraphRect, ax: number, ay: number, bx: number, by: number, cx: number, cy: number, dx: number, dy: number, span: number, depth: number): boolean {
  const nx = dy - ay;
  const ny = ax - dx;
  const b = nx * (bx - ax) + ny * (by - ay);
  const c = nx * (cx - ax) + ny * (cy - ay);
  const scaled = 3 * span / (1 << depth);
  const reach = CURVE_PAD + (scaled > TERMINAL ? scaled : TERMINAL);
  const margin = reach * (Math.abs(nx) + Math.abs(ny));
  const low = nx * ((nx < 0 ? box.x1 : box.x0) - ax) + ny * ((ny < 0 ? box.y1 : box.y0) - ay);
  const high = nx * ((nx < 0 ? box.x0 : box.x1) - ax) + ny * ((ny < 0 ? box.y0 : box.y1) - ay);

  const most = b > c ? (b > 0 ? b : 0) : (c > 0 ? c : 0);
  const least = b < c ? (b < 0 ? b : 0) : (c < 0 ? c : 0);
  return low > most + margin || high < least - margin;
}

/** Bisect in travel order, passing only the subtree still in reach of the hull.
 * Only the original route needs the first obstacle; trials and invalidation
 * can stop at any proven crossing. */
function visit(root: RouteIndex, witness: Leaf | undefined, ax: number, ay: number, bx: number, by: number, cx: number, cy: number, dx: number, dy: number, depth: number, from: string, to: string, mode: 'first' | 'any'): Leaf | undefined {
  // The bounds of the controls, compared in pairs: a variadic Math.min or Math.max is a call that costs more than
  // the rest of the visit until the function is optimised, and a first call makes eight of them at each of 14,000 visits.
  const xab0 = ax < bx ? ax : bx;
  const xab1 = ax < bx ? bx : ax;
  const xcd0 = cx < dx ? cx : dx;
  const xcd1 = cx < dx ? dx : cx;
  const yab0 = ay < by ? ay : by;
  const yab1 = ay < by ? by : ay;
  const ycd0 = cy < dy ? cy : dy;
  const ycd1 = cy < dy ? dy : cy;
  const x0 = xab0 < xcd0 ? xab0 : xcd0;
  const x1 = xab1 > xcd1 ? xab1 : xcd1;
  const y0 = yab0 < ycd0 ? yab0 : ycd0;
  const y1 = yab1 > ycd1 ? yab1 : ycd1;
  const node = overlaps(root, x0, y0, x1, y1) ? narrowCurve(root, x0, y0, x1, y1, from, to) : undefined;
  if (node === undefined) {
    return undefined;
  }

  const width = x1 - x0;
  const height = y1 - y0;
  const terminal = depth === 0 || (width <= TERMINAL && height <= TERMINAL);
  let hit = witness;
  if (node.item === undefined) {
    // Overlapping branch bounds may enclose an empty aisle. Before splitting
    // again at the same fork, prove a leaf is present. Retain that proof for
    // each half it still overlaps. Terminal ties always use tree order.
    if (terminal) {
      return searchCurve(node, x0, y0, x1, y1, from, to);
    }

    if (node === root) {
      if (hit === undefined || !overlaps(hit, x0, y0, x1, y1)) {
        hit = searchCurve(node, x0, y0, x1, y1, from, to);
      }

      if (hit === undefined || (mode === 'any' && crosses(hit, ax, ay, dx, dy, x0, y0, x1, y1))) {
        return hit;
      }
    }
  } else {
    if (terminal || crosses(node, ax, ay, dx, dy, x0, y0, x1, y1)) {
      return node;
    }

    if (width > TERMINAL && height > TERMINAL && offChord(node.item.box, ax, ay, bx, by, cx, cy, dx, dy, width > height ? width : height, depth)) {
      return undefined;
    }
  }

  const abx = (ax + bx) / 2;
  const aby = (ay + by) / 2;
  const cdx = (cx + dx) / 2;
  const cdy = (cy + dy) / 2;
  const bcx = (bx + cx) / 2;
  const bcy = (by + cy) / 2;
  const ex = (abx + bcx) / 2;
  const ey = (aby + bcy) / 2;
  const fx = (bcx + cdx) / 2;
  const fy = (bcy + cdy) / 2;
  const mx = (ex + fx) / 2;
  const my = (ey + fy) / 2;

  return visit(node, hit, ax, ay, abx, aby, ex, ey, mx, my, depth - 1, from, to, mode)
    ?? visit(node, hit, mx, my, fx, fy, cdx, cdy, dx, dy, depth - 1, from, to, mode);
}

export function onCurve(index: RouteIndex, points: readonly GraphPoint[], from: string, to: string, mode: 'first' | 'any' = 'first'): PlacedNode | undefined {
  // Every deeper leaf passes the endpoint check in narrowCurve before subdivision.
  if (index.item !== undefined && (index.item.id === from || index.item.id === to)) {
    return undefined;
  }

  const a = points[0]!;
  const b = points[1]!;
  const c = points[2]!;
  const d = points[3]!;

  return visit(index, undefined, a.x, a.y, b.x, b.y, c.x, c.y, d.x, d.y, 18, from, to, mode)?.item;
}

/** Whether a leg at `at` on one axis comes closer than `margin` to a card other than the two at its ends. */
export function besideCard(index: RouteIndex, margin: number, axis: 'x' | 'y', at: number, low: number, high: number, from = '', to = ''): boolean {
  const near = at - margin + CURVE_PAD;
  const far = at + margin - CURVE_PAD;
  const x0 = axis === 'x' ? near : low;
  const x1 = axis === 'x' ? far : high;
  const y0 = axis === 'x' ? low : near;
  const y1 = axis === 'x' ? high : far;
  const node = overlaps(index, x0, y0, x1, y1) ? narrowCurve(index, x0, y0, x1, y1, from, to) : undefined;
  return node !== undefined && searchCurve(node, x0, y0, x1, y1, from, to) !== undefined;
}
