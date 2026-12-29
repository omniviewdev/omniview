import { parseAppError } from '@omniviewdev/runtime/ui/v2';
import {
  isSilent,
  silentSentence,
} from '../../../../packages/omniviewdev-runtime/src/connection/silentSentence';
import { nameText } from './connectionName';
import type { ConnectionsApi, StateRecord } from './api';
import type { Moves } from './moves';
import type { ConnectionBusy, ConnectionState, ConnectOutcome, HostConnection } from './types';
import {
  CONNECTING,
  detailOf,
  failureOf,
  isLost,
  isReading,
  labelsOf,
  LOGGING_IN,
  loginActOf,
  nameOf,
  NOT_CANCELLED,
  NOT_LISTED,
  outcomeOfStatus,
  refusalOf,
  sameLabels,
  stateOfReadiness,
  verbFailure,
} from './words';
import { labelled, labelOf, type Labelled } from './labels';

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
// or in another window, is never held: the verbs are refused for it, and `cancel` ends its start.
//
// EVENTS. `attach` keeps the window in step with the host while it lives: the host says that something changed (`connection/status`, and `<plugin>/connection/sync` for each plugin), not what, so every event
// asks for a read, and a burst of them asks for one, 100 ms after the first.

/** The state of the window's connections. */
export type ConnectionsState = {
  /** A read has finished, whether it worked or not. Until then the list is empty because nothing was asked, not because there is nothing. */
  readonly loaded: boolean;
  /** The plugins whose connections the last read that worked said, also those that have none. What is said of no other plugin is not known: one that starts, or whose list the host could not read, is not among them. The same set until it changes. */
  readonly read: ReadonlySet<string>;
  /** The plugins whose first list the host does not have yet: they have no row, and that is no word of what they have (`isReading`). Absent: none. */
  readonly reading?: readonly string[] | undefined;
  /** The last read failed. The list is what the last read that worked said (empty before one). */
  readonly failed: boolean;
  /** Every plugin's connections as the host said them, sorted by plugin id, then name, then key, with a start of this window that is running shown as connecting. The same array until something in it changes. */
  readonly connections: readonly HostConnection[];
  /** The connections that left the list and that something open still names, with their labels. Absent: none. */
  readonly gone?: readonly Labelled[] | undefined;
};

/** What `hold` answers: the connection is held until `release`, or the sentence of why it is not. */
export type Hold =
  | { readonly ok: true; readonly release: () => Promise<void> }
  | { readonly ok: false; readonly reason: string };

export type ConnectionsStore = {
  /** The state. The same object until something in it changes. */
  readonly getSnapshot: () => ConnectionsState;
  /** Called after every change of the state, and never for a read or a start that changed nothing. Answers the function that stops it. */
  readonly subscribe: (listener: () => void) => () => void;
  /** What is open changed (`ConnectionsStoreOptions.named`): the labels follow. */
  readonly relabel: () => void;
  /** Reads the host's list now. Calls that overlap share one read, unless the host changed after it began. Never rejects: a read that failed is `failed: true`. */
  readonly refresh: () => Promise<void>;
  /**
   * Starts a connection of a plugin by its key. A connection that is listed and connected is not started: the answer is `connected`. Otherwise it is `connecting` at once, and the answer comes after the host ended the
   * start AND the list was read again, so whoever routes on it finds the state current. The answer is what the start came to (a failure carries its class and one line that is safe to show); what the connection is afterwards is what
   * the list says, and the store keeps nothing of a failed start of its own. Calls for the same connection that overlap share one start. A connection that a verb holds is not started: the answer is a failure that says so. Never rejects.
   */
  readonly connect: (plugin: string, key: string) => Promise<ConnectOutcome>;
  /**
   * `connect` for a start that no person pressed for: the plain start, which the host refuses while a person's disconnect holds, and no sign-in after it, so that nothing opens by itself. A press that comes while it runs starts after it.
   */
  readonly startUnasked: (plugin: string, key: string) => Promise<ConnectOutcome>;
  /** `connect`, for a press that says so: a connection whose login is not done yet is started anew too. The host ends that login first. */
  readonly startOver: (plugin: string, key: string) => Promise<ConnectOutcome>;
  /** Takes back a start under way. The host ends one that runs, in every window, and holds the connection as a disconnect does. One that goes on says why as its `reason`. */
  readonly cancel: (plugin: string, key: string) => Promise<void>;
  /** What this window keeps of the connections that moved: none until the host says one has (`moves.ts`, loaded then). */
  readonly moves: () => Moves | undefined;
  /** Calls `run` with it when it is made, before the window is told of the first move. */
  readonly onMoves: (run: (moves: Moves) => void) => void;
  /**
   * Holds a connection for a verb (`busy`): it is listed with what the verb is doing and nothing else runs on it, until `release`, which reads the list again and only then lets go. Not held, and told why in a sentence: the connection
   * is not listed, another verb holds it, or it is connecting.
   */
  readonly hold: (plugin: string, key: string, busy: Exclude<ConnectionBusy, 'connecting'>) => Hold;
  /**
   * Asks the plugin's backend to load its connections again (`LoadConnections`) and then reads the host's list. Calls for the same plugin that overlap share one. Never rejects: a load that failed is `failed: true` (the host clears the
   * plugin's list for one that the plugin failed, and a list with nothing in it must not pass for a plugin with no connections; it keeps the list where it gave up waiting), until the next read that lands.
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
  /** The connections that something open names (a tab, a session of the panel), by the name it says: one that the list has no more still counts in the labels, so that a new one of its name is not taken for it. */
  readonly named?: (() => ReadonlyArray<Pick<Labelled, 'plugin' | 'key' | 'name'>>) | undefined;
  /** The ids of the plugins whose connection sync is followed, whatever their page is doing: the host tells their list to every window. Read when the store is attached, after every read and when `onPlugins` says they changed. Default: none (the status event is followed all the same). */
  readonly plugins?: (() => readonly string[]) | undefined;
  /** Calls `listener` when the plugins to follow may have changed. Answers the function that stops it, which the store calls when it is undone. Default: never. */
  readonly onPlugins?: ((listener: () => void) => () => void) | undefined;
  /** Runs `run` after `ms` milliseconds; answers the function that cancels it. Default: `setTimeout` and `clearTimeout`. */
  readonly schedule?: ((run: () => void, ms: number) => () => void) | undefined;
};

/** How long a burst of events is gathered before the one read it asks for. */
const COALESCE_MS = 100;
/** How long after each refusal a read of the list is asked again, before the list is said to have failed. */
const ASK_AGAIN_MS = [250, 1000, 3000];

/** The one refusal that waits: the host refuses the WHOLE list while one connection's configuration is changing, which passes, and no event need follow. Every other failure is said at once. */
const isChanging = (error: unknown): boolean => {
  const { code, detail } = parseAppError(error);
  return code === 'UNAVAILABLE' && detail === 'Connection configuration is changing.';
};

const CONNECTED: ConnectOutcome = { status: 'connected' };

/** How long after a start whose answer was lost the list is read again while it says nothing yet, each time twice as long, up to the last. */
const LOST_FIRST_MS = 500;
const LOST_LAST_MS = 5000;
/** How many of those reads in a row may say nothing (they fail, or the host is still reading the plugin's first list) before the start is left as the failure that was thrown. */
const LOST_READS = 30;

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
      const { state, reason, code } = stateOfReadiness(record.readiness, record.readinessError);
      const source = nameText(record.sourceName);
      const found =
        record.readinessSince === undefined ? Number.NaN : Date.parse(record.readinessSince);
      const since = state === 'connected' || Number.isNaN(found) ? undefined : found;
      // A server that went silent, or gave a start no answer in time, is said as the pages say it, without the name that every row shows; a failure with a reason of its own keeps it.
      const silent = state === 'unreachable' && isSilent(record.readinessError?.code, since);
      connections.push({
        plugin,
        key: record.connection.id,
        name: nameOf(record.connection),
        ...(source === undefined ? {} : { sourceName: source }),
        ...(nameText(record.connection.name) === undefined ? { unnamed: true as const } : {}),
        detail: detailOf(record.connection),
        labels: labelsOf(record.connection),
        state,
        ...(record.pending === 'login'
          ? { loggingIn: true as const, face: LOGGING_IN }
          : state === 'connected' && record.pending
            ? { face: CONNECTING }
            : {}),
        ...(record.held ? { held: true as const } : {}),
        ...(record.unanswered ? { unanswered: true as const } : {}),
        reason: silent ? silentSentence(undefined, since, reason) : reason,
        ...(code === undefined ? {} : { code }),
        ...(since === undefined ? {} : { since }),
        latest: record.moveID,
        moved: record.moved ? record.moveID : undefined,
        ...(record.moveCause ? { cause: record.moveCause } : {}),
      });
    }
  }

  return connections.sort(compare);
}

/** `next`, with each connection that is the same as the one `previous` holds for it being that very object, and the whole array being `previous` when nothing differs. */
function reuse(
  previous: readonly HostConnection[],
  next: readonly HostConnection[],
): readonly HostConnection[] {
  const held = new Map<string, HostConnection>();
  for (const entry of previous) {
    held.set(idOf(entry.plugin, entry.key), entry);
  }

  const kept = next.map((entry) => {
    const before = held.get(idOf(entry.plugin, entry.key));
    return before?.name === entry.name &&
      before.label === entry.label &&
      before.sourceName === entry.sourceName &&
      before.unnamed === entry.unnamed &&
      before.detail === entry.detail &&
      sameLabels(before.labels, entry.labels) &&
      before.state === entry.state &&
      before.held === entry.held &&
      before.unanswered === entry.unanswered &&
      before.face === entry.face &&
      before.reason === entry.reason &&
      before.code === entry.code &&
      before.since === entry.since &&
      before.busy === entry.busy &&
      before.notice === entry.notice
      ? before
      : entry;
  });
  return kept.length === previous.length && kept.every((entry, index) => entry === previous[index])
    ? previous
    : kept;
}

const later = (run: () => void, ms: number): (() => void) => {
  const timer = setTimeout(run, ms);
  return () => {
    clearTimeout(timer);
  };
};

/** A read that is in flight, and the version of the host it began at. */
type Read = { readonly version: number; readonly done: Promise<void> };

/** What one read asks: the number of its last ask, and what that ask heard of the plugins whose first list has not come (`said`). */
type Ask = { number: number; said?: { readonly atIt: readonly string[] | undefined } | undefined };

/** Who asks for a start: a person's press (`over` where it says to start a login anew), or the window itself. */
type How = 'press' | 'over' | 'unasked';

const NOT_UNASKED = 'This window starts no connection on its own.';

/** What `attach` keeps for as long as the window lives. */
type Session = {
  /** Follows the sync of the plugins that are listed now, and of no others. */
  readonly sync: () => void;
  readonly stop: () => void;
};

export function createConnectionsStore(
  api: ConnectionsApi,
  options: ConnectionsStoreOptions = {},
): ConnectionsStore {
  const schedule = options.schedule ?? later;
  const listeners = new Set<() => void>();
  let snapshot: ConnectionsState = {
    loaded: false,
    read: new Set(),
    failed: false,
    connections: [],
  };

  // What the host said in the last read that worked, and how reading has gone.
  let host: readonly HostConnection[] = [];
  let hostRead: ReadonlySet<string> = snapshot.read;
  let hasLoaded = false;
  let didFail = false;
  let reading: readonly string[] | undefined;
  // What this window does to the connections the host lists: the starts that are running (shown as connecting), and the promise each running start answers by.
  const marks = new Set<string>();
  const attempts = new Map<string, Promise<ConnectOutcome>>();
  /** The outcomes of starts whose answer was lost: what was thrown says nothing of how they ended. */
  const unheard = new WeakSet<ConnectOutcome>();
  /** The starts under way that a person of this window took back. */
  const takenBack = new Set<string>();
  /** By connection, the last start that took the place of the one under way: it is the answer to all that wait (`finish`). */
  const takeovers = new Map<string, Promise<ConnectOutcome>>();
  /** The running starts that no person pressed for. */
  const unasked = new Set<string>();
  /** Those of them that nobody pressed for since. What the host says of a failure stays on the row meanwhile: it would go and come back with each try. */
  const quiet = new Set<string>();
  // The verbs that hold a connection while they run (`hold`), by connection: what each is doing to it. A start is not one of them: it is a mark and an attempt.
  /** Why a start that a person cancelled goes on, for as long as it does. */
  const kept = new Map<string, string>();
  const holds = new Map<string, Exclude<ConnectionBusy, 'connecting'>>();
  // The loads of a plugin's connections that are running (`reload`), by plugin, and the promise each answers by.
  const reloads = new Map<string, Promise<void>>();
  let moves: Moves | undefined;
  let moved: ((moves: Moves) => void) | undefined;

  // The reads. `started` counts the reads begun and `newest` is the last one whose answer was taken: an answer is taken only if no later read's has been, so what is said last about the host is what began last.
  // `version` counts what may have changed the host under a read in flight, and `shared` is the read that a call may share (the one that began at the version the host is at).
  let started = 0;
  let newest = 0;
  // The ask whose list was taken last: the rows say something of what happened after a read was asked only where it is of a later one. A read that failed leaves them as they were.
  let listedAt = 0;
  let version = 0;
  let shared: Read | undefined;
  /** The reads that wait to ask again (`states`), each with the number of its last ask and what ends the wait with nothing more to ask. */
  const waits = new Set<{ readonly number: number; readonly end: () => void }>();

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

  /** The host's list with the starts of this window that are running shown as connecting, and each connection that a verb holds shown with what the verb is doing (`busy`). Nothing else is laid over what the host said. */
  const overlay = (): readonly HostConnection[] =>
    host.map((entry): HostConnection => {
      const id = idOf(entry.plugin, entry.key);
      if (marks.has(id) && !(quiet.has(id) && entry.reason !== undefined)) {
        return { ...entry, state: 'connecting', reason: kept.get(id), busy: 'connecting' };
      }

      const busy = holds.get(id);
      return busy === undefined ? entry : { ...entry, busy };
    });

  /** What the window knows of a connection by itself, also once it left the list, for as long as something open names it. */
  const known = new Map<string, Labelled>();
  /** Those that something open names and the list has no more. */
  const goneOf = (): readonly Labelled[] => {
    const gone = new Map<string, Labelled>();
    const kept = new Set(host.map(({ plugin, key }) => idOf(plugin, key)));
    for (const { plugin, key, name } of options.named?.() ?? []) {
      const id = idOf(plugin, key);
      if (name !== '' && hostRead.has(plugin) && !kept.has(id)) {
        const row = known.get(id) ?? { plugin, key, name };
        known.set(id, row);
        gone.set(id, row);
      }

      kept.add(id);
    }

    for (const id of known.keys()) {
      if (!kept.has(id)) {
        known.delete(id);
      }
    }

    return [...gone.values()];
  };

  const publish = (left = goneOf()): void => {
    const listed = overlay();
    const connections = reuse(snapshot.connections, labelled(listed, left));
    const saidGone = labelled(left, listed);
    const before = snapshot.gone ?? [];
    const gone =
      saidGone.length === before.length &&
      saidGone.every(
        (one, at) =>
          one.key === before[at].key &&
          one.plugin === before[at].plugin &&
          labelOf(one) === labelOf(before[at]),
      )
        ? before
        : saidGone;
    const read =
      hostRead.size === snapshot.read.size &&
      [...hostRead].every((plugin) => snapshot.read.has(plugin))
        ? snapshot.read
        : hostRead;
    if (
      snapshot.loaded === hasLoaded &&
      snapshot.failed === didFail &&
      snapshot.connections === connections &&
      snapshot.read === read &&
      snapshot.reading === reading &&
      gone === before
    ) {
      return;
    }

    snapshot = {
      loaded: hasLoaded,
      read,
      failed: didFail,
      connections,
      ...(reading === undefined ? {} : { reading }),
      ...(gone.length === 0 ? {} : { gone }),
    };
    notify();
  };

  /** Takes the answer of a read: the list it said, or that it failed (which keeps the list). */
  const apply = (
    answer:
      | { readonly listed: readonly HostConnection[]; readonly read: ReadonlySet<string> }
      | undefined,
    said: Ask['said'],
  ): void => {
    hasLoaded = true;
    // A plugin is read no more only with a list that was read: until then it has said none, and no page of it is opened on no chosen connection. Where the list could not be read, the ones named now are added.
    let atIt = said === undefined ? reading : said.atIt;
    if (answer === undefined && said !== undefined && reading !== undefined) {
      atIt = [...new Set([...reading, ...(said.atIt ?? [])])];
    }

    // The same plugins are the same array, so that a read that changed nothing tells nobody.
    reading = reading?.join('\n') === atIt?.join('\n') ? reading : atIt;

    if (answer === undefined) {
      didFail = true;
    } else {
      didFail = false;
      host = moves?.note(answer.listed, host) ?? answer.listed;
      for (const { plugin, key, name, detail } of host) {
        known.set(idOf(plugin, key), { plugin, key, name, detail });
      }

      hostRead = answer.read;
    }

    publish();
  };

  /** Waits `ms` before asking again after the ask `number`. False where the wait was ended: a later ask's list has landed, or the window left. */
  const pause = async (ms: number, number: number): Promise<boolean> =>
    new Promise<boolean>((resolve) => {
      let cancel: (() => void) | undefined;
      const wait = {
        number,
        end: () => {
          waits.delete(wait);
          cancel?.();
          resolve(false);
        },
      };
      waits.add(wait);
      cancel = schedule(() => {
        waits.delete(wait);
        resolve(true);
      }, ms);
    });

  const endWaitsBefore = (number: number): void => {
    for (const wait of waits) {
      if (wait.number < number) {
        wait.end();
      }
    }
  };

  /** The host's list. `read.said` is what the same ask heard of the plugins whose first list has not come, also where the list then failed. */
  const ask = async (read: Ask) => {
    // Asked before the list: a plugin whose list comes in between is then said to be at it still, and never to have none.
    read.said = undefined;
    if (api.reading !== undefined) {
      const named = await api.reading();
      read.said = { atIt: named?.length ? named : undefined };
    }

    return api.states();
  };

  /** `ask`, made again while a connection is changing. Each ask takes a new number (`read.number`): an answer is as new as the ask that got it. */
  const states = async (read: Ask) => {
    for (const ms of ASK_AGAIN_MS) {
      try {
        return await ask(read);
      } catch (error) {
        // A list asked for later may have landed while this ask was out.
        if (!isChanging(error) || read.number <= newest || !(await pause(ms, read.number))) {
          throw error;
        }

        started += 1;
        read.number = started;
      }
    }

    return ask(read);
  };

  const settle = async (generation: number): Promise<void> => {
    let answer: Parameters<typeof apply>[0];
    const read: Ask = { number: generation };
    try {
      const said = await states(read);
      let listed = flatten(said);
      // Loaded at the first move the host knows of. A window that cannot load it takes the pages of what moved away as those of a disconnected
      // connection are (`HeldPage.tsx`), until a later read can: they would read the objects of the other cluster.
      if (!moves && listed.some((entry) => entry.latest)) {
        try {
          const made = await import('./moves');
          const saved = await api.seenMoves?.read();
          moves ??= made.createMoves(
            api.accept,
            connect,
            changed,
            () => host,
            (next) => {
              host = next;
              publish();
            },
            moved,
            saved === undefined || api.seenMoves === undefined
              ? undefined
              : { saved: saved.seen, made: saved.made, write: api.seenMoves.write },
          );
        } catch {
          listed = listed.map((entry) =>
            entry.latest ? { ...entry, held: true, state: 'disconnected' } : entry,
          );
        }
      }

      answer = {
        listed,
        read: new Set(
          Object.entries(said).flatMap(([plugin, records]) =>
            records.some((record) => record.listUnread === true) ? [] : [plugin],
          ),
        ),
      };
    } catch {
      answer = undefined;
    }

    if (read.number > newest) {
      newest = read.number;
      apply(answer, read.said);
      // A read that only failed ends no wait: the one that waits may still get the list.
      if (answer !== undefined) {
        listedAt = read.number;
        endWaitsBefore(read.number);
      }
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
        console.error("[connections] could not follow the plugins' connections", error);
      }
    };

    const stopStatus = api.onStatus(onEvent);
    // Drawn at once, not after the next read: the pages of a held connection are hidden before anything they read ends.
    const stopHeld = api.onHeld?.((plugin, key, held) => {
      // No read begun before the word is taken: it would undo it.
      newest = started;
      host = host.map((entry): HostConnection =>
        entry.plugin === plugin && entry.key === key
          ? { ...entry, held: held || undefined }
          : entry,
      );
      publish();
      onEvent();
    });
    sync(true);
    const stopPlugins = options.onPlugins?.(() => {
      sync();
    });
    return {
      sync,
      stop: () => {
        isLive = false;
        stopStatus();
        stopHeld?.();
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
        session?.stop();
        session = undefined;
        // Every read begun so far is over: its answer is not taken, and a call that comes next does not share it.
        newest = started;
        shared = undefined;
        endWaitsBefore(Number.POSITIVE_INFINITY);
      }
    };
  };

  /** What the host said of a start, as the outcome it is. A host that throws, or answers what is not a status, is a failure like any other. */
  const ended = async (plugin: string, key: string, start = api.start): Promise<ConnectOutcome> => {
    try {
      return outcomeOfStatus(await start(plugin, key));
    } catch (error) {
      const outcome: ConnectOutcome = {
        status: 'failed',
        ...failureOf(error),
        ...(parseAppError(error).code === 'CANCELLED' ? { cancelled: true as const } : {}),
      };
      if (isLost(error)) {
        unheard.add(outcome);
      }

      return outcome;
    }
  };

  /**
   * A start that needed a sign-in, signed in by the host when the connection's plugin signs its connections in (`api.signIn`: the host opens the sign-in page in the browser and every window shows the code, `signIn.ts`), and started again once the
   * person approved it, still marked as connecting. A host that offers no sign-in, a connection that has none and a sign-in that a person cancelled (`cancelled`) leave the start's own answer; one that was not approved, or failed, says why, as a sign-in that
   * is still needed.
   */
  const signedIn = async (
    plugin: string,
    key: string,
    needed: Extract<ConnectOutcome, { readonly status: 'failed' }>,
  ): Promise<ConnectOutcome> => {
    if (api.signIn === undefined) {
      return needed;
    }

    const result = await api
      .signIn(plugin, key)
      .catch((error: unknown) => ({ status: 'ended', reason: failureOf(error).reason }) as const);
    switch (result.status) {
      case 'signed-in':
        return ended(plugin, key);
      case 'unavailable':
        return needed;
      case 'cancelled':
        return { ...needed, cancelled: true };
      case 'ended':
        return { ...needed, reason: result.reason };
    }
  };

  const rowOf = (plugin: string, key: string) =>
    snapshot.connections.find((candidate) => candidate.plugin === plugin && candidate.key === key);

  /**
   * Connected is connected, whatever became of the start's own answer: it can be lost on the way, and another start can have got through. Not while a login is open, which is what a start over was to end, and not for a person who took the start
   * back: nothing is opened for them.
   */
  const settled = (outcome: ConnectOutcome, row: HostConnection | undefined): ConnectOutcome =>
    row?.state === 'connected' &&
    row.loggingIn !== true &&
    !(outcome.status === 'failed' && outcome.cancelled === true)
      ? CONNECTED
      : outcome;

  /**
   * For a start whose answer was lost, after the read that followed it: reads the list again until one that was asked after the start says that the host is about it no longer. It ends too where another start took its place, where the window is
   * gone, and where the reads go on saying nothing.
   */
  const awaitList = async (
    plugin: string,
    key: string,
    id: string,
    since: number,
    taken: Promise<ConnectOutcome> | undefined,
  ): Promise<void> => {
    let unsaid = 0;
    // A plugin whose first list has not come again (its process was started anew) has no row, which is no word of the start.
    const atItStill = (): boolean => isReading({ reading, connections: host }, plugin);
    for (
      let wait = LOST_FIRST_MS;
      attached > 0 && takeovers.get(id) === taken && unsaid < LOST_READS;
      wait = Math.min(wait * 2, LOST_LAST_MS)
    ) {
      if (
        listedAt > since &&
        !atItStill() &&
        host.find((entry) => entry.plugin === plugin && entry.key === key)?.state !== 'connecting'
      ) {
        return;
      }

      // A list asked for later ends the wait, and so does the window that goes: then there is nothing to ask.
      if (await pause(wait, started)) {
        const asked = started;
        version += 1;
        await refresh();
        unsaid = listedAt > asked && !atItStill() ? 0 : unsaid + 1;
      }
    }
  };

  /** Runs the start that `connect` marked, and settles what the window knows once it ended: the list is read again, and only then does the mark go. The outcome is the start's own, whichever way it ended, or the one after a sign-in (`signedIn`). */
  const finish = async (
    plugin: string,
    key: string,
    id: string,
    how: How,
    prior: ReturnType<typeof rowOf>,
  ): Promise<ConnectOutcome> => {
    let outcome: ConnectOutcome;
    let asked: number;
    let runs: Promise<ConnectOutcome> | undefined = ended(
      plugin,
      key,
      how === 'unasked' ? api.startUnasked : how === 'over' ? api.startOver : undefined,
    );
    let isPress = how !== 'unasked';
    // The kind of failure for which the start asked for a sign-in. The list says it too, in words of its own, and it is no news to the person who cancelled that sign-in.
    let refused: ConnectionState | undefined;
    do {
      const first: ConnectOutcome = await runs;
      outcome =
        isPress &&
        (takeovers.get(id) ?? runs) === runs &&
        first.status === 'failed' &&
        first.state === 'unauthorized'
          ? await signedIn(plugin, key, first)
          : first;
      refused = outcome !== first && first.status === 'failed' ? first.state : undefined;
      // The host is not what a read in flight has seen: the start has changed it, so the read below is a new one.
      version += 1;
      asked = started;
      await refresh();
      // The start whose answer this is: the one that was waited for, or the one after a sign-in.
      if (unheard.has(outcome)) {
        await awaitList(plugin, key, id, asked, takeovers.get(id));
      }

      // A person started over meanwhile: the host ended this start for that one.
      const next: Promise<ConnectOutcome> | undefined = takeovers.get(id);
      runs = next === runs ? undefined : next;
      isPress = true;
    } while (runs !== undefined);

    takeovers.delete(id);
    // Taken back by a person, whose word the lost answer could not say.
    if (takenBack.delete(id) && unheard.has(outcome) && outcome.status === 'failed') {
      outcome = { ...outcome, cancelled: true };
    }

    // A start keeps its mark until the read has landed, whether it worked or failed: the list says connecting, then what the host says (connected, or FAILED with its error), and never what it said before the start in between.
    kept.delete(id);
    if (marks.delete(id)) {
      publish();
    }

    // What the row says of a start that failed is what its caller is told: a start that met a connection the host had lost says nothing of its own, and a start that was given up can say less than the host kept.
    // Where no list asked after the start has landed, the rows say nothing of how it ended.
    const row = listedAt > asked ? rowOf(plugin, key) : undefined;
    // A start that was cancelled where the row still holds the failure of the attempt before ended in that it was cancelled. A new failure is told.
    const isOld =
      outcome.status === 'failed' &&
      outcome.cancelled === true &&
      ((refused !== undefined && row?.state === refused) ||
        (row?.state === prior?.state && row?.reason === prior?.reason));
    // A row that only says that its plugin was silent to a read says nothing against a start: the host says that only of a connection whose start ended connected. So a start that answered connected or that a person took back stands beside it, and one whose answer was lost is connected.
    if (row?.unanswered === true && unheard.has(outcome)) {
      return CONNECTED;
    }

    return row?.reason === undefined ||
      isOld ||
      (row.unanswered === true && (outcome.status === 'connected' || outcome.cancelled === true))
      ? settled(outcome, row)
      : {
          status: 'failed',
          state: row.state as Exclude<
            typeof row.state,
            'connected' | 'connecting' | 'disconnected'
          >,
          reason: row.reason,
        };
  };

  const connect = async (plugin: string, key: string): Promise<ConnectOutcome> =>
    begin(plugin, key, 'press');

  const startUnasked = async (plugin: string, key: string): Promise<ConnectOutcome> =>
    api.startUnasked === undefined
      ? { status: 'failed', state: 'failed', reason: NOT_UNASKED }
      : begin(plugin, key, 'unasked');

  const begin = async (plugin: string, key: string, how: How): Promise<ConnectOutcome> => {
    const id = idOf(plugin, key);
    const running = attempts.get(id);
    if (running !== undefined) {
      // A press that finds the window's own start under way goes on after it: that one signs nothing in.
      if (how === 'over' && rowOf(plugin, key)?.loggingIn === true) {
        // The start under way waits for the very login that is to end: the host ends both, and who waits for that start waits for this one.
        const next = ended(plugin, key, api.startOver).then(async (outcome) => {
          version += 1;
          await refresh();
          return outcome;
        });
        takeovers.set(id, next);
        // What a person took back is the start this one takes the place of, not this one.
        takenBack.delete(id);
        // A press began it, and is nobody's to wait out.
        unasked.delete(id);
        quiet.delete(id);
        return running;
      }

      if (how === 'unasked' || !unasked.has(id)) {
        return running;
      }

      quiet.delete(id);
      publish();
      // A person who cancelled that start cancelled the press that waited behind it too. One that ended for another start (another window started over) leaves the connection connecting or connected, and the press goes on.
      return running.then(async (outcome) => {
        const state = rowOf(plugin, key)?.state;
        return outcome.status === 'failed' &&
          outcome.cancelled === true &&
          state !== 'connecting' &&
          state !== 'connected'
          ? outcome
          : begin(plugin, key, how);
      });
    }

    // A connection that a verb holds is not started: a start while it is being stopped or removed would undo what the person asked for.
    const entry = rowOf(plugin, key);
    const refusal = holds.has(id) && entry !== undefined ? refusalOf(entry) : undefined;
    if (refusal !== undefined) {
      return { status: 'failed', state: 'failed', reason: refusal };
    }

    // Asked by a page on its own, it would connect to what nobody has seen.
    const unseen = moves?.refusal(entry);
    if (unseen) {
      return unseen;
    }

    if (entry?.state === 'connected' && !(how === 'over' && entry.loggingIn === true)) {
      return CONNECTED;
    }

    // Marked, started and registered before anything is told to anyone, so that nobody who hears the mark can start it twice.
    marks.add(id);
    const attempt = finish(
      plugin,
      key,
      id,
      how === 'over' && (entry === undefined || loginActOf(entry) !== 'Start over') ? 'press' : how,
      entry,
    );
    attempts.set(id, attempt);
    if (how === 'unasked') {
      unasked.add(id);
      quiet.add(id);
    }

    publish();
    try {
      return await attempt;
    } finally {
      attempts.delete(id);
      unasked.delete(id);
      quiet.delete(id);
    }
  };

  const hold = (plugin: string, key: string, busy: Exclude<ConnectionBusy, 'connecting'>): Hold => {
    const entry = rowOf(plugin, key);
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
    // The host clears the plugin's list for a load that the plugin failed, and keeps it where it gave up waiting. A list with nothing in it is not an answer to "what are its connections": the view says they could not be read, until the next read that lands.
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
    relabel: () => {
      const left = goneOf();
      if (left.length > 0 || snapshot.gone !== undefined) {
        publish(left);
      }
    },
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
    startUnasked,
    startOver: async (plugin, key) => begin(plugin, key, 'over'),
    cancel: async (plugin, key) => {
      // The start ends with it, and says so itself: what the connection is then is what the list says.
      const id = idOf(plugin, key);
      kept.delete(id);
      if (marks.has(id)) {
        takenBack.add(id);
      }

      publish();
      try {
        await api.cancel?.(plugin, key);
      } catch (error) {
        // A lost answer does not say whether the host took the cancel: the row says nothing of it, and the start stays taken back, for where its own answer is lost too.
        if (!isLost(error)) {
          takenBack.delete(id);
          if (marks.has(id)) {
            kept.set(
              id,
              parseAppError(error).code === 'DECLINED'
                ? NOT_CANCELLED
                : verbFailure(error, NOT_CANCELLED),
            );
            publish();
          }
        }
      }

      version += 1;
      await refresh();
    },
    moves: () => moves,
    onMoves: (run) => {
      moved = run;
    },
    hold,
    reload,
    attach,
  };
}
