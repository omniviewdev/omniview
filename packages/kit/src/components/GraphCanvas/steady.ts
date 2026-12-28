import type { GraphLabelSide, GraphPoint, GraphRect, GraphSceneGroup } from './engine';
import { reserveCorridors, type FlowArrangement } from './flow';
import { rankFlow } from './flowRank';
import { dockPad, padded, reservedBox, ROW_GAP } from './flowFrames';
import {
  bodyBox,
  flowBox,
  flowDockBoxes,
  flowLabel,
  flowPillBox,
  labelRect,
  nodeSublabel,
  overlaps,
  unite,
} from './geometry';
import type { FlowOptions, GraphLayout, PlacedNode } from './layout';
import { compare, type GraphModel } from './model';
import {
  drawFrames,
  enclose,
  flowAxes,
  framePath,
  obstruction,
  steadyFrames,
  type Frame,
} from './steadyFrames';
import { footprint, steadySlots, type Slot } from './steadySlots';
import { tidyFlow } from './tidy';
import type { CanvasEdge, CanvasNode } from './types';

export type SteadyHole = Slot & {
  readonly parent: string | undefined;
  readonly rank: number;
  readonly groupId: string | undefined;
};

type Folded = { readonly group: string; readonly hole: SteadyHole };

export type SteadyState = {
  readonly holes: readonly SteadyHole[];
  readonly waiting: ReadonlyMap<string, readonly string[]>;
  readonly score: number;
  /** Previous and current footprints needed by the partial router, including departures. */
  readonly changed: ReadonlySet<string>;
  /** Hidden members can reclaim their places on open. They are not holes in the live drawing. */
  readonly folded?: readonly Folded[];
};

// One maximum-size drawing of history, independent of the length of the watch.
const MEMORY_LIMIT = 4096;

type Addition = {
  readonly node: CanvasNode;
  readonly frame: Frame;
  readonly rank: number;
  readonly home: SteadyHole | undefined;
  readonly closing: GraphRect | undefined;
};

/** A survivor that has to be checked before it keeps its place. */
type Doubt = {
  readonly old: PlacedNode;
  readonly node: CanvasNode;
  readonly frame: Frame;
  readonly size: GraphRect;
  readonly leaves: number;
  readonly pad: number;
};

/** What a card draws, as one rectangle. A dot: its ring and its label to the right of it. Any other card: its body, the row of the cards docked on it
 * below, and its count pill, inside the upper left corner when there is a row and across the lower right corner when there is not. `reservedBox` holds
 * only part of what a docked card draws past its body, because neighbours share the room between them, so two cards can be reserved apart and still draw over each other. */
function drawnBox(node: CanvasNode, at: GraphPoint, leaves: number): GraphRect {
  const count = node.hiddenConnections ?? 0;
  const hidden = Number.isFinite(count) ? Math.floor(count) : 0;
  if (node.form === 'dot') {
    return unite(
      bodyBox(at.x, at.y, false, hidden),
      labelRect(
        at.x,
        at.y,
        false,
        'right',
        flowLabel(node.label, 'dot'),
        nodeSublabel(node.sublabel, 'dot'),
        hidden,
      ),
    );
  }

  const body = footprint(at, flowBox(node));
  const row = leaves === 0 ? body : unite(body, flowDockBoxes(body, leaves)[0]!);
  return hidden === 0 ? row : unite(row, flowPillBox(body, hidden, leaves > 0));
}

/** What a card draws reaches at most this far past what it reserves: `dockPad` keeps half of ROW_GAP of its row and pill outside its reservation. */
const DRAWN_REACH = ROW_GAP / 2;

/** The old drawing is in preorder. Projecting a summary can remove every trace of
 * several inner frames from the new model, including their parent links. */
function hiddenFrames(
  previous: readonly GraphSceneGroup[],
  closed: ReadonlySet<string>,
): ReadonlyMap<string, string> {
  const hidden = new Map<string, string>();
  if (closed.size > 0) {
    const ancestors: Array<string | undefined> = [];
    for (const { id, depth } of previous) {
      const owner =
        (depth === 0 ? undefined : ancestors[depth - 1]) ?? (closed.has(id) ? id : undefined);
      ancestors[depth] = owner;
      if (owner !== undefined) {
        hidden.set(id, owner);
      }
    }
  }

  return hidden;
}

/** Re-evaluate the spine, never the packing. Every survivor keeps its rank and exact
 * centre; a waiting node has no place to keep if its constraints have changed. */
export function steadyFlow(
  model: GraphModel,
  options: FlowOptions,
  previous: GraphLayout,
  tidy: boolean,
): FlowArrangement {
  const down = options.direction === 'down';
  const axis = flowAxes(down);
  const forest = previous.flow!;
  const { root, frames, prior, ordered } = steadyFrames(options, previous);
  const { slots, record, remember, place, order, extents, touch } = steadySlots(
    axis,
    options.docked,
  );
  const sides = new Map<string, GraphLabelSide>();
  const paths = new Map<string, readonly string[]>();
  const changed = new Set<string>();
  const closed = new Set(options.groupForSummary?.values());
  const hidden = hiddenFrames(previous.groups ?? [], closed);
  const folded: Folded[] = [];
  const homes = new Map<string, SteadyHole>();
  const pending: Addition[] = [];
  const doubtful: Doubt[] = [];
  const frameOf = (id: string | undefined) => (id === undefined ? root : (frames.get(id) ?? root));

  // A caller can keep the closed group in its group table. Only a protected member
  // that is still drawn there needs a frame of its own alongside the summary.
  if (hidden.size > 0 && frames.size > 0) {
    const occupied = new Set<Frame>();
    for (const node of model.nodes) {
      let frame = frameOf(node.groupId);
      while (frame.parent !== undefined && !occupied.has(frame)) {
        occupied.add(frame);
        frame = frame.parent;
      }
    }

    for (const frame of ordered) {
      if (hidden.has(frame.group!.id) && !occupied.has(frame)) {
        frame.box = undefined;
      }
    }
  }

  // Does another card draw over what `drawn` is of the card `id`? The reservations of the others tell where to look: those that stand nowhere near
  // cannot be drawn over. Two dots may be reserved over each other, since a dot reserves room for its label on either side and draws it on one.
  function blocked(frame: Frame, id: string, drawn: GraphRect): boolean {
    if (obstruction(frame, axis, drawn, DRAWN_REACH) === undefined) {
      return false;
    }

    for (const child of frame.children) {
      if (child.box !== undefined && overlaps(drawn, child.box)) {
        return true;
      }
    }

    for (const [other, slot] of slots) {
      if (
        other !== id &&
        overlaps(slot.box, drawn, DRAWN_REACH) &&
        overlaps(
          drawnBox(model.byId.get(other)!, slot, options.docked?.get(other)?.length ?? 0),
          drawn,
        )
      ) {
        return true;
      }
    }

    return false;
  }

  function retain(hole: SteadyHole): void {
    const group = hole.groupId === undefined ? undefined : hidden.get(hole.groupId);
    if (group !== undefined && !model.byId.has(hole.id)) {
      folded.push({ group, hole });
    } else {
      homes.set(hole.id, hole);
    }
  }

  for (const entry of previous.steady?.folded ?? []) {
    if (model.byId.has(entry.hole.id)) {
      homes.set(entry.hole.id, entry.hole);
    } else if (closed.has(entry.group)) {
      folded.push(entry);
    }
  }

  for (const hole of previous.steady?.holes ?? []) {
    retain(hole);
  }

  // Share the old maps in the common case. A returning identity reclaims its logical
  // band as well as its point, so its incoming children extend the correct depth.
  let held: Map<string, number> | undefined;
  let preferred: Map<string, string> | undefined;
  if (forest.rank.size !== previous.nodes.length) {
    held = new Map();
    for (const { id } of previous.nodes) {
      held.set(id, forest.rank.get(id)!);
    }
  }

  for (const hole of homes.values()) {
    const node = model.byId.get(hole.id);
    if (node !== undefined && frameOf(node.groupId).group?.id === hole.groupId) {
      (held ??= new Map(forest.rank)).set(hole.id, hole.rank);
      if (hole.parent !== undefined) {
        (preferred ??= new Map(forest.parent)).set(hole.id, hole.parent);
      }
    }
  }

  const ranks = rankFlow(model, options, {
    rank: held ?? forest.rank,
    parent: preferred ?? forest.parent,
  });
  const { rank, parent, reversed, conflicts } = ranks;
  for (const old of previous.nodes) {
    const { id, x, y, box } = old;
    const node = model.byId.get(id);
    if (node === undefined) {
      changed.add(id);
      if (old.summaryOf === undefined) {
        const groupId = previous.groupPaths?.has(id) ? old.groupId : undefined;
        retain({
          id,
          x,
          y,
          box,
          groupId,
          rank: forest.rank.get(id)!,
          parent: forest.parent.get(id),
        });
      }

      continue;
    }

    const frame = frameOf(node.groupId);
    const size = flowBox(node);
    // A docked card keeps the room for its row that a full layout gave it, in the bands and frames as well as among its neighbours.
    const leaves = options.docked?.get(id)?.length ?? 0;
    const pad = dockPad(size, leaves);
    const reshaped =
      x + size.x0 !== box.x0 ||
      x + size.x1 !== box.x1 ||
      y + size.y0 !== box.y0 ||
      y + size.y1 !== box.y1;
    if (reshaped) {
      changed.add(id);
    }

    // A card that grew, that gained room for docks, or that is in another frame now keeps its place only if what it needs there is free and its
    // frame can hold it. That is known once the others are recorded. The others keep theirs: a card that only shrank is inside its old place.
    if (
      frame.group?.id !== old.groupId ||
      pad > 0 ||
      (reshaped &&
        (x + size.x0 < box.x0 ||
          x + size.x1 > box.x1 ||
          y + size.y0 < box.y0 ||
          y + size.y1 > box.y1))
    ) {
      touch(frame, rank.get(id)!);
      doubtful.push({ old, node, frame, size, leaves, pad });
      continue;
    }

    record(
      frame,
      rank.get(id)!,
      parent.get(id),
      reshaped ? { id, x, y, box: footprint(old, size) } : old,
    );
  }

  // One that does not fit is not recorded. It is placed again like an arrival, which finds it another place or leaves it waiting, and
  // is never drawn over a neighbour or attributed to a frame that does not contain it. What is checked is what it draws (`drawnBox`) and,
  // but for a dot, its reservation: two reservations may overlap where one of them is room for a label that is drawn on the other side.
  for (const { old, node, frame, size, leaves, pad } of doubtful) {
    const { id, x, y } = old;
    const room = footprint(old, padded(size, pad));
    const drawn = drawnBox(node, old, leaves);
    if (
      (node.form === 'dot' || obstruction(frame, axis, room, 0) === undefined) &&
      !blocked(frame, id, drawn) &&
      enclose(frame, axis, node.form === 'dot' ? drawn : room)
    ) {
      record(frame, rank.get(id)!, parent.get(id), { id, x, y, box: room }, true);
    } else {
      changed.add(id);
      homes.set(id, {
        id,
        x,
        y,
        box: old.box,
        groupId: old.groupId,
        rank: rank.get(id)!,
        parent: parent.get(id),
      });
    }
  }

  for (const hole of homes.values()) {
    const frame = frameOf(hole.groupId);
    if (!model.byId.has(hole.id) && frame.group?.id === hole.groupId) {
      remember(frame, hole);
    }
  }

  for (const node of model.nodes) {
    const { id } = node;
    const frame = frameOf(node.groupId);
    if (frame !== root) {
      paths.set(id, framePath(frame));
    }

    sides.set(id, down || node.form === 'dot' ? 'right' : 'below');
    if (!slots.has(id)) {
      const group = options.groupForSummary?.get(id);
      const closing =
        group === undefined || frames.get(group)?.box !== undefined ? undefined : prior.get(group);
      pending.push({ node, frame, rank: rank.get(id)!, home: homes.get(id), closing });
    }
  }

  // Reserve returning identities before a replacement with a smaller id can take their slot.
  pending.sort(
    (a, b) =>
      Number(b.closing !== undefined) - Number(a.closing !== undefined) ||
      Number(b.home !== undefined) - Number(a.home !== undefined) ||
      a.rank - b.rank ||
      compare(a.node.id, b.node.id),
  );
  const waiting = new Map<string, string[]>();
  for (const addition of pending) {
    const { node, frame, home, closing } = addition;
    const owner = parent.get(node.id);
    const slot = place(frame, node, addition.rank, owner, home, closing);
    if (slot === undefined) {
      const key = owner ?? '';
      const list = waiting.get(key);
      if (list === undefined) {
        waiting.set(key, [node.id]);
      } else {
        list.push(node.id);
      }
    } else {
      changed.add(node.id);
      record(frame, addition.rank, owner, slot, previous.byId.has(node.id));
    }
  }

  // A wider arrival can consume more than one old footprint, including an unrelated hole.
  const holes: SteadyHole[] = [];
  for (const hole of homes.values()) {
    if (
      !model.byId.has(hole.id) &&
      obstruction(frameOf(hole.groupId), axis, hole.box, 0) === undefined
    ) {
      holes.push(hole);
    }
  }

  if (holes.length > MEMORY_LIMIT) {
    holes.splice(0, holes.length - MEMORY_LIMIT);
  }

  if (holes.length + folded.length > MEMORY_LIMIT) {
    folded.splice(0, holes.length + folded.length - MEMORY_LIMIT);
  }

  const score = (holes.length + model.nodes.length - slots.size) / Math.max(1, slots.size);
  const bands = Array.from(extents, ([level, { start, end }]) => ({
    rank: level,
    start,
    end,
  })).sort((a, b) => a.rank - b.rank);
  const live: FlowArrangement = {
    positions: slots,
    sides,
    paths,
    order: order(previous.byId),
    groups: drawFrames(ordered),
    flow: { rank, parent, reversed, conflicts, bands, corridors: new Map() },
    steady: { holes, waiting, score, changed, folded },
  };

  let drawing = live;
  if (tidy) {
    const packed = tidyFlow(model, options, live, ordered);
    const moved = new Set(changed);
    for (const [id, at] of packed.positions) {
      const old = previous.byId.get(id);
      if (old?.x !== at.x || old.y !== at.y) {
        moved.add(id);
      }
    }

    // What a closed frame folded is still waiting to open, wherever Tidy put the rest.
    drawing = {
      ...packed,
      steady: { holes: [], waiting: new Map(), changed: moved, score: 0, folded },
    };
  }

  // A new line can run backwards across several frozen bands without being a DFS
  // back edge. Reserve its track from the lower rank; keep the original edge intact.
  const spanning: CanvasEdge[] = [];
  for (const edge of ranks.spineEdges) {
    const span = rank.get(edge.to)! - rank.get(edge.from)!;
    if (Math.abs(span) > 1) {
      spanning.push(span > 0 ? edge : { ...edge, from: edge.to, to: edge.from });
    }
  }

  if (spanning.length === 0) {
    return drawing;
  }

  let low = 0;
  let width = 0;
  for (const { box } of drawing.groups) {
    low = Math.min(low, box[axis.low]);
    width = Math.max(width, box[axis.high]);
  }

  for (const [id, at] of drawing.positions) {
    const box = tidy
      ? footprint(at, reservedBox(model.byId.get(id)!, options.docked?.get(id)?.length ?? 0))
      : slots.get(id)!.box;
    low = Math.min(low, box[axis.low]);
    width = Math.max(width, box[axis.high]);
  }

  const corridors = reserveCorridors(
    { rank, spineEdges: spanning },
    { low, width, bands: drawing.flow.bands, positions: drawing.positions },
    down,
  );
  return { ...drawing, flow: { ...drawing.flow, corridors } };
}
