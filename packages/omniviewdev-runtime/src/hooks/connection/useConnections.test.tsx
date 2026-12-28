import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, renderHook, waitFor } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type * as WailsRuntime from '@wailsio/runtime';
import { Connection } from '../../bindings/github.com/omniviewdev/plugin-sdk/pkg/types/models';

const host = vi.hoisted(() => ({
  list: vi.fn(),
  listeners: new Map<string, Set<(event: { data: unknown }) => void>>(),
  subscribed: 0,
}));
vi.mock('../../resource/v2/client', () => ({ ListConnections: host.list }));
vi.mock('../../activity/context', () => ({ useNotifications: () => ({ notify: vi.fn() }) }));
vi.mock('@wailsio/runtime', async (importOriginal) => {
  const actual = await importOriginal<typeof WailsRuntime>();
  return {
    ...actual,
    Events: {
      ...actual.Events,
      On: (name: string, listener: (event: { data: unknown }) => void) => {
        host.subscribed += 1;
        host.listeners.set(name, (host.listeners.get(name) ?? new Set()).add(listener));
        return () => host.listeners.get(name)?.delete(listener);
      },
    },
  };
});
import { useConnections } from './useConnections';

const SYNC = 'cloud/connection/sync';
const named = (name: string) => [Connection.createFrom({ id: 'north-57a082bd74', name })];
/** What the host tells every window when a connection is renamed: the plugin's list, as a window reads it. */
const told = async (list: Connection[]) => {
  await act(async () => {
    for (const listener of [...(host.listeners.get(SYNC) ?? [])]) listener({ data: list });
  });
};

/** A window of the app: its own query client, which every page of it reads through. */
const windowOf =
  (own: QueryClient) =>
  ({ children }: { readonly children: ReactNode }) => (
    <QueryClientProvider client={own}>{children}</QueryClientProvider>
  );
let client: QueryClient;
let wrapper: (props: { readonly children: ReactNode }) => ReactNode;
const said = (data: readonly Connection[] | undefined) =>
  data?.map((connection) => connection.name);
const following = () => host.listeners.get(SYNC)?.size ?? 0;

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  wrapper = windowOf(client);
  host.list.mockReset().mockResolvedValue(named('north'));
  host.listeners.clear();
  host.subscribed = 0;
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('the connections a plugin page reads', () => {
  it('say the name the host gave a connection when the page is shown again, though the host told it while the page was not drawn', async () => {
    // The shell keeps a page alive and hidden, with none of its effects running: a rename told then must be in what the page reads when it is shown again.
    const hidden = renderHook(() => useConnections({ plugin: 'cloud' }), { wrapper });
    await waitFor(() => expect(said(hidden.result.current.connections.data)).toEqual(['north']));
    hidden.unmount();

    await told(named('North prod'));

    const shown = renderHook(() => useConnections({ plugin: 'cloud' }), { wrapper });
    expect(said(shown.result.current.connections.data)).toEqual(['North prod']);
    expect(host.list).toHaveBeenCalledTimes(1);
  });

  it('say the name the host told while the list was being read, and not the older answer of that read when it comes', async () => {
    const older = Promise.withResolvers<Connection[]>();
    host.list.mockReturnValueOnce(older.promise);
    const page = renderHook(() => useConnections({ plugin: 'cloud' }), { wrapper });
    await waitFor(() => expect(host.list).toHaveBeenCalledTimes(1));

    await told(named('North prod'));
    act(() => {
      older.resolve(named('north'));
    });
    await waitFor(() => expect(page.result.current.connections.fetchStatus).toBe('idle'));

    expect(said(page.result.current.connections.data)).toEqual(['North prod']);
  });

  it('follow the host once for each plugin of a window, however many pages read them, and again for another window', async () => {
    const first = renderHook(
      () => [useConnections({ plugin: 'cloud' }), useConnections({ plugin: 'cloud' })],
      { wrapper },
    );
    await waitFor(() => expect(first.result.current[0].connections.data).toBeDefined());
    first.unmount();
    const second = renderHook(() => useConnections({ plugin: 'cloud' }), { wrapper });
    await waitFor(() => expect(said(second.result.current.connections.data)).toEqual(['north']));
    expect(host.subscribed).toBe(1);

    const elsewhere = renderHook(() => useConnections({ plugin: 'cloud' }), {
      wrapper: windowOf(new QueryClient()),
    });
    await waitFor(() => expect(said(elsewhere.result.current.connections.data)).toEqual(['north']));
    expect(host.subscribed).toBe(2);
    await told(named('North prod'));
    await waitFor(() =>
      expect(said(elsewhere.result.current.connections.data)).toEqual(['North prod']),
    );
  });

  it('let go of the host when the client drops the list, and follow again when a page reads it again', async () => {
    const page = renderHook(() => useConnections({ plugin: 'cloud' }), { wrapper });
    await waitFor(() => expect(said(page.result.current.connections.data)).toEqual(['north']));
    page.unmount();
    expect(following()).toBe(1);

    client.removeQueries({ queryKey: ['cloud', 'connection', 'list'] });
    expect(following()).toBe(0);

    const again = renderHook(() => useConnections({ plugin: 'cloud' }), { wrapper });
    await waitFor(() => expect(said(again.result.current.connections.data)).toEqual(['north']));
    expect(following()).toBe(1);
    expect(host.subscribed).toBe(2);
  });
});
