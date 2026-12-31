import { lineTone, sameTone } from './lineTone';
import { crowded, emptyGrid, put, type Grid } from './boxGrid';
import type {
  GraphPoint,
  GraphRect,
  GraphScene,
  GraphSceneEdge,
  GraphSceneIcon,
  GraphSceneNode,
  GraphScenePath,
  GraphSceneRing,
  GraphSceneSlot,
} from './engine';
import {
  CHAR_WIDTH,
  DOCKED_LIMIT,
  EDGE_LABEL_MAX_CHARS,
  flowDockBoxes,
  flowLabel,
  flowPillBox,
  nodeSublabel,
  onEllipse,
  truncateMiddle,
  unite,
} from './geometry';
import type { GraphLayout, PlacedEdge, PlacedRing } from './layout';
import { sameNodeExceptStatus, sameStatus, type GraphModel } from './model';
import { pathPoint } from './path';
import type { ShapedGraph } from './shape';
import { nodeStatus, stackLeaves, type GraphStatus } from './status';
import type { CanvasEdge, CanvasNode, GraphKind, GraphSlot } from './types';

// The scene: the laid-out graph with every decision about how a node and a connection look already made, as plain data. The baseline draws it and an engine is given it, so both draw the same thing. It does not hold what
// changes often (the selection, the focus, the hover, the viewport): those come beside it, so that moving the pointer never builds a scene.

/** The glyph and hue of a node whose kind the caller did not name: a box in the muted hue, so that nothing is left undrawn. */
const UNKNOWN_KIND: GraphKind = { label: '', hue: 'gray', glyph: 'box' };

/** How far from a node's centre a slot's centre is, above or below it (clear of the node's own label), and the gap beside it for left and right. */
const SLOT_DISTANCE = 108;
const SLOT_GAP = 44;
const SLOT_HEIGHT = 24;
const RING_LABEL_HEIGHT = 16;
/** How far a ring's word keeps from the room of a node, a slot and another ring's word. */
const RING_WORD_GAP = 2;
/** The places tried for a ring's word, evenly round its ellipse, besides the one the layout chose. */
const RING_WORD_PLACES = 120;

/** The room a ring's word takes when it is centred on a point: its text, with the halo that keeps a line from cutting it. */
function wordBox(label: string, at: GraphPoint): GraphRect {
  const half = Math.ceil(label.length * CHAR_WIDTH) / 2;
  return {
    x0: at.x - half,
    y0: at.y - RING_LABEL_HEIGHT / 2,
    x1: at.x + half,
    y1: at.y + RING_LABEL_HEIGHT / 2,
  };
}

/** Whether a word centred on `at` keeps clear of every box in `taken`. */
function clearWord(taken: Grid, label: string, at: GraphPoint): boolean {
  const { x0, y0, x1, y1 } = wordBox(label, at);
  return !crowded(
    taken,
    x0 - RING_WORD_GAP,
    y0 - RING_WORD_GAP,
    x1 + RING_WORD_GAP,
    y1 + RING_WORD_GAP,
  );
}

/** The place on a ring's ellipse for its word: the one the layout chose when nothing is there, else the nearest round the ellipse (on either side of it) where nothing is, or none. */
function clearPlace(ring: PlacedRing, label: string, taken: Grid): GraphPoint | undefined {
  if (clearWord(taken, label, ring.labelAt)) {
    return ring.labelAt;
  }

  // The place the layout chose is at an angle of the ellipse; the others are the same distance apart each side of it, nearest first.
  const start = Math.atan2(
    (ring.labelAt.y - ring.cy) / ring.ry,
    (ring.labelAt.x - ring.cx) / ring.rx,
  );
  for (let near = 1; near <= RING_WORD_PLACES / 2; near += 1) {
    for (const side of [1, -1]) {
      const there = onEllipse(
        ring.rx,
        ring.ry,
        start + (side * near * 2 * Math.PI) / RING_WORD_PLACES,
      );
      // Rounded to a hundredth, as the layout rounds its positions.
      const at = {
        x: Math.round((ring.cx + there.x) * 100) / 100,
        y: Math.round((ring.cy + there.y) * 100) / 100,
      };
      if (clearWord(taken, label, at)) {
        return at;
      }
    }
  }

  return undefined;
}

/**
 * The words of the rings. The layout puts a ring's word in the widest gap between the nodes on that ring, which keeps it off those nodes but not off the label of a node on another ring, or of one on this ring whose long name reaches across the ellipse, so
 * the word keeps that place only when it is clear of the room of every node (body, label and pill), of every slot and of the words of the rings inside it, and otherwise takes the nearest place round its ellipse that is. A ring with no such place is drawn
 * without its word: the rings are decoration, and a word over a name is worse than none.
 */
function ringsOf(
  layout: GraphLayout,
  ringLabel: (step: number) => string,
  taken: Grid,
): GraphSceneRing[] {
  return layout.rings.map((ring) => {
    const shape = { step: ring.step, cx: ring.cx, cy: ring.cy, rx: ring.rx, ry: ring.ry };
    const label = ringLabel(ring.step);
    if (label === '') {
      return { ...shape, label, labelAt: ring.labelAt };
    }

    const at = clearPlace(ring, label, taken);
    if (at === undefined) {
      return { ...shape, label: '', labelAt: ring.labelAt };
    }

    put(taken, wordBox(label, at));
    return { ...shape, label, labelAt: at };
  });
}

/** The stops along a connection tried for its word, as shares of the way from its start: each side of the middle, nearest first, and never near an end, where the head and the node are. */
const EDGE_WORD_STOPS = [0.44, 0.56, 0.38, 0.62, 0.32, 0.68, 0.26, 0.74] as const;

/** At rest a bundle shows just its count. The full label supplied by shaping already includes it. */
export function bundleLabel(path: GraphScenePath): string | undefined {
  return path.count !== undefined && path.count > 1 ? `×${String(path.count)}` : undefined;
}

/** Whether a leg of a square line passes through a box. */
function crosses({ kind, points }: GraphScenePath, box: GraphRect): boolean {
  for (let i = 1; kind === 'elbow' && i < points.length; i += 1) {
    const a = points[i - 1]!;
    const b = points[i]!;
    if (
      Math.min(a.x, b.x) <= box.x1 &&
      Math.max(a.x, b.x) >= box.x0 &&
      Math.min(a.y, b.y) <= box.y1 &&
      Math.max(a.y, b.y) >= box.y0
    ) {
      return true;
    }
  }

  return false;
}

/** Try the middle, then the nearest stops along the routed line, clear of names, slots and visible words, and first where no other line runs. */
export function placeEdgeWord(
  path: GraphScenePath,
  middle: GraphPoint,
  label: string,
  taken: Grid,
  others: readonly GraphScenePath[] = [],
): GraphPoint | undefined {
  // Lines that share an end share a stretch before it: a word there reads as the word of any of them.
  const isShared = (at: GraphPoint) => {
    const box = wordBox(label, at);
    return others.some((other) => crosses(other, box));
  };

  let shared: GraphPoint | undefined;
  if (clearWord(taken, label, middle)) {
    if (!isShared(middle)) {
      return middle;
    }

    shared = middle;
  }

  for (const share of EDGE_WORD_STOPS) {
    const at = pathPoint(path, share);
    // Rounded to a hundredth, as the layout rounds its positions.
    const rounded = { x: Math.round(at.x * 100) / 100, y: Math.round(at.y * 100) / 100 };
    if (clearWord(taken, label, rounded)) {
      if (!isShared(rounded)) {
        return rounded;
      }

      shared ??= rounded;
    }
  }

  return shared;
}

export function kindOf(kinds: Readonly<Record<string, GraphKind>>, key: string): GraphKind {
  return kinds[key] ?? UNKNOWN_KIND;
}

/** Give the first three present, working nodes in reading order a turning arc. Selection and hover change paint order, not reading order. */
export function progressLimit<T>(
  items: readonly T[],
  nodeOf: (item: T) => Pick<CanvasNode, 'state' | 'activity'>,
): number {
  let remaining = 3;
  for (let i = 0; i < items.length; i += 1) {
    const node = nodeOf(items.at(i)!);
    if (node.state === 'present' && node.activity === 'progress') {
      remaining -= 1;
      if (remaining === 0) {
        return i;
      }
    }
  }

  return items.length;
}

// Rings may have had to drop a second line. A flow always reserves room, even when it began empty.
function secondLine(
  drawn: string | undefined,
  node: CanvasNode,
  form: GraphSceneNode['form'],
): string | undefined {
  if ((form === undefined && drawn === undefined) || drawn === node.sublabel) {
    return drawn;
  }

  return nodeSublabel(node.sublabel, form);
}

/** A fresh read can reconstruct every chip. Order and full text matter, not array identity or the visible cut. */
export function sameChips(a: CanvasNode['chips'], b: CanvasNode['chips']): boolean {
  if (a === b) {
    return true;
  }

  if (a === undefined || b === undefined) {
    return false;
  }

  if (a.length !== b.length) {
    return false;
  }

  for (let i = 0; i < a.length; i += 1) {
    const left = a.at(i)!;
    const right = b.at(i)!;
    if (
      left !== right &&
      (left.id !== right.id ||
        left.text !== right.text ||
        left.tip !== right.tip ||
        left.icon !== right.icon ||
        left.tone !== right.tone)
    ) {
      return false;
    }
  }

  return true;
}

/** A retained fold can have new observations on both the visible originals and its hidden members. */
export function sameObservedNode(a: CanvasNode, b: CanvasNode): boolean {
  return (
    a === b ||
    (sameNodeExceptStatus(a, b) &&
      sameStatus(a.status, b.status) &&
      a.fold?.dock === b.fold?.dock &&
      a.fold?.stackAt === b.fold?.stackAt &&
      a.fold?.stackOnNeighbour === b.fold?.stackOnNeighbour &&
      a.findings?.count === b.findings?.count &&
      a.findings?.severity === b.findings?.severity &&
      sameChips(a.chips, b.chips))
  );
}

/** Resolve the shape's ids once, retaining the original objects and unchanged arrays across paint updates. */
function originalsOf(
  ids: readonly string[] | undefined,
  originals: ReadonlyMap<string, CanvasNode> | undefined,
  previous?: readonly CanvasNode[],
  omit?: ReadonlySet<string>,
): readonly CanvasNode[] | undefined {
  if (ids === undefined || originals === undefined) {
    return undefined;
  }

  let changed: CanvasNode[] | undefined;
  let count = 0;
  for (const id of ids) {
    if (omit?.has(id)) {
      continue;
    }

    const original = originals.get(id)!;
    const prior = previous?.[count];
    if (changed === undefined && (prior === undefined || !sameObservedNode(prior, original))) {
      changed = previous?.slice(0, count) ?? [];
    }

    changed?.push(original);
    count += 1;
  }

  return changed ?? (previous?.length === count ? previous : previous?.slice(0, count));
}

function iconOf(
  node: CanvasNode,
  kind: GraphKind,
  icons: ReadonlyMap<string, GraphSceneIcon>,
): GraphSceneIcon {
  const resolved = icons.get(node.id);
  return resolved ?? { glyph: kind.glyph, src: undefined, mode: undefined, tone: undefined };
}

/** The same layout, kinds, icons, rings and slots. Only copy the nodes whose paint changed, never mutating a frame an engine can still hold. */
export function repaintNodes(
  scene: GraphScene,
  model: GraphModel,
  shaped?: ShapedGraph,
  originals?: ReadonlyMap<string, CanvasNode>,
  paint?: GraphStatus,
): GraphScene {
  const leaves = paint === undefined ? stackLeaves(shaped) : paint.stackLeaves;
  let nodes: GraphSceneNode[] | undefined;
  for (let i = 0; i < scene.nodes.length; i += 1) {
    const drawn = scene.nodes.at(i)!;
    const node = model.byId.get(drawn.id)!;
    const dimmed = node.dimmed === true;
    const { form } = drawn;
    const members =
      form === 'stack' || form === 'summary'
        ? originalsOf(
            shaped?.members.get(node.id),
            originals,
            drawn.members,
            form === 'stack' ? leaves : undefined,
          )
        : undefined;
    const docked =
      form === 'card'
        ? originalsOf(shaped?.docked.get(node.id), originals, drawn.docked)
        : undefined;
    const sublabel =
      form !== undefined && drawn.fullSublabel === node.sublabel
        ? drawn.sublabel
        : secondLine(drawn.sublabel, node, form);
    const changed =
      form !== undefined &&
      (drawn.fullLabel !== node.label ||
        drawn.stateLabel !== node.stateLabel ||
        drawn.reason !== node.reason ||
        drawn.identifier !== node.identifier ||
        drawn.fullSublabel !== node.sublabel ||
        drawn.members !== members ||
        drawn.docked !== docked);
    const status = form === undefined ? undefined : nodeStatus(node);
    const facts = form !== undefined && node.state === 'present' ? node : undefined;
    const chips = facts?.chips;
    const findings = facts?.findings;
    const rollup = paint?.rollups.get(node.id);
    const failures = paint?.failures.get(node.id);
    const statusChanged =
      !sameStatus(drawn.status, status) ||
      drawn.rollup?.role !== rollup?.role ||
      drawn.rollup?.affected !== rollup?.affected ||
      drawn.rollup?.moving !== rollup?.moving ||
      drawn.rollup?.observed !== rollup?.observed ||
      drawn.rollup?.total !== rollup?.total ||
      drawn.failures?.role !== failures?.role ||
      drawn.failures?.count !== failures?.count;
    const chipsChanged = !sameChips(drawn.chips, chips);
    const findingsChanged =
      drawn.findings?.count !== findings?.count || drawn.findings?.severity !== findings?.severity;
    if (
      changed ||
      statusChanged ||
      chipsChanged ||
      findingsChanged ||
      drawn.state !== node.state ||
      drawn.activity !== node.activity ||
      drawn.mark !== node.mark ||
      drawn.dimmed !== dimmed ||
      drawn.sublabel !== sublabel
    ) {
      nodes ??= scene.nodes.slice();
      const next = {
        ...drawn,
        sublabel,
        state: node.state,
        activity: node.activity,
        mark: node.mark,
        dimmed,
        ...(changed
          ? {
              label: flowLabel(node.label, form, node.width),
              fullLabel: node.label,
              stateLabel: node.stateLabel,
              reason: node.reason,
              identifier: node.identifier,
              fullSublabel: node.sublabel,
              members,
              docked,
            }
          : undefined),
      };
      if (chipsChanged) {
        if (chips === undefined) {
          delete next.chips;
        } else {
          next.chips = chips;
        }
      }

      if (findingsChanged) {
        if (findings === undefined) {
          delete next.findings;
        } else {
          next.findings = findings;
        }
      }

      if (statusChanged) {
        if (status === undefined) {
          delete next.status;
        } else {
          next.status = status;
        }

        if (rollup === undefined) {
          delete next.rollup;
        } else {
          next.rollup = rollup;
        }

        if (failures === undefined) {
          delete next.failures;
        } else {
          next.failures = failures;
        }
      }

      nodes[i] = next;
    }
  }

  return nodes === undefined ? scene : { ...scene, nodes };
}

const NO_TONE = { tone: undefined, meaning: undefined } as const;

function showsArrow(edge: CanvasEdge): boolean {
  const role = edge.role ?? 'reference';
  return (
    edge.directed !== false &&
    edge.state !== 'unavailable' &&
    (role === 'flow' || role === 'reference')
  );
}

/** Both sequences are in edge-id order. Waiting endpoints can leave gaps in the scene. A change
 * of availability can restore an arrow, so read its original points from the retained route. A change
 * of status reuses the route, the arrow, the placed word and every other line, including a bundle's representative. */
export function repaintEdges(
  scene: GraphScene,
  model: GraphModel,
  layout: GraphLayout,
  paint?: GraphStatus,
): GraphScene {
  let edges: GraphSceneEdge[] | undefined;
  let cursor = 0;
  for (let i = 0; i < scene.edges.length; i += 1) {
    const drawn = scene.edges.at(i)!;
    while (model.edges.at(cursor)!.id !== drawn.id) {
      cursor += 1;
    }

    const edge = model.edges.at(cursor++)!;
    const arrow = showsArrow(edge) ? layout.edges.at(i)!.route.arrow : undefined;
    const dimmed = edge.dimmed === true;
    const weak = edge.strength === 'weak';
    const status = paint?.edges.get(edge.id);
    const tone = lineTone(edge) ?? NO_TONE;
    if (
      drawn.state !== edge.state ||
      drawn.mark !== edge.mark ||
      drawn.dimmed !== dimmed ||
      drawn.weak !== weak ||
      drawn.arrow !== arrow ||
      !sameTone(drawn, tone) ||
      drawn.status?.role !== status?.role
    ) {
      edges ??= scene.edges.slice();
      const next = { ...drawn, state: edge.state, mark: edge.mark, dimmed, weak, arrow, ...tone };
      if (status === undefined) {
        delete next.status;
      } else {
        next.status = status;
      }

      edges[i] = next;
    }
  }

  return edges === undefined ? scene : { ...scene, edges };
}

/** Where a slot goes: on its side of its node. */
function placeSlots(layout: GraphLayout, slots: readonly GraphSlot[]): GraphSceneSlot[] {
  const result: GraphSceneSlot[] = [];
  for (const slot of slots) {
    const at = layout.byId.get(slot.nodeId);
    if (at === undefined) {
      continue;
    }

    const width = Math.max(64, Math.ceil(slot.label.length * CHAR_WIDTH) + 28);
    const left = at.form === undefined ? at.x - at.radius : at.box.x0;
    const right = at.form === undefined ? at.x + at.radius : at.box.x1;
    const x =
      slot.side === 'left'
        ? left - SLOT_GAP - width / 2
        : slot.side === 'right'
          ? right + SLOT_GAP + width / 2
          : at.x;
    const y =
      slot.side === 'above'
        ? at.y - SLOT_DISTANCE
        : slot.side === 'below'
          ? at.y + SLOT_DISTANCE
          : at.y;
    result.push({ id: slot.id, nodeId: slot.nodeId, x, y, width, label: slot.label });
  }

  return result;
}

function slotBox({ x, y, width }: GraphSceneSlot): GraphRect {
  return { x0: x - width / 2, y0: y - SLOT_HEIGHT / 2, x1: x + width / 2, y1: y + SLOT_HEIGHT / 2 };
}

/** The word a line has: its label, cut to fit, and the count of the lines it stands for. */
function wordsOf(
  edge: CanvasEdge,
  placed: PlacedEdge,
  flow: boolean,
): { readonly label: string | undefined; readonly count: string | undefined } {
  const label =
    !flow || placed.label === edge.label
      ? placed.label
      : edge.label
        ? truncateMiddle(edge.label, EDGE_LABEL_MAX_CHARS)
        : undefined;
  return { label, count: bundleLabel(placed.route.path) };
}

/** For each line of a layout, in its order, where its word is clear of what is drawn, or nothing: x and y in turn, NaN for none. */
export type WordPlaces = Float64Array;

/** The square lines of a flow by the cards they join. */
function pathsByEnd(layout: GraphLayout): ReadonlyMap<string, readonly GraphScenePath[]> {
  const byEnd = new Map<string, GraphScenePath[]>();
  for (const {
    from,
    to,
    route: { path },
  } of layout.edges) {
    for (const end of from === to ? [from] : [from, to]) {
      const held = byEnd.get(end);
      if (held === undefined) {
        byEnd.set(end, [path]);
      } else {
        held.push(path);
      }
    }
  }

  return byEnd;
}

/** Between two cards with more lines than this, hardly a place is free of them all, and to look costs the square of their number. */
const BESIDE_LIMIT = 16;

function othersOf(
  byEnd: ReadonlyMap<string, readonly GraphScenePath[]> | undefined,
  { from, to }: CanvasEdge,
  own: GraphScenePath,
): readonly GraphScenePath[] {
  const [out, into] = [byEnd?.get(from) ?? [], byEnd?.get(to) ?? []];
  return out.length + into.length > BESIDE_LIMIT
    ? []
    : [...out, ...into].filter((path) => path !== own);
}

function placeWords(
  taken: Grid,
  edgeOf: ReadonlyMap<string, CanvasEdge>,
  layout: GraphLayout,
): WordPlaces {
  const flow = layout.flow !== undefined;
  const places = new Float64Array(layout.edges.length * 2).fill(NaN);
  const beside = flow ? pathsByEnd(layout) : undefined;
  for (const [index, placed] of layout.edges.entries()) {
    const edge = edgeOf.get(placed.id);
    if (edge === undefined) {
      continue;
    }

    const { route } = placed;
    const { label, count } = wordsOf(edge, placed, flow);
    const word = label ?? count;
    const at =
      word === undefined
        ? undefined
        : placeEdgeWord(
            route.path,
            route.labelAt,
            word,
            taken,
            count === undefined ? undefined : othersOf(beside, edge, route.path),
          );
    if (at !== undefined) {
      places[index * 2] = at.x;
      places[index * 2 + 1] = at.y;
    }

    // Flow words appear on interaction only. Reserve space for what stays visible: bundle counts and the clear words on rings.
    const visible = !flow && (label === undefined || at !== undefined) ? label : count;
    if (visible !== undefined) {
      put(taken, wordBox(visible, at ?? route.labelAt));
    }
  }

  return places;
}

const byEdgeId = (model: GraphModel): ReadonlyMap<string, CanvasEdge> =>
  new Map(model.edges.map((edge) => [edge.id, edge] as const));

/** The places `buildScene` gives the words of a flow's lines. The worker makes them with the layout: following every line is the larger part of making a scene. */
export function flowWordPlaces(
  model: GraphModel,
  layout: GraphLayout,
  docked: ReadonlyMap<string, readonly string[]> | undefined,
  slots: readonly GraphSlot[] = [],
): WordPlaces {
  const taken = emptyGrid();
  for (const { id, form, box, hidden } of layout.nodes) {
    put(taken, box);
    const pills = form === 'card' ? docked?.get(id) : undefined;
    if (pills !== undefined) {
      for (const dock of flowDockBoxes(box, pills.length)) {
        put(taken, dock);
      }
    }

    if (form !== undefined && form !== 'dot' && hidden > 0) {
      put(taken, flowPillBox(box, hidden, pills !== undefined));
    }
  }

  for (const slot of placeSlots(layout, slots)) {
    put(taken, slotBox(slot));
  }

  return placeWords(taken, byEdgeId(model), layout);
}

/** A scene and what it was made from, with the same kinds as the next one. */
export type SceneBefore = {
  readonly model: GraphModel;
  readonly layout: GraphLayout;
  readonly scene: GraphScene;
};

/**
 * The scene of a graph: the nodes in reading order with their kind's hue and the icon they draw (the kind's glyph unless `icons` has one resolved for the node), the connections with their lines, the rings with their words
 * (`ringLabel` gives each its label) and the slots, placed on their side of their node. The bounds include the slots, so that a fit shows them.
 * `words` are the places the worker found for a flow's words. A card or line of `before` that was made from the same things is taken as it is.
 */
export function buildScene(
  model: GraphModel,
  layout: GraphLayout,
  kinds: Readonly<Record<string, GraphKind>>,
  icons: ReadonlyMap<string, GraphSceneIcon>,
  ringLabel: (step: number) => string,
  slots: readonly GraphSlot[] = [],
  shaped?: ShapedGraph,
  originals?: ReadonlyMap<string, CanvasNode>,
  paint?: GraphStatus,
  words?: WordPlaces,
  before?: SceneBefore,
): GraphScene {
  const nodes: GraphSceneNode[] = [];
  // What the words keep clear of.
  const taken = words === undefined || layout.rings.length > 0 ? emptyGrid() : undefined;
  if (taken !== undefined) {
    for (const { box } of layout.nodes) {
      put(taken, box);
    }
  }

  let bounds = layout.bounds;
  let content = layout.content;
  function reserve(box: GraphRect) {
    if (taken !== undefined) {
      put(taken, box);
    }

    const next = unite(bounds, box);
    content = bounds === content ? next : unite(content, box);
    bounds = next;
  }

  const leaves = paint === undefined ? stackLeaves(shaped) : paint.stackLeaves;
  const drawnNodes =
    before === undefined
      ? undefined
      : new Map(before.scene.nodes.map((node) => [node.id, node] as const));
  for (const placed of layout.nodes) {
    const node = model.byId.get(placed.id);
    if (node === undefined) {
      continue;
    }

    const kind = kindOf(kinds, node.kind);
    const { form, box } = placed;
    const members =
      form === 'stack' || form === 'summary'
        ? originalsOf(
            shaped?.members.get(node.id),
            originals,
            undefined,
            form === 'stack' ? leaves : undefined,
          )
        : undefined;
    const docked =
      form === 'card' ? originalsOf(shaped?.docked.get(node.id), originals) : undefined;
    let dockedBoxes: GraphSceneNode['dockedBoxes'];
    let dockedVisuals: GraphSceneNode['dockedVisuals'];
    if (docked !== undefined) {
      dockedBoxes = flowDockBoxes(box, docked.length);
      for (const dock of dockedBoxes) {
        reserve(dock);
      }

      const visuals = [];
      for (let i = 0; i < Math.min(docked.length, DOCKED_LIMIT); i += 1) {
        const leaf = docked.at(i)!;
        const leafKind = kindOf(kinds, leaf.kind);
        visuals.push({
          icon: iconOf(leaf, leafKind, icons),
          hue: leafKind.hue,
          kindLabel: leafKind.label,
        });
      }

      dockedVisuals = visuals;
    }

    if (form !== undefined && form !== 'dot' && placed.hidden > 0) {
      reserve(flowPillBox(box, placed.hidden, docked !== undefined));
    }

    const status = form === undefined ? undefined : nodeStatus(node);
    const facts = form !== undefined && node.state === 'present' ? node : undefined;
    const chips = facts?.chips;
    const findings = facts?.findings;
    const rollup = paint?.rollups.get(node.id);
    const failures = paint?.failures.get(node.id);
    const icon = iconOf(node, kind, icons);
    const scope = form === undefined ? undefined : layout.groupPaths?.get(node.id)?.at(-1);
    const drawn = drawnNodes?.get(node.id);
    // A stack or a summary has a rollup and members, and is made anew.
    if (
      drawn !== undefined &&
      members === undefined &&
      docked === undefined &&
      drawn.docked === undefined &&
      before!.layout.byId.get(node.id) === placed &&
      before!.model.byId.get(node.id) === node &&
      drawn.scope === scope &&
      drawn.failures === failures &&
      drawn.icon.glyph === icon.glyph &&
      drawn.icon.src === icon.src &&
      drawn.icon.mode === icon.mode &&
      drawn.icon.tone === icon.tone
    ) {
      nodes.push(drawn);
      continue;
    }

    nodes.push({
      id: node.id,
      ...(status === undefined ? undefined : { status }),
      ...(chips === undefined ? undefined : { chips }),
      ...(findings === undefined ? undefined : { findings }),
      ...(rollup === undefined ? undefined : { rollup }),
      ...(failures === undefined ? undefined : { failures }),
      x: placed.x,
      y: placed.y,
      radius: placed.radius,
      centre: placed.centre,
      label:
        form === undefined || placed.label === node.label
          ? placed.label
          : flowLabel(node.label, form, node.width),
      sublabel: secondLine(placed.sublabel, node, form),
      ...(form === undefined
        ? undefined
        : {
            form,
            box,
            fullLabel: node.label,
            fullSublabel: node.sublabel,
            stateLabel: node.stateLabel,
            reason: node.reason,
            identifier: node.identifier,
            kindLabel: kind.label,
            scope,
            members,
            docked,
            dockedBoxes,
            dockedVisuals,
          }),
      labelSide: placed.side,
      labelled: placed.labelled,
      hue: kind.hue,
      state: node.state,
      activity: node.activity,
      mark: node.mark,
      dimmed: node.dimmed === true,
      hiddenConnections: placed.hidden,
      icon,
    });
  }

  const placedSlots = placeSlots(layout, slots);
  for (const slot of placedSlots) {
    reserve(slotBox(slot));
  }

  const edges: GraphSceneEdge[] = [];
  const edgeOf = byEdgeId(model);
  const places = words ?? placeWords(taken!, edgeOf, layout);
  const flow = layout.flow !== undefined;
  const drawnEdges =
    before === undefined
      ? undefined
      : new Map(before.scene.edges.map((edge) => [edge.id, edge] as const));
  const priorEdges = before === undefined ? undefined : new Set(before.model.edges);
  for (const [index, placed] of layout.edges.entries()) {
    const edge = edgeOf.get(placed.id);
    if (edge === undefined) {
      continue;
    }

    const { route } = placed;
    const x = places[index * 2]!;
    const y = places[index * 2 + 1]!;
    const clear = !Number.isNaN(x);
    const status = paint?.edges.get(edge.id);
    const spine =
      layout.flow === undefined
        ? undefined
        : route.path.kind === 'elbow' || layout.flow.reversed.has(edge.id);
    const drawn = drawnEdges?.get(edge.id);
    // The arrowhead is made from the path.
    if (
      drawn !== undefined &&
      flow &&
      priorEdges!.has(edge) &&
      drawn.path === route.path &&
      drawn.spine === spine &&
      drawn.status === status &&
      drawn.labelAt.x === (clear ? x : route.labelAt.x) &&
      drawn.labelAt.y === (clear ? y : route.labelAt.y)
    ) {
      edges.push(drawn);
      continue;
    }

    const { label } = wordsOf(edge, placed, flow);
    const labelled = !flow && (label === undefined || clear);
    const labelAt = clear ? { x, y } : route.labelAt;
    const role = edge.role ?? 'reference';
    edges.push({
      id: edge.id,
      ...(status === undefined ? undefined : { status }),
      from: edge.from,
      to: edge.to,
      // Spine connections route as elbows, except self-loops, which the ranker marks reversed.
      ...(spine === undefined ? undefined : { spine }),
      ...(spine === false && (role === 'reference' || role === 'placement')
        ? { quiet: true }
        : undefined),
      path: route.path,
      arrow: showsArrow(edge) ? route.arrow : undefined,
      label,
      labelAt,
      labelled,
      state: edge.state,
      mark: edge.mark,
      dimmed: edge.dimmed === true,
      weak: edge.strength === 'weak',
      ...(edge.equivalent === true ? { equivalent: true } : undefined),
      ...lineTone(edge),
    });
  }

  const rings = taken === undefined ? [] : ringsOf(layout, ringLabel, taken);
  for (const [index, ring] of rings.entries()) {
    if (ring.label !== '' && layout.rings[index]?.populated) {
      // The word of a ring that has nodes on it is drawn on its ellipse, centred on `labelAt`: it is part of what a fit shows, though the ellipse is not. The word of an empty ring is not: it would pull the picture of the nodes off the middle.
      content = unite(content, wordBox(ring.label, ring.labelAt));
    }
  }

  const scene: GraphScene = {
    nodes,
    edges,
    rings,
    slots: placedSlots,
    centreId: model.centre?.id,
    bounds,
    content,
  };
  return layout.groups === undefined ? scene : { ...scene, groups: layout.groups };
}

/** Equal plain data, whatever its identity. The originals in it are mostly the same objects, so few are read. */
function sameData(a: unknown, b: unknown): boolean {
  if (Object.is(a, b)) {
    return true;
  }

  if (
    typeof a !== 'object' ||
    typeof b !== 'object' ||
    a === null ||
    b === null ||
    Array.isArray(a) !== Array.isArray(b)
  ) {
    return false;
  }

  const [left, right] = [
    a as Readonly<Record<string, unknown>>,
    b as Readonly<Record<string, unknown>>,
  ];
  let keys = 0;
  for (const key in left) {
    keys += 1;
    if (!(key in right) || !sameData(left[key], right[key])) {
      return false;
    }
  }

  for (const _ in right) {
    keys -= 1;
  }

  return keys === 0;
}

function keep<T extends { readonly id: string }>(
  before: readonly T[],
  next: readonly T[],
): readonly T[] {
  const prior = new Map(before.map((item) => [item.id, item]));
  let same = before.length === next.length;
  const items = next.map((item, index) => {
    const old = prior.get(item.id);
    const drawn = old !== undefined && sameData(old, item) ? old : item;
    same &&= drawn === before[index];
    return drawn;
  });
  return same ? before : items;
}

/** The next scene with the cards and lines of the one before it wherever they are equal, so that an update draws only what changed. */
export function keepDrawn(before: GraphScene, next: GraphScene): GraphScene {
  return { ...next, nodes: keep(before.nodes, next.nodes), edges: keep(before.edges, next.edges) };
}
