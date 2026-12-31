import React from 'react';
import { act, cleanup, render, renderHook, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, beforeEach, describe, expect, expectTypeOf, it, vi } from 'vitest';
import type * as WailsRuntime from '@wailsio/runtime';

// The real readiness store, registry, store and hook: only the transport is a stand-in. What the host tells the window comes through the one topic, as it does.
const mocks = vi.hoisted(() => ({
  on: vi.fn(),
  open: vi.fn(),
  sync: vi.fn(),
  refresh: vi.fn(),
  visible: vi.fn(),
  close: vi.fn(),
  check: vi.fn(),
  catalog: vi.fn(),
  resolveTarget: vi.fn(),
  openHandle: vi.fn(),
  metadata: vi.fn(),
  refreshMetadata: vi.fn(),
  enumerate: vi.fn(),
}));
vi.mock('@wailsio/runtime', async (importOriginal) => ({
  ...(await importOriginal<typeof WailsRuntime>()),
  Events: { On: mocks.on },
}));
vi.mock(
  '../bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper',
  () => ({ CheckConnection: mocks.check, StartConnection: vi.fn(), StopConnection: vi.fn() }),
);
vi.mock('../resource/v2/plugin-graph-client', () => ({ Open: mocks.openHandle }));
vi.mock('../resource/v2/client', () => ({
  Catalog: mocks.catalog,
  ResolveTarget: mocks.resolveTarget,
  Enumerate: mocks.enumerate,
  GetConnectionMetadata: mocks.metadata,
  RefreshConnectionMetadata: mocks.refreshMetadata,
}));
vi.mock('./client', async (importOriginal) => ({
  ...(await importOriginal<object>()),
  Open: mocks.open,
  Sync: mocks.sync,
  Refresh: mocks.refresh,
  Visible: mocks.visible,
  Close: mocks.close,
}));
const graphView = vi.hoisted(() => ({
  open: vi.fn<(request: { binding: string }, read: string) => Promise<unknown>>(),
}));
vi.mock('./graph', () => ({ openGraphView: graphView.open }));
vi.mock('../visuals/host', () => ({
  visualStore: { admit: vi.fn(), hold: vi.fn(), release: vi.fn() },
}));

import { resetConnectionReadinessForTests } from '../connection/connectionReadiness';
import { PluginContext } from '../context/plugins/PluginContext';
import { PanelVisibility } from '../context/visibility/PanelVisibilityContext';
import { useConnectionReadiness } from '../hooks/connection/useConnectionReadiness';
import { useConnectionMetadata } from '../hooks/connection/useConnectionMetadata';
import { useResolvedResourceTarget } from '../hooks/resource/useResolvedResourceTarget';
import { setFrontendSpanRecorder, type FrontendSpanRecorder } from '../telemetry/frontendSpans';
import type { HostRecord, HostSourceStatus, ViewDataEvent } from '../resource/v2/host';
import type { GraphMatches } from '../resource/v2/graph-history';
import type {
  GraphFeed,
  HandleBinding,
  LentBinding,
  ObjectBinding,
  PluginGraphBinding,
  ResourcesBinding,
} from './binding';
import { VIEW_LINGER_MS } from './limits';
import { RefusedToldContext } from './listStanding';
import { registryFor } from './registry';
import { busyWait } from './retry';
import type { DataState } from './state';
import { LiveSignalsScope } from '../signals/live';
import './lent';
import { LentReaderContext, type LentReader, type LentRow } from './lentReader';
import { useBinding, type BindingResult, useRead } from './useBinding';
import { useObject, useObjects, usePageObject } from './lentHooks';
import type { LinkedRowV2 } from '../ui/extensions/v2';

const route = { connection: 'c' };
const binding: ResourcesBinding = {
  source: 'resources',
  plugin: 'plugin',
  connection: 'c',
  type: 'items',
  scope: [{ dimension: 'namespace', match: 'oneOf', values: ['team-a', 'team-b'] }],
};
const object: ObjectBinding = {
  source: 'object',
  plugin: 'plugin',
  subject: {
    route,
    reference: {
      address: { provider: 'provider', authority: 'authority', type: 'items', scope: [], id: 'x' },
    },
  },
};
const target = {
  route,
  provider: 'provider',
  authority: 'authority',
  type: 'items',
  scope: [],
  representation: 'raw',
};
const following: HostSourceStatus = {
  state: 'following',
  mode: 'snapshotAndUpdates',
  count: { kind: 'exact', value: '1' },
};
const live: DataState = {
  phase: 'ready',
  freshness: 'live',
  coverage: 'complete',
  asOf: '2026-12-16T01:00:00Z',
  source: { owner: 'sessions', key: 'audience:digest' },
};
const row = (key: string, name = key) =>
  ({ key, addressKey: key, targetId: 't', route, record: { name } }) as unknown as HostRecord;

const handlers = new Map<string, (event: { data: unknown }) => void>();
let client: QueryClient;
let owner: string | undefined;
const wrapper = ({ children }: { children: React.ReactNode }) =>
  React.createElement(
    QueryClientProvider,
    { client },
    owner === undefined
      ? children
      : React.createElement(
          PluginContext.Provider,
          { value: { pluginId: owner, meta: {} as never, settings: {} } },
          children,
        ),
  );
/** Moves the clock, letting the promises and the frames it releases run. */
const advance = (ms: number) =>
  act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
/** The plugin runs again: its connections are of another generation. */
const replaceConnection = () =>
  act(async () => {
    handlers.get('plugin/recovered')?.({ data: { pluginID: 'plugin' } });
    await vi.advanceTimersByTimeAsync(20);
  });
/** What the host tells the window: one batch of the events of the view, in the order the view made them. */
const tell = (
  ...events: Array<
    Pick<ViewDataEvent, 'viewGeneration' | 'sequence' | 'kind'> & Partial<ViewDataEvent>
  >
) =>
  act(async () => {
    handlers.get('viewdata/batch')?.({
      data: { events: events.map((event) => ({ viewId: 'view', ...event })) },
    });
    await vi.advanceTimersByTimeAsync(20);
  });
const snapshot = (generation: string, records: HostRecord[], state: DataState = live) =>
  tell(
    { viewGeneration: generation, sequence: '1', kind: 'snapshot', records },
    { viewGeneration: generation, sequence: '2', kind: 'snapshotEnd', status: following, state },
  );
/** The view is open, its sync asked for and its first snapshot told. */
async function ready<T>(render: () => T, records: HostRecord[] = [row('a')]) {
  const view = renderHook(render, { wrapper });
  await waitFor(() => {
    expect(mocks.sync).toHaveBeenCalledTimes(1);
  });
  await snapshot('one', records);
  return view;
}

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  client = new QueryClient({ defaultOptions: { queries: { refetchOnWindowFocus: false } } });
  owner = undefined;
  handlers.clear();
  mocks.on
    .mockReset()
    .mockImplementation((topic: string, callback: (event: { data: unknown }) => void) => {
      handlers.set(topic, callback);
      return () => {
        handlers.delete(topic);
      };
    });
  mocks.check
    .mockReset()
    .mockResolvedValue({ status: 'CONNECTED', connection: { id: 'c' }, error: '', details: '' });
  mocks.open
    .mockReset()
    .mockResolvedValue({
      viewId: 'view',
      mode: 'snapshotAndUpdates',
      pullCursor: 'cursor',
      target,
    });
  mocks.sync.mockReset().mockResolvedValue(undefined);
  mocks.openHandle.mockReset();
  mocks.refresh.mockReset().mockResolvedValue(undefined);
  mocks.visible.mockReset().mockResolvedValue(undefined);
  mocks.close.mockReset().mockResolvedValue(undefined);
  mocks.catalog
    .mockReset()
    .mockResolvedValue({
      provider: 'provider',
      revision: 'catalog-1',
      types: [{ type: 'items', displayName: 'Items' }],
    });
  mocks.resolveTarget
    .mockReset()
    .mockResolvedValue({
      targetId: 'target',
      target,
      authority: { continuity: 'connectionLocal', limitations: [] },
      catalogRevision: 'catalog-1',
    });
});
afterEach(async () => {
  cleanup();
  resetConnectionReadinessForTests();
  // A released view lingers. Closing every one here keeps the next test from reusing it.
  await vi.advanceTimersByTimeAsync(VIEW_LINGER_MS + 1);
  client.clear();
  vi.useRealTimers();
});

describe('what a page shows of a server that does not answer', () => {
  it('keeps the rows through the loss of the connection, and tells the page since when they are old until the server answers', async () => {
    const said: number[] = [];
    const onOld = vi.fn((since: number) => {
      said.push(since);
      return () => {
        said.splice(said.indexOf(since), 1);
      };
    });
    const scoped = ({ children }: { children: React.ReactNode }) =>
      wrapper({
        children: React.createElement(LiveSignalsScope, { cadence: 'normal', onOld }, children),
      });
    const view = renderHook(() => useBinding(binding), { wrapper: scoped });
    await waitFor(() => {
      expect(mocks.sync).toHaveBeenCalledTimes(1);
    });
    await snapshot('one', [row('a')]);
    expect(said).toEqual([]);
    const published = view.result.current.publication;
    expect(published).toBeDefined();

    const unanswered: DataState = {
      ...live,
      phase: 'unavailable',
      freshness: 'stale',
      asOf: '2026-12-16T01:05:00Z',
      error: {
        code: 'UNAVAILABLE',
        class: 'offline',
        message: 'This data cannot be reached right now.',
      },
    };
    await tell({
      viewGeneration: 'one',
      sequence: '3',
      kind: 'status',
      status: following,
      state: unanswered,
    });
    await act(async () => {
      handlers.get('connection/status')?.({
        data: {
          pluginID: 'plugin',
          connectionID: 'c',
          status: 'FAILED',
          error: {
            type: 'omniview:resource/unavailable',
            code: 'UNAVAILABLE',
            title: 'Unavailable',
            status: 503,
            detail: 'The source is unavailable.',
          },
          since: '2026-12-16T01:05:15Z',
        },
      });
    });
    expect(view.result.current.data.map((record) => record.key)).toEqual(['a']);
    expect(view.result.current.state.phase).toBe('unavailable');
    expect(said).toEqual([Date.parse('2026-12-16T01:05:00Z')]);

    await act(async () => {
      handlers.get('connection/status')?.({
        data: { pluginID: 'plugin', connectionID: 'c', status: 'CONNECTED' },
      });
    });
    await tell({
      viewGeneration: 'one',
      sequence: '4',
      kind: 'status',
      status: following,
      state: live,
    });
    expect(view.result.current.data.map((record) => record.key)).toEqual(['a']);
    expect(view.result.current.state.phase).toBe('ready');
    expect(said).toEqual([]);
    expect(mocks.open).toHaveBeenCalledTimes(1);
    // The host vouches for the rows again, under a new name: a list that gave the old one up when nothing answered takes them as current.
    const renewed = view.result.current.publication;
    expect(renewed).toBeDefined();
    expect(renewed).not.toBe(published);
    await tell({
      viewGeneration: 'one',
      sequence: '5',
      kind: 'changes',
      upserts: [row('b')],
      state: live,
    });
    expect(view.result.current.publication).toBe(renewed);
  });
});

describe('a source that is opened again of a server that does not answer', () => {
  it('keeps what it held, as old, while the new view says nothing and when it says that it failed', async () => {
    const said: number[] = [];
    const onOld = (since: number) => {
      said.push(since);
      return () => {
        said.splice(said.indexOf(since), 1);
      };
    };
    const scoped = ({ children }: { children: React.ReactNode }) =>
      wrapper({
        children: React.createElement(LiveSignalsScope, { cadence: 'normal', onOld }, children),
      });
    const view = renderHook(() => useBinding(binding), { wrapper: scoped });
    await waitFor(() => {
      expect(mocks.sync).toHaveBeenCalledTimes(1);
    });
    await snapshot('one', [row('a')]);
    const unanswered: DataState = {
      ...live,
      phase: 'unavailable',
      freshness: 'stale',
      asOf: '2026-12-16T01:05:00Z',
      error: {
        code: 'UNAVAILABLE',
        class: 'offline',
        message: 'This data cannot be reached right now.',
      },
    };
    await tell({
      viewGeneration: 'one',
      sequence: '3',
      kind: 'status',
      status: following,
      state: unanswered,
    });
    const stands = () => {
      expect(view.result.current.state).toMatchObject({
        phase: 'unavailable',
        asOf: unanswered.asOf,
      });
      expect(view.result.current.data).toHaveLength(1);
      expect(said).toEqual([Date.parse(unanswered.asOf!)]);
    };
    stands();

    mocks.open.mockResolvedValue({
      viewId: 'again',
      mode: 'snapshotAndUpdates',
      pullCursor: 'cursor',
      target,
    });
    await tell({
      viewGeneration: 'one',
      sequence: '4',
      kind: 'reset',
      reset: { reason: 'reopen' },
    } as never);
    await waitFor(() => {
      expect(mocks.sync).toHaveBeenCalledTimes(2);
    });
    stands();

    const failed: DataState = {
      phase: 'failed',
      freshness: 'stale',
      coverage: 'unknown',
      source: live.source,
      error: { code: 'INTERNAL', class: 'internal', message: 'This data could not be read.' },
    };
    await tell({
      viewId: 'again',
      viewGeneration: 'two',
      sequence: '1',
      kind: 'snapshotEnd',
      status: { state: 'failed', mode: 'snapshotAndUpdates', count: { kind: 'exact', value: '0' } },
      state: failed,
    } as never);
    stands();
  });
});

describe('once a server that did not answer answers again', () => {
  const connection = async (data: Record<string, unknown>) => {
    await act(async () => {
      handlers.get('connection/status')?.({
        data: { pluginID: 'plugin', connectionID: 'c', ...data },
      });
    });
    await advance(20);
  };
  const silent = () =>
    connection({
      status: 'FAILED',
      error: {
        type: 'omniview:resource/unavailable',
        code: 'UNAVAILABLE',
        title: 'Unavailable',
        status: 503,
        detail: 'The source is unavailable.',
      },
      since: '2026-12-16T01:05:15Z',
    });
  const back = () => connection({ status: 'CONNECTED' });

  it('reads again what failed meanwhile, which asks only once', async () => {
    const view = renderHook(
      () => ({
        readiness: useConnectionReadiness({ pluginID: 'plugin', connectionID: 'c' }),
        target: useResolvedResourceTarget({ pluginID: 'plugin', route, type: 'items' }),
      }),
      { wrapper },
    );
    await waitFor(() => {
      expect(view.result.current.target.data).toBeDefined();
    });
    mocks.resolveTarget.mockRejectedValue(new Error('no answer'));
    await act(async () => {
      await view.result.current.target.refetch();
    });
    await silent();
    expect(view.result.current.target.isError).toBe(true);

    mocks.resolveTarget
      .mockReset()
      .mockResolvedValue({
        targetId: 'target',
        target,
        authority: { continuity: 'connectionLocal', limitations: [] },
        catalogRevision: 'catalog-1',
      });
    await back();
    await waitFor(() => {
      expect(view.result.current.target.data?.targetId).toBe('target');
    });
  });

  it('reads again what it read only once, and the facts of the connection, and nothing that the host keeps current', async () => {
    mocks.metadata
      .mockReset()
      .mockResolvedValue({ pluginID: 'plugin', connectionID: 'c', supported: true });
    mocks.refreshMetadata
      .mockReset()
      .mockResolvedValue({ pluginID: 'plugin', connectionID: 'c', supported: true });
    const once: ResourcesBinding = { ...binding, updates: 'none' };
    renderHook(
      () => ({
        kept: useBinding(binding),
        read: useBinding(once),
        facts: useConnectionMetadata('plugin', 'c'),
      }),
      { wrapper },
    );
    await advance(20);
    expect(mocks.open).toHaveBeenCalledTimes(2);
    await silent();
    expect(mocks.refresh).not.toHaveBeenCalled();

    await back();
    expect(mocks.refresh).toHaveBeenCalledTimes(1);
    expect(mocks.refreshMetadata).toHaveBeenCalledWith('plugin', 'c');
    expect(mocks.open).toHaveBeenCalledTimes(2);
  });
});

describe('what the host is told of the panel', () => {
  let panelShown = true;
  const withPanel = ({ children }: { children: React.ReactNode }) =>
    React.createElement(
      QueryClientProvider,
      { client },
      React.createElement(PanelVisibility, { visible: panelShown }, children),
    );
  beforeEach(() => {
    panelShown = true;
  });

  it('tells the host nothing for panels that are shown all along', async () => {
    const view = await ready(() => useBinding(binding));
    await advance(60_000);
    expect(mocks.visible).not.toHaveBeenCalled();
    view.unmount();
  });

  it('tells the host that a view that nobody holds is hidden, and shown when a reader returns to it', async () => {
    const view = await ready(() => useBinding(binding));
    view.unmount();
    await advance(0);
    expect(mocks.visible.mock.calls, 'a released view counts as hidden').toEqual([['view', false]]);

    const back = renderHook(() => useBinding(binding), { wrapper });
    await advance(0);
    expect(
      mocks.open,
      'the view that lingered is the one that is read again',
    ).toHaveBeenCalledTimes(1);
    expect(mocks.visible.mock.calls).toEqual([
      ['view', false],
      ['view', true],
    ]);
    expect(back.result.current.data).toHaveLength(1);
  });

  it('sends nothing for a release and acquisition in the same commit', async () => {
    const view = await ready(() => useBinding(binding));
    view.unmount();
    const back = renderHook(() => useBinding(binding), { wrapper });
    await advance(0);
    expect(back.result.current.data.map((record) => record.key)).toEqual(['a']);
    expect(mocks.open).toHaveBeenCalledTimes(1);
    expect(mocks.visible).not.toHaveBeenCalled();
  });

  it('never shows an already hidden view when another hidden reader joins, even after the pause', async () => {
    panelShown = false;
    const first = renderHook(() => useBinding(binding), { wrapper: withPanel });
    await advance(20);
    expect(mocks.visible.mock.calls).toEqual([['view', false]]);
    await advance(5_000);
    renderHook(() => useBinding(binding), { wrapper: withPanel });
    await advance(0);
    first.unmount();
    await advance(0);
    expect(mocks.visible.mock.calls).toEqual([['view', false]]);
    expect(mocks.open).toHaveBeenCalledTimes(1);
  });

  it('tells the host when the surface around the panel hides it and shows it again, once for each change', async () => {
    const view = await ready(() => useBinding(binding));
    expect(view.result.current.data).toHaveLength(1);
    view.unmount();
    await advance(0);
    mocks.visible.mockClear();

    const panel = renderHook(() => useBinding(binding), { wrapper: withPanel });
    await advance(0);
    expect(
      mocks.visible.mock.calls,
      'a reader that returns to a view that was released has shown it',
    ).toEqual([['view', true]]);
    panelShown = false;
    panel.rerender();
    panel.rerender();
    await advance(0);
    expect(mocks.visible.mock.calls.slice(1)).toEqual([['view', false]]);
    panelShown = true;
    panel.rerender();
    await advance(0);
    expect(mocks.visible.mock.calls.slice(1)).toEqual([
      ['view', false],
      ['view', true],
    ]);
    panel.unmount();
  });

  it('hides a view for the host only when every panel that reads it is hidden, and says nothing of a reader that leaves while its panel is hidden', async () => {
    const first = renderHook(() => useBinding(binding), { wrapper: withPanel });
    await waitFor(() => {
      expect(mocks.sync).toHaveBeenCalledTimes(1);
    });
    const second = renderHook(() => useBinding(binding), { wrapper });
    await advance(0);
    expect(mocks.open, 'two readers share one view').toHaveBeenCalledTimes(1);

    panelShown = false;
    first.rerender();
    await advance(0);
    expect(mocks.visible, 'the other panel is shown').not.toHaveBeenCalled();
    second.unmount();
    await advance(0);
    expect(
      mocks.visible.mock.calls,
      'the last reader that is shown leaves: nobody is shown',
    ).toEqual([['view', false]]);
    first.unmount();
    await advance(0);
    expect(
      mocks.visible.mock.calls,
      'and the reader that leaves with its panel hidden changes nothing',
    ).toEqual([['view', false]]);
  });

  it('is told that a view that opens after its panel was hidden is hidden, as the host opens every view shown', async () => {
    const open = Promise.withResolvers<{
      viewId: string;
      mode: string;
      pullCursor: string;
      target: typeof target;
    }>();
    mocks.open.mockReturnValueOnce(open.promise);
    let shown = true;
    const panel = ({ children }: { children: React.ReactNode }) => (
      <PanelVisibility visible={shown}>{wrapper({ children })}</PanelVisibility>
    );
    const view = renderHook(() => useBinding(binding), { wrapper: panel });
    await waitFor(() => {
      expect(mocks.open).toHaveBeenCalledTimes(1);
    });
    shown = false;
    view.rerender();
    expect(mocks.visible).not.toHaveBeenCalled();

    open.resolve({ viewId: 'view', mode: 'snapshotAndUpdates', pullCursor: 'cursor', target });
    await advance(0);
    expect(mocks.visible.mock.calls).toEqual([['view', false]]);
  });

  it('shows the retained rows as stale in the first commit after the pause without probing the old view', async () => {
    const view = await ready(() => useBinding(binding));
    view.unmount();
    await advance(0);
    await advance(5_000);
    const commits: DataState[] = [];
    const back = renderHook(
      () => {
        const value = useBinding(binding);
        React.useLayoutEffect(() => {
          commits.push(value.state);
        });
        return value;
      },
      { wrapper },
    );
    expect(commits[0]).toMatchObject({ phase: 'loading', freshness: 'stale', asOf: live.asOf });
    expect(back.result.current.data.map((record) => record.key)).toEqual(['a']);
    await advance(20);
    expect(mocks.visible.mock.calls).toEqual([['view', false]]);
    expect(mocks.open).toHaveBeenCalledTimes(2);
    expect(commits.every((state) => state.freshness === 'stale')).toBe(true);
    await snapshot('two', [row('b')]);
    expect(back.result.current.state).toEqual(live);
    expect(back.result.current.data.map((record) => record.key)).toEqual(['b']);
  });

  it('opens another view when the host closed the view of a panel that stayed hidden, and shows the rows it held, as stale, until the new snapshot', async () => {
    const view = await ready(() => useBinding(binding));
    view.unmount();
    await advance(0);
    mocks.open.mockResolvedValueOnce({
      viewId: 'view-2',
      mode: 'snapshotAndUpdates',
      pullCursor: 'cursor-2',
      target,
    });
    mocks.visible.mockClear();
    mocks.visible.mockRejectedValueOnce({
      code: 'NOT_FOUND',
      title: 'Not found',
      message: 'Source view not found.',
    });

    const back = renderHook(() => useBinding(binding), { wrapper });
    await waitFor(() => {
      expect(mocks.open).toHaveBeenCalledTimes(2);
    });
    expect(
      back.result.current.data.map((record) => record.key),
      'the rows that the page left are shown at once',
    ).toEqual(['a']);
    expect(back.result.current.state, "as stale, until the host's snapshot arrives").toMatchObject({
      phase: 'loading',
      freshness: 'stale',
    });

    await tell(
      {
        viewId: 'view-2',
        viewGeneration: 'two',
        sequence: '1',
        kind: 'snapshot',
        records: [row('b')],
      },
      {
        viewId: 'view-2',
        viewGeneration: 'two',
        sequence: '2',
        kind: 'snapshotEnd',
        status: following,
        state: live,
      },
    );
    expect(back.result.current.data.map((record) => record.key)).toEqual(['b']);
    expect(back.result.current.state.phase).toBe('ready');
  });
});

describe('what the host is asked', () => {
  it('opens the binding as a value, with the version of the format written by the runtime, and the projection as text', async () => {
    const projection = { fields: ['/metadata/name'], displayName: true };
    renderHook(() => useBinding(binding, projection), { wrapper });
    await waitFor(() => {
      expect(mocks.open).toHaveBeenCalledTimes(1);
    });
    const [asked] = mocks.open.mock.calls[0] as [
      { binding: string; projection: string } & Record<string, unknown>,
    ];
    expect(JSON.parse(asked.binding)).toEqual({ ...binding, binding: 'omniview.binding/v1' });
    expect(JSON.parse(asked.projection)).toEqual(projection);
    // A reader of a binding holds no resolved target: it gives no label for the records and no provider or authority to compare the host's resolution with.
    expect(Object.keys(asked).sort()).toEqual(['binding', 'projection']);
  });

  it('gives the rows of a list that was refused a part only to a page that says what is missing: any other is told that it was refused', async () => {
    const part: DataState = { ...live, coverage: 'partial' };
    const refused = { dimension: 'namespace', values: ['team-b'] };
    let told: string | undefined;
    const around = ({ children }: { children: React.ReactNode }) =>
      React.createElement(
        RefusedToldContext.Provider,
        { value: told },
        React.createElement(wrapper, null, children),
      );
    const view = renderHook(() => useBinding(binding), { wrapper: around });
    await waitFor(() => {
      expect(mocks.sync).toHaveBeenCalledTimes(1);
    });
    await tell(
      { viewGeneration: 'one', sequence: '1', kind: 'snapshot', records: [row('a')] },
      {
        viewGeneration: 'one',
        sequence: '2',
        kind: 'snapshotEnd',
        status: { ...following, refused },
        state: part,
      },
    );
    for (const type of [undefined, 'others']) {
      told = type;
      view.rerender();
      expect(view.result.current.data).toEqual([]);
      expect(view.result.current.state).toMatchObject({
        phase: 'denied',
        error: { code: 'FORBIDDEN' },
      });
    }

    const { state } = view.result.current;
    view.rerender();
    expect(view.result.current.state).toBe(state);
    told = 'items';
    view.rerender();
    expect(view.result.current.data.map((record) => record.key)).toEqual(['a']);
    expect(view.result.current.state).toEqual(part);

    // The right is back.
    told = undefined;
    view.rerender();
    await tell({
      viewGeneration: 'one',
      sequence: '3',
      kind: 'status',
      status: following,
      state: live,
    });
    expect(view.result.current.data.map((record) => record.key)).toEqual(['a']);
    expect(view.result.current.state).toEqual(live);
  });
  it('gives the rows of a source that is still read as some of the rows, and all of them when its snapshot ends', async () => {
    const some: DataState = {
      phase: 'loading',
      freshness: 'stale',
      coverage: 'partial',
      source: live.source,
    };
    const view = renderHook(() => useBinding(binding), { wrapper });
    await waitFor(() => {
      expect(mocks.sync).toHaveBeenCalledTimes(1);
    });
    await tell({
      viewGeneration: 'one',
      sequence: '1',
      kind: 'snapshot',
      records: [row('a'), row('b')],
      status: { state: 'snapshotting', mode: 'snapshotAndUpdates', count: { kind: 'unknown' } },
      state: some,
    });
    expect(view.result.current.data.map((record) => record.key)).toEqual(['a', 'b']);
    expect(view.result.current.state).toEqual(some);
    await tell({ viewGeneration: 'one', sequence: '2', kind: 'snapshot', records: [row('c')] });
    await tell({
      viewGeneration: 'one',
      sequence: '3',
      kind: 'snapshotEnd',
      status: {
        state: 'following',
        mode: 'snapshotAndUpdates',
        count: { kind: 'exact', value: '3' },
      },
      state: live,
    });
    expect(view.result.current.data.map((record) => record.key)).toEqual(['a', 'b', 'c']);
    expect(view.result.current.state).toEqual(live);
  });

  it('opens nothing for no binding, and says `idle`', async () => {
    const view = renderHook(() => useBinding(undefined), { wrapper });
    await advance(50);
    expect(mocks.open).not.toHaveBeenCalled();
    expect(view.result.current.state.phase).toBe('idle');
    expect(view.result.current.data).toBeUndefined();
    await expect(view.result.current.refresh()).resolves.toBeUndefined();
  });

  it('opens nothing while its connection is not connected, and says `idle`', async () => {
    mocks.check.mockResolvedValue({
      status: 'DISCONNECTED',
      connection: { id: 'c' },
      error: '',
      details: '',
    });
    const view = renderHook(() => useBinding(binding), { wrapper });
    await advance(50);
    expect(mocks.open).not.toHaveBeenCalled();
    expect(view.result.current.state.phase).toBe('idle');
    expect(view.result.current.data).toEqual([]);
  });

  it("gives the plugin of the page whose context it reads in, and the binding's own plugin outside any", async () => {
    owner = 'owner';
    renderHook(() => useBinding(binding), { wrapper });
    await waitFor(() => {
      expect(mocks.open).toHaveBeenCalledTimes(1);
    });
    expect(
      JSON.parse((mocks.open.mock.calls[0] as [{ binding: string }])[0].binding),
    ).toMatchObject({ plugin: 'owner', connection: 'c' });
  });
});

describe('a collection', () => {
  it('says `loading` with no rows until the snapshot ends, and then the rows and the state that the host told', async () => {
    const view = renderHook(() => useBinding(binding), { wrapper });
    await waitFor(() => {
      expect(mocks.sync).toHaveBeenCalledTimes(1);
    });
    expect(view.result.current.state.phase).toBe('loading');
    expect(view.result.current.data).toEqual([]);
    await tell({ viewGeneration: 'one', sequence: '1', kind: 'snapshot', records: [row('a')] });
    // The rows of a snapshot are staged: no reader sees a part of one.
    expect(view.result.current.data).toEqual([]);
    expect(view.result.current.state.phase).toBe('loading');
    await tell({
      viewGeneration: 'one',
      sequence: '2',
      kind: 'snapshotEnd',
      status: following,
      state: live,
    });
    expect(view.result.current.data.map((each) => each.key)).toEqual(['a']);
    expect(view.result.current.state).toEqual(live);
  });

  it('applies the changes that follow, and keeps the record that a change leaves alone as the same object', async () => {
    const view = await ready(() => useBinding(binding), [row('a'), row('b'), row('c')]);
    const [a, b, c] = view.result.current.data;
    await tell({
      viewGeneration: 'one',
      sequence: '3',
      kind: 'changes',
      upserts: [row('b', 'renamed'), row('d')],
      removes: [{ key: 'a', addressKey: 'a' }],
    });
    expect(view.result.current.data.map((each) => each.key).sort()).toEqual(['b', 'c', 'd']);
    expect(view.result.current.data.find((each) => each.key === 'b')).not.toBe(b);
    expect(view.result.current.data.find((each) => each.key === 'c')).toBe(c);
    expect(view.result.current.data).not.toContain(a);
    expect(view.result.current.state).toEqual(live);
  });

  it('renders nothing for a delivery that changes nothing: the same record again, the same status again', async () => {
    let renders = 0;
    const view = await ready(() => {
      renders++;
      return useBinding(binding);
    });
    const held = view.result.current;
    const before = renders;
    await tell({ viewGeneration: 'one', sequence: '3', kind: 'changes', upserts: [row('a')] });
    await tell({
      viewGeneration: 'one',
      sequence: '4',
      kind: 'status',
      status: { ...following },
      state: { ...live, source: { ...live.source } },
    });
    await tell({ viewGeneration: 'one', sequence: '5', kind: 'changes' });
    expect(renders).toBe(before);
    expect(view.result.current).toBe(held);
    expect(
      view.result.current.generation,
      'an equal answer while steadily ready is no new delivery',
    ).toBe(held.generation);
  });

  it('renders when only the state changes, with the rows the same objects', async () => {
    const view = await ready(() => useBinding(binding));
    const rows = view.result.current.data;
    await tell({
      viewGeneration: 'one',
      sequence: '3',
      kind: 'status',
      status: { ...following, degraded: true },
      state: { ...live, freshness: 'stale' },
    });
    expect(view.result.current.state.freshness).toBe('stale');
    expect(view.result.current.data).toBe(rows);
  });

  it('asks the host for a snapshot again when an event is missing, and says `loading` over the rows it holds until the next snapshot ends', async () => {
    const view = await ready(() => useBinding(binding));
    await tell({ viewGeneration: 'one', sequence: '9', kind: 'changes', upserts: [row('lost')] });
    expect(mocks.sync).toHaveBeenCalledTimes(2);
    expect(view.result.current.state).toMatchObject({
      phase: 'loading',
      freshness: 'stale',
      coverage: 'unknown',
      asOf: live.asOf,
    });
    expect(view.result.current.data.map((each) => each.key)).toEqual(['a']);
    await snapshot('two', [row('b')]);
    expect(view.result.current.data.map((each) => each.key)).toEqual(['b']);
    expect(view.result.current.state).toEqual(live);
  });

  it("gives a gap at most three resyncs in ten seconds, and then fails in the host's words", async () => {
    const view = await ready(() => useBinding(binding));
    for (const generation of ['one', 'two', 'three']) {
      await tell({ viewGeneration: generation, sequence: '9', kind: 'changes' });
      await tell({
        viewGeneration: generation === 'one' ? 'two' : generation === 'two' ? 'three' : 'four',
        sequence: '1',
        kind: 'snapshot',
        records: [],
      });
    }
    expect(mocks.sync).toHaveBeenCalledTimes(4);
    await tell({ viewGeneration: 'four', sequence: '9', kind: 'changes' });
    expect(mocks.sync).toHaveBeenCalledTimes(4);
    expect(view.result.current.state).toMatchObject({
      phase: 'failed',
      error: { code: 'sourceViewSyncFailed', message: 'This data could not be read.' },
    });
  });

  it('publishes the terminal trace on a rejected initial Sync', async () => {
    const traceId = '1'.repeat(32);
    const spans: Parameters<FrontendSpanRecorder>[] = [];
    const record: FrontendSpanRecorder = (...args) => spans.push(args);
    record.beginSourceView = () => ({ traceId, call: (_, invoke) => invoke(), finish: record });
    setFrontendSpanRecorder(record);
    try {
      mocks.sync.mockRejectedValueOnce({ code: 'TIMEOUT', title: 'Timeout', message: 'private' });
      const view = renderHook(() => useBinding(binding), { wrapper });
      await waitFor(() => {
        expect(view.result.current.state.error?.traceId).toBe(traceId);
      });
      const terminal = spans.filter(([name]) => name === 'frontend.source_view.sync');
      expect(terminal).toHaveLength(1);
      expect(terminal[0][1]).toMatchObject({
        'omniview.op.name': 'sync',
        'omniview.error.code': 'TIMEOUT',
      });
    } finally {
      setFrontendSpanRecorder(null);
    }
  });

  it('waits for a host that is busy, and tells the reader once it has been busy for too long', async () => {
    // No random part, so that each wait ends when its number says.
    vi.spyOn(Math, 'random').mockReturnValue(0);
    const busy = {
      code: 'RESOURCE_LIMIT',
      class: 'busy',
      title: 'Limit',
      message: 'Too many source views are open.',
    };
    mocks.open.mockRejectedValueOnce(busy);
    const shown = renderHook(() => useBinding(binding), { wrapper });
    await waitFor(() => {
      expect(mocks.open).toHaveBeenCalledTimes(2);
    });
    expect(shown.result.current.state).toMatchObject({ phase: 'loading' });
    shown.unmount();

    mocks.open.mockClear().mockRejectedValue(busy);
    const waiting = renderHook(() => useBinding({ ...binding, type: 'other' }), { wrapper });
    await vi.advanceTimersByTimeAsync(10_000);
    expect(waiting.result.current.state.phase).toBe('loading');
    await vi.advanceTimersByTimeAsync(10_000);
    await waitFor(() => {
      expect(waiting.result.current.state).toMatchObject({
        phase: 'failed',
        error: { code: 'RESOURCE_LIMIT', class: 'busy' },
      });
    });
    expect(mocks.open).toHaveBeenCalledTimes(9);
    waiting.unmount();
  });

  it('says what the host answers when it refuses the binding, naming the field, and never the text that a plugin wrote', async () => {
    mocks.open.mockRejectedValue({
      code: 'INVALID_REQUEST',
      title: 'Invalid request',
      message: 'Binding field "scope" is not defined for source "object".',
    });
    const refused = renderHook(() => useBinding(binding), { wrapper });
    await waitFor(() => {
      expect(refused.result.current.state.phase).toBe('failed');
    });
    expect(refused.result.current.state.error).toEqual({
      code: 'INVALID_REQUEST',
      class: 'invalid',
      message: 'Binding field "scope" is not defined for source "object".',
    });
    expect(refused.result.current.data).toEqual([]);
    refused.unmount();

    mocks.open.mockRejectedValue({
      code: 'UNAVAILABLE',
      title: 'Unavailable',
      message: 'token=abc123 for the cluster',
    });
    const unreachable = renderHook(() => useBinding({ ...binding, type: 'other' }), { wrapper });
    await waitFor(() => {
      expect(unreachable.result.current.state.phase).toBe('unavailable');
    });
    expect(JSON.stringify(unreachable.result.current.state)).not.toContain('abc123');
    unreachable.unmount();

    mocks.open.mockRejectedValue({
      code: 'FORBIDDEN',
      title: 'Forbidden',
      message: 'private text',
    });
    const denied = renderHook(() => useBinding({ ...binding, type: 'third' }), { wrapper });
    await waitFor(() => {
      expect(denied.result.current.state.phase).toBe('denied');
    });
    expect(denied.result.current.state.error).toEqual({
      code: 'FORBIDDEN',
      class: 'denied',
      message: 'Access to this data was refused.',
    });
  });

  it('retires the rows and says `denied` when the host tells that access lapsed', async () => {
    const view = await ready(() => useBinding(binding));
    await tell({
      viewGeneration: 'one',
      sequence: '3',
      kind: 'status',
      status: {
        state: 'failed',
        mode: 'snapshotAndUpdates',
        count: { kind: 'unknown' },
        error: { code: 'FORBIDDEN', title: 'Forbidden', message: 'private text' },
      },
      state: {
        ...live,
        phase: 'denied',
        freshness: 'stale',
        coverage: 'unknown',
        error: { code: 'FORBIDDEN', class: 'denied', message: 'Access to this data was refused.' },
      },
    });
    expect(view.result.current.state.phase).toBe('denied');
  });
});

describe('the publication of the rows', () => {
  it('is one name for a snapshot and the changes that follow it, the same for every reader, and another for the next snapshot, also one that repeats the rows', async () => {
    const view = await ready(() => [useBinding(binding), useBinding(binding)] as const);
    const [{ publication }] = view.result.current;
    expect(publication).toEqual(expect.any(String));
    expect(view.result.current[1].publication).toBe(publication);
    await tell({ viewGeneration: 'one', sequence: '3', kind: 'changes', upserts: [row('b')] });
    expect(view.result.current[0].data).toHaveLength(2);
    expect(view.result.current[0].publication).toBe(publication);
    await tell({ viewGeneration: 'one', sequence: '9', kind: 'changes' });
    await snapshot('two', [row('a'), row('b')]);
    expect(view.result.current[0].publication).toEqual(expect.any(String));
    expect(view.result.current[0].publication).not.toBe(publication);
  });

  it('is absent before a snapshot, for rows of one that is still read, while a snapshot is awaited again, and once access lapsed', async () => {
    const view = renderHook(() => useBinding(binding), { wrapper });
    expect(view.result.current.publication).toBeUndefined();
    await waitFor(() => {
      expect(mocks.sync).toHaveBeenCalledTimes(1);
    });
    await tell({
      viewGeneration: 'zero',
      sequence: '1',
      kind: 'snapshot',
      records: [row('a')],
      status: { state: 'snapshotting', mode: 'snapshotAndUpdates', count: { kind: 'unknown' } },
      state: { phase: 'loading', freshness: 'stale', coverage: 'partial', source: live.source },
    });
    expect(view.result.current.data).toHaveLength(1);
    expect(view.result.current.publication).toBeUndefined();
    await tell({
      viewGeneration: 'zero',
      sequence: '2',
      kind: 'reset',
      reset: { reason: 'sourceReset', message: '' },
    });
    await snapshot('one', [row('a')]);
    expect(view.result.current.publication).toEqual(expect.any(String));
    await tell({ viewGeneration: 'one', sequence: '9', kind: 'changes' });
    expect(view.result.current.publication).toBeUndefined();
    await snapshot('two', [row('a')]);
    expect(view.result.current.publication).toEqual(expect.any(String));
    await tell({
      viewGeneration: 'two',
      sequence: '3',
      kind: 'status',
      status: {
        state: 'failed',
        mode: 'snapshotAndUpdates',
        count: { kind: 'unknown' },
        error: { code: 'FORBIDDEN', title: 'Forbidden', message: 'private text' },
      },
      state: {
        ...live,
        phase: 'denied',
        freshness: 'stale',
        coverage: 'unknown',
        error: { code: 'FORBIDDEN', class: 'denied', message: 'Access to this data was refused.' },
      },
    });
    expect(view.result.current.publication).toBeUndefined();
  });
});

describe('an object', () => {
  it('is the one record, or none', async () => {
    const view = await ready(() => useBinding(object), [row('x')]);
    expect(view.result.current.data?.key).toBe('x');
    expect(view.result.current.state).toEqual(live);
    await tell({
      viewGeneration: 'one',
      sequence: '3',
      kind: 'changes',
      removes: [{ key: 'x', addressKey: 'x' }],
    });
    expect(view.result.current.data).toBeUndefined();
  });

  it('says `not-found` with no record when the host says that nothing is at the address, and `replaced` when another object is', async () => {
    const view = await ready(() => useBinding(object), []);
    expect(view.result.current.data).toBeUndefined();
    await tell({
      viewGeneration: 'one',
      sequence: '3',
      kind: 'status',
      status: { ...following, mode: 'snapshot' },
      state: { ...live, phase: 'not-found' },
    });
    expect(view.result.current.state.phase).toBe('not-found');
    await tell({
      viewGeneration: 'one',
      sequence: '4',
      kind: 'status',
      status: following,
      state: { ...live, phase: 'replaced' },
    });
    expect(view.result.current.state.phase).toBe('replaced');
    expect(view.result.current.data).toBeUndefined();
  });

  it('is typed by its source: records for a collection, one record or none for an object, nothing for no binding, and no field that its source does not define', () => {
    expectTypeOf(useBinding<ResourcesBinding>).returns.toEqualTypeOf<
      BindingResult<readonly HostRecord[]>
    >();
    expectTypeOf(useBinding<ObjectBinding>).returns.toEqualTypeOf<
      BindingResult<HostRecord | undefined>
    >();
    expectTypeOf(useBinding<HandleBinding>).returns.toEqualTypeOf<
      BindingResult<HostRecord | undefined>
    >();
    expectTypeOf(useBinding<undefined>).returns.toEqualTypeOf<BindingResult<undefined>>();
    expectTypeOf(useBinding<ResourcesBinding | undefined>).returns.toEqualTypeOf<
      BindingResult<readonly HostRecord[] | undefined>
    >();
    // @ts-expect-error a collection has no subject: that is a field of an object
    expectTypeOf<ResourcesBinding>().toMatchTypeOf<{ subject: unknown }>();
    // @ts-expect-error an object has no type to name: its reference names it
    expectTypeOf<ObjectBinding>().toMatchTypeOf<{ type: string }>();
  });
});

describe('the generation of a binding', () => {
  const quiet = { ...following };
  const status = (sequence: number, state: Partial<DataState>, generation = 'one') =>
    tell({
      viewGeneration: generation,
      sequence: String(sequence),
      kind: 'status',
      status: quiet,
      state: { ...live, ...state },
    });

  it('is 0 before an answer and 1 after the first, and a status alone, even one that returns to ready, leaves it, and the data it came with, as they are', async () => {
    const view = renderHook(() => useBinding(binding), { wrapper });
    await waitFor(() => {
      expect(mocks.sync).toHaveBeenCalledTimes(1);
    });
    expect(view.result.current.generation).toBe(0);
    await snapshot('one', [row('a')]);
    expect(view.result.current.generation).toBe(1);
    const rows = view.result.current.data;

    await status(3, { phase: 'replaced' });
    await status(4, { phase: 'loading' });
    await status(5, { phase: 'failed', freshness: 'stale', coverage: 'unknown' });
    await status(6, { freshness: 'stale' });
    await status(7, { phase: 'ready' });
    expect(view.result.current.state.phase).toBe('ready');
    expect(view.result.current.data, 'the data is retained through the withdrawal').toBe(rows);
    expect(view.result.current.generation, 'and no status is an answer').toBe(1);
  });

  it('is unchanged, and renders nothing, for an equal answer while the binding is steadily ready on that data', async () => {
    let renders = 0;
    const view = await ready(() => {
      renders++;
      return useBinding(binding);
    });
    const before = renders;
    await tell({ viewGeneration: 'one', sequence: '3', kind: 'changes', upserts: [row('a')] });
    expect(renders).toBe(before);
    expect(view.result.current.generation).toBe(1);
  });

  it('goes up by one, with one render, for an equal answer told after a status that was not ready, and for a different answer', async () => {
    let renders = 0;
    const view = await ready(() => {
      renders++;
      return useBinding(object);
    }, [row('x')]);
    await status(3, { phase: 'replaced' });
    await status(4, { phase: 'ready' });
    expect(view.result.current.generation).toBe(1);
    const before = renders;
    await tell({ viewGeneration: 'one', sequence: '5', kind: 'changes', upserts: [row('x')] });
    expect(view.result.current.generation, 'ready -> replaced -> ready -> an equal answer').toBe(2);
    expect(renders).toBe(before + 1);
    await tell({
      viewGeneration: 'one',
      sequence: '6',
      kind: 'changes',
      upserts: [row('x', 'renamed')],
    });
    expect(view.result.current.generation, 'a different answer').toBe(3);

    await status(7, { phase: 'failed', freshness: 'stale', coverage: 'unknown' });
    await status(8, { phase: 'ready' });
    await tell({
      viewGeneration: 'one',
      sequence: '9',
      kind: 'changes',
      upserts: [row('x', 'renamed')],
    });
    expect(view.result.current.generation, 'failed -> an equal answer').toBe(4);
  });

  it('goes up by one for a read again whose answer equals the one before, and for a change that the view follows', async () => {
    const view = await ready(() => useBinding(binding));
    expect(view.result.current.generation).toBe(1);
    await tell({
      viewGeneration: 'one',
      sequence: '3',
      kind: 'reset',
      reset: { reason: 'sourceReset', message: '' },
    });
    expect(view.result.current.state.phase).toBe('loading');
    expect(view.result.current.generation, 'a reset waits for an answer').toBe(1);
    await snapshot('two', [row('a')]);
    expect(view.result.current.data.map((each) => each.key)).toEqual(['a']);
    expect(view.result.current.generation).toBe(2);
    await tell({ viewGeneration: 'two', sequence: '3', kind: 'changes', upserts: [row('b')] });
    expect(view.result.current.generation).toBe(3);
  });

  it('does not move for an answer that the host withholds: access that lapsed, or an object that is not found or replaced', async () => {
    const view = await ready(() => useBinding(object), [row('x')]);
    expect(view.result.current.generation).toBe(1);
    await status(3, { phase: 'not-found' });
    await status(4, { phase: 'replaced' });
    await tell({
      viewGeneration: 'one',
      sequence: '5',
      kind: 'status',
      status: {
        state: 'failed',
        mode: 'snapshotAndUpdates',
        count: { kind: 'unknown' },
        error: { code: 'FORBIDDEN', title: 'Forbidden', message: 'private text' },
      },
      state: {
        ...live,
        phase: 'denied',
        freshness: 'stale',
        coverage: 'unknown',
        error: { code: 'FORBIDDEN', class: 'denied', message: 'Access to this data was refused.' },
      },
    });
    expect(view.result.current.state.phase).toBe('denied');
    expect(view.result.current.generation).toBe(1);
    await tell({
      viewGeneration: 'one',
      sequence: '6',
      kind: 'changes',
      upserts: [row('x', 'other')],
    });
    expect(
      view.result.current.generation,
      'a change that arrives while access is lost is no answer',
    ).toBe(1);
  });

  it('counts the answer of an object, an empty one too, and the one of a read when it differs', async () => {
    const empty = await ready(() => useBinding(object), []);
    expect(empty.result.current.data).toBeUndefined();
    expect(empty.result.current.generation).toBe(1);
    empty.unmount();

    const read = {
      source: 'read',
      plugin: 'plugin',
      action: 'inspect',
      target: { route },
    } as const;
    const view = renderHook(() => useBinding(read), { wrapper });
    await waitFor(() => {
      expect(mocks.sync).toHaveBeenCalledTimes(2);
    });
    expect(view.result.current.generation).toBe(0);
    const value = { kind: 'string', string: 'first' } as never;
    await tell(
      { viewGeneration: 'r1', sequence: '1', kind: 'snapshot', read: { value } },
      { viewGeneration: 'r1', sequence: '2', kind: 'snapshotEnd', status: following, state: live },
    );
    expect(view.result.current.generation).toBe(1);
    await tell({
      viewGeneration: 'r1',
      sequence: '3',
      kind: 'changes',
      read: { value: { kind: 'string', string: 'first' } as never },
    });
    expect(view.result.current.generation, 'an equal answer while steadily ready').toBe(1);
    await tell({
      viewGeneration: 'r1',
      sequence: '4',
      kind: 'changes',
      read: { value: { kind: 'string', string: 'second' } as never },
    });
    expect(view.result.current.generation).toBe(2);
    await status(5, { phase: 'unavailable', freshness: 'stale' }, 'r1');
    expect(view.result.current.generation).toBe(2);
    await status(6, { phase: 'ready' }, 'r1');
    await tell({
      viewGeneration: 'r1',
      sequence: '7',
      kind: 'changes',
      read: { value: { kind: 'string', string: 'second' } as never },
    });
    expect(view.result.current.generation, 'an equal answer after a state that was not ready').toBe(
      3,
    );
  });

  it('decides from the event itself: a recovery payload told before `ready` is fresh, and a change that carries its own `not-found` is not', async () => {
    const read = {
      source: 'read',
      plugin: 'plugin',
      action: 'inspect',
      target: { route },
    } as const;
    const value = (text: string) => ({ kind: 'string', string: text }) as never;
    const view = renderHook(() => useBinding(read), { wrapper });
    await waitFor(() => {
      expect(mocks.sync).toHaveBeenCalledTimes(1);
    });
    await tell(
      { viewGeneration: 'r1', sequence: '1', kind: 'snapshot', read: { value: value('first') } },
      { viewGeneration: 'r1', sequence: '2', kind: 'snapshotEnd', status: following, state: live },
    );
    expect(view.result.current.generation).toBe(1);
    await status(3, { phase: 'unavailable', freshness: 'stale', coverage: 'unknown' }, 'r1');
    expect(view.result.current.state.phase).toBe('unavailable');
    await tell({
      viewGeneration: 'r1',
      sequence: '4',
      kind: 'changes',
      read: { value: value('first') },
    });
    expect(
      view.result.current.generation,
      'the recovery payload comes before the `ready` that follows it, equal as it is',
    ).toBe(2);
    await status(5, { phase: 'ready' }, 'r1');
    expect(view.result.current.generation).toBe(2);
    view.unmount();

    const one = await ready(() => useBinding(object), [row('x')]);
    const before = one.result.current.generation;
    await tell({
      viewGeneration: 'one',
      sequence: '3',
      kind: 'changes',
      removes: [{ key: 'x', addressKey: 'x' }],
      state: { ...live, phase: 'not-found' },
    });
    expect(one.result.current.state.phase).toBe('not-found');
    expect(one.result.current.generation, 'a change that carries `not-found` is no answer').toBe(
      before,
    );
  });

  it('counts each answer that changes the data, also when several are told before the readers are', async () => {
    const view = await ready(() => useBinding(object), [row('x', 'one')]);
    expect(view.result.current.generation).toBe(1);
    await tell(
      { viewGeneration: 'one', sequence: '3', kind: 'changes', upserts: [row('x', 'two')] },
      { viewGeneration: 'one', sequence: '4', kind: 'changes', upserts: [row('x', 'three')] },
    );
    expect(view.result.current.data?.record).toEqual({ name: 'three' });
    expect(view.result.current.generation).toBe(3);
  });

  it('never reports less to any of many readers that stay through a replacement of the connection, however many bindings are replaced', async () => {
    const types = Array.from({ length: 65 }, (_, index) => `t${index}`);
    mocks.open.mockImplementation(async ({ binding: text }: { binding: string }) => ({
      viewId: `v-${(JSON.parse(text) as { type: string }).type}`,
      mode: 'snapshotAndUpdates',
      pullCursor: 'cursor',
      target,
    }));
    const views = types.map((type) =>
      renderHook(() => useBinding({ ...binding, type }), { wrapper }),
    );
    await waitFor(() => {
      expect(mocks.sync).toHaveBeenCalledTimes(65);
    });
    const answer = (generation: string) =>
      tell(
        ...types.flatMap((type) => [
          {
            viewId: `v-${type}`,
            viewGeneration: generation,
            sequence: '1',
            kind: 'snapshot' as const,
            records: [row(type)],
          },
          {
            viewId: `v-${type}`,
            viewGeneration: generation,
            sequence: '2',
            kind: 'snapshotEnd' as const,
            status: following,
            state: live,
          },
        ]),
      );
    const generations = () => views.map((view) => view.result.current.generation);
    await answer('one');
    expect(generations()).toEqual(types.map(() => 1));

    await replaceConnection();
    await waitFor(() => {
      expect(mocks.open).toHaveBeenCalledTimes(130);
    });
    expect(generations(), 'the new views have answered nothing yet').toEqual(types.map(() => 1));
    await answer('two');
    expect(generations()).toEqual(types.map(() => 2));
  });

  it('is the same number for a reader that stayed through a replacement of the connection and one that came after it', async () => {
    const stayed = await ready(() => useBinding(binding));
    await tell({
      viewGeneration: 'one',
      sequence: '3',
      kind: 'changes',
      upserts: [row('a', 'renamed')],
    });
    expect(stayed.result.current.generation).toBe(2);
    await replaceConnection();
    await waitFor(() => {
      expect(mocks.open).toHaveBeenCalledTimes(2);
    });
    const came = renderHook(() => useBinding(binding), { wrapper });
    await advance(0);
    expect(stayed.result.current.generation).toBe(2);
    expect(
      came.result.current.generation,
      'the view is the one that the reader that stayed holds',
    ).toBe(2);
    await snapshot('again', [row('a')]);
    expect(stayed.result.current.generation).toBe(3);
    expect(came.result.current.generation).toBe(3);
  });

  it('is the same number for the readers of one binding, whenever they came', async () => {
    const first = await ready(() => useBinding(binding));
    const second = renderHook(() => useBinding(binding), { wrapper });
    await advance(0);
    expect(second.result.current.generation).toBe(1);
    await tell({ viewGeneration: 'one', sequence: '3', kind: 'changes', upserts: [row('a')] });
    expect(first.result.current.generation).toBe(1);
    await tell({
      viewGeneration: 'one',
      sequence: '4',
      kind: 'changes',
      upserts: [row('a', 'renamed')],
    });
    expect(first.result.current.generation).toBe(2);
    expect(second.result.current.generation).toBe(2);
  });

  it('carries on when the connection is replaced, and never goes down for a reader that stays', async () => {
    const view = await ready(() => useBinding(binding));
    await tell({
      viewGeneration: 'one',
      sequence: '3',
      kind: 'changes',
      upserts: [row('a', 'renamed')],
    });
    expect(view.result.current.generation).toBe(2);
    await replaceConnection();
    await waitFor(() => {
      expect(mocks.open).toHaveBeenCalledTimes(2);
    });
    expect(view.result.current.generation, 'the new view has answered nothing yet').toBe(2);
    await snapshot('again', [row('a')]);
    expect(view.result.current.generation).toBe(3);
  });
});

describe('the views it holds', () => {
  it('opens one view for the readers of one binding, whichever order they write its members in, and keeps it for the linger once the last has left', async () => {
    const reordered: ResourcesBinding = {
      updates: undefined,
      scope: binding.scope,
      type: 'items',
      connection: 'c',
      plugin: 'plugin',
      source: 'resources',
    };
    const first = renderHook(() => useBinding(binding), { wrapper });
    const second = renderHook(() => useBinding(reordered), { wrapper });
    await waitFor(() => {
      expect(mocks.sync).toHaveBeenCalledTimes(1);
    });
    expect(mocks.open).toHaveBeenCalledTimes(1);
    await snapshot('one', [row('a')]);
    first.unmount();
    second.unmount();
    await advance(VIEW_LINGER_MS / 2);
    expect(mocks.close).not.toHaveBeenCalled();
    // A return in that time finds the rows that the view holds, in its first commit.
    const returned = renderHook(() => useBinding(binding), { wrapper });
    expect(returned.result.current.data.map((each) => each.key)).toEqual(['a']);
    expect(mocks.open).toHaveBeenCalledTimes(1);
    returned.unmount();
    await advance(VIEW_LINGER_MS + 1);
    expect(mocks.close).toHaveBeenCalledTimes(1);
    expect(mocks.close).toHaveBeenCalledWith('view');
  });

  it('closes a read immediately when its last reader leaves and opens afresh on return', async () => {
    const read = {
      source: 'read',
      plugin: 'plugin',
      action: 'inspect',
      target: { route },
    } as const;
    const first = renderHook(() => useBinding(read), { wrapper });
    const second = renderHook(() => useBinding(read), { wrapper });
    await waitFor(() => {
      expect(mocks.sync).toHaveBeenCalledOnce();
    });
    first.unmount();
    await advance(0);
    expect(mocks.close).not.toHaveBeenCalled();
    second.unmount();
    await advance(0);
    expect(mocks.close).toHaveBeenCalledWith('view');
    expect(registryFor(client).lingering.size).toBe(0);
    renderHook(() => useBinding(read), { wrapper });
    await waitFor(() => {
      expect(mocks.open).toHaveBeenCalledTimes(2);
    });
  });

  it('leaves one view open and no open pending after ten moves in a second, and tells no page of an open that was cancelled', async () => {
    /** The opens that the host has neither answered nor been told to give up. */
    let pending = 0;
    const open = new Set<string>();
    mocks.open.mockImplementation(
      ({ binding: asked }: { binding: string }, signal: AbortSignal) =>
        new Promise((resolve, reject) => {
          const viewId = (JSON.parse(asked) as { type: string }).type;
          pending++;
          const answered = setTimeout(() => {
            pending--;
            open.add(viewId);
            resolve({ viewId, mode: 'snapshotAndUpdates', pullCursor: 'cursor', target });
          }, 250);
          signal.addEventListener(
            'abort',
            () => {
              clearTimeout(answered);
              pending--;
              reject(Object.assign(new Error('cancelled'), { name: 'CancelError' }));
            },
            { once: true },
          );
        }),
    );
    mocks.close.mockImplementation(async (viewId: string) => {
      open.delete(viewId);
    });
    const phases = new Set<string>();
    const page = renderHook(
      ({ type }) => {
        const read = useBinding({ ...binding, type });
        phases.add(read.state.phase);
        return read;
      },
      { wrapper, initialProps: { type: 'page-0' } },
    );
    for (let move = 1; move <= 10; move++) {
      await advance(100);
      page.rerender({ type: `page-${move}` });
    }
    await advance(0);
    expect(mocks.open).toHaveBeenCalledTimes(11);
    expect(pending, 'only the page on screen still waits for its open').toBe(1);
    await advance(300);
    expect([...open]).toEqual(['page-10']);
    expect(pending).toBe(0);
    expect(registryFor(client).views.size).toBe(1);
    expect([...phases], 'a page waits, and is told of no failure').toEqual(['idle', 'loading']);
  });

  it('keeps an open that a reader takes up in the commit that the last one leaves it in', async () => {
    const pending = Promise.withResolvers<{
      viewId: string;
      mode: string;
      pullCursor: string;
      target: typeof target;
    }>();
    mocks.open.mockReturnValueOnce(pending.promise);
    const Reader = () => {
      useBinding(binding);
      return null;
    };
    const view = render(<Reader key="prefetch" />, { wrapper });
    await waitFor(() => {
      expect(mocks.open).toHaveBeenCalledOnce();
    });
    view.rerender(<Reader key="page" />);
    await advance(0);
    expect((mocks.open.mock.calls[0] as [unknown, AbortSignal])[1].aborted).toBe(false);
    pending.resolve({ viewId: 'view', mode: 'snapshotAndUpdates', pullCursor: 'cursor', target });
    await advance(0);
    expect(mocks.open).toHaveBeenCalledOnce();
    expect(mocks.close).not.toHaveBeenCalled();
  });

  it('closes a read released before its open resolves without waiting for a linger timer', async () => {
    const pending = Promise.withResolvers<{
      viewId: string;
      mode: string;
      pullCursor: string;
      target: typeof target;
    }>();
    mocks.open.mockReturnValueOnce(pending.promise);
    const page = renderHook(
      () => useBinding({ source: 'read', plugin: 'plugin', action: 'inspect', target: { route } }),
      { wrapper },
    );
    await waitFor(() => {
      expect(mocks.open).toHaveBeenCalledOnce();
    });
    page.unmount();
    expect(registryFor(client).views.size).toBe(0);
    pending.resolve({ viewId: 'late', mode: 'snapshot', pullCursor: 'cursor', target });
    await advance(0);
    expect(mocks.close).toHaveBeenCalledExactlyOnceWith('late');
  });

  it('keeps no second view for what only the projection changes of one reader: each reader of the host asks for its own', async () => {
    renderHook(() => useBinding(binding, { fields: ['/a'] }), { wrapper });
    renderHook(() => useBinding(binding, { fields: ['/b'] }), { wrapper });
    await waitFor(() => {
      expect(mocks.open).toHaveBeenCalledTimes(2);
    });
  });

  it('is held in one registry with every other binding of the window, so the linger and its bounds are one', async () => {
    mocks.open.mockResolvedValueOnce({
      viewId: 'other',
      mode: 'snapshotAndUpdates',
      pullCursor: 'cursor',
      target,
    });
    const page = renderHook(
      () => ({ bound: useBinding(binding), other: useBinding({ ...binding, type: 'others' }) }),
      { wrapper },
    );
    await waitFor(() => {
      expect(mocks.sync).toHaveBeenCalledTimes(2);
    });
    for (const viewId of ['view', 'other'])
      await tell({
        viewId,
        viewGeneration: 'one',
        sequence: '1',
        kind: 'snapshotEnd',
        status: following,
        state: live,
      });
    expect(registryFor(client).views.size).toBe(2);
    page.unmount();
    expect(registryFor(client).lingering.size).toBe(2);
    await advance(VIEW_LINGER_MS + 1);
    expect(registryFor(client).views.size).toBe(0);
  });

  it('reads the upstream again when asked, and does not fail for a view that went away meanwhile', async () => {
    const view = await ready(() => useBinding(binding));
    await act(async () => {
      await view.result.current.refresh();
    });
    expect(mocks.refresh).toHaveBeenCalledWith('view');
    mocks.refresh.mockRejectedValue(new Error('offline'));
    await expect(
      act(async () => {
        await view.result.current.refresh();
      }),
    ).rejects.toThrow('offline');
  });
});

describe('a graph binding', () => {
  const pageBinding: PluginGraphBinding = {
    source: 'graph',
    read: 'find',
    request: { target: { pluginID: 'owner', route }, type: 'items' } as never,
  };
  const answer = { matches: [] };

  beforeEach(() => {
    graphView.open
      .mockReset()
      .mockResolvedValue({
        subscribe: () => () => {},
        getSnapshot: () => ({ data: answer, state: live, answers: 1 }),
        visible: vi.fn().mockResolvedValue(undefined),
        refresh: async () => undefined,
        close: async () => undefined,
      });
  });

  it("is served under a plugin's page, with the plugin of the page written into the binding whatever the page says", async () => {
    owner = 'owner';
    const forged = { ...pageBinding, plugin: 'other' } as unknown as PluginGraphBinding;
    const view = renderHook(() => useBinding(forged), { wrapper });
    await waitFor(() => {
      expect(view.result.current.data).toBe(answer);
    });

    expect(view.result.current.state).toBe(live);
    expect(JSON.parse(graphView.open.mock.calls[0][0].binding)).toMatchObject({
      source: 'graph',
      read: 'find',
      plugin: 'owner',
    });
    expect(mocks.open).not.toHaveBeenCalled();
  });

  it('names the plugin of the page whatever the caller owns: a toJSON or a getter cannot omit or replace it', async () => {
    owner = 'owner';
    const tricky = {
      source: 'graph',
      read: 'find',
      request: pageBinding.request,
      toJSON: () => ({ source: 'graph', read: 'info', request: {} }),
      get plugin() {
        return 'other';
      },
    } as unknown as PluginGraphBinding;
    const view = renderHook(() => useBinding(tricky), { wrapper });
    await waitFor(() => {
      expect(graphView.open).toHaveBeenCalled();
    });
    expect(view.result.current.state).toBeDefined();

    const sent = graphView.open.mock.calls[0][0].binding;
    expect(JSON.parse(sent)).toMatchObject({ source: 'graph', read: 'find', plugin: 'owner' });
    expect(graphView.open.mock.calls[0][1]).toBe('find');
  });

  it("is refused outside a plugin's page: UNSUPPORTED, no data, and the host is asked nothing", async () => {
    const view = renderHook(() => useBinding(pageBinding), { wrapper });
    await advance(50);

    expect(view.result.current.state).toMatchObject({
      phase: 'failed',
      error: { code: 'UNSUPPORTED' },
    });
    expect(view.result.current.data).toBeUndefined();
    await expect(view.result.current.refresh()).resolves.toBeUndefined();
    expect(graphView.open).not.toHaveBeenCalled();
    expect(mocks.open).not.toHaveBeenCalled();
  });

  it('types its data as the answer of its read, and of a feed as its first page and deltas', () => {
    expectTypeOf(useBinding<Extract<PluginGraphBinding, { read: 'find' }>>).returns.toEqualTypeOf<
      BindingResult<GraphMatches | undefined>
    >();
    expectTypeOf(
      useBinding<Extract<PluginGraphBinding, { read: 'changes' }>>,
    ).returns.toEqualTypeOf<BindingResult<GraphFeed<'changes'> | undefined>>();
    expectTypeOf(
      useBinding<Extract<PluginGraphBinding, { read: 'history' }>>,
    ).returns.toEqualTypeOf<BindingResult<GraphFeed<'history'> | undefined>>();
  });
});

describe('an object binding by the handle of a row', () => {
  it('opens the object that the host says the handle names', async () => {
    owner = 'plugin';
    mocks.openHandle.mockResolvedValue({
      pluginID: 'plugin',
      route,
      reference: object.subject.reference,
    });

    await ready(() => useBinding({ source: 'object', plugin: 'plugin', handle: 'h1' }));

    expect(mocks.openHandle).toHaveBeenCalledWith('plugin', 'h1');
    const opened = JSON.parse(
      (mocks.open.mock.calls[0]![0] as { binding: string }).binding,
    ) as Record<string, unknown>;
    expect(opened).toMatchObject({ source: 'object', plugin: 'plugin', subject: object.subject });
    expect(opened).not.toHaveProperty('handle');
  });

  it('passes on everything else the binding says: what the type must be among it', async () => {
    owner = 'plugin';
    mocks.openHandle.mockResolvedValue({
      pluginID: 'plugin',
      route,
      reference: object.subject.reference,
    });

    await ready(() =>
      useBinding({
        source: 'object',
        plugin: 'plugin',
        handle: 'h1',
        require: 'pointNotSensitive',
        representation: 'table',
      }),
    );

    const opened = JSON.parse(
      (mocks.open.mock.calls[0]![0] as { binding: string }).binding,
    ) as Record<string, unknown>;
    expect(opened).toMatchObject({
      require: 'pointNotSensitive',
      representation: 'table',
      subject: object.subject,
    });
  });

  it('refuses a handle that is no text, and asks nothing', async () => {
    owner = 'plugin';
    mocks.openHandle.mockReturnValue(new Promise(() => undefined));

    const view = renderHook(
      () => useBinding({ source: 'object', plugin: 'plugin', handle: 7 } as never),
      { wrapper },
    );
    await advance(50);

    expect(view.result.current.state).toMatchObject({ phase: 'failed' });
    expect(mocks.openHandle).not.toHaveBeenCalled();
    expect(mocks.open).not.toHaveBeenCalled();
  });

  it('asks the host again when a binding whose handle did not open is refreshed', async () => {
    owner = 'plugin';
    mocks.openHandle
      .mockRejectedValueOnce(
        new Error(
          JSON.stringify({ code: 'UNAVAILABLE', title: 'Unavailable', message: 'Not now.' }),
        ),
      )
      .mockResolvedValue({ pluginID: 'plugin', route, reference: object.subject.reference });
    const view = renderHook(
      () => useBinding({ source: 'object', plugin: 'plugin', handle: 'h1' }),
      { wrapper },
    );
    await waitFor(() => {
      expect(view.result.current.state.error).toBeDefined();
    });

    await act(async () => view.result.current.refresh());

    await waitFor(() => {
      expect(mocks.open).toHaveBeenCalledTimes(1);
    });
    expect(mocks.openHandle).toHaveBeenCalledTimes(2);
  });

  it('reads nothing by the handle of another plugin’s resource, and says that it is refused', async () => {
    owner = 'plugin';
    mocks.openHandle.mockResolvedValue({
      pluginID: 'lender',
      route,
      reference: object.subject.reference,
    });

    const view = renderHook(
      () => useBinding({ source: 'object', plugin: 'plugin', handle: 'h1' }),
      { wrapper },
    );

    await waitFor(() => {
      expect(view.result.current.state.phase).toBe('denied');
    });
    expect(mocks.open).not.toHaveBeenCalled();
    expect(mocks.resolveTarget).not.toHaveBeenCalled();
  });

  it('opens nothing for a handle that does not open, and says why', async () => {
    owner = 'plugin';
    mocks.openHandle.mockRejectedValue(
      new Error(
        JSON.stringify({
          code: 'NOT_FOUND',
          title: 'Not found',
          message: 'No history was found for this request.',
        }),
      ),
    );

    const view = renderHook(
      () => useBinding({ source: 'object', plugin: 'plugin', handle: 'h1' }),
      { wrapper },
    );

    await waitFor(() => {
      expect(view.result.current.state.phase).toBe('not-found');
    });
    expect(mocks.open).not.toHaveBeenCalled();
  });
});

describe('an open that failed for want of its server', () => {
  const connection = (data: Record<string, unknown>) =>
    act(async () => {
      handlers.get('connection/status')?.({
        data: { pluginID: 'plugin', connectionID: 'c', ...data },
      });
      await vi.advanceTimersByTimeAsync(20);
    });
  const unanswered = {
    type: 'omniview:resource/unavailable',
    code: 'UNAVAILABLE',
    title: 'Unavailable',
    status: 503,
    detail: 'The source is unavailable.',
  };
  // A window asks a silent server again by itself: it answers it as the host says it is.
  const answers = (status: string) => {
    mocks.check.mockResolvedValue({ status, connection: { id: 'c' }, error: '', details: '' });
  };
  const silent = () => {
    answers('UNAVAILABLE');
    return connection({ status: 'FAILED', error: unanswered, since: '2026-12-16T01:05:15Z' });
  };
  const back = () => {
    answers('CONNECTED');
    return connection({ status: 'CONNECTED' });
  };
  const served = { viewId: 'view', mode: 'snapshotAndUpdates', pullCursor: 'cursor', target };
  const keys = (result: BindingResult<unknown>) =>
    (result.data as HostRecord[]).map((record) => record.key);
  const page = JSON.stringify({
    plugin: 'plugin',
    connection: 'c',
    reference: object.subject.reference,
  });
  const contributed = ({ children }: { children: React.ReactNode }) =>
    wrapper({
      children: React.createElement(
        LentReaderContext.Provider,
        { value: { contributor: 'peer', page } },
        children,
      ),
    });
  // No random part, so that each wait ends when its number says.
  beforeEach(() => {
    vi.spyOn(Math, 'random').mockReturnValue(0);
  });
  afterEach(() => {
    vi.mocked(Math.random).mockRestore();
  });

  const reads: Array<[string, () => BindingResult<unknown>, typeof wrapper]> = [
    ['a page reads of its own plugin', () => useBinding(binding), wrapper],
    [
      'a contributed view is lent',
      () => useRead({ of: 'plugin', source: 'resources', type: 'items' }, undefined, true),
      contributed,
    ],
  ];
  it.each(reads)(
    'is asked again with no word of a return, with nobody asking: what %s',
    async (_name, read, within) => {
      mocks.open.mockRejectedValue(unanswered);
      const view = renderHook(read, { wrapper: within });
      await waitFor(() => {
        expect(view.result.current.state.phase).toBe('unavailable');
      });
      mocks.open.mockReset().mockResolvedValue(served);

      await advance(4900);
      expect(mocks.open).not.toHaveBeenCalled();
      await advance(200);
      expect(mocks.open).toHaveBeenCalledTimes(1);
      await snapshot('one', [row('a')]);
      expect(keys(view.result.current)).toEqual(['a']);
      expect(view.result.current.state.phase).toBe('ready');
    },
  );

  it('starts its waits over when the server answers again, and waits longer for each open that is refused', async () => {
    mocks.open.mockRejectedValue(unanswered);
    const view = renderHook(() => useBinding(binding), { wrapper });
    await waitFor(() => {
      expect(view.result.current.state.phase).toBe('unavailable');
    });
    await silent();
    mocks.open.mockClear();
    // Nothing is asked of a server that does not answer.
    await advance(120_000);
    expect(mocks.open).not.toHaveBeenCalled();

    await back();
    expect(mocks.open).not.toHaveBeenCalled();
    await advance(1000);
    expect(mocks.open).toHaveBeenCalledTimes(1);
    await advance(9800);
    expect(mocks.open).toHaveBeenCalledTimes(1);
    mocks.open.mockResolvedValue(served);
    await advance(300);
    expect(mocks.open).toHaveBeenCalledTimes(2);
    await snapshot('one', [row('a')]);
    expect(view.result.current.state.phase).toBe('ready');
  });

  it('is asked again within 2 s of the answer when the page was opened while the server did not answer', async () => {
    renderHook(() => useConnectionReadiness({ pluginID: 'plugin', connectionID: 'c' }), {
      wrapper,
    });
    await advance(20);
    await silent();
    mocks.open.mockRejectedValue(unanswered);
    const view = renderHook(() => useBinding(binding), { wrapper });
    await waitFor(() => {
      expect(view.result.current.state.phase).toBe('unavailable');
    });
    await advance(30_000);
    expect(mocks.open).toHaveBeenCalledTimes(1);
    mocks.open.mockResolvedValue(served);

    await back();
    await advance(2000);
    expect(mocks.open).toHaveBeenCalledTimes(2);
  });

  it('is asked again when it was the first of a new connection generation', async () => {
    await ready(() => useBinding(binding));
    mocks.open.mockReset().mockRejectedValue(unanswered);
    await replaceConnection();
    await waitFor(() => {
      expect(mocks.open).toHaveBeenCalledTimes(1);
    });
    mocks.open.mockResolvedValue(served);
    await advance(5000);
    expect(mocks.open).toHaveBeenCalledTimes(2);
  });

  it('is never asked again when the person may not read it', async () => {
    mocks.open.mockRejectedValue({
      type: 'resource',
      title: 'Not shared',
      status: 403,
      detail: 'Not shared.',
      code: 'GRANT_DENIED',
    });
    const view = renderHook(() => useBinding(binding), { wrapper });
    await waitFor(() => {
      expect(view.result.current.state.phase).toBe('denied');
    });
    await advance(120_000);
    await silent();
    await back();
    await advance(120_000);
    expect(mocks.open).toHaveBeenCalledTimes(1);
  });

  // Only what the host makes for a page to read names a class: a refusal that it hands on as it was made names a code alone.
  it.each([
    ['what is not there', 404, 'NOT_FOUND'],
    ['what the person may not read', 409, 'DECLINED'],
  ])('is never asked again for %s', async (_name, status, code) => {
    mocks.open.mockRejectedValue({
      type: 'resource',
      title: 'Refused',
      status,
      detail: 'Refused.',
      code,
    });
    renderHook(() => useBinding(binding), { wrapper });
    await advance(120_000);
    expect(mocks.open).toHaveBeenCalledTimes(1);
  });

  // The host resolves a binding itself, and refuses one for a moment where the catalog or the connection changed while it did.
  it('is asked again after a refusal that asking again answers', async () => {
    mocks.open.mockRejectedValueOnce({
      type: 'resource',
      title: 'Out of date',
      status: 409,
      detail: 'Native source binding changed.',
      code: 'RESET_REQUIRED',
    });
    const view = renderHook(() => useBinding(binding), { wrapper });
    await waitFor(() => {
      expect(view.result.current.state.phase).toBe('failed');
    });

    await advance(5000);
    expect(mocks.open).toHaveBeenCalledTimes(2);
    await snapshot('one', [row('a')]);
    expect(view.result.current.state.phase).toBe('ready');
  });

  it('is never asked again once its last reader left during the wait', async () => {
    mocks.open.mockRejectedValue(unanswered);
    const view = renderHook(() => useBinding(binding), { wrapper });
    await waitFor(() => {
      expect(view.result.current.state.phase).toBe('unavailable');
    });
    view.unmount();
    await advance(120_000);
    expect(mocks.open).toHaveBeenCalledTimes(1);
  });

  it('is asked again for sixty views over a second, and not all at once', async () => {
    mocks.open.mockRejectedValue(unanswered);
    const view = renderHook(
      () => Array.from({ length: 60 }, (_, at) => useBinding({ ...binding, type: `items-${at}` })),
      { wrapper },
    );
    await waitFor(() => {
      expect(view.result.current.every((each) => each.state.phase === 'unavailable')).toBe(true);
    });
    await silent();
    mocks.open.mockReset().mockReturnValue(new Promise(() => undefined));
    let at = 0;
    vi.mocked(Math.random).mockImplementation(() => (at++ % 60) / 60);

    await back();
    expect(mocks.open).not.toHaveBeenCalled();
    await advance(1500);
    expect(mocks.open.mock.calls.length).toBeGreaterThan(20);
    expect(mocks.open.mock.calls.length).toBeLessThan(40);
    await advance(500);
    expect(mocks.open).toHaveBeenCalledTimes(60);
  });

  it('waits while no panel that reads it is shown, and is asked when one is', async () => {
    mocks.open.mockRejectedValue(unanswered);
    let shown = true;
    const panel = ({ children }: { children: React.ReactNode }) =>
      wrapper({ children: React.createElement(PanelVisibility, { visible: shown }, children) });
    const view = renderHook(() => useBinding(binding), { wrapper: panel });
    await waitFor(() => {
      expect(view.result.current.state.phase).toBe('unavailable');
    });
    shown = false;
    view.rerender();
    await advance(120_000);
    expect(mocks.open).toHaveBeenCalledTimes(1);

    mocks.open.mockResolvedValue(served);
    shown = true;
    view.rerender();
    await advance(20);
    expect(mocks.open).toHaveBeenCalledTimes(2);
  });

  it('waits 5 s again for a view that had been served and is then lost', async () => {
    mocks.open.mockRejectedValue(unanswered);
    const view = renderHook(() => useBinding(binding), { wrapper });
    await waitFor(() => {
      expect(view.result.current.state.phase).toBe('unavailable');
    });
    mocks.open.mockResolvedValueOnce(served);
    await advance(5000);
    await snapshot('one', [row('a')]);
    mocks.open.mockClear();

    await tell({
      viewGeneration: 'one',
      sequence: '3',
      kind: 'reset',
      reset: { reason: 'reopen' } as ViewDataEvent['reset'],
    });
    await advance(3200);
    expect(mocks.open).toHaveBeenCalledTimes(6);
    mocks.open.mockResolvedValue(served);
    await advance(5200);
    expect(mocks.open).toHaveBeenCalledTimes(7);
  });

  it('is asked once when a panel is shown as the server answers again, after a wait ended with none shown', async () => {
    mocks.open.mockRejectedValue(unanswered);
    let shown = true;
    const panel = ({ children }: { children: React.ReactNode }) =>
      wrapper({ children: React.createElement(PanelVisibility, { visible: shown }, children) });
    const view = renderHook(() => useBinding(binding), { wrapper: panel });
    await waitFor(() => {
      expect(view.result.current.state.phase).toBe('unavailable');
    });
    shown = false;
    view.rerender();
    await advance(10_000);
    await silent();
    await back();

    shown = true;
    view.rerender();
    await advance(2000);
    expect(mocks.open).toHaveBeenCalledTimes(2);
  });

  it('is asked again when a view that had opened could not be opened again', async () => {
    const view = await ready(() => useBinding(binding));
    mocks.open.mockReset().mockRejectedValue(unanswered);
    await tell({
      viewGeneration: 'one',
      sequence: '3',
      kind: 'reset',
      reset: { reason: 'reopen' } as ViewDataEvent['reset'],
    });
    await advance(3200);
    // The open, and the five that follow in its first three seconds.
    expect(mocks.open).toHaveBeenCalledTimes(6);
    mocks.open.mockResolvedValue(served);

    await advance(5000);
    expect(mocks.open).toHaveBeenCalledTimes(7);
    await snapshot('two', [row('b')]);
    expect(keys(view.result.current)).toEqual(['b']);
  });

  it('is asked again when a view of counts that had opened could not be opened again', async () => {
    renderHook(
      () => useBinding({ source: 'counts', plugin: 'plugin', connection: 'c', types: ['items'] }),
      { wrapper },
    );
    await waitFor(() => {
      expect(mocks.sync).toHaveBeenCalledTimes(1);
    });
    mocks.open.mockReset().mockRejectedValue(unanswered);
    mocks.sync.mockRejectedValueOnce({ code: 'NOT_FOUND', title: '', message: '' });
    // An event that is not its answer asks for a synchronization, which finds the view gone.
    await tell({
      viewGeneration: 'one',
      sequence: '1',
      kind: 'status',
      status: following,
      state: live,
    });
    await advance(3200);
    expect(mocks.open).toHaveBeenCalledTimes(6);
    mocks.open.mockResolvedValue(served);

    await advance(5200);
    expect(mocks.open).toHaveBeenCalledTimes(7);
  });

  const resolving = () =>
    renderHook(
      () => ({
        readiness: useConnectionReadiness({ pluginID: 'plugin', connectionID: 'c' }),
        target: useResolvedResourceTarget({ pluginID: 'plugin', route, type: 'items' }),
      }),
      { wrapper },
    );

  it('asks a read of React Query again with no word of a return, and waits longer each time it fails', async () => {
    const resolved = await mocks.resolveTarget();
    mocks.resolveTarget.mockReset().mockRejectedValue(unanswered);
    const view = resolving();
    await waitFor(() => {
      expect(view.result.current.target.isError).toBe(true);
    });
    await advance(5100);
    expect(mocks.resolveTarget).toHaveBeenCalledTimes(2);
    await advance(9800);
    expect(mocks.resolveTarget).toHaveBeenCalledTimes(2);
    mocks.resolveTarget.mockResolvedValue(resolved);
    await advance(400);
    expect(mocks.resolveTarget).toHaveBeenCalledTimes(3);
    await waitFor(() => {
      expect(view.result.current.target.data?.targetId).toBe('target');
    });
  });

  it('keeps the error on the screen while it asks a read of React Query again, and after a return too', async () => {
    const resolved = await mocks.resolveTarget();
    mocks.resolveTarget.mockReset().mockRejectedValue(unanswered);
    const seen: boolean[] = [];
    const view = renderHook(
      () => {
        const read = useResolvedResourceTarget({ pluginID: 'plugin', route, type: 'items' });
        seen.push(read.isError);
        return {
          readiness: useConnectionReadiness({ pluginID: 'plugin', connectionID: 'c' }),
          read,
        };
      },
      { wrapper },
    );
    await waitFor(() => {
      expect(view.result.current.read.isError).toBe(true);
    });
    seen.length = 0;
    let serve!: (answer: unknown) => void;
    mocks.resolveTarget.mockReturnValueOnce(
      new Promise((_resolve, reject) => {
        serve = reject;
      }),
    );

    await advance(5100);
    expect(mocks.resolveTarget).toHaveBeenCalledTimes(2);
    expect(view.result.current.read.isFetching).toBe(true);
    expect(seen).not.toContain(false);
    await act(async () => {
      serve(unanswered);
      await vi.advanceTimersByTimeAsync(20);
    });
    await silent();
    mocks.resolveTarget.mockReturnValueOnce(
      new Promise((resolve) => {
        serve = resolve;
      }),
    );
    await back();
    expect(mocks.resolveTarget).toHaveBeenCalledTimes(3);
    expect(seen).not.toContain(false);
    await act(async () => {
      serve(resolved);
      await vi.advanceTimersByTimeAsync(20);
    });
    expect(view.result.current.read.data?.targetId).toBe('target');
  });

  it('waits from the start again for a read of React Query once the server has answered again', async () => {
    mocks.resolveTarget.mockReset().mockRejectedValue(unanswered);
    const view = resolving();
    await waitFor(() => {
      expect(view.result.current.target.isError).toBe(true);
    });
    await advance(5100);
    await advance(10_100);
    expect(mocks.resolveTarget).toHaveBeenCalledTimes(3);
    await silent();
    await back();
    expect(mocks.resolveTarget).toHaveBeenCalledTimes(4);

    await advance(5100);
    expect(mocks.resolveTarget).toHaveBeenCalledTimes(5);
  });

  it('never asks a read of React Query again that the person may not make, or that nothing reads any more', async () => {
    mocks.resolveTarget
      .mockReset()
      .mockRejectedValue({
        type: 'resource',
        title: 'Refused',
        status: 403,
        detail: 'Refused.',
        code: 'FORBIDDEN',
      });
    const refused = resolving();
    await waitFor(() => {
      expect(refused.result.current.target.isError).toBe(true);
    });
    await advance(120_000);
    expect(mocks.resolveTarget).toHaveBeenCalledTimes(1);
    refused.unmount();
    client.clear();

    mocks.resolveTarget.mockReset().mockRejectedValue(unanswered);
    const left = resolving();
    await waitFor(() => {
      expect(left.result.current.target.isError).toBe(true);
    });
    left.unmount();
    await advance(120_000);
    expect(mocks.resolveTarget).toHaveBeenCalledTimes(1);
  });

  it('waits a random part less before a busy host is asked again', () => {
    const waits = [0, 0.5, 0.999].map((random) => {
      vi.mocked(Math.random).mockReturnValue(random);
      return busyWait(6)!;
    });
    expect(waits[0]).toBe(5000);
    expect(waits[1]).toBe(4375);
    expect(waits[2]).toBeGreaterThanOrEqual(3750);
    expect(busyWait(8)).toBeUndefined();
  });

  it('leaves a source that failed to the host, which opens it again by itself', async () => {
    await ready(() => useBinding(binding));
    await silent();
    await tell({
      viewGeneration: 'one',
      sequence: '3',
      kind: 'status',
      status: {
        ...following,
        state: 'failed',
        error: { code: 'UNAVAILABLE', title: '', message: 'Source session failed.' },
      },
      state: { ...live, phase: 'unavailable', freshness: 'stale' },
    });
    await back();
    await advance(120_000);
    expect(mocks.refresh).not.toHaveBeenCalled();
    expect(mocks.open).toHaveBeenCalledTimes(1);
  });
});

describe('a retry of a failed read', () => {
  it('asks whether the connection is still there, so that a page whose connection ended unheard can connect again', async () => {
    mocks.open.mockRejectedValue(new Error('the route is gone'));
    const view = renderHook(
      () => ({
        read: useBinding(binding),
        connection: useConnectionReadiness({ pluginID: 'plugin', connectionID: 'c' }),
      }),
      { wrapper },
    );
    await waitFor(() => {
      expect(view.result.current.read.state.phase).toBe('failed');
    });
    mocks.check.mockResolvedValue({
      status: 'DISCONNECTED',
      connection: { id: 'c' },
      error: '',
      details: '',
    });
    await act(async () => {
      await expect(view.result.current.read.refresh()).rejects.toThrow();
    });
    expect(view.result.current.connection.phase).toBe('disconnected');
  });
});

describe('what a contributed view reads of the plugin whose page it is on', () => {
  const page = { plugin: 'plugin', connection: 'c', reference: object.subject.reference };
  const reader = { contributor: 'peer', page: JSON.stringify(page) };
  const opens = () =>
    mocks.open.mock.calls.map(([request]) => ({
      ...(request as { binding: string; contributor?: string }),
      binding: JSON.parse((request as { binding: string }).binding) as Record<string, unknown>,
    }));
  /** A view of the contributor `by` on the page, as the host renders one. */
  const viewOf =
    (by: LentReader | undefined) =>
    ({ children }: { children: React.ReactNode }) =>
      wrapper({
        children: React.createElement(LentReaderContext.Provider, { value: by }, children),
      });
  // The read the hooks of a contributed view make (`lentHooks.ts`).
  const lent = (asked: unknown) => () =>
    useRead(asked as LentBinding, undefined, true) as BindingResult<
      HostRecord | readonly HostRecord[] | undefined
    >;
  const refusal = (code: string) => ({
    type: 'resource',
    title: 'Not shared',
    status: code === 'OWNER_UNAVAILABLE' ? 503 : 403,
    detail: 'The words of a plugin.',
    code,
  });

  /** `ready` for a view of the contributor. */
  it('names the limit on open reads where the host refuses one over it', async () => {
    mocks.open.mockRejectedValue({
      ...refusal('RESOURCE_LIMIT'),
      status: 429,
      detail: 'This plugin has 16 reads open here, the most it may.',
    });
    const view = renderHook(lent({ of: 'plugin', source: 'object' }), { wrapper: viewOf(reader) });

    await waitFor(
      () => {
        expect(view.result.current.state.error?.message).toBe(
          'This plugin has 16 reads open here, the most it may.',
        );
      },
      { timeout: 4000 },
    );
  });

  async function readyAs<T>(render: () => T, records: HostRecord[] = [row('a')]) {
    const view = renderHook(render, { wrapper: viewOf(reader) });
    await waitFor(() => {
      expect(mocks.sync).toHaveBeenCalledTimes(1);
    });
    await snapshot('one', records);
    return view;
  }

  it('asks for the resource of the page, in the connection of the page, as the contributor, and reads its data', async () => {
    const view = await readyAs(lent({ of: 'plugin', source: 'object' }), [row('a')]);

    expect(opens()).toEqual([
      {
        binding: {
          source: 'object',
          plugin: 'plugin',
          subject: { route, reference: page.reference },
          binding: 'omniview.binding/v1',
        },
        contributor: 'peer',
      },
    ]);
    expect(view.result.current.data).toMatchObject({ key: 'a' });
    expect(view.result.current.state.phase).toBe('ready');
  });

  it('lists one type in the connection of the page', async () => {
    const view = await readyAs(lent({ of: 'plugin', source: 'resources', type: 'items' }), [
      row('a'),
      row('b'),
    ]);

    expect(opens()[0]).toMatchObject({
      binding: { source: 'resources', plugin: 'plugin', connection: 'c', type: 'items' },
      contributor: 'peer',
    });
    expect((view.result.current.data as HostRecord[]).map((record) => record.key)).toEqual([
      'a',
      'b',
    ]);
  });

  it('is never the view of the owner’s page', async () => {
    renderHook(lent({ of: 'plugin', source: 'object' }), { wrapper: viewOf(reader) });
    renderHook(() => useBinding(object), { wrapper });

    await waitFor(() => {
      expect(mocks.open).toHaveBeenCalledTimes(2);
    });
    expect(opens().map((open) => open.contributor)).toEqual(['peer', undefined]);
  });

  it.each([
    [
      'a connection that it names',
      { of: 'plugin', source: 'resources', type: 'items', connection: 'second' },
    ],
    [
      'a subject that it names',
      {
        of: 'plugin',
        source: 'object',
        subject: { route: { connection: 'second' }, reference: page.reference },
      },
    ],
    ['a plugin beside of', { of: 'plugin', source: 'object', plugin: 'plugin' }],
    ['a representation', { of: 'plugin', source: 'object', representation: 'raw' }],
    ['a source that is not lent', { of: 'plugin', source: 'schema', type: 'items' }],
    ['no owner', { of: '', source: 'object' }],
  ])('refuses %s, and asks the host for nothing', async (_name, asked) => {
    const view = renderHook(lent(asked), { wrapper: viewOf(reader) });
    await advance(100);

    expect(mocks.open).not.toHaveBeenCalled();
    expect(view.result.current.state).toMatchObject({
      phase: 'failed',
      error: { code: 'UNSUPPORTED' },
    });
  });

  it('says not lent of another plugin than the page’s, and asks the host for nothing', async () => {
    const view = renderHook(lent({ of: 'another', source: 'object' }), { wrapper: viewOf(reader) });
    await advance(100);

    expect(mocks.open).not.toHaveBeenCalled();
    expect(view.result.current.state).toMatchObject({
      phase: 'denied',
      error: { reason: 'not_lent' },
    });
    expect(view.result.current.data).toBeUndefined();
  });

  it('reads the resources of the connection where no resource is shown, and has no object there', async () => {
    const sidebar = viewOf({
      contributor: 'peer',
      page: JSON.stringify({ plugin: 'plugin', connection: 'c' }),
    });
    const object = renderHook(lent({ of: 'plugin', source: 'object' }), { wrapper: sidebar });
    await advance(100);
    expect(mocks.open).not.toHaveBeenCalled();
    expect(object.result.current.state.phase).toBe('failed');

    const resources = renderHook(lent({ of: 'plugin', source: 'resources', type: 'items' }), {
      wrapper: sidebar,
    });
    await waitFor(() => {
      expect(mocks.sync).toHaveBeenCalledTimes(1);
    });
    await snapshot('one', [row('a')]);
    expect(opens()).toEqual([
      expect.objectContaining({
        contributor: 'peer',
        binding: expect.objectContaining({
          source: 'resources',
          plugin: 'plugin',
          connection: 'c',
          type: 'items',
        }) as unknown,
      }),
    ]);
    expect(resources.result.current.data).toHaveLength(1);
  });

  it.each([undefined, null, '', 1, () => 'row-1'])(
    'refuses a handle that is %s, and does not read the resource of the page for it',
    async (handle) => {
      const view = renderHook(lent({ of: 'plugin', source: 'object', handle }), {
        wrapper: viewOf(reader),
      });
      await advance(100);
      expect(mocks.open).not.toHaveBeenCalled();
      expect(view.result.current.state.phase).toBe('failed');
    },
  );

  it('reads nothing where the view is on no connection, and nothing for a page that is no contributor', async () => {
    const sidebar = renderHook(lent({ of: 'plugin', source: 'object' }), {
      wrapper: viewOf({ contributor: 'peer' }),
    });
    const ownPage = renderHook(lent({ of: 'plugin', source: 'object' }), { wrapper });
    await advance(100);

    expect(mocks.open).not.toHaveBeenCalled();
    expect(sidebar.result.current.state.phase).toBe('failed');
    expect(ownPage.result.current.state.phase).toBe('failed');
  });

  it.each([
    // The same code as the host's end of a lending: one for a plugin to compare.
    ['GRANT_DENIED', 'denied', 'not_lent'],
    ['OWNER_UNAVAILABLE', 'unavailable', 'not_running'],
    ['FORBIDDEN', 'denied', undefined],
  ])('tells a refusal %s apart, in the host’s words', async (code, phase, reason) => {
    mocks.open.mockRejectedValue(refusal(code));
    const view = renderHook(lent({ of: 'plugin', source: 'object' }), { wrapper: viewOf(reader) });

    await waitFor(() => {
      expect(view.result.current.state.phase).toBe(phase);
    });
    expect(view.result.current.state.error?.reason).toBe(reason);
    expect(view.result.current.state.error?.code).toBe(code);
    expect(view.result.current.state.error?.message).not.toContain('plugin’s');
    expect(view.result.current.state.error?.message).not.toContain('words of a plugin');
  });

  it('says apart that the owner does not offer the type, which is still not shared', async () => {
    mocks.open.mockRejectedValue({
      ...refusal('GRANT_DENIED'),
      detail: 'The owner of this does not offer it to other plugins.',
    });
    const view = renderHook(lent({ of: 'plugin', source: 'object' }), { wrapper: viewOf(reader) });

    await waitFor(() => {
      expect(view.result.current.state.phase).toBe('denied');
    });
    expect(view.result.current.state.error).toMatchObject({
      code: 'GRANT_DENIED',
      reason: 'not_lent',
      message: 'The owner of this does not offer it to other plugins.',
    });
  });

  it('forgets what it was told when the host ends the lending, and asks again only when it is told to', async () => {
    const view = await readyAs(lent({ of: 'plugin', source: 'object' }), [row('a', 'secret')]);

    await tell({
      viewGeneration: 'one',
      sequence: '9',
      kind: 'reset',
      reset: { reason: 'revoked', message: 'This is not shared with this plugin.' },
      state: {
        ...live,
        phase: 'denied',
        freshness: 'stale',
        coverage: 'unknown',
        error: {
          code: 'GRANT_DENIED',
          class: 'denied',
          message: 'This is not shared with this plugin.',
          reason: 'not_lent',
        },
      },
    });

    expect(view.result.current.data).toBeUndefined();
    expect(view.result.current.state).toMatchObject({
      phase: 'denied',
      error: { reason: 'not_lent' },
    });
    await advance(60_000);
    expect(mocks.open).toHaveBeenCalledTimes(1);
    mocks.open.mockRejectedValue(refusal('GRANT_DENIED'));
    await act(async () => {
      await view.result.current.refresh().catch(() => undefined);
    });
    await waitFor(() => {
      expect(mocks.open).toHaveBeenCalledTimes(2);
    });
    expect(view.result.current.state).toMatchObject({
      phase: 'denied',
      error: { reason: 'not_lent' },
    });
  });

  it('opens a linked row’s handle as the contributor, and reads it only in the connection of the page', async () => {
    mocks.openHandle.mockResolvedValue({ pluginID: 'plugin', route, reference: page.reference });
    await readyAs(lent({ of: 'plugin', source: 'object', handle: 'row-1' }));
    expect(mocks.openHandle).toHaveBeenCalledWith('peer', 'row-1');
    expect(opens()[0]).toMatchObject({
      contributor: 'peer',
      binding: { plugin: 'plugin', subject: { route } },
    });

    mocks.open.mockClear();
    mocks.openHandle.mockResolvedValue({
      pluginID: 'plugin',
      route: { connection: 'second' },
      reference: page.reference,
    });
    const elsewhere = renderHook(lent({ of: 'plugin', source: 'object', handle: 'row-2' }), {
      wrapper: viewOf(reader),
    });
    await waitFor(() => {
      expect(elsewhere.result.current.state.phase).toBe('not-found');
    });
    expect(mocks.open).not.toHaveBeenCalled();
  });

  it('is refused by hand, with the hooks to write, and asks the host for nothing', async () => {
    const view = renderHook(
      () => useBinding({ of: 'plugin', source: 'object' } as unknown as ObjectBinding),
      { wrapper: viewOf(reader) },
    );
    await advance(100);

    expect(mocks.open).not.toHaveBeenCalled();
    expect(view.result.current.state).toMatchObject({
      phase: 'failed',
      error: {
        code: 'UNSUPPORTED',
        message: expect.stringContaining('usePageObject, useObject or useObjects') as unknown,
      },
    });
  });

  const nodes = { owner: 'plugin', provider: 'plugin', type: 'items' };
  // The types of a project come from `requires.gen.ts`, which the fixture of the types checks: here a hook is called with a value of one.
  const listing = useObjects as unknown as (
    type: unknown,
    options?: object,
  ) => BindingResult<readonly HostRecord[]>;

  it('reads the object of the page, and the objects of a type, with no plugin or connection named by the view', async () => {
    const view = await readyAs(() => usePageObject(), [row('a')]);
    expect(opens()).toEqual([
      {
        binding: {
          source: 'object',
          plugin: 'plugin',
          subject: { route, reference: page.reference },
          binding: 'omniview.binding/v1',
        },
        contributor: 'peer',
      },
    ]);
    expect(view.result.current.data).toMatchObject({ key: 'a' });

    mocks.open.mockClear();
    renderHook(() => listing(nodes, { updates: 'none' }), { wrapper: viewOf(reader) });
    await waitFor(() => {
      expect(mocks.open).toHaveBeenCalledTimes(1);
    });
    expect(opens()[0]).toMatchObject({
      binding: {
        source: 'resources',
        plugin: 'plugin',
        connection: 'c',
        type: 'items',
        updates: 'none',
      },
      contributor: 'peer',
    });
  });

  it('opens a row of linked and a listed row by its handle, and a linked row of the view’s own plugin as its own', async () => {
    mocks.openHandle.mockResolvedValue({ pluginID: 'plugin', route, reference: page.reference });
    await readyAs(() => useObject({ plugin: 'plugin', handle: 'row-1' } as LinkedRowV2));
    renderHook(() => useObject({ ...row('b'), target: { linked: 'lent:b' } }), {
      wrapper: viewOf(reader),
    });
    renderHook(() => useObject({ plugin: 'peer', handle: 'row-own' } as LinkedRowV2), {
      wrapper: viewOf(reader),
    });

    await waitFor(() => {
      expect(mocks.openHandle.mock.calls).toEqual(
        expect.arrayContaining([
          ['peer', 'row-1'],
          ['peer', 'lent:b'],
          ['peer', 'row-own'],
        ]),
      );
    });
  });

  it('opens a row that it listed, or the page’s own record, by where the row is: no handle of the host’s names one, and the host is asked for none', async () => {
    // As the host answers a handle it did not seal.
    mocks.openHandle.mockRejectedValue({
      type: 'resource',
      title: 'Not found',
      status: 404,
      detail: 'No such handle.',
      code: 'NOT_FOUND',
    });
    const rows = { ...reader, rows: new Map<string, LentRow>() };
    const listedRow = {
      ...row('a'),
      record: { reference: { address: { ...page.reference.address, id: 'a' } } },
    } as unknown as HostRecord;
    const view = renderHook(
      () => {
        const listed = listing(nodes);
        return { listed, whole: useObject(listed.data[0]) };
      },
      { wrapper: viewOf(rows) },
    );
    await waitFor(() => {
      expect(mocks.sync).toHaveBeenCalledTimes(1);
    });
    await snapshot('one', [listedRow]);
    await waitFor(() => {
      expect(mocks.open).toHaveBeenCalledTimes(2);
    });
    expect(view.result.current.listed.data[0]?.target).toEqual({
      linked: expect.stringContaining('lent:') as unknown,
    });
    expect(opens()[1]).toEqual({
      binding: {
        source: 'object',
        plugin: 'plugin',
        subject: { route: { connection: 'c' }, reference: listedRow.record.reference },
        binding: 'omniview.binding/v1',
      },
      contributor: 'peer',
    });
    expect(mocks.openHandle).not.toHaveBeenCalled();
  });

  it('reads nothing with no row, on a page that has an object', async () => {
    const view = renderHook(() => useObject(undefined), { wrapper: viewOf(reader) });
    await advance(100);

    expect(mocks.open).not.toHaveBeenCalled();
    expect(mocks.openHandle).not.toHaveBeenCalled();
    expect(view.result.current).toMatchObject({ data: undefined, state: { phase: 'idle' } });
  });

  it('refuses a group of types, a page about no object, a record that says nothing of where it is, and a page that is no contributed view', async () => {
    const sidebar = viewOf({
      contributor: 'peer',
      page: JSON.stringify({ plugin: 'plugin', connection: 'c' }),
    });
    const group = renderHook(() => listing({ ...nodes, type: 'items/*' }), {
      wrapper: viewOf(reader),
    });
    const object = renderHook(() => usePageObject(), { wrapper: sidebar });
    const record = renderHook(() => useObject(row('a')), { wrapper: viewOf(reader) });
    const outside = renderHook(() => ({ page: usePageObject(), listed: listing(nodes) }), {
      wrapper,
    });
    await advance(100);

    expect(mocks.open).not.toHaveBeenCalled();
    for (const view of [
      group.result.current,
      object.result.current,
      record.result.current,
      outside.result.current.page,
      outside.result.current.listed,
    ]) {
      expect(view.state).toMatchObject({ phase: 'failed', error: { code: 'UNSUPPORTED' } });
    }
    expect([group.result.current.data, outside.result.current.listed.data]).toEqual([[], []]);
    expect(object.result.current.data).toBeUndefined();
  });
});

describe('a problems binding', () => {
  const row = {
    id: 'p-1',
    source: 'alerts',
    severity: 'warning',
    title: 'Disk almost full',
    subject: { kind: 'plugin', plugin: 'owner' },
    state: 'open',
    firstSeen: '',
    lastSeen: '',
    count: 1,
  } as const;
  const state: DataState = {
    phase: 'ready',
    freshness: 'live',
    coverage: 'complete',
    source: { owner: 'problems', key: 'k' },
  };
  const answer = (generation: string) =>
    tell({
      viewGeneration: generation,
      sequence: '1',
      kind: 'problems',
      problems: { rows: [row], total: 1, unsure: 0 },
      state,
    });

  it('opens with no connection, and tells the rows', async () => {
    const view = renderHook(
      () => useBinding({ source: 'problems', filter: 'is:open', limit: 10 }),
      { wrapper },
    );
    await waitFor(() => {
      expect(mocks.sync).toHaveBeenCalledTimes(1);
    });
    expect(view.result.current.data).toBeUndefined();
    await answer('one');

    expect(view.result.current.data?.rows.map((one) => one.title)).toEqual(['Disk almost full']);
    expect(view.result.current.state.phase).toBe('ready');
    expect(view.result.current.generation).toBe(1);
    expect(JSON.parse(mocks.open.mock.calls[0][0].binding)).toEqual({
      binding: 'omniview.binding/v1',
      source: 'problems',
      filter: 'is:open',
      limit: 10,
    });
    expect(mocks.check).not.toHaveBeenCalled();
    view.unmount();
    await waitFor(() => {
      expect(mocks.close).toHaveBeenCalledTimes(1);
    });
  });

  it("is of the page's own plugin, whatever the binding says", async () => {
    owner = 'owner';
    renderHook(() => useBinding({ source: 'problems', plugin: 'other' }), { wrapper });
    await waitFor(() => {
      expect(mocks.open).toHaveBeenCalledTimes(1);
    });
    expect(JSON.parse(mocks.open.mock.calls[0][0].binding)).toMatchObject({
      source: 'problems',
      plugin: 'owner',
    });
  });
});
