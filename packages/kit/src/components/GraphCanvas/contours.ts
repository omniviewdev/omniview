import type { CanvasNode } from './types';

/** All dimensions here are on the cross axis. A subtree occupies only the ranks in its outline. */
export const NODE_GAP = 20;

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
  /** Extra cross-axis room after the body, kept on its row even when siblings wrap. */
  trailing: number;
  /** Row depth, including any taller sibling that could fill the reserved space. */
  length: number;
  readonly children: Branch[];
  /** Natural span of this parent's child run before wrapping. */
  childSpan?: number;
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
function stackRow(
  siblings: readonly Branch[],
  first: number,
  end: number,
  row: Outline,
  above: Outline | undefined,
): Outline {
  const middle = siblings[end - 1]!.cross / 2;
  for (let i = first; i < end; i += 1) {
    siblings[i]!.cross -= middle;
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
  const first = siblings[0]!;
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
    const next = siblings[i]!;
    const previous = siblings[i - 1]!;
    const shape = next.outline!;
    next.outline = undefined;
    let at = Math.max(previous.cross, separation(row, shape));
    // Descendants already wrapped within their own shares. Use their contours for separation,
    // but only this rank's width to break its row: a spare place below mustn't fold two parents
    // onto the same cross coordinate and interleave both families.
    if (
      limit !== Infinity &&
      next.rank === previous.rank &&
      at + next.width / 2 + next.trailing - (row.levels.get(next.rank)!.low + row.shift) > limit
    ) {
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

/** Input is a preorder of the local forest. The flat pass records each run's share of the
 * frame so a second, narrower pass can wrap children before packing their parents. */
export function packForest(
  members: readonly Branch[],
  roots: readonly Branch[],
  flatWidth: number,
  scale: number,
): number {
  if (members.length === 0) {
    return 0;
  }

  for (let i = members.length - 1; i >= 0; i -= 1) {
    const branch = members[i]!;
    const half = branch.width / 2;
    const high = half + branch.trailing;
    let shape: Outline;
    if (branch.children.length === 0) {
      shape = { levels: new Map(), low: -half, high, rows: 1, shift: 0 };
    } else {
      const limit = scale === 1 ? Infinity : Math.max(branch.width, branch.childSpan! * scale);
      shape = siblingsOf(branch.children, limit);
      if (scale === 1) {
        branch.childSpan = shape.high - shape.low;
      }
    }

    shape.levels.set(branch.rank, { low: -half - shape.shift, high: high - shape.shift });
    shape.low = Math.min(shape.low, -half);
    shape.high = Math.max(shape.high, high);
    branch.outline = shape;
  }

  const forest = siblingsOf(roots, scale === 1 ? Infinity : flatWidth * scale);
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
    const only = spans[0]!;
    only.offset = 0;
    return only.width;
  }

  const starts = [...spans].sort((a, b) => a.first - b.first);
  const ends = [...spans].sort((a, b) => a.last - b.last);
  const free: number[] = [];
  const tracks: number[] = [];
  let end = 0;
  for (const span of starts) {
    while (ends[end]!.last < span.first) {
      free.push(ends[end]!.offset);
      end += 1;
    }

    const track = free.pop() ?? tracks.length;
    span.offset = track;
    tracks[track] = Math.max(tracks[track] ?? 0, span.width);
  }

  let width = 0;
  for (const [i, size] of tracks.entries()) {
    tracks[i] = width + size / 2;
    width += size + gap;
  }

  for (const span of spans) {
    span.offset = tracks[span.offset]! - span.width / 2;
  }

  return width - gap;
}
