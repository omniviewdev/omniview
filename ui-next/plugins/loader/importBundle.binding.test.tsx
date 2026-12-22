import { PluginContext, type PluginContextType } from '@omniviewdev/runtime';
import type { Binding } from '@omniviewdev/runtime/ui/v2';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, render, waitFor } from '@testing-library/react';
import { createElement, type ReactElement } from 'react';
import { createRoot } from 'react-dom/client';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { clearBundle, importBundle } from './importBundle';

// What the host answers to a binding tells something of the plugin it names (that a type is not one of its catalog, say), so a page's bindings name its own plugin: the loader binds `useBinding` to the plugin of the bundle, wherever in the window the code
// runs. Only the transport that opens a view is replaced.
const transport = vi.hoisted(() => ({ open: vi.fn(async (_request: { binding: string }) => Promise.withResolvers<never>().promise) }));
vi.mock('../../../packages/omniviewdev-runtime/src/viewdata/client', async (original) => ({ ...await original<Record<string, unknown>>(), Open: transport.open }));
vi.mock('../../../packages/omniviewdev-runtime/src/hooks/connection/useConnectionReadiness', () => ({ useConnectionReadiness: () => ({ phase: 'connected' }) }));
vi.mock('../../../packages/omniviewdev-runtime/src/hooks/resource/useConnectionGeneration', () => ({ useConnectionGeneration: () => 1 }));

const BUNDLE = 'System.register(["@omniviewdev/runtime/ui/v2"],function(e){return{setters:[function(m){e("useBinding",m.useBinding)}],execute:function(){}}});';
const otherMeta = JSON.parse('{}') as PluginContextType['meta'];
type Page = { useBinding: (binding: Binding) => unknown };

/** A binding of each source a session or the catalog answers, each of which names another plugin, for the connection that marks where it is read. */
const bindings = (connection: string): readonly Binding[] => [
  { source: 'object', plugin: 'other', subject: { route: { connection }, reference: { address: { provider: 'p', authority: 'a', type: 'widgets', scope: [], id: 'w' } } } },
  { source: 'resources', plugin: 'other', connection, type: 'widgets' },
  { source: 'schema', plugin: 'other', connection, type: 'widgets' },
  { source: 'read', plugin: 'other', action: 'other.ping.v1', target: { route: { connection } } },
];

const sent = () => transport.open.mock.calls.map(([request]) => JSON.parse(request.binding) as { readonly source: string; readonly plugin: string });

beforeEach(() => {
  transport.open.mockClear();
  vi.stubGlobal('fetch', vi.fn(async () => new Response(BUNDLE, { status: 200, headers: { 'content-type': 'application/javascript' } })));
  vi.stubGlobal('AbortSignal', new Proxy(AbortSignal, { get: (target, key, receiver): unknown => key === 'any' ? undefined : Reflect.get(target, key, receiver) }));
});
afterEach(() => {
  cleanup();
  clearBundle('acme');
  vi.unstubAllGlobals();
});

describe('a binding from a bundle the loader loaded', () => {
  it('names the plugin the bundle was loaded for, in the shell tree, under another plugin\'s context, and in a root of its own', async () => {
    const page = await importBundle('acme') as Page;
    const Reader = ({ binding }: { binding: Binding }) => {
      page.useBinding(binding);
      return null;
    };

    const within = (connection: string, plugin?: string) => {
      const readers: ReactElement[] = bindings(connection).map((binding) => createElement(Reader, { key: binding.source, binding }));
      return createElement(QueryClientProvider, { client: new QueryClient() },
        plugin === undefined ? readers : createElement(PluginContext.Provider, { value: { pluginId: plugin, meta: otherMeta, settings: {} } }, readers));
    };

    render(within('page'));
    render(within('foreign', 'other'));
    // A hover card or a menu outlet is a root beside the shell tree.
    const detached = createRoot(document.createElement('div'));
    await act(async () => {
      detached.render(within('detached'));
      await Promise.resolve();
    });

    await waitFor(() => {
      expect(transport.open).toHaveBeenCalledTimes(12);
    });
    expect(sent().map(({ plugin }) => plugin)).toEqual(Array.from({ length: 12 }, () => 'acme'));

    act(() => {
      detached.unmount();
    });
  });

  it('names it whatever the binding is made of: no toJSON, accessor or member of a prototype says otherwise', async () => {
    const page = await importBundle('acme') as Page;
    const Reader = ({ binding }: { binding: Binding }) => {
      page.useBinding(binding);
      return null;
    };

    const getter = vi.fn(() => 'other');
    // A plugin's code is not held to the types.
    const forged: readonly Binding[] = bindings('forged').flatMap((binding) => {
      const { plugin: _named, ...rest } = binding;
      return [
        // What a serialiser asks of the value instead of its members.
        { ...binding, toJSON: () => ({ ...binding, binding: 'omniview.binding/v1' }) },
        Object.defineProperty({ ...binding }, 'plugin', { get: getter, enumerable: true }),
        Object.assign(Object.create({ plugin: 'other', toJSON: () => binding }) as Record<string, unknown>, rest) as unknown as Binding,
      ];
    });
    for (const binding of forged) {
      render(createElement(QueryClientProvider, { client: new QueryClient() }, createElement(Reader, { binding })));
    }

    await waitFor(() => {
      expect(transport.open).toHaveBeenCalledTimes(12);
    });
    expect(sent().map(({ plugin, source }) => `${source} ${plugin}`)).toEqual(forged.map(({ source }) => `${source} acme`));
    expect(getter).not.toHaveBeenCalled();
  });
});
