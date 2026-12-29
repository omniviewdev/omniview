/**
 * `useTableSignalDemand`: the signals of the rows of a table that are in view, watched as one request. Cells say which rows they are (`demand.ts` says when that is published); the request is `useSignalQuery`'s, so a new demand is a new watch
 * and a hidden document closes it.
 *
 * A watch is not replaced before its first answer: a source that is slower than a person scrolls would never answer one. It is replaced at once where it can no longer be of use: nothing is in view, it asks for a resource that was made again, or
 * the table's connection, signals, window or interval changed. A source whose first answer took long is read less often: at least five times that long.
 *
 * One rule keeps a value while no watch has answered for it: it belongs to a scope (plugin, connection, resource type, window), a row's incarnation and a signal that every demand since its answer has asked, under access that has not ended, and
 * it is shown for two intervals from its last answer and no longer. So a row that leaves the demand shows its values at once when it soon comes back; at most `MAX_KEPT_ROWS` rows are kept. A watch that loses its values (it ended, or failed)
 * empties what is kept as it says so, and an answer that refuses a signal forgets it for the rows that are away.
 */

import { useCallback, useEffect, useMemo, useState } from 'react';
import type { HostRecord } from '../resource/v2/host';
import type { ResourceReference } from '../resource/v2/reference';
import {
  answersAny,
  DemandRegistry,
  identityOf,
  isAwaiting,
  NO_DEMAND,
  resolveTargets,
  sameTargets,
  sampleOf,
  tokenOf,
  type AnsweredRequest,
  type CellInputs,
} from './demand';
import { maxSignals, maxSubjects, type SignalSubjectRequest } from './request';
import type { LastSignal } from './lastSeen';
import { paced, useLiveSignals } from './live';
import {
  lastSignal,
  useHeardSignalQuery,
  type QuerySnapshot,
  type SignalRange,
  type SignalResult,
} from './useSignalQuery';

/** How often a table's signals are read again where the caller says nothing: a drawer says 15 seconds. */
const TABLE_INTERVAL_MS = 30_000;
/** How many times as long as its first answer took a slow source is left between reads, and the longest that this makes it. */
const BACK_OFF = 5;
const LONGEST_BACK_OFF_MS = 120_000;
/** The most rows whose values are kept: the ones in view and those that left last. */
const MAX_KEPT_ROWS = 512;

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
  /** What is known of each signal of each row that is asked for, or was answered at most two intervals ago, by the row's token and then the signal's id. */
  readonly metrics: ReadonlyMap<string, ReadonlyMap<string, SignalResult>>;
  /** Register in a cell effect. Cells of one body share one subject. Cleanup is idempotent. */
  readonly register: (body: object) => () => void;
  /** The token the values of a body are held under: a recreated resource keeps its token, and is given none while what is held under it is its previous incarnation's. */
  readonly tokenFor: (body: object) => string | undefined;
  /** The person switched live values off: nothing is watched and no cell waits. `lastOf` has what was read before, or since at a person's asking. */
  readonly off: boolean;
  /** Nothing has been answered yet. Cells ask `isLoadingFor`. */
  readonly isLoading: boolean;
  /** Whether one cell still awaits its first answer. */
  readonly isLoadingFor: (body: object, signalID: string) => boolean;
  readonly isFetching: boolean;
  readonly error: unknown;
  readonly refresh: () => Promise<void>;
  /** What this window last read of a row's value, from this table or any other read: for while `metrics` holds none. One that is `old` is to be shown as old. */
  readonly lastOf: (body: object, signalID: string) => LastSignal | undefined;
}

type Values = ReadonlyMap<string, ReadonlyMap<string, SignalResult>>;
const NO_VALUES: Values = new Map();

/** The values that are kept, and what each was answered under. */
interface Kept {
  readonly scope: string;
  readonly values: Values;
  /** The incarnation of the row of each token. */
  readonly identities: ReadonlyMap<string, string>;
  /** When each row was last answered. */
  readonly answeredAt: ReadonlyMap<string, number>;
}
const NOTHING: Kept = {
  scope: '',
  values: NO_VALUES,
  identities: new Map(),
  answeredAt: new Map(),
};

/** A fresh answer: the rows that were sent, what it says of them, and when. */
interface Answered {
  readonly values: Values;
  readonly sent: ReadonlyMap<string, string>;
  readonly at: number;
}

/**
 * What is kept after a demand, and after its answer where it has one: `kept` itself where nothing differs. The answer is all that is known of a row it was asked about. Of the others a row keeps what it had, unless it was recreated or its last
 * answer is older than `maxAgeMs`, and never a signal that is no longer asked or that the answer refuses.
 */
function carry(
  kept: Kept,
  scope: string,
  requested: ReadonlyMap<string, string>,
  selected: ReadonlySet<string>,
  maxAgeMs: number,
  answered: Answered | undefined,
): Kept {
  const before = kept.scope === scope ? kept : NOTHING;
  const now = Date.now();
  const refused = new Set<string>();
  for (const signals of answered?.values.values() ?? []) {
    for (const [id, { status }] of signals) {
      if (status === 'denied') {
        refused.add(id);
      }
    }
  }
  const values = new Map<string, ReadonlyMap<string, SignalResult>>();
  const identities = new Map<string, string>();
  const answeredAt = new Map<string, number>();
  let sameValues = before === kept;
  let sameTimes = true;
  const add = (
    token: string,
    identity: string,
    signals: ReadonlyMap<string, SignalResult>,
    at: number,
  ): void => {
    values.set(token, signals);
    identities.set(token, identity);
    answeredAt.set(token, at);
    sameValues &&=
      before.values.get(token) === signals && before.identities.get(token) === identity;
    sameTimes &&= before.answeredAt.get(token) === at;
  };
  for (const [token, signals] of before.values) {
    const identity = before.identities.get(token) as string;
    const at = before.answeredAt.get(token) as number;
    const asked = requested.get(token);
    if (
      answered?.sent.has(token) ||
      (asked === undefined ? now - at > maxAgeMs : asked !== identity)
    ) {
      continue;
    }
    const held = [...signals].filter(
      ([id]) => selected.has(id) && (asked !== undefined || !refused.has(id)),
    );
    add(token, identity, held.length === signals.size ? signals : new Map(held), at);
  }
  for (const [token, signals] of answered?.values ?? NO_VALUES) {
    add(token, answered?.sent.get(token) as string, signals, answered?.at as number);
  }
  // The rows that left go first, the longest gone before the others.
  for (const token of values.keys()) {
    if (values.size <= MAX_KEPT_ROWS) {
      break;
    }
    if (!requested.has(token)) {
      values.delete(token);
      identities.delete(token);
      answeredAt.delete(token);
      sameValues = false;
    }
  }
  sameValues &&= values.size === before.values.size;
  if (sameValues && sameTimes) {
    return kept;
  }
  // A later answer that says what the one before said changes no value, so nothing that reads them renders for it.
  return { scope, values: sameValues ? before.values : values, identities, answeredAt };
}

/** The targets of a demand that are read through `connection`: `resolved` itself where all of them are. */
function ownedBy(
  resolved: ReturnType<typeof resolveTargets>,
  connection: string,
): ReturnType<typeof resolveTargets> {
  const targets = resolved.targets.filter((target) => target.route?.connection === connection);
  return targets.length === resolved.targets.length
    ? resolved
    : {
        targets,
        requested: new Map(
          targets.map(({ token }) => [token, resolved.requested.get(token) as string]),
        ),
      };
}

/** What of an answer a demand still holds, by the same rule: `answered` itself where it holds all of it. One that holds less is the answer of no request, and one of another scope covers nothing, then or later. */
function coveredBy(
  answered: AnsweredRequest | null,
  scope: string,
  requested: ReadonlyMap<string, string>,
  selected: ReadonlySet<string>,
): AnsweredRequest | null {
  if (answered === null || answered.scope !== scope) {
    return null;
  }
  const rows = [...answered.requested].filter(
    ([token, identity]) => requested.get(token) === identity,
  );
  const signals = [...answered.selected].filter((id) => selected.has(id));
  return rows.length === answered.requested.size && signals.length === answered.selected.size
    ? answered
    : { key: '', scope: answered.scope, requested: new Map(rows), selected: new Set(signals) };
}

/** What is said of each signal of a row past the rows that one watch reads. */
const PAST_THE_BOUND: SignalResult = Object.freeze({
  status: 'missing',
  message: `A table reads at most ${String(maxSubjects)} rows at once.`,
  series: [],
  truncated: true,
});

/** `lastOf` of a table: another function after each answer of its query (`lastQueried`, a parameter for that alone, which the compiler's memoisation then keeps). */
function lastRows(
  recordOf: (body: object) => HostRecord | undefined,
  plugin: string,
  off: boolean,
  _lastQueried: unknown,
): TableSignalDemand['lastOf'] {
  return (body, signalID) => {
    const record = recordOf(body);
    return (
      record &&
      lastSignal(
        {
          pluginId: plugin,
          route: record.route,
          reference: record.record.reference as ResourceReference,
        },
        plugin,
        signalID,
        off,
      )
    );
  };
}

export function useTableSignalDemand(options: UseTableSignalDemandOptions): TableSignalDemand {
  const {
    ownerPluginID,
    ownerConnectionID,
    resourceKey,
    recordsByBody,
    signalIDs,
    loading,
    window: range,
    intervalMs,
  } = options;
  const owner = JSON.stringify([ownerPluginID, ownerConnectionID, resourceKey]);
  const [published, setPublished] = useState(NO_DEMAND);
  const [demand] = useState(() => new DemandRegistry(setPublished));
  useEffect(() => demand.attach(), [demand]);
  useEffect(() => {
    demand.retarget(recordsByBody, owner);
  }, [demand, recordsByBody, owner]);
  // A record read through another connection than the table's is no row of this table, whatever map still holds it: it is neither asked nor shown.
  const recordOf = useCallback(
    (body: object) => {
      const record = recordsByBody.get(body);
      return record?.route.connection === ownerConnectionID ? record : undefined;
    },
    [recordsByBody, ownerConnectionID],
  );
  const resolved = useMemo(
    () => ownedBy(resolveTargets(published, recordsByBody, owner), ownerConnectionID),
    [published, recordsByBody, owner, ownerConnectionID],
  );
  // Callers may pass a fresh array every render: equal selections share one identity.
  const selectedKey = JSON.stringify([...new Set(signalIDs)].sort().slice(0, maxSignals));
  const selected = useMemo(
    () => new Set<string>(JSON.parse(selectedKey) as string[]),
    [selectedKey],
  );
  const scope = JSON.stringify([
    owner,
    range?.range.durationMs ?? null,
    range?.range.stepMs ?? null,
  ]);
  // With no row there is nothing to read: a table that could not be loaded offers no choice of how live its values are.
  const reads =
    options.enabled !== false &&
    !!ownerConnectionID &&
    selected.size > 0 &&
    resolved.targets.length > 0;
  const { cadence } = useLiveSignals(reads ? (intervalMs ?? TABLE_INTERVAL_MS) : undefined);
  const off = cadence === 'off';
  const baseMs = paced(intervalMs ?? TABLE_INTERVAL_MS, cadence);
  const under = JSON.stringify([scope, selectedKey, baseMs]);
  // What the watch asks for. It follows the demand once it has answered; a replaced map that admits the same targets keeps the targets it had, so nothing downstream is recomputed.
  const [admitted, setAdmitted] = useState(() => ({ of: resolved, under, intervalMs: baseMs }));
  // Nothing asked for under another connection, signals, window or interval is computed with, not even in the render that sees the change.
  let watched = admitted;
  if (under !== admitted.under) {
    watched = { of: resolved, under, intervalMs: baseMs };
    setAdmitted(watched);
  }
  const { targets, requested } = watched.of;
  const subjects = useMemo(
    () =>
      targets
        .slice(0, maxSubjects)
        .map((target): SignalSubjectRequest & { readonly token: string } => ({
          // A target's reference is the admitted record's own (`targetOf`), which the metric bindings name by another type.
          token: target.token,
          pluginId: ownerPluginID,
          route: target.route ?? { connection: ownerConnectionID },
          reference: target.reference as ResourceReference,
        })),
    [targets, ownerPluginID, ownerConnectionID],
  );
  const readable = options.enabled !== false && !!ownerConnectionID && selected.size > 0;
  // Off, no value is held and no cell waits; the query still says what it would read, so that a person's asking reads it once.
  const allowed = readable && !off;
  const enabled = readable && !options.error && subjects.length > 0;
  const [kept, setKept] = useState(NOTHING);
  const heard = useCallback((snapshot: QuerySnapshot) => {
    if (snapshot.data === undefined) {
      setKept(NOTHING);
    }
  }, []);
  const query = useHeardSignalQuery(
    { subjects, signals: [...selected], window: range, intervalMs: watched.intervalMs, enabled },
    heard,
  );
  const { resultOf, phase, answeredAt, tookMs, lastOf: lastQueried } = query;
  if (!sameTargets(watched.of, resolved)) {
    const unanswered = enabled && phase === 'loading' && query.error === undefined;
    if (
      !unanswered ||
      resolved.targets.length === 0 ||
      [...resolved.requested].some(
        ([token, identity]) => (requested.get(token) ?? identity) !== identity,
      )
    ) {
      setAdmitted({
        of: resolved,
        under,
        intervalMs:
          tookMs === undefined
            ? watched.intervalMs
            : Math.max(baseMs, Math.min(LONGEST_BACK_OFF_MS, BACK_OFF * tookMs)),
      });
    }
  }
  // The rows that were sent: the rest are past what one watch reads, and are answered by nobody.
  const sent = useMemo(
    () =>
      targets.length <= maxSubjects
        ? requested
        : new Map(subjects.map(({ token }) => [token, requested.get(token) as string])),
    [targets, subjects, requested],
  );
  const past = useMemo(
    (): Values =>
      targets.length <= maxSubjects
        ? NO_VALUES
        : new Map(
            targets
              .slice(maxSubjects)
              .map(({ token }) => [
                token,
                new Map([...selected].map((id) => [id, PAST_THE_BOUND])),
              ]),
          ),
    [targets, selected],
  );

  const requestKey = useMemo(
    () =>
      JSON.stringify([
        scope,
        selectedKey,
        [...sent].sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)),
      ]),
    [scope, selectedKey, sent],
  );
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
          if (!held) {
            held = new Map();
            values.set(subject.token, held);
          }
          held.set(id, result);
        }
      }
    }
    return values;
  }, [fresh, subjects, selected, resultOf]);

  const error = options.error ?? (phase === 'error' ? query.error : undefined);
  // What is kept through this demand, with its own answer. A failure upstream ends it, as a watch's does.
  const maxAgeMs = 2 * watched.intervalMs;
  const holds = useMemo(
    () =>
      allowed && !options.error && error === undefined
        ? carry(
            kept,
            scope,
            requested,
            selected,
            maxAgeMs,
            fresh ? { values: read, sent, at: answeredAt as number } : undefined,
          )
        : NOTHING,
    [
      allowed,
      options.error,
      error,
      fresh,
      scope,
      read,
      sent,
      answeredAt,
      kept,
      requested,
      selected,
      maxAgeMs,
    ],
  );
  if (holds !== kept) {
    setKept(holds);
  }
  const metrics = useMemo(
    (): Values => (past.size === 0 ? holds.values : new Map([...holds.values, ...past])),
    [holds.values, past],
  );

  const isFetching = enabled && phase === 'loading';
  const [answered, setAnswered] = useState<AnsweredRequest | null>(null);
  const holding = useMemo(
    () => coveredBy(answered, scope, requested, selected),
    [answered, scope, requested, selected],
  );
  if (fresh && answered?.key !== requestKey)
    setAnswered({ key: requestKey, scope, requested: sent, selected });
  else if (holding !== answered) setAnswered(holding);
  const inputs = useMemo<CellInputs<SignalResult>>(
    () => ({
      recordsByBody,
      requested,
      metrics,
      selected,
      allowed,
      loading: !!loading,
      answered: holding,
      error,
    }),
    [recordsByBody, requested, metrics, selected, allowed, loading, holding, error],
  );
  // Replace accessors only when an answer they expose can change.
  // A source that stops answering says nothing: the cells are drawn anew once its last answer is too old to show.
  const [aged, setAged] = useState(0);
  useEffect(() => {
    if (answeredAt === undefined) {
      return undefined;
    }
    const due = window.setTimeout(
      () => {
        setAged(answeredAt);
      },
      Math.max(0, answeredAt + maxAgeMs + 1 - Date.now()),
    );
    return () => {
      window.clearTimeout(due);
    };
  }, [answeredAt, maxAgeMs]);
  // No value is shown that was answered too long ago, nor, of a row that is not asked for, one of a resource made again in its place.
  const unusable = useCallback(
    (record: HostRecord) => {
      const at = holds.answeredAt.get(record.key);
      return (
        at !== undefined &&
        (at <= aged ||
          Date.now() - at > maxAgeMs ||
          (!requested.has(record.key) && holds.identities.get(record.key) !== identityOf(record)))
      );
    },
    [requested, holds, maxAgeMs, aged],
  );
  const tokenFor = useCallback(
    (body: object) => {
      const record = recordOf(body);
      return record && !unusable(record) ? tokenOf(record, requested, metrics) : undefined;
    },
    [recordOf, requested, metrics, unusable],
  );
  const isLoadingFor = useCallback(
    (body: object, signalID: string) => {
      const record = recordOf(body);
      if (!record) {
        return false;
      }
      // One whose value is too old to show awaits the next answer, as one that never had a value does.
      return unusable(record)
        ? allowed && !error && selected.has(signalID)
        : isAwaiting(inputs, record, sampleOf(inputs, record, signalID) !== undefined, signalID);
    },
    [inputs, recordOf, unusable, allowed, error, selected],
  );
  const isLoading =
    !error &&
    (!!loading ||
      (allowed &&
        targets.length > 0 &&
        holds.values.size === 0 &&
        !answersAny(holding, requested, selected)));
  // `lastQueried` is another function after each answer, and so is this one: off, that is how a cell hears of a read.
  const lastOf = useMemo(
    () => lastRows(recordOf, ownerPluginID, off, lastQueried),
    [recordOf, ownerPluginID, off, lastQueried],
  );
  const { refresh: again } = query;
  const refresh = useCallback(async () => {
    again();
  }, [again]);
  return useMemo(
    () => ({
      metrics,
      register: demand.register,
      tokenFor,
      error,
      isLoading,
      isLoadingFor,
      isFetching,
      off,
      refresh,
      lastOf,
    }),
    [metrics, demand, tokenFor, error, isLoading, isLoadingFor, isFetching, off, refresh, lastOf],
  );
}
