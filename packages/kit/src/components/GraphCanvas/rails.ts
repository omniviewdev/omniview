import type { Span } from './contours';
import type { GraphPoint } from './engine';
import { compare } from './model';
import type { Ports } from './ports';
import type { RoutingInput } from './route';

const TRACK = 8;
const CLEARANCE = 12;

type Opening = { readonly next: number | undefined; readonly low: number; readonly high: number };
type Link = {
  readonly from: string;
  readonly to: string;
  readonly fromRank: number;
  readonly toRank: number;
  readonly fromGap: number;
  readonly toGap: number;
  readonly ends: Ports;
  readonly corridor: readonly GraphPoint[] | undefined;
};

export type Rails = {
  /** Main coordinates in edge order: one turn across the gap, or one at either end of a corridor. */
  readonly byEdge: ReadonlyMap<string, readonly number[]>;
  /** Required absolute width, keyed by the preceding occupied rank. */
  readonly gaps: ReadonlyMap<number, number>;
  /** Current non-loop edges whose routes need drawing again, including curves with new ports. */
  readonly dirty: ReadonlySet<string>;
  readonly down: boolean;
  readonly openings: ReadonlyMap<number, Opening>;
  readonly links: ReadonlyMap<string, Link>;
};

function samePoint(a: GraphPoint, b: GraphPoint): boolean {
  return a.x === b.x && a.y === b.y;
}

function sameCorridor(a: Link['corridor'], b: Link['corridor']): boolean {
  if (a === b) {
    return true;
  }

  if (a === undefined || a.length !== b?.length) {
    return false;
  }

  for (let i = 0; i < a.length; i += 1) {
    if (!samePoint(a[i]!, b[i]!)) {
      return false;
    }
  }

  return true;
}

function invalidate(touched: Set<number>, link: Link): void {
  if (link.ends.spine) {
    touched.add(link.fromGap);
    touched.add(link.toGap);
  }
}

/** Invalidate the old owners as well as the new ones: a deletion can free a
 * track, and a new occupied tier can split a formerly single gap in two. */
function index(
  input: RoutingInput,
  ports: ReadonlyMap<string, Ports>,
  previous: Rails | undefined,
  changed: ReadonlySet<string> | undefined,
) {
  const { bands, rank, corridors } = input.flow;
  const openings = new Map<number, Opening>();
  const before = new Map<number, number>();
  const touched = new Set<number>();
  function open(after: number, next: number | undefined, low: number, high: number) {
    const old = previous?.openings.get(after);
    if (old !== undefined && old.next === next && old.low === low && old.high === high) {
      openings.set(after, old);
    } else {
      openings.set(after, { next, low, high });
      touched.add(after);
    }
  }

  for (let i = 1; i < bands.length; i += 1) {
    const a = bands[i - 1]!;
    const b = bands[i]!;
    open(a.rank, b.rank, a.end, b.start);
    before.set(b.rank, a.rank);
  }

  const links = new Map<string, Link>();
  const dirty = new Set<string>();
  for (const { id, from, to } of input.edges) {
    const ends = ports.get(id);
    if (ends === undefined) {
      continue;
    }

    const fromRank = rank.get(from)!;
    const toRank = rank.get(to)!;
    // A live spine link can join two survivors in the final band. Their trailing
    // faces open onto free space until another band arrives, not onto a new rank.
    if (ends.spine && fromRank === toRank && !openings.has(fromRank)) {
      open(fromRank, undefined, bands[bands.length - 1]!.end, Infinity);
    }

    const fromGap = ends.spine && fromRank > toRank ? before.get(fromRank)! : fromRank;
    const toGap = ends.spine && toRank > fromRank ? before.get(toRank)! : toRank;
    const corridor = corridors.get(id);
    const old = previous?.links.get(id);
    if (
      old !== undefined &&
      !changed?.has(from) &&
      !changed?.has(to) &&
      old.from === from &&
      old.to === to &&
      old.fromRank === fromRank &&
      old.toRank === toRank &&
      old.fromGap === fromGap &&
      old.toGap === toGap &&
      old.ends.spine === ends.spine &&
      old.ends.trunk === ends.trunk &&
      samePoint(old.ends.from, ends.from) &&
      samePoint(old.ends.to, ends.to) &&
      sameCorridor(old.corridor, corridor)
    ) {
      links.set(id, old);
      continue;
    }

    const link = { from, to, fromRank, toRank, fromGap, toGap, ends, corridor };
    links.set(id, link);
    dirty.add(id);
    invalidate(touched, link);
    if (old !== undefined) {
      invalidate(touched, old);
    }
  }

  if (previous !== undefined) {
    previous.links.forEach((old, id) => {
      if (!links.has(id)) {
        invalidate(touched, old);
      }
    });
  }

  return { openings, links, dirty, touched };
}

/** One interval per trunk, not per branch. All outputs point into new track
 * arrays, never the previous routing result. */
type Rail = Span & {
  id: string;
  low: number;
  high: number;
  readonly part: number;
  readonly output: number[];
  branches?: number[][];
};

type Batch = { readonly spans: Rail[]; readonly trunks: Map<string, Rail> };

function reserve(
  batch: Batch,
  opening: Opening,
  input: RoutingInput,
  id: string,
  link: Link,
  part: number,
  output: number[],
): void {
  const down = input.options.direction === 'down';
  const { ends, corridor } = link;
  const port = part === 0 ? ends.from : ends.to;
  const other =
    corridor === undefined
      ? ends.to
      : corridor[(part === 0) === link.fromRank < link.toRank ? 0 : corridor.length - 1]!;
  const a = down ? port.x : port.y;
  const b = down ? other.x : other.y;
  let { low, high } = opening;
  if (low >= high) {
    // The union of a packed rank's islands has no common opening. Use the
    // actual facing sides; a turn out of one face is open on the far side.
    const node = input.byId.get(part === 0 ? link.from : link.to)!;
    const main = down ? port.y : port.x;
    const trailing = main > (down ? node.y : node.x);
    if (corridor !== undefined) {
      low = trailing ? main : -Infinity;
      high = trailing ? Infinity : main;
    } else {
      const target = input.byId.get(link.to)!;
      const far = down ? other.y : other.x;
      const bothTrailing = trailing && far > (down ? target.y : target.x);
      low = bothTrailing ? Math.max(main, far) : Math.min(main, far);
      high = bothTrailing ? Infinity : Math.max(main, far);
    }
  }

  const shared = ends.trunk === undefined ? undefined : batch.trunks.get(ends.trunk);
  if (shared !== undefined) {
    shared.first = Math.min(shared.first, a, b);
    shared.last = Math.max(shared.last, a, b);
    shared.low = Math.max(shared.low, low);
    shared.high = Math.min(shared.high, high);
    if (compare(id, shared.id) < 0) {
      shared.id = id;
    }

    (shared.branches ??= []).push(output);
    return;
  }

  const rail = {
    id,
    part,
    output,
    first: Math.min(a, b),
    last: Math.max(a, b),
    low,
    high,
    width: 0,
    offset: 0,
  };
  batch.spans.push(rail);
  if (ends.trunk !== undefined) {
    batch.trunks.set(ends.trunk, rail);
  }
}

/** Give overlapping rails separate tracks, using as many as overlap at one point (the least there can be). Sweep the rails by where they start and give each
 * the lowest track that no rail still under the sweep holds. A rail's track then depends only on the rails it overlaps, directly or through a chain of them, so
 * a change in one part of a gap never moves the tracks of another part: with the track that was freed last, as `packSpans` takes it, the order in which
 * one run of rails ends decides the tracks of every run after it. Returns the width the tracks take, with the same measure `packSpans` has. */
function packRails(spans: readonly Rail[]): number {
  if (spans.length < 2) {
    for (const only of spans) {
      only.offset = 0;
    }

    return 0;
  }

  const starts = spans
    .slice()
    .sort((a, b) => a.first - b.first || compare(a.id, b.id) || a.part - b.part);
  const ends = spans.slice().sort((a, b) => a.last - b.last);
  const held: boolean[] = [];
  let tracks = 0;
  let end = 0;
  for (const span of starts) {
    while (ends[end]!.last < span.first) {
      held[ends[end]!.offset] = false;
      end += 1;
    }

    let track = 0;
    while (held[track] === true) {
      track += 1;
    }

    held[track] = true;
    span.offset = track;
    if (track === tracks) {
      tracks += 1;
    }
  }

  for (const span of starts) {
    span.offset *= TRACK;
  }

  return (tracks - 1) * TRACK;
}

function spread(spans: readonly Rail[], low: number, high: number): number {
  const required = packRails(spans);
  // Live updates cannot move the bands. Keep the rails in the actual opening,
  // but report their full width so an explicit layout can restore track spacing.
  const width = Math.min(required, Math.max(0, high - low - 2 * CLEARANCE));
  const scale = width === required ? 1 : width / required;
  const origin =
    high === Infinity
      ? low + CLEARANCE
      : low === -Infinity
        ? high - CLEARANCE - width
        : (low + high - width) / 2;
  for (const span of spans) {
    const main = origin + span.offset * scale;
    span.output[span.part] = main;
    if (span.branches !== undefined) {
      for (const branch of span.branches) {
        branch[span.part] = main;
      }
    }
  }

  return required + 2 * CLEARANCE;
}

const windowStart = (rail: Rail): number =>
  rail.low === -Infinity ? rail.high - 2 * CLEARANCE : rail.low;
const windowEnd = (rail: Rail): number =>
  rail.high === Infinity ? rail.low + 2 * CLEARANCE : rail.high;

/** Wrapped rows share the band envelope. Packed islands instead share tracks
 * only where their physical openings intersect. Keep one-sided turns local. */
function colour(spans: Rail[], { low, high }: Opening): number {
  if (high > low) {
    return spread(spans, low, high);
  }

  spans.sort((a, b) => windowStart(a) - windowStart(b) || compare(a.id, b.id) || a.part - b.part);

  let needed = 0;
  let first = 0;
  while (first < spans.length) {
    const head = spans[first]!;
    let left = head.low;
    let right = head.high;
    let limit = windowEnd(head);
    let next = first + 1;
    while (next < spans.length && windowStart(spans[next]!) < limit) {
      const span = spans[next]!;
      left = Math.max(left, span.low);
      right = Math.min(right, span.high);
      limit = Math.min(limit, windowEnd(span));
      next += 1;
    }

    const run = first === 0 && next === spans.length ? spans : spans.slice(first, next);
    needed = Math.max(needed, spread(run, left, right));
    first = next;
  }

  return needed;
}

function sameTracks(a: readonly number[], b: readonly number[]): boolean {
  if (a.length !== b.length) {
    return false;
  }

  for (let i = 0; i < a.length; i += 1) {
    if (a[i] !== b[i]) {
      return false;
    }
  }

  return true;
}

/** Recolour only touched gaps. A long edge may take a new turn in one gap
 * without invalidating the unrelated rails at its other end. */
export function rails(
  input: RoutingInput,
  ports: ReadonlyMap<string, Ports>,
  previous?: Rails,
  changed?: ReadonlySet<string>,
): Rails {
  const down = input.options.direction === 'down';
  const prior = previous?.down === down ? previous : undefined;
  const { openings, links, dirty, touched } = index(input, ports, prior, changed);
  const byEdge = new Map<string, readonly number[]>();
  const batches = new Map<number, Batch>();
  // A link that is new or has other ports is dirty already. One that only shares a recoloured gap is
  // dirty if its tracks come out different, and keeps its drawn route if they do not.
  const recoloured: string[] = [];
  links.forEach((link, id) => {
    if (!link.ends.spine) {
      return;
    }

    const from = touched.has(link.fromGap);
    const to = link.corridor !== undefined && touched.has(link.toGap);
    if (!from && !to) {
      byEdge.set(id, prior!.byEdge.get(id)!);
      return;
    }

    if (!dirty.has(id)) {
      recoloured.push(id);
    }

    const output = link.corridor === undefined || (from && to) ? [] : [...prior!.byEdge.get(id)!];
    byEdge.set(id, output);
    for (let part = 0; part < (to ? 2 : 1); part += 1) {
      if (part === 0 && !from) {
        continue;
      }

      const rank = part === 0 ? link.fromGap : link.toGap;
      let batch = batches.get(rank);
      if (batch === undefined) {
        batch = { spans: [], trunks: new Map() };
        batches.set(rank, batch);
      }

      reserve(batch, openings.get(rank)!, input, id, link, part, output);
    }
  });

  const gaps = new Map<number, number>();
  for (const [rank, opening] of openings) {
    const batch = batches.get(rank);
    const width =
      batch === undefined
        ? touched.has(rank)
          ? undefined
          : prior?.gaps.get(rank)
        : colour(batch.spans, opening);
    if (width !== undefined && opening.next !== undefined) {
      gaps.set(rank, width);
    }
  }

  for (const id of recoloured) {
    const before = prior!.byEdge.get(id)!;
    if (sameTracks(before, byEdge.get(id)!)) {
      byEdge.set(id, before);
    } else {
      dirty.add(id);
    }
  }

  return { byEdge, gaps, dirty, down, openings, links };
}
