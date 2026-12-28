import { GraphQueryClient, type Cancellable } from '@omniviewdev/runtime/api';
import type { ListPageV1, ListPageViewV1 } from '@omniviewdev/runtime/ui/pages/v1';
import type { GraphLinkedRequest } from '@omniviewdev/runtime/ui/v2';
import { rowCells } from '@omniviewdev/kit';
import { act, cleanup, render, screen, waitFor } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { ColumnLayoutsContext, createColumnLayouts } from '../../page/columnLayout';
import { fakeBackend } from '../../page/columnLayout/testing';
import { recordedState } from '../../shell/settings/model/testing';
import { openSession, SESSION_VERSION } from '../../shell/session';
import { acme } from '../testing';
import type { GraphSource } from './relationships/graphHost';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import { NO_ROUTE } from './pages/route';

// The linked columns of a plugin's list through the host: the page vouches for its rows with a record, the window reads the graph, and the column the person chose shows what each row is linked to, under the name its plugin gives the kind. The
// resources here have no incarnation, as a source that gives none has.

const reads = vi.hoisted(() => [] as GraphLinkedRequest[]);
/** What the next drawing of the read says, and a way to have it drawn. */
const link = vi.hoisted(() => ({ count: 1, overtaken: false, again: (): void => undefined }));

vi.mock('@omniviewdev/runtime/api', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  GraphQueryClient: { Catalog: vi.fn() },
  useGraphBinding: (
    binding: { readonly read: string; readonly request: GraphLinkedRequest } | undefined,
  ) => {
    const [, turn] = useState(0);
    if (binding?.read !== 'linked') {
      return { data: undefined, state: { phase: 'loading' }, refresh: async () => undefined };
    }

    reads.push(binding.request);
    link.again = () => {
      turn((n) => n + 1);
    };

    return {
      state: link.overtaken
        ? { phase: 'unavailable', error: { reason: 'population_changed', message: 'Changed.' } }
        : { phase: 'ready' },
      refresh: async () => undefined,
      data: {
        roots: (binding.request.roots ?? []).map(() => ({
          found: true,
          edges: [],
          count: { n: link.count, atLeast: false },
          nodes: [
            {
              resource: {
                pluginID: 'acme',
                route: { connection: 'north' },
                reference: {
                  address: { provider: 'acme', type: 'gadgets', scope: [], id: 'gadget-1' },
                },
              },
            },
          ],
        })),
        coverage: { partial: false, unobserved: [] },
        truncation: {},
      },
    };
  },
}));

// jsdom lays nothing out: the table's region gets the size a browser would give it, so rows are in view.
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

type Row = { readonly name: string };
const ROWS: readonly Row[] = [{ name: 'alpha' }, { name: 'beta' }];

const page: ListPageV1<Row> = {
  kind: 'list',
  resourceType: 'type:acme/res:/widgets',
  definition: {
    title: 'Widgets',
    nouns: { one: 'Widget', other: 'Widgets' },
    lines: 1,
    getRowKey: (row) => row.name,
    searchText: (row) => row.name,
    columns: [
      {
        id: 'name',
        header: 'Name',
        fit: 'flex',
        width: 160,
        text: (row) => row.name,
        cell: (row) => row.name,
      },
    ],
  },
  usePage: (): ListPageViewV1<Row> => ({
    frame: { tab: { title: 'Widgets', icon: 'box' }, path: ['Acme', 'Widgets'], scope: [] },
    source: {
      state: { kind: 'ready' },
      rows: ROWS,
      complete: true,
      refreshing: false,
      refresh: async () => undefined,
    },
    record: (row) => {
      const vouched = {
        route: { connection: 'north', authority: 'a1' },
        record: {
          reference: {
            address: {
              provider: 'acme',
              authority: 'a1',
              type: 'widgets',
              scope: [],
              id: row.name,
            },
          },
        },
      };
      // The parts of a record that nothing here reads are left out.
      const binding: unknown = vouched;
      return binding as ReturnType<NonNullable<ListPageViewV1<Row>['record']>>;
    },
  }),
};

const entries: readonly PluginEntry[] = [
  {
    id: 'acme',
    name: 'Acme plugin',
    phase: 'ready',
    contribution: acme({ pages: { widgets: page } }),
  },
];
const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };

const never = (): Cancellable<never> =>
  Object.assign(new Promise<never>(() => undefined), { cancel: () => undefined });
const answered = <T,>(value: T): Cancellable<T> =>
  Object.assign(Promise.resolve(value), { cancel: () => undefined });
const RECORDED = recordedState([]);
const graph = {
  reads: {
    info: never,
    neighbourhood: never,
    linked: never,
    history: never,
    changes: never,
    find: never,
    path: never,
    diff: never,
    explain: never,
    dependents: never,
    coverage: never,
    catalog: never,
    actionRuns: never,
    open: never,
  },
  authority: {
    resolve: (): Cancellable<unknown> =>
      answered({ target: { authority: 'a1', provider: 'acme' } }),
  },
  catalog: (): Cancellable<unknown> =>
    answered({ provider: 'acme', types: [{ type: 'gadgets', displayName: 'Gadget' }] }),
  refreshLinks: never,
  recorded: {
    getSnapshot: () => RECORDED,
    subscribe: () => () => undefined,
    markNoticed: async () => undefined,
  },
  offered: () => true,
} as unknown as GraphSource;

beforeEach(() => {
  reads.length = 0;
  link.count = 1;
  link.overtaken = false;
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
  vi.mocked(GraphQueryClient.Catalog).mockResolvedValue({
    linkedTypes: {
      state: 'listed',
      types: [{ pluginID: 'acme', type: 'gadgets', weak: false, connection: 'north' }],
      truncated: false,
    },
  } as never);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

/** The cell of a row in the linked column: the column after the name. */
const linkedCell = (row: string): HTMLElement => {
  const cell = screen
    .getByText(row, { selector: 'td, td *' })
    .closest('tr')
    ?.querySelectorAll<HTMLElement>('td')[1];
  expect(cell).toBeDefined();
  return cell!;
};

it('draws the column the person chose with what each row is linked to, rows with no incarnation among them', async () => {
  const backend = fakeBackend({
    version: 1,
    lists: {
      'acme/type:acme/res:/widgets': { columns: [{ id: 'name' }, { id: 'linked:gadgets' }] },
    },
  });
  const layouts = createColumnLayouts({
    backend,
    lifecycle: { onHide: () => () => undefined },
    report: vi.fn(),
  });
  layouts.activate();
  backend.answer();
  const text = JSON.stringify({
    version: SESSION_VERSION,
    tabs: {
      version: 2,
      active: 't1',
      tabs: [
        {
          id: 't1',
          route: { plugin: 'acme', contribution: 'widgets', params: {} },
          key: 'acme:widgets:',
          pinned: false,
          preview: false,
        },
      ],
    },
    rail: null,
    panel: { version: 1 },
  });
  const session = openSession(
    { read: async () => text, write: async () => undefined, keep: async () => undefined },
    text,
  );
  const props: PluginHostProps = {
    plugins,
    inventory: 'ready',
    link: NO_ROUTE,
    onRetry: vi.fn(),
    onRetryInventory: vi.fn(),
    session,
    graph,
  };

  render(
    <ColumnLayoutsContext.Provider value={layouts}>
      <PluginHost {...props} />
    </ColumnLayoutsContext.Provider>,
  );

  expect(
    await screen.findByRole('columnheader', { name: 'Linked: Gadget' }, { timeout: 8000 }),
  ).toBeInTheDocument();
  // The cell names what it is linked to, and Copy says it on one line, as the cell reads.
  await waitFor(
    () => {
      expect(linkedCell('alpha')).toHaveTextContent('1 · gadget-1');
    },
    { timeout: 8000 },
  );
  expect(rowCells(linkedCell('alpha'))).toContainEqual({
    header: 'Linked: Gadget',
    text: '1 · gadget-1',
  });
  await act(async () => {
    await Promise.resolve();
  });
  expect(reads.at(-1)).toMatchObject({
    target: { pluginID: 'acme', route: { connection: 'north' } },
    types: ['gadgets'],
  });
  expect(reads.at(-1)?.roots?.map((root) => root.address.id)).toEqual(['alpha', 'beta']);
  layouts.dispose();
});

it.each([
  [1, '1 · gadget-1'],
  [0, '0'],
])('shows a count of %i from before changes overtook the read as old', async (count, shownAs) => {
  link.count = count;
  const backend = fakeBackend({
    version: 1,
    lists: {
      'acme/type:acme/res:/widgets': { columns: [{ id: 'name' }, { id: 'linked:gadgets' }] },
    },
  });
  const layouts = createColumnLayouts({
    backend,
    lifecycle: { onHide: () => () => undefined },
    report: vi.fn(),
  });
  layouts.activate();
  backend.answer();
  const text = JSON.stringify({
    version: SESSION_VERSION,
    tabs: {
      version: 2,
      active: 't1',
      tabs: [
        {
          id: 't1',
          route: { plugin: 'acme', contribution: 'widgets', params: {} },
          key: 'acme:widgets:',
          pinned: false,
          preview: false,
        },
      ],
    },
    rail: null,
    panel: { version: 1 },
  });
  const session = openSession(
    { read: async () => text, write: async () => undefined, keep: async () => undefined },
    text,
  );
  const props: PluginHostProps = {
    plugins,
    inventory: 'ready',
    link: NO_ROUTE,
    onRetry: vi.fn(),
    onRetryInventory: vi.fn(),
    session,
    graph,
  };

  render(
    <ColumnLayoutsContext.Provider value={layouts}>
      <PluginHost {...props} />
    </ColumnLayoutsContext.Provider>,
  );

  await waitFor(
    () => {
      expect(linkedCell('alpha')).toHaveTextContent(shownAs);
    },
    { timeout: 8000 },
  );

  link.overtaken = true;
  await act(async () => {
    link.again();
  });

  expect(
    screen.getAllByText(shownAs)[0].closest('[data-ov-tip]')?.getAttribute('data-ov-tip'),
  ).toMatch(new RegExp(`^${shownAs} · Read \\d`));
  layouts.dispose();
});
