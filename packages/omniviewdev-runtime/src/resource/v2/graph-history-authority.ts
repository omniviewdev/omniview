import { parseAppError } from '../../errors/parseAppError';
import { ErrorTypes } from '../../errors/types';
import type { ResourceReference } from './domain';
import type {
  GraphActionRunsResult,
  GraphHistoryChanges,
  GraphHistoryChangesRequest,
  GraphHistoryCoverageRequest,
  GraphHistoryCoverageResult,
  GraphHistoryFindRequest,
  GraphHistoryInfo,
  GraphHistoryInfoRequest,
  GraphHistoryMatches,
  GraphHistoryNeighbourhood,
  GraphHistoryNeighbourhoodRequest,
  GraphHistoryActionRunsRequest,
  GraphHistoryRequest,
  GraphHistoryTarget,
  GraphHistoryVersions,
} from './graph-history';
import type { ResolveTargetRequest } from './host';

// A resource is named by an address, and the address carries the authority that was current when the link or the tab was made. The host issues a new authority each time it starts and each time a connection is made again, and refuses a
// read whose address carries another (409 `RESET_REQUIRED`, "Reference authority is not current for this route"): a saved tab, or a link, would be refused after every restart, and asking again with the same address cannot help. So a
// window that reads the history of a resource it was told of earlier asks the connection's plugin for the authority that is current for the kind of the resource (`ResolveTarget`, as `useResolvedResourceTarget` does) and reads with that.
// When the host answers `RESET_REQUIRED` to the resolution, or to the read, the window resolves once more and reads once more; any other answer, and a second `RESET_REQUIRED`, are the read's own.
//
// The Graph page of the window and the history handle that a plugin's pages are given (`ContextV1.history`) read the same way, so they share this one decorator.

/** A read that can be cancelled: a promise, and the function that ends it. The runtime's `CancellablePromise` is one. */
export type Cancellable<T> = PromiseLike<T> & { readonly cancel: () => void };

/** A read that can be cancelled: the promise itself, and the function that ends it. */
const cancellable = <T>(promise: Promise<T>, cancel: () => void): Cancellable<T> => Object.assign(promise, { cancel });

/**
 * What a window needs of a resolved target: the authority the host issued for it, and, when the resolution names it, the provider of the kind. The runtime's `ResolvedResourceTarget` is one. A resource whose address names another provider than
 * the one the connection's plugin serves the kind under is refused before any read.
 */
export type ResolvedAuthority = { readonly target: { readonly authority: string; readonly provider?: string | undefined } };

/** What the decorator asks of a connection's plugin to know the authority that is current: the runtime's `ResourceClient.ResolveTarget`. */
export type AuthorityClient = {
  readonly resolve: (plugin: string, request: ResolveTargetRequest) => Cancellable<ResolvedAuthority>;
};

/** The reads of the graph history that a window makes, as `GraphQueryClient` offers them: each answers a promise that can be cancelled. */
export type GraphHistoryReads = {
  readonly info: (request: GraphHistoryInfoRequest) => Cancellable<GraphHistoryInfo>;
  readonly neighbourhood: (request: GraphHistoryNeighbourhoodRequest) => Cancellable<GraphHistoryNeighbourhood>;
  readonly changes: (request: GraphHistoryChangesRequest) => Cancellable<GraphHistoryChanges>;
  readonly coverage: (request: GraphHistoryCoverageRequest) => Cancellable<GraphHistoryCoverageResult>;
  readonly history: (request: GraphHistoryRequest) => Cancellable<GraphHistoryVersions>;
  readonly actionRuns: (request: GraphHistoryActionRunsRequest) => Cancellable<GraphActionRunsResult>;
  /** The resources of one kind whose names begin with a prefix, as of a time (now when none is given), a page at a time. */
  readonly find: (request: GraphHistoryFindRequest) => Cancellable<GraphHistoryMatches>;
};

/** Whether the host refused because what the request carries is no longer current: by the class of the refusal (`RESET_REQUIRED`) or by the type of the host's own answer. */
const isReset = (error: unknown): boolean => {
  const { code, type } = parseAppError(error);
  return code === 'RESET_REQUIRED' || type === ErrorTypes.RESOURCE_RESET_REQUIRED;
};

/** The refusal of a resource whose address names another provider than the connection's plugin serves its kind under, in the shape of the host's own refusals (`parseAppError` reads it). Nothing was asked of the history. */
const foreignProvider = (): unknown => ({ code: 'INVALID_REQUEST', title: 'Invalid request', message: 'The resource does not belong to the plugin of this connection.' });

/** The reference with the authority that is current. */
const withAuthority = (reference: ResourceReference, authority: string): ResourceReference => ({ ...reference, address: { ...reference.address, authority } });

/**
 * The reads of `history` that name a resource, made with the authority that is current for its connection and kind. The authority of a kind is resolved once and kept, for every read of that kind; it is forgotten when its resolution fails, and
 * when the host says it is no longer current. A read that names no resource (the whole history, the coverage of a connection, a find) is passed on as it is. Whatever else `history` holds is kept as it is.
 */
export function withCurrentAuthority<Port extends GraphHistoryReads>(history: Port, client: AuthorityClient): Port {
  const kept = new Map<string, Promise<ResolvedAuthority['target']>>();

  // The promise that is returned is the one that is kept: which authority a read used is told by its identity, and an async function would return another.
  const targetOf = (key: string, plugin: string, connection: string, type: string): Promise<ResolvedAuthority['target']> => {
    const held = kept.get(key);
    if (held !== undefined) {
      return held;
    }

    const asking = (async (): Promise<ResolvedAuthority['target']> => (await client.resolve(plugin, { route: { connection }, type })).target)();
    kept.set(key, asking);
    asking.catch(() => {
      if (kept.get(key) === asking) {
        kept.delete(key);
      }
    });
    return asking;
  };

  function through<Request extends { readonly target: GraphHistoryTarget }, Answer>(read: (request: Request) => Cancellable<Answer>): (request: Request) => Cancellable<Answer> {
    return (request) => {
      const { reference, pluginID, route } = request.target;
      if (reference === undefined) {
        return read(request);
      }

      const { type } = reference.address;
      const key = JSON.stringify([pluginID, route.connection, type]);
      let ended = false;
      let current: Cancellable<Answer> | undefined;
      let used: Promise<ResolvedAuthority['target']> | undefined;
      const attempt = async (): Promise<Answer> => {
        used = targetOf(key, pluginID, route.connection, type);
        const { authority, provider } = await used;
        if (ended) {
          throw new Error('The read was ended before it began.');
        }

        if (provider !== undefined && provider !== reference.address.provider) {
          throw foreignProvider();
        }

        current = read({ ...request, target: { ...request.target, reference: withAuthority(reference, authority) } });
        return current;
      };

      const run = async (): Promise<Answer> => {
        try {
          return await attempt();
        } catch (error) {
          if (ended || !isReset(error)) {
            throw error;
          }

          // Only the authority this read used is forgotten: a read that asked for another in the meantime keeps it.
          if (used !== undefined && kept.get(key) === used) {
            kept.delete(key);
          }

          return attempt();
        }
      };

      return cancellable(run(), () => {
        ended = true;
        current?.cancel();
      });
    };
  }

  return {
    ...history,
    neighbourhood: through(history.neighbourhood),
    changes: through(history.changes),
    coverage: through(history.coverage),
    history: through(history.history),
    actionRuns: through(history.actionRuns),
  };
}
