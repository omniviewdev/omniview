import { useCallback } from 'react';
import {
  CancelledError,
  useQueryClient,
  type Query,
  type QueryClient,
  type QueryKey,
} from '@tanstack/react-query';
import { askWait, mayAnswerLater } from '../../viewdata/retry';
import {
  connectionReadinessStore,
  getConnectionReadinessGeneration,
  isConnectionReadinessCurrent,
} from '../../connection/connectionReadiness';
import { onConnectionReturned } from '../../connection/returned';

const watched = new WeakSet<QueryClient>();
/** The wait that runs before a query is asked again, and how many came before it. */
const asked = new WeakMap<Query, { asks: number; timer?: ReturnType<typeof setTimeout> }>();

/** The next failure of the query waits from the start again. */
function forget(query: Query | undefined) {
  if (!query) return;
  clearTimeout(asked.get(query)?.timer);
  asked.delete(query);
}

/**
 * Asks a failed query again where somebody reads it, and leaves its failure on the screen until the answer: React Query takes the error of a query without data away as it starts to fetch it, and a page would drop its
 * sentence and its Retry for as long as the call takes. A read that runs is left to run.
 */
function askAgain(client: QueryClient, query: Query) {
  const { error } = query.state;
  void client.invalidateQueries(
    { queryKey: query.queryKey, exact: true },
    { cancelRefetch: false },
  );
  if (query.state.status === 'pending') query.setState({ status: 'error', error });
}

/** A read of a connection that failed while its server did not answer is made again once it does: none of them asks a second time by itself. */
function readFailedAgain(client: QueryClient): void {
  if (watched.has(client)) return;
  watched.add(client);
  onConnectionReturned((pluginID, connectionID) => {
    const named = JSON.stringify(connectionID);
    for (const query of client
      .getQueryCache()
      .findAll({
        predicate: (query) =>
          query.state.status === 'error' &&
          query.queryKey[0] === pluginID &&
          JSON.stringify(query.queryKey).includes(named),
      })) {
      forget(query);
      askAgain(client, query);
    }
  });
}

/**
 * A read that was refused for a reason that can pass is asked again while somebody reads it, on the waits of a view that was refused: a server that comes back after a blip says nothing of it. Where it does say that it
 * answers again, the read is made at once (`readFailedAgain`).
 */
function readLater(
  client: QueryClient,
  queryKey: QueryKey,
  pluginID: string,
  connectionID: string,
  generation: number,
) {
  const query = client.getQueryCache().find({ queryKey, exact: true });
  if (!query) return;
  const wait = asked.get(query) ?? { asks: 0 };
  asked.set(query, wait);
  clearTimeout(wait.timer);
  wait.timer = setTimeout(() => {
    if (
      query.state.status !== 'error' ||
      !query.getObserversCount() ||
      !isConnectionReadinessCurrent(pluginID, connectionID, generation) ||
      connectionReadinessStore(pluginID, connectionID).getSnapshot().silent
    )
      return;
    wait.asks++;
    askAgain(client, query);
  }, askWait(wait.asks));
}

/** Cancel connection-scoped reads immediately and reject late results after invalidation. */
export function useConnectionQueryGuard(pluginID: string, connectionID: string) {
  const queryClient = useQueryClient();
  // `stands`: a refusal of this read that asking it again, as it is, cannot answer.
  return useCallback(
    async <T>(
      queryKey: QueryKey,
      signal: AbortSignal,
      operation: () => Promise<T>,
      routeConnectionID = connectionID,
      stands?: (error: unknown) => boolean,
    ): Promise<T> => {
      const connectionID = routeConnectionID;
      readFailedAgain(queryClient);
      const generation = getConnectionReadinessGeneration(pluginID, connectionID);
      const current = () =>
        generation !== undefined &&
        isConnectionReadinessCurrent(pluginID, connectionID, generation);
      if (signal.aborted || !current()) throw new CancelledError({ revert: true });

      let request: Promise<T> | undefined;
      let invalidated = false;
      let released = false;
      const cancelNative = () => {
        if (request && 'cancel' in request && typeof request.cancel === 'function') {
          void Promise.resolve(request.cancel()).catch((error: unknown) => {
            console.error('Failed to cancel resource query', error);
          });
        }
        releaseOnce();
      };
      const release = connectionReadinessStore(pluginID, connectionID).subscribe(() => {
        if (current()) return;
        invalidated = true;
        void queryClient.cancelQueries({ queryKey, exact: true }).catch((error: unknown) => {
          console.error('Failed to cancel invalidated resource query', error);
        });
      });
      const releaseOnce = () => {
        if (released) return;
        released = true;
        release();
      };
      signal.addEventListener('abort', cancelNative, { once: true });
      try {
        if (signal.aborted || invalidated || !current()) throw new CancelledError({ revert: true });
        request = operation();
        const result = await request;
        if (signal.aborted || invalidated || !current()) throw new CancelledError({ revert: true });
        forget(queryClient.getQueryCache().find({ queryKey, exact: true }));
        return result;
      } catch (error) {
        if (
          !(error instanceof CancelledError) &&
          current() &&
          mayAnswerLater(error) &&
          !stands?.(error)
        )
          readLater(queryClient, queryKey, pluginID, routeConnectionID, generation!);
        throw error;
      } finally {
        signal.removeEventListener('abort', cancelNative);
        releaseOnce();
      }
    },
    [pluginID, connectionID, queryClient],
  );
}
