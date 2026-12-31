import { routePlaced } from './deltaRoute';
import type { GraphLabelSide, GraphPoint, GraphRect, GraphSceneGroup } from './engine';
import {
  EDGE_LABEL_MAX_CHARS,
  LABELLED_NODE_LIMIT,
  LABEL_LEVELS,
  SUBLABEL_LEVELS,
  bodyBox,
  bodyRadius,
  flowBox,
  flowLabel,
  labelRect,
  nodeSublabel,
  onEllipse,
  overlaps,
  routeBetween,
  truncateMiddle,
  unite,
  type Route,
} from './geometry';
import { arrangeFlow, type FlowMetadata } from './flow';
import { withLaneBands } from './laneBands';
import { compare, type GraphModel } from './model';
import { cubicRange, pathArrow, pathPoint } from './path';
import type { RoutingResult } from './route';
import { steadyFlow, type SteadyState } from './steady';
import type {
  CanvasEdge,
  CanvasNode,
  GraphEdgeRole,
  GraphFlowDirection,
  GraphGroup,
  GraphLane,
  GraphLayoutKind,
  GraphNodeForm,
} from './types';

// The layout: a pure function of the graph, so equal input gives equal output, in every browser and across renders. No random seed, no iteration order that depends on the order the caller listed the nodes in (the model sorts them),
// no measuring of the DOM (a label's width is estimated from its characters). Only flow takes an initial aspect ratio. Ring positions are rounded to a hundredth of a unit so a different
// engine's last digit of a cosine does not change a result. Flow positions keep the precision of their rank bands and routing corridors.
//
//   rings   The centre in the middle. Each step is a dotted ellipse around it, wider than tall because labels are wide. Each node of ring 1 owns a wedge of the circle as wide as its share of the nodes that hang from it
//           (a node of ring 2 hangs from a neighbour on ring 1, and so on), so what hangs from a node sits near it. A ring grows until no node, label or pill overlaps another's.
//   flow    Ranks advance to the right or down, with each group's members kept together. See `arrangeFlow`.

/** A node as laid out: where it is, which side its label is on, what is drawn of its text, and the room it takes. */
export type PlacedNode = {
  readonly id: string;
  readonly x: number;
  readonly y: number;
  readonly radius: number;
  readonly centre: boolean;
  readonly ring: number;
  readonly side: GraphLabelSide;
  /** Flow only. A dot's box includes label space and is not its hit target. */
  readonly form?: GraphNodeForm;
  /** Whether the layout reserves space for the label. Only large rings omit this space. */
  readonly labelled: boolean;
  /** The label and the second line as drawn: cut in the middle when they are long. */
  readonly label: string;
  readonly sublabel: string | undefined;
  /** How many connections are left out: the "+N" pill. */
  readonly hidden: number;
  readonly box: GraphRect;
  /** The containing frame, and the frame this card replaces when closed. */
  readonly groupId?: string | undefined;
  readonly summaryOf?: string | undefined;
};

export type PlacedEdge = {
  readonly id: string;
  readonly from: string;
  readonly to: string;
  readonly route: Route;
  /** The word on the line as drawn. */
  readonly label: string | undefined;
};

/** `populated`: a node is on the ring. The label of a ring with none is put at a default place on its ellipse, which is not part of the picture of the nodes. */
export type PlacedRing = {
  readonly step: number;
  readonly cx: number;
  readonly cy: number;
  readonly rx: number;
  readonly ry: number;
  readonly labelAt: GraphPoint;
  readonly populated: boolean;
};

/** Where a node that left the graph was, kept for a while so that one that comes back to the same ring takes its place again when it is free. */
export type Remembered = {
  readonly ring: number;
  readonly x: number;
  readonly y: number;
  readonly side: GraphLabelSide;
};

export type GraphLayout = {
  /** In reading order: the centre then each ring in turn, or rank by rank in a flow. The list view and the keyboard follow this order. */
  readonly nodes: readonly PlacedNode[];
  readonly byId: ReadonlyMap<string, PlacedNode>;
  readonly edges: readonly PlacedEdge[];
  /** One for each step from 1 to `steps` (or to the outermost ring a node is on, if that is more). A flow draws no rings. */
  readonly rings: readonly PlacedRing[];
  /** What the graph draws: nodes, labels, frames, routes, lane headers and rings. */
  readonly bounds: GraphRect;
  /** The nodes with their labels, frames and routes, without the rings. */
  readonly content: GraphRect;
  /** The places of the nodes that left, the last `MEMORY_LIMIT` of them, for the layout that is made from this one (see `layoutGraph`'s `seed`). */
  readonly memory: ReadonlyMap<string, Remembered>;
  /** How many nodes have been put in place one at a time, or have left, since a layout was made whole: how far the picture is from the one a whole layout would draw. 0 for a whole layout. */
  readonly drift: number;
  /** `flow` only: the ranking, parent forest, bands and reserved routes. */
  readonly flow?: FlowMetadata;
  /** `flow` only: the final routes and the rail assignments for the next partial reroute. */
  readonly routing?: RoutingResult;
  /** `flow` only: the frames of the groups, outer before inner. */
  readonly groups?: readonly GraphSceneGroup[];
  /** `flow` only: the labels of each node's groups, outermost first. */
  readonly groupPaths?: ReadonlyMap<string, readonly string[]>;
  /** `flow` only: vacancies, deferred nodes and changes since the preceding drawing. */
  readonly steady?: SteadyState | undefined;
};

/** The structure and available space for a flow, in addition to its nodes and connections. */
export type FlowOptions = {
  readonly direction: GraphFlowDirection;
  readonly groups: readonly GraphGroup[];
  readonly lanes?: readonly GraphLane[] | undefined;
  readonly spine?: readonly GraphEdgeRole[] | undefined;
  /** Original edge ids drawn together, keyed by the id of the drawn edge. */
  readonly bundles?: ReadonlyMap<string, readonly string[]> | undefined;
  /** The ids docked on each drawn card. They are not in the model, but their row hangs below the card and needs room. */
  readonly docked?: ReadonlyMap<string, readonly string[]> | undefined;
  /** Summary card id to the frame it replaced, independent of its containing frame. */
  readonly groupForSummary?: ReadonlyMap<string, string> | undefined;
  /** Vacant places reserved after each eligible leaf family on a full layout. Defaults to one. */
  readonly spareSlots?: 0 | 1 | 2;
  /** Initial viewport width divided by height. */
  readonly aspect?: number | undefined;
};

/** How many connections of a node are left out, as a whole number (0 for none, and for anything that is not a positive number). */
export function hiddenOf(node: CanvasNode): number {
  const count = node.hiddenConnections;
  return count !== undefined && Number.isFinite(count) && count > 0 ? Math.floor(count) : 0;
}

const round = (value: number): number => Math.round(value * 100) / 100;
const roundPoint = (point: GraphPoint): GraphPoint => ({ x: round(point.x), y: round(point.y) });

const BASE_RX = 150;
const BASE_RY = 85;
const STEP_RX = 135;
const STEP_RY = 60;
const SCALE_STEP = 1.07;
const SCALE_LIMIT = 15;
const TAU = Math.PI * 2;
/** The room at least between two nodes' boxes. */
const BOX_PAD = 3;
/** Tracks are a node's width and a little more apart, so that neighbours on different tracks never touch; a ring has at most `MAX_TRACKS`. */
const TRACK_RX = 48;
const TRACK_RY = 48;
const MAX_TRACKS = 8;
/** The scales a ring has to reach before it may use the next level of shortening: it grows first. */
const SHORTEN_FROM = [1.5, 1.8, 2.1] as const;

// Putting a node in place among the nodes that stay (`arrangeSeeded`): the places tried are `SLOT_ARC` apart along a ring and `SLOT_OUT` apart across it, `SLOT_ANGLES` of them each way round and `SLOT_OUTS` outward, nearest to where the node
// belongs first; a node that none of them takes goes on outward, one step at a time, up to `SLOT_LIMIT` steps.
const SLOT_ARC = 22;
const SLOT_OUT = 28;
const SLOT_ANGLES = 48;
const SLOT_OUTS = 10;
const SLOT_LIMIT = 400;
/** The most places of nodes that left that a layout keeps. */
const MEMORY_LIMIT = 400;
/** How far apart the bends of neighbouring connections between one pair are. A curve of one bend passes half of it from the straight line, at its middle. */
const BEND = 30;
/** The most the outermost bends of one pair are apart: nine connections keep their spacing and more are packed closer, so the outermost passes at most a ring step (`STEP_RY`) from the straight line however many there are. */
const MAX_SPREAD = 8 * BEND;

type Ellipse = { readonly rx: number; readonly ry: number };

/** The boxes placed so far, in a hash of cells, so that asking whether a box overlaps one of them costs about as much as the boxes near it. */
type BoxGrid = { hits(box: GraphRect): boolean; add(box: GraphRect): void };

function createGrid(): BoxGrid {
  const cell = 96;
  const cells = new Map<string, GraphRect[]>();
  const each = (
    box: GraphRect,
    visit: (list: GraphRect[] | undefined, key: string) => boolean | undefined,
  ): boolean => {
    for (let cx = Math.floor(box.x0 / cell); cx <= Math.floor(box.x1 / cell); cx += 1) {
      for (let cy = Math.floor(box.y0 / cell); cy <= Math.floor(box.y1 / cell); cy += 1) {
        const key = `${String(cx)}:${String(cy)}`;
        if (visit(cells.get(key), key) === true) {
          return true;
        }
      }
    }

    return false;
  };

  return {
    hits: (box) => each(box, (list) => list?.some((other) => overlaps(other, box, BOX_PAD))),
    add(box) {
      each(box, (list, key) => {
        if (list === undefined) {
          cells.set(key, [box]);
        } else {
          list.push(box);
        }

        return false;
      });
    },
  };
}

/** The side a label goes by default: toward the outside of the picture (the centre's is below it). */
function outwardSide(x: number, centre: boolean): GraphLabelSide {
  return centre ? 'below' : x >= 0 ? 'right' : 'left';
}

/** The sides a label may go, in the order they are tried: outward, then away from the middle vertically, then back toward it, then inward. */
function sidesFor(x: number, y: number): readonly GraphLabelSide[] {
  return [
    x >= 0 ? 'right' : 'left',
    y < 0 ? 'above' : 'below',
    y < 0 ? 'below' : 'above',
    x >= 0 ? 'left' : 'right',
  ];
}

type Texts = {
  readonly labels: readonly string[];
  readonly sublabel: string | undefined;
  readonly hidden: number;
};

/** The label of a node at a level of shortening. */
const wording = (text: Texts, level: number): string =>
  text.labels.at(Math.min(level, text.labels.length - 1)) ?? '';

/** What the layout needs of a node's size: the room its body takes, and the room a label takes on a side (none when the graph is too large for labels). */
type Measure = {
  readonly body: (id: string, x: number, y: number) => GraphRect;
  readonly label: (
    id: string,
    x: number,
    y: number,
    side: GraphLabelSide,
    level?: number,
  ) => GraphRect | undefined;
  /** The level of shortening each node's label ended up at (0: as written, cut in the middle only when long). */
  readonly levels: Map<string, number>;
};

/** Each node hangs from its nearest inner neighbour, else a node on the nearest inner ring, else the centre. */
function parentsOf(model: GraphModel, centreId: string): Map<string, string> {
  const neighbours = new Map<string, string[]>();
  for (const edge of model.edges) {
    for (const [a, b] of [
      [edge.from, edge.to],
      [edge.to, edge.from],
    ] as const) {
      const list = neighbours.get(a);
      if (list === undefined) {
        neighbours.set(a, [b]);
      } else {
        list.push(b);
      }
    }
  }

  const parents = new Map<string, string>();
  const rank = new Map(model.nodes.map((node, index) => [node.id, index] as const));
  for (const node of model.nodes) {
    if (node.id === centreId) {
      continue;
    }

    const ring = model.rings.get(node.id) ?? 0;
    let best: string | undefined;
    let bestRing = 0;
    for (const other of neighbours.get(node.id) ?? []) {
      const otherRing = model.rings.get(other) ?? 0;
      if (otherRing >= ring || other === centreId) {
        continue;
      }

      if (
        best === undefined ||
        otherRing > bestRing ||
        (otherRing === bestRing && (rank.get(other) ?? 0) < (rank.get(best) ?? 0))
      ) {
        best = other;
        bestRing = otherRing;
      }
    }

    if (best === undefined) {
      for (const other of model.nodes) {
        const otherRing = model.rings.get(other.id) ?? 0;
        if (
          other.id !== centreId &&
          otherRing < ring &&
          (best === undefined || otherRing > bestRing)
        ) {
          best = other.id;
          bestRing = otherRing;
        }
      }
    }

    parents.set(node.id, best ?? centreId);
  }

  return parents;
}

/** How many leaves hang from each node of the tree `parents` describes (a leaf is one): what a node's wedge is proportional to. */
function leavesOf(
  parents: ReadonlyMap<string, string>,
  rings: ReadonlyMap<string, number>,
): Map<string, number> {
  const sums = new Map<string, number>();
  const leaves = new Map<string, number>();
  for (const id of [...parents.keys()].sort((a, b) => (rings.get(b) ?? 0) - (rings.get(a) ?? 0))) {
    const own = Math.max(1, sums.get(id) ?? 0);
    leaves.set(id, own);
    const parent = parents.get(id);
    if (parent !== undefined) {
      sums.set(parent, (sums.get(parent) ?? 0) + own);
    }
  }

  return leaves;
}

type Forest = {
  /** The nodes of each ring in clockwise order. */
  readonly byRing: ReadonlyMap<number, readonly string[]>;
  /** The angle of each node, with the first root on the right. */
  readonly angles: ReadonlyMap<string, number>;
};

/**
 * The roots share the circle by the number of leaves that hang from each. Each node's children share its
 * wedge the same way, so they stay next to it. Iterative: a long chain costs no stack.
 */
function growForest(
  roots: readonly string[],
  parents: ReadonlyMap<string, string>,
  leaves: ReadonlyMap<string, number>,
  rings: ReadonlyMap<string, number>,
): Forest {
  const children = new Map<string, string[]>();
  for (const [id, parent] of parents) {
    const list = children.get(parent);
    if (list === undefined) {
      children.set(parent, [id]);
    } else {
      list.push(id);
    }
  }

  const along = new Map<string, number>();
  const stack: Array<{ readonly id: string; readonly from: number; readonly to: number }> = [];
  let all = 0;
  for (const root of roots) {
    all += leaves.get(root) ?? 1;
  }

  let cursor = 0;
  let firstWidth = 0;
  for (const root of roots) {
    const width = (TAU * (leaves.get(root) ?? 1)) / all;
    if (cursor === 0) {
      firstWidth = width;
    }

    stack.push({ id: root, from: cursor, to: cursor + width });
    cursor += width;
  }

  while (stack.length > 0) {
    const { id, from, to } = stack.pop() as {
      readonly id: string;
      readonly from: number;
      readonly to: number;
    };
    along.set(id, (from + to) / 2);
    const own = children.get(id) ?? [];
    let total = 0;
    for (const child of own) {
      total += leaves.get(child) ?? 1;
    }

    let at = from;
    for (const child of own) {
      const width = ((to - from) * (leaves.get(child) ?? 1)) / total;
      stack.push({ id: child, from: at, to: at + width });
      at += width;
    }
  }

  const byRing = new Map<number, string[]>();
  const rank = new Map<string, number>();
  for (const id of parents.keys()) {
    rank.set(id, rank.size);
    const ring = rings.get(id) ?? 1;
    const list = byRing.get(ring);
    if (list === undefined) {
      byRing.set(ring, [id]);
    } else {
      list.push(id);
    }
  }

  for (const list of byRing.values()) {
    list.sort(
      (a, b) =>
        (along.get(a) ?? 0) - (along.get(b) ?? 0) || (rank.get(a) ?? 0) - (rank.get(b) ?? 0),
    );
  }

  // Rotate after sorting so the first root sits on the right without changing the reading order.
  for (const [id, distance] of along) {
    along.set(id, distance - firstWidth / 2);
  }

  return { byRing, angles: along };
}

type Placed = {
  readonly id: string;
  readonly at: GraphPoint;
  readonly side: GraphLabelSide;
  readonly level: number;
  readonly labelled: boolean;
  readonly box: GraphRect;
};

/**
 * Puts the nodes of each ring on its ellipse and gives each a side for its label. A ring starts one step beyond the ring inside it and grows
 * by a few percent at a time until no body overlaps another body or label, and the labels have a side where they overlap no body and no label placed before them.
 * A ring that cannot hold its labels at the size it has grows; once it has grown by half it shortens the labels it cannot place (to 18, 12 and 8 characters, and without the second line), so that no label is ever left out
 * and the ring stays as small as it can. A crowded ring is a band of tracks instead of a line: the nodes take turns round the tracks, so neighbours are a track apart, and it uses as many as make the ring smallest. Rings with no nodes keep their base size.
 */
function placeRings(forest: Forest, measure: Measure, last: number, centreId: string): Arrangement {
  const positions = new Map<string, GraphPoint>([[centreId, { x: 0, y: 0 }]]);
  const sides = new Map<string, GraphLabelSide>([[centreId, 'below']]);
  const order = [centreId];
  const ellipses = new Map<number, Ellipse>();
  let previous = { rx: BASE_RX - STEP_RX, ry: BASE_RY - STEP_RY };
  let previousBoxes = [fullBox(measure, centreId, 0, 0, 'below')];
  for (let ring = 1; ring <= last; ring += 1) {
    const boxesBefore = previousBoxes;
    const start = { rx: previous.rx + STEP_RX, ry: previous.ry + STEP_RY };
    const ids = forest.byRing.get(ring) ?? [];
    order.push(...ids);
    const angles = ids.map((id) => forest.angles.get(id) ?? 0);
    const fits = (scale: number, tracks: number): readonly Placed[] | undefined => {
      const grid = createGrid();
      for (const box of boxesBefore) {
        grid.add(box);
      }

      const bodies = ids.map((id, index) => {
        const at = onEllipse(
          start.rx * scale + (index % tracks) * TRACK_RX,
          start.ry * scale + (index % tracks) * TRACK_RY,
          angles[index] ?? 0,
        );
        return { id, at, body: measure.body(id, at.x, at.y) };
      });
      for (const { body } of bodies) {
        if (grid.hits(body)) {
          return undefined;
        }

        grid.add(body);
      }

      const maxLevel =
        scale < SHORTEN_FROM[0]
          ? 0
          : scale < SHORTEN_FROM[1]
            ? 1
            : scale < SHORTEN_FROM[2]
              ? 2
              : LABEL_LEVELS.length - 1;
      const placed: Placed[] = [];
      for (const { id, at, body } of bodies) {
        let chosen: Placed | undefined;
        // Where a graph draws no labels there is nothing to place; where it does, every node gets one, shortened if it must be.
        const labelled = measure.label(id, at.x, at.y, 'right') !== undefined;
        for (let level = 0; labelled && chosen === undefined && level <= maxLevel; level += 1) {
          for (const side of sidesFor(at.x, at.y)) {
            const rect = measure.label(id, at.x, at.y, side, level);
            if (rect !== undefined && !grid.hits(rect)) {
              grid.add(rect);
              chosen = { id, at, side, level, labelled: true, box: unite(body, rect) };
              break;
            }
          }
        }

        if (chosen === undefined) {
          if (labelled) {
            return undefined;
          }

          chosen = { id, at, side: outwardSide(at.x, false), level: 0, labelled: false, box: body };
        }

        placed.push(chosen);
      }

      return placed;
    };

    const attempt = (
      tracks: number,
    ): { readonly placed: readonly Placed[]; readonly scale: number; readonly tracks: number } => {
      let scale = 1;
      for (;;) {
        const here = scale;
        const placed = fits(scale, tracks);
        if (placed !== undefined) {
          return { placed, scale, tracks };
        }

        if (scale >= SCALE_LIMIT) {
          // Nothing fits at any size the part allows (the nodes are on top of each other): draw them where they fall, labels outward.
          const forced = ids.map((id, index) => {
            const at = onEllipse(
              start.rx * here + (index % tracks) * TRACK_RX,
              start.ry * here + (index % tracks) * TRACK_RY,
              angles[index] ?? 0,
            );
            const body = measure.body(id, at.x, at.y);
            const side = outwardSide(at.x, false);
            const level = LABEL_LEVELS.length - 1;
            const rect = measure.label(id, at.x, at.y, side, level);
            return {
              id,
              at,
              side,
              level,
              labelled: rect !== undefined,
              box: rect === undefined ? body : unite(body, rect),
            };
          });
          return { placed: forced, scale, tracks };
        }

        scale *= SCALE_STEP;
      }
    };

    const outer = (fit: { readonly scale: number; readonly tracks: number }): number =>
      start.rx * fit.scale + (fit.tracks - 1) * TRACK_RX;
    let best = attempt(1);
    // More tracks only while they make the ring smaller; a ring that fits at its base size has no need of them.
    for (
      let tracks = 2;
      best.scale > 1 && tracks <= Math.min(MAX_TRACKS, ids.length);
      tracks += 1
    ) {
      const next = attempt(tracks);
      if (outer(next) >= outer(best)) {
        break;
      }

      best = next;
    }

    for (const entry of best.placed) {
      positions.set(entry.id, entry.at);
      sides.set(entry.id, entry.side);
      measure.levels.set(entry.id, entry.level);
    }

    ellipses.set(ring, {
      rx: start.rx * best.scale + ((best.tracks - 1) * TRACK_RX) / 2,
      ry: start.ry * best.scale + ((best.tracks - 1) * TRACK_RY) / 2,
    });
    previous = {
      rx: start.rx * best.scale + (best.tracks - 1) * TRACK_RX,
      ry: start.ry * best.scale + (best.tracks - 1) * TRACK_RY,
    };
    previousBoxes = best.placed.map((entry) => entry.box);
  }

  return { positions, sides, ellipses, order, angles: forest.angles };
}

type Arrangement = {
  readonly positions: ReadonlyMap<string, GraphPoint>;
  readonly sides: ReadonlyMap<string, GraphLabelSide>;
  readonly ellipses: ReadonlyMap<number, Ellipse>;
  /** The reading order. */
  readonly order: readonly string[];
  /** The angle of each node on its ring, for the places labels of rings can go. */
  readonly angles: ReadonlyMap<string, number>;
  /** Where the label of each ring goes, for the rings whose label stays where it was. */
  readonly labelAt?: ReadonlyMap<number, GraphPoint>;
  readonly memory?: ReadonlyMap<string, Remembered>;
  readonly drift?: number;
};

/** The room a node takes with its label on a side: its body and its label, or its body alone when no label is drawn. */
function fullBox(
  measure: Measure,
  id: string,
  x: number,
  y: number,
  side: GraphLabelSide,
): GraphRect {
  const body = measure.body(id, x, y);
  const label = measure.label(id, x, y, side, measure.levels.get(id) ?? 0);
  return label === undefined ? body : unite(body, label);
}

/** `rings`: every ring of nodes around the centre. */
function arrangeRings(model: GraphModel, measure: Measure, last: number): Arrangement {
  const centre = model.centre;
  if (centre === undefined) {
    return {
      positions: new Map(),
      sides: new Map(),
      ellipses: new Map(),
      order: [],
      angles: new Map(),
    };
  }

  const parents = parentsOf(model, centre.id);
  const leaves = leavesOf(parents, model.rings);
  // The node with the most hanging from it comes first, so it is on the right, and the rest follow clockwise in the order of the model.
  const roots = model.nodes
    .filter((node) => parents.get(node.id) === centre.id)
    .map((node) => node.id);
  roots.sort((a, b) => (leaves.get(b) ?? 1) - (leaves.get(a) ?? 1));
  return placeRings(growForest(roots, parents, leaves, model.rings), measure, last, centre.id);
}

const angleOn = (at: GraphPoint, ellipse: Ellipse): number =>
  Math.atan2(at.y / ellipse.ry, at.x / ellipse.rx);
const wrap = (angle: number): number => ((angle % TAU) + TAU) % TAU;

/** The sides a label may go at a place, in the order they are tried: `preferred` first. */
const labelSides = (
  x: number,
  y: number,
  preferred?: GraphLabelSide,
): readonly GraphLabelSide[] => {
  const all = sidesFor(x, y);
  return preferred === undefined ? all : [preferred, ...all.filter((side) => side !== preferred)];
};

/** The middle of the widest gap between angles round a circle: where a node goes when what it hangs from does not say. 0, the right, when there are none. */
function widestGap(angles: readonly number[]): number {
  const sorted = angles.map(wrap).sort((a, b) => a - b);
  let width = -1;
  let middle = 0;
  for (const [index, angle] of sorted.entries()) {
    const next = index === sorted.length - 1 ? (sorted[0] ?? 0) + TAU : (sorted[index + 1] ?? 0);
    if (next - angle > width) {
      width = next - angle;
      middle = (angle + next) / 2;
    }
  }

  return middle;
}

/** The level of shortening a label was drawn at, from what was drawn: the first level that gives that text, and past the one that leaves the second line out when it was left out. */
function levelDrawn(
  text: Texts,
  drawn: { readonly label: string; readonly sublabel: string | undefined },
): number {
  const found = Math.max(0, text.labels.indexOf(drawn.label));
  return text.sublabel !== undefined && drawn.sublabel === undefined
    ? Math.max(found, SUBLABEL_LEVELS)
    : found;
}

/** The places along a ring and outward from it, `out` steps beyond it, nearest `around` first on each side. */
function spotsOn(ellipse: Ellipse, around: number, out: number): GraphPoint[] {
  const scale = 1 + (out * SLOT_OUT) / ellipse.ry;
  const rx = ellipse.rx * scale;
  const ry = ellipse.ry * scale;
  const step = SLOT_ARC / ((rx + ry) / 2);
  const spots: GraphPoint[] = [];
  for (let k = 0; k <= SLOT_ANGLES; k += 1) {
    spots.push(onEllipse(rx, ry, around + k * step));
    if (k > 0) {
      spots.push(onEllipse(rx, ry, around - k * step));
    }
  }

  return spots;
}

/**
 * `rings`, from the layout before it (`seed`): every node that was there stays where it was, with its label on the side it was on, so that a graph that changes a little changes only a little. A node that is new goes to the nearest free place on its ring: beside the
 * node it hangs from (in the widest gap of its ring when that has none placed), or where it was when it left, if it comes back to the same ring and the place is free; where the places beside its neighbour are taken, the ring grows outward there, until a place is
 * free. A node that stays but whose room grew so that it overlaps another (a longer label, a pill) is put in place again like a new one, near where it was. Nodes that left leave a gap, and no other node moves. Nothing is placed over anything: every place is tested against
 * every box already there, as in a whole layout. The rings keep the size they had, and a ring that is new is as wide as a whole layout would make it at least.
 */
function arrangeSeeded(
  model: GraphModel,
  measure: Measure,
  texts: ReadonlyMap<string, Texts>,
  last: number,
  seed: GraphLayout,
  centre: CanvasNode,
): Arrangement {
  const positions = new Map<string, GraphPoint>([[centre.id, { x: 0, y: 0 }]]);
  const sides = new Map<string, GraphLabelSide>([[centre.id, 'below']]);
  const grid = createGrid();

  /** What a node takes of the picture: its body and the room of its label on a side. Each is tested against what is already there, as in a whole layout, where the boxes of one ring are its bodies and its labels, and not the room each node takes together. */
  const occupy = (id: string, at: GraphPoint, side: GraphLabelSide): void => {
    grid.add(measure.body(id, at.x, at.y));
    const rect = measure.label(id, at.x, at.y, side, measure.levels.get(id) ?? 0);
    if (rect !== undefined) {
      grid.add(rect);
    }
  };

  occupy(centre.id, { x: 0, y: 0 }, 'below');

  const ellipses = new Map<number, Ellipse>();
  for (const ring of seed.rings) {
    if (ring.step <= last) {
      ellipses.set(ring.step, { rx: ring.rx, ry: ring.ry });
    }
  }

  for (let ring = 1; ring <= last; ring += 1) {
    if (!ellipses.has(ring)) {
      const inside = ellipses.get(ring - 1) ?? { rx: BASE_RX - STEP_RX, ry: BASE_RY - STEP_RY };
      ellipses.set(ring, {
        rx: Math.max(BASE_RX + STEP_RX * (ring - 1), inside.rx + STEP_RX),
        ry: Math.max(BASE_RY + STEP_RY * (ring - 1), inside.ry + STEP_RY),
      });
    }
  }

  const ellipseOf = (ring: number): Ellipse =>
    ellipses.get(ring) ?? {
      rx: BASE_RX + STEP_RX * (ring - 1),
      ry: BASE_RY + STEP_RY * (ring - 1),
    };

  // The nodes that stay keep their places, in the order of the model, so that the same graph always gives the same result when two of them have come to overlap.
  const waiting: Array<{ readonly id: string; readonly from: GraphPoint | undefined }> = [];
  const staying = new Set<string>();
  for (const node of model.nodes) {
    if (node === centre) {
      continue;
    }

    const before = seed.byId.get(node.id);
    if (before === undefined || before.centre || before.ring !== model.rings.get(node.id)) {
      waiting.push({ id: node.id, from: undefined });
      continue;
    }

    const level = levelDrawn(texts.get(node.id)!, before);
    measure.levels.set(node.id, level);
    const side = grid.hits(measure.body(node.id, before.x, before.y))
      ? undefined
      : labelSides(before.x, before.y, before.side).find((candidate) => {
          const rect = measure.label(node.id, before.x, before.y, candidate, level);
          return rect === undefined || !grid.hits(rect);
        });
    if (side === undefined) {
      waiting.push({ id: node.id, from: { x: before.x, y: before.y } });
    } else {
      positions.set(node.id, { x: before.x, y: before.y });
      sides.set(node.id, side);
      staying.add(node.id);
      occupy(node.id, { x: before.x, y: before.y }, side);
    }
  }

  const memory = new Map(seed.memory);
  let departed = 0;
  for (const node of seed.nodes) {
    if (!model.byId.has(node.id)) {
      departed += 1;
      memory.delete(node.id);
      memory.set(node.id, { ring: node.ring, x: node.x, y: node.y, side: node.side });
    }
  }

  /** The side a node's label can take at a place at a level, or none when the node cannot be there: its body, or every side of its label, overlaps something. */
  const roomAt = (
    id: string,
    at: GraphPoint,
    level: number,
    preferred?: GraphLabelSide,
  ): GraphLabelSide | undefined => {
    if (grid.hits(measure.body(id, at.x, at.y))) {
      return undefined;
    }

    // No label is drawn at rest in a graph this large: the body alone has to fit.
    if (measure.label(id, at.x, at.y, 'right') === undefined) {
      return outwardSide(at.x, false);
    }

    return labelSides(at.x, at.y, preferred).find((side) => {
      const rect = measure.label(id, at.x, at.y, side, level);
      return rect !== undefined && !grid.hits(rect);
    });
  };

  const put = (id: string, at: GraphPoint, side: GraphLabelSide, level: number): void => {
    measure.levels.set(id, level);
    positions.set(id, at);
    sides.set(id, side);
    occupy(id, at, side);
  };

  const parents = parentsOf(model, centre.id);
  for (const { id, from } of waiting) {
    const ring = model.rings.get(id) ?? 1;
    const ellipse = ellipseOf(ring);
    const left = memory.get(id);
    if (from === undefined && left?.ring === ring) {
      for (let level = 0; level < LABEL_LEVELS.length && !positions.has(id); level += 1) {
        const side = roomAt(id, left, level, left.side);
        if (side !== undefined) {
          put(id, { x: left.x, y: left.y }, side, level);
        }
      }

      if (positions.has(id)) {
        continue;
      }
    }

    const parent = parents.get(id);
    const hangsFrom =
      parent === undefined || parent === centre.id ? undefined : positions.get(parent);
    const around =
      from !== undefined
        ? angleOn(from, ellipse)
        : hangsFrom !== undefined
          ? angleOn(hangsFrom, ellipse)
          : widestGap(
              model.nodes.flatMap((node) =>
                model.rings.get(node.id) === ring && positions.has(node.id)
                  ? [angleOn(positions.get(node.id)!, ellipse)]
                  : [],
              ),
            );
    const ideal = from ?? onEllipse(ellipse.rx, ellipse.ry, around);

    // The places near where it belongs, nearest first, with its label whole where there is room and shortened only where there is not.
    const spots: Array<{ readonly at: GraphPoint; readonly cost: number }> = [];
    for (let out = 0; out <= SLOT_OUTS; out += 1) {
      for (const at of spotsOn(ellipse, around, out)) {
        spots.push({ at, cost: Math.hypot(at.x - ideal.x, at.y - ideal.y) });
      }
    }

    spots.sort((a, b) => a.cost - b.cost);
    for (let level = 0; level < LABEL_LEVELS.length && !positions.has(id); level += 1) {
      for (const { at } of spots) {
        const side = roomAt(id, at, level);
        if (side !== undefined) {
          put(id, at, side, level);
          break;
        }
      }
    }

    // A ring too full there for any of them grows outward there, a step at a time, until a place is free.
    for (let out = SLOT_OUTS + 1; out <= SLOT_LIMIT && !positions.has(id); out += 1) {
      for (const at of spotsOn(ellipse, around, out)) {
        const side = roomAt(id, at, 0);
        if (side !== undefined) {
          put(id, at, side, 0);
          break;
        }
      }
    }

    if (!positions.has(id)) {
      put(id, ideal, outwardSide(ideal.x, false), LABEL_LEVELS.length - 1);
    }
  }

  for (const node of model.nodes) {
    memory.delete(node.id);
  }

  for (const key of memory.keys()) {
    if (memory.size <= MEMORY_LIMIT) {
      break;
    }

    memory.delete(key);
  }

  const angles = new Map<string, number>();
  for (const [id, at] of positions) {
    if (id !== centre.id) {
      angles.set(id, angleOn(at, ellipseOf(model.rings.get(id) ?? 1)));
    }
  }

  // The reading order: the nodes that stayed, in the order they were in, and each of the others after the last that comes before it round its ring.
  const byRing = new Map<number, string[]>();
  for (const node of seed.nodes) {
    if (staying.has(node.id)) {
      const list = byRing.get(node.ring);
      if (list === undefined) {
        byRing.set(node.ring, [node.id]);
      } else {
        list.push(node.id);
      }
    }
  }

  for (const { id } of waiting) {
    const ring = model.rings.get(id) ?? 1;
    const list = byRing.get(ring) ?? [];
    byRing.set(ring, list);
    const start = angles.get(list[0] ?? '') ?? 0;
    const along = wrap((angles.get(id) ?? 0) - start);
    const index = list.findIndex((other) => wrap((angles.get(other) ?? 0) - start) > along);
    list.splice(index < 0 ? list.length : index, 0, id);
  }

  const order = [centre.id];
  for (let ring = 1; ring <= last; ring += 1) {
    order.push(...(byRing.get(ring) ?? []));
  }

  // A ring's label stays where it was unless a node now stands there.
  const labelAt = new Map<number, GraphPoint>();
  for (const ring of seed.rings) {
    const { x, y } = ring.labelAt;
    if (ring.step <= last && !grid.hits({ x0: x - 36, y0: y - 10, x1: x + 36, y1: y + 10 })) {
      labelAt.set(ring.step, ring.labelAt);
    }
  }

  return {
    positions,
    sides,
    ellipses,
    order,
    angles,
    labelAt,
    memory,
    drift: seed.drift + waiting.length + departed,
  };
}

/** Where a ring's label goes: in the middle of the widest gap between the nodes on it, among the gaps nearest the lower left, so that it covers no node. */
function ringLabelAt(ellipse: Ellipse, angles: readonly number[]): GraphPoint {
  const wanted = (3 * Math.PI) / 4;
  if (angles.length === 0) {
    return onEllipse(ellipse.rx, ellipse.ry, wanted);
  }

  const sorted = angles.map((angle) => ((angle % TAU) + TAU) % TAU).sort((a, b) => a - b);
  const gaps = sorted.map((angle, index) => {
    const next = index === sorted.length - 1 ? (sorted[0] ?? 0) + TAU : (sorted[index + 1] ?? 0);
    return { middle: (angle + next) / 2, width: next - angle };
  });
  const widest = Math.max(...gaps.map((gap) => gap.width));
  let pick = gaps[0] as { readonly middle: number; readonly width: number };
  let pickDistance = Infinity;
  for (const gap of gaps) {
    const distance = Math.abs(((((gap.middle - wanted) % TAU) + 3 * Math.PI) % TAU) - Math.PI);
    if (gap.width >= widest * 0.5 && distance < pickDistance) {
      pick = gap;
      pickDistance = distance;
    }
  }

  return onEllipse(ellipse.rx, ellipse.ry, pick.middle);
}

function placedEdge(edge: CanvasEdge, route: Route, previous?: PlacedEdge): PlacedEdge {
  const { id, from, to } = edge;
  const label =
    edge.label === undefined || edge.label === ''
      ? undefined
      : truncateMiddle(edge.label, EDGE_LABEL_MAX_CHARS);
  return previous?.route === route && previous.label === label
    ? previous
    : { id, from, to, route, label };
}

/** What Fit has to hold: the cards, the frames, the arrowheads and the painted lines, even when a loop or a long-edge corridor lies beyond the outermost
 * frame. A rounded elbow stays inside its points. A curve does not reach its controls, which can lie several times further out than the line. */
function flowBounds(
  nodes: readonly PlacedNode[],
  groups: readonly GraphSceneGroup[],
  edges: readonly PlacedEdge[],
): GraphRect {
  // Every update reads each point, and the first one runs cold: compare instead of calling Math.min and Math.max, and index instead of iterating.
  let x0 = Infinity;
  let y0 = Infinity;
  let x1 = -Infinity;
  let y1 = -Infinity;
  function include(box: GraphRect) {
    if (box.x0 < x0) {
      x0 = box.x0;
    }

    if (box.y0 < y0) {
      y0 = box.y0;
    }

    if (box.x1 > x1) {
      x1 = box.x1;
    }

    if (box.y1 > y1) {
      y1 = box.y1;
    }
  }

  function points(path: readonly GraphPoint[]) {
    // oxlint-disable-next-line typescript/prefer-for-of -- first-call cost of for...of: the most steps of any loop (17,046 in 4,000 calls in the first update at 1,000 nodes), +0.09 to +0.31 ms when converted (docs/graph/budgets.md)
    for (let i = 0; i < path.length; i += 1) {
      const { x, y } = path[i]!;
      if (x < x0) {
        x0 = x;
      }

      if (y < y0) {
        y0 = y;
      }

      if (x > x1) {
        x1 = x;
      }

      if (y > y1) {
        y1 = y;
      }
    }
  }

  /** Most controls lie inside the drawing, and the curve with them. */
  function curve(path: readonly GraphPoint[]) {
    const [a, b, c, d] = path as [GraphPoint, GraphPoint, GraphPoint, GraphPoint];
    if (
      b.x < x0 ||
      b.x > x1 ||
      c.x < x0 ||
      c.x > x1 ||
      b.y < y0 ||
      b.y > y1 ||
      c.y < y0 ||
      c.y > y1
    ) {
      const [left, right] = cubicRange(a.x, b.x, c.x, d.x);
      const [top, bottom] = cubicRange(a.y, b.y, c.y, d.y);
      include({ x0: left, y0: top, x1: right, y1: bottom });
    }
  }

  for (const { box } of nodes) {
    include(box);
  }

  for (const { box } of groups) {
    include(box);
  }

  for (const { route } of edges) {
    const { kind, points: line } = route.path;
    if (kind === 'curve') {
      curve(line);
    } else {
      points(line);
    }

    points(route.arrow);
  }

  return x0 === Infinity ? { x0: 0, y0: 0, x1: 0, y1: 0 } : { x0, y0, x1, y1 };
}

/** Project only occupied places. Each flow form keeps its footprint and label budget
 * independently of camera scale, selection and the label limit for crowded rings. */
function layoutFlow(
  model: GraphModel,
  options: FlowOptions,
  previous?: GraphLayout,
  tidy = false,
): GraphLayout {
  const arranged =
    previous === undefined
      ? arrangeFlow(model, options)
      : steadyFlow(model, options, previous, tidy);
  const nodes: PlacedNode[] = [];
  const byId = new Map<string, PlacedNode>();
  const centreId = model.centre?.id;
  const changed = arranged.steady?.changed;
  for (const id of arranged.order) {
    const at = arranged.positions.get(id);
    if (at === undefined) {
      continue;
    }

    const node = model.byId.get(id)!;
    const { x, y } = at;
    const centre = id === centreId;
    const ring = model.rings.get(id) ?? 0;
    const form = node.form ?? 'card';
    const side = arranged.sides.get(id)!;
    const label = flowLabel(node.label, form, node.width);
    const sublabel = nodeSublabel(node.sublabel, form);
    const hidden = hiddenOf(node);
    const groupId = node.groupId !== undefined && arranged.paths.has(id) ? node.groupId : undefined;
    const summaryOf = options.groupForSummary?.get(id);
    let placed = changed?.has(id) === false ? previous?.byId.get(id) : undefined;
    if (
      placed?.form !== form ||
      placed.centre !== centre ||
      placed.ring !== ring ||
      placed.side !== side ||
      placed.label !== label ||
      placed.sublabel !== sublabel ||
      placed.hidden !== hidden ||
      placed.groupId !== groupId ||
      placed.summaryOf !== summaryOf
    ) {
      const footprint = flowBox(node);
      const box = {
        x0: x + footprint.x0,
        y0: y + footprint.y0,
        x1: x + footprint.x1,
        y1: y + footprint.y1,
      };
      placed = {
        id,
        x,
        y,
        radius: bodyRadius(centre),
        centre,
        ring,
        form,
        side,
        labelled: true,
        label,
        sublabel,
        hidden,
        box,
        groupId,
        summaryOf,
      };
    }

    nodes.push(placed);
    byId.set(id, placed);
  }

  const routed = routePlaced(model, options, arranged, nodes, byId, previous, tidy);
  const { flow, routing, groups, steady } = routed;
  // Both lists are in edge-id order. Reuse untouched entries even across insertions and removals.
  const old = previous?.edges;
  let cursor = 0;
  const edges: PlacedEdge[] = [];
  for (const edge of routed.edges) {
    while (old !== undefined && cursor < old.length && old[cursor]!.id < edge.id) {
      cursor += 1;
    }

    edges.push(placedEdge(edge, routing.routes.get(edge.id)!, old?.[cursor]));
  }

  const content = flowBounds(routed.nodes, groups, edges);
  return withLaneBands(
    {
      nodes: routed.nodes,
      byId: routing.byId,
      edges,
      rings: [],
      bounds: content,
      content,
      memory: previous?.memory ?? new Map(),
      drift: 0,
      flow,
      routing,
      groups,
      groupPaths: arranged.paths,
      steady,
    },
    options.lanes,
    options.direction,
  );
}

/** How far each ring connection bends: 0 for the only one between a pair, else spread either side of the straight line, so that connections between one pair do not lie on each other and each can be picked. A pair with many has them packed within `MAX_SPREAD`. */
function bendsOf(edges: readonly CanvasEdge[]): Map<string, number> {
  // The common case is a single straight line. Only record bends for repeated pairs.
  const groups = new Map<string, CanvasEdge | CanvasEdge[]>();
  const parallel: CanvasEdge[][] = [];
  for (const edge of edges) {
    const key =
      compare(edge.from, edge.to) < 0
        ? `${edge.from}\u0000${edge.to}`
        : `${edge.to}\u0000${edge.from}`;
    const group = groups.get(key);
    if (group === undefined) {
      groups.set(key, edge);
    } else if (Array.isArray(group)) {
      group.push(edge);
    } else {
      const list = [group, edge];
      groups.set(key, list);
      parallel.push(list);
    }
  }

  const bends = new Map<string, number>();
  for (const group of parallel) {
    const spacing = Math.min(BEND, MAX_SPREAD / (group.length - 1));
    group.forEach((edge, index) => {
      const sign = compare(edge.from, edge.to) < 0 ? 1 : -1;
      bends.set(edge.id, sign * (index - (group.length - 1) / 2) * spacing);
    });
  }

  return bends;
}

/** Bow a straight route sideways by `bend`: the cubic that matches the quadratic through the midpoint offset by `bend`. */
function bentRoute(route: Route, bend: number): Route {
  const [start, end] = route.path.points;
  if (bend === 0 || start === undefined || end === undefined) {
    return route;
  }

  const dx = end.x - start.x;
  const dy = end.y - start.y;
  const length = Math.hypot(dx, dy);
  if (length === 0) {
    return route;
  }

  const ox = (-dy / length) * bend * (2 / 3);
  const oy = (dx / length) * bend * (2 / 3);
  const path = {
    kind: 'curve',
    points: [
      start,
      { x: start.x + dx / 3 + ox, y: start.y + dy / 3 + oy },
      { x: start.x + (2 * dx) / 3 + ox, y: start.y + (2 * dy) / 3 + oy },
      end,
    ],
  } as const;
  return { path, arrow: pathArrow(path), labelAt: pathPoint(path, 0.5) };
}

/** Compact a flow in its current rank and sibling order. An unseeded layout is a new drawing instead. */
export function tidyGraph(
  model: GraphModel,
  previous: GraphLayout,
  options: FlowOptions,
): GraphLayout {
  return layoutFlow(model, options, previous, true);
}

// A prebuilt caller can supply a value outside the current TypeScript contract.
export function checkLayout(kind: unknown): void {
  if (kind !== 'rings' && kind !== 'flow') {
    throw new TypeError(
      'Unsupported GraphCanvas layout. Use "rings" for a graph with a centre or "flow" for a ranked graph.',
    );
  }
}

/**
 * The layout of a graph. `steps` is how many rings are drawn (and so how many are in `rings`), more if a node is on an outer one. Above `LABELLED_NODE_LIMIT`, rings leave no room for labels;
 * a flow keeps its fixed footprints at every level of detail. The same model and layout options always give the same layout.
 *
 * A seed keeps surviving nodes in place and leaves gaps where nodes departed. Rings require
 * the same centre. Pass no seed for a new flow drawing, including a change of lens or direction.
 */
export function layoutGraph(
  model: GraphModel,
  kind: GraphLayoutKind | 'flow',
  steps: number,
  seed?: GraphLayout,
  flow?: FlowOptions,
): GraphLayout {
  checkLayout(kind);
  if (kind === 'flow') {
    return layoutFlow(model, flow ?? { direction: 'right', groups: [] }, seed);
  }

  const texts = new Map<string, Texts>();
  let outer = 0;
  for (const node of model.nodes) {
    texts.set(node.id, {
      labels: LABEL_LEVELS.map((max) => truncateMiddle(node.label, max)),
      sublabel: nodeSublabel(node.sublabel),
      hidden: hiddenOf(node),
    });
    outer = Math.max(outer, model.rings.get(node.id) ?? 0);
  }

  const centreId = model.centre?.id;
  const labels = model.nodes.length <= LABELLED_NODE_LIMIT;
  const measure: Measure = {
    body: (id, x, y) => bodyBox(x, y, id === centreId, texts.get(id)!.hidden),
    label: (id, x, y, side, level = 0) => {
      const text = texts.get(id)!;
      return labels
        ? labelRect(
            x,
            y,
            id === centreId,
            side,
            wording(text, level),
            level < SUBLABEL_LEVELS ? text.sublabel : undefined,
            text.hidden,
          )
        : undefined;
    },
    levels: new Map(),
  };
  const last = Math.max(outer, Number.isFinite(steps) ? Math.max(0, Math.floor(steps)) : 0);
  const centreNode = model.centre;
  const arranged =
    seed !== undefined && centreNode !== undefined && seed.byId.get(centreNode.id)?.centre === true
      ? arrangeSeeded(model, measure, texts, last, seed, centreNode)
      : arrangeRings(model, measure, last);

  const nodes: PlacedNode[] = [];
  const byId = new Map<string, PlacedNode>();
  let content: GraphRect | undefined;
  for (const id of arranged.order) {
    const at = arranged.positions.get(id);
    if (at === undefined) {
      continue;
    }

    const x = round(at.x);
    const y = round(at.y);
    const centre = id === centreId;
    const side = arranged.sides.get(id) ?? outwardSide(x, centre);
    const text = texts.get(id)!;
    const level = measure.levels.get(id) ?? 0;
    const box = labels ? fullBox(measure, id, x, y, side) : measure.body(id, x, y);
    content = unite(content, box);

    const placed: PlacedNode = {
      id,
      x,
      y,
      radius: bodyRadius(centre),
      centre,
      ring: model.rings.get(id) ?? 0,
      side,
      labelled: labels,
      label: wording(text, level),
      sublabel: level < SUBLABEL_LEVELS ? text.sublabel : undefined,
      hidden: text.hidden,
      box,
    };
    nodes.push(placed);
    byId.set(id, placed);
  }

  const bends = bendsOf(model.edges);
  const edges: PlacedEdge[] = [];
  for (const edge of model.edges) {
    const from = byId.get(edge.from);
    const to = byId.get(edge.to);
    if (from === undefined || to === undefined || from === to) {
      continue;
    }

    const route = bentRoute(
      routeBetween(from, from.centre, to, to.centre),
      bends.get(edge.id) ?? 0,
    );
    const [tip, left, right] = route.arrow;
    edges.push(
      placedEdge(edge, {
        path: { kind: route.path.kind, points: route.path.points.map(roundPoint) },
        arrow: [roundPoint(tip), roundPoint(left), roundPoint(right)],
        labelAt: roundPoint(route.labelAt),
      }),
    );
  }

  let bounds = content;
  const rings: PlacedRing[] = [];
  for (let step = 1; step <= last; step += 1) {
    const ellipse = arranged.ellipses.get(step) ?? {
      rx: BASE_RX + STEP_RX * (step - 1),
      ry: BASE_RY + STEP_RY * (step - 1),
    };
    const onRing: number[] = [];
    for (const node of model.nodes) {
      const angle = arranged.angles.get(node.id);
      if (model.rings.get(node.id) === step && angle !== undefined) {
        onRing.push(angle);
      }
    }

    rings.push({
      step,
      cx: 0,
      cy: 0,
      rx: round(ellipse.rx),
      ry: round(ellipse.ry),
      labelAt: arranged.labelAt?.get(step) ?? roundPoint(ringLabelAt(ellipse, onRing)),
      populated: onRing.length > 0,
    });
    bounds = unite(bounds, { x0: -ellipse.rx, y0: -ellipse.ry, x1: ellipse.rx, y1: ellipse.ry });
  }

  const nothing: GraphRect = { x0: 0, y0: 0, x1: 0, y1: 0 };
  return {
    nodes,
    byId,
    edges,
    rings,
    bounds: bounds ?? nothing,
    content: content ?? nothing,
    memory: arranged.memory ?? new Map(),
    drift: arranged.drift ?? 0,
  };
}
