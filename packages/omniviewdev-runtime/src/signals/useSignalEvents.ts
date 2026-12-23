/**
 * `useSignalEvents`: the events of a subject, or of a connection alone, as rows that are kept by their ids. A signal that streams is a live session (`session.ts`), followed; one that does not is a watch of a window of rows. A session that dropped events is
 * read once for what it lost, and drops that come while it is read cause one read more. Equal readers share one of these (`store.ts`).
 *
 * What was shown goes when access ends: a session that is denied, or that ends for anything but its own completion, takes its rows with it, as the host says so and before anything is drawn of it.
 */

import { useMemo } from 'react';
import type { Severity } from '@omniviewdev/kit';
import { Catalog, Read } from '../bindings/github.com/omniviewdev/omniview/backend/pkg/signals/desktop/service';
import { parseAppError } from '../errors/parseAppError';
import type { AppError } from '../errors/types';
import { useOwnerPluginId } from '../hooks/boundPlugin';
import { decodeFrame, type SignalFrame, type SignalSubject } from './frame';
import { admitSignals, admitSubject, own, refusalOf, subjectKey, type AdmittedSubject, type SignalSubjectRequest } from './request';
import { openSession, type EndCause, type Session, type SessionPayload, type SessionState } from './session';
import { documentSeen, useShared, type Running } from './store';

export interface SignalEventsOptions {
  /** A resource, or a connection alone. */
  readonly subject: SignalSubjectRequest;
  /** The id of an events signal, as the catalog of the subject lists it. */
  readonly signal: string;
  readonly enabled?: boolean | undefined;
}

/** One event, as a list draws it (the kit's `EventList` takes it as it is). Its texts are the source's own: untrusted, shown as text. */
export interface SignalEventRow {
  readonly id: string;
  /** When it last happened, in ms since the epoch. */
  readonly at: number;
  readonly severity: Severity;
  readonly reason: string;
  readonly message: string;
  /** How often it happened, where the source says. */
  readonly count?: number | undefined;
  /** What it is about: the name of the resource, or of its part. */
  readonly subject?: string | undefined;
}

export interface SignalEvents {
  /** `ready` once the host has sent every event that it holds; `ended` when the source ended by itself; `error` when nothing more comes and why is `error`. */
  readonly phase: 'idle' | 'loading' | 'ready' | 'ended' | 'error';
  readonly error: AppError | undefined;
  /** Newest first. At most 30,000: the oldest go. */
  readonly events: readonly SignalEventRow[];
  /** Opens again after it ended or failed. */
  readonly refresh: () => void;
}

export const maxEventRows = 30_000;
const PUBLISH_MS = 50;
const READ_ROWS = 5000;
const WATCH_ROWS = 500;
const WATCH_MS = 30_000;
const SEVERITY_BY_CODE: readonly Severity[] = ['trace', 'debug', 'info', 'warning', 'error', 'fatal'];
const NO_EVENTS: readonly SignalEventRow[] = [];

interface Snapshot {
  readonly phase: SignalEvents['phase'];
  readonly error: AppError | undefined;
  readonly events: readonly SignalEventRow[];
}

const idle: Snapshot = { phase: 'idle', error: undefined, events: NO_EVENTS };
const loading: Snapshot = { phase: 'loading', error: undefined, events: NO_EVENTS };

interface Asked {
  readonly subject: AdmittedSubject;
  readonly signal: string;
}

interface Held {
  readonly row: SignalEventRow;
  /** What it is about, for a retirement. */
  readonly of: string;
}

const endedError = (cause: EndCause): AppError => ({
  type: 'omniview:signals/ended',
  title: 'Events not read',
  status: cause === 'denied' ? 403 : 500,
  detail: cause === 'denied' ? 'Access to these events has ended.' : 'The host stopped reading these events.',
  code: cause === 'denied' ? 'FORBIDDEN' : 'UNAVAILABLE',
});

const nameOf = (subject: SignalSubject | undefined): string | undefined => subject?.part?.name ?? subject?.reference?.address.id;

/** The rows of a frame of events, newest version of an id last. */
function rowsOf(frame: SignalFrame, subjectAt: (n: number) => SignalSubject | undefined): Held[] {
  if (frame.kind !== 'events') {
    return [];
  }
  const [time, last, severity, reason, message, subject, count, id] = ['time', 'last', 'severity', 'reason', 'message', 'subject', 'count', 'id'].map((name) => frame.field(name));
  const rows: Held[] = [];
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
        severity: (typeof code === 'number' ? SEVERITY_BY_CODE[code - 1] : undefined) ?? 'info',
        reason: said,
        message: text,
        ...(typeof times === 'number' ? { count: times } : {}),
        ...(name === undefined ? {} : { subject: name }),
      },
      of: about === undefined ? '' : subjectKey(about, false),
    });
  }
  return rows;
}

function openEvents(key: string, publish: (snapshot: Snapshot) => void): Running {
  const { subject, signal } = JSON.parse(key.slice(keyPrefix.length)) as Asked;
  const held = new Map<string, Held>();
  let phase: SignalEvents['phase'] = 'loading';
  let error: AppError | undefined;
  let stopped = false;
  // Counts the ends: a read that was asked before one is not taken after it.
  let life = 0;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let session: Session | undefined;
  let reading: ReturnType<typeof Read> | undefined;
  let again = false;
  let seen = documentSeen();

  const tell = (): void => {
    clearTimeout(timer);
    timer = undefined;
    const events = [...held.values()].map(({ row }) => row).sort((a, b) => b.at - a.at);
    for (const gone of events.splice(maxEventRows)) {
      held.delete(gone.id);
    }
    publish({ phase, error, events });
  };
  const soon = (): void => {
    timer ??= setTimeout(tell, PUBLISH_MS);
  };
  const say = (next: SignalEvents['phase'], why?: AppError): void => {
    phase = next;
    error = why;
    tell();
  };
  const drop = (): void => {
    life++;
    again = false;
    void reading?.cancel();
    reading = undefined;
    held.clear();
  };

  /** Takes the rows in: a version that is older than what is held changes nothing. */
  const take = (rows: readonly Held[]): void => {
    for (const next of rows) {
      const was = held.get(next.row.id);
      if (was === undefined || next.row.at >= was.row.at) {
        held.set(next.row.id, next);
      }
    }
    // Far past the cap the oldest are let go of at once, so that a burst holds no more.
    if (held.size > maxEventRows * 2) {
      tell();
    } else if (rows.length > 0) {
      soon();
    }
  };

  const readAgain = (): void => {
    if (reading !== undefined) {
      again = true;
      return;
    }
    const mine = life;
    const call = Read(JSON.stringify({ subjects: [subject], signals: [signal], window: { rows: { since: 0, until: 0, limit: READ_ROWS, order: 'newestFirst' } } }));
    reading = call;
    const done = (): void => {
      if (mine !== life) {
        return;
      }
      reading = undefined;
      if (again) {
        again = false;
        readAgain();
      }
    };
    call.then(
      (answer) => {
        if (mine === life) {
          const frames = (answer?.frames ?? []).map(decodeFrame);
          take(frames.flatMap((frame) => rowsOf(frame, (n) => frame.meta.subjects.get(n))));
        }
        done();
      },
      done,
    );
  };

  const onPayload = (payload: SessionPayload): void => {
    if (payload.type === 'rows') {
      take(payload.frames.flatMap((frame) => rowsOf(frame, (n) => payload.tables.subjects.get(n))));
      if (payload.dropped.size > 0) {
        readAgain();
      }
    } else if (payload.type === 'answer') {
      // A watch answers a whole window: what it does not hold is gone.
      held.clear();
      take(payload.frames.flatMap((frame) => rowsOf(frame, (n) => frame.meta.subjects.get(n))));
      say('ready');
    } else if (payload.event.kind === 'ready') {
      say('ready');
    } else if (payload.event.kind === 'retired') {
      const gone = new Set((payload.event.retired?.subjects ?? []).flatMap((n) => {
        const left = payload.tables.subjects.get(n);
        return left === undefined ? [] : [subjectKey(left, false)];
      }));
      for (const [id, { of }] of held) {
        if (gone.has(of)) {
          held.delete(id);
        }
      }
      soon();
    }
  };

  const onState = (state: SessionState): void => {
    if (state.status === 'opening') {
      if (phase === 'error' || phase === 'ended') {
        say('loading');
      }
    } else if (state.status === 'failed') {
      drop();
      say('error', state.error);
    } else if (state.status === 'ended') {
      if (state.cause === 'completed') {
        say('ended');
      } else {
        drop();
        say(state.cause === 'restarted' || state.cause === 'reconfigured' ? 'loading' : 'error', state.error ?? endedError(state.cause));
      }
    }
  };

  const open = (streams: boolean): void => {
    session = openSession({
      kind: streams ? 'live' : 'watch',
      held: !seen,
      request: () => (streams
        ? { subject, signal, since: 0, tail: 0, follow: true, previous: false }
        : { subjects: [subject], signals: [signal], window: { rows: { since: 0, until: 0, limit: WATCH_ROWS, order: 'newestFirst' } }, intervalMs: WATCH_MS }),
      onPayload,
      onState,
    });
  };

  // Whether the signal streams is what the catalog of the subject says of it.
  const declaring = Catalog(JSON.stringify({ subject }));
  declaring.then(
    (answer) => {
      if (!stopped) {
        open(answer?.signals.find((claim) => claim.id === signal)?.stream !== false);
      }
    },
    (cause: unknown) => {
      if (!stopped) {
        say('error', parseAppError(cause));
      }
    },
  );

  return {
    stop: () => {
      stopped = true;
      clearTimeout(timer);
      void declaring.cancel?.();
      drop();
      session?.close();
    },
    refresh: () => {
      session?.refresh();
    },
    seen: (next) => {
      seen = next;
      session?.hold(!next);
    },
  };
}

const keyPrefix = 'events ';

/** The events of a subject. A page or a view of a plugin reads its own plugin's subjects, whatever the subject says. */
export function useSignalEvents(options: SignalEventsOptions): SignalEvents {
  const owner = useOwnerPluginId();
  let asked: Asked | undefined;
  let refused: AppError | undefined;
  if (own(options, 'enabled') !== false) {
    try {
      asked = { subject: admitSubject(own(options, 'subject'), owner), signal: admitSignals([own(options, 'signal')])[0] as string };
    } catch (failure) {
      refused = refusalOf(failure);
    }
  }

  const key = asked === undefined ? undefined : `${keyPrefix}${JSON.stringify(asked)}`;
  const [snapshot, refresh] = useShared(key, key === undefined ? idle : loading, openEvents);
  return useMemo(() => ({
    phase: refused === undefined ? snapshot.phase : 'error',
    error: refused ?? snapshot.error,
    events: snapshot.events,
    refresh,
  }), [refused, snapshot, refresh]);
}
