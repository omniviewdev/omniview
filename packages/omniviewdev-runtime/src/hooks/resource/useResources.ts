import React from 'react';
import { CancelledError, hashKey, replaceEqualDeep, skipToken, useQuery, useQueryClient, type QueryClient, type QueryKey } from '@tanstack/react-query';
import { Enumerate } from '../../resource/v2/client';
import { openSourceView } from '../../resource/v2/sourceView';
import { SourceReadAdmissionDenied, sourceMembershipFailure, unknownSourceCount, type SourceMembershipFailure } from '../../viewdata/failure';
import { hiddenPausePassed } from '../../viewdata/limits';
import { acquireView, refreshView, registryFor, releaseView, useViewObserver, type ViewAttempt, type ViewEntry, type ViewRegistry, type ViewSpec } from '../../viewdata/registry';
import { recordsOf, type SourceViewClient, type SourceViewSnapshot } from '../../viewdata/store';
import type { HostEnumerateRequest, HostRecord, HostSourceStatus, HostSourceViewRequest, ResourceView } from '../../resource/v2/host';
import { resourceQueryKeys } from '../../resourceQueryKeys';
import { useResolvedPluginId } from '../useResolvedPluginId';
import { useConnectionReadiness } from '../connection/useConnectionReadiness';
import { useConnectionQueryGuard } from './useConnectionQueryGuard';
import { parseAppError } from '../../errors/parseAppError';
import { holdsResolvedResourceTarget, isResetRequired, markResolvedResourceTargetStale, resolveResourceTargetAgain } from './useResolvedResourceTarget';
import { useInResourcePrefetchScope } from './prefetchScope';
import { connectionReadinessStore, getConnectionReadinessGeneration, isConnectionReadinessCurrent } from '../../connection/connectionReadiness';

export interface UseResourcesOptions {
  pluginID?: string;
  request?: HostEnumerateRequest;
  enabled?: boolean;
  /** Acquire a complete collection through a source view. */
  collection?: boolean;
  /** Request updates for a collection when supported. Ignored for explicit pages. */
  live?: boolean;
}
export interface AcquiredResourcePage {
  /** Exact successful request, including its actual source cursor. */
  request: HostEnumerateRequest;
  page: ResourceView;
}

const inactiveGenerationStore = { getSnapshot: () => undefined, subscribe: () => () => {} };

/** What the shared registry holds a collection's view by: the view that `openSourceView` makes of the resolved target. */
const specOf = (pluginID: string, request: HostSourceViewRequest): ViewSpec => ({
  pluginID, connectionID: request.target.route.connection, open: (signal) => openSourceView(pluginID, request, signal),
});

const retainedPages = new WeakMap<SourceViewSnapshot, ResourceView>();

function pageFromSnapshot(snapshot: SourceViewSnapshot, retired = false): ResourceView {
  const retained = !retired && retainedPages.get(snapshot);
  if (retained) return retained;
  const status = snapshot.status;
  const count = retired ? unknownSourceCount : status?.count ?? unknownSourceCount;
  return {
    records: retired ? emptyRecords : recordsOf(snapshot.records),
    sourcePage: { count, coverage: { kind: 'unknown', paths: [] }, consistency: 'unknown' },
    view: snapshot.viewGeneration ? {
      viewGeneration: snapshot.viewGeneration,
      readableGeneration: retired ? undefined : snapshot.readableGeneration,
      continuity: retired ? 'notApplicable' : status?.continuity ?? 'notApplicable',
      coverage: retired ? undefined : status?.coverage,
      count,
    } : undefined,
  };
}

const emptyRecords: readonly HostRecord[] = [];

function retireCollection(queryClient: QueryClient, key: QueryKey, snapshot: SourceViewSnapshot, failure: SourceMembershipFailure, inQuery = false) {
  const query = queryClient.getQueryCache().find<ResourceView>({ queryKey: key, exact: true });
  if (!query) return;
  const state = query.state;
  const data = state.data === undefined ? undefined : sharePage(state.data, pageFromSnapshot(snapshot, true)) as ResourceView;
  if (inQuery) {
    // This fetch will publish the error. Retire the data before it returns.
    if (data !== state.data) query.setState({ data });
    return;
  }
  if (state.fetchStatus !== 'idle') {
    // Cancel without reverting to the prefetch page.
    void query.cancel({ silent: true });
  } else if (state.data === data && state.error === failure.error) return;
  query.setState({
    data, error: failure.error, status: 'error', fetchStatus: 'idle', isInvalidated: true,
    errorUpdatedAt: Date.now(), errorUpdateCount: state.errorUpdateCount + 1,
  });
}

/** The page an already open view holds, or undefined while it has no complete snapshot of a source that is up. */
function settledPage(registry: ViewRegistry, key: string): ResourceView | undefined {
  const snapshot = registry.views.get(key)?.attempt.view?.getSnapshot();
  // The same condition as the cache write in the observing effect.
  if (!snapshot?.complete || snapshot.status?.state === 'failed' || snapshot.status?.state === 'closed' || sourceMembershipFailure(snapshot)) return undefined;
  const page = pageFromSnapshot(snapshot);
  retainedPages.set(snapshot, page);
  return page;
}

/**
 * The source view keeps every unchanged record as the same object, so a collection page needs no deep
 * comparison. It keeps the previous records array when it holds the same objects in the same order, and
 * the previous `sourcePage` and `view` when equal. A positional deep comparison would instead pair each
 * record after a delete with whichever record now stands at its old index, and replace everything it
 * could not match with copies that no decoded row, selection or metric target recognizes.
 */
function sharePage(previous: unknown, next: unknown): unknown {
  const before = previous as ResourceView | undefined;
  const after = next as ResourceView;
  if (!before) return after;
  const isSameList = before.records === after.records
    || (before.records.length === after.records.length && before.records.every((record, index) => record === after.records[index]));
  const records = isSameList ? before.records : after.records;
  const sourcePage = replaceEqualDeep(before.sourcePage, after.sourcePage);
  const view = replaceEqualDeep(before.view, after.view);
  if (records === before.records && sourcePage === before.sourcePage && view === before.view) return before;
  if (records === after.records && sourcePage === after.sourcePage && view === after.view) return after;
  return { ...after, records, sourcePage, view };
}

function firstSnapshot(client: SourceViewClient, signal: AbortSignal, queryClient: QueryClient, queryKey: QueryKey): Promise<ResourceView> {
  let resolve!: (value: SourceViewSnapshot) => void;
  let reject!: (error: unknown) => void;
  const promise = new Promise<SourceViewSnapshot>((resolvePromise, rejectPromise) => {
    resolve = resolvePromise;
    reject = rejectPromise;
  });
  let unsubscribe = () => {};
  const finish = (error?: unknown, page?: SourceViewSnapshot) => {
    unsubscribe();
    signal.removeEventListener('abort', abort);
    if (error) reject(error); else resolve(page!);
  };
  const abort = () => finish(new CancelledError({ revert: true }));
  const check = () => {
    const snapshot = client.getSnapshot();
    const failure = sourceMembershipFailure(snapshot);
    if (failure) {
      retireCollection(queryClient, queryKey, snapshot, failure, true);
      finish(failure.error);
    } else if (snapshot.status?.state === 'failed' || snapshot.status?.state === 'closed') {
      finish(snapshot.status.error ?? new Error('Source view closed before its snapshot completed'));
    } else if (snapshot.complete) finish(undefined, snapshot);
  };
  unsubscribe = client.subscribe(check);
  signal.addEventListener('abort', abort, { once: true });
  if (signal.aborted) abort(); else check();
  return promise.then((first) => {
    if (!signal.aborted) {
      const snapshot = client.getSnapshot();
      const failure = sourceMembershipFailure(snapshot);
      if (failure) {
        retireCollection(queryClient, queryKey, snapshot, failure, true);
        throw failure.error;
      }
      if (snapshot.complete && snapshot.status?.state !== 'failed' && snapshot.status?.state !== 'closed') {
        return pageFromSnapshot(snapshot);
      }
    }
    return pageFromSnapshot(first);
  });
}

function requestState(hash: string, request: HostEnumerateRequest | undefined, updates: HostSourceViewRequest['updates'] | undefined) {
  const source = request && updates ? { targetId: request.targetId, target: request.request.target, updates } : undefined;
  return { hash, request, updates, source };
}

/**
 * Acquire an explicit source page, or opt into a complete collection acquisition.
 * Collection updates preserve unchanged record objects and reuse the records array when its
 * members and order are unchanged. Collection refetch refreshes an opened shared source view,
 * or retries its failed open. Either acquisition or refresh failure rejects the refetch promise, but one the host refuses as no longer
 * current (RESET_REQUIRED): the target it carried is no longer good, so the retry resolves it again (`resolveResourceTargetAgain`), answers as
 * the read stands, and the page reads under the target that comes. A read refused so, by a collection or a page of rows, also marks its target out
 * of date (`markResolvedResourceTargetStale`), so that a page that comes back to it resolves it again.
 * A collection's source view outlives its last observer by VIEW_LINGER_MS (PREFETCH_VIEW_LINGER_MS when only reads under a
 * `ResourcePrefetchScope` acquired it), within MAX_LINGERING_VIEWS and MAX_LINGERING_RECORDS, so a remount in that window
 * reuses it and renders the snapshot it already holds, and that snapshot's status, in its first commit.
 */
export const useResources = ({ pluginID: explicitPluginID, request, enabled = true, live = true, collection = false }: UseResourcesOptions) => {
  const pluginID = useResolvedPluginId(explicitPluginID);
  const queryClient = useQueryClient();
  const speculative = useInResourcePrefetchScope();
  const requestHash = hashKey([request]);
  const updates = collection ? (live ? 'ifSupported' : 'none') : undefined;
  const [heldRequest, setRequestState] = React.useState(() => requestState(requestHash, request, updates));
  let selection = heldRequest;
  if (heldRequest.hash !== requestHash || heldRequest.updates !== updates) {
    selection = requestState(requestHash, heldRequest.hash === requestHash ? heldRequest.request : request, updates);
    selection.source = replaceEqualDeep(heldRequest.source, selection.source);
    setRequestState(selection);
  }
  const { request: stableRequest, source: sourceRequest } = selection;
  const connectionID = stableRequest?.request.target.route.connection ?? '';
  const readinessEnabled = enabled && !!stableRequest;
  const readiness = useConnectionReadiness({ pluginID, connectionID, enabled: readinessEnabled });
  const generationStore = React.useMemo(() => readinessEnabled ? {
    subscribe: connectionReadinessStore(pluginID, connectionID).subscribe,
    getSnapshot: () => getConnectionReadinessGeneration(pluginID, connectionID),
  } : inactiveGenerationStore, [pluginID, connectionID, readinessEnabled]);
  const generation = React.useSyncExternalStore(generationStore.subscribe, generationStore.getSnapshot, generationStore.getSnapshot);
  const guardQuery = useConnectionQueryGuard(pluginID, connectionID);
  const queryEnabled = readinessEnabled && readiness.phase === 'connected';
  // A source view acquires a target, not a page. Its cache and owner use the same selection.
  const collectionKey = React.useMemo(() => collection
    ? [...resourceQueryKeys.all(pluginID), 'collection', sourceRequest, generation] : undefined,
    [collection, pluginID, sourceRequest, generation]);
  const viewKey = React.useMemo(() => collectionKey ? hashKey(collectionKey) : '', [collectionKey]);
  const pageRequest = collection ? undefined : stableRequest;
  const queryKey = React.useMemo(() => collectionKey ?? resourceQueryKeys.list(pluginID, pageRequest), [collectionKey, pluginID, pageRequest]);
  const targetIdentity = collection ? (sourceRequest && viewKey)
    : stableRequest && hashKey([pluginID, stableRequest.targetId, stableRequest.request.target]);
  const registry = collection && queryEnabled ? registryFor(queryClient) : undefined;
  // Rows a view kept open since its last observer left are there from the first render.
  const retainedPage = React.useCallback(() => registry && settledPage(registry, viewKey), [registry, viewKey]);
  const [activeView, setActiveView] = React.useState<ViewEntry>();
  const [sourceSnapshot, setSourceSnapshot] = React.useState<{ entry: ViewEntry; status?: HostSourceStatus; failure?: SourceMembershipFailure }>();
  const observer = useViewObserver();

  React.useEffect(() => {
    if (!registry || !sourceRequest || generation === undefined) return;
    const panel = observer.current;
    const entry = acquireView(registry, viewKey, specOf(pluginID, sourceRequest), generation, speculative, panel);
    let active = true;
    let unsubscribe = () => {};
    let hasPublishedView = false;
    const observe = (attempt: ViewAttempt) => {
      unsubscribe();
      const current = () => active && entry.attempt === attempt
        && isConnectionReadinessCurrent(pluginID, connectionID, generation);
      // A failed open still enables the query, exposing the acquisition error without retrying it.
      const publish = () => {
        if (!current() || hasPublishedView) return;
        hasPublishedView = true;
        setActiveView(entry);
      };
      void attempt.client.then((client) => {
        if (!current()) return;
        publish();
        let hasPublishedStatus = false;
        let publishedStatus: HostSourceStatus | undefined;
        let publishedFailure: SourceMembershipFailure | undefined;
        const update = () => {
          if (!current()) return;
          const snapshot = client.getSnapshot();
          const status = snapshot.status;
          const failure = sourceMembershipFailure(snapshot);
          const changedFailure = publishedFailure !== failure;
          publishedFailure = failure;
          const terminal = status?.state === 'failed' || status?.state === 'closed';
          if (failure) {
            if (changedFailure) retireCollection(queryClient, queryKey, snapshot, failure);
          } else if (snapshot.complete || terminal) {
            // Update the cached records and receipt before publishing the sampled source status.
            const state = queryClient.getQueryState<ResourceView>(queryKey);
            const cached = state?.data;
            if (terminal) {
              if (cached?.view?.readableGeneration !== undefined) {
                // Retire the receipt without replacing the last-known rows or marking the query successful.
                queryClient.getQueryCache().find<ResourceView>({ queryKey })?.setState({
                  data: { ...cached, view: { ...cached.view, readableGeneration: undefined } },
                });
              }
            } else if (state?.status !== 'pending' || !retainedPages.has(snapshot)) {
              // An errored or invalidated entry is written even when equal: recovery clears it.
              const held = state?.status === 'success' && !state.isInvalidated ? cached : undefined;
              const page = sharePage(held, pageFromSnapshot(snapshot)) as ResourceView;
              if (page !== held) queryClient.setQueryData(queryKey, page);
            }
          }
          // Avoid dispatching even an equal state: React may render once before bailing out.
          if (!hasPublishedStatus || publishedStatus !== status || changedFailure) {
            hasPublishedStatus = true;
            publishedStatus = snapshot.status;
            setSourceSnapshot({ entry, status, failure });
          }
        };
        unsubscribe = client.subscribe(update);
        update();
      }, publish);
    };
    entry.listeners.add(observe);
    observe(entry.attempt);
    return () => { active = false; entry.listeners.delete(observe); unsubscribe(); releaseView(registry, viewKey, panel, 'resources'); };
  }, [registry, sourceRequest, generation, viewKey, pluginID, connectionID, queryClient, queryKey, speculative, observer]);

  const heldEntry = registry?.views.get(viewKey);
  const currentEntry = heldEntry === activeView ? activeView : undefined;
  // A read the host refuses as no longer current (RESET_REQUIRED) was made with a target that is not: the target is marked out of date, so that the next page that asks for it resolves it again (`markResolvedResourceTargetStale`).
  const enumerate = React.useCallback((input: HostEnumerateRequest, signal: AbortSignal, key: QueryKey) =>
    // A page of a list carries its target and its cursor: one that is out of date stays so.
    guardQuery(key, signal, () => Enumerate(pluginID, input), undefined, (error) => isResetRequired(error) || parseAppError(error).code === 'CONTINUATION_EXPIRED').catch((error: unknown) => {
      if (isResetRequired(error)) markResolvedResourceTargetStale(queryClient, pluginID, input.targetId);
      throw error;
    }), [guardQuery, pluginID, queryClient]);
  const collectionQuery = React.useCallback((entry: ViewEntry, signal: AbortSignal, key: QueryKey, targetId: string) =>
    guardQuery(key, signal, async () => {
      const client = await entry.attempt.client.catch((error: unknown) => {
        if (!signal.aborted && error instanceof SourceReadAdmissionDenied) {
          const query = queryClient.getQueryCache().find({ queryKey: key, exact: true });
          if (query && query.state.data !== undefined) query.setState({ data: undefined });
        }
        if (isResetRequired(error)) markResolvedResourceTargetStale(queryClient, pluginID, targetId);
        throw error;
      });
      return firstSnapshot(client, signal, queryClient, key);
    }), [guardQuery, queryClient, pluginID]);
  const queryFn = queryEnabled && stableRequest && (!collection || currentEntry)
    ? ({ signal, queryKey: key }: { signal: AbortSignal; queryKey: QueryKey }) => collection
      ? collectionQuery(currentEntry!, signal, key, stableRequest.targetId) : enumerate(stableRequest, signal, key)
    : skipToken;
  // Use the retained view for the first commit, not as query initial data that a reset could restore.
  const resourcesQuery = useQuery({ queryKey, queryFn, enabled: queryEnabled && (!collection || !!currentEntry), retry: false, gcTime: 0,
    placeholderData: retainedPage, structuralSharing: collection ? sharePage : true });
  const refetchResources = resourcesQuery.refetch;
  const refresh = React.useCallback(async (...args: Parameters<typeof refetchResources>) => {
    if (registry && currentEntry && sourceRequest && generation !== undefined) {
      try {
        await refreshView(registry, viewKey, currentEntry, specOf(pluginID, sourceRequest), generation);
      } catch (error) {
        // The host refused the read as no longer current: it is refused as often as it carries this target, so the retry asks for another one, and the page reads under the target that comes. The retry answers as the read stands, refused.
        if (!isResetRequired(error) || !holdsResolvedResourceTarget(queryClient, pluginID, sourceRequest.targetId)) throw error;
        const standing = await refetchResources(...args);
        await resolveResourceTargetAgain(queryClient, pluginID, sourceRequest.targetId);
        return standing;
      }
    }
    return refetchResources(...args);
  }, [registry, currentEntry, sourceRequest, generation, viewKey, pluginID, queryClient, refetchResources]);
  const resources = collection ? { ...resourcesQuery, refetch: refresh } : resourcesQuery;
  const publishedSource = currentEntry && sourceSnapshot?.entry === currentEntry ? sourceSnapshot : undefined;
  // A page can draw retained rows before its effects run. A view past the host's pause no longer certifies those rows, even when this reader stayed mounted.
  const heldStatus = publishedSource?.status ?? (resourcesQuery.isPlaceholderData ? heldEntry?.attempt.view?.getSnapshot().status : undefined);
  const source: HostSourceStatus | undefined = (heldStatus?.state === 'following' || heldStatus?.state === 'finished') && hiddenPausePassed(heldEntry?.hiddenAt)
    ? { state: 'snapshotting', mode: heldStatus.mode, count: unknownSourceCount } : heldStatus;
  const [successful, setSuccessful] = React.useState<{ identity: string; requestHash: string; request: HostEnumerateRequest }>();
  let acquisition = successful;
  if (successful && successful.identity !== targetIdentity) {
    acquisition = undefined;
    setSuccessful(undefined);
  } else if (targetIdentity && stableRequest && resources.isSuccess && resources.data) {
    if (successful?.identity !== targetIdentity || successful.requestHash !== requestHash) {
      acquisition = { identity: targetIdentity, requestHash, request: stableRequest };
      setSuccessful(acquisition);
    }
  }
  const acquiredRequest = targetIdentity && acquisition?.identity === targetIdentity ? acquisition.request : undefined;
  const acquiredPageRequest = collection ? undefined : acquiredRequest;
  const acquiredQueryKey = React.useMemo(() => resourceQueryKeys.list(pluginID, acquiredPageRequest), [pluginID, acquiredPageRequest]);
  const acquiredResources = useQuery({
    queryKey: acquiredQueryKey,
    queryFn: queryEnabled && acquiredRequest && !collection ? ({ signal, queryKey: key }) => enumerate(acquiredRequest, signal, key) : skipToken,
    enabled: false, retry: false, gcTime: 0, placeholderData: undefined,
  });
  const acquiredData = collection ? resources.data : acquiredResources.data;
  const acquired = React.useMemo<AcquiredResourcePage | undefined>(() => acquiredRequest && acquiredData
    ? { request: acquiredRequest, page: acquiredData } : undefined, [acquiredRequest, acquiredData]);
  return {
    resources, acquired,
    isAcquiredRequestCurrent: !!acquired && acquisition?.requestHash === requestHash,
    refreshAcquiredPage: collection ? refresh : acquiredResources.refetch,
    view: acquired?.page.view,
    source,
    isLive: !publishedSource?.failure && source?.state === 'following',
    isSyncing: source?.state === 'opening' || source?.state === 'snapshotting' || source?.state === 'resetRequired',
    isSynced: !publishedSource?.failure && (source?.state === 'following' || source?.state === 'finished'),
    sourceError: !!publishedSource?.failure || source?.state === 'failed',
  };
};
