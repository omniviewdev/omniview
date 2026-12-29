import type { GraphFindRequest, GraphMatches } from '@omniviewdev/runtime/models';
import type { PaletteSource } from '../../../shell';
import type { RecordedStore } from '../../../shell/settings/model/recordedConnections';
import type { HostConnection } from '../../../shell/connections/types';
import { eligibleKind, type ObservedRankingContext, type ResolveTarget } from './resourceSearch';

// The palette's identifier search: a person pastes a security group ID, an ARN or a DNS name, and the palette lists the resources that hold it, in every plugin. The window asks the hub once, with the text as it is, and the hub reads it as
// an identifier (`link.ParseIdentifier`); text that is no identifier answers empty at once, so nothing here parses or recognises one. The call names one connection the window has open, because the request needs a target, and the hub reads
// every connection the window may read for an identifier. A row opens the page that shows the resource, through the tab model as every row of a place does, and the page is the one a link to the resource opens (`resources.ts`).
//
// This file is what the window holds from the start: the source, which says when it is asked, and the reference a row opens by. What a search does and how a reference is read is in `graphIdentifierSearch.ts`, which is read when the first
// identifier is searched or chosen. A static import would put it in the entry, which every window pays for whether or not a person ever pastes an identifier (docs/ui-next/AGENTS.md, the entry's budget).

/** What a row's `openRef` starts with. A handle of the observed resources is a UUID and has no colon, so the two never meet. */
export const IDENTIFIER_REF = 'identifier:';

/** What the source reads of the window: the hub's find, whether this build has a graph history, and the connections the window knows. */
export type GraphIdentifierHost = {
  /** The window's read of a find: the call the source ends when its ask is superseded. */
  readonly find: (
    request: GraphFindRequest,
  ) => PromiseLike<GraphMatches> & { readonly cancel: () => void };
  /** Whether this build has a graph history at all. */
  readonly offered: () => boolean;
  readonly connections: () => readonly HostConnection[];
  /** The connections the person records: the call is made through one of them when there is one, since the hub reads through a recorded connection across the others the window may read. */
  readonly recorded: Pick<RecordedStore, 'getSnapshot'>;
  /** The connection the page on screen is read in, which a search prefers among the connections that qualify. */
  readonly active: () => ObservedRankingContext | undefined;
  /** What a person calls a connection, when the window has a name for it. */
  readonly connectionName?: ((plugin: string, id: string) => string | undefined) | undefined;
};

/**
 * How long this source may take, from the moment it is asked, for the reading of its code and the hub's read together. The palette shows nothing until every source it asked has answered, and gives a source five seconds (`TIMING.timeout`); a word such as
 * "settings" looks like an identifier to the window and is none, and the hub is no faster than its slowest connection. Past the deadline the hub read is ended and the source answers with no rows, partial, so that the pages and commands that answered at once are shown.
 */
const DEADLINE_MS = 400;

const load = async () => import('./graphIdentifierSearch');

/** The resource a row's `openRef` names, found again when the row is chosen. */
export const resolveIdentifier: ResolveTarget = async (ref, signal) =>
  (await load()).resolveIdentifier(ref, signal);

/**
 * Whether a text may be an identifier, which is all the window says of it (the hub reads it): it has no white space, and it holds a `:`, a `/` or a `.` or is at least six characters long. An ARN, a DNS name and an ID of a resource do. The palette
 * waits for every source it asks before it shows any result (`runner.ts`: only a settled batch is published), so a source that is asked of every word a person types would hold back the pages, commands and tabs that answer at once.
 */
export const looksLikeIdentifier = (text: string): boolean =>
  !/\s/.test(text) && (/[:/.]/.test(text) || text.length >= 6);

/**
 * The resources that hold the text the palette holds, when it looks like an identifier and the hub reads it as one. One hub read for each query the palette asks (it debounces and ends a superseded ask, and the read is ended with it), and none while the window
 * has no open connection to name. The answer says it is partial while a live index is still being built, when the hub cut the page, when a connection did not answer, and when only one connection could be searched. The palette says whose source it is.
 */
export function graphIdentifierSource(
  host: GraphIdentifierHost,
): Omit<PaletteSource, 'plugin' | 'pluginName'> {
  return {
    id: 'host:identifiers',
    title: 'Identifiers',
    section: { id: 'identifiers', title: 'Identifiers' },
    // Narrowed past the plugin (to a connection, a type, a resource), a pasted identifier is not what is searched for.
    supports: (scope, query) =>
      eligibleKind(scope.kind) &&
      scope.chips.length === 0 &&
      looksLikeIdentifier(query.trim()) &&
      host.offered() &&
      host.connections().some((connection) => connection.state === 'connected'),
    search: async (query, scope, signal) => {
      const own = new AbortController();
      const end = () => {
        own.abort();
      };

      const { promise: late, resolve } = Promise.withResolvers<{
        readonly rows: readonly never[];
        readonly partial: true;
      }>();
      const timer = setTimeout(() => {
        resolve({ rows: [], partial: true });
        end();
      }, DEADLINE_MS);
      signal.addEventListener('abort', end, { once: true });
      try {
        return await Promise.race([
          late,
          load().then(async (search) =>
            search.searchIdentifier(host, query.trim(), scope.plugin, own.signal),
          ),
        ]);
      } finally {
        clearTimeout(timer);
        signal.removeEventListener('abort', end);
      }
    },
  };
}
