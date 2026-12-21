import { scoreExactTextMatch } from '@omniviewdev/kit';
import { addressOfKey } from '@omniviewdev/runtime/api';
import type { GraphMatch, GraphMatches } from '@omniviewdev/runtime/models';
import { resourceVisualKey, typeVisualKey } from '@omniviewdev/runtime/ui/v2';
import type { PaletteCandidate } from '../../shell';
import { LIMITS } from '../../shell/core/palette/types';
import type { HostConnection } from './connections/types';
import { IDENTIFIER_REF, type GraphIdentifierHost } from './graphIdentifierSource';
import type { ObservedTarget, ResolveTarget } from './resourceSearch';

// What the identifier search does once a person has pasted something: the read, its rows, and the finding of a row's resource again when it is chosen. It is read when the first identifier is searched or chosen, and not before
// (`graphIdentifierSource.ts` is the part the window holds).

const REMOVED = 'Removed';
const SEARCH_FAILED = 'Identifiers could not be searched.';
const SEPARATOR = ' / ';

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

  if (!Array.isArray(parts) || parts.length !== 4 || !parts.every((part): part is string => typeof part === 'string') || parts[0] === '' || parts[1] === '') {
    return undefined;
  }

  const [plugin, connection, addressKey, incarnation] = parts;
  const address = addressOfKey(addressKey ?? '');
  if (plugin === undefined || connection === undefined || addressKey === undefined || incarnation === undefined || address === undefined) {
    return undefined;
  }

  const { provider, type, id, scope } = address;
  return { plugin, connection, addressKey, incarnation, address: { provider, type, id, scope: scope.map(({ dimension, value }) => ({ dimension, value })) } } satisfies ObservedTarget;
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
      kindVisual: typeVisualKey(address.provider, address.type),
      scope: address.scope.map(({ value }) => value).join(SEPARATOR),
      connection: host.connectionName?.(pluginID, route.connection) ?? route.connection,
    },
    icon: 'box',
    subject: { visual: resourceVisualKey(addressKey), fallback: 'box' },
    // A resource that is gone has no page to open: the row says so and does nothing.
    ...(removed ? { unavailable: REMOVED } : {}),
  };
}

/**
 * The resources that hold `text`, when the hub reads it as an identifier: one read through `connection`, ended when `signal` aborts. The answer says it is partial while a live index is still being built, or when the hub cut the page. `plugin` is the plugin the
 * palette is narrowed to, and `null` when it is not: a narrowed palette lists that plugin's resources alone.
 */
export async function searchIdentifier(host: GraphIdentifierHost, connection: HostConnection, text: string, plugin: string | null, signal: AbortSignal) {
  signal.throwIfAborted();
  const call = host.find({ target: { pluginID: connection.plugin, route: { connection: connection.key } }, identifier: text, limit: LIMITS.rowsPerProvider });
  const cancel = () => {
    call.cancel();
  };

  signal.addEventListener('abort', cancel, { once: true });
  let answer: GraphMatches;
  try {
    answer = await call;
  } catch {
    signal.throwIfAborted();
    throw new Error(SEARCH_FAILED);
  } finally {
    signal.removeEventListener('abort', cancel);
  }

  signal.throwIfAborted();
  const { matches, coverage, truncation } = answer;
  const rows = matches
    .filter((match) => plugin === null || match.resource.pluginID === plugin)
    .slice(0, LIMITS.rowsPerProvider)
    .map((match) => rowOf(match, host));
  return { rows, partial: (coverage.indexing?.length ?? 0) > 0 || truncation.truncated };
}
