import { buildRows, type GraphRow, type RowPosition } from './describe';
import { frameNames } from './frameDepth';
import { checkLayout, layoutGraph, type GraphLayout } from './layout';
import { buildModel, compare, type GraphModel } from './model';
import { isOverloaded, orderedGroups, shapeGraph, type ShapedGraph } from './shape';
import type { CanvasEdge, CanvasNode, GraphBoundary, GraphEdgeRole, GraphFlowDirection, GraphGroup, GraphKind, GraphLane, GraphLayoutKind, GraphSlot } from './types';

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

/** A boundary may cross frames and a node can be in more than one. */
function boundaryNames(boundaries: readonly GraphBoundary[]): Map<string, string[]> {
  const names = new Map<string, string[]>();
  for (const boundary of [...boundaries].sort((a, b) => compare(a.id, b.id))) {
    for (const id of new Set(boundary.memberIds)) {
      const labels = names.get(id);
      if (labels === undefined) {
        names.set(id, [boundary.label]);
      } else {
        labels.push(boundary.label);
      }
    }
  }

  return names;
}

function contextOf(model: GraphModel, node: CanvasNode, lane: string | undefined, boundaries: readonly string[] | undefined): string | undefined {
  const parts: string[] = [];
  let parents: Set<string> | undefined;
  for (const edge of model.incoming.get(node.id) ?? []) {
    if (edge.role === 'hierarchy' && edge.directed !== false && edge.from !== node.id) {
      parents ??= new Set();
      parents.add(edge.from);
    }
  }

  if (parents !== undefined) {
    const names = Array.from(parents, (id) => model.byId.get(id)!.label);
    parts.push(`${names.length === 1 ? 'Parent' : 'Parents'}: ${names.join(', ')}`);
  }

  if (lane !== undefined) {
    parts.push(`Lane: ${lane}`);
  }

  if (boundaries !== undefined) {
    parts.push(`${boundaries.length === 1 ? 'Boundary' : 'Boundaries'}: ${boundaries.join(', ')}`);
  }

  return parts.length === 0 ? undefined : parts.join(' · ');
}

/** Expand the drawing's reading order, not its connections. A stack or summary contributes its members in place of a row of its own. */
export function flowRows(input: GraphRowsInput, shaped: ShapedGraph | undefined, layout: GraphLayout | undefined): GraphRow[] {
  const model = buildModel(input.nodes, input.edges, input.centreId, false, 'list');
  const frameName = frameNames(orderedGroups(input.groups ?? []));
  const lanes = new Map<number, string>();
  for (const lane of input.lanes ?? []) {
    lanes.set(lane.tier, lane.label);
  }

  const ranks = lanes.size === 0 ? undefined : layout?.flow?.rank;
  const boundaries = boundaryNames(input.boundaries ?? []);
  const order: RowPosition[] = [];
  const place = (node: CanvasNode, reduction: string | undefined, waiting: boolean) => {
    // Keep requested tiers even on a conflict. Otherwise read the rank of the card representing this original.
    const tier = node.tier ?? ranks?.get(shaped?.holder.get(node.id) ?? node.id);
    order.push({
      id: node.id,
      centre: model.centre === node,
      group: node.groupId === undefined ? undefined : frameName(node.groupId),
      context: contextOf(model, node, tier === undefined ? undefined : lanes.get(tier), boundaries.get(node.id)),
      reduction,
      waiting,
    });
  };

  const bundleSizes = new Map<string, number>();
  if (shaped === undefined) {
    // Raw input limits bypass shape as well as layout. Keep the original model's stable order.
    for (const node of model.nodes) {
      place(node, undefined, false);
    }

    return buildRows(model, layout, input.kinds, input.slots, { order, bundleSizes });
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
      return compare(a.groupId ?? '', b.groupId ?? '') || (a.tier ?? 0) - (b.tier ?? 0)
        || (nestedStacks.size > 0 && compare(nestedStacks.get(left)?.id ?? left, nestedStacks.get(right)?.id ?? right)) || compare(left, right);
    });
  };

  const placeFamily = (id: string, waiting: boolean, reduction?: string) => {
    const owner = model.byId.get(id)!;
    place(owner, reduction, waiting);
    const docked = shaped.docked.get(id);
    if (docked !== undefined) {
      const note = `Docked to ${owner.label}${reduction === undefined ? '' : ` · ${reduction}`}`;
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
    const group = shaped.groupForSummary.get(card);
    const note = group === undefined
      ? `Stack of ${String(heads.length)}`
      : `Collapsed group: ${frameName(group)!} (${String(members.length)} ${members.length === 1 ? 'member' : 'members'})`;
    let previousStack: string | undefined;
    let familyNote = note;
    for (const id of heads) {
      const stack = nestedStacks.get(id);
      if (stack?.id !== previousStack) {
        previousStack = stack?.id;
        familyNote = stack === undefined ? note : `Stack of ${String(stack.size)} · ${note}`;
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
    placeFamily(id, false, 'Not drawn: graph limit');
  }

  for (const ids of shaped.bundles.values()) {
    if (ids.length > 1) {
      for (const id of ids) {
        bundleSizes.set(id, ids.length);
      }
    }
  }

  return buildRows(model, layout, input.kinds, input.slots, { order, bundleSizes });
}

/**
 * One row for each original node, with its kind, state and every original connection. Rings read from the centre out.
 * A flow follows the drawing, with folded members under their holders and nodes beyond the drawing limit at the end.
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
    if (isOverloaded(input, shaped)) {
      return flowRows(input, shaped, undefined);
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
    return flowRows(input, shaped, layout);
  }

  const model = buildModel(nodes, edges, centreId);
  return buildRows(model, listOnly ? undefined : layoutGraph(model, 'rings', steps), kinds, slots);
}
