// The two topics of a v2 session, and what is heard on them before a store takes over.
//
// The host sends the output of a session as soon as its plugin does, which can be before the answer to the create call reaches the window (backend/pkg/plugin/logsv2/doc.go): a window subscribes to both topics of the session BEFORE it makes the call, under the
// id it chose for the session. What a table entry says (which source an `n` is) is sent once, so output nobody listened to cannot be asked for again.
//
//   core/logs2/lines/<id>   {seq, sources, lines, dropped}: the lines of the session, with the table of the sources they belong to; `seq` numbers the payloads, and the window acknowledges the highest it has taken in
//   core/logs2/event/<id>   what happens to the session and its sources
//
// Until a store takes over (`attach`), what is heard is kept, in a bound: 10,000 lines, 8 Mi characters of their text (UTF-16 code units, `text.length`, as the stores count them, and not the 8 MiB of bytes that the earlier contract's capture keeps) and 100 events.
// The oldest lines go first, and each is counted for its `n`, to be handed over with the drops the host itself counted. The table of sources is kept whole, outside the bound: a line that comes later names its source through an entry that was sent once. Of the
// events, the latest summary, the ready and the end are kept apart from the events of sources, so that a burst of those cannot push them out. Then `attach` hands all of it over in one payload of lines (the table first, and the highest `seq` that was heard, so
// that the store acknowledges what the capture took in) and the events in the order they came, and every payload after goes straight to the store, as it came.

import { Events } from '@wailsio/runtime';
import { decodePayload } from './logSessionEvents';
import { dropsOf, isRecord, seqOf } from './logSessionWire';
import { recordFrontendSpan } from './telemetry/frontendSpans';

/** How much of what is heard before a store takes over is kept. */
export interface EarlyBounds {
  readonly lines: number;
  /** The characters of the text of the lines: UTF-16 code units, as the stores count them. */
  readonly chars: number;
  /** Events of sources; the summary, the ready and the end are kept besides. */
  readonly events: number;
}

export const EARLY_BOUNDS: EarlyBounds = { lines: 10_000, chars: 8 * 1024 * 1024, events: 100 };

/** What a store hears: the data of an event as Wails gives it (a string of JSON, or an argument array that holds one), for each topic. */
export interface SessionHandlers {
  readonly onLines: (data: unknown) => void;
  readonly onEvent: (data: unknown) => void;
}

/** The subscription of a session's two topics. */
export interface SessionTopics {
  /**
   * Hands what was heard so far to the handlers, and from then on every payload straight. The one store of a session takes over once. A handler that throws while it is handed the output releases the topics, and the throw reaches the caller.
   */
  readonly attach: (handlers: SessionHandlers) => void;
  /** Stops listening on both topics and forgets what was heard. Safe to call twice. */
  readonly release: () => void;
}

/** One heard event, in the order it came. */
interface HeardEvent {
  readonly data: unknown;
  readonly order: number;
}

/** One heard line, with what the bound needs of it. */
interface HeardLine {
  readonly value: Record<string, unknown>;
  readonly n: number;
  readonly chars: number;
}

/** Past this many released slots, and once they are half of the array, the lines are rebuilt without them. */
const COMPACT_AFTER = 1024;

/**
 * Subscribes to the topics of the session, both, or neither: when the second subscription throws the first is released, and the failure is recorded (`frontend.event.anomaly`) and thrown. What is heard is kept until `attach`.
 */
export function subscribeSessionTopics(sessionId: string, bounds: EarlyBounds = EARLY_BOUNDS): SessionTopics {
  let handlers: SessionHandlers | undefined;
  let released = false;

  // What was heard before `attach`.
  let entries: unknown[] = [];
  let lines: HeardLine[] = [];
  let head = 0;
  let heldChars = 0;
  const dropped = new Map<number, number>();
  /** The highest number the host gave a payload heard so far: the store acknowledges it once it has taken the payload over. */
  let heardSeq = 0;
  const events: HeardEvent[] = [];
  const lifecycle = new Map<string, HeardEvent>();
  let order = 0;

  const drop = (n: number, lost: number): void => {
    dropped.set(n, (dropped.get(n) ?? 0) + lost);
  };

  const keepLine = (value: Record<string, unknown>, n: number, chars: number): void => {
    // A line that cannot fit must still make room: the oldest go first, and everything that is older than it goes if it alone is over the bound.
    while (lines.length > head && (lines.length - head >= bounds.lines || heldChars + chars > bounds.chars)) {
      const oldest = lines[head] as HeardLine;
      lines[head++] = undefined as never;
      heldChars -= oldest.chars;
      drop(oldest.n, 1);
    }
    if (head > COMPACT_AFTER && head * 2 >= lines.length) {
      lines = lines.slice(head);
      head = 0;
    }
    if (chars > bounds.chars) {
      drop(n, 1);
      return;
    }
    lines.push({ value, n, chars });
    heldChars += chars;
  };

  const hearLines = (data: unknown): void => {
    let payload: unknown;
    try {
      payload = decodePayload(data);
    } catch (error) {
      console.error('Failed to parse log lines:', error);
      return;
    }
    if (!isRecord(payload)) {
      return;
    }
    heardSeq = Math.max(heardSeq, seqOf(payload.seq) ?? 0);
    if (Array.isArray(payload.sources)) {
      for (const entry of payload.sources) {
        if (isRecord(entry) && typeof entry.n === 'number') {
          entries.push(entry);
        }
      }
    }
    for (const [n, lost] of dropsOf(payload.dropped)) {
      drop(n, lost);
    }
    if (Array.isArray(payload.lines)) {
      for (const line of payload.lines) {
        if (isRecord(line) && typeof line.n === 'number') {
          keepLine(line, line.n, typeof line.text === 'string' ? line.text.length : 0);
        }
      }
    }
  };

  const hearEvent = (data: unknown): void => {
    let payload: unknown;
    try {
      payload = decodePayload(data);
    } catch (error) {
      console.error('Failed to parse log event:', error);
      return;
    }
    if (!isRecord(payload)) {
      return;
    }
    // An event of a kind this runtime does not read takes no slot among the ones it keeps, or the ones that matter would be pushed out.
    switch (payload.type) {
      case 'summary':
      case 'ready':
      case 'ended':
        lifecycle.set(payload.type, { data: payload, order: order++ });
        break;
      case 'source_state':
      case 'caught_up':
        events.push({ data: payload, order: order++ });
        if (events.length > bounds.events) {
          events.shift();
        }
        break;
      default:
    }
  };

  const linesTopic = Events.On(`core/logs2/lines/${sessionId}`, (event) => {
    if (released) {
      return;
    }
    if (handlers === undefined) {
      hearLines(event.data);
    } else {
      handlers.onLines(event.data);
    }
  });
  let eventTopic: () => void;
  try {
    eventTopic = Events.On(`core/logs2/event/${sessionId}`, (event) => {
      if (released) {
        return;
      }
      if (handlers === undefined) {
        hearEvent(event.data);
      } else {
        handlers.onEvent(event.data);
      }
    });
  } catch (error) {
    linesTopic();
    const now = Date.now();
    recordFrontendSpan('frontend.event.anomaly', { family: 'logs', kind: 'subscription_failure' }, now, now, false);
    throw error;
  }

  const release = (): void => {
    if (released) {
      return;
    }
    released = true;
    linesTopic();
    eventTopic();
    entries = [];
    lines = [];
    head = 0;
    heldChars = 0;
    dropped.clear();
    heardSeq = 0;
    events.length = 0;
    lifecycle.clear();
  };

  const attach = (next: SessionHandlers): void => {
    if (released) {
      return;
    }
    handlers = next;
    const heardLines = lines.slice(head, lines.length).map(({ value }) => value);
    const heard = [...events, ...lifecycle.values()].sort((a, b) => a.order - b.order);
    const payload = { ...(heardSeq > 0 ? { seq: heardSeq } : {}), sources: entries, lines: heardLines, ...(dropped.size > 0 ? { dropped: Object.fromEntries(dropped) } : {}) };
    const anything = heardSeq > 0 || entries.length > 0 || heardLines.length > 0 || dropped.size > 0;
    // The payload is handed over whole, and what was kept is let go before the store is told anything: a store that closes the session as it hears it must not find the topics still holding the output.
    entries = [];
    lines = [];
    head = 0;
    heldChars = 0;
    dropped.clear();
    heardSeq = 0;
    events.length = 0;
    lifecycle.clear();
    try {
      if (anything) {
        next.onLines(payload);
      }
      for (const { data } of heard) {
        next.onEvent(data);
      }
    } catch (error) {
      release();
      throw error;
    }
  };

  return { attach, release };
}
