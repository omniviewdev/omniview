import { act, render, screen } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import type { ConnectionsStore } from '../../plugins/host/connections';
import type { PluginEntry } from '../../plugins/loader/pluginStore';
import { createViewFiles } from './viewFiles';
import { noteViewPaths } from './viewPathNotes';
import { acme } from '../../plugins/testing';
import { ViewFilesCard } from './ViewFilesCard';
import './ViewTypes';

const catalogs = vi.hoisted((): Record<string, readonly string[] | undefined> => ({}));
vi.mock('../../../packages/omniviewdev-runtime/src/hooks/resource/useResourceCatalog', async () => {
  const { useMemo } = await import('react');
  return {
    useResourceCatalog: ({
      route,
      select,
    }: {
      readonly route: { readonly connection: string };
      readonly select: (catalog: unknown) => unknown;
    }) => {
      const types = catalogs[route.connection];
      return {
        data: useMemo(
          () =>
            types === undefined
              ? undefined
              : select({
                  provider: 'linked',
                  coverage: { kind: 'complete' },
                  types: types.map((type) => ({ type })),
                }),
          [types, select],
        ),
        isError: false,
      };
    },
  };
});

const refused = [
  {
    plugin: 'acme',
    file: 'views/pump.yaml',
    line: 9,
    path: '/sections/0/rows/0/label',
    message: 'A label is at most 3 words.',
    hint: 'Shorten it.',
  },
  { plugin: 'other', file: 'views/cog.yaml', message: 'The file could not be read.' },
];
const views = [
  { plugin: 'acme', provider: 'acme', type: 'pumps', sections: [] },
  { plugin: 'acme', provider: 'acme', type: 'cogs', sections: [] },
];
const files = createViewFiles({
  list: async () => ({ revision: 1, views, refused, pending: [] }),
  subscribe: () => undefined,
});
const entries: readonly PluginEntry[] = [
  {
    id: 'acme',
    name: 'Acme',
    phase: 'ready',
    contribution: acme({
      pages: {
        pump: {
          kind: 'detail',
          resourceType: 'type:acme/pumps',
          definition: { kind: 'Pump', tile: { icon: 'box' }, identity: { name: 'name' }, tabs: [] },
          usePage: () => ({
            source: {
              state: { kind: 'loading' },
              view: undefined,
              refreshing: false,
              refresh: async () => undefined,
            },
          }),
        },
      },
    }),
  },
];
const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };

it('names the file, the line and the place of what is refused of this plugin alone', async () => {
  render(<ViewFilesCard files={() => files} plugins={plugins} id="acme" />);
  const card = await screen.findByRole('region', { name: 'View files' });
  expect(card.textContent).toContain('views/pump.yaml:9');
  expect(card.textContent).toContain('/sections/0/rows/0/label');
  expect(card.textContent).toContain('A label is at most 3 words.');
  expect(card.textContent).not.toContain('views/cog.yaml');
  // A type the plugin draws a page for has its file named; one it draws no page for is used and is not.
  expect(card.textContent).toContain('pumpsThe plugin draws this type with a page of its own');
  expect(card.textContent).not.toContain('cogs');
});

it('draws nothing for a plugin whose files are all taken', async () => {
  const { container } = render(<ViewFilesCard files={() => files} plugins={plugins} id="fine" />);
  await vi.waitFor(() => {
    expect(files.getSnapshot()).toBeDefined();
  });
  expect(container.textContent).toBe('');
});

it('says the missing paths of this plugin in the same place, and takes them away when the file is right', async () => {
  render(<ViewFilesCard files={() => files} plugins={plugins} id="fine" />);
  act(() => {
    noteViewPaths('fine', 'pumps', ['/sepc']);
    noteViewPaths('other', 'cogs', ['/nam']);
  });
  const card = await screen.findByRole('region', { name: 'View files' });
  expect(card.textContent).toContain('pumps/sepc');
  expect(card.textContent).not.toContain('/nam');
  act(() => {
    noteViewPaths('fine', 'pumps', []);
  });
  expect(screen.queryByRole('region', { name: 'View files' })).toBeNull();
});

it('names a type of a plugin in development that no open connection has, once a catalog is read', async () => {
  const asked = ['pumps', 'pump'].map((type) => ({
    plugin: 'linked',
    provider: 'linked',
    type,
    sections: [],
  }));
  const linkedFiles = createViewFiles({
    list: async () => ({ revision: 1, views: asked, refused: [], pending: [] }),
    subscribe: () => undefined,
  });
  const linked = [{ id: 'linked', name: 'Linked', phase: 'loading' as const, dev: true }];
  const linkedPlugins = { getSnapshot: () => linked, subscribe: () => () => undefined };
  const listed = {
    loaded: true,
    failed: false,
    connections: [{ plugin: 'linked', key: 'a', name: 'a', state: 'connected', reason: undefined }],
  };
  const connections = {
    getSnapshot: () => listed,
    subscribe: () => () => undefined,
  } as unknown as ConnectionsStore;
  catalogs.a = undefined;
  const shown = render(
    <ViewFilesCard
      files={() => linkedFiles}
      plugins={linkedPlugins}
      connections={connections}
      id="linked"
    />,
  );
  await vi.waitFor(() => {
    expect(linkedFiles.getSnapshot()).toBeDefined();
  });
  expect(screen.queryByRole('region', { name: 'View files' })).toBeNull();
  catalogs.a = ['pumps'];
  shown.rerender(
    <ViewFilesCard
      files={() => linkedFiles}
      plugins={linkedPlugins}
      connections={{ ...connections }}
      id="linked"
    />,
  );
  const card = await screen.findByRole('region', { name: 'View files' });
  expect(card.textContent).toContain('In none of 1 open connection: pump');
  expect(card.textContent).not.toContain('pumpsNo open connection');
});
