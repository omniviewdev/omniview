import type { AuthorityClient, Cancellable, GraphHistoryReads, ResolvedAuthority } from '@omniviewdev/runtime/api';
import type { GraphHistoryInfo } from '@omniviewdev/runtime/models';
import type {
  GraphActionRunsResult,
  GraphHistoryChanges,
  GraphHistoryCoverageResult,
  GraphHistoryMatches,
  GraphHistoryNeighbourhood,
  GraphHistoryVersions,
  HistoryHostV1,
  HistoryShowResultV1,
  ResourceReference,
} from '@omniviewdev/runtime/ui/v2';
import { isCancelledError, parseAppError } from '@omniviewdev/runtime/ui/v2';
import { act, renderHook } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { NO_REQUEST, requestOf } from '../../graph/route';
import type { Params } from '../../shell/core/tabs/types';
import type { RecordedState } from '../../shell/settings/model/recordedConnections';
import { recordedState } from '../../shell/settings/model/testing';
import { createGraphDouble } from '../../testing/graphDouble';
import { historyHostsOf, useHistory, type HistorySource } from './historyHost';

// The plugin is invented: Acme, whose connections are `north` and `south`. What is under test is what the handle does with what a page of the plugin asks: it reads for the plugin and the connection it was made for, whatever the request carries, refuses a
// resource that is not the plugin's, reads with the authority that is current, ends a read when the page does, and exists only where the connection is recorded.

const PLUGIN = 'acme';
const NORTH = 'north';

const reference = (provider = PLUGIN, type = 'widgets', id = 'w1'): ResourceReference => ({ address: { provider, authority: 'saved-authority', type, scope: [{ dimension: 'bay', value: 'one' }], id } });

/** A read that waits for the test to answer it, and says whether it was cancelled. */
type Deferred<T> = Cancellable<T> & { readonly resolve: (value: T) => void; readonly reject: (error: unknown) => void; readonly cancelled: () => boolean };

function deferred<T>(): Deferred<T> {
  let resolve!: (value: T) => void;
  let reject!: (error: unknown) => void;
  let cancelled = false;
  const promise = new Promise<T>((done, fail) => {
    resolve = done;
    reject = fail;
  });
  return Object.assign(promise, { resolve, reject, cancelled: () => cancelled, cancel: () => {
    cancelled = true;
  } });
}

const NOTHING = { partial: false, unobserved: [], unobservedTotal: 0, historyStart: '1000', beforeHistoryStart: false } as const;
const COMPLETE = { truncated: false, causes: [] } as const;

/** What a call of the history is made for: the plugin and the connection, and the resource when the call is about one. */
type Target = { readonly pluginID: string; readonly route: { readonly connection: string }; readonly reference?: ResourceReference };

/** A request as the history gets it: `info` names its target in the request itself, every other call in `target`. */
type AskedRequest = Partial<Target> & { readonly target?: Target } & Readonly<Record<string, unknown>>;

type Asked = { readonly operation: string; readonly request: AskedRequest; readonly answer: Deferred<never> };

/** The history, and the connection's plugin: every read and every resolution is kept for the test to look at and to answer. */
function window(provider: string | undefined = PLUGIN) {
  const asked: Asked[] = [];
  const resolved: Array<{ readonly plugin: string; readonly request: unknown }> = [];
  const call = <Answer>(operation: string, request: unknown): Cancellable<Answer> => {
    const answer = deferred<Answer>();
    asked.push({ operation, request: request as AskedRequest, answer: answer as unknown as Deferred<never> });
    return answer;
  };

  const reads: GraphHistoryReads = {
    info: (request) => call<GraphHistoryInfo>('info', request),
    neighbourhood: (request) => call<GraphHistoryNeighbourhood>('neighbourhood', request),
    changes: (request) => call<GraphHistoryChanges>('changes', request),
    coverage: (request) => call<GraphHistoryCoverageResult>('coverage', request),
    history: (request) => call<GraphHistoryVersions>('history', request),
    actionRuns: (request) => call<GraphActionRunsResult>('actionRuns', request),
    find: (request) => call<GraphHistoryMatches>('find', request),
  };
  const current = (): Cancellable<ResolvedAuthority> => Object.assign(Promise.resolve({ target: { authority: 'current-authority', ...(provider === undefined ? {} : { provider }) } }), { cancel: () => undefined });
  const authority: AuthorityClient = {
    resolve: (plugin, request) => {
      resolved.push({ plugin, request });
      return current();
    },
  };
  return { reads, authority, asked, resolved };
}

const flush = async (): Promise<void> => {
  for (let turn = 0; turn < 20; turn += 1) {
    await Promise.resolve();
  }
};

/** The setting that says which connections are recorded, as the store holds it: the test turns recording on and off. */
type Setting = {
  readonly getSnapshot: () => RecordedState;
  readonly subscribe: (listener: () => void) => () => void;
  /** The handle never tells a person that recording began: that is the window's notice, which this does not draw. */
  readonly markNoticed: () => Promise<void>;
  readonly set: (next: RecordedState) => void;
};

function setting(initial: RecordedState = recordedState([{ plugin: PLUGIN, connection: NORTH }])): Setting {
  let state = initial;
  const listeners = new Set<() => void>();
  return {
    getSnapshot: () => state,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    markNoticed: async () => undefined,
    set: (next) => {
      state = next;
      for (const listener of [...listeners]) {
        listener();
      }
    },
  };
}

function made(options: { readonly offered?: boolean; readonly provider?: string | undefined; readonly open?: (route: { readonly contribution: string; readonly params: Record<string, unknown> }) => HistoryShowResultV1; readonly recorded?: Setting } = {}) {
  const host = window('provider' in options ? options.provider : PLUGIN);
  const recorded = options.recorded ?? setting();
  const open = vi.fn(options.open ?? (() => ({ ok: true }) as const));
  const follower = createGraphDouble().changes;
  // The names of the kinds are the Relationships section's, which these tests do not draw.
  // oxlint-disable-next-line typescript/promise-function-async -- a read answers a promise that has a `cancel` of its own, as the host's calls do, which an async function would wrap away
  const catalog: HistorySource['catalog'] = () => Object.assign(new Promise<never>(() => undefined), { cancel: () => undefined });
  // oxlint-disable-next-line typescript/promise-function-async -- a read answers a promise that has a `cancel` of its own, as the host's calls do, which an async function would wrap away
  const refreshLinks: HistorySource['refreshLinks'] = () => Object.assign(new Promise<never>(() => undefined), { cancel: () => undefined });
  const source: HistorySource = { reads: host.reads, changes: follower.follower, authority: host.authority, catalog, refreshLinks, recorded, offered: () => options.offered ?? true };
  const hosts = historyHostsOf(source, open);
  const handle = (connection: string | undefined = NORTH, plugin = PLUGIN): HistoryHostV1 | undefined => hosts.handleOf(recorded.getSnapshot(), plugin, connection);
  return { ...host, hosts, recorded, open, handle, follower };
}

const must = (handle: HistoryHostV1 | undefined): HistoryHostV1 => {
  if (handle === undefined) {
    throw new Error('the window gave no handle');
  }

  return handle;
};

describe('when the window has a history handle for a page', () => {
  it('follows the mode: every connection has one in all but the ones left out, and only the chosen ones in chosen', () => {
    const left = [{ plugin: PLUGIN, connection: NORTH }];
    const recorded = setting(recordedState([], { mode: 'all' }));
    const window = made({ recorded });
    expect(window.handle(), 'nothing is chosen and nothing is left out').toBeDefined();
    expect(window.handle('south')).toBeDefined();

    recorded.set(recordedState([], { mode: 'all', excluded: left }));
    expect(window.handle(), 'left out: the page offers no view of what is not recorded').toBeUndefined();
    expect(window.handle('south')).toBeDefined();

    recorded.set(recordedState(left, { mode: 'chosen', excluded: left }));
    expect(window.handle(), 'chosen: the list of connections left out says nothing').toBeDefined();
    expect(window.handle('south')).toBeUndefined();
  });

  it('has one for a connection that is recorded, and none for any other, for a window with no history in its build, and while the setting is not known', () => {
    const recorded = setting(recordedState([{ plugin: PLUGIN, connection: NORTH }]));
    const window = made({ recorded });
    expect(window.handle()).toBeDefined();
    expect(window.handle('south')).toBeUndefined();
    expect(window.hosts.handleOf(recorded.getSnapshot(), PLUGIN, undefined)).toBeUndefined();
    expect(window.handle('')).toBeUndefined();
    // Another plugin's connection of the same key is not the plugin's.
    expect(window.handle(NORTH, 'other-plugin')).toBeUndefined();

    expect(made({ offered: false, recorded }).handle()).toBeUndefined();
    expect(made({ recorded: setting(recordedState([], { phase: 'loading' })) }).handle()).toBeUndefined();
    expect(made({ recorded: setting(recordedState([{ plugin: PLUGIN, connection: NORTH }], { phase: 'failed' })) }).handle()).toBeUndefined();
  });

  it('is made once for a plugin and a connection and given again as it was, and is frozen with every member', () => {
    const window = made();
    const handle = must(window.handle());
    expect(window.handle()).toBe(handle);
    expect(Object.isFrozen(handle)).toBe(true);
  });

  it('holds the typed reads, `show` and the two ways to listen to the connection, and nothing else: no statement, no catalog, no maintenance', () => {
    expect(Object.keys(must(made().handle())).sort()).toEqual(['actionRuns', 'changes', 'coverage', 'find', 'info', 'neighbourhood', 'onChange', 'onLive', 'show', 'versions']);
  });

  it('appears and goes as the person turns recording on and off, for the page that reads it as an external store', () => {
    const recorded = setting(recordedState([]));
    const window = made({ recorded });
    const { result } = renderHook(() => useHistory(window.hosts, PLUGIN, NORTH));
    expect(result.current).toBeUndefined();

    act(() => {
      recorded.set(recordedState([{ plugin: PLUGIN, connection: NORTH }]));
    });
    expect(result.current).toBeDefined();
    const handle = result.current;

    act(() => {
      recorded.set(recordedState([{ plugin: PLUGIN, connection: NORTH }, { plugin: PLUGIN, connection: 'south' }]));
    });
    expect(result.current).toBe(handle);

    act(() => {
      recorded.set(recordedState([]));
    });
    expect(result.current).toBeUndefined();
  });

  it('is absent for a window that has no history source at all', () => {
    const { result } = renderHook(() => useHistory(undefined, PLUGIN, NORTH));
    expect(result.current).toBeUndefined();
  });
});

describe('a read is about the plugin and the connection the handle was made for', () => {
  it('names them in every call, and drops what a request carries that is not one of its own members, whoever it names', async () => {
    const window = made();
    const handle = must(window.handle());
    // A request as a careless page might write it, or a hostile one: it names another plugin and another connection in every place a request could.
    const foreign = { pluginID: 'other-plugin', plugin: 'other-plugin', route: { connection: 'south' }, connection: 'south', target: { pluginID: 'other-plugin', route: { connection: 'south' } } };
    const sneaky = <Request>(request: Request): Request => ({ ...request, ...foreign });

    void handle.versions(sneaky({ reference: reference(), limit: 5 }));
    void handle.actionRuns?.(sneaky({ reference: { ...reference(), incarnation: 'uid' }, limit: 5 }));
    void handle.neighbourhood(sneaky({ reference: reference(), up: 1, down: 2 }));
    void handle.changes(sneaky({ reference: reference(), from: '1' }));
    void handle.coverage(sneaky({ units: [{ type: 'widgets' }] }));
    void handle.find(sneaky({ type: 'widgets', prefix: 'w' }));
    void handle.info();
    await flush();

    expect(window.asked.map((read) => read.operation).sort()).toEqual(['actionRuns', 'changes', 'coverage', 'find', 'history', 'info', 'neighbourhood']);
    for (const read of window.asked) {
      const { request } = read;
      const target = read.operation === 'info' ? request : request.target;
      expect(target, read.operation).toMatchObject({ pluginID: PLUGIN, route: { connection: NORTH } });
      // Nothing of what the page named reached the history, in the target or beside it.
      expect(JSON.stringify(request), read.operation).not.toMatch(/other-plugin|south/);
      expect(Object.keys(request).filter((key) => ['plugin', 'connection', 'pluginID', 'route'].includes(key)), read.operation).toEqual(read.operation === 'info' ? ['pluginID', 'route'] : []);
    }
  });

  it('passes on the members of a request and no member that is not one of them', async () => {
    const window = made();
    const handle = must(window.handle());
    void handle.versions({ reference: reference(), from: '10', to: '20', limit: 7, cursor: 'c', ...{ extra: true } });
    const selected = { ...reference(), incarnation: 'removed-uid' };
    void handle.actionRuns?.({ reference: selected, from: '10', to: '20', limit: 7, cursor: 'opaque', ...{ extra: true, trimRuns: false } });
    void handle.neighbourhood({ reference: reference(), at: '30', up: 1, down: 2, relationships: ['owns'], maxNodes: 9 });
    void handle.changes({ reference: reference(), up: 1, down: 1, relationships: ['owns'], from: '1', to: '2', limit: 3, cursor: 'd' });
    void handle.coverage({ units: [{ type: 'widgets', scope: [{ dimension: 'bay', value: 'one' }] }], from: '5', to: '6' });
    void handle.find({ type: 'widgets', scope: [{ dimension: 'bay', value: 'one' }], prefix: 'w', at: '7', limit: 8, cursor: 'e', includeRemoved: true });
    await flush();

    const requests = Object.fromEntries(window.asked.map((read) => [read.operation, read.request]));
    expect(Object.keys(requests.history as Record<string, unknown>).sort()).toEqual(['cursor', 'from', 'limit', 'target', 'to']);
    expect(requests.actionRuns).toEqual({
      target: { pluginID: PLUGIN, route: { connection: NORTH }, reference: { ...selected, address: { ...selected.address, authority: 'current-authority' } } },
      from: '10', to: '20', limit: 7, cursor: 'opaque', trimRuns: true,
    });
    expect(requests.neighbourhood).toMatchObject({ at: '30', up: 1, down: 2, relationships: ['owns'], maxNodes: 9 });
    expect(requests.neighbourhood).not.toHaveProperty('attributes');
    expect(requests.changes).toMatchObject({ up: 1, down: 1, relationships: ['owns'], from: '1', to: '2', limit: 3, cursor: 'd' });
    expect(requests.coverage).toMatchObject({ units: [{ type: 'widgets', scope: [{ dimension: 'bay', value: 'one' }] }], from: '5', to: '6' });
    expect(requests.find).toMatchObject({ type: 'widgets', scope: [{ dimension: 'bay', value: 'one' }], prefix: 'w', at: '7', limit: 8, cursor: 'e', includeRemoved: true });
  });

  it('refuses a resource of another provider than the plugin\'s, as an invalid request, and reads nothing', async () => {
    const window = made({ provider: PLUGIN });
    const handle = must(window.handle());
    const failed = await handle.versions({ reference: reference('another-plugin') }).then(() => undefined, (error: unknown) => error);
    await flush();

    expect(window.asked).toHaveLength(0);
    expect(parseAppError(failed)).toMatchObject({ code: 'INVALID_REQUEST', recovery: 'correctRequest' });
    // The same refusal for every read that names a resource.
    for (const read of [
      handle.neighbourhood({ reference: reference('another-plugin') }),
      handle.changes({ reference: reference('another-plugin') }),
      handle.actionRuns?.({ reference: { ...reference('another-plugin'), incarnation: 'uid' } }),
    ]) {
      await expect(read).rejects.toMatchObject({ code: 'INVALID_REQUEST' });
    }

    expect(window.asked).toHaveLength(0);
  });

  it('refuses what is not a resource without asking anything of the history, and says so for a find with no type', async () => {
    const window = made();
    const handle = must(window.handle());
    await expect(handle.versions({} as never)).rejects.toMatchObject({ code: 'INVALID_REQUEST' });
    await expect(handle.neighbourhood({ reference: { address: { provider: PLUGIN } } } as never)).rejects.toMatchObject({ code: 'INVALID_REQUEST' });
    await expect(handle.changes({ reference: null } as never)).rejects.toMatchObject({ code: 'INVALID_REQUEST' });
    await expect(handle.find({} as never)).rejects.toMatchObject({ code: 'INVALID_REQUEST' });

    expect(window.asked).toHaveLength(0);
  });

  it('refuses address-only action reads before resolving authority or reading history', async () => {
    const window = made();
    const handle = must(window.handle());
    await expect(handle.actionRuns?.({ reference: reference() })).rejects.toMatchObject({ code: 'INVALID_REQUEST' });
    await expect(handle.actionRuns?.({ reference: { ...reference(), incarnation: '' } })).rejects.toMatchObject({ code: 'INVALID_REQUEST' });
    expect(window.resolved).toHaveLength(0);
    expect(window.asked).toHaveLength(0);
  });

  it('keeps one handle to its own connection when the same plugin is read in another', async () => {
    const recorded = setting(recordedState([{ plugin: PLUGIN, connection: NORTH }, { plugin: PLUGIN, connection: 'south' }]));
    const window = made({ recorded });
    void must(window.handle(NORTH)).coverage({});
    void must(window.handle('south')).coverage({});
    await flush();

    expect(window.asked.map((read) => read.request.target?.route.connection)).toEqual([NORTH, 'south']);
  });
});

describe('a read of a resource', () => {
  it('is made with the authority that is current for its kind, asked of the plugin for its own connection', async () => {
    const window = made();
    const handle = must(window.handle());
    void handle.versions({ reference: reference(PLUGIN, 'widgets', 'w1') });
    void handle.neighbourhood({ reference: reference(PLUGIN, 'widgets', 'w2') });
    await flush();

    expect(window.resolved).toEqual([{ plugin: PLUGIN, request: { route: { connection: NORTH }, type: 'widgets' } }]);
    for (const read of window.asked) {
      expect(read.request.target?.reference?.address.authority).toBe('current-authority');
    }
  });

  it('is ended by the page: its signal cancels the call that was made, and the promise rejects as a cancellation', async () => {
    const window = made();
    const handle = must(window.handle());
    const controller = new AbortController();
    const read = handle.versions({ reference: reference() }, { signal: controller.signal });
    const settled = vi.fn();
    read.then(settled, settled);
    await flush();
    expect(window.asked).toHaveLength(1);

    controller.abort();
    await flush();
    expect(window.asked[0]?.answer.cancelled()).toBe(true);
    await expect(read).rejects.toSatisfy(isCancelledError);

    // The answer of a call that was ended is dropped.
    window.asked[0]?.answer.resolve({ versions: [], next: '', coverage: NOTHING, truncation: COMPLETE } as never);
    await flush();
    expect(settled).toHaveBeenCalledTimes(1);
  });

  it('cancels an action run continuation when the page leaves its selected incarnation', async () => {
    const window = made();
    const handle = must(window.handle());
    const controller = new AbortController();
    const read = handle.actionRuns?.({ reference: { ...reference(), incarnation: 'old-uid' }, cursor: 'opaque' }, { signal: controller.signal });
    await flush();

    controller.abort();
    await expect(read).rejects.toSatisfy(isCancelledError);
    expect(window.asked[0]?.answer.cancelled()).toBe(true);
  });

  it('projects only the node facts named at call time, never cross-connection links, counts or edge facts', async () => {
    const window = made();
    const attributes = ['status', 'remaining', 'missing'];
    const read = must(window.handle()).neighbourhood({
      reference: reference(), attributes,
      ...{ links: 'all', counts: true, countBy: 'private', target: { pluginID: 'other-plugin', route: { connection: 'south' } } },
    });
    attributes.push('private');
    await flush();

    const call = window.asked[0];
    expect(call?.request).toStrictEqual({
      target: { pluginID: PLUGIN, route: { connection: NORTH }, reference: { address: { ...reference().address, authority: 'current-authority' } } },
      attributes: ['status', 'remaining', 'missing'], links: 'off',
    });
    const page = { coverage: NOTHING, truncation: COMPLETE, settled: '2' };
    const resource = { pluginID: PLUGIN, route: { connection: NORTH }, reference: reference(), addressKey: 'w1' };
    const node = { resource, depth: 0, state: 'live', unresolved: false };
    const edge = { source: 0, target: 0, type: 'uses', label: 'attached', from: '1', to: '', sense: 'inverse', origin: 'stored' };
    call?.answer.resolve({
      ...page, private: 'classified',
      nodes: [{ ...node, attributes: { status: 'Ready', remaining: 0, private: 'classified' }, extra: 'private' }],
      edges: [{ ...edge, attributes: { status: 'private' } }],
    } as never);

    await expect(read).resolves.toStrictEqual({ ...page, nodes: [{ ...node, attributes: { status: 'Ready', remaining: 0 } }], edges: [edge] });
  });

  it('omits unrequested node facts and distinguishes an empty projection result from an unavailable one', async () => {
    const window = made();
    const handle = must(window.handle());
    const plain = handle.neighbourhood({ reference: reference() });
    const projected = handle.neighbourhood({ reference: reference(), attributes: ['zone'] });
    await flush();

    const resource = { pluginID: PLUGIN, route: { connection: NORTH }, reference: reference(), addressKey: 'w1' };
    const node = { resource, depth: 0, state: 'live', unresolved: false };
    const page = { edges: [], coverage: NOTHING, truncation: COMPLETE };
    const reply = { ...page, nodes: [{ ...node, attributes: { status: 'Ready' } }] };
    window.asked[0]?.answer.resolve(reply as never);
    window.asked[1]?.answer.resolve({ ...reply, nodes: [...reply.nodes, { ...node, depth: 1, unresolved: true }] } as never);

    await expect(plain).resolves.toStrictEqual({ ...page, nodes: [node] });
    await expect(projected).resolves.toStrictEqual({ ...page, nodes: [{ ...node, attributes: {} }, { ...node, depth: 1, unresolved: true }] });
  });

  it('never requests or forwards action runs through the changes handle', async () => {
    const window = made();
    const read = must(window.handle()).changes({ reference: reference(), from: '1', ...{ runs: true, trimRuns: false, attributes: ['status'] } });
    await flush();

    const call = window.asked[0];
    expect(call?.operation).toBe('changes');
    expect(call?.request).toHaveProperty('links', 'off');
    expect(call?.request).not.toHaveProperty('runs');
    expect(call?.request).not.toHaveProperty('trimRuns');
    expect(call?.request).not.toHaveProperty('attributes');
    const changes = { nodes: [], edges: [], coverage: NOTHING, truncation: COMPLETE, next: 'next', settled: '2' };
    call?.answer.resolve({
      ...changes,
      runs: [{ runID: 'activity', sessionLabel: 'a1b2c3d4', paramsHash: 'private', links: [{ resource: { pluginID: 'other-plugin' } }] }],
      runTruncation: { truncated: true, causes: ['rows'] },
    } as never);

    await expect(read).resolves.toStrictEqual(changes);
  });

  it('hands a page the runs of actions without who made them or with what: no session label and no hash of the parameters, whatever the window was told', async () => {
    const window = made();
    const handle = must(window.handle());
    const read = handle.actionRuns?.({ reference: { ...reference(), incarnation: 'uid' } });
    await flush();

    const told = { runID: 'r1', actionID: 'restart', actorKind: 'agent', sessionLabel: 'a1b2c3d4', paramsHash: 'a'.repeat(64), added: 'later', started: '10', finished: '20', outcome: 'succeeded', role: 'target', disposition: '', incomplete: false };
    window.asked[0]?.answer.resolve({ trimmed: true, runs: [told], next: 'later', skipped: [] } as never);

    expect(await read).toStrictEqual({
      trimmed: true,
      runs: [{ runID: 'r1', actionID: 'restart', actorKind: 'agent', sessionLabel: '', started: '10', finished: '20', outcome: 'succeeded', role: 'target', disposition: '', incomplete: false }],
      next: 'later',
      skipped: [],
    });
  });

  it('links a rollback to the keyed name of the earlier row and refuses an untrimmed window answer', async () => {
    const window = made();
    const handle = must(window.handle());
    const request = { reference: { ...reference(), incarnation: 'uid' } };
    const reason = { kind: 'rollback', checkID: 'fixture-check', checkVersion: '1', findingID: 'issue', fixID: 'repair' };
    const row = { actionID: 'undo', actorKind: 'automation', started: '10', finished: '20', outcome: 'succeeded', role: 'target', disposition: '', incomplete: false };
    const prior = { ...row, actionID: 'repair', runID: 'keyed-prior', sessionLabel: '' };
    const rollback = { ...row, runID: 'keyed-undo', sessionLabel: '', origin: { ...reason, ofRun: prior.runID } };
    const read = handle.actionRuns?.(request);
    await flush();
    expect(window.asked[0]?.request.trimRuns).toBe(true);
    window.asked[0]?.answer.resolve({
      trimmed: true, runs: [{ ...rollback, sessionLabel: 'grant-00', origin: { ...rollback.origin, evidenceHash: 'b'.repeat(64), extra: 'private' } }, prior], next: '', skipped: [],
    } as never);
    expect(await read).toStrictEqual({ trimmed: true, runs: [rollback, prior], next: '', skipped: [] });

    const full = handle.actionRuns?.(request);
    await flush();
    window.asked[1]?.answer.resolve({
      runs: [{ ...row, runID: 'activity-undo', origin: { ...reason, ofRun: 'activity-prior' } }, { ...prior, runID: 'activity-prior' }], next: '', skipped: [],
    } as never);
    await expect(full).rejects.toThrow('Action history did not return a trimmed page.');
  });

  it('makes no call when the signal is aborted already, and listens to a signal no longer once the call has answered', async () => {
    const window = made();
    const handle = must(window.handle());
    const done = new AbortController();
    done.abort();
    await expect(handle.neighbourhood({ reference: reference() }, { signal: done.signal })).rejects.toSatisfy(isCancelledError);
    expect(window.asked).toHaveLength(0);

    const live = new AbortController();
    const read = handle.coverage({}, { signal: live.signal });
    await flush();
    window.asked[0]?.answer.resolve({ populations: [], coverage: NOTHING, truncation: COMPLETE } as never);
    await expect(read).resolves.toMatchObject({ populations: [] });
    live.abort();
    expect(window.asked[0]?.answer.cancelled()).toBe(false);
  });

  it('rejects with what the history rejected with', async () => {
    const window = made();
    const handle = must(window.handle());
    const read = handle.coverage({});
    await flush();
    const refusal = { code: 'UNAVAILABLE', title: 'Unavailable', message: 'Graph history is not available.' };
    window.asked[0]?.answer.reject(refusal);
    await expect(read).rejects.toBe(refusal);
  });
});

describe('what the handle tells of the history', () => {
  it('is what a plugin needs of it: whether it can be served, where it starts and what is recorded of the connection, and none of the host\'s files or settings', async () => {
    const window = made();
    const handle = must(window.handle());
    const read = handle.info();
    await flush();
    const recording = { connected: true, environment: true, types: [{ type: 'widgets', state: 'recording', partial: false, details: 'recorded' }], unrecordedRelationships: [] } as const;
    window.asked[0]?.answer.resolve({
      available: true,
      version: 'implementation 10',
      usage: { fileBytes: 10, logBytes: 1, usedBytes: 11, freeBytes: 100, historyStart: '5' }, size: { usedBytes: 0, capBytes: 0, overCap: false },
      historyStart: '5',
      settings: [{ name: 'path', value: '/somewhere/private' }],
      neighbourhoodDepth: 2,
      recording,
    } as never);

    expect(await read).toEqual({ available: true, historyStart: '5', neighbourhoodDepth: 2, recording });
    expect(window.asked[0]?.request).toEqual({ pluginID: PLUGIN, route: { connection: NORTH } });
  });

  it('tells a plugin that the history of its connection is being cleared, in what is recorded of the connection, so that it does not say the history is starting', async () => {
    const window = made();
    const handle = must(window.handle());
    const read = handle.info();
    await flush();
    const recording = { connected: true, environment: false, cleared: '5', clearing: true, types: [], unrecordedRelationships: [] } as const;
    window.asked[0]?.answer.resolve({
      available: true,
      version: 'implementation 10',
      usage: { fileBytes: 10, logBytes: 1, usedBytes: 11, freeBytes: 100, historyStart: '5' }, size: { usedBytes: 0, capBytes: 0, overCap: false },
      historyStart: '5',
      settings: [],
      neighbourhoodDepth: 2,
      recording,
    } as never);

    expect(await read).toEqual({ available: true, historyStart: '5', neighbourhoodDepth: 2, recording });
  });

  it('says why the history cannot be served when it cannot', async () => {
    const window = made();
    const handle = must(window.handle());
    const read = handle.info();
    await flush();
    window.asked[0]?.answer.resolve({ available: false, reason: 'file', usage: { fileBytes: 0, logBytes: 0, usedBytes: 0, freeBytes: 0, historyStart: '' }, size: { usedBytes: 0, capBytes: 0, overCap: false }, historyStart: '', settings: [], neighbourhoodDepth: 0 } as never);

    expect(await read).toEqual({ available: false, reason: 'file', historyStart: '', neighbourhoodDepth: 0 });
  });
});

describe('showing a resource in the Graph page', () => {
  it('opens the page with the plugin, the connection and the resource of the handle, and the instant when there is one', () => {
    const window = made();
    const handle = must(window.handle());
    expect(handle.show({ reference: reference(), at: '1700000000000000' })).toEqual({ ok: true });

    expect(window.open).toHaveBeenCalledTimes(1);
    const route = window.open.mock.calls[0]?.[0];
    expect(route?.contribution).toBe('graph');
    expect(route?.params).toEqual({ plugin: PLUGIN, connection: NORTH, resource: JSON.stringify(['omniview.address.v1', PLUGIN, 'saved-authority', 'widgets', [['bay', 'one']], 'w1']), at: '1700000000000000' });
  });

  it('opens the page on the page’s own default request with what the handle chose, so that a field the page adds to its request needs nothing here', () => {
    const window = made();
    must(window.handle()).show({ reference: reference(), at: '1700000000000000' });

    // Read back as a link is read, the route is the default request and nothing else but the connection, the resource and the instant.
    const { request, ignored } = requestOf(window.open.mock.calls[0]?.[0].params as Params);
    expect(ignored).toEqual([]);
    expect(request).toStrictEqual({ ...NO_REQUEST, plugin: PLUGIN, connection: NORTH, resource: { ...reference().address, scope: [{ dimension: 'bay', value: 'one' }] }, at: '1700000000000000' });
  });

  it('names no instant for now, whatever the request carries beside the resource', () => {
    const window = made();
    const handle = must(window.handle());
    handle.show({ reference: reference(), ...{ plugin: 'other-plugin', connection: 'south' } });

    const params = window.open.mock.calls[0]?.[0].params ?? {};
    expect(params).not.toHaveProperty('at');
    expect(params).toMatchObject({ plugin: PLUGIN, connection: NORTH });
  });

  it('answers why not when the window refuses, and when the request names no resource, and opens nothing for the second', () => {
    const refused = made({ open: () => ({ ok: false, reason: 'A new window opens in the desktop app.' }) });
    expect(must(refused.handle()).show({ reference: reference() })).toEqual({ ok: false, reason: 'A new window opens in the desktop app.' });

    const window = made();
    expect(must(window.handle()).show({} as never)).toEqual({ ok: false, reason: 'The request does not name a resource.' });
    expect(window.open).not.toHaveBeenCalled();
  });
});

describe('listening to the history of the page\'s connection', () => {
  it('follows the plugin and the connection the handle is for, with data, and tells the page a copy of the flags', () => {
    const window = made();
    const told: Array<{ readonly data: boolean; readonly recording: boolean; readonly record: boolean }> = [];

    const stop = must(window.handle()).onChange((change) => told.push(change));
    expect(window.follower.followed()).toEqual([{ target: { pluginID: PLUGIN, connectionID: NORTH }, data: true }]);
    window.follower.signal({ data: true, record: true }, { pluginID: PLUGIN, connectionID: NORTH });
    expect(told).toEqual([{ data: true, recording: false, record: true }]);

    stop();
    expect(window.follower.listening()).toEqual({ changes: 0, live: 0 });
  });

  it('is told of its own connection and of no other, and a handle of another connection follows that one', () => {
    const window = made({ recorded: setting(recordedState([{ plugin: PLUGIN, connection: NORTH }, { plugin: PLUGIN, connection: 'south' }])) });
    const north: unknown[] = [];
    const south: unknown[] = [];
    must(window.handle(NORTH)).onChange((change) => north.push(change));
    must(window.handle('south')).onChange((change) => south.push(change));

    window.follower.signal({ data: true }, { pluginID: PLUGIN, connectionID: 'south' });
    expect(north).toEqual([]);
    expect(south).toHaveLength(1);
  });

  it('says whether the page is told of changes, as the follower does', () => {
    const window = made();
    const lives: boolean[] = [];
    const stop = must(window.handle()).onLive((live) => lives.push(live));
    window.follower.live(false);
    window.follower.live(true);
    expect(lives).toEqual([true, false, true]);
    stop();
    expect(window.follower.listening().live).toBe(0);
  });

  it('gives the page a function to stop with and no more, and tells it nothing of what the window follows besides its connection', () => {
    const window = made();
    const calls: unknown[][] = [];
    const stopChanges = must(window.handle()).onChange(() => undefined);
    const stopLive = must(window.handle()).onLive((...told) => calls.push(told));

    expect(Object.keys(stopChanges), 'the follower\'s own can name other connections to follow, which is the window\'s to say and not a plugin\'s').toEqual([]);
    window.follower.complete(false);
    expect(calls, 'a page of the window that follows more than the connection is not the plugin\'s business: it is told whether it is told, and nothing else').toEqual([[true], [true]]);
    stopChanges();
    stopLive();
    expect(window.follower.listening()).toEqual({ changes: 0, live: 0 });
  });
});
