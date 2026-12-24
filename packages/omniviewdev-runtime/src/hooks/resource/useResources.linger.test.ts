import React from 'react';
import { act, cleanup, renderHook, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import type * as WailsRuntime from '@wailsio/runtime';

// The real readiness store, catalog, target and collection hooks: only the transport is a stand-in.
const native = vi.hoisted(() => ({ check: vi.fn(), catalog: vi.fn(), resolveTarget: vi.fn(), open: vi.fn() }));
vi.mock('@wailsio/runtime', async (importOriginal) => {
  const actual = await importOriginal<typeof WailsRuntime>();
  return { ...actual, Events: { ...actual.Events, On: () => () => {} } };
});
vi.mock('../../bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper', () => ({
  CheckConnection: native.check,
  StartConnection: vi.fn(),
  StopConnection: vi.fn(),
}));
vi.mock('../../resource/v2/client', () => ({ Catalog: native.catalog, ResolveTarget: native.resolveTarget, Enumerate: vi.fn() }));
vi.mock('../../resource/v2/sourceView', () => ({ openSourceView: native.open }));
vi.mock('../useResolvedPluginId', () => ({ useResolvedPluginId: (id?: string) => id ?? 'provider' }));

import { READINESS_FRESH_MS, READINESS_LINGER_MS, resetConnectionReadinessForTests } from '../../connection/connectionReadiness';
import { VIEW_LINGER_MS } from '../../viewdata/limits';
import type { HostRecord, HostSourceStatus } from '../../resource/v2/host';
import { useResolvedResourceTarget } from './useResolvedResourceTarget';
import { useResourceTypes } from './useResourceTypes';
import { useResources } from './useResources';

const route = { connection: 'c' };
const target = { route, provider: 'provider', authority: 'authority', type: 'items', scope: [], representation: 'raw' };
const row = { key: 'one', addressKey: 'one', targetId: 'target', route } as unknown as HostRecord;
const following: HostSourceStatus = { state: 'following', mode: 'snapshotAndUpdates', continuity: 'bestEffort', count: { kind: 'exact', value: '1' } };

/** What a list page reads: the catalog, the resolved target of its type, then the collection of that target. */
function usePage() {
  const { resourceTypes } = useResourceTypes({ pluginID: 'provider', route });
  const admission = useResolvedResourceTarget({ pluginID: 'provider', route, type: 'items' }).data;
  const request = admission && { targetId: admission.targetId, request: { target: admission.target, pageSize: 1 } };
  return { resourceTypes, collection: useResources({ pluginID: 'provider', request, collection: true }) };
}

let client: QueryClient;
const wrapper = ({ children }: { children: React.ReactNode }) => React.createElement(QueryClientProvider, { client }, children);
/** Move the clock, letting the promises and timers it releases run. */
const advance = (ms: number) => act(async () => {
  await vi.advanceTimersByTimeAsync(ms);
});

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  // The app's client: focus refetching off, every other default as shipped.
  client = new QueryClient({ defaultOptions: { queries: { refetchOnWindowFocus: false } } });
  native.check.mockReset().mockResolvedValue({ status: 'CONNECTED', connection: { id: 'c' }, error: '', details: '' });
  native.catalog.mockReset().mockResolvedValue({ provider: 'provider', revision: 'catalog-1', types: [{ type: 'items', displayName: 'Items' }] });
  native.resolveTarget.mockReset().mockResolvedValue({ targetId: 'target', target, authority: { continuity: 'connectionLocal', limitations: [] }, catalogRevision: 'catalog-1' });
  const snapshot = { viewGeneration: 'g1', records: new Map([['one', row]]), status: following, complete: true };
  native.open.mockReset().mockImplementation(async () => ({ getSnapshot: () => snapshot, recordCount: () => snapshot.records.size, subscribe: () => () => {}, refresh: vi.fn(), visible: vi.fn(), close: vi.fn() }));
});
afterEach(async () => {
  cleanup();
  resetConnectionReadinessForTests();
  // A released view lingers. Closing every one here keeps the next test from reusing it.
  await vi.advanceTimersByTimeAsync(VIEW_LINGER_MS + 1);
  client.clear();
  vi.useRealTimers();
});

it.each([
  // A quick return asks the host nothing at all: the first mount's check is the only one.
  { when: 'before the host pause ends', after: 1_000, checks: 1, synced: true },
  { when: 'within READINESS_FRESH_MS of the last check', after: READINESS_FRESH_MS - 1_000, checks: 1, synced: false },
  // A later return within the linger checks the connection once more, in the background.
  { when: 'later in the linger', after: READINESS_LINGER_MS / 2, checks: 2, synced: false },
])('reuses the catalog, target and client for a page that returns $when and draws the retained rows immediately', async ({ after, checks, synced }) => {
  const first = renderHook(usePage, { wrapper });
  await waitFor(() => expect(first.result.current.collection.isSynced).toBe(true));
  first.unmount();
  await advance(after);
  const commits: ReturnType<typeof usePage>[] = [];
  const returned = renderHook(() => {
    const page = usePage();
    React.useLayoutEffect(() => {
      commits.push(page);
    });
    return page;
  }, { wrapper });
  expect(commits[0].resourceTypes.data).toEqual([{ type: 'items', displayName: 'Items' }]);
  expect(commits[0].collection.acquired?.page.records).toEqual([row]);
  expect(commits[0].collection.isSynced).toBe(synced);
  expect(commits[0].collection.isLive).toBe(synced);
  await advance(0);
  expect(native.catalog).toHaveBeenCalledTimes(1);
  expect(native.resolveTarget).toHaveBeenCalledTimes(1);
  expect(native.open).toHaveBeenCalledTimes(1);
  expect(native.check).toHaveBeenCalledTimes(checks);
  expect(returned.result.current.collection.isSynced).toBe(true);
});

it('draws a page that was on screen for ten minutes in its first commit when it returns, and asks for no target or view again', async () => {
  // The host issues a new target ID for every resolution, and a new target ID is a new source view.
  let resolutions = 0;
  native.resolveTarget.mockImplementation(async () => ({
    targetId: `target-${String(++resolutions)}`, target, authority: { continuity: 'connectionLocal', limitations: [] }, catalogRevision: 'catalog-1',
  }));
  const first = renderHook(usePage, { wrapper });
  await waitFor(() => expect(first.result.current.collection.isSynced).toBe(true));
  await advance(10 * 60_000);
  first.unmount();
  await advance(1_000);
  const commits: ReturnType<typeof usePage>[] = [];
  renderHook(() => {
    const page = usePage();
    React.useLayoutEffect(() => {
      commits.push(page);
    });
    return page;
  }, { wrapper });
  expect(commits[0].collection.acquired?.page.records).toEqual([row]);
  await advance(0);
  expect(native.resolveTarget).toHaveBeenCalledTimes(1);
  expect(native.open).toHaveBeenCalledTimes(1);
});
