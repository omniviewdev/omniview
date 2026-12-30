import { boundaryChoices, boundaryRuns } from './boundaryRuns';
import { buildRows, type GraphRow, type RowDecoration, type RowPosition } from './describe';
import { frameLabels, restrictedMember } from './frameLabels';
import { checkLayout, layoutGraph, type GraphLayout } from './layout';
import { buildModel, compare, type GraphModel } from './model';
import { isOverloaded, shapeGraph, type ShapedGraph } from './shape';
import { graphStatus, type GraphStatus } from './status';
import type {
  CanvasEdge,
  CanvasNode,
  GraphBoundary,
  GraphEdgeRole,
  GraphFlowDirection,
  GraphGroup,
  GraphKind,
  GraphLane,
  GraphLayoutKind,
  GraphSlot,
} from './types';
import { statusFailuresLabel, statusRoleLabel, statusRollupDescription, WORDS } from './words';

export type GraphRowsInput = {
  readonly nodes: readonly CanvasNode[];
  readonly edges: readonly CanvasEdge[];
  readonly kinds: Readonly<Record<string, GraphKind>>;
  readonly centreId?: string | undefined;
  /** Default `rings`; the order of the rows follows the layout, so it has to be the canvas's. */
  readonly layout?: GraphLayoutKind | 'flow' | undefined;
  readonly direction?: GraphFlowDirection | undefined;
  /** The roles that set the reading order of a flow, as on the canvas. */
  readonly spine?: readonly GraphEdgeRole[] | undefined;
  readonly groups?: readonly GraphGroup[] | undefined;
  readonly lanes?: readonly GraphLane[] | undefined;
  readonly boundaries?: readonly GraphBoundary[] | undefined;
  /** The canvas's selection: a flow keeps the selection and its path to the centre in view. */
  readonly selectedId?: string | undefined;
  readonly selectedEdgeId?: string | undefined;
  /** Default 2, as the canvas's `steps`. */
  readonly steps?: number | undefined;
  /** A flow packs its frames for a pane of this width over height. Pass the canvas's first measured aspect to read in its order; default 1.6, for a list without a canvas. */
  readonly aspect?: number | undefined;
  /** The canvas's slots: each is a note on the row of its node. */
  readonly slots?: readonly GraphSlot[] | undefined;
};

/** Expand the drawing's reading order. Each stack or summary gives way to its original members, with their own connections and details. */
export function flowRows(
  input: GraphRowsInput,
  shaped: ShapedGraph | undefined,
  layout: GraphLayout | undefined,
  decoration?: RowDecoration,
  status?: GraphStatus,
): GraphRow[] {
  return flowRowsOf(
    buildModel(input.nodes, input.edges, input.centreId, false, 'list'),
    input,
    shaped,
    layout,
    decoration,
    status,
  );
}

function flowRowsOf(
  model: GraphModel,
  input: GraphRowsInput,
  shaped: ShapedGraph | undefined,
  layout: GraphLayout | undefined,
  decoration: RowDecoration | undefined,
  status: GraphStatus | undefined,
): GraphRow[] {
  const labels = decoration ?? frameLabels(layout, model, input.groups ?? [], input.lanes, shaped);
  const boundaries = input.boundaries ?? [];
  const outlines =
    decoration ??
    (layout === undefined || boundaries.length === 0
      ? undefined
      : boundaryRuns(layout, boundaries, { model, direction: input.direction }));
  // The menu excludes the members that have no card of their own: folded, omitted, docked on another card or still waiting for room. Only reuse it when every original has one.
  const drawn =
    outlines !== undefined &&
    layout !== undefined &&
    shaped?.members.size === 0 &&
    shaped.overflow.length === 0 &&
    shaped.docked.size === 0 &&
    layout.nodes.length === shaped.nodes.length;
  const choices =
    boundaries.length === 0
      ? boundaries
      : drawn
        ? outlines.choices
        : boundaryChoices(boundaries, model);
  const order: RowPosition[] = [];
  const bundleSizes = new Map<string, number>();
  const flow = { order, bundleSizes, byId: labels.byId, choices, runs: outlines?.runs };
  const place = (node: CanvasNode, reduction: string | undefined, waiting: boolean) => {
    order.push({
      id: node.id,
      centre: model.centre === node,
      reduction: restrictedMember(node) ? undefined : reduction,
      waiting,
    });
  };

  if (shaped === undefined) {
    // Raw input limits bypass shape as well as layout. Keep the original model's stable order.
    for (const node of model.nodes) {
      place(node, undefined, false);
    }

    return buildRows(model, layout, input.kinds, input.slots, flow, undefined, status);
  }

  // Docking happens first. Even if its owner was then folded or left outside the drawing, a pill belongs immediately below that owner.
  const pills = new Set<string>();
  for (const ids of shaped.docked.values()) {
    for (const id of ids) {
      pills.add(id);
    }
  }

  // Keep each stack together within its frame and tier, even when a summary has replaced the stack card.
  const { nestedStacks } = shaped;
  const families = (ids: readonly string[]) => {
    const heads = ids.filter((id) => !pills.has(id));
    return heads.sort((left, right) => {
      const a = model.byId.get(left)!;
      const b = model.byId.get(right)!;
      return (
        compare(a.groupId ?? '', b.groupId ?? '') ||
        (a.tier ?? 0) - (b.tier ?? 0) ||
        (nestedStacks.size > 0 &&
          compare(nestedStacks.get(left)?.id ?? left, nestedStacks.get(right)?.id ?? right)) ||
        compare(left, right)
      );
    });
  };

  const placeFamily = (id: string, waiting: boolean, reduction?: string) => {
    const owner = model.byId.get(id)!;
    place(owner, reduction, waiting);
    const docked = shaped.docked.get(id);
    if (docked !== undefined) {
      const dockedTo = WORDS.dockedTo(restrictedMember(owner) ? undefined : owner.label);
      const note = reduction === undefined ? dockedTo : `${dockedTo} · ${reduction}`;
      for (const child of docked) {
        place(model.byId.get(child)!, note, waiting);
      }
    }
  };

  const placeCard = (card: string, waiting: boolean) => {
    if (model.byId.has(card)) {
      placeFamily(card, waiting);
      return;
    }

    const members = shaped.members.get(card)!;
    const heads = families(members);
    const path = labels.summaryPaths.get(card);
    const rollup = status?.rollups.get(card);
    const failures = status?.failures.get(card);
    let note =
      path === undefined ? WORDS.stackOf(heads.length) : WORDS.collapsedGroup(path, members.length);
    if (rollup !== undefined) {
      note += ` · ${statusRollupDescription(rollup)}`;
    }

    if (failures !== undefined) {
      note += ` · ${statusFailuresLabel(failures.count)} (${statusRoleLabel(failures.role)})`;
    }

    let previousStack: string | undefined;
    let familyNote = note;
    for (const id of heads) {
      const stack = nestedStacks.get(id);
      if (stack?.id !== previousStack) {
        previousStack = stack?.id;
        familyNote = stack === undefined ? note : `${WORDS.stackOf(stack.size)} · ${note}`;
      }

      placeFamily(id, waiting, familyNote);
    }
  };

  // A list-only graph has no layout and no waiting cards.
  for (const { id } of layout?.nodes ?? shaped.nodes) {
    placeCard(id, false);
  }

  // Only occupied cards are in the live layout. Append the others in stable card order before budget overflow.
  if (layout !== undefined && layout.nodes.length < shaped.nodes.length) {
    for (const { id } of shaped.nodes) {
      if (!layout.byId.has(id)) {
        placeCard(id, true);
      }
    }
  }

  for (const id of families(shaped.overflow)) {
    placeFamily(id, false, WORDS.notDrawn);
  }

  for (const ids of shaped.bundles.values()) {
    if (ids.length > 1) {
      for (const id of ids) {
        bundleSizes.set(id, ids.length);
      }
    }
  }

  return buildRows(model, layout, input.kinds, input.slots, flow, undefined, status);
}

/**
 * One row for each original node, with its kind, state and every original connection. Rings read from the centre out.
 * A flow follows the drawing, with folded members under their holders and nodes beyond the drawing limit at the end.
 * Each present original in a flow keeps its full chip text, notes and findings, even when its card is not drawn.
 */
export function graphRows(input: GraphRowsInput): GraphRow[] {
  const { nodes, edges, kinds, centreId, steps = 2, slots } = input;
  checkLayout(input.layout ?? 'rings');
  const listOnly = isOverloaded(input);
  if (input.layout === 'flow') {
    if (listOnly) {
      return flowRows(input, undefined, undefined);
    }

    const shaped = shapeGraph(input);
    const originals = buildModel(nodes, edges, centreId, false, 'list');
    const status = graphStatus(originals, shaped, input.spine);
    if (isOverloaded(input, shaped)) {
      return flowRowsOf(originals, input, shaped, undefined, undefined, status);
    }

    const model = buildModel(shaped.nodes, shaped.edges, centreId, false);
    const layout = layoutGraph(model, 'flow', steps, undefined, {
      direction: input.direction ?? 'right',
      groups: shaped.groups,
      bundles: shaped.bundles,
      docked: shaped.docked,
      spine: input.spine,
      lanes: input.lanes,
      aspect: input.aspect,
    });
    return flowRowsOf(originals, input, shaped, layout, undefined, status);
  }

  const model = buildModel(nodes, edges, centreId);
  return buildRows(model, listOnly ? undefined : layoutGraph(model, 'rings', steps), kinds, slots);
}
