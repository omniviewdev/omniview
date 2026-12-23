import type { PluginGraphClient } from '@omniviewdev/runtime/api';
import type { GraphEdge, GraphNode } from '@omniviewdev/runtime/models';
import type { LinkedRowV2 } from '@omniviewdev/runtime/ui/extensions/v2';
import type { LinkedAnswer } from './extensionLinked';

// The rows a linked read is shown as. Only the reads make them, so they come with the reads and not with the entry of the window.

const NO_ROWS: readonly LinkedRowV2[] = Object.freeze([]);
const NOT_RECORDED: LinkedAnswer = Object.freeze({ state: 'not-recorded' });

function rowOf(node: GraphNode, edge: GraphEdge, labelOf: (plugin: string, connection: string) => string, handleOf: (object: string, handle: string) => string): LinkedRowV2 | undefined {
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
    handle: handleOf(JSON.stringify([pluginID, route.connection, reference]), handle),
  });
}

/**
 * The answers of a linked read of one subject, as a contributor is shown them: each row by its handle, with no address. Every answer seals its handles anew, so `held`, which the caller keeps for
 * the reads of one contributor and subject, gives a row the handle it had for as long as it names the same object, incarnation and all: a view that opened it keeps what it opened.
 */
export function linkedAnswerOf(result: PluginGraphClient.ContributionAnswer, labelOf: (plugin: string, connection: string) => string, held = new Map<string, string>()): LinkedAnswer {
  if (result.unrecorded) {
    return NOT_RECORDED;
  }

  const before = new Map(held);
  held.clear();
  const handleOf = (object: string, handle: string): string => {
    const kept = held.get(object) ?? before.get(object) ?? handle;
    held.set(object, kept);
    return kept;
  };

  return Object.freeze({
    state: 'ready',
    asks: new Map(result.asks.map(({ id, linked, nodes, edges, truncated, coverage, refused }) => {
      const rows = nodes.flatMap((node, i) => rowOf(node, edges[i], labelOf, handleOf) ?? []);
      return [id, Object.freeze({ linked, truncated, coverage, refused, rows: rows.length ? Object.freeze(rows) : NO_ROWS })] as const;
    })),
  });
}
