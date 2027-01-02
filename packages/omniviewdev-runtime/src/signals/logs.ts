/**
 * The log of one subject: `openSignalLogs` opens a session that reads a log and hands back its store, a kit `LogFeed` with a `close` and the catalog of the session's sources. The session itself, the order of its payloads, their acknowledgement and what an end means, is
 * `openSession` (src/signals/session.ts); what is here is what its payloads say of lines and sources.
 *
 * The host holds the log: it has put the lines in order, found the level of each and the places in it to color, and numbered them. A view that looks away is sent none (`show`), and a page that was loaded again reads on the log that the page before it had (`handover`). A
 * source that is retired leaves the list and its lines stay held. A log whose stream ended is not opened again by itself: it says why, and whoever shows it opens another.
 */

import type { CancellablePromise } from '@wailsio/runtime';
import {
  Catalog,
  CountLines,
  ListFacetValues,
  ListSources,
  ReadLine,
  SetShown,
  UpdateSelection,
} from '../bindings/github.com/omniviewdev/omniview/backend/pkg/signals/desktop/service';
import type {
  FacetValue,
  SessionSource,
} from '../bindings/github.com/omniviewdev/omniview/backend/pkg/signals/desktop/models';
import type {
  LogFacetValue,
  LogFacetValuePage,
  LogSelectionResult,
  LogSession,
  LogSessionBatch,
  LogSessionCatalog,
  LogSessionCause,
  LogSessionDimension,
  LogSessionHandover,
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
import { createLineBuffer } from './logBuffer';
import {
  eachLine,
  MARKER,
  PREVIOUS,
  REPLAY,
  stateOf,
  SYSTEM,
  type HostLine,
  type HostSource,
  type LogState,
} from './logLines';
import { admitSignals, admitSubject, own } from './request';
import { openSession, type EndCause, type LogPayload, type SessionState } from './session';
import type { AppError } from '../errors/types';
import { addListener } from '../listen';

const DEFAULT_TAIL = 1000;
const PUBLISH_MS = 50;
const PAGE_SIZE = 50;
const MAX_PAGE_SIZE = 200;
// The bounds of the SDK's selection (pkg/signals/limits.go), held before anything is made of a caller's value.
const MAX_RULES = 16;
const MAX_REFS = 5000;
const MAX_FILTER_VALUES = 256;
const MAX_TEXT = 1024;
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

/** The selection as a request has it. With none and no limit the host is asked for the default sources. */
const choiceOf = (selection: LogSourceSelection | undefined, limit: number) =>
  selection === undefined && limit === 0
    ? {}
    : { selection: selectionOf(selection ?? DEFAULT_SELECTION, limit) };

/** What a marker says: the source, and how many lines that it held follow as one block. */
const joinedText = (label: string, lines: number): string =>
  `${label} joined: its latest ${lines.toLocaleString('en-US')} ${lines === 1 ? 'line follows' : 'lines follow'}`;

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
} & { view: LogSessionSource | undefined };

/**
 * Opens the log of a subject and returns its store at once, `starting`; failures arrive as the state `failed`, not as exceptions (a request that is not well formed throws). The object is a kit `LogFeed` and a `LogSession`: give it to a log view, and call
 * `close` when what shows it closes. With `resume` it reads on the log that a session before it had.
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
    ...choiceOf(request.selection, limit),
    since,
    tail: nonNegativeInteger('tail', request.tail ?? (since === 0 ? DEFAULT_TAIL : 0)),
    follow: request.follow ?? true,
    previous: request.previous ?? false,
  };

  const buffer = createLineBuffer();
  const visuals = createVisuals(request.sourceVisual);
  const sources = new Map<string, SourceRecord>();
  // The sources that lines name, by their number: one that is retired has lines still.
  const numbers = new Map<number, Pick<LogSessionSource, 'id' | 'label' | 'replay'>>();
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
  /** The number of the next line. */
  let next = 0;
  let opening: LogSessionSnapshot['opening'];
  let selection = request.selection;
  let most = limit;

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
      const { view: _view, visual: _visual, ...said } = record;
      const visual = visuals.of(record);
      record.view = visual === undefined ? said : { ...said, visual };
    }
    return record.view;
  };

  const takeSnapshot = (): LogSessionSnapshot => ({
    id: session.id(),
    state: phase === 'ended' || phase === 'failed' ? phase : paused ? 'paused' : phase,
    paused,
    ...(revoked ? { revoked } : {}),
    cause: failure,
    stalled,
    retrying,
    opening,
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

  const change = (record: SourceRecord, next: Partial<SourceRecord>): void => {
    liveSources -= Number(goesLive(record));
    Object.assign(record, next);
    liveSources += Number(goesLive(record));
    record.view = undefined;
    listStale = true;
    changed = true;
  };

  const forget = (id: string): void => {
    const record = sources.get(id);
    if (record !== undefined) {
      liveSources -= Number(goesLive(record));
      sources.delete(id);
      visuals.forget(id);
      listStale = true;
      changed = true;
    }
  };

  const forgetAll = (): void => {
    for (const id of [...sources.keys()]) {
      forget(id);
    }

    numbers.clear();
    summary = undefined;
    stalledStale = true;
  };

  const hear = (source: HostSource): void => {
    const said = parsedSource(source);
    if (said === undefined) {
      return;
    }

    const { kind: _kind, default: _default, ...next } = said;
    const { n, replay, retired } = source;
    numbers.set(n, { id: next.id, label: next.label, replay });
    if (retired) {
      forget(next.id);
      return;
    }

    const record = sources.get(next.id);
    if (record !== undefined) {
      change(record, {
        ...next,
        labels: sameLabels(record.labels, next.labels) ? record.labels : next.labels,
        replay,
      });
      return;
    }

    // It is counted with its replay, which is over already where the log was there before the session.
    const added: SourceRecord = { ...next, replay: 'unknown', view: undefined };
    sources.set(next.id, added);
    change(added, { replay });
  };

  const endSources = (): void => {
    for (const record of sources.values()) {
      if (isOpening(record.state)) {
        change(record, { state: 'ended' });
      }
    }
  };

  const finish = (last: 'ended' | 'failed', cause: LogSessionCause | undefined): void => {
    if (phase === 'starting' || phase === 'streaming') {
      phase = last;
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

  const takeLine = (
    { seq, source, flags, atUs, text, level, spans }: HostLine,
    late: boolean,
  ): void => {
    const of = numbers.get(source);
    const marker = (flags & MARKER) !== 0;
    // The reader of a log is told how fast it is written by the lines that come now, and not by what a source held or what came before a view looked.
    if (!late && !marker && (flags & REPLAY) === 0 && of?.replay === 'live') {
      liveLines += 1;
    }

    buffer.push({
      seq,
      source: of?.id ?? '',
      timestamp: '',
      ...(atUs === undefined ? {} : { atUs }),
      text: marker ? joinedText(of?.label ?? '', Number(text)) : text,
      level,
      origin:
        marker || (flags & SYSTEM) !== 0
          ? 'system'
          : (flags & PREVIOUS) !== 0
            ? 'previous'
            : 'current',
      ...(spans === undefined ? {} : { spans }),
      ...(marker ? { marker } : {}),
    });
    next = seq + 1;
  };

  const takeState = (state: LogState): void => {
    if (state.fresh === true) {
      // Another log from here on, whose lines and revisions are counted anew.
      forgetAll();
      buffer.restart();
      next = 0;
      applied = 0;
    }

    for (const source of state.sources ?? []) {
      hear(source);
    }

    for (const n of state.gone ?? []) {
      numbers.delete(n);
    }

    const counts = state.summary === undefined ? undefined : summaryOf(state.summary);
    // A summary of an older revision that comes late changes nothing.
    if (
      counts !== undefined &&
      counts.revision >= applied &&
      !(summary !== undefined && sameSummary(summary, counts))
    ) {
      summary = counts;
      stalledStale = true;
      changed = true;
    }

    const waits = state.opening ?? undefined;
    if (waits?.ready !== opening?.ready || waits?.of !== opening?.of) {
      opening = waits;
      changed = true;
    }
  };

  const onLog = (payload: LogPayload): void => {
    const state = payload.state === undefined ? undefined : stateOf(payload.state);
    if (state !== undefined) {
      takeState(state);
    }

    if (payload.lines !== undefined) {
      eachLine(payload.lines, (line) => {
        takeLine(line, payload.late === true);
      });
    }

    if (state?.status === 'ended') {
      finishBecause(state.cause as EndCause);
    } else if (state?.status === 'streaming' && phase === 'starting') {
      phase = 'streaming';
      publish();
    } else if (changed && payload.lines !== undefined) {
      // What the sources of lines are called is known before the lines are.
      publish();
    } else if (changed) {
      publishSoon();
    }

    notifyReadable();
  };

  /** The end of the log, as the host names it. */
  const finishBecause = (cause: EndCause, error?: AppError): void => {
    if (cause === 'completed' || cause === 'closed') {
      finish('ended', undefined);
      return;
    }

    finish('failed', {
      stage: error === undefined ? 'session' : 'create',
      ...ENDED_BECAUSE[cause],
      // A call that was refused says why itself; the words for a session that ended are not true of one that never began.
      ...(error === undefined ? {} : { message: error.detail || error.title, error }),
    });
  };

  const onState = (state: SessionState): void => {
    if (state.status === 'open') {
      opened();
      // Each attempt has an id of its own, which the host knows the log by from now on.
      if (snapshot.id !== session.id()) {
        publish();
      }

      if (!shown) {
        tellShown();
      }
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
      // What may no longer be read is dropped before anything else is done.
      if (state.cause === 'denied') {
        revoked = true;
        cancelCalls();
        dimensions = undefined;
        supported = NO_OPTIONS;
        buffer.restart();
        forgetAll();
        opening = undefined;
      }

      finishBecause(state.cause, state.error);
    }
  };

  let shown = true;
  let telling: Promise<unknown> = Promise.resolve();
  /** Tells the host whether a view looks, one call after another. One that fails is made again when the log is read on. */
  const tellShown = (): void => {
    telling = telling.then(async () => SetShown(session.id(), shown)).catch(() => undefined);
  };

  const session = openSession({
    kind: 'log',
    request: (from) =>
      from === undefined
        ? { ...asked, ...choiceOf(selection, most) }
        : { resume: { session: from, from: next } },
    resume: options.resume,
    hasRoom: buffer.hasRoom,
    onPayload: () => undefined,
    onLog,
    onState,
  });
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
    session.more();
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
    buffer.restart();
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
        () => ListSources(session.id(), body),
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
        () => ListFacetValues(session.id(), body),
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
    select: async (chosen, size?: number): Promise<LogSelectionResult> => {
      // A limit of 0 is the one the session has.
      const body = encoded({
        selection: selectionOf(chosen, size === undefined ? 0 : nonNegativeInteger('limit', size)),
      });
      // One change at a time, in the order they were asked for: the source runs calls at once, and would otherwise apply an earlier one last.
      const change = async (): Promise<LogSelectionResult> =>
        guarded(
          undefined,
          () =>
            UpdateSelection(session.id(), body) as CancellablePromise<{
              revision: number;
              limit: number;
            } | null>,
          (result): LogSelectionResult => {
            if (result === null) {
              throw new Error('The log source returned no answer to the selection.');
            }
            applied = Math.max(applied, result.revision);
            selection = chosen;
            most = result.limit;
            return { revision: result.revision, limit: result.limit };
          },
        );
      const result = selecting.then(change, change);
      selecting = result.catch(() => undefined);
      return result;
    },
  };

  return {
    get id() {
      return session.id();
    },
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
    readLine: async (seq) =>
      guarded(
        undefined,
        () => ReadLine(session.id(), seq),
        (line) => line ?? undefined,
      ),
    countLines: async (from, hidden) =>
      guarded(
        undefined,
        () => CountLines(session.id(), encoded({ from, exclude: hidden })),
        (counted) => {
          if (counted === null) {
            throw new Error('The log source returned no counts.');
          }
          return { fromUs: counted.from, stepUs: counted.step, steps: counted.steps };
        },
      ),
    show: (looked) => {
      if (shown !== looked && !closed) {
        shown = looked;
        tellShown();
      }
    },
    handover: (): LogSessionHandover => ({
      session: session.id(),
      request: {
        plugin,
        connection: subject.route.connection,
        signal,
        ...(request.subject === undefined
          ? {}
          : { subject: { reference: subject.reference, part: subject.part } }),
        ...(selection === undefined ? {} : { selection }),
        ...(most === 0 ? {} : { limit: most }),
        follow: asked.follow,
        previous: asked.previous,
        ...(since === 0 ? {} : { since: new Date(since / 1000) }),
        ...(asked.tail === 0 ? {} : { tail: asked.tail }),
      },
    }),
  };
}
