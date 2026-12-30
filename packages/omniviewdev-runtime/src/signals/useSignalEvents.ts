/**
 * `useSignalEvents`: the events of a subject, or of a connection alone, as rows that are kept by their ids. A signal that streams is a live session (`session.ts`), followed; one that does not is a watch of a window of rows. A session that dropped events is
 * read once for what it lost, and drops that come while it is read cause one read more. Equal readers share one of these (`store.ts`).
 *
 * An attempt (the catalogue's answer, one session and its reads) owns what it takes in. Ending it for any reason fences every answer that is still on its way, and says one state. What is shown is the rows of the attempt: each is told from the others by the
 * whole identity of what it is about (its incarnation too) and its id; the later version of a row wins, and of two of one moment the session's over a read's. A hidden window ends the attempt; the next one keeps the rows on screen until it has sent its own.
 *
 * What was shown goes when access ends, on whatever path the host says so, and before anything is drawn of it.
 */

import { useMemo } from 'react';
import type { Severity, SignalStatus } from '@omniviewdev/kit';
import {
  Catalog,
  Read,
} from '../bindings/github.com/omniviewdev/omniview/backend/pkg/signals/desktop/service';
import { parseAppError } from '../errors/parseAppError';
import type { AppError } from '../errors/types';
import { useOwnerPluginId } from '../hooks/boundPlugin';
import { decodeFrame, type SignalFrame, type SignalSubject } from './frame';
import {
  admitSignals,
  admitSubject,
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
  type Session,
  type SessionPayload,
  type SessionState,
} from './session';
import { documentSeen, useShared, type Running } from './store';

export interface SignalEventsOptions {
  /** A resource, or a connection alone (leave `reference` and `part` out: one that is named and `undefined` is refused, so that a resource which is not there yet does not read the whole connection). */
  readonly subject: SignalSubjectRequest;
  /** The id of an events signal, as the catalog of the subject lists it. */
  readonly signal: string;
  readonly enabled?: boolean | undefined;
}

/** One event, as a list draws it (the kit's `EventList` takes it as it is). Its texts are the source's own: untrusted, shown as text. */
export interface SignalEventRow {
  /** The source's id of the event, told apart where two resources have the same. */
  readonly id: string;
  /** When it last happened, in ms since the epoch. */
  readonly at: number;
  /** `'unknown'`, which is not on the scale, where the source gave none. */
  readonly severity: Severity;
  readonly reason: string;
  readonly message: string;
  /** How often it happened, where the source says. */
  readonly count?: number | undefined;
  /** What it is about: the name of the resource, or of its part. */
  readonly subject?: string | undefined;
}

export interface SignalEvents {
  /**
   * `idle` where nothing is asked; `loading` until the host has sent what it holds (the rows of before may still be shown); `ready` after that; `ended` when the source ended by itself; `error` when nothing more comes and why is `error`.
   */
  readonly phase: 'idle' | 'loading' | 'ready' | 'ended' | 'error';
  /**
   * With `error`: `INVALID_REQUEST` for a request that was not made, `FORBIDDEN` where the events may not be read (no row is kept), `UNAVAILABLE` where the session is over, or the host's own refusal. A watch also says `UNSUPPORTED`, `INVALID_REQUEST` or
   * `UNAVAILABLE` for an answer that could not be read, and keeps its rows until one can; a live session says `incomplete` for the same. With `loading`: why a watch that the host ended is being made again.
   */
  readonly error: AppError | undefined;
  /** Newest first. At most 30,000: the oldest go. */
  readonly events: readonly SignalEventRow[];
  /** Some events that the source holds are not in the list: those that were dropped could not be read again, or a window of rows was cut. */
  readonly incomplete: boolean;
  /** Opens again after `error` or `ended`; does nothing otherwise. */
  readonly refresh: () => void;
}

export const maxEventRows = 30_000;
const PUBLISH_MS = 50;
const READ_ROWS = 5000;
const WATCH_ROWS = 500;
const WATCH_MS = 30_000;
/** How far the rows may run past the cap between two publications. */
const SLACK_ROWS = 1000;
const SEVERITY_BY_CODE: readonly Severity[] = [
  'trace',
  'debug',
  'info',
  'warning',
  'error',
  'fatal',
];
// A word that is not on the scale is how a list is told that there is none (`EventList` says it is unknown).
const UNKNOWN_SEVERITY = 'unknown' as Severity;
const NO_EVENTS: readonly SignalEventRow[] = [];

interface Snapshot {
  readonly phase: SignalEvents['phase'];
  readonly error: AppError | undefined;
  readonly events: readonly SignalEventRow[];
  readonly incomplete: boolean;
}

const idle: Snapshot = { phase: 'idle', error: undefined, events: NO_EVENTS, incomplete: false };
const loading: Snapshot = {
  phase: 'loading',
  error: undefined,
  events: NO_EVENTS,
  incomplete: false,
};

interface Asked {
  readonly subject: AdmittedSubject;
  readonly signal: string;
}

/** A row as the source gave it, before it has an id of its own in the list. */
interface Heard {
  readonly row: SignalEventRow;
  /** The whole identity of what it is about. */
  readonly of: string;
}

interface Held extends Heard {
  /** The session said it, not a read. */
  readonly live: boolean;
}

type Rows = Map<string, Held>;

interface Attempt {
  readonly rows: Rows;
  /** What was retired since the read that is out was asked: its answer does not bring those rows back. */
  readonly retired: Set<string>;
  over: boolean;
  streams: boolean;
  declaring?: ReturnType<typeof Catalog> | undefined;
  session?: Session | undefined;
  reading?: ReturnType<typeof Read> | undefined;
  again: boolean;
}

const failure = (code: string, detail: string, status = 500): AppError =>
  Object.freeze({ type: 'omniview:signals/ended', title: 'Events not read', status, detail, code });

const DENIED = failure('FORBIDDEN', 'Access to these events has ended.', 403);
const ENDED: Readonly<Record<Exclude<EndCause, 'completed'>, AppError>> = {
  denied: DENIED,
  restarted: failure(
    'UNAVAILABLE',
    'The events ended because their plugin started again or a connection changed.',
  ),
  reconfigured: failure('UNAVAILABLE', 'The events ended because a connection changed.'),
  failed: failure('UNAVAILABLE', 'The host stopped reading these events.'),
  closed: failure('UNAVAILABLE', 'The host stopped reading these events.'),
};
const unmapped = failure('INVALID_REQUEST', 'The source cannot tell which events these are.', 400);
/** What a frame that says no events and why is said as. `ok` and `missing` are not failures. */
const STATUSES: Readonly<Record<Exclude<SignalStatus, 'ok' | 'missing'>, AppError>> = {
  denied: DENIED,
  unsupported: failure('UNSUPPORTED', 'The source has no events for this.', 400),
  invalid_context: unmapped,
  invalid_mapping: unmapped,
  ambiguous: unmapped,
  failed: failure('UNAVAILABLE', 'The source could not read these events.'),
};

/** What the frames of a payload say went wrong: a denial before anything else. */
const failureOf = (frames: readonly SignalFrame[]): AppError | undefined => {
  let found: AppError | undefined;
  for (const { meta } of frames) {
    if (meta.status === 'denied') {
      return DENIED;
    }
    if (meta.status !== 'ok' && meta.status !== 'missing') {
      found ??= Object.hasOwn(STATUSES, meta.status) ? STATUSES[meta.status] : STATUSES.failed;
    }
  }
  return found;
};

const nameOf = (subject: SignalSubject | undefined): string | undefined =>
  subject?.part?.name ?? subject?.reference?.address.id;

/** The rows of a frame of events. */
function rowsOf(frame: SignalFrame, subjectAt: (n: number) => SignalSubject | undefined): Heard[] {
  if (frame.kind !== 'events') {
    return [];
  }
  const [time, last, severity, reason, message, subject, count, id] = [
    'time',
    'last',
    'severity',
    'reason',
    'message',
    'subject',
    'count',
    'id',
  ].map((name) => frame.field(name));
  const rows: Heard[] = [];
  for (let row = 0; row < frame.rows; row++) {
    const at = (last?.value(row) ?? time?.value(row)) as number | null | undefined;
    const said = String(reason?.value(row) ?? '');
    const text = String(message?.value(row) ?? '');
    const code = severity?.value(row);
    const times = count?.value(row);
    const n = subject?.value(row);
    const about = typeof n === 'number' ? subjectAt(n) : undefined;
    const name = nameOf(about);
    rows.push({
      row: {
        id: String(id?.value(row) ?? `${String(time?.value(row))}\n${said}\n${text}`),
        at: (at ?? 0) / 1000,
        severity:
          (typeof code === 'number' ? SEVERITY_BY_CODE[code - 1] : undefined) ?? UNKNOWN_SEVERITY,
        reason: said,
        message: text,
        ...(typeof times === 'number' ? { count: times } : {}),
        ...(name === undefined ? {} : { subject: name }),
      },
      of: about === undefined ? '' : subjectKey(about),
    });
  }
  return rows;
}

const sameRow = (a: SignalEventRow, b: SignalEventRow): boolean =>
  a.at === b.at &&
  a.severity === b.severity &&
  a.reason === b.reason &&
  a.message === b.message &&
  a.count === b.count &&
  a.subject === b.subject;

function openEvents(key: string, publish: (snapshot: Snapshot) => void): Running {
  const { subject, signal } = JSON.parse(key.slice(keyPrefix.length)) as Asked;
  let attempt: Attempt | undefined;
  // The rows that stay on screen until the attempt that replaces theirs has sent its own.
  let former: Rows | undefined;
  // Which row has each id of the list, by the row's key.
  const claims = new Map<string, string>();
  let phase: SignalEvents['phase'] = 'loading';
  let error: AppError | undefined;
  let incomplete = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let seen = documentSeen();

  const shown = (): Rows => {
    const rows = attempt?.rows ?? new Map<string, Held>();
    return former === undefined ? rows : new Map([...former, ...rows]);
  };

  const tell = (): void => {
    clearTimeout(timer);
    timer = undefined;
    // The cap on what is held counts the attempt's own rows: those of the one before are about to go.
    if (attempt !== undefined && attempt.rows.size > maxEventRows) {
      for (const [gone, { row }] of [...attempt.rows]
        .sort(([, a], [, b]) => b.row.at - a.row.at)
        .slice(maxEventRows)) {
        attempt.rows.delete(gone);
        if (former?.has(gone) !== true) {
          claims.delete(row.id);
        }
      }
    }
    const events = [...shown().values()].map(({ row }) => row).sort((a, b) => b.at - a.at);
    publish({
      phase,
      error,
      incomplete,
      events: events.length > maxEventRows ? events.slice(0, maxEventRows) : events,
    });
  };
  const soon = (): void => {
    timer ??= setTimeout(tell, PUBLISH_MS);
  };

  /** Fences everything that the attempt still waits for. */
  const end = (one: Attempt): void => {
    one.over = true;
    void one.declaring?.cancel?.();
    void one.reading?.cancel();
    one.session?.close();
  };

  /** Nothing more comes, and nothing that was shown stays: what is shown goes first, and only then is anything cancelled or closed. */
  const fail = (why: AppError): void => {
    const one = attempt;
    if (one !== undefined) {
      one.over = true;
      one.rows.clear();
    }
    former = undefined;
    claims.clear();
    phase = 'error';
    error = why;
    tell();
    if (one !== undefined) {
      end(one);
    }
  };

  const idOf = (rowKey: string, given: string): string => {
    let id = given;
    for (let turn = 2; claims.has(id) && claims.get(id) !== rowKey; turn++) {
      id = `${given}\n${String(turn)}`;
    }
    claims.set(id, rowKey);
    return id;
  };

  /** Takes the rows in. `before` holds what a row that says the same keeps the identity of. */
  const take = (
    one: Attempt,
    heard: readonly Heard[],
    live: boolean,
    before: Rows | undefined = former,
  ): void => {
    for (const { row, of } of heard) {
      if (!live && one.retired.has(of)) {
        continue;
      }
      const rowKey = `${of}\n${row.id}`;
      const was = one.rows.get(rowKey);
      if (
        was !== undefined &&
        (row.at < was.row.at || (row.at === was.row.at && was.live && !live))
      ) {
        continue;
      }
      const kept = was?.row ?? before?.get(rowKey)?.row;
      const id = kept?.id ?? idOf(rowKey, row.id);
      const next = { ...row, id };
      one.rows.set(rowKey, {
        of,
        live,
        row: kept !== undefined && sameRow(kept, next) ? kept : next,
      });
    }
    if (one.rows.size > maxEventRows + SLACK_ROWS) {
      tell();
    } else if (heard.length > 0) {
      soon();
    }
  };

  const framesRows = (
    frames: readonly SignalFrame[],
    subjectAt?: (n: number) => SignalSubject | undefined,
  ): Heard[] =>
    frames.flatMap((frame) => rowsOf(frame, subjectAt ?? ((n) => frame.meta.subjects.get(n))));

  const cut = (frames: readonly SignalFrame[]): boolean =>
    frames.some(({ meta }) => meta.truncated.truncated);

  const readAgain = (one: Attempt): void => {
    if (one.reading !== undefined) {
      one.again = true;
      return;
    }
    const call = Read(
      JSON.stringify({
        subjects: [subject],
        signals: [signal],
        window: { rows: { since: 0, until: 0, limit: READ_ROWS, order: 'newestFirst' } },
      }),
    );
    one.reading = call;
    one.retired.clear();
    const done = (): void => {
      one.reading = undefined;
      if (one.again) {
        one.again = false;
        readAgain(one);
      }
    };
    const missed = (): void => {
      incomplete = true;
      tell();
      done();
    };
    call.then(
      (answer) => {
        if (one.over) {
          return;
        }
        let frames: SignalFrame[];
        try {
          frames = (answer?.frames ?? []).map(decodeFrame);
        } catch {
          missed();
          return;
        }
        const why = failureOf(frames);
        if (why === DENIED) {
          fail(why);
          return;
        }
        take(one, framesRows(frames), false);
        // A read that could not be made leaves what was dropped unread, and the session goes on.
        if (why !== undefined) {
          missed();
          return;
        }
        if (cut(frames)) {
          incomplete = true;
          soon();
        }
        done();
      },
      (cause: unknown) => {
        if (one.over) {
          return;
        }
        if (parseAppError(cause).code === 'FORBIDDEN') {
          fail(DENIED);
        } else {
          missed();
        }
      },
    );
  };

  const onPayload = (one: Attempt, payload: SessionPayload): void => {
    const why =
      payload.type === 'rows' || payload.type === 'answer' ? failureOf(payload.frames) : undefined;
    // Only a denial ends the session and takes what was shown.
    if (why === DENIED) {
      fail(why);
      return;
    }

    if (payload.type === 'rows') {
      if (why !== undefined || cut(payload.frames)) {
        incomplete = true;
        soon();
      }
      take(
        one,
        framesRows(payload.frames, (n) => payload.tables.subjects.get(n)),
        true,
      );
      if (payload.dropped.size > 0) {
        readAgain(one);
      }
    } else if (payload.type === 'answer' && why !== undefined) {
      // A watch that could not read keeps what it showed, and the next good answer takes its place.
      phase = 'error';
      error = why;
      tell();
    } else if (payload.type === 'answer') {
      // A watch answers a whole window: what it does not hold is gone.
      const before = new Map(shown());
      former = undefined;
      one.rows.clear();
      incomplete = cut(payload.frames);
      take(one, framesRows(payload.frames), true, before);
      for (const [rowKey, { row }] of before) {
        if (!one.rows.has(rowKey)) {
          claims.delete(row.id);
        }
      }
      phase = 'ready';
      error = undefined;
      tell();
    } else if (payload.event.kind === 'ready') {
      // What the session did not send again is no longer held.
      for (const [rowKey, { row }] of former ?? []) {
        if (!one.rows.has(rowKey)) {
          claims.delete(row.id);
        }
      }
      former = undefined;
      phase = 'ready';
      tell();
    } else if (payload.event.kind === 'retired') {
      const gone = new Set<string>();
      for (const n of payload.event.retired?.subjects ?? []) {
        const left = payload.tables.subjects.get(n);
        if (left !== undefined) {
          gone.add(subjectKey(left));
          if (one.reading !== undefined) {
            one.retired.add(subjectKey(left));
          }
        }
      }
      for (const rows of [one.rows, former ?? new Map<string, Held>()]) {
        for (const [rowKey, { of, row }] of rows) {
          if (gone.has(of)) {
            rows.delete(rowKey);
            claims.delete(row.id);
          }
        }
      }
      soon();
    }
  };

  const onState = (one: Attempt, state: SessionState): void => {
    if (state.status === 'failed') {
      fail(state.error.code === 'FORBIDDEN' ? DENIED : state.error);
    } else if (state.status === 'ended') {
      if (state.cause === 'completed') {
        // Nothing comes after the end: what a read is still out for stays unread.
        incomplete ||= one.reading !== undefined;
        former = undefined;
        phase = 'ended';
        tell();
        end(one);
      } else if (!one.streams && (state.cause === 'restarted' || state.cause === 'reconfigured')) {
        // The session makes a watch again by itself.
        one.rows.clear();
        former = undefined;
        claims.clear();
        phase = 'loading';
        error = state.error ?? ENDED[state.cause];
        tell();
      } else {
        fail(state.cause === 'denied' ? DENIED : (state.error ?? ENDED[state.cause]));
      }
    }
  };

  const open = (one: Attempt): void => {
    one.session = openSession({
      kind: one.streams ? 'live' : 'watch',
      request: () =>
        one.streams
          ? { subject, signal, since: 0, tail: 0, follow: true, previous: false }
          : {
              subjects: [subject],
              signals: [signal],
              window: { rows: { since: 0, until: 0, limit: WATCH_ROWS, order: 'newestFirst' } },
              intervalMs: WATCH_MS,
            },
      onPayload: (payload) => {
        if (!one.over) {
          onPayload(one, payload);
        }
      },
      onState: (state) => {
        if (!one.over) {
          onState(one, state);
        }
      },
    });
  };

  /** A new attempt, in a window that is seen. Whether the signal streams is what the catalog of the subject says of it, which each attempt asks. */
  const start = (): void => {
    phase = 'loading';
    error = undefined;
    incomplete = false;
    const one: Attempt = {
      rows: new Map(),
      retired: new Set(),
      over: false,
      streams: true,
      again: false,
    };
    attempt = one;
    tell();
    if (!seen) {
      return;
    }
    const declaring = Catalog(JSON.stringify({ subject }));
    one.declaring = declaring;
    declaring.then(
      (answer) => {
        if (!one.over) {
          one.streams = answer?.signals.find((claim) => claim.id === signal)?.stream !== false;
          open(one);
        }
      },
      (cause: unknown) => {
        if (!one.over) {
          fail(parseAppError(cause));
        }
      },
    );
  };

  /** Ends the attempt and starts another, which keeps what is shown until it has its own. */
  const restart = (): void => {
    if (attempt !== undefined) {
      former = shown();
      end(attempt);
    }
    start();
  };

  start();

  return {
    stop: () => {
      clearTimeout(timer);
      if (attempt !== undefined) {
        end(attempt);
      }
    },
    refresh: () => {
      if (phase === 'error' || phase === 'ended') {
        restart();
      }
    },
    seen: (next) => {
      seen = next;
      // One that is over stays over.
      if (attempt?.over !== true) {
        restart();
      }
    },
  };
}

const keyPrefix = 'events ';

/** Refuses a subject that names a resource or a part which is not there: it would be read as the whole connection. */
function named(subject: unknown): unknown {
  if (typeof subject === 'object' && subject !== null) {
    for (const member of ['reference', 'part']) {
      const said = Object.getOwnPropertyDescriptor(subject, member);
      if (said !== undefined && said.value === undefined) {
        throw new SignalRequestError('A subject names a resource or a part that is not there.');
      }
    }
  }
  return subject;
}

/**
 * The events of a subject. A page or a view of a plugin reads its own plugin's subjects, whatever the subject says.
 *
 * ```tsx
 * const { events, phase, error, incomplete, refresh } = useSignalEvents({ subject: { route: { connection } }, signal: 'alpha.events' });
 * return (
 *   <>
 *     {phase === 'error' && <Button onClick={refresh}>Read again</Button>}
 *     {incomplete && <Text tone="muted">Some events are not listed.</Text>}
 *     <EventList aria-label="Events" events={events} emptyText={phase === 'loading' ? 'Loading events.' : phase === 'error' ? (error?.detail ?? 'Events not read.') : 'No events.'} />
 *   </>
 * );
 * ```
 */
export function useSignalEvents(options: SignalEventsOptions): SignalEvents {
  const owner = useOwnerPluginId();
  let asked: Asked | undefined;
  let refused: AppError | undefined;
  if (own(options, 'enabled') !== false) {
    try {
      asked = {
        subject: admitSubject(named(own(options, 'subject')), owner),
        signal: admitSignals([own(options, 'signal')])[0] as string,
      };
    } catch (failed) {
      refused = refusalOf(failed);
    }
  }

  const key = asked === undefined ? undefined : `${keyPrefix}${JSON.stringify(asked)}`;
  const [snapshot, refresh] = useShared(key, key === undefined ? idle : loading, openEvents);
  return useMemo(
    () => ({
      phase: refused === undefined ? snapshot.phase : 'error',
      error: refused ?? snapshot.error,
      events: snapshot.events,
      incomplete: refused === undefined && snapshot.incomplete,
      refresh,
    }),
    [refused, snapshot, refresh],
  );
}
