import type { PluginGraphClient } from '@omniviewdev/runtime/api';
import type { GraphEdge, GraphNode } from '@omniviewdev/runtime/models';
import type { LinkedRowV2 } from '@omniviewdev/runtime/ui/extensions/v2';
import type { LinkedAnswer } from './extensionLinked';

// The rows a linked read is shown as. Only the reads make them, so they come with the reads and not with the entry of the window.

const NO_ROWS: readonly LinkedRowV2[] = Object.freeze([]);
const NOT_RECORDED: LinkedAnswer = Object.freeze({ state: 'not-recorded' });

function rowOf(node: GraphNode, edge: GraphEdge, labelOf: (plugin: string, connection: string) => string): LinkedRowV2 | undefined {
  const { pluginID, route, reference, handle } = node.resource;
  if (!handle || !reference) {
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

/** The answers of a linked read of one subject, as a contributor is shown them: each row by its handle, with no address. */
export function linkedAnswerOf(result: PluginGraphClient.ContributionAnswer, labelOf: (plugin: string, connection: string) => string): LinkedAnswer {
  if (result.unrecorded) {
    return NOT_RECORDED;
  }

  return Object.freeze({
    state: 'ready',
    asks: new Map(result.asks.map(({ id, linked, nodes, edges, truncated, coverage, refused }) => {
      const rows = nodes.flatMap((node, i) => rowOf(node, edges[i], labelOf) ?? []);
      return [id, Object.freeze({ linked, truncated, coverage, refused, rows: rows.length ? Object.freeze(rows) : NO_ROWS })] as const;
    })),
  });
}
