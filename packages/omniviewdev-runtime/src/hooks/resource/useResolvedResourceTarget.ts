import { skipToken, useQuery, useQueryClient } from '@tanstack/react-query';
import { ResolveTarget } from '../../resource/v2/client';
import { VIEW_LINGER_MS } from '../../resource/v2/sourceViewLimits';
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
        if (parseAppError(error).code !== 'RESET_REQUIRED') throw error;
        await queryClient.invalidateQueries({ queryKey: catalogQueryKey(pluginID, request.route, generation) });
        return resolve();
      }
    } : skipToken,
    enabled: queryEnabled,
    retry: false,
    // The host always issues a new target ID. Keep the new acquisition object and its lease.
    structuralSharing: false,
    // The key carries the connection generation, and the host checks every read of the target (a source view's open, an
    // enumeration) against the route's current catalog and authority: RESET_REQUIRED when it is no longer current, which a
    // page answers with `refetch`. So within a generation an admission does not go stale with time: a page that comes back,
    // however long it was on screen, keeps its target ID and with it the source view that lingers for it. It is kept as long
    // as such a view lingers after its last observer leaves.
    staleTime: Infinity,
    gcTime: VIEW_LINGER_MS,
    placeholderData: undefined,
  });
  // An old admission is never a placeholder for a pending, failed or disabled resolution.
  return { ...query, data: queryEnabled && query.isSuccess && !query.isFetching ? query.data : undefined };
}
