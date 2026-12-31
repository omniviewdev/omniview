import { replaceEqualDeep } from '@tanstack/react-query';
import type { QueryScope } from '../resource/v2/domain';
import type { HostRecord, HostSourceStatus, ViewDataOpened } from '../resource/v2/host';
import { parseAppError } from '../errors/parseAppError';
import { addListener } from '../listen';
import { openAnswerView } from './answerView';
import { BINDING_VERSION, type BindingProjection } from './binding';
import { retiredSourceSnapshots } from './failure';
import type { DataState } from './state';
import { openView, type SourceViewClient, type SourceViewSnapshot } from './store';

/**
 * One type in several connections of one plugin. It names the connections, at most 14 and in the order in which a person chose them (where there is no room for all, the last ones give way), or a folder of
 * Home, whose connections the list follows. It is the host's own: nothing exports it to plugins.
 */
export interface UnionBinding {
  readonly plugin: string;
  readonly type: string;
  readonly connections?: readonly string[];
  readonly folder?: string;
  readonly scope?: QueryScope;
  readonly representation?: string;
}

/** How a connection of a list stands (`viewdata.UnionState`). Only `ready` and `stale` show rows. */
export type UnionState =
  | 'waiting'
  | 'reading'
  | 'ready'
  | 'stale'
  | 'notConnected'
  | 'connecting'
  | 'needsSignIn'
  | 'noAnswer'
  | 'denied'
  | 'accessLost'
  | 'kindNotServed'
  | 'tooLarge'
  | 'failed'
  | 'moved'
  | 'removed'
  | 'pluginOff'
  | 'overCount';

/** What the host says of one connection of a list. */
export interface UnionMember {
  readonly connection: string;
  readonly name?: string;
  readonly state: UnionState;
  /** The class of a failure, also of one that is `stale` for another reason than that nothing answers (`RESOURCE_LIMIT`: its list has outgrown the host), the reason of one that `failed` (`ROW_UNREADABLE`: the host cannot read a row that it gave), and when one that is `stale` answered last. */
  readonly code?: string;
  readonly since?: string;
  readonly rows: number;
  readonly complete?: boolean;
  /** A connection before it in the list that may lead to the same system. A hint for the person, who can take one out: the rows of both are here. */
  readonly maySameAs?: string;
  readonly view?: ViewDataOpened;
}

/** The answer of a union binding: how its connections stand, and no row. */
export interface UnionAnswer {
  readonly members: readonly UnionMember[];
  readonly name?: string;
  readonly folderGone?: boolean;
  readonly others?: ReadonlyArray<{
    readonly plugin: string;
    readonly connection: string;
    readonly name?: string;
  }>;
  readonly unnamed?: number;
  readonly unsure?: boolean;
  readonly maxRows: number;
}

/** How long a view that the host named and no longer has is not asked for again. */
const MISSED_MS = 1000;
/** How long a refresh waits for an answer. What comes later counts as well. */
const REFRESH_MS = 10_000;

const none: ReadonlyMap<string, HostRecord> = new Map();

/** A connection of a list with its rows: none, unless it is `ready` or `stale` and its first rows are here, all of them. */
export interface UnionPart {
  /** What the host says of it. Where its rows cannot be put together here, though the host has them, it is `failed`, with the code: `refresh` and `change` read it again, and it says what came of that itself (`failed` with the code of a refusal, or `noAnswer`). */
  readonly member: UnionMember;
  readonly records: ReadonlyMap<string, HostRecord>;
  /** Its rows are here. A `ready` one whose rows are still on their way is not `arrived`. */
  readonly arrived: boolean;
  /** How many of its rows have come so far, of `member.rows`, while they are not all here. */
  readonly arriving: number;
  /** Those rows, for a list that has none to show yet. In which order they come is the connection's, and the list has another, so each step moves what is shown. The map grows: read it when it is told. */
  readonly first?: ReadonlyMap<string, HostRecord> | undefined;
  /** The values of the scope that its source refused, whose rows are missing: whoever draws the rows says so. */
  readonly refused?: HostSourceStatus['refused'];
  /** Its rows are all that there are, by the word that came with them: what the list says of it (`member.complete`) comes a moment later. */
  readonly whole?: boolean | undefined;
  /** When its source last confirmed the rows that are here, in milliseconds. */
  readonly confirmedAt?: number | undefined;
  /** It is read once and not followed, and a read serves those who ask soon after. */
  readonly readOnce?: boolean | undefined;
}

export interface UnionSnapshot {
  readonly answer?: UnionAnswer;
  /** In the order of the list. The part of a connection of which nothing changed is the same object. */
  readonly parts: readonly UnionPart[];
  /** Of the whole list. Its coverage is `complete` only once the rows of every connection are here. */
  readonly state: DataState;
}

export interface UnionViewClient {
  subscribe(listener: () => void): () => void;
  getSnapshot(): UnionSnapshot;
  /** Other connections in the same list. With the same ones it tries those again that gave no rows, and does not wait for them. */
  change(set: Pick<UnionBinding, 'connections' | 'folder'>): Promise<void>;
  /** Reads every connection again, or one that has a view. It ends after 10 s at the latest, and fails only when the list refuses, or the one connection that was asked for and has rows. `false`: the time was over before all had answered. */
  refresh(connection?: string): Promise<boolean>;
  visible(shown: boolean): Promise<void>;
  close(): Promise<void>;
}

interface Held {
  readonly viewId: string;
  client?: SourceViewClient;
  gone: boolean;
  first?: ReadonlyMap<string, HostRecord>;
  /** The failure during which the last of the rows on their way came. Once something else is here, those rows are over. It holds no rows. */
  during?: SourceViewSnapshot;
  /** Its rows were let go here: what is said of it in place of what the host says. */
  failed?: { readonly of: UnionMember; readonly member: UnionMember };
  /** The rows that were let go are read again, and what came of the last time where nothing did. */
  asking?: Promise<void>;
  came?: { readonly state: 'failed' | 'noAnswer'; readonly code?: string };
}

/** Whether the work ended in the time of a refresh. It fails as the work does. */
async function inTime(work: Promise<unknown>): Promise<boolean> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const late = new Promise<false>((resolve) => {
    timer = setTimeout(() => resolve(false), REFRESH_MS);
  });
  try {
    return await Promise.race([work.then(() => true), late]);
  } finally {
    clearTimeout(timer);
  }
}

/**
 * The rows of a snapshot are here. A view that ended a snapshot once stays `complete`: after a failure of its events, a refusal, and where the host has nothing to tell (it says no time of any rows), that is no list
 * without rows. A failure alone is no such sign: a list that outgrew the host keeps its rows, as of then.
 */
const isHere = (rows: SourceViewSnapshot) =>
  rows.complete &&
  !retiredSourceSnapshots.has(rows) &&
  rows.state.phase !== 'denied' &&
  (rows.state.asOf !== undefined ||
    (rows.state.phase !== 'failed' && rows.state.phase !== 'unavailable'));

/** The rows of a snapshot may not be read, now or any more. */
const isRefused = (rows: SourceViewSnapshot) =>
  rows.state.phase === 'denied' || retiredSourceSnapshots.get(rows)?.kind === 'access';

/** What is said of a connection, whose own words stay the same object while nothing changes. */
function saidOf(member: UnionMember, one?: Held, rows?: SourceViewSnapshot): UnionMember {
  if (!one) return member;
  // Rows that come again are an answer: the connection is what the host says, and they are on their way.
  if (!rows || retiredSourceSnapshots.get(rows)?.kind !== 'sync' || one.during === rows) {
    one.failed = one.came = undefined;
    return member;
  }
  if (one.failed?.of !== member) {
    const { complete: _complete, since: _since, ...rest } = member;
    const { state, code } = one.came ?? {
      state: 'failed',
      code: rows.status?.error?.code ?? rows.state.error?.code,
    };
    one.failed = { of: member, member: { ...rest, state, code, rows: 0 } };
  }
  return one.failed.member;
}

const textOf = (binding: UnionBinding) =>
  JSON.stringify({ ...binding, binding: BINDING_VERSION, source: 'union' });

/**
 * Opens a list of several connections. The host tells how each stands, and has a view for the rows of each one that can be read; this holds those views and puts the two together. The rows of a connection are here
 * whole or not at all, and they go in the moment in which the host no longer names their view.
 */
export async function openUnionView(
  binding: UnionBinding,
  projection: BindingProjection & { readonly fields: readonly string[] },
  signal?: AbortSignal,
): Promise<UnionViewClient> {
  const held = new Map<string, Held>();
  const listeners = new Set<() => void>();
  let closed = false;
  let owed = false;
  let current = binding;
  let wish: UnionBinding | undefined;
  let changing: Promise<void> | undefined;
  const list = await openAnswerView(
    {
      request: { binding: textOf(binding), projection: JSON.stringify(projection) },
      pluginID: binding.plugin,
      resourceType: binding.type,
    },
    'union',
    signal,
  );
  let snapshot: UnionSnapshot = { parts: [], state: list.getSnapshot().state };

  function drop(connection: string) {
    const one = held.get(connection);
    if (!one) return;
    one.gone = true;
    held.delete(connection);
    void one.client?.close();
  }

  /** The view is gone. The host names another, or says why there is none; until then the one it named is asked for again, once in a while. */
  function miss(connection: string, one: Held) {
    if (one.gone) return;
    one.gone = true;
    void one.client?.close();
    one.client = undefined;
    one.first = undefined;
    setTimeout(() => {
      if (held.get(connection) !== one) return;
      held.delete(connection);
      tell();
    }, MISSED_MS);
    tell();
  }

  function take(connection: string, opened: ViewDataOpened) {
    const one: Held = { viewId: opened.viewId, gone: false };
    held.set(connection, one);
    openView({
      request: { binding: '', projection: JSON.stringify(projection) },
      pluginID: current.plugin,
      resourceType: current.type,
      connection,
      given: {
        opened,
        lost: () => miss(connection, one),
        arriving: (rows) => {
          one.first = rows.size > 0 ? rows : undefined;
          if (one.first) {
            const now = one.client?.getSnapshot();
            one.during = now && retiredSourceSnapshots.has(now) ? now : undefined;
          }
          tell();
        },
      },
    }).then(
      (client) => {
        if (one.gone) {
          void client.close();
          return;
        }
        one.client = client;
        client.subscribe(tell);
        tell();
      },
      () => miss(connection, one),
    );
  }

  function read() {
    const { answer, state: answered } = list.getSnapshot();
    // The answer of this source is the host's own, and no part of what a plugin's reader can hold.
    const told = answer as unknown as UnionAnswer | undefined;
    const members = told?.members ?? [];
    const named = new Set<string>();
    for (const { connection, view } of members) {
      if (!view) continue;
      named.add(connection);
      const one = held.get(connection);
      if (one?.viewId === view.viewId) continue;
      drop(connection);
      take(connection, view);
    }
    for (const connection of held.keys()) if (!named.has(connection)) drop(connection);
    const before = new Map(snapshot.parts.map((part) => [part.member.connection, part]));
    const parts = members.map((from): UnionPart => {
      const one = held.get(from.connection);
      const rows =
        from.state === 'ready' || from.state === 'stale' ? one?.client?.getSnapshot() : undefined;
      const member = saidOf(from, one, rows);
      const arrived = rows !== undefined && isHere(rows);
      const records = arrived ? rows.records : none;
      // They are over once all are here, and once they may not be read: what was taken away is not given again.
      if (one && (arrived || (rows !== undefined && isRefused(rows)))) one.first = undefined;
      const first = member.state === 'ready' ? one?.first : undefined;
      const arriving = first?.size ?? 0;
      const confirmedAt =
        arrived && rows.state.asOf !== undefined ? Date.parse(rows.state.asOf) : undefined;
      const readOnce = one?.client?.mode === 'snapshot' || undefined;
      const last = before.get(member.connection);
      const whole = arrived && rows.status?.coverage?.enumeration === 'exhausted';
      const refused = arrived ? rows.status?.refused : undefined;
      return last?.member === member &&
        last.records === records &&
        last.arrived === arrived &&
        last.arriving === arriving &&
        last.refused === refused &&
        last.whole === whole &&
        last.confirmedAt === confirmedAt
        ? last
        : { member, records, arrived, arriving, first, refused, whole, confirmedAt, readOnce };
    });
    const same =
      parts.length === snapshot.parts.length &&
      parts.every((part, at) => part === snapshot.parts[at]);
    const state = replaceEqualDeep(
      snapshot.state,
      answered.coverage === 'complete' && parts.some(({ arrived }) => !arrived)
        ? { ...answered, coverage: 'partial' as const }
        : answered,
    );
    if (same && state === snapshot.state && told === snapshot.answer) return false;
    snapshot = { answer: told, parts: same ? snapshot.parts : parts, state };
    return true;
  }

  /** The changes of several connections in one turn are told once. */
  function tell() {
    if (closed || owed) return;
    owed = true;
    queueMicrotask(() => {
      owed = false;
      if (!closed && read()) for (const listener of listeners) listener();
    });
  }

  /** Reads one again whose rows were let go here: the host does not know of that, and its view takes nothing before it is asked itself. It never fails: what comes of it is said of the connection. */
  function again(one: Held): Promise<void> {
    const { client } = one;
    if (!client) return Promise.resolve(); // The host names another view for it, or says why there is none.
    const say = (came: Held['came']) => {
      one.came = came;
      one.failed = undefined;
      tell();
    };
    return (one.asking ??= (async () => {
      const outcome = client.refresh().then(
        () => undefined,
        (error: unknown) => ({ state: 'failed' as const, code: parseAppError(error).code }),
      );
      if (await inTime(outcome)) {
        say(await outcome);
      } else {
        const late = { state: 'noAnswer' as const };
        say(late);
        void outcome.then((came) => {
          if (one.came === late) say(came);
        });
      }
      one.asking = undefined;
    })());
  }

  list.subscribe(tell);
  read();
  return {
    subscribe: (listener) => addListener(listeners, listener),
    getSnapshot: () => snapshot,
    change: ({ connections, folder }) => {
      wish = { ...current, connections, folder };
      // Two calls can come to the host in either order, so one goes at a time. Of the wishes that came meanwhile only the last counts, and each of them hears what came of it.
      return (changing ??= (async () => {
        try {
          while (wish && !closed) {
            const next: UnionBinding = wish;
            wish = undefined;
            try {
              await list.change(textOf(next));
              current = next;
              for (const [connection, one] of held)
                if (
                  one.failed &&
                  (next.folder !== undefined || next.connections?.includes(connection))
                )
                  void again(one);
            } catch (error) {
              if (!wish) throw error;
            }
          }
        } finally {
          changing = undefined;
        }
      })());
    },
    refresh: async (connection) => {
      if (connection !== undefined) {
        const one = held.get(connection);
        if (one?.failed) {
          await again(one);
          return one.came === undefined;
        }
        return one?.client ? inTime(one.client.refresh()) : true;
      }
      const failed = [...held.values()].filter((one) => one.failed);
      const [whole] = await Promise.allSettled([inTime(list.refresh()), ...failed.map(again)]);
      if (whole.status === 'rejected') throw whole.reason;
      return whole.value && failed.every(({ came }) => came === undefined);
    },
    visible: (shown) => list.visible(shown),
    close() {
      closed = true;
      listeners.clear();
      for (const connection of held.keys()) drop(connection);
      return list.close();
    },
  };
}
