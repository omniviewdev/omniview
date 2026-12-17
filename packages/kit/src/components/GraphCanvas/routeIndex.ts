import type { GraphPoint, GraphRect } from './engine';
import type { PlacedNode } from './layout';

/** The leaves are the placed nodes themselves. Split the wider spread of centres, not
 * the rank: two packed frames can put different ranks at the same world coordinate. */
export type RouteIndex = PlacedNode | { readonly box: GraphRect; readonly left: RouteIndex; readonly right: RouteIndex };

export function routeIndex(nodes: Iterable<PlacedNode>): RouteIndex | undefined {
  const items = [...nodes];
  function build(start: number, end: number): RouteIndex {
    if (end - start === 1) {
      return items.at(start)!;
    }

    let x0 = Infinity;
    let x1 = -Infinity;
    let y0 = Infinity;
    let y1 = -Infinity;
    for (let i = start; i < end; i += 1) {
      const { x, y } = items.at(i)!;
      x0 = Math.min(x0, x);
      x1 = Math.max(x1, x);
      y0 = Math.min(y0, y);
      y1 = Math.max(y1, y);
    }

    const axis = x1 - x0 >= y1 - y0 ? 'x' : 'y';
    const middle = axis === 'x' ? (x0 + x1) / 2 : (y0 + y1) / 2;
    let cut = start;
    for (let i = start; i < end; i += 1) {
      const item = items.at(i)!;
      if (item[axis] < middle) {
        items[i] = items.at(cut)!;
        items[cut] = item;
        cut += 1;
      }
    }

    // Old and new footprints in a change index may have the same centre.
    if (cut === start || cut === end) {
      cut = (start + end) >>> 1;
    }

    const left = build(start, cut);
    const right = build(cut, end);
    const a = left.box;
    const b = right.box;
    return { left, right, box: { x0: Math.min(a.x0, b.x0), y0: Math.min(a.y0, b.y0), x1: Math.max(a.x1, b.x1), y1: Math.max(a.y1, b.y1) } };
  }

  return items.length === 0 ? undefined : build(0, items.length);
}

/** A rail on the edge of a clearance strip is legal. */
function overlaps(box: GraphRect, x0: number, y0: number, x1: number, y1: number, pad: number): boolean {
  return x0 < box.x1 + pad && x1 > box.x0 - pad && y0 < box.y1 + pad && y1 > box.y0 - pad;
}

/** Stop at the first match unless a blocked leg needs all its crossings in order. */
function search(index: RouteIndex, x0: number, y0: number, x1: number, y1: number, pad: number, all?: PlacedNode[], from?: string, to?: string): PlacedNode | undefined {
  if (!overlaps(index.box, x0, y0, x1, y1, pad)) {
    return undefined;
  }

  if ('left' in index) {
    return search(index.left, x0, y0, x1, y1, pad, all, from, to) ?? search(index.right, x0, y0, x1, y1, pad, all, from, to);
  }

  if (index.id === from || index.id === to) {
    return undefined;
  }

  if (all !== undefined) {
    all.push(index);
    return undefined;
  }

  return index;
}

/** The placer leaves at least 16 units between footprints. The extra room also
 * keeps the rounded part of an elbow clear when it follows two sides of a box. */
export const CLEARANCE = 8;

export function onLeg(index: RouteIndex, a: GraphPoint, b: GraphPoint, all?: PlacedNode[]): PlacedNode | undefined {
  return search(index, Math.min(a.x, b.x), Math.min(a.y, b.y), Math.max(a.x, b.x), Math.max(a.y, b.y), CLEARANCE, all);
}

const CURVE_PAD = 1;
const TERMINAL = 4;

/** An endpoint inside the open box proves a hit. So does crossing one axis
 * between the endpoints when the entire hull fits inside the other axis. */
function crosses(box: GraphRect, ax: number, ay: number, dx: number, dy: number, x0: number, y0: number, x1: number, y1: number): boolean {
  const left = box.x0 - CURVE_PAD;
  const right = box.x1 + CURVE_PAD;
  const top = box.y0 - CURVE_PAD;
  const bottom = box.y1 + CURVE_PAD;

  return (ax > left && ax < right && ay > top && ay < bottom)
    || (dx > left && dx < right && dy > top && dy < bottom)
    || (x0 > left && x1 < right && Math.min(ay, dy) < bottom && Math.max(ay, dy) > top)
    || (y0 > top && y1 < bottom && Math.min(ax, dx) < right && Math.max(ax, dx) > left);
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
  const reach = CURVE_PAD + Math.max(TERMINAL, 3 * span / (1 << depth));
  const margin = reach * (Math.abs(nx) + Math.abs(ny));
  const low = nx * ((nx < 0 ? box.x1 : box.x0) - ax) + ny * ((ny < 0 ? box.y1 : box.y0) - ay);
  const high = nx * ((nx < 0 ? box.x0 : box.x1) - ax) + ny * ((ny < 0 ? box.y0 : box.y1) - ay);

  return low > Math.max(0, b, c) + margin || high < Math.min(0, b, c) - margin;
}

/** Bisect in travel order, passing only the subtree still in reach of the hull.
 * Only the original route needs the first obstacle; trials and invalidation
 * can stop at any proven crossing. */
export function onCurve(index: RouteIndex, points: readonly GraphPoint[], from: string, to: string, mode: 'first' | 'any' = 'first'): PlacedNode | undefined {
  function candidate(node: RouteIndex, x0: number, y0: number, x1: number, y1: number): boolean {
    return overlaps(node.box, x0, y0, x1, y1, CURVE_PAD) && ('left' in node || (node.id !== from && node.id !== to));
  }

  function visit(root: RouteIndex, witness: PlacedNode | undefined, ax: number, ay: number, bx: number, by: number, cx: number, cy: number, dx: number, dy: number, depth: number): PlacedNode | undefined {
    const x0 = Math.min(ax, bx, cx, dx);
    const y0 = Math.min(ay, by, cy, dy);
    const x1 = Math.max(ax, bx, cx, dx);
    const y1 = Math.max(ay, by, cy, dy);
    if (!candidate(root, x0, y0, x1, y1)) {
      return undefined;
    }

    let node = root;
    while ('left' in node) {
      const left = candidate(node.left, x0, y0, x1, y1);
      const right = candidate(node.right, x0, y0, x1, y1);
      if (left && right) {
        break;
      }

      if (!left && !right) {
        return undefined;
      }

      node = left ? node.left : node.right;
    }

    const width = x1 - x0;
    const height = y1 - y0;
    const terminal = depth === 0 || (width <= TERMINAL && height <= TERMINAL);
    let hit = witness;
    if ('left' in node) {
      // Overlapping branch bounds may enclose an empty aisle. Before splitting
      // again at the same fork, prove a leaf is present. Retain that proof for
      // each half it still overlaps. Terminal ties always use tree order.
      if (terminal) {
        return search(node, x0, y0, x1, y1, CURVE_PAD, undefined, from, to);
      }

      if (node === root) {
        if (hit === undefined || !overlaps(hit.box, x0, y0, x1, y1, CURVE_PAD)) {
          hit = search(node, x0, y0, x1, y1, CURVE_PAD, undefined, from, to);
        }

        if (hit === undefined || (mode === 'any' && crosses(hit.box, ax, ay, dx, dy, x0, y0, x1, y1))) {
          return hit;
        }
      }
    } else {
      if (terminal || crosses(node.box, ax, ay, dx, dy, x0, y0, x1, y1)) {
        return node;
      }

      if (width > TERMINAL && height > TERMINAL && offChord(node.box, ax, ay, bx, by, cx, cy, dx, dy, Math.max(width, height), depth)) {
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

    return visit(node, hit, ax, ay, abx, aby, ex, ey, mx, my, depth - 1) ?? visit(node, hit, mx, my, fx, fy, cdx, cdy, dx, dy, depth - 1);
  }

  const a = points.at(0)!;
  const b = points.at(1)!;
  const c = points.at(2)!;
  const d = points.at(3)!;

  return visit(index, undefined, a.x, a.y, b.x, b.y, c.x, c.y, d.x, d.y, 18);
}
