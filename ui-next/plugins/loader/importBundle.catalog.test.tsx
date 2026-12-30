import { PluginContext, type PluginContextType } from '@omniviewdev/runtime';
import type { useResourceTypes } from '@omniviewdev/runtime/ui/v2';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { cleanup, render, waitFor } from '@testing-library/react';
import { createElement, type ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { clearBundle, importBundle } from './importBundle';

// A catalog holds the presentation of every type of a plugin, so a page reads only its own plugin's: the loader binds `useResourceTypes` to the plugin of the bundle, as it binds `callAction` and `useBinding` (`importBundle.binding.test.tsx`).
const transport = vi.hoisted(() => ({
  catalog: vi.fn(async () => ({ revision: 'r1', types: [] })),
}));
vi.mock('../../../packages/omniviewdev-runtime/src/resource/v2/client', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  Catalog: transport.catalog,
}));
vi.mock(
  '../../../packages/omniviewdev-runtime/src/hooks/connection/useConnectionReadiness',
  () => ({ useConnectionReadiness: () => ({ phase: 'connected' }) }),
);
vi.mock('../../../packages/omniviewdev-runtime/src/hooks/resource/useConnectionGeneration', () => ({
  useConnectionGeneration: () => 1,
}));
vi.mock('../../../packages/omniviewdev-runtime/src/hooks/resource/useConnectionQueryGuard', () => ({
  useConnectionQueryGuard:
    () => async (_key: unknown, _signal: unknown, operation: () => unknown) =>
      operation(),
}));

const BUNDLE =
  'System.register(["@omniviewdev/runtime/ui/v2"],function(e){return{setters:[function(m){e("useResourceTypes",m.useResourceTypes)}],execute:function(){}}});';
const otherMeta = JSON.parse('{}') as PluginContextType['meta'];
type Page = { useResourceTypes: typeof useResourceTypes };

beforeEach(() => {
  transport.catalog.mockClear();
  vi.stubGlobal(
    'fetch',
    vi.fn(
      async () =>
        new Response(BUNDLE, {
          status: 200,
          headers: { 'content-type': 'application/javascript' },
        }),
    ),
  );
  vi.stubGlobal(
    'AbortSignal',
    new Proxy(AbortSignal, {
      get: (target, key, receiver): unknown =>
        key === 'any' ? undefined : Reflect.get(target, key, receiver),
    }),
  );
});
afterEach(() => {
  cleanup();
  clearBundle('acme');
  vi.unstubAllGlobals();
});

describe('the catalog a page reads', () => {
  it("is its own plugin's, whichever plugin it names and under whichever plugin's context", async () => {
    const page = (await importBundle('acme')) as Page;
    const Reader = ({ pluginID, connection }: { pluginID?: string; connection: string }) => {
      page.useResourceTypes({ pluginID, route: { connection } });
      return null;
    };

    const within = (children: ReactNode) =>
      createElement(QueryClientProvider, { client: new QueryClient() }, children);

    render(
      within([
        createElement(Reader, { key: 'named', pluginID: 'other', connection: 'named' }),
        createElement(Reader, { key: 'unnamed', connection: 'unnamed' }),
        createElement(
          PluginContext.Provider,
          { key: 'context', value: { pluginId: 'other', meta: otherMeta, settings: {} } },
          createElement(Reader, { connection: 'context' }),
        ),
      ]),
    );

    await waitFor(() => {
      expect(transport.catalog).toHaveBeenCalledTimes(3);
    });
    expect(transport.catalog.mock.calls.map((call) => (call as unknown[])[0])).toEqual([
      'acme',
      'acme',
      'acme',
    ]);
  });
});
