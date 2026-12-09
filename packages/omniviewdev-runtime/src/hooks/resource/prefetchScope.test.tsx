import React from 'react';
import { act, cleanup, renderHook } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { MAX_LINGERING_VIEWS, PREFETCH_VIEW_LINGER_MS, VIEW_LINGER_MS } from '../../resource/v2/sourceViewLimits';
import type { HostEnumerateRequest, HostSourceStatus } from '../../resource/v2/host';
import { ResourcePrefetchScope } from './prefetchScope';
import { useResources } from './useResources';

const native = vi.hoisted(() => ({ open: vi.fn() }));
vi.mock('../../resource/v2/client', () => ({ Enumerate: vi.fn() }));
vi.mock('../../resource/v2/sourceView', () => ({ openSourceView: native.open }));
vi.mock('../useResolvedPluginId', () => ({ useResolvedPluginId: (id?: string) => id ?? 'provider' }));
vi.mock('../connection/useConnectionReadiness', () => ({ useConnectionReadiness: () => ({ phase: 'connected' }) }));
vi.mock('../../connection/connectionReadiness', () => ({
  getConnectionReadinessGeneration: () => 1,
  isConnectionReadinessCurrent: (_plugin: string, _connection: string, generation: number) => generation === 1,
  connectionReadinessStore: () => ({ subscribe: () => () => {} }),
}));

const request: HostEnumerateRequest = {
  targetId: 'target',
  request: {
    target: { route: { connection: 'c' }, provider: 'provider', authority: 'authority', type: 'items', scope: [], representation: 'raw' },
    pageSize: 1,
  },
};
const following: HostSourceStatus = { state: 'following', mode: 'snapshotAndUpdates', continuity: 'bestEffort', count: { kind: 'exact', value: '0' } };

/** A view whose snapshot is complete from the start. */
function source() {
  const snapshot = { viewGeneration: 'g1', records: new Map(), status: following, complete: true };
  return { getSnapshot: () => snapshot, subscribe: () => () => {}, refresh: vi.fn(), close: vi.fn() };
}

let client: QueryClient;
let opened: ReturnType<typeof source>[];
const page = ({ children }: { children: React.ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>;
const prefetch = ({ children }: { children: React.ReactNode }) => page({ children: <ResourcePrefetchScope>{children}</ResourcePrefetchScope> });
const read = () => useResources({ pluginID: 'provider', request, collection: true });
/** Move the clock, letting the promises and timers it releases run. */
const advance = (ms: number) => act(async () => {
  await vi.advanceTimersByTimeAsync(ms);
});

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  opened = [];
  native.open.mockReset().mockImplementation(async () => {
    const view = source();
    opened.push(view);
    return view;
  });
});
afterEach(async () => {
  cleanup();
  // A released view lingers. Closing every one here keeps the next test from reusing it.
  await vi.advanceTimersByTimeAsync(VIEW_LINGER_MS + 1);
  client.clear();
  vi.useRealTimers();
});

it('closes a view that only a prefetch acquired once PREFETCH_VIEW_LINGER_MS passed after its release', async () => {
  const hover = renderHook(read, { wrapper: prefetch });
  await advance(0);
  expect(opened).toHaveLength(1);
  hover.unmount();
  await advance(PREFETCH_VIEW_LINGER_MS - 1_000);
  expect(opened[0].close).not.toHaveBeenCalled();
  await advance(1_000);
  expect(opened[0].close).toHaveBeenCalledTimes(1);
});

it('gives a view that a page acquired the full linger for good, even when its prefetch leaves after the page', async () => {
  const hover = renderHook(read, { wrapper: prefetch });
  const opening = renderHook(read, { wrapper: page });
  await advance(0);
  expect(opened).toHaveLength(1);
  opening.unmount();
  hover.unmount();
  await advance(PREFETCH_VIEW_LINGER_MS + 1_000);
  expect(opened[0].close).not.toHaveBeenCalled();
  await advance(VIEW_LINGER_MS - PREFETCH_VIEW_LINGER_MS - 1_000);
  expect(opened[0].close).toHaveBeenCalledTimes(1);
});

it('does not shorten the linger of a view that a page left when a prefetch takes it up and leaves', async () => {
  const left = renderHook(read, { wrapper: page });
  await advance(0);
  left.unmount();
  const hover = renderHook(read, { wrapper: prefetch });
  await advance(0);
  expect(opened).toHaveLength(1);
  hover.unmount();
  await advance(PREFETCH_VIEW_LINGER_MS + 1_000);
  expect(opened[0].close).not.toHaveBeenCalled();
  await advance(VIEW_LINGER_MS - PREFETCH_VIEW_LINGER_MS - 1_000);
  expect(opened[0].close).toHaveBeenCalledTimes(1);
});

it('closes the views that only prefetches acquired before a view a page left, when more than MAX_LINGERING_VIEWS linger', async () => {
  const of = (type: string): HostEnumerateRequest => ({ targetId: type, request: { ...request.request, target: { ...request.request.target, type } } });
  const readOf = (type: string) => () => useResources({ pluginID: 'provider', request: of(type), collection: true });
  // A list the person left, then a pointer that sweeps the sidebar: a prefetch for each row, let go when the next one comes.
  const left = renderHook(readOf('left'), { wrapper: page });
  await advance(0);
  left.unmount();
  for (let row = 0; row < MAX_LINGERING_VIEWS; row++) {
    const hover = renderHook(readOf(`row-${String(row)}`), { wrapper: prefetch });
    await advance(0);
    hover.unmount();
  }
  await advance(0);
  expect(opened).toHaveLength(MAX_LINGERING_VIEWS + 1);
  // One view too many lingers: the oldest of those only a prefetch acquired closes, and the list the person left stays warm.
  expect(opened[0].close).not.toHaveBeenCalled();
  expect(opened[1].close).toHaveBeenCalledTimes(1);
  for (const view of opened.slice(2)) expect(view.close).not.toHaveBeenCalled();
});
