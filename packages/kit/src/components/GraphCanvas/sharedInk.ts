import { append } from './detours';
import type { GraphPathSplit, GraphPoint } from './engine';
import { inkOf } from './lineTone';
import type { Wire } from './tracks';
import type { CanvasEdge } from './types';

/** How far before a corner the plain ink begins: both cuts of a round turn (8 each way) fit in it, so the turn keeps its shape. */
const LEAD = 16;
const EPS = 1e-6;

type Line = {
  readonly id: string;
  readonly ink: string | undefined;
  /** To the end that the lines share. */
  readonly points: readonly GraphPoint[];
};

/** How far along the leg from `a` to `b` another line first lies on it, or Infinity. */
function meeting(a: GraphPoint, b: GraphPoint, { points }: Line): number {
  const axis = a.x === b.x ? 'x' : 'y';
  const along = axis === 'x' ? 'y' : 'x';
  const way = Math.sign(b[along] - a[along]);
  const length = Math.abs(b[along] - a[along]);
  let first = Infinity;
  for (let i = 1; i < points.length; i += 1) {
    const c = points[i - 1]!;
    const d = points[i]!;
    if (Math.abs(c[axis] - a[axis]) < EPS && Math.abs(d[axis] - a[axis]) < EPS) {
      const from = (c[along] - a[along]) * way;
      const to = (d[along] - a[along]) * way;
      const start = Math.max(0, Math.min(from, to));
      if (Math.min(length, Math.max(from, to)) - start > EPS) {
        first = Math.min(first, start);
      }
    }
  }

  return first;
}

/** The point `far` along the leg from `a` to `b`. */
function onto(a: GraphPoint, b: GraphPoint, far: number): GraphPoint {
  const share = far / (Math.abs(b.x - a.x) + Math.abs(b.y - a.y));
  return { x: a.x + (b.x - a.x) * share, y: a.y + (b.y - a.y) * share };
}

function split(line: Line, others: readonly Line[], head: boolean): GraphPathSplit | undefined {
  const { points } = line;
  for (let i = 1; i < points.length; i += 1) {
    const a = points[i - 1]!;
    const b = points[i]!;
    let far = Infinity;
    for (const other of others) {
      if (other.ink !== line.ink) {
        far = Math.min(far, meeting(a, b, other));
      }
    }

    if (far === Infinity) {
      continue;
    }

    let own: GraphPoint[];
    let shared: GraphPoint[];
    if (i === 1 || far >= LEAD) {
      const cut = onto(a, b, far);
      own = [...points.slice(0, i), cut];
      shared = [cut, ...points.slice(i)];
    } else {
      const before = points[i - 2]!;
      const length = Math.abs(a.x - before.x) + Math.abs(a.y - before.y);
      const cut = onto(a, before, Math.min(LEAD, length / 2));
      own = [...points.slice(0, i - 1), cut];
      shared = [cut, ...points.slice(i - 1)];
    }

    return head ? { own, shared, head } : { own: own.reverse(), shared: shared.reverse(), head };
  }

  return undefined;
}

/**
 * Where the lines of a trunk have more than one ink, the part of each toned line that another ink lies on. `ports` makes such a trunk only at a card that has no
 * room for a line of each ink. `lines` holds the elbow lines of `edges`, in their order.
 */
export function splitLines(
  edges: readonly CanvasEdge[],
  lines: ReadonlyArray<Wire | undefined>,
): ReadonlyMap<string, GraphPathSplit> {
  const trunks = new Map<string, number[]>();
  const mixed = new Set<string>();
  lines.forEach((wire, index) => {
    if (wire?.trunk !== undefined) {
      const held = trunks.get(wire.trunk);
      if (held === undefined) {
        trunks.set(wire.trunk, [index]);
      } else {
        held.push(index);
        if (inkOf(edges[held[0]!]!) !== inkOf(edges[index]!)) {
          mixed.add(wire.trunk);
        }
      }
    }
  });

  const splits = new Map<string, GraphPathSplit>();
  for (const trunk of mixed) {
    const members = trunks.get(trunk)!;
    const target = edges[members[0]!]!.to;
    const head = members.every((index) => edges[index]!.to === target);
    const run = members.map((index): Line => {
      const points: GraphPoint[] = [];
      for (const point of lines[index]!.points) {
        if (points.length === 0) {
          points.push(point);
        } else {
          append(points, point);
        }
      }

      const edge = edges[index]!;
      return { id: edge.id, ink: inkOf(edge), points: head ? points : points.reverse() };
    });
    for (const line of run) {
      const found = line.ink === undefined ? undefined : split(line, run, head);
      if (found !== undefined) {
        splits.set(line.id, found);
      }
    }
  }

  return splits;
}
