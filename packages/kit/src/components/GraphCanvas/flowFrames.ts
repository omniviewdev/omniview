import { NODE_GAP, packForest, type Branch, type Span } from './contours';
import type { GraphRect, GraphSceneGroup } from './engine';
import type { FlowRanks } from './flowRank';
import { ROLLUP, flowBox, flowDockBoxes, lengthOf, truncateMiddle } from './geometry';
import type { FlowOptions } from './layout';
import type { GraphModel } from './model';
import { orderedGroups } from './shape';
import type { CanvasNode, GraphGroup } from './types';

export const RANK_GAP = 72;
export const ROW_GAP = 20;
export const FRAME_GAP = 16;
export const FRAME_PAD = 14;
export const LABEL_ROW = 22;
const LABEL_BASELINE = 18;
const CHAR = 7;

/** A frame's members form a local forest. Subframes are rectangles through all the ranks between their first and last members. */
type Frame = Span & {
  readonly group: GraphGroup | undefined;
  parent?: Frame;
  top?: Frame;
  depth: number;
  children: Frame[];
  readonly members: Branch[];
  readonly roots: Branch[];
  tails?: Map<number, Branch>;
  shared: boolean;
  ownWidth: number;
  ownOffset: number;
  opening: number;
  closing: number;
};

type Member = Branch & { readonly frame: Frame };

type Band = { rank: number; start: number; end: number };

/** Everything beyond `at` moves `shift` further out along one axis. */
export type Cut = { readonly at: number; readonly shift: number };
export type Cuts = { readonly x: readonly Cut[]; readonly y: readonly Cut[] };

/** Open only undersized gaps between occupied ranks. Packed islands can have overlapping rank
 * envelopes (no common gap) or gaps out of physical order. */
export function gapCuts(
  bands: ReadonlyArray<Readonly<Band>>,
  required: ReadonlyMap<number, number>,
): Cut[] {
  const cuts: Cut[] = [];
  for (let i = 1; i < bands.length; i += 1) {
    const before = bands[i - 1]!;
    const width = bands[i]!.start - before.end;
    const need = required.get(before.rank);
    if (need !== undefined && width > 0 && width < need) {
      cuts.push({ at: before.end + width / 2, shift: need - width });
    }
  }

  return cuts;
}

/** How far a coordinate moves. It never moves less than one before it, so wrapping, shelf
 * assignments and the order along either axis do not change. */
export function cutOffset(cuts: readonly Cut[]): (at: number) => number {
  const sorted = [...cuts].sort((a, b) => a.at - b.at);
  const ats = sorted.map(({ at }) => at);
  let total = 0;
  const shifts = sorted.map(({ shift }) => (total += shift));
  return (at) => {
    let lo = 0;
    let hi = ats.length;
    while (lo < hi) {
      const mid = (lo + hi) >>> 1;
      if (ats[mid]! <= at) {
        lo = mid + 1;
      } else {
        hi = mid;
      }
    }

    return lo === 0 ? 0 : shifts[lo - 1]!;
  };
}

type LocalBand = Band & {
  before: number;
  after: number;
  /** The maximum depth of each occupied row, replaced with its centre once the band is measured. */
  readonly rows: Map<number, number>;
};

type Island = {
  readonly frames: readonly Frame[];
  readonly bands: ReadonlyMap<number, LocalBand>;
  readonly width: number;
  readonly length: number;
};

export type FrameLayout = {
  readonly members: ReadonlyMap<string, Branch>;
  readonly order: readonly string[];
  readonly groups: readonly GraphSceneGroup[];
  readonly paths: ReadonlyMap<string, readonly string[]>;
  readonly bands: readonly Band[];
  readonly width: number;
};

function makeFrame(group: GraphGroup | undefined): Frame {
  return {
    group,
    depth: -1,
    children: [],
    members: [],
    roots: [],
    first: Infinity,
    last: -Infinity,
    shared: false,
    opening: 0,
    closing: 0,
    width: 0,
    offset: 0,
    ownWidth: 0,
    ownOffset: 0,
  };
}

/** The dock row hangs past the body vertically (the count pill of a card with leaves stands inside it). Neighbours stand ROW_GAP apart, so give
 * each side half of that gap and pad the rest. This is how much taller than its body a card with `leaves` docked is
 * reserved. The body box itself stays what routing and drawing use. */
export function dockPad(box: GraphRect, leaves: number): number {
  const reach = leaves === 0 ? 0 : flowDockBoxes(box, leaves)[0]!.y1 - box.y1;
  return 2 * Math.max(0, reach - ROW_GAP / 2);
}

/** `box` taller by `pad`, half of it above and half below. */
export function padded(box: GraphRect, pad: number): GraphRect {
  return pad === 0 ? box : { x0: box.x0, y0: box.y0 - pad / 2, x1: box.x1, y1: box.y1 + pad / 2 };
}

/** What a card reserves in a drawing that is placed without a full layout, as the full layout reserves it in `populate`. */
export function reservedBox(node: CanvasNode, leaves: number): GraphRect {
  const box = flowBox(node);
  return padded(box, dockPad(box, leaves));
}

/** Cut only at frame boundaries, retaining the ranker's subtree order on both sides of each cut. */
function populate(
  root: Frame,
  frames: ReadonlyMap<string, Frame>,
  model: GraphModel,
  ranks: FlowRanks,
  down: boolean,
  docked: FlowOptions['docked'],
): Map<string, Member> {
  const members = new Map<string, Member>();
  const pending = [...ranks.roots].reverse();
  while (pending.length > 0) {
    const id = pending.pop()!;
    const node = model.byId.get(id)!;
    const frame = node.groupId === undefined ? root : (frames.get(node.groupId) ?? root);
    const rank = ranks.rank.get(id)!;
    // Use the same fractional footprint as the ports so a label change cannot add padding to the rank gap.
    const box = flowBox(node);
    const pad = dockPad(box, docked?.get(id)?.length ?? 0);
    const width = box.x1 - box.x0;
    const height = box.y1 - box.y0 + pad;
    const member: Member = {
      node,
      frame,
      rank,
      width: down ? width : height,
      length: down ? height : width,
      trailing: 0,
      children: [],
      cross: 0,
      row: 0,
      main: 0,
    };
    members.set(id, member);
    frame.members.push(member);
    frame.first = Math.min(frame.first, rank);
    frame.last = Math.max(frame.last, rank);
    const parentId = ranks.parent.get(id);
    const parent = parentId === undefined ? undefined : members.get(parentId);
    (parent?.frame === frame ? parent.children : frame.roots).push(member);

    const children = ranks.children.get(id);
    if (children !== undefined) {
      for (let i = children.length - 1; i >= 0; i -= 1) {
        pending.push(children[i]!);
      }
    }
  }

  return members;
}

/** Walk each parent's children backwards, so the first leaf in each frame and rank is its tail.
 * Enlarge only that leaf's outline, not its body or the span of actual child centres. Use the
 * global forest: a branch that continues across a frame cut is not a leaf. */
function reserveLeaves(members: ReadonlyMap<string, Member>, ranks: FlowRanks, count: 1 | 2): void {
  for (const [parent, children] of ranks.children) {
    for (let i = children.length - 1; i >= 0; i -= 1) {
      const id = children[i]!;
      if (ranks.children.has(id)) {
        continue;
      }

      const member = members.get(id)!;
      const { node, frame, rank } = member;
      if (node.form === 'stack' || node.form === 'summary') {
        continue;
      }

      const tails = (frame.tails ??= new Map<number, Branch>());
      let tail = tails.get(rank);
      if (tail === undefined || ranks.parent.get(tail.node.id) !== parent) {
        tail = member;
        tails.set(rank, tail);
      }

      tail.trailing = Math.max(tail.trailing, count * (member.width + NODE_GAP));
      tail.length = Math.max(tail.length, member.length);
    }
  }
}

/** Work inside out. Only neighbouring frames opening or closing on the same rank need cumulative padding. */
function measureSpan(frame: Frame, down: boolean): void {
  if (frame.children.length > 0) {
    frame.children = frame.children.filter((child) => child.first <= child.last);
    frame.shared = frame.children.some(
      (child) => child.first <= frame.last && frame.first <= child.last,
    );
    for (const child of frame.children) {
      frame.first = Math.min(frame.first, child.first);
      frame.last = Math.max(frame.last, child.last);
    }

    for (const child of frame.children) {
      if (child.first === frame.first) {
        frame.opening = Math.max(frame.opening, child.opening);
      }

      if (child.last === frame.last) {
        frame.closing = Math.max(frame.closing, child.closing);
      }
    }
  }

  if (frame.group !== undefined) {
    frame.opening += FRAME_PAD + (down ? LABEL_ROW : 0);
    frame.closing += FRAME_PAD;
  }
}

/** An explicit preference sets the default for the other top-level frames. A packed exception may still sit beside an aligned set. */
function packedByDefault(
  frames: readonly Frame[],
  members: ReadonlyMap<string, Member>,
  ranks: FlowRanks,
): boolean {
  if (frames.some((frame) => frame.group?.arrange === 'aligned')) {
    return false;
  }

  if (frames.some((frame) => frame.group?.arrange === 'packed')) {
    return true;
  }

  let crossing = 0;
  for (const edge of ranks.spineEdges) {
    if (members.get(edge.from)!.frame.top !== members.get(edge.to)!.frame.top) {
      crossing += 1;
    }
  }

  return ranks.spineEdges.length === 0 || crossing * 10 < ranks.spineEdges.length;
}

/** Place siblings in order, past every earlier frame sharing any rank. Anchored packing
 * preserves the supplied offsets unless an overlap forces a shift to the far side.
 * Two overlapping intervals always include the later start, so only start ranks need storage. */
export function packSiblings(frames: readonly Span[], anchored = false): number {
  if (frames.length === 0) {
    return 0;
  }

  if (frames.length === 1) {
    const only = frames[0]!;
    if (!anchored) {
      only.offset = 0;
    }

    return only.offset + only.width;
  }

  const starts = frames.map((frame) => frame.first).sort((a, b) => a - b);
  // A balanced tree keeps both the furthest edge anywhere in a range and the edge
  // covering the entire range. A partial query inherits only the latter.
  const peak = new Float64Array(4 * starts.length);
  const cover = new Float64Array(peak.length);
  function extent(frame: Span, edge?: number, index = 1, lo = 0, hi = starts.length - 1): number {
    const full = frame.first <= starts[lo]! && starts[hi]! <= frame.last;
    if (edge !== undefined) {
      peak[index] = Math.max(peak[index]!, edge);
      if (full) {
        cover[index] = edge;
      }
    }

    if (full) {
      return peak[index]!;
    }

    const mid = Math.floor((lo + hi) / 2);
    let limit = cover[index]!;
    if (frame.first <= starts[mid]!) {
      limit = Math.max(limit, extent(frame, edge, index * 2, lo, mid));
    }

    if (starts[mid + 1]! <= frame.last) {
      limit = Math.max(limit, extent(frame, edge, index * 2 + 1, mid + 1, hi));
    }

    return limit;
  }

  for (const frame of frames) {
    const firstFree = extent(frame);
    frame.offset = anchored ? Math.max(frame.offset, firstFree) : firstFree;
    extent(frame, frame.offset + frame.width + FRAME_GAP);
  }

  return peak[1]! - FRAME_GAP;
}

/** A band exists only for an occupied rank. A wrapped row can likewise be absent from a later band. */
function measure(frames: readonly Frame[], down: boolean, scale: number): Island {
  const bands = new Map<number, LocalBand>();
  for (let i = frames.length - 1; i >= 0; i -= 1) {
    const frame = frames[i]!;
    const own = packForest(frame.members, frame.roots, frame.ownWidth, scale);
    frame.ownWidth = own;
    const inner = packSiblings(frame.children);
    const padding = frame.group === undefined ? 0 : FRAME_PAD;
    const leading = padding + (padding > 0 && !down ? LABEL_ROW : 0);
    // A frame closes into one card at its own corner, between neighbours that stand only FRAME_GAP away: it is never narrower than that card across the ranks.
    const closed =
      frame.group === undefined
        ? 0
        : (down ? ROLLUP.x1 - ROLLUP.x0 : ROLLUP.y1 - ROLLUP.y0) - leading - padding;
    const width = Math.max(frame.shared ? inner + FRAME_GAP + own : Math.max(inner, own), closed);
    frame.width = leading + width + padding;
    frame.ownOffset = leading + (frame.shared ? inner + FRAME_GAP : (width - own) / 2);
    for (const child of frame.children) {
      child.offset += leading + (frame.shared ? 0 : (width - inner) / 2);
    }

    for (const member of frame.members) {
      let band = bands.get(member.rank);
      if (band === undefined) {
        band = { rank: member.rank, rows: new Map(), start: 0, end: 0, before: 0, after: 0 };
        bands.set(member.rank, band);
      }

      band.rows.set(member.row, Math.max(band.rows.get(member.row) ?? 0, member.length));
    }

    const first = bands.get(frame.first)!;
    const last = bands.get(frame.last)!;
    first.before = Math.max(first.before, frame.opening);
    last.after = Math.max(last.after, frame.closing);
  }

  let cursor = 0;
  for (const band of [...bands.values()].sort((a, b) => a.rank - b.rank)) {
    cursor += band.before;
    band.start = cursor;
    const rows =
      band.rows.size === 1 ? band.rows.keys() : [...band.rows.keys()].sort((a, b) => a - b);
    for (const row of rows) {
      const length = band.rows.get(row)!;
      band.rows.set(row, cursor + length / 2);
      cursor += length + ROW_GAP;
    }

    band.end = cursor - ROW_GAP;
    cursor = band.end + band.after + RANK_GAP;
  }

  return { frames, bands, width: frames[0]!.width, length: cursor - RANK_GAP };
}

/** Up to three cards of a rank stand abreast in any pane. Folded, they would stand in line with the next rank, and the lines of the first would have to go round the others. */
const ABREAST = 3;

function isNarrow(frames: readonly Frame[]): boolean {
  const counts = new Map<number, number>();
  for (const { members } of frames) {
    for (const { rank } of members) {
      const count = (counts.get(rank) ?? 0) + 1;
      if (count > ABREAST) {
        return false;
      }

      counts.set(rank, count);
    }
  }

  return true;
}

/** Give a wide run the same share of the width after wrapping as before. The target preserves area at the viewport's aspect. */
function measureIsland(frames: readonly Frame[], down: boolean, aspect: number): Island {
  const flat = measure(frames, down, 1);
  const target = aspect * flat.length;
  return flat.width > 3 * target && !isNarrow(frames)
    ? measure(frames, down, Math.sqrt(target / flat.width))
    : flat;
}

/** `truncateMiddle` keeps at least a one-character head, an ellipsis and a four-character tail. A narrower budget keeps only the head. */
function heading(label: string, room: number): string {
  if (room >= 6) {
    return truncateMiddle(label, room);
  }

  const characters = Array.from(label);
  return characters.length <= room ? label : `${characters.slice(0, room - 1).join('')}…`;
}

export function sceneGroup(group: GraphGroup, depth: number, box: GraphRect): GraphSceneGroup {
  const room = Math.max(4, Math.floor((box.x1 - box.x0 - 2 * FRAME_PAD) / CHAR));
  const { label, sublabel } = group;
  const whole =
    sublabel !== undefined && sublabel !== '' && lengthOf(label) + 2 + lengthOf(sublabel) <= room;
  return {
    id: group.id,
    depth,
    hue: group.hue,
    box,
    label: heading(label, room),
    sublabel: whole ? sublabel : undefined,
    labelAt: { x: box.x0 + FRAME_PAD, y: box.y0 + LABEL_BASELINE },
  };
}

/** Allocate a path only where it is part of the result and share it among the frame's direct members. */
function pathOf(frame: Frame): readonly string[] {
  const labels: string[] = [];
  for (let next: Frame | undefined = frame; next?.group !== undefined; next = next.parent) {
    labels.push(next.group.label);
  }

  return labels.reverse();
}

/** Shelf-pack whole islands. Their local rank axes are independent; expose the union of each rank's occupied bands in world coordinates. */
function place(
  islands: readonly Island[],
  members: ReadonlyMap<string, Member>,
  down: boolean,
  aspect: number,
): FrameLayout {
  const groups: GraphSceneGroup[] = [];
  const paths = new Map<string, readonly string[]>();
  const bands = new Map<number, Band>();
  const area = islands.reduce(
    (total, island) => total + (island.width + FRAME_GAP) * (island.length + FRAME_GAP),
    0,
  );
  const limit = Math.sqrt(area * aspect);
  let main = 0;
  let cross = 0;
  let length = 0;
  let width = 0;
  for (const island of islands) {
    if (cross > 0 && cross + island.width / 2 > limit) {
      main += length + FRAME_GAP;
      cross = 0;
      length = 0;
    }

    island.frames[0]!.offset = cross;
    for (const band of island.bands.values()) {
      const start = main + band.start;
      const end = main + band.end;
      const global = bands.get(band.rank);
      if (global === undefined) {
        bands.set(band.rank, { rank: band.rank, start, end });
      } else {
        global.start = Math.min(global.start, start);
        global.end = Math.max(global.end, end);
      }
    }

    for (const frame of island.frames) {
      for (const child of frame.children) {
        child.offset += frame.offset;
      }

      if (frame.group !== undefined) {
        const start = main + island.bands.get(frame.first)!.start - frame.opening;
        const end = main + island.bands.get(frame.last)!.end + frame.closing;
        const low = frame.offset;
        const high = low + frame.width;
        const box = down
          ? { x0: low, y0: start, x1: high, y1: end }
          : { x0: start, y0: low, x1: end, y1: high };
        groups.push(sceneGroup(frame.group, frame.depth, box));
      }

      const path =
        frame.group === undefined || frame.members.length === 0 ? undefined : pathOf(frame);
      frame.ownOffset += frame.offset;
      for (const member of frame.members) {
        member.cross += frame.ownOffset;
        member.main = main + island.bands.get(member.rank)!.rows.get(member.row)!;
        if (path !== undefined) {
          paths.set(member.node.id, path);
        }
      }
    }

    length = Math.max(length, island.length);
    width = Math.max(width, cross + island.width);
    cross += island.width + FRAME_GAP;
  }

  // The stable sort preserves preorder within a run, including children that continued on a new row.
  const order = [...members.keys()].sort((a, b) => {
    const left = members.get(a)!;
    const right = members.get(b)!;
    return (
      left.rank - right.rank ||
      left.frame.ownOffset - right.frame.ownOffset ||
      (left.frame === right.frame ? 0 : left.main - right.main)
    );
  });

  return {
    members,
    order,
    groups,
    paths,
    width,
    bands: [...bands.values()].sort((a, b) => a.rank - b.rank),
  };
}

/** Partition only at the top level, so `GraphGroup.arrange` is read on top-level groups only. Nested frames share their island's axis and keep the same outer-to-inner ancestry in either arrangement. */
export function layoutFrames(
  model: GraphModel,
  ranks: FlowRanks,
  options: FlowOptions,
): FrameLayout {
  const down = options.direction === 'down';
  const viewport =
    options.aspect !== undefined && Number.isFinite(options.aspect) && options.aspect > 0
      ? options.aspect
      : 1.6;
  const aspect = down ? viewport : 1 / viewport;
  const root = makeFrame(undefined);
  const frames = new Map<string, Frame>();
  for (const group of orderedGroups(options.groups)) {
    frames.set(group.id, makeFrame(group));
  }

  for (const frame of frames.values()) {
    const parent = frame.group!.parentId;
    frame.parent = parent === undefined ? root : frames.get(parent)!;
    frame.parent.children.push(frame);
  }

  const all: Frame[] = [];
  const pending = [root];
  while (pending.length > 0) {
    const frame = pending.pop()!;
    all.push(frame);
    for (let i = frame.children.length - 1; i >= 0; i -= 1) {
      const child = frame.children[i]!;
      child.top = frame.top ?? child;
      child.depth = frame.depth + 1;
      pending.push(child);
    }
  }

  const members = populate(root, frames, model, ranks, down, options.docked);
  const slots = options.spareSlots ?? 1;
  if (slots !== 0) {
    reserveLeaves(members, ranks, slots);
  }

  for (let i = all.length - 1; i > 0; i -= 1) {
    measureSpan(all[i]!, down);
  }

  root.children = root.children.filter((child) => child.first <= child.last);
  const packed = root.children.length > 0 && packedByDefault(root.children, members, ranks);
  root.children = [];
  const aligned = [root];
  const separate: Frame[][] = [];
  let current = aligned;
  for (const frame of all) {
    if (frame === root || frame.first > frame.last) {
      continue;
    }

    if (frame.depth === 0) {
      const preference = frame.group!.arrange;
      if (preference === 'packed' || (preference === undefined && packed)) {
        current = [];
        separate.push(current);
      } else {
        current = aligned;
        root.children.push(frame);
      }
    }

    current.push(frame);
  }

  measureSpan(root, down);
  const islands: Island[] = [];
  if (root.first <= root.last) {
    islands.push(measureIsland(aligned, down, aspect));
  }

  for (const island of separate) {
    islands.push(measureIsland(island, down, aspect));
  }

  return place(islands, members, down, aspect);
}
