import type { GraphEngineFrame, GraphPoint, GraphRect, GraphSceneEdge } from './engine';
import {
  CHAR_WIDTH,
  DOCKED_LIMIT,
  distanceToSegmentSquared,
  flowDockBoxes,
  flowPillBox,
  lineRadius,
  pillOffset,
  pillWidth,
} from './geometry';
import type { GraphLayout, PlacedNode } from './layout';
import { graphZoom, type GraphZoom } from './levels';
import { pathPolyline } from './path';
import { bundleLabel } from './scene';

// What is under a point of the drawing: a "+N" pill, a node, the word on a connection, a connection's line, or nothing. The part tests by geometry, from the placed nodes and the scene's connections, so the baseline and an engine
// answer alike, and the cost is a handful of candidates from a grid for the nodes (and a pass over the lines only where no node is under the point). The size of what counts as under the pointer is set in screen pixels, not in
// the graph's units, so that a node that is three pixels wide far out is still found, and a line is easy to hit.

export type GraphTarget = {
  readonly kind: 'node' | 'pill' | 'dock-more' | 'edge';
  readonly id: string;
};

/** How far beyond a node's ring a press still counts, in screen pixels: a finger is not a pixel. */
export const NODE_SLOP = 4;
/** The smallest radius a node is hit at, in screen pixels: far out a node is a dot of a few pixels, and it is still easy to hit. */
export const MIN_HIT_RADIUS = 9;
/** How far from a connection's line a press still counts, in screen pixels. */
export const EDGE_SLOP = 6;
const CELL = 96;

type Entry = {
  readonly node: PlacedNode;
  readonly box: GraphRect | undefined;
  readonly radius: number;
  readonly pill: GraphRect | undefined;
  readonly dock:
    | { readonly ids: readonly string[]; readonly boxes: readonly GraphRect[] }
    | undefined;
};

type LineEntry = {
  readonly edge: GraphSceneEdge;
  readonly box: GraphRect;
  readonly points: readonly GraphPoint[];
  readonly wordHalfWidth: number;
  readonly countHalfWidth: number;
};

/** Only supplied when the viewport draws words. Only rings reveal words for a selected endpoint. */
type WordState = Pick<GraphEngineFrame, 'selectedId' | 'selectedEdgeId' | 'hoveredEdgeId'>;

export function edgeWordVisible(
  edge: GraphSceneEdge,
  selected: boolean,
  picked: boolean,
  hovered: boolean,
): boolean {
  return edge.label !== undefined && (edge.labelled || selected || picked || hovered);
}

export type HitIndex = {
  /** What is at `(x, y)` in the graph's units when the drawing is at scale `k`: a pill before a node (of two nodes the nearer), a node before the word on a connection, a word before a line, and of two lines the nearer. */
  at(x: number, y: number, k: number, words?: WordState, zoom?: GraphZoom): GraphTarget | undefined;
  /** The nearest line, or the count on one, whatever is drawn over it: the pointer's strokes along lines that run close together overlap, and the top one is not always the one under the pointer. */
  edgeAt(x: number, y: number, k: number, zoom?: GraphZoom): string | undefined;
};

const cellOf = (value: number): number => Math.floor(value / CELL);

const halfWidth = (word: string | undefined): number =>
  word === undefined ? 0 : (word.length * CHAR_WIDTH) / 2 + 4;

function contains(box: GraphRect, x: number, y: number, slop = 0): boolean {
  return x >= box.x0 - slop && x <= box.x1 + slop && y >= box.y0 - slop && y <= box.y1 + slop;
}

function dotPill(node: PlacedNode): GraphRect {
  const offset = pillOffset(node.centre);
  const x = node.x + offset.x;
  const y = node.y + offset.y;
  const half = pillWidth(node.hidden) / 2;
  return { x0: x - half, y0: y - 8, x1: x + half, y1: y + 8 };
}

/**
 * Only index pickable connections. The scene may have moved or hidden their words after layout.
 * The grid is built at the first question, not with the drawing: a drawing the pointer never visits never pays for it, and a first drawing's commit does not.
 */
export function buildHitIndex(
  nodes: GraphLayout['nodes'],
  edges?: readonly GraphSceneEdge[],
  docked?: ReadonlyMap<string, readonly string[]>,
): HitIndex {
  let index: HitIndex | undefined;
  return {
    at(x, y, k, words, zoom) {
      index ??= indexNow(nodes, edges, docked);
      return index.at(x, y, k, words, zoom);
    },
    edgeAt(x, y, k, zoom) {
      index ??= indexNow(nodes, edges, docked);
      return index.edgeAt(x, y, k, zoom);
    },
  };
}

function indexNow(
  nodes: GraphLayout['nodes'],
  edges: readonly GraphSceneEdge[] | undefined,
  docked: ReadonlyMap<string, readonly string[]> | undefined,
): HitIndex {
  const entries: Entry[] = [];
  const grid = new Map<string, number[]>();
  let reach = 0;
  for (const node of nodes) {
    // A dot's footprint reserves space for text on both sides. Neither that space nor a ring label is a body.
    const box = node.form === undefined || node.form === 'dot' ? undefined : node.box;
    const radius = lineRadius(node.centre);
    const ids = node.form === 'card' ? docked?.get(node.id) : undefined;
    const dock =
      ids === undefined ? undefined : { ids, boxes: flowDockBoxes(node.box, ids.length) };
    const pill =
      node.hidden === 0
        ? undefined
        : box === undefined
          ? dotPill(node)
          : flowPillBox(box, node.hidden, dock !== undefined);
    const index = entries.length;
    entries.push({ node, box, radius, pill, dock });
    reach =
      box === undefined
        ? Math.max(reach, radius)
        : Math.max(reach, box.x1 - node.x, box.y1 - node.y);
    if (pill !== undefined) {
      reach = Math.max(
        reach,
        node.x - pill.x0,
        pill.x1 - node.x,
        node.y - pill.y0,
        pill.y1 - node.y,
      );
    }

    const key = `${String(cellOf(node.x))}:${String(cellOf(node.y))}`;
    const bucket = grid.get(key);
    if (bucket === undefined) {
      grid.set(key, [index]);
    } else {
      bucket.push(index);
    }
  }

  function nodeAt(x: number, y: number, k: number, zoom: GraphZoom): GraphTarget | undefined {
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

          const { node, box, pill, dock } = entry;
          if (dock !== undefined && zoom === 'full') {
            for (let i = 0; i < dock.boxes.length; i += 1) {
              if (contains(dock.boxes.at(i)!, x, y)) {
                return i === DOCKED_LIMIT
                  ? { kind: 'dock-more', id: node.id }
                  : { kind: 'node', id: dock.ids.at(i)! };
              }
            }
          }

          if (
            pill !== undefined &&
            (node.form === undefined || zoom === 'full') &&
            contains(pill, x, y, box === undefined ? slop : 0) &&
            (pillHit === undefined || index < pillHit)
          ) {
            pillHit = index;
          }

          const dx = x - node.x;
          const dy = y - node.y;
          const distance = dx * dx + dy * dy;
          const hit =
            box === undefined
              ? distance <= Math.max(entry.radius + slop, MIN_HIT_RADIUS / k) ** 2
              : contains(box, x, y);
          if (
            hit &&
            (distance < nodeDistance ||
              (distance === nodeDistance && index < (nodeHit ?? Infinity)))
          ) {
            nodeHit = index;
            nodeDistance = distance;
          }
        }
      }
    }

    const pillNode = pillHit === undefined ? undefined : entries.at(pillHit);
    if (pillNode !== undefined) {
      return { kind: 'pill', id: pillNode.node.id };
    }

    const hitNode = nodeHit === undefined ? undefined : entries.at(nodeHit);
    return hitNode === undefined ? undefined : { kind: 'node', id: hitNode.node.id };
  }

  const lines = edges?.map((edge): LineEntry => {
    const points = pathPolyline(edge.path);
    let x0 = Infinity;
    let y0 = Infinity;
    let x1 = -Infinity;
    let y1 = -Infinity;
    for (const point of points) {
      x0 = Math.min(x0, point.x);
      y0 = Math.min(y0, point.y);
      x1 = Math.max(x1, point.x);
      y1 = Math.max(y1, point.y);
    }

    return {
      edge,
      box: { x0, y0, x1, y1 },
      points,
      wordHalfWidth: halfWidth(edge.label),
      countHalfWidth: halfWidth(bundleLabel(edge.path)),
    };
  });

  function lineAt(
    x: number,
    y: number,
    k: number,
    zoom: GraphZoom,
    words?: WordState,
  ): GraphTarget | undefined {
    if (lines === undefined) {
      return undefined;
    }

    const reachOfLine = Math.max(EDGE_SLOP / k, 1);
    let nearest: string | undefined;
    let nearestDistance = reachOfLine * reachOfLine;
    for (const line of lines) {
      const { box, edge, points } = line;
      if (zoom === 'overview' && edge.spine === false) {
        continue;
      }

      if ((zoom === 'full' || edge.spine === undefined) && Math.abs(y - edge.labelAt.y) <= 9) {
        const showWord =
          words !== undefined &&
          edgeWordVisible(
            edge,
            edge.from === words.selectedId || edge.to === words.selectedId,
            edge.id === words.selectedEdgeId,
            edge.id === words.hoveredEdgeId,
          );
        const width = showWord ? line.wordHalfWidth : line.countHalfWidth;
        if (width > 0 && Math.abs(x - edge.labelAt.x) <= width) {
          return { kind: 'edge', id: edge.id };
        }
      }

      if (
        x < box.x0 - reachOfLine ||
        x > box.x1 + reachOfLine ||
        y < box.y0 - reachOfLine ||
        y > box.y1 + reachOfLine
      ) {
        continue;
      }

      for (let at = 1; at < points.length; at += 1) {
        const from = points.at(at - 1)!;
        const to = points.at(at)!;
        const distance = distanceToSegmentSquared(x, y, from.x, from.y, to.x, to.y);
        if (distance <= nearestDistance) {
          nearestDistance = distance;
          nearest = edge.id;
        }
      }
    }

    return nearest === undefined ? undefined : { kind: 'edge', id: nearest };
  }

  return {
    at(x, y, k, words, zoom = graphZoom(k)) {
      return nodeAt(x, y, k, zoom) ?? lineAt(x, y, k, zoom, words);
    },
    edgeAt: (x, y, k, zoom = graphZoom(k)) => lineAt(x, y, k, zoom)?.id,
  };
}
