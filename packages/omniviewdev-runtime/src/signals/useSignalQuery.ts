/**
 * `useSignalQuery`: the signals of some subjects, read once or watched. Equal requests share one call or one watch (`store.ts`), the life of a watch is `session.ts`'s, and every answer is read from scratch into results by subject and signal: a
 * series that did not change keeps its object.
 */

import { useCallback, useEffect, useMemo, useState } from 'react';
import type { SignalStatus, UnitId } from '@omniviewdev/kit';
import { Query } from '../bindings/github.com/omniviewdev/omniview/backend/pkg/signals/desktop/service';
import { parseAppError } from '../errors/parseAppError';
import type { AppError } from '../errors/types';
import { useOwnerPluginId } from '../hooks/boundPlugin';
import { forget, recall, remember, type LastSignal } from './lastSeen';
import { paced, useLiveSignals } from './live';
import {
  decodeFrame,
  type SignalField,
  type SignalFrame,
  type SignalLabel,
  type SignalSubject,
} from './frame';
import {
  admitSignals,
  admitSubject,
  admitSubjects,
  own,
  refusalOf,
  SignalRequestError,
  subjectKey,
  type AdmittedSubject,
  type SignalSubjectRequest,
} from './request';
import {
  openSession,
  type EndCause,
  type NoData,
  type Session,
  type SessionState,
} from './session';
import { documentSeen, useShared, type Running } from './store';

/** A range of time that ends now, at a whole step. The host moves it forward while it is watched. */
export interface SignalRange {
  readonly durationMs: number;
  readonly stepMs: number;
}

export interface SignalQueryOptions {
  /** At most 256. */
  readonly subjects: readonly SignalSubjectRequest[];
  /** At most 32 signal ids. */
  readonly signals: readonly string[];
  /** The newest value of each pair when it is left out. */
  readonly window?: { readonly range: SignalRange } | undefined;
  /** How often the signals are read again. Read once without it. */
  readonly intervalMs?: number | undefined;
  readonly enabled?: boolean | undefined;
}

export interface SignalSeries {
  readonly labels: readonly SignalLabel[];
  readonly unit: UnitId | undefined;
  readonly display: string | undefined;
  /** In microseconds since the Unix epoch, and `null` for a value whose source said no time. */
  readonly times: readonly (number | null)[];
  /** `null` is a gap, never 0. */
  readonly values: readonly (number | null)[];
}

/** What is known of one signal of one subject. */
export interface SignalResult {
  /** Why there is a value or none. */
  readonly status: SignalStatus;
  readonly message: string | undefined;
  readonly series: readonly SignalSeries[];
  readonly truncated: boolean;
}

export interface SignalQuery {
  /** `idle` where nothing is asked, `loading` while there are no values yet, `ready` with values, `error` where no more are asked for until `refresh`. */
  readonly phase: 'idle' | 'loading' | 'ready' | 'error';
  /** Set with `error`, and with `loading` while a watch that the host ended is made again after a failure (a plugin that is restarting). */
  readonly error: AppError | undefined;
  /** The values are those of before the document was hidden: the watch that replaces them has not answered yet. */
  readonly stale: boolean;
  /** The result of a subject and a signal that were asked for, and `undefined` while there is none. */
  readonly resultOf: (subject: SignalSubjectRequest, signal: string) => SignalResult | undefined;
  /** The person switched live values off: nothing is watched and `resultOf` has nothing. `lastOf` has what was read before, or since at a person's asking. */
  readonly off: boolean;
  /** Reads once more. Of a watch: asks again after it ended or failed, and does nothing while it runs. While `off`, reads once, for `lastOf`. */
  readonly refresh: () => void;
  /** What this window last read of a current value of a subject, whether this query asked for it or not: for while `resultOf` has no value. One that is `old` is to be shown as old. */
  readonly lastOf: (subject: SignalSubjectRequest, signal: string) => LastSignal | undefined;
}

/** A request as it was admitted, which is also what tells it from another. */
export interface AskedSignals {
  readonly subjects: readonly AdmittedSubject[];
  readonly signals: readonly string[];
  readonly window: SignalRange | undefined;
  readonly intervalMs: number | undefined;
  /** Of a read made once while live values are off: which asking it answers, so that each is a read of its own. `intervalMs` then says how long what it reads is current. */
  readonly once?: string | undefined;
}

type Results = ReadonlyMap<string, SignalResult>;

export interface QuerySnapshot {
  readonly phase: SignalQuery['phase'];
  readonly data: Results | undefined;
  readonly error: AppError | undefined;
  readonly stale: boolean;
  /** Of a watch that has answered: when it last did, and how long its first answer took, by the clock of the day, which goes on while the machine sleeps. */
  readonly answeredAt?: number | undefined;
  readonly tookMs?: number | undefined;
}

const idle: QuerySnapshot = { phase: 'idle', data: undefined, error: undefined, stale: false };
const loading: QuerySnapshot = {
  phase: 'loading',
  data: undefined,
  error: undefined,
  stale: false,
};

const statuses: readonly SignalStatus[] = [
  'ok',
  'missing',
  'unsupported',
  'denied',
  'invalid_context',
  'invalid_mapping',
  'ambiguous',
  'failed',
];
const longestMs = 1_000_000_000_000;
const longestIntervalMs = 86_400_000;

const whole = (value: unknown, least: number, most: number): number => {
  if (typeof value !== 'number' || !Number.isSafeInteger(value) || value < least || value > most) {
    throw new SignalRequestError('The window cannot ask for this range of time.');
  }

  return value;
};

function admit(options: unknown, owner: string | undefined): AskedSignals {
  const window = own(options, 'window');
  const range = own(window, 'range');
  const interval = own(options, 'intervalMs');
  const stepMs = window === undefined ? 0 : whole(own(range, 'stepMs'), 1, longestMs);
  return {
    subjects: admitSubjects(own(options, 'subjects'), owner),
    signals: admitSignals(own(options, 'signals')),
    window:
      window === undefined
        ? undefined
        : { durationMs: whole(own(range, 'durationMs'), stepMs, longestMs), stepMs },
    intervalMs: interval === undefined ? undefined : whole(interval, 0, longestIntervalMs),
  };
}

/** The members of the request of `Query` and `Watch`. A range ends at the last whole step before the call. */
function requestOf({ subjects, signals, window }: AskedSignals): Record<string, unknown> {
  if (window === undefined) {
    return { subjects, signals, window: { current: { at: 0, maxSampleAge: 0 } } };
  }

  const step = window.stepMs * 1000;
  const to = Math.floor((Date.now() * 1000) / step) * step;
  return {
    subjects,
    signals,
    window: {
      range: { from: to - Math.floor((window.durationMs * 1000) / step) * step, to, step },
    },
  };
}

const pairKey = (subject: AdmittedSubject, signal: string): string =>
  `${subjectKey(subject)}\n${signal}`;

const numberAt = (field: SignalField | undefined, row: number): number | null => {
  const value = field?.value(row);
  return typeof value === 'number' ? value : null;
};

interface Building {
  status: SignalStatus;
  message: string | undefined;
  series: SignalSeries[];
  truncated: boolean;
}

const sameList = <Value>(
  a: readonly Value[],
  b: readonly Value[],
  same: (x: Value, y: Value) => boolean = Object.is,
): boolean => a.length === b.length && a.every((value, at) => same(value, b[at] as Value));

const sameSeries = (a: SignalSeries, b: SignalSeries): boolean =>
  a.unit === b.unit &&
  a.display === b.display &&
  sameList(a.labels, b.labels, (x, y) => x[0] === y[0] && x[1] === y[1]) &&
  sameList(a.times, b.times) &&
  sameList(a.values, b.values);

/** The series of `before` by their labels, in their order where several have the same. */
function byLabels(before: readonly SignalSeries[]): Map<string, SignalSeries[]> {
  const found = new Map<string, SignalSeries[]>();
  for (const series of before) {
    const labels = JSON.stringify(series.labels);
    const same = found.get(labels);
    if (same === undefined) {
      found.set(labels, [series]);
    } else {
      same.push(series);
    }
  }

  return found;
}

/** `next`, with everything in it that says what `before` said given as `before`'s own object. */
function kept(next: Map<string, Building>, before: Results | undefined): Results {
  const out = new Map<string, SignalResult>();
  let same = before !== undefined && before.size === next.size;
  for (const [key, built] of next) {
    const last = before?.get(key);
    let result: SignalResult = built;
    if (last !== undefined) {
      const old = byLabels(last.series);
      const series = built.series.map((each) => {
        const was = old.get(JSON.stringify(each.labels))?.shift();
        return was !== undefined && sameSeries(was, each) ? was : each;
      });
      result =
        last.status === built.status &&
        last.message === built.message &&
        last.truncated === built.truncated &&
        sameList(last.series, series)
          ? last
          : { ...built, series };
    }

    same &&= result === last;
    out.set(key, result);
  }

  return same ? (before as Results) : out;
}

function resultsOf(
  { subjects, signals }: AskedSignals,
  frames: readonly SignalFrame[],
  noData: readonly NoData[],
  before: Results | undefined,
): Results {
  const asked = new Map<string, AdmittedSubject>(
    subjects.map((subject) => [subjectKey(subject), subject]),
  );
  // A frame says the incarnation that it read, which a request may have left out.
  const subjectOf = (said: SignalSubject | undefined): AdmittedSubject | undefined =>
    said === undefined
      ? undefined
      : (asked.get(subjectKey(said)) ?? asked.get(subjectKey(said, false)));
  const built = new Map<string, Building>();

  const add = (
    subject: AdmittedSubject,
    signal: string,
    status: SignalStatus,
    { meta }: SignalFrame,
    series: SignalSeries,
  ): void => {
    const key = pairKey(subject, signal);
    const result = built.get(key) ?? {
      status,
      message: meta.message,
      series: [],
      truncated: false,
    };
    result.truncated ||= meta.truncated.truncated;
    result.series.push(series);
    built.set(key, result);
  };

  for (const frame of frames) {
    const { valueField, meta, rows, kind } = frame;
    if (valueField === undefined) {
      continue;
    }

    const said = { labels: valueField.labels, unit: valueField.unit, display: valueField.display };
    if (kind === 'series') {
      const subject = subjectOf(meta.subjects.values().next().value);
      if (subject !== undefined) {
        const time = frame.field('time');
        const times = Array.from({ length: rows }, (_, row) => numberAt(time, row));
        const values = Array.from({ length: rows }, (_, row) => numberAt(valueField, row));
        add(subject, valueField.name, meta.status, frame, { ...said, times, values });
      }
    } else if (kind === 'numeric') {
      const of = frame.field('subject');
      const status = frame.field('status');
      const observed = frame.field('observedAt');
      for (let row = 0; row < rows; row += 1) {
        const subject = subjectOf(meta.subjects.get(numberAt(of, row) ?? -1));
        if (subject !== undefined) {
          add(
            subject,
            valueField.name,
            statuses[(numberAt(status, row) ?? 0) - 1] ?? meta.status,
            frame,
            { ...said, times: [numberAt(observed, row)], values: [numberAt(valueField, row)] },
          );
        }
      }
    }
  }

  for (const pair of noData) {
    const frame = frames[pair.frame];
    const subject = subjects[pair.subject];
    const signal = signals[pair.signal];
    if (frame !== undefined && subject !== undefined && signal !== undefined) {
      built.set(pairKey(subject, signal), {
        status: frame.meta.status,
        message: frame.meta.message,
        series: [],
        truncated: frame.meta.truncated.truncated,
      });
    }
  }

  return kept(built, before);
}

/** Keeps the current values that an answer holds for the window's next reader. An object without an incarnation cannot be told from one made again, and is not kept. */
function keep({ subjects, signals, window, intervalMs, once }: AskedSignals, data: Results): void {
  for (const subject of window === undefined ? subjects : []) {
    for (const signal of subject.reference?.incarnation ? signals : []) {
      const key = pairKey(subject, signal);
      const result = data.get(key);
      const owner = { plugin: subject.pluginId, connection: subject.route.connection, signal };
      if (result?.status === 'denied') {
        forget((other) => other.connection === owner.connection && other.signal === signal);
      }
      // As long as two reads apart, a value is what the source says now. A single read says nothing of how long, and only takes away.
      if (intervalMs !== undefined || result?.status !== 'ok') {
        remember(key, owner, result, 2 * (intervalMs ?? 0), once !== undefined);
      }
    }
  }
}

/** A read that loses its values takes what was kept of its connections with it. */
function drop({ subjects }: AskedSignals): void {
  const connections = new Set(subjects.map(({ route }) => route.connection));
  forget(({ connection }) => connections.has(connection));
}

const endedError = (cause: EndCause): AppError => ({
  type: 'omniview:signals/ended',
  title: 'Signals not read',
  status: cause === 'denied' ? 403 : 500,
  detail:
    cause === 'denied'
      ? 'Access to these signals has ended.'
      : 'The host stopped reading these signals.',
  code: cause === 'denied' ? 'FORBIDDEN' : 'UNAVAILABLE',
});

/** A watch of what was asked. It is closed while the document is hidden, keeping what it holds, and made again when the document is seen. */
export function watchSignals(
  asked: AskedSignals,
  publish: (snapshot: QuerySnapshot) => void,
): Running {
  let data: Results | undefined;
  let phase: SignalQuery['phase'] = 'loading';
  let stale = false;
  let error: AppError | undefined;
  let askedAt: number | undefined;
  let answeredAt: number | undefined;
  let tookMs: number | undefined;
  const say = (next: SignalQuery['phase'], why?: AppError): void => {
    phase = next;
    error = why;
    stale &&= data !== undefined;
    publish({ phase, data, error, stale, answeredAt, tookMs });
  };

  const onState = (state: SessionState): void => {
    if (state.status === 'opening') {
      // The first answer is timed from the last attempt that opened.
      askedAt = tookMs === undefined ? Date.now() : undefined;
      // A refresh of one that failed: it is asked again.
      if (phase === 'error') {
        say('loading');
      }
    } else if (state.status === 'failed') {
      drop(asked);
      data = undefined;
      say('error', state.error);
    } else if (state.status === 'ended' && state.cause !== 'completed') {
      drop(asked);
      data = undefined;
      if (state.cause === 'restarted' || state.cause === 'reconfigured') {
        say('loading', state.error);
      } else {
        say('error', state.error ?? endedError(state.cause));
      }
    }
  };

  const session: Session = openSession({
    kind: 'watch',
    held: !documentSeen(),
    request: () => ({ ...requestOf(asked), intervalMs: asked.intervalMs }),
    onPayload: (payload) => {
      if (payload.type === 'answer') {
        data = resultsOf(asked, payload.frames, payload.noData, data);
        keep(asked, data);
        stale = false;
        answeredAt = Date.now();
        if (askedAt !== undefined) {
          tookMs = answeredAt - askedAt;
          askedAt = undefined;
        }
        say('ready');
      }
    },
    onState,
  });

  return {
    stop: session.close,
    refresh: session.refresh,
    seen: (seen) => {
      session.hold(!seen);
      if (!seen && data !== undefined) {
        stale = true;
        say(phase, error);
      }
    },
  };
}

/** One read of what was asked. */
function querySignals(asked: AskedSignals, publish: (snapshot: QuerySnapshot) => void): Running {
  let data: Results | undefined;
  let call: ReturnType<typeof Query> | undefined;
  const ask = (): void => {
    void call?.cancel();
    const made = Query(JSON.stringify(requestOf(asked)));
    call = made;
    publish({
      phase: data === undefined ? 'loading' : 'ready',
      data,
      error: undefined,
      stale: false,
    });
    void made
      .then((answer) => {
        if (call === made) {
          data = resultsOf(
            asked,
            (answer?.frames ?? []).map(decodeFrame),
            answer?.noData ?? [],
            data,
          );
          keep(asked, data);
          publish({ phase: 'ready', data, error: undefined, stale: false });
        }
      })
      .catch((error: unknown) => {
        if (call === made) {
          drop(asked);
          data = undefined;
          publish({ phase: 'error', data, error: parseAppError(error), stale: false });
        }
      });
  };

  ask();
  return {
    stop: () => {
      const made = call;
      call = undefined;
      void made?.cancel();
    },
    refresh: ask,
  };
}

const keyPrefix = 'query ';

/** The key holds the admitted request whole. */
function openQuery(key: string, publish: (snapshot: QuerySnapshot) => void): Running {
  const asked = JSON.parse(key.slice(keyPrefix.length)) as AskedSignals;
  return asked.intervalMs === undefined || asked.once !== undefined
    ? querySignals(asked, publish)
    : watchSignals(asked, publish);
}

/** What was last read of one pair, by a subject as a caller gives it: nothing of one that cannot be asked. */
export function lastSignal(
  subject: SignalSubjectRequest,
  owner: string | undefined,
  signal: string,
  off: boolean,
): LastSignal | undefined {
  try {
    return recall(pairKey(admitSubject(subject, owner), signal), off);
  } catch {
    return undefined;
  }
}

/**
 * `lastOf` of one query: another function after each answer, so that what draws it draws again, and once more when a value a person asked for has grown old. While live values are off that is all that changes; the two are parameters
 * for that alone, which the compiler's memoisation then keeps.
 */
function lastReader(
  owner: string | undefined,
  off: boolean,
  _answers: Results | undefined,
  _aged: Results | undefined,
): SignalQuery['lastOf'] {
  return (subject, signal) => lastSignal(subject, owner, signal, off);
}

/**
 * The signals of `subjects`: once, or watched where `intervalMs` is given, and then no more often than every 15 seconds. A page or a view of a plugin reads its own plugin's subjects, whatever the subjects say.
 *
 * A result's `display` and `labels` are a source's own text: untrusted, shown as text and never as markup or a key of a plain object. A `null` value is a gap, never 0.
 *
 * A chart of a range (times are microseconds, and the kit's `LineChart` takes milliseconds):
 *
 * ```ts
 * const series = resultOf(subject, 'cpu.usage')?.series ?? [];
 * <LineChart label="CPU" series={series.map((each, at) => ({ id: String(at), label: each.display ?? 'CPU', tone: 'info', points: each.times.flatMap((time, row) => time === null ? [] : [{ timeMs: time / 1000, value: each.values[row] ?? null }]) }))} />
 * ```
 *
 * The current value of a signal: `resultOf(subject, 'cpu.usage')?.series[0]?.values[0]`. Where there is none it is `null` or the result has no series, and `status` says why.
 */
export function useSignalQuery(options: SignalQueryOptions): SignalQuery {
  const { phase, error, stale, off, resultOf, refresh, lastOf } = useHeardSignalQuery(options);
  return useMemo(
    () => ({ phase, error, stale, off, resultOf, refresh, lastOf }),
    [phase, error, stale, off, resultOf, refresh, lastOf],
  );
}

/** `useSignalQuery`, for a reader that must hear of each snapshot as it is published and know when it was answered (`useTableSignalDemand`): `heard` is stable. */
export function useHeardSignalQuery(
  options: SignalQueryOptions,
  heard?: (snapshot: QuerySnapshot) => void,
): SignalQuery & Pick<QuerySnapshot, 'answeredAt' | 'tookMs'> {
  const owner = useOwnerPluginId();
  let asked: AskedSignals | undefined;
  let refused: AppError | undefined;
  if (own(options, 'enabled') !== false) {
    try {
      asked = admit(options, owner);
    } catch (error) {
      refused = refusalOf(error);
    }
  }

  const readable = asked !== undefined && asked.subjects.length > 0 && asked.signals.length > 0;
  // A read that repeats follows the person's choice of how live values are: none at all when it is off.
  const repeats = readable && asked?.intervalMs !== undefined;
  const { cadence, asked: askings } = useLiveSignals(repeats ? asked?.intervalMs : undefined);
  const off = repeats && cadence === 'off';
  // Off, a read is made once for each time a person asks: of the current values asked then, never of a range. A reader that comes later, or asks for other rows, reads nothing, also when it asks for the first rows again.
  const base = off && asked?.window === undefined ? JSON.stringify(asked) : undefined;
  const [once, setOnce] = useState(() => ({
    askings,
    own: 0,
    of: undefined as string | undefined,
  }));
  if (once.askings !== askings || (once.of !== undefined && once.of !== base)) {
    setOnce({ askings, own: once.own, of: once.askings === askings ? undefined : base });
  }
  const read =
    base !== undefined && once.of === base
      ? `${String(once.askings)}.${String(once.own)}`
      : undefined;
  if (read !== undefined) {
    asked = { ...(asked as AskedSignals), once: read };
  } else if (repeats && !off) {
    asked = {
      ...(asked as AskedSignals),
      intervalMs: paced((asked as AskedSignals).intervalMs as number, cadence),
    };
  }
  const key =
    readable && (!off || read !== undefined) ? `${keyPrefix}${JSON.stringify(asked)}` : undefined;
  const [snapshot, again] = useShared(key, key === undefined ? idle : loading, openQuery, heard);
  const { data } = snapshot;
  const refresh = useCallback(() => {
    if (off) {
      setOnce((before) => ({ ...before, own: before.own + 1, of: base }));
    } else {
      again();
    }
  }, [off, base, again, setOnce]);
  const resultOf = useCallback(
    (subject: SignalSubjectRequest, signal: string): SignalResult | undefined => {
      try {
        return off ? undefined : data?.get(pairKey(admitSubject(subject, owner), signal));
      } catch {
        return undefined;
      }
    },
    [data, owner, off],
  );

  // What a person asked for is current for two intervals: what drew it draws again when that has passed, and nothing else would tell it.
  const [held, setHeld] = useState<{ readonly data: Results; readonly liveMs: number }>();
  if (read !== undefined && data !== undefined && held?.data !== data) {
    setHeld({ data, liveMs: 2 * (asked?.intervalMs as number) });
  }
  // What was asked for has been answered, and is `lastOf`'s to keep: the reading is over. A reader that is hidden and shown again would otherwise make it anew, unasked.
  if (read !== undefined && (data !== undefined || snapshot.phase === 'error')) {
    setOnce({ askings, own: once.own, of: undefined });
  }
  const [aged, setAged] = useState<Results>();
  useEffect(() => {
    if (held === undefined) {
      return undefined;
    }
    const due = setTimeout(() => {
      setAged(held.data);
    }, held.liveMs + 1);
    return () => {
      clearTimeout(due);
    };
  }, [held]);

  const lastOf = useMemo(
    () => lastReader(owner, cadence === 'off', data, aged),
    [owner, cadence, data, aged],
  );

  return useMemo(
    () => ({
      lastOf,
      answeredAt: snapshot.answeredAt,
      tookMs: snapshot.tookMs,
      // Off stays idle, also once a person's asking has been read: what was read is `lastOf`'s to say.
      phase: refused !== undefined ? 'error' : off ? 'idle' : snapshot.phase,
      error: refused ?? (off ? undefined : snapshot.error),
      stale: refused === undefined && !off && snapshot.stale,
      off,
      resultOf,
      refresh,
    }),
    [
      refused,
      snapshot.phase,
      snapshot.error,
      snapshot.stale,
      snapshot.answeredAt,
      snapshot.tookMs,
      off,
      resultOf,
      lastOf,
      refresh,
    ],
  );
}
