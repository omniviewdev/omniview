import type { GraphPoint, GraphRect, GraphScenePath } from './engine';
import { overlaps } from './geometry';
import type { GraphLayout } from './layout';
import { compare } from './model';
import { trace } from './path';
import type { GraphGroup } from './types';

/** The SVG frame's corner radius, in graph units. */
export const FRAME_RADIUS = 8;

export type FrameCrossing = GraphPoint & {
  readonly groupId: string;
  readonly edgeId: string;
  readonly kind: 'scope' | 'network';
};

type Frame = {
  readonly id: string;
  readonly kind: FrameCrossing['kind'];
  readonly box: GraphRect;
  readonly rx: number;
  readonly ry: number;
  readonly left: number;
  readonly right: number;
  readonly top: number;
  readonly bottom: number;
  readonly seen: Set<string>;
};

// Power coefficients, constant first, for one coordinate of the painted segment.
function coefficients(
  start: number,
  end: number,
  first?: number,
  second?: number,
): readonly number[] {
  if (first === undefined) {
    return [start, end - start];
  }

  const a = first - start;
  if (second === undefined) {
    return [start, 2 * a, end - first - a];
  }

  const b = second - first;
  return [start, 3 * a, 3 * (b - a), end - second - 2 * b + a];
}

function value(poly: readonly number[], t: number): number {
  let v = poly[poly.length - 1]!;
  for (let i = poly.length - 2; i >= 0; i -= 1) {
    v = v * t + poly[i]!;
  }

  return v;
}

/** Between consecutive stationary points there is at most one sign change. Keep
 * the turns as cuts too: a midpoint used to classify a span must not be a tangent. */
function split(turns: number[], cuts: number[], distance: (t: number) => number): void {
  let start = 0;
  let before = distance(0);
  for (const end of turns.sort((a, b) => a - b)) {
    const after = distance(end);
    if (before * after < 0) {
      let low = start;
      let high = end;
      for (let i = 0; i < 48; i += 1) {
        const mid = (low + high) / 2;
        const side = distance(mid);
        if (side === 0) {
          low = mid;
          high = mid;
          break;
        }

        if (side < 0 === before < 0) {
          low = mid;
        } else {
          high = mid;
        }
      }

      cuts.push((low + high) / 2);
    }

    if (end < 1) {
      cuts.push(end);
    }

    start = end;
    before = after;
  }
}

function roots(poly: readonly number[], target: number, cuts: number[]): void {
  let degree = poly.length - 1;
  while (degree > 0 && poly[degree] === 0) {
    degree -= 1;
  }

  if (degree === 0) {
    return;
  }

  if (degree === 1) {
    const t = (target - poly[0]!) / poly[1]!;
    if (t > 0 && t < 1) {
      cuts.push(t);
    }

    return;
  }

  const slope: number[] = [];
  for (let i = 1; i <= degree; i += 1) {
    slope.push(i * poly[i]!);
  }

  const turns = [1];
  roots(slope, 0, turns);
  split(turns, cuts, (t) => value(poly, t) - target);
}

/** A cubic can meet an ellipse six times. Partition by the derivative of
 * squared distance, then evaluate the actual distance to avoid cancellation
 * near the far end of a long route. The span test discards the other quadrants. */
function corner(
  x: readonly number[],
  y: readonly number[],
  cx: number,
  cy: number,
  { rx, ry }: Frame,
  cuts: number[],
): void {
  const slope = new Array<number>(2 * x.length - 2).fill(0);
  for (let i = 0; i < x.length; i += 1) {
    const dx = (x[i]! - (i === 0 ? cx : 0)) / (rx * rx);
    const dy = (y[i]! - (i === 0 ? cy : 0)) / (ry * ry);
    for (let j = 1; j < x.length; j += 1) {
      const k = i + j - 1;
      slope[k] = slope[k]! + j * (dx * x[j]! + dy * y[j]!);
    }
  }

  const turns = [1];
  roots(slope, 0, turns);
  split(turns, cuts, (t) => ((value(x, t) - cx) / rx) ** 2 + ((value(y, t) - cy) / ry) ** 2 - 1);
}

/** Both central strips of the rounded rectangle are convex, including their edges. */
function inStrip(
  { box, left, right, top, bottom }: Frame,
  x0: number,
  y0: number,
  x1: number,
  y1: number,
): boolean {
  return (
    (x0 >= left && x1 <= right && y0 >= box.y0 && y1 <= box.y1) ||
    (y0 >= top && y1 <= bottom && x0 >= box.x0 && x1 <= box.x1)
  );
}

function crossings(
  path: GraphScenePath,
  edgeId: string,
  frame: Frame,
  result: FrameCrossing[],
): void {
  const { box, left, right, top, bottom, rx, ry, seen } = frame;
  let inside: boolean | undefined;
  let exitX = 0;
  let exitY = 0;

  // Only a change of side counts. Skip runs along the border and mark their
  // interior end, so the same run reversed puts its marker in the same place.
  function span(next: boolean, ax: number, ay: number, bx: number, by: number): void {
    if (inside !== undefined && inside !== next) {
      const px = next ? ax : exitX;
      const py = next ? ay : exitY;
      // Keep the fixed coordinate of a straight side exact after root finding.
      const x = py >= top && py <= bottom ? (px < left ? box.x0 : box.x1) : px;
      const y = px >= left && px <= right ? (py < top ? box.y0 : box.y1) : py;
      // Branches describe their whole trunk. Merge coincident contacts per
      // frame, not by trunk id: the branches can cross again after they split.
      const key = `${Math.round(x * 1e6)}:${Math.round(y * 1e6)}`;
      if (!seen.has(key)) {
        seen.add(key);
        result.push({ groupId: frame.id, kind: frame.kind, edgeId, x, y });
      }
    }

    inside = next;
    exitX = bx;
    exitY = by;
  }

  const cuts: number[] = [];
  let previous = path.points[0]!;
  trace(path, (end, first, second) => {
    const start = previous;
    previous = end;
    const b = first ?? start;
    const c = second ?? end;
    const x0 = Math.min(start.x, b.x, c.x, end.x);
    const x1 = Math.max(start.x, b.x, c.x, end.x);
    const y0 = Math.min(start.y, b.y, c.y, end.y);
    const y1 = Math.max(start.y, b.y, c.y, end.y);
    if (x0 === x1 && y0 === y1) {
      return;
    }

    // Reject a whole control hull where possible. An adjacent turn may
    // start on the outline, so even a rejected span records its side.
    if (x1 < box.x0 || x0 > box.x1 || y1 < box.y0 || y0 > box.y1) {
      inside = false;
      return;
    }

    if (inStrip(frame, x0, y0, x1, y1)) {
      const verticalBorder = x0 === x1 && (x0 === box.x0 || x0 === box.x1);
      const horizontalBorder = y0 === y1 && (y0 === box.y0 || y0 === box.y1);
      if (!verticalBorder && !horizontalBorder) {
        span(true, start.x, start.y, end.x, end.y);
      }

      return;
    }

    const x = coefficients(start.x, end.x, first?.x, second?.x);
    const y = coefficients(start.y, end.y, first?.y, second?.y);
    cuts.length = 0;
    if (x0 < box.x0 && x1 > box.x0) {
      roots(x, box.x0, cuts);
    }

    if (x0 < box.x1 && x1 > box.x1) {
      roots(x, box.x1, cuts);
    }

    if (y0 < box.y0 && y1 > box.y0) {
      roots(y, box.y0, cuts);
    }

    if (y0 < box.y1 && y1 > box.y1) {
      roots(y, box.y1, cuts);
    }

    if (x0 < left && y0 < top) {
      corner(x, y, left, top, frame, cuts);
    }

    if (x0 < left && y1 > bottom) {
      corner(x, y, left, bottom, frame, cuts);
    }

    if (x1 > right && y0 < top) {
      corner(x, y, right, top, frame, cuts);
    }

    if (x1 > right && y1 > bottom) {
      corner(x, y, right, bottom, frame, cuts);
    }

    cuts.push(1);
    let from = 0;
    for (const to of cuts.sort((a, b) => a - b)) {
      if (to !== from) {
        const mid = (from + to) / 2;
        const px = value(x, mid);
        const py = value(y, mid);
        const dx = Math.max(left - px, 0, px - right) / rx;
        const dy = Math.max(top - py, 0, py - bottom) / ry;
        const side = dx * dx + dy * dy - 1;
        if (Math.abs(side) > 1e-11) {
          span(side < 0, value(x, from), value(y, from), value(x, to), value(y, to));
        }
      }

      from = to;
    }
  });
}

/** Crossings of the drawn routes, in edge and frame id order, then in travel
 * order. Membership alone says nothing about a detour through another frame. */
export function frameCrossings(
  layout: GraphLayout,
  groups: readonly GraphGroup[],
): readonly FrameCrossing[] {
  if (
    layout.groups === undefined ||
    layout.groups.length === 0 ||
    groups.length === 0 ||
    layout.edges.length === 0
  ) {
    return [];
  }

  const byId = new Map<string, GraphGroup>();
  for (const group of groups) {
    if (!byId.has(group.id)) {
      byId.set(group.id, group);
    }
  }

  const frames: Frame[] = [];
  for (const { id, box } of layout.groups) {
    const kind = byId.get(id)?.kind;
    if (kind === 'network' || kind === 'scope') {
      const rx = Math.min(FRAME_RADIUS, (box.x1 - box.x0) / 2);
      const ry = Math.min(FRAME_RADIUS, (box.y1 - box.y0) / 2);
      frames.push({
        id,
        kind,
        box,
        rx,
        ry,
        left: box.x0 + rx,
        right: box.x1 - rx,
        top: box.y0 + ry,
        bottom: box.y1 - ry,
        seen: new Set(),
      });
    }
  }

  if (frames.length === 0) {
    return [];
  }

  frames.sort((a, b) => compare(a.id, b.id));
  let { edges } = layout;
  for (let i = 1; i < edges.length; i += 1) {
    if (edges[i - 1]!.id > edges[i]!.id) {
      edges = [...edges].sort((a, b) => compare(a.id, b.id));
      break;
    }
  }

  const result: FrameCrossing[] = [];
  for (const {
    id,
    route: { path },
  } of edges) {
    if (path.points.length < 2) {
      continue;
    }

    let x0 = Infinity;
    let y0 = Infinity;
    let x1 = -Infinity;
    let y1 = -Infinity;
    for (const { x, y } of path.points) {
      x0 = Math.min(x0, x);
      x1 = Math.max(x1, x);
      y0 = Math.min(y0, y);
      y1 = Math.max(y1, y);
    }

    const bounds = { x0, y0, x1, y1 };
    for (const frame of frames) {
      if (overlaps(bounds, frame.box) && !inStrip(frame, x0, y0, x1, y1)) {
        crossings(path, id, frame, result);
      }
    }
  }

  return result;
}
