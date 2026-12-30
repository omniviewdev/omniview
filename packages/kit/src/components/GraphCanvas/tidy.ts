import { NODE_GAP, type Span } from './contours';
import type { GraphPoint, GraphRect, GraphSceneGroup } from './engine';
import type { FlowArrangement } from './flow';
import {
  FRAME_PAD,
  LABEL_ROW,
  RANK_GAP,
  packSiblings,
  reservedBox,
  sceneGroup,
} from './flowFrames';
import type { FlowOptions } from './layout';
import type { GraphModel } from './model';
import { flowAxes, type Axes, type Frame as SteadyFrame } from './steadyFrames';
import type { GraphGroup } from './types';

// Main coordinates run along the flow. Only the working spans mutate; their origins retain
// the drawing's cross-axis order even when a vacancy lets a later span slide back.
type Block = Span & { origin: number; fresh: boolean };
type Slot = Block & {
  readonly id: string | undefined;
  readonly row: Row;
  readonly band: Band;
  readonly frame: Frame;
  readonly order: number;
};
type Band = {
  rank: number;
  start: number;
  end: number;
  centre: number | undefined;
  radius: number;
};
type Row = { main: number; before: number; after: number; moved: boolean; slots: Slot[] };
type Tier = { tails: Map<string | undefined, Slot>; last?: Slot; vacancy?: Slot };

type Frame = Block & {
  group: GraphGroup | undefined;
  old: GraphRect | undefined;
  parent?: Frame;
  depth: number;
  tiers: Map<number, Tier>;
  // The physical row can outlive a change to the logical rank of just one member.
  // A wholly waiting tier uses its band as key until it gets a physical centre.
  rows: Map<number | Band, Row>;
  parts: Block[];
  changed: boolean;
  oldHigh: number;
  shift: number;
};

function frameOf(group?: GraphGroup, old?: GraphRect): Frame {
  return {
    group,
    old,
    fresh: old === undefined,
    depth: -1,
    tiers: new Map(),
    rows: new Map(),
    parts: [],
    changed: false,
    first: Infinity,
    last: -Infinity,
    oldHigh: -Infinity,
    origin: 0,
    offset: 0,
    width: 0,
    shift: 0,
  };
}

/** A wrapped row that disappears entirely leaves a main-axis vacancy too. Treat overlapping
 * old rows as one strip: independently packed frames can share all or part of a strip. */
function closeRows(rows: Row[]): void {
  rows.sort((a, b) => a.main - a.before - (b.main - b.before));
  let vacancy: { start: number; gap: number } | undefined;
  let cut = 0;
  let prior = -Infinity;
  let edge = -Infinity;
  for (let i = 0; i < rows.length;) {
    const first = rows[i]!;
    const start = first.main - first.before;
    let end = start;
    let low = Infinity;
    let high = -Infinity;
    let next = i;
    while (next < rows.length) {
      const row = rows[next]!;
      if (row.main - row.before > end) {
        break;
      }

      end = Math.max(end, row.main + row.before);
      if (row.after > 0) {
        low = Math.min(low, row.main - row.after);
        high = Math.max(high, row.main + row.after);
      }

      next += 1;
    }

    const gap: number = vacancy?.gap ?? Math.min(RANK_GAP, start - prior);
    if (low === Infinity) {
      vacancy ??= { start: start - cut, gap };
    } else {
      if (vacancy !== undefined) {
        cut = start - vacancy.start;
        vacancy = undefined;
      }

      // A waiting card may be deeper than the row it joins. Spend free space before
      // pushing a subsequent strip; do not tighten the gaps of an undisturbed drawing.
      const shift = Math.max(-cut, edge + gap - low);
      if (shift !== 0) {
        for (let j = i; j < next; j += 1) {
          const row = rows[j]!;
          row.main += shift;
          row.moved = true;
        }
      }

      edge = high + shift;
      prior = end;
    }

    i = next;
  }
}

const byOrigin = (a: Block, b: Block) => Number(a.fresh) - Number(b.fresh) || a.origin - b.origin;

/** Remove only the widths of retired slots, not the space reserved by a subtree or a rail.
 * Pending children share their last sibling's origin and follow it in stable input order. */
function closeSlots(frame: Frame, row: Row): void {
  const { slots, main } = row;
  frame.changed ||= row.moved;
  slots.sort(byOrigin);
  let cursor = slots[0]!.origin;
  let removed = 0;
  for (const slot of slots) {
    if (slot.id === undefined) {
      removed += slot.width + NODE_GAP;
      frame.changed = true;
      continue;
    }

    slot.offset = Math.max(cursor, slot.origin - removed);
    cursor = slot.offset + slot.width + NODE_GAP;
    slot.first += main;
    slot.last += main;
    slot.band.start = Math.min(slot.band.start, slot.first);
    slot.band.end = Math.max(slot.band.end, slot.last);
    frame.parts.push(slot);
  }
}

/** A child frame moves as one block. The interval index only pushes blocks whose main
 * extents intersect; disjoint ranks and the other shelves keep their own anchors. */
function settle(frame: Frame, axis: Axes): void {
  for (const row of frame.rows.values()) {
    closeSlots(frame, row);
  }

  const { parts, old, parent } = frame;
  if (frame.changed && parent !== undefined) {
    parent.changed = true;
  }

  if (parts.length === 0) {
    return;
  }

  parts.sort(byOrigin);
  let low = Infinity;
  for (const part of parts) {
    frame.first = Math.min(frame.first, part.first);
    frame.last = Math.max(frame.last, part.last);
    low = Math.min(low, part.offset);
  }

  // The packing index has a zero floor; a steady frame can grow past world zero.
  const base = Math.min(0, low);
  if (base !== 0) {
    for (const part of parts) {
      part.offset -= base;
    }
  }

  const high = packSiblings(parts, true) + base;
  if (base !== 0) {
    for (const part of parts) {
      part.offset += base;
    }
  }

  if (parent !== undefined) {
    frame.first -= FRAME_PAD + (axis.main === 'y' ? LABEL_ROW : 0);
    frame.last += FRAME_PAD;
    frame.origin = Math.min(frame.origin, low - FRAME_PAD - (axis.cross === 'y' ? LABEL_ROW : 0));
    frame.width = high + FRAME_PAD - frame.origin;
    if (old !== undefined) {
      // Keep any spare tail beyond the original occupants. It is not a hole.
      const closed = Math.max(0, frame.oldHigh - high);
      frame.width = Math.max(frame.width, old[axis.high] - closed - frame.origin);
      if (!frame.changed) {
        frame.first = Math.min(frame.first, old[axis.start]);
        frame.last = Math.max(frame.last, old[axis.end]);
      }
    }

    frame.offset = frame.origin;
    parent.parts.push(frame);
  }
}

/** Compact the steady drawing, never its forest. Ranks, parents, wraps and reading order
 * come from that drawing. A hole contributes space, never an identity or a connection. */
export function tidyFlow(
  model: GraphModel,
  options: FlowOptions,
  live: FlowArrangement,
  hierarchy: readonly SteadyFrame[],
): FlowArrangement {
  const holes = live.steady!.holes;
  if (holes.length === 0 && live.positions.size === model.nodes.length) {
    return live;
  }

  const down = options.direction === 'down';
  const axis = flowAxes(down);
  const inset = FRAME_PAD + (down ? 0 : LABEL_ROW);
  const root = frameOf();
  const frames = new Map<string, Frame>();
  const preorder = [root];
  for (const source of hierarchy) {
    const group = source.group!;
    const parent = group.parentId === undefined ? root : frames.get(group.parentId)!;
    const frame = frameOf(group, source.box);
    frame.depth = source.depth;
    frame.parent = parent;
    frame.origin = source.box?.[axis.low] ?? parent.origin + (parent === root ? 0 : inset);
    if (source.box !== undefined) {
      parent.oldHigh = Math.max(parent.oldHigh, source.box[axis.high]);
    }

    frames.set(group.id, frame);
    preorder.push(frame);
  }

  const bands = new Map<number, Band>();
  const rows: Row[] = [];
  const placed: Slot[] = [];
  function add(
    id: string | undefined,
    rank: number,
    group: string | undefined,
    box: GraphRect,
    at: GraphPoint | undefined,
    index: number,
  ): void {
    const frame = group === undefined ? root : (frames.get(group) ?? root);
    let tier = frame.tiers.get(rank);
    if (tier === undefined) {
      tier = { tails: new Map() };
      frame.tiers.set(rank, tier);
    }

    const parent = id === undefined ? undefined : live.flow.parent.get(id);
    const anchor =
      at === undefined ? (tier.tails.get(parent) ?? tier.last ?? tier.vacancy) : undefined;
    let band = bands.get(rank);
    if (band === undefined) {
      band = { rank, start: Infinity, end: -Infinity, centre: at?.[axis.main], radius: 0 };
      bands.set(rank, band);
    }

    const main = at?.[axis.main] ?? anchor?.row.main ?? band.centre;
    const key = main ?? band;
    let row = frame.rows.get(key);
    if (row === undefined) {
      row = { main: main ?? 0, before: 0, after: 0, moved: false, slots: [] };
      frame.rows.set(key, row);
      rows.push(row);
    }

    const width = box[axis.high] - box[axis.low];
    const radius = (box[axis.end] - box[axis.start]) / 2;
    const origin =
      at === undefined
        ? (anchor?.origin ?? frame.origin + (frame === root ? 0 : inset))
        : at[axis.cross] - width / 2;
    const slot = {
      id,
      frame,
      row,
      band,
      order: anchor?.order ?? index,
      fresh: at === undefined && anchor === undefined,
      origin,
      offset: origin,
      width,
      first: -radius,
      last: radius,
    };
    row.slots.push(slot);
    if (at !== undefined) {
      frame.oldHigh = Math.max(frame.oldHigh, origin + width);
      row.before = Math.max(row.before, radius);
      band.end = Math.max(band.end, row.main + radius);
    }

    if (id === undefined) {
      tier.vacancy ??= slot;
    } else {
      placed.push(slot);
      row.after = Math.max(row.after, radius);
      band.radius = Math.max(band.radius, radius);
      if (at !== undefined) {
        tier.tails.set(parent, slot);
        tier.last = slot;
      }
    }
  }

  for (const [index, id] of live.order.entries()) {
    const node = model.byId.get(id)!;
    add(
      id,
      live.flow.rank.get(id)!,
      node.groupId,
      reservedBox(node, options.docked?.get(id)?.length ?? 0),
      live.positions.get(id),
      index,
    );
  }

  for (const hole of holes) {
    add(undefined, hole.rank, hole.groupId, hole.box, hole, live.order.length);
  }

  for (const node of model.nodes) {
    if (!live.positions.has(node.id)) {
      add(
        node.id,
        live.flow.rank.get(node.id)!,
        node.groupId,
        reservedBox(node, options.docked?.get(node.id)?.length ?? 0),
        undefined,
        live.order.length,
      );
    }
  }

  // A wholly waiting rank has no physical centre yet. Never iterate through empty tiers.
  const ordered = [...bands.values()].sort((a, b) => a.rank - b.rank);
  let far = -RANK_GAP;
  for (const band of ordered) {
    band.centre ??= far + RANK_GAP + band.radius;
    far = Math.max(far, band.end, band.centre + band.radius);
    band.end = -Infinity;
  }

  for (const row of rows) {
    if (row.before === 0) {
      row.main = row.slots[0]!.band.centre!;
    }
  }

  closeRows(rows);
  for (let i = preorder.length - 1; i >= 0; i -= 1) {
    settle(preorder[i]!, axis);
  }

  const positions = new Map<string, GraphPoint>();
  const groups: GraphSceneGroup[] = [];
  for (const frame of preorder) {
    if (frame.group !== undefined && frame.parts.length > 0) {
      frame.shift = frame.parent!.shift + frame.offset - frame.origin;
      const low = frame.origin + frame.shift;
      const high = low + frame.width;
      const box = down
        ? { x0: low, y0: frame.first, x1: high, y1: frame.last }
        : { x0: frame.first, y0: low, x1: frame.last, y1: high };
      groups.push(sceneGroup(frame.group, frame.depth, box));
    }
  }

  placed.sort((a, b) => a.band.rank - b.band.rank || a.order - b.order);
  const order: string[] = [];
  for (const slot of placed) {
    const id = slot.id!;
    const old = live.positions.get(id);
    if (
      old !== undefined &&
      !slot.row.moved &&
      slot.frame.shift === 0 &&
      slot.offset === slot.origin
    ) {
      positions.set(id, old);
    } else {
      const cross = slot.frame.shift + slot.offset + slot.width / 2;
      const { main } = slot.row;
      positions.set(id, down ? { x: cross, y: main } : { x: main, y: cross });
    }

    order.push(id);
  }

  const occupied = ordered
    .filter(({ start }) => start !== Infinity)
    .map(({ rank, start, end }) => ({ rank, start, end }));
  return { ...live, positions, groups, order, flow: { ...live.flow, bands: occupied } };
}
