import type { Cancellable, GraphHistoryFollowed, GraphHistoryFollower, GraphHistoryFollowerDeps, GraphHistorySignal, GraphReads } from '@omniviewdev/runtime/api';
import type {
  GraphActionRunsResult,
  GraphHistoryActionRunsRequest,
  GraphHistoryCatalog,
  GraphHistoryCatalogRequest,
  GraphHistoryChanges,
  GraphHistoryChangesRequest,
  GraphHistoryCoverageRequest,
  GraphHistoryCoverageResult,
  GraphHistoryFindRequest,
  GraphHistoryInfo,
  GraphHistoryInfoRequest,
  GraphHistoryMatches,
  GraphHistoryNeighbourhood,
  GraphHistoryNeighbourhoodRequest,
  GraphHistoryRequest,
  GraphHistoryStatementRequest,
  GraphHistoryStatementResult,
  GraphHistoryVersions,
  GraphWatchDelta,
  GraphWatchRequest,
} from '@omniviewdev/runtime/models';
import { CARRIERS_STATEMENT } from '../graph/core/carriers';
import { JOINS_STATEMENT } from '../graph/core/joins';

// The one stand-in for the host's graph history, for every test of a page or a section that reads it or follows it: what `createGraphReads()` gives a window (`reads`), and what the window's follower of the host's signal tells (`changes`). It holds nothing of a host. Every
// read waits for the test to answer it and is kept, in order, with what it asked; a test says when something changed and whether the page is told, and asks how many pages follow, which is none once every page has gone. A test that asks what a page makes the host
// watch gives the window's real follower instead, over the host's watches (`createFollowerHost`). This file imports types of the runtime and no value of it: a test that replaces the runtime's `api` entry (a mock factory) can load it from inside the factory.
//
//   const graph = createGraphDouble();
//   render(<Page history={graph.reads} follower={graph.changes.follower} />);
//   graph.calls.neighbourhood[0]?.resolve(answer);   // the hub answers
//   graph.changes.signal({ data: true });            // what the host's event comes to for a page that follows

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
  readonly neighbourhood: Array<Call<GraphHistoryNeighbourhoodRequest, GraphHistoryNeighbourhood>>;
  readonly changes: Array<Call<GraphHistoryChangesRequest, GraphHistoryChanges>>;
  readonly coverage: Array<Call<GraphHistoryCoverageRequest, GraphHistoryCoverageResult>>;
  readonly history: Array<Call<GraphHistoryRequest, GraphHistoryVersions>>;
  readonly actionRuns: Array<Call<GraphHistoryActionRunsRequest, GraphActionRunsResult>>;
  readonly find: Array<Call<GraphHistoryFindRequest, GraphHistoryMatches>>;
  /** The statements a person ran. */
  readonly statement: Array<Call<GraphHistoryStatementRequest, GraphHistoryStatementResult>>;
  /** The statement the page makes itself, to read how the kinds are joined (`JOINS_STATEMENT`): kept apart, so that the runs of a person are the same whether the list of what is recorded was read or not. */
  readonly joins: Array<Call<GraphHistoryStatementRequest, GraphHistoryStatementResult>>;
  /** The same, for which kinds carry which label keys (`CARRIERS_STATEMENT`). */
  readonly carriers: Array<Call<GraphHistoryStatementRequest, GraphHistoryStatementResult>>;
  readonly catalog: Array<Call<GraphHistoryCatalogRequest, GraphHistoryCatalog>>;
};

/** What the double answers by itself: a read that has an answer here is kept as every read is, and settled with what the answer gives (or with its rejection) when the promise it gives is settled. Every other read waits for the test. */
export type GraphAnswers = {
  readonly neighbourhood?: (request: GraphHistoryNeighbourhoodRequest) => GraphHistoryNeighbourhood | Promise<GraphHistoryNeighbourhood>;
};

type Followed = { readonly target: GraphHistoryFollowed | undefined; readonly listener: (change: GraphHistorySignal) => void; readonly data: boolean; links: readonly GraphHistoryFollowed[] };
type Watched = { readonly target: GraphHistoryFollowed | undefined; readonly listener: (live: boolean, complete: boolean) => void };

/** The window's follower of the host's signal (`graphHistoryFollower`), as a test drives it: it holds nothing of a host. */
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

export type GraphDouble = {
  /** The window's reads, as `createGraphReads()` gives them: each answers a promise that can be cancelled. */
  readonly reads: GraphReads;
  readonly calls: GraphCalls;
  /** What the host last answered when it was asked what it records of the connection. */
  readonly said: () => GraphHistoryInfo | undefined;
  /** The window's follower of the host's signal. */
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
  return { reads, calls, said: () => said, changes: followerDouble() };
}

export type FollowerHost = {
  readonly follower: GraphHistoryFollower;
  /** Every watch the follower asked the host for, in order. */
  readonly asked: GraphWatchRequest[];
  /** The tokens of the watches the host holds now, in the order they were granted. */
  readonly held: () => string[];
  /** The tokens of the watches the follower let go of, in order. */
  readonly released: string[];
  /** The host's nudge of one watch: what a native window is told, with the flags that are set. */
  readonly nudge: (token: string, flags?: { readonly data?: boolean; readonly recording?: boolean; readonly record?: boolean }) => void;
  /** Decides for each ask whether the host refuses it, and with what error: an ask that it leaves through is granted. */
  readonly refuse: (decide: ((request: GraphWatchRequest) => { readonly code: string } | undefined) | undefined) => void;
};

/** What a read of a watch says when nothing changed. */
const QUIET = {
  cursor: 'cursor',
  more: false,
  coverage: { partial: false, unobserved: [], unobservedTotal: 0, historyStart: '', beforeHistoryStart: false, skipped: [] },
  truncation: { truncated: false, causes: [] },
  nodes: [],
  edges: [],
  keys: [],
  runs: [],
  state: { recording: false, record: false },
} as unknown as GraphWatchDelta;

/**
 * The window's REAL follower of the host's signal (`createGraphHistoryFollower` of the runtime, which the test gives) over a stand-in for the host's watches: for the tests that ask what a page makes the host watch, and not only what the page tells its follower (`changes` of
 * the double). The host grants every watch it is asked for, and lets go of one when it is asked to; a test says what it nudges (`nudge`), and what the host refuses (`refuse`). The follower's turns of the event loop are microtasks, so a test that awaits a few of them has what the follower told.
 *
 *   const host = createFollowerHost(createGraphHistoryFollower);
 *   const made = await opened({ follower: host.follower });
 *   expect(host.asked.at(-1)?.changes?.connections).toEqual([{ pluginID: 'acme', connection: 'north' }]);
 */
export function createFollowerHost(createFollower: (deps: GraphHistoryFollowerDeps) => GraphHistoryFollower): FollowerHost {
  const asked: GraphWatchRequest[] = [];
  const granted: string[] = [];
  const released: string[] = [];
  let counter = 0;
  let hear: ((event: { readonly data: unknown }) => void) | undefined;
  let deciding: ((request: GraphWatchRequest) => { readonly code: string } | undefined) | undefined;
  const nothing = (): void => undefined;
  const deps: GraphHistoryFollowerDeps = {
    watch: async (request) => {
      asked.push(request);
      const refused = deciding?.(request);
      if (refused !== undefined) {
        throw Object.assign(new Error(refused.code), { code: refused.code, title: refused.code, message: refused.code });
      }

      counter += 1;
      const token = `watch-${String(counter)}`;
      granted.push(token);
      return { token, cursor: `cursor-${String(counter)}` };
    },
    unwatch: async (token) => {
      released.push(token);
      granted.splice(granted.indexOf(token), 1);
    },
    next: async () => QUIET,
    listen: (handler) => {
      hear = handler;
      return () => {
        hear = undefined;
      };
    },
    document: { visibilityState: 'visible', addEventListener: nothing, removeEventListener: nothing },
    page: { addEventListener: nothing, removeEventListener: nothing },
    onReconnect: () => nothing,
    observeLink: (listener) => {
      listener('up');
      return nothing;
    },
    native: true,
    load: 'load',
    schedule: (task) => {
      queueMicrotask(task);
    },
    delay: () => nothing,
    report: (error) => {
      throw error;
    },
  };
  return {
    follower: createFollower(deps),
    asked,
    held: () => [...granted],
    released,
    nudge: (token, flags = { data: true }) => {
      hear?.({ data: { token, ...flags } });
    },
    refuse: (decide) => {
      deciding = decide;
    },
  };
}
