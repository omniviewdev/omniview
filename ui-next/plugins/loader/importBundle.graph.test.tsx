import { PluginContext, type PluginContextType } from '@omniviewdev/runtime';
import { useBinding, type PluginGraphBinding } from '@omniviewdev/runtime/ui/v2';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, render } from '@testing-library/react';
import { createElement, type ReactNode } from 'react';
import { createRoot } from 'react-dom/client';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { clearBundle, importBundle } from './importBundle';

// A bundle loaded by the REAL loader (SystemJS, the shared runtime entry, `ownerRuntime`) asks the graph through the `useBinding` it imported. The plugin of the binding is the loader's: it holds wherever the code runs (in the shell's tree, under a
// provider of another plugin, in a root of its own beside the tree such as a hover card), because it is bound when the bundle loads and not read from the tree. Only the transport that opens the graph view is replaced.
// What this does not show, and the code does not guarantee: any code in the window's realm can still call the bound service by hand and name any plugin, or omit the plugin.
const opened = vi.hoisted(() => ({ calls: [] as Array<{ binding: string }> }));
vi.mock('../../../packages/omniviewdev-runtime/src/viewdata/graph', () => ({
  openGraphView: vi.fn(async (request: { binding: string }) => {
    opened.calls.push({ binding: request.binding });
    return {
      subscribe: () => () => undefined,
      getSnapshot: () => ({
        data: undefined,
        state: {
          phase: 'loading',
          freshness: 'stale',
          coverage: 'unknown',
          source: { owner: 'graph', key: 'k' },
        },
      }),
      visible: async () => undefined,
      refresh: async () => undefined,
      close: async () => undefined,
    };
  }),
}));

const BUNDLE =
  'System.register(["@omniviewdev/runtime/ui/v2"],function(e){return{setters:[function(m){e("useBinding",m.useBinding)}],execute:function(){}}});';
// Only `pluginId` matters to the hook under test: the metadata is not read.
const otherMeta = JSON.parse('{}') as PluginContextType['meta'];
type Page = { useBinding: (binding: unknown) => unknown };
const info = (marker: string, plugin?: string) =>
  ({
    source: 'graph',
    read: 'info',
    request: { pluginID: 'acme', route: { connection: marker } },
    ...(plugin === undefined ? {} : { plugin }),
  }) as unknown as PluginGraphBinding;

beforeEach(() => {
  opened.calls.length = 0;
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

const sentFor = (marker: string) =>
  opened.calls
    .map(
      (call) =>
        JSON.parse(call.binding) as { plugin?: string; request: { route: { connection: string } } },
    )
    .filter((call) => call.request.route.connection === marker);

describe('a graph binding from a bundle the loader loaded', () => {
  it("names the plugin the bundle was loaded for, in the shell tree, under another plugin's context, and in a root of its own", async () => {
    const page = (await importBundle('acme')) as Page;
    const client = new QueryClient();
    const Reader = ({ marker, plugin }: { marker: string; plugin?: string }) => {
      page.useBinding(info(marker, plugin));
      return null;
    };

    const within = (children: ReactNode) =>
      createElement(QueryClientProvider, { client }, children);

    // The shell's tree (a page, a sidebar hook, an outlet): no plugin context at all.
    render(within(createElement(Reader, { marker: 'page' })));
    // Under a provider that names another plugin, with a binding that writes a plugin of its own.
    render(
      within(
        createElement(
          PluginContext.Provider,
          { value: { pluginId: 'other', meta: otherMeta, settings: {} } },
          createElement(Reader, { marker: 'foreign', plugin: 'other' }),
        ),
      ),
    );
    // Beside the shell tree: a root of its own, as a hover card or a menu outlet is.
    const host = document.createElement('div');
    const root = createRoot(host);
    await act(async () => {
      root.render(within(createElement(Reader, { marker: 'detached' })));
      await Promise.resolve();
    });
    await act(async () => Promise.resolve());

    for (const marker of ['page', 'foreign', 'detached']) {
      const sent = sentFor(marker);
      expect(sent.length, marker).toBeGreaterThan(0);
      expect(
        sent.every((call) => call.plugin === 'acme'),
        marker,
      ).toBe(true);
    }

    act(() => {
      root.unmount();
    });
  });

  it("is given to the bundle of each plugin by its own load: another plugin's bundle names its own", async () => {
    const first = (await importBundle('acme')) as Page;
    const second = (await importBundle('zeta')) as Page;
    const client = new QueryClient();
    const Reader = ({ read, marker }: { read: Page; marker: string }) => {
      read.useBinding(info(marker));
      return null;
    };

    render(
      createElement(
        QueryClientProvider,
        { client },
        createElement(Reader, { read: first, marker: 'one' }),
        createElement(Reader, { read: second, marker: 'two' }),
      ),
    );
    await act(async () => Promise.resolve());
    expect(sentFor('one')[0]?.plugin).toBe('acme');
    expect(sentFor('two')[0]?.plugin).toBe('zeta');
    clearBundle('zeta');
  });

  it('serves no plugin to code that is not a loaded bundle: the shared hook outside a plugin context refuses', async () => {
    const client = new QueryClient();
    const Reader = () => {
      const result = useBinding(info('shared'));
      return createElement('i', { 'data-phase': result.state.phase });
    };

    const { container } = render(
      createElement(QueryClientProvider, { client }, createElement(Reader)),
    );
    expect(container.querySelector('i')?.getAttribute('data-phase')).toBe('failed');
    expect(opened.calls).toHaveLength(0);
  });
});
