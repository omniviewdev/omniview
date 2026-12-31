import { inkOf, sameTone } from './lineTone';
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { GraphRect, GraphScene, GraphSceneIcon, GraphSize } from './engine';
import { sceneGroup } from './flowFrames';
import { DOCKED_LIMIT, flowBox } from './geometry';
import { hiddenOf, layoutGraph, tidyGraph, type FlowOptions, type GraphLayout } from './layout';
import { layoutEngine, type LayoutChannel } from './layoutClient';
import {
  runJob,
  sameJob,
  wordsFound,
  type EngineJob,
  type JobResult,
  type LayoutJob,
  type ShapeJob,
} from './layoutJob';
import { observeGraph, type GraphModel, type GraphObservation } from './model';
import type { MotionIntent } from './motion';
import { patientSetter, type Patience } from './patientSetter';
import { buildScene, keepDrawn, repaintEdges, repaintNodes } from './scene';
import {
  isOverloaded,
  mergedLabel,
  openedIds,
  orderedGroups,
  shapeOpened,
  type OpenedInput,
  type OpenedShape,
  type ShapeInput,
  type ShapedGraph,
} from './shape';
import { graphStatus, type GraphStatus } from './status';
import type { CanvasEdge, CanvasNode, GraphCanvasReady, GraphGroup } from './types';
import { useNodeIcons } from './useNodeIcons';
import { WORDS } from './words';

/** Keep the fold decisions separate from the current paint of their originals. */
type Projection = {
  readonly input: OpenedInput;
  readonly shaped: OpenedShape;
  readonly originals: ReadonlyMap<string, CanvasNode> | undefined;
};

export type Drawing = {
  /** Why this drawing replaced the one before it: a watch update (`live`), a command, or a frame or stack the person closed or opened. Only an animated canvas reads it. */
  readonly intent: MotionIntent;
  readonly graph: GraphObservation;
  /** The originals as the caller gave them, read only while some node or line carries a live status. */
  readonly observation: GraphObservation | undefined;
  /** What the statuses of the originals say of each drawn card and line, or nothing while no status was given. */
  readonly paint: GraphStatus | undefined;
  readonly projection: Projection | undefined;
  readonly docked: ShapedGraph['docked'] | undefined;
  readonly iconSource: Pick<GraphModel, 'nodes'>;
  readonly fitKey: number;
  readonly fit: string | undefined;
  readonly steps: number;
  readonly layout: GraphLayout;
  readonly flow: FlowOptions;
  readonly kinds: GraphCanvasReady['kinds'];
  readonly icons: ReadonlyMap<string, GraphSceneIcon>;
  readonly ringLabels: GraphCanvasReady['ringLabels'];
  readonly slots: GraphCanvasReady['slots'];
  readonly scene: GraphScene;
  /** Picking needs paths and words, not the latest colour or stroke. */
  readonly hitEdges: GraphScene['edges'];
};

const NO_GROUPS: readonly GraphGroup[] = [];

function sameSequence<T>(
  a: readonly T[],
  b: readonly T[],
  equal: (a: T, b: T) => boolean,
): boolean {
  return (
    a === b ||
    (a.length === b.length &&
      b.every((item, index) => item === a[index] || equal(a.at(index)!, item)))
  );
}

function retain<T>(
  before: readonly T[] | undefined,
  next: readonly T[],
  equal: (a: T, b: T) => boolean,
): readonly T[] {
  return before !== undefined && sameSequence(before, next, equal) ? before : next;
}

/** Lane pins and spine roles are sets. A caller reordering the controls hasn't changed the lens. */
function retainSet<T>(
  before: readonly T[] | undefined,
  next: readonly T[],
  key: (item: T) => string | number,
): readonly T[] {
  if (before?.length !== next.length) {
    return next;
  }

  if (sameSequence(before, next, (a, b) => key(a) === key(b))) {
    return before;
  }

  const remaining = new Set(before.map(key));
  return next.every((item) => remaining.delete(key(item))) ? before : next;
}

function replace<T>(items: readonly T[], update: (item: T) => T): readonly T[] {
  let changed: T[] | undefined;
  for (let i = 0; i < items.length; i += 1) {
    const item = items.at(i)!;
    const next = update(item);
    if (next !== item) {
      changed ??= items.slice();
      changed[i] = next;
    }
  }

  return changed ?? items;
}

/** As in the model, the first original of each id wins. */
function byId<T extends { readonly id: string }>(items: readonly T[]): Map<string, T> {
  const result = new Map<string, T>();
  for (const item of items) {
    if (!result.has(item.id)) {
      result.set(item.id, item);
    }
  }

  return result;
}

/** No table for the usual same-order observation. Reordering unique ids isn't a topology change either. */
function sameInput<T extends { readonly id: string }>(
  a: readonly T[],
  b: readonly T[],
  equal: (a: T, b: T) => boolean,
): boolean {
  if (a === b || a.length !== b.length) {
    return a === b;
  }

  for (let i = 0; i < a.length; i += 1) {
    const old = a.at(i)!;
    const item = b.at(i)!;
    if (item === old) {
      continue;
    }

    if (old.id !== item.id) {
      const remaining = byId(a);
      for (const next of b) {
        const prior = remaining.get(next.id);
        if (prior === undefined || (prior !== next && !equal(prior, next))) {
          return false;
        }

        remaining.delete(next.id);
      }

      return true;
    }

    if (!equal(old, item)) {
      return false;
    }
  }

  return true;
}

function sameLine(a: CanvasEdge, b: CanvasEdge): boolean {
  return (
    a.id === b.id &&
    a.from === b.from &&
    a.to === b.to &&
    (a.role ?? 'reference') === (b.role ?? 'reference') &&
    (a.directed === false) === (b.directed === false) &&
    (a.equivalent === true) === (b.equivalent === true)
  );
}

/** How a line looks is what puts it in a bundle with others, or not (`connectionCode` in `shape.ts`). */
function sameLook(a: CanvasEdge, b: CanvasEdge): boolean {
  return (
    a.state === b.state && a.strength === b.strength && a.mark === b.mark && a.dimmed === b.dimmed
  );
}

function sameInk(a: CanvasEdge, b: CanvasEdge): boolean {
  return sameLine(a, b) && a.label === b.label && sameLook(a, b) && sameTone(a, b);
}

/** A line that stops looking like the others of its bundle leaves it, and one that starts to may join another: only a new shape can say which. */
function sameBundling(a: CanvasEdge, b: CanvasEdge): boolean {
  return sameLine(a, b) && sameLook(a, b);
}

function sameFrame(a: GraphGroup, b: GraphGroup): boolean {
  return (
    a.id === b.id &&
    a.parentId === b.parentId &&
    a.kind === b.kind &&
    a.arrange === b.arrange &&
    (a.collapsed === true) === (b.collapsed === true)
  );
}

function sameTitle(a: GraphGroup, b: GraphGroup): boolean {
  return sameFrame(a, b) && a.label === b.label && a.sublabel === b.sublabel && a.hue === b.hue;
}

function sameExpansion(a: ShapeInput['expanded'], b: ShapeInput['expanded']): boolean {
  if (a === b || a === undefined || b?.size !== a.size) {
    return a === b;
  }

  for (const id of a) {
    if (!b.has(id)) {
      return false;
    }
  }

  return true;
}

/** A frame the person closed or opened, or a stack or summary they opened, is not a watch update: its members fade as the frame resizes. */
function foldIntent(before: ShapeInput | undefined, after: ShapeInput | undefined): MotionIntent {
  if (before === undefined || after === undefined || before === after) {
    return 'live';
  }

  if (before.groups !== after.groups && before.groups !== undefined && after.groups !== undefined) {
    const prior = byId(before.groups);
    for (const group of orderedGroups(after.groups)) {
      const previous = prior.get(group.id);
      if (previous !== undefined && (previous.collapsed === true) !== (group.collapsed === true)) {
        return group.collapsed === true ? 'collapse' : 'expand';
      }
    }
  }

  if ((after.expanded?.size ?? 0) < (before.expanded?.size ?? 0)) {
    return 'collapse';
  }

  return sameExpansion(before.expanded, after.expanded) &&
    sameExpansion(before.expandedGroups, after.expandedGroups)
    ? 'live'
    : 'expand';
}

/** Selection and verdicts only change membership when a hidden original needs to come out. In
 * particular, a visible node recovering is not an instruction to close a card under the pointer. */
function keepsFolds(previous: Projection, model: GraphModel, input: OpenedInput): boolean {
  const { input: old, shaped } = previous;
  const folded = shaped.holder.size > 0 || shaped.overflow.length > 0;
  if (
    folded &&
    (input.selectedId !== old.selectedId || input.selectedEdgeId !== old.selectedEdgeId)
  ) {
    const hidden = (id: string) => shaped.holder.has(id) || shaped.overflow.includes(id);
    if (input.selectedId !== undefined && hidden(input.selectedId)) {
      return false;
    }

    if (input.selectedEdgeId !== undefined) {
      const edge = input.edges.find((line) => line.id === input.selectedEdgeId);
      if (edge !== undefined && (hidden(edge.from) || hidden(edge.to))) {
        return false;
      }
    }
  }

  // A compacted frame's title is a breadcrumb made from several original groups.
  const groups = old.groups ?? NO_GROUPS;
  return (
    old.centreId === input.centreId &&
    sameExpansion(old.expanded, input.expanded) &&
    old.openings === input.openings &&
    sameExpansion(old.expandedGroups, input.expandedGroups) &&
    sameInput(
      groups,
      input.groups ?? NO_GROUPS,
      groups.length > shaped.groups.length ? sameTitle : sameFrame,
    ) &&
    sameInput(
      old.nodes,
      input.nodes,
      (a, b) =>
        a.kind === b.kind &&
        a.groupId === b.groupId &&
        a.form === b.form &&
        a.tier === b.tier &&
        (!folded || (b.activity !== 'error' && b.activity !== 'attention') || model.byId.has(b.id)),
    ) &&
    sameInput(old.edges, input.edges, sameBundling)
  );
}

/** Rebind the existing ownership index to the current observation, without another fold, sort or
 * bundle pass. A stack and a summary are the only nodes that don't have an original of their own. */
function repaintProjection(previous: Projection, input: OpenedInput): Projection {
  const { shaped, input: old } = previous;
  const titles = sameInput(old.groups ?? NO_GROUPS, input.groups ?? NO_GROUPS, sameTitle)
    ? undefined
    : byId(input.groups ?? NO_GROUPS);
  const groups =
    titles === undefined
      ? shaped.groups
      : replace(shaped.groups, (group) => {
          const current = titles.get(group.id)!;
          // Shaping may have cut a cycle in the original parent links.
          return { ...current, parentId: group.parentId };
        });
  const originals =
    previous.originals === undefined || input.nodes === old.nodes
      ? previous.originals
      : byId(input.nodes);
  let nodes = shaped.nodes;
  if (old.nodes !== input.nodes || (titles !== undefined && shaped.groupForSummary.size > 0)) {
    if (nodes === old.nodes && sameSequence(nodes, input.nodes, (a, b) => a.id === b.id)) {
      nodes = input.nodes;
    } else {
      const current = originals ?? byId(input.nodes);
      nodes = replace(nodes, (node) => {
        const original = current.get(node.id);
        if (original !== undefined) {
          // Deep frame members keep their projected group, not the original list's group.
          return original.groupId === node.groupId
            ? original
            : { ...original, groupId: node.groupId };
        }

        const group = shaped.groupForSummary.get(node.id);
        const label = group === undefined ? node.label : (titles?.get(group)?.label ?? node.label);
        let activity: CanvasNode['activity'];
        for (const id of shaped.members.get(node.id)!) {
          const member = current.get(id)!;
          if (activity === undefined || member.activity === 'progress') {
            activity = member.activity;
          }
        }

        return activity === node.activity && label === node.label
          ? node
          : { ...node, label, activity };
      });
    }
  }

  let edges = shaped.edges;
  if (old.edges !== input.edges) {
    if (edges === old.edges && sameSequence(edges, input.edges, sameLine)) {
      edges = retain(edges, input.edges, sameInk);
    } else {
      const current = byId(input.edges);
      edges = replace(edges, (line) => {
        const edge = current.get(line.id)!;
        if (edge === line) {
          return line;
        }

        const ids = shaped.bundles.get(line.id)!;
        const count = ids.length;
        const label =
          count === 1
            ? edge.label
            : mergedLabel(
                ids.every((id) => current.get(id)!.label === edge.label) ? edge.label : undefined,
                count,
              );
        const next =
          count === 1 && edge.from === line.from && edge.to === line.to
            ? edge
            : {
                ...edge,
                from: line.from,
                to: line.to,
                label,
                ...(ids.every((id) => sameTone(current.get(id)!, edge))
                  ? undefined
                  : { tone: undefined, meaning: undefined }),
              };
        return sameInk(line, next) ? line : next;
      });
    }
  }

  const next =
    nodes === shaped.nodes && edges === shaped.edges && groups === shaped.groups
      ? shaped
      : { ...shaped, nodes, edges, groups };
  return { input, originals, shaped: next };
}

/** The projection of `input`, or, with a worker, the shaping it needs: a repaint of the folds the drawing has is made here. */
function project(
  previous: Drawing | undefined,
  input: OpenedInput,
  inWorker: boolean,
): Projection | ShapeJob {
  const before = previous?.projection;
  if (
    before !== undefined &&
    previous !== undefined &&
    keepsFolds(before, previous.graph.model, input)
  ) {
    const { nodes, edges, groups } = before.input;
    return nodes === input.nodes && edges === input.edges && groups === input.groups
      ? before
      : repaintProjection(before, input);
  }

  return inWorker ? { op: 'shape', input } : projected(input, shapeOpened(input), before);
}

function projected(
  input: OpenedInput,
  shaped: OpenedShape,
  before: Projection | undefined,
): Projection {
  const originals =
    shaped.members.size === 0 || isOverloaded(input, shaped)
      ? undefined
      : before?.input.nodes === input.nodes && before.originals !== undefined
        ? before.originals
        : byId(input.nodes);
  return { input, originals, shaped };
}

/** The router consumes bundle sizes, not the identities in the chooser. Docking needs both. */
function retainMembers(
  before: Drawing['docked'],
  next: Drawing['docked'],
  countsOnly = false,
): Drawing['docked'] {
  if (next === undefined || next.size === 0) {
    return undefined;
  }

  if (before === undefined || before === next || before.size !== next.size) {
    return next;
  }

  for (const [owner, ids] of next) {
    const old = before.get(owner);
    if (
      old === undefined ||
      (countsOnly ? old.length !== ids.length : !sameSequence(old, ids, Object.is))
    ) {
      return next;
    }
  }

  return before;
}

function retainSummaries(
  before: FlowOptions['groupForSummary'],
  next: FlowOptions['groupForSummary'],
): FlowOptions['groupForSummary'] {
  if (before === undefined || next === undefined || before === next || before.size !== next.size) {
    return next;
  }

  for (const [id, group] of next) {
    if (before.get(id) !== group) {
      return next;
    }
  }

  return before;
}

function sameIcon(a: CanvasNode, b: CanvasNode): boolean {
  return (
    a.id === b.id &&
    a.kind === b.kind &&
    a.form === b.form &&
    a.visual?.visual === b.visual?.visual &&
    a.visual?.type === b.visual?.type &&
    a.visual?.fallback === b.visual?.fallback
  );
}

function visibleIcons(
  before: Drawing | undefined,
  basis: GraphModel,
  docked: Drawing['docked'],
  originals: Projection['originals'],
): Drawing['iconSource'] {
  if (
    before !== undefined &&
    before.docked === docked &&
    sameSequence(before.graph.basis.nodes, basis.nodes, sameIcon)
  ) {
    const previous = before.iconSource;
    let index = basis.nodes.length;
    if (originals !== undefined && before.projection?.originals !== originals) {
      for (; index < previous.nodes.length; index += 1) {
        const prior = previous.nodes.at(index)!;
        if (!sameIcon(prior, originals.get(prior.id)!)) {
          break;
        }
      }
    } else {
      return previous;
    }

    if (index === previous.nodes.length) {
      return previous;
    }
  }

  if (docked === undefined || originals === undefined) {
    return basis;
  }

  // The tile after the visible pills is a count, not another visual subscription.
  let nodes: CanvasNode[] | undefined;
  for (const [owner, ids] of docked) {
    const node = basis.byId.get(owner);
    if (node === undefined || (node.form !== undefined && node.form !== 'card')) {
      continue;
    }

    nodes ??= basis.nodes.slice();
    for (let i = 0; i < Math.min(DOCKED_LIMIT, ids.length); i += 1) {
      nodes.push(originals.get(ids.at(i)!)!);
    }
  }

  return nodes === undefined ? basis : { nodes };
}

/** Adding or closing a frame is a delta. Changing the arrangement or parent of an existing frame
 * requests a different drawing. Compare the original table, not the frames left after folding. */
function regrouped(
  a: readonly GraphGroup[] | undefined,
  b: readonly GraphGroup[] | undefined,
): boolean {
  if (a === undefined || b === undefined || a === b) {
    return false;
  }

  const same = (old: GraphGroup, next: GraphGroup) =>
    old.parentId === next.parentId && old.arrange === next.arrange && old.kind === next.kind;
  if (sameSequence(a, b, (old, next) => old.id === next.id && same(old, next))) {
    return false;
  }

  const prior = byId(a);
  return b.some((group) => {
    const old = prior.get(group.id);
    return old !== undefined && !same(old, group);
  });
}

function sameFootprint(a: CanvasNode, b: CanvasNode): boolean {
  if (
    a.id !== b.id ||
    a.groupId !== b.groupId ||
    a.tier !== b.tier ||
    a.width !== b.width ||
    (a.form ?? 'card') !== (b.form ?? 'card')
  ) {
    return false;
  }

  if (
    (b.form !== 'dot' && b.form !== 'pill') ||
    (a.label === b.label &&
      a.sublabel === b.sublabel &&
      a.hiddenConnections === b.hiddenConnections)
  ) {
    return true;
  }

  const before = flowBox(a);
  const after = flowBox(b);
  return before.x1 === after.x1 && before.y1 === after.y1;
}

/** A change of ink must not re-enter the placer. Only the hidden-count hit area and the frame
 * headings live in the layout itself; card and line words are read from the model by the scene. */
function relabel(
  layout: GraphLayout,
  model: GraphModel,
  changedGroups: readonly GraphGroup[] | undefined,
): GraphLayout {
  const nodes = replace(layout.nodes, (node) => {
    const hidden = hiddenOf(model.byId.get(node.id)!);
    return node.hidden === hidden ? node : { ...node, hidden };
  });
  const next = nodes === layout.nodes ? layout : { ...layout, nodes, byId: byId(nodes) };
  if (changedGroups === undefined || layout.groups === undefined) {
    return next;
  }

  const frames = byId(changedGroups);
  const groups = layout.groups.map((group) =>
    sceneGroup(frames.get(group.id)!, group.depth, group.box),
  );
  const paths = new Map<string, readonly string[]>();
  const groupPaths = new Map<string, readonly string[]>();
  for (const node of model.nodes) {
    if (node.groupId === undefined || !frames.has(node.groupId)) {
      continue;
    }

    let path = paths.get(node.groupId);
    if (path === undefined) {
      const labels: string[] = [];
      let at = frames.get(node.groupId);
      while (at !== undefined) {
        labels.push(at.label);
        at = at.parentId === undefined ? undefined : frames.get(at.parentId);
      }

      path = labels.reverse();
      paths.set(node.groupId, path);
    }

    groupPaths.set(node.id, path);
  }

  return { ...next, groups, groupPaths };
}

/** A layout this render can give at once, or the flow layout it needs: that one is made during render where there is no worker, else in the worker. */
function place(
  before: Drawing | undefined,
  graph: GraphObservation,
  flow: FlowOptions,
  layout: NonNullable<GraphCanvasReady['layout']>,
  steps: number,
): GraphLayout | LayoutJob {
  const { model, pick } = graph;
  if (before !== undefined) {
    if (before.graph.basis === graph.basis && before.flow === flow) {
      return before.layout;
    }

    if (
      !pick &&
      before.flow.bundles === flow.bundles &&
      before.flow.groupForSummary === flow.groupForSummary &&
      sameSequence(before.flow.groups, flow.groups, sameFrame) &&
      sameSequence(before.graph.model.nodes, model.nodes, sameFootprint) &&
      sameSequence(
        before.graph.model.edges,
        model.edges,
        // Lines of different inks part at the card that they share, so a new tone asks for new routes in a flow.
        (a, b) => sameLine(a, b) && inkOf(a) === inkOf(b),
      )
    ) {
      return relabel(
        before.layout,
        model,
        before.flow.groups === flow.groups ? undefined : flow.groups,
      );
    }
  }

  return layout === 'flow'
    ? { op: 'layout', model, steps, flow, seed: before?.layout }
    : layoutGraph(model, layout, steps, before?.layout, flow);
}

const NOWHERE: GraphRect = { x0: 0, y0: 0, x1: 0, y1: 0 };
const NO_GRAPH = observeGraph(undefined, [], [], undefined, false);
const NO_LAYOUT: GraphLayout = {
  nodes: [],
  byId: new Map(),
  edges: [],
  rings: [],
  bounds: NOWHERE,
  content: NOWHERE,
  memory: new Map(),
  drift: 0,
};
const NO_SCENE: GraphScene = {
  nodes: [],
  edges: [],
  rings: [],
  slots: [],
  centreId: undefined,
  bounds: NOWHERE,
  content: NOWHERE,
};
/**
 * The empty flow a canvas shows until its first answer. It holds nothing of the input and is never kept as the drawing on screen: the mount makes no layout, frame
 * decoration or model for it, and the answer is drawn from no seed.
 */
const BLANK: Drawing = {
  intent: 'live',
  graph: NO_GRAPH,
  observation: undefined,
  paint: undefined,
  projection: undefined,
  docked: undefined,
  iconSource: NO_GRAPH.model,
  fitKey: 0,
  fit: undefined,
  steps: 0,
  layout: NO_LAYOUT,
  flow: { direction: 'right', groups: NO_GROUPS },
  kinds: {},
  icons: new Map(),
  ringLabels: undefined,
  slots: undefined,
  scene: NO_SCENE,
  hitEdges: NO_SCENE.edges,
};

type Answer<J extends EngineJob> =
  | { readonly job: J; readonly result: JobResult<J> }
  | { readonly job: J; readonly error: Error };

/** What a render draws a layout with, as plain data. */
type Inputs = Pick<
  Drawing,
  | 'graph'
  | 'observation'
  | 'paint'
  | 'projection'
  | 'docked'
  | 'iconSource'
  | 'fitKey'
  | 'fit'
  | 'steps'
  | 'flow'
  | 'kinds'
  | 'icons'
  | 'ringLabels'
  | 'slots'
> & {
  readonly laid: Drawing | undefined;
  readonly shaped: ShapedGraph | undefined;
  readonly originals: ReadonlyMap<string, CanvasNode> | undefined;
  readonly animate: boolean;
};

/**
 * A job with what its render would draw its answer with. Data, never a function of that render: such a function keeps all that the render's functions read, the answer
 * before it too, whose job keeps the one before that, so every layout of a live feed would stay alive.
 */
type LiveJob = LayoutJob & { readonly inputs: Inputs };

/** The scene of a layout and what it was made from. A render that draws the layout with the same inputs takes the scene; any other input makes a new one. */
const madeScenes = new WeakMap<
  GraphLayout,
  {
    readonly model: GraphModel;
    readonly kinds: Drawing['kinds'];
    readonly icons: Drawing['icons'];
    readonly ringLabels: Drawing['ringLabels'];
    readonly slots: Drawing['slots'];
    readonly projection: Drawing['projection'];
    readonly paint: Drawing['paint'];
    readonly scene: GraphScene;
  }
>();

function drawLayout(
  inputs: Inputs,
  next: GraphLayout,
  arranged: FlowOptions = inputs.flow,
  command?: MotionIntent,
): Drawing {
  const {
    laid,
    graph,
    observation,
    paint,
    projection,
    shaped,
    originals,
    docked,
    iconSource,
    fitKey,
    fit,
    steps,
    kinds,
    icons,
    ringLabels,
    slots,
    animate,
  } = inputs;
  const { model, pick } = graph;
  const same =
    laid?.layout === next &&
    laid.kinds === kinds &&
    laid.icons === icons &&
    laid.docked === docked &&
    laid.ringLabels === ringLabels &&
    laid.slots === slots;
  if (
    same &&
    laid.graph === graph &&
    laid.projection === projection &&
    laid.flow === arranged &&
    laid.paint === paint
  ) {
    return laid;
  }

  let scene: GraphScene;
  let hitEdges: GraphScene['edges'];
  if (same && sameSequence(laid.graph.model.edges, model.edges, (a, b) => a.label === b.label)) {
    // A status never moves a card or a route: it repaints the cards and lines it names and reuses every other.
    const repainted = laid.paint !== paint;
    scene =
      laid.graph.model === model && laid.projection === projection && !repainted
        ? laid.scene
        : repaintNodes(laid.scene, model, shaped, originals, paint);
    if (laid.graph.edges !== graph.edges || repainted) {
      scene = repaintEdges(scene, model, next, paint);
    }

    hitEdges = laid.hitEdges;
  } else {
    const made = madeScenes.get(next);
    if (
      made?.model === model &&
      made.kinds === kinds &&
      made.icons === icons &&
      made.ringLabels === ringLabels &&
      made.slots === slots &&
      made.projection === projection &&
      made.paint === paint
    ) {
      scene = made.scene;
    } else {
      const before = laid?.graph.pick === pick ? laid : undefined;
      scene = buildScene(
        model,
        next,
        kinds,
        icons,
        (step) => ringLabels?.[step] ?? WORDS.ring(step),
        slots,
        shaped,
        originals,
        paint,
        wordsFound(next, model, docked, slots),
        before === undefined || before.kinds !== kinds
          ? undefined
          : { model: before.graph.model, layout: before.layout, scene: before.scene },
      );
      if (before !== undefined) {
        scene = keepDrawn(before.scene, scene);
      }

      madeScenes.set(next, { model, kinds, icons, ringLabels, slots, projection, paint, scene });
    }

    hitEdges = scene.edges;
  }

  const intent =
    command ??
    (animate && laid?.layout !== next
      ? foldIntent(laid?.projection?.input, projection?.input)
      : 'live');
  return {
    intent,
    graph,
    observation,
    paint,
    projection,
    docked,
    iconSource,
    fitKey,
    fit,
    steps,
    layout: next,
    flow: arranged,
    kinds,
    icons,
    ringLabels,
    slots,
    scene,
    hitEdges,
  };
}

/** Makes the answer's scene as the render that asked would, in the task that received it. */
const prepareScene = (job: LiveJob, layout: GraphLayout) => {
  drawLayout(job.inputs, layout);
};

type Answered<J extends EngineJob> = { readonly job: J; readonly result: JobResult<J> };

/**
 * The answer to `job` (`matched`), or nothing while it is on its way, and the newest answer to any request (`latest`). A newer request never cancels one in the
 * worker: under a feed that changes faster than a round trip every answer is for inputs the canvas no longer has, and the newest of them is still drawn in
 * the meantime. A request is cancelled when the canvas needs none, and on unmount. Without a channel the job runs here, during render.
 */
function useAnswer<J extends EngineJob>(
  channel: LayoutChannel | undefined,
  patience: Patience,
  job: J | undefined,
  prepare?: (job: J, result: JobResult<J>) => void,
): { readonly matched: Answered<J> | undefined; readonly latest: Answered<J> | undefined } {
  // The first render already knows its request: asking for it is not another render.
  const [request, setRequest] = useState(channel === undefined ? undefined : job);
  const [answer, setAnswer] = useState<Answer<J>>();
  const [answered] = useState(() => patientSetter(setAnswer, patience));
  const matched =
    job !== undefined && answer !== undefined && sameJob(answer.job, job) ? answer : undefined;
  if (
    channel !== undefined &&
    (job === undefined
      ? request !== undefined
      : matched === undefined && (request === undefined || !sameJob(request, job)))
  ) {
    setRequest(job);
  }

  const cancel = useRef<(() => void) | undefined>(undefined);
  // Only the newest request is cancelled on unmount: the answer of an older one can still come.
  const gone = useRef(false);
  useEffect(() => {
    if (channel === undefined) {
      return;
    }

    if (request === undefined) {
      cancel.current?.();
      cancel.current = undefined;
      return;
    }

    cancel.current = channel.request(request, {
      done: (result) => {
        if (gone.current) {
          return;
        }

        // In the task that received the answer, before the render that draws it: the two are each shorter than both in one.
        prepare?.(request, result);
        answered.soon({ job: request, result });
      },
      fail: (error) => {
        if (!gone.current) {
          answered.now({ job: request, error });
        }
      },
    });
  }, [channel, request, prepare, answered]);
  useLayoutEffect(() => {
    answered.committed(answer);
  }, [answered, answer]);
  useEffect(() => {
    gone.current = false;
    return () => {
      gone.current = true;
      answered.stop();
      cancel.current?.();
    };
  }, [answered]);

  if (channel === undefined) {
    const ran = job === undefined ? undefined : { job, result: runJob(job) };
    return { matched: ran, latest: ran };
  }

  if (matched !== undefined && 'error' in matched) {
    throw matched.error;
  }

  return { matched, latest: answer !== undefined && 'result' in answer ? answer : undefined };
}

/** The rendered observation owns the seed. No ref is mutated by a speculative render, and a camera
 * change doesn't invalidate it. The provisional unmeasured flow is never a seed for the first draw.
 * `input` is what `shaped` was made from: the caller's newest nodes, lines and frames may lack an id that `shaped` and the drawing still name. */
export function useDrawing(
  canvas: GraphCanvasReady,
  size: GraphSize,
  openings: OpenedInput['openings'],
  laid: Drawing | undefined,
  expandedGroups: ReadonlySet<string> | undefined,
  patience: Patience,
) {
  const {
    nodes,
    edges,
    kinds,
    centreId,
    selectedId,
    selectedEdgeId,
    slots,
    layout = 'rings',
    direction,
    groups,
    lanes,
    spine,
    steps = 2,
    fit,
    ringLabels,
  } = canvas;
  const rings = layout === 'rings';
  const expanded = useMemo(
    () => (openings === undefined ? undefined : openedIds(openings)),
    [openings],
  );
  const rawLimit = isOverloaded(canvas);
  const measured = size.width > 0 && size.height > 0;
  const prior = laid?.flow;
  const flowLanes =
    rawLimit || rings || lanes === undefined || lanes.length === 0
      ? undefined
      : retainSet(prior?.lanes, lanes, (lane) => lane.tier);
  const flowSpine =
    rawLimit || rings || spine === undefined
      ? undefined
      : retainSet(prior?.spine, spine, (role) => role);
  const reset =
    rawLimit ||
    laid?.graph.pick !== rings ||
    laid.fit !== fit ||
    laid.flow.direction !== (direction ?? 'right') ||
    (!rings &&
      (laid.graph.centreId !== centreId ||
        laid.flow.spine !== flowSpine ||
        laid.flow.lanes !== flowLanes ||
        regrouped(laid.projection?.input.groups, groups)));
  // One channel for shaping, one for the drawing's layout and one for Tidy and Re-arrange, so that none replaces another's request.
  const [shaping] = useState(() => layoutEngine()?.open());
  const [live] = useState(() => layoutEngine()?.open());
  const [commands] = useState(() => layoutEngine()?.open());
  const projectedOrJob = useMemo(
    () =>
      rawLimit || rings
        ? undefined
        : project(
            reset ? undefined : laid,
            {
              nodes,
              edges,
              groups,
              centreId,
              selectedId,
              selectedEdgeId,
              expanded,
              openings,
              expandedGroups,
            },
            shaping !== undefined,
          ),
    [
      rawLimit,
      rings,
      reset,
      laid,
      nodes,
      edges,
      groups,
      centreId,
      selectedId,
      selectedEdgeId,
      expanded,
      openings,
      expandedGroups,
      shaping,
    ],
  );
  const shapeJob =
    projectedOrJob !== undefined && 'op' in projectedOrJob ? projectedOrJob : undefined;
  // While the next shaping is in flight, the newest answer stands in, with the input it was made from.
  const { matched: shapedMatch, latest: shapedLatest } = useAnswer(shaping, patience, shapeJob);
  const shapedAnswer =
    shapeJob === undefined
      ? undefined
      : (shapedMatch ??
        (shapedLatest?.result === laid?.projection?.shaped ? undefined : shapedLatest));
  const priorProjection = laid?.projection;
  const answeredProjection = useMemo(
    () =>
      shapedAnswer === undefined
        ? undefined
        : projected(shapedAnswer.job.input, shapedAnswer.result, priorProjection),
    [shapedAnswer, priorProjection],
  );
  const projection =
    shapeJob === undefined ? (projectedOrJob as Projection | undefined) : answeredProjection;
  // The originals the projection was made from: the caller's, or those of an earlier answer standing in.
  const source =
    shapeJob !== undefined && projection !== undefined ? projection.input : { nodes, edges };
  // While the worker shapes, nothing below is made from the unshaped originals: the drawing on screen stays.
  const shapePending = shapeJob !== undefined && projection === undefined;
  // Protected survivors can exceed the drawing budget. Keep that reduction for list order and
  // the reason, but never send a list-only observation through placement or visual subscriptions.
  const reduction = projection?.shaped;
  const overloaded = isOverloaded(canvas, reduction);
  const shaped = overloaded ? undefined : reduction;
  const originals = projection?.originals;
  const docked = retainMembers(laid?.docked, shaped?.docked);
  const lines = shaped === undefined ? edges : retain(laid?.graph.edges, shaped.edges, sameInk);
  // Status is a paint of the originals and never a structural key. While no node and no line carries one, none of the next four runs.
  const flowDrawing = shaped !== undefined;
  const sourceNodes = source.nodes;
  const sourceEdges = source.edges;
  const nodeFacts = useMemo(
    () => flowDrawing && sourceNodes.some((node) => node.status !== undefined),
    [flowDrawing, sourceNodes],
  );
  const edgeFacts = useMemo(
    () => flowDrawing && sourceEdges.some((edge) => edge.status !== undefined),
    [flowDrawing, sourceEdges],
  );
  const priorObservation = laid?.observation;
  const observation = useMemo(
    () =>
      nodeFacts || edgeFacts
        ? observeGraph(priorObservation, sourceNodes, sourceEdges, centreId, false)
        : undefined,
    [nodeFacts, edgeFacts, priorObservation, sourceNodes, sourceEdges, centreId],
  );
  const paint = useMemo(
    () =>
      observation === undefined ? undefined : graphStatus(observation.model, shaped, flowSpine),
    [observation, shaped, flowSpine],
  );
  const frames =
    shaped === undefined ? (groups ?? NO_GROUPS) : retain(prior?.groups, shaped.groups, sameTitle);
  // The same observation while the drawing waits for its layout: an answer is matched to the model it was asked for.
  const drawnNodes = shaped?.nodes ?? nodes;
  const priorGraph = laid?.graph;
  const graph = useMemo(
    () =>
      overloaded || shapePending
        ? NO_GRAPH
        : observeGraph(priorGraph, drawnNodes, lines, centreId, rings),
    [overloaded, shapePending, priorGraph, drawnNodes, lines, centreId, rings],
  );
  const { model, basis } = graph;
  const newPicture =
    !overloaded && (reset || (rings && laid?.graph.model.centre?.id !== model.centre?.id));
  const fitKey = (laid?.fitKey ?? 0) + Number(newPicture);
  const initialAspect = newPicture ? undefined : prior?.aspect;
  const aspect = rings
    ? undefined
    : (initialAspect ?? (measured ? size.width / size.height : undefined));
  const bundles = retainMembers(
    prior?.bundles,
    shaped !== undefined && shaped.reductions.merged > 0 ? shaped.bundles : undefined,
    true,
  );
  const groupForSummary = retainSummaries(prior?.groupForSummary, shaped?.groupForSummary);
  const flow = useMemo(
    (): FlowOptions => ({
      direction: direction ?? 'right',
      groups: frames,
      lanes: flowLanes,
      spine: flowSpine,
      bundles,
      docked,
      groupForSummary,
      aspect,
    }),
    [direction, frames, flowLanes, flowSpine, bundles, docked, groupForSummary, aspect],
  );
  // An initially empty ready observation has no picture yet. An emptied live drawing has holes.
  const firstContent =
    !rings &&
    laid?.layout.nodes.length === 0 &&
    laid.layout.steady === undefined &&
    model.nodes.length > 0;
  const seed =
    newPicture ||
    firstContent ||
    (rings ? !Object.is(laid?.steps, steps) : initialAspect !== aspect)
      ? undefined
      : laid;
  const placement =
    overloaded || shapePending ? undefined : place(seed, graph, flow, layout, steps);
  const job = placement !== undefined && 'op' in placement ? placement : undefined;
  // Kept from the render that asked for a layout to the one that draws it: other icons would make its scene again.
  const iconSource = useMemo(
    () => (overloaded ? basis : visibleIcons(laid, basis, docked, originals)),
    [overloaded, laid, basis, docked, originals],
  );
  const { icons, onImageError } = useNodeIcons(iconSource, kinds);
  const inputs: Inputs = {
    laid,
    graph,
    observation,
    paint,
    projection,
    shaped,
    originals,
    docked,
    iconSource,
    fitKey,
    fit,
    steps,
    flow,
    kinds,
    icons,
    ringLabels,
    slots,
    animate: canvas.animate === true,
  };
  const draw = (next: GraphLayout, arranged?: FlowOptions, command?: MotionIntent): Drawing =>
    drawLayout(inputs, next, arranged, command);

  // An unmeasured flow is drawn again once it has a size, from no seed: there is nothing to send for it yet. A job carries the drawing of its own render, so that
  // a late answer, for inputs the canvas no longer has, is drawn in the meantime as that render would have drawn it; it then seeds the request for the current inputs.
  const liveJob: LiveJob | undefined =
    job === undefined || (live !== undefined && !measured) ? undefined : { ...job, slots, inputs };
  const { matched: liveMatch, latest: liveLatest } = useAnswer(
    live,
    patience,
    liveJob,
    prepareScene,
  );
  const placed = job === undefined ? (placement as GraphLayout | undefined) : liveMatch?.result;
  const pending = shapePending || (job !== undefined && placed === undefined);
  const stale = liveMatch === undefined ? liveLatest : undefined;
  const laidLayout = laid?.layout;
  const interim = useMemo(
    () =>
      stale === undefined || stale.result === laidLayout
        ? undefined
        : drawLayout(stale.job.inputs, stale.result),
    [stale, laidLayout],
  );

  // A new arrangement packs for the pane as it is now, as a new drawing would. The drawing keeps that aspect for the updates after it.
  const current = measured ? size.width / size.height : undefined;
  const arranged = useMemo(
    (): FlowOptions =>
      rings || current === undefined || flow.aspect === current
        ? flow
        : { ...flow, aspect: current },
    [rings, current, flow],
  );
  // With a worker a command waits here until its answer arrives. It is made from the drawing on screen, and made again if a live update replaces that drawing first.
  // A command given while a layout is on its way waits for that layout and is made from it.
  const [command, setCommand] = useState<{
    readonly kind: 'tidy' | 'rearrange';
    readonly job: LayoutJob | undefined;
    readonly base: Drawing | undefined;
  }>();
  const commandJob = (kind: 'tidy' | 'rearrange', from: GraphLayout): LayoutJob =>
    kind === 'tidy'
      ? { op: 'tidy', model, flow, previous: from, slots }
      : { op: 'layout', model, steps, flow: arranged, seed: undefined, slots };
  const commanded = useAnswer(commands, patience, command?.job).matched?.result;
  if (command !== undefined) {
    if (commanded !== undefined && laid?.layout === commanded) {
      setCommand(undefined);
    } else if (
      (command.job === undefined || command.base !== laid) &&
      placed !== undefined &&
      !pending
    ) {
      setCommand({ kind: command.kind, job: commandJob(command.kind, placed), base: laid });
    }
  }

  const arrange = (next: 'tidy' | 'rearrange') => {
    if (commands !== undefined && !rings) {
      setCommand({
        kind: next,
        job: placed === undefined ? undefined : commandJob(next, placed),
        base: laid,
      });
      return undefined;
    }

    if (placed === undefined) {
      return undefined;
    }

    if (next === 'tidy') {
      return draw(tidyGraph(model, placed, flow), flow, next);
    }

    return draw(layoutGraph(model, layout, steps, undefined, arranged), arranged, next);
  };

  if (pending) {
    // The drawing on screen stays, with the model, reduction and fit key it was made from, until the next one arrives. Before the first one, and in place of a
    // drawing of the other layout, an empty flow holds the canvas: it is measured, and the next answer is drawn from no seed and fitted.
    const kept = interim ?? (laid?.graph.pick === rings ? laid : undefined);
    return {
      drawing: kept ?? BLANK,
      graph: (kept ?? BLANK).graph,
      input: kept?.projection?.input ?? canvas,
      shaped: kept?.projection?.shaped,
      overloaded: false,
      blank: kept === undefined,
      fitKey: kept?.fitKey ?? fitKey,
      arrange,
      onImageError,
    };
  }

  // An answer to a command for an older graph can come with the layout of a newer one: that one is drawn, and the command is made again from it.
  const drawing =
    placed === undefined
      ? undefined
      : commanded !== undefined &&
          command?.job !== undefined &&
          command.base === laid &&
          command.job.model === model
        ? draw(commanded, command.job.flow, command.kind)
        : draw(placed);
  return {
    drawing,
    graph,
    input: projection?.input ?? canvas,
    shaped: reduction,
    overloaded,
    blank: false,
    fitKey,
    arrange,
    onImageError,
  };
}
