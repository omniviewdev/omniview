import { LABEL_LEVELS, SUBLABEL_LEVELS, SUBLABEL_MAX_CHARS, lengthOf } from './geometry';
import type { CanvasEdge, CanvasNode, GraphView } from './types';
import { compareText } from '../../shared/values';

// The graph as the part reasons about it: the caller's nodes and edges with what cannot be drawn left out, in an order that does not depend on the order the caller gave them in, and with the adjacency every other step reads. Pure:
// the same nodes, edges and centre always give the same model, which is what makes the layout the same.

/** Orders strings by their UTF-16 code units: the same everywhere, unlike a locale's collation. */
export function compare(a: string, b: string): number {
  return compareText(a, b);
}

export type GraphModel = {
  /** Every node once: by id in a flow; by ring, kind, label and id in rings. */
  readonly nodes: readonly CanvasNode[];
  readonly byId: ReadonlyMap<string, CanvasNode>;
  /** Every connection once, by id, between known nodes. Flows retain self-loops for cycle detection. */
  readonly edges: readonly CanvasEdge[];
  readonly centre: CanvasNode | undefined;
  /** The ring each node is drawn on: the centre on 0, every other node on 1 or more. */
  readonly rings: ReadonlyMap<string, number>;
  readonly outgoing: ReadonlyMap<string, readonly CanvasEdge[]>;
  readonly incoming: ReadonlyMap<string, readonly CanvasEdge[]>;
};

/** A ring number as the part draws it: a whole number, 1 or more, whatever the caller wrote. */
function ringOf(step: number): number {
  return Number.isFinite(step) ? Math.max(1, Math.round(step)) : 1;
}

/**
 * Keep the first node and edge of each id and drop edges with missing ends. Rings pick a centre when none is named.
 * In a flow the ranker sees every loop. Only the list visits both ends of a loop; a node is never its own keyboard neighbour.
 */
export function buildModel(
  nodes: readonly CanvasNode[],
  edges: readonly CanvasEdge[],
  centreId: string | undefined,
  pick = true,
  view: GraphView = 'graph',
): GraphModel {
  const seen = new Map<string, CanvasNode>();
  for (const node of nodes) {
    if (!seen.has(node.id)) {
      seen.set(node.id, node);
    }
  }

  let centre = centreId === undefined ? undefined : seen.get(centreId);
  // A flow has no centre but the one it names (`pick` false).
  if (centre === undefined && pick) {
    for (const node of seen.values()) {
      if (
        centre === undefined ||
        node.step < centre.step ||
        (node.step === centre.step && compare(node.id, centre.id) < 0)
      ) {
        centre = node;
      }
    }
  }

  const rings = new Map<string, number>();
  for (const node of seen.values()) {
    rings.set(node.id, node === centre ? 0 : ringOf(node.step));
  }

  const ordered = [...seen.values()].sort(
    pick
      ? (a, b) =>
          (rings.get(a.id) ?? 0) - (rings.get(b.id) ?? 0) ||
          compare(a.kind, b.kind) ||
          compare(a.label, b.label) ||
          compare(a.id, b.id)
      : (a, b) => compare(a.id, b.id),
  );
  const byId = new Map(ordered.map((node) => [node.id, node] as const));

  const known = new Set<string>();
  const kept: CanvasEdge[] = [];
  for (const edge of edges) {
    if (
      known.has(edge.id) ||
      (pick && edge.from === edge.to) ||
      !byId.has(edge.from) ||
      !byId.has(edge.to)
    ) {
      continue;
    }

    known.add(edge.id);
    kept.push(edge);
  }

  kept.sort((a, b) => compare(a.id, b.id));
  const outgoing = new Map<string, CanvasEdge[]>();
  const incoming = new Map<string, CanvasEdge[]>();
  for (const edge of kept) {
    if (view === 'graph' && edge.from === edge.to) {
      continue;
    }

    const out = outgoing.get(edge.from);
    if (out === undefined) {
      outgoing.set(edge.from, [edge]);
    } else {
      out.push(edge);
    }

    const into = incoming.get(edge.to);
    if (into === undefined) {
      incoming.set(edge.to, [edge]);
    } else {
      into.push(edge);
    }
  }

  return { nodes: ordered, byId, edges: kept, centre, rings, outgoing, incoming };
}

/** The last immutable input and its model. The layout and icon lookup need only the model from the last change to their inputs. */
export type GraphObservation = {
  readonly nodes: readonly CanvasNode[];
  readonly edges: readonly CanvasEdge[];
  readonly centreId: string | undefined;
  readonly pick: boolean;
  readonly model: GraphModel;
  readonly basis: GraphModel;
};

/** A fresh read may reconstruct the reference without changing any visual subscription. */
export function sameVisual(a: CanvasNode['visual'], b: CanvasNode['visual']): boolean {
  return (
    a === b ||
    (a !== undefined &&
      b !== undefined &&
      a.visual === b.visual &&
      a.type === b.type &&
      a.fallback === b.fallback)
  );
}

/** Only status can change without reconsidering a fold. Activity, in particular, can protect a member from being folded. */
export function sameNodeExceptStatus(a: CanvasNode, b: CanvasNode): boolean {
  return (
    a.id === b.id &&
    a.kind === b.kind &&
    a.label === b.label &&
    a.sublabel === b.sublabel &&
    a.reason === b.reason &&
    a.identifier === b.identifier &&
    a.width === b.width &&
    a.step === b.step &&
    a.state === b.state &&
    a.stateLabel === b.stateLabel &&
    a.activity === b.activity &&
    a.mark === b.mark &&
    a.dimmed === b.dimmed &&
    a.hiddenConnections === b.hiddenConnections &&
    a.live === b.live &&
    a.groupId === b.groupId &&
    a.tier === b.tier &&
    a.form === b.form &&
    sameVisual(a.visual, b.visual)
  );
}

export function sameStatus(a: CanvasNode['status'], b: CanvasNode['status']): boolean {
  return a === b || (a?.role === b?.role && a?.label === b?.label);
}

/** A changed second line may reuse every layout level when its measured width is unchanged or both words fit under even the shortest first line that admits it. A centre's first line is wider still. */
function sameSecondLineBox(old: CanvasNode, node: CanvasNode): boolean {
  if (old.sublabel === node.sublabel) {
    return true;
  }

  if (!old.sublabel || !node.sublabel) {
    return false;
  }

  const a = Math.min(lengthOf(old.sublabel), SUBLABEL_MAX_CHARS);
  const b = Math.min(lengthOf(node.sublabel), SUBLABEL_MAX_CHARS);
  return (
    a === b || Math.max(a, b) <= Math.min(lengthOf(node.label), LABEL_LEVELS[SUBLABEL_LEVELS - 1]!)
  );
}

/**
 * A new observation can change activity, state, mark, dimming and permission to open without changing order, adjacency, measurements or visuals. Compare only replaced nodes. A different edge, a reorder or a duplicate node id takes the usual path,
 * including its first-id-wins rule. `byId` is in model order; replacing a value in the copy keeps that order.
 */
function updateNodes(
  before: GraphObservation,
  nodes: readonly CanvasNode[],
  edges: readonly CanvasEdge[],
): GraphModel | undefined {
  const { model } = before;
  if (
    nodes.length !== model.nodes.length ||
    nodes.length !== before.nodes.length ||
    (edges !== before.edges &&
      (edges.length !== before.edges.length ||
        !edges.every((edge, index) => edge === before.edges[index])))
  ) {
    return undefined;
  }

  let byId: Map<string, CanvasNode> | undefined;
  for (let i = 0; i < nodes.length; i += 1) {
    const node = nodes[i]!;
    const old = before.nodes[i]!;
    if (node === old) {
      continue;
    }

    if (
      node.id !== old.id ||
      node.step !== old.step ||
      node.kind !== old.kind ||
      node.label !== old.label ||
      node.hiddenConnections !== old.hiddenConnections ||
      node.tier !== old.tier ||
      node.form !== old.form ||
      node.width !== old.width ||
      node.groupId !== old.groupId ||
      !sameVisual(node.visual, old.visual) ||
      !sameSecondLineBox(old, node)
    ) {
      return undefined;
    }

    byId ??= new Map(model.byId);
    byId.set(node.id, node);
  }

  return byId === undefined
    ? model
    : {
        ...model,
        byId,
        nodes: [...byId.values()],
        centre: model.centre === undefined ? undefined : byId.get(model.centre.id),
      };
}

export function observeGraph(
  before: GraphObservation | undefined,
  nodes: readonly CanvasNode[],
  edges: readonly CanvasEdge[],
  centreId: string | undefined,
  pick: boolean,
): GraphObservation {
  if (before !== undefined && before.centreId === centreId && before.pick === pick) {
    if (before.nodes === nodes && before.edges === edges) {
      return before;
    }

    const model = updateNodes(before, nodes, edges);
    if (model !== undefined) {
      return { ...before, nodes, edges, model };
    }
  }

  const model = buildModel(nodes, edges, centreId, pick);
  return { nodes, edges, centreId, pick, model, basis: model };
}
