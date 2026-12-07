import { nameText } from '../connectionName';
import type { ConnectionsApi, StateRecord } from './api';
import type { ConnectionBusy, ConnectOutcome, HostConnection } from './types';
import { detailOf, failureOf, labelsOf, NOT_LISTED, nameOf, outcomeOfStatus, refusalOf, sameLabels, stateOfReadiness, NO_ANSWER, verdictOfError, verdictOfStatus, type FailedState, type Verdict } from './words';

// What the window knows of the connections of every plugin (HM1), and what it does to learn more: one list, read from the host, with a start of this window that is running shown as connecting. Framework-free, like `pluginStore.ts`:
// React reads it through `useSyncExternalStore` (`getSnapshot` is the same object until something in it changes), and the host is injected (`ConnectionsApi`), so the rules here are tests with no runtime and no host.
//
// THE LIST is what the last read that worked said (`GetAllConnectionStates`: a readiness word and the host's error for each connection of each plugin), sorted by plugin, then by name, then by key. A window that
// has never read has an empty list and `loaded: false`, so an empty window is never mistaken for a plugin with no connections; a read that failed keeps the list and says `failed: true`.
//
// READS. A read that is asked for while another is in flight shares it, unless the host has changed since that one began (an event was heard, or a start of this window ended): a read that began before the change may
// not have seen it, so the next is a new one. Two reads can then be in flight, and the one that began first never overwrites what the one that began last has already said (the generation counter).
//
// STARTS. `connect` marks the connection `connecting` at once and keeps the mark until the read that follows the start has landed, whether the start worked or failed, so a list never goes back to the state it had before the
// start in between. The store keeps no memory of a failed start: the host does (its list says FAILED, with its own `readinessError`, the public form of why, and `connection/status` tells every window that something changed),
// so a connection is what the last list said, whichever window made the start, and a list that says something else the next time is believed. The one thing that comes from the start itself is the answer of `connect`: its
// rejection (or the status it answered) is worded for the caller, given to it and not stored.
//
// HOLDS. A verb that is not a start (a check, a stop, a removal: `verbs.ts`) holds the connection while it runs: the list says what it is doing (`busy`) and every other verb on the connection, a start included, is refused with a
// sentence until it is over, so a connection is never started while it is stopped, nor stopped while it is removed. A hold is let go like a start's mark, after the read that follows the verb has landed. A connection that is connecting, here
// or in another window, is never held: the host's own stop waits behind a start that does not end (backend catalog B-56), so the verbs are refused for it instead of waiting.
//
// EVENTS. `attach` keeps the window in step with the host while it lives: the host says that something changed (`connection/status`, and `<plugin>/connection/sync` for each plugin), not what, so every event
// asks for a read, and a burst of them asks for one, 100 ms after the first.

// HEALTH. The host's readiness says what the plugin registered, not whether the server still answers (the SDK's `GetConnectionStatus` never probes the network), so a server that went away stays CONNECTED in the host's list. The store
// asks each connection the host lists as connected whether it is healthy (`check`, the plugin's own `CheckConnection`), by itself, while it is attached: every `HEALTHY_MS` while it is, and with a growing wait (`RETRY_MS` doubling
// to `LOST_MS`) while it is not. One failed probe changes nothing shown (a blip is not an outage); the second in a row shows the connection as what the probe found (`unreachable` for a server that does not answer, or the class of
// the host's error) with the line it gave and the time it was found, and the first probe that finds it healthy shows it connected again. Nothing is asked of a connection that is being started or held by a verb, nor while the window
// is hidden. The health is this window's own and is laid over the host's list like a start's mark; the host's list is not touched.

/** The state of the window's connections. */
export type ConnectionsState = {
  /** A read has finished, whether it worked or not. Until then the list is empty because nothing was asked, not because there is nothing. */
  readonly loaded: boolean;
  /** The last read failed. The list is what the last read that worked said (empty before one). */
  readonly failed: boolean;
  /** Every plugin's connections as the host said them, sorted by plugin id, then name, then key, with a start of this window that is running shown as connecting. The same array until something in it changes. */
  readonly connections: readonly HostConnection[];
};

/** What `hold` answers: the connection is held until `release`, or the sentence of why it is not. */
export type Hold = { readonly ok: true; readonly release: () => Promise<void> } | { readonly ok: false; readonly reason: string };

export type ConnectionsStore = {
  /** The state. The same object until something in it changes. */
  readonly getSnapshot: () => ConnectionsState;
  /** Called after every change of the state, and never for a read or a start that changed nothing. Answers the function that stops it. */
  readonly subscribe: (listener: () => void) => () => void;
  /** Reads the host's list now. Calls that overlap share one read, unless the host changed after it began. Never rejects: a read that failed is `failed: true`. */
  readonly refresh: () => Promise<void>;
  /**
   * Starts a connection of a plugin by its key. A connection that is listed and connected is not started: the answer is `connected`. Otherwise it is `connecting` at once, and the answer comes after the host ended the
   * start AND the list was read again, so whoever routes on it finds the state current. The answer is what the start came to (a failure carries its class and one line that is safe to show); what the connection is afterwards is what
   * the list says, and the store keeps nothing of a failed start of its own. Calls for the same connection that overlap share one start. A connection that a verb holds is not started: the answer is a failure that says so. Never rejects.
   */
  readonly connect: (plugin: string, key: string) => Promise<ConnectOutcome>;
  /**
   * Holds a connection for a verb (`busy`): it is listed with what the verb is doing and nothing else runs on it, until `release`, which reads the list again and only then lets go. Not held, and told why in a sentence: the connection
   * is not listed, another verb holds it, or it is connecting.
   */
  readonly hold: (plugin: string, key: string, busy: Exclude<ConnectionBusy, 'connecting'>) => Hold;
  /**
   * Asks the plugin's backend to load its connections again (`LoadConnections`) and then reads the host's list. Calls for the same plugin that overlap share one. Never rejects: a load that failed is `failed: true` (the host clears the
   * plugin's list for it, and a list with nothing in it must not pass for a plugin with no connections), until the next read that lands.
   */
  readonly reload: (plugin: string) => Promise<void>;
  /** Reads the host's list again after a change of this window's own that is none of a start, a hold or a load (a rename, `verbs.ts`): a read that began before it is not shared, so the list the call waits for saw it. Never rejects. */
  readonly changed: () => Promise<void>;
  /**
   * Keeps the window in step with the host while it lives: reads once, follows `connection/status` and the sync of each plugin `plugins` lists, and reads again 100 ms after the first event of a burst; a plugin that comes after the attach is followed when `onPlugins` says
   * so, and the list is read once more for it. Answers the function that undoes it: nothing is followed or scheduled afterwards and a read in flight changes nothing. Attached twice, one set of events stays until both are undone.
   */
  readonly attach: () => () => void;
};

export type ConnectionsStoreOptions = {
  /** The ids of the plugins whose connection sync is followed, whatever their page is doing: the host tells their list to every window. Read when the store is attached, after every read and when `onPlugins` says they changed. Default: none (the status event is followed all the same). */
  readonly plugins?: (() => readonly string[]) | undefined;
  /** Calls `listener` when the plugins to follow may have changed. Answers the function that stops it, which the store calls when it is undone. Default: never. */
  readonly onPlugins?: ((listener: () => void) => () => void) | undefined;
  /** Runs `run` after `ms` milliseconds; answers the function that cancels it. Default: `setTimeout` and `clearTimeout`. */
  readonly schedule?: ((run: () => void, ms: number) => () => void) | undefined;
  /** Runs `run` after `ms` milliseconds, for the probes of HEALTH (their own, so a test of the events counts only the events' timers). Default: `setTimeout` and `clearTimeout`. */
  readonly probeSchedule?: ((run: () => void, ms: number) => () => void) | undefined;
  /** Whether the window is shown: no probe runs while it is not, and the wait goes on. Default: the document is not hidden. */
  readonly visible?: (() => boolean) | undefined;
  /** The time in milliseconds since the epoch, for when a connection was found not healthy. Default: `Date.now`. */
  readonly now?: (() => number) | undefined;
};

/** How long a burst of events is gathered before the one read it asks for. */
const COALESCE_MS = 100;

/** How long a healthy connection waits for its next probe: two requests a minute for each connected connection. */
export const HEALTHY_MS = 30_000;
/** The wait after the first probe that failed, doubled by each failure after it up to `LOST_MS`. */
export const RETRY_MS = 5_000;
/** The longest wait between probes of a connection that is not healthy. */
export const LOST_MS = 60_000;
/** How long a probe may take before it counts as a failure: a server that never answers is not healthy. */
export const PROBE_TIMEOUT_MS = 10_000;
/** Failures in a row that show a connection as not healthy. */
const FAILURES_SHOWN = 2;

type Health = {
  /** Failures in a row. */
  readonly failures: number;
  /** What the failures found, or undefined while a probe has not failed twice. */
  readonly lost?: { readonly state: FailedState; readonly reason: string; readonly since: number } | undefined;
};

const CONNECTED: ConnectOutcome = { status: 'connected' };

// `localeCompare` with these options, made once: a collator that is built for every comparison is most of the cost of sorting.
const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

/** The id of a connection in the maps here: a tuple, so that a plugin's id and a key that contain slashes or each other never run together. */
const idOf = (plugin: string, key: string): string => JSON.stringify([plugin, key]);

const raw = (a: string, b: string): number => (a < b ? -1 : a > b ? 1 : 0);

/** Plugin, then name, then key: numbers by value and case ignored ("ctx2" before "ctx10", "alpha" before "Beta"). Texts that differ only in case still have one order, so the list never depends on the order the host gave them in. */
function compare(a: HostConnection, b: HostConnection): number {
  return (
    collator.compare(a.plugin, b.plugin) ||
    collator.compare(a.name, b.name) ||
    collator.compare(a.key, b.key) ||
    raw(a.plugin, b.plugin) ||
    raw(a.name, b.name) ||
    raw(a.key, b.key)
  );
}

/** What the host answered, as one sorted list of connections whose state is what the host's readiness says. */
function flatten(answer: Readonly<Record<string, readonly StateRecord[]>>): HostConnection[] {
  const connections: HostConnection[] = [];
  for (const [plugin, records] of Object.entries(answer)) {
    for (const record of records) {
      const { state, reason } = stateOfReadiness(record.readiness, record.readinessError);
      const source = nameText(record.sourceName);
      connections.push({ plugin, key: record.connection.id, name: nameOf(record.connection), ...(source === undefined ? {} : { sourceName: source }), ...(nameText(record.connection.name) === undefined ? { unnamed: true as const } : {}), detail: detailOf(record.connection), labels: labelsOf(record.connection), state, reason });
    }
  }

  return connections.sort(compare);
}

/** `next`, with each connection that is the same as the one `previous` holds for it being that very object, and the whole array being `previous` when nothing differs. */
function reuse(previous: readonly HostConnection[], next: readonly HostConnection[]): readonly HostConnection[] {
  const held = new Map<string, HostConnection>();
  for (const entry of previous) {
    held.set(idOf(entry.plugin, entry.key), entry);
  }

  const kept = next.map((entry) => {
    const before = held.get(idOf(entry.plugin, entry.key));
    return before?.name === entry.name && before.sourceName === entry.sourceName && before.unnamed === entry.unnamed && before.detail === entry.detail && sameLabels(before.labels, entry.labels) && before.state === entry.state && before.reason === entry.reason && before.since === entry.since && before.busy === entry.busy ? before : entry;
  });
  return kept.length === previous.length && kept.every((entry, index) => entry === previous[index]) ? previous : kept;
}

const later = (run: () => void, ms: number): (() => void) => {
  const timer = setTimeout(run, ms);
  return () => {
    clearTimeout(timer);
  };
};

/** A read that is in flight, and the version of the host it began at. */
type Read = { readonly version: number; readonly done: Promise<void> };

/** What `attach` keeps for as long as the window lives. */
type Session = {
  /** Follows the sync of the plugins that are listed now, and of no others. */
  readonly sync: () => void;
  readonly stop: () => void;
};

export function createConnectionsStore(api: ConnectionsApi, options: ConnectionsStoreOptions = {}): ConnectionsStore {
  const schedule = options.schedule ?? later;
  const listeners = new Set<() => void>();
  let snapshot: ConnectionsState = { loaded: false, failed: false, connections: [] };

  // What the host said in the last read that worked, and how reading has gone.
  let host: readonly HostConnection[] = [];
  let hasLoaded = false;
  let didFail = false;
  // What this window does to the connections the host lists: the starts that are running (shown as connecting), and the promise each running start answers by.
  const marks = new Set<string>();
  const attempts = new Map<string, Promise<ConnectOutcome>>();
  // The verbs that hold a connection while they run (`hold`), by connection: what each is doing to it. A start is not one of them: it is a mark and an attempt.
  const holds = new Map<string, Exclude<ConnectionBusy, 'connecting'>>();
  // The probes (HEALTH above): what each connection's last probes found, and the timer of the next one.
  const health = new Map<string, Health>();
  const probes = new Map<string, () => void>();
  const probeLater = options.probeSchedule ?? later;
  const visible = options.visible ?? (() => typeof document === 'undefined' || !document.hidden);
  const now = options.now ?? Date.now;
  // The loads of a plugin's connections that are running (`reload`), by plugin, and the promise each answers by.
  const reloads = new Map<string, Promise<void>>();

  // The reads. `started` counts the reads begun and `newest` is the last one whose answer was taken: an answer is taken only if no later read's has been, so what is said last about the host is what began last.
  // `version` counts what may have changed the host under a read in flight, and `shared` is the read that a call may share (the one that began at the version the host is at).
  let started = 0;
  let newest = 0;
  let version = 0;
  let shared: Read | undefined;

  let attached = 0;
  let session: Session | undefined;

  // A listener that throws is its own fault: it does not stop the others, and it does not turn a read or a start into a rejection.
  const notify = (): void => {
    for (const listener of [...listeners]) {
      if (!listeners.has(listener)) {
        continue;
      }

      try {
        listener();
      } catch (error) {
        console.error('[connections] a listener failed', error);
      }
    }
  };

  /** The host's list with the starts of this window that are running shown as connecting, each connection that a verb holds shown with what the verb is doing (`busy`), and each connection a probe found not healthy shown as what it found. Nothing else is laid over what the host said. */
  const overlay = (): readonly HostConnection[] =>
    host.map((entry): HostConnection => {
      const id = idOf(entry.plugin, entry.key);
      if (marks.has(id)) {
        return { ...entry, state: 'connecting', reason: undefined, busy: 'connecting' };
      }

      const lost = entry.state === 'connected' ? health.get(id)?.lost : undefined;
      const seen = lost === undefined ? entry : { ...entry, state: lost.state, reason: lost.reason, since: lost.since };
      const busy = holds.get(id);
      return busy === undefined ? seen : { ...seen, busy };
    });

  // THE PROBES (HEALTH above).
  const running = new Map<string, Promise<void>>();
  const listed = (plugin: string, key: string): HostConnection | undefined => host.find((entry) => entry.plugin === plugin && entry.key === key);
  const waitOf = (id: string): number => {
    const failures = health.get(id)?.failures ?? 0;
    return failures === 0 ? HEALTHY_MS : Math.min(LOST_MS, RETRY_MS * 2 ** (failures - 1));
  };

  const arm = (plugin: string, key: string, id: string, ms: number): void => {
    probes.get(id)?.();
    probes.set(
      id,
      probeLater(() => {
        probes.delete(id);
        void probe(plugin, key);
      }, ms),
    );
  };

  /** What the plugin says of the connection, or that it said nothing in time. */
  const ask = async (plugin: string, key: string): Promise<Verdict> => {
    let cancel: (() => void) | undefined;
    const late = new Promise<Verdict>((resolve) => {
      cancel = probeLater(() => {
        resolve(NO_ANSWER);
      }, PROBE_TIMEOUT_MS);
    });
    const answer = (async (): Promise<Verdict> => {
      try {
        return verdictOfStatus(await api.check(plugin, key));
      } catch (error) {
        return verdictOfError(error);
      }
    })();
    try {
      return await Promise.race([answer, late]);
    } finally {
      cancel?.();
    }
  };

  const probeNow = async (plugin: string, key: string): Promise<void> => {
    const id = idOf(plugin, key);
    probes.get(id)?.();
    probes.delete(id);
    if (listed(plugin, key)?.state !== 'connected') {
      return;
    }

    if (marks.has(id) || holds.has(id) || !visible()) {
      arm(plugin, key, id, waitOf(id));
      return;
    }

    const verdict = await ask(plugin, key);
    // What the host says now decides: a connection that was stopped or removed meanwhile is nobody's to arm again (`reconcile` has dropped it).
    if (attached === 0 || listed(plugin, key)?.state !== 'connected') {
      return;
    }

    const before = health.get(id);
    if (verdict === undefined) {
      arm(plugin, key, id, waitOf(id));
      return;
    }

    if (verdict.healthy) {
      if (before !== undefined) {
        health.delete(id);
        publish();
      }

      arm(plugin, key, id, HEALTHY_MS);
      return;
    }

    const failures = (before?.failures ?? 0) + 1;
    const lost = failures < FAILURES_SHOWN ? undefined : { state: verdict.state, reason: verdict.reason, since: before?.lost?.since ?? now() };
    health.set(id, { failures, lost });
    publish();
    arm(plugin, key, id, waitOf(id));
  };

  const probe = async (plugin: string, key: string): Promise<void> => {
    const id = idOf(plugin, key);
    const mine = running.get(id) ?? probeNow(plugin, key);
    running.set(id, mine);
    try {
      await mine;
    } finally {
      if (running.get(id) === mine) {
        running.delete(id);
      }
    }
  };

  /** Probes the connections the host lists as connected, and only those: a timer for each, and no memory of a connection that is not. */
  const reconcile = (): void => {
    if (attached === 0) {
      return;
    }

    const live = new Set<string>();
    for (const entry of host) {
      const id = idOf(entry.plugin, entry.key);
      if (entry.state !== 'connected') {
        continue;
      }

      live.add(id);
      if (!probes.has(id) && !running.has(id)) {
        arm(entry.plugin, entry.key, id, waitOf(id));
      }
    }

    for (const id of [...probes.keys()]) {
      if (!live.has(id)) {
        probes.get(id)?.();
        probes.delete(id);
      }
    }

    for (const id of [...health.keys()]) {
      if (!live.has(id)) {
        health.delete(id);
      }
    }
  };

  const publish = (): void => {
    const connections = reuse(snapshot.connections, overlay());
    if (snapshot.loaded === hasLoaded && snapshot.failed === didFail && snapshot.connections === connections) {
      return;
    }

    snapshot = { loaded: hasLoaded, failed: didFail, connections };
    notify();
  };

  /** Takes the answer of a read: the list it said, or that it failed (which keeps the list). */
  const apply = (answer: readonly HostConnection[] | undefined): void => {
    hasLoaded = true;
    if (answer === undefined) {
      didFail = true;
    } else {
      didFail = false;
      host = answer;
    }

    reconcile();
    publish();
  };

  const settle = async (generation: number): Promise<void> => {
    let answer: readonly HostConnection[] | undefined;
    try {
      answer = flatten(await api.states());
    } catch {
      answer = undefined;
    }

    if (generation > newest) {
      newest = generation;
      apply(answer);
    }

    // The plugins may have changed since the list was last read: follow the ones that are there now. A window that was detached meanwhile follows nothing.
    session?.sync();
  };

  const refresh = async (): Promise<void> => {
    if (shared?.version === version) {
      return shared.done;
    }

    started += 1;
    const mine: Read = { version, done: settle(started) };
    shared = mine;
    try {
      await mine.done;
    } finally {
      if (shared === mine) {
        shared = undefined;
      }
    }
  };

  const follow = (): Session => {
    let isLive = true;
    let cancel: (() => void) | undefined;
    const followed = new Map<string, () => void>();

    const onEvent = (): void => {
      if (!isLive) {
        return;
      }

      // The host changed under any read that is in flight, whatever it was.
      version += 1;
      // The first event of a burst asks for the read; the others, until it runs, are covered by it.
      cancel ??= schedule(() => {
        cancel = undefined;
        if (isLive) {
          void refresh();
        }
      }, COALESCE_MS);
    };

    const sync = (initial = false): void => {
      if (!isLive) {
        return;
      }

      try {
        const wanted = new Set(options.plugins?.() ?? []);
        for (const [plugin, stop] of followed) {
          if (!wanted.has(plugin)) {
            stop();
            followed.delete(plugin);
          }
        }

        let arrived = false;
        for (const plugin of wanted) {
          if (!followed.has(plugin)) {
            followed.set(plugin, api.onSync(plugin, onEvent));
            arrived = true;
          }
        }

        // What a plugin told before it was followed is lost: the list is read once more (the attach reads once itself).
        if (arrived && !initial) {
          onEvent();
        }
      } catch (error) {
        console.error('[connections] could not follow the plugins\' connections', error);
      }
    };

    const stopStatus = api.onStatus(onEvent);
    sync(true);
    const stopPlugins = options.onPlugins?.(() => {
      sync();
    });
    return {
      sync,
      stop: () => {
        isLive = false;
        stopStatus();
        stopPlugins?.();
        for (const stop of followed.values()) {
          stop();
        }

        followed.clear();
        cancel?.();
        cancel = undefined;
      },
    };
  };

  const attach = (): (() => void) => {
    // Nothing is counted until the events are followed: an `onStatus` that throws leaves no half-attached store behind.
    if (attached === 0) {
      session = follow();
    }

    attached += 1;
    if (attached === 1) {
      void refresh();
    }

    let isDone = false;
    return () => {
      if (isDone) {
        return;
      }

      isDone = true;
      attached -= 1;
      if (attached === 0) {
        for (const cancel of probes.values()) {
          cancel();
        }

        probes.clear();
        health.clear();
        session?.stop();
        session = undefined;
        // Every read begun so far is over: its answer is not taken, and a call that comes next does not share it.
        newest = started;
        shared = undefined;
      }
    };
  };

  /** What the host said of a start, as the outcome it is. A host that throws, or answers what is not a status, is a failure like any other. */
  const ended = async (plugin: string, key: string): Promise<ConnectOutcome> => {
    try {
      return outcomeOfStatus(await api.start(plugin, key));
    } catch (error) {
      return { status: 'failed', ...failureOf(error) };
    }
  };

  /** Runs the start that `connect` marked, and settles what the window knows once it ended: the list is read again, and only then does the mark go. The outcome is the start's own, whichever way it ended. */
  const finish = async (plugin: string, key: string, id: string): Promise<ConnectOutcome> => {
    const outcome = await ended(plugin, key);
    // A start that ran has asked the server itself: what the probes found before it is not what is true now.
    health.delete(id);
    // The host is not what a read in flight has seen: the start has changed it, so the read below is a new one.
    version += 1;
    await refresh();
    // A start keeps its mark until the read has landed, whether it worked or failed: the list says connecting, then what the host says (connected, or FAILED with its error), and never what it said before the start in between.
    if (marks.delete(id)) {
      publish();
    }

    return outcome;
  };

  const connect = async (plugin: string, key: string): Promise<ConnectOutcome> => {
    const id = idOf(plugin, key);
    const running = attempts.get(id);
    if (running !== undefined) {
      return running;
    }

    // A connection that a verb holds is not started: a start while it is being stopped or removed would undo what the person asked for.
    const entry = snapshot.connections.find((candidate) => candidate.plugin === plugin && candidate.key === key);
    const refusal = holds.has(id) && entry !== undefined ? refusalOf(entry) : undefined;
    if (refusal !== undefined) {
      return { status: 'failed', state: 'failed', reason: refusal };
    }

    if (entry?.state === 'connected') {
      return CONNECTED;
    }

    // Marked, started and registered before anything is told to anyone, so that nobody who hears the mark can start it twice.
    marks.add(id);
    const attempt = finish(plugin, key, id);
    attempts.set(id, attempt);
    publish();
    try {
      return await attempt;
    } finally {
      attempts.delete(id);
    }
  };

  const hold = (plugin: string, key: string, busy: Exclude<ConnectionBusy, 'connecting'>): Hold => {
    const entry = snapshot.connections.find((candidate) => candidate.plugin === plugin && candidate.key === key);
    if (entry === undefined) {
      return { ok: false, reason: NOT_LISTED };
    }

    const refusal = refusalOf(entry);
    if (refusal !== undefined) {
      return { ok: false, reason: refusal };
    }

    // Held and told to everyone before anything else can ask, so that nobody who hears the hold can run a second verb.
    const id = idOf(plugin, key);
    holds.set(id, busy);
    publish();
    return {
      ok: true,
      release: async () => {
        // The host is not what a read in flight has seen: the verb has changed it, so the read below is a new one. The hold goes once it has landed, as a start's mark does, so the list never goes back to what it said before the verb.
        version += 1;
        await refresh();
        holds.delete(id);
        publish();
      },
    };
  };

  /** Asks the plugin's backend to load its connections, and reads the list once it has answered, whether it loaded them or not. */
  const load = async (plugin: string): Promise<void> => {
    let isLoaded = true;
    try {
      await api.load(plugin);
    } catch {
      isLoaded = false;
    }

    // The host is not what a read in flight has seen: the load has changed it.
    version += 1;
    await refresh();
    // The host clears the plugin's list for a load that failed, and a list with nothing in it is not an answer to "what are its connections": the view says they could not be read, until the next read that lands.
    if (!isLoaded) {
      didFail = true;
      publish();
    }
  };

  const reload = async (plugin: string): Promise<void> => {
    const running = reloads.get(plugin);
    if (running !== undefined) {
      return running;
    }

    const mine = load(plugin);
    reloads.set(plugin, mine);
    try {
      await mine;
    } finally {
      reloads.delete(plugin);
    }
  };

  const changed = async (): Promise<void> => {
    // The host is not what a read in flight has seen: the change is this window's own.
    version += 1;
    await refresh();
  };

  return {
    getSnapshot: () => snapshot,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    refresh,
    changed,
    connect,
    hold,
    reload,
    attach,
  };
}
