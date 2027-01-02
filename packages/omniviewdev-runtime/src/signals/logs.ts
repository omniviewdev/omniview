/**
 * The log of one subject: `openSignalLogs` opens a live session of a logs signal and hands back its store, a kit `LogFeed` with a `close` and the catalog of the session's sources. The session itself, the order of its payloads, their acknowledgement and what an end means, is `openSession` (src/signals/session.ts); what is here is what its payloads say of lines and sources.
 *
 * A line's time is a number (`atUs`), its level is the severity the source gave (none is guessed), and its source is the id the source gave. A drop that the host says stands where its payload stood and is counted for each source. A source that is retired
 * leaves the list and its lines stay held. The session never opens again by itself: one that ended says why, and whoever shows it opens another.
 */

import type { CancellablePromise } from '@wailsio/runtime';
import {
  Catalog,
  ListFacetValues,
  ListSources,
  UpdateSelection,
} from '../bindings/github.com/omniviewdev/omniview/backend/pkg/signals/desktop/service';
import type {
  FacetValue,
  SessionSource,
} from '../bindings/github.com/omniviewdev/omniview/backend/pkg/signals/desktop/models';
import type {
  LogFacetValue,
  LogFacetValuePage,
  LogLineLevel,
  LogLineOrigin,
  LogSelectionResult,
  LogSession,
  LogSessionBatch,
  LogSessionCatalog,
  LogSessionCause,
  LogSessionDimension,
  LogSessionOpenOptions,
  LogSessionSnapshot,
  LogSessionSource,
  LogSessionSourceState,
  LogSessionRetrying,
  LogSessionStalled,
  LogSessionSummary,
  LogSessionSupportedOptions,
  LogSourcePage,
  LogSourceQuery,
  LogSourceReplay,
  LogSourceRow,
  LogSourceSelection,
  SignalLogRequest,
} from './logTypes';
import {
  createGuard,
  createVisuals,
  isOpening,
  retryingOf,
  sameLabels,
  stalledOf,
} from './logSources';
import type { SignalFrame, SignalLabel, SignalSource } from './frame';
import { createLineBuffer, DEFAULT_MAX_CHARS, DEFAULT_MAX_LINES } from './logBuffer';
import { admitSignals, admitSubject, own } from './request';
import { openSession, type SessionEvent, type SessionPayload, type SessionState } from './session';
import { addListener } from '../listen';

const DEFAULT_TAIL = 1000;
/** How far one source of a session may be behind another unnoticed: a session is read on from that much earlier. */
const BEHIND_MS = 60_000;
/** How far back a session is read on for a source that is known to be behind. */
const REACH_MS = 10 * 60_000;
const PUBLISH_MS = 50;
const MAX_REMOVED = 1000;
const PAGE_SIZE = 50;
const MAX_PAGE_SIZE = 200;
// The bounds of the SDK's selection (pkg/signals/limits.go), held before anything is made of a caller's value.
const MAX_RULES = 16;
const MAX_REFS = 5000;
const MAX_FILTER_VALUES = 256;
const MAX_TEXT = 1024;
/** The level a line's number names, and where its number says it comes from. A number that the host has not given a name is no level, and a line of the source's current instance. */
const LEVELS: ReadonlyArray<LogLineLevel | undefined> = [
  undefined,
  'trace',
  'debug',
  'info',
  'warn',
  'error',
  'fatal',
];
const ORIGINS: readonly LogLineOrigin[] = ['current', 'current', 'previous', 'system'];
const NO_OPTIONS: LogSessionSupportedOptions = Object.freeze({});
const SOURCE_STATES: ReadonlySet<string> = new Set<LogSessionSourceState>([
  'available',
  'waiting',
  'pending',
  'connecting',
  'streaming',
  'reconnecting',
  'ended',
  'failed',
  'removed',
]);

const ENDED_BECAUSE = {
  denied: { message: 'You may no longer read these logs.', failureClass: 'FORBIDDEN' },
  restarted: {
    message: 'The log session ended because its plugin started again or a connection changed.',
  },
  reconfigured: { message: 'The log session ended because a connection changed.' },
  failed: { message: 'The log session failed.' },
} as const;

const refuse = (what: string): never => {
  throw new TypeError(`A log request cannot take ${what}.`);
};

function positiveInteger(name: string, value: number): number {
  if (!Number.isInteger(value) || value < 1) {
    throw new RangeError(`${name} must be a positive integer`);
  }
  return value;
}

function nonNegativeInteger(name: string, value: number): number {
  if (!Number.isInteger(value) || value < 0) {
    throw new RangeError(`${name} must be a non-negative integer`);
  }
  return value;
}

function required(name: string, value: unknown): string {
  if (typeof value !== 'string' || value === '') {
    throw new TypeError(`${name} is required`);
  }
  return value;
}

/** A list of the caller's of at most `most`, each member read as its own data. */
const listOf = <Item>(
  value: unknown,
  most: number,
  what: string,
  read: (item: unknown) => Item,
): Item[] => {
  if (!Array.isArray(value) || value.length > most) {
    return refuse(what);
  }

  return Array.from({ length: value.length }, (_, at) => read(own(value, String(at))));
};

/** The list of rules of a selection, which it cannot do without. */
const rulesOf = (selection: unknown): unknown => {
  const rules = own(selection, 'rules');
  return Array.isArray(rules) ? rules : refuse('it: a selection needs its list of rules');
};

const textOf = (value: unknown, what: string): string =>
  typeof value === 'string' && value.length <= MAX_TEXT ? value : refuse(what);

const filterOf = (value: unknown) => ({
  key: textOf(own(value, 'key'), 'a filter'),
  values: listOf(own(value, 'values'), MAX_FILTER_VALUES, 'a filter', (item) =>
    textOf(item, 'a filter'),
  ),
  not: own(value, 'not') === true,
});

const filtersOf = (value: unknown) =>
  value === undefined ? [] : listOf(value, MAX_RULES, 'that many filters', filterOf);

/** The selection as the host's strict decoder reads it (`desktop/doc.go`), from a copy of the caller's. */
const selectionOf = (selection: unknown, limit: number) => ({
  rules: listOf(rulesOf(selection), MAX_RULES, 'that many rules', (rule) => {
    const text = own(rule, 'text');
    return {
      defaultsOnly: own(rule, 'defaultsOnly') === true,
      text: text === undefined ? '' : textOf(text, 'a rule'),
      where: filtersOf(own(rule, 'where')),
    };
  }),
  include: listOf(own(selection, 'include'), MAX_REFS, 'that many sources', (id) =>
    textOf(id, 'a source'),
  ),
  exclude: listOf(own(selection, 'exclude'), MAX_REFS, 'that many sources', (id) =>
    textOf(id, 'a source'),
  ),
  limit,
});

const DEFAULT_SELECTION: LogSourceSelection = {
  rules: [{ defaultsOnly: true }],
  include: [],
  exclude: [],
};

/** The time a session starts from, in microseconds, and 0 for none. */
function sinceOf(request: SignalLogRequest): number {
  if (request.sinceSeconds !== undefined && request.since !== undefined) {
    throw new TypeError('sinceSeconds and since cannot both be given');
  }
  const seconds = nonNegativeInteger('sinceSeconds', request.sinceSeconds ?? 0);
  const ms = request.since?.getTime() ?? (seconds === 0 ? 0 : Date.now() - seconds * 1000);
  return nonNegativeInteger('since', ms * 1000);
}

const count = (value: number | null | undefined): number | undefined => value ?? undefined;

/** A source as the host tells it, or undefined for one in a state this runtime does not know. Its labels are pairs, and `fromEntries` gives each a member of its own whatever it is called. */
function parsedSource(source: SessionSource): Omit<LogSourceRow, 'visual'> | undefined {
  if (typeof source?.id !== 'string' || !SOURCE_STATES.has(source.state)) {
    return undefined;
  }
  const message = source.failureMessage || source.endedMessage;
  return {
    id: source.id,
    kind: source.kind,
    default: source.default,
    label: source.label === '' ? source.id : source.label,
    labels: Object.fromEntries(
      source.labels.map((pair): [string, string] => [pair[0] ?? '', pair[1] ?? '']),
    ),
    state: source.state as LogSessionSourceState,
    message: message === '' ? undefined : message,
    code: source.failureCode === '' ? undefined : source.failureCode,
    waitingReason:
      source.waitingReason === 'limit' || source.waitingReason === 'breaker'
        ? source.waitingReason
        : undefined,
    selected: source.selected,
    pinned: source.pinned,
  };
}

/** The counts of a summary. A count that the source does not know is absent, never 0. */
function summaryOf(value: Readonly<Record<string, unknown>>): LogSessionSummary | undefined {
  const number = (name: string): number | undefined => {
    const held = value[name];
    return typeof held === 'number' ? held : undefined;
  };
  const revision = number('revision');
  if (revision === undefined) {
    return undefined;
  }
  return {
    total: number('total'),
    selected: number('selected'),
    streaming: number('streaming') ?? 0,
    waiting: number('waiting'),
    pending: number('pending'),
    failed: number('failed'),
    unlisted: number('dropped'),
    failureClass: typeof value.failureClass === 'string' ? value.failureClass : '',
    limit: number('limit') ?? 0,
    ceiling: number('ceiling') ?? 0,
    revision,
    catalogStopped: value.catalogStopped === true,
  };
}

const sameSummary = (a: LogSessionSummary, b: LogSessionSummary): boolean =>
  (Object.keys(b) as Array<keyof LogSessionSummary>).every((key) => a[key] === b[key]);

type SourceRecord = {
  -readonly [Member in keyof LogSessionSource]: LogSessionSource[Member];
} & {
  /** The number (`LogLine.seq`) of the latest line of this source that the session accepted, 0 for none. */
  lastSeq: number;
  /** The time of its latest line, as `latest` of the session is, and whether that line came live and yet more than a minute behind the latest of all. */
  latest: number;
  lagging: boolean;
  /** `latest` of the session when the source was first heard of, or when it last stopped streaming: up to then it is known to have had nothing more. */
  left: number;
  view: LogSessionSource | undefined;
};

/**
 * Opens the log of a subject and returns its store at once, `starting`; failures arrive as the state `failed`, not as exceptions (a request that is not well formed throws). The object is a kit `LogFeed` and a `LogSession`: give it to a log view, and call
 * `close` when what shows it closes.
 */
export function openSignalLogs(
  request: SignalLogRequest,
  options: LogSessionOpenOptions = {},
): LogSession {
  const plugin = required('plugin', request.plugin);
  const reference = own(request.subject, 'reference');
  const part = own(request.subject, 'part');
  // A subject that names nothing would be read as the whole connection.
  if (request.subject !== undefined && reference === undefined && part === undefined) {
    refuse('it: a subject needs a reference or a part');
  }
  const subject = admitSubject(
    { route: { connection: required('connection', request.connection) }, reference, part },
    plugin,
  );
  const signal = admitSignals([required('signal', request.signal)])[0] as string;
  const limit = nonNegativeInteger('limit', request.limit ?? 0);
  const since = sinceOf(request);
  const asked = {
    subject,
    signal,
    // With no selection and no limit the host is asked for the default sources.
    ...(request.selection === undefined && limit === 0
      ? {}
      : { selection: selectionOf(request.selection ?? DEFAULT_SELECTION, limit) }),
    since,
    tail: nonNegativeInteger('tail', request.tail ?? (since === 0 ? DEFAULT_TAIL : 0)),
    follow: request.follow ?? true,
    previous: request.previous ?? false,
  };

  const buffer = createLineBuffer(
    positiveInteger('maxBufferedLines', options.maxBufferedLines ?? DEFAULT_MAX_LINES),
    positiveInteger('maxBufferedChars', options.maxBufferedChars ?? DEFAULT_MAX_CHARS),
  );
  const visuals = createVisuals(request.sourceVisual);
  const sources = new Map<string, SourceRecord>();
  const caughtUp = new Set<string>();
  const removed = new Set<SourceRecord>();
  let sourceList: readonly LogSessionSource[] = [];
  let listStale = false;
  let stalledStale = false;
  let stalled: LogSessionStalled | undefined;
  let retrying: LogSessionRetrying | undefined;
  let summary: LogSessionSummary | undefined;
  let dimensions: readonly LogSessionDimension[] | undefined;
  let supported: LogSessionSupportedOptions = NO_OPTIONS;
  let liveSources = 0;
  let liveLines = 0;
  /** The latest time a source wrote a line at, in microseconds since the Unix epoch by the clock of its node; 0 for none. */
  let latest = 0;

  let phase: 'starting' | 'streaming' | 'ended' | 'failed' = 'starting';
  let revoked = false;
  // The calls of the catalog that run, which a session that is closed or may no longer be read cancels.
  const calls = new Set<CancellablePromise<unknown>>();
  // The latest revision that the host has said a change of the selection was applied at: a summary of an older one says what no longer is.
  let applied = 0;
  let selecting: Promise<unknown> = Promise.resolve();
  const cancelCalls = (): void => {
    for (const call of calls) {
      void Promise.resolve(call.cancel()).catch(() => undefined);
    }
    calls.clear();
  };
  let paused = false;
  let failure: LogSessionCause | undefined;
  let closed = false;
  let changed = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let closing: Promise<void> | undefined;
  let notifiedReadable = false;
  const listeners = new Set<() => void>();
  // Settles when the call that opens the session has answered. The calls of the catalog wait for it. (An executor, not `Promise.withResolvers`: that is ES2024, and this package compiles against ES2020.)
  let opened!: () => void;
  let refused!: (error: unknown) => void;
  const ready = new Promise<void>((resolve, reject) => {
    opened = resolve;
    refused = reject;
  });
  ready.catch(() => undefined);

  let id = '';
  let snapshot: LogSessionSnapshot;

  const notify = (): void => {
    for (const listener of [...listeners]) {
      try {
        listener();
      } catch (error) {
        console.error('A log session listener failed:', error);
      }
    }
  };

  const viewOf = (record: SourceRecord): LogSessionSource => {
    if (record.view === undefined) {
      const {
        lastSeq: _lastSeq,
        latest: _latest,
        lagging: _lagging,
        left: _left,
        view: _view,
        visual: _visual,
        ...said
      } = record;
      const visual = visuals.of(record);
      record.view = visual === undefined ? said : { ...said, visual };
    }
    return record.view;
  };

  /** Forgets the oldest of the removed sources past `MAX_REMOVED`, but never one that the selection pins or that has a line that is held. */
  const pruneRemoved = (): void => {
    let surplus = removed.size - MAX_REMOVED;
    for (const record of removed) {
      if (surplus <= 0) {
        return;
      }
      if (!record.pinned && record.lastSeq < buffer.oldestSeq()) {
        sources.delete(record.id);
        visuals.forget(record.id);
        caughtUp.delete(record.id);
        removed.delete(record);
        surplus--;
      }
    }
  };

  const takeSnapshot = (): LogSessionSnapshot => ({
    id,
    state: phase === 'ended' || phase === 'failed' ? phase : paused ? 'paused' : phase,
    paused,
    ...(revoked ? { revoked } : {}),
    cause: failure,
    stalled,
    retrying,
    sources: sourceList,
    dimensions,
    summary,
    options: supported,
  });

  const publish = (): void => {
    clearTimeout(timer);
    timer = undefined;
    changed = false;
    if (listStale) {
      listStale = false;
      stalledStale = true;
      pruneRemoved();
      sourceList = [...sources.values()].map(viewOf);
    }
    if (stalledStale) {
      stalledStale = false;
      stalled = stalledOf(sources.values(), summary, stalled);
      retrying = retryingOf(sources.values(), summary, retrying);
    }
    snapshot = takeSnapshot();
    notify();
  };

  const publishSoon = (): void => {
    if (timer === undefined && !closed) {
      timer = setTimeout(publish, PUBLISH_MS);
    }
  };

  const goesLive = (record: SourceRecord): boolean =>
    record.replay === 'live' && isOpening(record.state);

  /** Changes a source, keeping the counts that depend on it. */
  const change = (record: SourceRecord, next: Partial<SourceRecord>): void => {
    const was = goesLive(record);
    if (record.state === 'streaming' && next.state !== undefined && next.state !== 'streaming') {
      record.left = latest;
    }
    Object.assign(record, next);
    liveSources += Number(goesLive(record)) - Number(was);
    if (record.state === 'removed') {
      removed.add(record);
    } else {
      removed.delete(record);
    }
    record.view = undefined;
    listStale = true;
    changed = true;
  };

  const setReplay = (record: SourceRecord, replay: LogSourceReplay): void => {
    if (record.replay !== replay) {
      change(record, { replay });
    }
  };

  const recordOf = (sourceId: string, labels: readonly SignalLabel[] = []): SourceRecord => {
    let record = sources.get(sourceId);
    if (record === undefined) {
      // A source that a line names before any listing: its lines are the proof that it streams, and the table that names it has its labels.
      record = {
        id: sourceId,
        label: sourceId,
        labels: Object.fromEntries(labels),
        state: 'streaming',
        message: undefined,
        code: undefined,
        waitingReason: undefined,
        replay: caughtUp.has(sourceId) ? 'live' : 'unknown',
        selected: true,
        pinned: false,
        lastSeq: 0,
        latest: 0,
        lagging: false,
        left: latest,
        view: undefined,
      };
      sources.set(sourceId, record);
      liveSources += Number(goesLive(record));
      // A source that waits for its first line is not one that replays: the line says whether it does.
      listStale = true;
      changed = true;
    }
    return record;
  };

  const hear = (source: SessionSource): void => {
    const next = parsedSource(source);
    if (next === undefined) {
      return;
    }
    const { kind: _kind, default: _default, ...said } = next;
    const record = sources.get(next.id);
    // A source that opens and has given no line may be about to replay what it held: a view waits for it until it says it has caught up, or its first line is no replay.
    const awaited = !caughtUp.has(next.id) && isOpening(next.state);
    if (record === undefined) {
      const added: SourceRecord = {
        ...said,
        replay: caughtUp.has(next.id) ? 'live' : awaited ? 'replaying' : 'unknown',
        lastSeq: 0,
        latest: 0,
        lagging: false,
        left: latest,
        view: undefined,
      };
      sources.set(next.id, added);
      liveSources += Number(goesLive(added));
      if (added.state === 'removed') {
        removed.add(added);
      }
      listStale = true;
      changed = true;
    } else if (
      record.label !== said.label ||
      !sameLabels(record.labels, said.labels) ||
      record.state !== said.state ||
      record.message !== said.message ||
      record.code !== said.code ||
      record.waitingReason !== said.waitingReason ||
      record.selected !== said.selected ||
      record.pinned !== said.pinned
    ) {
      change(
        record,
        awaited && record.lastSeq === 0 && !isOpening(record.state)
          ? { ...said, replay: 'replaying' }
          : said,
      );
    }
  };

  const begin = (): void => {
    if (phase === 'starting') {
      phase = 'streaming';
      publish();
    }
  };

  const endSources = (): void => {
    for (const record of sources.values()) {
      if (isOpening(record.state)) {
        change(record, { state: 'ended' });
      }
    }
  };

  const finish = (next: 'ended' | 'failed', cause: LogSessionCause | undefined): void => {
    if (phase === 'starting' || phase === 'streaming') {
      phase = next;
      failure = cause;
      endSources();
      publish();
    }
  };

  const notifyReadable = (): void => {
    if (!notifiedReadable && !paused && !closed && buffer.readable()) {
      notifiedReadable = true;
      notify();
    }
  };

  const takeFrame = (
    frame: SignalFrame,
    entryOf: (n: number) => SignalSource | undefined,
  ): boolean => {
    const [time, body, severity, source, origin, replay] = [
      'time',
      'body',
      'severity',
      'source',
      'origin',
      'replay',
    ].map((name) => frame.field(name));
    let unpublished = false;
    let last = -1;
    let record: SourceRecord | undefined;
    for (let row = 0; row < frame.rows; row++) {
      const n = (source?.value(row) ?? -1) as number;
      if (n !== last) {
        last = n;
        const entry = entryOf(n);
        record =
          entry === undefined || entry.id === '' ? undefined : recordOf(entry.id, entry.labels);
      }
      const replayed = replay?.value(row) === true;
      if (record !== undefined) {
        // A flagged line is a replay on its way, and the source's word that it is over follows it.
        if (replayed) {
          setReplay(record, 'replaying');
        } else if (record.lastSeq === 0 && record.replay === 'replaying') {
          setReplay(record, 'unknown');
        }
        unpublished ||= record.view === undefined;
        if (!replayed && goesLive(record)) {
          liveLines++;
        }
      }
      const at = time?.value(row);
      const level = severity?.value(row);
      const from = origin?.value(row);
      const comesFrom = (typeof from === 'number' ? ORIGINS[from] : undefined) ?? 'current';
      // The reader's own lines have the time of another clock.
      if (typeof at === 'number' && at > 0 && comesFrom !== 'system') {
        latest = Math.max(latest, at);
        if (record !== undefined) {
          record.latest = Math.max(record.latest, at);
          record.lagging = !replayed && at < latest - BEHIND_MS * 1000;
        }
      }
      const line = buffer.push({
        source: record?.id ?? '',
        timestamp: '',
        ...(typeof at === 'number' ? { atUs: at } : {}),
        text: String(body?.value(row) ?? ''),
        level: typeof level === 'number' ? LEVELS[level] : undefined,
        origin: comesFrom,
        replay: replayed,
      });
      if (record !== undefined) {
        record.lastSeq = line.seq;
      }
    }
    return unpublished;
  };

  const takeRows = (payload: Extract<SessionPayload, { type: 'rows' }>): void => {
    const idOf = (n: number): string => payload.tables.sources.get(n)?.id ?? '';
    // What the host dropped stands where its payload stood, before the lines of this payload.
    const lost = new Map<string, number>();
    for (const [n, dropped] of payload.dropped) {
      if (Number.isSafeInteger(dropped) && dropped > 0) {
        lost.set(idOf(n), (lost.get(idOf(n)) ?? 0) + dropped);
      }
    }
    buffer.dropByHost(lost);
    const before = buffer.received();
    let unpublished = false;
    for (const frame of payload.frames) {
      if (frame.kind === 'logs') {
        unpublished = takeFrame(frame, (n) => payload.tables.sources.get(n)) || unpublished;
      }
    }
    buffer.enforceBounds();
    if (phase === 'starting' && buffer.received() > before) {
      begin();
    } else if (unpublished) {
      publish();
    } else if (changed) {
      publishSoon();
    }
    notifyReadable();
  };

  const takeEvent = (
    event: SessionEvent,
    tables: Extract<SessionPayload, { type: 'event' }>['tables'],
  ): void => {
    if (event.kind === 'source' && event.source !== undefined) {
      hear(event.source);
    } else if (event.kind === 'caughtUp' && typeof event.sourceId === 'string') {
      caughtUp.add(event.sourceId);
      const record = sources.get(event.sourceId);
      if (record !== undefined) {
        setReplay(record, 'live');
      }
    } else if (event.kind === 'summary' && event.summary !== undefined) {
      const next = summaryOf(event.summary);
      // A summary of an older revision that comes late changes nothing.
      if (
        next !== undefined &&
        next.revision >= applied &&
        (summary === undefined ||
          (next.revision >= summary.revision && !sameSummary(summary, next)))
      ) {
        summary = next;
        stalledStale = true;
        changed = true;
      }
    } else if (event.kind === 'retired') {
      for (const n of event.retired?.sources ?? []) {
        const sourceId = tables.sources.get(n)?.id ?? '';
        // Also of a source that only a table names, which has no record.
        caughtUp.delete(sourceId);
        const record = sources.get(sourceId);
        if (record !== undefined) {
          liveSources -= Number(goesLive(record));
          sources.delete(record.id);
          removed.delete(record);
          visuals.forget(record.id);
          listStale = true;
          changed = true;
        }
      }
    } else if (event.kind === 'ready') {
      begin();
    }
    if (changed) {
      publishSoon();
    }
  };

  const onPayload = (payload: SessionPayload): void => {
    if (payload.type === 'rows') {
      takeRows(payload);
    } else if (payload.type === 'event') {
      takeEvent(payload.event, payload.tables);
    }
  };

  const onState = (state: SessionState): void => {
    if (state.status === 'open') {
      opened();
    } else if (state.status === 'failed') {
      refused(state.error);
      finish('failed', {
        stage: 'create',
        message: state.error.detail || state.error.title,
        failureClass: state.error.code,
        error: state.error,
      });
    } else if (state.status === 'ended') {
      refused(new Error('The log session has ended.'));
      if (state.cause === 'completed' || state.cause === 'closed') {
        finish('ended', undefined);
        return;
      }
      // What may no longer be read is dropped before anything else is done.
      if (state.cause === 'denied') {
        revoked = true;
        cancelCalls();
        dimensions = undefined;
        supported = NO_OPTIONS;
        buffer.clear();
        sources.clear();
        removed.clear();
        liveSources = 0;
        summary = undefined;
        listStale = true;
      }
      finish('failed', {
        stage: state.error === undefined ? 'session' : 'create',
        ...ENDED_BECAUSE[state.cause],
        // A call that was refused says why itself; the words for a session that ended are not true of one that never began.
        ...(state.error === undefined
          ? {}
          : { message: state.error.detail || state.error.title, error: state.error }),
      });
    }
  };

  if (request.opening !== undefined) {
    buffer.push({
      source: '',
      timestamp: '',
      text: request.opening,
      level: undefined,
      origin: 'system',
      replay: false,
    });
  }

  const session = openSession({ kind: 'live', request: () => asked, onPayload, onState });
  id = session.id();
  snapshot = takeSnapshot();

  // What the signal declares of its dimensions and options is in the catalog of the subject, asked beside the call that opens the session.
  const declaring = Catalog(JSON.stringify({ subject }));
  calls.add(declaring);
  declaring.then(
    (answer) => {
      calls.delete(declaring);
      const claim = answer?.signals.find((each) => each.id === signal);
      if (!closed && !revoked && claim !== undefined) {
        dimensions = claim.dimensions.map(({ key, label }) => ({ key, label }));
        const declared: {
          -readonly [Kind in keyof LogSessionSupportedOptions]: LogSessionSupportedOptions[Kind];
        } = {};
        for (const option of claim.options) {
          if (option.kind === 'since' || option.kind === 'previous' || option.kind === 'tail') {
            declared[option.kind] = { label: option.label };
          }
        }
        supported = Object.freeze(declared);
        changed = true;
        publishSoon();
      }
    },
    () => undefined,
  );

  const read = (max: number): LogSessionBatch => {
    if (closed || paused || (!(max >= 1) && buffer.held() > 0)) {
      return { lines: [], dropped: 0, held: buffer.held() };
    }
    const batch = buffer.read(max);
    notifiedReadable = false;
    // A drop that stands after the last line there was is something to read, and no line holds it: the reader is told.
    if (buffer.held() === 0) {
      notifyReadable();
    }
    return batch;
  };

  const close = (): Promise<void> => {
    if (closing !== undefined) {
      return closing;
    }
    let finishClosing!: (host: Promise<void>) => void;
    closing = new Promise<void>((resolve) => {
      finishClosing = resolve;
    });
    closed = true;
    clearTimeout(timer);
    timer = undefined;
    cancelCalls();
    session.close();
    refused(new Error('The log session is closed.'));
    buffer.clear();
    if (phase === 'starting' || phase === 'streaming') {
      phase = 'ended';
      endSources();
    }
    publish();
    listeners.clear();
    finishClosing(session.released());
    return closing;
  };

  const guarded = createGuard(ready, () => closed || revoked, calls);
  const encoded = (value: unknown): string => JSON.stringify(value);
  const valueOf = ({ value, count: held }: FacetValue): LogFacetValue => ({
    value,
    count: count(held),
  });
  const catalog: LogSessionCatalog = {
    list: async (
      query: LogSourceQuery,
      cursor: string | undefined,
      abort?: AbortSignal,
    ): Promise<LogSourcePage> => {
      const size = query.limit ?? PAGE_SIZE;
      if (!Number.isInteger(size) || size < 1 || size > MAX_PAGE_SIZE) {
        throw new RangeError(`limit must be a whole number from 1 to ${String(MAX_PAGE_SIZE)}`);
      }
      const states =
        query.states === undefined
          ? []
          : listOf(query.states, SOURCE_STATES.size, 'that many states', (state) =>
              textOf(state, 'a state'),
            );
      const body = encoded({
        text: textOf(query.text ?? '', 'a text'),
        where: filtersOf(query.where),
        states,
        cursor: cursor ?? '',
        limit: size,
      });
      return guarded(
        abort,
        () => ListSources(id, body),
        (page): LogSourcePage => {
          if (page === null) {
            throw new Error('The log source returned no page of sources.');
          }
          const rows: LogSourceRow[] = [];
          for (const info of page.sources) {
            const row = parsedSource(info);
            if (row !== undefined) {
              const visual = sources.has(row.id) ? visuals.of(row) : visuals.describe(row);
              rows.push(visual === undefined ? row : { ...row, visual });
            }
          }
          return {
            sources: rows,
            next: page.next === '' ? undefined : page.next,
            revision: page.revision,
            total: count(page.total),
            matching: count(page.matching),
            facets: page.facets.map(({ key, values, more }) => ({
              key,
              values: values.map(valueOf),
              more,
            })),
          };
        },
      );
    },
    facetValues: async (
      key: string,
      text: string,
      cursor: string | undefined,
      abort?: AbortSignal,
    ): Promise<LogFacetValuePage> => {
      const body = encoded({
        key: textOf(key, 'a key'),
        text: textOf(text, 'a text'),
        cursor: cursor ?? '',
        limit: PAGE_SIZE,
      });
      return guarded(
        abort,
        () => ListFacetValues(id, body),
        (page): LogFacetValuePage => {
          if (page === null) {
            throw new Error('The log source returned no page of values.');
          }
          return {
            values: page.values.map(valueOf),
            next: page.next === '' ? undefined : page.next,
          };
        },
      );
    },
    select: async (selection, size?: number): Promise<LogSelectionResult> => {
      // A limit of 0 is the one the session has.
      const body = encoded({
        selection: selectionOf(
          selection,
          size === undefined ? 0 : nonNegativeInteger('limit', size),
        ),
      });
      // One change at a time, in the order they were asked for: the source runs calls at once, and would otherwise apply an earlier one last.
      const change = async (): Promise<LogSelectionResult> =>
        guarded(
          undefined,
          () =>
            UpdateSelection(id, body) as CancellablePromise<{
              revision: number;
              limit: number;
            } | null>,
          (result): LogSelectionResult => {
            if (result === null) {
              throw new Error('The log source returned no answer to the selection.');
            }
            applied = Math.max(applied, result.revision);
            return { revision: result.revision, limit: result.limit };
          },
        );
      const result = selecting.then(change, change);
      selecting = result.catch(() => undefined);
      return result;
    },
  };

  return {
    id,
    subscribe: (listener) => {
      if (closed) {
        return () => undefined;
      }
      return addListener(listeners, listener);
    },
    getSnapshot: () => snapshot,
    read,
    stats: () => ({
      received: buffer.received(),
      dropped: buffer.dropped(),
      held: buffer.held(),
      live: liveSources > 0 ? liveLines : undefined,
    }),
    pause: () => {
      if (!paused && !closed) {
        paused = true;
        publish();
      }
    },
    resume: () => {
      if (paused && !closed) {
        paused = false;
        notifiedReadable = false;
        publish();
        notifyReadable();
      }
    },
    close,
    sources: catalog,
    continuation: () => {
      const { tail, since: began, selection, previous, follow } = request;
      const kept: SignalLogRequest = {
        plugin,
        connection: subject.route.connection,
        signal,
        ...(request.subject === undefined
          ? {}
          : { subject: { reference: subject.reference, part: subject.part } }),
        ...(selection === undefined ? {} : { selection }),
        ...(limit === 0 ? {} : { limit }),
        ...(follow === undefined ? {} : { follow }),
        ...(previous === undefined ? {} : { previous }),
      };
      // With no line yet, or before the catalog has said that the signal knows Since, a session that was itself read on begins where it began.
      if (latest === 0 || supported.since === undefined) {
        return {
          request: { ...kept, ...(began === undefined ? { tail } : { since: began }) },
          missing: false,
        };
      }
      // A node whose clock is ahead writes lines from the future, and a read from there would leave out every other source until then: it begins at this machine's now at the latest.
      const newest = Math.min(Math.floor(latest / 1000), Date.now());
      let from = newest;
      for (const record of sources.values()) {
        // A source that streams and is quiet is not behind. One whose clock is, that still replays, or that has lost its stream, is.
        const isReplaying = record.lagging || record.replay === 'replaying';
        if (isOpening(record.state) && (isReplaying || record.state !== 'streaming')) {
          const at =
            isReplaying && record.latest > 0 ? record.latest : Math.max(record.latest, record.left);
          from = Math.min(from, at > 0 ? Math.floor(at / 1000) : (began?.getTime() ?? 0));
        }
      }
      const missing = from < newest - REACH_MS;
      return {
        request: { ...kept, since: new Date((missing ? newest - REACH_MS : from) - BEHIND_MS) },
        missing,
      };
    },
  };
}
