/**
 * The life of one signal session of the window, a watch or a live session, as `backend/pkg/signals/desktop/doc.go` sets it out. It is the one place that decides the order payloads are applied in, when they are acknowledged, what an end means and
 * when a watch is made again; the hooks that read signals repeat none of it.
 *
 * A session subscribes to its topic and then calls. It applies payloads in the order of their numbers, so one that is fetched holds back those after it, and it acknowledges what it has taken in. Its consumer is told that values are no longer to be shown before
 * the host is called about it. A payload that cannot be read ends the session (cause `failed`), since a live frame says only what is new of the session's tables and what was lost of them cannot be said again; it is not opened again by itself.
 */

import { Events } from '@wailsio/runtime';
import { Ack, Close, Open, Watch } from '../bindings/github.com/omniviewdev/omniview/backend/pkg/signals/desktop/service';
import type { SessionSource } from '../bindings/github.com/omniviewdev/omniview/backend/pkg/signals/desktop/models';
import { parseAppError } from '../errors/parseAppError';
import type { AppError } from '../errors/types';
import { decodeFrame, type SignalFrame, type SignalSource, type SignalSubject } from './frame';
import { newSessionId, sweepSessions, topicOf } from './ids';

/** Why a session ended: the host's word, and `failed` also for one whose payloads the window could not read. */
export type EndCause = 'completed' | 'failed' | 'closed' | 'denied' | 'restarted' | 'reconfigured';

export type SessionState =
  | { readonly status: 'opening' | 'open' }
  /** Nothing more comes. For `denied` what was shown is to be dropped now; a watch that ended `restarted` or `reconfigured` is made again. */
  | { readonly status: 'ended'; readonly cause: EndCause; readonly error?: AppError }
  /** The call that opens the session failed. */
  | { readonly status: 'failed'; readonly error: AppError };

/** The entries of the subject and source tables that a live session has been told of and that are not retired. */
export interface SessionTables {
  readonly subjects: ReadonlyMap<number, SignalSubject>;
  readonly sources: ReadonlyMap<number, SignalSource>;
}

/** A report of a live session. Its texts are the source's own and untrusted. */
export interface SessionEvent {
  readonly kind: string;
  readonly source?: SessionSource;
  readonly sourceId?: string;
  readonly summary?: Readonly<Record<string, unknown>>;
  readonly retired?: { readonly subjects: readonly number[]; readonly sources: readonly number[] };
}

/** A frame of no data has no field to say which pair it answers: `noData` names it. */
export interface NoData {
  readonly frame: number;
  readonly subject: number;
  readonly signal: number;
}

export type SessionPayload =
  | { readonly seq: number; readonly type: 'answer'; readonly frames: readonly SignalFrame[]; readonly noData: readonly NoData[] }
  /** `dropped` counts, by the number of its source or subject, the lines and events that the window lost. */
  | { readonly seq: number; readonly type: 'rows'; readonly frames: readonly SignalFrame[]; readonly dropped: ReadonlyMap<number, number>; readonly tables: SessionTables }
  | { readonly seq: number; readonly type: 'event'; readonly event: SessionEvent; readonly tables: SessionTables };

export interface SessionOptions {
  readonly kind: 'watch' | 'live';
  /** The members of the request of `Watch` or `Open`, without the session and the transport. */
  readonly request: Readonly<Record<string, unknown>>;
  readonly transport?: 'inline' | 'fetch';
  readonly onPayload: (payload: SessionPayload) => void;
  readonly onState: (state: SessionState) => void;
}

export interface Session {
  /** Ends the session and leaves no listener, timer or call behind. */
  readonly close: () => void;
  /** Opens it again after it ended or failed. */
  readonly refresh: () => void;
}

const ackEveryMs = 250;
const firstWaitMs = 1000;
const longestWaitMs = 30_000;
// The host holds no more than this unacknowledged, so more waiting for a number that is not there is a lost payload.
const maxWaiting = 256;
// The bound of the tables of a session (`pkg/signals/stream_limits.go`).
const maxTableEntries = 16_384;

type Attempt = {
  readonly id: string;
  alive: boolean;
  settled: boolean;
  call: (Promise<unknown> & { cancel?: () => unknown }) | undefined;
  off: () => void;
  /** The key of a fetch session, which the call answers and a notice of a held payload may come before. */
  readonly key: Promise<string>;
  readonly giveKey: (key: string) => void;
  readonly waiting: Map<number, unknown>;
  next: number;
  draining: boolean;
  readonly subjects: Map<number, SignalSubject>;
  readonly sources: Map<number, SignalSource>;
  taken: number;
  acknowledged: number;
  ackTimer: ReturnType<typeof setTimeout> | undefined;
};

const unreadable = (): never => {
  throw new Error('signals: a payload that the window cannot read');
};
const record = (value: unknown): Readonly<Record<string, unknown>> => (typeof value === 'object' && value !== null && !Array.isArray(value) ? (value as Readonly<Record<string, unknown>>) : unreadable());
const array = (value: unknown): readonly unknown[] => (Array.isArray(value) ? value : unreadable());

/** The payload that a fetch session holds. The key goes in the header and nowhere else. */
async function fetchPayload(id: string, seq: number, key: string): Promise<unknown> {
  const response = await fetch(`/_/signals/${id}/${String(seq)}`, { headers: { 'X-Omniview-Signals-Key': key }, cache: 'no-store' });
  if (!response.ok) {
    throw new Error('signals: a held payload was not given');
  }

  return response.json() as Promise<unknown>;
}

export function openSession({ kind, request, transport, onPayload, onState }: SessionOptions): Session {
  let attempt: Attempt | undefined;
  let closed = false;
  let waitMs = firstWaitMs;
  let again: ReturnType<typeof setTimeout> | undefined;

  const leave = (of: Attempt): void => {
    of.alive = false;
    of.off();
    of.waiting.clear();
    clearTimeout(of.ackTimer);
  };

  /** Tells the host that the session is over: after its call has settled, since a cancellation can come too late to leave none. */
  const release = async (of: Attempt): Promise<void> => {
    const { call } = of;
    if (call === undefined) {
      return;
    }

    if (!of.settled) {
      call.cancel?.();
      await call.catch(() => undefined);
    }

    // NOT_FOUND says that there was none.
    await Close(of.id).catch(() => undefined);
  };

  const watchAgain = async (released: Promise<void>, of: Attempt): Promise<void> => {
    await released;
    if (!closed && attempt === of) {
      again = setTimeout(() => {
        void start(true);
      }, waitMs);
      waitMs = Math.min(waitMs * 2, longestWaitMs);
    }
  };

  const end = (of: Attempt, cause: EndCause, error?: AppError): void => {
    leave(of);
    onState(error === undefined ? { status: 'ended', cause } : { status: 'ended', cause, error });
    const released = release(of);
    if (kind === 'watch' && (cause === 'restarted' || cause === 'reconfigured')) {
      void watchAgain(released, of);
    }
  };

  const refused = (of: Attempt, cause: unknown, retrying: boolean): void => {
    const error = parseAppError(cause);
    if (error.code === 'FORBIDDEN') {
      end(of, 'denied', error);
    } else if (retrying && error.code === 'UNAVAILABLE') {
      // A plugin that is starting again ends the call that reaches it too soon: the wait goes on.
      end(of, 'restarted', error);
    } else {
      leave(of);
      onState({ status: 'failed', error });
      void release(of);
    }
  };

  const acknowledge = (of: Attempt): void => {
    if (of.ackTimer !== undefined || of.taken === of.acknowledged) {
      return;
    }

    of.acknowledged = of.taken;
    // A call that fails is of no matter: the next covers it.
    void Ack(of.id, of.taken).catch(() => undefined);
    // An answer of a watch is one at a time and the next waits for this; the lines of a live session are acknowledged at most every 250 ms.
    if (kind === 'live') {
      of.ackTimer = setTimeout(() => {
        of.ackTimer = undefined;
        acknowledge(of);
      }, ackEveryMs);
    }
  };

  /** The frames of a payload, whose new table entries join the session's. */
  const framesOf = (of: Attempt, value: unknown): readonly SignalFrame[] => {
    const frames = array(value).map(decodeFrame);
    for (const { meta } of frames) {
      for (const [n, subject] of meta.subjects) {
        of.subjects.set(n, subject);
      }

      for (const [n, source] of meta.sources) {
        of.sources.set(n, source);
      }
    }

    return of.subjects.size <= maxTableEntries && of.sources.size <= maxTableEntries ? frames : unreadable();
  };

  const read = (of: Attempt, seq: number, body: Readonly<Record<string, unknown>>): SessionPayload => {
    const tables = { subjects: of.subjects, sources: of.sources };
    if (body.type === 'answer') {
      return { seq, type: 'answer', frames: array(body.frames).map(decodeFrame), noData: array(body.noData) as readonly NoData[] };
    }

    if (body.type === 'rows') {
      const dropped = new Map(Object.entries(body.dropped === undefined ? {} : record(body.dropped)).map(([n, count]) => [Number(n), Number(count)]));
      return { seq, type: 'rows', frames: framesOf(of, body.frames), dropped, tables };
    }

    if (body.type !== 'event') {
      return unreadable();
    }

    const event = record(body.event) as unknown as SessionEvent;
    if (event.kind === 'retired') {
      for (const n of array(event.retired?.subjects)) {
        of.subjects.delete(Number(n));
      }

      for (const n of array(event.retired?.sources)) {
        of.sources.delete(Number(n));
      }
    }

    return { seq, type: 'event', event, tables };
  };

  const apply = (of: Attempt, given: unknown): void => {
    let payload: SessionPayload;
    try {
      const body = record(given);
      if (body.seq !== of.next) {
        unreadable();
      }

      payload = read(of, of.next, body);
    } catch {
      end(of, 'failed');
      return;
    }

    if (payload.type === 'event' && payload.event.kind === 'ended') {
      end(of, (payload.event as SessionEvent & { readonly cause: EndCause }).cause);
      return;
    }

    if (payload.type === 'answer') {
      waitMs = firstWaitMs;
    }

    onPayload(payload);
    of.taken = payload.seq;
    if (of.alive) {
      acknowledge(of);
    }
  };

  const drain = async (of: Attempt): Promise<void> => {
    if (of.draining) {
      return;
    }

    of.draining = true;
    while (of.alive && of.waiting.has(of.next)) {
      let body = of.waiting.get(of.next);
      if (body instanceof Promise) {
        try {
          body = await body;
        } catch {
          if (of.alive) {
            end(of, 'failed');
          }

          return;
        }
      }

      if (of.alive) {
        of.waiting.delete(of.next);
        apply(of, body);
        of.next += 1;
      }
    }

    of.draining = false;
  };

  const take = (of: Attempt, data: unknown): void => {
    if (!of.alive) {
      return;
    }

    let body: Readonly<Record<string, unknown>>;
    try {
      body = record(JSON.parse(String(data)));
    } catch {
      end(of, 'failed');
      return;
    }

    const { seq } = body;
    if (typeof seq !== 'number' || !Number.isSafeInteger(seq) || of.waiting.size >= maxWaiting) {
      end(of, 'failed');
      return;
    }

    if (seq < of.next) {
      return;
    }

    if (body.type === 'fetch') {
      const held = of.key.then(async (key) => fetchPayload(of.id, seq, key));
      // It is awaited in its turn, which a session that ends first never reaches.
      held.catch(() => undefined);
      of.waiting.set(seq, held);
    } else {
      of.waiting.set(seq, body);
    }

    void drain(of);
  };

  async function start(retrying: boolean): Promise<void> {
    const id = newSessionId();
    // An executor, not `Promise.withResolvers`: that is ES2024, and this package compiles against ES2020.
    let giveKey: Attempt['giveKey'] = () => undefined;
    const key = new Promise<string>((resolve) => {
      giveKey = resolve;
    });
    const of: Attempt = {
      id, alive: true, settled: false, call: undefined, off: () => undefined, key, giveKey, waiting: new Map(), next: 1, draining: false,
      subjects: new Map(), sources: new Map(), taken: 0, acknowledged: 0, ackTimer: undefined,
    };
    attempt = of;
    of.off = Events.On(topicOf(id), ({ data }: { data: unknown }) => {
      take(of, data);
    });
    onState({ status: 'opening' });
    await sweepSessions();
    if (!of.alive) {
      return;
    }

    const text = JSON.stringify({ ...request, session: id, ...(transport === 'fetch' ? { transport } : {}) });
    const call = kind === 'watch' ? Watch(text) : Open(text);
    of.call = call;
    try {
      const answered = await call;
      of.settled = true;
      if (of.alive) {
        of.giveKey(answered?.key ?? '');
        onState({ status: 'open' });
      }
    } catch (error) {
      of.settled = true;
      if (of.alive) {
        refused(of, error, retrying);
      }
    }
  }

  void start(false);

  return {
    close: () => {
      if (closed) {
        return;
      }

      closed = true;
      clearTimeout(again);
      if (attempt?.alive) {
        leave(attempt);
        void release(attempt);
      }
    },
    refresh: () => {
      if (!closed && attempt !== undefined && !attempt.alive) {
        clearTimeout(again);
        waitMs = firstWaitMs;
        void start(false);
      }
    },
  };
}
