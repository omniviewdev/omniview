import { idOfEdge, type Cell, type Envelope, type EnvelopeEdge } from '@omniviewdev/runtime/api';
import type { GraphEdge } from '@omniviewdev/runtime/models';
import type { Selection } from './types';

/** The canvas draws this many distinct resources, plus one mark for any it leaves out. */
export const RESULT_NODES = 300;

export const graphAvailable = ({ nodes, edges }: Envelope): boolean =>
  nodes.length !== 0 || edges.length !== 0;

export function defaultToGraph({ nodes, edges }: Envelope): boolean {
  if (edges.length === 0 || nodes.length <= RESULT_NODES) {
    return edges.length !== 0;
  }

  const seen = new Set<string>();
  for (const { resource } of nodes) {
    seen.add(resource.addressKey);
    if (seen.size > RESULT_NODES) {
      return false;
    }
  }

  return true;
}

/** Distinct facts can look identical after redaction. Number occurrences within a read, not over the growing scene: reading a neighbourhood twice must not double it. */
export function resultEdgeId(
  edge: Pick<GraphEdge, 'type' | 'from' | 'label' | 'sense'>,
  from: string,
  to: string,
  seen: Map<string, number>,
): string {
  const id = idOfEdge(edge, from, to);
  const sense = edge.sense ?? 'forward';
  const key =
    sense === 'forward' && edge.label === '' ? id : id + JSON.stringify([sense, edge.label]);
  const count = seen.get(key) ?? 0;
  seen.set(key, count + 1);
  return count === 0 ? key : `${key}:${String(count)}`;
}

/** The typed reader resolves every edge cell and every path hop to the exact edge object. Build this index once, only for answers that need it. */
const indexes = new WeakMap<Envelope, ReadonlyMap<EnvelopeEdge, string>>();

export function resultEdgeIds(envelope: Envelope): ReadonlyMap<EnvelopeEdge, string> {
  const held = indexes.get(envelope);
  if (held !== undefined) {
    return held;
  }

  const seen = new Map<string, number>();
  const ids = new Map<EnvelopeEdge, string>();
  for (const edge of envelope.edges) {
    ids.set(
      edge,
      resultEdgeId(edge, edge.source.resource.addressKey, edge.target.resource.addressKey, seen),
    );
  }

  indexes.set(envelope, ids);
  return ids;
}

function inCell(envelope: Envelope, cell: Cell, wanted: Selection): Selection {
  if (cell.tag === 'path' && wanted?.kind === 'edge') {
    // Endpoints alone cannot tell which of two parallel relationships the path crossed.
    const ids = resultEdgeIds(envelope);
    return cell.edges.some((edge) => ids.get(edge) === wanted.id) ? wanted : undefined;
  }

  if (cell.tag === 'node' || cell.tag === 'path') {
    const node =
      cell.tag === 'node'
        ? cell.node
        : wanted === undefined
          ? cell.nodes[0]
          : cell.nodes.find((member) => member.resource.addressKey === wanted.id);
    if (
      node !== undefined &&
      (wanted === undefined || (wanted.kind === 'node' && wanted.id === node.resource.addressKey))
    ) {
      return { kind: 'node', id: node.resource.addressKey };
    }
  } else if (cell.tag === 'edge') {
    const from = cell.edge.source.resource.addressKey;
    const to = cell.edge.target.resource.addressKey;
    if (wanted?.kind === 'node') {
      return wanted.id === from || wanted.id === to ? wanted : undefined;
    }

    // A loop is the relationship in the selection, as any other is. Structure draws it, and Rings count it on its resource: `drawnTarget` says so there.
    const id = resultEdgeIds(envelope).get(cell.edge)!;
    return wanted === undefined || wanted.id === id ? { kind: 'edge', id } : undefined;
  } else if (cell.tag === 'list') {
    return targetOf(envelope, cell.items, wanted);
  } else if (cell.tag === 'map') {
    for (const [, member] of cell.entries) {
      const found = inCell(envelope, member, wanted);
      if (found !== undefined) {
        return found;
      }
    }
  }

  return undefined;
}

/** The first thing in a row the graph can select, or the thing already selected wherever it occurs in the row. */
export function targetOf(
  envelope: Envelope,
  cells: readonly Cell[],
  wanted?: Selection,
): Selection {
  for (const cell of cells) {
    const found = inCell(envelope, cell, wanted);
    if (found !== undefined) {
      return found;
    }
  }

  return undefined;
}

/** A row's key is its index in the answer, not its position after sorting. A read of more rows may move a resource. */
export function rowFor(
  envelope: Envelope,
  target: NonNullable<Selection>,
  preferred?: string,
): string | undefined {
  const { rows } = envelope;
  if (
    preferred !== undefined &&
    targetOf(envelope, rows[Number(preferred)] ?? [], target) !== undefined
  ) {
    return preferred;
  }

  const index = rows.findIndex((cells) => targetOf(envelope, cells, target) !== undefined);
  return index === -1 ? undefined : String(index);
}
