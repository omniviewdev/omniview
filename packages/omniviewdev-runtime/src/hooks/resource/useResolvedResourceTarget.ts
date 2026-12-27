import { skipToken, useQuery, useQueryClient, type QueryClient, type QueryFilters } from '@tanstack/react-query';
import { useEffect, useRef, useSyncExternalStore } from 'react';
import { admittedAuthority, subscribeAdmittedAuthority } from '../../resource/v2/admittedAuthority';
import { ResolveTarget } from '../../resource/v2/client';
import { VIEW_LINGER_MS } from '../../viewdata/limits';
import type { ResolvedResourceTarget, ResolveTargetRequest } from '../../resource/v2/host';
import { parseAppError } from '../../errors/parseAppError';
import { useResolvedPluginId } from '../useResolvedPluginId';
import { useConnectionReadiness } from '../connection/useConnectionReadiness';
import { catalogQueryKey, fenceCatalogRevision } from './useResourceCatalog';
import { useConnectionGeneration } from './useConnectionGeneration';
import { useConnectionQueryGuard } from './useConnectionQueryGuard';

export type TargetLease = {
  readonly pluginID: string;
  readonly connection: string;
  readonly generation: number;
  readonly type: string;
  readonly representation: string;
  readonly provider: string;
  readonly authority: string;
  readonly catalogRevision: string;
};

// Keep operation provenance with the acquired object, not its membership label.
const targetLeases = new WeakMap<ResolvedResourceTarget, TargetLease>();

export function resolvedResourceTargetLease(target: ResolvedResourceTarget): TargetLease | undefined {
  return targetLeases.get(target);
}

/** Whether the host refused an operation because what it carried (a target, a reference) is no longer current for its route. */
export function isResetRequired(error: unknown): boolean {
  return parseAppError(error).code === 'RESET_REQUIRED';
}

/** The queries that hold the target the host issued under `targetId`: one for each request and connection generation that resolved it. */
const holding = (pluginID: string, targetId: string): QueryFilters => ({
  queryKey: [pluginID, 'resource-v2', 'resolve-target'],
  predicate: (query) => (query.state.data as ResolvedResourceTarget | undefined)?.targetId === targetId,
});

/**
 * A read of the target `targetId` was refused as no longer current (`isResetRequired`): the target is marked out of date, and the next page that asks for it resolves it again. Nothing is asked of the host now and no page
 * is disturbed, so a host that refuses every target it admits is asked once for each page that comes, never in a loop.
 */
export function markResolvedResourceTargetStale(queryClient: QueryClient, pluginID: string, targetId: string): void {
  void queryClient.invalidateQueries({ ...holding(pluginID, targetId), refetchType: 'none' });
}

/** Whether a query holds the target the host issued under `targetId`: a target that some hook resolved, which is that hook's to resolve again. */
export function holdsResolvedResourceTarget(queryClient: QueryClient, pluginID: string, targetId: string): boolean {
  return queryClient.getQueryCache().findAll(holding(pluginID, targetId)).length > 0;
}

/**
 * Resolves the target `targetId` again now, for the person who asks to retry a read that was refused as no longer current: a retry that carries the same target is refused as often as it is made. The pages that hold it read under
 * the target that comes, which is a new one (the host issues a new ID for every resolution). Answers when it has come.
 */
export async function resolveResourceTargetAgain(queryClient: QueryClient, pluginID: string, targetId: string): Promise<void> {
  await queryClient.invalidateQueries(holding(pluginID, targetId));
}

/**
 * Authority, generation and representation admission belong to the host.
 *
 * A resolution is scoped to the connection's readiness generation, so a restarted,
 * reconfigured or replaced connection never serves the admission it gave before.
 * When a native source behind the same connection ID was replaced, the host rejects
 * the first resolution with RESET_REQUIRED and admits the next one. This hook asks
 * exactly once more, like the completion session. Any other error, and a second
 * RESET_REQUIRED, surfaces as the query's error.
 */
export function useResolvedResourceTarget({
  pluginID: explicitPluginID, enabled = true, ...request
}: ResolveTargetRequest & { pluginID?: string; enabled?: boolean }) {
  const pluginID = useResolvedPluginId(explicitPluginID);
  const queryClient = useQueryClient();
  const readinessEnabled = enabled && !!request.type;
  const readiness = useConnectionReadiness({ pluginID, connectionID: request.route.connection, enabled: readinessEnabled });
  const guardQuery = useConnectionQueryGuard(pluginID, request.route.connection);
  const generation = useConnectionGeneration(pluginID, request.route.connection, readinessEnabled);
  const queryEnabled = readinessEnabled && !!pluginID && !!request.route.connection && readiness.phase === 'connected' && generation !== undefined;
  const query = useQuery({
    queryKey: [pluginID, 'resource-v2', 'resolve-target', request, generation],
    queryFn: queryEnabled ? async ({ signal, queryKey }) => {
      const resolve = async () => {
        const target = await guardQuery(queryKey, signal, () => ResolveTarget(pluginID, request));
        targetLeases.set(target, {
          pluginID, connection: target.target.route.connection, generation,
          type: target.target.type, representation: target.target.representation,
          provider: target.target.provider, authority: target.target.authority,
          catalogRevision: target.catalogRevision,
        });
        fenceCatalogRevision(queryClient, pluginID, request.route, generation, target.catalogRevision);
        return target;
      };
      try {
        return await resolve();
      } catch (error) {
        if (!isResetRequired(error)) throw error;
        await queryClient.invalidateQueries({ queryKey: catalogQueryKey(pluginID, request.route, generation) });
        return resolve();
      }
    } : skipToken,
    enabled: queryEnabled,
    retry: false,
    // The host always issues a new target ID. Keep the new acquisition object and its lease.
    structuralSharing: false,
    // The key carries the connection generation, and the host checks every read of the target (a source view's open, an
    // enumeration) against the route's current catalog and authority: RESET_REQUIRED when it is no longer current. A read
    // that is refused so marks the target out of date (`markResolvedResourceTargetStale`), and its retry resolves it again
    // (`resolveResourceTargetAgain`). So within a generation an admission does not go stale with time: a page that comes back,
    // however long it was on screen, keeps its target ID and with it the source view that lingers for it. It is kept as long
    // as such a view lingers after its last observer leaves.
    staleTime: Infinity,
    gcTime: VIEW_LINGER_MS,
    placeholderData: undefined,
  });
  // A view of this route and type was admitted under another authority than the target names: it is resolved again. Once for each such authority, so that a host that goes on saying two is not asked in a loop.
  const held = queryEnabled ? query.data?.target : undefined;
  const admitted = useSyncExternalStore(subscribeAdmittedAuthority, () => (held === undefined ? undefined : admittedAuthority(pluginID, held.route.connection, held.provider, held.type)));
  const asked = useRef<string | undefined>(undefined);
  useEffect(() => {
    if (held === undefined || admitted === undefined || admitted === held.authority || asked.current === admitted) return;
    asked.current = admitted;
    void queryClient.invalidateQueries({ queryKey: [pluginID, 'resource-v2', 'resolve-target', request, generation], exact: true });
  });
  // An old admission is never a placeholder for a pending, failed or disabled resolution.
  return { ...query, data: queryEnabled && query.isSuccess && !query.isFetching ? query.data : undefined };
}
