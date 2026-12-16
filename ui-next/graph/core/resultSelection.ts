import { idOfEdge, type Cell, type Envelope } from '@omniviewdev/runtime/api';
import type { GraphEdge } from '@omniviewdev/runtime/models';
import type { Selection } from './types';

/** The canvas draws this many distinct resources, plus one mark for any it leaves out. */
export const RESULT_NODES = 300;

export const graphAvailable = ({ nodes, edges }: Envelope): boolean => nodes.length !== 0 || edges.length !== 0;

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

/** The scene's edge identity, qualified when a statement distinguishes parallel declarations in the same interval. */
export function resultEdgeId(edge: Pick<GraphEdge, 'type' | 'from' | 'label' | 'sense'>, from: string, to: string): string {
  const id = idOfEdge(edge, from, to);
  const sense = edge.sense ?? 'forward';
  return sense === 'forward' && edge.label === '' ? id : id + JSON.stringify([sense, edge.label]);
}

function inCell(cell: Cell, wanted: Selection): Selection {
  if (cell.tag === 'node' || cell.tag === 'path') {
    const node = cell.tag === 'node' ? cell.node : wanted === undefined ? cell.nodes[0] : cell.nodes.find((member) => member.resource.addressKey === wanted.id);
    if (node !== undefined && (wanted === undefined || (wanted.kind === 'node' && wanted.id === node.resource.addressKey))) {
      return { kind: 'node', id: node.resource.addressKey };
    }
  } else if (cell.tag === 'edge') {
    const from = cell.edge.source.resource.addressKey;
    const to = cell.edge.target.resource.addressKey;
    if (wanted?.kind === 'node') {
      return wanted.id === from || wanted.id === to ? wanted : undefined;
    }

    const id = resultEdgeId(cell.edge, from, to);
    return wanted === undefined || wanted.id === id ? { kind: 'edge', id } : undefined;
  } else if (cell.tag === 'list') {
    return targetOf(cell.items, wanted);
  } else if (cell.tag === 'map') {
    for (const [, member] of cell.entries) {
      const found = inCell(member, wanted);
      if (found !== undefined) {
        return found;
      }
    }
  }

  return undefined;
}

/** The first thing in a row the graph can select, or the thing already selected wherever it occurs in the row. */
export function targetOf(cells: readonly Cell[], wanted?: Selection): Selection {
  for (const cell of cells) {
    const found = inCell(cell, wanted);
    if (found !== undefined) {
      return found;
    }
  }

  return undefined;
}

/** A row's key is its index in the answer, not its position after sorting. A read of more rows may move a resource. */
export function rowFor({ rows }: Envelope, target: NonNullable<Selection>, preferred?: string): string | undefined {
  if (preferred !== undefined && targetOf(rows[Number(preferred)] ?? [], target) !== undefined) {
    return preferred;
  }

  const index = rows.findIndex((cells) => targetOf(cells, target) !== undefined);
  return index === -1 ? undefined : String(index);
}
