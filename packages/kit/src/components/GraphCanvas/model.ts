import type { CanvasEdge, CanvasNode } from './types';

// The graph as the part reasons about it: the caller's nodes and edges with what cannot be drawn left out, in an order that does not depend on the order the caller gave them in, and with the adjacency every other step reads. Pure:
// the same nodes, edges and centre always give the same model, which is what makes the layout the same.

/** Orders strings by their UTF-16 code units: the same everywhere, unlike a locale's collation. */
export function compare(a: string, b: string): number {
  return a < b ? -1 : a > b ? 1 : 0;
}

export type GraphModel = {
  /** Every node once, by the ring it is drawn on, then its kind, label and id. */
  readonly nodes: readonly CanvasNode[];
  readonly byId: ReadonlyMap<string, CanvasNode>;
  /** Every connection once, by id, that joins two different nodes the graph holds. */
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
 * The model of a graph. A node whose id was already seen is dropped (the first stays); so is an edge whose id was, one whose ends are not nodes, and one that starts and ends at the same node. The centre is the node named by
 * `centreId`, else the one on the lowest ring. Only the centre is on ring 0.
 */
export function buildModel(nodes: readonly CanvasNode[], edges: readonly CanvasEdge[], centreId: string | undefined, pick = true): GraphModel {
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
      if (centre === undefined || node.step < centre.step || (node.step === centre.step && compare(node.id, centre.id) < 0)) {
        centre = node;
      }
    }
  }

  const rings = new Map<string, number>();
  for (const node of seen.values()) {
    rings.set(node.id, node === centre ? 0 : ringOf(node.step));
  }

  const ordered = [...seen.values()].sort((a, b) => (rings.get(a.id) ?? 0) - (rings.get(b.id) ?? 0) || compare(a.kind, b.kind) || compare(a.label, b.label) || compare(a.id, b.id));
  const byId = new Map(ordered.map((node) => [node.id, node] as const));

  const known = new Set<string>();
  const kept: CanvasEdge[] = [];
  for (const edge of edges) {
    if (known.has(edge.id) || edge.from === edge.to || !byId.has(edge.from) || !byId.has(edge.to)) {
      continue;
    }

    known.add(edge.id);
    kept.push(edge);
  }

  kept.sort((a, b) => compare(a.id, b.id));
  const outgoing = new Map<string, CanvasEdge[]>();
  const incoming = new Map<string, CanvasEdge[]>();
  for (const edge of kept) {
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
