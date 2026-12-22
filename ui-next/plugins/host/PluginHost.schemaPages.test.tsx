import type { DetailPageV1, ListPageV1 } from '@omniviewdev/runtime/ui/pages/v1';
import type { ResourceType, TypePresentation, Value } from '@omniviewdev/runtime/ui/v2';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MenuHost } from '@omniviewdev/kit';
import type * as Kit from '@omniviewdev/kit';
import type * as RuntimeApi from '@omniviewdev/runtime/api';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { neighbourhood, node } from '../../graph/testing';
import { installPopover } from '../../shell/notices/testing';
import { recordedState } from '../../shell/settings/model/testing';
import { acme, answering, widgetPage, WIDGETS } from '../testing';
import type { HistorySource } from './historyHost';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from './pluginStore';
import { createSourceDouble, link } from './relationships/testing';
import type { HostRoute } from './route';

// The host's schema pages, through the window: a type of the plugin's catalog that no page of the plugin claims is listed, and one of its objects shown, by the host from the catalog alone. Only the lowest transport is replaced (`@wailsio/runtime`'s `Call`
// and `Events.On`), so the catalog, the binding views and what they are asked for are the runtime's own, and what the host opens is read from the wire. The graph the Relationships section reads is a double, and the editor of the Raw tab is a stand-in that
// shows what the page gave it: both are tested where they are made.

const hub = vi.hoisted((): { use: undefined | ((binding: unknown) => unknown) } => ({ use: undefined }));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => {
  const original = await importOriginal<typeof RuntimeApi>();
  return {
    ...original,
    useGraphBinding: (binding: unknown) => (hub.use !== undefined ? hub.use(binding) : original.useGraphBinding(binding as Parameters<typeof original.useGraphBinding>[0])),
  };
});

vi.mock('@omniviewdev/kit', async (importOriginal) => ({
  ...(await importOriginal<typeof Kit>()),
  CodeEditor: (props: Kit.CodeEditorProps) => (
    <textarea aria-label={props.accessibleLabel} value={props.value} readOnly={props.readOnly} data-writes={String(props.onChange !== undefined)} data-language={props.language as string} data-schema={JSON.stringify(props.schema ?? null)} onChange={() => undefined} />
  ),
}));

type WireCall = { readonly method: string; readonly args: readonly unknown[] };
const wire = await vi.hoisted(async () => {
  // A hoisted block runs before the file's static imports exist.
  const { readFileSync } = await import('node:fs');
  const path = await import('node:path');
  const ids = new Map<number, string>();
  const text = readFileSync(path.resolve(process.cwd(), 'packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper.ts'), 'utf8');
  for (const [, name, id] of text.matchAll(/export function (\w+)\([^)]*\)[^{]*\{\s*return \$Call\.ByID\((\d+)/g)) {
    ids.set(Number(id), String(name));
  }

  return { ids, calls: [] as WireCall[], handlers: new Map<string, Set<(event: { data: unknown }) => void>>(), types: [] as unknown[], views: 0, unresolved: false };
});

const answer = (method: string, args: readonly unknown[]): unknown => {
  switch (method) {
    case 'CheckConnection': case 'StartConnection': return { status: 'CONNECTED', connection: { id: args[1], name: String(args[1]) }, error: '', details: '' };
    case 'Catalog': return { provider: 'acme', revision: '1', types: wire.types, coverage: { kind: 'complete', paths: [] } };
    case 'ResolveTarget': {
      if (wire.unresolved) {
        throw new Error('The backend said no.');
      }

      const request = args[1] as { readonly type: string };
      return {
        targetId: `target-${request.type}`, catalogRevision: '1', authority: { continuity: 'connectionLocal', limitations: [] },
        target: { route: { connection: 'north' }, provider: 'acme', authority: 'a1', type: request.type, scope: [{ dimension: 'bay', match: 'any' }], representation: 'raw' },
      };
    }

    case 'Open': return { viewId: `view-${String(++wire.views)}`, mode: 'snapshotAndUpdates', pullCursor: 'cursor', target: {} };
    default: return {};
  }
};

/* eslint-disable @typescript-eslint/naming-convention */
/* oxlint-disable typescript/promise-function-async -- a Wails call answers a promise that has a `cancel` of its own, which an async function would wrap away; and `ByID` and `ByName` are Wails' names */
vi.mock('@wailsio/runtime', async (importOriginal) => {
  const actual = await importOriginal<Record<string, unknown>>();
  const asked = (method: string, args: unknown[]) => {
    wire.calls.push({ method, args });
    // A refusal the answer throws is a rejection of the call, as the host's is.
    return Object.assign(Promise.resolve().then(() => answer(method, args)), { cancel: async () => Promise.resolve() });
  };

  return {
    ...actual,
    Call: {
      ...(actual.Call as Record<string, unknown>),
      ByID: (id: number, ...args: unknown[]) => asked(wire.ids.get(id) ?? `id:${String(id)}`, args),
      ByName: (name: string, ...args: unknown[]) => asked(name.slice(name.lastIndexOf('.') + 1), args),
    },
    Events: { ...(actual.Events as Record<string, unknown>), On: (name: string, handler: (event: { data: unknown }) => void) => {
      const held = wire.handlers.get(name) ?? new Set();
      wire.handlers.set(name, held.add(handler));
      return () => held.delete(handler);
    } },
  };
});
/* eslint-enable @typescript-eslint/naming-convention */
/* oxlint-enable typescript/promise-function-async */

Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 600 : 0;
} });
Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: () => 1117 });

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

const typed = (type: string, displayName: string, presentation?: TypePresentation): ResourceType => ({
  type, displayName, identityDimensions: [{ name: 'bay', allowEmpty: false }], queryDimensions: [], representations: [{ id: 'raw', revision: '1' }], defaultRepresentation: 'raw',
  capabilities: [{ operation: 'enumerate', scope: [] }], ...(presentation === undefined ? {} : { presentation }),
});

/** A type whose plugin reads one object of it by its ID. */
const addressed = (type: string, displayName: string, patch: Partial<ResourceType> = {}): ResourceType => ({
  ...typed(type, displayName), queryDimensions: [{ name: 'item', allowEmpty: false, selectsId: true }], ...patch,
});

const TYPES: readonly ResourceType[] = [
  addressed('pumps', 'Pump', { presentation: { createdField: ['made'], statusField: ['phase'], statusRoles: { Spinning: 'running' }, conditionsField: { path: ['checks'], type: 'name', status: 'ok', reason: 'why', message: 'note', time: 'at' } } }),
  addressed('vaults', 'Vault', { history: { sensitive: true } }),
  typed('sprockets', 'Sprocket', hints),
  typed('cogs', 'Cog'),
  typed('stamps', 'Stamp', { createdField: ['made'] }),
  typed('widgets', 'Widget'),
  typed('grouped', 'Grouped'),
  typed('quiet', 'Quiet', { list: 'none' }),
];

const listed: ListPageV1<(typeof WIDGETS)[number]> = { ...widgetPage('Widgets', answering(WIDGETS)), resourceType: 'type:acme/widgets' };
const grouping: DetailPageV1 = {
  kind: 'detail',
  resourceType: 'type:acme/grouped',
  definition: { kind: 'Grouped', tile: { icon: 'box' }, identity: { name: 'name' }, list: { page: 'gadgets', label: 'Gadgets' }, tabs: [{ id: 'overview', label: 'Overview' }] },
  usePage: () => ({ source: { state: { kind: 'loading' }, view: undefined, refreshing: false, refresh: async () => undefined } }),
};

/** A list page that names a type of another provider claims nothing of this catalog's. */
const elsewhere: ListPageV1<(typeof WIDGETS)[number]> = { ...widgetPage('Cogs', answering(WIDGETS)), resourceType: 'type:elsewhere/cogs' };
const entries: readonly PluginEntry[] = [{ id: 'acme', name: 'Acme', phase: 'ready', contribution: acme({ pages: { ...acme().pages, widgets: listed, gadgets: elsewhere, grouped: grouping } }) }];

const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };
const noShells: readonly never[] = [];

const at = (type: string, page = 'omniview.schema'): HostRoute => ({ plugin: 'acme', page, connection: 'north', params: { type } });
/** The route of the host's page of the object `id` of `type`, in the bay `east`. */
const objectAt = (type: string, id = 'alpha', params: Readonly<Record<string, string>> = { 'scope.bay': '=east' }): HostRoute => ({ plugin: 'acme', page: 'omniview.schema-object', connection: 'north', params: { type, id, ...params } });

function show(link: HostRoute, client = new QueryClient({ defaultOptions: { queries: { refetchOnWindowFocus: false } } }), history?: PluginHostProps['history']) {
  // The window mounts one host of menus, which the menu of a tree's row is drawn in.
  const view = render(
    <MenuHost>
      <QueryClientProvider client={client}>
        <PluginHost plugins={plugins} inventory="ready" link={link} onRetry={vi.fn()} onRetryInventory={vi.fn()} {...(history === undefined ? {} : { history })}
          terminals={{ shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } }} />
      </QueryClientProvider>
    </MenuHost>,
  );
  return { view, client, user: userEvent.setup() };
}

const LONG = { timeout: 8000 };
const opens = () => wire.calls.filter((call) => call.method === 'Open').map((call) => {
  const request = call.args[0] as { readonly binding: string; readonly projection?: string };
  return { binding: JSON.parse(request.binding) as Record<string, unknown>, projection: request.projection === undefined ? undefined : JSON.parse(request.projection) as unknown };
});

const tell = async (name: string, data: unknown) => act(async () => {
  for (const handler of wire.handlers.get(name) ?? []) {
    handler({ data });
  }

  await Promise.resolve();
});

const text = (value: string): Value => ({ kind: 'string', value });
const map = (value: Record<string, Value>): Value => ({ kind: 'map', value });
/** A record as the host tells it to a reader that takes part of a body: partial, with what the source read (`read`) beside it. */
const record = (type: string, id: string, body: Value, read = 'complete') => ({
  key: `key-${id}`, addressKey: `address-${id}`, targetId: 't', route: { connection: 'north' }, displayName: id, projectedFrom: read,
  record: {
    reference: { address: { provider: 'acme', authority: 'a1', type, scope: [{ dimension: 'bay', value: 'east' }], id }, incarnation: `${id}-1` },
    body, representation: { id: 'raw', revision: '1' }, coverage: { kind: 'partial', paths: [], reason: 'Reader projection.' },
  },
});

/** Tells the view its records, and waits until the first of them is drawn: the runtime publishes a batch on the next frame. */
async function rows(records: ReadonlyArray<{ readonly displayName: string }>) {
  await waitFor(() => {
    expect(wire.calls.some((call) => call.method === 'Sync')).toBe(true);
  }, LONG);
  const viewId = `view-${String(wire.views)}`;
  const state = { phase: 'ready', freshness: 'live', coverage: 'complete', asOf: '2026-12-21T01:00:00Z', source: { owner: 'sessions', key: 'k' } };
  await tell('viewdata/batch', { events: [
    { viewId, viewGeneration: 'one', sequence: '1', kind: 'snapshot', records },
    { viewId, viewGeneration: 'one', sequence: '2', kind: 'snapshotEnd', status: { state: 'following', mode: 'snapshotAndUpdates', count: { kind: 'exact', value: '1' } }, state },
  ] });
  await screen.findByText(records[0].displayName, undefined, LONG);
}

/** The list's table, by its scroll region, which the page names with its title. */
const table = async (title: string) => screen.findByRole('region', { name: title }, LONG);
const headers = (within_: HTMLElement) => within(within_).getAllByRole('columnheader').map((header) => header.textContent?.trim()).filter(Boolean);
const cellsOf = (region: HTMLElement, name: string) => within(within(region).getByRole('row', { name: new RegExp(name) })).getAllByRole('cell').map((cell) => cell.textContent);

const width = window.innerWidth;
beforeAll(() => {
  installPopover();
});
beforeEach(() => {
  // The handlers stay: the runtime subscribes to the views' events once for as long as a view it holds lingers.
  wire.calls.length = 0;
  wire.types = [...TYPES];
  wire.unresolved = false;
  hub.use = undefined;
  window.innerWidth = 1440;
});
afterEach(() => {
  cleanup();
  window.innerWidth = width;
  window.location.hash = '';
});

describe('the schema list of a type no page claims', () => {
  it('draws the name, the scope and the hinted columns, reads no schema, and asks for exactly the hinted paths', async () => {
    show(at('sprockets'));
    await rows([record('sprockets', 'alpha', map({
      config: map({ size: { kind: 'int64', value: '12' }, owner: map({ team: text('not a scalar') }) }),
      phase: text('Spinning'),
      made: { kind: 'timestamp', value: '2026-12-20T00:00:00Z' },
    }))]);

    const region = await table('Sprocket');
    expect(headers(region)).toEqual(['Name', 'bay', 'Age', 'Size', 'Phase', '<b>Owner</b>', 'Ctor']);
    // The owner is a map and no member is called `constructor`: each is a dash, and nothing of a prototype is drawn.
    const drawn = cellsOf(region, 'alpha').join('|');
    expect(drawn).toContain('alpha|east|');
    expect(drawn).toContain('|12|Spinning|');
    expect(drawn).not.toContain('function');
    expect(drawn).not.toContain('not a scalar');

    expect(opens()).toEqual([{
      binding: expect.objectContaining({ source: 'resources', plugin: 'acme', connection: 'north', type: 'sprockets' }),
      projection: { noBody: true, fields: ['/made', '/config/size', '/phase', '/config/owner', '/constructor'], displayName: true },
    }]);
    expect(wire.calls.map((call) => call.method).filter((method) => /schema/i.test(method))).toEqual([]);
  });

  it('has the name and the scope with no hints, and asks for no part of a body', async () => {
    show(at('cogs'));
    await rows([record('cogs', 'beta', map({}))]);
    expect(headers(await table('Cog'))).toEqual(['Name', 'bay']);
    expect(opens()[0]?.projection).toEqual({ noBody: true, displayName: true });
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
    await tell('connection/status', { pluginID: 'acme', connectionID: 'north', status: 'CONNECTED' });
    expect(await screen.findByText('The type could not be read.', undefined, LONG)).toBeVisible();
    expect(opens()).toHaveLength(before);
  });

  it('draws the columns of the catalog that a revisit reads again, not those of the one it held', async () => {
    const first = show(at('cogs'));
    await rows([record('cogs', 'beta', map({}))]);
    await table('Cog');

    // The host has more to show: the page on screen keeps its columns.
    wire.types = [TYPES[0], typed('cogs', 'Cog', { columns: [{ id: 'teeth', title: 'Teeth', path: ['teeth'], cell: 'number', priority: 0 }] }), ...TYPES.slice(2)];
    await tell('resource/catalog/presentation', { pluginId: 'acme', connectionId: 'north', type: 'cogs', withdrawn: false });
    expect(headers(screen.getByRole('region', { name: 'Cog' }))).toEqual(['Name', 'bay']);
    first.view.unmount();

    show(at('cogs'), first.client);
    await waitFor(() => {
      expect(headers(screen.getByRole('region', { name: 'Cog' }))).toEqual(['Name', 'bay', 'Teeth']);
    }, LONG);
  });

  it('adds the age only where the type says where its creation time is', async () => {
    show(at('stamps'));
    await rows([record('stamps', 'gamma', map({ made: text('2026-12-20T00:00:00Z') }))]);
    expect(headers(await table('Stamp'))).toEqual(['Name', 'bay', 'Age']);
    expect(opens()[0]?.projection).toEqual({ noBody: true, fields: ['/made'], displayName: true });
  });

  it('draws one age where a hint is the age of the creation time', async () => {
    wire.types = [typed('stamps', 'Stamp', { createdField: ['made'], columns: [{ id: 'since', title: 'Since', path: ['made'], cell: 'age', priority: 0 }] })];
    show(at('stamps'));
    await rows([record('stamps', 'gamma', map({ made: text('2026-12-20T00:00:00Z') }))]);
    expect(headers(await table('Stamp'))).toEqual(['Name', 'bay', 'Since']);
  });

  it('keeps a wide-screen column off a narrow window', async () => {
    window.innerWidth = 1280;
    show(at('sprockets'));
    await rows([record('sprockets', 'alpha', map({}))]);
    expect(headers(await table('Sprocket'))).toEqual(['Name', 'bay', 'Age', 'Size', 'Phase', 'Ctor']);
  });

  it('takes a withdrawn hint away at once, and gains no column until the next visit', async () => {
    show(at('sprockets'));
    await rows([record('sprockets', 'alpha', map({ phase: text('Spinning') }))]);
    const region = await table('Sprocket');
    expect(headers(region)).toContain('Phase');

    wire.types = [typed('sprockets', 'Sprocket', { columns: [...hints.columns!.slice(0, 1), { id: 'late', title: 'Late', path: ['late'], cell: 'text', priority: 0 }], statusRoles: hints.statusRoles }), ...TYPES.slice(1)];
    await tell('resource/catalog/presentation', { pluginId: 'acme', connectionId: 'north', type: 'sprockets', withdrawn: true });
    await waitFor(() => {
      expect(wire.calls.filter((call) => call.method === 'Catalog')).toHaveLength(2);
    }, LONG);
    await waitFor(() => {
      expect(headers(screen.getByRole('region', { name: 'Sprocket' }))).not.toContain('Phase');
    }, LONG);
    // The new type says no creation time either, so the age goes with it.
    expect(headers(screen.getByRole('region', { name: 'Sprocket' }))).toEqual(['Name', 'bay', 'Size']);
  });

  it.each([
    ['a list page of the plugin names', 'widgets'],
    ['a detail page whose list is a page of the plugin names', 'grouped'],
    ['the plugin says is listed only where it lists it', 'quiet'],
    ['the plugin does not serve', 'nothing'],
  ])('is not available for a type that %s', async (_case, type) => {
    show(at(type));
    expect(await screen.findByText('This list is not available.', undefined, LONG)).toBeVisible();
    expect(opens()).toEqual([]);
  });

  it('links a name to the host\'s page of the object', async () => {
    const { user } = show(at('cogs'));
    await rows([record('cogs', 'beta', map({}))]);
    await user.click(await screen.findByRole('link', { name: 'beta' }, LONG));
    expect(await screen.findByRole('heading', { level: 1, name: 'beta' }, LONG)).toBeVisible();
  });
});

/** Tells the view of a point read its one record. */
async function object(told: unknown) {
  await waitFor(() => {
    expect(wire.calls.some((call) => call.method === 'Sync')).toBe(true);
  }, LONG);
  const viewId = `view-${String(wire.views)}`;
  const state = { phase: 'ready', freshness: 'live', coverage: 'complete', asOf: '2026-12-21T01:00:00Z', source: { owner: 'sessions', key: 'k' } };
  await tell('viewdata/batch', { events: [
    { viewId, viewGeneration: 'one', sequence: '1', kind: 'snapshot', records: [told] },
    { viewId, viewGeneration: 'one', sequence: '2', kind: 'snapshotEnd', status: { state: 'following', mode: 'snapshotAndUpdates', count: { kind: 'exact', value: '1' } }, state },
  ] });
  await waitFor(() => {
    expect(document.querySelector('[data-detail-section="identity"]')).not.toBeNull();
  }, LONG);
}

/** A record as a point read tells it: the whole object, unless `coverage` says the source read part of it. */
const whole = (type: string, id: string, body: Value, coverage = 'complete') => ({
  key: `key-${id}`, addressKey: `address-${id}`, targetId: 't', route: { connection: 'north' },
  record: {
    reference: { address: { provider: 'acme', authority: 'a1', type, scope: [{ dimension: 'bay', value: 'east' }], id }, incarnation: `${id}-1` },
    body, representation: { id: 'raw', revision: '1' }, coverage: { kind: coverage, paths: [] },
  },
});

const list = (value: readonly Value[]): Value => ({ kind: 'list', value });
const sections = () => [...document.querySelectorAll('[data-detail-section]')].map((section) => section.getAttribute('data-detail-section'));
const section = (id: string) => {
  const found = document.querySelector<HTMLElement>(`[data-detail-section="${id}"]`);
  expect(found, id).not.toBeNull();

  return found!;
};

/** The value of the pair of the identity section under `label`. */
const pair = (label: string) => within(section('identity')).getByText(label, { selector: 'dt' }).nextElementSibling as HTMLElement;
const schemaCalls = () => opens().filter(({ binding }) => binding.source === 'schema');
const reads = () => wire.calls.map((call) => call.method).filter((method) => ['Get', 'Enumerate', 'List', 'Schema', 'SchemaFields', 'EditorSchema', 'Run', 'Mutate'].includes(method));

const PUMP = map({
  made: { kind: 'timestamp', value: '2026-12-20T00:00:00Z' },
  phase: text('Spinning'),
  checks: list([map({ name: text('Ready'), ok: text('True'), why: text('Primed'), note: text('<a href="https://elsewhere.example">all good</a>'), at: text('2026-12-20T00:00:00Z') }), map({ name: list([]) })]),
  config: map({ size: { kind: 'int64', value: '9007199254740993' }, peer: text('https://elsewhere.example/cogs/1') }),
  note: text('hand-written'),
});

/** The window's history over a graph double that says one neighbour of the object, and keeps what it was asked. */
function related() {
  const { source, asked, double } = createSourceDouble(neighbourhood([node('pumps', 'alpha', 0, 'live', [['bay', 'east']]), node('cogs', 'c', 1)], [link(0, 1, 'uses', { origin: 'live', from: '' })]));
  hub.use = double.use as (binding: unknown) => unknown;
  const recorded = recordedState([]);
  const history: HistorySource = { ...source, recorded: { getSnapshot: () => recorded, subscribe: () => () => undefined, markNoticed: async () => undefined }, offered: () => true };
  return { history, asked };
}

/** Tells the open schema view an event: its state, and the answer when the event carries one. */
async function schemaEvent(sequence: string, state: Readonly<Record<string, string>>, answered?: string) {
  const schema = answered === undefined ? {} : {
    schema: {
      type: 'pumps', target: { representation: { id: 'raw', revision: '1' } }, observation: answered, status: 'available',
      root: '#/definitions/n1', document: { documentId: answered, schema: { definitions: { n1: { description: answered } } } },
    },
  };
  await tell('viewdata/batch', { events: [{ viewId: `view-${String(wire.views)}`, viewGeneration: 'one', sequence, kind: 'schema', ...schema, state: { asOf: '2026-12-21T01:00:00Z', source: { owner: 'catalog', key: 'k' }, ...state } }] });
}

/** Opens the menu of the row of a tree that is named, and copies its path. */
async function copyPath(user: ReturnType<typeof userEvent.setup>, field: string, row: RegExp) {
  fireEvent.contextMenu(within(section(`field:${field}`)).getByRole('treeitem', { name: row }), { button: 2 });
  await user.click(await screen.findByRole('menuitem', { name: 'Copy path' }, LONG));
}

describe('the schema page of one object', () => {
  it('reads that one object, and draws identity, status, conditions, a tree of each other field and the relationships, with no schema read', async () => {
    show(objectAt('pumps'), undefined, related().history);
    await object(whole('pumps', 'alpha', PUMP));

    await waitFor(() => {
      expect(sections()).toEqual(['identity', 'conditions', 'field:config', 'field:note', 'host/relationships']);
    }, LONG);
    expect(screen.getByRole('heading', { level: 1, name: 'alpha' })).toBeVisible();
    expect(pair('Name')).toHaveTextContent('alpha');
    expect(pair('bay')).toHaveTextContent('east');
    expect(pair('Status')).toHaveTextContent('Spinning');
    expect(pair('Status').querySelector('[data-ov-role]')).toHaveAttribute('data-ov-role', 'running');
    const conditions = within(section('conditions'));
    expect(conditions.getAllByRole('columnheader').map((header) => header.textContent)).toEqual(['Type', 'Status', 'Reason', 'Message', 'Time']);
    expect(conditions.getByText('Primed')).toBeInTheDocument();
    // A value of the record is text: no link is made of what it holds.
    expect(conditions.getByText('<a href="https://elsewhere.example">all good</a>')).toBeInTheDocument();
    expect(within(section('field:config')).getByText('9007199254740993n')).toBeInTheDocument();
    expect(document.querySelector('a[href*="elsewhere.example"]')).toBeNull();

    // The host checks what the page checked, against its own catalog, at every open.
    expect(opens().map(({ binding }) => binding)).toEqual([expect.objectContaining({
      source: 'object', plugin: 'acme', require: 'pointNotSensitive',
      subject: { route: { connection: 'north' }, reference: { address: { provider: 'acme', authority: 'a1', type: 'pumps', scope: [{ dimension: 'bay', value: 'east' }], id: 'alpha' } } },
    })]);
    expect(reads()).toEqual([]);
  });

  it('shows a status word the type gives no role with the info role, cuts a long one, and draws a dash for a wrong shape', async () => {
    show(objectAt('pumps'));
    await object(whole('pumps', 'alpha', map({ phase: text(`Wobbling ${'x'.repeat(400)}`), made: { kind: 'int64', value: '7' } })));
    const status = pair('Status');
    expect(status.querySelector('[data-ov-role]')).toHaveAttribute('data-ov-role', 'info');
    expect(status.textContent).toHaveLength(128);
    expect(status.textContent).toMatch(/^Wobbling x+…$/);
    expect(within(pair('Age')).getByRole('img', { name: 'Not applicable' })).toHaveTextContent('—');
  });

  it('draws a dash for a status that is no scalar and for conditions that are no list', async () => {
    show(objectAt('pumps'));
    await object(whole('pumps', 'alpha', map({ phase: map({}), checks: text('broken') })));
    expect(within(pair('Status')).getByRole('img', { name: 'Not applicable' })).toHaveTextContent('—');
    expect(within(section('conditions')).getByRole('img', { name: 'Not applicable' })).toHaveTextContent('—');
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
    expect(schemaCalls()[0]?.binding).toEqual(expect.objectContaining({ plugin: 'acme', connection: 'north', type: 'pumps' }));

    await user.click(screen.getByRole('tab', { name: 'Overview' }));
    await user.click(screen.getByRole('tab', { name: 'Raw' }));
    expect(await screen.findByRole('textbox', { name: 'Raw object' }, LONG)).toBeVisible();
    expect(schemaCalls()).toHaveLength(1);
    expect(reads()).toEqual([]);
  });

  it.each([
    ['the plugin cannot read by its ID', 'cogs', 'This plugin cannot read one object of this type by its ID, so its values are not shown.'],
    ['is marked sensitive', 'vaults', 'This type is marked sensitive, so its values are not shown.'],
  ])('names an object of a type that %s, says why it shows no more, and reads nothing', async (_case, type, notice) => {
    const graph = related();
    show(objectAt(type), undefined, graph.history);
    expect(await screen.findByText(notice, undefined, LONG)).toBeVisible();
    expect(screen.getByRole('heading', { level: 1, name: 'alpha' })).toBeVisible();
    expect(pair('bay')).toHaveTextContent('east');
    expect(sections()).toEqual(['identity']);
    expect(screen.queryByRole('tab', { name: 'Raw' })).toBeNull();
    expect(opens()).toEqual([]);
    expect(reads()).toEqual([]);
    // A live neighbourhood is read from the plugin's collections.
    await act(async () => {
      const { promise, resolve } = Promise.withResolvers<void>();
      requestAnimationFrame(() => requestAnimationFrame(() => {
        resolve();
      }));
      await promise;
    });
    expect(graph.asked).toEqual([]);
  });

  it('draws no value of an object that its source read only partly', async () => {
    const graph = related();
    const { user } = show(objectAt('pumps'), undefined, graph.history);
    await object(whole('pumps', 'alpha', PUMP, 'partial'));
    expect(screen.getByText('Only part of this object was read, so its values are not shown.')).toBeVisible();
    expect(sections()).toEqual(['identity']);
    await user.click(screen.getByRole('tab', { name: 'Raw' }));
    expect(await screen.findByText('Only part of this object was read, so its values are not shown.', undefined, LONG)).toBeVisible();
    expect(screen.queryByRole('textbox')).toBeNull();
    expect(document.body.textContent).not.toContain('hand-written');
    expect(document.body.textContent).not.toContain('Spinning');
    expect(schemaCalls()).toEqual([]);
    expect(graph.asked).toEqual([]);
  });

  it('copies the path of a row from the root of the object, not from its field', async () => {
    const { user } = show(objectAt('pumps'));
    await object(whole('pumps', 'alpha', map({ 'a/b~c': map({ replicas: text('two') }), note: text('hand-written') })));

    await copyPath(user, 'a/b~c', /^replicas/);
    expect(await navigator.clipboard.readText()).toBe('/a~1b~0c/replicas');
    await copyPath(user, 'note', /^note/);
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
    ['with a dimension the type has not', objectAt('pumps', 'alpha', { 'scope.bay': '=east', 'scope.deck': '=one' })],
    ['with a dimension that is not written as a value', objectAt('pumps', 'alpha', { 'scope.bay': 'east' })],
    ['with no value for a dimension that needs one', objectAt('pumps', 'alpha', { 'scope.bay': '=' })],
    ['with no id', objectAt('pumps', '')],
  ])('is not available, and reads nothing, for a route %s', async (_case, route) => {
    show(route);
    expect(await screen.findByText('A detail page for this type is not available.', undefined, LONG)).toBeVisible();
    expect(opens()).toEqual([]);
  });
});
