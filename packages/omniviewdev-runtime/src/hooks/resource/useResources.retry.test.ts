import React from 'react';
import { act, cleanup, fireEvent, render, renderHook, screen, waitFor, within } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { PanelVisibility } from '../../context/visibility/PanelVisibilityContext';
import { parseAppError } from '../../errors/parseAppError';
import { resourceQueryKeys } from '../../resourceQueryKeys';
import type { OpenRequest } from '../../viewdata/client';
import { VIEW_LINGER_MS } from '../../viewdata/limits';
import { useResources } from './useResources';
import type { HostEnumerateRequest, HostRecord, HostSourceStatus, ViewDataBatch, ViewDataEvent, ViewDataOpened, ViewDataRecord, ResourceView } from '../../resource/v2/host';
import { jsonToValue, valueToJSONText } from '../../resource/v2/value';

const native = vi.hoisted(() => ({
  enumerate: vi.fn(), open: vi.fn<(request: OpenRequest) => Promise<ViewDataOpened>>(),
  sync: vi.fn(), refresh: vi.fn(), visible: vi.fn(), close: vi.fn(), on: vi.fn(),
}));
vi.mock('@wailsio/runtime', async importOriginal => {
  const actual = await importOriginal<typeof import('@wailsio/runtime')>();
  return { ...actual, Events: { ...actual.Events, On: native.on } };
});
vi.mock('../../resource/v2/client', () => ({ Enumerate: native.enumerate }));
vi.mock('../../viewdata/client', () => ({ Open: native.open, Sync: native.sync, Refresh: native.refresh, Visible: native.visible, Close: native.close }));
vi.mock('../useResolvedPluginId', () => ({ useResolvedPluginId: (id?: string) => id ?? 'provider' }));
vi.mock('../connection/useConnectionReadiness', () => ({
  useConnectionReadiness: () => ({ phase: 'connected' }),
}));
vi.mock('../../connection/connectionReadiness', () => ({
  getConnectionReadinessGeneration: () => 1,
  isConnectionReadinessCurrent: (_plugin: string, _connection: string, generation: number) => generation === 1,
  connectionReadinessStore: () => ({ subscribe: () => () => {} }),
}));

const request: HostEnumerateRequest = {
  targetId: 'target',
  request: {
    target: {
      route: { connection: 'c' }, provider: 'provider', authority: 'authority',
      type: 'items', scope: [], representation: 'raw',
    },
    pageSize: 1,
  },
};
const collectionKey = [...resourceQueryKeys.all('provider'), 'collection', {
  targetId: request.targetId, target: request.request.target, updates: 'ifSupported',
}, 1];
const scopedRequest: HostEnumerateRequest = {
  ...request,
  request: { ...request.request, target: { ...request.request.target, scope: [{ dimension: 'namespace', match: 'oneOf', values: ['other'] }] } },
};
const body = { metadata: { name: 'recovered-item' }, spec: { value: 'full-body' }, status: { phase: 'Ready' } };
const following: HostSourceStatus = {
  state: 'following', mode: 'snapshotAndUpdates', continuity: 'bestEffort', count: { kind: 'exact', value: '1' },
  coverage: { enumeration: 'exhausted', consistency: 'bestEffort', limitations: [] },
};
const accessFailure = (code: string) => ({
  ...following, state: 'failed' as const, count: { kind: 'unknown' as const }, coverage: undefined,
  error: { code, title: 'Denied', message: 'Access refused' },
});
const bodyText = JSON.stringify(body);
const opened: ViewDataOpened = {
  viewId: 'view', mode: 'snapshotAndUpdates', pullCursor: 'cursor', target: request.request.target, targetId: request.targetId,
};
const wireRow: ViewDataRecord = {
  key: 'record-one', addressKey: 'address-one',
  record: {
    reference: { address: { provider: 'provider', authority: 'authority', type: 'items', scope: [], id: 'one' } },
    body: jsonToValue(body),
    representation: { id: 'raw', revision: 'r' },
    coverage: { kind: 'complete', paths: [] },
    sourceRevision: 'native-revision-1',
  },
};
const row: HostRecord = { ...wireRow, targetId: request.targetId, route: request.request.target.route };

function Collection({ name = 'Collection' }: { name?: string }) {
  const { resources, acquired, source } = useResources({ pluginID: 'provider', request, collection: true });
  const [retryError, setRetryError] = React.useState('');
  const error = retryError || resources.error?.message;
  return React.createElement('section', { 'aria-label': name },
    error ? React.createElement('p', { role: 'alert' }, error) : null,
    source ? React.createElement('p', { role: 'status' }, source.state) : null,
    React.createElement('button', {
      type: 'button',
      onClick: () => {
        setRetryError('');
        void resources.refetch().catch((reason: unknown) => {
          setRetryError(reason instanceof Error ? reason.message : String(reason));
        });
      },
    }, 'Retry'),
    React.createElement('ul', { 'aria-label': 'Resources' },
      acquired?.page.records.map(record => React.createElement('li', { key: record.key }, valueToJSONText(record.record.body))),
    ),
  );
}

let client: QueryClient;
type NativeViewEvent = ViewDataEvent & { viewSyncFailed?: true };
let hear: (event: { data: ViewDataBatch }) => void;
/** One event of a view, told to the window as the host tells it: in a batch. */
const emit = ({ data }: { data: NativeViewEvent }) => {
  const event = data.kind === 'snapshotEnd' ? { route: opened.target.route, targetId: opened.targetId, ...data } : data;
  hear({ data: { events: [event] } });
};
beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  vi.clearAllMocks();
  client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  native.open.mockResolvedValue(opened);
  native.on.mockImplementation((_topic: string, listener: typeof hear) => {
    hear = listener;
    return () => {};
  });
  native.sync.mockImplementation(async (viewId: string) => {
    emit({ data: { viewId, viewGeneration: 'generation-1', sequence: '1', kind: 'snapshot', records: [wireRow] } });
    emit({ data: {
      viewId, viewGeneration: 'generation-1', sequence: '2', kind: 'snapshotEnd',
      status: following,
    } });
  });
  native.refresh.mockResolvedValue(undefined);
  native.visible.mockResolvedValue(undefined);
  native.close.mockResolvedValue(undefined);
});
afterEach(async () => {
  cleanup();
  client.clear();
  // A released view lingers. Closing every one here keeps the next test from reusing it.
  await vi.advanceTimersByTimeAsync(VIEW_LINGER_MS + 1);
  vi.useRealTimers();
});

it.each([
  { scenario: 'initial open succeeds', failFirstOpen: false },
  { scenario: 'explicit Retry follows an initial open failure', failFirstOpen: true },
])('renders accepted complete data when $scenario', async ({ failFirstOpen }) => {
  if (failFirstOpen) native.open.mockRejectedValueOnce(new Error('Source open failed'));
  render(React.createElement(QueryClientProvider, { client }, React.createElement(Collection)));

  if (failFirstOpen) {
    expect((await screen.findByRole('alert')).textContent).toBe('Source open failed');
    expect(screen.queryByRole('listitem')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
  }

  expect((await screen.findByRole('listitem')).textContent).toBe(bodyText);
  expect(screen.queryByRole('alert')).toBeNull();
});

it.each([
  { state: 'failed', query: 'invalidated' },
  { state: 'closed', query: 'errored' },
] as const)('retires the cached receipt for a $state source after the query is $query', async ({ state, query }) => {
  const wrapper = ({ children }: { children: React.ReactNode }) => React.createElement(QueryClientProvider, { client }, children);
  const { result } = renderHook(() => useResources({ pluginID: 'provider', request, collection: true }), { wrapper });
  await waitFor(() => expect(result.current.view?.readableGeneration).toBe('generation-1'));
  const held = result.current.acquired!.page;

  await act(async () => {
    if (query === 'invalidated') {
      await client.invalidateQueries({ queryKey: collectionKey, exact: true, refetchType: 'none' });
    }
    const boundary = { viewId: 'view', viewGeneration: 'generation-1', sequence: '3' };
    if (state === 'failed') {
      emit({ data: { ...boundary, kind: 'status', status: {
        ...following, state, error: { code: 'UNAVAILABLE', title: 'Unavailable', message: 'Source unavailable' },
      } } });
    } else {
      emit({ data: { ...boundary, kind: 'reset', reset: { reason: 'closed', message: 'Source closed' } } });
    }
    if (query === 'errored') {
      // A query fetch (not explicit Retry) can discover closure before the source notifies its listeners.
      await client.refetchQueries({ queryKey: collectionKey, exact: true });
      expect(client.getQueryState(collectionKey)?.status).toBe('error');
    }
  });

  await waitFor(() => {
    expect(result.current.source?.state).toBe(state);
    expect(result.current.view?.readableGeneration).toBeUndefined();
  });
  expect(result.current.view?.viewGeneration).toBe('generation-1');
  expect(result.current.acquired?.page.records).toBe(held.records);
  expect(result.current.view?.count).toEqual(held.view?.count);
  expect(result.current.resources.isError).toBe(query === 'errored');
  const cached = client.getQueryState<ResourceView>(collectionKey);
  expect(cached?.data?.records).toBe(held.records);
  expect(cached?.data?.view?.readableGeneration).toBeUndefined();
  expect(cached?.isInvalidated).toBe(true);
});

it.each(['FORBIDDEN', 'PERMISSION_DENIED', 'UNAUTHORIZED', 'GRANT_DENIED', 'DELEGATION_NOT_ACTIVE'])(
  'retires the published rows and count after %s', async (code) => {
    const wrapper = ({ children }: { children: React.ReactNode }) => React.createElement(QueryClientProvider, { client }, children);
    const { result } = renderHook(() => useResources({ pluginID: 'provider', request, collection: true }), { wrapper });
    await waitFor(() => expect(result.current.acquired?.page.records).toEqual([row]));
    expect(result.current.view?.count).toEqual(following.count);
    expect(result.current.view?.coverage).toEqual(following.coverage);

    // Reset first so the receipt can be gone by the time the failed boundary arrives.
    act(() => emit({ data: {
      viewId: 'view', viewGeneration: 'generation-1', sequence: '3', kind: 'reset',
      reset: { reason: 'sourceReset', message: 'Source reset' },
    } }));
    await waitFor(() => expect(result.current.view?.readableGeneration).toBeUndefined());
    expect(result.current.acquired?.page.records).toEqual([row]);
    act(() => emit({ data: {
      viewId: 'view', viewGeneration: 'denied', sequence: '1', kind: 'snapshotEnd', status: accessFailure(code),
    } }));

    const codeForDisplay = code === 'UNAUTHORIZED' ? code : 'FORBIDDEN';
    await waitFor(() => expect(result.current.source?.error?.code).toBe(codeForDisplay));
    expect(result.current.resources.isError).toBe(true);
    expect(parseAppError(result.current.resources.error)).toMatchObject({
      code: codeForDisplay, status: code === 'UNAUTHORIZED' ? 401 : 403,
    });
    expect(result.current.source?.count).toEqual({ kind: 'unknown' });
    expect(result.current.source?.coverage).toBeUndefined();
    const cached = client.getQueryData<ResourceView>(collectionKey);
    for (const page of [result.current.resources.data, result.current.acquired?.page, cached]) {
      expect(page?.records).toEqual([]);
      expect(page?.sourcePage.count).toEqual({ kind: 'unknown' });
    }
    for (const view of [result.current.view, cached?.view]) {
      expect(view?.count).toEqual({ kind: 'unknown' });
      expect(view?.coverage).toBeUndefined();
      expect(view?.readableGeneration).toBeUndefined();
    }
  },
);

it('shares one collection across page hints and retires it without revoking other scopes or modes', async () => {
  const wrapper = ({ children }: { children: React.ReactNode }) => React.createElement(QueryClientProvider, { client }, children);
  const useCollection = (input = request, live = true) => useResources({ pluginID: 'provider', request: input, collection: true, live });
  const first = renderHook(() => useCollection(), { wrapper });
  await waitFor(() => expect(first.result.current.acquired?.page.records).toEqual([row]));
  const publishShared = emit;
  const alias = { ...request, request: { ...request.request, cursor: 'next', pageSize: 2 } };
  const second = renderHook(() => useCollection(alias), { wrapper });
  await waitFor(() => expect(second.result.current.acquired?.request).toBe(alias));
  expect(first.result.current.acquired?.request).toBe(request);
  expect(first.result.current.resources.data).toBe(second.result.current.resources.data);
  expect(native.open).toHaveBeenCalledTimes(1);

  // The window tells its views apart by id, as the host issues them: one each.
  native.open.mockResolvedValueOnce({ ...opened, viewId: 'scoped-view', pullCursor: 'scoped-cursor', target: scopedRequest.request.target });
  const scoped = renderHook(() => useCollection(scopedRequest), { wrapper });
  await waitFor(() => expect(scoped.result.current.acquired?.page.records).toEqual([row]));
  native.open.mockResolvedValueOnce({ ...opened, viewId: 'finite-view', mode: 'snapshot', pullCursor: 'finite-cursor' });
  native.sync.mockImplementationOnce(async () => {
    emit({ data: { viewId: 'finite-view', viewGeneration: 'finite', sequence: '1', kind: 'snapshot', records: [wireRow] } });
    emit({ data: {
      viewId: 'finite-view', viewGeneration: 'finite', sequence: '2', kind: 'snapshotEnd',
      status: { ...following, mode: 'snapshot', state: 'finished' },
    } });
  });
  const finite = renderHook(() => useCollection(request, false), { wrapper });
  await waitFor(() => expect(finite.result.current.acquired?.page.records).toEqual([row]));
  expect(native.open).toHaveBeenCalledTimes(3);

  await act(async () => {
    publishShared({ data: {
      viewId: 'view', viewGeneration: 'generation-1', sequence: '3', kind: 'changes', upserts: [{ ...wireRow, key: 'queued' }],
    } });
    publishShared({ data: {
      viewId: 'view', viewGeneration: 'generation-1', sequence: '4', kind: 'reset',
      reset: { reason: 'sourceReset', message: 'Source reset' },
    } });
    publishShared({ data: {
      viewId: 'view', viewGeneration: 'denied', sequence: '1', kind: 'snapshotEnd', status: accessFailure('FORBIDDEN'),
    } });
    await vi.advanceTimersByTimeAsync(20);
  });
  for (const { result } of [first, second]) {
    expect(parseAppError(result.current.resources.error).code).toBe('FORBIDDEN');
    expect(result.current.resources.data?.records).toEqual([]);
    expect(result.current.acquired?.page.records).toEqual([]);
    expect(result.current.acquired?.page.view?.count).toEqual({ kind: 'unknown' });
  }
  expect(client.getQueryData<ResourceView>(collectionKey)?.records).toEqual([]);
  expect(scoped.result.current.resources.data?.records).toEqual([row]);
  expect(finite.result.current.resources.data?.records).toEqual([row]);
});

it('remembers a denial when a later transient status arrives before refetch', async () => {
  const wrapper = ({ children }: { children: React.ReactNode }) => React.createElement(QueryClientProvider, { client }, children);
  const { result } = renderHook(() => useResources({ pluginID: 'provider', request, collection: true }), { wrapper });
  await waitFor(() => expect(result.current.acquired?.page.records).toEqual([row]));

  await act(async () => {
    emit({ data: {
      viewId: 'view', viewGeneration: 'generation-1', sequence: '3', kind: 'reset',
      reset: { reason: 'sourceReset', message: 'Source reset' },
    } });
    emit({ data: {
      viewId: 'view', viewGeneration: 'denied', sequence: '1', kind: 'snapshotEnd', status: accessFailure('FORBIDDEN'),
    } });
    emit({ data: {
      viewId: 'view', viewGeneration: 'denied', sequence: '2', kind: 'status',
      status: { ...following, state: 'failed', error: { code: 'UNAVAILABLE', title: '', message: 'Source unavailable' } },
    } });
    const refetched = await result.current.resources.refetch();
    expect(parseAppError(refetched.error).code).toBe('FORBIDDEN');
    expect(refetched.data?.records).toEqual([]);
    expect(client.getQueryData<ResourceView>(collectionKey)?.records).toEqual([]);
  });

  const recovered = { ...wireRow, key: 'recovered-row' };
  act(() => {
    emit({ data: {
      viewId: 'view', viewGeneration: 'denied', sequence: '3', kind: 'reset',
      reset: { reason: 'sourceReset', message: 'Source reset' },
    } });
    emit({ data: { viewId: 'view', viewGeneration: 'recovered', sequence: '1', kind: 'snapshot', records: [recovered] } });
    emit({ data: { viewId: 'view', viewGeneration: 'recovered', sequence: '2', kind: 'snapshotEnd', status: following } });
  });
  await waitFor(() => expect(result.current.acquired?.page.records).toEqual([{ ...row, key: recovered.key }]));
  expect(result.current.resources.isError).toBe(false);
});

it.each(['open', 'sync'] as const)('does not treat a refused %s command as a source-wide revocation', async (verb) => {
  const wrapper = ({ children }: { children: React.ReactNode }) => React.createElement(QueryClientProvider, { client }, children);
  const useCollection = (input: HostEnumerateRequest) => useResources({ pluginID: 'provider', request: input, collection: true });
  const old = renderHook(() => useCollection(request), { wrapper });
  const { result, rerender } = renderHook(useCollection, { wrapper, initialProps: request });
  await waitFor(() => expect(result.current.acquired?.page.records).toEqual([row]));
  const commandDenied = new Error(JSON.stringify({
    type: 'omniview:resource/forbidden', status: 403, code: 'FORBIDDEN', title: 'Access denied', detail: 'Access refused',
  }));
  native[verb].mockRejectedValueOnce(commandDenied);

  rerender(scopedRequest);
  await waitFor(() => expect(result.current.resources.isError).toBe(true));
  expect(parseAppError(result.current.resources.error).code).toBe('FORBIDDEN');
  expect(result.current.acquired).toBeUndefined();
  if (verb === 'sync') expect(result.current.resources.error).toBe(commandDenied);
  expect(old.result.current.resources.data?.records).toEqual([row]);
  expect(client.getQueryData<ResourceView>(collectionKey)?.records).toEqual([row]);
});

it.each([
  { outcome: 'a provider limit replay retains rows', viewSyncFailed: false },
  { outcome: 'a host delivery failure retires rows', viewSyncFailed: true },
])('$outcome before recovery', async ({ viewSyncFailed }) => {
  const wrapper = ({ children }: { children: React.ReactNode }) => React.createElement(QueryClientProvider, { client }, children);
  const { result } = renderHook(() => useResources({ pluginID: 'provider', request, collection: true }), { wrapper });
  await waitFor(() => expect(result.current.acquired?.page.records).toEqual([row]));
  const limit: HostSourceStatus = {
    ...following, state: 'failed', error: { code: 'RESOURCE_LIMIT', title: '', message: 'Source limit exceeded' },
  };
  const send = (viewGeneration: string, sequence: string, kind: ViewDataEvent['kind'], extra: Partial<NativeViewEvent>) =>
    emit({ data: { viewId: 'view', viewGeneration, sequence, kind, ...extra } });
  const reset = { reset: { reason: 'resync', message: 'Source view resynchronized' } } as const;

  act(() => {
    send('generation-1', '3', 'reset', reset);
    if (!viewSyncFailed) send('limited', '1', 'snapshot', { records: [wireRow] });
    send('limited', viewSyncFailed ? '1' : '2', 'snapshotEnd', {
      status: viewSyncFailed ? { ...limit, count: { kind: 'unknown' }, coverage: undefined, continuity: undefined } : limit,
      viewSyncFailed: viewSyncFailed ? true : undefined,
    });
  });
  await waitFor(() => expect(result.current.source?.error?.code).toBe('RESOURCE_LIMIT'));
  expect(result.current.resources.isError).toBe(viewSyncFailed);
  if (viewSyncFailed) expect(parseAppError(result.current.resources.error).code).toBe('RESOURCE_LIMIT');
  const count = viewSyncFailed ? { kind: 'unknown' } : following.count;
  const cached = client.getQueryData<ResourceView>(collectionKey);
  for (const page of [result.current.resources.data, result.current.acquired?.page, cached]) {
    expect(page?.records).toEqual(viewSyncFailed ? [] : [row]);
    expect(page?.sourcePage.count).toEqual(count);
  }
  for (const view of [result.current.view, cached?.view]) {
    expect(view?.count).toEqual(count);
    expect(view?.coverage).toEqual(viewSyncFailed ? undefined : following.coverage);
    expect(view?.readableGeneration).toBeUndefined();
  }

  const recovered = { ...wireRow, key: 'fresh-row' };
  act(() => {
    if (!viewSyncFailed) send('limited', '3', 'reset', reset);
    send('recovered', '1', 'snapshot', { records: [recovered] });
    send('recovered', '2', 'snapshotEnd', { status: following });
  });
  await waitFor(() => expect(result.current.acquired?.page.records).toEqual([{ ...row, key: recovered.key }]));
  expect(result.current.resources.isSuccess).toBe(true);
  expect(result.current.view?.readableGeneration).toBe('recovered');
});

it('retires cached membership after local sync fails, but not after a denied refresh command', async () => {
  const wrapper = ({ children }: { children: React.ReactNode }) => React.createElement(QueryClientProvider, { client }, children);
  const { result } = renderHook(() => useResources({ pluginID: 'provider', request, collection: true }), { wrapper });
  await waitFor(() => expect(result.current.acquired?.page.records).toEqual([row]));
  const commandDenied = new Error(JSON.stringify({
    type: 'omniview:resource/forbidden', status: 403, code: 'FORBIDDEN', title: 'Access denied', detail: 'Access refused',
  }));
  native.refresh.mockRejectedValueOnce(commandDenied);
  await act(async () => {
    await expect(result.current.resources.refetch()).rejects.toBe(commandDenied);
  });
  expect(result.current.acquired?.page.records).toEqual([row]);
  expect(client.getQueryData<ResourceView>(collectionKey)?.records).toEqual([row]);

  native.sync.mockRejectedValueOnce(new Error('The authority channel stopped'));
  act(() => emit({ data: { viewId: 'view', viewGeneration: 'generation-1', sequence: '4', kind: 'changes' } }));
  await waitFor(() => expect(result.current.source?.error?.code).toBe('sourceViewSyncFailed'));
  expect(result.current.resources.isError).toBe(true);
  expect(result.current.resources.data?.records).toEqual([]);
  expect(result.current.acquired?.page.records).toEqual([]);
  expect(client.getQueryData<ResourceView>(collectionKey)?.sourcePage.count).toEqual({ kind: 'unknown' });
});

it('reattaches to a lingering collection without certifying its retained replay from a healthy status alone', async () => {
  const wrapper = ({ children }: { children: React.ReactNode }) => React.createElement(QueryClientProvider, { client }, children);
  const useCollection = () => useResources({ pluginID: 'provider', request, collection: true });
  const first = renderHook(useCollection, { wrapper });
  await waitFor(() => expect(first.result.current.view?.readableGeneration).toBe('generation-1'));
  first.unmount();

  const unavailable = { ...following, state: 'failed' as const, error: { code: 'UNAVAILABLE', title: 'Unavailable', message: 'Source unavailable' } };
  const publish = (viewGeneration: string, sequence: string, kind: ViewDataEvent['kind'], fields: Partial<ViewDataEvent>) =>
    emit({ data: { viewId: 'view', viewGeneration, sequence, kind, ...fields } });
  await act(async () => {
    publish('generation-1', '3', 'status', { status: unavailable });
    publish('generation-1', '4', 'reset', { reset: { reason: 'sourceReset', message: 'Retry' } });
    publish('replay', '1', 'snapshot', { records: [wireRow] });
    publish('replay', '2', 'snapshotEnd', { status: unavailable });
    publish('replay', '3', 'status', { status: following });
    await vi.advanceTimersByTimeAsync(1);
  });

  const second = renderHook(useCollection, { wrapper });
  await waitFor(() => expect(second.result.current.source?.state).toBe('following'));
  expect(second.result.current.view?.viewGeneration).toBe('replay');
  expect(second.result.current.view?.readableGeneration).toBeUndefined();
  expect(second.result.current.resources.data?.records.map(record => record.key)).toEqual([row.key]);
  expect(native.open).toHaveBeenCalledTimes(1);

  await act(async () => {
    publish('replay', '4', 'reset', { reset: { reason: 'resync', message: 'Fresh boundary' } });
    publish('fresh', '1', 'snapshot', { records: [{ ...wireRow, key: 'fresh-row' }] });
    publish('fresh', '2', 'snapshotEnd', { status: following });
  });
  await waitFor(() => expect(second.result.current.view?.readableGeneration).toBe('fresh'));
  expect(second.result.current.resources.data?.records.map(record => record.key)).toEqual(['fresh-row']);
  second.unmount();
});

it('reattaches every mounted observer to one pending Retry, then refreshes the recovered view', async () => {
  const pending = Promise.withResolvers<ViewDataOpened>();
  native.open.mockRejectedValueOnce(new Error('Source open failed')).mockReturnValueOnce(pending.promise);
  const mounted = render(React.createElement(QueryClientProvider, { client },
    React.createElement(React.Fragment, null,
      React.createElement(Collection, { key: 'first', name: 'First' }),
      null,
    ),
  ));
  const first = within(screen.getByRole('region', { name: 'First' }));
  expect((await first.findByRole('alert')).textContent).toBe('Source open failed');

  mounted.rerender(React.createElement(QueryClientProvider, { client },
    React.createElement(React.Fragment, null,
      React.createElement(Collection, { key: 'first', name: 'First' }),
      React.createElement(Collection, { key: 'second', name: 'Second' }),
    ),
  ));
  const second = within(screen.getByRole('region', { name: 'Second' }));
  expect((await second.findByRole('alert')).textContent).toBe('Source open failed');
  await act(async () => {});
  expect(native.open).toHaveBeenCalledTimes(1);

  fireEvent.click(first.getByRole('button', { name: 'Retry' }));
  fireEvent.click(second.getByRole('button', { name: 'Retry' }));
  expect(native.open).toHaveBeenCalledTimes(2);
  expect(first.queryByRole('listitem')).toBeNull();
  expect(second.queryByRole('listitem')).toBeNull();

  await act(async () => pending.resolve(opened));
  for (const observer of [first, second]) {
    expect((await observer.findByRole('listitem')).textContent).toBe(bodyText);
    expect(observer.getByRole('status').textContent).toBe('following');
    expect(observer.queryByRole('alert')).toBeNull();
  }
  expect(native.refresh).not.toHaveBeenCalled();

  const refreshedBody = { ...body, spec: { value: 'refreshed-full-body' } };
  native.refresh.mockImplementationOnce(async () => {
    emit({ data: {
      viewId: 'view', viewGeneration: 'generation-1', sequence: '3', kind: 'changes',
      upserts: [{ ...wireRow, record: { ...wireRow.record, body: jsonToValue(refreshedBody), sourceRevision: 'native-revision-2' } }],
    } });
  });
  fireEvent.click(first.getByRole('button', { name: 'Retry' }));
  await waitFor(() => {
    for (const observer of [first, second]) {
      expect(observer.getByRole('listitem').textContent).toBe(JSON.stringify(refreshedBody));
      expect(observer.queryByRole('alert')).toBeNull();
    }
  });
  expect(native.refresh).toHaveBeenCalledTimes(1);
  expect(native.open).toHaveBeenCalledTimes(2);
});

it('keeps a shared pending Retry alive when its initiating observer unmounts', async () => {
  const pending = Promise.withResolvers<ViewDataOpened>();
  native.open.mockRejectedValueOnce(new Error('Source open failed')).mockReturnValueOnce(pending.promise);
  const mounted = render(React.createElement(QueryClientProvider, { client },
    React.createElement(React.Fragment, null,
      React.createElement(Collection, { key: 'first', name: 'First' }),
      React.createElement(Collection, { key: 'second', name: 'Second' }),
    ),
  ));
  const first = within(screen.getByRole('region', { name: 'First' }));
  const second = within(screen.getByRole('region', { name: 'Second' }));
  for (const observer of [first, second]) {
    expect((await observer.findByRole('alert')).textContent).toBe('Source open failed');
  }
  fireEvent.click(first.getByRole('button', { name: 'Retry' }));
  expect(native.open).toHaveBeenCalledTimes(2);
  mounted.rerender(React.createElement(QueryClientProvider, { client },
    React.createElement(React.Fragment, null,
      null,
      React.createElement(Collection, { key: 'second', name: 'Second' }),
    ),
  ));
  expect(native.close).not.toHaveBeenCalled();

  await act(async () => pending.resolve(opened));
  expect((await second.findByRole('listitem')).textContent).toBe(bodyText);
  expect(second.getByRole('status').textContent).toBe('following');
  expect(second.queryByRole('alert')).toBeNull();
  expect(native.open).toHaveBeenCalledTimes(2);
  expect(native.refresh).not.toHaveBeenCalled();
  expect(native.close).not.toHaveBeenCalled();

  mounted.unmount();
  // The view the last observer released lingers for a quick return, then closes once.
  await act(async () => {});
  expect(native.close).not.toHaveBeenCalled();
  await act(async () => {
    await vi.advanceTimersByTimeAsync(VIEW_LINGER_MS);
  });
  expect(native.close).toHaveBeenCalledTimes(1);
  expect(native.close).toHaveBeenCalledWith('view');
});

it('hides a shared collection only when all mounted readers are hidden and does not show it on hidden release', async () => {
  let visible = false;
  const wrapper = ({ children }: { children: React.ReactNode }) => React.createElement(QueryClientProvider, { client },
    React.createElement(PanelVisibility, { visible }, children));
  const useCollection = () => useResources({ pluginID: 'provider', request, collection: true });
  const flush = () => act(async () => { await vi.advanceTimersByTimeAsync(0); });
  const first = renderHook(useCollection, { wrapper });
  await flush();
  expect(native.visible.mock.calls).toEqual([['view', false]]);
  const other = renderHook(useCollection, { wrapper });
  await flush();
  visible = true;
  first.rerender();
  await flush();
  expect(native.visible.mock.calls).toEqual([['view', false], ['view', true]]);
  first.unmount();
  await flush();
  other.unmount();
  await flush();
  expect(native.visible.mock.calls).toEqual([['view', false], ['view', true], ['view', false]]);
  expect(native.open).toHaveBeenCalledTimes(1);
});

it('marks a mounted collection stale on the first visible commit after a pause, until the replacement snapshot ends', async () => {
  let visible = true;
  const wrapper = ({ children }: { children: React.ReactNode }) => React.createElement(QueryClientProvider, { client },
    React.createElement(PanelVisibility, { visible }, children));
  const commits: Array<{ isLive: boolean; isSynced: boolean; acquired?: { page: ResourceView } }> = [];
  const panel = renderHook(() => {
    const value = useResources({ pluginID: 'provider', request, collection: true });
    React.useLayoutEffect(() => { commits.push(value); });
    return value;
  }, { wrapper });
  const advance = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms); });
  await advance(20);
  expect(panel.result.current.isLive).toBe(true);
  visible = false;
  panel.rerender();
  await advance(0);
  await advance(5_000);
  const sync = Promise.withResolvers<void>();
  native.open.mockResolvedValueOnce({ viewId: 'new', mode: 'snapshotAndUpdates', pullCursor: 'new-cursor', target: request.request.target });
  native.sync.mockReturnValueOnce(sync.promise);
  commits.length = 0;
  visible = true;
  panel.rerender();
  expect(commits[0]).toMatchObject({ isLive: false, isSynced: false, isSyncing: true, source: { state: 'snapshotting' } });
  expect(commits[0].acquired?.page.records).toEqual([row]);
  await advance(20);
  expect(native.visible.mock.calls).toEqual([['view', false]]);
  expect(native.sync).toHaveBeenLastCalledWith('new');
  await act(async () => {
    sync.resolve();
    emit({ data: { viewId: 'new', viewGeneration: 'g2', sequence: '1', kind: 'snapshot', records: [] } });
    await vi.advanceTimersByTimeAsync(20);
  });
  expect(commits.every(value => !value.isLive && !value.isSynced)).toBe(true);
  expect(panel.result.current.acquired?.page.records).toEqual([row]);
  await act(async () => {
    emit({ data: { viewId: 'new', viewGeneration: 'g2', sequence: '2', kind: 'snapshotEnd', status: following } });
    await vi.advanceTimersByTimeAsync(20);
  });
  expect(panel.result.current.acquired?.page.records).toEqual([]);
  expect(panel.result.current.isLive).toBe(true);
});

it('renders rows as stale on a late remount and removes them on denial, even after a query reset', async () => {
  const mounted = render(React.createElement(QueryClientProvider, { client }, React.createElement(Collection)));
  expect((await screen.findByRole('listitem')).textContent).toBe(bodyText);
  mounted.unmount();
  // The query cache does not outlive its observer, so only the view can supply the rows.
  await act(async () => {
    await vi.advanceTimersByTimeAsync(VIEW_LINGER_MS / 2);
  });
  expect(client.getQueryCache().getAll()).toHaveLength(0);

  render(React.createElement(QueryClientProvider, { client }, React.createElement(Collection)));
  expect(screen.getByRole('listitem').textContent).toBe(bodyText);
  expect(screen.getByRole('status').textContent).toBe('snapshotting');
  await act(async () => { await vi.advanceTimersByTimeAsync(20); });
  expect(screen.getByRole('status').textContent).toBe('following');
  expect(native.open).toHaveBeenCalledTimes(2);
  expect(native.sync).toHaveBeenCalledTimes(2);
  expect(native.close).toHaveBeenCalledTimes(1);

  act(() => {
    emit({ data: {
      viewId: 'view', viewGeneration: 'generation-1', sequence: '3', kind: 'reset',
      reset: { reason: 'sourceReset', message: 'Source reset' },
    } });
    emit({ data: {
      viewId: 'view', viewGeneration: 'denied', sequence: '1', kind: 'snapshotEnd', status: accessFailure('FORBIDDEN'),
    } });
  });
  await waitFor(() => expect(screen.queryByRole('listitem')).toBeNull());
  await act(async () => {
    const reset = client.resetQueries({ queryKey: collectionKey, exact: true });
    expect(client.getQueryData(collectionKey)).toBeUndefined();
    await reset;
  });
  expect(screen.queryByRole('listitem')).toBeNull();
});

it('lists no row of another authority under the label of the target the page holds: the open that the host answered for it is refused as RESET_REQUIRED and closed', async () => {
  // The page resolved its target while 'authority' served the route; the host has since resolved the binding again, for 'new-authority'.
  native.open.mockResolvedValueOnce({
    ...opened, viewId: 'stranger', pullCursor: 'stranger-cursor', target: { ...request.request.target, authority: 'new-authority' },
  });
  const wrapper = ({ children }: { children: React.ReactNode }) => React.createElement(QueryClientProvider, { client }, children);
  const { result } = renderHook(() => useResources({ pluginID: 'provider', request, collection: true }), { wrapper });
  await waitFor(() => expect(parseAppError(result.current.resources.error).code).toBe('RESET_REQUIRED'));
  expect(native.open).toHaveBeenCalledWith(expect.objectContaining({ targetId: 'target', expectedProvider: 'provider', expectedAuthority: 'authority' }));
  expect(result.current.acquired?.page.records ?? []).toEqual([]);
  expect(native.close).toHaveBeenCalledWith('stranger');
  expect(native.sync).not.toHaveBeenCalled();
});
