import React from 'react';
import { act, cleanup, renderHook, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import type * as WailsRuntime from '@wailsio/runtime';

// The real readiness store, target and collection hooks: only the transport is a stand-in.
const native = vi.hoisted(() => ({ check: vi.fn(), resolveTarget: vi.fn(), open: vi.fn(), enumerate: vi.fn() }));
vi.mock('@wailsio/runtime', async (importOriginal) => {
  const actual = await importOriginal<typeof WailsRuntime>();
  return { ...actual, Events: { ...actual.Events, On: () => () => {} } };
});
vi.mock('../../bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper', () => ({
  CheckConnection: native.check,
  StartConnection: vi.fn(),
  StopConnection: vi.fn(),
}));
vi.mock('../../resource/v2/client', () => ({ Catalog: vi.fn(), ResolveTarget: native.resolveTarget, Enumerate: native.enumerate }));
vi.mock('../../resource/v2/sourceView', () => ({ openSourceView: native.open }));
vi.mock('../useResolvedPluginId', () => ({ useResolvedPluginId: (id?: string) => id ?? 'provider' }));

import { resetConnectionReadinessForTests } from '../../connection/connectionReadiness';
import { parseAppError } from '../../errors/parseAppError';
import { VIEW_LINGER_MS } from '../../viewdata/limits';
import type { HostRecord, HostSourceStatus, HostSourceViewRequest } from '../../resource/v2/host';
import { useResolvedResourceTarget } from './useResolvedResourceTarget';
import { useResources } from './useResources';

// A read of a target is checked by the host against the route's current catalog and authority, and refused with RESET_REQUIRED when the target is no longer current. The target is kept for as long as its
// connection generation (`useResolvedResourceTarget`), so a page that is refused must ask for another, or it is refused as often as it asks.

const route = { connection: 'c' };
const target = { route, provider: 'provider', authority: 'authority', type: 'items', scope: [], representation: 'raw' };
const row = { key: 'one', addressKey: 'one', targetId: 'target', route } as unknown as HostRecord;
const following: HostSourceStatus = { state: 'following', mode: 'snapshotAndUpdates', continuity: 'bestEffort', count: { kind: 'exact', value: '1' } };
const hostError = (code: string, status: number) => ({ type: `omniview:resource/${code}`, title: code, status, detail: code, code });
const resetRequired = hostError('RESET_REQUIRED', 409);
const timedOut = hostError('TIMEOUT', 408);

/** A view that listed its rows from the start. */
function viewOf(status: HostSourceStatus = following, complete = true) {
  const snapshot = { viewGeneration: 'g1', records: new Map([['one', row]]), status, complete };
  return { getSnapshot: () => snapshot, recordCount: () => snapshot.records.size, subscribe: () => () => {}, refresh: vi.fn().mockResolvedValue(undefined), visible: vi.fn(), close: vi.fn() };
}

/** The target IDs of the opens, in order. */
const opens = () => native.open.mock.calls.map((call) => (call[1] as HostSourceViewRequest).targetId);

/** What a list page reads: the resolved target of its type, then the collection of that target. */
function usePage() {
  const admission = useResolvedResourceTarget({ pluginID: 'provider', route, type: 'items' }).data;
  const request = admission && { targetId: admission.targetId, request: { target: admission.target, pageSize: 1 } };
  return { admission, collection: useResources({ pluginID: 'provider', request, collection: true }) };
}

let client: QueryClient;
const wrapper = ({ children }: { children: React.ReactNode }) => React.createElement(QueryClientProvider, { client }, children);
/** Move the clock, letting the promises and timers it releases run. */
const advance = (ms: number) => act(async () => {
  await vi.advanceTimersByTimeAsync(ms);
});
/** Whether what the page read failed as the host's RESET_REQUIRED. */
const refused = (page: ReturnType<typeof usePage>) => parseAppError(page.collection.resources.error).code === 'RESET_REQUIRED';

/** How many targets the host issued for each type: the ID of a target says which resolution of its type made it. */
let issued: Map<string, number>;
beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  // The app's client: focus refetching off, every other default as shipped.
  client = new QueryClient({ defaultOptions: { queries: { refetchOnWindowFocus: false } } });
  issued = new Map();
  native.check.mockReset().mockResolvedValue({ status: 'CONNECTED', connection: { id: 'c' }, error: '', details: '' });
  // The host issues a new target ID for every resolution, and a new target ID is a new source view.
  native.resolveTarget.mockReset().mockImplementation(async (_plugin: string, request: { type: string }) => {
    const resolution = (issued.get(request.type) ?? 0) + 1;
    issued.set(request.type, resolution);
    return {
      targetId: `${request.type}-${String(resolution)}`, target: { ...target, type: request.type }, authority: { continuity: 'connectionLocal', limitations: [] }, catalogRevision: 'catalog-1',
    };
  });
  native.open.mockReset().mockImplementation(async () => viewOf());
  native.enumerate.mockReset();
});
afterEach(async () => {
  cleanup();
  resetConnectionReadinessForTests();
  // A released view lingers. Closing every one here keeps the next test from reusing it.
  await vi.advanceTimersByTimeAsync(VIEW_LINGER_MS + 1);
  client.clear();
  vi.useRealTimers();
});

it('resolves the target again when the retry of a read that was refused as no longer current is asked for, and reads under the new target', async () => {
  native.open.mockImplementation(async (_plugin: string, view: HostSourceViewRequest) => {
    if (view.targetId === 'items-1') throw resetRequired;
    return viewOf();
  });
  const page = renderHook(usePage, { wrapper });
  await waitFor(() => expect(refused(page.result.current)).toBe(true));
  expect(native.resolveTarget).toHaveBeenCalledTimes(1);

  await act(async () => {
    await page.result.current.collection.resources.refetch();
  });
  await waitFor(() => expect(page.result.current.collection.isSynced).toBe(true));

  expect(native.resolveTarget).toHaveBeenCalledTimes(2);
  expect(opens().at(-1)).toBe('items-2');
  expect(page.result.current.admission?.targetId).toBe('items-2');
  expect(page.result.current.collection.acquired?.page.records).toEqual([row]);
  expect(refused(page.result.current)).toBe(false);
});

it('resolves the target once for each retry, as often as it is asked, and never by itself', async () => {
  native.open.mockRejectedValue(resetRequired);
  const page = renderHook(usePage, { wrapper });
  await waitFor(() => expect(refused(page.result.current)).toBe(true));
  // The host refuses every target: nothing asks again until the person does.
  await advance(60_000);
  expect(native.resolveTarget).toHaveBeenCalledTimes(1);

  for (const resolved of [2, 3]) {
    await act(async () => {
      await page.result.current.collection.resources.refetch();
    });
    await waitFor(() => expect(refused(page.result.current)).toBe(true));
    await advance(60_000);
    expect(native.resolveTarget).toHaveBeenCalledTimes(resolved);
  }
});

it('resolves the target again when the page comes back to a read that was refused, without a retry', async () => {
  native.open.mockImplementation(async (_plugin: string, view: HostSourceViewRequest) => {
    if (view.targetId === 'items-1') throw resetRequired;
    return viewOf();
  });
  const first = renderHook(usePage, { wrapper });
  await waitFor(() => expect(refused(first.result.current)).toBe(true));
  first.unmount();
  await advance(1_000);

  const returned = renderHook(usePage, { wrapper });
  await waitFor(() => expect(returned.result.current.collection.isSynced).toBe(true));

  expect(native.resolveTarget).toHaveBeenCalledTimes(2);
  expect(returned.result.current.collection.acquired?.page.records).toEqual([row]);
});

it('does not resolve the target again for a retry of a read that failed for any other reason', async () => {
  native.open.mockRejectedValueOnce(timedOut);
  const page = renderHook(usePage, { wrapper });
  await waitFor(() => expect(parseAppError(page.result.current.collection.resources.error).code).toBe('TIMEOUT'));

  await act(async () => {
    await page.result.current.collection.resources.refetch();
  });
  await waitFor(() => expect(page.result.current.collection.isSynced).toBe(true));

  expect(native.resolveTarget).toHaveBeenCalledTimes(1);
  expect(opens()).toEqual(['items-1', 'items-1']);
});

it('reads a source that opened and then said RESET_REQUIRED again, with the same target: the source is the one to restart, not its target', async () => {
  const view = viewOf({ ...following, state: 'failed', count: { kind: 'unknown' }, error: { code: 'RESET_REQUIRED', title: 'Reset', message: 'The source gave up reconnecting.' } }, false);
  native.open.mockResolvedValue(view);
  const page = renderHook(usePage, { wrapper });
  await waitFor(() => expect(refused(page.result.current)).toBe(true));

  await act(async () => {
    await page.result.current.collection.resources.refetch();
  });

  expect(view.refresh).toHaveBeenCalledTimes(1);
  expect(native.resolveTarget).toHaveBeenCalledTimes(1);
  expect(opens()).toEqual(['items-1']);
  // Nor is the target left to be resolved again by the next page.
  page.unmount();
  const returned = renderHook(usePage, { wrapper });
  await advance(0);
  expect(native.resolveTarget).toHaveBeenCalledTimes(1);
  returned.unmount();
});

it('resolves again only the target the refused read carried, not another that the same connection resolved', async () => {
  native.open.mockImplementation(async (_plugin: string, view: HostSourceViewRequest) => {
    if (view.targetId === 'items-1') throw resetRequired;
    return viewOf();
  });
  const useTwo = () => {
    const other = useResolvedResourceTarget({ pluginID: 'provider', route, type: 'other' }).data;
    return { other, ...usePage() };
  };
  const first = renderHook(useTwo, { wrapper });
  await waitFor(() => expect(refused(first.result.current)).toBe(true));
  await waitFor(() => expect(first.result.current.other?.targetId).toBeDefined());
  const otherTarget = first.result.current.other?.targetId;
  first.unmount();
  await advance(1_000);
  const resolvedBefore = native.resolveTarget.mock.calls.length;

  const returned = renderHook(useTwo, { wrapper });
  await waitFor(() => expect(returned.result.current.collection.isSynced).toBe(true));

  // Its own target was asked for again, the other was not.
  expect(native.resolveTarget.mock.calls.length).toBe(resolvedBefore + 1);
  expect(returned.result.current.other?.targetId).toBe(otherTarget);
});

it('resolves the target again for a page that reads one page of rows, once it comes back to a read that was refused', async () => {
  native.enumerate.mockImplementation(async (_plugin: string, input: { targetId: string }) => {
    if (input.targetId === 'items-1') throw resetRequired;
    return { records: [row], sourcePage: { count: { kind: 'unknown' }, coverage: { kind: 'unknown', paths: [] }, consistency: 'unknown' } };
  });
  const usePageOfRows = () => {
    const admission = useResolvedResourceTarget({ pluginID: 'provider', route, type: 'items' }).data;
    const request = admission && { targetId: admission.targetId, request: { target: admission.target, pageSize: 1 } };
    return { admission, rows: useResources({ pluginID: 'provider', request }).resources };
  };
  const first = renderHook(usePageOfRows, { wrapper });
  await waitFor(() => expect(parseAppError(first.result.current.rows.error).code).toBe('RESET_REQUIRED'));
  first.unmount();
  await advance(1_000);

  const returned = renderHook(usePageOfRows, { wrapper });
  await waitFor(() => expect(returned.result.current.rows.data?.records).toEqual([row]));

  expect(native.resolveTarget).toHaveBeenCalledTimes(2);
  expect(returned.result.current.admission?.targetId).toBe('items-2');
});
