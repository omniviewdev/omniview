import { NODE_GAP } from './contours';
import type { GraphPoint, GraphRect } from './engine';
import { FRAME_GAP, FRAME_PAD, LABEL_ROW, RANK_GAP, reservedBox } from './flowFrames';
import type { FlowOptions } from './layout';
import type { SteadyHole } from './steady';
import { enclose, obstruction, occupy, outside, type Axes, type Frame } from './steadyFrames';
import type { CanvasNode } from './types';

export type Slot = GraphPoint & { readonly id: string; readonly box: GraphRect };

type Band = {
  readonly rank: number;
  readonly rows: Set<number>;
  readonly tails: Map<string, Slot>;
  readonly holes: Map<string, Set<SteadyHole>>;
  readonly members: Slot[];
  start: number;
  end: number;
  /** A survivor was recorded after the members that follow it in the reading order: see `order`. */
  late: boolean;
  last?: Slot;
};

type Extent = { start: number; end: number; main: number };

export function footprint({ x, y }: GraphPoint, box: GraphRect): GraphRect {
  return { x0: x + box.x0, y0: y + box.y0, x1: x + box.x1, y1: y + box.y1 };
}

/** Look through not-yet-drawn frames to the nearest actual enclosure. Include every
 * new border and heading in the footprint tested against that enclosure's contents. */
function room(frame: Frame, axis: Axes, size: GraphRect) {
  let host = frame;
  while (host.box === undefined && host.parent !== undefined) {
    host = host.parent;
  }

  const levels = frame.depth - host.depth;
  const outer = levels === 0 ? size : outside(size, levels);
  const { box } = host;
  const leading = FRAME_PAD + (axis.main === 'y' ? LABEL_ROW : 0);
  const near = FRAME_PAD + (axis.cross === 'y' ? LABEL_ROW : 0);
  return {
    host,
    outer,
    gap: levels === 0 ? NODE_GAP : FRAME_GAP,
    start: box === undefined ? -Infinity : box[axis.start] + leading - outer[axis.start],
    end: box === undefined ? Infinity : box[axis.end] - FRAME_PAD - outer[axis.end],
    low: box === undefined ? -Infinity : box[axis.low] + near - outer[axis.low],
    high: box === undefined ? Infinity : box[axis.high] - FRAME_PAD - outer[axis.high],
  };
}

/** Physical rows, sibling tails and holes are local to a frame and a logical rank. The
 * global envelope is for routing and for extending the axis, never a collision test. */
export function steadySlots(axis: Axes, docked: FlowOptions['docked']) {
  const slots = new Map<string, Slot>();
  const tables = new Map<Frame, Map<number, Band>>();
  const furthest = new Map<Frame, Band>();
  const bands: Band[] = [];
  const extents = new Map<number, Extent>();
  let far = -Infinity;

  function bandFor(frame: Frame, rank: number): Band {
    let table = tables.get(frame);
    if (table === undefined) {
      table = new Map();
      tables.set(frame, table);
    }

    let band = table.get(rank);
    if (band === undefined) {
      band = {
        rank,
        rows: new Set(),
        tails: new Map(),
        holes: new Map(),
        members: [],
        start: Infinity,
        end: -Infinity,
        late: false,
      };
      bands.push(band);
      table.set(rank, band);
    }

    return band;
  }

  const physical = (a: GraphPoint, b: GraphPoint) =>
    a[axis.main] - b[axis.main] || a[axis.cross] - b[axis.cross];

  /** Make the band of a card that is recorded later, so that the bands of one rank read in the order of the cards that were drawn first. */
  function touch(frame: Frame, rank: number): void {
    bandFor(frame, rank);
  }

  /** `late`: a survivor that is recorded after cards that read after it. */
  function record(
    frame: Frame,
    rank: number,
    parent: string | undefined,
    slot: Slot,
    late = false,
  ): void {
    const { id, box } = slot;
    slots.set(id, slot);
    occupy(frame, axis, slot, box);
    const band = bandFor(frame, rank);
    if (late) {
      band.late = true;
    }

    band.rows.add(slot[axis.main]);
    band.members.push(slot);
    if (band.last === undefined || physical(band.last, slot) < 0) {
      band.last = slot;
    }

    if (parent !== undefined) {
      const tail = band.tails.get(parent);
      if (tail === undefined || physical(tail, slot) < 0) {
        band.tails.set(parent, slot);
      }
    }

    // Every survivor passes through here on every update, and the first update is cold: compare instead of calling Math.min and Math.max.
    const start = box[axis.start];
    const end = box[axis.end];
    if (start < band.start) {
      band.start = start;
    }

    if (end > band.end) {
      band.end = end;
    }

    if ((furthest.get(frame)?.rank ?? -1) < rank) {
      furthest.set(frame, band);
    }

    const extent = extents.get(rank);
    const main = slot[axis.main];
    if (extent === undefined) {
      extents.set(rank, { start, end, main });
    } else {
      if (start < extent.start) {
        extent.start = start;
      }

      if (end > extent.end) {
        extent.end = end;
      }

      if (main < extent.main) {
        extent.main = main;
      }
    }

    if (end > far) {
      far = end;
    }
  }

  function remember(frame: Frame, hole: SteadyHole): void {
    const band = bandFor(frame, hole.rank);
    band.rows.add(hole[axis.main]);
    if (hole.parent !== undefined) {
      const family = band.holes.get(hole.parent);
      if (family === undefined) {
        band.holes.set(hole.parent, new Set([hole]));
      } else {
        family.add(hole);
      }
    }
  }

  function place(
    frame: Frame,
    node: CanvasNode,
    rank: number,
    parent: string | undefined,
    home: SteadyHole | undefined,
    closing: GraphRect | undefined,
  ): Slot | undefined {
    const { id } = node;
    const size = reservedBox(node, docked?.get(id)?.length ?? 0);
    const { host, outer, gap, start, end, low, high } = room(frame, axis, size);
    const point = (main: number, cross: number) =>
      axis.main === 'y' ? { x: cross, y: main } : { x: main, y: cross };
    const occupied = (at: GraphPoint) => obstruction(host, axis, footprint(at, outer), gap);
    function commit(at: GraphPoint): Slot | undefined {
      const box = footprint(at, size);
      return enclose(frame, axis, box) ? { id, x: at.x, y: at.y, box } : undefined;
    }

    if (closing !== undefined) {
      const at = { x: closing.x0 - size.x0, y: closing.y0 - size.y0 };
      return obstruction(host, axis, footprint(at, outer), FRAME_GAP) === undefined
        ? commit(at)
        : undefined;
    }

    if (home !== undefined && home.groupId === frame.group?.id && occupied(home) === undefined) {
      const restored = commit(home);
      if (restored !== undefined) {
        return restored;
      }
    }

    const band = bandFor(frame, rank);
    const vacancies = parent === undefined ? undefined : band.holes.get(parent);
    if (vacancies !== undefined) {
      for (const hole of vacancies) {
        if (occupied(hole) === undefined) {
          const replacement = commit(hole);
          if (replacement !== undefined) {
            vacancies.delete(hole);
            return replacement;
          }
        }
      }
    }

    const tail = parent === undefined ? band.last : band.tails.get(parent);
    const owner = parent === undefined ? undefined : slots.get(parent);
    const after = tail === undefined ? undefined : tail.box[axis.high] + NODE_GAP - size[axis.low];
    if (
      tail !== undefined &&
      after !== undefined &&
      after <= high &&
      tail[axis.main] >= start &&
      tail[axis.main] <= end
    ) {
      const at = point(tail[axis.main], after);
      if (occupied(at) === undefined) {
        return commit(at);
      }
    }

    // A previously empty rank takes the common line where possible. A packed island
    // with its own origin extends from its local predecessor rather than another shelf.
    let rows: Iterable<number> = band.rows;
    if (band.rows.size === 0) {
      const aligned = extents.get(rank)?.main;
      let earlier = furthest.get(frame);
      let later: Band | undefined;
      if (earlier !== undefined && earlier.rank > rank) {
        earlier = undefined;
        for (const other of tables.get(frame)!.values()) {
          if (other.last === undefined) {
            continue;
          }

          if (other.rank < rank && (earlier === undefined || earlier.rank < other.rank)) {
            earlier = other;
          } else if (other.rank > rank && (later === undefined || later.rank > other.rank)) {
            later = other;
          }
        }
      }

      let main: number;
      if (
        aligned !== undefined &&
        aligned > (earlier?.end ?? -Infinity) &&
        aligned < (later?.start ?? Infinity) &&
        ((aligned >= start && aligned <= end) ||
          (frame.group?.arrange === 'aligned' && !frame.pinned))
      ) {
        main = aligned;
      } else if (earlier !== undefined && later !== undefined) {
        main = (earlier.end + later.start) / 2;
      } else if (earlier !== undefined) {
        main = earlier.end + RANK_GAP - size[axis.start];
      } else if (later !== undefined && !frame.pinned) {
        main = later.start - RANK_GAP - size[axis.end];
      } else if (Number.isFinite(start)) {
        main = start;
      } else {
        main = (Number.isFinite(far) ? far + RANK_GAP : 0) - outer[axis.start];
      }

      rows = [main];
    }

    const target = parent === undefined ? after : (owner?.[axis.cross] ?? tail?.[axis.cross]);
    const preferred = target ?? (Number.isFinite(low) ? low : -outer[axis.low]);
    // Skip directly to the far side of each hit. No fixed step can find all slots
    // between unequal footprints, especially where wrapped rows have different depths.
    function clear(
      main: number,
      cross: number,
      sign: 1 | -1,
      limit: number,
    ): GraphPoint | undefined {
      while (sign > 0 ? cross <= limit : cross >= limit) {
        const at = point(main, cross);
        const hit = occupied(at);
        if (hit === undefined) {
          return at;
        }

        cross =
          sign > 0
            ? hit[axis.high] + gap - outer[axis.low]
            : hit[axis.low] - gap - outer[axis.high];
      }

      return undefined;
    }

    let best: GraphPoint | undefined;
    let distance = Infinity;
    if (low <= high) {
      const origin = Math.min(high, Math.max(low, preferred));
      for (const main of rows) {
        if (main < start || main > end) {
          continue;
        }

        const depth = tail === undefined ? 0 : Math.abs(main - tail[axis.main]);
        if (depth >= distance) {
          continue;
        }

        for (const sign of [1, -1] as const) {
          const at = clear(main, origin, sign, sign > 0 ? high : low);
          if (at !== undefined) {
            const cost = depth + Math.abs(at[axis.cross] - preferred);
            if (cost < distance) {
              best = at;
              distance = cost;
            }

            if (at[axis.cross] === origin || parent === undefined) {
              break;
            }
          }
        }
      }
    }

    if (best !== undefined) {
      return commit(best);
    }

    // A blocked extension must not prevent trying the other side. The entire enlarged
    // rectangle, not just the cut through the new member's row, must fit at every level.
    for (const main of rows) {
      for (const sign of [1, -1] as const) {
        const origin =
          sign > 0
            ? Math.max(low, after ?? Math.min(high, preferred))
            : Math.min(high, Math.max(low, preferred));
        const at = clear(main, origin, sign, sign * Infinity);
        if (at !== undefined) {
          const grown = commit(at);
          if (grown !== undefined) {
            return grown;
          }
        }
      }
    }

    return undefined;
  }

  /** Keep the old preorder even when a descendant inherited a wrapped ancestor's row.
   * Only new members take physical insertion points within that reading order. */
  function order(before: ReadonlyMap<string, GraphPoint>): string[] {
    const result: string[] = [];
    let positions: Map<string, number> | undefined;
    bands.sort((a, b) => a.rank - b.rank);
    for (const band of bands) {
      let { members } = band;
      if (band.late) {
        // Checking a survivor, or placing it again, records it after its peers. The survivors read as they did, and the cards that are new after them.
        const known = (positions ??= new Map(
          Array.from(before.keys(), (id, position) => [id, position]),
        ));
        members = [
          ...members
            .filter(({ id }) => before.has(id))
            .sort((a, b) => known.get(a.id)! - known.get(b.id)!),
          ...members.filter(({ id }) => !before.has(id)),
        ];
      }

      if (members.length > 1 && !before.has(members[members.length - 1]!.id)) {
        let old = 0;
        for (const slot of [...members].sort(physical)) {
          result.push(before.has(slot.id) ? members[old++]!.id : slot.id);
        }
      } else {
        for (const slot of members) {
          result.push(slot.id);
        }
      }
    }

    return result;
  }

  return { slots, extents, remember, touch, record, place, order };
}
