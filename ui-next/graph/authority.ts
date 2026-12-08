import type { GraphHistoryTarget, ResolveTargetRequest } from '@omniviewdev/runtime/models';
import { ErrorTypes, parseAppError } from '@omniviewdev/runtime/ui/v1';
import { cancellable, type Cancellable } from './core/lane';
import type { HistoryPort } from './core/types';

// A resource is named by an address, and the address carries the authority that was current when the link or the tab was made. The host issues a new authority each time it starts and each time a connection is made again, and refuses a
// read whose address carries another (409 `RESET_REQUIRED`, "Reference authority is not current for this route"): a saved tab, or a link, would be refused after every restart, and asking again with the same address cannot help. So the page
// asks the connection's plugin for the authority that is current for the kind of the resource (`ResolveTarget`, as the window's other pages do: `useResolvedResourceTarget`) and reads with that. When the host answers `RESET_REQUIRED`
// to the resolution, or to the read, the page resolves once more and reads once more; any other answer, and a second `RESET_REQUIRED`, are the read's own.

/** What the page needs of a resolved target: the authority the host issued for it. The runtime's `ResolvedResourceTarget` is one. */
export type ResolvedAuthority = { readonly target: { readonly authority: string } };

/** What the page asks of the connection's plugin to know the authority that is current: the runtime's `ResourceClient.ResolveTarget`. */
export type AuthorityClient = {
  readonly resolve: (plugin: string, request: ResolveTargetRequest) => Cancellable<ResolvedAuthority>;
};

/** Whether the host refused because what the request carries is no longer current: by the class of the refusal (`RESET_REQUIRED`) or by the type of the host's own answer. */
const isReset = (error: unknown): boolean => {
  const { code, type } = parseAppError(error);
  return code === 'RESET_REQUIRED' || type === ErrorTypes.RESOURCE_RESET_REQUIRED;
};

/**
 * The reads of `history` that name a resource, made with the authority that is current for its connection and kind. The authority of a kind is resolved once and kept, for every read of the page that names that kind; it is forgotten when
 * its resolution fails, and when the host says it is no longer current. A read that names no resource (the whole history, the coverage of a connection) is passed on as it is.
 */
export function withCurrentAuthority(history: HistoryPort, client: AuthorityClient): HistoryPort {
  const kept = new Map<string, Promise<string>>();

  // The promise that is returned is the one that is kept: which authority a read used is told by its identity, and an async function would return another.
  // eslint-disable-next-line @typescript-eslint/promise-function-async
  const authorityOf = (key: string, plugin: string, connection: string, type: string): Promise<string> => {
    const held = kept.get(key);
    if (held !== undefined) {
      return held;
    }

    const asking = (async (): Promise<string> => (await client.resolve(plugin, { route: { connection }, type })).target.authority)();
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
      let used: Promise<string> | undefined;
      const attempt = async (): Promise<Answer> => {
        used = authorityOf(key, pluginID, route.connection, type);
        const authority = await used;
        if (ended) {
          throw new Error('The read was ended before it began.');
        }

        current = read({ ...request, target: { ...request.target, reference: { ...reference, address: { ...reference.address, authority } } } });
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
    info: history.info,
    neighbourhood: through(history.neighbourhood),
    changes: through(history.changes),
    coverage: through(history.coverage),
    history: through(history.history),
    find: history.find,
  };
}
