import { tellBody } from '@omniviewdev/runtime/ui/testing';
import type { DetailPageV1, ListPageV1 } from '@omniviewdev/runtime/ui/pages/v1';
import type { ResourceType, TypePresentation, Value } from '@omniviewdev/runtime/ui/v2';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MenuHost } from '@omniviewdev/kit';
import type * as Kit from '@omniviewdev/kit';
import type * as RuntimeApi from '@omniviewdev/runtime/api';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { resetConnectionReadinessForTests } from '../../../packages/omniviewdev-runtime/src/connection/connectionReadiness';
import { neighbourhood, node } from '../../graph/testing';
import { installPopover } from '../../shell/notices/testing';
import { recordedState } from '../../shell/settings/model/testing';
import { openSession, SESSION_VERSION } from '../../shell/session';
import { outlivesPlugin } from '../../shell/core/drafts';
import { acme, answering, startedOn, widgetPage, WIDGETS } from '../testing';
import type { TabsStore } from '../../shell/core/tabs';
import { PluginManager } from '@omniviewdev/runtime/api';
import type { ExtensionEdge, ExtensionOffer } from '@omniviewdev/runtime/internal/extensions-v2';
import { runDeleteBatch } from '../../../packages/omniviewdev-runtime/src/action/hostClient';
import { CancellablePromise } from '@wailsio/runtime';
import { hostCatalogWithDelete } from './actions/hostCatalogTesting';
import { ExtensionAuthority, type ExtensionSource } from './extensions/extensionAuthority';
import { ExtensionAuthorityContext } from './extensions/extensionAuthorityContext';
import { ServesGate } from './extensions/ServesGate';
import { fakeFindingService } from './checks/testing';
import type { ConnectionsApi } from './connections/api';
import { cardCalls } from './organization/cardTesting';
import type { OrganizationApi } from '../../shell/organization/contracts';
import type { GraphSource } from './relationships/graphHost';
import { ColumnLayoutsContext, createColumnLayouts } from '../../page/columnLayout';
import { fakeBackend } from '../../page/columnLayout/testing';
import { unusedVerbs } from './home/homeTesting';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import { fakeProblemsService } from './problems/testing';
import { windowViewFiles } from '../../shell/plugins-page/viewFiles';
import { createSourceDouble, link } from './relationships/testing';
import { NO_ROUTE, type HostRoute, type PageLink } from './pages/route';

// The host's schema pages, through the window: a type of the plugin's catalog that no page of the plugin claims is listed, and one of its objects shown and edited, by the host from the catalog alone. Only the lowest transport is replaced (`@wailsio/runtime`'s
// `Call` and `Events.On`), so the catalog, the binding views and what they are asked for are the runtime's own, and what the host opens and runs is read from the wire. The graph the Relationships section reads is a double, and the code editor is a stand-in
// that shows what the page gave it and takes what a test types: both are tested where they are made.

const hub = vi.hoisted((): { use: undefined | ((binding: unknown) => unknown) } => ({
  use: undefined,
}));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => {
  const original = await importOriginal<typeof RuntimeApi>();
  return {
    ...original,
    useGraphBinding: (binding: unknown) =>
      hub.use !== undefined
        ? hub.use(binding)
        : original.useGraphBinding(binding as Parameters<typeof original.useGraphBinding>[0]),
  };
});

vi.mock('@omniviewdev/kit', async (importOriginal) => ({
  ...(await importOriginal<typeof Kit>()),
  CodeEditor: (props: Kit.CodeEditorProps) => (
    <textarea
      aria-label={props.accessibleLabel}
      value={props.value}
      readOnly={props.readOnly}
      data-writes={String(props.onChange !== undefined)}
      data-language={props.language as string}
      data-schema={JSON.stringify(props.schema ?? null)}
      onChange={(event) => props.onChange?.(event.target.value, { history: false })}
    />
  ),
}));

vi.mock(
  import('../../../packages/omniviewdev-runtime/src/action/hostClient'),
  async (original) => ({
    ...(await original()),
    runDeleteBatch: vi.fn(),
    withdrawDeleteBatch: vi.fn(),
  }),
);
vi.mock('../../../packages/omniviewdev-runtime/src/action/host', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  GetHostActions: async () => hostCatalogWithDelete(),
  GetActions: async () => wire.actions,
}));

const contribution = vi.hoisted(() => vi.fn());
vi.mock(
  '../../../packages/omniviewdev-runtime/src/resource/v2/plugin-graph-client',
  async (original) => ({
    ...(await original<Record<string, unknown>>()),
    Contribution: contribution,
  }),
);

type WireCall = { readonly method: string; readonly args: readonly unknown[] };
const wire = await vi.hoisted(async () => {
  // A hoisted block runs before the file's static imports exist.
  const { readFileSync } = await import('node:fs');
  const path = await import('node:path');
  const ids = new Map<number, string>();
  const text = readFileSync(
    path.resolve(
      process.cwd(),
      'packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper.ts',
    ),
    'utf8',
  );
  for (const [, name, id] of text.matchAll(
    /export function (\w+)\([^)]*\)[^{]*\{\s*return \$Call\.ByID\((\d+)/g,
  )) {
    ids.set(Number(id), String(name));
  }

  // The view files the host admitted, and the revision of that listing (`backend/pkg/views`).
  const views = readFileSync(
    path.resolve(
      process.cwd(),
      'packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/views/service.ts',
    ),
    'utf8',
  );
  for (const [, id] of views.matchAll(/\$Call\.ByID\((\d+)/g)) {
    ids.set(Number(id), 'ListViews');
  }

  const files = { revision: 0, views: [] as unknown[] };
  const writeOnly: Record<string, unknown> = {};
  // What the host says of the connection, and what it answers when it is asked to start it.
  // `after` is run when the catalog has answered.
  const started = {
    checked: 'CONNECTED',
    start: (): { status: string; error: string } => ({ status: 'CONNECTED', error: '' }),
    after: undefined as (() => void) | undefined,
  };
  // What the host holds of a resource, by address key (`ShownResource`).
  const shown = new Map<string, unknown>();
  return {
    ids,
    calls: [] as WireCall[],
    handlers: new Map<string, Set<(event: { data: unknown }) => void>>(),
    types: [] as unknown[],
    writeOnly,
    files,
    covered: (): unknown => [],
    declared: (body: unknown): string[][] => everyName(body),
    views: 0,
    authority: 'a1',
    unresolved: false,
    preview: (): unknown => ({}),
    run: (): unknown => ({}),
    cancelled: [] as string[],
    shown,
    actions: [] as unknown[],
    ...started,
  };
});

const afterwards = <T,>(given: T): T => {
  wire.after?.();
  return given;
};

/** Every member of a transported body, as a host whose schema declares them all says them. */
function everyName(body: unknown, at: readonly string[] = []): string[][] {
  if (typeof body !== 'object' || body === null) {
    return [];
  }

  const { map, list, value } = body as {
    readonly map?: Record<string, unknown>;
    readonly list?: unknown[];
    readonly value?: unknown;
  };
  const members =
    map ??
    (typeof value === 'object' && value !== null && !Array.isArray(value) ? value : undefined);
  const items = list ?? (Array.isArray(value) ? value : []);
  return [
    ...items.flatMap((item, index) => everyName(item, [...at, String(index)])),
    ...Object.entries(members ?? {}).flatMap(([name, member]) => [
      [...at, name],
      ...everyName(member, [...at, name]),
    ]),
  ];
}

const answer = (method: string, args: readonly unknown[]): unknown => {
  switch (method) {
    // A copy, as the transport gives: the binding's models are written into what they read.
    case 'ListViews':
      return JSON.parse(JSON.stringify({ ...wire.files, refused: [], pending: [] })) as unknown;
    case 'CheckConnection':
      return {
        status: wire.checked,
        connection: { id: args[1], name: String(args[1]) },
        error: '',
        details: '',
      };
    case 'StartConnection':
      return { ...wire.start(), connection: { id: args[1], name: String(args[1]) }, details: '' };
    case 'Catalog':
      return afterwards({
        catalog: {
          provider: 'acme',
          revision: '1',
          types: wire.types,
          coverage: { kind: 'complete', paths: [] },
        },
        // The host knows of every type that it has no write-only value, unless a test says otherwise; `null` is a type it cannot yet say it of.
        writeOnly: Object.fromEntries(
          (wire.types as ReadonlyArray<{ readonly type: string }>).flatMap(({ type }) =>
            wire.writeOnly[type] === null ? [] : [[type, wire.writeOnly[type] ?? {}]],
          ),
        ),
      });
    case 'ResolveTarget': {
      if (wire.unresolved) {
        throw new Error('The backend said no.');
      }

      const request = args[1] as { readonly type: string };
      return {
        targetId: `target-${request.type}`,
        catalogRevision: '1',
        authority: { continuity: 'connectionLocal', limitations: [] },
        target: {
          route: { connection: 'north' },
          provider: 'acme',
          authority: wire.authority,
          type: request.type,
          scope: [{ dimension: 'bay', match: 'any' }],
          representation: 'raw',
        },
      };
    }

    case 'Open':
      return {
        viewId: `view-${String(++wire.views)}`,
        mode: 'snapshotAndUpdates',
        pullCursor: 'cursor',
        targetId: 't',
        target: { route: { connection: 'north' } },
      };
    case 'Preview':
      return wire.preview();
    case 'RunAsking':
      return wire.run();
    case 'ConcealedValues': {
      const { body } = JSON.parse(args[1] as string) as { readonly body: unknown };
      return Promise.resolve(wire.covered()).then((covered) => ({
        covered,
        declared: wire.declared(body),
      }));
    }

    case 'ColumnLabels':
      return (args[4] as readonly string[]).map(() => ({
        labels: (args[3] as readonly string[]).map(() => ({ state: 'value', value: 'general' })),
      }));
    case 'ShownResource':
      return (args[3] as ReadonlyArray<{ readonly key: string; readonly tests: unknown[] }>).map(
        ({ key, tests }) => ({
          labels: tests.map(() => 'yes'),
          resource: wire.shown.get(key) ?? null,
        }),
      );
    default:
      return {};
  }
};

/* oxlint-disable conventions/naming-convention */
/* oxlint-disable typescript/promise-function-async -- a Wails call answers a promise that has a `cancel` of its own, which an async function would wrap away; and `ByID` and `ByName` are Wails' names */
vi.mock('@wailsio/runtime', async (importOriginal) => {
  const actual = await importOriginal<Record<string, unknown>>();
  const asked = (method: string, args: unknown[]) => {
    wire.calls.push({ method, args });
    // A refusal the answer throws is a rejection of the call, as the host's is.
    return Object.assign(
      Promise.resolve().then(() => answer(method, args)),
      {
        cancel: async () => {
          wire.cancelled.push(method);
        },
      },
    );
  };

  return {
    ...actual,
    Call: {
      ...(actual.Call as Record<string, unknown>),
      ByID: (id: number, ...args: unknown[]) => asked(wire.ids.get(id) ?? `id:${String(id)}`, args),
      ByName: (name: string, ...args: unknown[]) =>
        asked(name.slice(name.lastIndexOf('.') + 1), args),
    },
    Events: {
      ...(actual.Events as Record<string, unknown>),
      On: (name: string, handler: (event: { data: unknown }) => void) => {
        const held = wire.handlers.get(name) ?? new Set();
        wire.handlers.set(name, held.add(handler));
        return () => held.delete(handler);
      },
    },
    // Asked before an apply is sent: a window that is no desktop one checks its connection again.
    System: { IsDesktop: () => false },
  };
});
/* oxlint-enable conventions/naming-convention */
/* oxlint-enable typescript/promise-function-async */

Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 600 : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: () => 1117,
});

// jsdom has no modal dialog: a stand-in that opens the element, as the attribute does (the editor is one).
const dialog = HTMLDialogElement.prototype as unknown as { showModal?: () => void };
dialog.showModal ??= function showModal(this: HTMLDialogElement) {
  this.setAttribute('open', '');
};

const MISSING =
  'This connection has no type with the ID \u201cnothing\u201d. It may have been removed.';

const hints: TypePresentation = {
  columns: [
    { id: 'size', title: 'Size', path: ['config', 'size'], cell: 'number', priority: 0 },
    { id: 'phase', title: 'Phase', path: ['phase'], cell: 'status', priority: 0 },
    { id: 'owner', title: '<b>Owner</b>', path: ['config', 'owner'], cell: 'text', priority: 1 },
    { id: 'ctor', title: 'Ctor', path: ['constructor'], cell: 'text', priority: 0 },
  ],
  createdField: ['made'],
  statusRoles: { Spinning: 'running' },
};

const typed = (
  type: string,
  displayName: string,
  presentation?: TypePresentation,
): ResourceType => ({
  type,
  displayName,
  identityDimensions: [{ name: 'bay', allowEmpty: false }],
  queryDimensions: [],
  representations: [{ id: 'raw', revision: '1' }],
  defaultRepresentation: 'raw',
  capabilities: [{ operation: 'enumerate', scope: [] }],
  ...(presentation === undefined ? {} : { presentation }),
});

/** A type whose plugin reads one object of it by its ID. */
const addressed = (
  type: string,
  displayName: string,
  patch: Partial<ResourceType> = {},
): ResourceType => ({
  ...typed(type, displayName),
  queryDimensions: [{ name: 'item', allowEmpty: false, selectsId: true }],
  ...patch,
});

const EDITABLE: ResourceType['capabilities'] = [
  { operation: 'enumerate', scope: [] },
  { operation: 'mutationUpdate', scope: [] },
];

const TYPES: readonly ResourceType[] = [
  addressed('valves', 'Valve', {
    capabilities: EDITABLE,
    presentation: { readOnlyPaths: [['uid']] },
  }),
  addressed('tanks', 'Tank', { capabilities: EDITABLE, history: { sensitive: true } }),
  addressed('racks', 'Rack', { capabilities: EDITABLE }),
  addressed('pumps', 'Pump', {
    presentation: {
      createdField: ['made'],
      statusField: ['phase'],
      statusRoles: { Spinning: 'running' },
      conditionsField: {
        path: ['checks'],
        type: 'name',
        status: 'ok',
        reason: 'why',
        message: 'note',
        time: 'at',
      },
    },
  }),
  addressed('vaults', 'Vault', { history: { sensitive: true } }),
  typed('sprockets', 'Sprocket', hints),
  typed('cogs', 'Cog'),
  typed('stamps', 'Stamp', { createdField: ['made'] }),
  typed('widgets', 'Widget'),
  typed('grouped', 'Grouped'),
  typed('quiet', 'Quiet', { list: 'none' }),
];

const listed: ListPageV1<(typeof WIDGETS)[number]> = {
  ...widgetPage('Widgets', answering(WIDGETS)),
  resourceType: 'type:acme/widgets',
};
const grouping: DetailPageV1 = {
  kind: 'detail',
  resourceType: 'type:acme/grouped',
  definition: {
    kind: 'Grouped',
    tile: { icon: 'box' },
    identity: { name: 'name' },
    list: { page: 'gadgets', label: 'Gadgets' },
    tabs: [{ id: 'overview', label: 'Overview' }],
  },
  usePage: () => ({
    source: {
      state: { kind: 'loading' },
      view: undefined,
      refreshing: false,
      refresh: async () => undefined,
    },
  }),
};

/** A list page that names a type of another provider claims nothing of this catalog's. */
const elsewhere: ListPageV1<(typeof WIDGETS)[number]> = {
  ...widgetPage('Cogs', answering(WIDGETS)),
  resourceType: 'type:elsewhere/cogs',
};
const entries: readonly PluginEntry[] = [
  {
    id: 'acme',
    name: 'Acme',
    phase: 'ready',
    contribution: acme({
      pages: { ...acme().pages, widgets: listed, gadgets: elsewhere, grouped: grouping },
    }),
  },
];

// The plugin store of the window: a test can take the plugin through a recovery.
const listeners = new Set<() => void>();
let held = entries;
const plugins = {
  getSnapshot: () => held,
  subscribe: (listener: () => void) => {
    listeners.add(listener);
    return () => {
      listeners.delete(listener);
    };
  },
};

const pluginIs = async (phase: 'loading' | 'ready') =>
  act(async () => {
    held = phase === 'ready' ? entries : [{ id: 'acme', name: 'Acme', phase }];
    for (const listener of listeners) {
      listener();
    }

    await Promise.resolve();
  });
const noShells: readonly never[] = [];

const at = (type: string, page = 'omniview.schema'): PageLink => ({
  plugin: 'acme',
  page,
  connection: 'north',
  params: { type },
});
/** The route of the host's page of the object `id` of `type`, in the bay `east`. */
const objectAt = (
  type: string,
  id = 'alpha',
  params: Readonly<Record<string, string>> = { 'scope.bay': '=east' },
): PageLink => ({
  plugin: 'acme',
  page: 'omniview.schema-object',
  connection: 'north',
  params: { type, id, ...params },
});

function show(
  link: HostRoute,
  client = new QueryClient({ defaultOptions: { queries: { refetchOnWindowFocus: false } } }),
  graph?: PluginHostProps['graph'],
  problemsService?: PluginHostProps['problemsService'],
  authority?: ExtensionAuthority,
  session?: PluginHostProps['session'],
  layouts?: ReturnType<typeof createColumnLayouts>,
) {
  // The window mounts one host of menus, which the menu of a tree's row is drawn in.
  const connections: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => ({
      acme: [{ connection: { id: 'north', name: 'North lab' }, readiness: 'CONNECTED' }],
    }),
    start: async () => ({ status: 'CONNECTED' }),
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
  };
  const host = (
    <PluginHost
      plugins={plugins}
      inventory="ready"
      link={link}
      onRetry={vi.fn()}
      onRetryInventory={vi.fn()}
      {...(graph === undefined ? {} : { graph })}
      {...(problemsService === undefined ? {} : { problemsService })}
      {...(authority === undefined ? {} : { connections })}
      {...(session === undefined ? {} : { session })}
      terminals={{ shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } }}
    />
  );
  const view = render(
    <MenuHost>
      <ColumnLayoutsContext.Provider value={layouts}>
        <QueryClientProvider client={client}>
          {authority === undefined ? (
            host
          ) : (
            <>
              <ServesGate authority={authority} />
              <ExtensionAuthorityContext.Provider value={authority}>
                {host}
              </ExtensionAuthorityContext.Provider>
            </>
          )}
        </QueryClientProvider>
      </ColumnLayoutsContext.Provider>
    </MenuHost>,
  );
  return { view, client, user: userEvent.setup() };
}

const LONG = { timeout: 8000 };
const opens = () =>
  wire.calls
    .filter((call) => call.method === 'Open')
    .map((call) => {
      const request = call.args[0] as { readonly binding: string; readonly projection?: string };
      return {
        binding: JSON.parse(request.binding) as Record<string, unknown>,
        projection:
          request.projection === undefined
            ? undefined
            : (JSON.parse(request.projection) as unknown),
      };
    });

const tell = async (name: string, data: unknown) =>
  act(async () => {
    for (const handler of wire.handlers.get(name) ?? []) {
      handler({ data });
    }

    await Promise.resolve();
  });

const text = (value: string): Value => ({ kind: 'string', value });
const map = (value: Record<string, Value>): Value => ({ kind: 'map', value });
/** A record as the host tells it to a reader that takes part of a body: partial, with what the source read (`read`) beside it. */
const record = (type: string, id: string, body: Value, read = 'complete') => ({
  key: `key-${id}`,
  addressKey: `address-${id}`,
  targetId: 't',
  route: { connection: 'north' },
  displayName: id,
  projectedFrom: read,
  record: {
    reference: {
      address: {
        provider: 'acme',
        authority: 'a1',
        type,
        scope: [{ dimension: 'bay', value: 'east' }],
        id,
      },
      incarnation: `${id}-1`,
    },
    ...tellBody(body),
    representation: { id: 'raw', revision: '1' },
    coverage: { kind: 'partial', paths: [], reason: 'Reader projection.' },
  },
});

/** Tells the view its records, and waits until the first of them is drawn: the runtime publishes a batch on the next frame. */
async function rows(records: ReadonlyArray<{ readonly displayName: string }>) {
  await waitFor(() => {
    expect(wire.calls.some((call) => call.method === 'Sync')).toBe(true);
  }, LONG);
  const viewId = `view-${String(wire.views)}`;
  const state = {
    phase: 'ready',
    freshness: 'live',
    coverage: 'complete',
    asOf: '2026-12-21T01:00:00Z',
    source: { owner: 'sessions', key: 'k' },
  };
  await tell('viewdata/batch', {
    events: [
      { viewId, viewGeneration: 'one', sequence: '1', kind: 'snapshot', records },
      {
        viewId,
        viewGeneration: 'one',
        sequence: '2',
        kind: 'snapshotEnd',
        status: {
          state: 'following',
          mode: 'snapshotAndUpdates',
          count: { kind: 'exact', value: '1' },
        },
        state,
      },
    ],
  });
  await screen.findByText(records[0].displayName, undefined, LONG);
}

/** The list's table, by its scroll region, which the page names with its title. */
const table = async (title: string) => screen.findByRole('region', { name: title }, LONG);
// Both without the column of the rows' menu buttons, which every list has.
const ofData = (cell: HTMLElement) => cell.getAttribute('data-ov-kind') !== 'menu';
const headers = (within_: HTMLElement) =>
  within(within_)
    .getAllByRole('columnheader')
    .filter(ofData)
    .map((header) => header.textContent?.trim())
    .filter(Boolean);
const cellsOf = (region: HTMLElement, name: string) =>
  within(within(region).getByRole('row', { name: new RegExp(name) }))
    .getAllByRole('cell')
    .filter(ofData)
    .map((cell) => cell.textContent);

const width = window.innerWidth;
beforeAll(() => {
  installPopover();
});
/** What the host tells of the plugins' view files from now on. The window's holder of them outlives a test, so each listing is newer than the last. */
const viewsAre = async (views: readonly unknown[]) => {
  wire.files.revision += 1;
  wire.files.views = [...views];
  const held = windowViewFiles();
  await tell('views:changed', { revision: wire.files.revision });
  await waitFor(() => {
    expect(held.getSnapshot()?.revision).toBe(wire.files.revision);
  }, LONG);
};

beforeEach(async () => {
  await viewsAre([]);
  // The handlers stay: the runtime subscribes to the views' events once for as long as a view it holds lingers.
  wire.calls.length = 0;
  wire.types = [...TYPES];
  wire.authority = 'a1';
  wire.writeOnly = {};
  wire.covered = () => [];
  wire.declared = everyName;
  wire.unresolved = false;
  wire.after = undefined;
  wire.checked = 'CONNECTED';
  wire.start = () => ({ status: 'CONNECTED', error: '' });
  held = entries;
  wire.shown.clear();
  wire.actions = [];
  hub.use = undefined;
  window.innerWidth = 1440;
});
afterEach(() => {
  cleanup();
  resetConnectionReadinessForTests();
  window.innerWidth = width;
  window.location.hash = '';
});

describe('the schema list of a type no page claims', () => {
  it('draws the name, the scope and the hinted columns, reads no schema, and asks for exactly the hinted paths', async () => {
    show(at('sprockets'));
    await rows([
      record(
        'sprockets',
        'alpha',
        map({
          config: map({
            size: { kind: 'int64', value: '12' },
            owner: map({ team: text('not a scalar') }),
          }),
          phase: text('Spinning'),
          made: { kind: 'timestamp', value: '2026-12-20T00:00:00Z' },
        }),
      ),
    ]);

    const region = await table('Sprocket');
    expect(headers(region)).toEqual([
      'Name',
      'Bay',
      'Age',
      'Size',
      'Phase',
      '<b>Owner</b>',
      'Ctor',
    ]);
    // The owner is a map and no member is called `constructor`: each is a dash, and nothing of a prototype is drawn.
    const drawn = cellsOf(region, 'alpha').join('|');
    expect(drawn).toContain('alpha|east|');
    expect(drawn).toContain('|12|Spinning|');
    expect(drawn).not.toContain('function');
    expect(drawn).not.toContain('not a scalar');

    expect(opens()).toEqual([
      {
        binding: expect.objectContaining({
          source: 'resources',
          plugin: 'acme',
          connection: 'north',
          type: 'sprockets',
        }),
        projection: {
          noBody: true,
          fields: ['/made', '/config/size', '/phase', '/config/owner', '/constructor'],
          displayName: true,
          conceal: true,
        },
      },
    ]);
    expect(
      wire.calls.map((call) => call.method).filter((method) => /schema/i.test(method)),
    ).toEqual([]);
  });

  it('has the name and the scope with no hints, and asks for no part of a body', async () => {
    show(at('cogs'));
    await rows([record('cogs', 'beta', map({}))]);
    expect(headers(await table('Cog'))).toEqual(['Name', 'Bay']);
    expect(opens()[0]?.projection).toEqual({ noBody: true, displayName: true });
  });

  it('draws a ticked column of another plugin on the list the host makes of a type', async () => {
    const offer: unknown = {
      id: 'pool',
      label: 'Pool',
      kind: 'cell',
      protocol: 'host/column@1',
      requests: [],
      value: { label: 'pool' },
    };
    const authority = new ExtensionAuthority();
    await authority.replaceSources([
      {
        id: 'gears',
        name: 'Gears',
        generation: 'one',
        ordinaryReady: false,
        manifest: JSON.stringify({
          schemaVersion: 2,
          id: 'gears',
          points: [],
          offers: [offer],
          bindings: [
            {
              offer: 'pool',
              target: 'host/list-column',
              when: [{ type: [{ provider: 'acme', type: 'sprockets' }] }],
            },
          ],
        }),
      },
    ]);
    const backend = fakeBackend({
      version: 1,
      lists: {
        'acme/type:acme/sprockets': { columns: [{ id: 'name' }, { id: 'offer:gears/pool@label' }] },
      },
    });
    const layouts = createColumnLayouts({
      backend,
      lifecycle: { onHide: () => () => undefined },
      report: vi.fn(),
    });
    layouts.activate();
    backend.answer();

    show(at('sprockets'), undefined, undefined, undefined, authority, undefined, layouts);
    await rows([record('sprockets', 'alpha', map({}))]);

    const region = await table('Sprocket');
    await waitFor(() => {
      expect(cellsOf(region, 'alpha').join('|')).toContain('general');
    }, LONG);
    expect(
      within(region).getByRole('columnheader', { name: 'Pool, from Gears' }),
    ).toBeInTheDocument();
  });

  it('draws no hinted value of a record that its source read only partly', async () => {
    show(at('sprockets'));
    const body = map({ phase: text('Spinning'), made: text('2026-12-20T00:00:00Z') });
    await rows([record('sprockets', 'whole', body), record('sprockets', 'part', body, 'partial')]);
    const region = await table('Sprocket');
    expect(cellsOf(region, 'whole').join('|')).toContain('Spinning');
    expect(cellsOf(region, 'part').join('|')).not.toContain('Spinning');
    expect(cellsOf(region, 'part').join('|')).toContain('part|east|');
  });

  it('binds nothing under the target of a connection that was replaced', async () => {
    show(at('cogs'));
    await rows([record('cogs', 'beta', map({}))]);
    await table('Cog');
    const before = opens().length;

    wire.unresolved = true;
    await tell('connection/status', {
      pluginID: 'acme',
      connectionID: 'north',
      status: 'CONNECTED',
    });
    expect(await screen.findByText('The type could not be read.', undefined, LONG)).toBeVisible();
    expect(opens()).toHaveLength(before);
  });

  it('draws the columns of the catalog that a revisit reads again, not those of the one it held', async () => {
    const first = show(at('cogs'));
    await rows([record('cogs', 'beta', map({}))]);
    await table('Cog');

    // The host has more to show: the page on screen keeps its columns.
    wire.types = [
      TYPES[0],
      typed('cogs', 'Cog', {
        columns: [{ id: 'teeth', title: 'Teeth', path: ['teeth'], cell: 'number', priority: 0 }],
      }),
      ...TYPES.slice(2),
    ];
    await tell('resource/catalog/presentation', {
      pluginId: 'acme',
      connectionId: 'north',
      type: 'cogs',
      withdrawn: false,
    });
    expect(headers(screen.getByRole('region', { name: 'Cog' }))).toEqual(['Name', 'Bay']);
    first.view.unmount();

    show(at('cogs'), first.client);
    await waitFor(() => {
      expect(headers(screen.getByRole('region', { name: 'Cog' }))).toEqual([
        'Name',
        'Bay',
        'Teeth',
      ]);
    }, LONG);
  });

  it('says a value the host left out of a row is hidden, and has no value of it to search or copy', async () => {
    wire.types = [
      typed('cogs', 'Cog', {
        columns: [
          { id: 'link', title: 'Link', path: ['config', 'link'], cell: 'text', priority: 0 },
        ],
      }),
      ...TYPES.slice(2),
    ];
    show(at('cogs'));
    await rows([
      Object.assign(record('cogs', 'beta', map({ config: map({ link: { kind: 'null' } }) })), {
        covered: ['/config/link'],
      }),
    ]);
    expect(await screen.findByRole('img', { name: 'Hidden: may be secret' }, LONG)).toBeVisible();
    expect(opens()[0]?.projection).toEqual({
      noBody: true,
      fields: ['/config/link'],
      displayName: true,
      conceal: true,
    });
  });

  it('says a status the host left out is hidden, and no dash that would say there is none', async () => {
    wire.types = [typed('cogs', 'Cog', { statusField: ['phase'] }), ...TYPES.slice(2)];
    show(at('cogs'));
    await rows([
      Object.assign(record('cogs', 'beta', map({ phase: { kind: 'null' } })), {
        covered: ['/phase'],
      }),
    ]);
    expect(await screen.findByRole('img', { name: 'Hidden: may be secret' }, LONG)).toBeVisible();
  });

  // A time long past and one not yet reached, so that no run of the test stands anywhere near the time the warning starts.
  it.each([
    ['2000-01-01T00:00:00Z', 'attention'],
    ['2999-01-01T00:00:00Z', 'info'],
  ])(
    'says Deleting over the condition of an object that was asked to go at %s',
    async (asked, role) => {
      wire.types = [
        typed('cogs', 'Cog', {
          leavingField: ['gone'],
          conditionsField: { path: ['checks'], type: 'name', status: 'ok' },
          statusConditions: [{ type: 'Ready', true: 'Ready' }],
          statusRoles: { Ready: 'healthy' },
        }),
        ...TYPES.slice(2),
      ];
      show(at('cogs'));
      await rows([
        record(
          'cogs',
          'beta',
          map({
            gone: text(asked),
            checks: list([map({ name: text('Ready'), ok: text('True') })]),
          }),
        ),
      ]);
      const region = await table('Cog');
      expect(cellsOf(region, 'beta').join('|')).toContain('Deleting');
      expect(within(region).getByText('Deleting').closest('[data-ov-role]')).toHaveAttribute(
        'data-ov-role',
        role,
      );
      expect(within(region).queryByText('Ready')).toBeNull();
      expect(opens()[0]?.projection).toMatchObject({ fields: expect.arrayContaining(['/gone']) });
    },
  );

  it('marks the name of an object that is leaving in a list of a type that says no status', async () => {
    wire.types = [typed('cogs', 'Cog', { leavingField: ['gone'] }), ...TYPES.slice(2)];
    show(at('cogs'));
    await rows([record('cogs', 'beta', map({ gone: text('2000-01-01T00:00:00Z') }))]);
    const region = await table('Cog');
    expect(headers(region)).toEqual(['Name', 'Bay']);
    expect(within(region).getByText(/^Deleting since /)).toBeInTheDocument();
  });

  // What a clock is at these tests; an object asked to go four minutes before it has a minute left to be neutral.
  const NOW = Date.parse('2026-12-21T12:00:00Z');
  const ago = (seconds: number) => new Date(NOW - seconds * 1000).toISOString();
  const roleOf = (element: HTMLElement) =>
    element.closest('[data-ov-role]')?.getAttribute('data-ov-role');

  it('turns into a warning on screen five minutes after it was asked to go, with nothing new read', async () => {
    vi.useFakeTimers({ now: NOW, shouldAdvanceTime: true });
    try {
      wire.types = [
        typed('cogs', 'Cog', { leavingField: ['gone'], statusField: ['phase'] }),
        ...TYPES.slice(2),
      ];
      show(at('cogs'));
      await rows([record('cogs', 'beta', map({ gone: text(ago(240)), phase: text('Spinning') }))]);
      const region = await table('Cog');
      expect(roleOf(within(region).getByText('Deleting'))).toBe('info');
      await act(async () => vi.advanceTimersByTimeAsync(60_000));
      expect(roleOf(within(region).getByText('Deleting'))).toBe('attention');
    } finally {
      vi.useRealTimers();
    }
  });

  it('takes no time of day without a zone, and not the empty time of Go, for a time of leaving', async () => {
    wire.types = [
      typed('cogs', 'Cog', { leavingField: ['gone'], statusField: ['phase'] }),
      ...TYPES.slice(2),
    ];
    show(at('cogs'));
    await rows([
      record('cogs', 'beta', map({ gone: text('2000-01-01T00:00:00'), phase: text('Spinning') })),
      record('cogs', 'gamma', map({ gone: text('0001-01-01T00:00:00Z'), phase: text('Turning') })),
    ]);
    const region = await table('Cog');
    expect(within(region).getByText('Spinning')).toBeInTheDocument();
    expect(within(region).getByText('Turning')).toBeInTheDocument();
    expect(within(region).queryByText('Deleting')).toBeNull();
  });

  it('finds an object that is leaving by the word in a list of a type that says no status', async () => {
    wire.types = [typed('cogs', 'Cog', { leavingField: ['gone'] }), ...TYPES.slice(2)];
    show(at('cogs'));
    await rows([
      record('cogs', 'beta', map({ gone: text('2000-01-01T00:00:00Z') })),
      record('cogs', 'gamma', map({})),
    ]);
    await userEvent
      .setup()
      .type(screen.getByRole('searchbox', { name: /^Search/ }), 'deleting{Enter}');
    await waitFor(() => {
      expect(within(screen.getByRole('region', { name: 'Cog' })).queryByText('gamma')).toBeNull();
    }, LONG);
    expect(
      within(screen.getByRole('region', { name: 'Cog' })).getByText('beta'),
    ).toBeInTheDocument();
  });

  it('keeps the title of the column that is the status, and says Deleting in it', async () => {
    wire.types = [
      typed('cogs', 'Cog', {
        leavingField: ['gone'],
        statusField: ['health'],
        columns: [
          { id: 'health', title: 'Health Status', path: ['health'], cell: 'status', priority: 0 },
        ],
      }),
      ...TYPES.slice(2),
    ];
    show(at('cogs'));
    await rows([
      record('cogs', 'beta', map({ gone: text('2000-01-01T00:00:00Z'), health: text('Healthy') })),
      record('cogs', 'gamma', map({ health: text('Degraded') })),
    ]);
    const region = await table('Cog');
    expect(headers(region)).toEqual(['Name', 'Bay', 'Health Status']);
    expect(cellsOf(region, 'beta').join('|')).toContain('Deleting');
    expect(cellsOf(region, 'gamma').join('|')).toContain('Degraded');
  });

  it('takes back the rows it was told of a list that is still read, when the host does', async () => {
    show(at('cogs'));
    await waitFor(() => {
      expect(wire.calls.some((call) => call.method === 'Sync')).toBe(true);
    }, LONG);
    const viewId = `view-${String(wire.views)}`;
    const state = {
      phase: 'loading',
      freshness: 'stale',
      coverage: 'partial',
      source: { owner: 'sessions', key: 'k' },
    };
    const status = {
      state: 'snapshotting',
      mode: 'snapshotAndUpdates',
      count: { kind: 'unknown' },
    };
    await tell('viewdata/batch', {
      events: [
        {
          viewId,
          viewGeneration: 'one',
          sequence: '1',
          kind: 'snapshot',
          records: [record('cogs', 'early', map({}))],
          status,
          state,
        },
      ],
    });
    await screen.findByText('early', undefined, LONG);

    await tell('viewdata/batch', {
      events: [
        {
          viewId,
          viewGeneration: 'one',
          sequence: '2',
          kind: 'reset',
          reset: { reason: 'sourceReset', message: 'Source snapshot was read again.' },
        },
      ],
    });
    await waitFor(() => {
      expect(screen.queryByText('early')).toBeNull();
    }, LONG);
  });

  it('adds the age only where the type says where its creation time is', async () => {
    show(at('stamps'));
    await rows([record('stamps', 'gamma', map({ made: text('2026-12-20T00:00:00Z') }))]);
    expect(headers(await table('Stamp'))).toEqual(['Name', 'Bay', 'Age']);
    expect(opens()[0]?.projection).toEqual({
      noBody: true,
      fields: ['/made'],
      displayName: true,
      conceal: true,
    });
  });

  it('draws one age where a hint is the age of the creation time', async () => {
    wire.types = [
      typed('stamps', 'Stamp', {
        createdField: ['made'],
        columns: [{ id: 'since', title: 'Since', path: ['made'], cell: 'age', priority: 0 }],
      }),
    ];
    show(at('stamps'));
    await rows([record('stamps', 'gamma', map({ made: text('2026-12-20T00:00:00Z') }))]);
    expect(headers(await table('Stamp'))).toEqual(['Name', 'Bay', 'Since']);
  });

  it('keeps a wide-screen column off a narrow window', async () => {
    window.innerWidth = 1280;
    show(at('sprockets'));
    await rows([record('sprockets', 'alpha', map({}))]);
    expect(headers(await table('Sprocket'))).toEqual([
      'Name',
      'Bay',
      'Age',
      'Size',
      'Phase',
      'Ctor',
    ]);
  });

  it('takes a withdrawn hint away, and draws what the catalog has of the type now', async () => {
    show(at('sprockets'));
    await rows([record('sprockets', 'alpha', map({ phase: text('Spinning') }))]);
    const region = await table('Sprocket');
    expect(headers(region)).toContain('Phase');

    wire.types = [
      typed('sprockets', 'Sprocket', {
        columns: [
          ...hints.columns!.slice(0, 1),
          { id: 'late', title: 'Late', path: ['late'], cell: 'text', priority: 0 },
        ],
        statusRoles: hints.statusRoles,
      }),
      ...TYPES.slice(1),
    ];
    await tell('resource/catalog/presentation', {
      pluginId: 'acme',
      connectionId: 'north',
      type: 'sprockets',
      withdrawn: true,
    });
    await waitFor(() => {
      expect(wire.calls.filter((call) => call.method === 'Catalog')).toHaveLength(2);
    }, LONG);
    await waitFor(() => {
      expect(headers(screen.getByRole('region', { name: 'Sprocket' }))).not.toContain('Phase');
    }, LONG);
    // The new type says no creation time either, so the age goes with it.
    expect(headers(screen.getByRole('region', { name: 'Sprocket' }))).toEqual([
      'Name',
      'Bay',
      'Size',
      'Late',
    ]);
  });

  it.each([
    ['a list page of the plugin names', 'widgets'],
    ['a detail page whose list is a page of the plugin names', 'grouped'],
    ['the plugin says is listed only where it lists it', 'quiet'],
  ])('is not available for a type that %s', async (_case, type) => {
    show(at(type));
    expect(await screen.findByText('This list is not available.', undefined, LONG)).toBeVisible();
    expect(opens()).toEqual([]);
  });

  it('is titled in words for a type the catalog does not have, with the ID beside the finding', async () => {
    show(at('nothing'));
    expect(await screen.findByText(MISSING, undefined, LONG)).toBeVisible();
    expect(screen.getByRole('heading', { name: 'Type not found' })).toBeVisible();
    expect(screen.getByRole('tab', { name: /^Type not found/ })).toBeVisible();
    expect(opens()).toEqual([]);
  });

  it("links a name to the host's page of the object", async () => {
    const { user } = show(at('cogs'));
    await rows([record('cogs', 'beta', map({}))]);
    await user.click(await screen.findByRole('link', { name: 'beta' }, LONG));
    expect(await screen.findByRole('heading', { level: 1, name: 'beta' }, LONG)).toBeVisible();
  });
});

/** Tells the view of a point read its one record, and waits until the object's identity is drawn. */
async function object(told: unknown) {
  await tellObject(told);
  await waitFor(() => {
    expect(document.querySelector('[data-detail-section="identity"]')).not.toBeNull();
  }, LONG);
}

/** Tells the view of a point read its one record. */
async function tellObject(told: unknown) {
  await waitFor(() => {
    expect(wire.calls.some((call) => call.method === 'Sync')).toBe(true);
  }, LONG);
  const viewId = `view-${String(wire.views)}`;
  const state = {
    phase: 'ready',
    freshness: 'live',
    coverage: 'complete',
    asOf: '2026-12-21T01:00:00Z',
    source: { owner: 'sessions', key: 'k' },
  };
  await tell('viewdata/batch', {
    events: [
      { viewId, viewGeneration: 'one', sequence: '1', kind: 'snapshot', records: [told] },
      {
        viewId,
        viewGeneration: 'one',
        sequence: '2',
        kind: 'snapshotEnd',
        status: {
          state: 'following',
          mode: 'snapshotAndUpdates',
          count: { kind: 'exact', value: '1' },
        },
        state,
      },
    ],
  });
}

/** A record as a point read tells it: the whole object, unless `coverage` says the source read part of it. */
const whole = (type: string, id: string, body: Value, coverage = 'complete') => ({
  key: `key-${id}`,
  addressKey: `address-${id}`,
  targetId: 't',
  route: { connection: 'north' },
  record: {
    reference: {
      address: {
        provider: 'acme',
        authority: 'a1',
        type,
        scope: [{ dimension: 'bay', value: 'east' }],
        id,
      },
      incarnation: `${id}-1`,
    },
    ...tellBody(body),
    representation: { id: 'raw', revision: '1' },
    coverage: { kind: coverage, paths: [] },
  },
});

const list = (value: readonly Value[]): Value => ({ kind: 'list', value });
const sections = () =>
  [...document.querySelectorAll('[data-detail-section]')].map((section) =>
    section.getAttribute('data-detail-section'),
  );
const section = (id: string) => {
  const found = document.querySelector<HTMLElement>(`[data-detail-section="${id}"]`);
  expect(found, id).not.toBeNull();

  return found!;
};

/** The value of the pair of the identity section under `label`. */
const pair = (label: string) =>
  within(section('identity')).getByText(label, { selector: 'dt' })
    .nextElementSibling as HTMLElement;
const schemaCalls = () => opens().filter(({ binding }) => binding.source === 'schema');
const reads = () =>
  wire.calls
    .map((call) => call.method)
    .filter((method) =>
      [
        'Get',
        'Enumerate',
        'List',
        'Schema',
        'SchemaFields',
        'EditorSchema',
        'Run',
        'Mutate',
      ].includes(method),
    );

const PUMP = map({
  made: { kind: 'timestamp', value: '2026-12-20T00:00:00Z' },
  phase: text('Spinning'),
  checks: list([
    map({
      name: text('Ready'),
      ok: text('True'),
      why: text('Primed'),
      note: text('<a href="https://elsewhere.example">all good</a>'),
      at: text('2026-12-20T00:00:00Z'),
    }),
    map({ name: list([]) }),
  ]),
  config: map({
    size: { kind: 'int64', value: '9007199254740993' },
    peer: text('https://elsewhere.example/cogs/1'),
  }),
  note: text('hand-written'),
});

/** The window's graph sources over a graph double that says one neighbour of the object, and keeps what it was asked. */
function related() {
  const { source, asked, double } = createSourceDouble(
    neighbourhood(
      [node('pumps', 'alpha', 0, 'live', [['bay', 'east']]), node('cogs', 'c', 1)],
      [link(0, 1, 'uses', { origin: 'live', from: '' })],
    ),
  );
  hub.use = double.use as (binding: unknown) => unknown;
  const recorded = recordedState([]);
  const sources: GraphSource = {
    ...source,
    recorded: {
      getSnapshot: () => recorded,
      subscribe: () => () => undefined,
      markNoticed: async () => undefined,
    },
    offered: () => true,
  };
  return { sources, asked };
}

/** Tells the open schema view an event: its state, and the answer when the event carries one. */
async function schemaEvent(
  sequence: string,
  state: Readonly<Record<string, string>>,
  answered?: string,
) {
  const schema =
    answered === undefined
      ? {}
      : {
          schema: {
            type: 'pumps',
            target: { representation: { id: 'raw', revision: '1' } },
            observation: answered,
            status: 'available',
            root: '#/definitions/n1',
            document: {
              documentId: answered,
              schema: { definitions: { n1: { description: answered } } },
            },
          },
        };
  await tell('viewdata/batch', {
    events: [
      {
        viewId: `view-${String(wire.views)}`,
        viewGeneration: 'one',
        sequence,
        kind: 'schema',
        ...schema,
        state: { asOf: '2026-12-21T01:00:00Z', source: { owner: 'catalog', key: 'k' }, ...state },
      },
    ],
  });
}

/** Opens the menu of the row of a tree that is named, and copies its path. */
async function copyPath(user: ReturnType<typeof userEvent.setup>, field: string, row: RegExp) {
  fireEvent.contextMenu(within(section(`field:${field}`)).getByRole('treeitem', { name: row }), {
    button: 2,
  });
  await user.click(await screen.findByRole('menuitem', { name: 'Copy path' }, LONG));
}

describe('the schema page of one object with a view file of its plugin', () => {
  const FILE = {
    plugin: 'acme',
    provider: 'acme',
    type: 'pumps',
    representations: ['raw'],
    sections: [
      {
        id: 'machine',
        kind: 'facts',
        title: 'Machine',
        rows: [
          { id: 'note', label: 'Note', value: '/note' },
          { id: 'gone', label: 'Gone', value: '/gone' },
        ],
      },
      {
        id: 'load',
        kind: 'meters',
        title: 'Load',
        meters: [{ id: 'size', label: 'Size', value: '/config/size' }],
      },
      {
        id: 'checks',
        kind: 'table',
        title: 'Checks',
        items: '/checks',
        columns: [{ id: 'name', title: 'Name', value: '/name' }],
      },
    ],
  };
  const drawn = ['view:machine', 'view:load', 'view:checks', 'conditions'];

  it('draws the sections of the file and the conditions it does not name, with no trees and no identity it does not place', async () => {
    await viewsAre([FILE]);
    show(objectAt('pumps'));
    await tellObject(whole('pumps', 'alpha', PUMP));

    await waitFor(() => {
      expect(within(section('view:machine')).getByText('hand-written')).toBeInTheDocument();
    }, LONG);
    expect(sections()).toEqual(drawn);
    expect(
      within(section('view:machine')).getByRole('img', { name: 'Not applicable' }),
    ).toBeInTheDocument();
    expect(
      within(section('conditions')).getByRole('button', { name: /Ready/ }),
    ).toBeInTheDocument();
    expect(schemaCalls()).toEqual([]);
  });

  it('has the same sections and rows before the values are judged as after, and keeps them when the file changes while the page is open', async () => {
    const { promise, resolve } = Promise.withResolvers<string[][]>();
    wire.covered = async () => promise;
    await viewsAre([{ ...FILE, sections: [...FILE.sections, { id: 'fields', kind: 'fields' }] }]);
    show(objectAt('pumps'));
    await tellObject(whole('pumps', 'alpha', PUMP));
    await new Promise((done) => setTimeout(done, 1000));

    await waitFor(() => {
      expect(sections()).toEqual(drawn);
    }, LONG);
    const labels = () =>
      [...section('view:machine').querySelectorAll('dt')].map((label) => label.textContent);
    expect(labels()).toEqual(['Note', 'Gone']);
    expect(within(section('view:machine')).getAllByRole('img', { name: 'Loading' })).toHaveLength(
      2,
    );

    await act(async () => {
      resolve([['note']]);
      await promise;
    });
    await waitFor(() => {
      expect(sections()).toEqual([...drawn, 'field:config', 'field:fields']);
    }, LONG);
    expect(labels()).toEqual(['Note', 'Gone']);
    expect(
      within(section('view:machine')).getByRole('img', { name: 'Hidden' }),
    ).toBeInTheDocument();
    expect(section('view:machine').textContent).not.toContain('hand-written');

    await viewsAre([]);
    expect(sections()).toEqual([...drawn, 'field:config', 'field:fields']);
  });

  it('draws the trees a file does not place where the host names no conditions of the type, and keeps them when it names them later', async () => {
    const hint = { createdField: ['made'], statusField: ['phase'] };
    wire.types = [addressed('pumps', 'Pump', { presentation: hint }), ...TYPES.slice(1)];
    await viewsAre([FILE]);
    show(objectAt('pumps'));
    await tellObject(whole('pumps', 'alpha', PUMP));
    await waitFor(() => {
      expect(sections()).toContain('field:checks');
    }, LONG);
    const first = sections();

    wire.types = [
      addressed('pumps', 'Pump', {
        presentation: {
          ...hint,
          conditionsField: { path: ['checks'], type: 'name', status: 'ok' },
        },
      }),
      ...TYPES.slice(1),
    ];
    await changed('pumps');
    await new Promise((done) => setTimeout(done, 200));
    expect(sections()).toEqual(first);
  });

  it.each([
    ['another representation', { ...FILE, representations: ['other'] }],
    ['another plugin\u2019s own type', { ...FILE, plugin: 'gears', provider: 'gears' }],
    ['another type', { ...FILE, type: 'cogs' }],
  ])('draws the page of today where the file is for %s', async (_, file) => {
    await viewsAre([file]);
    show(objectAt('pumps'));
    await object(whole('pumps', 'alpha', PUMP));
    await waitFor(() => {
      expect(sections()).toEqual(['identity', 'conditions', 'field:config', 'field:fields']);
    }, LONG);
  });

  it('shows the first rows of a long table and the rest on request', async () => {
    await viewsAre([FILE]);
    show(objectAt('pumps'));
    await tellObject(
      whole(
        'pumps',
        'alpha',
        map({
          checks: list(
            Array.from({ length: 25 }, (_, at) =>
              map({ name: text(`check-${String(at)}`), ok: text('True') }),
            ),
          ),
        }),
      ),
    );
    const more = () =>
      within(section('view:checks')).queryByRole('button', { name: 'Show 5 more rows' });
    await waitFor(() => {
      expect(more()).toBeInTheDocument();
    }, LONG);
    fireEvent.click(more()!);
    expect(more()).not.toBeInTheDocument();
    await waitFor(() => {
      expect(document.activeElement).toHaveAttribute('aria-rowindex', '22');
    });
  });

  it('draws no file for a type that is marked sensitive', async () => {
    await viewsAre([{ ...FILE, type: 'vaults' }]);
    show(objectAt('vaults'));
    expect(
      await screen.findByText(
        'This type is marked sensitive, so its values are not shown.',
        undefined,
        LONG,
      ),
    ).toBeVisible();
    expect(sections()).toEqual(['identity']);
    expect(opens()).toEqual([]);
  });
});

describe('the schema page of one object', () => {
  it('reads that one object, and draws identity, status, conditions, a tree of each other field and the relationships, with no schema read', async () => {
    show(objectAt('pumps'), undefined, related().sources);
    await object(whole('pumps', 'alpha', PUMP));

    await waitFor(() => {
      expect(sections()).toEqual([
        'identity',
        'conditions',
        'field:config',
        'field:fields',
        'host/relationships',
      ]);
    }, LONG);
    expect(screen.getByRole('heading', { level: 1, name: 'alpha' })).toBeVisible();
    expect(pair('Name')).toHaveTextContent('alpha');
    expect(pair('Bay')).toHaveTextContent('east');
    expect(pair('Status')).toHaveTextContent('Spinning');
    expect(pair('Status').querySelector('[data-ov-role]')).toHaveAttribute(
      'data-ov-role',
      'running',
    );
    const conditions = within(section('conditions'));
    expect(conditions.getByRole('list', { name: 'Conditions' })).toBeInTheDocument();
    expect(conditions.getByRole('button', { name: /Ready/ })).toHaveTextContent(
      'True \u00b7 Primed',
    );
    // A value of the record is text: no link is made of what it holds.
    expect(conditions.getByRole('button', { name: /Ready/ })).toHaveAttribute(
      'data-ov-tip',
      '<a href="https://elsewhere.example">all good</a>',
    );
    expect(within(section('field:config')).getByText('9007199254740993n')).toBeInTheDocument();
    expect(document.querySelector('a[href*="elsewhere.example"]')).toBeNull();

    // The host checks what the page checked, against its own catalog, at every open.
    expect(opens().map(({ binding }) => binding)).toEqual([
      expect.objectContaining({
        source: 'object',
        plugin: 'acme',
        require: 'pointNotSensitive',
        subject: {
          route: { connection: 'north' },
          reference: {
            address: {
              provider: 'acme',
              authority: 'a1',
              type: 'pumps',
              scope: [{ dimension: 'bay', value: 'east' }],
              id: 'alpha',
            },
          },
        },
      }),
    ]);
    expect(reads()).toEqual([]);
  });

  it('says Deleting in the header and the Status row of an object that is leaving, with since when', async () => {
    wire.types = [
      addressed('pumps', 'Pump', {
        presentation: {
          ...TYPES.find(({ type }) => type === 'pumps')!.presentation,
          leavingField: ['gone'],
        },
      }),
      ...TYPES.filter(({ type }) => type !== 'pumps'),
    ];
    show(objectAt('pumps'), undefined, related().sources);
    await object(
      whole(
        'pumps',
        'alpha',
        map({
          ...(PUMP as { readonly value: Record<string, Value> }).value,
          gone: text('2000-01-01T00:00:00Z'),
        }),
      ),
    );

    await waitFor(() => {
      expect(pair('Status')).toHaveTextContent('Deleting');
    }, LONG);
    expect(pair('Status').querySelector('[data-ov-role]')).toHaveAttribute(
      'data-ov-role',
      'attention',
    );
    expect(screen.getByText(/^Deleting for \d+/)).toBeVisible();
  });

  const leavingPump = async (gone: string) => {
    wire.types = [
      addressed('pumps', 'Pump', {
        presentation: {
          ...TYPES.find(({ type }) => type === 'pumps')!.presentation,
          leavingField: ['gone'],
        },
      }),
      ...TYPES.filter(({ type }) => type !== 'pumps'),
    ];
    show(objectAt('pumps'), undefined, related().sources);
    return object(
      whole(
        'pumps',
        'alpha',
        map({ ...(PUMP as { readonly value: Record<string, Value> }).value, gone: text(gone) }),
      ),
    );
  };

  it('turns the Status row and the header into a warning five minutes on, with nothing new read', async () => {
    vi.useFakeTimers({ now: Date.parse('2026-12-21T12:00:00Z'), shouldAdvanceTime: true });
    try {
      await leavingPump('2026-12-21T11:56:00Z');
      await waitFor(() => {
        expect(pair('Status')).toHaveTextContent('Deleting');
      }, LONG);
      expect(pair('Status').querySelector('[data-ov-role]')).toHaveAttribute(
        'data-ov-role',
        'info',
      );
      await act(async () => vi.advanceTimersByTimeAsync(60_000));
      expect(pair('Status').querySelector('[data-ov-role]')).toHaveAttribute(
        'data-ov-role',
        'attention',
      );
      expect(screen.getByText('Deleting for 5m').closest('[data-ov-role]')).toHaveAttribute(
        'data-ov-role',
        'attention',
      );
    } finally {
      vi.useRealTimers();
    }
  });

  it('says only Deleting of a time the clock of this computer has not reached, and keeps the status the object reports in its trees', async () => {
    await leavingPump('2999-01-01T00:00:00Z');
    await waitFor(() => {
      expect(pair('Status')).toHaveTextContent('Deleting');
    }, LONG);
    expect(screen.queryByText(/^Deleting for/)).toBeNull();
    expect(screen.getAllByText('Deleting').length).toBeGreaterThan(1);
    // A person looks at what the object last reported when its delete hangs.
    expect(screen.getByText('Spinning')).toBeInTheDocument();
  });

  it('lists the findings of the object it read, after its values', async () => {
    const reference = {
      address: {
        provider: 'acme',
        authority: 'a1',
        type: 'pumps',
        scope: [{ dimension: 'bay', value: 'east' }],
        id: 'alpha',
      },
    };
    const findings = fakeFindingService();
    findings.ofResources([
      {
        id: 'r-1',
        source: 'checks',
        key: 'f:f-1',
        severity: 'error',
        label: 'Pump runs dry',
        title: 'pump alpha runs dry.',
        sourceName: 'acme',
        targetName: 'alpha',
        subject: { kind: 'resource', plugin: 'acme', connection: 'north', reference },
        firstSeen: '',
        lastSeen: '',
        count: 1,
        state: 'open',
      },
    ]);
    show(objectAt('pumps'), undefined, undefined, fakeProblemsService(findings).api);
    await object(whole('pumps', 'alpha', PUMP));

    await waitFor(() => {
      expect(section('host/findings').textContent).toContain('Pump runs dry');
    }, LONG);
    // After what identifies the object and its conditions, before the field by field trees.
    expect(sections()).toEqual([
      'identity',
      'conditions',
      'host/findings',
      'field:config',
      'field:fields',
    ]);
  });

  it('shows a status word the type gives no role with the info role, cuts a long one, and draws a dash for a wrong shape', async () => {
    show(objectAt('pumps'));
    await object(
      whole(
        'pumps',
        'alpha',
        map({ phase: text(`Wobbling ${'x'.repeat(400)}`), made: { kind: 'int64', value: '7' } }),
      ),
    );
    const status = pair('Status');
    expect(status.querySelector('[data-ov-role]')).toHaveAttribute('data-ov-role', 'info');
    expect(status.textContent).toHaveLength(128);
    expect(status.textContent).toMatch(/^Wobbling x+…$/);
    expect(within(pair('Age')).getByRole('img', { name: 'Not applicable' })).toHaveTextContent('—');
  });

  it('draws a dash for a status that is no scalar and for conditions that are no list', async () => {
    show(objectAt('pumps'));
    await object(whole('pumps', 'alpha', map({ phase: map({}), checks: text('broken') })));
    expect(within(pair('Status')).getByRole('img', { name: 'Not applicable' })).toHaveTextContent(
      '—',
    );
    expect(
      within(section('conditions')).getByRole('img', { name: 'Not applicable' }),
    ).toHaveTextContent('—');
  });

  it('shows the whole object read-only in Raw, and reads the schema only then, once', async () => {
    const { user } = show(objectAt('pumps'));
    await object(whole('pumps', 'alpha', PUMP));
    expect(schemaCalls()).toEqual([]);

    await user.click(screen.getByRole('tab', { name: 'Raw' }));
    const raw = await screen.findByRole('textbox', { name: 'Raw object' }, LONG);
    expect(raw).toHaveAttribute('readonly');
    expect(raw).toHaveAttribute('data-writes', 'false');
    expect(raw).toHaveAttribute('data-language', 'yaml');
    expect((raw as HTMLTextAreaElement).value).toContain('size: 9007199254740993\n');
    expect(screen.queryByRole('button', { name: /save|edit|apply/i })).toBeNull();
    await waitFor(() => {
      expect(schemaCalls()).toHaveLength(1);
    }, LONG);
    expect(schemaCalls()[0]?.binding).toEqual(
      expect.objectContaining({ plugin: 'acme', connection: 'north', type: 'pumps' }),
    );
    await answerSchema(SCHEMA);

    await user.click(screen.getByRole('tab', { name: 'Overview' }));
    await user.click(screen.getByRole('tab', { name: 'Raw' }));
    expect(await screen.findByRole('textbox', { name: 'Raw object' }, LONG)).toBeVisible();
    expect(schemaCalls()).toHaveLength(1);
    expect(reads()).toEqual([]);
  });

  it.each([
    [
      'the plugin cannot read by its ID',
      'cogs',
      'This plugin cannot read one object of this type by its ID, so its values are not shown.',
    ],
    [
      'is marked sensitive',
      'vaults',
      'This type is marked sensitive, so its values are not shown.',
    ],
  ])(
    'names an object of a type that %s, says why it shows no more, and reads nothing',
    async (_case, type, notice) => {
      const graph = related();
      show(objectAt(type), undefined, graph.sources);
      expect(await screen.findByText(notice, undefined, LONG)).toBeVisible();
      expect(screen.getByRole('heading', { level: 1, name: 'alpha' })).toBeVisible();
      expect(pair('Bay')).toHaveTextContent('east');
      expect(sections()).toEqual(['identity']);
      expect(screen.queryByRole('tab', { name: 'Raw' })).toBeNull();
      expect(opens()).toEqual([]);
      expect(reads()).toEqual([]);
      // A live neighbourhood is read from the plugin's collections.
      await act(async () => {
        const { promise, resolve } = Promise.withResolvers<void>();
        requestAnimationFrame(() =>
          requestAnimationFrame(() => {
            resolve();
          }),
        );
        await promise;
      });
      expect(graph.asked).toEqual([]);
    },
  );

  it('lists the findings of an object whose values it shows none of, by the address the route names', async () => {
    const reference = {
      address: {
        provider: 'acme',
        authority: 'a1',
        type: 'vaults',
        scope: [{ dimension: 'bay', value: 'east' }],
        id: 'alpha',
      },
    };
    const findings = fakeFindingService();
    findings.ofResources([
      {
        id: 'r-1',
        source: 'checks',
        key: 'f:f-1',
        severity: 'error',
        label: 'Vault is open',
        title: 'vault alpha is open.',
        sourceName: 'acme',
        targetName: 'alpha',
        subject: { kind: 'resource', plugin: 'acme', connection: 'north', reference },
        firstSeen: '',
        lastSeen: '',
        count: 1,
        state: 'open',
      },
    ]);
    show(objectAt('vaults'), undefined, undefined, fakeProblemsService(findings).api);

    await waitFor(() => {
      expect(section('host/findings').textContent).toContain('Vault is open');
    }, LONG);
    expect(opens()).toEqual([]);
  });

  it('draws no value of an object that its source read only partly', async () => {
    const graph = related();
    const { user } = show(objectAt('pumps'), undefined, graph.sources);
    await object(whole('pumps', 'alpha', PUMP, 'partial'));
    expect(
      screen.getByText('Only part of this object was read, so its values are not shown.'),
    ).toBeVisible();
    expect(sections()).toEqual(['identity']);
    await user.click(screen.getByRole('tab', { name: 'Raw' }));
    expect(
      await screen.findByText(
        'Only part of this object was read, so its values are not shown.',
        undefined,
        LONG,
      ),
    ).toBeVisible();
    expect(screen.queryByRole('textbox')).toBeNull();
    expect(document.body.textContent).not.toContain('hand-written');
    expect(document.body.textContent).not.toContain('Spinning');
    expect(schemaCalls()).toEqual([]);
    expect(graph.asked).toEqual([]);
  });

  it('copies the path of a row from the root of the object, not from its field', async () => {
    const { user } = show(objectAt('pumps'));
    await object(
      whole(
        'pumps',
        'alpha',
        map({ 'a/b~c': map({ replicas: text('two') }), note: text('hand-written') }),
      ),
    );

    await copyPath(user, 'a/b~c', /^Replicas/);
    expect(await navigator.clipboard.readText()).toBe('/a~1b~0c/replicas');
    await copyPath(user, 'fields', /^Note/);
    expect(await navigator.clipboard.readText()).toBe('/note');
  });

  it('gives the editor hover help only from a schema the binding vouches for now', async () => {
    const { user } = show(objectAt('pumps'));
    await object(whole('pumps', 'alpha', PUMP));
    const synced = wire.calls.filter((call) => call.method === 'Sync').length;
    await user.click(screen.getByRole('tab', { name: 'Raw' }));
    const raw = await screen.findByRole('textbox', { name: 'Raw object' }, LONG);
    await waitFor(() => {
      expect(wire.calls.filter((call) => call.method === 'Sync')).toHaveLength(synced + 1);
    }, LONG);
    const help = () => raw.getAttribute('data-schema');
    const ready = { phase: 'ready', freshness: 'live', coverage: 'complete' };

    await schemaEvent('1', ready, 'first');
    await waitFor(() => {
      expect(help()).toContain('first');
    }, LONG);
    await schemaEvent('2', { phase: 'failed', freshness: 'stale', coverage: 'unknown' });
    await waitFor(() => {
      expect(help()).toBe('null');
    }, LONG);
    // Ready again with no answer: what is held is still the answer from before the failure.
    await schemaEvent('3', ready);
    expect(help()).toBe('null');
    await schemaEvent('4', ready, 'second');
    await waitFor(() => {
      expect(help()).toContain('second');
    }, LONG);
  });

  it.each<[string, HostRoute]>([
    ['of a type that a detail page of the plugin claims', objectAt('grouped')],
    ['of a type the plugin does not serve', objectAt('nothing')],
    ['that lacks a dimension of the object', objectAt('pumps', 'alpha', {})],
    [
      'with a dimension the type has not',
      objectAt('pumps', 'alpha', { 'scope.bay': '=east', 'scope.deck': '=one' }),
    ],
    [
      'with a dimension that is not written as a value',
      objectAt('pumps', 'alpha', { 'scope.bay': 'east' }),
    ],
    [
      'with no value for a dimension that needs one',
      objectAt('pumps', 'alpha', { 'scope.bay': '=' }),
    ],
    ['with no id', objectAt('pumps', '')],
  ])('is not available, and reads nothing, for a route %s', async (_case, route) => {
    show(route);
    expect(
      await screen.findByText(
        /A detail page for this type is not available\.|has no type with the ID/,
        undefined,
        LONG,
      ),
    ).toBeVisible();
    expect(opens()).toEqual([]);
  });
});

const int = (value: string): Value => ({ kind: 'int64', value });
const VALVE = map({
  size: int('9007199254740993'),
  label: text('old'),
  phase: text('Open'),
  uid: text('u-1'),
});
/** A rack: a list of slots, each with a value the server owns, a token nobody reads back and a member the server owns in one branch of a union. */
const RACK_SCHEMA = {
  $ref: '#/definitions/n1',
  definitions: {
    n1: {
      type: 'object',
      required: ['token'],
      properties: {
        label: { $ref: '#/definitions/n2' },
        token: { $ref: '#/definitions/n3' },
        slots: { $ref: '#/definitions/n4' },
        mark: { $ref: '#/definitions/n6' },
      },
    },
    n2: { type: 'string' },
    n3: { type: 'string', writeOnly: true },
    n4: { type: 'array', items: { $ref: '#/definitions/n5' } },
    n5: {
      type: 'object',
      properties: {
        id: { type: 'integer' },
        name: { type: 'string' },
        serial: { type: 'string', readOnly: true },
      },
    },
    n6: { type: 'string', anyOf: [{ readOnly: true }, {}] },
  },
};

const uint = (value: string): Value => ({ kind: 'uint64', value });
const slot = (n: string, name: string): Value =>
  map({ id: uint(n), name: text(name), serial: text(`s-${n}`) });
const RACK = map({
  label: text('old'),
  slots: list([slot('1', 'a'), slot('2', 'b')]),
  mark: text('m'),
});
const rack = (body: Value, revision = '41') => {
  const told = valve(body, revision);
  return {
    ...told,
    record: {
      ...told.record,
      reference: {
        ...told.record.reference,
        address: { ...told.record.reference.address, type: 'racks' },
      },
    },
  };
};

const SCHEMA = {
  $ref: '#/definitions/n1',
  definitions: {
    n1: {
      type: 'object',
      properties: {
        bore: { $ref: '#/definitions/n2' },
        label: { $ref: '#/definitions/n3' },
        seal: { $ref: '#/definitions/n4' },
      },
    },
    n2: { type: 'integer' },
    n3: { type: 'string' },
    n4: { type: 'string', readOnly: true },
  },
};

/** The record of a valve as a point read tells it, at a revision of the source. */
const valve = (body: Value, revision = '41', incarnation = 'alpha-1') => {
  const told = whole('valves', 'alpha', body);
  return {
    ...told,
    record: {
      ...told.record,
      reference: { ...told.record.reference, incarnation },
      sourceRevision: revision,
    },
  };
};

/** The page of the valve with its record told, and a way to tell the open view a later one. */
async function openValve(body: Value = VALVE, name = 'valves', told = valve(body)) {
  const shown = show(objectAt(name));
  await object(told);
  const viewId = `view-${String(wire.views)}`;
  let sequence = 2;
  const later = async (upsert: ReturnType<typeof valve>) => {
    sequence += 1;
    await tell('viewdata/batch', {
      events: [
        {
          viewId,
          viewGeneration: 'one',
          sequence: String(sequence),
          kind: 'changes',
          upserts: [upsert],
        },
      ],
    });
    // The runtime publishes a batch on the next frame.
    await act(async () => {
      const { promise, resolve } = Promise.withResolvers<void>();
      requestAnimationFrame(() =>
        requestAnimationFrame(() => {
          resolve();
        }),
      );
      await promise;
    });
  };

  return { ...shown, later };
}

/** Tells the schema view the edit opened its answer. */
async function answerSchema(document: unknown) {
  await waitFor(() => {
    expect(schemaCalls()).toHaveLength(1);
    expect(wire.calls.filter((call) => call.method === 'Sync').length).toBeGreaterThan(1);
  }, LONG);
  await tell('viewdata/batch', {
    events: [
      {
        viewId: `view-${String(wire.views)}`,
        viewGeneration: 'one',
        sequence: '1',
        kind: 'schema',
        schema: {
          type: 'valves',
          target: { representation: { id: 'raw', revision: '1' } },
          observation: 'o1',
          ...(document === undefined
            ? { status: 'absent' }
            : {
                status: 'available',
                root: '#/definitions/n1',
                document: {
                  documentId: 'd1',
                  schema: { definitions: (document as typeof SCHEMA).definitions },
                },
              }),
        },
        state: {
          phase: 'ready',
          freshness: 'live',
          coverage: 'complete',
          asOf: '2026-12-21T01:00:00Z',
          source: { owner: 'catalog', key: 'k' },
        },
      },
    ],
  });
}

const openRack = async (body: Value = RACK) => openValve(body, 'racks', rack(body));

/** Opens the editor of the valve as YAML. */
async function editYaml(user: ReturnType<typeof userEvent.setup>, document: unknown = undefined) {
  await user.click(await screen.findByRole('button', { name: 'Edit' }, LONG));
  await answerSchema(document);
  await user.click(await screen.findByRole('radio', { name: 'YAML' }, LONG));
  return screen.findByRole<HTMLTextAreaElement>('textbox', { name: 'Object as YAML' }, LONG);
}

const type = (editor: HTMLTextAreaElement, from: string, to: string) => {
  fireEvent.change(editor, { target: { value: editor.value.replace(from, to) } });
};

const sent = (method: 'Preview' | 'Run') =>
  wire.calls
    .filter((call) => call.method === (method === 'Run' ? 'RunAsking' : method))
    .map((call) => ({
      args: call.args.slice(0, -1),
      request: JSON.parse(call.args.at(-1) as string) as {
        reference: { incarnation: string };
        action?: string;
        input: {
          value: { object: Value; expectedRevision: Value; representation: Value; base?: Value };
        };
      },
    }));

const failure =
  (code: string, patch: Record<string, unknown> = {}) =>
  (): never => {
    throw Object.assign(new Error('refused'), {
      type: 'urn:omniview:test',
      title: 'No',
      status: 409,
      code,
      detail: "The host's sentence.",
      ...patch,
    });
  };

const press = async (user: ReturnType<typeof userEvent.setup>, name: string) =>
  user.click(await screen.findByRole('button', { name }, LONG));
// What is said on the page, and not the description a command carries of why it is off.
const says = async (words: RegExp | string) =>
  expect(
    await screen.findByText(words, { ignore: 'script, style, [hidden]' }, LONG),
  ).toBeInTheDocument();
/** Confirms that the draft is to be thrown away. */
const discardIt = async (user: ReturnType<typeof userEvent.setup>) =>
  user.click(
    within(await screen.findByRole('dialog', { name: 'Discard your changes?' }, LONG)).getByRole(
      'button',
      { name: 'Discard' },
    ),
  );
/** The form of a valve with a number, a group and a list. */
const FORM_SCHEMA = {
  $ref: '#/definitions/n1',
  definitions: {
    n1: {
      type: 'object',
      properties: {
        bore: { $ref: '#/definitions/n2' },
        spec: { $ref: '#/definitions/n3' },
        tags: { $ref: '#/definitions/n5' },
      },
    },
    n2: { type: 'integer' },
    n3: { type: 'object', properties: { note: { $ref: '#/definitions/n4' } } },
    n4: { type: 'string' },
    n5: { type: 'array', items: { $ref: '#/definitions/n4' } },
  },
};
const FORMED = map({
  bore: int('3'),
  spec: map({ note: text('kept') }),
  tags: list([text('a'), text('b')]),
});
async function editForm() {
  const opened = await openValve(FORMED);
  await opened.user.click(await screen.findByRole('button', { name: 'Edit' }, LONG));
  await answerSchema(FORM_SCHEMA);
  await screen.findByRole('textbox', { name: /^Note/ }, LONG);
  return opened;
}

const note = () => screen.queryByRole<HTMLInputElement>('textbox', { name: /^Note/ });
const typedLabel = async (
  user: ReturnType<typeof userEvent.setup>,
  document: unknown = undefined,
) => {
  const editor = await editYaml(user, document);
  type(editor, 'label: old', 'label: new');
  return editor;
};

describe('an edit on the schema page of one object', () => {
  beforeEach(() => {
    wire.run = () => ({ record: { id: 'run-1' } });
    wire.cancelled.length = 0;
  });

  it.each([
    [
      'declares no update',
      'pumps',
      'This plugin does not declare that it can update objects of this type, so it cannot be edited here.',
    ],
    ['is marked sensitive', 'tanks', 'It cannot be edited here.'],
    ['cannot be read by its ID', 'cogs', 'It cannot be edited here.'],
  ])('is not offered for a type that %s, and the page says why', async (_case, name, reason) => {
    show(objectAt(name));
    if (name === 'pumps') {
      await object(whole('pumps', 'alpha', PUMP));
    }

    await says(reason);
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
  });

  it('is not offered for an object that its source read only partly', async () => {
    show(objectAt('valves'));
    await object(whole('valves', 'alpha', VALVE, 'partial'));
    await says('It cannot be edited here.');
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
  });

  it.each([
    ['a path the type names', 'uid: u-1', 'uid: u-2', /changes uid, which the server owns/],
    [
      'a field the schema marks',
      'label: old',
      'label: old\nseal: mine',
      /changes seal, which the server owns/,
    ],
  ])(
    'refuses a change of %s before the host is asked, and names the path',
    async (_case, from, to, refusal) => {
      const { user } = await openValve();
      type(await editYaml(user, SCHEMA), from, to);
      await press(user, 'Save');
      await says(refusal);
      expect(sent('Run')).toEqual([]);
    },
  );

  // The draft is on a tab, and the tab is what a close of it, a close of the window and a quit ask about.
  it('marks its tab while the draft holds a change, also over a plugin that loads again, and not once it is put away', async () => {
    const { user } = await openValve();
    const marked = () => screen.queryByRole('tab', { name: /unsaved changes/, hidden: true });
    const editor = await editYaml(user);
    expect(marked()).toBeNull();
    type(editor, 'label: old', 'label: new');
    expect(marked()).not.toBeNull();
    type(editor, 'label: new', 'label: old');
    expect(marked()).toBeNull();
    type(editor, 'label: old', 'label: new');
    await pluginIs('loading');
    await pluginIs('ready');
    await object(valve(VALVE));
    expect(marked()).not.toBeNull();
    await press(user, 'Cancel');
    await discardIt(user);
    expect(marked()).toBeNull();
  });

  // The mark has to be set again while the tab is behind another one, where `Activity` runs no layout effect.
  it('keeps the mark of a tab behind another one over a plugin that loads again, and says that the draft outlives its plugin', async () => {
    let tabs: TabsStore | undefined;
    const session = startedOn(entries)!;
    const { user } = show(objectAt('valves'), undefined, undefined, undefined, undefined, {
      ...session,
      attach: (parts) => {
        tabs = parts.tabs as TabsStore;
        return session.attach(parts);
      },
    });
    await object(valve(VALVE));
    const tab = tabs!.getSnapshot().active!;
    await typedLabel(user);
    fireEvent.click(screen.getByRole('button', { name: 'New tab', hidden: true }));
    await waitFor(() => {
      expect(tabs!.getSnapshot().active).not.toBe(tab);
    });
    await pluginIs('loading');
    await pluginIs('ready');
    expect(tabs!.getSnapshot().tabs[tab]?.flags.unsaved).toBe(true);
    // A restart of the plugin does not take the draft with it, so it is not asked about for that.
    expect(outlivesPlugin(tab)).toBe(true);
  });

  it('finishes a save behind another tab, and takes the mark off there', async () => {
    let tabs: TabsStore | undefined;
    const session = startedOn(entries)!;
    const { user } = show(objectAt('valves'), undefined, undefined, undefined, undefined, {
      ...session,
      attach: (parts) => {
        tabs = parts.tabs as TabsStore;
        return session.attach(parts);
      },
    });
    await object(valve(VALVE));
    const tab = tabs!.getSnapshot().active!;
    const answer = Promise.withResolvers<void>();
    wire.run = async () => {
      await answer.promise;
      return { record: { id: 'run-1' } };
    };
    await typedLabel(user);
    await press(user, 'Save');
    await waitFor(() => {
      expect(sent('Run')).toHaveLength(1);
    });
    fireEvent.click(screen.getByRole('button', { name: 'New tab', hidden: true }));
    expect(tabs!.getSnapshot().active).not.toBe(tab);
    expect(tabs!.getSnapshot().tabs[tab]?.flags.unsaved).toBe(true);
    await act(async () => {
      answer.resolve();
    });
    await waitFor(() => {
      expect(tabs!.getSnapshot().tabs[tab]?.flags.unsaved).toBe(false);
    });
    expect(await screen.findByText('Saved')).toBeInTheDocument();
  });

  it("says a save of an object that changed in the host's words", async () => {
    wire.run = failure('CONFLICT', { detail: 'The object changed.', notDispatched: true });
    const { user } = await openValve();
    await typedLabel(user);
    await press(user, 'Save');
    await says('The object changed. Save again.');
  });

  it('saves at once, the object read with the one place changed, at its revision, and asks the host nothing before', async () => {
    const { user } = await openValve();
    const editor = await typedLabel(user);
    expect(sent('Run')).toEqual([]);
    await press(user, 'Save');
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).toBeNull();
    });
    expect(sent('Preview')).toEqual([]);
    const asked = sent('Run');
    expect(asked).toHaveLength(1);
    expect(asked[0]?.args).toEqual(['acme', 'apply']);
    expect(asked[0]?.request).toMatchObject({ reference: { incarnation: 'alpha-1' } });
    expect(asked[0]?.request.input.value.expectedRevision).toEqual(text('41'));
    // And the object as it was read: the host tells the edit from what the cluster writes meanwhile.
    expect(asked[0]?.request.input.value.base).toEqual(VALVE);
    // The form the draft was read in goes with it: the host refuses the object read in another one.
    expect(asked[0]?.request.input.value.representation).toEqual(
      map({ id: text('raw'), revision: text('1') }),
    );
    // The whole object, with the one place changed and the whole number as it was.
    expect(asked[0]?.request.input.value.object).toEqual(
      map({
        size: int('9007199254740993'),
        label: text('new'),
        phase: text('Open'),
        uid: text('u-1'),
      }),
    );
    expect(editor.isConnected).toBe(false);
  });

  it('saves once, and closes only when the host has saved', async () => {
    const answered = Promise.withResolvers<unknown>();
    wire.run = async () => answered.promise;
    const { user } = await openValve();
    await typedLabel(user);
    await press(user, 'Save');
    const save = screen.getByRole('button', { name: 'Save' });
    expect(save).toHaveAttribute('aria-busy', 'true');
    await user.click(save);
    expect(sent('Run')).toHaveLength(1);
    expect(screen.getByRole('dialog')).toBeInTheDocument();

    await act(async () => {
      answered.resolve({ record: { id: 'run-1' } });
      await answered.promise;
    });
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).toBeNull();
    });
    expect(screen.queryByText(/stored something else/)).toBeNull();
  });

  it('says where the server stored something else than was sent, and nothing where it only added what it keeps', async () => {
    const { user, later } = await openValve();
    await typedLabel(user);
    await press(user, 'Save');
    await later(
      valve(
        map({
          size: int('9007199254740993'),
          label: text('NEW'),
          phase: text('Open'),
          uid: text('u-1'),
        }),
        '42',
      ),
    );
    await says('The server stored something else: label.');
  });

  it('gives back Edit once the page has read again, where the object does not change after a write', async () => {
    const { user } = await openValve();
    await typedLabel(user);
    await press(user, 'Save');
    expect(await screen.findByRole('button', { name: 'Edit' }, LONG)).toBeVisible();
  });

  it('brings what refused the save to the person, whose press was at the foot of the form', async () => {
    wire.run = failure('UNSUPPORTED', { notDispatched: true });
    const { user } = await openValve();
    await typedLabel(user);
    await press(user, 'Save');
    await waitFor(() => expect(document.activeElement).toHaveTextContent("The host's sentence."));
  });

  const limited = (ref: string) => ({ $ref: `#/definitions/${ref}` });
  const LIMITS = {
    definitions: {
      n1: {
        type: 'object',
        properties: {
          size: limited('n2'),
          label: limited('n3'),
          ports: limited('n4'),
          tags: limited('n6'),
          depth: limited('n7'),
        },
      },
      n2: { type: 'integer', maximum: 10 },
      n3: { type: 'string', maxLength: 12 },
      n4: { type: 'array', items: limited('n5') },
      n5: { type: 'object', properties: { number: { type: 'integer', maximum: 65535 } } },
      n6: { type: 'array', maxItems: 2, items: { type: 'string' } },
      n7: { type: 'integer', minimum: 1 },
    },
  };
  const LIMITED = map({
    size: int('5'),
    label: text('old'),
    ports: list([map({ number: int('80') }), map({ number: int('81') })]),
    tags: list([text('a'), text('b')]),
    depth: int('2'),
  });
  const openForm = async () => {
    const opened = await openValve(LIMITED);
    await press(opened.user, 'Edit');
    await answerSchema(LIMITS);
    await screen.findByRole('form', { name: 'Object' }, LONG);
    return opened;
  };

  const fieldNamed = (name: string) =>
    screen.getByRole(name === 'label' ? 'textbox' : 'spinbutton', {
      name: `${name.charAt(0).toUpperCase()}${name.slice(1)}`,
    });
  const numbers = () => screen.getAllByRole('spinbutton', { name: 'Number' });
  const retype = async (
    user: ReturnType<typeof userEvent.setup>,
    field: HTMLElement,
    value: string,
  ) => {
    await user.clear(field);
    await user.type(field, value);
  };

  const refusedBy = () => failure('INVALID_REQUEST', { notDispatched: true });

  it('goes to the first field a refusal is about, and says each limit at its field, until the field is within it', async () => {
    wire.run = refusedBy();
    const { user } = await openForm();
    await retype(user, fieldNamed('size'), '11');
    await retype(user, fieldNamed('label'), 'thirteen char');
    await retype(user, numbers()[1], '70000');
    await user.click(screen.getByRole('button', { name: 'Add Tags' }));
    await user.type(screen.getByRole('textbox', { name: 'Item 3' }), 'c');
    await retype(user, fieldNamed('depth'), '0');
    await press(user, 'Save');

    await waitFor(() => {
      expect(document.activeElement).toBe(fieldNamed('size'));
    }, LONG);
    expect(fieldNamed('size')).toHaveAccessibleDescription(expect.stringContaining('At most 10.'));
    expect(fieldNamed('label')).toHaveAccessibleDescription(
      expect.stringContaining('At most 12 characters.'),
    );
    expect(numbers()[1]).toHaveAccessibleDescription(expect.stringContaining('At most 65535.'));
    expect(numbers()[0]).not.toHaveAttribute('aria-invalid');
    expect(screen.getByRole('group', { name: 'Tags' })).toHaveTextContent('At most 2 rows.');
    expect(fieldNamed('depth')).toHaveAccessibleDescription(expect.stringContaining('At least 1.'));

    await retype(user, fieldNamed('size'), '9');
    expect(fieldNamed('size')).not.toHaveAttribute('aria-invalid');
    expect(fieldNamed('label')).toHaveAttribute('aria-invalid', 'true');
  });

  it('goes to a list that is too long, at a row of it', async () => {
    wire.run = refusedBy();
    const { user } = await openForm();
    await user.click(screen.getByRole('button', { name: 'Add Tags' }));
    await user.type(screen.getByRole('textbox', { name: 'Item 3' }), 'c');
    await press(user, 'Save');
    await waitFor(() => {
      expect(document.activeElement).toBe(screen.getByRole('textbox', { name: 'Item 1' }));
    }, LONG);
  });

  it('keeps to the notice where no limit of the schema is broken', async () => {
    wire.run = refusedBy();
    const { user } = await openForm();
    await retype(user, fieldNamed('label'), 'new');
    await press(user, 'Save');
    await waitFor(() => {
      expect(document.activeElement).toHaveTextContent("The host's sentence.");
    }, LONG);
    expect(
      screen.getByRole('form', { name: 'Object' }).querySelector('[aria-invalid="true"]'),
    ).toBeNull();
  });

  it('marks the field of a late refusal and leaves the person in the field they went to', async () => {
    const answered = Promise.withResolvers<unknown>();
    wire.run = async () => answered.promise;
    const { user } = await openForm();
    await retype(user, fieldNamed('size'), '11');
    await press(user, 'Save');
    await user.click(fieldNamed('depth'));
    await act(async () => {
      answered.reject(
        Object.assign(new Error('refused'), {
          type: 'urn:omniview:test',
          title: 'No',
          status: 422,
          code: 'INVALID_REQUEST',
          detail: "The host's sentence.",
          notDispatched: true,
        }),
      );
      await answered.promise.catch(() => undefined);
    });
    await says(/The host's sentence\./);
    expect(fieldNamed('size')).toHaveAttribute('aria-invalid', 'true');
    expect(document.activeElement).toBe(fieldNamed('depth'));
  });

  describe('while the file of the limits is not there', () => {
    const FILE = './schemaPages/refused';
    afterEach(() => {
      vi.doUnmock(FILE);
    });
    const slow = () => {
      const file = Promise.withResolvers<undefined>();
      vi.doMock(FILE, async (original) => {
        await file.promise;
        return original();
      });
      return async () => {
        await act(async () => {
          file.resolve(undefined);
          await vi.dynamicImportSettled();
        });
      };
    };

    const refusedReview = async () => {
      wire.run = refusedBy();
      const opened = await openForm();
      await retype(opened.user, fieldNamed('size'), '11');
      await press(opened.user, 'Save');
      await says(/The host's sentence\./);
      await waitFor(() => {
        expect(document.activeElement).toHaveTextContent("The host's sentence.");
      }, LONG);
      return opened;
    };

    it('says the refusal at once, and takes the person to the field when the file comes', async () => {
      const arrive = slow();
      await refusedReview();
      expect(fieldNamed('size')).not.toHaveAttribute('aria-invalid');
      await arrive();
      expect(fieldNamed('size')).toHaveAttribute('aria-invalid', 'true');
      expect(document.activeElement).toBe(fieldNamed('size'));
    });

    it('marks the field when the file comes and leaves the person who went on', async () => {
      const arrive = slow();
      const { user } = await refusedReview();
      await user.click(fieldNamed('depth'));
      await arrive();
      expect(fieldNamed('size')).toHaveAttribute('aria-invalid', 'true');
      expect(document.activeElement).toBe(fieldNamed('depth'));
    });

    it('says the refusal and can be asked again where the file cannot be loaded', async () => {
      vi.doMock(FILE, () => {
        throw new Error('no file');
      });
      const { user } = await refusedReview();
      await press(user, 'Save');
      await waitFor(() => {
        expect(sent('Run')).toHaveLength(2);
      }, LONG);
      expect(fieldNamed('size')).not.toHaveAttribute('aria-invalid');
    });
  });

  it.each([
    ['declined', failure('DECLINED', { notDispatched: true }), 'Not approved.'],
    [
      'refused before it was sent',
      failure('UNSUPPORTED', { notDispatched: true }),
      "The host's sentence.",
    ],
    [
      'cancelled before it was sent',
      failure('CANCELLED', { notDispatched: true }),
      'Cancelled before anything was sent.',
    ],
    ['of unknown outcome', failure('TIMEOUT'), /the change may have been saved/],
  ])('keeps the draft of a write that was %s, and says so', async (_case, run, words) => {
    wire.run = run;
    const { user } = await openValve();
    const editor = await typedLabel(user);
    await press(user, 'Save');
    await says(words);
    expect(screen.queryByText(/^Saved/)).toBeNull();
    expect(screen.getByRole('dialog')).toBeInTheDocument();
    expect(editor.value).toContain('label: new');
  });

  it('keeps the draft of a write that conflicts, and says it once', async () => {
    const { user, later } = await openValve();
    wire.run = failure('CONFLICT', { notDispatched: true });
    const editor = await typedLabel(user);
    await press(user, 'Save');
    await says('The object changed. Save again.');
    await later(
      valve(
        map({
          size: int('9007199254740993'),
          label: text('old'),
          phase: text('Shut'),
          uid: text('u-1'),
        }),
        '42',
      ),
    );
    expect(screen.queryByText(/Changed since you read it/)).toBeNull();
    expect(editor.value).toContain('label: new');
    expect(editor.value).toContain('phase: Open');
  });

  it('puts only the changed places onto a record that moved elsewhere', async () => {
    const { user, later } = await openValve();
    await typedLabel(user);
    await later(
      valve(
        map({
          size: int('9007199254740993'),
          label: text('old'),
          phase: text('Shut'),
          uid: text('u-1'),
        }),
        '42',
      ),
    );
    await press(user, 'Save');
    await waitFor(() => {
      expect(sent('Run')).toHaveLength(1);
    }, LONG);
    expect(sent('Run')[0]?.request.input.value).toEqual({
      object: map({
        size: int('9007199254740993'),
        label: text('new'),
        phase: text('Shut'),
        uid: text('u-1'),
      }),
      expectedRevision: text('42'),
      representation: map({ id: text('raw'), revision: text('1') }),
      base: map({
        size: int('9007199254740993'),
        label: text('old'),
        phase: text('Shut'),
        uid: text('u-1'),
      }),
    });
  });

  it('holds back an edited place that changed underneath until the person keeps their value', async () => {
    const { user, later } = await openValve();
    await typedLabel(user);
    await later(
      valve(
        map({
          size: int('9007199254740993'),
          label: text('theirs'),
          phase: text('Open'),
          uid: text('u-1'),
        }),
        '42',
      ),
    );
    await press(user, 'Save');
    const both = await screen.findByRole('list', { name: 'Changed underneath' }, LONG);
    // The place, what the person typed and what is there now.
    await waitFor(() => {
      expect(both.textContent).toMatch(/label.*Mine.*new.*Theirs.*theirs/);
    }, LONG);
    expect(sent('Run')).toEqual([]);
    await press(user, 'Keep my value');
    await press(user, 'Save');
    expect(sent('Run')[0]?.request.input.value.expectedRevision).toEqual(text('42'));
    expect(sent('Run')[0]?.request.input.value.object).toEqual(
      map({
        size: int('9007199254740993'),
        label: text('new'),
        phase: text('Open'),
        uid: text('u-1'),
      }),
    );
  });

  const changedUnderneath = async () => {
    const page = await openValve();
    await typedLabel(page.user);
    await page.later(
      valve(
        map({
          size: int('9007199254740993'),
          label: text('theirs'),
          phase: text('Open'),
          uid: text('u-1'),
        }),
        '42',
      ),
    );
    await press(page.user, 'Save');
    return page;
  };

  it('puts their value into the draft when the person takes it', async () => {
    const { user } = await changedUnderneath();
    await press(user, 'Take theirs');
    expect(
      screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Object as YAML' }).value,
    ).toContain('label: theirs');
    expect(screen.queryByRole('list', { name: 'Changed underneath' })).toBeNull();
    await press(user, 'Save');
    await says('The object already has your changes. There is nothing to save.');
    expect(sent('Run')).toEqual([]);
  });

  it('draws neither side of a place that may be secret', async () => {
    wire.covered = () => [['label']];
    await changedUnderneath();
    const both = await screen.findByRole('list', { name: 'Changed underneath' }, LONG);
    await waitFor(() => {
      expect(both.textContent).toMatch(/Mine.*Hidden.*Theirs.*Hidden/);
    }, LONG);
    expect(within(both).queryByText('new')).toBeNull();
    expect(within(both).queryByText('theirs')).toBeNull();
  });

  it('says why Save is off at the command: in a word at the foot and whole in its tip', async () => {
    await changedUnderneath();
    const review = await screen.findByRole('button', { name: 'Save' }, LONG);
    await waitFor(() => {
      expect(review).toHaveAttribute('data-ov-tip', 'Answer what changed underneath first.');
    }, LONG);
    expect(
      within(review.closest<HTMLElement>('[data-ov-part="actions"]')!).getByText('1 conflict'),
    ).toBeVisible();
  });

  it('offers no answer to a conflict of an object that was replaced', async () => {
    const { later } = await changedUnderneath();
    await screen.findByRole('list', { name: 'Changed underneath' }, LONG);
    await later(valve(VALVE, '50', 'alpha-2'));
    await says('The object was replaced since you started editing, so this draft cannot be saved.');
    expect(screen.queryByRole('button', { name: 'Keep my value' })).toBeNull();
    expect(screen.queryByRole('list', { name: 'Changed underneath' })).toBeNull();
    expect(screen.getByText('Object replaced')).toBeVisible();
  });

  /** The draft has `mine` as the label, the object `theirs`, and Save has said so. */
  const inConflict = async (mine: string, theirs: Value) => {
    const page = await openValve();
    type(await editYaml(page.user, undefined), 'label: old', `label: ${JSON.stringify(mine)}`);
    await page.later(valve(theirs, '42'));
    await press(page.user, 'Save');
    const both = await screen.findByRole('list', { name: 'Changed underneath' }, LONG);
    await waitFor(() => {
      expect(within(both).getByRole('button', { name: 'Keep my value' })).not.toHaveAttribute(
        'aria-disabled',
      );
    }, LONG);
    return { ...page, both };
  };

  const labelled = (label: string) =>
    map({
      size: int('9007199254740993'),
      label: text(label),
      phase: text('Open'),
      uid: text('u-1'),
    });

  it('cuts two long sides just before they first differ, and opens them whole', async () => {
    const lead = 'x'.repeat(400);
    const { user, both } = await inConflict(`${lead}-mine`, labelled(`${lead}-theirs`));
    expect(both.textContent).toContain(`\u2026${'x'.repeat(39)}-mine`);
    expect(both.textContent).toContain(`\u2026${'x'.repeat(39)}-theirs`);
    await user.click(within(both).getByRole('button', { name: 'Show whole' }));
    expect(within(both).getByText(`${lead}-mine`)).toBeVisible();
    expect(within(both).getByText(`${lead}-theirs`)).toBeVisible();
  });

  it('shows a character that would reorder a value as its escape, and a text that says Removed apart from a removed member', async () => {
    const { both } = await inConflict('Removed', labelled('a\u202egpj.exe'));
    expect(both.textContent).toContain('a\\u{202e}gpj.exe');
    expect(within(both).getByText('Removed').closest('em')).toBeNull();
  });

  it('draws a whole number beyond what a double holds', async () => {
    const page = await openValve();
    type(await editYaml(page.user, undefined), 'size: 9007199254740993', 'size: 9007199254740995');
    await page.later(
      valve(
        map({
          size: int('9007199254740997'),
          label: text('old'),
          phase: text('Open'),
          uid: text('u-1'),
        }),
        '42',
      ),
    );
    await press(page.user, 'Save');
    const both = await screen.findByRole('list', { name: 'Changed underneath' }, LONG);
    await waitFor(() => {
      expect(both.textContent).toMatch(/Mine.*9007199254740995.*Theirs.*9007199254740997/);
    }, LONG);
  });

  it('takes no answer to a value the person has not been shown, and says at Take theirs that the text is rewritten', async () => {
    const { later, both } = await inConflict('mine', labelled('theirs'));
    expect(within(both).getByRole('button', { name: 'Take theirs' })).toHaveAttribute(
      'data-ov-tip',
      'Rewrites the text',
    );
    // The host has not yet said which of the newer values may be secret.
    wire.covered = async () => Promise.withResolvers<unknown>().promise;
    await later(valve(labelled('newer'), '43'));
    for (const name of ['Keep my value', 'Take theirs']) {
      expect(within(both).getByRole('button', { name })).toHaveAttribute('aria-disabled', 'true');
    }

    expect(both.textContent).not.toMatch(/theirs\b|newer/);
  });

  it('refuses a draft made in a form that the object is no longer read in, before the host is asked', async () => {
    const { user, later, client } = await openValve();
    await typedLabel(user);
    wire.types = TYPES.map((candidate) =>
      candidate.type === 'valves'
        ? { ...candidate, representations: [{ id: 'raw', revision: '2' }] }
        : candidate,
    );
    await act(async () => client.invalidateQueries());
    const told = valve(VALVE);
    await later({
      ...told,
      record: { ...told.record, representation: { id: 'raw', revision: '2' } },
    });
    await says(
      'The object is now read in another form than this draft was made from, so this draft cannot be saved.',
    );
    await press(user, 'Save');
    expect(sent('Run')).toEqual([]);
  });

  it.each([
    ['before a save', false],
    ['after a save that conflicted', true],
  ])(
    'sends nothing when the object comes to hold every change %s, and offers the object',
    async (_case, tried) => {
      wire.run = failure('CONFLICT', { notDispatched: true });
      const { user, later } = await openValve();
      await typedLabel(user);
      if (tried) {
        await press(user, 'Save');
        await says('The object changed. Save again.');
      }

      await later(
        valve(
          map({
            size: int('9007199254740993'),
            label: text('new'),
            phase: text('Open'),
            uid: text('u-1'),
          }),
          '42',
        ),
      );
      if (!tried) {
        await press(user, 'Save');
      }

      await says('The object already has your changes. There is nothing to save.');
      expect(screen.queryByRole('button', { name: 'Save' })).toBeNull();
      await press(user, 'Show current object');
      expect(screen.queryByRole('dialog')).toBeNull();
      expect(sent('Run')).toHaveLength(tried ? 1 : 0);
    },
  );

  it.each([
    ['one element renamed', 'name: a', 'name: z', [slot('1', 'z'), slot('2', 'b')]],
    [
      'the first element taken away',
      '  - id: 1\n    name: a\n    serial: s-1\n',
      '',
      [slot('2', 'b')],
    ],
    // A new element takes the kinds of the one that stood there.
    [
      'an element put first',
      'slots:\n',
      'slots:\n  - id: 3\n    name: c\n',
      [map({ id: uint('3'), name: text('c') }), slot('1', 'a'), slot('2', 'b')],
    ],
    [
      'two elements swapped',
      '  - id: 1\n    name: a\n    serial: s-1\n  - id: 2\n    name: b\n    serial: s-2\n',
      '  - id: 2\n    name: b\n    serial: s-2\n  - id: 1\n    name: a\n    serial: s-1\n',
      [slot('2', 'b'), slot('1', 'a')],
    ],
  ])(
    'sends a list with %s, each element not changed as it was typed in the record',
    async (_case, from, to, slots) => {
      const { user } = await openRack();
      type(await editYaml(user, RACK_SCHEMA), from, to);
      await press(user, 'Save');
      expect(sent('Run')[0]?.request.input.value.object).toEqual(
        map({ label: text('old'), slots: list(slots), mark: text('m') }),
      );
    },
  );

  it("refuses a change of what one branch of a union says is the server's", async () => {
    const { user } = await openRack();
    type(await editYaml(user, RACK_SCHEMA), 'mark: m', 'mark: mine');
    await press(user, 'Save');
    await says(/changes mark, which the server owns/);
    expect(sent('Run')).toEqual([]);
  });

  it('offers no form of a schema it cannot read whole, says so, and still holds the paths of the type', async () => {
    const chain = Object.fromEntries(
      Array.from({ length: 400 }, (_, at) => [
        `n${String(at + 2)}`,
        at === 399 ? { type: 'string' } : { allOf: [{ $ref: `#/definitions/n${String(at + 3)}` }] },
      ]),
    );
    const { user } = await openValve();
    const editor = await editYaml(user, {
      definitions: {
        n1: {
          type: 'object',
          properties: {
            label: { $ref: '#/definitions/n2' },
            size: { type: 'integer', writeOnly: true },
          },
        },
        ...chain,
      },
    });
    expect(screen.getByRole('radio', { name: 'Form' })).toHaveAttribute('aria-disabled', 'true');
    // The marks are not all known: the text is the record's as it is.
    expect(editor.value).toContain('size: 9007199254740993');
    // Said under the switch, and as why Form cannot be chosen.
    expect(
      screen.getAllByText(
        'The schema of this type is too complex to read whole, so there is no form and the page may miss a read-only field. Edit the object as YAML.',
      ),
    ).not.toHaveLength(0);
    type(editor, 'uid: u-1', 'uid: u-2');
    await press(user, 'Save');
    await says(/changes uid, which the server owns/);
    expect(sent('Run')).toEqual([]);
  });

  it('saves a form edit of another field where a required write-only value is not read, and sends no secret', async () => {
    const { user } = await openRack();
    await user.click(await screen.findByRole('button', { name: 'Edit' }, LONG));
    await answerSchema(RACK_SCHEMA);
    const label = await screen.findByRole('textbox', { name: /^Label/ }, LONG);
    await user.clear(label);
    await user.type(label, 'new');
    await press(user, 'Save');
    expect(sent('Run')[0]?.request.input.value.object).toEqual(
      map({ label: text('new'), slots: list([slot('1', 'a'), slot('2', 'b')]), mark: text('m') }),
    );
  });

  it('edits an object with a large double as YAML only', async () => {
    const { user } = await openValve(
      map({ bore: { kind: 'double', value: 1e18 }, label: text('old'), uid: text('u-1') }),
    );
    const editor = await editYaml(user, SCHEMA);
    expect(screen.getByRole('radio', { name: 'Form' })).toHaveAttribute('aria-disabled', 'true');
    type(editor, 'label: old', 'label: new');
    await press(user, 'Save');
    expect(sent('Run')[0]?.request.input.value.object).toEqual(
      map({ bore: { kind: 'double', value: 1e18 }, label: text('new'), uid: text('u-1') }),
    );
  });

  it.each<[string, (client: QueryClient) => Promise<void>, (client: QueryClient) => Promise<void>]>(
    [
      ['the plugin recovers', async () => pluginIs('loading'), async () => pluginIs('ready')],
      [
        'the catalog does not answer the type',
        async (client) => {
          wire.types = [];
          await act(async () => client.invalidateQueries());
        },
        async (client) => {
          wire.types = [...TYPES];
          await act(async () => client.invalidateQueries());
        },
      ],
    ],
  )(
    'keeps the draft while %s, with Save off until the object is read again',
    async (_case, lose, back) => {
      const { user, client } = await openValve();
      await typedLabel(user);
      await lose(client);
      await says(
        'The object is not being read, as while a connection is lost. Your draft is kept until you close it.',
      );
      await press(user, 'Save');
      expect(sent('Run')).toEqual([]);

      await back(client);
      await object(valve(VALVE));
      await waitFor(() => {
        expect(screen.queryByText(/is not being read/)).toBeNull();
      }, LONG);
      expect(
        screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Object as YAML' }).value,
      ).toContain('label: new');
      await press(user, 'Save');
    },
  );

  /** Drops the connection of the page and brings it back, then tells the object view that opens then the record as it is by then. */
  const blip = async (told: ReturnType<typeof valve>) => {
    const status = async (value: string) =>
      tell('connection/status', { pluginID: 'acme', connectionID: 'north', status: value });
    const before = wire.views;
    const reopened = () => opens().map(({ binding }) => binding.source);
    const opened = reopened().length;
    await status('DISCONNECTED');
    await says(
      'The object is not being read, as while a connection is lost. Your draft is kept until you close it.',
    );
    await status('CONNECTED');
    await waitFor(() => {
      expect(reopened().slice(opened)).toContain('object');
      expect(wire.views - before).toBe(reopened().length - opened);
    }, LONG);
    const viewId = `view-${String(before + reopened().slice(opened).indexOf('object') + 1)}`;
    await waitFor(() => {
      expect(
        wire.calls.some(
          (call) => call.method === 'Sync' && JSON.stringify(call.args).includes(viewId),
        ),
      ).toBe(true);
    }, LONG);
    const state = {
      phase: 'ready',
      freshness: 'live',
      coverage: 'complete',
      asOf: '2026-12-21T01:00:00Z',
      source: { owner: 'sessions', key: 'k' },
    };
    await tell('viewdata/batch', {
      events: [
        { viewId, viewGeneration: 'one', sequence: '1', kind: 'snapshot', records: [told] },
        {
          viewId,
          viewGeneration: 'one',
          sequence: '2',
          kind: 'snapshotEnd',
          status: {
            state: 'following',
            mode: 'snapshotAndUpdates',
            count: { kind: 'exact', value: '1' },
          },
          state,
        },
      ],
    });
    await waitFor(() => {
      expect(screen.queryByText(/is not being read/)).toBeNull();
    }, LONG);
  };

  it('puts the kept draft onto a newer record after the connection comes back', async () => {
    const { user } = await openValve();
    await typedLabel(user);
    await blip(
      valve(
        map({
          size: int('9007199254740993'),
          label: text('old'),
          phase: text('Shut'),
          uid: text('u-1'),
        }),
        '43',
      ),
    );
    expect(
      screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Object as YAML' }).value,
    ).toContain('label: new');
    await press(user, 'Save');
    expect(screen.queryByRole('list', { name: 'Changed underneath' })).toBeNull();
    expect(sent('Run')[0]?.request.input.value.object).toEqual(
      map({
        size: int('9007199254740993'),
        label: text('new'),
        phase: text('Shut'),
        uid: text('u-1'),
      }),
    );
    expect(sent('Run')[0]?.request.input.value.expectedRevision).toEqual(text('43'));
  });

  it('goes on with the draft on the same object when the host names it under a new authority after the reconnect', async () => {
    const { user } = await openValve();
    await typedLabel(user);
    // A host issues a new authority at every connect (`connectionLocal`): the object's own identity is what stays.
    wire.authority = 'a2';
    const told = valve(VALVE);
    await blip({
      ...told,
      record: {
        ...told.record,
        reference: {
          ...told.record.reference,
          address: { ...told.record.reference.address, authority: 'a2' },
        },
      },
    });
    expect(screen.queryByText(/was replaced since/)).toBeNull();
    await press(user, 'Save');
    expect(sent('Run')[0]?.request).toMatchObject({
      reference: { incarnation: 'alpha-1', address: { authority: 'a2' } },
    });
  });

  it('is a conflict only where an edited place changed while the connection was away', async () => {
    const { user } = await openValve();
    await typedLabel(user);
    await blip(
      valve(
        map({
          size: int('9007199254740993'),
          label: text('theirs'),
          phase: text('Shut'),
          uid: text('u-1'),
        }),
        '43',
      ),
    );
    await press(user, 'Save');
    await screen.findByRole('list', { name: 'Changed underneath' }, LONG);
    expect(
      within(screen.getByRole('list', { name: 'Changed underneath' })).getAllByRole('listitem'),
    ).toHaveLength(1);
    expect(sent('Run')).toEqual([]);
  });

  it('takes an element away from a list and one from a list inside another of it', async () => {
    const nested = {
      definitions: {
        n1: {
          type: 'object',
          properties: {
            label: { type: 'string' },
            slots: { type: 'array', items: { $ref: '#/definitions/n2' } },
          },
        },
        n2: {
          type: 'object',
          properties: {
            name: { type: 'string' },
            ports: { type: 'array', items: { $ref: '#/definitions/n3' } },
          },
        },
        n3: { type: 'object', properties: { serial: { type: 'string', readOnly: true } } },
      },
    };
    const holding = (name: string, ...serials: string[]) =>
      map({
        name: text(name),
        ports: list(serials.map((serial) => map({ serial: text(serial) }))),
      });
    const { user } = await openRack(
      map({ slots: list([holding('a', 's1'), holding('b', 's2', 's3')]) }),
    );
    type(
      await editYaml(user, nested),
      '  - name: a\n    ports:\n      - serial: s1\n  - name: b\n    ports:\n      - serial: s2\n',
      '  - name: b\n    ports:\n',
    );
    await press(user, 'Save');
    expect(sent('Run')[0]?.request.input.value.object).toEqual(
      map({ slots: list([holding('b', 's3')]) }),
    );
  });

  it('still says a write may have been saved after the plugin recovers', async () => {
    wire.run = async () => Promise.withResolvers<unknown>().promise;
    const { user } = await openValve();
    await typedLabel(user);
    await press(user, 'Save');
    await press(user, 'Cancel');
    await discardIt(user);
    await says('The change may have been saved. Check the object before you try again.');
    await pluginIs('loading');
    await pluginIs('ready');
    await object(valve(VALVE));
    await says('The change may have been saved. Check the object before you try again.');
  });

  it("keeps the person's answer off and the draft still while a save is on its way", async () => {
    wire.run = async () => Promise.withResolvers<unknown>().promise;
    const { user, later } = await openValve();
    const editor = await typedLabel(user);
    await press(user, 'Save');
    expect(editor.closest('[inert]')).not.toBeNull();
    await later(
      valve(
        map({
          size: int('9007199254740993'),
          label: text('theirs'),
          phase: text('Open'),
          uid: text('u-1'),
        }),
        '42',
      ),
    );
    const keep = await screen.findByRole('button', { name: 'Keep my value' }, LONG);
    expect(keep).toHaveAttribute('aria-disabled', 'true');
    await press(user, 'Cancel');
    await discardIt(user);
    expect(wire.cancelled).toEqual(['RunAsking']);
    await says('The change may have been saved. Check the object before you try again.');
  });

  it('discards the changes on command, and only then lets the person switch', async () => {
    const { user } = await openValve(map({ bore: int('3'), label: text('old'), uid: text('u-1') }));
    const editor = await typedLabel(user, SCHEMA);
    const formChoice = () => screen.getByRole('radio', { name: 'Form' });
    expect(formChoice()).toHaveAttribute('aria-disabled', 'true');
    // The choice of how to edit stands at the end of the sheet's head, and Discard with the commands at its foot.
    expect(formChoice().closest('[data-ov-part="header"]')).not.toBeNull();
    expect(
      screen.getByRole('button', { name: 'Discard changes' }).closest('[data-ov-part="footer"]'),
    ).not.toBeNull();
    await press(user, 'Discard changes');
    expect(editor.value).toContain('label: old');
    expect(formChoice()).not.toHaveAttribute('aria-disabled', 'true');
    expect(screen.getByRole('button', { name: 'Undo discard' })).toBeVisible();
  });

  it('keeps Discard at the start of the foot, and takes it back until the next edit', async () => {
    const { user } = await editForm();
    await user.type(screen.getByRole('textbox', { name: /^Note/ }), ' more');
    const discard = screen.getByRole('button', { name: 'Discard changes' });
    expect(discard.closest('[data-ov-part="lead"]')).not.toBeNull();
    await user.click(discard);
    expect(note()?.value).toBe('kept');
    await press(user, 'Undo discard');
    expect(note()?.value).toBe('kept more');
    await press(user, 'Discard changes');
    await user.type(screen.getByRole('textbox', { name: /^Note/ }), '!');
    expect(screen.queryByRole('button', { name: 'Undo discard' })).toBeNull();
  });

  it('brings back a group that its cross took away', async () => {
    const { user } = await editForm();
    await press(user, 'Unset Spec');
    expect(note()?.value).toBe('');
    await press(user, 'Undo removal');
    expect(note()?.value).toBe('kept');
    expect(screen.queryByRole('button', { name: 'Undo removal' })).toBeNull();
  });

  it('moves the focus to the next row, or to Add, when a removal takes its button away', async () => {
    const { user } = await editForm();
    await press(user, 'Remove Item 1');
    expect(document.activeElement).toBe(screen.getByRole('textbox', { name: /^Item 1/ }));
    await press(user, 'Remove Item 1');
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Add Tags' }));
  });

  it('counts a half-typed number as a change: it is asked about, and the text is not offered over it', async () => {
    const { user } = await editForm();
    const bore = screen.getByRole('spinbutton', { name: /^Bore/ });
    await user.clear(bore);
    await user.type(bore, '-');
    await waitFor(() => {
      expect(screen.getByRole('radio', { name: 'YAML' })).toHaveAttribute('aria-disabled', 'true');
    }, LONG);
    await press(user, 'Cancel');
    expect(
      await screen.findByRole('dialog', { name: 'Discard your changes?' }, LONG),
    ).toBeInTheDocument();
  });

  it('asks before Escape throws a changed draft away, and not for one with no change', async () => {
    const { user } = await openValve();
    await typedLabel(user);
    // Escape reaches a modal dialog as its cancel event.
    const escape = () =>
      fireEvent(
        screen.getByRole('dialog', { name: 'Edit alpha' }),
        new Event('cancel', { cancelable: true }),
      );
    escape();
    const asked = await screen.findByRole('dialog', { name: 'Discard your changes?' }, LONG);
    await user.click(within(asked).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog', { name: 'Discard your changes?' })).toBeNull();
    expect(
      screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Object as YAML' }).value,
    ).toContain('label: new');
    escape();
    await user.click(
      within(await screen.findByRole('dialog', { name: 'Discard your changes?' }, LONG)).getByRole(
        'button',
        { name: 'Discard' },
      ),
    );
    expect(screen.queryByRole('dialog')).toBeNull();

    await press(user, 'Edit');
    await screen.findByRole('dialog', { name: 'Edit alpha' }, LONG);
    escape();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('cannot save a draft onto a replacement of the object', async () => {
    const { user, later } = await openValve();
    await typedLabel(user);
    await later(valve(VALVE, '50', 'alpha-2'));
    await says('The object was replaced since you started editing, so this draft cannot be saved.');
    await press(user, 'Save');
    expect(sent('Run')).toEqual([]);
  });

  it('asks on Cancel as on Escape before a changed draft is thrown away', async () => {
    const { user } = await openValve();
    await typedLabel(user);
    await press(user, 'Cancel');
    await discardIt(user);
    expect(screen.queryByRole('dialog')).toBeNull();
    await press(user, 'Edit');
    await user.click(await screen.findByRole('radio', { name: 'YAML' }, LONG));
    expect(
      (await screen.findByRole<HTMLTextAreaElement>('textbox', { name: 'Object as YAML' }, LONG))
        .value,
    ).toContain('label: old');
  });

  it('cancels a write that is waiting when the person cancels, and says it may have been saved', async () => {
    wire.run = async () => Promise.withResolvers<unknown>().promise;
    const { user } = await openValve();
    await typedLabel(user);
    await press(user, 'Save');
    await press(user, 'Cancel');
    await discardIt(user);
    expect(wire.cancelled).toEqual(['RunAsking']);
    await says('The change may have been saved. Check the object before you try again.');
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('cancels the save in flight when the page goes', async () => {
    wire.run = async () => Promise.withResolvers<unknown>().promise;
    const { user, view } = await openValve();
    await typedLabel(user);
    await press(user, 'Save');
    await waitFor(() => {
      expect(sent('Run')).toHaveLength(1);
    }, LONG);
    view.unmount();
    expect(wire.cancelled).toContain('RunAsking');
  });

  it('edits writable fields in a form, and sends only what was typed there', async () => {
    const { user } = await openValve(
      map({ bore: int('3'), label: text('old'), seal: text('s'), uid: text('u-1') }),
    );
    await user.click(await screen.findByRole('button', { name: 'Edit' }, LONG));
    await answerSchema(SCHEMA);
    const label = await screen.findByRole('textbox', { name: /^Label/ }, LONG);
    expect(screen.queryByRole('textbox', { name: /^seal/ })).toBeNull();
    await user.clear(label);
    await user.type(label, 'new');
    await press(user, 'Save');
    expect(sent('Run')[0]?.request.input.value.object).toEqual(
      map({ bore: int('3'), label: text('new'), seal: text('s'), uid: text('u-1') }),
    );
  });
});

const CONDITIONED: TypePresentation = {
  statusField: ['phase'],
  statusRoles: { Ready: 'healthy', Waiting: 'attention' },
  conditionsField: { path: ['checks'], type: 'name', status: 'ok' },
  statusConditions: [
    { type: 'Silent', true: '' },
    { type: 'Settled', true: 'Ready', false: 'Waiting' },
    { type: 'Second', true: 'Later' },
  ],
};
const check = (name: string, ok: Value): Value => map({ name: text(name), ok });
const changed = async (type: string) =>
  tell('resource/catalog/presentation', {
    pluginId: 'acme',
    connectionId: 'north',
    type,
    withdrawn: false,
  });

describe('the status of a type that reads it from conditions', () => {
  it('draws the word of the first listed condition the record has, else the status field', async () => {
    wire.types = [typed('cogs', 'Cog', CONDITIONED)];
    show(at('cogs'));
    await rows([
      record(
        'cogs',
        'one',
        map({
          phase: text('Plain'),
          checks: list([check('Second', text('True')), check('Settled', text('TRUE'))]),
        }),
      ),
      record(
        'cogs',
        'two',
        map({
          phase: text('Plain'),
          checks: list([check('Settled', { kind: 'bool', value: false })]),
        }),
      ),
      record(
        'cogs',
        'three',
        map({
          phase: text('Odd'),
          checks: list([check('Settled', text('Unsure')), check('Second', text('True'))]),
        }),
      ),
      record(
        'cogs',
        'four',
        map({ phase: text('Held'), checks: list([check('Second', text('False'))]) }),
      ),
      record('cogs', 'five', map({ phase: text('Bare') })),
      // The first listed condition it has gives no word for its status: no later one is tried.
      record(
        'cogs',
        'six',
        map({
          phase: text('Quiet'),
          checks: list([check('Settled', text('True')), check('Silent', text('True'))]),
        }),
      ),
    ]);

    const region = await table('Cog');
    expect(headers(region)).toEqual(['Name', 'Bay', 'Status']);
    expect(
      ['one', 'two', 'three', 'four', 'five', 'six'].map((name) => cellsOf(region, name).at(-1)),
    ).toEqual(['Ready', 'Waiting', 'Odd', 'Held', 'Bare', 'Quiet']);
    expect(within(region).getByText('Waiting').closest('[data-ov-role]')).toHaveAttribute(
      'data-ov-role',
      'attention',
    );
    expect(opens()[0]?.projection).toEqual({
      noBody: true,
      fields: ['/phase', '/checks'],
      displayName: true,
      conceal: true,
    });
  });

  it('draws one status where a hint is the status field', async () => {
    wire.types = [
      typed('cogs', 'Cog', {
        statusField: ['phase'],
        columns: [{ id: 'phase', title: 'Phase', path: ['phase'], cell: 'status', priority: 0 }],
      }),
    ];
    show(at('cogs'));
    await rows([record('cogs', 'one', map({ phase: text('Open') }))]);
    expect(headers(await table('Cog'))).toEqual(['Name', 'Bay', 'Phase']);
  });

  it('says the same word on the page of one object', async () => {
    wire.types = [
      addressed('pumps', 'Pump', {
        presentation: { ...CONDITIONED, statusConditions: [{ type: 'Settled', true: 'Ready' }] },
      }),
    ];
    show(objectAt('pumps'));
    await object(
      whole(
        'pumps',
        'alpha',
        map({ phase: text('Plain'), checks: list([check('Settled', text('True'))]) }),
      ),
    );
    expect(pair('Status')).toHaveTextContent('Ready');
    expect(pair('Status').querySelector('[data-ov-role]')).toHaveAttribute(
      'data-ov-role',
      'healthy',
    );
  });
});

/** The window as an earlier run left it: these schema pages in tabs, the tab `active` on screen. */
const restored = (tabs: Readonly<Record<string, PageLink>>, active: string) => {
  const saved = JSON.stringify({
    version: SESSION_VERSION,
    tabs: {
      version: 2,
      active,
      tabs: Object.entries(tabs).map(([id, { plugin, page, params, connection }]) => ({
        id,
        route: { plugin, contribution: page, params: { ...params, connection } },
        key: `${plugin}:${String(page)}:${id}`,
        pinned: false,
      })),
    },
    rail: null,
    panel: { version: 1 },
  });
  return openSession(
    { read: async () => saved, write: async () => undefined, keep: async () => undefined },
    saved,
  );
};

const reopen = (tabs: Readonly<Record<string, PageLink>>, active: string) =>
  render(
    <MenuHost>
      <QueryClientProvider client={new QueryClient()}>
        <PluginHost
          plugins={plugins}
          inventory="ready"
          link={NO_ROUTE}
          session={restored(tabs, active)}
          onRetry={vi.fn()}
          onRetryInventory={vi.fn()}
          terminals={{ shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } }}
        />
      </QueryClientProvider>
    </MenuHost>,
  );

const starts = () => wire.calls.filter((call) => call.method === 'StartConnection').length;
/** Whatever a page would ask on its own has been asked. */
const settled = async () =>
  act(async () => {
    await new Promise<void>((resolve) => {
      setImmediate(resolve);
    });
  });

describe('a schema page of a connection that is not started', () => {
  beforeEach(() => {
    wire.checked = 'DISCONNECTED';
  });

  it.each([
    ['the list', at('pumps')],
    ['the page of an object', objectAt('pumps')],
  ])('starts it once when %s is restored on screen', async (_, route) => {
    reopen({ one: route }, 'one');

    await waitFor(() => {
      expect(opens()).toHaveLength(1);
    }, LONG);
    expect(starts()).toBe(1);
  });

  it('says why it was refused, asks no more by itself, and Retry starts it', async () => {
    wire.start = () => ({ status: 'UNAUTHORIZED', error: 'The sign in of north has expired.' });
    const user = userEvent.setup();
    reopen({ one: at('pumps') }, 'one');

    expect(
      await screen.findByText(/The sign in of north has expired\./, undefined, LONG),
    ).toBeVisible();
    await settled();
    expect(starts()).toBe(1);

    wire.start = () => ({ status: 'CONNECTED', error: '' });
    await user.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => {
      expect(opens()).toHaveLength(1);
    }, LONG);
    expect(starts()).toBe(2);
  });

  it('is not started for a tab until it is shown', async () => {
    const user = userEvent.setup();
    reopen({ shown: at('pumps'), unshown: { ...at('cogs'), connection: 'south' } }, 'shown');
    await waitFor(() => {
      expect(opens()).toHaveLength(1);
    }, LONG);
    await settled();
    const started = () =>
      wire.calls.filter((call) => call.method === 'StartConnection').map((call) => call.args[1]);
    expect(started()).toEqual(['north']);

    await user.click(screen.getAllByRole('tab', { name: /Cog|cogs/ })[0]);
    await waitFor(() => {
      expect(started()).toEqual(['north', 'south']);
    }, LONG);
  });

  const shows = async (user: ReturnType<typeof userEvent.setup>, title: RegExp) =>
    user.click(screen.getAllByRole('tab', { name: title })[0]);

  it('is started again when a tab is shown again and finds it stopped', async () => {
    wire.checked = 'CONNECTED';
    const user = userEvent.setup();
    reopen({ one: at('pumps'), two: at('nothing') }, 'one');
    await waitFor(() => {
      expect(opens()).toHaveLength(1);
    }, LONG);
    await shows(user, /nothing/);
    await screen.findByText(MISSING, undefined, LONG);

    wire.checked = 'DISCONNECTED';
    await tell('connection/status', {
      pluginID: 'acme',
      connectionID: 'north',
      status: 'DISCONNECTED',
    });
    await settled();
    expect(starts()).toBe(0);
    await shows(user, /Pump/);

    await waitFor(() => {
      expect(starts()).toBe(1);
    }, LONG);
  });

  it('is started once for two tabs that are gone between', async () => {
    const user = userEvent.setup();
    reopen({ one: at('pumps'), two: at('cogs') }, 'one');
    await waitFor(() => {
      expect(opens()).toHaveLength(1);
    }, LONG);

    for (const title of [/cogs|Cog/, /pumps|Pump/, /cogs|Cog/, /pumps|Pump/]) {
      await shows(user, title);
      await settled();
    }

    expect(starts()).toBe(1);
  });

  it('is started when the plugin, starting as the page opened, has started', async () => {
    wire.checked = 'FAILED';
    reopen({ one: at('pumps') }, 'one');
    await screen.findByText('The connection is not ready.', undefined, LONG);
    expect(starts()).toBe(0);

    wire.checked = 'DISCONNECTED';
    await tell('plugin/state_change', {
      pluginID: 'acme',
      from: 'Starting',
      to: 'Running',
      reason: '',
    });

    await waitFor(() => {
      expect(opens()).toHaveLength(1);
    }, LONG);
    expect(starts()).toBe(1);
  });

  it.each(['UNAUTHORIZED', 'FORBIDDEN', 'NOT_FOUND'])(
    "is not started behind the person's disconnect on a page that opened %s",
    async (status) => {
      wire.checked = status;
      reopen({ one: at('pumps') }, 'one');
      await screen.findByRole('button', { name: 'Retry' }, LONG);

      await tell('connection/status', {
        pluginID: 'acme',
        connectionID: 'north',
        status: 'DISCONNECTED',
      });
      await settled();

      expect(starts()).toBe(0);
      fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
      await waitFor(() => {
        expect(starts()).toBe(1);
      }, LONG);
    },
  );

  it('is not started again when it stops while the page is up', async () => {
    wire.checked = 'CONNECTED';
    reopen({ one: at('pumps') }, 'one');
    await waitFor(() => {
      expect(opens()).toHaveLength(1);
    }, LONG);

    wire.checked = 'DISCONNECTED';
    await tell('connection/status', {
      pluginID: 'acme',
      connectionID: 'north',
      status: 'DISCONNECTED',
    });
    await settled();

    expect(starts()).toBe(0);
  });
});

describe('a schema page', () => {
  it('is an opening of the connection that it is read in', async () => {
    const opened = vi.fn<OrganizationApi['opened']>(async () => Promise.resolve());
    const connections: ConnectionsApi = {
      ...unusedVerbs,
      organization: {
        follow: () => () => undefined,
        opened,
        confirm: async () => Promise.resolve(),
        putAway: async () => Promise.resolve(),
        setLook: async () => Promise.resolve(),
        ...cardCalls(),
      },
      states: async () =>
        Promise.resolve({
          acme: ['north', 'south'].map((id) => ({
            connection: { id, name: id },
            readiness: 'CONNECTED' as const,
          })),
        }),
      start: async () => Promise.resolve({ status: 'CONNECTED' }),
      onStatus: () => () => undefined,
      onSync: () => () => undefined,
    };
    const client = new QueryClient();
    const shown = (link: PageLink) => (
      <MenuHost>
        <QueryClientProvider client={client}>
          <PluginHost
            plugins={plugins}
            inventory="ready"
            link={link}
            onRetry={vi.fn()}
            onRetryInventory={vi.fn()}
            connections={connections}
            terminals={{
              shells: { getSnapshot: () => noShells, subscribe: () => () => undefined },
            }}
          />
        </QueryClientProvider>
      </MenuHost>
    );
    render(shown({ ...at('cogs'), connection: 'south' }));
    await rows([record('cogs', 'beta', map({}))]);

    expect(opened).toHaveBeenCalledWith('acme', 'south');
  });
});

const header = () => document.querySelector<HTMLElement>('[data-detail-part="header"]')!;

describe('a long scope value in the header of one object', () => {
  it('is cut to a word, so that the age stays on the line', async () => {
    wire.types = [addressed('pumps', 'Pump', { presentation: { createdField: ['made'] } })];
    const bay = 'e'.repeat(400);
    show(objectAt('pumps', 'alpha', { 'scope.bay': `=${bay}` }));
    const told = whole(
      'pumps',
      'alpha',
      map({
        made: { kind: 'timestamp', value: new Date(Date.now() - 3 * 86_400_000).toISOString() },
      }),
    );
    await object({
      ...told,
      record: {
        ...told.record,
        reference: {
          ...told.record.reference,
          address: { ...told.record.reference.address, scope: [{ dimension: 'bay', value: bay }] },
        },
      },
    });

    await waitFor(() => {
      expect(header()).toHaveTextContent('3d');
    }, LONG);
    expect(header().textContent).toContain(`${'e'.repeat(127)}…`);
    expect(header().textContent).not.toContain('e'.repeat(129));
  });
});

describe('the header of the schema page of one object', () => {
  const WITH_AGE: TypePresentation = {
    createdField: ['made'],
    statusField: ['phase'],
    statusRoles: { Spinning: 'running' },
  };
  const made: Value = {
    kind: 'timestamp',
    value: new Date(Date.now() - 3 * 86_400_000).toISOString(),
  };

  beforeEach(() => {
    wire.types = [addressed('pumps', 'Pump', { presentation: WITH_AGE })];
  });

  it('says the status with the tone the type declares, and a line of its type, scope and age', async () => {
    show(objectAt('pumps'));
    await object(whole('pumps', 'alpha', map({ phase: text('Spinning'), made })));

    await waitFor(() => {
      expect(header()).toHaveTextContent('Spinning');
    }, LONG);
    expect(header().querySelector('[data-ov-role]')).toHaveAttribute('data-ov-role', 'running');
    expect(header()).toHaveTextContent('Pump');
    expect(header()).toHaveTextContent('east');
    expect(header()).toHaveTextContent('3d');
  });

  it('keeps an unknown status unknown', async () => {
    show(objectAt('pumps'));
    await object(whole('pumps', 'alpha', map({ phase: text('Unknown'), made })));

    await waitFor(() => {
      expect(header()).toHaveTextContent('Unknown');
    }, LONG);
    expect(header().querySelector('[data-ov-role]')).toHaveAttribute('data-ov-role', 'info');
  });

  it('holds no write-only value, and no stand-in for one', async () => {
    wire.writeOnly = {
      pumps: { paths: [[{ Kind: 'field', Name: 'phase' }], [{ Kind: 'field', Name: 'made' }]] },
    };
    show(objectAt('pumps'));
    await object(whole('pumps', 'alpha', map({ phase: text('hush-phase'), made })));

    await waitFor(() => {
      expect(header()).toHaveTextContent('east');
    }, LONG);
    expect(header()).not.toHaveTextContent(/hush|3d|Withheld/i);
    expect(header().querySelector('[data-ov-role]')).toBeNull();
  });

  it('leads back to the list of the type from the path, as the page of a plugin does', async () => {
    const { user } = show(objectAt('pumps'));
    await object(whole('pumps', 'alpha', map({ phase: text('Spinning'), made })));

    const path = screen.getByRole('navigation', { name: 'Current resource' });
    await user.click(await within(path).findByRole('button', { name: 'Pump' }, LONG));

    expect(await table('Pump')).toBeInTheDocument();
  });
});

describe('the first visit of a list whose schema is not read yet', () => {
  it('takes the columns of the first verdict, with its rows still drawn, and the columns that come later', async () => {
    wire.writeOnly = { sprockets: null };
    wire.types = [typed('sprockets', 'Sprocket')];
    show(at('sprockets'));
    await rows([
      record(
        'sprockets',
        'alpha',
        map({ state: text('Up'), made: { kind: 'timestamp', value: '2026-12-20T00:00:00Z' } }),
      ),
    ]);
    expect(headers(await table('Sprocket'))).toEqual(['Name', 'Bay']);

    wire.writeOnly = {};
    wire.types = [typed('sprockets', 'Sprocket', { ...hints, statusField: ['state'] })];
    await changed('sprockets');
    await waitFor(() => {
      expect(headers(screen.getByRole('region', { name: 'Sprocket' }))).toContain('Size');
    }, LONG);
    // The view with the new fields has told nothing yet: the rows of the last one stand, and draw what they hold.
    const drawn = () => screen.getByRole('region', { name: 'Sprocket' });
    expect(headers(drawn()).slice(0, 4)).toEqual(['Name', 'Bay', 'Status', 'Age']);
    expect(cellsOf(drawn(), 'alpha')[2]).toBe('Up');
    expect(cellsOf(drawn(), 'alpha')[3]).toMatch(/\d/);

    wire.types = [
      typed('sprockets', 'Sprocket', {
        ...hints,
        columns: [
          ...hints.columns!,
          { id: 'late', title: 'Late', path: ['late'], cell: 'text', priority: 0 },
        ],
      }),
    ];
    await changed('sprockets');
    await waitFor(() => {
      expect(headers(screen.getByRole('region', { name: 'Sprocket' }))).toContain('Late');
    }, LONG);
  });

  it('adds the columns that a plugin publishes a moment after the first visit, to the list that is up, in its sort', async () => {
    wire.types = [typed('sprockets', 'Sprocket', { columns: [hints.columns![0]] })];
    const { user } = show(at('sprockets'));
    const sized = (id: string, size: string) =>
      record(
        'sprockets',
        id,
        map({ config: map({ size: { kind: 'int64', value: size } }), phase: text('Spinning') }),
      );
    await rows([sized('alpha', '2'), sized('beta', '10')]);
    const region = await table('Sprocket');
    await user.click(within(region).getByRole('button', { name: 'Size' }));
    const order = () =>
      within(screen.getByRole('region', { name: 'Sprocket' }))
        .getAllByRole('row')
        .slice(1)
        .map((row) => (/alpha|beta/.exec(row.textContent ?? '') ?? [''])[0]);
    const before = order();

    // The plugin's catalog has the type's hints now, under its next revision.
    wire.types = [typed('sprockets', 'Sprocket', { ...hints, statusField: ['made'] })];
    await changed('sprockets');

    await waitFor(() => {
      expect(headers(screen.getByRole('region', { name: 'Sprocket' }))).toEqual(
        expect.arrayContaining(['Status', 'Size', '<b>Owner</b>']),
      );
    }, LONG);
    const drawn = screen.getByRole('region', { name: 'Sprocket' });
    // It is the same list, so what the person did with it (its widths, its selection, where it is scrolled to) stays with it.
    expect(drawn).toBe(region);
    expect(order()).toEqual(before);
    expect(within(drawn).getByRole('columnheader', { name: /Size/ })).toHaveAttribute(
      'aria-sort',
      'ascending',
    );
  });
});

describe('a type the catalog did not hold', () => {
  const catalogs = () => wire.calls.filter((call) => call.method === 'Catalog').length;

  it('is read from the catalog again, and opens', async () => {
    wire.types = TYPES.filter(({ type }) => type !== 'cogs');
    const before = catalogs();
    wire.after = () => {
      wire.types = [...TYPES];
    };

    show(at('cogs'));

    await rows([record('cogs', 'beta', map({}))]);
    expect(await table('Cog')).toBeInTheDocument();
    expect(catalogs() - before).toBe(2);
  });

  it('is read again when its tab is shown again, once for each time', async () => {
    const user = userEvent.setup();
    wire.types = TYPES.filter(({ type }) => type !== 'cogs');
    reopen({ one: at('cogs'), two: at('sprockets') }, 'one');
    await screen.findByRole('heading', { name: 'Type not found' }, LONG);
    await settled();
    expect(catalogs()).toBe(2);
    await user.click(screen.getAllByRole('tab', { name: /Sprocket|sprockets/ })[0]);
    await table('Sprocket');

    // The type is installed while the tab is hidden.
    wire.types = [...TYPES];
    await user.click(screen.getAllByRole('tab', { name: /^Type not found/ })[0]);

    expect(await table('Cog')).toBeInTheDocument();
    await settled();
    expect(catalogs()).toBe(3);
  });

  it('is read again once, and then is not available', async () => {
    show(at('nothing'));

    await screen.findByText(MISSING, undefined, LONG);
    await settled();
    expect(catalogs()).toBe(2);
  });
});

describe('values that may be secret on the host page of one object', () => {
  const PLANTED = /planted-/;
  const SAFE = map({
    spec: map({
      password: text('planted-password'),
      plain: text('in-the-open'),
      keys: list([map({ apiKey: text('planted-key') })]),
    }),
    meta: map({ annotations: map({ copy: text('{"token":"planted-copy"}') }) }),
    checks: list([map({ name: text('Ready'), ok: text('True'), note: text('planted-message') })]),
  });
  const COVERED = [
    ['spec', 'password'],
    ['spec', 'keys', '0', 'apiKey'],
    ['meta', 'annotations', 'copy'],
    ['checks', '0', 'note'],
  ];
  const safeOf = (body: Value) => {
    const told = valve(body);

    return {
      ...told,
      record: {
        ...told.record,
        reference: {
          ...told.record.reference,
          address: { ...told.record.reference.address, type: 'safes' },
        },
      },
    };
  };

  const openSafe = async () => {
    wire.types = [
      addressed('safes', 'Safe', {
        presentation: {
          conditionsField: { path: ['checks'], type: 'name', status: 'ok', message: 'note' },
        },
      }),
    ];

    return openValve(SAFE, 'safes', safeOf(SAFE));
  };

  /** Everything the document holds: the text, and every name, tip and value of an attribute. */
  const held = () => document.documentElement.outerHTML;
  const openEveryGroup = async (user: ReturnType<typeof userEvent.setup>) => {
    for (
      let closed = document.querySelector(
        '[role="treeitem"][aria-expanded="false"] [data-ov-part="disclosure"]',
      );
      closed !== null;
      closed = document.querySelector(
        '[role="treeitem"][aria-expanded="false"] [data-ov-part="disclosure"]',
      )
    ) {
      await user.click(closed);
    }
  };

  it('covers each in every part of the overview until a person asks for one', async () => {
    wire.covered = () => COVERED;
    const user = userEvent.setup();
    await openSafe();
    await waitFor(() => {
      expect(sections()).toContain('field:spec');
    }, LONG);
    await openEveryGroup(user);
    expect(held()).toContain('in-the-open');
    expect(held()).toContain('(hidden: may be secret)');
    expect(held()).not.toMatch(PLANTED);

    await user.click(screen.getByRole('button', { name: 'Reveal Password' }));
    expect(await screen.findByRole('textbox', { name: 'Password' })).toHaveTextContent(
      'planted-password',
    );
    expect(held()).not.toMatch(/planted-(key|copy|message)/);
    await user.click(screen.getByRole('button', { name: 'Hide Password' }));
    expect(held()).not.toMatch(PLANTED);
  });

  it('lets a covered condition message be revealed, in the field it is of', async () => {
    wire.covered = () => COVERED;
    const user = userEvent.setup();
    await openSafe();
    await waitFor(() => {
      expect(sections()).toContain('field:checks');
    }, LONG);
    await openEveryGroup(user);
    await user.click(screen.getByRole('button', { name: 'Reveal Note' }));
    expect(await screen.findByRole('textbox', { name: 'Note' })).toHaveTextContent(
      'planted-message',
    );
  });

  it('draws nothing of the object that was there for one made again at its address', async () => {
    const answers: Array<PromiseWithResolvers<unknown>> = [];
    wire.covered = async () => {
      answers.push(Promise.withResolvers<unknown>());

      return answers.at(-1)!.promise;
    };

    wire.types = [addressed('safes', 'Safe')];
    const of = (incarnation: string, body: Value) => {
      const told = safeOf(body);

      return {
        ...told,
        record: { ...told.record, reference: { ...told.record.reference, incarnation } },
      };
    };

    const shown = await openValve(
      SAFE,
      'safes',
      of('one', map({ spec: map({ plain: text('of-the-old') }) })),
    );
    await waitFor(() => {
      expect(answers).toHaveLength(1);
    }, LONG);
    await act(async () => {
      answers[0].resolve([]);
      await answers[0].promise;
    });
    await waitFor(() => {
      expect(sections()).toContain('field:spec');
    }, LONG);
    await shown.later(of('two', map({ spec: map({ plain: text('of-the-new') }) })));
    expect(sections()).not.toContain('field:spec');
  });

  it('writes no covered value to the clipboard with the object that holds it', async () => {
    wire.covered = () => COVERED;
    const user = userEvent.setup();
    const written = vi.spyOn(navigator.clipboard, 'writeText');
    await openSafe();
    const row = await screen.findByRole('treeitem', { name: /^Keys/ }, LONG);
    fireEvent.contextMenu(row);
    await user.click(await screen.findByRole('menuitem', { name: 'Copy value' }));
    await waitFor(() => {
      expect(written).toHaveBeenCalledTimes(1);
    });
    expect(written.mock.calls[0]?.[0]).not.toMatch(PLANTED);
    expect(written.mock.calls[0]?.[0]).toContain('"apiKey": "••••••••"');

    fireEvent.contextMenu(screen.getByRole('treeitem', { name: 'Password, hidden' }));
    await screen.findByRole('menuitem', { name: 'Copy path' });
    expect(screen.queryByRole('menuitem', { name: 'Copy value' })).toBeNull();
  });

  it('asks about the newest body when the answer on its way is in, and draws each answer', async () => {
    const answers: Array<PromiseWithResolvers<unknown>> = [];
    wire.covered = async () => {
      answers.push(Promise.withResolvers<unknown>());

      return answers.at(-1)!.promise;
    };

    const asked = () => wire.calls.filter((call) => call.method === 'ConcealedValues').length;
    const shown = await openSafe();
    await waitFor(() => {
      expect(asked()).toBe(1);
    }, LONG);
    for (const [at, plain] of ['newer', 'newest'].entries()) {
      await shown.later(safeOf(map({ spec: map({ plain: text(plain) }) })));
      expect(asked()).toBe(at + 1);
      await act(async () => {
        answers[at].resolve([]);
        await answers[at].promise;
      });
      await waitFor(() => {
        expect(asked()).toBe(at + 2);
      }, LONG);
    }
  });

  it('draws nothing of the body before the host has said, and says so where it cannot', async () => {
    const answered = Promise.withResolvers<unknown>();
    wire.covered = async () => answered.promise;
    await openSafe();
    await waitFor(() => {
      expect(wire.calls.some((call) => call.method === 'ConcealedValues')).toBe(true);
    }, LONG);
    expect(held()).not.toMatch(PLANTED);
    expect(sections()).not.toContain('field:spec');
    await act(async () => {
      answered.reject(new Error('no'));
      await answered.promise.catch(() => undefined);
    });
    expect(
      await screen.findByText(
        'The host cannot say which values of this object may be secret, so they are not shown.',
      ),
    ).toBeVisible();
    expect(held()).not.toMatch(PLANTED);
  });
});

describe('write-only values on the host pages of one object', () => {
  const field = (name: string) => ({ Kind: 'field', Name: name });
  const VERDICT = {
    paths: [
      [field('token')],
      [field('accounts'), { Kind: 'item' }, field('code')],
      [field('byName'), { Kind: 'mapValue' }, field('phrase')],
    ],
  };
  const HELD = /hush-token|hush-code|hush-phrase/;
  const account = (name: string, code: string): Value =>
    map({ name: text(name), code: text(code) });
  const SAFE = map({
    label: text('old'),
    token: text('hush-token'),
    accounts: list([account('ops', 'hush-code')]),
    byName: map({ main: map({ phrase: text('hush-phrase') }) }),
  });
  const SAFE_SCHEMA = {
    definitions: {
      n1: {
        type: 'object',
        properties: {
          label: { $ref: '#/definitions/n2' },
          token: { $ref: '#/definitions/n3' },
          accounts: { $ref: '#/definitions/n4' },
        },
      },
      n2: { type: 'string' },
      n3: { type: 'string', writeOnly: true },
      n4: { type: 'array', items: { $ref: '#/definitions/n5' } },
      n5: {
        type: 'object',
        properties: { name: { $ref: '#/definitions/n2' }, code: { $ref: '#/definitions/n3' } },
      },
    },
  };
  const PATCHED: ResourceType['capabilities'] = [
    { operation: 'enumerate', scope: [] },
    { operation: 'mutationUpdate', scope: [], patch: true },
  ];
  const safe = (body: Value) => {
    const told = valve(body);

    return {
      ...told,
      record: {
        ...told.record,
        reference: {
          ...told.record.reference,
          address: { ...told.record.reference.address, type: 'safes' },
        },
      },
    };
  };

  const openSafe = async (
    capabilities: ResourceType['capabilities'] = PATCHED,
    body: Value = SAFE,
  ) => {
    wire.types = [addressed('safes', 'Safe', { capabilities })];

    return openValve(body, 'safes', safe(body));
  };

  const inputs = () =>
    [...document.querySelectorAll('input, textarea')]
      .map((input) => (input as HTMLInputElement).value)
      .join('\n');
  const editing = async () => {
    const shown = await openSafe();
    await user.click(await screen.findByRole('button', { name: 'Edit' }, LONG));
    await answerSchema(SAFE_SCHEMA);

    return shown;
  };

  let user: ReturnType<typeof userEvent.setup>;
  beforeEach(() => {
    wire.writeOnly = { safes: VERDICT };
    user = userEvent.setup();
  });

  it('draws none of them in the overview or in Raw, inside list items and map values too', async () => {
    const shown = await openSafe();
    await waitFor(() => {
      expect(sections()).toContain('field:accounts');
    }, LONG);
    expect(document.body.textContent).not.toMatch(HELD);
    expect(document.body.textContent).toContain('(write-only, not shown)');
    await shown.user.click(screen.getByRole('tab', { name: 'Raw' }));
    const raw = await screen.findByRole<HTMLTextAreaElement>(
      'textbox',
      { name: 'Raw object' },
      LONG,
    );
    expect(raw.value).not.toMatch(HELD);
    expect(raw.value).toContain('token: (write-only, not shown)');
    expect(raw.value).toContain('name: ops');
  });

  it('draws no value at all where the places cannot be listed', async () => {
    wire.writeOnly = { safes: { everything: true } };
    await openSafe();
    await waitFor(() => {
      expect(sections()).toContain('field:fields');
    }, LONG);
    expect(document.body.textContent).not.toMatch(HELD);
    expect(document.body.textContent).not.toContain('old');
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
  });

  it('draws no value before the host can say which are write-only, and reads the schema so that it can', async () => {
    wire.writeOnly = { safes: null };
    await openSafe();
    await says('Reading the schema of this type before its values are shown.');
    expect(document.body.textContent).not.toMatch(HELD);
    expect(document.body.textContent).not.toContain('old');
    await waitFor(() => {
      expect(schemaCalls()).toHaveLength(1);
    }, LONG);

    wire.writeOnly = { safes: VERDICT };
    await changed('safes');
    await waitFor(() => {
      expect(sections()).toContain('field:fields');
    }, LONG);
    expect(document.body.textContent).toContain('old');
    expect(document.body.textContent).not.toMatch(HELD);
  });

  it('keeps the values back, and says so, where the schema cannot be read', async () => {
    wire.writeOnly = { safes: null };
    await openSafe();
    await waitFor(() => {
      expect(schemaCalls()).toHaveLength(1);
      expect(wire.calls.filter((call) => call.method === 'Sync').length).toBeGreaterThan(1);
    }, LONG);
    await schemaEvent('1', { phase: 'failed', freshness: 'stale', coverage: 'unknown' });
    await says(
      'The host cannot say which values of this type are write-only, so they are not shown.',
    );
    expect(document.body.textContent).not.toMatch(HELD);
    expect(document.body.textContent).not.toContain('old');
  });

  it('puts none of them into the form, offers no YAML, and saves another field with each as it was', async () => {
    await editing();
    const label = await screen.findByRole('textbox', { name: /^Label/ }, LONG);
    expect(inputs()).not.toMatch(HELD);
    expect(screen.getByRole('dialog').textContent).not.toMatch(HELD);
    expect(screen.getByRole('radio', { name: 'YAML' })).toHaveAttribute('aria-disabled', 'true');
    await user.clear(label);
    await user.type(label, 'new');
    await press(user, 'Save');
    expect(sent('Run')[0]?.request.input.value.object).toEqual(
      map({
        label: text('new'),
        token: text('hush-token'),
        accounts: list([account('ops', 'hush-code')]),
        byName: map({ main: map({ phrase: text('hush-phrase') }) }),
      }),
    );
  });

  it('sends a new value typed into a write-only field', async () => {
    await editing();
    await user.type(await screen.findByLabelText('Token', { selector: 'input' }, LONG), 'typed');
    await press(user, 'Save');
    expect(sent('Run')[0]?.request.input.value.object).toEqual(
      map({
        label: text('old'),
        token: text('typed'),
        accounts: list([account('ops', 'hush-code')]),
        byName: map({ main: map({ phrase: text('hush-phrase') }) }),
      }),
    );
  });

  it('stands a conflict at its field, and the count at the foot takes the person to it', async () => {
    const { later } = await editing();
    const label = await screen.findByRole('textbox', { name: /^Label/ }, LONG);
    await user.clear(label);
    await user.type(label, 'new');
    const changed = safe(
      map({
        label: text('theirs'),
        token: text('hush-token'),
        accounts: list([account('ops', 'hush-code')]),
        byName: map({ main: map({ phrase: text('hush-phrase') }) }),
      }),
    );
    await later({ ...changed, record: { ...changed.record, sourceRevision: '42' } });
    await press(user, 'Save');
    const at = await screen.findByRole('group', { name: 'Label changed underneath' }, LONG);
    expect(at.closest('[data-ov-at]')?.getAttribute('data-ov-at')).toBe(
      label.closest('[data-ov-at]')?.getAttribute('data-ov-at'),
    );
    expect(screen.queryByRole('list', { name: 'Changed underneath' })).toBeNull();
    await press(user, '1 conflict');
    expect(within(at).getByRole('button', { name: 'Keep my value' })).toHaveFocus();
    await user.keyboard('{Enter}');
    // The answer is gone with its conflict: the next row has the focus, not the page.
    expect(screen.getByLabelText('Token', { selector: 'input' })).toHaveFocus();
  });

  it('keeps the height of the sheet while a conflict is answered, so that nothing moves, and scrolls to it', async () => {
    const scrolled: Element[] = [];
    // The test page lays nothing out: every box is given one height.
    Object.defineProperty(HTMLElement.prototype, 'offsetHeight', {
      configurable: true,
      get: () => 284,
    });
    Element.prototype.scrollIntoView = function scrollIntoView(this: Element) {
      scrolled.push(this);
    };

    try {
      const { later } = await editing();
      const label = await screen.findByRole('textbox', { name: /^Label/ }, LONG);
      await user.clear(label);
      await user.type(label, 'new');
      const frame = label.closest('[data-ov-part="body"]')?.parentElement;
      expect(frame?.style.height).toBe('');
      const changed = safe(
        map({
          label: text('theirs'),
          token: text('hush-token'),
          accounts: list([account('ops', 'hush-code')]),
          byName: map({ main: map({ phrase: text('hush-phrase') }) }),
        }),
      );
      await later({ ...changed, record: { ...changed.record, sourceRevision: '42' } });
      await press(user, 'Save');
      const at = await screen.findByRole('group', { name: 'Label changed underneath' }, LONG);
      expect(frame?.style.height).toBe('284px');
      expect(scrolled).toContain(at);
      await press(user, 'Keep my value');
      expect(frame?.style.height).toBe('');
    } finally {
      Reflect.deleteProperty(HTMLElement.prototype, 'offsetHeight');
      Reflect.deleteProperty(Element.prototype, 'scrollIntoView');
    }
  });

  it('says at a write-only field that it is unchanged, and nothing of it above the form', async () => {
    await editing();
    const token = await screen.findByLabelText<HTMLInputElement>(
      'Token',
      { selector: 'input' },
      LONG,
    );
    expect(token.placeholder).toBe('Unchanged');
    expect(screen.queryByText(/Write-only values are not shown/)).toBeNull();
  });

  it('draws neither side of a write-only value in a conflict, and taking theirs takes the typed one out', async () => {
    const { later } = await editing();
    const token = await screen.findByLabelText('Token', { selector: 'input' }, LONG);
    await user.type(token, 'typed');
    const changed = safe(
      map({
        label: text('old'),
        token: text('hush-changed'),
        accounts: list([account('ops', 'hush-code')]),
        byName: map({ main: map({ phrase: text('hush-phrase') }) }),
      }),
    );
    await later({ ...changed, record: { ...changed.record, sourceRevision: '42' } });
    await press(user, 'Save');
    const both = await screen.findByRole('group', { name: 'Token changed underneath' }, LONG);
    await waitFor(() => {
      expect(both.textContent).toMatch(/Mine.*Hidden.*Theirs.*Hidden/);
    }, LONG);
    expect(both.textContent).not.toMatch(/typed|hush/);
    await press(user, 'Take theirs');
    expect(screen.getByLabelText('Token', { selector: 'input' })).toHaveValue('');
    expect(sent('Run')).toEqual([]);
  });

  it('keeps the stored value when a typed one is cleared again', async () => {
    await editing();
    const token = await screen.findByLabelText('Token', { selector: 'input' }, LONG);
    await user.type(token, 'x');
    await user.clear(token);
    expect(screen.getByRole('button', { name: 'Save' })).toHaveAttribute('aria-disabled', 'true');
    expect(sent('Run')).toEqual([]);
  });

  it('sends no change that would write over a list which holds one', async () => {
    await editing();
    const name = await screen.findByRole('textbox', { name: /^Name/ }, LONG);
    await user.clear(name);
    await user.type(name, 'dev');
    await press(user, 'Save');
    await says(
      'Not sent: this edit would write over Accounts, which holds a write-only value that is not shown here.',
    );
    expect(sent('Run')).toEqual([]);
  });

  it('changes one member of a write-only object and keeps the others', async () => {
    wire.writeOnly = { safes: { paths: [[field('creds')]] } };
    await openSafe(
      PATCHED,
      map({
        label: text('old'),
        creds: map({ username: text('hush-user'), password: text('hush-pass') }),
      }),
    );
    await user.click(await screen.findByRole('button', { name: 'Edit' }, LONG));
    await answerSchema({
      definitions: {
        n1: {
          type: 'object',
          properties: { label: { $ref: '#/definitions/n2' }, creds: { $ref: '#/definitions/n3' } },
        },
        n2: { type: 'string' },
        n3: {
          type: 'object',
          writeOnly: true,
          properties: {
            username: { $ref: '#/definitions/n2' },
            password: { $ref: '#/definitions/n2' },
          },
        },
      },
    });
    await user.type(await screen.findByLabelText('Password', { selector: 'input' }, LONG), 'typed');
    await press(user, 'Save');
    expect(sent('Run')[0]?.request.input.value.object).toEqual(
      map({
        label: text('old'),
        creds: map({ username: text('hush-user'), password: text('typed') }),
      }),
    );
  });

  const withdrawn = async () =>
    tell('resource/catalog/presentation', {
      pluginId: 'acme',
      connectionId: 'north',
      type: 'safes',
      withdrawn: true,
    });

  it.each([
    ['is taken back', null],
    ['changes', { paths: [...VERDICT.paths, [field('label')]] }],
  ])(
    'stops drawing an open draft, and sends nothing of it, when what is write-only %s',
    async (_case, next) => {
      await editing();
      const label = await screen.findByRole('textbox', { name: /^Label/ }, LONG);
      await user.clear(label);
      await user.type(label, 'typed-here');

      wire.writeOnly = { safes: next };
      await withdrawn();

      await within(screen.getByRole('dialog')).findByText(
        'What is write-only of this type changed or is not known, so this draft is not shown and cannot be saved. It is kept until you close it.',
        undefined,
        LONG,
      );
      expect(within(screen.getByRole('dialog')).queryByRole('textbox')).toBeNull();
      expect(screen.queryByRole('button', { name: 'Save' })).toBeNull();
      expect(sent('Run')).toEqual([]);
    },
  );

  it('reads the schema for a Raw tab that has no answer of what is write-only, and says there that it failed', async () => {
    const shown = await openSafe();
    await waitFor(() => {
      expect(sections()).toContain('field:fields');
    }, LONG);
    await shown.user.click(screen.getByRole('tab', { name: 'Raw' }));
    await screen.findByRole<HTMLTextAreaElement>('textbox', { name: 'Raw object' }, LONG);

    wire.writeOnly = { safes: null };
    await withdrawn();
    await says('Reading the schema of this type before its values are shown.');
    expect(screen.queryByRole('textbox', { name: 'Raw object' })).toBeNull();
    await waitFor(() => {
      expect(opens().filter(({ binding }) => binding.source === 'schema').length).toBeGreaterThan(
        0,
      );
    }, LONG);
    await schemaEvent('1', { phase: 'failed', freshness: 'stale', coverage: 'unknown' });
    await says(
      'The host cannot say which values of this type are write-only, so they are not shown.',
    );
  });

  it('offers no edit of an object that holds one to a plugin that takes the whole object', async () => {
    await openSafe(EDITABLE);
    await says(
      'This object holds a write-only value and its plugin takes only the whole object, so it cannot be edited here.',
    );
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
  });
});

// The host's points on its own page of an object, and the actions its list has there: plugins that own no type are offered a tab and menu items on it.

const extensionViews = `System.register(['react/jsx-runtime'],function(ex){var jsx;return {setters:[function(m){jsx=m.jsx;}],execute:function(){
  ex('face',function Face(p){return jsx('p',{children:'Face '+JSON.stringify(p.input)});});
}};});`;
const extensionFeatures = `System.register([],function(ex){return {execute:function(){
  ex('tell',function(p){return {text:'About '+p.id};});
  ex('card',function(p){return {label:'Held',value:p.id};});
}};});`;

const OFFERS: readonly ExtensionOffer[] = [
  {
    id: 'face',
    label: 'Cog face',
    kind: 'view',
    protocol: 'host/resource-tab@1',
    requests: ['connection', 'id', 'name', 'plugin', 'scope', 'type', 'version'],
  },
  {
    id: 'tell',
    label: 'Describe cog',
    kind: 'menu',
    protocol: 'host/resource-item@1',
    requests: ['id'],
    action: { kind: 'info' },
  },
  {
    id: 'open',
    label: 'Show cog face',
    kind: 'menu',
    protocol: 'host/resource-item@1',
    requests: [],
    action: { kind: 'openView', point: 'host/resource-tab', offer: 'face' },
  },
  {
    id: 'card',
    label: 'Cog card',
    kind: 'section',
    protocol: 'host/resource-section@1',
    requests: ['id'],
  },
];
const ACME = [{ provider: 'acme', type: '*' }];
const BINDINGS: readonly ExtensionEdge[] = [
  { target: 'host/resource-tab', offer: 'face', when: [{ type: ACME }] },
  { target: 'host/resource-item', offer: 'tell', when: [{ type: ACME }] },
  { target: 'host/resource-item', offer: 'open' },
  { target: 'host/resource-section', offer: 'card', when: [{ type: ACME }] },
];

async function offered(...others: readonly ExtensionSource[]): Promise<ExtensionAuthority> {
  const authority = new ExtensionAuthority();
  const cogs: ExtensionSource = {
    id: 'cogs',
    generation: 'cogs-life',
    ordinaryReady: false,
    manifest: JSON.stringify({
      schemaVersion: 2,
      id: 'cogs',
      points: [],
      offers: OFFERS,
      bindings: BINDINGS,
    }),
  };
  const owner: ExtensionSource = {
    id: 'acme',
    generation: 'acme-life',
    ordinaryReady: true,
    manifest: JSON.stringify({
      schemaVersion: 2,
      id: 'acme',
      points: [],
      offers: [],
      bindings: [],
    }),
  };
  await authority.replaceSources([cogs, owner, ...others]);
  return authority;
}

const deletable = (): void => {
  wire.types = TYPES.map((type) => ({
    ...type,
    capabilities: [...type.capabilities, { operation: 'delete', scope: [] }],
  }));
};

/** What the host holds of the object `id`, as `ShownResource` answers it. */
const holds = (type: string, id = 'alpha'): void => {
  wire.shown.set(`address-${id}`, {
    reference: {
      address: {
        provider: 'acme',
        authority: 'a1',
        type,
        scope: [{ dimension: 'bay', value: 'east' }],
        id,
      },
      incarnation: `${id}-1`,
    },
    name: id,
    scope: ['bay=east'],
    version: 'raw',
  });
};

const revisioned = (told: ReturnType<typeof whole>) => ({
  ...told,
  record: { ...told.record, sourceRevision: '7' },
});
const pageTabs = () =>
  screen
    .getAllByRole('tab')
    .filter((tab) => tab.closest('[data-page-slot]') !== null)
    .map((tab) => tab.textContent);
const headerMenu = async (user: ReturnType<typeof userEvent.setup>) => {
  await waitFor(() => {
    expect(document.querySelector('[data-extension-slot~="host/resource-item"]')).not.toBeNull();
  }, LONG);
  await user.click(await screen.findByRole('button', { name: /^More actions for/ }, LONG));
  return within(await screen.findByRole('menu', undefined, LONG));
};

const items = (menu: Awaited<ReturnType<typeof headerMenu>>) =>
  menu.getAllByRole('menuitem').map((item) => item.getAttribute('aria-label') ?? item.textContent);

describe("the host's points and actions on its page of an object", { timeout: 30_000 }, () => {
  beforeAll(async () => {
    await Promise.all([
      import('./detail/resourcePlaces'),
      import('./extensions/LinkedFollower'),
      import('./extensions/openLinked'),
      import('./extensions/ServesFollowers'),
    ]);
  });
  beforeEach(() => {
    held = entries.map((entry) => ({ ...entry, generation: 'acme-life' }));
    type DeletedRecord = Awaited<ReturnType<typeof runDeleteBatch>>['record'];
    const deleted: Partial<DeletedRecord> = { id: 'deleted' };
    vi.mocked(runDeleteBatch)
      .mockReset()
      // oxlint-disable-next-line typescript/promise-function-async -- The binding promise retains its own cancel method.
      .mockImplementation((_plugin, request) =>
        CancellablePromise.resolve({
          record: deleted as DeletedRecord,
          outcomes: request.targets.map((target) => ({
            target,
            status: 'accepted' as const,
            reference: target.reference,
          })),
        }),
      );
    vi.spyOn(PluginManager, 'ReadExtensionAsset').mockImplementation(
      // oxlint-disable-next-line typescript/promise-function-async -- The binding promise retains its own cancel method.
      (_id: string, _generation: string, role: string) =>
        CancellablePromise.resolve(role === 'features' ? extensionFeatures : extensionViews),
    );
  });
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('has the tab, the header item and the row item of a plugin that owns no type, on a type no page claims', async () => {
    holds('valves');
    const { user } = show(objectAt('valves'), undefined, undefined, undefined, await offered());
    await object(revisioned(whole('valves', 'alpha', PUMP)));
    await waitFor(() => {
      expect(pageTabs()).toEqual(['Overview', 'Raw', 'Cog face']);
    }, LONG);
    await waitFor(() => {
      expect(document.querySelector('[data-detail-part="overview"]')!.textContent).toContain(
        'Cog card',
      );
      expect(screen.getByRole('group', { name: 'Cog card, cogs' })).toHaveTextContent('Heldalpha');
    }, LONG);
    const menu = await headerMenu(user);
    expect(items(menu)).toEqual(expect.arrayContaining(['Describe cog', 'Show cog face']));
    await user.click(menu.getByRole('menuitem', { name: 'Show cog face' }));
    expect(await screen.findByText(/^Face /, undefined, LONG)).toHaveTextContent('"id":"alpha"');
  });

  it("gives a row of its list the items, and opens the row's own page with the tab chosen", async () => {
    holds('valves');
    const { user } = show(at('valves'), undefined, undefined, undefined, await offered());
    await rows([record('valves', 'alpha', PUMP)]);
    const region = await table('Valve');
    const row = within(region).getByRole('row', { name: /alpha/ });
    await waitFor(() => {
      expect(document.querySelector('[data-extension-slot~="host/resource-item"]')).not.toBeNull();
    }, LONG);
    fireEvent.focusIn(within(row).getByRole('link', { name: 'alpha' }));
    await waitFor(() => {
      expect(wire.calls.some((call) => call.method === 'ShownResource')).toBe(true);
    }, LONG);
    await act(async () => {
      await Promise.resolve();
    });
    fireEvent.contextMenu(row, { button: 2, clientX: 40, clientY: 60 });
    await user.click(await screen.findByRole('menuitem', { name: 'Show cog face' }, LONG));
    await waitFor(() => {
      expect(screen.getByRole('heading', { level: 1, name: 'alpha' })).toBeVisible();
    }, LONG);
    await waitFor(() => {
      expect(opens().some(({ binding }) => binding.source === 'object')).toBe(true);
    }, LONG);
    // The chosen tab is selected once the page has its record and the host has said what it holds of it.
    await waitFor(() => {
      expect(wire.calls.filter((call) => call.method === 'Sync')).toHaveLength(2);
    }, LONG);
    await tellObject(revisioned(whole('valves', 'alpha', PUMP)));
    expect(await screen.findByText(/^Face /, undefined, LONG)).toHaveTextContent('"id":"alpha"');
    expect(screen.getByRole('tab', { name: 'Cog face', selected: true })).toBeVisible();
  });

  it('deletes the object that is shown as the list deletes its row', async () => {
    deletable();
    const { user } = show(objectAt('valves'), undefined, undefined, undefined, await offered());
    await object(revisioned(whole('valves', 'alpha', PUMP)));
    await user.click(await screen.findByRole('button', { name: 'Delete' }, LONG));
    await waitFor(() => {
      expect(runDeleteBatch).toHaveBeenCalledTimes(1);
    }, LONG);
    const [plugin, request] = vi.mocked(runDeleteBatch).mock.calls[0];
    expect(plugin).toBe('acme');
    expect(request).toMatchObject({
      route: { connection: 'north' },
      targets: [
        { reference: { incarnation: 'alpha-1', address: { id: 'alpha', type: 'valves' } } },
      ],
    });
  });

  it("goes back to the type's list once the object that was deleted from its page is gone", async () => {
    deletable();
    const { user } = show(objectAt('valves'), undefined, undefined, undefined, await offered());
    await object(revisioned(whole('valves', 'alpha', PUMP)));
    await user.click(await screen.findByRole('button', { name: 'Delete' }, LONG));
    await waitFor(() => {
      expect(runDeleteBatch).toHaveBeenCalledTimes(1);
    }, LONG);
    const state = {
      phase: 'not-found',
      freshness: 'live',
      coverage: 'complete',
      asOf: '2026-12-21T01:00:00Z',
      source: { owner: 'sessions', key: 'k' },
    };
    await tell('viewdata/batch', {
      events: [
        {
          viewId: `view-${String(wire.views)}`,
          viewGeneration: 'one',
          sequence: '3',
          kind: 'status',
          status: {
            state: 'following',
            mode: 'snapshotAndUpdates',
            count: { kind: 'exact', value: '0' },
          },
          state,
        },
      ],
    });
    expect(await table('Valve')).toBeVisible();
    expect(screen.queryByRole('heading', { level: 1, name: 'alpha' })).not.toBeInTheDocument();
  });

  it('draws no card before the values of the object are drawn, so that they push none', async () => {
    // The host cannot yet say which values are write-only: it reads the schema first.
    wire.writeOnly = { valves: null };
    holds('valves');
    show(objectAt('valves'), undefined, undefined, undefined, await offered());
    await object(revisioned(whole('valves', 'alpha', PUMP)));
    await waitFor(() => {
      expect(pageTabs()).toContain('Cog face');
    }, LONG);
    expect(screen.queryByRole('heading', { name: 'Cog card' })).toBeNull();

    wire.writeOnly = {};
    await changed('valves');
    expect(await screen.findByRole('heading', { name: 'Cog card' }, LONG)).toBeVisible();
    expect(sections().length).toBeGreaterThan(1);
  });

  it("gives a card that reads links what the host read of the types that the page's plugin lends it", async () => {
    contribution.mockReset().mockImplementation(
      // oxlint-disable-next-line typescript/promise-function-async -- The binding promise retains its own cancel method.
      (
        _contributor,
        _subject,
        {
          asks,
        }: {
          readonly asks: ReadonlyArray<{ readonly id: string; readonly kinds: readonly string[] }>;
        },
      ) =>
        CancellablePromise.resolve({
          asks: asks.map(({ id, kinds }) => ({
            id,
            linked: 'no',
            nodes: [],
            truncated: false,
            notLent: kinds,
          })),
        }),
    );
    holds('valves');
    const nuts: ExtensionSource = {
      id: 'nuts',
      generation: 'nuts-life',
      ordinaryReady: false,
      manifest: JSON.stringify({
        schemaVersion: 2,
        id: 'nuts',
        points: [],
        offers: [
          {
            id: 'claim',
            label: 'Claim',
            kind: 'section',
            protocol: 'host/resource-section@1',
            requests: [],
            linked: { of: 'acme', kinds: ['widgets'] },
          },
        ],
        bindings: [{ target: 'host/resource-section', offer: 'claim' }],
      }),
    };
    // oxlint-disable-next-line typescript/promise-function-async -- The binding promise retains its own cancel method.
    vi.spyOn(PluginManager, 'ReadExtensionAsset').mockImplementation((id: string) =>
      CancellablePromise.resolve(
        id === 'nuts'
          ? "System.register([],function(ex){return {execute:function(){ex('claim',function(p,linked){return {label:'Not shared',value:String(linked.notLent)};});}};});"
          : extensionFeatures,
      ),
    );
    show(objectAt('valves'), undefined, related().sources, undefined, await offered(nuts));
    await object(revisioned(whole('valves', 'alpha', PUMP)));
    await waitFor(() => {
      expect(screen.getByRole('group', { name: 'Claim, nuts' })).toHaveTextContent(
        'Not sharedwidgets',
      );
    }, LONG);
    expect(contribution).toHaveBeenCalledWith(
      'nuts',
      {
        pluginID: 'acme',
        route: { connection: 'north' },
        reference: expect.objectContaining({ incarnation: 'alpha-1' }) as unknown,
      },
      expect.objectContaining({
        asks: [expect.objectContaining({ kinds: ['widgets'], of: 'acme' }) as unknown],
      }) as unknown,
    );
  });

  it('offers the actions of the plugin for one object, as the list does for its row', async () => {
    wire.actions = [
      {
        id: 'spin',
        label: 'Spin up',
        description: 'Spins it up.',
        icon: 'play',
        scope: 'instance',
        streaming: false,
        effect: 'write',
      },
    ];
    const { user } = show(objectAt('valves'), undefined, undefined, undefined, await offered());
    await object(revisioned(whole('valves', 'alpha', PUMP)));
    await user.click(await screen.findByRole('button', { name: /^More actions for/ }, LONG));
    expect(await screen.findByRole('menuitem', { name: 'Spin up' }, LONG)).toBeVisible();
  });

  it('offers no Delete and no menu of an object that is gone, and its tab is about no object', async () => {
    deletable();
    holds('valves');
    let tabs: TabsStore | undefined;
    const session = startedOn(entries)!;
    show(objectAt('valves'), undefined, undefined, undefined, await offered(), {
      ...session,
      attach: (parts) => {
        tabs = parts.tabs as TabsStore;
        return session.attach(parts);
      },
    });
    const about = () =>
      tabs!.getSnapshot().tabs[tabs!.getSnapshot().active!]?.face.context?.resourceKey;
    await object(revisioned(whole('valves', 'alpha', PUMP)));
    await waitFor(() => {
      expect(about()).toBe('address-alpha');
    }, LONG);
    expect(await screen.findByRole('button', { name: 'Delete' }, LONG)).toBeVisible();
    await screen.findByRole('button', { name: /^More actions for/ }, LONG);
    const state = {
      phase: 'not-found',
      freshness: 'live',
      coverage: 'complete',
      asOf: '2026-12-21T01:00:00Z',
      source: { owner: 'sessions', key: 'k' },
    };
    await tell('viewdata/batch', {
      events: [
        {
          viewId: `view-${String(wire.views)}`,
          viewGeneration: 'one',
          sequence: '3',
          kind: 'status',
          status: {
            state: 'following',
            mode: 'snapshotAndUpdates',
            count: { kind: 'exact', value: '0' },
          },
          state,
        },
      ],
    });
    await waitFor(() => {
      expect(screen.queryByRole('button', { name: 'Delete' })).toBeNull();
      expect(screen.queryByRole('tab', { name: 'Cog face' })).toBeNull();
      expect(about()).toBeUndefined();
    }, LONG);
    expect(screen.queryByRole('button', { name: /^More actions for/ })).toBeNull();
  });

  it.each([
    ['cannot be read by its ID', 'cogs'],
    ['is marked sensitive', 'vaults'],
  ])(
    'reads the identity of an object of a type that %s where the type has Delete, and no part of its body',
    async (_case, type) => {
      deletable();
      show(objectAt(type), undefined, undefined, undefined, await offered());
      // A source that sent a body to a reader that takes none would still have none of it drawn.
      await object(revisioned(whole(type, 'alpha', map({ note: text('hand-written') }))));
      expect(await screen.findByRole('button', { name: 'Delete' }, LONG)).toBeVisible();
      expect(opens()).toEqual([expect.objectContaining({ projection: { noBody: true } })]);
      expect(document.body.textContent).not.toContain('hand-written');
      expect(sections()).toEqual(['identity']);
    },
  );

  it('reads the identity alone of a sensitive object, and gives it the points and Delete with no value', async () => {
    deletable();
    holds('tanks');
    const { user } = show(objectAt('tanks'), undefined, undefined, undefined, await offered());
    await object(revisioned(whole('tanks', 'alpha', map({}), 'partial')));
    await waitFor(() => {
      expect(pageTabs()).toEqual(['Overview', 'Cog face']);
    }, LONG);
    expect(opens()).toEqual([expect.objectContaining({ projection: { noBody: true } })]);
    expect(opens()[0].binding).not.toHaveProperty('require');
    expect(
      screen.getByText('This type is marked sensitive, so its values are not shown.'),
    ).toBeVisible();
    expect(screen.getByRole('button', { name: 'Delete' })).toBeVisible();
    await waitFor(() => {
      expect(screen.getByRole('group', { name: 'Cog card, cogs' })).toHaveTextContent('Heldalpha');
    }, LONG);
    await user.click(screen.getByRole('tab', { name: 'Cog face' }));
    expect(await screen.findByText(/^Face /, undefined, LONG)).toHaveTextContent('"id":"alpha"');
  });
});
