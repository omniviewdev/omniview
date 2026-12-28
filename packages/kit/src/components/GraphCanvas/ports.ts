import type { GraphPoint, GraphRect } from './engine';
import { lineRadius } from './geometry';
import type { PlacedNode } from './layout';
import { compare } from './model';
import type { RoutingInput } from './route';
import type { GraphEdgeRole } from './types';

const DEFAULT_SPINE: readonly GraphEdgeRole[] = ['hierarchy', 'flow'];
const CORNER = 8;

// The loops of this file read their pins and fans by index, not with for...of (each has an oxlint-disable-next-line). A for...of step takes an iterator and a result
// object, and the first call of a layout runs this code before V8 has compiled it: written as for...of, the nine loops make the first update at 1,000 nodes slower by
// 0.39 to 0.51 ms (right and down, three runs of 100 paired Workers, thread CPU) over 16,698 steps. docs/graph/budgets.md has the figures.

type Ends = { from: GraphPoint; to: GraphPoint; trunk?: string; readonly spine: boolean };

/** In the original edge direction, even for a back edge reversed by the ranker. */
export type Ports = Readonly<Ends>;

type Pin = {
  readonly id: string;
  readonly end: 'from' | 'to';
  readonly other: string;
  readonly ends: Ends;
  cross: number;
  /** Only the common end shares a port. The far ends keep their own positions. */
  joined?: Pin;
};

type Faces = Map<PlacedNode, Pin[]>;

function append<Key>(groups: Map<Key, Pin[]>, key: Key, pin: Pin): void {
  const pins = groups.get(key);
  if (pins === undefined) {
    groups.set(key, [pin]);
  } else {
    pins.push(pin);
  }
}

/** The connections of one card that leave (or arrive) between the same two ranks, on the same side of the gap. */
type Fan = { readonly rank: number; readonly side: number; readonly pins: Pin[] };
type Fans = Map<PlacedNode, Fan[]>;

function fan(fans: Fans, node: PlacedNode, rank: number, side: number, pin: Pin): void {
  const list = fans.get(node);
  if (list === undefined) {
    fans.set(node, [{ rank, side, pins: [pin] }]);
    return;
  }

  // oxlint-disable-next-line typescript/prefer-for-of -- first-call cost of for...of: +0.4 to +0.5 ms over the loops of this file at 1,000 nodes (note at the top)
  for (let i = 0; i < list.length; i += 1) {
    const other = list[i]!;
    if (other.rank === rank && other.side === side) {
      other.pins.push(pin);
      return;
    }
  }

  list.push({ rank, side, pins: [pin] });
}

/** An edge can belong to one trunk. Prefer the wider fan, then fan-out, then id. */
function joinFans(starts: Fans, finishes: Fans): void {
  // Most fans hold one pin. Name only the others: the name of a fan is its trunk, and breaks ties between fans of one size.
  const candidates: Array<readonly [string, Pin[]]> = [];
  for (const [end, fans] of [
    ['from', starts],
    ['to', finishes],
  ] as const) {
    fans.forEach((list, node) => {
      // oxlint-disable-next-line typescript/prefer-for-of -- first-call cost of for...of: +0.4 to +0.5 ms over the loops of this file at 1,000 nodes (note at the top)
      for (let i = 0; i < list.length; i += 1) {
        const { rank, side, pins } = list[i]!;
        if (pins.length > 1) {
          candidates.push([`${end}:${String(rank)}:${String(side)}:${node.id}`, pins]);
        }
      }
    });
  }

  candidates.sort(([a, left], [b, right]) => right.length - left.length || compare(a, b));
  // oxlint-disable-next-line typescript/prefer-for-of -- first-call cost of for...of: +0.4 to +0.5 ms over the loops of this file at 1,000 nodes (note at the top)
  for (let i = 0; i < candidates.length; i += 1) {
    const [id, pins] = candidates[i]!;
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
      continue;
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

/** A trunk occupies one position, ordered by the centre of its branch span. */
function distribute(faces: Faces, trailing: boolean, down: boolean): void {
  faces.forEach((pins, node) => {
    const box = attachment(node);
    let count = 0;
    // oxlint-disable-next-line typescript/prefer-for-of -- first-call cost of for...of: +0.4 to +0.5 ms over the loops of this file at 1,000 nodes (note at the top)
    for (let i = 0; i < pins.length; i += 1) {
      if (pins[i]!.joined === undefined) {
        count += 1;
      }
    }

    if (count > 1) {
      pins.sort((a, b) => a.cross - b.cross || compare(a.id, b.id));
    }

    const main = down ? (trailing ? box.y1 : box.y0) : trailing ? box.x1 : box.x0;
    const low = down ? box.x0 : box.y0;
    const high = down ? box.x1 : box.y1;
    const length = high - low;
    const step =
      count === 1 ? 0 : Math.min(length / (count + 1), (length - 2 * CORNER) / (count - 1));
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
    const start: Pin = { id: edge.id, end: 'from', other: to.id, ends, cross: down ? to.x : to.y };
    const finish: Pin = {
      id: edge.id,
      end: 'to',
      other: from.id,
      ends,
      cross: down ? from.x : from.y,
    };
    append(backward ? leading : trailing, from, start);
    append(forward ? leading : trailing, to, finish);
    if (spine && Math.abs(a - b) === 1) {
      const low = Math.min(a, b);
      const side = forward ? 1 : backward ? -1 : 0;
      fan(starts, from, low, side, start);
      fan(finishes, to, low, side, finish);
    }

    result.set(edge.id, ends);
  }

  joinFans(starts, finishes);
  distribute(leading, false, down);
  distribute(trailing, true, down);
  return result;
}
