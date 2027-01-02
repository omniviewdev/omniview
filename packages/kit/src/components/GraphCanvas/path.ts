import type { GraphPoint, GraphScenePath } from './engine';

export const ARROW_LENGTH = 9;
export const ARROW_HALF_WIDTH = 4.2;
const ORIGIN: GraphPoint = { x: 0, y: 0 };

function between(a: GraphPoint, b: GraphPoint, share: number): GraphPoint {
  return { x: a.x + (b.x - a.x) * share, y: a.y + (b.y - a.y) * share };
}

type Segment = (end: GraphPoint, first?: GraphPoint, second?: GraphPoint) => void;

/** The exact segments shared by SVG, picking and frame crossings, starting at the first point. */
export function trace({ kind, points, radius = 8 }: GraphScenePath, emit: Segment): void {
  if (kind === 'curve') {
    emit(points[3]!, points[1], points[2]);
    return;
  }

  let previous = points[0]!;
  let corner = points[1]!;
  for (let i = 2; i < points.length; i += 1) {
    const next = points[i]!;
    const dx = next.x - corner.x;
    const dy = next.y - corner.y;
    if (dx === 0 && dy === 0) {
      continue;
    }

    const ax = previous.x - corner.x;
    const ay = previous.y - corner.y;
    if (radius > 0 && ax * dy !== ay * dx) {
      const before = Math.hypot(ax, ay);
      const after = Math.hypot(dx, dy);
      // Neither turn adjoining a short leg may consume more than half of it.
      const trim = Math.min(radius, before / 2, after / 2);
      emit(between(corner, previous, trim / before));
      emit(between(corner, next, trim / after), corner);
    } else if (ax !== 0 || ay !== 0) {
      emit(corner);
    }

    previous = corner;
    corner = next;
  }

  emit(corner);
}

function pair(point: GraphPoint): string {
  return `${String(point.x)},${String(point.y)}`;
}

/** The SVG `d` attribute for a routed scene path, in graph units, without the arrowhead. */
export function pathData(path: GraphScenePath): string {
  const { points } = path;
  if (points.length < 2) {
    return points.length === 0 ? '' : `M${pair(points[0]!)}`;
  }

  if (points.length === 2) {
    return `M${pair(points[0]!)}L${pair(points[1]!)}`;
  }

  const cached = measurements.get(path);
  if (cached?.data !== undefined) {
    return cached.data;
  }

  let data = `M${pair(points[0]!)}`;
  trace(path, (end, first, second) => {
    if (first === undefined) {
      data += `L${pair(end)}`;
    } else if (second === undefined) {
      data += `Q${pair(first)} ${pair(end)}`;
    } else {
      data += `C${pair(first)} ${pair(second)} ${pair(end)}`;
    }
  });
  if (cached !== undefined) {
    cached.data = data;
  }

  return data;
}

// A chord over a parameter step h misses the curve by at most max(|B''|) * h² / 8.
// Aim for a quarter graph unit, include the midpoint, and bound work on very long edges.
function curvature(a: GraphPoint, b: GraphPoint, c: GraphPoint): number {
  return Math.hypot(a.x - 2 * b.x + c.x, a.y - 2 * b.y + c.y);
}

function flatten(
  start: GraphPoint,
  end: GraphPoint,
  first: GraphPoint,
  second: GraphPoint | undefined,
  append: (p: GraphPoint) => void,
): void {
  const bound =
    second === undefined
      ? curvature(start, first, end)
      : 3 * Math.max(curvature(start, first, second), curvature(first, second, end));
  const steps = Math.min(512, 2 * Math.ceil(Math.sqrt(bound) / 2));
  for (let i = 1; i < steps; i += 1) {
    const t = i / steps;
    const u = 1 - t;
    if (second === undefined) {
      append({
        x: u * u * start.x + 2 * u * t * first.x + t * t * end.x,
        y: u * u * start.y + 2 * u * t * first.y + t * t * end.y,
      });
    } else {
      const a = u * u * u;
      const b = 3 * u * u * t;
      const c = 3 * u * t * t;
      const d = t * t * t;
      append({
        x: a * start.x + b * first.x + c * second.x + d * end.x,
        y: a * start.y + b * first.y + c * second.y + d * end.y,
      });
    }
  }
}

// The route, not a scene or a frame, owns its samples. Labels and the hit index reuse
// them even when only some lines were routed again. Straight lines need no cache.
type Measurement = {
  readonly points: readonly GraphPoint[];
  readonly distances: readonly number[];
  data?: string;
};
const measurements = new WeakMap<GraphScenePath, Measurement>();

function measure(path: GraphScenePath): Measurement {
  const cached = measurements.get(path);
  if (cached !== undefined) {
    return cached;
  }

  let last = path.points[0]!;
  const points = [last];
  const distances = [0];
  let distance = 0;
  const append = (point: GraphPoint) => {
    if (point.x !== last.x || point.y !== last.y) {
      distance += Math.hypot(point.x - last.x, point.y - last.y);
      points.push(point);
      distances.push(distance);
      last = point;
    }
  };

  trace(path, (end, first, second) => {
    if (first !== undefined) {
      flatten(last, end, first, second, append);
    }

    append(end);
  });
  const result = { points, distances };
  measurements.set(path, result);
  return result;
}

/** The least and the greatest value that one coordinate of a cubic takes on the painted line. Its controls can lie several times further out. */
export function cubicRange(a: number, b: number, c: number, d: number): readonly [number, number] {
  let low = a < d ? a : d;
  let high = a < d ? d : a;
  if (b >= low && b <= high && c >= low && c <= high) {
    return [low, high];
  }

  // The derivative over three: p t² + 2 q t + r.
  const p = d - a + 3 * (b - c);
  const q = a - 2 * b + c;
  const r = b - a;
  const root = Math.sqrt(Math.max(0, q * q - p * r));
  // The stable pair of roots: neither subtracts two numbers of one size.
  const sum = q < 0 ? root - q : -root - q;
  for (const t of [sum / p, r / sum]) {
    if (t > 0 && t < 1) {
      const s = 1 - t;
      const value = s * s * s * a + 3 * s * s * t * b + 3 * s * t * t * c + t * t * t * d;
      low = value < low ? value : low;
      high = value > high ? value : high;
    }
  }

  return [low, high];
}

/** Endpoints and samples along the painted line, in order, for picking. */
export function pathPolyline(path: GraphScenePath): readonly GraphPoint[] {
  return path.points.length <= 2 ? path.points : measure(path).points;
}

/** A label position at a fraction of the painted length, not of the Bézier parameter. */
export function pathPoint(path: GraphScenePath, share: number): GraphPoint {
  const start = path.points[0] ?? ORIGIN;
  if (share <= 0 || path.points.length < 2) {
    return start;
  }

  const end = path.points[path.points.length - 1]!;
  if (share >= 1) {
    return end;
  }

  if (path.points.length === 2) {
    return between(start, end, share);
  }

  // Opposite legs on a centred rail and opposite cubic handles give equal-length
  // halves. A same-side bow instead mirrors about the axis between the two ends.
  // Both put the label exactly without sampling a path that may never be picked.
  if (share === 0.5 && path.points.length === 4) {
    const first = path.points[1]!;
    const second = path.points[2]!;
    const centredX = start.x + end.x === first.x + second.x;
    const centredY = start.y + end.y === first.y + second.y;
    if (centredX && centredY) {
      return between(start, end, 0.5);
    }

    if (
      path.kind === 'curve' &&
      ((centredX && start.y === end.y && first.y === second.y) ||
        (centredY && start.x === end.x && first.x === second.x))
    ) {
      return {
        x: (start.x + end.x + 3 * (first.x + second.x)) / 8,
        y: (start.y + end.y + 3 * (first.y + second.y)) / 8,
      };
    }
  }

  const { points, distances } = measure(path);
  const target = distances[distances.length - 1]! * share;
  if (target === 0) {
    return start;
  }

  let left = 0;
  let right = points.length - 1;
  while (left + 1 < right) {
    const mid = (left + right) >>> 1;
    if (distances[mid]! < target) {
      left = mid;
    } else {
      right = mid;
    }
  }

  const before = distances[left]!;
  return between(points[left]!, points[right]!, (target - before) / (distances[right]! - before));
}

/** Orient the arrow by the last leg or cubic tangent, skipping coincident controls at the tip. */
export function pathArrow({
  points,
}: GraphScenePath): readonly [GraphPoint, GraphPoint, GraphPoint] {
  const tip = points[points.length - 1] ?? ORIGIN;
  for (let i = points.length - 2; i >= 0; i -= 1) {
    const previous = points[i]!;
    const dx = tip.x - previous.x;
    const dy = tip.y - previous.y;
    const length = Math.hypot(dx, dy);
    if (length > 0) {
      const ux = dx / length;
      const uy = dy / length;
      const x = tip.x - ux * ARROW_LENGTH;
      const y = tip.y - uy * ARROW_LENGTH;
      return [
        tip,
        { x: x - uy * ARROW_HALF_WIDTH, y: y + ux * ARROW_HALF_WIDTH },
        { x: x + uy * ARROW_HALF_WIDTH, y: y - ux * ARROW_HALF_WIDTH },
      ];
    }
  }

  return [tip, tip, tip];
}
