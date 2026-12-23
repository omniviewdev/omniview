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

const asked = vi.hoisted(() => ({ calls: [] as unknown[][], released: [] as unknown[][], answer: 'no', refuse: false }));
vi.mock('../../../packages/omniviewdev-runtime/src/resource/v2/labels', () => ({
  LabelAnswers: async (...args: unknown[]) => {
    asked.calls.push(args);
    if (asked.refuse) {
      throw new Error('refused');
    }

    return (args[4] as unknown[]).map(() => asked.answer);
  },
  LabelRelease: async (...args: unknown[]) => {
    asked.released.push(args);
  },
}));
const setServed = vi.hoisted(() => vi.fn());
vi.mock('./servedNeeds', () => ({
  servedNeeds: (authority: { needs: string }) => authority.needs,
  setServed: (_: unknown, key: string, catalog: unknown) => {
    setServed(key, catalog);
  },
}));

describe('the labels that conditions ask about', () => {
  it('asks a resource once for all its tests, again when told they changed, and releases it', async () => {
    host.connected = true;
    const asking = (needs: string) => ({ needs, subscribeSlots: () => () => undefined }) as unknown as ExtensionAuthority;
    const lines = [JSON.stringify(['owner', 'c1', 'one', 'app', null]), JSON.stringify(['owner', 'c1', 'one', 'tier', 'web'])];
    const client = new QueryClient();
    const shown = render(<QueryClientProvider client={client}><ServesFollowers authority={asking(lines.join('\n'))} /></QueryClientProvider>);
    await waitFor(() => {
      expect(setServed).toHaveBeenLastCalledWith(lines[1], false);
    });
    const number = asked.calls.at(-1)![3];
    expect(asked.calls.at(-1)).toEqual(['owner', 'c1', 'one', number, [{ label: 'app' }, { label: 'tier', equals: 'web' }]]);
    const before = asked.calls.length;

    const tell = (key: string) => {
      act(() => {
        host.told.get('resource/labels/changed')!({ data: { pluginId: 'owner', connectionId: 'c1', key } });
      });
    };

    asked.answer = 'yes';
    tell('two');
    expect(asked.calls).toHaveLength(before);
    tell('one');
    await waitFor(() => {
      expect(setServed).toHaveBeenLastCalledWith(lines[1], true);
    });

    // A refused ask is made once more, and then nothing is known: an old answer is not kept.
    asked.refuse = true;
    const logged = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const asksBefore = asked.calls.length;
    tell('one');
    await waitFor(() => {
      expect(setServed).toHaveBeenLastCalledWith(lines[1], null);
    });
    expect(asked.calls).toHaveLength(asksBefore + 2);
    logged.mockRestore();
    asked.refuse = false;

    const last = asked.calls.at(-1)![3];
    shown.unmount();
    expect(asked.released.at(-1)).toEqual(['owner', 'c1', 'one', last]);
    expect(setServed).toHaveBeenLastCalledWith(lines[1], undefined);
  });

  it('takes back what it was answered when the connection ends, and asks of no connection that is not open', async () => {
    host.connected = true;
    asked.answer = 'yes';
    const asking = (needs: string) => ({ needs, subscribeSlots: () => () => undefined }) as unknown as ExtensionAuthority;
    const line = JSON.stringify(['owner', 'c1', 'one', 'app', null]);
    const client = new QueryClient();
    const view = () => <QueryClientProvider client={client}><ServesFollowers authority={asking(line)} /></QueryClientProvider>;
    const shown = render(view());
    await waitFor(() => {
      expect(setServed).toHaveBeenLastCalledWith(line, true);
    });
    const made = asked.calls.length;
    host.connected = false;
    shown.rerender(view());
    await waitFor(() => {
      expect(setServed).toHaveBeenLastCalledWith(line, undefined);
    });
    expect(asked.calls).toHaveLength(made);
    host.connected = true;
    shown.unmount();
  });
});

describe('the catalogs that conditions ask about', () => {
  it('reads one catalog for a connection, reads it again when told another revision, and reads none that is not open', async () => {
    host.reads.length = 0;
    host.connected = true;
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
