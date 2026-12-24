import type { LinkedResource } from '@omniviewdev/kit';
import type { PluginGraphClient } from '@omniviewdev/runtime/api';
import type { GraphEdge, GraphNode } from '@omniviewdev/runtime/models';
import type { LinkedRowV2 } from '@omniviewdev/runtime/ui/extensions/v2';
import type { LinkedAnswer } from './extensionLinked';

// The rows a linked read is shown as. Only the reads make them, so they come with the reads and not with the entry of the window.

const NO_ROWS: readonly LinkedRowV2[] = Object.freeze([]);
const NOT_RECORDED: LinkedAnswer = Object.freeze({ state: 'not-recorded' });

type Row = { readonly row: LinkedRowV2; readonly target: LinkedResource };

/** What a row's handle is kept by: the resource it names, incarnation and all. */
const objectOf = ({ plugin, connection, reference }: LinkedResource): string => JSON.stringify([plugin, connection, reference]);

function rowOf(node: GraphNode, edge: GraphEdge, labelOf: (plugin: string, connection: string) => string, handleOf: (object: string, handle: string) => string): Row | undefined {
  const { pluginID, route, reference, handle } = node.resource;
  if (!handle || !reference) {
    return undefined;
  }

  const via = edge.via;
  const target: LinkedResource = { plugin: pluginID, connection: route.connection, reference };
  const shown: LinkedRowV2 = Object.freeze({
    relationship: edge.type,
    // The subject is the first position of the answer.
    sense: edge.source === 0 ? 'outgoing' as const : 'incoming' as const,
    ...(via ? { via: Object.freeze({ kind: via.kind, rule: via.rule, strength: via.strength, ...(via.value ? { value: via.value } : {}) }) } : {}),
    plugin: pluginID,
    type: reference.address.type,
    connectionLabel: labelOf(pluginID, route.connection),
    name: reference.address.id,
    displayName: reference.address.id,
    handle: handleOf(objectOf(target), handle),
  });
  return { row: shown, target };
}

/**
 * The answers of a linked read of one subject, as a contributor is shown them: each row by its handle, with no address. Every answer seals its handles anew, so `held`, which the caller keeps for
 * the reads of one contributor and subject, gives a row the handle it had for as long as it names the same object, incarnation and all: a view that opened it keeps what it opened. `last` is what those reads said before: while the host
 * cannot say what an ask is linked to, the rows it was shown stay, but for those of a type that is no longer shared.
 */
export function linkedAnswerOf(result: PluginGraphClient.ContributionAnswer, labelOf: (plugin: string, connection: string) => string, held = new Map<string, string>(), last?: LinkedAnswer): LinkedAnswer {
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
    asks: new Map(result.asks.map(({ id, linked, nodes, edges, truncated, coverage, refused, notLent }) => {
      // Not known is not absent.
      const shown = linked === 'unknown' && last?.state === 'ready' ? last.asks.get(id) : undefined;
      const read = shown === undefined
        ? nodes.flatMap((node, i) => rowOf(node, edges[i], labelOf, handleOf) ?? [])
        : shown.rows.filter(row => !notLent?.includes(row.type)).map((row) => {
          const target = shown.targets.get(row.handle)!;
          held.set(objectOf(target), row.handle);
          return { row, target };
        });
      const rows = read.length ? Object.freeze(read.map(one => one.row)) : NO_ROWS;
      const targets = new Map(read.map(one => [one.row.handle, one.target]));
      return [id, Object.freeze({ linked, truncated: shown?.truncated ?? truncated, coverage, refused, rows, targets, ...(notLent?.length ? { notLent: Object.freeze([...notLent]) } : {}) })] as const;
    })),
  });
}
