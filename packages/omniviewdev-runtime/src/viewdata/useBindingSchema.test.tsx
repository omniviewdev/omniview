import React from 'react';
import { act, cleanup, renderHook, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, beforeEach, describe, expect, expectTypeOf, it, vi } from 'vitest';
import type * as WailsRuntime from '@wailsio/runtime';

// The real readiness store, registry, schema view and hook: only the transport is a stand-in. What the host tells the window comes through the one topic, as it does.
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
}));
vi.mock('@wailsio/runtime', async (importOriginal) => ({
  ...(await importOriginal<typeof WailsRuntime>()),
  Events: { On: mocks.on },
}));
vi.mock(
  '../bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper',
  () => ({ CheckConnection: mocks.check, StartConnection: vi.fn(), StopConnection: vi.fn() }),
);
vi.mock('../resource/v2/client', () => ({
  Catalog: mocks.catalog,
  ResolveTarget: mocks.resolveTarget,
  Enumerate: vi.fn(),
}));
vi.mock('./client', async (importOriginal) => ({
  ...(await importOriginal<object>()),
  Open: mocks.open,
  Sync: mocks.sync,
  Refresh: mocks.refresh,
  Visible: mocks.visible,
  Close: mocks.close,
}));
vi.mock('../visuals/host', () => ({
  visualStore: { admit: vi.fn(), hold: vi.fn(), release: vi.fn() },
}));

import { resetConnectionReadinessForTests } from '../connection/connectionReadiness';
import { PluginContext } from '../context/plugins/PluginContext';
import type { ViewDataEvent } from '../resource/v2/host';
import type { SchemaAnswer } from '../resource/v2/schema';
import type { CountsAnswer, CountsBinding, ResourcesBinding, SchemaBinding } from './binding';
import { VIEW_LINGER_MS } from './limits';
import type { DataState } from './state';
import { useBinding } from './useBinding';

const schemaBinding: SchemaBinding = {
  source: 'schema',
  plugin: 'plugin',
  connection: 'c',
  type: 'widgets',
};
const listBinding: ResourcesBinding = {
  source: 'resources',
  plugin: 'plugin',
  connection: 'c',
  type: 'widgets',
};
const target = {
  route: { connection: 'c' },
  provider: 'provider',
  authority: 'authority',
  type: 'widgets',
  scope: [],
  representation: 'raw',
};
const ready: DataState = {
  phase: 'ready',
  freshness: 'live',
  coverage: 'complete',
  asOf: '2026-12-16T01:00:00Z',
  source: { owner: 'catalog', key: 'audience:digest' },
};
const answer = (observation: string): SchemaAnswer => ({
  type: 'widgets',
  target: { representation: { id: 'raw', revision: '1' } },
  observation,
  status: 'absent',
});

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
  mocks.refresh.mockReset().mockResolvedValue(undefined);
  mocks.visible.mockReset().mockResolvedValue(undefined);
  mocks.close.mockReset().mockResolvedValue(undefined);
  mocks.catalog
    .mockReset()
    .mockResolvedValue({
      provider: 'provider',
      revision: 'catalog-1',
      types: [{ type: 'widgets', displayName: 'Widgets' }],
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

describe('a schema binding', () => {
  it('opens the binding as a value, reads no records, and answers the schema with the one state', async () => {
    const view = renderHook(() => useBinding(schemaBinding), { wrapper });
    await waitFor(() => {
      expect(mocks.sync).toHaveBeenCalledTimes(1);
    });
    const [asked] = mocks.open.mock.calls[0] as [{ binding: string } & Record<string, unknown>];
    expect(JSON.parse(asked.binding)).toEqual({ ...schemaBinding, binding: 'omniview.binding/v1' });
    expect(Object.keys(asked)).toEqual(['binding']);
    expect(view.result.current.data).toBeUndefined();
    expect(view.result.current.state.phase).toBe('loading');
    expectTypeOf(view.result.current.data).toEqualTypeOf<SchemaAnswer | undefined>();

    await tell({
      viewGeneration: 'one',
      sequence: '1',
      kind: 'schema',
      schema: answer('a'),
      state: ready,
    });
    expect(view.result.current.data).toEqual(answer('a'));
    expect(view.result.current.state).toEqual(ready);
  });

  it('answers a counts binding in the same way, and refuses one that names no types', async () => {
    const counts: CountsBinding = {
      source: 'counts',
      plugin: 'plugin',
      connection: 'c',
      types: ['widgets'],
    };
    const view = renderHook((binding: CountsBinding) => useBinding(binding), {
      wrapper,
      initialProps: counts,
    });
    await waitFor(() => {
      expect(mocks.sync).toHaveBeenCalledTimes(1);
    });
    expectTypeOf(view.result.current.data).toEqualTypeOf<CountsAnswer | undefined>();
    await tell({
      viewGeneration: 'one',
      sequence: '1',
      kind: 'counts',
      counts: { rows: [{ type: 'widgets', count: 3 }] },
      state: ready,
    });
    expect(view.result.current.data).toEqual({ rows: [{ type: 'widgets', count: 3 }] });
    view.rerender({
      source: 'counts',
      plugin: 'plugin',
      connection: 'c',
    } as unknown as CountsBinding);
    expect(view.result.current.state).toMatchObject({
      phase: 'failed',
      error: { code: 'UNSUPPORTED' },
    });
    expect(mocks.open).toHaveBeenCalledTimes(1);
  });

  it.each([false, true])(
    'does not keep a failed schema warm, failed after release: %s',
    async (afterRelease) => {
      const view = renderHook(() => useBinding(schemaBinding), { wrapper });
      await waitFor(() => {
        expect(mocks.sync).toHaveBeenCalledTimes(1);
      });
      await tell({
        viewGeneration: 'one',
        sequence: '1',
        kind: 'schema',
        schema: answer('a'),
        state: ready,
      });
      if (afterRelease) view.unmount();
      await tell({
        viewGeneration: 'one',
        sequence: '2',
        kind: 'schema',
        state: { ...ready, phase: 'failed', freshness: 'stale', coverage: 'unknown' },
      });
      if (!afterRelease) view.unmount();
      await vi.advanceTimersByTimeAsync(0);
      expect(mocks.close).toHaveBeenCalledExactlyOnceWith('view');
      renderHook(() => useBinding(schemaBinding), { wrapper });
      await waitFor(() => {
        expect(mocks.open).toHaveBeenCalledTimes(2);
      });
    },
  );

  it('renders nothing for an answer and a state that equal the ones it holds, and once for an answer that differs', async () => {
    let renders = 0;
    const view = renderHook(
      () => {
        renders++;
        return useBinding(schemaBinding);
      },
      { wrapper },
    );
    await waitFor(() => {
      expect(mocks.sync).toHaveBeenCalledTimes(1);
    });
    await tell({
      viewGeneration: 'one',
      sequence: '1',
      kind: 'schema',
      schema: answer('a'),
      state: ready,
    });
    const held = view.result.current;
    const rendered = renders;
    await tell({
      viewGeneration: 'one',
      sequence: '2',
      kind: 'schema',
      schema: answer('a'),
      state: { ...ready },
    });
    expect(renders).toBe(rendered);
    expect(view.result.current.data).toBe(held.data);
    expect(view.result.current.state).toBe(held.state);
    expect(view.result.current.generation).toBe(held.generation);
    await tell({
      viewGeneration: 'one',
      sequence: '3',
      kind: 'schema',
      schema: answer('b'),
      state: ready,
    });
    expect(view.result.current.data?.observation).toBe('b');
  });

  it('counts a fresh answer of the host as its generation: one that differs, or an equal one told after a state that was not ready; no state told alone, no answer that the host withholds', async () => {
    const view = renderHook(() => useBinding(schemaBinding), { wrapper });
    await waitFor(() => {
      expect(mocks.sync).toHaveBeenCalledTimes(1);
    });
    expect(view.result.current.generation).toBe(0);
    await tell({
      viewGeneration: 'one',
      sequence: '1',
      kind: 'schema',
      schema: answer('a'),
      state: ready,
    });
    expect(view.result.current.generation).toBe(1);
    await tell({
      viewGeneration: 'one',
      sequence: '2',
      kind: 'schema',
      state: { ...ready, freshness: 'stale' },
    });
    await tell({
      viewGeneration: 'one',
      sequence: '3',
      kind: 'schema',
      schema: answer('a'),
      state: { ...ready, phase: 'not-found' },
    });
    expect(
      view.result.current.generation,
      'a state alone, and an answer that the host withholds, are none',
    ).toBe(1);
    await tell({
      viewGeneration: 'one',
      sequence: '4',
      kind: 'schema',
      schema: answer('a'),
      state: ready,
    });
    expect(
      view.result.current.generation,
      'an equal answer after a state that was not ready is fresh',
    ).toBe(2);
    await tell({
      viewGeneration: 'one',
      sequence: '5',
      kind: 'schema',
      schema: answer('a'),
      state: ready,
    });
    expect(
      view.result.current.generation,
      'an equal answer while steadily ready changes nothing',
    ).toBe(2);
    await tell({
      viewGeneration: 'one',
      sequence: '6',
      kind: 'schema',
      schema: answer('b'),
      state: ready,
    });
    expect(view.result.current.generation).toBe(3);
    const second = renderHook(() => useBinding(schemaBinding), { wrapper });
    await vi.advanceTimersByTimeAsync(0);
    expect(
      second.result.current.generation,
      'every reader of the binding sees the same number',
    ).toBe(3);
  });

  it("is of the page's plugin: a plugin's own page reads the schemas of its own plugin", async () => {
    owner = 'owner';
    renderHook(() => useBinding({ ...schemaBinding, plugin: 'another' }), { wrapper });
    await waitFor(() => {
      expect(mocks.open).toHaveBeenCalledTimes(1);
    });
    const [asked] = mocks.open.mock.calls[0] as [{ binding: string }];
    expect(JSON.parse(asked.binding)).toMatchObject({ source: 'schema', plugin: 'owner' });
  });

  it('is read again at the host on a refresh, and a list asks the host for no schema', async () => {
    const view = renderHook(() => useBinding(schemaBinding), { wrapper });
    await waitFor(() => {
      expect(mocks.sync).toHaveBeenCalledTimes(1);
    });
    await act(async () => {
      await view.result.current.refresh();
    });
    expect(mocks.refresh).toHaveBeenCalledExactlyOnceWith('view');
    cleanup();

    mocks.open.mockClear();
    renderHook(() => useBinding(listBinding), { wrapper });
    await waitFor(() => {
      expect(mocks.open).toHaveBeenCalledTimes(1);
    });
    for (const [asked] of mocks.open.mock.calls as Array<[{ binding: string }]>) {
      expect(JSON.parse(asked.binding).source, 'opening a list makes no call for a schema').toBe(
        'resources',
      );
    }
  });
});
