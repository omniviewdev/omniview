/**
 * `useTableSignalDemand`: the signals of the rows of a table that are in view, watched as one request. Cells say which rows they are (`demand.ts` says when that is published); the request is `useSignalQuery`'s, so a new demand is a new watch
 * and a hidden document closes it.
 *
 * One rule keeps a value while a new watch has no answer: it belongs to a scope, a row's incarnation and a signal that every demand since its answer has held, under access that has not ended. Each demand keeps what it holds of them, and a
 * watch that loses its values (it ended, or failed) empties what is kept as it says so.
 */

import { useCallback, useEffect, useMemo, useState } from 'react';
import type { HostRecord } from '../resource/v2/host';
import type { ResourceReference } from '../resource/v2/reference';
import {
  answersAny, DemandRegistry, isAwaiting, NO_DEMAND, resolveTargets, sameTargets, sampleOf, tokenOf,
  type AnsweredRequest, type CellInputs,
} from './demand';
import { maxSignals, maxSubjects, type SignalSubjectRequest } from './request';
import { useHeardSignalQuery, type QuerySnapshot, type SignalRange, type SignalResult } from './useSignalQuery';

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

/** The values that are kept, and what each was answered under. */
interface Kept {
  readonly scope: string;
  readonly values: Values;
  /** The incarnation of the row of each token. */
  readonly identities: ReadonlyMap<string, string>;
}
const NOTHING: Kept = { scope: '', values: NO_VALUES, identities: new Map() };

/** What a demand holds of what is kept: `kept` itself where it holds all of it. */
function heldBy(kept: Kept, scope: string, requested: ReadonlyMap<string, string>, selected: ReadonlySet<string>): Kept {
  if (kept === NOTHING || kept.scope !== scope) {
    return NOTHING;
  }
  let whole = true;
  const values = new Map<string, ReadonlyMap<string, SignalResult>>();
  for (const [token, signals] of kept.values) {
    if (kept.identities.get(token) !== requested.get(token)) {
      whole = false;
      continue;
    }
    const held = [...signals].filter(([id]) => selected.has(id));
    whole &&= held.length === signals.size;
    values.set(token, held.length === signals.size ? signals : new Map(held));
  }
  return whole ? kept : { scope, values, identities: kept.identities };
}

/** The targets of a demand that are read through `connection`: `resolved` itself where all of them are. */
function ownedBy(resolved: ReturnType<typeof resolveTargets>, connection: string): ReturnType<typeof resolveTargets> {
  const targets = resolved.targets.filter((target) => target.route?.connection === connection);
  return targets.length === resolved.targets.length ? resolved : { targets, requested: new Map(targets.map(({ token }) => [token, resolved.requested.get(token) as string])) };
}

/** What of an answer a demand still holds, by the same rule: `answered` itself where it holds all of it. One that holds less is the answer of no request, and one of another scope covers nothing, then or later. */
function coveredBy(answered: AnsweredRequest | null, scope: string, requested: ReadonlyMap<string, string>, selected: ReadonlySet<string>): AnsweredRequest | null {
  if (answered === null || answered.scope !== scope) {
    return null;
  }
  const rows = [...answered.requested].filter(([token, identity]) => requested.get(token) === identity);
  const signals = [...answered.selected].filter((id) => selected.has(id));
  return rows.length === answered.requested.size && signals.length === answered.selected.size ? answered : { key: '', scope: answered.scope, requested: new Map(rows), selected: new Set(signals) };
}

/** What is said of each signal of a row past the rows that one watch reads. */
const PAST_THE_BOUND: SignalResult = Object.freeze({ status: 'missing', message: `A table reads at most ${String(maxSubjects)} rows at once.`, series: [], truncated: true });

export function useTableSignalDemand(options: UseTableSignalDemandOptions): TableSignalDemand {
  const { ownerPluginID, ownerConnectionID, resourceKey, recordsByBody, signalIDs, loading, window: range, intervalMs } = options;
  const owner = JSON.stringify([ownerPluginID, ownerConnectionID, resourceKey]);
  const [published, setPublished] = useState(NO_DEMAND);
  const [demand] = useState(() => new DemandRegistry(setPublished));
  useEffect(() => demand.attach(), [demand]);
  useEffect(() => { demand.retarget(recordsByBody, owner); }, [demand, recordsByBody, owner]);
  // A record read through another connection than the table's is no row of this table, whatever map still holds it: it is neither asked nor shown.
  const recordOf = useCallback((body: object) => {
    const record = recordsByBody.get(body);
    return record?.route.connection === ownerConnectionID ? record : undefined;
  }, [recordsByBody, ownerConnectionID]);
  const resolved = useMemo(() => ownedBy(resolveTargets(published, recordsByBody, owner), ownerConnectionID), [published, recordsByBody, owner, ownerConnectionID]);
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
  const [kept, setKept] = useState(NOTHING);
  const heard = useCallback((snapshot: QuerySnapshot) => {
    if (snapshot.data === undefined) {
      setKept(NOTHING);
    }
  }, []);
  const query = useHeardSignalQuery({ subjects, signals: [...selected], window: range, intervalMs: intervalMs ?? TABLE_INTERVAL_MS, enabled }, heard);
  const { resultOf, phase } = query;
  // The rows that were sent: the rest are past what one watch reads, and are answered by nobody.
  const sent = useMemo(() => (targets.length <= maxSubjects ? requested : new Map(subjects.map(({ token }) => [token, requested.get(token) as string]))), [targets, subjects, requested]);
  const past = useMemo((): Values => (targets.length <= maxSubjects
    ? NO_VALUES
    : new Map(targets.slice(maxSubjects).map(({ token }) => [token, new Map([...selected].map((id) => [id, PAST_THE_BOUND]))]))), [targets, selected]);

  const scope = JSON.stringify([owner, range?.range.durationMs ?? null, range?.range.stepMs ?? null]);
  const requestKey = useMemo(() => JSON.stringify([scope, selectedKey, [...sent].sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))]), [scope, selectedKey, sent]);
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
  // What this demand holds of what is kept, or all of its own answer. A failure upstream ends what is kept, as a watch's does.
  const holds = useMemo(() => {
    if (error !== undefined) {
      return NOTHING;
    }
    return fresh ? { scope, values: read, identities: sent } : heldBy(kept, scope, requested, selected);
  }, [error, fresh, scope, read, sent, kept, requested, selected]);
  if (holds.values !== kept.values || (holds === NOTHING && kept !== NOTHING)) {
    setKept(holds);
  }
  const metrics = useMemo((): Values => (past.size === 0 ? holds.values : new Map([...holds.values, ...past])), [holds.values, past]);

  const isFetching = enabled && phase === 'loading';
  const [answered, setAnswered] = useState<AnsweredRequest | null>(null);
  const holding = useMemo(() => coveredBy(answered, scope, requested, selected), [answered, scope, requested, selected]);
  if (fresh && answered?.key !== requestKey) setAnswered({ key: requestKey, scope, requested: sent, selected });
  else if (holding !== answered) setAnswered(holding);
  const inputs = useMemo<CellInputs<SignalResult>>(() => ({ recordsByBody, requested, metrics, selected, allowed, loading: !!loading, answered: holding, error }),
    [recordsByBody, requested, metrics, selected, allowed, loading, holding, error]);
  // Replace accessors only when an answer they expose can change.
  const tokenFor = useCallback((body: object) => {
    const record = recordOf(body);
    return record ? tokenOf(record, requested, metrics) : undefined;
  }, [recordOf, requested, metrics]);
  const isLoadingFor = useCallback((body: object, signalID: string) => {
    const record = recordOf(body);
    return !!record && isAwaiting(inputs, record, sampleOf(inputs, record, signalID) !== undefined, signalID);
  }, [inputs, recordOf]);
  const isLoading = !error && (!!loading || (allowed && targets.length > 0 && holds.values.size === 0 && !answersAny(holding, requested, selected)));
  const { refresh: again } = query;
  const refresh = useCallback(async () => { again(); }, [again]);
  return useMemo(() => ({ metrics, register: demand.register, tokenFor, error, isLoading, isLoadingFor, isFetching, refresh }),
    [metrics, demand, tokenFor, error, isLoading, isLoadingFor, isFetching, refresh]);
}
