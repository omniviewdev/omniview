/**
 * `useTableSignalDemand`: the signals of the rows of a table that are in view, watched as one request. Cells say which rows they are (`demand.ts` says when that is published); the request is `useSignalQuery`'s, so a new demand is a new watch
 * and a hidden document closes it. What the old watch answered stays on the rows that are still asked for until the new one answers.
 */

import { useCallback, useEffect, useMemo, useState } from 'react';
import type { HostRecord } from '../resource/v2/host';
import type { ResourceReference } from '../resource/v2/reference';
import {
  answersAny, DemandRegistry, isAwaiting, NO_DEMAND, resolveTargets, sameTargets, sampleOf, tokenOf,
  type AnsweredRequest, type CellInputs,
} from './demand';
import { maxSignals, maxSubjects, type SignalSubjectRequest } from './request';
import { useSignalQuery, type SignalRange, type SignalResult } from './useSignalQuery';

/** How often a table's signals are read again where the caller says nothing: a drawer says 15 seconds. */
const TABLE_INTERVAL_MS = 30_000;

export interface UseTableSignalDemandOptions {
  readonly ownerPluginID: string;
  readonly ownerConnectionID: string;
  /** The table's resource type, by the plugin's key for it: nothing shown carries from one to another. */
  readonly resourceKey: string;
  /** The signals of the columns that are shown, at most 32. None asks for nothing. */
  readonly signalIDs: readonly string[];
  /**
   * Current admitted membership, indexed by presentation body. Replace this map when records or membership change, never mutate it in place. Demand published before a replacement keeps its records until the next publication, within the same plugin,
   * connection and resource type.
   */
  readonly recordsByBody: WeakMap<object, HostRecord>;
  /** The latest value of each cell when it is left out, and its series over a range that moves where it is given. */
  readonly window?: { readonly range: SignalRange } | undefined;
  readonly intervalMs?: number | undefined;
  readonly enabled?: boolean | undefined;
  /** Pending source or catalog discovery, apart from the reading of values. */
  readonly loading?: boolean | undefined;
  /** A source or catalog failure prevents the read and comes before its errors. */
  readonly error?: unknown;
}

export interface TableSignalDemand {
  /** What is known of each signal of each row that is asked for, by the row's token and then the signal's id. */
  readonly metrics: ReadonlyMap<string, ReadonlyMap<string, SignalResult>>;
  /** Register in a cell effect. Cells of one body share one subject. Cleanup is idempotent. */
  readonly register: (body: object) => () => void;
  /** The token the values of a body are held under: a recreated resource keeps its token, and is given none while what is held under it is its previous incarnation's. */
  readonly tokenFor: (body: object) => string | undefined;
  /** Nothing has been answered yet. Cells ask `isLoadingFor`. */
  readonly isLoading: boolean;
  /** Whether one cell still awaits its first answer. */
  readonly isLoadingFor: (body: object, signalID: string) => boolean;
  readonly isFetching: boolean;
  readonly error: unknown;
  readonly refresh: () => Promise<void>;
}

type Values = ReadonlyMap<string, ReadonlyMap<string, SignalResult>>;
const NO_VALUES: Values = new Map();

/** What was answered last, and what it was asked as. */
interface Held {
  readonly key: string;
  readonly scope: string;
  readonly values: Values;
  readonly identities: ReadonlyMap<string, string>;
}

const sameValues = (a: Values, b: Values): boolean => a.size === b.size && [...a].every(([token, signals]) => {
  const other = b.get(token);
  return other !== undefined && other.size === signals.size && [...signals].every(([id, result]) => other.get(id) === result);
});

export function useTableSignalDemand(options: UseTableSignalDemandOptions): TableSignalDemand {
  const { ownerPluginID, ownerConnectionID, resourceKey, recordsByBody, signalIDs, loading, window: range, intervalMs } = options;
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
  const { targets, requested } = current;
  // Callers may pass a fresh array every render: equal selections share one identity.
  const selectedKey = JSON.stringify([...new Set(signalIDs)].sort().slice(0, maxSignals));
  const selected = useMemo(() => new Set<string>(JSON.parse(selectedKey) as string[]), [selectedKey]);
  const subjects = useMemo(() => targets.slice(0, maxSubjects).map((target): SignalSubjectRequest & { readonly token: string } => ({
    // A target's reference is the admitted record's own (`targetOf`), which the metric bindings name by another type.
    token: target.token, pluginId: ownerPluginID, route: target.route ?? { connection: ownerConnectionID }, reference: target.reference as ResourceReference,
  })), [targets, ownerPluginID, ownerConnectionID]);
  const allowed = options.enabled !== false && !!ownerConnectionID && selected.size > 0;
  const enabled = allowed && !options.error && subjects.length > 0;
  const query = useSignalQuery({ subjects, signals: [...selected], window: range, intervalMs: intervalMs ?? TABLE_INTERVAL_MS, enabled });
  const { resultOf, phase } = query;

  const scope = JSON.stringify([owner, range?.range.durationMs ?? null, range?.range.stepMs ?? null]);
  const requestKey = JSON.stringify([scope, selectedKey, [...requested].sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))]);
  const fresh = enabled && phase === 'ready';
  const read = useMemo((): Values => {
    if (!fresh) {
      return NO_VALUES;
    }
    const values = new Map<string, Map<string, SignalResult>>();
    for (const subject of subjects) {
      for (const id of selected) {
        const result = resultOf(subject, id);
        if (result !== undefined) {
          let held = values.get(subject.token);
          if (!held) { held = new Map(); values.set(subject.token, held); }
          held.set(id, result);
        }
      }
    }
    return values;
  }, [fresh, subjects, selected, resultOf]);

  const error = options.error ?? (phase === 'error' ? query.error : undefined);
  const [held, setHeld] = useState<Held | null>(null);
  if (fresh) {
    if (held?.key !== requestKey || !sameValues(held.values, read)) {
      setHeld({ key: requestKey, scope, values: read, identities: requested });
    }
  } else if (held !== null && (error !== undefined || query.error !== undefined || held.key === requestKey)) {
    // A watch that ended, or that lost its answer, takes its values with it: nothing of them comes back with a later demand.
    setHeld(null);
  }
  // While a new demand has no answer, the rows that are still asked for keep what the last one answered.
  const kept = useMemo((): Values => {
    if (fresh || held === null || held.scope !== scope || held.key === requestKey || error !== undefined || query.error !== undefined) {
      return NO_VALUES;
    }
    return new Map([...held.values].filter(([token]) => held.identities.get(token) === requested.get(token) && requested.has(token))
      .map(([token, signals]) => [token, new Map([...signals].filter(([id]) => selected.has(id)))]));
  }, [fresh, held, scope, requestKey, error, query.error, requested, selected]);
  const metrics = fresh ? read : kept;

  const isFetching = enabled && phase === 'loading';
  const [answered, setAnswered] = useState<AnsweredRequest | null>(null);
  if (fresh && answered?.key !== requestKey) setAnswered({ key: requestKey, scope, requested, selected });
  const covering = answered?.scope === scope ? answered : null;
  const inputs = useMemo<CellInputs<SignalResult>>(() => ({ recordsByBody, requested, metrics, selected, allowed, loading: !!loading, answered: covering, error }),
    [recordsByBody, requested, metrics, selected, allowed, loading, covering, error]);
  // Replace accessors only when an answer they expose can change.
  const tokenFor = useCallback((body: object) => {
    const record = recordsByBody.get(body);
    return record ? tokenOf(record, requested, metrics) : undefined;
  }, [recordsByBody, requested, metrics]);
  const isLoadingFor = useCallback((body: object, signalID: string) => {
    const record = inputs.recordsByBody.get(body);
    return !!record && isAwaiting(inputs, record, sampleOf(inputs, record, signalID) !== undefined, signalID);
  }, [inputs]);
  const isLoading = !error && (!!loading || (allowed && targets.length > 0 && metrics.size === 0 && !answersAny(covering, requested, selected)));
  const { refresh: again } = query;
  const refresh = useCallback(async () => { again(); }, [again]);
  return useMemo(() => ({ metrics, register: demand.register, tokenFor, error, isLoading, isLoadingFor, isFetching, refresh }),
    [metrics, demand, tokenFor, error, isLoading, isLoadingFor, isFetching, refresh]);
}
