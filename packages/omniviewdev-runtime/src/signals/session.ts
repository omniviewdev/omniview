/**
 * The life of one signal session of the window, a watch or a live session, as `backend/pkg/signals/desktop/doc.go` sets it out. It is the one place that decides the order payloads are applied in, when they are acknowledged, what an end means and
 * when a watch is made again; the hooks that read signals repeat none of it.
 *
 * A session is one attempt after another, never two at once: each takes a new id, subscribes to its topic, calls, applies what is sent in the order of its numbers once the call has answered, ends, and is released, and only then is the next made.
 * A call is never cancelled: a cancellation rejects at once while the host may still make the session. An attempt is released when the host has been told to close it after its call had answered.
 *
 * The consumer is told that values are no longer to be shown before the host is called about it. A payload that cannot be read ends the session (cause `failed`), since a live frame says only what is new of the session's tables and what was lost
 * of them cannot be said again; it is not opened again by itself. An attempt that may have lost a payload (a number that stays missing, an acknowledgement that the host does not take, the events connection that came back) ends too: a watch is
 * then made again, and a live session of events says that it ended. A log is held by the host, so its next attempt reads on where the last one stopped (`resume`), and the consumer is told nothing of it.
 */

import { Events } from '@wailsio/runtime';
import {
  Ack,
  Close,
  Open,
  OpenLog,
  Watch,
} from '../bindings/github.com/omniviewdev/omniview/backend/pkg/signals/desktop/service';
import type { SessionSource } from '../bindings/github.com/omniviewdev/omniview/backend/pkg/signals/desktop/models';
import { parseAppError } from '../errors/parseAppError';
import type { AppError } from '../errors/types';
import { onEventsReconnect } from '../eventsReconnect';
import { decodeFrame, type SignalFrame, type SignalSource, type SignalSubject } from './frame';
import {
  closeSession,
  firstWaitMs,
  longestWaitMs,
  newSessionId,
  sweepSessions,
  topicOf,
} from './ids';

const endCauses = ['completed', 'failed', 'closed', 'denied', 'restarted', 'reconfigured'] as const;

/** Why a session ended: the host's word, and `failed` also for one whose payloads the window could not read. */
export type EndCause = (typeof endCauses)[number];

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
  | {
      readonly seq: number;
      readonly type: 'answer';
      readonly frames: readonly SignalFrame[];
      readonly noData: readonly NoData[];
    }
  /** `dropped` counts, by the number of its subject, the events that the window lost. */
  | {
      readonly seq: number;
      readonly type: 'rows';
      readonly frames: readonly SignalFrame[];
      readonly dropped: ReadonlyMap<number, number>;
      readonly tables: SessionTables;
    }
  | {
      readonly seq: number;
      readonly type: 'event';
      readonly event: SessionEvent;
      readonly tables: SessionTables;
    };

/** The next lines of a log and how it stands, as the host wrote them (`backend/pkg/signals/desktop/log_reader.go`): src/signals/logLines.ts reads them. Each may be left out. */
export interface LogPayload {
  readonly seq: number;
  readonly type: 'log';
  readonly state?: unknown;
  readonly late?: unknown;
  readonly lines?: unknown;
}

export interface SessionOptions {
  readonly kind: 'watch' | 'live' | 'log';
  /** The members of the request of `Watch`, `Open` or `OpenLog`, without the session and the transport. Asked at each attempt, so that a range of time is that of the attempt. `from` is the session whose log the attempt reads on. */
  readonly request: (from?: string) => Readonly<Record<string, unknown>>;
  /** The session of a page before this one whose log the first attempt reads on. */
  readonly resume?: string | undefined;
  /** Whether the consumer of a log takes in more lines. While it does not, nothing is acknowledged, so the host keeps what comes: `Session.more` says when it does again. */
  readonly hasRoom?: () => boolean;
  readonly transport?: 'inline' | 'fetch';
  readonly onPayload: (payload: SessionPayload) => void;
  /** Takes the payloads of a log, which `onPayload` is not given. */
  readonly onLog?: (payload: LogPayload) => void;
  readonly onState: (state: SessionState) => void;
  /** Runs `lost` once a missing number has been waited for long enough, unless the answered function is called first. */
  readonly gapClock?: (lost: () => void) => () => void;
  /** Held from the start (`Session.hold`): nothing is called until it is let go. */
  readonly held?: boolean;
}

export interface Session {
  /** Ends the session and leaves no listener, timer or fetch behind. */
  readonly close: () => void;
  /** The id of the attempt that runs, or ran last: what the calls of a live session's catalog name. */
  readonly id: () => string;
  /** Settles when the host holds nothing of the last attempt, which `close` alone does not wait for. */
  readonly released: () => Promise<void>;
  /** The consumer of a log has room again (`SessionOptions.hasRoom`). */
  readonly more: () => void;
  /** Opens it again after it ended or failed, as soon as the last attempt is released. */
  readonly refresh: () => void;
  /**
   * While held, the session has nothing open: the attempt that runs is ended without a word to the consumer. Let go, it is made again once that one is released. A session that had ended for good stays so.
   */
  readonly hold: (held: boolean) => void;
}

const ackEveryMs = 250;
const gapMs = 5000;
// How often an acknowledgement of a live session is sent again before the session is given up.
const ackRetries = 5;
// The host holds no more than this unacknowledged.
const maxWaiting = 256;
// What a live session holds of what is sent before `Open` answers: rows, characters of payloads and reports (docs/ui-next/optimisations.md, MNR-L5).
const maxEarlyRows = 10_000;
const maxEarlyText = 8 * 1024 * 1024;
const maxEarlyReports = 100;
// The bound of the tables of a session (`pkg/signals/stream_limits.go`).
const maxTableEntries = 16_384;
// The refusals that asking again cannot change. Any other can be that of a plugin which is starting again.
const lastingRefusals: ReadonlySet<string> = new Set([
  'INVALID_REQUEST',
  'UNSUPPORTED',
  'RESOURCE_LIMIT',
]);

interface Attempt {
  readonly id: string;
  /** Ends it without a word to the consumer. */
  readonly end: () => void;
  readonly acknowledge: () => void;
  /** The session that the host still holds of a log that is to be read on, once `released` has answered so. */
  readonly left: () => string | undefined;
  readonly isOver: () => boolean;
  /** Answers, when it is over and the host holds nothing of it, whether it is to be made again by itself. */
  readonly released: Promise<boolean>;
}

const unreadable = (): never => {
  throw new Error('signals: a payload that the window cannot read');
};
const record = (value: unknown): Readonly<Record<string, unknown>> =>
  typeof value === 'object' && value !== null && !Array.isArray(value)
    ? (value as Readonly<Record<string, unknown>>)
    : unreadable();
const array = (value: unknown): readonly unknown[] => (Array.isArray(value) ? value : unreadable());

/** A denial is acted on as it arrives, whatever its number and whether the call has answered. */
const isDenial = ({ type, event }: Readonly<Record<string, unknown>>): boolean => {
  const said = event as { readonly kind?: unknown; readonly cause?: unknown } | null | undefined;
  return type === 'event' && said?.kind === 'ended' && said.cause === 'denied';
};

type Body = Readonly<Record<string, unknown>>;

const rowsOf = (frame: unknown): number => {
  const count = (frame as { readonly r?: unknown } | null)?.r;
  return typeof count === 'number' && count > 0 ? count : 0;
};

/** A payload of rows without its rows: the entries of its tables stay, and what left is counted by the subject of each row, beside what the host had dropped. */
function withoutRows(body: Body): Body {
  const dropped = new Map(
    Object.entries(
      (typeof body.dropped === 'object' && body.dropped !== null ? body.dropped : {}) as Readonly<
        Record<string, number>
      >,
    ),
  );
  const frames = (body.frames as readonly unknown[]).map((frame) => {
    if (rowsOf(frame) === 0) {
      return frame;
    }

    const { f: fields } = frame as { readonly f?: unknown };
    const of = Array.isArray(fields)
      ? (fields as ReadonlyArray<{ readonly t?: unknown; readonly v?: unknown }>).find(
          (field) => field?.t === 'subject',
        )?.v
      : undefined;
    for (const n of Array.isArray(of) ? of : []) {
      dropped.set(String(n), (dropped.get(String(n)) ?? 0) + 1);
    }

    return { ...(frame as object), r: 0, f: [] };
  });
  return { ...body, frames, dropped: Object.fromEntries(dropped) };
}

/** What a later report says again: the summary, or the state of one source. Undefined for a report that no later one replaces. */
function saidAgainBy(body: Body): string | undefined {
  const event = body.event as
    | { readonly kind?: unknown; readonly source?: { readonly id?: unknown } }
    | null
    | undefined;
  if (event?.kind === 'summary') {
    return 'summary';
  }

  return event?.kind === 'source' ? `source ${String(event.source?.id)}` : undefined;
}

/**
 * Holds what waits for the answer within its bounds, letting go of the oldest first and of no more than is over. A report goes only when a later one says it again, and the newest payload of rows stays whole, whatever it holds.
 * `sizes` are the characters of each, by its number.
 */
function boundEarly(waiting: Map<number, unknown>, sizes: Map<number, number>): void {
  let rows = 0;
  let text = 0;
  let reports = 0;
  const held: Array<readonly [seq: number, body: Body, rows: number]> = [];
  for (const [seq, value] of waiting) {
    if (value instanceof Promise) {
      continue;
    }

    const body = value as Body;
    const count =
      body.type === 'rows' && Array.isArray(body.frames)
        ? body.frames.reduce((sum: number, frame) => sum + rowsOf(frame), 0)
        : 0;
    rows += count;
    text += sizes.get(seq) ?? 0;
    // One that was let go of is not held, and is counted no more.
    reports +=
      body.type === 'event' &&
      (body.event as { readonly kind?: unknown } | null)?.kind !== 'superseded'
        ? 1
        : 0;
    held.push([seq, body, count]);
  }

  held.sort(([a], [b]) => a - b);
  const newestRows = held.findLast(([, , count]) => count > 0)?.[0];
  const saidLater = new Set<string>();
  const replaced = new Set<number>();
  for (let at = held.length - 1; at >= 0; at -= 1) {
    const [seq, body] = held[at]!;
    const key = body.type === 'event' ? saidAgainBy(body) : undefined;
    if (key !== undefined) {
      if (saidLater.has(key)) {
        replaced.add(seq);
      }

      saidLater.add(key);
    }
  }

  for (const [seq, body, count] of held) {
    if (count > 0 && seq !== newestRows && (rows > maxEarlyRows || text > maxEarlyText)) {
      rows -= count;
      text -= sizes.get(seq) ?? 0;
      sizes.delete(seq);
      waiting.set(seq, withoutRows(body));
    } else if (reports > maxEarlyReports && replaced.has(seq)) {
      reports -= 1;
      // Its number stays, so that nothing looks lost: a report of no kind says nothing.
      waiting.set(seq, { seq, type: 'event', event: { kind: 'superseded' } });
    }
  }
}

const after = (lost: () => void): (() => void) => {
  const timer = setTimeout(lost, gapMs);
  return () => {
    clearTimeout(timer);
  };
};

/** The payload that a fetch session holds. The key goes in the header and nowhere else. */
async function fetchPayload(
  id: string,
  seq: number,
  key: string,
  signal: AbortSignal,
): Promise<unknown> {
  const response = await fetch(`/_/signals/${id}/${String(seq)}`, {
    headers: { 'X-Omniview-Signals-Key': key },
    cache: 'no-store',
    signal,
  });
  if (!response.ok) {
    throw new Error('signals: a held payload was not given');
  }

  return response.json() as Promise<unknown>;
}

function startAttempt(
  {
    kind,
    request,
    transport,
    hasRoom = () => true,
    onPayload,
    onLog,
    onState,
    gapClock = after,
  }: SessionOptions,
  retrying: boolean,
  from: string | undefined,
  gotAnswer: () => void,
): Attempt {
  const id = newSessionId();
  const over = new AbortController();
  let call: Promise<{ key: string } | null> | undefined;
  let settled = false;
  let answered = false;
  // The session that the host holds of a log: the one that is read on until the call has answered, and then this one.
  let left = from;
  // An executor, not `Promise.withResolvers`: that is ES2024, and this package compiles against ES2020.
  let giveKey: (key: string) => void = () => undefined;
  const key = new Promise<string>((resolve) => {
    giveKey = resolve;
  });
  let giveReleased: (again: Promise<boolean>) => void = () => undefined;
  const released = new Promise<boolean>((resolve) => {
    giveReleased = resolve;
  });

  const waiting = new Map<number, unknown>();
  const sizes = new Map<number, number>();
  let next = 1;
  let draining = false;
  const subjects = new Map<number, SignalSubject>();
  const sources = new Map<number, SignalSource>();
  let taken = 0;
  let acknowledged = 0;
  let ackFailures = 0;
  let ackTimer: ReturnType<typeof setTimeout> | undefined;
  let forgetGap: (() => void) | undefined;
  let off: () => void = () => undefined;
  let offReconnect: () => void = () => undefined;

  /** Tells the host that the session is over, but for a log that the next attempt reads on. A call that has not answered may still make it, so it is told again after the answer. NOT_FOUND says that there was none. */
  const release = async (again: boolean): Promise<boolean> => {
    if (again && kind === 'log') {
      return again;
    }

    if (left !== undefined && left !== id) {
      await closeSession(left);
    }

    if (call !== undefined) {
      if (!settled) {
        // Whatever this one says, the host is told again once the call has answered.
        const first = Close(id).catch(() => undefined);
        await call.then(
          () => undefined,
          () => undefined,
        );
        await first;
      }

      await closeSession(id);
    }

    return again;
  };

  const noGap = (): void => {
    forgetGap?.();
    forgetGap = undefined;
  };

  const tell = (state: SessionState): void => {
    try {
      onState(state);
    } catch {
      console.error('A consumer of a signal session failed');
      fail();
    }
  };

  const end = (state?: SessionState, again = false): void => {
    if (over.signal.aborted) {
      return;
    }

    over.abort();
    off();
    offReconnect();
    waiting.clear();
    clearTimeout(ackTimer);
    noGap();
    if (state !== undefined) {
      tell(state);
    }

    giveReleased(release(again));
  };

  function fail(): void {
    end({ status: 'ended', cause: 'failed' });
  }

  const lost = (): void => {
    if (kind === 'log') {
      end(undefined, true);
      return;
    }

    end({ status: 'ended', cause: kind === 'watch' ? 'restarted' : 'failed' }, kind === 'watch');
  };

  const refused = (cause: unknown): void => {
    const error = parseAppError(cause);
    if (error.code === 'FORBIDDEN') {
      end({ status: 'ended', cause: 'denied', error });
    } else if (kind !== 'log' && retrying && !lastingRefusals.has(error.code ?? '')) {
      end({ status: 'ended', cause: 'restarted', error }, true);
    } else {
      end({ status: 'failed', error });
    }
  };

  const acknowledge = (): void => {
    if (ackTimer !== undefined || taken === acknowledged || !hasRoom()) {
      return;
    }

    acknowledged = taken;
    // A watch sends nothing more until this is taken. A live session stops too once it is owed its fill, so that no later number would cover this one: it is sent again, after a longer wait each time.
    void Ack(id, taken).then(
      () => {
        ackFailures = 0;
      },
      (error: unknown) => {
        if (over.signal.aborted) {
          return;
        }

        ackFailures += 1;
        if (
          kind === 'watch' ||
          ackFailures > ackRetries ||
          parseAppError(error).code === 'NOT_FOUND'
        ) {
          lost();
          return;
        }

        clearTimeout(ackTimer);
        ackTimer = setTimeout(
          () => {
            ackTimer = undefined;
            acknowledged = 0;
            acknowledge();
          },
          Math.min(firstWaitMs * 2 ** (ackFailures - 1), longestWaitMs),
        );
      },
    );
    // An answer of a watch is one at a time and the next waits for this; the rows of a live session and the lines of a log are acknowledged at most every 250 ms.
    if (kind !== 'watch') {
      ackTimer = setTimeout(() => {
        ackTimer = undefined;
        acknowledge();
      }, ackEveryMs);
    }
  };

  /** The frames of a payload, whose new table entries join the session's. */
  const framesOf = (value: unknown): readonly SignalFrame[] => {
    const frames = array(value).map(decodeFrame);
    for (const { meta } of frames) {
      for (const [n, subject] of meta.subjects) {
        subjects.set(n, subject);
      }

      for (const [n, source] of meta.sources) {
        sources.set(n, source);
      }
    }

    return subjects.size <= maxTableEntries && sources.size <= maxTableEntries
      ? frames
      : unreadable();
  };

  const read = (body: Readonly<Record<string, unknown>>): SessionPayload | LogPayload => {
    const tables = { subjects, sources };
    if (body.seq !== next) {
      return unreadable();
    }

    if (body.type === 'answer') {
      return {
        seq: next,
        type: 'answer',
        frames: array(body.frames).map(decodeFrame),
        noData: array(body.noData) as readonly NoData[],
      };
    }

    if (body.type === 'rows') {
      const dropped = new Map(
        Object.entries(body.dropped === undefined ? {} : record(body.dropped)).map(([n, count]) => [
          Number(n),
          Number(count),
        ]),
      );
      return { seq: next, type: 'rows', frames: framesOf(body.frames), dropped, tables };
    }

    if (body.type === 'log' && kind === 'log') {
      return body as unknown as LogPayload;
    }

    if (body.type !== 'event') {
      return unreadable();
    }

    const event = record(body.event) as unknown as SessionEvent & { readonly cause?: EndCause };
    if (event.kind === 'retired') {
      array(event.retired?.subjects);
      array(event.retired?.sources);
    } else if (event.kind === 'ended' && !endCauses.includes(event.cause as EndCause)) {
      return unreadable();
    }

    return { seq: next, type: 'event', event, tables };
  };

  const apply = (given: unknown): void => {
    let payload: SessionPayload | LogPayload;
    try {
      payload = read(record(given));
    } catch {
      fail();
      return;
    }

    if (payload.type === 'event' && payload.event.kind === 'ended') {
      const { cause } = payload.event as SessionEvent & { readonly cause: EndCause };
      end(
        { status: 'ended', cause },
        kind === 'watch' && (cause === 'restarted' || cause === 'reconfigured'),
      );
      return;
    }

    if (payload.type === 'answer' || payload.type === 'log') {
      gotAnswer();
    }

    try {
      if (payload.type === 'log') {
        onLog?.(payload);
      } else {
        onPayload(payload);
      }
    } catch {
      console.error('A consumer of a signal session failed');
      fail();
      return;
    }

    // What is retired goes after the consumer has heard of it, which may look it up to say what left.
    if (payload.type === 'event' && payload.event.kind === 'retired') {
      for (const n of payload.event.retired?.subjects ?? []) {
        subjects.delete(n);
      }

      for (const n of payload.event.retired?.sources ?? []) {
        sources.delete(n);
      }
    }

    taken = payload.seq;
    if (!over.signal.aborted) {
      acknowledge();
    }
  };

  /** A number that is not there while later ones wait is a lost payload, unless it comes soon. One that is being fetched is there. */
  const watchGap = (): void => {
    if (over.signal.aborted || !answered || waiting.size === 0 || waiting.has(next)) {
      noGap();
    } else {
      forgetGap ??= gapClock(lost);
    }
  };

  const drain = async (): Promise<void> => {
    if (draining || !answered) {
      return;
    }

    draining = true;
    while (!over.signal.aborted && waiting.has(next)) {
      let body = waiting.get(next);
      if (body instanceof Promise) {
        try {
          body = await body;
        } catch {
          // The payload is gone: a watch is made again, a log is read on, and a live session cannot have what it held said again.
          lost();
          return;
        }
      }

      if (!over.signal.aborted) {
        waiting.delete(next);
        noGap();
        apply(body);
        next += 1;
      }
    }

    draining = false;
    watchGap();
  };

  const take = (data: unknown): void => {
    if (over.signal.aborted) {
      return;
    }

    let body: Readonly<Record<string, unknown>>;
    try {
      body = record(JSON.parse(String(data)));
    } catch {
      fail();
      return;
    }

    if (isDenial(body)) {
      end({ status: 'ended', cause: 'denied' });
      return;
    }

    const { seq } = body;
    if (typeof seq !== 'number' || !Number.isSafeInteger(seq) || waiting.size >= maxWaiting) {
      fail();
      return;
    }

    if (seq < next) {
      return;
    }

    if (body.type === 'fetch') {
      const held = key.then(async (given) => {
        over.signal.throwIfAborted();
        return fetchPayload(id, seq, given, over.signal);
      });
      // It is awaited in its turn, which a session that ends first never reaches.
      held.catch(() => undefined);
      waiting.set(seq, held);
    } else {
      waiting.set(seq, body);
      if (!answered && kind === 'live') {
        sizes.set(seq, String(data).length);
        boundEarly(waiting, sizes);
      }
    }

    void drain();
    watchGap();
  };

  const run = async (): Promise<void> => {
    await sweepSessions();
    if (over.signal.aborted) {
      return;
    }

    try {
      const text = JSON.stringify({
        ...request(from),
        session: id,
        ...(transport === 'fetch' ? { transport } : {}),
      });
      // Asking for the request is the caller's code, which may have closed the session.
      if (over.signal.aborted) {
        return;
      }

      call = (kind === 'watch' ? Watch : kind === 'log' ? OpenLog : Open)(text);
      const opened = await call;
      settled = true;
      left = kind === 'log' ? id : undefined;
      if (!over.signal.aborted) {
        answered = true;
        giveKey(opened?.key ?? '');
        tell({ status: 'open' });
        void drain();
        watchGap();
      }
    } catch (error) {
      settled = true;
      refused(error);
    }
  };

  off = Events.On(topicOf(id), ({ data }: { data: unknown }) => {
    take(data);
  });
  offReconnect = onEventsReconnect(() => {
    // The page's first connection is told here too. A live session that has been sent nothing has lost nothing that a later number would not show; a watch is made again either way, since a lost first answer has nothing behind it.
    if (kind === 'watch' || taken > 0) {
      lost();
    }
  });
  tell({ status: 'opening' });
  void run();

  return {
    id,
    end: () => end(),
    acknowledge: () => {
      if (!over.signal.aborted) {
        acknowledge();
      }
    },
    left: () => left,
    isOver: () => over.signal.aborted,
    released,
  };
}

export function openSession(options: SessionOptions): Session {
  let closed = false;
  let attempt: Attempt | undefined;
  let waitMs = firstWaitMs;
  // Set by `refresh`: the next attempt is not waited for.
  let asked = false;
  let wake: (() => void) | undefined;
  let held = options.held === true;
  let letGo: (() => void) | undefined;
  // Set where the attempt that runs was ended by a hold, and not by anything of its own.
  let cut = false;
  let left = options.resume;
  // Set once a watch has had an answer: what is refused after that can be a plugin that is down.
  let answered = false;

  /** Waits until `wake` is called, or for `ms` where it is given. */
  const pause = async (ms: number | undefined): Promise<void> =>
    new Promise((resolve) => {
      const timer = ms === undefined ? undefined : setTimeout(() => wake?.(), ms);
      wake = () => {
        wake = undefined;
        clearTimeout(timer);
        resolve();
      };
    });

  const live = async (): Promise<void> => {
    let retrying = false;
    while (!closed) {
      while (held && !closed) {
        await new Promise<void>((resolve) => {
          letGo = resolve;
        });
      }

      if (closed) {
        return;
      }

      asked = false;
      attempt = startAttempt(options, retrying, left, () => {
        waitMs = firstWaitMs;
        answered = true;
      });
      // The consumer is told of `opening` before the attempt is held here, and may close or hold in answer.
      if (closed) {
        attempt.end();
      } else if (held) {
        cut = true;
        attempt.end();
      }

      const again = await attempt.released;
      left = again ? attempt.left() : undefined;
      if (cut) {
        // The next one is what the cut one was, and a retry where the watch had already had an answer.
        retrying ||= answered;
        cut = false;
        continue;
      }

      retrying = again;
      if (!closed && !asked) {
        await pause(retrying ? waitMs : undefined);
        if (retrying && !asked) {
          waitMs = Math.min(waitMs * 2, longestWaitMs);
        }
      }
    }

    // Closed between two attempts of a log: no attempt is there to let go of it.
    if (left !== undefined) {
      await closeSession(left);
    }
  };

  const over = live();

  return {
    id: () => attempt?.id ?? '',
    released: async () => {
      await (closed ? over : attempt?.released);
    },
    more: () => attempt?.acknowledge(),
    close: () => {
      closed = true;
      attempt?.end();
      wake?.();
      letGo?.();
    },
    hold: (value) => {
      held = value;
      if (!held) {
        letGo?.();
      } else if (attempt !== undefined && !attempt.isOver()) {
        cut = true;
        attempt.end();
      }
    },
    refresh: () => {
      if (!closed && attempt?.isOver()) {
        asked = true;
        waitMs = firstWaitMs;
        wake?.();
      }
    },
  };
}
