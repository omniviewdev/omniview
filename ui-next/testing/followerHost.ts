import { createGraphHistoryFollower, type GraphHistoryFollower, type GraphHistoryFollowerDeps } from '@omniviewdev/runtime/api';
import type { GraphWatchDelta, GraphWatchRequest } from '@omniviewdev/runtime/models';

// The window's REAL follower of the host's signal over a stand-in for the host: for the tests that ask what a page makes the host watch, and not only what the page tells its follower (`createFollowerDouble`). The host grants every watch it is asked for, and lets go
// of one when it is asked to; a test says what it nudges (`nudge`), and what the host refuses (`refuse`). The follower's turns of the event loop are microtasks, so a test that awaits a few of them has what the follower told.
//
//   const host = createFollowerHost();
//   const made = await opened({ follower: host.follower });
//   expect(host.asked.at(-1)?.changes?.connections).toEqual([{ pluginID: 'acme', connection: 'north' }]);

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

export function createFollowerHost(): FollowerHost {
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
    follower: createGraphHistoryFollower(deps),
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
