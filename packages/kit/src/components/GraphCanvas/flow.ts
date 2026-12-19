import { packSpans, type Span } from './contours';
import type { GraphLabelSide, GraphPoint, GraphSceneGroup } from './engine';
import { gapOffsets, layoutFrames, type FrameLayout } from './flowFrames';
import { rankFlow, type FlowRanks } from './flowRank';
import type { FlowOptions, PlacedNode } from './layout';
import type { GraphModel } from './model';

export type FlowMetadata = {
  readonly rank: ReadonlyMap<string, number>;
  readonly parent: ReadonlyMap<string, string>;
  readonly reversed: ReadonlySet<string>;
  readonly conflicts: readonly string[];
  /** Occupied tiers only, in rank order. A wrapped band includes all its rows. */
  readonly bands: ReadonlyArray<{ readonly rank: number; readonly start: number; readonly end: number }>;
  /** A reserved crossing of the intermediate bands, keyed by the original spine edge id. */
  readonly corridors: ReadonlyMap<string, readonly GraphPoint[]>;
};

export type FlowArrangement = {
  readonly positions: ReadonlyMap<string, GraphPoint>;
  readonly sides: ReadonlyMap<string, GraphLabelSide>;
  /** Rank order, retaining subtree order within each frame even when siblings wrap. */
  readonly order: readonly string[];
  /** The frames, outer before inner. */
  readonly groups: readonly GraphSceneGroup[];
  /** The labels of each node's groups, outermost first. */
  readonly paths: ReadonlyMap<string, readonly string[]>;
  readonly flow: FlowMetadata;
};

const CLEARANCE = 12;
const TRACK_GAP = 8;

type Track = Span & { readonly id: string; readonly near: boolean };

/** Reserve a straight crossing outside the nearer edge of the drawing, including its frames. Disjoint crossings can reuse the same track. The router owns the connections to the two ports. */
function reserveCorridors(ranks: FlowRanks, drawing: FrameLayout, down: boolean): ReadonlyMap<string, readonly GraphPoint[]> {
  const corridors = new Map<string, readonly GraphPoint[]>();
  if (!ranks.spineEdges.some((edge) => ranks.rank.get(edge.to)! - ranks.rank.get(edge.from)! > 1)) {
    return corridors;
  }

  // Packed islands can put a later rank before an earlier one. Prefix and suffix envelopes cover
  // every crossed band without walking the distance of each edge (or enumerating empty tiers).
  const limits = new Map<number, { entry: number; exit: number }>();
  let before = -Infinity;
  for (const band of drawing.bands) {
    limits.set(band.rank, { entry: Math.max(band.start - CLEARANCE, before + CLEARANCE), exit: band.end + CLEARANCE });
    before = Math.max(before, band.end);
  }

  let after = Infinity;
  for (let i = drawing.bands.length - 1; i >= 0; i -= 1) {
    const band = drawing.bands.at(i)!;
    const limit = limits.get(band.rank)!;
    limit.exit = Math.min(limit.exit, after - CLEARANCE);
    after = Math.min(after, band.start);
  }

  const near: Track[] = [];
  const far: Track[] = [];
  const tracks: Track[] = [];
  for (const edge of ranks.spineEdges) {
    const from = drawing.members.get(edge.from)!;
    const to = drawing.members.get(edge.to)!;
    if (to.rank - from.rank <= 1) {
      continue;
    }

    const start = limits.get(from.rank)!.exit;
    const end = limits.get(to.rank)!.entry;
    const track = { id: edge.id, first: start, last: end, width: 0, offset: 0, near: from.cross + to.cross < drawing.width };
    (track.near ? near : far).push(track);
    tracks.push(track);
  }

  packSpans(near, TRACK_GAP);
  packSpans(far, TRACK_GAP);
  for (const track of tracks) {
    const cross = track.near ? -CLEARANCE - track.offset : drawing.width + CLEARANCE + track.offset;
    corridors.set(track.id, down
      ? [{ x: cross, y: track.first }, { x: cross, y: track.last }]
      : [{ x: track.first, y: cross }, { x: track.last, y: cross }]);
  }

  return corridors;
}

/** Rank once across the whole graph. Only the mapping of main/cross coordinates to world coordinates depends on direction. */
export function arrangeFlow(model: GraphModel, options: FlowOptions): FlowArrangement {
  const ranks = rankFlow(model, options);
  const drawing = layoutFrames(model, ranks, options);
  const down = options.direction === 'down';
  const positions = new Map<string, GraphPoint>();
  const sides = new Map<string, GraphLabelSide>();
  for (const [id, member] of drawing.members) {
    positions.set(id, down ? { x: member.cross, y: member.main } : { x: member.main, y: member.cross });
    sides.set(id, down || member.node.form === 'dot' ? 'right' : 'below');
  }

  const { rank, parent, reversed, conflicts } = ranks;
  const flow = { rank, parent, reversed, conflicts, bands: drawing.bands, corridors: reserveCorridors(ranks, drawing, down) };
  return { positions, sides, order: drawing.order, groups: drawing.groups, paths: drawing.paths, flow };
}

/** Apply rail feedback to the placed drawing without another ranking, wrap or frame pack.
 * Move the near and far sides of a frame independently: a frame spanning a cut grows, while a
 * frame entirely beyond it moves with its members. Leave the previous routing input intact. */
export function widenFlow(arranged: FlowArrangement, nodes: readonly PlacedNode[], gaps: ReadonlyMap<number, number>, down: boolean) {
  const { flow } = arranged;
  const offset = gapOffsets(flow.bands, gaps);
  if (offset === undefined) {
    return undefined;
  }

  const changed = new Set<string>();
  const byId = new Map<string, PlacedNode>();
  const placed = nodes.map((node) => {
    const shift = offset(down ? node.y : node.x);
    let next = node;
    if (shift !== 0) {
      const { box } = node;
      next = down
        ? { ...node, y: node.y + shift, box: { ...box, y0: box.y0 + shift, y1: box.y1 + shift } }
        : { ...node, x: node.x + shift, box: { ...box, x0: box.x0 + shift, x1: box.x1 + shift } };
      changed.add(node.id);
    }

    byId.set(node.id, next);
    return next;
  });

  const groups = arranged.groups.map((group) => {
    const { box, labelAt } = group;
    const near = offset(down ? box.y0 : box.x0);
    const far = offset(down ? box.y1 : box.x1);
    if (far === 0) {
      return group;
    }

    return down
      ? { ...group, box: { ...box, y0: box.y0 + near, y1: box.y1 + far }, labelAt: { ...labelAt, y: labelAt.y + near } }
      : { ...group, box: { ...box, x0: box.x0 + near, x1: box.x1 + far }, labelAt: { ...labelAt, x: labelAt.x + near } };
  });

  const bands = flow.bands.map(({ rank, start, end }) => ({ rank, start: start + offset(start), end: end + offset(end) }));
  const corridors = new Map<string, readonly GraphPoint[]>();
  for (const [id, points] of flow.corridors) {
    corridors.set(id, points.map(({ x, y }) => down ? { x, y: y + offset(y) } : { x: x + offset(x), y }));
  }

  return { nodes: placed, byId, changed, groups, flow: { ...flow, bands, corridors } };
}
