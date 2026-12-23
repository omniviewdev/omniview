import type { Cancellable, GraphBinding, GraphData, GraphFeed, GraphHistoryFollowed, GraphHistoryFollower, GraphHistorySignal, GraphRead, GraphReads, useGraphBinding } from '@omniviewdev/runtime/api';
import type { BindingResult, DataState } from '@omniviewdev/runtime/ui/v2';
import { replaceEqualDeep } from '@tanstack/react-query';
import { useEffect, useSyncExternalStore } from 'react';
import type {
  GraphActionRunsResult,
  GraphActionRunsRequest,
  GraphCatalogResult,
  GraphCatalogRequest,
  GraphChanges,
  GraphChangesRequest,
  GraphCoverageRequest,
  GraphCoverageResult,
  GraphFindRequest,
  GraphHistoryInfo,
  GraphHistoryInfoRequest,
  GraphMatches,
  GraphNeighbourhood,
  GraphNeighbourhoodRequest,
  GraphHistoryRequest,
  GraphStatementRequest,
  GraphStatementResult,
  GraphHistoryResult,
  GraphWatchDelta,
} from '@omniviewdev/runtime/models';
import { freshAnswers, type FreshAnswers } from '../../packages/omniviewdev-runtime/src/viewdata/freshness';
import { failedState, ownState, withdraws } from '../../packages/omniviewdev-runtime/src/viewdata/state';
import { CARRIERS_STATEMENT, JOINS_STATEMENT } from '../graph/core/catalogStatements';
import type { GraphModel } from '../graph/core/model';

// The one stand-in for the host's graph history, for every test of a page or a section that reads it or follows it: what `createGraphReads()` gives a window (`reads`), what the host's graph arm tells a page that binds it (`bindings`, which is `useGraphBinding`), and what the
// window's follower of the host's signal tells a plugin's handle (`changes`, which only `ctx.history` still follows through). It holds nothing of a host. Every read waits for the test to answer it and is kept, in order, with what it asked; a binding says what the test says of it,
// and a test asks which bindings are held, which is none once every page has gone. This file imports types of the runtime and no value of it (a test that replaces the runtime's `api` entry, a mock factory, can load it from inside the factory), and React.
//
//   const graph = createGraphDouble();
//   vi.mock('@omniviewdev/runtime/api', async (original) => ({ ...(await original()), useGraphBinding: (binding) => hub.use(binding) }));   // `hub` is `graph.bindings`, made inside the factory
//   render(<Page history={graph.reads} />);
//   graph.calls.neighbourhood[0]?.resolve(answer);   // the hub answers a read
//   graph.bindings.more(delta);                      // the host tells the page of a change, and the page applies it

/** A read that waits for the test to answer it, and says whether it was cancelled. */
export type Deferred<T> = Cancellable<T> & {
  readonly resolve: (value: T) => void;
  readonly reject: (error: unknown) => void;
  readonly cancelled: () => boolean;
};

export function deferred<T>(): Deferred<T> {
  const { promise, resolve, reject } = Promise.withResolvers<T>();
  let cancelled = false;
  return Object.assign(promise, {
    cancel: () => {
      cancelled = true;
    },
    resolve,
    reject,
    cancelled: () => cancelled,
  });
}

export type Call<Request, Answer> = Deferred<Answer> & { readonly request: Request };

/** Each call to the host's graph history, in order, with what it asked and the means to answer it. */
export type GraphCalls = {
  readonly info: Array<Call<GraphHistoryInfoRequest, GraphHistoryInfo>>;
  readonly neighbourhood: Array<Call<GraphNeighbourhoodRequest, GraphNeighbourhood>>;
  readonly changes: Array<Call<GraphChangesRequest, GraphChanges>>;
  readonly coverage: Array<Call<GraphCoverageRequest, GraphCoverageResult>>;
  readonly history: Array<Call<GraphHistoryRequest, GraphHistoryResult>>;
  readonly actionRuns: Array<Call<GraphActionRunsRequest, GraphActionRunsResult>>;
  readonly find: Array<Call<GraphFindRequest, GraphMatches>>;
  /** The statements a person ran. */
  readonly statement: Array<Call<GraphStatementRequest, GraphStatementResult>>;
  /** The statement the page makes itself, to read how the kinds are joined (`JOINS_STATEMENT`): kept apart, so that the runs of a person are the same whether the list of what is recorded was read or not. */
  readonly joins: Array<Call<GraphStatementRequest, GraphStatementResult>>;
  /** The same, for which kinds carry which label keys (`CARRIERS_STATEMENT`). */
  readonly carriers: Array<Call<GraphStatementRequest, GraphStatementResult>>;
  readonly catalog: Array<Call<GraphCatalogRequest, GraphCatalogResult>>;
};

/** What the double answers by itself: a read that has an answer here is kept as every read is, and settled with what the answer gives (or with its rejection) when the promise it gives is settled. Every other read waits for the test. */
export type GraphAnswers = {
  readonly neighbourhood?: (request: GraphNeighbourhoodRequest) => GraphNeighbourhood | Promise<GraphNeighbourhood>;
};

type Followed = { readonly target: GraphHistoryFollowed | undefined; readonly listener: (change: GraphHistorySignal) => void; readonly data: boolean; links: readonly GraphHistoryFollowed[] };
type Watched = { readonly target: GraphHistoryFollowed | undefined; readonly listener: (live: boolean, complete: boolean) => void };

/** The runtime's follower of the host's signal, as a test drives it: it holds nothing of a host. */
export type FollowerDouble = {
  readonly follower: GraphHistoryFollower;
  /**
   * Tells the pages that follow `target`, and those that follow every connection, that the history changed: the flags a test names are set. A page that did not ask for data is not told of it. A page that reads data and names `target` among the connections its links reach is told
   * `data` alone, as the host tells it: the recording and the record of a connection are those of the one the page follows.
   */
  readonly signal: (flags?: Partial<GraphHistorySignal>, target?: GraphHistoryFollowed) => void;
  /** Says whether pages are told of changes: live until a test says otherwise. A page that is told again after it was not is told once, with every flag it asked for, as the follower does: what changed while it was not told is never told otherwise. */
  readonly live: (live: boolean) => void;
  /** Says whether the watch names every connection that the pages' links reach: complete until a test says otherwise. A page that follows links is told of less than it shows while it is not. */
  readonly complete: (complete: boolean) => void;
  /** How many pages follow, and how many watch liveness. */
  readonly listening: () => { readonly changes: number; readonly live: number };
  /** What the pages follow now, one entry for each page. */
  readonly followed: () => ReadonlyArray<{ readonly target: GraphHistoryFollowed | undefined; readonly data: boolean }>;
  /** The other connections that the links of each page reach, as it last said them, in the order of `followed`. */
  readonly linked: () => ReadonlyArray<{ readonly target: GraphHistoryFollowed | undefined; readonly links: readonly GraphHistoryFollowed[] }>;
  /**
   * The interests the host was asked to take and to let go of over the double's life, as the window's follower asks: one for each connection followed, taken when the first page follows it and let go of when the last stops. A page that follows, stops and follows again costs
   * the host both.
   */
  readonly interests: () => { readonly taken: number; readonly released: number };
};

// Keep the verb and its answer together, including in storage: a changes feed is not a diff or a history feed.
type Reply<B extends GraphBinding> = [read: B['read'], data: GraphData<B>, state?: DataState, matches?: (binding: GraphBinding) => boolean];
type GraphReply = { [B in GraphBinding as B['read']]: Reply<B> }[GraphRead];

function answersBinding<B extends GraphBinding>(reply: GraphReply | undefined, binding: B): reply is GraphReply & Reply<B> {
  return reply?.[0] === binding.read;
}

/** What a binding says: its answer and the one state it is in. */
export type BindingSaid<Data = GraphReply[1]> = Pick<BindingResult<Data>, 'data' | 'state'>;

/** The state of a binding that the host answered and keeps current, and of one that it has not answered yet. */
export const LIVE_STATE: DataState = Object.freeze({ phase: 'ready', freshness: 'live', coverage: 'complete', source: Object.freeze({ owner: 'graph', key: 'test' }) });
export const LOADING_STATE: DataState = Object.freeze({ phase: 'loading', freshness: 'stale', coverage: 'unknown', source: Object.freeze({ owner: 'graph', key: 'test' }) });
const IDLE_STATE: DataState = Object.freeze({ phase: 'idle', freshness: 'stale', coverage: 'unknown', source: Object.freeze({ owner: 'graph', key: 'test' }) });

/** What the hub says of a connection when a test says nothing: it can be read, and what it records is no more than that. */
const UNSAID_INFO: GraphHistoryInfo = {
  available: true,
  usage: { fileBytes: 0, logBytes: 0, usedBytes: 0, freeBytes: 0, historyStart: '' },
  size: { usedBytes: 0, capBytes: 0, overCap: false },
  historyStart: '',
  settings: [],
  neighbourhoodDepth: 1,
  promptness: 'live',
  skipped: [],
};

const QUIET_COVERAGE = { partial: false, unobserved: [], unobservedTotal: 0, historyStart: '', beforeHistoryStart: false, skipped: [] };

/** A page of changes that holds none: what a feed says first until a test says another. It is one object, so that a feed that is read again and says the same keeps it. */
export const NO_CHANGES: GraphChanges = { nodes: [], edges: [], next: '', coverage: QUIET_COVERAGE, truncation: { truncated: false, causes: [] } };
/** A feed that has told nothing: its first page is a page of changes that was read, complete up to the first instant there is, which is before every read a test makes. */
const EMPTY_FEED: GraphFeed<'changes'> = { first: { ...NO_CHANGES, settled: '1' }, deltas: [] };

/** A delta of the host's watch that says what a test says and nothing else: no change, no reset, the state flags set to none. */
export const deltaOf = (over: Partial<GraphWatchDelta> = {}): GraphWatchDelta =>
  ({ cursor: '', more: false, coverage: QUIET_COVERAGE, truncation: { truncated: false, causes: [] }, nodes: [], edges: [], keys: [], runs: [], state: { recording: false, record: false }, ...over });

/**
 * The host's graph arm, as a page that binds it is told by it (`useGraphBinding`). Every binding is answered with what the test says of its read (`say`), and with what a binding of that read says when the test says nothing: an info that says the connection can be read and is current, a feed of
 * changes whose first page holds none and has no delta yet, and a read that is still loading for any other. A test says what happens to the feed the page follows with `feed`, `more` and `reset`, and whether the host keeps the pages told with `live`.
 */
export type BindingsDouble = {
  /** `useGraphBinding` in a test: a hook that says what the test says of the binding it is given, and holds it for as long as the page that bound it is drawn. */
  readonly use: typeof useGraphBinding;
  /** Every binding that was bound over the double's life, each once, in order, of the read when one is named. */
  readonly bound: (read?: GraphRead) => readonly GraphBinding[];
  /** The bindings that are held now: bound by a page that is drawn, or by a model that is driven, and not let go. Each is listed once for each page that holds it. */
  readonly held: (read?: GraphRead) => readonly GraphBinding[];
  /** Says what the host answers to every binding of `read`, the ones that are bound and the ones that will be; `matches` narrows it to the bound ones that it names. `state` is the host's word: current, unless a test says otherwise. */
  readonly say: (...reply: GraphReply) => void;
  /** Takes back what the double said of a read, and what it says without being told: the bindings of that read are in `state` (loading unless it says another), with no data, until a test says more. */
  readonly unsay: (read: GraphRead, state?: DataState) => void;
  /**
   * Says only the state of every binding of `read` (the ones that are bound and the ones that will be; `matches` narrows it to the bound ones that it names), as a status event of the host does: what they hold is kept, and so is their
   * `generation`. A binding's `generation` is its own, and it moves as the runtime's does (`freshAnswers`): for an answer that `say` tells and that the state does not withhold, when it differs from what the binding held or comes after a state that was not `ready`.
   */
  readonly status: (read: GraphRead, state: DataState, matches?: (binding: GraphBinding) => boolean) => void;
  /** Says the feed of changes a page follows: its first page, and the deltas of the host's watch since, in order. */
  readonly feed: (first: GraphChanges, deltas?: readonly GraphWatchDelta[], state?: DataState) => void;
  /** Tells the feed a delta more, as the host's watch tells it. A delta that holds no change is the host's word that something changed: `more()`. */
  readonly more: (...deltas: readonly GraphWatchDelta[]) => void;
  /** Tells the feed from its start again: the host read its first page again (a reset, or a gap), and what the page holds of it is not that page. */
  readonly reset: (first?: GraphChanges) => void;
  /** Says whether the host keeps the pages current. A page that is told again after it was not is told by what the host says then. */
  readonly live: (live: boolean) => void;
  /**
   * The host's word that what a page follows changed, as the page hears it: `data`, the feed of the changes is told from its start again (what the page holds of it may be stale), so every part of the page that follows the history is read again, the graph included; `recording`, what the
   * host says it records of the connection is another; `record`, what the host's own record says of a connection (how far the removal of older details has gone, a clearing) is another. An info that names no
   * connection, which is what the Settings pages follow, is another answer for either, as the count of what the host heard moves.
   */
  readonly signal: (flags?: { readonly data?: boolean; readonly recording?: boolean; readonly record?: boolean }) => void;
  /** How many Refreshes reached any binding. */
  readonly refreshed: () => number;
  /**
   * How many reads the host made for a `neighbourhood` binding: one when a binding is newly held, one for each nudge of one that is held (`more`, `reset`, `signal`) and one for a Refresh. Each is in `calls.neighbourhood`, and what it is resolved with is what
   * the binding then says; an equal answer changes nothing. A read the page makes itself is in the same list and is not counted here.
   */
  readonly reads: () => number;
  /** Plays the page for a model that has no page: binds what the model says it follows, tells it what the bindings say, and lets go of both with the function it answers. */
  readonly drive: (model: GraphModel) => () => void;
};

export type GraphDouble = {
  /** The window's reads, as `createGraphReads()` gives them: each answers a promise that can be cancelled. */
  readonly reads: GraphReads;
  readonly calls: GraphCalls;
  /** What the host last answered when it was asked what it records of the connection. */
  readonly said: () => GraphHistoryInfo | undefined;
  /** What the host's graph arm tells a page that binds it (`useGraphBinding`). */
  readonly bindings: BindingsDouble;
  /** The window's follower of the host's signal, which only a plugin's handle (`ctx.history`) follows through. */
  readonly changes: FollowerDouble;
};

const same = (a: GraphHistoryFollowed | undefined, b: GraphHistoryFollowed | undefined): boolean => a?.pluginID === b?.pluginID && a?.connectionID === b?.connectionID;

function followerDouble(): FollowerDouble {
  const following = new Set<Followed>();
  const watching = new Set<Watched>();
  let isLive = true;
  let isComplete = true;
  let taken = 0;
  let released = 0;
  const followsConnection = (target: GraphHistoryFollowed): boolean => [...following].some((entry) => entry.target !== undefined && same(entry.target, target));
  return {
    follower: {
      onChange: (target, listener, options) => {
        const entry: Followed = { target, listener, data: target !== undefined && options?.data === true, links: [...(options?.links ?? [])] };
        if (target !== undefined && !followsConnection(target)) {
          taken += 1;
        }

        following.add(entry);
        const stop = (): void => {
          if (following.delete(entry) && target !== undefined && !followsConnection(target)) {
            released += 1;
          }
        };

        return Object.assign(stop, {
          links: (connections: readonly GraphHistoryFollowed[]): void => {
            entry.links = [...connections];
          },
        });
      },
      onLive: (target, listener) => {
        const entry: Watched = { target, listener };
        watching.add(entry);
        listener(isLive, isComplete);
        return () => {
          watching.delete(entry);
        };
      },
    },
    signal: (flags, target) => {
      for (const entry of [...following]) {
        if (entry.target === undefined || same(entry.target, target)) {
          entry.listener({ data: (flags?.data ?? false) && entry.data, recording: flags?.recording ?? false, record: flags?.record ?? false });
        } else if (target !== undefined && flags?.data === true && entry.data && entry.links.some((far) => same(far, target))) {
          entry.listener({ data: true, recording: false, record: false });
        }
      }
    },
    live: (live) => {
      const returned = live && !isLive;
      isLive = live;
      for (const entry of [...watching]) {
        entry.listener(live, isComplete);
      }

      if (returned) {
        for (const entry of [...following]) {
          entry.listener({ data: entry.data, recording: true, record: true });
        }
      }
    },
    complete: (complete) => {
      isComplete = complete;
      for (const entry of [...watching]) {
        entry.listener(isLive, complete);
      }
    },
    listening: () => ({ changes: following.size, live: watching.size }),
    interests: () => ({ taken, released }),
    followed: () => [...following].map(({ target, data }) => ({ target, data })),
    linked: () => [...following].map(({ target, links }) => ({ target, links: [...links] })),
  };
}

/** The host's graph history, answering nothing until the test says (or what `answers` gives): each call is kept, in order, with what it asked. */
export function createGraphDouble(answers: GraphAnswers = {}): GraphDouble {
  const calls: GraphCalls = { info: [], neighbourhood: [], changes: [], coverage: [], history: [], actionRuns: [], find: [], statement: [], joins: [], carriers: [], catalog: [] };
  const make = <Request, Answer>(list: Array<Call<Request, Answer>>, answer?: (request: Request) => Answer | Promise<Answer>) => (request: Request): Cancellable<Answer> => {
    const call = Object.assign(deferred<Answer>(), { request });
    list.push(call);
    if (answer !== undefined) {
      void Promise.resolve(answer(request)).then(call.resolve, call.reject);
    }

    return call;
  };

  const runs = make(calls.statement);
  const joins = make(calls.joins);
  const carriers = make(calls.carriers);
  const infos = make(calls.info);
  let said: GraphHistoryInfo | undefined;

  const reads: GraphReads = {
    info: (request) => {
      const call = infos(request);
      void Promise.resolve(call).then(
        (answer) => {
          said = answer;
        },
        () => undefined,
      );
      return call;
    },
    neighbourhood: make(calls.neighbourhood, answers.neighbourhood),
    changes: make(calls.changes),
    coverage: make(calls.coverage),
    history: make(calls.history),
    actionRuns: make(calls.actionRuns),
    find: make(calls.find),
    statement: (request) => (request.text === JOINS_STATEMENT ? joins(request) : request.text === CARRIERS_STATEMENT ? carriers(request) : runs(request)),
    catalog: make(calls.catalog),
  };
  return { reads, calls, said: () => said, bindings: bindingsDouble(make(calls.neighbourhood, answers.neighbourhood)), changes: followerDouble() };
}

/** What a binding says when the host's read of it failed: the phase the host gives the class of the refusal. */
const refusedState = (error: unknown): DataState => {
  const { code, type, detail, requestId } = (typeof error === 'object' && error !== null ? error : {}) as { readonly code?: string; readonly type?: string; readonly detail?: string; readonly requestId?: string };
  const named = code ?? type?.split(/[:/]/u).at(-1)?.toUpperCase().replaceAll('-', '_') ?? 'INTERNAL';
  const { phase } = failedState(named, LIVE_STATE);
  // The host's own sentence and the trace of the attempt, as its state carries them.
  const said = detail === undefined ? undefined : { code: named, message: detail, ...(requestId === undefined ? {} : { traceId: requestId }) };
  return ownState(named === 'NOT_FOUND' ? 'not-found' : phase, LIVE_STATE, said ?? failedState(named, LIVE_STATE).error);
};

function bindingsDouble(read: (request: GraphNeighbourhoodRequest) => Cancellable<GraphNeighbourhood>): BindingsDouble {
  let hostReads = 0;
  const byRead = new Map<GraphRead, GraphReply>();
  byRead.set('info', ['info', UNSAID_INFO]);
  byRead.set('changes', ['changes', EMPTY_FEED]);
  const byBinding = new Map<string, GraphReply>();
  /** What a test said of the bindings that a predicate names: it holds for the ones that are bound later as for the ones that are bound now, until a test says something of the whole read. */
  const matched: GraphReply[] = [];
  /** The reads that are in a state and tell no data. */
  const bare = new Map<GraphRead, DataState>();
  const first = new Map<string, GraphBinding>();
  const holds = new Map<string, { readonly binding: GraphBinding; count: number }>();
  const listeners = new Set<() => void>();
  let version = 0;
  let current = true;
  let refreshes = 0;
  let recordings = 0;
  let heard = 0;
  const keyOf = (binding: GraphBinding): string => JSON.stringify(binding);
  // The host's reads of the neighbourhood bindings that are held: the latest of each, which a release ends.
  const reading = new Map<string, Cancellable<GraphNeighbourhood>>();
  // The bindings whose views the host denied. The runtime closes such a view: nothing more is read for it or said to it, and only a binding that is let go of and made again is told anything.
  const ended = new Set<string>();
  const hostRead = (key: string): void => {
    const binding = holds.get(key)?.binding;
    if (binding?.read !== 'neighbourhood' || ended.has(key)) {
      return;
    }

    hostReads += 1;
    reading.get(key)?.cancel();
    const call = read(binding.request);
    reading.set(key, call);
    const current = (): boolean => reading.get(key) === call;
    void Promise.resolve(call).then(
      (answer) => {
        if (current()) {
          answered(key, answer);
        }
      },
      (error: unknown) => {
        if (current()) {
          status('neighbourhood', refusedState(error), (other) => keyOf(other) === key);
        }
      },
    );
  };

  // What the host read for one binding: an answer and a state equal to the ones it holds are told to nobody.
  const answered = (key: string, answer: GraphNeighbourhood): void => {
    bare.delete('neighbourhood');
    const held = heldOf(byBinding.get(key));
    const next = settle(held, answer, LIVE_STATE);
    // The host compares answers without the instant they are complete up to.
    const unsettled = (data: unknown) => ({ ...(data as GraphNeighbourhood), settled: '' });
    const before = held?.data === undefined ? undefined : unsettled(held.data);
    if (held !== undefined && before !== undefined && next.state === held.state && replaceEqualDeep(before, unsettled(answer)) === before) {
      return;
    }

    const reply = storedAs('neighbourhood', next);
    told.add(reply);
    byBinding.set(key, reply);
    counts.get(key)?.applied({ accepted: true, changed: next.data !== held?.data, phase: next.state.phase });
    tell();
  };

  // A host that keeps no page current watches nothing, and reads once when it follows again.
  const nudge = (): void => {
    if (!current) {
      return;
    }

    for (const key of holds.keys()) {
      hostRead(key);
    }
  };

  const refresh = async (): Promise<void> => {
    refreshes += 1;
    nudge();
  };

  // What a binding reports as its `generation` is counted for each binding, by the runtime's own rule (`freshAnswers`), from what the test says: an answer counts, a status alone does not.
  const told = new WeakSet<GraphReply>();
  const counts = new Map<string, FreshAnswers>();
  const boundTo = (read: GraphRead, matches?: (binding: GraphBinding) => boolean): Array<readonly [string, GraphBinding]> =>
    [...first].filter(([, binding]) => binding.read === read && (matches === undefined || matches(binding)));
  const countOf = (key: string, binding: GraphBinding): FreshAnswers => {
    let count = counts.get(key);
    if (count === undefined) {
      count = freshAnswers();
      counts.set(key, count);
      // A binding that is bound after the host answered is told what it says now, as its first answer.
      const reply = bare.has(binding.read) ? undefined : replyOf(key, binding);
      if (reply !== undefined && told.has(reply)) {
        const state = reply[2] ?? LIVE_STATE;
        count.applied({ accepted: !withdraws(state), changed: true, phase: state.phase });
      }
    }

    return count;
  };

  const subscribe = (listener: () => void): (() => void) => {
    listeners.add(listener);
    return () => {
      listeners.delete(listener);
    };
  };

  const tell = (): void => {
    version += 1;
    for (const listener of [...listeners]) {
      listener();
    }
  };

  // A state that is not current is the same object each time it is read: a page that depends on the state would draw again for a new object.
  const stale = new WeakMap<DataState, DataState>();
  const stateOf = (state: DataState): DataState => {
    if (current || state.freshness === 'stale') {
      return state;
    }

    let held = stale.get(state);
    if (held === undefined) {
      held = { ...state, freshness: 'stale' };
      stale.set(state, held);
    }

    return held;
  };

  // What the double says of a binding: what a test said of it, else what it said of the bindings that a predicate names, else what it said of the read.
  const replyOf = (key: string, binding: GraphBinding): GraphReply | undefined =>
    byBinding.get(key) ?? matched.findLast((held) => held[0] === binding.read && held[3]?.(binding) === true) ?? byRead.get(binding.read);

  const sayOf = <B extends GraphBinding>(binding: B): BindingSaid<GraphData<B> | undefined> => {
    const bareState = bare.get(binding.read);
    if (bareState !== undefined) {
      return { data: undefined, state: stateOf(bareState) };
    }

    const reply = replyOf(keyOf(binding), binding);
    if (!answersBinding(reply, binding)) {
      return { data: undefined, state: LOADING_STATE };
    }

    const [, data, state = LIVE_STATE]: Reply<B> = reply;
    return { data, state: stateOf(state) };
  };

  const remember = (binding: GraphBinding): void => {
    const key = keyOf(binding);
    if (!first.has(key)) {
      first.set(key, binding);
    }
  };

  const hold = (binding: GraphBinding): (() => void) => {
    const key = keyOf(binding);
    const entry = holds.get(key) ?? { binding, count: 0 };
    entry.count += 1;
    holds.set(key, entry);
    if (entry.count === 1) {
      hostRead(key);
    }

    return () => {
      entry.count -= 1;
      if (entry.count === 0) {
        holds.delete(key);
        reading.get(key)?.cancel();
        reading.delete(key);
        // A view that is opened again is told anew: what the host read for the last one is not held for it.
        if (ended.delete(key) || binding.read === 'neighbourhood') {
          byBinding.delete(key);
        }
      }
    };
  };

  // What the host's word makes of what a binding held, as the runtime's views make it: data and a state that equal the ones held are those objects, and a denial, or a subject that is gone, clears the data for good.
  const settle = (held: { readonly data: unknown; readonly state: DataState } | undefined, data: unknown, state: DataState, share = true): { readonly data: unknown; readonly state: DataState } => ({
    data: state.phase === 'denied' || state.phase === 'not-found' ? undefined : share ? replaceEqualDeep(held?.data, data) : data,
    state: replaceEqualDeep(held?.state, state),
  });
  const heldOf = (reply: GraphReply | undefined): { readonly data: unknown; readonly state: DataState } | undefined => (reply === undefined ? undefined : { data: reply[1], state: reply[2] ?? LIVE_STATE });
  const storedAs = (read: GraphRead, next: { readonly data: unknown; readonly state: DataState }, matches?: (binding: GraphBinding) => boolean): GraphReply =>
    (matches === undefined ? [read, next.data, next.state] : [read, next.data, next.state, matches]) as GraphReply;

  // `share` is false for an answer that opens a view again (a feed told from its start): it is given as it is, and not as the object a reader holds when it says the same, so that a reader that is not told would never read again.
  const announce = (reply: GraphReply, share: boolean): void => {
    const [read, data, state = LIVE_STATE, matches] = reply;
    const before = boundTo(read, matches).map(([key, binding]) => [key, sayOf(binding).data, counts.get(key)?.count()] as const);
    let moved = bare.delete(read);
    const keep = (prior: GraphReply | undefined): GraphReply => {
      const held = heldOf(prior);
      const next = settle(held, data, state, share);
      moved = moved || held === undefined || next.data !== held.data || next.state !== held.state;
      const stored = storedAs(read, next, matches);
      told.add(stored);
      return stored;
    };

    if (matches === undefined) {
      byRead.set(read, keep(byRead.get(read)));
      // What was said of the bindings that a predicate names is taken back by what is said of the whole read.
      matched.splice(0, matched.length, ...matched.filter((held) => held[0] !== read));
      // What a binding says of its own (a status that was said of it) gives way to what is said of the read, and a binding is told only if that is another thing than it said.
      const said = heldOf(byRead.get(read));
      for (const [key, binding] of first) {
        const own = binding.read === read && !ended.has(key) ? heldOf(byBinding.get(key)) : undefined;
        if (own !== undefined && !(said !== undefined && replaceEqualDeep(own.data, said.data) === own.data && replaceEqualDeep(own.state, said.state) === own.state)) {
          byBinding.delete(key);
          moved = true;
        }
      }
    } else {
      // It holds for the bindings that are bound later as for those bound now.
      told.add(reply);
      matched.push(reply);
      for (const [key, binding] of boundTo(read, matches)) {
        byBinding.set(key, keep(replyOf(key, binding)));
      }
    }

    for (const [key, held, count] of before) {
      const after = counts.get(key)?.applied({ accepted: !withdraws(state), changed: replaceEqualDeep(held, data) !== held, phase: state.phase });
      moved = moved || after !== count;
    }

    if (moved) {
      tell();
    }
  };

  const say: BindingsDouble['say'] = (...reply) => {
    announce(reply, true);
  };

  /** Says the state of the bindings of `read`, as a status event does, and whether anything a page reads changed. */
  const setStatus = (read: GraphRead, state: DataState, matches?: (binding: GraphBinding) => boolean): boolean => {
    let moved = false;
    const keep = (prior: GraphReply | undefined): GraphReply => {
      const held = heldOf(prior);
      const next = settle(held, held?.data, state);
      moved = moved || held === undefined || next.data !== held.data || next.state !== held.state;
      const stored = storedAs(read, next, matches);
      if (prior !== undefined && told.has(prior)) {
        told.add(stored);
      }

      return stored;
    };

    for (const [key, binding] of boundTo(read, matches)) {
      if (ended.has(key)) {
        continue;
      }

      byBinding.set(key, keep(replyOf(key, binding)));
      counts.get(key)?.applied({ accepted: false, changed: false, phase: state.phase });
      if (state.phase === 'denied' && (binding.read === 'neighbourhood' || binding.read === 'history') && holds.has(key)) {
        ended.add(key);
      }
    }

    const prior = byRead.get(read);
    if (matches === undefined && prior !== undefined) {
      byRead.set(read, keep(prior));
    }

    return moved;
  };

  const feedOf = (): BindingSaid<GraphFeed<'changes'>> => {
    const reply = byRead.get('changes');
    return { data: reply?.[0] === 'changes' ? reply[1] ?? EMPTY_FEED : EMPTY_FEED, state: reply?.[2] ?? LIVE_STATE };
  };

  const reset: BindingsDouble['reset'] = (page) => {
    const { data, state } = feedOf();
    // The host reads the feed again: its bindings are loading until the first page comes, and the page that comes is a new delivery even when it says the same.
    setStatus('changes', LOADING_STATE);
    announce(['changes', { first: page ?? { ...data.first }, deltas: [] }, state], false);
    nudge();
  };

  const status: BindingsDouble['status'] = (read_, state, matches) => {
    if (setStatus(read_, state, matches)) {
      tell();
    }
  };

  return {
    use: (binding) => {
      // A double of a hook is a hook: what the test says draws the page again, as what the host tells does.
      useSyncExternalStore(subscribe, () => version);
      const key = binding === undefined ? undefined : keyOf(binding);
      // A binding is held for as long as what it says is the same: the key is the binding, said in text.
      useEffect(() => (key === undefined ? undefined : hold(JSON.parse(key) as GraphBinding)), [key]);
      if (binding === undefined) {
        return { data: undefined, state: IDLE_STATE, generation: 0, refresh };
      }

      remember(binding);
      const { data, state } = sayOf(binding);
      return { data, state, generation: countOf(keyOf(binding), binding).count(), refresh };
    },
    bound: (read) => [...first.values()].filter((binding) => read === undefined || binding.read === read),
    held: (read) => [...holds.values()].flatMap(({ binding, count }) => (read === undefined || binding.read === read ? Array.from({ length: count }, () => binding) : [])),
    say,
    unsay: (read, state) => {
      bare.delete(read);
      if (state !== undefined) {
        bare.set(read, state);
      }

      byRead.delete(read);
      for (const [key, reply] of [...byBinding]) {
        if (reply[0] === read) {
          byBinding.delete(key);
        }
      }

      // What the bindings held is withdrawn: the answer that comes next is a new delivery, equal as it may be.
      for (const [key] of boundTo(read)) {
        counts.get(key)?.applied({ accepted: false, changed: false, phase: (state ?? LOADING_STATE).phase });
      }

      tell();
    },
    status,
    feed: (page, deltas = [], state = LIVE_STATE) => {
      say('changes', { first: page, deltas }, state);
    },
    more: (...deltas) => {
      const { data, state } = feedOf();
      say('changes', { first: data.first, deltas: [...data.deltas, ...deltas] }, state);
      nudge();
    },
    reset,
    live: (live) => {
      const again = live && !current;
      current = live;
      if (again) {
        nudge();
      }

      tell();
    },
    signal: (flags = { data: true }) => {
      if (flags.recording === true) {
        recordings += 1;
      }

      if (flags.recording === true || flags.record === true) {
        heard += 1;
        say('info', { ...UNSAID_INFO, promptness: recordings % 2 === 0 ? 'live' : 'economy', usage: { ...UNSAID_INFO.usage, usedBytes: heard } });
      }

      if (flags.data === true) {
        reset();
      } else if (flags.recording === true) {
        nudge();
      }
    },
    refreshed: () => refreshes,
    reads: () => hostReads,
    drive: (model) => {
      const releases = new Map<string, () => void>();
      // `useGraphBinding` says that a binding that is bound is loading before it says anything else: once for each key that is newly bound.
      const loading = new Set<string>();
      let busy = false;
      let again = false;
      const heardOf = <B extends GraphBinding>(binding: B): BindingSaid<GraphData<B> | undefined> => {
        const key = keyOf(binding);
        if (loading.delete(key)) {
          again = true;
          return { data: undefined, state: LOADING_STATE };
        }

        return sayOf(binding);
      };

      const reconcile = (): void => {
        if (busy) {
          again = true;
          return;
        }

        busy = true;
        do {
          again = false;
          const { info, feed, graph, details } = model.getSnapshot().follows;
          const wanted = new Map<string, GraphBinding>([info, feed, graph, details].flatMap((binding) => (binding === undefined ? [] : [[keyOf(binding), binding] as const])));
          for (const [key, release] of [...releases]) {
            if (!wanted.has(key)) {
              release();
              releases.delete(key);
            }
          }

          for (const [key, binding] of wanted) {
            if (!releases.has(key)) {
              remember(binding);
              releases.set(key, hold(binding));
              loading.add(key);
            }
          }

          if (info !== undefined) {
            model.hearInfo(info, heardOf(info));
          }

          if (feed !== undefined) {
            model.hearFeed(feed, heardOf(feed));
          }

          model.hearGraph(graph, graph === undefined ? { data: undefined, state: IDLE_STATE } : { ...heardOf(graph), refresh });

          if (details !== undefined) {
            model.hearDetails(details, heardOf(details));
          }
        } while (again);

        busy = false;
      };

      const stopModel = model.subscribe(reconcile);
      const stopSaying = subscribe(reconcile);
      reconcile();
      return () => {
        stopModel();
        stopSaying();
        for (const release of releases.values()) {
          release();
        }

        releases.clear();
      };
    },
  };
}
