import type { CanvasNode } from './types';

/** All dimensions here are on the cross axis. A subtree occupies only the ranks in its outline. */
const NODE_GAP = 20;

type Extent = { low: number; high: number };
type Outline = Extent & {
  readonly levels: Map<number, Extent>;
  /** Translate all levels at once. Only the overall extents are in the translated coordinates. */
  shift: number;
  rows: number;
};

/** Working coordinates, relative to the parent until the last, outside-in walk. */
export type Branch = {
  readonly node: CanvasNode;
  readonly rank: number;
  readonly width: number;
  readonly length: number;
  readonly children: Branch[];
  outline?: Outline | undefined;
  cross: number;
  row: number;
  main: number;
};

function move(shape: Outline, by: number): void {
  shape.shift += by;
  shape.low += by;
  shape.high += by;
}

/** The limiting pair need not be the two roots: their children may fan out at any later rank. */
function separation(left: Outline, right: Outline): number {
  let space = -Infinity;
  if (left.levels.size <= right.levels.size) {
    for (const [rank, a] of left.levels) {
      const b = right.levels.get(rank);
      if (b !== undefined) {
        space = Math.max(space, a.high - b.low);
      }
    }
  } else {
    for (const [rank, b] of right.levels) {
      const a = left.levels.get(rank);
      if (a !== undefined) {
        space = Math.max(space, a.high - b.low);
      }
    }
  }

  return space + NODE_GAP + left.shift - right.shift;
}

/** Merge small into large. A chain just extends one map; a fork inspects only the smaller outline. */
function unite(a: Outline, b: Outline): Outline {
  const large = a.levels.size >= b.levels.size ? a : b;
  const small = large === a ? b : a;
  const shift = small.shift - large.shift;
  for (const [rank, extent] of small.levels) {
    const existing = large.levels.get(rank);
    if (existing === undefined) {
      extent.low += shift;
      extent.high += shift;
      large.levels.set(rank, extent);
    } else {
      existing.low = Math.min(existing.low, extent.low + shift);
      existing.high = Math.max(existing.high, extent.high + shift);
    }
  }

  large.low = Math.min(large.low, small.low);
  large.high = Math.max(large.high, small.high);
  large.rows = Math.max(large.rows, small.rows);
  return large;
}

/** Centre the parent on the outer child centres, not on the extents of their descendants. Stacked rows share that centre. */
function stackRow(siblings: readonly Branch[], first: number, end: number, row: Outline, above: Outline | undefined): Outline {
  const middle = siblings.at(end - 1)!.cross / 2;
  for (let i = first; i < end; i += 1) {
    siblings.at(i)!.cross -= middle;
  }

  move(row, -middle);
  if (above === undefined) {
    return row;
  }

  const rows = above.rows + row.rows;
  const joined = unite(above, row);
  joined.rows = rows;
  return joined;
}

/** A wrap is between siblings, never through a branch. Descendants inherit the row offset, so two overlapping rows of subtrees stay separate in every rank. */
function siblingsOf(siblings: readonly Branch[], limit: number): Outline {
  const first = siblings.at(0)!;
  first.cross = 0;
  first.row = 0;
  let row = first.outline!;
  first.outline = undefined;
  if (siblings.length === 1) {
    return row;
  }

  let start = 0;
  let above: Outline | undefined;
  for (let i = 1; i < siblings.length; i += 1) {
    const next = siblings.at(i)!;
    const previous = siblings.at(i - 1)!;
    const shape = next.outline!;
    next.outline = undefined;
    let at = Math.max(previous.cross, separation(row, shape));
    if (next.rank === previous.rank && Math.max(row.high, at + shape.high) - Math.min(row.low, at + shape.low) > limit) {
      above = stackRow(siblings, start, i, row, above);
      start = i;
      at = 0;
      row = shape;
    } else {
      move(shape, at);
      row = unite(row, shape);
    }

    next.cross = at;
    next.row = above?.rows ?? 0;
  }

  return stackRow(siblings, start, siblings.length, row, above);
}

/** Input is a preorder of the local forest. Use it in both directions, without a recursive walk or a scan over missing tiers. */
export function packForest(members: readonly Branch[], roots: readonly Branch[], limit: number): number {
  if (members.length === 0) {
    return 0;
  }

  for (let i = members.length - 1; i >= 0; i -= 1) {
    const branch = members.at(i)!;
    const half = branch.width / 2;
    const shape: Outline = branch.children.length === 0
      ? { levels: new Map(), low: -half, high: half, rows: 1, shift: 0 }
      : siblingsOf(branch.children, limit);
    shape.levels.set(branch.rank, { low: -half - shape.shift, high: half - shape.shift });
    shape.low = Math.min(shape.low, -half);
    shape.high = Math.max(shape.high, half);
    branch.outline = shape;
  }

  const forest = siblingsOf(roots, limit);
  for (const root of roots) {
    root.cross -= forest.low;
  }

  for (const member of members) {
    for (const child of member.children) {
      child.cross += member.cross;
      child.row += member.row;
    }
  }

  return forest.high - forest.low;
}

/** A frame occupies its whole inclusive rank interval; a corridor occupies its whole main-axis interval. */
export type Span = { first: number; last: number; width: number; offset: number };

/** Colour overlapping intervals into separate tracks. Sweep their two sorted endpoint lists once. */
export function packSpans(spans: readonly Span[], gap: number): number {
  if (spans.length === 0) {
    return 0;
  }

  if (spans.length === 1) {
    const only = spans.at(0)!;
    only.offset = 0;
    return only.width;
  }

  const starts = [...spans].sort((a, b) => a.first - b.first);
  const ends = [...spans].sort((a, b) => a.last - b.last);
  const free: number[] = [];
  const tracks: number[] = [];
  let end = 0;
  for (const span of starts) {
    while (ends.at(end)!.last < span.first) {
      free.push(ends.at(end)!.offset);
      end += 1;
    }

    const track = free.pop() ?? tracks.length;
    span.offset = track;
    tracks[track] = Math.max(tracks.at(track) ?? 0, span.width);
  }

  let width = 0;
  for (const [i, size] of tracks.entries()) {
    tracks[i] = width + size / 2;
    width += size + gap;
  }

  for (const span of spans) {
    span.offset = tracks.at(span.offset)! - span.width / 2;
  }

  return width - gap;
}
