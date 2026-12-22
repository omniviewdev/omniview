import type { DetailPageV1, ListPageV1 } from '@omniviewdev/runtime/ui/pages/v1';
import type { ResourceType, TypePresentation, Value } from '@omniviewdev/runtime/ui/v2';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { acme, answering, widgetPage, WIDGETS } from '../testing';
import { PluginHost } from './PluginHost';
import type { PluginEntry } from './pluginStore';
import type { HostRoute } from './route';

// The host's schema list, through the window: a type of the plugin's catalog that no page of the plugin claims is listed by the host from the catalog alone. Only the lowest transport is replaced (`@wailsio/runtime`'s `Call` and `Events.On`), so the
// catalog, the binding views and what they are asked for are the runtime's own, and what the host opens is read from the wire.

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

  return { ids, calls: [] as WireCall[], handlers: new Map<string, Set<(event: { data: unknown }) => void>>(), types: [] as unknown[] };
});

const answer = (method: string, args: readonly unknown[]): unknown => {
  switch (method) {
    case 'CheckConnection': case 'StartConnection': return { status: 'CONNECTED', connection: { id: args[1], name: String(args[1]) }, error: '', details: '' };
    case 'Catalog': return { provider: 'acme', revision: '1', types: wire.types, coverage: { kind: 'complete', paths: [] } };
    case 'ResolveTarget': {
      const request = args[1] as { readonly type: string };
      return {
        targetId: `target-${request.type}`, catalogRevision: '1', authority: { continuity: 'connectionLocal', limitations: [] },
        target: { route: { connection: 'north' }, provider: 'acme', authority: 'a1', type: request.type, scope: [{ dimension: 'bay', match: 'any' }], representation: 'raw' },
      };
    }

    case 'Open': return { viewId: 'view', mode: 'snapshotAndUpdates', pullCursor: 'cursor', target: {} };
    default: return {};
  }
};

/* eslint-disable @typescript-eslint/naming-convention */
/* oxlint-disable typescript/promise-function-async -- a Wails call answers a promise that has a `cancel` of its own, which an async function would wrap away; and `ByID` and `ByName` are Wails' names */
vi.mock('@wailsio/runtime', async (importOriginal) => {
  const actual = await importOriginal<Record<string, unknown>>();
  const asked = (method: string, args: unknown[]) => {
    wire.calls.push({ method, args });
    return Object.assign(Promise.resolve(answer(method, args)), { cancel: async () => Promise.resolve() });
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

const TYPES: readonly ResourceType[] = [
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

function show(link: HostRoute) {
  const client = new QueryClient({ defaultOptions: { queries: { refetchOnWindowFocus: false } } });
  const view = render(
    <QueryClientProvider client={client}>
      <PluginHost plugins={plugins} inventory="ready" link={link} onRetry={vi.fn()} onRetryInventory={vi.fn()}
        terminals={{ shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } }} />
    </QueryClientProvider>,
  );
  return { view, user: userEvent.setup() };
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
const record = (type: string, id: string, body: Value) => ({
  key: `key-${id}`, addressKey: `address-${id}`, targetId: 't', route: { connection: 'north' }, displayName: id,
  record: {
    reference: { address: { provider: 'acme', authority: 'a1', type, scope: [{ dimension: 'bay', value: 'east' }], id }, incarnation: `${id}-1` },
    body, representation: { id: 'raw', revision: '1' }, coverage: { kind: 'partial', paths: [], reason: 'Reader projection.' },
  },
});

async function rows(records: readonly unknown[]) {
  await waitFor(() => {
    expect(wire.calls.some((call) => call.method === 'Sync')).toBe(true);
  }, LONG);
  const state = { phase: 'ready', freshness: 'live', coverage: 'complete', asOf: '2026-12-21T01:00:00Z', source: { owner: 'sessions', key: 'k' } };
  await tell('viewdata/batch', { events: [
    { viewId: 'view', viewGeneration: 'one', sequence: '1', kind: 'snapshot', records },
    { viewId: 'view', viewGeneration: 'one', sequence: '2', kind: 'snapshotEnd', status: { state: 'following', mode: 'snapshotAndUpdates', count: { kind: 'exact', value: '1' } }, state },
  ] });
}

/** The list's table, by its scroll region, which the page names with its title. */
const table = async (title: string) => screen.findByRole('region', { name: title }, LONG);
const headers = (within_: HTMLElement) => within(within_).getAllByRole('columnheader').map((header) => header.textContent?.trim()).filter(Boolean);
const cellsOf = (region: HTMLElement, name: string) => within(within(region).getByRole('row', { name: new RegExp(name) })).getAllByRole('cell').map((cell) => cell.textContent);

const width = window.innerWidth;
beforeEach(() => {
  // The handlers stay: the runtime subscribes to the views' events once for as long as a view it holds lingers.
  wire.calls.length = 0;
  wire.types = [...TYPES];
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
    expect(headers(region)).toEqual(['Name', 'bay', 'Size', 'Phase', '<b>Owner</b>', 'Ctor']);
    // The owner is a map and no member is called `constructor`: each is a dash, and nothing of a prototype is drawn.
    const drawn = cellsOf(region, 'alpha').join('|');
    expect(drawn).toContain('alpha|east|12|Spinning|');
    expect(drawn).not.toContain('function');
    expect(drawn).not.toContain('not a scalar');

    expect(opens()).toEqual([{
      binding: expect.objectContaining({ source: 'resources', plugin: 'acme', connection: 'north', type: 'sprockets' }),
      projection: { fields: ['/config/size', '/phase', '/config/owner', '/constructor'], displayName: true },
    }]);
    expect(wire.calls.map((call) => call.method).filter((method) => /schema/i.test(method))).toEqual([]);
  });

  it('has the name and the scope with no hints, and asks for no part of a body', async () => {
    show(at('cogs'));
    await rows([record('cogs', 'beta', map({}))]);
    expect(headers(await table('Cog'))).toEqual(['Name', 'bay']);
    // A projection that names no field takes whole records: the empty member name stands for none.
    expect(opens()[0]?.projection).toEqual({ fields: ['/'], displayName: true });
  });

  it('adds the age only where the type says where its creation time is', async () => {
    show(at('stamps'));
    await rows([record('stamps', 'gamma', map({ made: text('2026-12-20T00:00:00Z') }))]);
    expect(headers(await table('Stamp'))).toEqual(['Name', 'bay', 'Age']);
    expect(opens()[0]?.projection).toEqual({ fields: ['/made'], displayName: true });
  });

  it('keeps a wide-screen column off a narrow window', async () => {
    window.innerWidth = 1280;
    show(at('sprockets'));
    await rows([record('sprockets', 'alpha', map({}))]);
    expect(headers(await table('Sprocket'))).toEqual(['Name', 'bay', 'Size', 'Phase', 'Ctor']);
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

  it('links a name to the page of the object, which the host shows as not available until it has one', async () => {
    const { user } = show(at('cogs'));
    await rows([record('cogs', 'beta', map({}))]);
    await user.click(await screen.findByRole('link', { name: 'beta' }, LONG));
    expect(await screen.findByText('A detail page for this type is not available.', undefined, LONG)).toBeVisible();
  });

  it('draws the route of an object page without a plugin page for it', async () => {
    show({ plugin: 'acme', page: 'omniview.schema-object', connection: 'north', params: { type: 'cogs', id: 'beta' } });
    expect(await screen.findByText('A detail page for this type is not available.', undefined, LONG)).toBeVisible();
  });
});
