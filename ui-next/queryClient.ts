import { QueryCache, QueryClient, type QueryKey } from '@tanstack/react-query';

/**
 * The one QueryClient of the new shell; a screen never builds its own.
 *
 * The old shell sets `refetchOnWindowFocus: false` for every query (`ui/App.tsx:110-114`), and the runtime's catalog hooks state their
 * own focus behaviour because of it. A bare `new QueryClient()` refetches each stale query on focus and retries three times any query
 * that sets no `retry` of its own (docs/ui-next/optimisations.md RTM-14, MNR-D8).
 *
 * Queries keep retry and garbage collection settings in their hooks (RTM-09). Mutations must never replay automatically.
 *
 * `onQueryError` hears each query that ends in failure (after its retries): the window counts it in telemetry
 * (`omniview.ui.query.failure`, ui-next/telemetry/queryFailure.ts). A listener that throws changes nothing for the query.
 */
export function createQueryClient(options: { readonly onQueryError?: (error: unknown, queryKey: QueryKey) => void } = {}): QueryClient {
  const { onQueryError } = options;
  return new QueryClient({
    queryCache: new QueryCache({
      onError: (error, query) => {
        try {
          onQueryError?.(error, query.queryKey);
        } catch {
          // Counting a failure never changes the query's own.
        }
      },
    }),
    defaultOptions: { queries: { refetchOnWindowFocus: false }, mutations: { retry: false } },
  });
}
