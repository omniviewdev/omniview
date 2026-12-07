import { CHAR_WIDTH, distanceToSegmentSquared, lineRadius, pillOffset, pillWidth } from './geometry';
import type { GraphLayout } from './layout';

// What is under a point of the drawing: a "+N" pill, a node, the word on a connection, a connection's line, or nothing. The part tests by geometry, from the same layout the drawing is made from, so the baseline and an engine
// answer alike, and the cost is a handful of candidates from a grid for the nodes (and a pass over the lines only where no node is under the point). The size of what counts as under the pointer is set in screen pixels, not in
// the graph's units, so that a node that is three pixels wide far out is still found, and a line is easy to hit.

export type GraphTarget = { readonly kind: 'node' | 'pill' | 'edge'; readonly id: string };

/** How far beyond a node's ring a press still counts, in screen pixels: a finger is not a pixel. */
export const NODE_SLOP = 4;
/** The smallest radius a node is hit at, in screen pixels: far out a node is a dot of a few pixels, and it is still easy to hit. */
export const MIN_HIT_RADIUS = 9;
/** How far from a connection's line a press still counts, in screen pixels. */
export const EDGE_SLOP = 6;
const CELL = 96;
/** Points on a curved connection that the distance to it is measured against. */
const CURVE_STEPS = 12;

type Entry = { readonly id: string; readonly x: number; readonly y: number; readonly radius: number; readonly pill: { readonly x: number; readonly y: number; readonly halfWidth: number } | undefined };

type LineEntry = {
  readonly id: string;
  readonly box: { readonly x0: number; readonly y0: number; readonly x1: number; readonly y1: number };
  /** The line as a run of points, `x0, y0, x1, y1, …`. */
  readonly points: readonly number[];
  readonly word: { readonly x: number; readonly y: number; readonly halfWidth: number } | undefined;
};

export type HitOptions = {
  /** Connections can be picked: a press on a line, or on its word when the words are drawn. Default no. */
  readonly edges?: boolean | undefined;
  /** The words on the connections are drawn: they can be picked too. */
  readonly words?: boolean | undefined;
};

export type HitIndex = {
  /** What is at `(x, y)` in the graph's units when the drawing is at scale `k`: a pill before a node (of two nodes the nearer), a node before the word on a connection, a word before a line, and of two lines the nearer. */
  at(x: number, y: number, k: number, options?: HitOptions): GraphTarget | undefined;
};

const cellOf = (value: number): number => Math.floor(value / CELL);

/** A connection's line as points: the two ends, or a run along the curve through its control point. */
function pointsOf(route: GraphLayout['edges'][number]['route']): number[] {
  if (route.cx === undefined || route.cy === undefined) {
    return [route.x1, route.y1, route.x2, route.y2];
  }

  const points: number[] = [];
  for (let step = 0; step <= CURVE_STEPS; step += 1) {
    const t = step / CURVE_STEPS;
    const u = 1 - t;
    points.push(u * u * route.x1 + 2 * u * t * route.cx + t * t * route.x2, u * u * route.y1 + 2 * u * t * route.cy + t * t * route.y2);
  }

  return points;
}

export function buildHitIndex(layout: GraphLayout): HitIndex {
  const entries: Entry[] = [];
  const grid = new Map<string, number[]>();
  let reach = 0;
  for (const node of layout.nodes) {
    const offset = pillOffset(node.centre);
    const pill = node.hidden > 0 ? { x: node.x + offset.x, y: node.y + offset.y, halfWidth: pillWidth(node.hidden) / 2 } : undefined;
    const index = entries.length;
    entries.push({ id: node.id, x: node.x, y: node.y, radius: lineRadius(node.centre), pill });
    reach = Math.max(reach, lineRadius(node.centre), pill === undefined ? 0 : Math.hypot(offset.x, offset.y) + pill.halfWidth);
    const key = `${String(cellOf(node.x))}:${String(cellOf(node.y))}`;
    const bucket = grid.get(key);
    if (bucket === undefined) {
      grid.set(key, [index]);
    } else {
      bucket.push(index);
    }
  }

  const lines: LineEntry[] = layout.edges.map((edge) => {
    const points = pointsOf(edge.route);
    const xs = points.filter((_, at) => at % 2 === 0);
    const ys = points.filter((_, at) => at % 2 === 1);
    return {
      id: edge.id,
      box: { x0: Math.min(...xs), y0: Math.min(...ys), x1: Math.max(...xs), y1: Math.max(...ys) },
      points,
      word: edge.label === undefined ? undefined : { x: edge.route.labelAt.x, y: edge.route.labelAt.y, halfWidth: (edge.label.length * CHAR_WIDTH) / 2 + 4 },
    };
  });

  function nodeAt(x: number, y: number, k: number): GraphTarget | undefined {
    const slop = NODE_SLOP / k;
    const span = Math.max(reach + slop, MIN_HIT_RADIUS / k);
    let pillHit: number | undefined;
    let nodeHit: number | undefined;
    let nodeDistance = Infinity;
    for (let cx = cellOf(x - span); cx <= cellOf(x + span); cx += 1) {
      for (let cy = cellOf(y - span); cy <= cellOf(y + span); cy += 1) {
        for (const index of grid.get(`${String(cx)}:${String(cy)}`) ?? []) {
          const entry = entries.at(index);
          if (entry === undefined) {
            continue;
          }

          const { pill } = entry;
          if (pill !== undefined && Math.abs(x - pill.x) <= pill.halfWidth + slop && Math.abs(y - pill.y) <= 8 + slop && (pillHit === undefined || index < pillHit)) {
            pillHit = index;
          }

          const distance = Math.hypot(x - entry.x, y - entry.y);
          if (distance <= Math.max(entry.radius + slop, MIN_HIT_RADIUS / k) && (distance < nodeDistance || (distance === nodeDistance && index < (nodeHit ?? Infinity)))) {
            nodeHit = index;
            nodeDistance = distance;
          }
        }
      }
    }

    const pillNode = pillHit === undefined ? undefined : entries.at(pillHit);
    if (pillNode !== undefined) {
      return { kind: 'pill', id: pillNode.id };
    }

    const hitNode = nodeHit === undefined ? undefined : entries.at(nodeHit);
    return hitNode === undefined ? undefined : { kind: 'node', id: hitNode.id };
  }

  function lineAt(x: number, y: number, k: number, words: boolean): GraphTarget | undefined {
    const reachOfLine = Math.max(EDGE_SLOP / k, 1);
    let nearest: string | undefined;
    let nearestDistance = reachOfLine * reachOfLine;
    for (const line of lines) {
      const { box, word } = line;
      if (words && word !== undefined && Math.abs(x - word.x) <= word.halfWidth && Math.abs(y - word.y) <= 9) {
        return { kind: 'edge', id: line.id };
      }

      if (x < box.x0 - reachOfLine || x > box.x1 + reachOfLine || y < box.y0 - reachOfLine || y > box.y1 + reachOfLine) {
        continue;
      }

      for (let at = 0; at + 3 < line.points.length; at += 2) {
        const distance = distanceToSegmentSquared(x, y, line.points[at] ?? 0, line.points[at + 1] ?? 0, line.points[at + 2] ?? 0, line.points[at + 3] ?? 0);
        if (distance <= nearestDistance) {
          nearestDistance = distance;
          nearest = line.id;
        }
      }
    }

    return nearest === undefined ? undefined : { kind: 'edge', id: nearest };
  }

  return {
    at(x, y, k, options) {
      return nodeAt(x, y, k) ?? (options?.edges === true ? lineAt(x, y, k, options.words === true) : undefined);
    },
  };
}
