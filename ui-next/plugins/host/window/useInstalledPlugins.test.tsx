import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { cleanup, renderHook, waitFor } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { ExtensionWindow } from './extensionWindow';
import { useInstalledPlugins } from './useInstalledPlugins';

const manager = vi.hoisted(() => ({
  ListPlugins: vi.fn(),
  LoadPlugin: vi.fn(async () => Promise.resolve()),
}));

vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  PluginManager: manager,
}));

const host = {
  listen: () => () => undefined,
  inventory: async <T,>(read: () => Promise<T>) => read(),
} as unknown as ExtensionWindow;

const plugin = (id: string, over: Record<string, unknown> = {}) => ({
  id,
  origin: 'builtin',
  enabled: true,
  phase: 'Installed',
  metadata: { name: id, capabilities: ['signals', 'ui'] },
  ...over,
});

afterEach(cleanup);

describe('the built-in plugins of the inventory', () => {
  // A built-in has no bundle that would ask for its backend: until a window asks, it serves nothing, and no page lists what it serves.
  it('has the backend started of each one that is on and not started, and of no other plugin', async () => {
    manager.ListPlugins.mockResolvedValue([
      plugin('idle'),
      plugin('off', { enabled: false }),
      plugin('running', { phase: 'Running' }),
      plugin('failed', { phase: 'Failed' }),
      plugin('installed-by-a-person', { origin: 'external' }),
    ]);
    const client = new QueryClient();
    const view = renderHook(() => useInstalledPlugins(host), {
      wrapper: ({ children }: { children: ReactNode }) => (
        <QueryClientProvider client={client}>{children}</QueryClientProvider>
      ),
    });
    await waitFor(() => {
      expect(view.result.current.state).toBe('ready');
    });
    expect(manager.LoadPlugin.mock.calls).toEqual([['idle', null]]);
  });
});
