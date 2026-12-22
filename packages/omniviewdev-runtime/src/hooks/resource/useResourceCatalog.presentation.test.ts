import React from 'react';
import { act, cleanup, renderHook } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { waitFor } from '../../../tests/waitFor';
import { useResourceTypes } from './useResourceTypes';

const native = vi.hoisted(() => ({
  catalog: vi.fn(),
  listeners: new Map<string, (event: { data: unknown }) => void>(),
  link: (_state: 'up' | 'down' | 'unknown') => undefined as void,
}));
vi.mock('../../eventsReconnect', () => ({
  observeEventsLink: (listener: (state: 'up' | 'down' | 'unknown') => void) => {
    native.link = listener;
    listener('unknown');
    return () => undefined;
  },
}));
vi.mock('@wailsio/runtime', () => ({
  Events: {
    On: (name: string, listener: (event: { data: unknown }) => void) => {
      native.listeners.set(name, listener);
      return () => native.listeners.delete(name);
    },
  },
}));
vi.mock('../../resource/v2/client', () => ({ Catalog: native.catalog }));
vi.mock('../useResolvedPluginId', () => ({ useResolvedPluginId: (id?: string) => id ?? 'provider' }));
vi.mock('../connection/useConnectionReadiness', () => ({ useConnectionReadiness: () => ({ phase: 'connected' }) }));
vi.mock('../../connection/connectionReadiness', () => ({
  getConnectionReadinessGeneration: () => 1,
  isConnectionReadinessCurrent: () => true,
  connectionReadinessStore: () => ({ subscribe: () => () => undefined }),
}));

const status = { statusRoles: { Ready: 'healthy' }, group: 'mine' };
const hinted = { columns: [{ id: 'size', title: 'Size', path: ['spec', 'size'], cell: 'number', priority: 0 }], statusField: ['status', 'phase'], ...status };
const answer = (presentation: unknown) => ({ revision: 'r1', types: [{ type: 'widgets', presentation }, { type: 'gadgets', presentation: hinted }] });

const route = { connection: 'c1' };
const signal = (change: Record<string, unknown>) => act(async () => {
  native.listeners.get('resource/catalog/presentation')?.({ data: { pluginId: 'provider', connectionId: 'c1', ...change } });
});

let client: QueryClient;
const wrapper = ({ children }: { children: React.ReactNode }) => React.createElement(QueryClientProvider, { client }, children);
const mount = () => renderHook(() => useResourceTypes({ route }).resourceTypes, { wrapper });

beforeEach(() => {
  client = new QueryClient();
  native.catalog.mockReset();
});
afterEach(() => {
  cleanup();
  client.clear();
});

describe('a signal about the presentation of a catalog', () => {
  it('drops the hints that name values at once when they are withdrawn, and reads the catalog again', async () => {
    const reread = Promise.withResolvers<unknown>();
    native.catalog.mockResolvedValueOnce(answer(hinted)).mockReturnValueOnce(reread.promise);
    const screen = mount();
    await waitFor(() => expect(screen.result.current.data?.[0]?.presentation).toEqual(hinted));

    await signal({ type: 'widgets', withdrawn: true });

    await waitFor(() => expect(screen.result.current.data?.[0]?.presentation).toEqual(status));
    expect(screen.result.current.data?.[1]?.presentation).toEqual(hinted);
    expect(native.catalog).toHaveBeenCalledTimes(2);
    await act(async () => reread.resolve(answer(status)));
  });

  it('drops them from a catalog that no screen is showing, for every type when it names none', async () => {
    native.catalog.mockResolvedValueOnce(answer(hinted)).mockReturnValue(Promise.withResolvers<unknown>().promise);
    const first = mount();
    await waitFor(() => expect(first.result.current.data).toBeDefined());
    first.unmount();

    await signal({ withdrawn: true });

    const next = mount();
    expect(next.result.current.data?.map((type) => type.presentation)).toEqual([status, status]);
  });

  it('leaves a screen as it is when there is only more to show, and reads it on the next visit', async () => {
    native.catalog.mockResolvedValueOnce(answer(status)).mockResolvedValue(answer(hinted));
    const first = mount();
    await waitFor(() => expect(first.result.current.data?.[0]?.presentation).toEqual(status));

    await signal({ type: 'widgets', withdrawn: false });
    expect(native.catalog).toHaveBeenCalledTimes(1);
    first.unmount();

    const next = mount();
    await waitFor(() => expect(next.result.current.data?.[0]?.presentation).toEqual(hinted));
  });

  it('reads every catalog again for a signal that names none, which is what a page of a browser is told', async () => {
    native.catalog.mockResolvedValueOnce(answer(hinted)).mockReturnValue(Promise.withResolvers<unknown>().promise);
    const screen = mount();
    await waitFor(() => expect(screen.result.current.data?.[0]?.presentation).toEqual(hinted));

    await signal({ pluginId: '', connectionId: '', withdrawn: true });

    await waitFor(() => expect(screen.result.current.data?.map((type) => type.presentation)).toEqual([status, status]));
    expect(native.catalog).toHaveBeenCalledTimes(2);
  });

  it('drops the hints when the events connection goes, and reads the catalog again when it comes back', async () => {
    native.catalog.mockResolvedValueOnce(answer(hinted)).mockResolvedValue(answer(status));
    const screen = mount();
    await waitFor(() => expect(screen.result.current.data?.[0]?.presentation).toEqual(hinted));

    // What the host withdraws while the connection is down is told to nobody.
    await act(async () => native.link('down'));
    await waitFor(() => expect(screen.result.current.data?.map((type) => type.presentation)).toEqual([status, status]));
    expect(native.catalog).toHaveBeenCalledTimes(1);

    await act(async () => native.link('up'));
    await waitFor(() => expect(screen.result.current.data?.[1]?.presentation).toEqual(hinted));
    expect(screen.result.current.data?.[0]?.presentation).toEqual(status);
    expect(native.catalog).toHaveBeenCalledTimes(2);
  });

  it('keeps an answer that was still on its way from restoring what was withdrawn', async () => {
    const late = Promise.withResolvers<unknown>();
    native.catalog.mockReturnValueOnce(late.promise).mockResolvedValue(answer(status));
    const screen = mount();
    await waitFor(() => expect(native.catalog).toHaveBeenCalledTimes(1));

    await signal({ type: 'widgets', withdrawn: true });
    await waitFor(() => expect(screen.result.current.data?.[0]?.presentation).toEqual(status));
    await act(async () => late.resolve(answer(hinted)));

    expect(screen.result.current.data?.[0]?.presentation).toEqual(status);
  });
});
