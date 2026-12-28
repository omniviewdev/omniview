import type { GraphPoint, GraphRect, GraphScenePath } from './engine';
import { unite } from './geometry';
import type { PlacedNode } from './layout';
import { cubicRange } from './path';
import type { Ports } from './ports';
import type { RoutingInput } from './route';
import { CLEARANCE, onCurve, onLeg, type RouteIndex } from './routeIndex';
import type { CanvasEdge } from './types';

type Line = readonly GraphPoint[];

/** How far a painted detour may pass the cards it goes round and its own ends, about two rows of cards. A line that needs more passes behind a card
 * instead: far outside the frames it says nothing, and Fit shrinks the whole drawing to hold it. */
const DETOUR_LIMIT = 120;
/** Where a steep detour has its controls, as a share of the way from each end. */
const STEEP = 1 / 12;

/** Only a detour needs a record of the other paths it tested. */
export type Probes = readonly Line[];

function firstBlockedLeg(index: RouteIndex, points: Line): number | undefined {
  let a = points[0]!;
  for (let i = 1; i < points.length; i += 1) {
    const b = points[i]!;
    if (onLeg(index, a, b) !== undefined) {
      return i;
    }

    a = b;
  }

  return undefined;
}

/** Query just the old and new footprints of moved nodes. A former obstruction
 * matters even when its replacement is nowhere near the drawn line. */
export function obstructionChanged(
  changes: RouteIndex,
  edge: CanvasEdge,
  path: GraphScenePath,
  probes: Probes | undefined,
): boolean {
  const isElbow = path.kind === 'elbow';
  if (probes === undefined) {
    return isElbow
      ? firstBlockedLeg(changes, path.points) !== undefined
      : onCurve(changes, path.points, edge.from, edge.to, 'any') !== undefined;
  }

  for (const line of probes) {
    if (
      isElbow
        ? firstBlockedLeg(changes, line) !== undefined
        : onCurve(changes, line, edge.from, edge.to, 'any') !== undefined
    ) {
      return true;
    }
  }

  return false;
}

function point(down: boolean, main: number, cross: number): GraphPoint {
  return down ? { x: cross, y: main } : { x: main, y: cross };
}

/** Drop a redundant stop or a retraced part of a straight leg. */
export function append(points: GraphPoint[], next: GraphPoint): void {
  const last = points[points.length - 1]!;
  if (last.x === next.x && last.y === next.y) {
    return;
  }

  const before = points[points.length - 2];
  if (
    before !== undefined &&
    ((before.x === last.x && last.x === next.x) || (before.y === last.y && last.y === next.y))
  ) {
    points.pop();
    if (before.x === next.x && before.y === next.y) {
      return;
    }
  }

  points.push(next);
}

/** Wrapped rows usually share an aisle alongside the card. Take it once for
 * the whole run, rather than weaving in and out at every intervening row. */
function aisle(
  index: RouteIndex,
  a: GraphPoint,
  b: GraphPoint,
  box: GraphRect,
  down: boolean,
  trials: Line[],
  result: GraphPoint[],
): boolean {
  const low = (down ? box.x0 : box.y0) - CLEARANCE;
  const high = (down ? box.x1 : box.y1) + CLEARANCE;
  const nearLow = (down ? a.x : a.y) <= (low + high) / 2;
  for (let i = 0; i < 2; i += 1) {
    const cross = nearLow === (i === 0) ? low : high;
    const first = point(down, down ? a.y : a.x, cross);
    const second = point(down, down ? b.y : b.x, cross);
    const candidate = [a, first, second, b];
    trials.push(candidate);
    if (firstBlockedLeg(index, candidate) === undefined) {
      append(result, first);
      append(result, second);
      append(result, b);
      return true;
    }
  }

  return false;
}

/** An island can put a box over a rail or even over a turn. Excise each stretch
 * inside a padded rectangle and walk its shorter perimeter from entry to exit.
 * The padded interiors are disjoint, so a repair cannot introduce a new hit. */
function repair(
  index: RouteIndex,
  raw: Line,
  firstBlocked: number,
  pins: Ports,
  from: PlacedNode,
  to: PlacedNode,
  down: boolean,
  trials: Line[],
): Line {
  const result = [pins.from, raw[0]!];
  const hits: PlacedNode[] = [];
  let entry: GraphPoint | undefined;
  for (let i = 1; i < raw.length; i += 1) {
    const a = raw[i - 1]!;
    const b = raw[i]!;
    if (a.x === b.x && a.y === b.y) {
      continue;
    }

    // The prefix is already clear. Only an end leg can take an aisle instead
    // of collecting all its crossings, so query the other legs just once.
    const end = i === 1 ? from : i === raw.length - 1 ? to : undefined;
    const canUseAisle = end !== undefined && entry === undefined;
    if (i < firstBlocked || (i > firstBlocked && canUseAisle && onLeg(index, a, b) === undefined)) {
      append(result, b);
      continue;
    }

    if (canUseAisle && aisle(index, a, b, end.box, down, trials, result)) {
      continue;
    }

    const alongX = a.y === b.y;
    const forward = alongX ? b.x > a.x : b.y > a.y;
    hits.length = 0;
    onLeg(index, a, b, hits);
    if (hits.length > 1) {
      const axis = alongX ? 'x' : 'y';
      hits.sort((u, v) => (forward ? u[axis] - v[axis] : v[axis] - u[axis]));
    }

    for (const { box } of hits) {
      const x0 = box.x0 - CLEARANCE;
      const y0 = box.y0 - CLEARANCE;
      const x1 = box.x1 + CLEARANCE;
      const y1 = box.y1 + CLEARANCE;
      if (entry === undefined) {
        entry = alongX ? { x: forward ? x0 : x1, y: a.y } : { x: a.x, y: forward ? y0 : y1 };
        append(result, entry);
      }

      if (b.x > x0 && b.x < x1 && b.y > y0 && b.y < y1) {
        // Keep the entry across a bend inside the same box.
        continue;
      }

      const exit = alongX ? { x: forward ? x1 : x0, y: b.y } : { x: b.x, y: forward ? y1 : y0 };
      const verticalFace = entry.x === x0 || entry.x === x1;
      if (verticalFace !== alongX) {
        append(result, verticalFace ? { x: entry.x, y: exit.y } : { x: exit.x, y: entry.y });
      } else if (alongX && entry.x !== exit.x) {
        const y = entry.y + exit.y <= y0 + y1 ? y0 : y1;
        append(result, { x: entry.x, y });
        append(result, { x: exit.x, y });
      } else if (!alongX && entry.y !== exit.y) {
        const x = entry.x + exit.x <= x0 + x1 ? x0 : x1;
        append(result, { x, y: entry.y });
        append(result, { x, y: exit.y });
      }

      append(result, exit);
      entry = undefined;
    }

    if (hits.length === 0 || entry === undefined) {
      append(result, b);
    }
  }

  append(result, pins.to);
  return result;
}

/** The stub starts at the footprint face, which a dot's visible port can
 * undercut, so that the check clears the node's own label space. */
function stub({ box }: PlacedNode, trailing: boolean, down: boolean): number {
  return trailing ? (down ? box.y1 : box.x1) + CLEARANCE : (down ? box.y0 : box.x0) - CLEARANCE;
}

/** Tracks are in edge order. The reserved cross coordinate runs straight
 * between the two gap rails, in either direction, over all intervening ranks. */
export function elbow(
  input: RoutingInput,
  edge: CanvasEdge,
  pins: Ports,
  tracks: readonly number[],
  index: RouteIndex,
  probes: Map<string, Probes>,
): Line {
  const down = input.options.direction === 'down';
  const main = down ? 'y' : 'x';
  const cross = down ? 'x' : 'y';
  const from = input.byId.get(edge.from)!;
  const to = input.byId.get(edge.to)!;
  const out = stub(from, pins.from[main] > from[main], down);
  const into = stub(to, pins.to[main] > to[main], down);
  const start = tracks[0]!;
  const end = tracks[tracks.length - 1]!;
  const departure = point(down, out, pins.from[cross]);
  const first = point(down, start, pins.from[cross]);
  const last = point(down, end, pins.to[cross]);
  const arrival = point(down, into, pins.to[cross]);
  const outside = input.flow.corridors.get(edge.id)?.[0]?.[cross];
  const points =
    outside === undefined
      ? [departure, first, last, arrival]
      : [departure, first, point(down, start, outside), point(down, end, outside), last, arrival];
  const firstBlocked = firstBlockedLeg(index, points);
  if (firstBlocked !== undefined) {
    const trials = [points];
    probes.set(edge.id, trials);

    return repair(index, points, firstBlocked, pins, from, to, down, trials);
  }

  // The short perpendicular port stubs only matter to obstacle queries.
  if (outside === undefined && pins.from[cross] === pins.to[cross]) {
    points.length = 2;
  }

  points[0] = pins.from;
  points[points.length - 1] = pins.to;
  return points;
}

/** Both controls share a track. Solve for its cross coordinate at the point
 * where the curve must clear a face, rather than shifting a whole long link. */
function trackAt(t: number, face: number, u: number, v: number): number {
  const s = 1 - t;
  return (face - s * s * s * u - t * t * t * v) / (3 * s * t);
}

/** The curve parameter at which a steep detour has gone `share` of the way along the main axis. Its controls are not at thirds, so the two differ. */
function steepAt(share: number): number {
  let low = 0;
  let high = 1;
  for (let i = 0; i < 20; i += 1) {
    const t = (low + high) / 2;
    const s = 1 - t;
    if (3 * s * t * (s * STEEP + t * (1 - STEEP)) + t * t * t < share) {
      low = t;
    } else {
      high = t;
    }
  }

  return (low + high) / 2;
}

/** Whether the painted curve, not its controls, stays within the limit of `low` and `high`. */
function contained(points: Line, axis: 'x' | 'y', low: number, high: number): boolean {
  const [least, most] = cubicRange(
    points[0]![axis],
    points[1]![axis],
    points[2]![axis],
    points[3]![axis],
  );
  return least >= low - DETOUR_LIMIT && most <= high + DETOUR_LIMIT;
}

/** Face opposite ports with a cubic, or bow out of two trailing ports. Try a
 * single clear track past the first obstruction, nearer side before farther. A
 * card close to one end of a long line puts that track many times further out
 * than the card. Then leave both ends more steeply, which goes round the same
 * card from a nearer track. */
export function curve(
  input: RoutingInput,
  edge: CanvasEdge,
  pins: Ports,
  index: RouteIndex,
  probes: Map<string, Probes>,
): Line {
  const down = input.options.direction === 'down';
  const main = down ? 'y' : 'x';
  const cross = down ? 'x' : 'y';
  const a = pins.from[main];
  const b = pins.to[main];
  const u = pins.from[cross];
  const v = pins.to[cross];
  const from = input.byId.get(edge.from)!;
  const to = input.byId.get(edge.to)!;
  const bow = a > from[main] && b > to[main];
  const outer = Math.max(a, b);
  const control = bow ? outer + Math.min(48, Math.max(24, Math.abs(v - u) / 4)) : (a + b) / 2;
  const points = [pins.from, point(down, control, u), point(down, control, v), pins.to];

  // Two rows of the same rank can put one trailing port directly behind the
  // other card. In that case the card itself needs the sideways detour.
  let wrapped: PlacedNode | undefined;
  let separation = 0;
  if (bow && a !== b) {
    const front = a > b ? from : to;
    const rear = a > b ? v : u;
    separation = (down ? front.box.y0 : front.box.x0) - Math.min(a, b);
    if (
      separation > 0 &&
      rear >= (down ? front.box.x0 : front.box.y0) &&
      rear <= (down ? front.box.x1 : front.box.y1)
    ) {
      wrapped = front;
    }
  }

  const hit = wrapped ?? onCurve(index, points, edge.from, edge.to);
  if (hit === undefined) {
    return points;
  }

  const trials: Line[] = [points];
  probes.set(edge.id, trials);
  // A row of siblings can fill both sides of the first obstruction. Each
  // failed attempt widens the span to the blocker it found, until a track
  // clears the whole span or no new card joins it.
  let span = hit.box;
  let grown = span;
  const blocked = (attempt: Line): boolean => {
    trials.push(attempt);
    const blocker = onCurve(index, attempt, edge.from, edge.to);
    if (blocker !== undefined) {
      grown = unite(grown, blocker.box);
    }

    return blocker !== undefined;
  };

  for (;;) {
    const near = down ? span.y0 : span.x0;
    const far = down ? span.y1 : span.x1;
    if (bow && wrapped === undefined) {
      for (let i = 0; i < 2; i += 1) {
        const track =
          i === 0
            ? near - CLEARANCE
            : Math.max(control + CLEARANCE, outer + 2 * (far + CLEARANCE - outer));
        if (track > outer) {
          const attempt = [pins.from, point(down, track, u), point(down, track, v), pins.to];
          if (contained(attempt, main, near, Math.max(far, outer)) && !blocked(attempt)) {
            return attempt;
          }
        }
      }
    } else {
      // Controls at thirds make main position linear in t. For a wrapped
      // return, leave the rear slowly and swing out past the front port first.
      const run = Math.abs(b - a);
      let first: number;
      let second: number;
      let enter: number;
      let exit: number;
      if (wrapped !== undefined) {
        const turn = Math.min(a, b) + separation / 4;
        const reach = outer + run / 2;
        first = a < b ? turn : reach;
        second = a < b ? reach : turn;
        enter = Math.min(0.25, Math.sqrt(separation / (8 * run)));
        exit = 1 - enter;
      } else {
        const step = (b - a) / 3;
        first = a + step;
        second = b - step;
        enter = Math.max(1 / 8, Math.min(7 / 8, (a < b ? near - a : a - far) / run));
        exit = Math.max(1 / 8, Math.min(7 / 8, (a < b ? far - a : a - near) / run));
      }

      const low = (down ? span.x0 : span.y0) - CLEARANCE;
      const high = (down ? span.x1 : span.y1) + CLEARANCE;
      const nearLow = u + v <= low + high;
      for (let i = 0; i < (wrapped === undefined ? 4 : 2); i += 1) {
        if (i === 2) {
          first = a + (b - a) * STEEP;
          second = b - (b - a) * STEEP;
          enter = steepAt(enter);
          exit = steepAt(exit);
        }

        const useLow = nearLow === (i % 2 === 0);
        const face = useLow ? low : high;
        const atEntry = trackAt(enter, face, u, v);
        const atExit = exit === enter ? atEntry : trackAt(exit, face, u, v);
        const track = useLow ? Math.min(face, atEntry, atExit) : Math.max(face, atEntry, atExit);
        const attempt = [pins.from, point(down, first, track), point(down, second, track), pins.to];
        if (
          contained(attempt, cross, Math.min(u, v, low), Math.max(u, v, high)) &&
          !blocked(attempt)
        ) {
          return attempt;
        }
      }
    }

    if (
      grown.x0 === span.x0 &&
      grown.y0 === span.y0 &&
      grown.x1 === span.x1 &&
      grown.y1 === span.y1
    ) {
      break;
    }

    span = grown;
  }

  return wrapped === undefined ? points : (trials[1] ?? points);
}
