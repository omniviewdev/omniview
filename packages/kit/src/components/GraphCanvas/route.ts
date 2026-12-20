import { curve, elbow, obstructionChanged, type Probes } from './detours';
import type { GraphPoint, GraphScenePath } from './engine';
import type { FlowMetadata } from './flow';
import { lineRadius, type Route } from './geometry';
import type { FlowOptions, PlacedNode } from './layout';
import { compare } from './model';
import { pathArrow, pathPoint } from './path';
import { ports } from './ports';
import { rails, type Rails } from './rails';
import { routeIndex, type RouteIndex } from './routeIndex';
import type { CanvasEdge } from './types';

export type RoutingInput = {
  readonly edges: readonly CanvasEdge[];
  readonly byId: ReadonlyMap<string, PlacedNode>;
  readonly flow: FlowMetadata;
  readonly options: FlowOptions;
};

/** Keep the previous assignment and the failed alternatives of detoured edges.
 * Removing an obstacle can open a shorter route even if neither port moved. */
export type RoutingResult = {
  readonly routes: ReadonlyMap<string, Route>;
  readonly gaps: ReadonlyMap<number, number>;
  readonly assignment: Rails;
  readonly byId: RoutingInput['byId'];
  readonly down: boolean;
  /** Each self-loop's node and its place among that node's loops. */
  readonly loops: ReadonlyMap<string, string>;
  readonly probes: ReadonlyMap<string, Probes>;
};

const LOOP_STEP = 12;
/** A dot's loop spans from this angle below its trailing axis to the same angle short of its cross axis. */
const LOOP_ANGLE = Math.PI / 9;

/** A quarter turn out of the trailing corner and back into the adjacent face.
 * The controls overshoot the loop; the painted line stays in the card's margin.
 * A dot's loop leaves and returns on its visible circle, not its label room.
 * Both ends stay put for every loop of a node; further loops push their
 * controls out so that they enclose the ones before and each can be picked. */
function loop({ box, form, x: cx, y: cy, centre }: PlacedNode, down: boolean, slot: number): readonly GraphPoint[] {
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
  const points = [from, { x: from.x + 24 + grow, y: from.y - grow }, { x: to.x - grow, y: to.y + 24 + grow }, to];
  return down ? points.reverse() : points;
}

function movedNodes(before: RoutingInput['byId'], after: RoutingInput['byId']): ReadonlySet<string> {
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

function* footprints(changed: ReadonlySet<string>, before: RoutingInput['byId'], after: RoutingInput['byId']): Iterable<PlacedNode> {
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
    if (edges.at(i - 1)!.id > edges.at(i)!.id) {
      return { ...input, edges: [...edges].sort((a, b) => compare(a.id, b.id)) };
    }
  }

  return input;
}

/** Route in the original direction. A ranker's reversed edge needs the same gap
 * assignment as its peers, but its arrow still belongs at the original target. */
export function routeFlow(input: RoutingInput, previous?: RoutingResult, changed?: ReadonlySet<string>): RoutingResult {
  const drawing = ordered(input);
  const { byId, options } = drawing;
  const down = options.direction === 'down';
  const prior = previous?.down === down ? previous : undefined;
  const moved = prior === undefined ? undefined : changed ?? movedNodes(prior.byId, byId);
  const changes = prior !== undefined && moved !== undefined && moved.size > 0 ? routeIndex(footprints(moved, prior.byId, byId)) : undefined;
  const ends = ports(drawing);
  const assignment = rails(drawing, ends, prior?.assignment, moved);
  const routes = new Map<string, Route>();
  const loops = new Map<string, string>();
  const probes = new Map<string, Probes>();
  const slots = new Map<string, number>();
  let obstacles: RouteIndex | undefined;
  for (let i = 0; i < drawing.edges.length; i += 1) {
    const edge = drawing.edges.at(i)!;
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
    const old = prior?.routes.get(id);
    if (old !== undefined && old.path.count === count && !moved?.has(from) && !moved?.has(to)) {
      const trials = prior?.probes.get(id);
      const stable = self ? prior?.loops.get(id) === loops.get(id) : !assignment.dirty.has(id) && (changes === undefined || !obstructionChanged(changes, edge, old.path, trials));
      if (stable) {
        routes.set(id, old);
        if (trials !== undefined) {
          probes.set(id, trials);
        }

        continue;
      }
    }

    let path: GraphScenePath;
    if (self) {
      path = { kind: 'curve', points: loop(byId.get(from)!, down, slot), count };
    } else {
      obstacles ??= routeIndex(byId.values())!;
      const pins = ends.get(id)!;
      if (pins.spine) {
        const points = elbow(drawing, edge, pins, assignment.byEdge.get(id)!, obstacles, probes);
        path = { kind: 'elbow', points, radius: 8, trunk: pins.trunk, count };
      } else {
        path = { kind: 'curve', points: curve(drawing, edge, pins, obstacles, probes), count };
      }
    }

    routes.set(id, { path, arrow: pathArrow(path), labelAt: pathPoint(path, 0.5) });
  }

  return { routes, gaps: assignment.gaps, assignment, byId, down, loops, probes };
}
