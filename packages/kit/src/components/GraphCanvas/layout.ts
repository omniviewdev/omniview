import type { GraphLabelSide, GraphPoint, GraphRect } from './engine';
import {
  EDGE_LABEL_MAX_CHARS,
  LABELLED_NODE_LIMIT,
  LABEL_MAX_CHARS,
  SUBLABEL_MAX_CHARS,
  bodyBox,
  bodyRadius,
  labelRect,
  onEllipse,
  overlaps,
  routeBetween,
  truncateMiddle,
  unite,
  type Route,
} from './geometry';
import { compare, type GraphModel } from './model';
import type { GraphEdge, GraphLayoutKind, GraphNode } from './types';

// The layout: a pure function of the graph, so equal input gives equal output, in every browser and across renders. No random seed, no iteration order that depends on the order the caller listed the nodes in (the model sorts them),
// no measuring of the DOM (a label's width is estimated from its characters), no dependence on the size of the box it is drawn in (that is the viewport's business). Positions are rounded to a hundredth of a unit, so a different
// engine's last digit of a cosine does not change a result.
//
//   rings   The centre in the middle. Each step is a dotted ellipse around it, wider than tall because labels are wide. Each node of ring 1 owns a wedge of the circle as wide as its share of the nodes that hang from it
//           (a node of ring 2 hangs from a neighbour on ring 1, and so on), so what hangs from a node sits near it. A ring grows until no node, label or pill overlaps another's.
//   layers  A chain stacked top-down through the centre: the nodes of ring 1 sit in rows above the centre when a connection runs from them toward it, and below it when it runs away. The nodes of the outer rings sit at the
//           sides, on rings of their own, in two arcs.

/** A node as laid out: where it is, which side its label is on, what is drawn of its text, and the room it takes. */
export type PlacedNode = {
  readonly id: string;
  readonly x: number;
  readonly y: number;
  readonly radius: number;
  readonly centre: boolean;
  readonly ring: number;
  readonly side: GraphLabelSide;
  /** Whether the label is drawn at rest: not in a large graph, which names only the centre, the selection, the focus and the hover. A crowded ring shortens its labels before it leaves one out, so a graph that draws labels draws every one. */
  readonly labelled: boolean;
  /** The label and the second line as drawn: cut in the middle when they are long. */
  readonly label: string;
  readonly sublabel: string | undefined;
  /** How many connections are left out: the "+N" pill. */
  readonly hidden: number;
  readonly box: GraphRect;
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
export type PlacedRing = { readonly step: number; readonly cx: number; readonly cy: number; readonly rx: number; readonly ry: number; readonly labelAt: GraphPoint; readonly populated: boolean };

export type GraphLayout = {
  /** In reading order: the centre, then each ring in turn, each as it comes around the ring (top to bottom in a layered layout). The list view and the keyboard follow this order. */
  readonly nodes: readonly PlacedNode[];
  readonly byId: ReadonlyMap<string, PlacedNode>;
  readonly edges: readonly PlacedEdge[];
  /** One for each step from 1 to `steps` (or to the outermost ring a node is on, if that is more). A layered layout draws no rings. */
  readonly rings: readonly PlacedRing[];
  /** What the graph draws: nodes with their labels, and the rings. */
  readonly bounds: GraphRect;
  /** The nodes with their labels, without the rings. */
  readonly content: GraphRect;
};

/** How many connections of a node are left out, as a whole number (0 for none, and for anything that is not a positive number). */
export function hiddenOf(node: GraphNode): number {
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
/** The arcs of the sides in a layered layout reach this far above and below the horizontal. */
const SIDE_ARC = (70 * Math.PI) / 180;
const ROW_GAP = 80;
const MIN_ROW_GAP = 24;
/** How far apart the connections between one pair of nodes are drawn, so that they do not lie on each other. */
const BEND = 30;
/** Tracks are a node's width and a little more apart, so that neighbours on different tracks never touch; a ring has at most `MAX_TRACKS`. */
const TRACK_RX = 48;
const TRACK_RY = 48;
const MAX_TRACKS = 8;
/** The longest a label may be at each level of shortening: a ring that cannot grow any more shortens its labels, then leaves the second line out, before it leaves any label out. */
const LABEL_LEVELS = [LABEL_MAX_CHARS, 18, 12, 8] as const;
/** From this level on a node's second line is left out too. */
const SUBLABEL_LEVELS = 2;
/** The scales a ring has to reach before it may use the next level of shortening: it grows first. */
const SHORTEN_FROM = [1.5, 1.8, 2.1] as const;

type Ellipse = { readonly rx: number; readonly ry: number };

/** The boxes placed so far, in a hash of cells, so that asking whether a box overlaps one of them costs about as much as the boxes near it. */
type BoxGrid = { hits(box: GraphRect): boolean; add(box: GraphRect): void };

function createGrid(): BoxGrid {
  const cell = 96;
  const cells = new Map<string, GraphRect[]>();
  const each = (box: GraphRect, visit: (list: GraphRect[] | undefined, key: string) => boolean | undefined): boolean => {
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
  return [x >= 0 ? 'right' : 'left', y < 0 ? 'above' : 'below', y < 0 ? 'below' : 'above', x >= 0 ? 'left' : 'right'];
}

type Texts = { readonly labels: readonly string[]; readonly sublabel: string | undefined; readonly hidden: number };

/** The label of a node at a level of shortening. */
const wording = (text: Texts, level: number): string => text.labels.at(Math.min(level, text.labels.length - 1)) ?? '';

/** What the layout needs of a node's size: the room its body takes, and the room a label takes on a side (none when the graph is too large for labels). */
type Measure = {
  readonly body: (id: string, x: number, y: number) => GraphRect;
  readonly label: (id: string, x: number, y: number, side: GraphLabelSide, level?: number) => GraphRect | undefined;
  /** The level of shortening each node's label ended up at (0: as written, cut in the middle only when long). */
  readonly levels: Map<string, number>;
};

/**
 * The nodes' parents in the tree the wedges follow: a neighbour on the ring just inside, else on the nearest ring inside that has one, else `fallback`. Only nodes in `among` have a parent or are one, and a node that is not
 * in `among` is never anyone's parent (the centre, and a layered layout's chain, are placed by other means).
 */
function parentsOf(model: GraphModel, among: ReadonlySet<string>, fallback: string | undefined): Map<string, string | undefined> {
  const neighbours = new Map<string, string[]>();
  for (const edge of model.edges) {
    for (const [a, b] of [[edge.from, edge.to], [edge.to, edge.from]] as const) {
      const list = neighbours.get(a);
      if (list === undefined) {
        neighbours.set(a, [b]);
      } else {
        list.push(b);
      }
    }
  }

  const parents = new Map<string, string | undefined>();
  const rank = new Map(model.nodes.map((node, index) => [node.id, index] as const));
  for (const node of model.nodes) {
    if (!among.has(node.id)) {
      continue;
    }

    const ring = model.rings.get(node.id) ?? 0;
    let best: string | undefined;
    let bestRing = 0;
    for (const other of neighbours.get(node.id) ?? []) {
      const otherRing = model.rings.get(other) ?? 0;
      if (otherRing >= ring || !among.has(other)) {
        continue;
      }

      if (best === undefined || otherRing > bestRing || (otherRing === bestRing && (rank.get(other) ?? 0) < (rank.get(best) ?? 0))) {
        best = other;
        bestRing = otherRing;
      }
    }

    if (best === undefined) {
      for (const other of model.nodes) {
        const otherRing = model.rings.get(other.id) ?? 0;
        if (among.has(other.id) && otherRing < ring && (best === undefined || otherRing > bestRing)) {
          best = other.id;
          bestRing = otherRing;
        }
      }
    }

    parents.set(node.id, best ?? fallback);
  }

  return parents;
}

/** How many leaves hang from each node of the tree `parents` describes (a leaf is one): what a node's wedge is proportional to. */
function leavesOf(parents: ReadonlyMap<string, string | undefined>, rings: ReadonlyMap<string, number>): Map<string, number> {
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
  /** The nodes of each ring in the order they come along the arcs. */
  readonly byRing: ReadonlyMap<number, readonly string[]>;
  /** Where each node is along the arcs, as a distance from their start. */
  readonly along: ReadonlyMap<string, number>;
  /** The width of the first root's wedge: a ring layout starts the circle half of it before the first root, so that the first root is on the right. */
  readonly firstWidth: number;
};

/** Some roots that share a stretch of the arcs between them, `length` long. */
type Slot = { readonly roots: readonly string[]; readonly length: number };

/**
 * Gives every node a place along a set of arcs: each slot is a stretch of them, one after another, and the roots of a slot share its length by the number of leaves that hang from each; each node's wedge is shared by its
 * children the same way, so a node's children are next to it. Iterative: a long chain costs no stack.
 */
function growForest(slots: readonly Slot[], parents: ReadonlyMap<string, string | undefined>, leaves: ReadonlyMap<string, number>, rings: ReadonlyMap<string, number>): Forest {
  const children = new Map<string, string[]>();
  for (const [id, parent] of parents) {
    if (parent !== undefined) {
      const list = children.get(parent);
      if (list === undefined) {
        children.set(parent, [id]);
      } else {
        list.push(id);
      }
    }
  }

  const along = new Map<string, number>();
  const stack: Array<{ readonly id: string; readonly from: number; readonly to: number }> = [];
  let offset = 0;
  let firstWidth = 0;
  for (const slot of slots) {
    let all = 0;
    for (const root of slot.roots) {
      all += leaves.get(root) ?? 1;
    }

    let cursor = offset;
    for (const root of slot.roots) {
      const width = (slot.length * (leaves.get(root) ?? 1)) / all;
      if (offset === 0 && cursor === 0) {
        firstWidth = width;
      }

      stack.push({ id: root, from: cursor, to: cursor + width });
      cursor += width;
    }

    offset += slot.length;
  }

  while (stack.length > 0) {
    const { id, from, to } = stack.pop() as { readonly id: string; readonly from: number; readonly to: number };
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
    list.sort((a, b) => (along.get(a) ?? 0) - (along.get(b) ?? 0) || (rank.get(a) ?? 0) - (rank.get(b) ?? 0));
  }

  return { byRing, along, firstWidth };
}

type Arcs = { readonly start: readonly number[]; readonly width: readonly number[] };

/** The angle at a distance along arcs, which follow each other in the order given. */
function angleAlong(arcs: Arcs, distance: number): number {
  let remaining = distance;
  for (let index = 0; index < arcs.start.length; index += 1) {
    const width = arcs.width[index] ?? 0;
    if (remaining <= width || index === arcs.start.length - 1) {
      return (arcs.start[index] ?? 0) + remaining;
    }

    remaining -= width;
  }

  return 0;
}

type Placement = { readonly positions: Map<string, GraphPoint>; readonly sides: Map<string, GraphLabelSide>; readonly ellipses: Map<number, Ellipse> };

type Placed = { readonly id: string; readonly at: GraphPoint; readonly side: GraphLabelSide; readonly level: number; readonly labelled: boolean; readonly box: GraphRect };

/**
 * Puts the nodes of each ring on its ellipse, from `first` out to `last`, and gives each a side for its label. A ring starts at the size `base` gives it (or one step beyond the ring inside it, if that is larger) and grows
 * by a few percent at a time until no body overlaps another body or label, and the labels have a side where they overlap no body and no label placed before them (the boxes in `fixed`, and the ring inside, count as placed).
 * A ring that cannot hold its labels at the size it has grows; once it has grown by half it shortens the labels it cannot place (to 18, 12 and 8 characters, and without the second line), so that no label is ever left out
 * and the ring stays as small as it can. A crowded ring is a band of tracks instead of a line: the nodes take turns round the tracks, so neighbours are a track apart, and it uses as many as make the ring smallest. Rings with no nodes keep their base size.
 */
function placeRings(forest: Forest, arcs: Arcs, measure: Measure, first: number, last: number, inner: Ellipse, base: (ring: number) => Ellipse, fixed: readonly GraphRect[]): Placement {
  const positions = new Map<string, GraphPoint>();
  const sides = new Map<string, GraphLabelSide>();

  const ellipses = new Map<number, Ellipse>();
  let previous = inner;
  let previousBoxes = fixed;
  for (let ring = first; ring <= last; ring += 1) {
    const wanted = base(ring);
    const boxesBefore = previousBoxes;
    const start = { rx: Math.max(wanted.rx, previous.rx + STEP_RX), ry: Math.max(wanted.ry, previous.ry + STEP_RY) };
    const ids = forest.byRing.get(ring) ?? [];
    const angles = ids.map((id) => angleAlong(arcs, forest.along.get(id) ?? 0));
    const fits = (scale: number, tracks: number): readonly Placed[] | undefined => {
      const grid = createGrid();
      for (const box of boxesBefore) {
        grid.add(box);
      }

      const bodies = ids.map((id, index) => {
        const at = onEllipse(start.rx * scale + (index % tracks) * TRACK_RX, start.ry * scale + (index % tracks) * TRACK_RY, angles.at(index) ?? 0);
        return { id, at, body: measure.body(id, at.x, at.y) };
      });
      for (const { body } of bodies) {
        if (grid.hits(body)) {
          return undefined;
        }

        grid.add(body);
      }

      const maxLevel = scale < SHORTEN_FROM[0] ? 0 : scale < SHORTEN_FROM[1] ? 1 : scale < SHORTEN_FROM[2] ? 2 : LABEL_LEVELS.length - 1;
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

    const attempt = (tracks: number): { readonly placed: readonly Placed[]; readonly scale: number; readonly tracks: number } => {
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
            const at = onEllipse(start.rx * here + (index % tracks) * TRACK_RX, start.ry * here + (index % tracks) * TRACK_RY, angles.at(index) ?? 0);
            const body = measure.body(id, at.x, at.y);
            const side = outwardSide(at.x, false);
            const level = LABEL_LEVELS.length - 1;
            const rect = measure.label(id, at.x, at.y, side, level);
            return { id, at, side, level, labelled: rect !== undefined, box: rect === undefined ? body : unite(body, rect) };
          });
          return { placed: forced, scale, tracks };
        }

        scale *= SCALE_STEP;
      }
    };

    const outer = (fit: { readonly scale: number; readonly tracks: number }): number => start.rx * fit.scale + (fit.tracks - 1) * TRACK_RX;
    let best = attempt(1);
    // More tracks only while they make the ring smaller; a ring that fits at its base size has no need of them.
    for (let tracks = 2; best.scale > 1 && tracks <= Math.min(MAX_TRACKS, ids.length); tracks += 1) {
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

    ellipses.set(ring, { rx: start.rx * best.scale + ((best.tracks - 1) * TRACK_RX) / 2, ry: start.ry * best.scale + ((best.tracks - 1) * TRACK_RY) / 2 });
    previous = { rx: start.rx * best.scale + (best.tracks - 1) * TRACK_RX, ry: start.ry * best.scale + (best.tracks - 1) * TRACK_RY };
    previousBoxes = best.placed.map((entry) => entry.box);
  }

  return { positions, sides, ellipses };
}

type Arrangement = {
  readonly positions: ReadonlyMap<string, GraphPoint>;
  readonly sides: ReadonlyMap<string, GraphLabelSide>;
  readonly ellipses: ReadonlyMap<number, Ellipse>;
  /** The reading order. */
  readonly order: readonly string[];
  /** The angle of each node on its ring, for the places labels of rings can go. */
  readonly angles: ReadonlyMap<string, number>;
};

/** The room a node takes with its label on a side: its body and its label, or its body alone when no label is drawn. */
function fullBox(measure: Measure, id: string, x: number, y: number, side: GraphLabelSide): GraphRect {
  const body = measure.body(id, x, y);
  const label = measure.label(id, x, y, side, measure.levels.get(id) ?? 0);
  return label === undefined ? body : unite(body, label);
}

/** `rings`: every ring of nodes around the centre. */
function arrangeRings(model: GraphModel, measure: Measure, last: number): Arrangement {
  const centre = model.centre;
  const positions = new Map<string, GraphPoint>();
  const sides = new Map<string, GraphLabelSide>();
  const order: string[] = [];
  const angles = new Map<string, number>();
  if (centre === undefined) {
    return { positions, sides, ellipses: new Map(), order, angles };
  }

  positions.set(centre.id, { x: 0, y: 0 });
  sides.set(centre.id, 'below');
  order.push(centre.id);
  const among = new Set(model.nodes.filter((node) => node !== centre).map((node) => node.id));
  const parents = parentsOf(model, among, centre.id);
  const leaves = leavesOf(parents, model.rings);
  // The node with the most hanging from it comes first, so it is on the right, and the rest follow clockwise in the order of the model.
  const roots = model.nodes.filter((node) => among.has(node.id) && parents.get(node.id) === centre.id).map((node) => node.id);
  roots.sort((a, b) => (leaves.get(b) ?? 1) - (leaves.get(a) ?? 1));
  const forest = growForest([{ roots, length: TAU }], parents, leaves, model.rings);
  const arcs: Arcs = { start: [-forest.firstWidth / 2], width: [TAU] };
  for (const [id, distance] of forest.along) {
    angles.set(id, angleAlong(arcs, distance));
  }

  const placement = placeRings(forest, arcs, measure, 1, last, { rx: BASE_RX - STEP_RX, ry: BASE_RY - STEP_RY }, (ring) => ({ rx: BASE_RX + STEP_RX * (ring - 1), ry: BASE_RY + STEP_RY * (ring - 1) }), [fullBox(measure, centre.id, 0, 0, 'below')]);
  for (const [id, at] of placement.positions) {
    positions.set(id, at);
  }

  for (const [id, side] of placement.sides) {
    sides.set(id, side);
  }

  for (let ring = 1; ring <= last; ring += 1) {
    order.push(...(forest.byRing.get(ring) ?? []));
  }

  return { positions, sides, ellipses: placement.ellipses, order, angles };
}

/** The layer of each node of the chain: one more than its parent's when a connection runs from the parent to it, one less when it runs the other way. The first connection to reach a node, in the model's order, decides. */
function layersOf(model: GraphModel, chain: ReadonlySet<string>, centreId: string): { readonly layer: Map<string, number>; readonly parent: Map<string, string> } {
  const layer = new Map<string, number>([[centreId, 0]]);
  const parent = new Map<string, string>();
  const queue = [centreId];
  const edges = model.edges.filter((edge) => chain.has(edge.from) && chain.has(edge.to));
  for (const at of queue) {
    for (const edge of edges) {
      const other = edge.from === at ? edge.to : edge.to === at ? edge.from : undefined;
      if (other === undefined || layer.has(other)) {
        continue;
      }

      layer.set(other, (layer.get(at) ?? 0) + (edge.from === at ? 1 : -1));
      parent.set(other, at);
      queue.push(other);
    }
  }

  return { layer, parent };
}

/** The x of every node of the chain, row by row from the centre's out: a node is under (or over) its parent, siblings are spread around it, and a row is swept apart where nodes would overlap and put back where its nodes wanted to be. */
function spreadRows(chain: readonly string[], layer: ReadonlyMap<string, number>, parent: ReadonlyMap<string, string>, centreId: string, measure: Measure): Map<string, number> {
  const rows = new Map<number, string[]>();
  for (const id of chain) {
    const at = layer.get(id) ?? 0;
    const row = rows.get(at);
    if (row === undefined) {
      rows.set(at, [id]);
    } else {
      row.push(id);
    }
  }

  const reach = (id: string): { readonly left: number; readonly right: number } => {
    const box = fullBox(measure, id, 0, 0, id === centreId ? 'below' : 'right');
    return { left: -box.x0, right: box.x1 };
  };

  const xOf = new Map<string, number>([[centreId, 0]]);
  for (const at of [...rows.keys()].sort((a, b) => Math.abs(a) - Math.abs(b) || a - b)) {
    const members = (rows.get(at) ?? []).filter((id) => id !== centreId);
    const groups = new Map<string, string[]>();
    for (const id of members) {
      const key = parent.get(id) ?? '';
      const group = groups.get(key);
      if (group === undefined) {
        groups.set(key, [id]);
      } else {
        group.push(id);
      }
    }

    const wanted = new Map<string, number>(at === 0 ? [[centreId, 0]] : []);
    for (const [key, group] of groups) {
      const middle = xOf.get(key) ?? 0;
      group.forEach((id, index) => {
        const slot = Math.max(120, reach(id).left + reach(id).right + MIN_ROW_GAP);
        wanted.set(id, middle + (index - (group.length - 1) / 2) * slot);
      });
    }

    const ordered = [...wanted.keys()].sort((a, b) => (wanted.get(a) ?? 0) - (wanted.get(b) ?? 0) || compare(a, b));
    const xs: number[] = [];
    ordered.forEach((id, index) => {
      const before = ordered[index - 1];
      const want = wanted.get(id) ?? 0;
      xs.push(before === undefined ? want : Math.max(want, (xs[index - 1] ?? 0) + reach(before).right + reach(id).left + MIN_ROW_GAP));
    });
    const drift = ordered.reduce((sum, id, index) => sum + (xs[index] ?? 0) - (wanted.get(id) ?? 0), 0) / Math.max(1, ordered.length);
    // The centre is at 0 whatever else happens to its row.
    const centreAt = ordered.indexOf(centreId);
    const shift = centreAt >= 0 ? (xs[centreAt] ?? 0) : drift;
    ordered.forEach((id, index) => {
      xOf.set(id, (xs[index] ?? 0) - shift);
    });
  }

  return xOf;
}

/** `layers`: the chain through the centre in rows, and the outer rings at the sides. */
function arrangeLayers(model: GraphModel, measure: Measure, last: number): Arrangement {
  const centre = model.centre;
  const positions = new Map<string, GraphPoint>();
  const sides = new Map<string, GraphLabelSide>();
  const ellipses = new Map<number, Ellipse>();
  const angles = new Map<string, number>();
  const order: string[] = [];
  if (centre === undefined) {
    return { positions, sides, ellipses, order, angles };
  }

  const chain = model.nodes.filter((node) => node === centre || model.rings.get(node.id) === 1).map((node) => node.id);
  const { layer, parent } = layersOf(model, new Set(chain), centre.id);
  const xOf = spreadRows(chain, layer, parent, centre.id, measure);
  let halfWidth = 0;
  let halfHeight = 0;
  for (const id of chain) {
    const x = xOf.get(id) ?? 0;
    const y = (layer.get(id) ?? 0) * ROW_GAP;
    positions.set(id, { x, y });
    sides.set(id, id === centre.id ? 'below' : 'right');
    halfWidth = Math.max(halfWidth, Math.abs(x) + 40);
    halfHeight = Math.max(halfHeight, Math.abs(y));
  }

  const inner: Ellipse = { rx: Math.max(130, halfWidth + 90), ry: Math.max(BASE_RY, halfHeight + 60) };
  ellipses.set(1, inner);
  order.push(centre.id, ...chain.filter((id) => id !== centre.id).sort((a, b) => (positions.get(a)?.y ?? 0) - (positions.get(b)?.y ?? 0) || (positions.get(a)?.x ?? 0) - (positions.get(b)?.x ?? 0)));

  const among = new Set(model.nodes.filter((node) => (model.rings.get(node.id) ?? 0) >= 2).map((node) => node.id));
  if (among.size === 0) {
    return { positions, sides, ellipses, order, angles };
  }

  const parents = parentsOf(model, among, undefined);
  const leaves = leavesOf(parents, model.rings);
  // Where each node hangs on the chain: the highest row of the chain it is connected to, so that what hangs from the top comes first.
  const anchors = new Map<string, number>();
  for (const edge of model.edges) {
    for (const [a, b] of [[edge.from, edge.to], [edge.to, edge.from]] as const) {
      const at = positions.get(b);
      if (among.has(a) && at !== undefined && chain.includes(b)) {
        anchors.set(a, Math.min(anchors.get(a) ?? Infinity, at.y));
      }
    }
  }

  const sorted = model.nodes
    .filter((node) => among.has(node.id) && parents.get(node.id) === undefined)
    .map((node) => node.id)
    .sort((a, b) => (model.rings.get(a) ?? 0) - (model.rings.get(b) ?? 0) || (anchors.get(a) ?? 0) - (anchors.get(b) ?? 0));
  // The right side takes the first half by weight, top to bottom; the left takes the rest, bottom to top, so that the nodes come once around.
  let total = 0;
  for (const id of sorted) {
    total += leaves.get(id) ?? 1;
  }

  const right: string[] = [];
  const left: string[] = [];
  let taken = 0;
  for (const id of sorted) {
    if (taken < total / 2) {
      right.push(id);
    } else {
      left.push(id);
    }

    taken += leaves.get(id) ?? 1;
  }

  // Each side shares its own arc between its roots, so that a node's children stay on its side.
  const arcs: Arcs = { start: [-SIDE_ARC, Math.PI - SIDE_ARC], width: [2 * SIDE_ARC, 2 * SIDE_ARC] };
  const forest = growForest([{ roots: right, length: 2 * SIDE_ARC }, { roots: left.reverse(), length: 2 * SIDE_ARC }], parents, leaves, model.rings);
  for (const [id, distance] of forest.along) {
    angles.set(id, angleAlong(arcs, distance));
  }

  const fixed = chain.map((id) => fullBox(measure, id, positions.get(id)?.x ?? 0, positions.get(id)?.y ?? 0, id === centre.id ? 'below' : 'right'));
  const placement = placeRings(forest, arcs, measure, 2, last, inner, (ring) => ({ rx: inner.rx + 260 + (ring - 2) * STEP_RX, ry: Math.max(inner.ry + 20, 160 + (ring - 2) * STEP_RY) }), fixed);
  for (const [id, at] of placement.positions) {
    positions.set(id, at);
  }

  for (const [id, side] of placement.sides) {
    sides.set(id, side);
  }

  for (const [ring, ellipse] of placement.ellipses) {
    ellipses.set(ring, ellipse);
  }

  for (let ring = 2; ring <= last; ring += 1) {
    order.push(...(forest.byRing.get(ring) ?? []));
  }

  return { positions, sides, ellipses, order, angles };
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
    const distance = Math.abs((((gap.middle - wanted) % TAU) + 3 * Math.PI) % TAU - Math.PI);
    if (gap.width >= widest * 0.5 && distance < pickDistance) {
      pick = gap;
      pickDistance = distance;
    }
  }

  return onEllipse(ellipse.rx, ellipse.ry, pick.middle);
}

/** How far each connection bends: 0 for the only one between a pair, else spread either side of the straight line, so that connections between one pair do not lie on each other. */
function bendsOf(edges: readonly GraphEdge[]): Map<string, number> {
  const groups = new Map<string, GraphEdge[]>();
  for (const edge of edges) {
    const key = compare(edge.from, edge.to) < 0 ? `${edge.from}\u0000${edge.to}` : `${edge.to}\u0000${edge.from}`;
    const group = groups.get(key);
    if (group === undefined) {
      groups.set(key, [edge]);
    } else {
      group.push(edge);
    }
  }

  const bends = new Map<string, number>();
  for (const group of groups.values()) {
    group.forEach((edge, index) => {
      const sign = compare(edge.from, edge.to) < 0 ? 1 : -1;
      bends.set(edge.id, group.length === 1 ? 0 : sign * (index - (group.length - 1) / 2) * BEND);
    });
  }

  return bends;
}

/**
 * The layout of a graph. `steps` is how many rings are drawn (and so how many are in `rings`), more if a node is on an outer one. A graph of more than `LABELLED_NODE_LIMIT` nodes is laid out without room for labels, since
 * it draws none but those of the centre, the selection, the focus and the hover. The same model, kind and steps always give the same layout.
 */
export function layoutGraph(model: GraphModel, kind: GraphLayoutKind, steps: number): GraphLayout {
  const texts = new Map<string, Texts>();
  for (const node of model.nodes) {
    texts.set(node.id, {
      labels: LABEL_LEVELS.map((max) => truncateMiddle(node.label, max)),
      sublabel: node.sublabel === undefined || node.sublabel === '' ? undefined : truncateMiddle(node.sublabel, SUBLABEL_MAX_CHARS),
      hidden: hiddenOf(node),
    });
  }

  const centreId = model.centre?.id;
  const labels = model.nodes.length <= LABELLED_NODE_LIMIT;
  const measure: Measure = {
    body: (id, x, y) => bodyBox(x, y, id === centreId, texts.get(id)!.hidden),
    label: (id, x, y, side, level = 0) => {
      const text = texts.get(id)!;
      return labels ? labelRect(x, y, id === centreId, side, wording(text, level), level < SUBLABEL_LEVELS ? text.sublabel : undefined) : undefined;
    },
    levels: new Map(),
  };
  let outer = 0;
  for (const node of model.nodes) {
    outer = Math.max(outer, model.rings.get(node.id) ?? 0);
  }

  const last = Math.max(outer, Number.isFinite(steps) ? Math.max(0, Math.floor(steps)) : 0);
  const arranged = kind === 'layers' ? arrangeLayers(model, measure, last) : arrangeRings(model, measure, last);

  const nodes: PlacedNode[] = [];
  const byId = new Map<string, PlacedNode>();
  let bounds: GraphRect | undefined;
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
    const labelled = labels;
    const placed: PlacedNode = { id, x, y, radius: bodyRadius(centre), centre, ring: model.rings.get(id) ?? 0, side, labelled, label: wording(text, level), sublabel: level < SUBLABEL_LEVELS ? text.sublabel : undefined, hidden: text.hidden, box: labelled ? fullBox(measure, id, x, y, side) : measure.body(id, x, y) };
    nodes.push(placed);
    byId.set(id, placed);
    bounds = unite(bounds, placed.box);
    content = unite(content, placed.box);
  }

  const bends = bendsOf(model.edges);
  const edges: PlacedEdge[] = [];
  for (const edge of model.edges) {
    const from = byId.get(edge.from);
    const to = byId.get(edge.to);
    if (from === undefined || to === undefined) {
      continue;
    }

    const route = routeBetween(from, from.centre, to, to.centre, bends.get(edge.id) ?? 0);
    const [tip, left, right] = route.arrow;
    edges.push({
      id: edge.id,
      from: edge.from,
      to: edge.to,
      route: {
        x1: round(route.x1),
        y1: round(route.y1),
        x2: round(route.x2),
        y2: round(route.y2),
        cx: route.cx === undefined ? undefined : round(route.cx),
        cy: route.cy === undefined ? undefined : round(route.cy),
        arrow: [roundPoint(tip), roundPoint(left), roundPoint(right)],
        labelAt: roundPoint(route.labelAt),
      },
      label: edge.label === undefined || edge.label === '' ? undefined : truncateMiddle(edge.label, EDGE_LABEL_MAX_CHARS),
    });
  }

  const rings: PlacedRing[] = [];
  for (let step = 1; step <= (kind === 'layers' ? 0 : last); step += 1) {
    const ellipse = arranged.ellipses.get(step) ?? { rx: BASE_RX + STEP_RX * (step - 1), ry: BASE_RY + STEP_RY * (step - 1) };
    const onRing: number[] = [];
    for (const node of model.nodes) {
      const angle = arranged.angles.get(node.id);
      if (model.rings.get(node.id) === step && angle !== undefined) {
        onRing.push(angle);
      }
    }

    rings.push({ step, cx: 0, cy: 0, rx: round(ellipse.rx), ry: round(ellipse.ry), labelAt: roundPoint(ringLabelAt(ellipse, onRing)), populated: onRing.length > 0 });
    bounds = unite(bounds, { x0: -ellipse.rx, y0: -ellipse.ry, x1: ellipse.rx, y1: ellipse.ry });
  }

  const nothing: GraphRect = { x0: 0, y0: 0, x1: 0, y1: 0 };
  return { nodes, byId, edges, rings, bounds: bounds ?? nothing, content: content ?? nothing };
}
