import React from 'react';
import { act, cleanup, renderHook } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { MAX_LINGERING_RECORDS, MAX_LINGERING_VIEWS, PREFETCH_VIEW_LINGER_MS, VIEW_LINGER_MS } from '../../viewdata/limits';
import type { HostEnumerateRequest, HostRecord, HostSourceStatus, HostSourceViewRequest } from '../../resource/v2/host';
import { ResourcePrefetchScope } from './prefetchScope';
import { useResources } from './useResources';

const native = vi.hoisted(() => ({ open: vi.fn() }));
vi.mock('../../resource/v2/client', () => ({ Enumerate: vi.fn() }));
vi.mock('../../resource/v2/sourceView', () => ({ openSourceView: native.open }));
vi.mock('../useResolvedPluginId', () => ({ useResolvedPluginId: (id?: string) => id ?? 'provider' }));
vi.mock('../connection/useConnectionReadiness', () => ({ useConnectionReadiness: () => ({ phase: 'connected' }) }));
vi.mock('../../connection/connectionReadiness', () => ({
  isConnectionSilent: () => false,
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

/** A view whose snapshot is complete from the start, holding `size` records. */
function source(size = 0) {
  const snapshot = { viewGeneration: 'g1', records: new Map(Array.from({ length: size }, (_, index) => [String(index), {} as HostRecord])), status: following, complete: true };
  return { getSnapshot: vi.fn(() => snapshot), recordCount: () => snapshot.records.size, subscribe: () => () => {}, refresh: vi.fn(), visible: vi.fn(), close: vi.fn() };
}

let client: QueryClient;
let opened: ReturnType<typeof source>[];
/** How many records the view of each target holds: none unless a test says. */
let sizes: Map<string, number>;
const page = ({ children }: { children: React.ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>;
const prefetch = ({ children }: { children: React.ReactNode }) => page({ children: <ResourcePrefetchScope>{children}</ResourcePrefetchScope> });
const read = () => useResources({ pluginID: 'provider', request, collection: true });
const of = (type: string): HostEnumerateRequest => ({ targetId: type, request: { ...request.request, target: { ...request.request.target, type } } });
const readOf = (type: string) => () => useResources({ pluginID: 'provider', request: of(type), collection: true });
/** Move the clock, letting the promises and timers it releases run. */
const advance = (ms: number) => act(async () => {
  await vi.advanceTimersByTimeAsync(ms);
});

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  opened = [];
  sizes = new Map();
  native.open.mockReset().mockImplementation(async (_plugin: string, view: HostSourceViewRequest) => {
    const opening = source(sizes.get(view.targetId) ?? 0);
    opened.push(opening);
    return opening;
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

it('closes the view a prefetch just released, and no view a page left, when MAX_LINGERING_VIEWS page views linger and no other prefetch gave way', async () => {
  for (let list = 0; list < MAX_LINGERING_VIEWS; list++) {
    const left = renderHook(readOf(`left-${String(list)}`), { wrapper: page });
    await advance(0);
    left.unmount();
  }
  const hover = renderHook(readOf('hover'), { wrapper: prefetch });
  await advance(0);
  hover.unmount();
  await advance(0);
  expect(opened).toHaveLength(MAX_LINGERING_VIEWS + 1);
  // A hover that lingers 30 s must not cost a list the person left its 300 s: it is the view to go, though it was released last.
  expect(opened[MAX_LINGERING_VIEWS].close).toHaveBeenCalledTimes(1);
  for (const view of opened.slice(0, MAX_LINGERING_VIEWS)) expect(view.close).not.toHaveBeenCalled();
});

it('closes the view a prefetch just released, and no view a page left, when it puts the lingering views over MAX_LINGERING_RECORDS', async () => {
  sizes.set('left-0', Math.floor(MAX_LINGERING_RECORDS * 0.6));
  sizes.set('left-1', Math.floor(MAX_LINGERING_RECORDS * 0.3));
  sizes.set('hover', Math.floor(MAX_LINGERING_RECORDS * 0.4));
  for (const type of ['left-0', 'left-1']) {
    const left = renderHook(readOf(type), { wrapper: page });
    await advance(0);
    left.unmount();
  }
  const hover = renderHook(readOf('hover'), { wrapper: prefetch });
  await advance(0);
  hover.unmount();
  await advance(0);
  expect(opened).toHaveLength(3);
  expect(opened[2].close).toHaveBeenCalledTimes(1);
  expect(opened[0].close).not.toHaveBeenCalled();
  expect(opened[1].close).not.toHaveBeenCalled();
});

it('closes the older views a prefetch acquired first, and keeps the one it just released, when only prefetches pushed the views over the bound', async () => {
  for (let list = 0; list < MAX_LINGERING_VIEWS - 1; list++) {
    const left = renderHook(readOf(`left-${String(list)}`), { wrapper: page });
    await advance(0);
    left.unmount();
  }
  for (const type of ['hover-1', 'hover-2']) {
    const hover = renderHook(readOf(type), { wrapper: prefetch });
    await advance(0);
    hover.unmount();
    await advance(0);
  }
  expect(opened).toHaveLength(MAX_LINGERING_VIEWS + 1);
  const [oldestPrefetch, newestPrefetch] = opened.slice(MAX_LINGERING_VIEWS - 1);
  expect(oldestPrefetch.close).toHaveBeenCalledTimes(1);
  expect(newestPrefetch.close).not.toHaveBeenCalled();
  for (const view of opened.slice(0, MAX_LINGERING_VIEWS - 1)) expect(view.close).not.toHaveBeenCalled();
});

it('keeps the view a page just released however many records it holds, the views released before it closing first', async () => {
  sizes.set('big', MAX_LINGERING_RECORDS * 2);
  const hover = renderHook(readOf('hover'), { wrapper: prefetch });
  await advance(0);
  hover.unmount();
  const big = renderHook(readOf('big'), { wrapper: page });
  await advance(0);
  big.unmount();
  await advance(0);
  expect(opened[0].close).toHaveBeenCalledTimes(1);
  expect(opened[1].close).not.toHaveBeenCalled();
});

it('reads no snapshot of the views that linger when it releases another one: a snapshot read makes the next change to a view copy all its records', async () => {
  const left = renderHook(readOf('left'), { wrapper: page });
  await advance(0);
  left.unmount();
  await advance(0);
  const reads = opened[0].getSnapshot.mock.calls.length;
  for (const type of ['one', 'two']) {
    const other = renderHook(readOf(type), { wrapper: page });
    await advance(0);
    other.unmount();
    await advance(0);
  }
  expect(opened).toHaveLength(3);
  expect(opened[0].getSnapshot.mock.calls.length).toBe(reads);
});
