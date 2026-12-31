import * as real from '@omniviewdev/runtime/ui/v2';
import { renderHook } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createElement } from 'react';
import { describe, expect, it, vi, type Mock } from 'vitest';
import {
  endingSignal,
  useOwnerPluginId,
} from '../../../../packages/omniviewdev-runtime/src/hooks/boundPlugin';
import { LentReaderContext } from '../../../../packages/omniviewdev-runtime/src/viewdata/lentReader';
import { boundCalls } from '../../boundCalls';
import { contributorRuntime, type RuntimeCalls } from './extensionRuntime';

// The copy as a unit, against spies in the place of the entry's functions that take a plugin ID: what the copy is made of, what it refuses and what it counts. That every call of the real hooks is addressed to the contributor is read from the wire, in `ExtensionView.runtime.test.tsx`.
const CONTRIBUTOR = 'peer';
const OWNER = 'workspace';
const WITHDRAWN = 'Its load was withdrawn, so it can read nothing more.';

/** Every function of the entry that reads or opens something of a plugin. */
const BOUND = [
  'useConnectionReadiness',
  'useConnectionMetadata',
  'useConnections',
  'useResourceTypes',
  'useResolvedResourceTarget',
  'useBinding',
  'openLogSession',
  'openSignalLogs',
  'listConnections',
  'useSignalCatalog',
  'useSignalQuery',
  'useTableSignalDemand',
  'useSignalEvents',
  'usePageObject',
  'useObject',
  'useObjects',
];
const PASSED = [
  'addressKey',
  'connectionIdentity',
  'connectionVisualKey',
  'coverageUnitsOf',
  'describedVisualKey',
  'detailStateOf',
  'exactAt',
  'exactBody',
  'folderVisualKey',
  'isCancelledError',
  'jsonToValue',
  'linkedRead',
  'listSourceStateOf',
  'parseAppError',
  'populationOf',
  'readField',
  'resourceVisualKey',
  'scopeKeyOf',
  'sortedScope',
  'typeVisualKey',
  'unobservedSet',
  'valueToJSON',
];
/** The window's visuals, as they are: the host resolves them for the window, not for a plugin. */
const WINDOW = ['useVisual', 'useWatchedVisual', 'visualSource'];
/** The copy shares the entry's graph helpers, immutable presets and access-free demand hook. */
const GRAPH = [
  'axisChangesOf',
  'defaultVersionRow',
  'gapSpansOf',
  'ghostOf',
  'graphAttributes',
  'graphHintAttributes',
  'graphLensChoices',
  'graphLenses',
  'hueOf',
  'idOfEdge',
  'instantOfVersionRow',
  'joinTail',
  'joinVersions',
  'membersOf',
  'notedGroups',
  'offeredGraphLenses',
  'projectGraph',
  'recordedOfVersion',
  'roleOf',
  'sameNeighbourhood',
  'sceneOf',
  'settledMillis',
  'versionAt',
  'versionDetailOf',
  'versionRowsOf',
  'versionsCompare',
  'visualOf',
  'withGhost',
];
/** What the copy holds in the window for the contributor: it reads nothing, so it is neither counted nor refused. */
const HELD = ['useDraft', 'useOpenPage', 'useUnsaved', 'useViewParams', 'useViewTitle'];
/** Owner-page capabilities that never reach a contribution. */
const WITHHELD = [
  'actionRunResultOf',
  'RunLine',
  'callAction',
  'createObject',
  'extensionRootOf',
  'newPress',
  'openResource',
  'pluginData',
  'runAction',
  'telemetry',
  'useActionRun',
  'useConnectionFindings',
  'useFindings',
  'useRun',
  'useRuns',
];

function entry() {
  const stream = (): { close: ReturnType<typeof vi.fn> } => ({
    close: vi.fn(async () => Promise.resolve()),
  });
  const spies: Record<string, Mock<(...args: unknown[]) => unknown>> = Object.fromEntries(
    BOUND.map((name) => [
      name,
      vi.fn<(...args: unknown[]) => unknown>(() =>
        name === 'openLogSession' || name === 'openSignalLogs' ? stream() : { called: name },
      ),
    ]),
  );
  const runtime: typeof real = { ...real, ...spies };
  return { runtime, spies, stream };
}

function copy(scope: { backend?: boolean; controller?: AbortController } = {}) {
  const { controller = new AbortController(), backend } = scope;
  const calls: RuntimeCalls = { calls: 0, failed: 0 };
  const made = entry();
  return {
    ...made,
    controller,
    calls,
    copy: contributorRuntime(CONTRIBUTOR, made.runtime, {
      signal: controller.signal,
      backend,
      calls,
    }) as Record<string, (...args: unknown[]) => unknown>,
  };
}

describe('the curated entry as a contributor sees it', () => {
  it('never hands on the caller’s own options: a getter or a frozen object is read once, and what the entry receives holds the contributor as plain data', () => {
    const { copy: seen, spies } = copy();
    let reads = 0;
    const tricky = {
      get pluginID() {
        reads++;
        return reads === 1 ? OWNER : 'another';
      },
      enabled: true,
    };
    seen.useConnectionReadiness(tricky);
    seen.useConnectionReadiness(Object.freeze({ pluginID: OWNER }));
    const [[first], [second]] = spies.useConnectionReadiness.mock.calls as Array<
      [Record<string, unknown>]
    >;
    expect(reads).toBe(1);
    expect(first).not.toBe(tricky);
    for (const sent of [first, second]) {
      expect(Object.getOwnPropertyDescriptor(sent, 'pluginID')).toMatchObject({
        value: CONTRIBUTOR,
        writable: true,
      });
    }

    expect(Object.getOwnPropertyDescriptor(tricky, 'pluginID')?.get).toBeTypeOf('function');
  });

  it("names the contributor's plugin in every binding it reads, whatever the caller names or leaves out, and hands the binding and the projection on as the plain data they were read as", () => {
    const { copy: seen, spies } = copy();
    const projection = { fields: ['/metadata/name'] };
    const tricky = {
      source: 'resources',
      connection: 'c',
      type: 'things',
      get plugin() {
        return OWNER;
      },
    };
    seen.useBinding(tricky, projection);
    seen.useBinding({
      source: 'object',
      plugin: 'another',
      subject: { route: { connection: 'c' } },
    });
    seen.useBinding(undefined);
    expect(spies.useBinding.mock.calls).toEqual([
      [{ source: 'resources', connection: 'c', type: 'things', plugin: CONTRIBUTOR }, projection],
      [
        { source: 'object', plugin: CONTRIBUTOR, subject: { route: { connection: 'c' } } },
        undefined,
      ],
      [undefined, undefined],
    ]);
    // The caller's own object is read, not handed on.
    expect(spies.useBinding.mock.calls[0][0]).not.toBe(tricky);
    expect(
      Object.getOwnPropertyDescriptor(spies.useBinding.mock.calls[0][0], 'plugin'),
    ).toMatchObject({ value: CONTRIBUTOR, writable: true });
  });

  it("takes a binding for a lent one only by a text in `of`, read once: anything else there leaves it the contributor's own", () => {
    let asked = 0;
    const names = [
      { of: () => undefined, source: 'resources', plugin: OWNER },
      { of: null, source: 'resources', plugin: OWNER },
      { of: { toString: () => OWNER }, source: 'resources', plugin: OWNER },
      {
        source: 'resources',
        plugin: OWNER,
        get of() {
          return asked++ === 0 ? undefined : OWNER;
        },
      },
      new Proxy({ of: () => undefined, source: 'resources', plugin: OWNER }, {}),
      Object.create(
        { of: OWNER },
        {
          source: { value: 'resources', enumerable: true },
          plugin: { value: OWNER, enumerable: true },
        },
      ),
    ];
    for (const binding of names) {
      const { copy: seen, spies } = copy();
      seen.useBinding(binding);
      expect(spies.useBinding.mock.calls[0]?.[0]).toMatchObject({ plugin: CONTRIBUTOR });
    }

    expect(asked).toBe(1);
  });

  it("lets a contributor with no backend read what a page's plugin lends it, its refresh too, and nothing of its own", () => {
    const { copy: seen, spies } = copy({ backend: false });
    for (const name of ['usePageObject', 'useObject', 'useObjects']) {
      spies[name].mockImplementation(() => ({ refresh: () => 'asked' }));
    }

    for (const read of [
      seen.usePageObject(),
      seen.useObject({ plugin: OWNER, handle: 'row' }),
      seen.useObject(undefined),
      seen.useObjects({ owner: OWNER, type: 'things' }),
    ]) {
      expect((read as { refresh: () => string }).refresh()).toBe('asked');
    }

    expect(() => seen.useObject({ plugin: CONTRIBUTOR, handle: 'row' })).toThrow(
      'It has no backend, so it has no data to read.',
    );
    expect(() => seen.useBinding({ source: 'object' })).toThrow(
      'It has no backend, so it has no data to read.',
    );
  });

  it('hands on the hooks’ own refusals, and the old read of another plugin’s, as the runtime says them', () => {
    const calls: RuntimeCalls = { calls: 0, failed: 0 };
    const seen = contributorRuntime(CONTRIBUTOR, real, {
      signal: new AbortController().signal,
      backend: false,
      calls,
    }) as unknown as typeof real;
    const listing = seen.useObjects as unknown as (type: unknown) => real.BindingResult<unknown>;
    const reader = {
      contributor: CONTRIBUTOR,
      page: JSON.stringify({ plugin: OWNER, connection: 'c' }),
    };
    const { result } = renderHook(
      () => [
        listing({ owner: OWNER, type: 'things/*' }),
        seen.useObject({ record: {} } as unknown as real.ObjectRow),
        seen.useObject(null),
        seen.useBinding({ of: OWNER, source: 'object' } as never),
      ],
      {
        wrapper: ({ children }) =>
          createElement(
            QueryClientProvider,
            { client: new QueryClient() },
            createElement(LentReaderContext.Provider, { value: reader }, children),
          ),
      },
    );

    expect(result.current.map((read) => [read.state.phase, read.state.error?.code])).toEqual([
      ['failed', 'UNSUPPORTED'],
      ['failed', 'UNSUPPORTED'],
      ['idle', undefined],
      ['failed', 'UNSUPPORTED'],
    ]);
    expect(result.current[3].state.error?.message).toContain(
      'usePageObject, useObject or useObjects',
    );
    for (const read of result.current) {
      expect(read.refresh).toBeTypeOf('function');
    }
  });

  it('refuses read actions before a contributor can open a binding, even through a getter or JSON override', () => {
    const { copy: seen, calls, spies } = copy();
    const read = { source: 'read', action: 'inspect', target: {} };
    const source = vi.fn(() => 'read');
    const getter = {
      get source() {
        return source();
      },
    };
    for (const binding of [read, getter, { source: 'object', toJSON: () => read }]) {
      expect(() => seen.useBinding(binding)).toThrow('Extension views cannot open read actions.');
    }

    expect(source).toHaveBeenCalledOnce();
    expect(calls).toMatchObject({ calls: 3, failed: 3 });
    expect(spies.useBinding).not.toHaveBeenCalled();
  });

  it("refuses a binding of the graph, which only the host's own sections read, before it reaches the entry, whatever it is read through", () => {
    const { copy: seen, calls, spies } = copy();
    const graph = {
      source: 'graph',
      read: 'neighbourhood',
      request: { target: { pluginID: OWNER } },
    };
    const source = vi.fn(() => 'graph');
    const getter = {
      get source() {
        return source();
      },
    };
    for (const binding of [graph, getter, { source: 'resources', toJSON: () => graph }]) {
      expect(() => seen.useBinding(binding)).toThrow(
        binding === graph || binding === getter
          ? 'Extension views cannot read the graph.'
          : 'Extension views cannot open read actions.',
      );
    }

    expect(source).toHaveBeenCalledOnce();
    expect(calls).toMatchObject({ calls: 3, failed: 3 });
    expect(spies.useBinding).not.toHaveBeenCalled();
  });

  it('reads signals as the plugin of the page or the contributor, whatever a subject names, and ends a contributor’s with its load', () => {
    const { runtime, spies, copy: seen, controller } = copy();
    const heard = () => ({ owner: useOwnerPluginId(), ends: endingSignal() });
    spies.useSignalCatalog.mockImplementation(function useHeard() {
      return heard();
    });
    spies.useSignalQuery.mockImplementation(function useHeard() {
      return heard();
    });
    const subject = { pluginId: OWNER, route: { connection: 'c' } };
    const page = boundCalls('paged', runtime);

    const { result } = renderHook(
      () =>
        [
          seen.useSignalCatalog(subject),
          seen.useSignalQuery({ subjects: [subject], signals: ['load'] }),
          page.useSignalCatalog(subject),
          page.useSignalQuery({ subjects: [subject], signals: ['load'] }),
        ] as unknown as Array<ReturnType<typeof heard>>,
    );

    expect(result.current.map((call) => call.owner)).toEqual([
      CONTRIBUTOR,
      CONTRIBUTOR,
      'paged',
      'paged',
    ]);
    expect(result.current.map((call) => call.ends)).toEqual([
      controller.signal,
      controller.signal,
      undefined,
      undefined,
    ]);
  });

  it('holds exactly the entry’s own names, each bound, passed or copied, and withholds owner-page capabilities', () => {
    // A name that the entry gains is neither here nor in the copy: this list is written out, as the entry's own test writes its names (`ui/v2.test.ts`).
    expect(Object.keys(real).sort()).toEqual(
      [...BOUND, ...HELD, ...PASSED, ...GRAPH, ...WINDOW, 'ErrorTypes', ...WITHHELD].sort(),
    );
    const { copy: seen, runtime } = copy();
    expect(Object.keys(seen).sort()).toEqual(
      [...BOUND, ...HELD, ...PASSED, ...GRAPH, ...WINDOW, 'ErrorTypes'].sort(),
    );
    for (const name of [...BOUND, ...HELD]) {
      expect(seen[name], name).not.toBe((runtime as unknown as Record<string, unknown>)[name]);
    }

    for (const name of [...PASSED, ...GRAPH, ...WINDOW]) {
      expect(seen[name], name).toBe((real as unknown as Record<string, unknown>)[name]);
    }
  });

  it("holds no client of the host's apply, and no other private host service", () => {
    const { copy: seen } = copy();
    expect(
      Object.keys(seen).filter((name) =>
        ['applyResource', 'previewAction', 'callHostAction', 'runBulkAction'].includes(name),
      ),
    ).toEqual([]);
  });

  it('leads nowhere from the copy to the entry: no prototype or owner-page capabilities', () => {
    const { copy: seen } = copy();
    const ours = Object.getOwnPropertyNames(seen);
    expect(Object.getPrototypeOf(seen)).toBeNull();
    for (const name of WITHHELD) {
      expect(ours, name).not.toContain(name);
      expect(name in seen, name).toBe(false);
      expect(seen[name], name).toBeUndefined();
      expect(Reflect.get(seen, name), name).toBeUndefined();
      expect({ ...seen }[name], name).toBeUndefined();
    }

    const unbound = new Set(Object.values(real));
    expect(
      Object.entries(seen)
        .filter(([, value]) => unbound.has(value))
        .map(([name]) => name)
        .sort(),
    ).toEqual([...PASSED, ...GRAPH, ...WINDOW].sort());
  });

  it('cannot be changed: no member replaced, added or removed, and no prototype set', () => {
    const { copy: seen } = copy();
    expect(Object.isFrozen(seen)).toBe(true);
    expect(() => {
      seen.useConnections = real.useConnections as never;
    }).toThrow(TypeError);
    for (const name of WITHHELD) {
      expect(() => {
        seen[name] = (real as unknown as Record<string, never>)[name]!;
      }, name).toThrow(TypeError);
    }

    expect(() => {
      delete seen.useConnections;
    }).toThrow(TypeError);
    expect('useResources' in seen).toBe(false);
    expect(() => Object.setPrototypeOf(seen, real)).toThrow(TypeError);
    expect(Object.getOwnPropertyDescriptor(seen, 'useConnections')?.writable).toBe(false);
  });

  it('cannot change a shared graph preset, including its arrays and nested descriptors', () => {
    const { copy: seen } = copy();
    const expectFrozen = (value: unknown): void => {
      if (typeof value === 'object' && value !== null) {
        expect(Object.isFrozen(value)).toBe(true);
        Object.values(value).forEach(expectFrozen);
      }
    };

    expect(seen.graphLenses).toBeTypeOf('object');
    expectFrozen(seen.graphLenses);
  });

  it('gives a frozen copy of the error names, not the object that every plugin and the host share', () => {
    const { copy: seen } = copy();
    const names = seen.ErrorTypes as unknown as typeof real.ErrorTypes;
    expect(names).toEqual(real.ErrorTypes);
    expect(names).not.toBe(real.ErrorTypes);
    expect(Object.isFrozen(names)).toBe(true);
  });

  it('answers nothing once its load is withdrawn: every call is refused with a sentence, counted, and reaches nothing', () => {
    const { copy: seen, spies, controller, calls } = copy();
    for (const name of BOUND) {
      seen[name]({ connection: 'c' });
    }

    const before = BOUND.map((name) => spies[name].mock.calls.length);
    controller.abort();
    for (const name of BOUND) {
      expect(() => seen[name]({ connection: 'c' }), name).toThrow(WITHDRAWN);
    }

    expect(BOUND.map((name) => spies[name].mock.calls.length)).toEqual(before);
    expect([calls.calls, calls.failed]).toEqual([BOUND.length * 2, BOUND.length]);
    expect(PASSED.every((name) => typeof seen[name] === 'function')).toBe(true);
  });

  it('refuses every call of a plugin that has no backend, with the sentence that says so, and answers the helpers and a plugin that does not say', () => {
    const none = copy({ backend: false });
    // What the page's plugin lends needs none of the contributor's backend (below).
    const own = BOUND.filter(
      (name) => !['usePageObject', 'useObject', 'useObjects'].includes(name),
    );
    for (const name of own) {
      expect(() => none.copy[name]({}), name).toThrow(
        'It has no backend, so it has no data to read.',
      );
      expect(none.spies[name]).not.toHaveBeenCalled();
    }

    expect(none.copy.jsonToValue('x')).toEqual({ kind: 'string', value: 'x' });
    expect(none.copy.graphAttributes(undefined, true)).toEqual(['status', 'statusRole']);
    expect(none.copy.roleOf('owns')).toMatchObject({ role: 'hierarchy' });
    const address = { provider: 'p', authority: 'a', type: 'thing', scope: [], id: 'local' };
    const addressKey = real.addressKey(address);
    if (addressKey === undefined) {
      throw new Error('The local fixture must have a valid address');
    }

    const node: real.SceneNode = {
      id: 'local',
      depth: 0,
      state: 'live',
      unresolved: false,
      unobserved: false,
      resource: {
        pluginID: CONTRIBUTOR,
        route: { connection: 'c' },
        reference: { address },
        addressKey,
      },
    };
    expect(
      none.copy.projectGraph(
        [node],
        [{ id: 'link', source: 'local', target: 'missing', edge: { type: 'uses', to: '' } }],
        {
          lens: real.graphLenses.dependencies,
          kindName: (type) => type,
          words: { relationship: (type) => type, stateLabel: (state) => state },
        } satisfies real.GraphProjectionOptions,
      ),
    ).toMatchObject({ nodes: [{ id: 'local' }], edges: [] });
    expect(none.calls).toMatchObject({ calls: own.length, failed: own.length });
    for (const backend of [true, undefined]) {
      const some = copy({ backend });
      for (const name of BOUND) {
        some.copy[name]({});
        expect(some.spies[name], String(backend)).toHaveBeenCalledTimes(1);
      }
    }
  });

  it("closes a signal log that it opened for the contributor, as the contributor's own plugin, when its load ends", async () => {
    const { copy: seen, spies, controller, stream } = copy();
    const opened = stream();
    spies.openSignalLogs.mockReturnValueOnce(opened);
    seen.openSignalLogs({ plugin: OWNER, connection: 'c', signal: 's' });

    expect(spies.openSignalLogs).toHaveBeenCalledWith(
      { plugin: CONTRIBUTOR, connection: 'c', signal: 's' },
      undefined,
    );
    controller.abort();
    await Promise.resolve();
    expect(opened.close).toHaveBeenCalledTimes(1);
  });

  it('closes the log sessions it opened with openLogSession when its load ends, once, and a session that cannot be closed costs no other its close', async () => {
    const open = 'openLogSession';
    const { copy: seen, spies, controller, stream } = copy();
    const [a, b, c] = [stream(), stream(), stream()];
    a.close.mockImplementation(() => {
      throw new Error('cannot close');
    });
    b.close.mockImplementation(async () => Promise.reject(new Error('refused')));
    for (const opened of [a, b, c]) {
      spies[open].mockReturnValueOnce(opened);
      seen[open]({ connection: 'c' });
    }

    expect([a, b, c].map(({ close }) => close.mock.calls.length)).toEqual([0, 0, 0]);
    controller.abort();
    controller.abort();
    await Promise.resolve();
    expect([a, b, c].map(({ close }) => close.mock.calls.length)).toEqual([1, 1, 1]);
  });

  it('hands back the members of what openLogSession opened and a close of its own, and a store that was closed is not closed again when its load ends', async () => {
    const open = 'openLogSession';
    const { copy: seen, spies, controller, stream } = copy();
    const opened = { ...stream(), id: 'one', read: vi.fn() };
    spies[open].mockReturnValueOnce(opened);
    const returned = seen[open]({ connection: 'c' }) as {
      readonly id: string;
      readonly read: unknown;
      readonly close: () => Promise<void>;
    };
    expect(Object.keys(returned).sort()).toEqual(['close', 'id', 'read']);
    expect(returned.id).toBe('one');
    expect(returned.read).toBe(opened.read);
    expect(Object.isFrozen(returned)).toBe(true);
    await returned.close();
    expect(opened.close).toHaveBeenCalledOnce();
    controller.abort();
    await Promise.resolve();
    expect(opened.close).toHaveBeenCalledOnce();
  });

  it('closes what openLogSession opened when its load ends, though its code let go of it without closing it: nothing refers to a store but the copy, and an engine may collect what nothing refers to', async () => {
    const open = 'openLogSession';
    // A weak reference answers nothing once its object was collected, which the engine may do whenever nothing refers to the object: this stands in for a collection that comes between the last use of the store and the end of the load.
    const collected = new Set<Record<string, unknown>>();
    class Collectable {
      constructor(private readonly target: Record<string, unknown>) {}

      deref(): Record<string, unknown> | undefined {
        return collected.has(this.target) ? undefined : this.target;
      }
    }

    vi.stubGlobal('WeakRef', Collectable);
    try {
      const { copy: seen, spies, controller, stream } = copy();
      const dropped = stream();
      spies[open].mockReturnValueOnce(dropped);
      seen[open]({ connection: 'c' });
      collected.add(dropped);
      controller.abort();
      await Promise.resolve();
      expect(dropped.close).toHaveBeenCalledOnce();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('closes the log sessions it opened together, and gives the entry the contributor as their plugin, whatever the caller names', async () => {
    const { copy: seen, spies, controller, stream } = copy();
    const [first, second] = [stream(), stream()];
    spies.openLogSession.mockReturnValueOnce(first).mockReturnValueOnce(second);
    expect(
      seen.openLogSession({ plugin: OWNER, connection: 'c', origins: [] }, { maxBufferedLines: 5 }),
    ).toHaveProperty('close');
    expect(
      seen.openLogSession({ plugin: OWNER, connection: 'd', origins: [] }, { maxBufferedLines: 6 }),
    ).toHaveProperty('close');
    expect(spies.openLogSession).toHaveBeenNthCalledWith(
      1,
      { plugin: CONTRIBUTOR, connection: 'c', origins: [] },
      { maxBufferedLines: 5 },
    );
    expect(spies.openLogSession).toHaveBeenNthCalledWith(
      2,
      { plugin: CONTRIBUTOR, connection: 'd', origins: [] },
      { maxBufferedLines: 6 },
    );
    expect([first, second].map(({ close }) => close.mock.calls.length)).toEqual([0, 0]);
    controller.abort();
    await Promise.resolve();
    expect([first, second].map(({ close }) => close.mock.calls.length)).toEqual([1, 1]);
  });

  it('counts every call of a hook, of a function a hook handed back and of openLogSession, keeps the latest by name and time, and counts the helpers as nothing', () => {
    const { copy: seen, calls, spies } = copy();
    spies.useConnectionReadiness.mockReturnValue({ connect: vi.fn() });
    seen.useConnections({});
    seen.useConnections({});
    seen.openLogSession({ connection: 'c', origins: [] });
    expect(calls).toMatchObject({ calls: 3, failed: 0, last: { call: 'openLogSession' } });
    const readiness = seen.useConnectionReadiness({ connectionID: 'c' }) as { connect: () => void };
    readiness.connect();
    // The pure helpers take what they are made for: text for a key, a list for populations and scopes, an address for a resource, a record for its body.
    const address = { provider: 'p', authority: 'a', type: 't', scope: [], id: 'i' };
    const given: Record<string, unknown[]> = {
      addressKey: [address],
      coverageUnitsOf: [[]],
      describedVisualKey: ['provider', 'type', {}],
      exactAt: [{ body: {} }, []],
      exactBody: [{ body: {} }],
      populationOf: [address],
      linkedRead: [{ state: 'loading' }, 't'],
      readField: [undefined, []],
      scopeKeyOf: [[]],
      sortedScope: [[]],
      unobservedSet: [[]],
    };
    for (const name of PASSED) {
      seen[name](...(given[name] ?? ['x']));
    }

    expect(calls).toMatchObject({
      calls: 5,
      failed: 0,
      last: { call: 'useConnectionReadiness.connect' },
    });
    expect(typeof calls.last?.at).toBe('number');
  });

  it('hands back one twin for each original function, which does what the original does until the load is withdrawn and then answers nothing', () => {
    const { copy: seen, spies, controller } = copy();
    const connect = vi.fn(() => 'connected');
    spies.useConnectionReadiness.mockImplementation(() => ({ phase: 'connected', connect }));
    const [first, second] = [
      seen.useConnectionReadiness({}),
      seen.useConnectionReadiness({}),
    ] as Array<{ connect: () => string }>;
    expect(first.connect).toBe(second.connect);
    expect(first.connect).not.toBe(connect);
    expect(first.connect()).toBe('connected');
    expect(connect).toHaveBeenCalledOnce();
    controller.abort();
    expect(() => first.connect()).toThrow(WITHDRAWN);
    expect(connect).toHaveBeenCalledOnce();
  });

  it('wraps a plain result as far as its members’ members, reads no member before the contributor does, and hands back what is not a plain object as it is', () => {
    const { copy: seen, spies } = copy();
    const task = vi.fn();
    let reads = 0;
    const resources = {
      refetch: task,
      deeper: { again: { task } },
      get data() {
        reads++;
        return [task];
      },
    };
    const [list, error, when, map] = [[task], new Error('x'), new Date(0), new Map()];
    spies.useConnections.mockReturnValue({ resources, task, list, error, when, map });
    const result = seen.useConnections({}) as {
      resources: typeof resources;
      task: unknown;
      list: unknown;
      error: unknown;
      when: unknown;
      map: unknown;
    };
    expect(reads).toBe(0);
    expect(result.task).not.toBe(task);
    expect(result.resources.refetch).not.toBe(task);
    expect(result.resources).toBe(result.resources);
    expect(result.resources.deeper).toBe(resources.deeper);
    expect(result.resources.data).toEqual([task]);
    expect(reads).toBe(1);
    expect([result.list, result.error, result.when, result.map]).toEqual([list, error, when, map]);
    expect([
      result.list === list,
      result.error === error,
      result.when === when,
      result.map === map,
    ]).toEqual([true, true, true, true]);
  });
});
