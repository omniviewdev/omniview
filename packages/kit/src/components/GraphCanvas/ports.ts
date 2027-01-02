import type { GraphPoint, GraphRect } from './engine';
import { lineRadius } from './geometry';
import type { PlacedNode } from './layout';
import { inkOf } from './lineTone';
import { compare } from './model';
import { ARROW_HALF_WIDTH } from './path';
import type { RoutingInput } from './route';
import type { GraphEdgeRole } from './types';

const DEFAULT_SPINE: readonly GraphEdgeRole[] = ['hierarchy', 'flow'];
const CORNER = 8;
/** The least room between two ports of lines with different inks: two heads side by side. */
const HEAD_ROOM = 2 * ARROW_HALF_WIDTH;

// The loops of this file read their pins and fans by index, not with for...of (each has an oxlint-disable-next-line). A for...of step takes an iterator and a result
// object, and the first call of a layout runs this code before V8 has compiled it: written as for...of, the nine loops make the first update at 1,000 nodes slower by
// 0.39 to 0.51 ms (right and down, three runs of 100 paired Workers, thread CPU) over 16,698 steps. docs/graph/budgets.md has the figures.

type Ends = {
  from: GraphPoint;
  to: GraphPoint;
  trunk?: string | undefined;
  readonly spine: boolean;
};

/** In the original edge direction, even for a back edge reversed by the ranker. */
export type Ports = Readonly<Ends>;

type Pin = {
  readonly id: string;
  readonly end: 'from' | 'to';
  readonly other: string;
  readonly ends: Ends;
  /** What the ink of its line is, where it has one of its own (`inkOf`). Lines of different inks share no port. */
  readonly ink: string | undefined;
  cross: number;
  /** Only the common end shares a port. The far ends keep their own positions. */
  joined?: Pin | undefined;
};

type Faces = Map<PlacedNode, Pin[]>;

/** The pins of the face, with the new one. */
function append(groups: Faces, key: PlacedNode, pin: Pin): Pin[] {
  const pins = groups.get(key);
  if (pins === undefined) {
    const first = [pin];
    groups.set(key, first);
    return first;
  }

  pins.push(pin);
  return pins;
}

/** The connections of one card that leave (or arrive) between the same two ranks, on the same side of the gap. */
type Fan = {
  readonly rank: number;
  readonly side: number;
  readonly pins: Pin[];
  /** Every pin of the face of the card that these are on. */
  readonly face: readonly Pin[];
  /** Two of its lines have different inks. */
  mixed: boolean;
};
type Fans = Map<PlacedNode, Fan[]>;

function fan(
  fans: Fans,
  node: PlacedNode,
  rank: number,
  side: number,
  pin: Pin,
  face: readonly Pin[],
): void {
  const list = fans.get(node);
  if (list === undefined) {
    fans.set(node, [{ rank, side, pins: [pin], face, mixed: false }]);
    return;
  }

  // oxlint-disable-next-line typescript/prefer-for-of -- first-call cost of for...of: +0.4 to +0.5 ms over the loops of this file at 1,000 nodes (note at the top)
  for (let i = 0; i < list.length; i += 1) {
    const other = list[i]!;
    if (other.rank === rank && other.side === side) {
      other.mixed ||= other.pins[0]!.ink !== pin.ink;
      other.pins.push(pin);
      return;
    }
  }

  list.push({ rank, side, pins: [pin], face, mixed: false });
}

/** Cards attach on their faces. A dot's footprint holds room for a label on
 * either side, but it draws only the circle, so its lines meet the circle. */
function attachment({ box, form, x, y, centre }: PlacedNode): GraphRect {
  if (form !== 'dot') {
    return box;
  }

  const reach = lineRadius(centre);
  return { x0: x - reach, y0: y - reach, x1: x + reach, y1: y + reach };
}

/** The ports of a face: a trunk has one. */
function countOf(pins: readonly Pin[]): number {
  let count = 0;
  // oxlint-disable-next-line typescript/prefer-for-of -- first-call cost of for...of: +0.4 to +0.5 ms over the loops of this file at 1,000 nodes (note at the top)
  for (let i = 0; i < pins.length; i += 1) {
    if (pins[i]!.joined === undefined) {
      count += 1;
    }
  }

  return count;
}

/** The room between the ports of a face. */
function stepOf(box: GraphRect, count: number, down: boolean): number {
  const length = down ? box.x1 - box.x0 : box.y1 - box.y0;
  return count === 1 ? 0 : Math.min(length / (count + 1), (length - 2 * CORNER) / (count - 1));
}

function byInk(pins: readonly Pin[]): ReadonlyMap<string | undefined, Pin[]> {
  const groups = new Map<string | undefined, Pin[]>();
  for (const pin of pins) {
    const group = groups.get(pin.ink);
    if (group === undefined) {
      groups.set(pin.ink, [pin]);
    } else {
      group.push(pin);
    }
  }

  return groups;
}

/** Give the pins of a fan that are in no trunk one port, and the lines that end at them the trunk `id`. */
function join(id: string, pins: readonly Pin[]): void {
  let leader: Pin | undefined;
  let distinct = false;
  let low = Infinity;
  let high = -Infinity;
  // oxlint-disable-next-line typescript/prefer-for-of -- first-call cost of for...of: +0.4 to +0.5 ms over the loops of this file at 1,000 nodes (note at the top)
  for (let j = 0; j < pins.length; j += 1) {
    const pin = pins[j]!;
    if (pin.ends.trunk !== undefined) {
      continue;
    }

    distinct ||= leader !== undefined && pin.other !== leader.other;
    if (leader === undefined || compare(pin.id, leader.id) < 0) {
      leader = pin;
    }

    if (pin.cross < low) {
      low = pin.cross;
    }

    if (pin.cross > high) {
      high = pin.cross;
    }
  }

  // Several connections to the same neighbour do not make a branch.
  if (leader === undefined || !distinct) {
    return;
  }

  leader.cross = (low + high) / 2;
  // oxlint-disable-next-line typescript/prefer-for-of -- first-call cost of for...of: +0.4 to +0.5 ms over the loops of this file at 1,000 nodes (note at the top)
  for (let j = 0; j < pins.length; j += 1) {
    const pin = pins[j]!;
    if (pin.ends.trunk === undefined) {
      pin.ends.trunk = id;
      if (pin !== leader) {
        pin.joined = leader;
      }
    }
  }
}

/** An edge can belong to one trunk. Prefer the wider fan, then fan-out, then id. Lines of different inks make a trunk for each ink, while the card has room for the ports. */
function joinFans(starts: Fans, finishes: Fans, down: boolean): void {
  // Most fans hold one pin. Name only the others: the name of a fan is its trunk, and breaks ties between fans of one size.
  const candidates: Array<readonly [string, Pin[]]> = [];
  const mixed: Array<readonly [string, Fan, PlacedNode]> = [];
  for (const [end, fans] of [
    ['from', starts],
    ['to', finishes],
  ] as const) {
    fans.forEach((list, node) => {
      // oxlint-disable-next-line typescript/prefer-for-of -- first-call cost of for...of: +0.4 to +0.5 ms over the loops of this file at 1,000 nodes (note at the top)
      for (let i = 0; i < list.length; i += 1) {
        const { rank, side, pins } = list[i]!;
        if (pins.length > 1) {
          const id = `${end}:${String(rank)}:${String(side)}:${node.id}`;
          if (list[i]!.mixed) {
            mixed.push([id, list[i]!, node]);
            byInk(pins).forEach((group, ink) => {
              candidates.push([`${id}:${ink ?? ''}`, group]);
            });
          } else {
            candidates.push([id, pins]);
          }
        }
      }
    });
  }

  candidates.sort(([a, left], [b, right]) => right.length - left.length || compare(a, b));
  // oxlint-disable-next-line typescript/prefer-for-of -- first-call cost of for...of: +0.4 to +0.5 ms over the loops of this file at 1,000 nodes (note at the top)
  for (let i = 0; i < candidates.length; i += 1) {
    const [id, pins] = candidates[i]!;
    join(id, pins);
  }

  mixed.forEach(([id, { face, pins }, node]) => {
    if (stepOf(attachment(node), countOf(face), down) >= HEAD_ROOM) {
      return;
    }

    // No room for all: they share a port after all, and what they share is drawn plain (`sharedInk.ts`).
    for (const pin of pins) {
      if (pin.ends.trunk === undefined || pin.ends.trunk.startsWith(`${id}:`)) {
        pin.ends.trunk = undefined;
        pin.joined = undefined;
      }
    }

    join(id, pins);
  });
}

/** A trunk occupies one position, ordered by the centre of its branch span. */
function distribute(faces: Faces, trailing: boolean, down: boolean): void {
  faces.forEach((pins, node) => {
    const box = attachment(node);
    const count = countOf(pins);
    if (count > 1) {
      pins.sort((a, b) => a.cross - b.cross || compare(a.id, b.id));
    }

    const main = down ? (trailing ? box.y1 : box.y0) : trailing ? box.x1 : box.x0;
    const low = down ? box.x0 : box.y0;
    const high = down ? box.x1 : box.y1;
    const step = stepOf(box, count, down);
    let cross = (low + high - (count - 1) * step) / 2;
    // oxlint-disable-next-line typescript/prefer-for-of -- first-call cost of for...of: +0.4 to +0.5 ms over the loops of this file at 1,000 nodes (note at the top)
    for (let i = 0; i < pins.length; i += 1) {
      const pin = pins[i]!;
      if (pin.joined === undefined) {
        pin.ends[pin.end] = down ? { x: cross, y: main } : { x: main, y: cross };
        cross += step;
      }
    }

    if (count < pins.length) {
      // oxlint-disable-next-line typescript/prefer-for-of -- first-call cost of for...of: +0.4 to +0.5 ms over the loops of this file at 1,000 nodes (note at the top)
      for (let i = 0; i < pins.length; i += 1) {
        const pin = pins[i]!;
        if (pin.joined !== undefined) {
          pin.ends[pin.end] = pin.joined.ends[pin.end];
        }
      }
    }
  });
}

/** Packed islands can reverse the physical direction of a rank gap. Touching
 * or overlapping main-axis extents and same-rank curves use both trailing faces. */
export function ports({ edges, byId, flow, options }: RoutingInput): ReadonlyMap<string, Ports> {
  const down = options.direction === 'down';
  const roles = options.spine ?? DEFAULT_SPINE;
  const leading: Faces = new Map();
  const trailing: Faces = new Map();
  const starts: Fans = new Map();
  const finishes: Fans = new Map();
  const result = new Map<string, Ports>();
  // oxlint-disable-next-line typescript/prefer-for-of -- first-call cost of for...of: +0.4 to +0.5 ms over the loops of this file at 1,000 nodes (note at the top)
  for (let i = 0; i < edges.length; i += 1) {
    const edge = edges[i]!;
    if (edge.from === edge.to) {
      continue;
    }

    const from = byId.get(edge.from)!;
    const to = byId.get(edge.to)!;
    const a = flow.rank.get(edge.from)!;
    const b = flow.rank.get(edge.to)!;
    const forward = a !== b && (down ? from.box.y1 < to.box.y0 : from.box.x1 < to.box.x0);
    const backward = a !== b && (down ? to.box.y1 < from.box.y0 : to.box.x1 < from.box.x0);
    const spine = roles.includes(edge.role ?? 'reference');
    const ends: Ends = { from, to, spine };
    const ink = edge.tone === undefined ? undefined : inkOf(edge);
    const start: Pin = {
      id: edge.id,
      end: 'from',
      other: to.id,
      ends,
      ink,
      cross: down ? to.x : to.y,
    };
    const finish: Pin = {
      id: edge.id,
      end: 'to',
      other: from.id,
      ends,
      ink,
      cross: down ? from.x : from.y,
    };
    const departing = append(backward ? leading : trailing, from, start);
    const arriving = append(forward ? leading : trailing, to, finish);
    if (spine && Math.abs(a - b) === 1) {
      const low = Math.min(a, b);
      const side = forward ? 1 : backward ? -1 : 0;
      fan(starts, from, low, side, start, departing);
      fan(finishes, to, low, side, finish, arriving);
    }

    result.set(edge.id, ends);
  }

  joinFans(starts, finishes, down);
  distribute(leading, false, down);
  distribute(trailing, true, down);
  return result;
}
