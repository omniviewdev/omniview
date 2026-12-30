import { scoreExactTextMatch } from '@omniviewdev/kit';
import { addressOfKey } from '@omniviewdev/runtime/api';
import type { GraphFindRequest, GraphMatch, GraphMatches } from '@omniviewdev/runtime/models';
import {
  ErrorTypes,
  parseAppError,
  resourceVisualKey,
  typeVisualKey,
} from '@omniviewdev/runtime/ui/v2';
import type { PaletteCandidate } from '../../../shell';
import { LIMITS } from '../../../shell/core/palette/types';
import { recordsConnection } from '../../../shell/settings/model/recordedConnections';
import type { HostConnection } from '../../../shell/connections/types';
import { IDENTIFIER_REF, type GraphIdentifierHost } from './graphIdentifierSource';
import type { ObservedTarget, ResolveTarget } from './resourceSearch';

// What the identifier search does once a person has pasted something: the choice of the connection the read is made through, the read, its rows, and the finding of a row's resource again when it is chosen. It is read when the first identifier is
// searched or chosen, and not before (`graphIdentifierSource.ts` is the part the window holds).

const REMOVED = 'Removed';
const SEARCH_FAILED = 'Identifiers could not be searched.';
const SEPARATOR = ' / ';
/** The most matches one find holds: a palette narrowed to a plugin asks for all of them, because the hub cannot narrow to a plugin and the rows of the others are dropped here. */
const MOST_MATCHES = 250;

/** The resource a row's `openRef` names, or `undefined` for text this source did not write. The page is found from it by the caller, from the contributions the window has admitted. */
export const resolveIdentifier: ResolveTarget = async (ref) => {
  if (!ref.startsWith(IDENTIFIER_REF)) {
    return undefined;
  }

  let parts: unknown;
  try {
    parts = JSON.parse(ref.slice(IDENTIFIER_REF.length));
  } catch {
    return undefined;
  }

  if (
    !Array.isArray(parts) ||
    parts.length !== 4 ||
    !parts.every((part): part is string => typeof part === 'string') ||
    parts[0] === '' ||
    parts[1] === ''
  ) {
    return undefined;
  }

  const [plugin, connection, addressKey, incarnation] = parts;
  const address = addressOfKey(addressKey ?? '');
  if (
    plugin === undefined ||
    connection === undefined ||
    addressKey === undefined ||
    incarnation === undefined ||
    address === undefined
  ) {
    return undefined;
  }

  const { provider, type, id, scope } = address;
  return {
    plugin,
    connection,
    addressKey,
    incarnation,
    address: {
      provider,
      type,
      id,
      scope: scope.map(({ dimension, value }) => ({ dimension, value })),
    },
  } satisfies ObservedTarget;
};

function rowOf(match: GraphMatch, host: GraphIdentifierHost): PaletteCandidate {
  const { resource, removed } = match;
  const { pluginID, route, reference, addressKey } = resource;
  const { address, incarnation } = reference;
  return {
    id: JSON.stringify([pluginID, route.connection, addressKey]),
    kind: 'resource',
    title: address.id,
    // The connection, the address and the incarnation the resource was found as: what the page is found from when the row opens.
    openRef: `${IDENTIFIER_REF}${JSON.stringify([pluginID, route.connection, addressKey, incarnation ?? ''])}`,
    // An identifier read is exact: the row ranks as a whole name does, so that it leads the list for a pasted identifier.
    rank: scoreExactTextMatch(1),
    resourceContext: {
      kindLabel: address.type,
      scope: address.scope.map(({ value }) => value).join(SEPARATOR),
      connection: host.connectionName?.(pluginID, route.connection) ?? route.connection,
    },
    icon: 'box',
    subject: {
      visual: resourceVisualKey(addressKey),
      type: typeVisualKey(address.provider, address.type),
      fallback: 'box',
    },
    // A resource that is gone has no page to open: the row says so and does nothing.
    ...(removed ? { unavailable: REMOVED } : {}),
  };
}

/**
 * The connection the read is made through, and whether the person records it. A recorded connection is preferred, since the hub reads through one across the other connections the window may read, and a connection that is live only is read alone. Among
 * the connections that qualify the one the page on screen is read in comes first, and else the first the window lists.
 */
function targetOf(
  host: GraphIdentifierHost,
): { readonly connection: HostConnection; readonly recorded: boolean } | undefined {
  const open = host.connections().filter((connection) => connection.state === 'connected');
  const state = host.recorded.getSnapshot();
  const recorded =
    state.phase === 'ready' && state.on
      ? open.filter(({ plugin, key }) => recordsConnection(state, { plugin, connection: key }))
      : [];
  const pool = recorded.length > 0 ? recorded : open;
  const active = host.active();
  const connection =
    pool.find(({ plugin, key }) => plugin === active?.pluginID && key === active.connectionID) ??
    pool[0];
  return connection === undefined ? undefined : { connection, recorded: recorded.length > 0 };
}

/**
 * The resources that hold `text`, when the hub reads it as an identifier: one read, ended when `signal` aborts. Through a recorded connection the read asks for the resources that are gone as well, which only a recorded connection answers; when the hub answers
 * that it holds nothing of the connection (the setting is on and nothing is recorded yet: the class `UNAVAILABLE`, which is all the hub's answer says of it) the read is made again without them, and it is then a read of that one connection as it is now. Any other
 * failure is the source's. `plugin` is the plugin the palette is narrowed to, and `null` when it is not: a narrowed palette lists that plugin's resources alone.
 * The answer is partial while a live index is still being built, when a connection did not answer, when the hub cut the page, when rows of the plugin were left out to fit the palette, and when only one connection could be searched (none is recorded, or the read fell back
 * to the connection as it is now), which the answer says.
 */
export async function searchIdentifier(
  host: GraphIdentifierHost,
  text: string,
  plugin: string | null,
  signal: AbortSignal,
) {
  signal.throwIfAborted();
  const target = targetOf(host);
  if (target === undefined) {
    return [];
  }

  const { connection, recorded } = target;
  const read = async (includeRemoved: boolean): Promise<GraphMatches> => {
    const call = host.find({
      target: { pluginID: connection.plugin, route: { connection: connection.key } },
      identifier: text,
      limit: plugin === null ? LIMITS.rowsPerProvider : MOST_MATCHES,
      ...(includeRemoved ? { includeRemoved } : {}),
    } satisfies GraphFindRequest);
    const cancel = () => {
      call.cancel();
    };

    signal.addEventListener('abort', cancel, { once: true });
    try {
      return await call;
    } finally {
      signal.removeEventListener('abort', cancel);
    }
  };

  let answer: GraphMatches;
  let alone = !recorded;
  try {
    answer = await read(recorded).catch(async (error: unknown) => {
      signal.throwIfAborted();
      if (!recorded || parseAppError(error).type !== ErrorTypes.CONNECTION_FAILED) {
        throw error;
      }

      alone = true;
      return read(false);
    });
  } catch {
    signal.throwIfAborted();
    throw new Error(SEARCH_FAILED);
  }

  signal.throwIfAborted();
  const { coverage, truncation } = answer;
  // A find that nothing holds may come as `null` and not as an empty list.
  const kept = (answer.matches ?? []).filter(
    (match) => plugin === null || match.resource.pluginID === plugin,
  );
  const rows = kept.slice(0, LIMITS.rowsPerProvider).map((match) => rowOf(match, host));
  const name = host.connectionName?.(connection.plugin, connection.key) ?? connection.name;
  return {
    rows,
    partial:
      alone ||
      kept.length > rows.length ||
      coverage.partial ||
      (coverage.indexing?.length ?? 0) > 0 ||
      truncation.truncated,
    ...(alone ? { coverage: `Searched ${name} only` } : {}),
  };
}
