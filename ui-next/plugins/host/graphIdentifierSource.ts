import { scoreExactTextMatch } from '@omniviewdev/kit';
import { addressOfKey } from '@omniviewdev/runtime/api';
import type { GraphFindRequest, GraphMatch, GraphMatches } from '@omniviewdev/runtime/models';
import { resourceVisualKey, typeVisualKey } from '@omniviewdev/runtime/ui/v2';
import type { PaletteCandidate, PaletteSource } from '../../shell';
import { LIMITS } from '../../shell/core/palette/types';
import type { HostConnection } from './connections/types';
import { HOST_PLUGIN } from './hostPages';
import type { ObservedTarget, ResolveTarget } from './resourceSearch';

// The palette's identifier search: a person pastes a security group ID, an ARN or a DNS name, and the palette lists the resources that hold it, in every plugin. The window asks the hub once, with the text as it is, and the hub reads it as
// an identifier (`link.ParseIdentifier`); text that is no identifier answers empty at once, so nothing here parses or recognises one. The call names one connection the window has open, because the request needs a target, and the hub reads
// every connection the window may read for an identifier. A row opens the page that shows the resource, through the tab model as every row of a place does, and the page is the one a link to the resource opens (`resources.ts`).

const SOURCE = 'host:identifiers';
const REMOVED = 'Removed';
const SEARCH_FAILED = 'Identifiers could not be searched.';
/** What a row's `openRef` starts with. A handle of the observed resources is a UUID and has no colon, so the two never meet. */
const REF = 'identifier:';
const SEPARATOR = ' / ';

/** What the source reads of the window: the hub's find, whether this build has a graph history, and the connections the window knows. */
export type GraphIdentifierHost = {
  /** The window's read of a find (`createGraphReads().find`): the call the source ends when its ask is superseded. */
  readonly find: (request: GraphFindRequest) => PromiseLike<GraphMatches> & { readonly cancel: () => void };
  /** Whether this build has a graph history at all. */
  readonly offered: () => boolean;
  readonly connections: () => readonly HostConnection[];
  /** What a person calls a connection, when the window has a name for it. */
  readonly connectionName?: ((plugin: string, id: string) => string | undefined) | undefined;
};

/** The connection the call is made through: any one the window has open. */
const openConnection = (host: GraphIdentifierHost): HostConnection | undefined => host.connections().find((connection) => connection.state === 'connected');

export const isIdentifierRef = (ref: string): boolean => ref.startsWith(REF);

/** The resource a row's `openRef` names, or `undefined` for text this source did not write. The page is found from it by the caller, from the contributions the window has admitted. */
export const resolveIdentifier: ResolveTarget = async (ref) => {
  if (!isIdentifierRef(ref)) {
    return undefined;
  }

  let parts: unknown;
  try {
    parts = JSON.parse(ref.slice(REF.length));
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
    openRef: `${REF}${JSON.stringify([pluginID, route.connection, addressKey, incarnation ?? ''])}`,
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
 * The resources that hold the text the palette holds, when the hub reads it as an identifier. One hub read for each query the palette asks (it debounces and ends a superseded ask, and the read is ended with it), and none while the window has no open connection to
 * name. The answer says it is partial while a live index is still being built, or when the hub cut the page: the palette marks the source for it.
 */
export function graphIdentifierSource(host: GraphIdentifierHost): PaletteSource {
  return {
    id: SOURCE,
    plugin: HOST_PLUGIN,
    pluginName: 'Omniview',
    title: 'Identifiers',
    section: { id: 'identifiers', title: 'Identifiers' },
    // Narrowed past the plugin (to a connection, a type, a resource), a pasted identifier is not what is searched for.
    supports: (scope, query) => (scope.kind === 'all' || scope.kind === 'goto') && scope.chips.length === 0 && query.trim() !== '' && host.offered() && openConnection(host) !== undefined,
    search: async (query, scope, signal) => {
      signal.throwIfAborted();
      const connection = openConnection(host);
      if (connection === undefined) {
        return [];
      }

      const call = host.find({ target: { pluginID: connection.plugin, route: { connection: connection.key } }, identifier: query.trim(), limit: LIMITS.rowsPerProvider });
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
        .filter((match) => scope.plugin === null || match.resource.pluginID === scope.plugin)
        .slice(0, LIMITS.rowsPerProvider)
        .map((match) => rowOf(match, host));
      return { rows, partial: (coverage.indexing?.length ?? 0) > 0 || truncation.truncated };
    },
  };
}
