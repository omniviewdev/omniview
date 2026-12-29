import type { ExtensionEdge } from '@omniviewdev/runtime/internal/extensions-v2';
import { act, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, expect, it, vi } from 'vitest';
import type { TabsStore } from '../../../shell';
import type { HostConnections } from '../../../shell/connections/contracts';
import type { ConnectionState } from '../../../shell/connections/types';
import { ExtensionAuthority } from '../extensions/extensionAuthority';
import { ExtensionAuthorityContext } from '../extensions/extensionAuthorityContext';
import type { HostPageProps } from '../../../shell/hostPages';
import { extensionsPage } from './ExtensionsPage';
import './ServedTypes';

// What the page says to the author of a linked plugin of the types that its conditions name, on the real authority and store. Only the read of a catalog is a stand-in.

const tabbed = { active: 't1', listeners: new Set<() => void>() };
const show = (active: string): void => {
  act(() => {
    tabbed.active = active;
    for (const listener of tabbed.listeners) {
      listener();
    }
  });
};

const host = vi.hoisted(
  (): {
    asked: unknown[];
    fails: boolean;
    counts: Array<{ seen: number; with: number; withheld?: boolean }>;
    reads: string[];
    coverage: string;
    catalogs: Record<string, readonly string[] | 'failed' | undefined>;
  } => ({ asked: [], fails: false, counts: [], reads: [], coverage: 'complete', catalogs: {} }),
);
vi.mock(
  '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/derived/resourcevisuals',
  () => ({
    LabelUse: async (asks: unknown) => {
      host.asked.push(asks);
      return host.fails ? Promise.reject(new Error('gone')) : Promise.resolve(host.counts);
    },
  }),
);
vi.mock(
  '../../../../packages/omniviewdev-runtime/src/hooks/resource/useResourceCatalog',
  async () => {
    const { useMemo } = await import('react');
    return {
      useResourceCatalog: ({
        route,
        select,
      }: {
        readonly route: { readonly connection: string };
        readonly select: (catalog: unknown) => unknown;
      }) => {
        const { connection } = route;
        host.reads.push(connection);
        const types = host.catalogs[connection];
        const data = useMemo(
          () =>
            Array.isArray(types)
              ? select({
                  provider: 'acme',
                  coverage: { kind: host.coverage },
                  types: types.map((type: string) => ({ type })),
                })
              : undefined,
          [types, select],
        );
        return { data, isError: types === 'failed' };
      },
    };
  },
);

Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 600 : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 1117 : 0;
  },
});

beforeEach(() => {
  host.counts = [];
  host.asked = [];
  host.fails = false;
  tabbed.active = 't1';
  host.reads.length = 0;
  host.coverage = 'complete';
  host.catalogs = { a: ['acme:cogs/cogs'], b: [] };
});

const offer = {
  id: 'gears',
  label: 'Gears',
  kind: 'view',
  protocol: 'host/resource-tab@1',
  requests: [],
} as const;
const typed: ExtensionEdge = {
  offer: 'gears',
  target: 'host/resource-tab',
  when: [{ type: [{ provider: 'acme', type: 'acme:cogs/cog' }] }],
};

async function drawn(
  dev: boolean,
  states: Readonly<Record<string, ConnectionState>> = { a: 'connected', b: 'connected' },
  edge: ExtensionEdge = typed,
) {
  const authority = new ExtensionAuthority();
  await authority.replaceSources([
    {
      id: 'peer',
      name: 'Peer',
      generation: 'g1',
      ordinaryReady: false,
      dev,
      manifest: JSON.stringify({
        schemaVersion: 2,
        id: 'peer',
        points: [],
        offers: [offer],
        bindings: [edge],
      }),
    },
  ]);
  const list = (of: typeof states) => ({
    loaded: true,
    failed: false,
    connections: Object.entries(of).map(([key, state]) => ({
      plugin: 'acme',
      key,
      name: key,
      state,
      reason: undefined,
    })),
  });
  let state: unknown = list(states);
  const listeners = new Set<() => void>();
  const connections = {
    store: {
      getSnapshot: () => state,
      subscribe: (listener: () => void) => {
        listeners.add(listener);
        return () => listeners.delete(listener);
      },
    },
  } as unknown as HostConnections;
  const props: HostPageProps = {
    tabs: {
      getSnapshot: () => tabbed,
      selectors: { tab: () => undefined },
      setPageState: vi.fn(),
      subscribe: (listener: () => void) => {
        tabbed.listeners.add(listener);
        return () => tabbed.listeners.delete(listener);
      },
    } as unknown as TabsStore,
    tabId: 't1',
    plugins: { getSnapshot: () => [], subscribe: () => () => undefined },
    onRetry: vi.fn(),
    openPlugin: vi.fn(),
    connections,
  };
  render(
    <ExtensionAuthorityContext.Provider value={authority}>
      <extensionsPage.Page {...props} />
    </ExtensionAuthorityContext.Provider>,
  );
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

const labelled: ExtensionEdge = {
  offer: 'gears',
  target: 'host/resource-tab',
  when: [{ type: [{ provider: 'acme', type: 'acme:cogs/cogs' }] }, { label: 'acme.io/tema' }],
};

it('names a label key that no object seen has, and says nothing of one where none was seen', async () => {
  host.counts = [{ seen: 37, with: 0 }];
  await drawn(true, undefined, labelled);
  expect(await screen.findByText('No label on 37 objects seen: acme.io/tema')).toBeInTheDocument();
});

it('counts again when the page is shown again, after more was listed', async () => {
  host.counts = [{ seen: 0, with: 0 }];
  await drawn(true, undefined, labelled);
  show('t2');
  host.counts = [{ seen: 5, with: 0 }];
  show('t1');
  expect(await screen.findByText('No label on 5 objects seen: acme.io/tema')).toBeInTheDocument();
});

it('asks a label of the types that the type test names, not of what the connection serves', async () => {
  await drawn(true, undefined, {
    offer: 'gears',
    target: 'host/resource-tab',
    when: [
      { type: [{ provider: 'acme', type: 'acme:cogs/cogs' }] },
      { serves: [{ provider: 'acme', type: 'acme:cogs/gears' }] },
      { label: 'team' },
    ],
  });
  expect(host.asked.at(-1)).toEqual([
    { label: 'team', types: [{ provider: 'acme', type: 'acme:cogs/cogs' }] },
  ]);
});

it('says that a label may not be told, never that no object has it', async () => {
  host.counts = [{ seen: 3, with: 0, withheld: true }];
  await drawn(true, undefined, labelled);
  expect(await screen.findByText('May not be told: acme.io/tema')).toBeInTheDocument();
  expect(screen.queryByText(/^No label on/u)).not.toBeInTheDocument();
});

it('counts the objects that have a label where it may not be told of another', async () => {
  host.counts = [{ seen: 3, with: 2, withheld: true }];
  await drawn(true, undefined, labelled);
  await act(async () => new Promise((resolve) => setTimeout(resolve, 0)));
  expect(screen.queryByText(/^(May not be told|No label on)/u)).not.toBeInTheDocument();
});

it('drops the count of before when a later one fails', async () => {
  host.counts = [{ seen: 3, with: 0 }];
  await drawn(true, undefined, labelled);
  expect(await screen.findByText('No label on 3 objects seen: acme.io/tema')).toBeInTheDocument();
  show('t2');
  host.fails = true;
  show('t1');
  await waitFor(() => expect(screen.queryByText(/^No label on/u)).not.toBeInTheDocument());
});

it('keeps a label key not known while no object was seen', async () => {
  host.counts = [{ seen: 0, with: 0 }];
  await drawn(true, undefined, labelled);
  await act(async () => new Promise((resolve) => setTimeout(resolve, 0)));
  expect(screen.queryByText(/^No label on/u)).not.toBeInTheDocument();
});

it('says of a linked plugin that no open connection serves its type, above when it shows', async () => {
  await drawn(true);
  expect(
    await screen.findByText('In none of 2 open connections: acme:cogs/cog'),
  ).toBeInTheDocument();
  expect(screen.getByText('Shows when type is acme acme:cogs/cog')).toBeInTheDocument();
});

it('says nothing of an installed plugin, and reads no catalog for it', async () => {
  await drawn(false);
  await act(async () => new Promise((resolve) => setTimeout(resolve, 0)));
  expect(host.reads).toEqual([]);
  expect(screen.getByText('Shows when type is acme acme:cogs/cog')).toBeInTheDocument();
});

it('reads open connections alone, and follows one that opens', async () => {
  const change = await drawn(true, { a: 'connected', b: 'disconnected' });
  expect(
    await screen.findByText('In none of 1 open connection: acme:cogs/cog'),
  ).toBeInTheDocument();
  expect(host.reads).not.toContain('b');
  host.catalogs.b = ['acme:cogs/cog'];
  change({ a: 'connected', b: 'connected' });
  await waitFor(() => {
    expect(screen.queryByText(/^In none of/)).toBeNull();
  });
  change({ a: 'connected', b: 'disconnected' });
  expect(
    await screen.findByText('In none of 1 open connection: acme:cogs/cog'),
  ).toBeInTheDocument();
});

it('does not say none of a catalog that is not all there is', async () => {
  host.coverage = 'partial';
  await drawn(true);
  await act(async () => new Promise((resolve) => setTimeout(resolve, 0)));
  expect(host.reads).toContain('a');
  expect(screen.queryByText(/^In none of/)).toBeNull();
});

it('does not say none while a catalog is not there', async () => {
  host.catalogs.b = 'failed';
  await drawn(true);
  await waitFor(() => {
    expect(host.reads).toContain('b');
  });
  await act(async () => new Promise((resolve) => setTimeout(resolve, 0)));
  expect(screen.queryByText(/^In none of/)).toBeNull();
});
