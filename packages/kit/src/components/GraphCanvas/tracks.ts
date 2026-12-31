import type { GraphPoint, GraphSceneGroup } from './engine';
import { LABEL_ROW, type Cut, type Cuts } from './flowFrames';
import { BOLD_CHAR_WIDTH, CHAR_WIDTH, lengthOf } from './geometry';
import type { PlacedNode } from './layout';
import { onLeg, type RouteIndex } from './routeIndex';

/** The room between two lines that would share a track. The rails of a gap stand 8 apart (`rails.ts`). An aisle between two cards is 20 wide, which holds
 * three lines 6 apart or four lines 4 apart. An aisle that needs less is full: at the zoom that shows a large graph, lines 3 apart are one band. A line that
 * gives way keeps the least room from a card and from the border of a frame, too. */
const ROOM = 6;
const LEAST_ROOM = 4;
const SQUEEZED = 2;
/** Two lines on one track read as one line also when one ends this near the start of the other. */
const END_GAP = 8;
/** How far a line gives way, and how far when nothing nearer is free: past a card and its aisle. */
const REACH = 32;
const FAR_REACH = 240;
/** What a port keeps from the corner of its card. */
const CORNER = 8;
/** The shortest last leg, which the arrowhead covers. */
const TIP = 8;
/** A dot's lines meet its circle, not its label room. */
const DOT_REACH = 10;
/** The room of a frame's count, status and control, and of the space between them, beside its name and its second line. */
const NAME_ROOM = 72;
const CELL = 8;
const EPS = 1e-6;
/** Moving the legs of one axis lengthens or shortens those of the other, which then have to be looked at again. Two or three rounds settle every drawing
 * seen; the limit is for lines that find no room. */
const ROUNDS = 4;

/** A routed elbow line. Its points are replaced, never written to. */
export type Wire = {
  readonly from: PlacedNode;
  readonly to: PlacedNode;
  readonly trunk: string | undefined;
  /** What the ink of the line is, where it has one of its own (`inkOf`). */
  readonly ink: string | undefined;
  points: readonly GraphPoint[];
};

type Axis = 'x' | 'y';

/** The legs of one trunk, or of one line, that lie on each other. They move as one. */
type Track = {
  readonly axis: Axis;
  readonly order: number;
  /** The card that every line of the track leaves, or that every line reaches. */
  from: string | undefined;
  to: string | undefined;
  readonly ink: string | undefined;
  at: number;
  low: number;
  high: number;
  /** Pairs: a line, and the number of the point where its leg ends. */
  readonly legs: number[];
  /** The part of a card's face that a leg at a port can use, and what the leg before an arrowhead keeps from the card. */
  least: number;
  most: number;
  /** The cards whose faces it meets. */
  leaves: string | undefined;
  reaches: string | undefined;
  waits: boolean;
  /** Pairs, one for each corner: where it stands along the track, and where the next leg ends across it. Made when first asked for. */
  turns: number[] | undefined;
};

type Place = { readonly at: number; readonly crossings: number };

const across = (axis: Axis): Axis => (axis === 'x' ? 'y' : 'x');

/** Lines of one ink with a common source, or a common target, may share a track: the picture says the same thing. */
function alongside(a: Track, b: Track): boolean {
  return (
    a.low < b.high + END_GAP &&
    b.low < a.high + END_GAP &&
    a !== b &&
    (a.ink !== b.ink ||
      ((a.from === undefined || a.from !== b.from) && (a.to === undefined || a.to !== b.to)))
  );
}

const isFree = ({ leaves, reaches }: Track): boolean =>
  leaves === undefined && reaches === undefined;

/** Keep a leg at a port on the face of its card. */
function meet(track: Track, card: PlacedNode): void {
  const { box, form } = card;
  const middle = card[track.axis];
  const half =
    form === 'dot'
      ? DOT_REACH
      : Math.max(0, (track.axis === 'x' ? box.x1 - box.x0 : box.y1 - box.y0) / 2 - CORNER);
  track.least = Math.max(track.least, Math.min(track.at, middle - half));
  track.most = Math.min(track.most, Math.max(track.at, middle + half));
}

/** The turns of `track` that would cross `other` with the two of them at `at` and `otherAt`. */
function crossings(track: Track, at: number, other: Track, otherAt: number): number {
  const turns = track.turns!;
  let count = 0;
  for (let i = 0; i < turns.length; i += 2) {
    if (
      turns[i]! > other.low &&
      turns[i]! < other.high &&
      (turns[i + 1]! - otherAt) * (at - otherAt) < 0
    ) {
      count += 1;
    }
  }

  return count;
}

/**
 * Set apart the lines that share no end and would lie on one track where they run beside each other.
 *
 * The router takes each line round the cards by itself, so two lines can take the same aisle, and a line can leave a card on the track where another
 * arrives. This gives each its own place: the legs at a card choose first, on the face of that card, then the trunks with the most branches, then edge
 * order. The first keeps its place, and the next takes the nearest free one, on the side where fewer of their turns cross. Two lines stay on one track only
 * where the aisle and the ones around it are full in a live update. The answer is the cuts that would make room for those that stand too close.
 *
 * The result depends only on the routed lines, the cards and the frames, so a partial update, which keeps the routed lines, ends in the same drawing as a full one.
 */
export function separateTracks(
  wires: readonly Wire[],
  obstacles: () => RouteIndex,
  frames: readonly GraphSceneGroup[],
): Cuts {
  const tracks: Track[] = [];
  const trunks = new Map<string, Track[]>();
  const cells = { x: new Map<number, Track[]>(), y: new Map<number, Track[]>() };
  /** The track of each leg. The points of a line have consecutive places, the first of them empty. */
  const owners: Array<Track | undefined> = [];
  const starts: number[] = [];
  /** The room that is missing in the aisles, for each track that found none. */
  const short = { x: new Map<Track, Cut>(), y: new Map<Track, Cut>() };
  let waiting: Track[] = [];

  function put(track: Track): void {
    const key = Math.floor(track.at / CELL);
    const cell = cells[track.axis].get(key);
    if (cell === undefined) {
      cells[track.axis].set(key, [track]);
    } else {
      cell.push(track);
    }
  }

  function wait(track: Track | undefined): void {
    if (track !== undefined && !track.waits) {
      track.waits = true;
      waiting.push(track);
    }
  }

  for (let wire = 0; wire < wires.length; wire += 1) {
    const { trunk, from, to, ink, points } = wires[wire]!;
    // Only the branches of a trunk lie on each other from the start.
    let peers = trunk === undefined ? undefined : trunks.get(trunk);
    if (peers === undefined) {
      peers = [];
      if (trunk !== undefined) {
        trunks.set(trunk, peers);
      }
    }

    starts.push(owners.length);
    owners.push(undefined);
    for (let end = 1; end < points.length; end += 1) {
      const a = points[end - 1]!;
      const b = points[end]!;
      const axis = a.x === b.x ? 'x' : 'y';
      const at = a[axis];
      const p = axis === 'x' ? a.y : a.x;
      const q = axis === 'x' ? b.y : b.x;
      const low = p < q ? p : q;
      const high = p < q ? q : p;
      let track: Track | undefined;
      if (low < high && b[axis] === at) {
        for (const peer of peers) {
          if (peer.axis === axis && peer.at === at && peer.low <= high && low <= peer.high) {
            track = peer;
            break;
          }
        }

        if (track === undefined) {
          track = {
            axis,
            at,
            low,
            high,
            legs: [],
            from: from.id,
            to: to.id,
            ink,
            least: -Infinity,
            most: Infinity,
            leaves: undefined,
            reaches: undefined,
            order: wire,
            waits: false,
            turns: undefined,
          };
          tracks.push(track);
          peers.push(track);
          put(track);
        }

        track.legs.push(wire, end);
        track.low = low < track.low ? low : track.low;
        track.high = high > track.high ? high : track.high;
        track.from = track.from === from.id ? from.id : undefined;
        track.to = track.to === to.id ? to.id : undefined;
        if (end === 1) {
          track.leaves = from.id;
          meet(track, from);
        }

        if (end === points.length - 1) {
          track.reaches = to.id;
          meet(track, to);
        } else if (end === points.length - 2) {
          // Leave the last leg long enough for the arrowhead.
          const tip = points[end + 1]![axis];
          if (at < tip) {
            track.most = Math.min(track.most, Math.max(at, tip - TIP));
          } else {
            track.least = Math.max(track.least, Math.min(at, tip + TIP));
          }
        }
      }

      owners.push(track);
    }
  }

  /** The tracks within `reach` of a place that run beside this one, and of them only those that have their place. */
  function beside(track: Track, at: number, reach: number, placed: boolean): Track[] {
    const found: Track[] = [];
    const map = cells[track.axis];
    const last = Math.floor((at + reach) / CELL);
    for (let key = Math.floor((at - reach) / CELL); key <= last; key += 1) {
      const cell = map.get(key);
      if (cell !== undefined) {
        // oxlint-disable-next-line typescript/prefer-for-of -- the most steps of any loop here: 150,000 in an update of 1,000 nodes
        for (let i = 0; i < cell.length; i += 1) {
          const other = cell[i]!;
          if (
            other.at - at < reach &&
            at - other.at < reach &&
            !(placed && other.waits) &&
            alongside(track, other)
          ) {
            found.push(other);
          }
        }
      }
    }

    return found;
  }

  function measure(track: Track): void {
    const { axis, legs } = track;
    const along = across(axis);
    const turns: number[] = [];
    track.turns = turns;
    track.low = Infinity;
    track.high = -Infinity;
    for (let i = 0; i < legs.length; i += 2) {
      const { points } = wires[legs[i]!]!;
      const end = legs[i + 1]!;
      for (let side = 0; side < 2; side += 1) {
        const main = points[end - 1 + side]![along];
        const next = points[end - 2 + 3 * side];
        track.low = main < track.low ? main : track.low;
        track.high = main > track.high ? main : track.high;
        if (next !== undefined) {
          turns.push(main, next[axis]);
        }
      }
    }
  }

  /** The nearest place on either side that has room among the other tracks and is clear of the cards and of the borders and names of frames, whichever has fewer crossings. */
  function place(
    track: Track,
    origin: number,
    rooms: readonly number[],
    reach: number,
  ): Place | undefined {
    const { axis, low, high, turns } = track;
    const upright = axis === 'x';
    let least = Math.max(track.least, origin - reach);
    let most = Math.min(track.most, origin + reach);
    const near = Math.min(least, track.at);
    const far = Math.max(most, track.at);
    const others = beside(track, origin, reach + ROOM, true);
    for (const other of others) {
      if (other.turns === undefined) {
        measure(other);
      }
    }

    // Pairs: the start and the end of each stretch that is taken.
    const taken: number[] = [];
    const cards: PlacedNode[] = [];
    onLeg(
      obstacles(),
      upright ? { x: near, y: low } : { x: low, y: near },
      upright ? { x: far, y: high } : { x: high, y: far },
      cards,
    );
    for (const { id, box } of cards) {
      const before = (upright ? box.x0 : box.y0) - LEAST_ROOM;
      const after = (upright ? box.x1 : box.y1) + LEAST_ROOM;
      const start = upright ? box.y0 : box.x0;
      const end = upright ? box.y1 : box.x1;
      if (start < high && end > low && id !== track.leaves && id !== track.reaches) {
        taken.push(before, after);
      }

      // The legs before and after it reach to the new place, and cannot pass a card on the way.
      for (let i = 0; i < turns!.length; i += 2) {
        if (turns![i]! > start - LEAST_ROOM && turns![i]! < end + LEAST_ROOM) {
          if (track.at < after) {
            most = Math.min(most, Math.max(track.at, before));
          }

          if (track.at > before) {
            least = Math.max(least, Math.min(track.at, after));
          }
        }
      }
    }

    for (const { box, label, sublabel, labelAt } of frames) {
      if ((upright ? box.y0 : box.x0) < high && (upright ? box.y1 : box.x1) > low) {
        for (const border of upright ? [box.x0, box.x1] : [box.y0, box.y1]) {
          if (border > least - LEAST_ROOM && border < most + LEAST_ROOM) {
            taken.push(border - LEAST_ROOM, border + LEAST_ROOM);
          }
        }

        const name = Math.min(
          box.x1,
          labelAt.x +
            lengthOf(label) * BOLD_CHAR_WIDTH +
            (sublabel === undefined ? 0 : lengthOf(sublabel) * CHAR_WIDTH) +
            NAME_ROOM,
        );
        if (upright ? low < box.y0 + LABEL_ROW : low < name) {
          taken.push(upright ? box.x0 : box.y0, upright ? name : box.y0 + LABEL_ROW);
        }
      }
    }

    const fixed = taken.length;
    for (const gap of rooms) {
      taken.length = fixed;
      for (const { at } of others) {
        taken.push(at - gap, at + gap);
      }

      let best: Place | undefined;
      for (let side = 0; side < 2; side += 1) {
        let at = origin;
        for (let i = 0; i < taken.length; i += 2) {
          if (at > taken[i]! + EPS && at < taken[i + 1]! - EPS) {
            at = taken[i + side]!;
            i = -2;
          }
        }

        if (at >= least && at <= most) {
          let count = 0;
          for (const other of others) {
            count += crossings(track, at, other, other.at) + crossings(other, other.at, track, at);
          }

          if (
            best === undefined ||
            count < best.crossings ||
            (count === best.crossings && Math.abs(at - origin) < Math.abs(best.at - origin))
          ) {
            best = { at, crossings: count };
          }
        }
      }

      if (best !== undefined) {
        return best;
      }
    }

    return undefined;
  }

  /** Where the track would stand on the other side of the card that it walks round next to a port. */
  function mirrored({ axis, at, legs }: Track): number | undefined {
    let middle: number | undefined;
    for (let i = 0; i < legs.length; i += 2) {
      const { points, from, to } = wires[legs[i]!]!;
      const end = legs[i + 1]!;
      const card = end === points.length - 3 ? to : end === 3 ? from : undefined;
      middle ??= card?.[axis];
      if (card === undefined || middle !== card[axis]) {
        return undefined;
      }
    }

    return 2 * middle! - at;
  }

  function move(track: Track, at: number): void {
    const { axis, legs } = track;
    const cell = cells[axis].get(Math.floor(track.at / CELL))!;
    cell.splice(cell.indexOf(track), 1);
    track.at = at;
    put(track);
    for (let i = 0; i < legs.length; i += 2) {
      const wire = wires[legs[i]!]!;
      const end = legs[i + 1]!;
      const points = wire.points.slice();
      for (let k = end - 1; k <= end; k += 1) {
        points[k] = axis === 'x' ? { x: at, y: points[k]!.y } : { x: points[k]!.x, y: at };
      }

      wire.points = points;
      wait(owners[starts[legs[i]!]! + end - 1]);
      wait(owners[starts[legs[i]!]! + end + 1]);
    }
  }

  // Both of two that read as one wait for a place. Which of them gives way is decided next.
  for (const track of tracks) {
    if (beside(track, track.at, LEAST_ROOM - EPS, false).length > 0) {
      wait(track);
    }
  }

  for (let round = 0; round < 2 * ROUNDS && waiting.length > 0; round += 1) {
    const axis = round % 2 === 0 ? 'x' : 'y';
    const batch = waiting.filter((track) => track.axis === axis);
    waiting = waiting.filter((track) => track.axis !== axis);
    batch.forEach(measure);
    // A leg at a port has only the face of its card to move on, so it chooses first. The trunks with the most branches come next: every branch would cross what is in their way.
    batch.sort(
      (a, b) =>
        Number(isFree(a)) - Number(isFree(b)) ||
        b.legs.length - a.legs.length ||
        a.order - b.order ||
        a.at - b.at ||
        a.low - b.low,
    );
    for (const track of batch) {
      const crowd = beside(track, track.at, LEAST_ROOM - EPS, false);
      let best: Place | undefined;
      if (crowd.length > 0) {
        best = place(track, track.at, [ROOM, LEAST_ROOM], REACH);
        // The other side of the card is as good as this one, if the lines cross less there.
        const mirror = best?.crossings === 0 ? undefined : mirrored(track);
        const other =
          mirror === undefined ? undefined : place(track, mirror, [ROOM, LEAST_ROOM], REACH);
        if (other !== undefined && (best === undefined || other.crossings < best.crossings)) {
          best = other;
        }

        best ??= place(track, track.at, [LEAST_ROOM], FAR_REACH);
        if (best !== undefined) {
          short[axis].delete(track);
        } else if (isFree(track)) {
          short[axis].set(track, { at: track.at, shift: ROOM });
        }

        best ??= place(track, track.at, [SQUEEZED], FAR_REACH);
      }

      track.waits = false;
      if (best === undefined) {
        // No room is left. The line stays, and in the next round those that took the room look for another place.
        crowd.forEach(wait);
      } else if (best.at !== track.at) {
        move(track, best.at);
      }
    }
  }

  return { x: [...short.x.values()], y: [...short.y.values()] };
}
