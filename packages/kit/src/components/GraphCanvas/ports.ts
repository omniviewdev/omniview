import type { GraphPoint, GraphRect } from './engine';
import { lineRadius } from './geometry';
import type { PlacedNode } from './layout';
import { compare } from './model';
import type { RoutingInput } from './route';
import type { GraphEdgeRole } from './types';

const DEFAULT_SPINE: readonly GraphEdgeRole[] = ['hierarchy', 'flow'];
const CORNER = 8;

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

/** An edge can belong to one trunk. Prefer the wider fan, then fan-out, then id. */
function joinFans(fans: ReadonlyMap<string, Pin[]>): void {
  const candidates = [...fans].filter(([, pins]) => pins.length > 1);
  candidates.sort(([a, left], [b, right]) => right.length - left.length || compare(a, b));
  for (const [id, pins] of candidates) {
    let leader: Pin | undefined;
    let distinct = false;
    let low = Infinity;
    let high = -Infinity;
    for (const pin of pins) {
      if (pin.ends.trunk !== undefined) {
        continue;
      }

      distinct ||= leader !== undefined && pin.other !== leader.other;
      if (leader === undefined || compare(pin.id, leader.id) < 0) {
        leader = pin;
      }

      low = Math.min(low, pin.cross);
      high = Math.max(high, pin.cross);
    }

    // Several connections to the same neighbour do not make a branch.
    if (leader === undefined || !distinct) {
      continue;
    }

    leader.cross = (low + high) / 2;
    for (const pin of pins) {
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
  for (const [node, pins] of faces) {
    const box = attachment(node);
    let count = 0;
    for (const pin of pins) {
      if (pin.joined === undefined) {
        count += 1;
      }
    }

    if (count > 1) {
      pins.sort((a, b) => a.cross - b.cross || compare(a.id, b.id));
    }

    const main = down ? (trailing ? box.y1 : box.y0) : (trailing ? box.x1 : box.x0);
    const low = down ? box.x0 : box.y0;
    const high = down ? box.x1 : box.y1;
    const length = high - low;
    const step = count === 1 ? 0 : Math.min(length / (count + 1), (length - 2 * CORNER) / (count - 1));
    let cross = (low + high - (count - 1) * step) / 2;
    for (const pin of pins) {
      if (pin.joined === undefined) {
        pin.ends[pin.end] = down ? { x: cross, y: main } : { x: main, y: cross };
        cross += step;
      }
    }

    if (count < pins.length) {
      for (const pin of pins) {
        if (pin.joined !== undefined) {
          pin.ends[pin.end] = pin.joined.ends[pin.end];
        }
      }
    }
  }
}

/** Packed islands can reverse the physical direction of a rank gap. Touching
 * or overlapping main-axis extents and same-rank curves use both trailing faces. */
export function ports({ edges, byId, flow, options }: RoutingInput): ReadonlyMap<string, Ports> {
  const down = options.direction === 'down';
  const roles = options.spine ?? DEFAULT_SPINE;
  const leading: Faces = new Map();
  const trailing: Faces = new Map();
  const fans = new Map<string, Pin[]>();
  const result = new Map<string, Ports>();
  for (const edge of edges) {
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
    const finish: Pin = { id: edge.id, end: 'to', other: from.id, ends, cross: down ? from.x : from.y };
    append(backward ? leading : trailing, from, start);
    append(forward ? leading : trailing, to, finish);
    if (spine && Math.abs(a - b) === 1) {
      const gap = `${Math.min(a, b)}:${forward ? 1 : backward ? -1 : 0}:`;
      append(fans, `from:${gap}${from.id}`, start);
      append(fans, `to:${gap}${to.id}`, finish);
    }

    result.set(edge.id, ends);
  }

  joinFans(fans);
  distribute(leading, false, down);
  distribute(trailing, true, down);
  return result;
}
