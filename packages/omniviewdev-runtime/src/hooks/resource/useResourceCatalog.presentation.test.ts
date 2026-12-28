import React from 'react';
import { act, cleanup, renderHook } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { waitFor } from '../../../tests/waitFor';
import type { Catalog } from '../../resource/v2/domain';
import { useResourceTypes } from './useResourceTypes';

const native = vi.hoisted(() => ({
  catalog: vi.fn(),
  type: vi.fn(),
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
vi.mock('@wailsio/runtime', async (importOriginal) => ({
  ...(await importOriginal<object>()),
  Events: {
    On: (name: string, listener: (event: { data: unknown }) => void) => {
      native.listeners.set(name, listener);
      return () => native.listeners.delete(name);
    },
  },
}));
vi.mock('../../resource/v2/client', () => ({ Catalog: native.catalog, CatalogType: native.type }));
vi.mock('../useResolvedPluginId', () => ({
  useResolvedPluginId: (id?: string) => id ?? 'provider',
}));
vi.mock('../connection/useConnectionReadiness', () => ({
  useConnectionReadiness: () => ({ phase: 'connected' }),
}));
vi.mock('../../connection/connectionReadiness', () => ({
  getConnectionReadinessGeneration: () => 1,
  isConnectionReadinessCurrent: () => true,
  connectionReadinessStore: () => ({ subscribe: () => () => undefined }),
}));

const status = { statusRoles: { Ready: 'healthy' }, group: 'mine' };
const hinted = {
  columns: [{ id: 'size', title: 'Size', path: ['spec', 'size'], cell: 'number', priority: 0 }],
  statusField: ['status', 'phase'],
  ...status,
};
const answer = (presentation: unknown) => ({
  revision: 'r1',
  types: [
    { type: 'widgets', presentation },
    { type: 'gadgets', presentation: hinted },
  ],
});

/** What the host answers of one type. */
const only = (presentation: unknown, revision = 'r1') => ({
  revision,
  types: [{ type: 'widgets', presentation }],
});

const route = { connection: 'c1' };
const signal = (change: Record<string, unknown>) =>
  act(async () => {
    native.listeners.get('resource/catalog/presentation')?.({
      data: { pluginId: 'provider', connectionId: 'c1', ...change },
    });
  });

let client: QueryClient;
const wrapper = ({ children }: { children: React.ReactNode }) =>
  React.createElement(QueryClientProvider, { client }, children);
const mount = () => renderHook(() => useResourceTypes({ route }).resourceTypes, { wrapper });

beforeEach(() => {
  client = new QueryClient();
  native.catalog.mockReset();
  native.type.mockReset();
});
afterEach(() => {
  cleanup();
  client.clear();
});

describe('a signal about the presentation of a catalog', () => {
  it('drops the hints that name values at once when they are withdrawn, and reads the type again and no other', async () => {
    const reread = Promise.withResolvers<unknown>();
    native.catalog.mockResolvedValueOnce(answer(hinted));
    native.type.mockReturnValueOnce(reread.promise);
    const screen = mount();
    await waitFor(() => expect(screen.result.current.data?.[0]?.presentation).toEqual(hinted));
    const others = screen.result.current.data?.[1];

    await signal({ type: 'widgets', withdrawn: true });

    await waitFor(() => expect(screen.result.current.data?.[0]?.presentation).toEqual(status));
    expect(native.type).toHaveBeenCalledExactlyOnceWith('provider', route, 'widgets');
    await act(async () => reread.resolve(only({ group: 'other' })));
    await waitFor(() =>
      expect(screen.result.current.data?.[0]?.presentation).toEqual({ group: 'other' }),
    );
    expect(screen.result.current.data?.[1]).toBe(others);
    expect(native.catalog).toHaveBeenCalledOnce();
  });

  it('drops them from a catalog that no screen is showing, for every type when it names none', async () => {
    native.catalog
      .mockResolvedValueOnce(answer(hinted))
      .mockReturnValue(Promise.withResolvers<unknown>().promise);
    const first = mount();
    await waitFor(() => expect(first.result.current.data).toBeDefined());
    first.unmount();

    await signal({ withdrawn: true });

    const next = mount();
    expect(next.result.current.data?.map((type) => type.presentation)).toEqual([status, status]);
  });

  it('reads the type for a screen that is up when there is more to show', async () => {
    native.catalog.mockResolvedValueOnce(answer(status));
    native.type.mockResolvedValue(only(hinted));
    const screen = mount();
    await waitFor(() => expect(screen.result.current.data?.[0]?.presentation).toEqual(status));

    await signal({ type: 'widgets', withdrawn: false });

    await waitFor(() => expect(screen.result.current.data?.[0]?.presentation).toEqual(hinted));
    expect(native.catalog).toHaveBeenCalledOnce();
  });

  it.each([
    ['is of another revision', () => native.type.mockResolvedValue(only(hinted, 'r2'))],
    ['has no such type', () => native.type.mockResolvedValue({ revision: 'r1', types: [] })],
    ['did not come', () => native.type.mockRejectedValue(new Error('offline'))],
  ])('reads the whole catalog when the answer for the type %s', async (_case, arrange) => {
    arrange();
    native.catalog
      .mockResolvedValueOnce(answer(status))
      .mockResolvedValue({ ...answer(hinted), revision: 'r2' });
    const screen = mount();
    await waitFor(() => expect(screen.result.current.data?.[0]?.presentation).toEqual(status));

    await signal({ type: 'widgets', withdrawn: false });

    await waitFor(() => expect(screen.result.current.data?.[0]?.presentation).toEqual(hinted));
    expect(native.catalog).toHaveBeenCalledTimes(2);
  });

  it.each([
    ['the type changed again', { type: 'widgets', withdrawn: true }],
    ['every hint of the connection was withdrawn', { withdrawn: true }],
  ])('takes no answer for a type that was asked for before %s', async (_case, later) => {
    const early = Promise.withResolvers<unknown>();
    native.catalog
      .mockResolvedValueOnce(answer(status))
      .mockReturnValue(Promise.withResolvers<unknown>().promise);
    native.type
      .mockReturnValueOnce(early.promise)
      .mockReturnValue(Promise.withResolvers<unknown>().promise);
    const screen = mount();
    await waitFor(() => expect(screen.result.current.data?.[0]?.presentation).toEqual(status));
    await signal({ type: 'widgets', withdrawn: false });

    await signal(later);
    await act(async () => {
      early.resolve(only(hinted));
      // Everything that the answer sets off has run by the next task.
      await new Promise((next) => setTimeout(next));
    });

    // What the cache holds, which the answer writes as it arrives: a screen is told later, on the query client's own timer.
    expect(client.getQueriesData<Catalog>({})[0]?.[1]?.types[0]?.presentation).toEqual(status);
    expect(screen.result.current.data?.[0]?.presentation).toEqual(status);
  });

  /** A screen on a catalog, and a read of one type of it that has not answered. */
  const pendingTypeRead = async () => {
    const early = Promise.withResolvers<unknown>();
    native.catalog
      .mockResolvedValueOnce(answer(status))
      .mockReturnValue(Promise.withResolvers<unknown>().promise);
    native.type
      .mockReturnValueOnce(early.promise)
      .mockReturnValue(Promise.withResolvers<unknown>().promise);
    const screen = mount();
    await waitFor(() => expect(screen.result.current.data?.[0]?.presentation).toEqual(status));
    await signal({ type: 'widgets', withdrawn: false });
    return { early, screen };
  };

  it('takes no answer for a type of a catalog that the cache has since let go', async () => {
    const { early, screen } = await pendingTypeRead();
    screen.unmount();
    client.removeQueries();

    await act(async () => early.resolve(only(hinted)));

    expect(client.getQueryCache().getAll()).toEqual([]);
  });

  it('ends the pending read of a type that is withdrawn before it waits for anything', async () => {
    const { early } = await pendingTypeRead();
    vi.spyOn(client, 'cancelQueries').mockReturnValueOnce(Promise.withResolvers<void>().promise);

    await signal({ type: 'widgets', withdrawn: true });
    await act(async () => early.resolve(only(hinted)));

    expect(client.getQueriesData<Catalog>({})[0]?.[1]?.types[0]?.presentation).toEqual(status);
  });

  it('takes no value hint of a type whose answer arrives while the events connection is down', async () => {
    const late = Promise.withResolvers<unknown>();
    native.catalog.mockResolvedValueOnce(answer(status));
    native.type.mockReturnValueOnce(late.promise);
    const screen = mount();
    await waitFor(() => expect(screen.result.current.data?.[0]?.presentation).toEqual(status));
    await signal({ type: 'widgets', withdrawn: false });

    await act(async () => native.link('down'));
    await act(async () => late.resolve(only(hinted)));

    expect(screen.result.current.data?.[0]?.presentation).toEqual(status);
  });

  it.each([
    ['names the connection', { pluginId: 'provider', connectionId: 'c1' }],
    ['names nothing, as a page of a browser is told', { pluginId: '', connectionId: '' }],
  ])(
    'reads a catalog again that was told another revision during its first read, by a signal that %s',
    async (_case, named) => {
      const first = Promise.withResolvers<unknown>();
      native.catalog
        .mockReturnValueOnce(first.promise)
        .mockResolvedValue({ ...answer(hinted), revision: 'r2' });
      const screen = mount();
      await waitFor(() => expect(native.catalog).toHaveBeenCalledOnce());

      await act(async () =>
        native.listeners.get('resource/catalog/revision')?.({
          data: { ...named, revision: named.pluginId ? 'r2' : '' },
        }),
      );
      await act(async () => first.resolve(answer(status)));

      await waitFor(() => expect(native.catalog).toHaveBeenCalledTimes(2));
      await waitFor(() => expect(screen.result.current.data?.[0]?.presentation).toEqual(hinted));
    },
  );

  it('does not take a first read that was on its way when there came to be more to show', async () => {
    const early = Promise.withResolvers<unknown>();
    native.catalog.mockReturnValueOnce(early.promise).mockResolvedValue(answer(hinted));
    const screen = mount();
    await waitFor(() => expect(native.catalog).toHaveBeenCalledTimes(1));

    await signal({ type: 'widgets', withdrawn: false });
    await act(async () => early.resolve(answer(status)));

    await waitFor(() => expect(screen.result.current.data?.[0]?.presentation).toEqual(hinted));
  });

  it('takes back the write-only places of a type with its value hints', async () => {
    const writeOnly = { paths: [[{ Kind: 'field', Name: 'code' }]] };
    const conditions = {
      statusConditions: [{ type: 'Settled', true: 'Ready' }],
      conditionsField: { path: ['status', 'conditions'], type: 'type', status: 'status' },
    };
    const known = {
      revision: 'r1',
      types: [
        { type: 'widgets', writeOnly, presentation: { ...hinted, ...conditions } },
        { type: 'gadgets', writeOnly },
      ],
    };
    native.catalog
      .mockResolvedValueOnce(known)
      .mockReturnValue(Promise.withResolvers<unknown>().promise);
    const screen = mount();
    await waitFor(() => expect(screen.result.current.data).toEqual(known.types));

    await signal({ withdrawn: true });

    await waitFor(() =>
      expect(screen.result.current.data).toEqual([
        { type: 'widgets', presentation: status },
        { type: 'gadgets' },
      ]),
    );
  });

  it('reads every catalog again for a signal that names none, which is what a page of a browser is told', async () => {
    native.catalog
      .mockResolvedValueOnce(answer(hinted))
      .mockReturnValue(Promise.withResolvers<unknown>().promise);
    const screen = mount();
    await waitFor(() => expect(screen.result.current.data?.[0]?.presentation).toEqual(hinted));

    await signal({ pluginId: '', connectionId: '', withdrawn: true });

    await waitFor(() =>
      expect(screen.result.current.data?.map((type) => type.presentation)).toEqual([
        status,
        status,
      ]),
    );
    expect(native.catalog).toHaveBeenCalledTimes(2);
  });

  it('drops the hints when the events connection goes, and reads the catalog again when it comes back', async () => {
    native.catalog.mockResolvedValueOnce(answer(hinted)).mockResolvedValue(answer(status));
    const screen = mount();
    await waitFor(() => expect(screen.result.current.data?.[0]?.presentation).toEqual(hinted));

    // What the host withdraws while the connection is down is told to nobody.
    await act(async () => native.link('down'));
    await waitFor(() =>
      expect(screen.result.current.data?.map((type) => type.presentation)).toEqual([
        status,
        status,
      ]),
    );
    expect(native.catalog).toHaveBeenCalledTimes(1);

    await act(async () => native.link('up'));
    await waitFor(() => expect(screen.result.current.data?.[1]?.presentation).toEqual(hinted));
    expect(screen.result.current.data?.[0]?.presentation).toEqual(status);
    expect(native.catalog).toHaveBeenCalledTimes(2);
  });

  it('takes no value hint from an answer that arrives while the events connection is down', async () => {
    const late = Promise.withResolvers<unknown>();
    native.catalog.mockReturnValueOnce(late.promise);
    const screen = mount();
    await waitFor(() => expect(native.catalog).toHaveBeenCalledTimes(1));

    await act(async () => native.link('down'));
    await act(async () => late.resolve(answer(hinted)));

    await waitFor(() =>
      expect(screen.result.current.data?.map((type) => type.presentation)).toEqual([
        status,
        status,
      ]),
    );
  });

  it('takes value hints again only from a read made after the events connection is back', async () => {
    const during = Promise.withResolvers<unknown>();
    const after = Promise.withResolvers<unknown>();
    native.catalog
      .mockResolvedValueOnce(answer(hinted))
      .mockResolvedValueOnce(answer(hinted))
      .mockReturnValueOnce(during.promise)
      .mockReturnValueOnce(after.promise);
    mount();
    // What the window keeps, read from the cache: a screen is told of a change a tick later.
    const shown = () =>
      (client.getQueryCache().findAll()[0]?.state.data as Catalog | undefined)?.types.map(
        (type) => type.presentation,
      );
    await waitFor(() => expect(shown()).toEqual([hinted, hinted]));

    await act(async () => native.link('down'));
    await waitFor(() => expect(shown()).toEqual([status, status]));
    // A read made while the connection is down: what the host withdrew since would be told to nobody.
    await act(async () => client.refetchQueries());
    expect(native.catalog).toHaveBeenCalledTimes(2);
    expect(shown()).toEqual([status, status]);

    // One that is still on its way when the connection is back was made under the gap too.
    await act(async () => {
      void client.refetchQueries();
    });
    await act(async () => native.link('up'));
    await act(async () => during.resolve(answer(hinted)));
    await waitFor(() => expect(native.catalog).toHaveBeenCalledTimes(4));
    expect(shown()).toEqual([status, status]);

    await act(async () => after.resolve(answer(hinted)));
    await waitFor(() => expect(shown()).toEqual([hinted, hinted]));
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
