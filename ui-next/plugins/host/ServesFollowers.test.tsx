import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, render, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { ExtensionAuthority } from './extensionAuthority';
import ServesFollowers from './ServesFollowers';

const host = vi.hoisted(() => ({
  reads: [] as string[],
  types: ['acme:cogs/Cog'],
  revision: '1',
  connected: true,
  told: new Map<string, (event: { data: unknown }) => void>(),
}));
vi.mock('@wailsio/runtime', async (original) => ({
  ...await original<Record<string, unknown>>(),
  Events: {
    On: (name: string, listener: (event: { data: unknown }) => void) => {
      host.told.set(name, listener);
      return () => undefined;
    },
    Emit: () => undefined,
  },
}));
vi.mock('../../../packages/omniviewdev-runtime/src/resource/v2/client', async (original) => ({
  ...await original<Record<string, unknown>>(),
  Catalog: async (plugin: string, request: { route: { connection: string } }) => {
    host.reads.push(`${plugin}/${request.route.connection}`);
    return { provider: 'acme', revision: host.revision, coverage: { kind: 'complete' }, types: host.types.map((type) => ({ type })) };
  },
}));
vi.mock('../../../packages/omniviewdev-runtime/src/hooks/connection/useConnectionReadiness', () => ({
  useConnectionReadiness: () => ({ phase: host.connected ? 'connected' : 'disconnected' }),
}));
vi.mock('../../../packages/omniviewdev-runtime/src/hooks/resource/useConnectionGeneration', () => ({ useConnectionGeneration: () => 1 }));
vi.mock('../../../packages/omniviewdev-runtime/src/hooks/resource/useConnectionQueryGuard', () => ({
  useConnectionQueryGuard: () => (_key: unknown, _signal: unknown, read: () => unknown) => read(),
}));

const setServed = vi.hoisted(() => vi.fn());
vi.mock('./servedNeeds', () => ({
  servedNeeds: (authority: { needs: string }) => authority.needs,
  setServed: (_: unknown, key: string, catalog: unknown) => {
    setServed(key, catalog);
  },
}));

describe('the catalogs that conditions ask about', () => {
  it('reads one catalog for a connection, reads it again when told another revision, and reads none that is not open', async () => {
    const asking = (needs: string) => ({ needs, subscribeSlots: () => () => undefined }) as unknown as ExtensionAuthority;
    const client = new QueryClient();
    const key = JSON.stringify(['owner', 'c1']);
    const shown = render(<QueryClientProvider client={client}><ServesFollowers authority={asking(key)} /></QueryClientProvider>);
    await waitFor(() => {
      expect(setServed).toHaveBeenLastCalledWith(key, { provider: 'acme', types: ['acme:cogs/Cog'], unread: [] });
    });
    expect(host.reads).toEqual(['owner/c1']);

    host.types = ['acme:cogs/Cog', 'acme:widgets/Widget'];
    host.revision = '2';

    const tell = () => {
      act(() => {
        host.told.get('resource/catalog/revision')!({ data: { pluginId: 'owner', connectionId: 'c1', revision: '2' } });
      });
    };

    tell();
    await waitFor(() => {
      expect(setServed).toHaveBeenLastCalledWith(key, { provider: 'acme', types: host.types, unread: [] });
    });
    tell();
    expect(host.reads).toEqual(['owner/c1', 'owner/c1']);

    shown.unmount();
    expect(setServed).toHaveBeenLastCalledWith(key, undefined);

    host.connected = false;
    render(<QueryClientProvider client={new QueryClient()}><ServesFollowers authority={asking(JSON.stringify(['owner', 'c2']))} /></QueryClientProvider>);
    await act(async () => Promise.resolve());
    expect(host.reads).toHaveLength(2);
  });
});
