// The log viewer's data contract: one function, `openLogSession`, and the types of what it hands back (src/logSessionTypes.ts). It is exported by the curated entry `@omniviewdev/runtime/ui/v2` (src/ui/v2.ts). The earlier controller of the host (backend/pkg/plugin/logs) is read
// through src/logs.ts by the old shell and the plugins built for it, and by nothing here. The contract here is v2 (backend/pkg/plugin/logsv2, whose package comment is what this is written from): the logs of the pods that a workload owns, the
// instances of a group, and any plugin's sources.
//
// What it is. A session is opened on a resource (an origin) of a plugin and connection, and its output reaches a CONSUMER (the host's log view) through a store that is not React's and does not need it: `subscribe` and `getSnapshot` are the two functions
// `useSyncExternalStore` takes, and `read` is how lines come out of it. The object is a kit `LogFeed` as it is, and more.
//
//   push from Go  ->  decode once per payload  ->  a table of sources and a bounded buffer of `LogLine`s  ->  the consumer reads batches at its own pace
//
// The plugin owns the catalog of sources, which of them are selected, how many may stream at once (the limit), and the state of each. The host sends what changes: the lines (core/logs2/lines/<id>) with the table that names the source of each, and the events
// (core/logs2/event/<id>): the state of a selected source, the end of a source's replay, the counts, the end of the opening and the end of the session. The session ID is chosen here and both topics are subscribed before the create call
// (src/logSessionTopics.ts), because the first lines can arrive before the answer does.
//
// The table. A line names its source by a number, `n`: one for each (source, instance), never reused in a session, described once (id, label, labels, whether the source replays) in the payload that first uses it or in one before. The table is kept whole in a
// map outside the buffer: it is neither bounded nor evicted with the lines, because an entry is sent once and a line that comes after the lines of its source were dropped still has to be named. A line carries the id of its source as a string, resolved once.
// The id is the one the plugin gave, and for a session with more than one origin that id after the origin's number and a slash.
//
// Backpressure. Nothing in the Wails boundary pushes back, so the window says what it has taken in: every payload of lines carries a number (`seq`, from 1), and the session acknowledges the highest it has taken in (`AckLines`), the first at once and then at most every
// 250 ms, with one more call at the end of a window in which more came in, never after the close; a call that fails is ignored. The host bounds what it has sent and the window has not acknowledged (256 payloads, 8 MiB), and past that drops the oldest lines it holds
// and counts them for each source in a payload of its own that stands where they were lost; that payload counts as taken in as the others. The bound here is the earlier contract's: the consumer owns the pace (`read(max)` takes at most `max` lines, a frame's
// worth); lines it has not read are held, up to 100,000 lines and 32 Mi characters; past either the OLDEST are dropped and counted. A batch says how many were dropped (`dropped`), and of them how many were each source's (`droppedBySource`): the host's own drops and
// this buffer's, together, and a jump in `LogLine.seq`. A batch ends where the host dropped lines, whatever it is asked for, so that the row that says it stands where they were lost. A paused session holds the same bounded buffer and goes on acknowledging: the pause is
// local, and the host keeps sending.
//
// What reaches React. `getSnapshot()` is a new object when something in the status changes: the state, the pause, the cause and the end message (at once), and the sources, the counts, the stall and what the resource declares (on a 50 ms timer, so that a burst of
// changes is one render), and never per line: 10,000 lines a second are not 10,000 commits. The cause is the failure of the session, undefined unless its state is `failed`; that every selected source failed is `stalled`, and the words of an end are `endMessage`. A
// consumer that draws lines subscribes with the same `subscribe` and reads on its own clock (one animation frame): the listener runs at most once between two `read()` calls for lines. At most 1,000 removed sources stay in the list, as in the plugin's catalog.
//
// Events the runtime does not know, and values it does not know in the ones it does (a state of a source, a reason it waits), are ignored: they change nothing that the session knew and throw nothing. A host newer than this runtime says "unknown" for what its own
// contract has not named, and a plugin newer than the host's contract is read through the host.
//
// The rules of the contract for a runtime. The latest event wins over the snapshot: the state of a source that a `source_state` event gave is not replaced by the answer to the create call, whichever came first. The lines of a session whose creation fails are dropped,
// and so is what its table and its events said of its sources. A creation that the host overtook (a close, a stop of the plugin, a break of its stream while the plugin was making the session) is answered with session-not-found: when the host told the end of the session
// before, that end is the state of the session. A close that the window makes is the end of its session, which the host tells nothing of: `close` sets the state itself.
//
// Replay (the host asks every session for it). A source whose table entry says `replay` may flag the lines it already held when its stream opened, and the host sends one `caught_up` event after that replay; a source that has nothing to replay is caught up when it opens,
// before its entry, which comes with its first line. Each source is `replaying` (a replay is on the way: a source that was opening and no entry has spoken for, or one whose line is flagged), `live` (the host said the replay is over) or `unknown` (the host says nothing of
// it: a session without markers, an opening that has no replay, a resume). The count a rate may be made of, `stats().live`, is the lines that are not flagged replay and come from a source that is `live` and holds a slot, counted when the session ACCEPTS them, so a reader
// that is slow, paused or away does not change it. The listing is published before a reader is told of the lines of a source whose state changed, so that what the reader reads of a source is what the lines say of it.

import type { CancellablePromise } from '@wailsio/runtime';
import type { Session } from './bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/logsv2/models';
import {
  AckLines,
  CloseSession,
  CreateSession,
  GetSupportedResources,
} from './bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/logsv2/servicewrapper';
import { parseAppError } from './errors/parseAppError';
import { ErrorTypes } from './errors/types';
import { createLineBuffer, DEFAULT_MAX_CHARS, DEFAULT_MAX_LINES } from './logBuffer';
import { createCatalog } from './logSessionCatalog';
import { createVisuals, isOpening, retryingOf, stalledOf } from './logSources';
import { decodePayload } from './logSessionEvents';
import { subscribeSessionTopics, type SessionTopics } from './logSessionTopics';
import type {
  LogSession,
  LogSessionBatch,
  LogSessionCause,
  LogSessionDimension,
  LogSessionOpenOptions,
  LogSessionOpenRequest,
  LogSessionSnapshot,
  LogSessionSource,
  LogSessionSourceState,
  LogSessionRetrying,
  LogSessionStalled,
  LogSessionSummary,
  LogSessionSupportedOptions,
  LogSourceReplay,
  LogSourceSelection,
} from './logSessionTypes';
import {
  dropsOf,
  endOf,
  labelsOf,
  LEVELS,
  NO_LABELS,
  nonNegativeInteger,
  ORIGINS,
  parseSource,
  parseSummary,
  positiveInteger,
  required,
  sameLabels,
  selectionWire,
  seqOf,
  sourceIdOf,
  timestampOf,
  type ParsedSource,
} from './logSessionWire';
import { isRecord } from './values';
import { encodeRequestJSON } from './resource/v2/requestJSON';
import { observeFrontendOperation } from './telemetry/frontendSpans';
import { addListener } from './listen';

/** The lines wanted for the whole view when the request says neither a tail budget nor a Since (HLT-20): a view must not start with an unbounded history read. A request with a Since has none: the range is read whole, and the view's buffer is the bound. */
const DEFAULT_TAIL_BUDGET = 1000;
/** The tail budget the host reads as no limit on the tail (logsv2 doc.go: an absent tail budget, or 0). */
const NO_TAIL_BUDGET = 0;
/** Changes of the sources, the counts and the declarations reach subscribers at most this often: 500 sources connecting are not 500 renders. */
const PUBLISH_MS = 50;
/** The call that opens a session is given up on after this long, as the call of the earlier contract is. */
const CREATE_DEADLINE_MS = 120_000;
/** The host is told which payloads of lines the session has taken in at most this often: the first at once, and one more at the end of each window in which more came in. */
const ACK_MS = 250;
/** How many removed sources the list keeps, as the plugin's own catalog keeps them (the ones that the selection pins stay, and count for none of them): past it the oldest to have been removed are forgotten. */
const MAX_REMOVED = 1000;
/** What a viewer that names no selection wants: the plugin's default sources. An absent selection would select nothing. */
const DEFAULT_SELECTION: LogSourceSelection = {
  rules: [{ defaultsOnly: true }],
  include: [],
  exclude: [],
};
/** What a resource supports before the plugin has been asked. */
const NO_OPTIONS: LogSessionSupportedOptions = Object.freeze({});

type Phase = 'starting' | 'streaming' | 'ended' | 'failed';
/** Whether the host marks the replays of this session: `pending` until the answer to the create call (or a table entry or an event that says so), then `yes` or `no`. `yes` is never taken back. */
type Markers = 'pending' | 'yes' | 'no';
/** How strongly the session heard of a source: from a table entry (0), in the answer to the create call (1), or in an event (2). A weaker word never replaces a stronger one's. */
type Heard = 0 | 1 | 2;
const FROM_ENTRY = 0;
const FROM_ANSWER = 1;
const FROM_EVENT = 2;

type SourceRecord = {
  id: string;
  label: string;
  labels: Readonly<Record<string, string>>;
  state: LogSessionSourceState;
  message: string | undefined;
  code: string | undefined;
  waitingReason: LogSessionSource['waitingReason'];
  replay: LogSourceReplay;
  selected: boolean;
  pinned: boolean;
  heard: Heard;
  /** A table entry has said whether the opening replays: the host's later word that replays are marked does not guess it again. */
  marked: boolean;
  /** The number (`LogLine.seq`) of the latest line of this source that the session accepted, 0 for none: a removed source whose latest line is older than the oldest line held has no line held. */
  lastSeq: number;
  /** The time of its latest line, as `latest` of the session is, and whether that line came live and yet more than a minute behind the latest of all. */
  latest: number;
  lagging: boolean;
  /** `latest` of the session when the source was first heard of, or when it last stopped streaming: up to then it is known to have had nothing more. */
  left: number;
  view: LogSessionSource | undefined;
};

const sameSummary = (a: LogSessionSummary, b: LogSessionSummary): boolean =>
  a.total === b.total &&
  a.selected === b.selected &&
  a.streaming === b.streaming &&
  a.waiting === b.waiting &&
  a.pending === b.pending &&
  a.failed === b.failed &&
  a.failureClass === b.failureClass &&
  a.limit === b.limit &&
  a.ceiling === b.ceiling &&
  a.revision === b.revision &&
  a.catalogStopped === b.catalogStopped;

/** The time a session starts from, as one absolute time, or undefined for none. */
function sinceOf(request: LogSessionOpenRequest): Date | undefined {
  if (request.sinceSeconds !== undefined && request.sinceTime !== undefined) {
    throw new TypeError('sinceSeconds and sinceTime cannot both be given');
  }
  if (request.sinceTime !== undefined) {
    return request.sinceTime;
  }
  const seconds = nonNegativeInteger('sinceSeconds', request.sinceSeconds ?? 0);
  return seconds === 0 ? undefined : new Date(Date.now() - seconds * 1000);
}

/** The request the host's `CreateSession` decodes, as the object it is encoded from; a request that is not well formed throws. */
function sessionRequest(
  id: string,
  request: LogSessionOpenRequest,
  several: boolean,
): Record<string, unknown> {
  if (request.origins.length === 0) {
    throw new TypeError('origins must name at least one origin');
  }
  const since = sinceOf(request);
  return {
    session_id: id,
    origins: request.origins.map((origin) => ({
      resource_key: required('resourceKey', origin.resourceKey),
      resource_id: required('resourceId', origin.resourceId),
      resource_data: origin.resourceData,
      reference: origin.reference,
      route: origin.route,
    })),
    selection: selectionWire(request.selection ?? DEFAULT_SELECTION, several),
    limit: nonNegativeInteger('limit', request.limit ?? 0),
    options: {
      follow: request.follow ?? true,
      tail_budget: nonNegativeInteger(
        'tailBudget',
        request.tailBudget ?? (since === undefined ? DEFAULT_TAIL_BUDGET : NO_TAIL_BUDGET),
      ),
      since_time: since?.toISOString(),
      previous: request.previous ?? false,
    },
  };
}

/** The number of the origin `system` on the wire. */
const SYSTEM = ORIGINS.indexOf('system');
/** How far one source of a session may be behind another unnoticed: a session is read on from that much earlier. */
const BEHIND_MS = 60_000;
/** How far back a session is read on for a source that is known to be behind. */
const REACH_MS = 10 * 60_000;

/**
 * Opens a log session and returns its store at once, `starting`; failures arrive as the state `failed`, not as exceptions (a request that is not well formed throws). The session id is reserved and both topics are subscribed before the call is made.
 * The returned object is a kit `LogFeed` and the contract's `LogFeedV1` as it is; give it to the log view, and call `close` when the tab that shows it closes.
 */
export function openLogSession(
  request: LogSessionOpenRequest,
  options: LogSessionOpenOptions = {},
): LogSession {
  const plugin = required('plugin', request.plugin);
  const connection = required('connection', request.connection);
  const maxLines = positiveInteger(
    'maxBufferedLines',
    options.maxBufferedLines ?? DEFAULT_MAX_LINES,
  );
  const maxChars = positiveInteger(
    'maxBufferedChars',
    options.maxBufferedChars ?? DEFAULT_MAX_CHARS,
  );
  const several = request.origins.length > 1;
  const id = crypto.randomUUID();
  const wire = sessionRequest(id, request, several);
  const resourceKey = request.origins[0]?.resourceKey ?? '';
  const deadline = new Error('Log session creation timed out after 120 seconds.');

  const buffer = createLineBuffer(maxLines, maxChars);

  // The table of sources: which source each `n` is. Whole, and outside the buffer and its bounds.
  const table = new Map<number, string>();
  // The source of the line that was read last, kept for the line after it (most lines follow one of the same source).
  let lastN = -1;
  let lastSource = '';
  let lastRecord: SourceRecord | undefined;

  // The sources, in the order the session heard of them, and what is said of the session as a whole.
  const sources = new Map<string, SourceRecord>();
  let sourceList: readonly LogSessionSource[] = [];
  let listStale = false;
  let stalled: LogSessionStalled | undefined;
  let retrying: LogSessionRetrying | undefined;
  /** The list of sources or the counts changed since the stall was read. */
  let stalledStale = false;
  let summary: LogSessionSummary | undefined;
  let dimensions: readonly LogSessionDimension[] | undefined;
  let supportedOptions: LogSessionSupportedOptions = NO_OPTIONS;
  /** The sources that have said their replay is over, by id, for a source that is listed after it said so. */
  const caughtUp = new Set<string>();
  let markers: Markers = 'pending';
  /** How many sources are `live` and hold a slot: while there are some, `stats().live` has a count. */
  let liveSources = 0;
  /** The lines accepted that are not flagged replay and came from a source that was `live`: what `stats().live` says once a source is live. */
  let liveLines = 0;
  /** The sources that are removed, in the order they were removed. */
  const removed = new Set<SourceRecord>();

  // The status.
  let phase: Phase = 'starting';
  let paused = false;
  let failure: LogSessionCause | undefined;
  /** The words the end of the session carried. */
  let endMessage: string | undefined;
  let closed = false;
  let hasNoSession = false;
  /** Something in the snapshot changed that has not been published. */
  let changed = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let deadlineTimer: ReturnType<typeof setTimeout> | undefined;
  /** The latest time a source wrote a line at, in microseconds since the Unix epoch by the clock of its node; 0 for none. The log engine's own lines have the time of another clock. */
  let latest = 0;
  const listeners = new Set<() => void>();
  let isReadableNotified = false;
  let topics: SessionTopics | undefined;
  let creation: CancellablePromise<Session | null> | undefined;
  let closing: Promise<void> | undefined;
  // The payloads of lines that the host numbered (`seq`): the highest that was taken in, and the highest that the host was told of. A window of `ACK_MS` is open from each call to the end of the time before the next may be made.
  let taken = 0;
  let acknowledged = 0;
  let ackTimer: ReturnType<typeof setTimeout> | undefined;
  // Settles when the call that opens the session has answered. The calls of the catalog wait for it. (An executor, not `Promise.withResolvers`: that is ES2024, and this package compiles against ES2020.)
  let opened!: () => void;
  let refused!: (error: unknown) => void;
  const ready = new Promise<void>((resolve, reject) => {
    opened = resolve;
    refused = reject;
  });
  ready.catch(() => undefined);
  let snapshot: LogSessionSnapshot = {
    id,
    state: 'starting',
    paused: false,
    cause: undefined,
    endMessage,
    stalled,
    retrying,
    sources: sourceList,
    dimensions,
    summary,
    options: supportedOptions,
  };

  const notify = (): void => {
    for (const listener of [...listeners]) {
      try {
        listener();
      } catch (error) {
        console.error('A log session listener failed:', error);
      }
    }
  };

  // A source's visual keys, asked of the plugin once per source the session lists and again only when its labels change: a source keeps its object, and a row of the catalog for it gets the same one.
  const visuals = createVisuals(request.sourceVisual);

  const viewOf = (record: SourceRecord): LogSessionSource => {
    if (record.view !== undefined) {
      return record.view;
    }

    const visual = visuals.of(record);
    record.view = {
      id: record.id,
      label: record.label,
      labels: record.labels,
      state: record.state,
      message: record.message,
      code: record.code,
      waitingReason: record.waitingReason,
      replay: record.replay,
      selected: record.selected,
      pinned: record.pinned,
      ...(visual === undefined ? {} : { visual }),
    };
    return record.view;
  };

  /**
   * Forgets the oldest of the removed sources past `MAX_REMOVED` (the ones that the selection pins stay, and count for none), but never one that has a line that is held: a view that reads that line looks its source up in the listing. A source that came back is not
   * removed any more, and is none of them.
   */
  const pruneRemoved = (): void => {
    if (removed.size <= MAX_REMOVED) {
      return;
    }
    let surplus = -MAX_REMOVED;
    for (const record of removed) {
      surplus += Number(!record.pinned);
    }
    const oldestHeld = buffer.oldestSeq();
    let forgot = false;
    for (const record of removed) {
      if (surplus <= 0) {
        break;
      }
      if (!record.pinned && record.lastSeq < oldestHeld) {
        sources.delete(record.id);
        visuals.forget(record.id);
        caughtUp.delete(record.id);
        removed.delete(record);
        surplus--;
        forgot = true;
      }
    }
    if (forgot) {
      lastN = -1;
    }
  };

  /** A new snapshot, and every listener told. The list of sources is rebuilt only when a source changed. */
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
    snapshot = {
      id,
      state: phase === 'ended' || phase === 'failed' ? phase : paused ? 'paused' : phase,
      paused,
      cause: failure,
      endMessage,
      stalled,
      retrying,
      sources: sourceList,
      dimensions,
      summary,
      options: supportedOptions,
    };
    notify();
  };

  /** Changes to the sources, the counts and the declarations alone are published on a short timer: a burst of them is one render. */
  const publishSoon = (): void => {
    if (timer === undefined && !closed) {
      timer = setTimeout(publish, PUBLISH_MS);
    }
  };

  // What a source is, and what the session makes of the word of the host about it.

  const goesLive = (record: SourceRecord): boolean =>
    record.replay === 'live' && isOpening(record.state);

  const setReplay = (record: SourceRecord, replay: LogSourceReplay): void => {
    if (record.replay !== replay) {
      const was = goesLive(record);
      record.replay = replay;
      liveSources += Number(goesLive(record)) - Number(was);
      record.view = undefined;
      listStale = true;
      changed = true;
    }
  };

  /**
   * The source opens again (it was added, was selected again, or got a slot): the host sends the replay of a first opening, and resumes the later ones with none, so a source that was `live` stays so. Only a source that no table entry has spoken for is guessed to
   * replay: a resume reuses the `n` of its opening, which has no entry of its own and no `caught_up` after it, and a restart brings an entry (and flagged lines) that say what it replays.
   */
  const reopens = (record: SourceRecord): void => {
    if (markers === 'yes' && !record.marked && record.replay !== 'live') {
      setReplay(record, 'replaying');
    }
  };

  const setState = (record: SourceRecord, state: LogSessionSourceState): void => {
    if (record.state !== state) {
      const was = goesLive(record);
      const opens = !isOpening(record.state) && isOpening(state);
      if (record.state === 'streaming') {
        record.left = latest;
      }
      record.state = state;
      if (state === 'removed') {
        removed.add(record);
      } else {
        removed.delete(record);
      }
      liveSources += Number(goesLive(record)) - Number(was);
      record.view = undefined;
      listStale = true;
      changed = true;
      if (opens) {
        reopens(record);
      }
    }
  };

  /**
   * The host's word on whether it marks the replays of this session: the answer to the create call, or a table entry or an event that exists only because it does. `yes` is never taken back; the sources heard of before the word was known, which were
   * `unknown`, and that no entry has spoken for, now wait for their own.
   */
  const learnMarkers = (next: 'yes' | 'no'): void => {
    if (markers === next || (markers === 'yes' && next === 'no')) {
      return;
    }
    markers = next;
    if (next === 'yes') {
      for (const record of sources.values()) {
        if (!record.marked && record.replay === 'unknown' && isOpening(record.state)) {
          setReplay(record, 'replaying');
        }
      }
    }
  };

  const addRecord = (next: ParsedSource, heard: Heard): void => {
    const replay: LogSourceReplay = caughtUp.has(next.id)
      ? 'live'
      : markers === 'yes' && isOpening(next.state)
        ? 'replaying'
        : 'unknown';
    const record: SourceRecord = {
      id: next.id,
      label: next.label,
      labels: next.labels,
      state: next.state,
      message: next.message,
      code: next.code,
      waitingReason: next.waitingReason,
      replay,
      selected: next.selected,
      pinned: next.pinned,
      heard,
      marked: false,
      lastSeq: 0,
      latest: 0,
      lagging: false,
      left: latest,
      view: undefined,
    };
    sources.set(next.id, record);
    if (next.state === 'removed') {
      removed.add(record);
    }
    liveSources += Number(goesLive(record));
    listStale = true;
    changed = true;
  };

  /** What the host says of a source: in the answer to the create call or in an event. An event is the stronger word: it is never replaced by the answer, which may have been made before it. */
  const hear = (raw: unknown, heard: typeof FROM_ANSWER | typeof FROM_EVENT): void => {
    const next = parseSource(raw, several);
    if (next === undefined) {
      return;
    }
    const record = sources.get(next.id);
    if (record === undefined) {
      addRecord(next, heard);
    } else if (heard >= record.heard) {
      record.heard = heard;
      if (
        record.label !== next.label ||
        !sameLabels(record.labels, next.labels) ||
        record.message !== next.message ||
        record.code !== next.code ||
        record.waitingReason !== next.waitingReason ||
        record.selected !== next.selected ||
        record.pinned !== next.pinned
      ) {
        record.label = next.label;
        record.labels = next.labels;
        record.message = next.message;
        record.code = next.code;
        record.waitingReason = next.waitingReason;
        record.selected = next.selected;
        record.pinned = next.pinned;
        record.view = undefined;
        listStale = true;
        changed = true;
      }
      setState(record, next.state);
    }
  };

  /** An entry of the table of sources: the `n` it names is that source from now on. A source that no listing has named is made from it, streaming: its lines are the proof. */
  const learnEntry = (raw: unknown): void => {
    if (!isRecord(raw) || typeof raw.n !== 'number') {
      return;
    }
    const origin = typeof raw.origin === 'number' ? raw.origin : 0;
    const sourceId = sourceIdOf(origin, typeof raw.id === 'string' ? raw.id : '', several);
    table.set(raw.n, sourceId);
    lastN = -1;
    let record = sources.get(sourceId);
    if (record === undefined) {
      addRecord(
        {
          id: sourceId,
          origin,
          plain: typeof raw.id === 'string' ? raw.id : '',
          kind: '',
          default: false,
          label: typeof raw.label === 'string' && raw.label !== '' ? raw.label : sourceId,
          labels: labelsOf(raw.labels),
          state: phase === 'ended' ? 'ended' : 'streaming',
          message: undefined,
          code: undefined,
          waitingReason: undefined,
          selected: true,
          pinned: false,
        },
        FROM_ENTRY,
      );
      record = sources.get(sourceId);
    } else if (record.labels === NO_LABELS) {
      const labels = labelsOf(raw.labels);
      if (labels !== NO_LABELS) {
        record.labels = labels;
        record.view = undefined;
        listStale = true;
        changed = true;
      }
    }
    if (record === undefined) {
      return;
    }
    // The entry says whether the lines of this opening may be flagged as a replay: it is `true` for every source when the host marks replays, since it comes with the first line, which a source that had nothing to replay writes long after its `caught_up`. So it
    // starts no wait. A flagged line does (see `onLines`). An entry that says no replay (the plugin could not count it, or it is a resume, which has none) ends the guess that one is on the way: a source that was live stays so.
    record.marked = true;
    if (raw.replay === true) {
      learnMarkers('yes');
    } else if (record.replay !== 'live') {
      setReplay(record, 'unknown');
    }
  };

  /** The host's word that the replay of a source is over: it is live from here, and the word is the proof that replays are marked. */
  const hearCaughtUp = (ref: unknown): void => {
    if (!isRecord(ref) || typeof ref.id !== 'string') {
      return;
    }
    const sourceId = sourceIdOf(typeof ref.origin === 'number' ? ref.origin : 0, ref.id, several);
    learnMarkers('yes');
    caughtUp.add(sourceId);
    const record = sources.get(sourceId);
    if (record !== undefined) {
      setReplay(record, 'live');
    }
  };

  /** The session is over, and so is every source that held a slot; one that waited, failed or was removed stays what it was. */
  const endSources = (): void => {
    for (const record of sources.values()) {
      if (isOpening(record.state)) {
        setState(record, 'ended');
      }
    }
  };

  const setSummary = (next: LogSessionSummary): void => {
    if (summary === undefined || !sameSummary(summary, next)) {
      summary = next;
      stalledStale = true;
      changed = true;
    }
  };

  const begin = (): void => {
    if (phase === 'starting') {
      phase = 'streaming';
      publish();
    }
  };

  const fail = (next: LogSessionCause): void => {
    if (phase !== 'failed') {
      phase = 'failed';
      failure = next;
      publish();
    }
  };

  /** The session ended, as the host says it (an event, or the answer to the create call): with the state and the cause the contract gives its cause. Nothing follows an end, whatever the cause. */
  const finish = (cause: unknown, message: unknown): void => {
    if (phase === 'starting' || phase === 'streaming') {
      const end = endOf(cause, message);
      phase = end.state;
      failure = end.cause;
      endMessage = end.message;
      endSources();
      publish();
    }
  };

  /**
   * The creation failed, so nothing that the host sent for the session is the session's: the host let it go, and its lines and events are of a session that was never made. The lines held, and what the table, the events and the counts said of the sources, are
   * dropped (the contract's rule for a window whose creation fails).
   */
  const discard = (): void => {
    buffer.clear();
    table.clear();
    lastN = -1;
    lastRecord = undefined;
    sources.clear();
    removed.clear();
    caughtUp.clear();
    liveSources = 0;
    liveLines = 0;
    summary = undefined;
    listStale = true;
    stalledStale = true;
    changed = true;
  };

  /**
   * The creation failed, so the host has no session of this window: there is nothing to acknowledge and nothing to close, and what was sent for it is dropped. The session fails with the cause, unless the creation was overtaken (the session was closed, its plugin
   * stopped or its stream broke while the plugin was making it) and the host told the end of the session before it answered: the state that end gave is the session's, which the cause of the answer would only hide.
   */
  const refuse = (cause: LogSessionCause, overtaken = false): void => {
    hasNoSession = true;
    topics?.release();
    clearTimeout(ackTimer);
    ackTimer = undefined;
    discard();
    if (overtaken && (phase === 'ended' || phase === 'failed')) {
      publish();
      return;
    }
    fail(cause);
  };

  const failCreate = (error: unknown): void => {
    if (isRecord(error) && error.cause === deadline) {
      refuse({ stage: 'create', message: deadline.message });
      return;
    }
    const app = parseAppError(error);
    refuse(
      { stage: 'create', message: app.detail || app.title, failureClass: app.code, error: app },
      app.type === ErrorTypes.SESSION_NOT_FOUND,
    );
  };

  /** Lines the host dropped, counted for the `n` it names. */
  const dropByHost = (drops: ReadonlyArray<readonly [n: number, count: number]>): void => {
    const bySource = new Map<string, number>();
    for (const [n, lost] of drops) {
      const source = table.get(n) ?? '';
      bySource.set(source, (bySource.get(source) ?? 0) + lost);
    }
    buffer.dropByHost(bySource);
  };

  /** Something is readable: a line, or the count of lines that were lost, which a batch with no line says. */
  const notifyReadable = (): void => {
    if (!isReadableNotified && !paused && !closed && buffer.readable()) {
      isReadableNotified = true;
      notify();
    }
  };

  /**
   * Tells the host the highest payload of lines taken in, if it has not been told, and if the window since the last call is over: calls are made at most every `ACK_MS`, and the call that ends a window is the one for what came in while it was open, so that the
   * host hears of the last payload whatever its pace. A call that fails is of no matter: the host bounds what it sends until it hears, and the next call covers it.
   */
  const acknowledge = (): void => {
    if (closed || ackTimer !== undefined || taken === acknowledged) {
      return;
    }
    acknowledged = taken;
    void AckLines(plugin, connection, id, taken).catch(() => undefined);
    ackTimer = setTimeout(() => {
      ackTimer = undefined;
      acknowledge();
    }, ACK_MS);
  };

  const onLines = (data: unknown): void => {
    if (closed) {
      return;
    }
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
    // The table comes first: every line of this payload that names an `n` finds it described, here or before.
    if (Array.isArray(payload.sources)) {
      for (const entry of payload.sources) {
        learnEntry(entry);
      }
    }
    // What the host dropped stands where its payload stood, after the lines held and before the lines of this payload: the numbers of the lines it counted are used, so that a jump in `seq` says where, and a read ends there.
    const lost = dropsOf(payload.dropped);
    if (lost.length > 0) {
      dropByHost(lost);
    }
    let accepted = 0;
    // A line of a source whose change the snapshot does not say yet: the reader reads the listing with the lines it is told of, so the change is published before it is told.
    let unpublished = false;
    if (Array.isArray(payload.lines)) {
      for (const raw of payload.lines) {
        if (!isRecord(raw) || typeof raw.n !== 'number') {
          continue;
        }
        if (raw.n !== lastN) {
          lastN = raw.n;
          lastSource = table.get(raw.n) ?? '';
          lastRecord = lastSource === '' ? undefined : sources.get(lastSource);
        }
        const text = typeof raw.text === 'string' ? raw.text : '';
        const replay = raw.replay === true;
        if (typeof raw.ts === 'number' && raw.ts > 0 && raw.origin !== SYSTEM) {
          latest = Math.max(latest, raw.ts);
          if (lastRecord !== undefined) {
            lastRecord.latest = Math.max(lastRecord.latest, raw.ts);
            lastRecord.lagging = !replay && raw.ts < latest - BEHIND_MS * 1000;
          }
        }
        // A flagged line is a replay on its way, and starts the wait for the `caught_up` that follows it, however the source stood before (a restart replays again).
        if (replay && lastRecord !== undefined && lastRecord.replay !== 'replaying') {
          setReplay(lastRecord, 'replaying');
        }
        unpublished ||= lastRecord !== undefined && lastRecord.view === undefined;
        // The rate's lines: not flagged replay, from a source whose replay the host said is over. Counted here, when the line is accepted, not when it is read: a view that is away reads late, a bound drops lines it never read, and neither
        // changes how fast the source writes.
        if (!replay && lastRecord !== undefined && goesLive(lastRecord)) {
          liveLines++;
        }
        const line = buffer.push({
          source: lastSource,
          timestamp: timestampOf(raw.ts),
          text,
          level: typeof raw.level === 'number' ? LEVELS[raw.level] : undefined,
          origin: (typeof raw.origin === 'number' ? ORIGINS[raw.origin] : undefined) ?? 'current',
          replay,
        });
        if (lastRecord !== undefined) {
          lastRecord.lastSeq = line.seq;
        }
        accepted++;
      }
    }
    buffer.enforceBounds();
    if (phase === 'starting' && accepted > 0) {
      begin();
    } else if (unpublished) {
      publish();
    } else if (changed) {
      publishSoon();
    }
    notifyReadable();
    // The payload is taken in: the lines are held, which is all that the host asks of a window (they need not be on the screen), and the payloads that carry no lines, a drop of the host's, count as the others.
    taken = Math.max(taken, seqOf(payload.seq) ?? 0);
    acknowledge();
  };

  const onEvent = (data: unknown): void => {
    if (closed) {
      return;
    }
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
    switch (payload.type) {
      case 'source_state':
        hear(payload.source, FROM_EVENT);
        break;
      case 'caught_up':
        hearCaughtUp(payload.ref);
        break;
      case 'summary': {
        // An older summary that comes late changes nothing; the same revision is the latest counts (a change of the state of a source is not a change of the revision).
        const next = parseSummary(payload.summary);
        if (next !== undefined && (summary === undefined || next.revision >= summary.revision)) {
          setSummary(next);
        }
        break;
      }
      case 'ready':
        begin();
        return;
      case 'ended':
        finish(payload.cause, payload.message);
        return;
      default:
        return;
    }
    if (changed) {
      publishSoon();
    }
  };

  /** The answer to the create call: the sources and the counts the host listed, the word on replays, and the state of the session. What an event said before it is not taken back. */
  const onCreated = (answer: Session): void => {
    learnMarkers(answer.replay_markers ? 'yes' : 'no');
    for (const info of answer.sources ?? []) {
      hear(info, FROM_ANSWER);
    }
    // An answer that comes after the end of the session is older than it: the sources it lists as opening are over with the session.
    if (phase === 'ended' || phase === 'failed') {
      endSources();
    }
    const counts = parseSummary(answer.summary);
    if (counts !== undefined && (summary === undefined || counts.revision > summary.revision)) {
      setSummary(counts);
    }
    if (answer.status === 'active') {
      begin();
    } else if (answer.status === 'ended') {
      finish(answer.end_cause, answer.end_message);
    }
    if (changed) {
      publishSoon();
    }
  };

  const read = (maxLines: number): LogSessionBatch => {
    if (closed || paused || (!(maxLines >= 1) && buffer.held() > 0)) {
      return { lines: [], dropped: 0, held: buffer.held() };
    }
    const batch = buffer.read(maxLines);
    isReadableNotified = false;
    // A drop of the host's that stands after the last line there was is something to read, and no line holds it: the reader is told.
    if (buffer.held() === 0) {
      notifyReadable();
    }
    return batch;
  };

  const pause = (): void => {
    if (!paused && !closed) {
      paused = true;
      publish();
    }
  };

  const resume = (): void => {
    if (paused && !closed) {
      paused = false;
      isReadableNotified = false;
      publish();
      notifyReadable();
    }
  };

  const close = (): Promise<void> => {
    if (closing !== undefined) {
      return closing;
    }
    // The answer is reserved before anyone is told anything: a subscriber that closes the session in reply to what it hears is handed this promise and starts nothing.
    let finishClosing!: (host: Promise<void>) => void;
    closing = new Promise<void>((resolve) => {
      finishClosing = resolve;
    });
    closed = true;
    clearTimeout(timer);
    timer = undefined;
    clearTimeout(deadlineTimer);
    deadlineTimer = undefined;
    clearTimeout(ackTimer);
    ackTimer = undefined;
    topics?.release();
    buffer.clear();
    table.clear();
    lastN = -1;
    lastRecord = undefined;
    if (phase === 'starting' || phase === 'streaming') {
      phase = 'ended';
      endSources();
    }
    publish();
    listeners.clear();
    const pending = creation;
    finishClosing(
      (async () => {
        if (hasNoSession) {
          return;
        }
        if (pending !== undefined) {
          // The call that opens the session may still be out: cancel it and wait for it to settle, so that the host has retired what it was creating before the close below asks.
          try {
            await pending.cancel();
            await pending.then(
              () => undefined,
              () => undefined,
            );
          } catch {
            // The cancelled call rejects; what matters is that it settled.
          }
        }
        try {
          await observeFrontendOperation(
            'frontend.logs.session',
            { plugin_id: plugin, operation: 'close' },
            CloseSession(plugin, connection, id),
          );
        } catch (error) {
          if (parseAppError(error).status !== 404) {
            throw error;
          }
        }
      })(),
    );
    return closing;
  };

  // A row of the catalog for a source the session lists gets that source's object; one for a source it does not list is asked for its own, and nothing of it is kept.
  const catalog = createCatalog({
    plugin,
    connection,
    id,
    several,
    ready,
    isClosed: () => closed,
    visualOf: (source) => (sources.has(source.id) ? visuals.of(source) : visuals.describe(source)),
  });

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

  // Open. Both topics are subscribed before the call leaves (output the host sends while it is still answering is kept, bounded), and the store takes them over at once: lines and events reach it from the first.
  try {
    const encoded = encodeRequestJSON(wire, [plugin, connection]);
    topics = subscribeSessionTopics(id);
    creation = CreateSession(plugin, connection, encoded);
    observeFrontendOperation(
      'frontend.logs.session',
      { plugin_id: plugin, operation: 'create' },
      creation,
    );
    deadlineTimer = setTimeout(() => {
      void creation?.cancel(deadline);
    }, CREATE_DEADLINE_MS);
    topics.attach({ onLines, onEvent });
    // What was kept while the call was being made is the first snapshot: nobody is subscribed yet, so there is nothing to coalesce for.
    if (changed) {
      publish();
    }
    creation.then(
      (answer) => {
        clearTimeout(deadlineTimer);
        deadlineTimer = undefined;
        opened();
        if (closed) {
          return;
        }
        if (answer === null) {
          refuse({ stage: 'create', message: 'Log provider returned an invalid session.' });
          return;
        }
        onCreated(answer);
      },
      (error: unknown) => {
        clearTimeout(deadlineTimer);
        deadlineTimer = undefined;
        refused(error);
        if (!closed) {
          failCreate(error);
        }
      },
    );
    // What the resource declares of its dimensions and options is asked for each session, beside the call that opens the session: the host answers from what the plugin said when it started, so a plugin that was updated or started again is read again.
    GetSupportedResources(plugin).then(
      (resources) => {
        const resource = resources.find((each) => each.resource === resourceKey);
        if (!closed && resource !== undefined) {
          dimensions = (resource.dimensions ?? []).map(({ key, label }) => ({ key, label }));
          const declared: {
            -readonly [Kind in keyof LogSessionSupportedOptions]: LogSessionSupportedOptions[Kind];
          } = {};
          for (const option of resource.options ?? []) {
            if (option.kind === 'since' || option.kind === 'previous' || option.kind === 'tail') {
              declared[option.kind] = { label: option.label };
            }
          }
          supportedOptions = Object.freeze(declared);
          changed = true;
          publishSoon();
        }
      },
      () => undefined,
    );
  } catch (error) {
    // Nothing is listening and no session exists: the call threw before it left, or its topics could not be subscribed, or what a store was handed while it took over could not be read.
    Promise.resolve(creation?.cancel()).catch(() => undefined);
    refused(error);
    failCreate(error);
  }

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
    pause,
    resume,
    close,
    sources: catalog,
    continuation: () => {
      if (
        !request.origins.every(
          (origin) => origin.reference !== undefined && origin.route !== undefined,
        )
      ) {
        return undefined;
      }
      const {
        tailBudget,
        sinceSeconds: _seconds,
        sinceTime,
        sourceVisual: _visual,
        opening: _opening,
        origins,
        ...rest
      } = request;
      const kept = {
        ...rest,
        origins: origins.map(({ resourceKey: key, resourceId, reference, route }) => ({
          resourceKey: key,
          resourceId,
          reference,
          route,
        })),
      };
      // With no line yet, or before the resource has said that it knows Since, a session that was itself read on begins where it began.
      if (latest === 0 || supportedOptions.since === undefined) {
        return {
          request: { ...kept, ...(sinceTime === undefined ? { tailBudget } : { sinceTime }) },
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
          from = Math.min(from, at > 0 ? Math.floor(at / 1000) : (sinceTime?.getTime() ?? 0));
        }
      }
      const missing = from < newest - REACH_MS;
      return {
        request: { ...kept, sinceTime: new Date((missing ? newest - REACH_MS : from) - BEHIND_MS) },
        missing,
      };
    },
  };
}
