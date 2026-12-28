import { Events, System } from '@wailsio/runtime';
import {
  CheckConnection,
  ConnectConnection,
  StartConnection,
  StopConnection,
} from '../bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper';
import type { Connection, ConnectionStatus } from '../bindings/github.com/omniviewdev/plugin-sdk/pkg/types/models';
import { parseAppError } from '../errors/parseAppError';
import { ErrorTypes, type AppError } from '../errors/types';
import { observeEventsLink, onEventsReconnect, type EventsLink } from '../eventsReconnect';
import { observeFrontendOperation, recordFrontendSpan } from '../telemetry/frontendSpans';
import { VIEW_LINGER_MS } from '../viewdata/limits';
import { tellConnectionReturned } from './returned';
import { connectionSentence } from './connectionSentence';
import { isSilent, noAnswer, silentSentence } from './silentSentence';

/**
 * How long a connection's readiness outlives its last observer: its snapshot and generation, with the lifecycle events still followed,
 * so that a page that returns within it finds the catalog, target and views of the same generation. One linger with the source views.
 */
export const READINESS_LINGER_MS = VIEW_LINGER_MS;

/** How long a check, start or lifecycle event can stand in for a new check while lifecycle events remain observed. */
export const READINESS_FRESH_MS = 30_000;

/** A held error checks at the host's words at most this often: every call of an agent's tells one. */
const HEAL_EVERY_MS = 5_000;

/**
 * A server that stopped answering is asked again, while a page shows the connection, this long after its last answer, for this long after it went silent, and at the slower pace after that, or after a check that
 * took as long as the first pace: it may have run a program that waits for a person. Each wait is up to a fifth longer at random. A window starts no two such checks within the spacing, however many connections are
 * silent.
 */
const PROBE_MS = 5_000;
const PROBE_SLOW_MS = 15_000;
const PROBE_SOON_FOR_MS = 120_000;
const PROBE_SPACING_MS = 500;

type ReadinessTransition = 'check' | 'start' | 'retry' | 'invalidate';

function recordReadinessInvalidation(pluginID: string) {
  const now = Date.now();
  recordFrontendSpan('frontend.connection.readiness', { plugin_id: pluginID, transition: 'invalidate', outcome: 'success' }, now, now, false);
}

export type ConnectionReadinessPhase =
  | 'checking' | 'disconnected' | 'connecting' | 'connected'
  | 'unauthorized' | 'forbidden' | 'not-found' | 'error';

export interface ConnectionReadiness {
  phase: ConnectionReadinessPhase;
  message?: string;
  connection?: Connection;
  connect: () => Promise<void>;
  retry: () => Promise<void>;
  /**
   * What a person's press of Retry does: it starts a connection that is not there, where `retry` only checks. A page gives it as the `retry` of
   * its source, and a read without a press as `reread`. Absent on a host that calls the Retry of a page by itself: a plugin tests for it.
   * Call it from a press alone: it begins a login again that was refused or not finished, and the host does not check that somebody pressed.
   */
  retryByPress?: () => Promise<void>;
}

/** `silent`: the connection's server stopped answering. An entry that was connected stays so (`published`): what its pages read stays, and nothing is sent to it. */
type Snapshot = Pick<ConnectionReadiness, 'phase' | 'message' | 'connection'> & { readonly silent?: boolean };
type Operation = { kind: 'check' | 'start'; promise: Promise<ConnectionStatus>; version: number };
type Entry = {
  pluginID: string;
  connectionID: string;
  key: string;
  snapshot: Snapshot;
  listeners: Set<() => void>;
  users: number;
  version: number;
  generation: number;
  operation?: Operation;
  starts: Set<number>;
  stop?: Promise<Connection>;
  /** When a held error last checked at a word of the host (`heal`), and the check that a word it was too soon for owes. */
  healedAt?: number;
  healLater?: ReturnType<typeof setTimeout>;
  /** Set while a failed connection is tried again and nobody pressed anything (`tryAgain`). */
  trying?: boolean;
  /** A page of this window asked for the connection. One that is only read here is started by nothing here. */
  asked?: boolean;
  /** Set while nobody observes the entry: it lingers until this timer forgets it. */
  idle?: ReturnType<typeof setTimeout>;
  /** When a check or a start last answered, or a lifecycle event last said, what the connection is. */
  heardAt?: number;
  /** When the host found the connection's server no longer answering: kept until it answers again or is disconnected, since a check does not say it. */
  silentSince?: number;
  /** Set while a check that was not done keeps the entry waiting: the host says with its list when that is over. */
  pending?: () => void;
  /** How many starts the host told while one of this window ran. */
  begun?: number;
  /** The wait before a silent server is asked again. */
  probe?: ReturnType<typeof setTimeout>;
  /** Set when the last such check took as long as the first pace. */
  slow?: boolean;
  /**
   * Set once something else than silence failed the connection, such as a sign-in or the program that signs in, or a check waits for a login: no check is repeated by itself until the connection answers, since one
   * may run a program that asks a person.
   */
  held?: boolean;
  /** Event transport continuity in which the snapshot was confirmed. Only callAction uses it. */
  actionEventsEpoch?: number;
};

// JSON tuples keep plugin IDs and opaque connection IDs separate, including slashes.
const entries = new Map<string, Entry>();
const unavailablePlugins = new Map<string, string>();
let activeUsers = 0;
let idleEntries = 0;
// Bumped by the test reset: a release of what was retained before it has nothing left to release.
let resets = 0;
let cancelEvents: (() => void)[] = [];
let generation = 0;
/** When (`performance.now`) the next check of a silent server may start. */
let probeTurn = 0;
let eventsLink: EventsLink = 'unknown';
let actionEventsEpoch = 0;
const actionEventsListeners = new Set<() => void>();
const checking: Snapshot = { phase: 'checking' };

function getEntry(pluginID: string, connectionID: string): Entry {
  const key = JSON.stringify([pluginID, connectionID]);
  let entry = entries.get(key);
  if (!entry) {
    entry = { pluginID, connectionID, key, snapshot: checking, listeners: new Set(), users: 0, version: 0, generation: ++generation, starts: new Set() };
    entries.set(key, entry);
  }
  return entry;
}

/**
 * What an entry holds for what was found. A server that stops answering ends nothing of a connected entry: the host still holds the connection and tries it again, and the rows its pages
 * read are the last known. The sentence says what was found.
 */
const published = (entry: Entry, found: Snapshot): Snapshot => !found.silent ? found
  : entry.snapshot.phase === 'connected' ? { ...found, phase: 'connected' }
    : { phase: found.phase, message: found.message, connection: found.connection };

/** Whether the connection that pages read is another from here: not for a server that goes silent, or answers again, under a connected entry. */
const replaces = (entry: Entry, found: Snapshot): boolean => {
  const next = published(entry, found);
  return !(entry.snapshot.phase === 'connected' && next.phase === 'connected' && (next.silent || entry.snapshot.silent));
};

function publish(entry: Entry, found: Snapshot) {
  const snapshot = published(entry, found);
  if (entry.snapshot.silent && snapshot.phase === 'connected' && !snapshot.silent) {
    tellConnectionReturned(entry.pluginID, entry.connectionID);
  }
  if (entry.snapshot.phase === 'connected' && snapshot.phase !== 'connected') entry.generation = ++generation;
  if (snapshot.phase === 'disconnected' || (snapshot.phase === 'connected' && !snapshot.silent)) {
    entry.silentSince = undefined;
    entry.held = false;
  } else if (!found.silent && (found.phase === 'error' || found.phase === 'unauthorized' || found.phase === 'forbidden' || found.phase === 'connecting')) entry.held = true;
  // An entry that holds an error reads again at the host's next word: a start that joins a running client tells the list and no status.
  if (snapshot.phase === 'error') awaitPending(entry);
  else if (snapshot.phase !== 'connecting' || entry.snapshot.phase === 'error') {
    entry.pending?.();
    entry.pending = undefined;
  }
  entry.snapshot = snapshot;
  probeLater(entry);
  for (const listener of entry.listeners) listener();
}

/**
 * Whether the window asks the connection again by itself: a page shows it, the window is seen, its server stopped answering after it had worked (the host says since when), and nothing holds it (`Entry.held`).
 */
function probed(entry: Entry): boolean {
  return entry.users > 0 && entry.snapshot.silent === true && entry.silentSince !== undefined && !entry.held
    && !(typeof document !== 'undefined' && document.visibilityState === 'hidden');
}

/** Starts the wait before a silent server is asked again. `now`: something says that it may answer by now, so it is asked in its turn without waiting. */
function probeLater(entry: Entry, now = false) {
  if (now) {
    clearTimeout(entry.probe);
    entry.probe = undefined;
  }
  if (entry.probe !== undefined || !probed(entry)) return;
  const wait = now ? 0 : (entry.slow || Date.now() - entry.silentSince! >= PROBE_SOON_FOR_MS ? PROBE_SLOW_MS : PROBE_MS) * (1 + Math.random() / 5);
  const ask = () => {
    entry.probe = undefined;
    if (!probed(entry)) return;
    // The next wait is from the answer of this one.
    void run(entry, 'check', 'resume').catch(() => {}).finally(() => { probeLater(entry); });
  };
  entry.probe = setTimeout(() => {
    entry.probe = undefined;
    if (!probed(entry)) return;
    // A turn is given once the check is due, never while it waits: the waits of others hold nothing back.
    const due = performance.now();
    const turn = Math.max(due, probeTurn);
    probeTurn = turn + PROBE_SPACING_MS;
    if (turn === due) ask();
    else entry.probe = setTimeout(ask, turn - due);
  }, wait);
}

function invalidate(entry: Entry, snapshot: Snapshot, preserveOperation = false) {
  if (replaces(entry, snapshot)) entry.generation = ++generation;
  entry.version++;
  if (!preserveOperation) entry.operation = undefined;
  publish(entry, snapshot);
}

/** Asks again whenever the host tells the list of the plugin, until the entry waits and errs no more. */
function awaitPending(entry: Entry) {
  entry.pending ??= Events.On(`${entry.pluginID}/connection/sync`, ({ sender }) => {
    if (!fromHost(sender) || !entry.users || unavailablePlugins.has(entry.pluginID)) return;
    if (entry.snapshot.phase === 'error') heal(entry);
    else void run(entry, 'check', 'resume').catch(() => {});
  });
}

/**
 * What a held error takes of the host's next word: a connection that is connected again, and nothing else. A page connects when it is told "disconnected", and a start that
 * fails tells another word, so any other answer would go round for ever. A word that comes too soon after a check is read once, when the next check is due.
 */
function heal(entry: Entry) {
  if (entry.operation || entry.healLater !== undefined) return;
  const wait = entry.healedAt === undefined ? 0 : entry.healedAt + HEAL_EVERY_MS - Date.now();
  if (wait > 0) {
    entry.healLater = setTimeout(() => {
      entry.healLater = undefined;
      // The entry may have been let go, or hold no error any more.
      if (entries.get(entry.key) === entry && entry.users && entry.snapshot.phase === 'error' && !unavailablePlugins.has(entry.pluginID)) heal(entry);
    }, wait);
    return;
  }
  entry.healedAt = Date.now();
  const { version } = entry;
  const startedEventsEpoch = actionEventsEpoch;
  void CheckConnection(entry.pluginID, entry.connectionID).then((status) => {
    if (entry.version !== version || status.status !== 'CONNECTED') return;
    entry.heardAt = Date.now();
    entry.actionEventsEpoch = startedEventsEpoch;
    publish(entry, statusSnapshot(status, status.connection ?? entry.snapshot.connection, entry.silentSince));
  }, () => {});
}

function phaseForStatus(status: string): ConnectionReadinessPhase {
  switch (status) {
    case 'CONNECTED': return 'connected';
    case 'DISCONNECTED': return 'disconnected';
    case 'PENDING': return 'connecting';
    case 'UNAUTHORIZED': return 'unauthorized';
    case 'FORBIDDEN': return 'forbidden';
    case 'NOT_FOUND': return 'not-found';
    default: return 'error';
  }
}

function safeMessage(value?: string): string | undefined {
  const message = connectionSentence(value?.trim());
  if (!message) return undefined;
  if (message.startsWith('{') || message.startsWith('[')) return 'The connection operation could not be completed.';
  if (message.length > 512 || /[\r\n]|\bgoroutine\b|\bat\s+\S+\s+\(.*:\d+:\d+\)/.test(message)) {
    return 'The connection operation could not be completed.';
  }
  return message;
}

function statusSnapshot(status: Pick<ConnectionStatus, 'status' | 'error' | 'details'>, connection?: Connection, silentSince?: number): Snapshot {
  const phase = phaseForStatus(status.status);
  return {
    phase,
    connection,
    message: phase === 'error' && connection && silentSince !== undefined && isSilent(status.status, silentSince)
      ? silentSentence(connection.name, silentSince, safeMessage(status.error))
      : safeMessage(status.error || status.details) || (phase === 'error' ? 'The connection is not ready.' : undefined),
  };
}

function failureSnapshot(error: unknown, connection?: Connection, silentSince?: number): Snapshot {
  const parsed = parseAppError(error);
  const phase = parsed.status === 401 ? 'unauthorized'
    : parsed.status === 403 ? 'forbidden'
      : parsed.status === 404 ? 'not-found' : 'error';
  // A start that failed for a known reason, such as a refused port or a host that is not known, keeps its words, and so does a server that answered with an error.
  const message = phase === 'error' && connection && isSilent(parsed.code, silentSince)
    ? silentSentence(connection.name, silentSince, safeMessage(parsed.detail))
    : safeMessage(parsed.detail || parsed.title);
  return { phase, connection, message };
}

/** What was found of a started connection, by this window's own call or by the host's check of it: a class that says that nothing answered is a silent server. A start that failed is not. */
const unanswered = (found: Snapshot, code: string | undefined): Snapshot => found.phase === 'error' && noAnswer(code) ? { ...found, silent: true } : found;

function readinessProblem(phase: ConnectionReadinessPhase, message: string, failure: unknown): AppError {
  if (failure !== undefined) {
    const reported = parseAppError(failure);
    if (reported.code || reported.requestId || reported.type !== ErrorTypes.INTERNAL) return reported;
  }
  const code = phase === 'unauthorized' ? 'UNAUTHORIZED'
    : phase === 'forbidden' ? 'FORBIDDEN'
      : phase === 'not-found' ? 'NOT_FOUND'
        : phase === 'disconnected' ? 'CONNECTION_ERROR' : 'UNAVAILABLE';
  const problem = parseAppError({ code, title: 'Connection not ready', message });
  if (phase === 'not-found') {
    problem.type = ErrorTypes.CONNECTION_NOT_FOUND;
    problem.title = 'Connection not found';
  }
  if (phase !== 'disconnected' && problem.recovery === 'reconnect') problem.recovery = 'none';
  return problem;
}

function invalidatePlugin(pluginID: string, message: string) {
  message = safeMessage(message) || 'The plugin is unavailable.';
  unavailablePlugins.set(pluginID, message);
  for (const entry of entries.values()) {
    if (entry.pluginID === pluginID) {
      recordReadinessInvalidation(pluginID);
      invalidate(entry, { phase: 'error', message, connection: entry.snapshot.connection });
    }
  }
}

function recoverPlugin(pluginID: string) {
  const wasUnavailable = unavailablePlugins.delete(pluginID);
  for (const entry of entries.values()) {
    if (entry.pluginID !== pluginID) continue;
    if (!wasUnavailable && entry.snapshot.phase === 'checking' && entry.operation?.kind === 'check') continue;
    invalidate(entry, { phase: 'checking', connection: entry.snapshot.connection });
    if (entry.users) void run(entry, 'check').catch(() => {});
  }
}

/** The network is back: the silent servers are asked at once, each in its turn. */
function probeNow() {
  // What was queued goes, each as it is asked for now: the turns are given anew, from now.
  probeTurn = 0;
  for (const entry of entries.values()) probeLater(entry, true);
}

/** What stays on the page while nobody pressed anything. */
const failures: readonly ConnectionReadinessPhase[] = ['error', 'unauthorized', 'forbidden', 'not-found'];

/**
 * Tries a connection again whose failure is shown, and nobody pressed anything. The failure stays until there is another answer: told as checking, stopped and
 * connecting, as a check and the page's own start tell it, it would go and come back at each try. A stopped connection
 * that a page asked for is asked for again, as the page would. Whether it is started is the host's to say: it answers with the failure that stands where not.
 */
function tryAgain(entry: Entry) {
  if (entry.operation || entry.trying) return;
  entry.trying = true;
  const { version } = entry;
  const startedEventsEpoch = actionEventsEpoch;
  const take = (found: Snapshot, code: string | undefined) => {
    if (entry.version !== version) return;
    entry.heardAt = Date.now();
    entry.actionEventsEpoch = startedEventsEpoch;
    publish(entry, unanswered(found, code));
    if (found.phase === 'connecting') awaitPending(entry);
  };
  void CheckConnection(entry.pluginID, entry.connectionID)
    .then((status) => {
      if (status.status !== 'DISCONNECTED' || entry.version !== version || !entry.users) return status;
      return entry.asked ? StartConnection(entry.pluginID, entry.connectionID) : undefined;
    })
    .then((status) => { if (status) take(statusSnapshot(status, status.connection ?? entry.snapshot.connection, entry.silentSince), status.status); },
      (error: unknown) => { take(failureSnapshot(error, entry.snapshot.connection, entry.silentSince), parseAppError(error).code); })
    .finally(() => { entry.trying = false; });
}

function recheckActive() {
  if (typeof document !== 'undefined' && document.visibilityState === 'hidden') return;
  for (const entry of entries.values()) {
    if (entry.users && !unavailablePlugins.has(entry.pluginID)) {
      if (failures.includes(entry.snapshot.phase)) tryAgain(entry);
      else void run(entry, 'check', true).catch(() => {});
    }
  }
}

function fromHost(sender: string | undefined): boolean {
  return sender === undefined || sender === '';
}

function advanceActionEventsEpoch() {
  actionEventsEpoch++;
  for (const listener of actionEventsListeners) listener();
}

function listen() {
  if (cancelEvents.length) return;
  cancelEvents = [
    observeEventsLink((link) => {
      if (link !== eventsLink) {
        eventsLink = link;
        advanceActionEventsEpoch();
      }
    }),
    onEventsReconnect(advanceActionEventsEpoch),
    Events.On('connection/status', ({ data, sender }) => {
      if (!fromHost(sender)) return;
      const entry = entries.get(JSON.stringify([data.pluginID, data.connectionID]));
      if (!entry || unavailablePlugins.has(data.pluginID)) return;
      if (entry.stop && data.status !== 'DISCONNECTED') return;
      // An invalidated start can still emit its final event before its RPC settles.
      if (data.status !== 'DISCONNECTED' && entry.starts.size && entry.operation?.kind !== 'start') return;
      // The start of this window has an answer of its own.
      if (data.status === 'PENDING' && entry.operation?.kind === 'start') {
        entry.begun = (entry.begun ?? 0) + 1;
        publish(entry, { phase: 'connecting', connection: entry.snapshot.connection });
        return;
      }
      if (data.status === 'FAILED' && data.since != null) entry.silentSince = Date.parse(data.since);
      // A start that failed with an error says why, in the host's public error: the one its own rejection carries. Both make the same snapshot, so the class of the
      // failure (sign in, access denied, not found) and its sentence stay whichever is heard first, and an event heard after the rejection does not replace them.
      const snapshot = data.status === 'FAILED' && data.error != null
        ? failureSnapshot(data.error, entry.snapshot.connection, entry.silentSince)
        : statusSnapshot({ status: data.status as ConnectionStatus['status'], error: '', details: '' }, entry.snapshot.connection, entry.silentSince);
      // Events outrank responses from checks/starts that began before this event.
      entry.heardAt = Date.now();
      entry.actionEventsEpoch = actionEventsEpoch;
      // Only the host's word of a connection it had started says since when: a start that failed carries no time.
      invalidate(entry, data.since != null && data.error != null ? unanswered(snapshot, parseAppError(data.error).code) : snapshot, data.status === 'CONNECTED');
      if (data.status === 'PENDING') awaitPending(entry);
    }),
    // What the host says of why is its log's: a page is told in words of the window's.
    Events.On('plugin/crash', ({ data, sender }) => {
      if (fromHost(sender)) invalidatePlugin(data.pluginID, 'The plugin stopped unexpectedly.');
    }),
    Events.On('plugin/crash_recovery_failed', ({ data, sender }) => {
      if (fromHost(sender)) invalidatePlugin(data.pluginID, 'Plugin recovery failed.');
    }),
    Events.On('plugin/recovered', ({ data, sender }) => {
      if (fromHost(sender)) recoverPlugin(data.pluginID);
    }),
    Events.On('plugin/state_change', ({ data, sender }) => {
      if (!fromHost(sender)) return;
      if (data.to === 'Running') recoverPlugin(data.pluginID);
      else invalidatePlugin(data.pluginID, 'The plugin is not running.');
    }),
  ];
  if (typeof window !== 'undefined') {
    window.addEventListener('focus', recheckActive);
    window.addEventListener('pageshow', recheckActive);
    window.addEventListener('online', probeNow);
    cancelEvents.push(() => {
      window.removeEventListener('focus', recheckActive);
      window.removeEventListener('pageshow', recheckActive);
      window.removeEventListener('online', probeNow);
    });
  }
  if (typeof document !== 'undefined') {
    document.addEventListener('visibilitychange', recheckActive);
    cancelEvents.push(() => document.removeEventListener('visibilitychange', recheckActive));
  }
}

function stopIfUnused() {
  if (activeUsers || idleEntries) return;
  for (const cancel of cancelEvents) cancel();
  cancelEvents = [];
  eventsLink = 'unknown';
  unavailablePlugins.clear();
}

function retain(entry: Entry) {
  if (entry.idle !== undefined) {
    clearTimeout(entry.idle);
    entry.idle = undefined;
    idleEntries--;
  }
  entries.set(entry.key, entry);
  entry.users++;
  activeUsers++;
  listen();
  const retainedAt = resets;
  return () => {
    if (retainedAt !== resets) return;
    entry.users--;
    activeUsers--;
    if (entry.users) return;
    // Nobody observes it now. It keeps its snapshot and its generation, and the events keep it current, until the linger ends:
    // within it only a lifecycle event or an answer that says the connection changed moves the generation.
    idleEntries++;
    entry.idle = setTimeout(() => {
      entry.idle = undefined;
      idleEntries--;
      invalidate(entry, checking);
      if (entries.get(entry.key) === entry) entries.delete(entry.key);
      stopIfUnused();
    }, READINESS_LINGER_MS);
  };
}

/**
 * Whether another start took the place of this window's, which the host cancelled for it, as Start over does: then the entry goes on as one that connects. The host's word of that start is heard before the answer to this one or after it.
 */
async function startsAnew(entry: Entry, version: number): Promise<boolean> {
  const { begun } = entry;
  const found = await CheckConnection(entry.pluginID, entry.connectionID).catch(() => undefined);
  if (entry.version !== version) return true;
  if (found?.status === 'CONNECTED') publish(entry, statusSnapshot(found, found.connection ?? entry.snapshot.connection));
  else if (found?.status === 'PENDING' || entry.begun !== begun) {
    publish(entry, { phase: 'connecting', connection: entry.snapshot.connection });
    awaitPending(entry);
  } else return false;
  entry.heardAt = Date.now();
  return true;
}

/**
 * A `background` check keeps a connected entry's snapshot until its answer. A `resume` check keeps any entry's snapshot: an entry that
 * is observed again within its linger shows what it showed, which the events kept current, and the check catches what nobody announced.
 */
function run(entry: Entry, kind: Operation['kind'], background: boolean | 'resume' = false, transition: ReadinessTransition = kind, start?: typeof StartConnection): Promise<ConnectionStatus> {
  if (entry.stop) return Promise.reject(new Error('Connection is disconnecting. Wait for it to stop before connecting.'));
  const unavailable = unavailablePlugins.get(entry.pluginID);
  if (unavailable) {
    publish(entry, { phase: 'error', message: unavailable, connection: entry.snapshot.connection });
    return Promise.reject(new Error(unavailable));
  }
  // Checks also join an explicit start. Explicit starts supersede existing checks.
  if (entry.operation && (kind === 'check' || entry.operation.kind === 'start')) return entry.operation.promise;
  const version = ++entry.version;
  const startedEventsEpoch = actionEventsEpoch;
  if (background !== 'resume' && !entry.snapshot.silent && (!background || entry.snapshot.phase !== 'connected')) {
    publish(entry, { phase: kind === 'start' ? 'connecting' : 'checking', connection: entry.snapshot.connection });
  }
  if (kind === 'start') entry.starts.add(version);
  const asked = performance.now();
  const promise = Promise.resolve().then(() => {
    if (entry.version !== version) throw new Error('Connection readiness changed before the operation began.');
    return kind === 'start'
      ? (start ?? StartConnection)(entry.pluginID, entry.connectionID)
      : CheckConnection(entry.pluginID, entry.connectionID);
  })
    .then((status) => {
      if (entry.version === version) {
        // How long it took is kept before what it found is published, which starts the next wait.
        entry.slow = performance.now() - asked >= PROBE_MS;
        entry.heardAt = Date.now();
        entry.actionEventsEpoch = startedEventsEpoch;
        // A check that waits, such as for a login, says nothing against what is connected: the pages keep what they show.
        const isPending = kind === 'check' && status.status === 'PENDING';
        if (isPending) entry.held = true;
        if (!isPending || entry.snapshot.phase !== 'connected') {
          publish(entry, unanswered(statusSnapshot(status, status.connection ?? entry.snapshot.connection, entry.silentSince), status.status));
          if (isPending) awaitPending(entry);
        }
      }
      return status;
    }, async (error: unknown) => {
      if (kind === 'start' && entry.version === version && parseAppError(error).code === 'CANCELLED' && await startsAnew(entry, version)) throw error;
      if (entry.version === version) {
        entry.slow = performance.now() - asked >= PROBE_MS;
        entry.heardAt = Date.now();
        publish(entry, unanswered(failureSnapshot(error, entry.snapshot.connection, entry.silentSince), parseAppError(error).code));
      }
      throw error;
    })
    .finally(() => {
      if (kind === 'start') entry.starts.delete(version);
      if (entry.operation?.version === version) entry.operation = undefined;
    });
  entry.operation = { kind, promise, version };
  return observeFrontendOperation('frontend.connection.readiness', { plugin_id: entry.pluginID, transition }, promise);
}

/**
 * Internal hook adapter. A connection nobody observes keeps its readiness for READINESS_LINGER_MS, and a mount within it shows that
 * readiness at once. Unless a check or a lifecycle event confirmed it within READINESS_FRESH_MS, the mount checks it in the background.
 * After the linger a mount checks afresh, never trusting an earlier mount's readiness.
 */
export function connectionReadinessStore(pluginID: string, connectionID: string) {
  const connect = async (start?: typeof StartConnection) => {
    const entry = getEntry(pluginID, connectionID);
    const release = retain(entry);
    entry.asked = true;
    try { await run(entry, 'start', false, 'start', start); } catch { /* Failure is exposed through the snapshot. */ }
    finally { release(); }
  };
  return {
    getSnapshot: () => getEntry(pluginID, connectionID).snapshot,
    subscribe: (listener: () => void) => {
      const entry = getEntry(pluginID, connectionID);
      const first = entry.users === 0;
      const lingering = entry.idle !== undefined;
      // An entry that waits for a check (`checking`) is never fresh.
      const fresh = lingering && entry.snapshot.phase !== 'checking'
        && entry.heardAt !== undefined && Date.now() - entry.heardAt < READINESS_FRESH_MS;
      const release = retain(entry);
      entry.listeners.add(listener);
      if (first && !fresh) {
        if (lingering && failures.includes(entry.snapshot.phase)) tryAgain(entry);
        else void run(entry, 'check', lingering && 'resume').catch(() => {});
      }
      // A page that shows a silent server again does not wait for the next turn.
      else if (first) probeLater(entry, true);
      return () => {
        entry.listeners.delete(listener);
        release();
      };
    },
    connect: async () => connect(),
    retryByPress: async () => connect(ConnectConnection),
    retry: async () => {
      const entry = getEntry(pluginID, connectionID);
      const release = retain(entry);
      try { await run(entry, 'check', false, 'retry'); } catch { /* Failure is exposed through the snapshot. */ }
      finally { release(); }
    },
  };
}

/** Tells `changed` what becomes of what is already known of a connection, and asks nothing: no check is made for it. */
export function followConnectionSnapshot(pluginID: string, connectionID: string, changed: () => void): () => void {
  const entry = getEntry(pluginID, connectionID);
  const release = retain(entry);
  entry.listeners.add(changed);
  return () => {
    entry.listeners.delete(changed);
    release();
  };
}

/** Check connection readiness before non-React I/O. This never starts a connection. */
export async function requireConnectionReady(pluginID: string, connectionID: string): Promise<void> {
  const entry = getEntry(pluginID, connectionID);
  const release = retain(entry);
  try {
    try { await run(entry, 'check', true); } catch { /* Use the same classified state as the UI. */ }
    if (entry.snapshot.phase !== 'connected' || entry.snapshot.silent) {
      throw new Error(entry.snapshot.message || `Connection ${connectionID} is ${entry.snapshot.phase}. Connect before continuing.`);
    }
  } finally { release(); }
}

type ReadinessWaitOptions = {
  readonly pinGeneration?: boolean;
  /** Withdraw this waiter before dispatch without cancelling the shared connection check. */
  readonly signal?: AbortSignal;
};

/** Keep lifecycle events observed until I/O completes. Pinned operations also fence the readiness check and carry structured refusals. */
export function withConnectionReady<T>(
  pluginID: string,
  connectionID: string,
  operation: () => Promise<T>,
  options?: ReadinessWaitOptions,
): Promise<T> {
  return withReadyConnection(pluginID, connectionID, operation, options);
}

/** Internal to callAction: a fresh, event-tracked connected snapshot can replace its readiness check. */
export function withActionConnectionReady<T>(
  pluginID: string,
  connectionID: string,
  operation: () => Promise<T>,
  beforeDispatch?: () => Promise<void>,
): Promise<T> {
  return withReadyConnection(pluginID, connectionID, operation, { pinGeneration: true, reuseFreshSnapshot: true, beforeDispatch });
}

function freshConnected(entry: Entry): boolean {
  if (entry.snapshot.phase !== 'connected' || entry.snapshot.silent || entry.stop || entry.operation || entry.starts.size
    || unavailablePlugins.has(entry.pluginID) || entry.heardAt === undefined
    || entry.actionEventsEpoch !== actionEventsEpoch) return false;
  // Browsers can miss the closure of an initial socket that predated observation. Only desktop Wails has a native event bridge.
  if (eventsLink !== 'up' && (eventsLink !== 'unknown' || typeof window === 'undefined' || !System.IsDesktop())) return false;
  const age = Date.now() - entry.heardAt;
  return age >= 0 && age < READINESS_FRESH_MS;
}

function resetBeforeStart(connectionID: string): Error {
  const message = `Connection ${connectionID} changed before the operation began.`;
  return Object.assign(new Error(message), parseAppError({ code: 'RESET_REQUIRED', title: 'Connection changed', message }));
}

function readyGeneration(entry: Entry, generation: number, eventsEpoch: number | undefined): boolean {
  return entry.generation === generation && entry.snapshot.phase === 'connected'
    && (eventsEpoch === undefined || eventsEpoch === actionEventsEpoch);
}

/** Observe the already ready route across an action's result lifetime. */
export function watchActionConnectionReadiness(pluginID: string, connectionID: string, invalidated: () => void): () => void {
  const entry = entries.get(JSON.stringify([pluginID, connectionID]));
  if (!entry || entry.snapshot.phase !== 'connected' || entry.snapshot.silent) {
    invalidated();
    return () => {};
  }

  const { generation } = entry;
  const epoch = actionEventsEpoch;
  const release = retain(entry);
  const stop = () => {
    if (!actionEventsListeners.delete(check)) return;
    entry.listeners.delete(check);
    release();
  };
  const check = () => {
    if (readyGeneration(entry, generation, epoch) && !entry.snapshot.silent) return;
    stop();
    invalidated();
  };
  entry.listeners.add(check);
  actionEventsListeners.add(check);
  return stop;
}

function waitForProbe(probe: Promise<ConnectionStatus>, signal: AbortSignal): Promise<ConnectionStatus> {
  return new Promise((resolve, reject) => {
    const abort = () => { reject(signal.reason); };
    if (signal.aborted) abort();
    else signal.addEventListener('abort', abort, { once: true });
    void probe.then(value => {
      signal.removeEventListener('abort', abort);
      resolve(value);
    }, error => {
      signal.removeEventListener('abort', abort);
      reject(error);
    });
  });
}

async function withReadyConnection<T>(
  pluginID: string,
  connectionID: string,
  operation: () => Promise<T>,
  { pinGeneration = false, reuseFreshSnapshot = false, beforeDispatch, signal }: ReadinessWaitOptions & {
    readonly reuseFreshSnapshot?: boolean;
    readonly beforeDispatch?: (() => Promise<void>) | undefined;
  } = {},
): Promise<T> {
  signal?.throwIfAborted();
  const entry = getEntry(pluginID, connectionID);
  const initialGeneration = entry.generation;
  // Linger also keeps lifecycle events observed. Retaining a cold entry is not itself an observation.
  const reuse = reuseFreshSnapshot && (entry.users > 0 || entry.idle !== undefined) && freshConnected(entry);
  const release = retain(entry);
  try {
    // Let callAction arm cancellation, then confirm readiness again before dispatch.
    if (reuse) await undefined;
    const check = reuse && (entry.generation !== initialGeneration || freshConnected(entry))
      ? undefined : run(entry, 'check', true);
    const checkVersion = entry.version;
    let checkFailure: unknown;
    if (check) {
      try { await (signal === undefined ? check : waitForProbe(check, signal)); }
      catch (cause) { checkFailure = cause; }
    }
    signal?.throwIfAborted();
    const { phase, message, silent } = entry.snapshot;
    if (phase !== 'connected' || silent) {
      const detail = message || `Connection ${connectionID} is ${phase}. Connect before continuing.`;
      const refusal = new Error(detail);
      throw pinGeneration
        ? Object.assign(refusal, readinessProblem(phase, detail, checkVersion === entry.version ? checkFailure : undefined))
        : refusal;
    }
    const startedGeneration = entry.generation;
    if (pinGeneration && startedGeneration !== initialGeneration) {
      throw resetBeforeStart(connectionID);
    }
    const startedEventsEpoch = reuseFreshSnapshot ? actionEventsEpoch : undefined;
    if (beforeDispatch) {
      await beforeDispatch();
      if (!readyGeneration(entry, startedGeneration, startedEventsEpoch) || entry.snapshot.silent) {
        throw resetBeforeStart(connectionID);
      }
    }
    // A server that goes silent after the operation was sent changes nothing of what it answered, and the person is not told to send it again.
    const result = await operation();
    if (!readyGeneration(entry, startedGeneration, startedEventsEpoch)) {
      throw new Error(`Connection ${connectionID} changed while the operation was in progress. Retry after connecting.`);
    }
    return result;
  } finally { release(); }
}

/** Internal resource-I/O fence; reading does not create or retain a store entry. */
export function getConnectionReadinessGeneration(pluginID: string, connectionID: string): number | undefined {
  return entries.get(JSON.stringify([pluginID, connectionID]))?.generation;
}

export function isConnectionReadinessCurrent(pluginID: string, connectionID: string, expectedGeneration: number | undefined): boolean {
  const entry = entries.get(JSON.stringify([pluginID, connectionID]));
  return expectedGeneration !== undefined && entry?.generation === expectedGeneration && entry.snapshot.phase === 'connected';
}

/** Pin a live generation for repeated reads without rebuilding the route key on each check. */
export function captureConnectionReadiness(pluginID: string, connectionID: string): { readonly generation: number; current(): boolean } | undefined {
  const key = JSON.stringify([pluginID, connectionID]);
  const entry = entries.get(key);
  if (entry) {
    const generation = entry.generation;
    return { generation, current: () => entries.get(key) === entry && readyGeneration(entry, generation, undefined) && !entry.snapshot.silent };
  }
}

/** Preserve useConnection's status return value while sharing explicit starts. */
export async function startConnectionWithReadiness(pluginID: string, connectionID: string): Promise<ConnectionStatus> {
  const entry = getEntry(pluginID, connectionID);
  const release = retain(entry);
  try { return await run(entry, 'start'); }
  finally { release(); }
}

/** Block consumers immediately, including while a previous check/start is pending. */
export function stopConnectionWithReadiness(pluginID: string, connectionID: string): Promise<Connection> {
  const entry = getEntry(pluginID, connectionID);
  if (entry.stop) return entry.stop;
  const release = retain(entry);
  const stop = Promise.resolve().then(() => StopConnection(pluginID, connectionID)).then(
    (connection) => {
      invalidate(entry, { phase: 'disconnected', connection });
      return connection;
    },
    (error: unknown) => {
      invalidate(entry, failureSnapshot(error, entry.snapshot.connection));
      throw error;
    },
  ).finally(() => {
    entry.stop = undefined;
    release();
  });
  entry.stop = stop;
  invalidate(entry, { phase: 'disconnected', message: 'Disconnecting. Wait for the connection to stop before reconnecting.', connection: entry.snapshot.connection });
  return stop;
}

export function invalidateConnectionReadiness(pluginID: string, connectionID: string, removed = false) {
  const entry = entries.get(JSON.stringify([pluginID, connectionID]));
  if (!entry) return;
  recordReadinessInvalidation(pluginID);
  invalidate(entry, { phase: removed ? 'not-found' : 'checking', connection: removed ? undefined : entry.snapshot.connection });
  if (!removed && entry.users) void run(entry, 'check').catch(() => {});
}

/**
 * Tests only: forget every connection and its linger, and stop listening, as a new window starts. Suites that share this module call
 * it after each test. A release of what was retained before the reset does nothing, so a page that unmounts after it changes no count.
 */
export function resetConnectionReadinessForTests() {
  resets++;
  for (const entry of entries.values()) {
    clearTimeout(entry.idle);
    clearTimeout(entry.probe);
    entry.pending?.();
    // An answer to an operation started before the reset is not published.
    entry.version++;
  }
  entries.clear();
  actionEventsListeners.clear();
  activeUsers = 0;
  idleEntries = 0;
  probeTurn = 0;
  stopIfUnused();
}
