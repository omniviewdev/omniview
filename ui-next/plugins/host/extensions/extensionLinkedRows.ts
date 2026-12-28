import type { LinkedResource } from '@omniviewdev/kit';
import type { PluginGraphClient } from '@omniviewdev/runtime/api';
import type { GraphEdge, GraphNode } from '@omniviewdev/runtime/models';
import type { LinkedRowV2 } from '@omniviewdev/runtime/ui/extensions/v2';
import type { LinkedAnswer } from './extensionLinked';

// The rows a linked read is shown as. Only the reads make them, so they come with the reads and not with the entry of the window.

const NO_ROWS: readonly LinkedRowV2[] = Object.freeze([]);
const NOT_RECORDED: LinkedAnswer = Object.freeze({ state: 'not-recorded' });

type Row = { readonly row: LinkedRowV2; readonly target: LinkedResource };

/** The most rows an offer is given over all its kinds, as the host answers (`DefaultLinkedPerRoot`). */
const MAX_ROWS = 10;

/** Whether a coverage names what a row is of as not listed: its type in its connection, or the whole connection. A lent answer names no connection. */
const unlisted = (
  { plugin, connection, reference }: LinkedResource,
  { indexing, skipped }: PluginGraphClient.AskAnswer['coverage'],
): boolean => {
  const covers = (one: { readonly plugin: string; readonly connection: string }) =>
    one.plugin === plugin && (one.connection === '' || one.connection === connection);
  return (
    skipped.some(covers) ||
    indexing?.some((one) => covers(one) && one.type === reference.address.type) === true
  );
};

/** All that an answer says, as text: the same text is the same answer. */
const textOf = (answer: ReadonlyMap<string, unknown>): string =>
  JSON.stringify([...answer], (_key, value: unknown) =>
    value instanceof Map ? [...value] : value,
  );

/** What a row's handle is kept by: the resource it names, incarnation and all. */
const objectOf = ({ plugin, connection, reference }: LinkedResource): string =>
  JSON.stringify([plugin, connection, reference]);

function rowOf(
  node: GraphNode,
  edge: GraphEdge,
  labelOf: (plugin: string, connection: string) => string,
  handleOf: (object: string, handle: string) => string,
): Row | undefined {
  const { pluginID, route, reference, handle } = node.resource;
  if (!handle || !reference) {
    return undefined;
  }

  const via = edge.via;
  const target: LinkedResource = { plugin: pluginID, connection: route.connection, reference };
  const shown: LinkedRowV2 = Object.freeze({
    relationship: edge.type,
    // The subject is the first position of the answer.
    sense: edge.source === 0 ? ('outgoing' as const) : ('incoming' as const),
    ...(via
      ? {
          via: Object.freeze({
            kind: via.kind,
            rule: via.rule,
            strength: via.strength,
            ...(via.value ? { value: via.value } : {}),
          }),
        }
      : {}),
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
 * has not listed a type, or knows nothing of a connection, the rows it was shown of them stay, but for those of a type that is no longer shared. An answer that says what `last` said is `last`.
 */
export function linkedAnswerOf(
  result: PluginGraphClient.ContributionAnswer,
  labelOf: (plugin: string, connection: string) => string,
  held = new Map<string, string>(),
  last?: LinkedAnswer,
): LinkedAnswer {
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

  const answer = Object.freeze({
    state: 'ready' as const,
    asks: new Map(
      result.asks.map(({ id, linked, nodes, edges, truncated, coverage, refused, notLent }) => {
        const read = nodes.flatMap((node, i) => rowOf(node, edges[i], labelOf, handleOf) ?? []);
        // Not listed is not absent: a row that was shown stays where the answer says that of its type and connection, and no other does.
        const shown = last?.state === 'ready' ? last.asks.get(id) : undefined;
        const said = read.length;
        let omitted = false;
        for (const row of shown?.rows ?? []) {
          const target = shown!.targets.get(row.handle)!;
          if (
            notLent?.includes(row.type) === true ||
            !unlisted(target, coverage) ||
            read.some((one) => one.row.handle === row.handle)
          ) {
            continue;
          }

          if (read.length >= MAX_ROWS) {
            omitted = true;
          } else {
            held.set(objectOf(target), row.handle);
            read.push({ row, target });
          }
        }

        const rows = read.length ? Object.freeze(read.map((one) => one.row)) : NO_ROWS;
        const targets = new Map(read.map((one) => [one.row.handle, one.target]));
        return [
          id,
          Object.freeze({
            linked,
            truncated: truncated || omitted || (read.length > said && shown!.truncated),
            coverage,
            refused,
            rows,
            targets,
            ...(notLent?.length ? { notLent: Object.freeze([...notLent]) } : {}),
          }),
        ] as const;
      }),
    ),
  });
  // One that says what was said is that answer still, so that nothing is drawn again: a redraw would tell the contributor that something was listed, also of a type it is not lent.
  return last?.state === 'ready' && textOf(last.asks) === textOf(answer.asks) ? last : answer;
}
