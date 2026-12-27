import type { ExtensionEdge } from '@omniviewdev/runtime/internal/extensions-v2';
import { act, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, expect, it, vi } from 'vitest';
import type { TabsStore } from '../../../shell';
import type { ConnectionState, HostConnections } from '../connections';
import { ExtensionAuthority } from '../extensionAuthority';
import { ExtensionAuthorityContext } from '../extensionAuthorityContext';
import type { HostPageProps } from '../hostPages';
import { extensionsPage } from './ExtensionsPage';
import './ServedTypes';

// What the page says to the author of a linked plugin of the types that its conditions name, on the real authority and store. Only the read of a catalog is a stand-in.

const host = vi.hoisted((): { reads: string[]; coverage: string; catalogs: Record<string, readonly string[] | 'failed' | undefined> } => ({ reads: [], coverage: 'complete', catalogs: {} }));
vi.mock('../../../../packages/omniviewdev-runtime/src/hooks/resource/useResourceCatalog', async () => {
  const { useMemo } = await import('react');
  return {
    useResourceCatalog: ({ route, select }: { readonly route: { readonly connection: string }; readonly select: (catalog: unknown) => unknown }) => {
      const { connection } = route;
      host.reads.push(connection);
      const types = host.catalogs[connection];
      const data = useMemo(() => (Array.isArray(types) ? select({ provider: 'acme', coverage: { kind: host.coverage }, types: types.map((type: string) => ({ type })) }) : undefined), [types, select]);
      return { data, isError: types === 'failed' };
    },
  };
});

Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 600 : 0;
} });
Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 1117 : 0;
} });

beforeEach(() => {
  host.reads.length = 0;
  host.coverage = 'complete';
  host.catalogs = { a: ['acme:cogs/cogs'], b: [] };
});

const offer = { id: 'gears', label: 'Gears', kind: 'view', protocol: 'host/resource-tab@1', requests: [] } as const;
const typed: ExtensionEdge = { offer: 'gears', target: 'host/resource-tab', when: [{ type: [{ provider: 'acme', type: 'acme:cogs/cog' }] }] };

async function drawn(dev: boolean, states: Readonly<Record<string, ConnectionState>> = { a: 'connected', b: 'connected' }) {
  const authority = new ExtensionAuthority();
  await authority.replaceSources([{ id: 'peer', name: 'Peer', generation: 'g1', ordinaryReady: false, dev, manifest: JSON.stringify({ schemaVersion: 2, id: 'peer', points: [], offers: [offer], bindings: [typed] }) }]);
  const list = (of: typeof states) => ({ loaded: true, failed: false, connections: Object.entries(of).map(([key, state]) => ({ plugin: 'acme', key, name: key, state, reason: undefined })) });
  let state: unknown = list(states);
  const listeners = new Set<() => void>();
  const connections = { store: {
    getSnapshot: () => state,
    subscribe: (listener: () => void) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
  } } as unknown as HostConnections;
  const props: HostPageProps = {
    tabs: { getSnapshot: () => ({}), selectors: { tab: () => undefined }, setPageState: vi.fn() } as unknown as TabsStore, tabId: 't1',
    plugins: { getSnapshot: () => [], subscribe: () => () => undefined }, onRetry: vi.fn(), openPlugin: vi.fn(), connections,
  };
  render(<ExtensionAuthorityContext.Provider value={authority}><extensionsPage.Page {...props} /></ExtensionAuthorityContext.Provider>);
  await screen.findByText('Peer › Gears');
  return (next: typeof states) => {
    act(() => {
      state = list(next);
      for (const listener of listeners) {
        listener();
      }
    });
  };
}

it('says of a linked plugin that no open connection serves its type, above when it shows', async () => {
  await drawn(true);
  expect(await screen.findByText('In none of 2 open connections: acme:cogs/cog')).toBeInTheDocument();
  expect(screen.getByText('Shows when type is acme acme:cogs/cog')).toBeInTheDocument();
});

it('says nothing of an installed plugin, and reads no catalog for it', async () => {
  await drawn(false);
  await act(async () => new Promise(resolve => setTimeout(resolve, 0)));
  expect(host.reads).toEqual([]);
  expect(screen.getByText('Shows when type is acme acme:cogs/cog')).toBeInTheDocument();
});

it('reads open connections alone, and follows one that opens', async () => {
  const change = await drawn(true, { a: 'connected', b: 'disconnected' });
  expect(await screen.findByText('In none of 1 open connection: acme:cogs/cog')).toBeInTheDocument();
  expect(host.reads).not.toContain('b');
  host.catalogs.b = ['acme:cogs/cog'];
  change({ a: 'connected', b: 'connected' });
  await waitFor(() => {
    expect(screen.queryByText(/^In none of/)).toBeNull();
  });
  change({ a: 'connected', b: 'disconnected' });
  expect(await screen.findByText('In none of 1 open connection: acme:cogs/cog')).toBeInTheDocument();
});

it('does not say none of a catalog that is not all there is', async () => {
  host.coverage = 'partial';
  await drawn(true);
  await act(async () => new Promise(resolve => setTimeout(resolve, 0)));
  expect(host.reads).toContain('a');
  expect(screen.queryByText(/^In none of/)).toBeNull();
});

it('does not say none while a catalog is not there', async () => {
  host.catalogs.b = 'failed';
  await drawn(true);
  await waitFor(() => {
    expect(host.reads).toContain('b');
  });
  await act(async () => new Promise(resolve => setTimeout(resolve, 0)));
  expect(screen.queryByText(/^In none of/)).toBeNull();
});
