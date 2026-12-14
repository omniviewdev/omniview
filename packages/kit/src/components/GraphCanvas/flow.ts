import type { GraphLabelSide, GraphPoint, GraphRect, GraphSceneGroup } from './engine';
import type { GraphModel } from './model';
import type { GraphFlowDirection, GraphGroup } from './types';

// `flow`: a layered graph with no centre, for what a page draws as a flow (a network of zones and subnets; identities that assume roles that reach services). Ranks advance in one direction. In every rank the members of a group stay
// together, and each group's frame is one rectangle through the ranks it spans, so that a group reads as a column (or a row). Sibling groups keep the order they were given in, and a group packs beside the ones before it only where their
// ranks meet, so groups of different ranks share the room. Within a rank and a group the nodes are ordered by where their neighbours are (four sweeps), then packed, centred where no inner group is in the rank. Pure: the same model,
// sizes, direction and groups always give the same places, whatever order the caller gave the nodes and the connections in (the model orders them).

export type FlowArrangement = {
  readonly positions: ReadonlyMap<string, GraphPoint>;
  readonly sides: ReadonlyMap<string, GraphLabelSide>;
  /** The reading order: by rank, then along the rank. */
  readonly order: readonly string[];
  /** The frames, outer before inner. */
  readonly groups: readonly GraphSceneGroup[];
  /** The labels of each node's groups, outermost first. */
  readonly paths: ReadonlyMap<string, readonly string[]>;
};

/** The room between two ranks, two nodes of a rank, and two frames side by side. */
const RANK_GAP = 72;
const NODE_GAP = 20;
const FRAME_GAP = 16;
/** A frame's padding, the row its label takes at its top, and its label's baseline below the top. */
const FRAME_PAD = 14;
const LABEL_ROW = 22;
const LABEL_BASELINE = 18;
/** The width of a character of a frame's label, for room and for cutting it to the frame. */
const CHAR = 7;
const SWEEPS = 4;

/** The room a node takes around its centre: across the ranks (`before`, `after`) and along them (`back`, `front`). */
type Extent = { readonly before: number; readonly after: number; readonly back: number; readonly front: number };

const NONE: Extent = { before: 0, after: 0, back: 0, front: 0 };

type Frame = {
  readonly group: GraphGroup | undefined;
  readonly path: readonly string[];
  readonly children: Frame[];
  /** The frame's own members by rank, in the order they are drawn. */
  readonly cells: Map<number, string[]>;
  first: number;
  last: number;
  /** Across the ranks: the frame's size, its inside, where each inner frame starts in it, and where each rank's own members start (absent: centred). */
  size: number;
  inner: number;
  offsets: Map<Frame, number>;
  starts: Map<number, number>;
  /** Where it was put, across the ranks. */
  at: number;
};

/** The paddings of a frame in a direction: across the ranks at its start and its end, along them at its start and its end. A label runs across the ranks of a `down` flow and along them of a `right` one. */
type Pads = { readonly start: number; readonly end: number; readonly open: number; readonly close: number; readonly labelAcross: boolean };

const PADS: Readonly<Record<GraphFlowDirection, Pads>> = {
  down: { start: FRAME_PAD, end: FRAME_PAD, open: FRAME_PAD + LABEL_ROW, close: FRAME_PAD, labelAcross: true },
  right: { start: FRAME_PAD + LABEL_ROW, end: FRAME_PAD, open: FRAME_PAD, close: FRAME_PAD, labelAcross: false },
};

const round = (value: number): number => Math.round(value * 100) / 100;

/** The ranks: a node's own `rank`, else one more than the highest rank of the nodes it is connected from (0 for none). A connection that a depth-first walk in the model's order finds back to a node on its path is read backwards, so that a cycle ends. */
function ranksOf(model: GraphModel): Map<string, number> {
  const state = new Map<string, 'open' | 'done'>();
  const reversed = new Set<string>();
  for (const root of model.nodes) {
    if (state.has(root.id)) {
      continue;
    }

    state.set(root.id, 'open');
    const path: Array<{ readonly id: string; next: number }> = [{ id: root.id, next: 0 }];
    for (let top = path.at(-1); top !== undefined; top = path.at(-1)) {
      const edge = model.outgoing.get(top.id)?.[top.next];
      if (edge === undefined) {
        state.set(top.id, 'done');
        path.pop();
        continue;
      }

      top.next += 1;
      const seen = state.get(edge.to);
      if (seen === 'open') {
        reversed.add(edge.id);
      } else if (seen === undefined) {
        state.set(edge.to, 'open');
        path.push({ id: edge.to, next: 0 });
      }
    }
  }

  const following = new Map<string, string[]>();
  const waiting = new Map<string, number>(model.nodes.map((node) => [node.id, 0]));
  for (const edge of model.edges) {
    const [from, to] = reversed.has(edge.id) ? [edge.to, edge.from] : [edge.from, edge.to];
    const list = following.get(from);
    if (list === undefined) {
      following.set(from, [to]);
    } else {
      list.push(to);
    }

    waiting.set(to, (waiting.get(to) ?? 0) + 1);
  }

  const floor = new Map<string, number>();
  const rank = new Map<string, number>();
  const queue = model.nodes.filter((node) => waiting.get(node.id) === 0).map((node) => node.id);
  // The array iterator reads the length at each step, so the nodes this loop makes ready are visited too.
  for (const id of queue) {
    const given = model.byId.get(id)?.rank;
    const at = given !== undefined && Number.isFinite(given) && given >= 0 ? Math.round(given) : (floor.get(id) ?? 0);
    rank.set(id, at);
    for (const next of following.get(id) ?? []) {
      floor.set(next, Math.max(floor.get(next) ?? 0, at + 1));
      const left = (waiting.get(next) ?? 1) - 1;
      waiting.set(next, left);
      if (left === 0) {
        queue.push(next);
      }
    }
  }

  // The ranks in use, counted from 0 without a gap.
  const used = [...new Set(rank.values())].sort((a, b) => a - b);
  const dense = new Map(used.map((value, index) => [value, index] as const));
  return new Map([...rank].map(([id, value]) => [id, dense.get(value) ?? 0] as const));
}

/** The frames: one for each group, inside its parent (one that is a group and makes no circle, else none), and the root, which holds the rest. Each node is in the frame its `groupId` names, else in the root. */
function framesOf(model: GraphModel, groups: readonly GraphGroup[], ranks: ReadonlyMap<string, number>): { readonly root: Frame; readonly all: readonly Frame[] } {
  const byId = new Map<string, GraphGroup>();
  for (const group of groups) {
    if (!byId.has(group.id)) {
      byId.set(group.id, group);
    }
  }

  const parent = new Map<string, string | undefined>();
  const visiting = new Set<string>();
  const resolve = (id: string): void => {
    if (parent.has(id)) {
      return;
    }

    visiting.add(id);
    const up = byId.get(id)?.parentId;
    if (up !== undefined && byId.has(up) && !visiting.has(up)) {
      resolve(up);
      parent.set(id, up);
    } else {
      parent.set(id, undefined);
    }

    visiting.delete(id);
  };

  for (const id of byId.keys()) {
    resolve(id);
  }

  const make = (group: GraphGroup | undefined, path: readonly string[]): Frame => ({ group, path, children: [], cells: new Map(), first: Infinity, last: -Infinity, size: 0, inner: 0, offsets: new Map(), starts: new Map(), at: 0 });
  const root = make(undefined, []);
  const frames = new Map<string, Frame>();
  const frameOf = (id: string): Frame => {
    const known = frames.get(id);
    if (known !== undefined) {
      return known;
    }

    const group = byId.get(id);
    const up = parent.get(id);
    const outer = up === undefined ? root : frameOf(up);
    const frame = make(group, [...outer.path, group?.label ?? id]);
    frames.set(id, frame);
    return frame;
  };

  // Children in the order the groups were given: the order sibling frames take.
  for (const id of byId.keys()) {
    const up = parent.get(id);
    (up === undefined ? root : frameOf(up)).children.push(frameOf(id));
  }

  for (const node of model.nodes) {
    const frame = node.groupId !== undefined && byId.has(node.groupId) ? frameOf(node.groupId) : root;
    const rank = ranks.get(node.id) ?? 0;
    const cell = frame.cells.get(rank);
    if (cell === undefined) {
      frame.cells.set(rank, [node.id]);
    } else {
      cell.push(node.id);
    }
  }

  const all: Frame[] = [];
  const span = (frame: Frame): void => {
    all.push(frame);
    for (const rank of frame.cells.keys()) {
      frame.first = Math.min(frame.first, rank);
      frame.last = Math.max(frame.last, rank);
    }

    for (const child of frame.children) {
      span(child);
      frame.first = Math.min(frame.first, child.first);
      frame.last = Math.max(frame.last, child.last);
    }
  };

  span(root);
  return { root, all };
}

const filled = (frame: Frame): boolean => frame.first <= frame.last;
const meets = (a: Frame, b: Frame): boolean => a.first <= b.last && b.first <= a.last;
const labelWidth = (group: GraphGroup): number => (group.label.length + (group.sublabel === undefined || group.sublabel === '' ? 0 : group.sublabel.length + 2)) * CHAR;

function spanOf(members: readonly string[], extents: ReadonlyMap<string, Extent>): number {
  let total = 0;
  for (const id of members) {
    const extent = extents.get(id) ?? NONE;
    total += extent.before + extent.after;
  }

  return total + NODE_GAP * Math.max(0, members.length - 1);
}

/** Sizes a frame across the ranks, inside out: its inner frames packed in their order, each beside the ones before it whose ranks it meets, and its own members after the inner frames of their rank, or centred where there are none. */
function measureFrame(frame: Frame, extents: ReadonlyMap<string, Extent>, pads: Pads): void {
  const placed: Array<{ readonly frame: Frame; readonly offset: number }> = [];
  for (const child of frame.children) {
    if (!filled(child)) {
      continue;
    }

    measureFrame(child, extents, pads);
    const blocking = placed.filter((other) => meets(other.frame, child));
    const candidates = [0, ...blocking.map((other) => other.offset + other.frame.size + FRAME_GAP)].sort((a, b) => a - b);
    const offset = candidates.find((candidate) => blocking.every((other) => candidate + child.size + FRAME_GAP <= other.offset || candidate >= other.offset + other.frame.size + FRAME_GAP)) ?? 0;
    placed.push({ frame: child, offset });
  }

  frame.offsets = new Map(placed.map((entry) => [entry.frame, entry.offset] as const));
  frame.starts = new Map();
  let inner = 0;
  for (const entry of placed) {
    inner = Math.max(inner, entry.offset + entry.frame.size);
  }

  for (const [rank, members] of frame.cells) {
    const need = spanOf(members, extents);
    let end = -1;
    for (const entry of placed) {
      if (entry.frame.first <= rank && rank <= entry.frame.last) {
        end = Math.max(end, entry.offset + entry.frame.size);
      }
    }

    if (end < 0) {
      inner = Math.max(inner, need);
    } else {
      frame.starts.set(rank, end + FRAME_GAP);
      inner = Math.max(inner, end + FRAME_GAP + need);
    }
  }

  if (frame.group !== undefined && pads.labelAcross) {
    inner = Math.max(inner, labelWidth(frame.group));
  }

  frame.inner = inner;
  frame.size = frame.group === undefined ? inner : inner + pads.start + pads.end;
}

/** Puts a frame and what it holds across the ranks, outside in. */
function placeFrame(frame: Frame, at: number, extents: ReadonlyMap<string, Extent>, pads: Pads, across: Map<string, number>): void {
  frame.at = at;
  const inside = at + (frame.group === undefined ? 0 : pads.start);
  for (const [child, offset] of frame.offsets) {
    placeFrame(child, inside + offset, extents, pads, across);
  }

  for (const [rank, members] of frame.cells) {
    let cursor = inside + (frame.starts.get(rank) ?? (frame.inner - spanOf(members, extents)) / 2);
    for (const id of members) {
      const extent = extents.get(id) ?? NONE;
      across.set(id, cursor + extent.before);
      cursor += extent.before + extent.after + NODE_GAP;
    }
  }
}

/**
 * The places of a `flow` graph. `boxOf` is the room a node takes with its label on a side, about its centre; `cut` shortens a frame's label to a number of characters. Labels go below the nodes of a `right` flow and to the right of
 * those of a `down` one, out of the way of the connections between ranks.
 */
export function arrangeFlow(model: GraphModel, direction: GraphFlowDirection, groups: readonly GraphGroup[], boxOf: (id: string, side: GraphLabelSide) => GraphRect, cut: (text: string, max: number) => string): FlowArrangement {
  const down = direction === 'down';
  const side: GraphLabelSide = down ? 'right' : 'below';
  const pads = PADS[direction];
  const extents = new Map<string, Extent>();
  for (const node of model.nodes) {
    const box = boxOf(node.id, side);
    extents.set(node.id, down ? { before: -box.x0, after: box.x1, back: -box.y0, front: box.y1 } : { before: -box.y0, after: box.y1, back: -box.x0, front: box.x1 });
  }

  const ranks = ranksOf(model);
  const { root, all } = framesOf(model, groups, ranks);
  const index = new Map(model.nodes.map((node, at) => [node.id, at] as const));
  const neighbours = new Map<string, string[]>();
  for (const edge of model.edges) {
    for (const [a, b] of [[edge.from, edge.to], [edge.to, edge.from]] as const) {
      const list = neighbours.get(a);
      if (list === undefined) {
        neighbours.set(a, [b]);
      } else {
        list.push(b);
      }
    }
  }

  const across = new Map<string, number>();
  for (let sweep = 0; sweep < SWEEPS; sweep += 1) {
    measureFrame(root, extents, pads);
    placeFrame(root, 0, extents, pads, across);
    for (const frame of all) {
      for (const members of frame.cells.values()) {
        const key = new Map<string, number>();
        for (const id of members) {
          let sum = 0;
          let count = 0;
          for (const other of neighbours.get(id) ?? []) {
            const at = across.get(other);
            if (at !== undefined) {
              sum += at;
              count += 1;
            }
          }

          key.set(id, count === 0 ? (across.get(id) ?? 0) : sum / count);
        }

        members.sort((a, b) => (key.get(a) ?? 0) - (key.get(b) ?? 0) || (across.get(a) ?? 0) - (across.get(b) ?? 0) || (index.get(a) ?? 0) - (index.get(b) ?? 0));
      }
    }
  }

  measureFrame(root, extents, pads);
  placeFrame(root, 0, extents, pads, across);

  // Along the ranks: each rank as deep as its deepest node, with room before it for the frames that open there (nested ones inside the others) and after it for the frames that close there.
  const back = new Map<number, number>();
  const front = new Map<number, number>();
  let count = 0;
  for (const node of model.nodes) {
    const rank = ranks.get(node.id) ?? 0;
    const extent = extents.get(node.id) ?? NONE;
    back.set(rank, Math.max(back.get(rank) ?? 0, extent.back));
    front.set(rank, Math.max(front.get(rank) ?? 0, extent.front));
    count = Math.max(count, rank + 1);
  }

  const opening = (frame: Frame): number => pads.open + Math.max(0, ...frame.children.filter((child) => filled(child) && child.first === frame.first).map(opening));
  const closing = (frame: Frame): number => pads.close + Math.max(0, ...frame.children.filter((child) => filled(child) && child.last === frame.last).map(closing));
  const before = new Map<number, number>();
  const after = new Map<number, number>();
  const visit = (frame: Frame, outer: Frame | undefined): void => {
    if (frame.group !== undefined && filled(frame)) {
      if (outer?.group === undefined || outer.first !== frame.first) {
        before.set(frame.first, Math.max(before.get(frame.first) ?? 0, opening(frame)));
      }

      if (outer?.group === undefined || outer.last !== frame.last) {
        after.set(frame.last, Math.max(after.get(frame.last) ?? 0, closing(frame)));
      }
    }

    for (const child of frame.children) {
      visit(child, frame);
    }
  };

  visit(root, undefined);

  const along = new Map<number, number>();
  let cursor = 0;
  for (let rank = 0; rank < count; rank += 1) {
    cursor += (before.get(rank) ?? 0) + (back.get(rank) ?? 0);
    along.set(rank, cursor);
    cursor += (front.get(rank) ?? 0) + (after.get(rank) ?? 0) + RANK_GAP;
  }

  const positions = new Map<string, GraphPoint>();
  const sides = new Map<string, GraphLabelSide>();
  const paths = new Map<string, readonly string[]>();
  for (const frame of all) {
    for (const members of frame.cells.values()) {
      for (const id of members) {
        const c = across.get(id) ?? 0;
        const r = along.get(ranks.get(id) ?? 0) ?? 0;
        positions.set(id, down ? { x: c, y: r } : { x: r, y: c });
        sides.set(id, side);
        if (frame.path.length > 0) {
          paths.set(id, frame.path);
        }
      }
    }
  }

  const placedGroups: GraphSceneGroup[] = [];
  const draw = (frame: Frame, depth: number): void => {
    if (frame.group !== undefined && filled(frame)) {
      const start = (along.get(frame.first) ?? 0) - (back.get(frame.first) ?? 0) - opening(frame);
      const end = (along.get(frame.last) ?? 0) + (front.get(frame.last) ?? 0) + closing(frame);
      const box: GraphRect = down ? { x0: round(frame.at), y0: round(start), x1: round(frame.at + frame.size), y1: round(end) } : { x0: round(start), y0: round(frame.at), x1: round(end), y1: round(frame.at + frame.size) };
      const room = Math.max(4, Math.floor((box.x1 - box.x0 - 2 * FRAME_PAD) / CHAR));
      const { label, sublabel } = frame.group;
      const whole = sublabel !== undefined && sublabel !== '' && label.length + 2 + sublabel.length <= room;
      placedGroups.push({ id: frame.group.id, label: cut(label, room), sublabel: whole ? sublabel : undefined, hue: frame.group.hue, depth, box, labelAt: { x: round(box.x0 + FRAME_PAD), y: round(box.y0 + LABEL_BASELINE) } });
    }

    for (const child of frame.children) {
      draw(child, frame.group === undefined ? 0 : depth + 1);
    }
  };

  draw(root, 0);

  const order = model.nodes.map((node) => node.id).sort((a, b) => (ranks.get(a) ?? 0) - (ranks.get(b) ?? 0) || (across.get(a) ?? 0) - (across.get(b) ?? 0) || (index.get(a) ?? 0) - (index.get(b) ?? 0));
  return { positions, sides, order, groups: placedGroups, paths };
}
