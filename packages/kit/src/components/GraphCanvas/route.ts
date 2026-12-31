import { append, curve, elbow, obstructionChanged, type Probes } from './detours';
import type { GraphPathSplit, GraphPoint, GraphScenePath, GraphSceneGroup } from './engine';
import type { FlowMetadata } from './flow';
import { gapCuts, type Cuts } from './flowFrames';
import { lineRadius, type Route } from './geometry';
import type { FlowOptions, PlacedNode } from './layout';
import { compare } from './model';
import { pathArrow, pathPoint } from './path';
import { inkOf } from './lineTone';
import { ports } from './ports';
import { rails, type Rails } from './rails';
import { routeIndex, type RouteIndex } from './routeIndex';
import { splitLines } from './sharedInk';
import { separateTracks, type Wire } from './tracks';
import type { CanvasEdge } from './types';

export type RoutingInput = {
  readonly edges: readonly CanvasEdge[];
  readonly byId: ReadonlyMap<string, PlacedNode>;
  readonly flow: FlowMetadata;
  readonly options: FlowOptions;
  /** The frames, whose borders and names a line that gives way keeps off. */
  readonly groups?: readonly GraphSceneGroup[] | undefined;
};

/** Keep the previous assignment and the failed alternatives of detoured edges.
 * Removing an obstacle can open a shorter route even if neither port moved. */
type RoutedLines = {
  /** Each line as it goes round the cards by itself, before lines that would share a track are set apart. */
  readonly paths: ReadonlyMap<string, GraphScenePath>;
  readonly gaps: ReadonlyMap<number, number>;
  readonly assignment: Rails;
  readonly byId: RoutingInput['byId'];
  readonly down: boolean;
  /** Each self-loop's node and its place among that node's loops. */
  readonly loops: ReadonlyMap<string, string>;
  readonly probes: ReadonlyMap<string, Probes>;
};

export type RoutingResult = RoutedLines & {
  /** The lines as drawn. */
  readonly routes: ReadonlyMap<string, Route>;
  /** The aisles that hold more lines than they have room for. */
  readonly short: Cuts;
};

/** How often a new drawing is given more room before its lines are drawn closer together. */
const WIDENINGS = 2;
const LOOP_STEP = 12;
/** A dot's loop spans from this angle below its trailing axis to the same angle short of its cross axis. */
const LOOP_ANGLE = Math.PI / 9;

/** A quarter turn out of the trailing corner and back into the adjacent face.
 * The controls overshoot the loop; the painted line stays in the card's margin.
 * A dot's loop leaves and returns on its visible circle, not its label room.
 * Both ends stay put for every loop of a node; further loops push their
 * controls out so that they enclose the ones before and each can be picked. */
function loop(
  { box, form, x: cx, y: cy, centre }: PlacedNode,
  down: boolean,
  slot: number,
): readonly GraphPoint[] {
  let from: GraphPoint;
  let to: GraphPoint;
  if (form === 'dot') {
    const reach = lineRadius(centre);
    from = { x: cx + reach * Math.cos(LOOP_ANGLE), y: cy + reach * Math.sin(LOOP_ANGLE) };
    to = { x: cx + reach * Math.sin(LOOP_ANGLE), y: cy + reach * Math.cos(LOOP_ANGLE) };
  } else {
    from = { x: box.x1, y: box.y1 - 8 };
    to = { x: box.x1 - 8, y: box.y1 };
  }

  const grow = LOOP_STEP * slot;
  const points = [
    from,
    { x: from.x + 24 + grow, y: from.y - grow },
    { x: to.x - grow, y: to.y + 24 + grow },
    to,
  ];
  return down ? points.reverse() : points;
}

function movedNodes(
  before: RoutingInput['byId'],
  after: RoutingInput['byId'],
): ReadonlySet<string> {
  const moved = new Set<string>();
  for (const [id, { box }] of after) {
    const old = before.get(id)?.box;
    if (old?.x0 !== box.x0 || old.x1 !== box.x1 || old.y0 !== box.y0 || old.y1 !== box.y1) {
      moved.add(id);
    }
  }

  for (const id of before.keys()) {
    if (!after.has(id)) {
      moved.add(id);
    }
  }

  return moved;
}

function* footprints(
  changed: ReadonlySet<string>,
  before: RoutingInput['byId'],
  after: RoutingInput['byId'],
): Iterable<PlacedNode> {
  for (const id of changed) {
    const old = before.get(id);
    const next = after.get(id);
    if (old !== undefined) {
      yield old;
    }

    if (next !== undefined && next.box !== old?.box) {
      yield next;
    }
  }
}

/** The graph model is already in edge-id order. Direct callers may pass a delta
 * appended to the old edges; keep map order, fan choices and ties stable too. */
function ordered(input: RoutingInput): RoutingInput {
  const { edges } = input;
  for (let i = 1; i < edges.length; i += 1) {
    if (edges[i - 1]!.id > edges[i]!.id) {
      return { ...input, edges: [...edges].sort((a, b) => compare(a.id, b.id)) };
    }
  }

  return input;
}

/** Route in the original direction. A ranker's reversed edge needs the same gap
 * assignment as its peers, but its arrow still belongs at the original target. */
function routeLines(
  input: RoutingInput,
  obstacles: () => RouteIndex,
  previous?: RoutedLines,
  changed?: ReadonlySet<string>,
): RoutedLines {
  const { byId, options } = input;
  const down = options.direction === 'down';
  const prior = previous?.down === down ? previous : undefined;
  const moved = prior === undefined ? undefined : (changed ?? movedNodes(prior.byId, byId));
  const changes =
    prior !== undefined && moved !== undefined && moved.size > 0
      ? routeIndex(footprints(moved, prior.byId, byId))
      : undefined;
  const ends = ports(input);
  const assignment = rails(input, ends, prior?.assignment, moved);
  const paths = new Map<string, GraphScenePath>();
  const loops = new Map<string, string>();
  const probes = new Map<string, Probes>();
  const slots = new Map<string, number>();
  for (const edge of input.edges) {
    const { id, from, to } = edge;
    const self = from === to;
    let slot = 0;
    if (self) {
      slot = slots.get(from) ?? 0;
      slots.set(from, slot + 1);
      loops.set(id, `${from}/${String(slot)}`);
    }

    const size = options.bundles?.get(id)?.length ?? 1;
    const count = size > 1 ? size : undefined;
    const old = prior?.paths.get(id);
    if (old !== undefined && old.count === count && !moved?.has(from) && !moved?.has(to)) {
      const trials = prior?.probes.get(id);
      const stable = self
        ? prior?.loops.get(id) === loops.get(id)
        : !assignment.dirty.has(id) &&
          (changes === undefined || !obstructionChanged(changes, edge, old, trials));
      if (stable) {
        paths.set(id, old);
        if (trials !== undefined) {
          probes.set(id, trials);
        }

        continue;
      }
    }

    if (self) {
      paths.set(id, { kind: 'curve', points: loop(byId.get(from)!, down, slot), count });
      continue;
    }

    const pins = ends.get(id)!;
    if (pins.spine) {
      const points = elbow(input, edge, pins, assignment.byEdge.get(id)!, obstacles(), probes);
      paths.set(id, { kind: 'elbow', points, radius: 8, trunk: pins.trunk, count });
    } else {
      paths.set(id, {
        kind: 'curve',
        points: curve(input, edge, pins, obstacles(), probes),
        count,
      });
    }
  }

  return { paths, gaps: assignment.gaps, assignment, byId, down, loops, probes };
}

const samePoints = (a: readonly GraphPoint[], b: readonly GraphPoint[]): boolean =>
  a.length === b.length && a.every(({ x, y }, i) => x === b[i]!.x && y === b[i]!.y);

const sameSplit = (a: GraphPathSplit | undefined, b: GraphPathSplit | undefined): boolean =>
  a === b ||
  (a !== undefined &&
    b !== undefined &&
    a.head === b.head &&
    samePoints(a.own, b.own) &&
    samePoints(a.shared, b.shared));

/** Set the lines apart and draw them. One that ends where it was keeps its drawn route. */
function drawLines(
  { edges, byId, groups = [] }: RoutingInput,
  lines: RoutedLines,
  obstacles: () => RouteIndex,
  previous: RoutingResult | undefined,
): RoutingResult {
  const wires: Wire[] = [];
  let inked = false;
  for (const edge of edges) {
    const { id, from, to } = edge;
    const { kind, points, trunk } = lines.paths.get(id)!;
    if (kind === 'elbow') {
      const ink = edge.tone === undefined ? undefined : inkOf(edge);
      inked ||= ink !== undefined;
      wires.push({ from: byId.get(from)!, to: byId.get(to)!, trunk, ink, points });
    }
  }

  const short = separateTracks(wires, obstacles, groups);
  let splits: ReturnType<typeof splitLines> | undefined;
  if (inked) {
    let at = 0;
    splits = splitLines(
      edges,
      edges.map(({ id }) => (lines.paths.get(id)!.kind === 'elbow' ? wires[at++] : undefined)),
    );
  }

  const routes = new Map<string, Route>();
  let next = 0;
  for (const { id } of edges) {
    let path = lines.paths.get(id)!;
    let old = previous?.paths.get(id) === path ? previous.routes.get(id) : undefined;
    if (path.kind === 'elbow') {
      const { points } = wires[next]!;
      next += 1;
      if (points !== path.points) {
        // A leg that gave way can come level with the one after it.
        const line = [points[0]!];
        for (let i = 1; i < points.length; i += 1) {
          append(line, points[i]!);
        }

        path = { ...path, points: line };
      }

      const split = splits?.get(id);
      if (split !== undefined) {
        path = { ...path, split };
      }

      const drawn = old?.path.points;
      if (
        drawn?.length !== path.points.length ||
        !sameSplit(old?.path.split, split) ||
        drawn.some(({ x, y }, i) => x !== path.points[i]!.x || y !== path.points[i]!.y)
      ) {
        old = undefined;
      }
    }

    routes.set(id, old ?? { path, arrow: pathArrow(path), labelAt: pathPoint(path, 0.5) });
  }

  return { ...lines, routes, short };
}

function indexOf(byId: RoutingInput['byId']): () => RouteIndex {
  let index: RouteIndex | undefined;
  return () => (index ??= routeIndex(byId.values())!);
}

type Widened = Required<Pick<RoutingInput, 'byId' | 'flow' | 'groups'>> & {
  readonly changed: ReadonlySet<string>;
};

/** `widen` places the same graph with more room at each cut: first where the rails of a gap need it, then where an aisle is full. A live update has no `widen`: it moves no card. */
export function routeFlow(
  input: RoutingInput,
  previous?: RoutingResult,
  changed?: ReadonlySet<string>,
  widen?: (cuts: Cuts) => Widened,
): RoutingResult {
  let drawing = ordered(input);
  let obstacles = indexOf(drawing.byId);
  let lines = routeLines(drawing, obstacles, previous, changed);
  const reroute = (cuts: Cuts) => {
    if (widen !== undefined && cuts.x.length + cuts.y.length > 0) {
      const wider = widen(cuts);
      drawing = { ...drawing, ...wider };
      obstacles = indexOf(drawing.byId);
      lines = routeLines(drawing, obstacles, lines, wider.changed);
      return true;
    }

    return false;
  };

  const {
    flow: { bands },
    options: { direction },
  } = drawing;
  const cuts = widen === undefined ? [] : gapCuts(bands, lines.gaps);
  reroute(direction === 'down' ? { x: [], y: cuts } : { x: cuts, y: [] });
  let result = drawLines(drawing, lines, obstacles, previous);
  for (let i = 0; i < WIDENINGS && reroute(result.short); i += 1) {
    result = drawLines(drawing, lines, obstacles, previous);
  }

  return result;
}
