import type { GraphEdge, GraphLinked, GraphNode } from '@omniviewdev/runtime/models';
import type { LinkedRowV2 } from '@omniviewdev/runtime/ui/extensions/v2';
import type { LinkedAnswer } from './extensionLinked';

// The rows a linked read is shown as. Only the reads make them, so they come with the reads and not with the entry of the window.

const NO_ROWS: readonly LinkedRowV2[] = Object.freeze([]);

function rowOf(node: GraphNode, edge: GraphEdge, labelOf: (plugin: string, connection: string) => string): LinkedRowV2 | undefined {
  const { pluginID, route, reference, handle } = node.resource;
  if (!handle) {
    return undefined;
  }

  const via = edge.via;
  return Object.freeze({
    relationship: edge.type,
    // The subject is the first position of the answer.
    sense: edge.source === 0 ? 'outgoing' as const : 'incoming' as const,
    ...(via ? { via: Object.freeze({ kind: via.kind, rule: via.rule, strength: via.strength, ...(via.value ? { value: via.value } : {}) }) } : {}),
    plugin: pluginID,
    type: reference.address.type,
    connectionLabel: labelOf(pluginID, route.connection),
    name: reference.address.id,
    displayName: reference.address.id,
    handle,
    interval: Object.freeze({ from: edge.from, to: edge.to }),
  });
}

/** The rows of a linked read of one subject, as a contributor is shown them: each by its handle, with no address. */
export function linkedAnswerOf(result: GraphLinked, labelOf: (plugin: string, connection: string) => string): LinkedAnswer {
  const root = result.roots[0];
  const rows = root?.nodes.flatMap((node, i) => rowOf(node, root.edges[i], labelOf) ?? []) ?? [];
  return Object.freeze({
    state: 'ready', rows: rows.length ? Object.freeze(rows) : NO_ROWS, coverage: result.coverage,
    truncated: result.truncation.truncated || (root !== undefined && root.count.n > root.nodes.length),
  });
}
