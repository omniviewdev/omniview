import type { GraphEngineFrame, GraphSceneEdge } from './engine';
import { CHAR_WIDTH, distanceToSegmentSquared, lineRadius, pillOffset, pillWidth } from './geometry';
import type { GraphLayout } from './layout';

// What is under a point of the drawing: a "+N" pill, a node, the word on a connection, a connection's line, or nothing. The part tests by geometry, from the placed nodes and the scene's connections, so the baseline and an engine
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
  readonly edge: GraphSceneEdge;
  readonly box: { readonly x0: number; readonly y0: number; readonly x1: number; readonly y1: number };
  /** The line as a run of points, `x0, y0, x1, y1, …`. */
  readonly points: readonly number[];
  readonly wordHalfWidth: number;
};

/** Only supplied when the viewport draws words. Hover and selection never change their places. */
type WordState = Pick<GraphEngineFrame, 'selectedId' | 'selectedEdgeId' | 'hoveredEdgeId'>;

export function edgeWordVisible(edge: GraphSceneEdge, selected: boolean, picked: boolean, hovered: boolean): boolean {
  return edge.label !== undefined && (edge.labelled || selected || picked || hovered);
}

export type HitIndex = {
  /** What is at `(x, y)` in the graph's units when the drawing is at scale `k`: a pill before a node (of two nodes the nearer), a node before the word on a connection, a word before a line, and of two lines the nearer. */
  at(x: number, y: number, k: number, words?: WordState): GraphTarget | undefined;
};

const cellOf = (value: number): number => Math.floor(value / CELL);

/** A connection's line as points: the two ends, or a run along the curve through its control point. */
function pointsOf(route: GraphSceneEdge): number[] {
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

/** Only index pickable connections. The scene may have moved or hidden their words after layout. */
export function buildHitIndex(nodes: GraphLayout['nodes'], edges?: readonly GraphSceneEdge[]): HitIndex {
  const entries: Entry[] = [];
  const grid = new Map<string, number[]>();
  let reach = 0;
  for (const node of nodes) {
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

  if (edges === undefined) {
    return { at: nodeAt };
  }

  const lines: LineEntry[] = edges.map((edge) => {
    // A quadratic stays inside the box of its ends and control point.
    const { x1, y1, x2, y2, cx = x1, cy = y1 } = edge;
    return {
      edge,
      box: { x0: Math.min(x1, x2, cx), y0: Math.min(y1, y2, cy), x1: Math.max(x1, x2, cx), y1: Math.max(y1, y2, cy) },
      points: pointsOf(edge),
      wordHalfWidth: edge.label === undefined ? 0 : (edge.label.length * CHAR_WIDTH) / 2 + 4,
    };
  });

  function lineAt(x: number, y: number, k: number, words?: WordState): GraphTarget | undefined {
    const reachOfLine = Math.max(EDGE_SLOP / k, 1);
    let nearest: string | undefined;
    let nearestDistance = reachOfLine * reachOfLine;
    for (const line of lines) {
      const { box, edge, wordHalfWidth } = line;
      if (words !== undefined && Math.abs(x - edge.labelAt.x) <= wordHalfWidth && Math.abs(y - edge.labelAt.y) <= 9 &&
          edgeWordVisible(edge, edge.from === words.selectedId || edge.to === words.selectedId, edge.id === words.selectedEdgeId, edge.id === words.hoveredEdgeId)) {
        return { kind: 'edge', id: edge.id };
      }

      if (x < box.x0 - reachOfLine || x > box.x1 + reachOfLine || y < box.y0 - reachOfLine || y > box.y1 + reachOfLine) {
        continue;
      }

      for (let at = 0; at + 3 < line.points.length; at += 2) {
        const distance = distanceToSegmentSquared(x, y, line.points[at] ?? 0, line.points[at + 1] ?? 0, line.points[at + 2] ?? 0, line.points[at + 3] ?? 0);
        if (distance <= nearestDistance) {
          nearestDistance = distance;
          nearest = edge.id;
        }
      }
    }

    return nearest === undefined ? undefined : { kind: 'edge', id: nearest };
  }

  return {
    at(x, y, k, words) {
      return nodeAt(x, y, k) ?? lineAt(x, y, k, words);
    },
  };
}
