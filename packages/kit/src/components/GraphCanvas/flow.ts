import type { GraphLabelSide, GraphPoint, GraphRect, GraphSceneGroup } from './engine';
import type { GraphModel } from './model';
import type { CanvasNode, GraphFlowDirection, GraphGroup } from './types';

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

/** One working record per node. Cells and neighbours refer to it directly throughout the sweeps. */
type Member = {
  readonly node: CanvasNode;
  readonly index: number;
  readonly neighbours: Member[];
  /** Across the ranks: distance to the centre and total width. Along them: room either side of the centre. */
  readonly before: number;
  readonly width: number;
  readonly back: number;
  readonly front: number;
  /** Next outgoing edge in the depth-first walk (-1 until visited), then the order in which the walk finished this node. */
  edgeIndex: number;
  finish: number;
  rank: number;
  across: number;
  key: number;
};

type Cell = {
  readonly members: Member[];
  size: number;
  /** After the inner frames of this rank, or centred if there are none. */
  start: number | undefined;
};

type Frame = {
  readonly group: GraphGroup | undefined;
  readonly path: readonly string[];
  readonly children: Frame[];
  /** The frame's own members by rank, in the order they are drawn. */
  readonly cells: Map<number, Cell>;
  first: number;
  last: number;
  /** Along the ranks: room for all frames that open or close together here. */
  opening: number;
  closing: number;
  /** Across the ranks: the frame's size, its inside, and its relative and absolute positions. */
  size: number;
  inner: number;
  offset: number;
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
function rankMembers(model: GraphModel, byId: ReadonlyMap<string, Member>): void {
  const path: Member[] = [];
  const finished: Member[] = [];
  for (const root of byId.values()) {
    if (root.edgeIndex !== -1) {
      continue;
    }

    root.edgeIndex = 0;
    path.push(root);
    for (let top = path.at(-1); top !== undefined; top = path.at(-1)) {
      const edge = model.outgoing.get(top.node.id)?.[top.edgeIndex];
      if (edge === undefined) {
        top.finish = finished.length;
        finished.push(top);
        path.pop();
        continue;
      }

      top.edgeIndex += 1;
      const next = byId.get(edge.to)!;
      if (next.edgeIndex === -1) {
        next.edgeIndex = 0;
        path.push(next);
      }
    }
  }

  // Only a back edge points to a node that finishes later. Reading every edge from later to earlier
  // therefore reverses exactly those edges, and gives us the topological order without rebuilding the graph.
  let overridden = false;
  for (let i = finished.length - 1; i >= 0; i -= 1) {
    const member = finished.at(i)!;
    const given = member.node.rank;
    if (given !== undefined && Number.isFinite(given) && given >= 0) {
      member.rank = Math.round(given);
      overridden = true;
    }

    for (const other of member.neighbours) {
      if (other.finish < member.finish) {
        other.rank = Math.max(other.rank, member.rank + 1);
      }
    }
  }

  // Longest-path ranks already run from 0 without gaps unless a node supplied its own rank.
  if (overridden) {
    const used = new Set<number>();
    for (const member of finished) {
      used.add(member.rank);
    }

    const dense = new Map([...used].sort((a, b) => a - b).map((value, index) => [value, index] as const));
    for (const member of finished) {
      member.rank = dense.get(member.rank)!;
    }
  }
}

/** The frames: one for each group, inside its parent (one that is a group and makes no circle, else none), and the root, which holds the rest. Each node is in the frame its `groupId` names, else in the root. */
function framesOf(members: readonly Member[], groups: readonly GraphGroup[], pads: Pads): { readonly root: Frame; readonly all: readonly Frame[] } {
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

  const make = (group: GraphGroup | undefined, path: readonly string[]): Frame => ({ group, path, children: [], cells: new Map(), first: Infinity, last: -Infinity, opening: 0, closing: 0, size: 0, inner: 0, offset: 0, at: 0 });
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

  for (const member of members) {
    const { groupId } = member.node;
    const frame = groupId === undefined ? root : (frames.get(groupId) ?? root);
    const cell = frame.cells.get(member.rank);
    if (cell === undefined) {
      frame.cells.set(member.rank, { members: [member], size: 0, start: undefined });
    } else {
      cell.members.push(member);
    }
  }

  const all: Frame[] = [];
  const span = (frame: Frame): void => {
    all.push(frame);
    for (const [rank, cell] of frame.cells) {
      cell.size = spanOf(cell.members);
      frame.first = Math.min(frame.first, rank);
      frame.last = Math.max(frame.last, rank);
    }

    // Compact the working list once, in sibling order, before sizing scans it for every rank.
    const children = frame.children;
    let kept = 0;
    for (const child of children) {
      span(child);
      if (child.first > child.last) {
        // Its empty descendants have already been removed, so this child is last in traversal order.
        all.pop();
        continue;
      }

      if (children[kept] !== child) {
        children[kept] = child;
      }

      kept += 1;
      frame.first = Math.min(frame.first, child.first);
      frame.last = Math.max(frame.last, child.last);
    }

    if (kept < children.length) {
      children.length = kept;
    }

    for (const child of frame.children) {
      if (child.first === frame.first) {
        frame.opening = Math.max(frame.opening, child.opening);
      }

      if (child.last === frame.last) {
        frame.closing = Math.max(frame.closing, child.closing);
      }
    }

    frame.opening += pads.open;
    frame.closing += pads.close;
  };

  span(root);
  return { root, all };
}

const meets = (a: Frame, b: Frame): boolean => a.first <= b.last && b.first <= a.last;
const labelWidth = (group: GraphGroup): number => (group.label.length + (group.sublabel === undefined || group.sublabel === '' ? 0 : group.sublabel.length + 2)) * CHAR;

function spanOf(members: readonly Member[]): number {
  let total = 0;
  for (const member of members) {
    total += member.width;
  }

  return total + NODE_GAP * (members.length - 1);
}

/** Sizes a frame across the ranks, inside out: its inner frames packed in their order, each beside the ones before it whose ranks it meets, and its own members after the inner frames of their rank, or centred where there are none. */
function measureFrame(frame: Frame, pads: Pads): void {
  let inner = 0;
  for (const child of frame.children) {
    measureFrame(child, pads);
    // After every sibling before it whose ranks it meets; one whose ranks meet none of theirs reuses their room.
    let offset = 0;
    for (const other of frame.children) {
      if (other === child) {
        break;
      }

      if (meets(other, child)) {
        offset = Math.max(offset, other.offset + other.size + FRAME_GAP);
      }
    }

    child.offset = offset;
    inner = Math.max(inner, offset + child.size);
  }

  for (const [rank, cell] of frame.cells) {
    let end = -1;
    for (const child of frame.children) {
      if (child.first <= rank && rank <= child.last) {
        end = Math.max(end, child.offset + child.size);
      }
    }

    cell.start = end < 0 ? undefined : end + FRAME_GAP;
    inner = Math.max(inner, (cell.start ?? 0) + cell.size);
  }

  if (frame.group !== undefined && pads.labelAcross) {
    inner = Math.max(inner, labelWidth(frame.group));
  }

  frame.inner = inner;
  frame.size = frame.group === undefined ? inner : inner + pads.start + pads.end;
}

/** Puts a frame and what it holds across the ranks, outside in. */
function placeFrame(frame: Frame, at: number, pads: Pads): void {
  frame.at = at;
  const inside = at + (frame.group === undefined ? 0 : pads.start);
  for (const child of frame.children) {
    placeFrame(child, inside + child.offset, pads);
  }

  for (const cell of frame.cells.values()) {
    let cursor = inside + (cell.start ?? (frame.inner - cell.size) / 2);
    for (const member of cell.members) {
      member.across = cursor + member.before;
      cursor += member.width + NODE_GAP;
    }
  }
}

const byNeighbours = (a: Member, b: Member): number => a.key - b.key || a.across - b.across || a.index - b.index;

/** Reorder only cells that have an inversion. All keys in one sweep use the previous placement. */
function reorder(members: Member[]): boolean {
  if (members.length < 2) {
    return false;
  }

  let ordered = true;
  let previous: Member | undefined;
  for (const member of members) {
    let sum = 0;
    for (const other of member.neighbours) {
      sum += other.across;
    }

    member.key = member.neighbours.length === 0 ? member.across : sum / member.neighbours.length;
    if (previous !== undefined && byNeighbours(previous, member) > 0) {
      ordered = false;
    }

    previous = member;
  }

  if (!ordered) {
    members.sort(byNeighbours);
  }

  return !ordered;
}

/**
 * The places of a `flow` graph. `boxOf` is the room a node takes with its label on a side, about its centre; `cut` shortens a frame's label to a number of characters. Labels go below the nodes of a `right` flow and to the right of
 * those of a `down` one, out of the way of the connections between ranks.
 */
export function arrangeFlow(model: GraphModel, direction: GraphFlowDirection, groups: readonly GraphGroup[], boxOf: (id: string, side: GraphLabelSide) => GraphRect, cut: (text: string, max: number) => string): FlowArrangement {
  const down = direction === 'down';
  const side: GraphLabelSide = down ? 'right' : 'below';
  const pads = PADS[direction];
  const byId = new Map<string, Member>();
  const members = model.nodes.map((node, index) => {
    const box = boxOf(node.id, side);
    const member: Member = {
      node, index, neighbours: [],
      before: down ? -box.x0 : -box.y0,
      width: down ? box.x1 - box.x0 : box.y1 - box.y0,
      back: down ? -box.y0 : -box.x0,
      front: down ? box.y1 : box.x1,
      edgeIndex: -1, finish: 0, rank: 0, across: 0, key: 0,
    };
    byId.set(node.id, member);
    return member;
  });

  // Keep the model's edge order, including parallel edges, for the sums in each sweep.
  for (const edge of model.edges) {
    const from = byId.get(edge.from)!;
    const to = byId.get(edge.to)!;
    from.neighbours.push(to);
    to.neighbours.push(from);
  }

  rankMembers(model, byId);
  const { root, all } = framesOf(members, groups, pads);
  measureFrame(root, pads);
  placeFrame(root, 0, pads);
  for (let sweep = 0; sweep < SWEEPS; sweep += 1) {
    let changed = false;
    let resized = false;
    for (const frame of all) {
      for (const cell of frame.cells.values()) {
        if (reorder(cell.members)) {
          changed = true;
          // A different sum order can change the last bit of a fractional width and break a later tie.
          const size = spanOf(cell.members);
          if (size !== cell.size) {
            cell.size = size;
            resized = true;
          }
        }
      }
    }

    if (!changed) {
      break;
    }

    if (resized) {
      measureFrame(root, pads);
    }

    placeFrame(root, 0, pads);
  }

  // Along the ranks: each rank as deep as its deepest node, with room before it for the frames that open there (nested ones inside the others) and after it for the frames that close there.
  const back = new Map<number, number>();
  const front = new Map<number, number>();
  let count = 0;
  for (const member of members) {
    const { rank } = member;
    back.set(rank, Math.max(back.get(rank) ?? 0, member.back));
    front.set(rank, Math.max(front.get(rank) ?? 0, member.front));
    count = Math.max(count, rank + 1);
  }

  const before = new Map<number, number>();
  const after = new Map<number, number>();
  for (const frame of all) {
    if (frame.group !== undefined) {
      before.set(frame.first, Math.max(before.get(frame.first) ?? 0, frame.opening));
      after.set(frame.last, Math.max(after.get(frame.last) ?? 0, frame.closing));
    }
  }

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
    for (const [rank, cell] of frame.cells) {
      const r = along.get(rank)!;
      for (const member of cell.members) {
        const { id } = member.node;
        const c = member.across;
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
    if (frame.group !== undefined) {
      const start = along.get(frame.first)! - back.get(frame.first)! - frame.opening;
      const end = along.get(frame.last)! + front.get(frame.last)! + frame.closing;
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

  members.sort((a, b) => a.rank - b.rank || a.across - b.across || a.index - b.index);
  const order = members.map((member) => member.node.id);
  return { positions, sides, order, groups: placedGroups, paths };
}
