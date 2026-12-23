import { useCallback, useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import type { HostRecord } from '../../resource/v2/host';
import { useMetricObservation, type PreparedMetricResult, type UseMetricObservationOptions } from './useMetricObservation';
import {
  answersAny, DemandRegistry, isAwaiting, NO_DEMAND, resolveTargets, sameTargets, sampleOf, tokenOf,
  type AnsweredRequest, type CellInputs,
} from '../../signals/demand';

export interface UseTableMetricObservationOptions extends Pick<UseMetricObservationOptions,
  'ownerPluginID' | 'ownerConnectionID' | 'resourceKey' | 'bindingID' | 'source' | 'metricIDs' | 'intervalMs' | 'enabled'> {
  /**
   * `current` (the default) asks for each cell's latest value; `range` for its trend over a moving window of `durationMs` that the host ends at a
   * whole `stepMs` and resolves again at every collection.
   */
  shape?: 'current' | 'range';
  durationMs?: number;
  stepMs?: number;
  /**
   * Current admitted membership, indexed by presentation body. Replace this map when records or
   * membership change, never mutate it in place. Demand published before a replacement keeps
   * its records until the next publication, within the same plugin, connection and resource type.
   */
  recordsByBody: WeakMap<object, HostRecord>;
  /** Pending source/catalog discovery, separate from background sample refresh. */
  loading?: boolean;
  /** A source/catalog failure prevents collection and takes precedence over observation errors. */
  error?: unknown;
}


export interface TableMetricObservation {
  metrics: ReadonlyMap<string, ReadonlyMap<string, PreparedMetricResult>>;
  /** Register in a cell effect. Multiple cells for one body share one target. Cleanup is idempotent. */
  register: (body: object) => () => void;
  /**
   * Host-issued membership token, never an identity reconstructed from the body. A recreated
   * resource keeps its token, so it is withheld while the only samples held under it belong to
   * the previous incarnation. The function is replaced whenever an answer it gives can change.
   */
  tokenFor: (body: object) => string | undefined;
  /**
   * Initial collection: upstream discovery is pending, or demand is published and nothing has
   * been answered yet: no cell holds a sample and no completed request answered one. Cells should
   * ask `isLoadingFor` instead; this ignores a pending cell that sits beside displayed samples
   * or answered cells.
   */
  isLoading: boolean;
  /**
   * Whether one cell still awaits its first answer. True for an admitted, selected cell that has
   * no sample while demand is awaiting publication, collection is paused by a hidden document or
   * no request that included the cell has answered yet. False once the cell holds any sample
   * (unavailable and failed samples are answers), once a request that included it has answered
   * without one, after an error, and when the cell can never be collected: disabled collection,
   * an unselected metric or a body the table did not admit. Upstream `loading` keeps every such
   * cell pending. An answer outlives its request while the table asks for other targets or
   * metrics, so a settled cell does not load again because its neighbours changed. It does not
   * outlive a change of plugin, connection, resource type, binding or source, or the recreation
   * of its resource, and a target or metric that no completed request included still loads. The
   * function is replaced whenever any cell's answer can change, so memoized cells that depend on
   * it re-render.
   */
  isLoadingFor: (body: object, metricID: string) => boolean;
  isFetching: boolean;
  error: unknown;
  refresh: () => Promise<void>;
}

const visibilityListeners = new Set<() => void>();
const readVisibility = () => typeof document === 'undefined' || document.visibilityState !== 'hidden';
const serverVisibility = () => true;
const notifyVisibility = () => visibilityListeners.forEach(listener => listener());
function subscribeVisibility(listener: () => void) {
  if (!visibilityListeners.size && typeof document !== 'undefined') {
    document.addEventListener('visibilitychange', notifyVisibility);
  }
  visibilityListeners.add(listener);
  return () => {
    visibilityListeners.delete(listener);
    if (!visibilityListeners.size && typeof document !== 'undefined') {
      document.removeEventListener('visibilitychange', notifyVisibility);
    }
  };
}

/**
 * Headless metric observation for any resource table: each cell's latest value, or its trend
 * over a moving window (`shape: 'range'`). Cells register presentation
 * bodies; only admitted HostRecords supply references and routes. Demand publishes after
 * 120 ms without change, and at the latest 250 ms after its first unpublished change, so
 * continuous scrolling still publishes. Published demand outlives a replaced `recordsByBody`
 * and the bodies it replaced until the next publication, so rows keep their samples while the
 * table swaps its map. It never outlives its owner (plugin, connection, resource type), and a
 * recreated resource never shows the previous incarnation's samples. Collection pauses in
 * hidden documents. A cell that a completed request answered, even without a sample, stays
 * answered through background refresh and while the table asks for other targets or metrics, so
 * it does not load again because its neighbours changed. A newly admitted target or metric still
 * loads, and a change of plugin, connection, resource type, binding or source, or a recreated
 * resource, loads it again. Only the request that completed last is remembered, so a target that
 * left the table is forgotten. The timers batch view demand only: the host still owns polling and
 * result reuse.
 *
 * Cells register their body in an effect and read their sample and loading state from this
 * observation. Answers are delivered in the same React update as the owning table; a second
 * external-store publication from a layout effect would force another synchronous commit.
 * A target set equal to the published one keeps its identity, and repeated samples reuse
 * prepared results.
 */
export function useTableMetricObservation(options: UseTableMetricObservationOptions): TableMetricObservation {
  const { ownerPluginID, ownerConnectionID, resourceKey, bindingID, source, recordsByBody, metricIDs, loading, shape = 'current', durationMs, stepMs } = options;
  const visible = useSyncExternalStore(subscribeVisibility, readVisibility, serverVisibility);
  const owner = JSON.stringify([ownerPluginID, ownerConnectionID, resourceKey]);
  const [published, setPublished] = useState(NO_DEMAND);
  const [demand] = useState(() => new DemandRegistry(setPublished));
  useEffect(() => demand.attach(), [demand]);
  useEffect(() => { demand.retarget(recordsByBody, owner); }, [demand, recordsByBody, owner]);
  const resolved = useMemo(() => resolveTargets(published, recordsByBody, owner), [published, recordsByBody, owner]);
  // A replaced map that admits the same targets keeps the targets it had: nothing downstream is recomputed.
  const [admitted, setAdmitted] = useState(resolved);
  let current = admitted;
  if (!sameTargets(admitted, resolved)) {
    current = resolved;
    setAdmitted(resolved);
  }
  const { targets: admittedTargets, requested } = current;
  const allowed = options.enabled !== false && !!ownerConnectionID && metricIDs.length > 0;
  const enabled = allowed && visible && !options.error && admittedTargets.length > 0;
  const observation = useMetricObservation({ ownerPluginID, ownerConnectionID, resourceKey, bindingID, source,
    targets: admittedTargets, metricIDs, shape, durationMs, stepMs, intervalMs: options.intervalMs ?? 30_000, enabled });
  const metrics = useMemo(() => {
    const map = new Map<string, Map<string, PreparedMetricResult>>();
    for (const result of observation.results) {
      let values = map.get(result.resourceToken);
      if (!values) { values = new Map(); map.set(result.resourceToken, values); }
      values.set(result.metricID, result);
    }
    return map;
  }, [observation.results]);
  // Callers may pass a fresh array every render: equal selections share one identity.
  const selectedKey = JSON.stringify([...new Set(metricIDs)].sort());
  const selected = useMemo(() => new Set<string>(JSON.parse(selectedKey) as string[]), [selectedKey]);
  const error = options.error ?? observation.error;
  const isFetching = observation.isFetching;
  // Plugin, connection, resource type, binding, source and what is asked of each cell (its latest value, or its trend over which window). Nothing answered carries across a change of any.
  const scope = useMemo(() => JSON.stringify([owner, bindingID ?? null, source ?? null, shape, durationMs ?? null, stepMs ?? null]), [owner, bindingID, source, shape, durationMs, stepMs]);
  const requestKey = useMemo(() => JSON.stringify([scope, selectedKey,
    [...requested].sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))]), [scope, selectedKey, requested]);
  // A request is answered once, when its first answer arrives with collection idle, and that answer is
  // kept as the cells it covered until the next request completes. Background refresh and visibility
  // pauses answer nothing new. Other targets or metrics leave the covered cells answered; they do not
  // cover a target or metric the request never included, a recreated resource, or another scope.
  const [answered, setAnswered] = useState<AnsweredRequest | null>(null);
  if (enabled && !isFetching && answered?.key !== requestKey) setAnswered({ key: requestKey, scope, requested, selected });
  const covering = answered?.scope === scope ? answered : null;
  const inputs = useMemo<CellInputs<PreparedMetricResult>>(() => ({ recordsByBody, requested, metrics, selected, allowed, loading: !!loading, answered: covering, error }),
    [recordsByBody, requested, metrics, selected, allowed, loading, covering, error]);
  // Replace accessors only when an answer they expose can change.
  const tokenFor = useCallback((body: object) => {
    const record = recordsByBody.get(body);
    return record ? tokenOf(record, requested, metrics) : undefined;
  }, [recordsByBody, requested, metrics]);
  const isLoadingFor = useCallback((body: object, metricID: string) => {
    const record = inputs.recordsByBody.get(body);
    return !!record && isAwaiting(inputs, record, sampleOf(inputs, record, metricID) !== undefined, metricID);
  }, [inputs]);
  const isLoading = !error && (!!loading || (allowed && admittedTargets.length > 0 && metrics.size === 0 && !answersAny(covering, requested, selected)));
  return useMemo(() => ({ metrics, register: demand.register, tokenFor, error, isLoading, isLoadingFor, isFetching,
    refresh: observation.refresh }),
  [metrics, demand, tokenFor, error, isLoading, isLoadingFor, isFetching, observation.refresh]);
}
