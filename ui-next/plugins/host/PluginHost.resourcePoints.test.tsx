import { MenuHost } from '@omniviewdev/kit';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { PluginManager } from '@omniviewdev/runtime/api';
import type * as Wails from '@wailsio/runtime';
import type { ExtensionEdge, ExtensionOffer } from '@omniviewdev/runtime/internal/extensions-v2';
import type { DetailPageV1, DetailSource, ListPageV1, ListPageViewV1 } from '@omniviewdev/runtime/ui/pages/v1';
import type { HostRecord } from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useCallback, useMemo, useSyncExternalStore } from 'react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { useNotices, type NoticesStore } from '../../shell';
import { memoryBindings } from '../../shell/chords/testing';
import { provideKeymapBindings } from '../../shell/chords/windowBindings';
import { STATE_VERSION, type TabsStore } from '../../shell/core/tabs';
import { installPopover, teardown } from '../../shell/notices/testing';
import { installDialog } from '../../shell/palette/testing';
import { openSession, SESSION_VERSION } from '../../shell/session';
import { memoryStorage } from '../../shell/session/testing';
import { acme } from '../testing';
import { ExtensionAuthority, type ExtensionSource } from './extensionAuthority';
import { ExtensionAuthorityContext } from './extensionAuthorityContext';
import { pluginSource, unusedVerbs } from './homeTesting';
import { ServesGate } from './ServesGate';
import { PluginHost } from './PluginHost';
import { NO_ROUTE } from './route';

// The host's own points of a resource, on pages and rows of a plugin that does nothing for them: no scope key, no outlet. The contributors own no type. What a contributor is told of the resource is the host's
// reading of it, which the fixture answers as the host's Go does, and never what the page's record says.

const host = vi.hoisted(() => ({
  /** What the host holds, by address key. */
  held: new Map<string, unknown>(),
  asks: [] as unknown[][],
  released: [] as unknown[][],
  told: new Set<(event: { data: unknown }) => void>(),
  confirm: vi.fn(),
}));
vi.mock('@wailsio/runtime', async (original) => {
  const actual = await original<typeof Wails>();
  return {
    ...actual,
    Events: {
      ...actual.Events,
      On: (name: string, listener: (event: { data: unknown }) => void) => {
        if (name !== 'resource/shown/changed') {
          return () => undefined;
        }

        host.told.add(listener);
        return () => {
          host.told.delete(listener);
        };
      },
    },
  };
});
vi.mock('../../../packages/omniviewdev-runtime/src/resource/v2/shown', () => ({
  askShown: async (...args: unknown[]) => {
    host.asks.push(args);
    const [, , key, , tests] = args as [string, string, string, number, unknown[]];
    return { labels: tests.map(() => 'yes'), resource: host.held.get(key) ?? null };
  },
  releaseShown: async (...args: unknown[]) => {
    host.released.push(args);
  },
}));
vi.mock('../../../packages/omniviewdev-runtime/src/resource/v2/client', async (original) => ({
  ...await original<Record<string, unknown>>(),
  Catalog: async () => ({ provider: 'acme', revision: '1', coverage: { kind: 'complete' }, types: [{ type: 'items' }] }),
}));
vi.mock('../../../packages/omniviewdev-runtime/src/hooks/connection/useConnectionReadiness', () => ({ useConnectionReadiness: () => ({ phase: 'connected' }) }));
vi.mock('../../../packages/omniviewdev-runtime/src/hooks/resource/useConnectionGeneration', () => ({ useConnectionGeneration: () => 1 }));
vi.mock('../../../packages/omniviewdev-runtime/src/hooks/resource/useConnectionQueryGuard', () => ({
  useConnectionQueryGuard: () => (_key: unknown, _signal: unknown, read: () => unknown) => read(),
}));
vi.mock('../../../packages/omniviewdev-runtime/src/action/host', async (original) => ({
  ...await original<Record<string, unknown>>(),
  GetActions: async () => [],
  GetHostActions: async () => ({ revision: 0, actions: [] }),
  confirmExtensionCommand: host.confirm,
}));

const views = `System.register(['react/jsx-runtime'],function(ex){var jsx;return {setters:[function(m){jsx=m.jsx;}],execute:function(){
  ex('face',function Face(p){return jsx('p',{children:'Face '+JSON.stringify(p.input)});});
}};});`;
const features = `System.register([],function(ex){return {execute:function(){
  ex('tell',function(p){return {text:'About '+p.name+' '+p.id};});
  ex('purge',function(){return Promise.resolve({ok:true,message:'Purged'});});
}};});`;

const readAsset = vi.fn();
function assetRead(text: string): PromiseLike<string> & { cancel(): Promise<void> } {
  return Object.assign(Promise.resolve(text), { cancel: async () => undefined });
}

const ITEMS = [{ provider: 'acme', type: 'items' }];
function contributor(id: string, offers: readonly ExtensionOffer[], bindings: readonly ExtensionEdge[]): ExtensionSource {
  return { id, generation: `${id}-life`, ordinaryReady: false, manifest: JSON.stringify({ schemaVersion: 2, id, points: [], offers, bindings }) };
}

const cogs = contributor('cogs', [
  { id: 'face', label: 'Cog face', kind: 'view', protocol: 'host/resource-tab@1', requests: ['connection', 'id', 'name', 'plugin', 'scope', 'type', 'version'] },
  { id: 'tell', label: 'Describe cog', kind: 'menu', protocol: 'host/resource-item@1', requests: ['id', 'name'], action: { kind: 'info' } },
  { id: 'open', label: 'Show cog face', kind: 'menu', protocol: 'host/resource-item@1', requests: [], action: { kind: 'openView', point: 'host/resource-tab', offer: 'face' } },
  { id: 'purge', label: 'Purge cog', kind: 'menu', protocol: 'host/resource-item@1', requests: ['name', 'type'], action: { kind: 'command', confirm: { title: 'Purge?', body: 'It goes.', verb: 'Purge' } } },
], [
  { target: 'host/resource-tab', offer: 'face', when: [{ type: ITEMS }, { label: 'app' }] },
  { target: 'host/resource-item', offer: 'tell', when: [{ serves: ITEMS }] },
  { target: 'host/resource-item', offer: 'open' },
  { target: 'host/resource-item', offer: 'purge', when: [{ type: ITEMS }] },
]);
const bolts = contributor('bolts', [
  { id: 'face', label: 'Bolt face', kind: 'view', protocol: 'host/resource-tab@1', requests: [] },
  { id: 'tell', label: 'Describe bolt', kind: 'menu', protocol: 'host/resource-item@1', requests: ['id', 'name'], action: { kind: 'info' } },
], [{ target: 'host/resource-tab', offer: 'face' }, { target: 'host/resource-item', offer: 'tell' }]);
const owner: ExtensionSource = { id: 'owner', generation: 'owner-life', ordinaryReady: true, manifest: JSON.stringify({ schemaVersion: 2, id: 'owner', points: [], offers: [], bindings: [] }) };

const NO_LANE: readonly never[] = [];
const NO_SHELLS: readonly never[] = [];
type Row = { readonly key: string; readonly name: string };
function recordOf(name: string, { connection = 'west', incarnation = `uid-${name}` }: { readonly connection?: string; readonly incarnation?: string } = {}): HostRecord {
  return {
    key: name, addressKey: `key-${name}`, targetId: 'items', route: { connection },
    // What the page says of the object is not what a contributor is told.
    displayName: `Page words for ${name}`,
    record: {
      reference: { address: { provider: 'acme', authority: 'saved', type: 'items', scope: [], id: name }, ...(incarnation === '' ? {} : { incarnation }) },
      body: {}, representation: { id: 'v1', revision: '1' }, coverage: { kind: 'complete', paths: [] },
    },
  };
}

function hold(name: string, called = `Held ${name}`): void {
  host.held.set(`key-${name}`, { reference: { address: { provider: 'acme', authority: 'saved', type: 'items', scope: [], id: name }, incarnation: `uid-${name}` }, name: called, scope: [], version: 'v1' });
}

const changed = () => {
  act(() => {
    for (const listener of host.told) {
      listener({ data: { pluginId: '', connectionId: '', key: '' } });
    }
  });
};

const ROWS: readonly Row[] = Array.from({ length: 100 }, (_, at) => ({ key: `r${String(at)}`, name: `row-${String(at)}` }));

async function mount(kind: 'detail' | 'list', contributors: readonly ExtensionSource[] = [cogs, bolts]) {
  const authority = new ExtensionAuthority();
  await authority.replaceSources([...contributors, owner]);
  let record: HostRecord | undefined = recordOf('first');
  const listeners = new Set<() => void>();
  const subscribe = (notify: () => void) => {
    listeners.add(notify);
    return () => {
      listeners.delete(notify);
    };
  };

  const show = (next: HostRecord | undefined) => {
    act(() => {
      record = next;
      for (const notify of listeners) {
        notify();
      }
    });
  };

  let notices!: NoticesStore;
  const detail: DetailPageV1 = {
    kind: 'detail', resourceType: 'type:acme/items',
    definition: { kind: 'Item', tile: { icon: 'box' }, identity: { name: 'name' }, list: { page: 'items', label: 'Items' }, tabs: [{ id: 'main', label: 'Overview' }] },
    usePage: ({ route }) => {
      notices = useNotices().store;
      const shown = useSyncExternalStore(subscribe, () => record);
      const name = route.params.name ?? '';
      const recordNow = useCallback(() => (name === 'first' ? shown : recordOf(name)), [name, shown]);
      const source = useMemo<DetailSource>(() => ({
        state: { kind: 'ready' }, refreshing: false, refresh: async () => undefined,
        view: { tabs: { main: { kind: 'custom', content: 'Owner overview' } } },
      }), []);
      return { scope: NO_LANE, source, record: recordNow };
    },
  };
  const list: ListPageV1<Row> = {
    kind: 'list',
    definition: {
      title: 'Items', nouns: { one: 'Item', other: 'Items' }, lines: 1, getRowKey: (row) => row.key, searchText: (row) => row.name,
      columns: [{ id: 'name', header: 'Name', fit: 'id', text: (row) => row.name, cell: (row) => <button type="button">{row.name}</button> }],
      rowDetail: (row) => ({ page: 'item', params: { name: row.name } }),
    },
    usePage: (): ListPageViewV1<Row> => {
      notices = useNotices().store;
      const source = useMemo(() => ({ state: { kind: 'ready' as const }, rows: ROWS, complete: true, refreshing: false, refresh: async () => undefined }), []);
      return { frame: { tab: { title: 'Items', icon: 'box' }, path: ['Owner', 'Items'] }, source, record: (row) => recordOf(row.name), typeTarget: { provider: 'acme', authority: 'saved', type: 'items', scope: [] } };
    },
  };
  const contribution = acme({ pages: { ...acme().pages, item: detail, items: list }, home: 'items' });
  const plugins = pluginSource([{ id: 'owner', phase: 'ready', name: 'Owner', contribution, generation: owner.generation }]);
  const here = kind === 'detail' ? { plugin: 'owner', contribution: 'item', params: { name: 'first', connection: 'west' } } : { plugin: 'owner', contribution: 'items', params: { connection: 'west' } };
  const text = JSON.stringify({ version: SESSION_VERSION, tabs: { version: STATE_VERSION, active: 'T', tabs: [{ id: 'T', pinned: false, preview: false, route: here, history: { entries: [here], index: 0 } }] } });
  const session = openSession(memoryStorage(text).storage, text);
  let tabs!: TabsStore;
  // As the window's screen has them: what placements ask of connections is read beside the pages.
  render(<QueryClientProvider client={new QueryClient()}><ServesGate authority={authority} /><MenuHost><ExtensionAuthorityContext.Provider value={authority}><PluginHost plugins={plugins} inventory="ready" link={NO_ROUTE} onRetry={vi.fn()} onRetryInventory={vi.fn()}
    terminals={{ shells: { getSnapshot: () => NO_SHELLS, subscribe: () => () => undefined } }}
    session={{ ...session, attach: (parts) => {
      tabs = parts.tabs as TabsStore;
      return session.attach(parts);
    } }}
    connections={{ ...unusedVerbs, states: async () => ({ owner: [{ connection: { id: 'west', name: 'west' }, readiness: 'CONNECTED' }] }), start: async () => ({ status: 'CONNECTED' }), onSync: () => () => undefined, onStatus: () => () => undefined }} />
  </ExtensionAuthorityContext.Provider></MenuHost></QueryClientProvider>);
  await (kind === 'detail' ? screen.findByText('Owner overview') : screen.findByRole('button', { name: 'row-0' }));
  // The rows have the menu that opens on them once the code of the host's points is there.
  if (kind === 'list' && contributors.length > 0) {
    await waitFor(() => {
      expect(document.querySelector('[data-extension-slot~="host/resource-item"]')).not.toBeNull();
    });
  }

  return { authority, tabs, show, notices: () => notices };
}

const tabNames = () => screen.getAllByRole('tab').filter((tab) => tab.closest('[data-page-slot]') !== null).map((tab) => tab.textContent);
const menuNames = () => within(screen.getByRole('menu')).getAllByRole('menuitem').map((item) => item.getAttribute('aria-label'));
const openHeader = async () => userEvent.click(await screen.findByRole('button', { name: /^More actions for/ }));
const rowOf = (name: string) => screen.getByRole('button', { name }).closest('tr')!;
const openRow = (name: string) => fireEvent.contextMenu(rowOf(name), { button: 2, clientX: 40, clientY: 60 });
const told = (store: NoticesStore) => store.selectors.recent().map((record) => [record.source, record.text]);

// jsdom lays nothing out: the table's region gets the size a browser would give it, so rows are in view.
Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 600 : 0;
} });
Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 1117 : 0;
} });

beforeAll(async () => {
  installDialog();
  installPopover();
  await Promise.all([import('./ServesFollowers'), import('./openLinked'), import('./LinkedFollower')]);
});
afterAll(() => {
  teardown();
});
beforeEach(async () => {
  provideKeymapBindings(window, (await memoryBindings()).bindings);
  host.held.clear();
  hold('first', 'Wheel');
  for (const row of ROWS) {
    hold(row.name);
  }

  host.asks.length = 0;
  host.released.length = 0;
  host.confirm.mockReset();
  // As the binding answers: a promise that can be cancelled.
  readAsset.mockReset().mockImplementation((_id, _generation, role) => assetRead(role === 'features' ? features : views));
  vi.spyOn(PluginManager, 'ReadExtensionAsset').mockImplementation(readAsset);
});
afterEach(() => {
  provideKeymapBindings(window, undefined);
  cleanup();
  vi.restoreAllMocks();
});

describe('the host\'s points on the page of a resource', () => {
  it('puts the tabs and items of plugins that own no type on a page that gives no scope key, in one order whatever the install order, from the host\'s reading', async () => {
    await mount('detail');
    await screen.findByRole('tab', { name: 'Cog face' });
    expect(tabNames()).toEqual(['Overview', 'Bolt face', 'Cog face']);
    await userEvent.click(screen.getByRole('tab', { name: 'Cog face' }));
    const face = await screen.findByText(/^Face /);
    expect(JSON.parse(face.textContent.slice(5))).toEqual({ connection: 'west', id: 'first', name: 'Wheel', plugin: 'owner', scope: [], type: 'items', version: 'v1' });
    await openHeader();
    expect(menuNames()).toEqual(['Describe bolt', 'Show cog face', 'Purge cog', 'Describe cog']);
    // An item of the menu opens its plugin's tab on this same page.
    await userEvent.click(screen.getByRole('tab', { name: 'Overview' }));
    await openHeader();
    await userEvent.click(screen.getByRole('menuitem', { name: 'Show cog face' }));
    expect(await screen.findByRole('tab', { name: 'Cog face', selected: true })).toBeTruthy();
    // One call to the host for the page: its reading and its labels.
    expect(host.asks).toHaveLength(1);
    expect(host.asks[0].slice(0, 3)).toEqual(['owner', 'west', 'key-first']);
  });

  it('has no point for a page with no record, a record of another connection or one with no incarnation, and takes it when the record comes', async () => {
    const { show } = await mount('detail');
    await screen.findByRole('tab', { name: 'Cog face' });
    for (const record of [undefined, recordOf('first', { connection: 'east' }), recordOf('first', { incarnation: '' })]) {
      show(record);
      await waitFor(() => {
        expect(screen.queryByRole('tab', { name: 'Cog face' })).toBeNull();
      });
      expect(screen.queryByRole('tab', { name: 'Bolt face' })).toBeNull();
    }

    show(recordOf('first'));
    expect(await screen.findByRole('tab', { name: 'Cog face' })).toBeTruthy();
  });

  it('draws nothing of what the host does not hold, draws it when the host does, and takes it away when it goes', async () => {
    host.held.delete('key-first');
    await mount('detail');
    await waitFor(() => {
      expect(host.asks).toHaveLength(1);
    });
    expect(screen.queryByRole('tab', { name: 'Cog face' })).toBeNull();
    hold('first', 'Wheel');
    changed();
    expect(await screen.findByRole('tab', { name: 'Cog face' })).toBeTruthy();
    host.held.delete('key-first');
    changed();
    await waitFor(() => {
      expect(screen.queryByRole('tab', { name: 'Cog face' })).toBeNull();
    });
    expect(screen.queryByRole('button', { name: /^More actions for/ })).toBeNull();
  });

  it('asks nothing and shows nothing more where no plugin offers anything at the host\'s points', async () => {
    await mount('detail', []);
    await act(async () => undefined);
    expect(tabNames()).toEqual(['Overview']);
    expect(host.asks).toEqual([]);
  });

  it('asks before a command with the host\'s name for the resource, and names it by its address key', async () => {
    host.confirm.mockResolvedValue(true);
    const { notices } = await mount('detail');
    await screen.findByRole('tab', { name: 'Cog face' });
    await openHeader();
    await userEvent.click(screen.getByRole('menuitem', { name: 'Purge cog' }));
    await waitFor(() => {
      expect(told(notices())).toContainEqual(['cogs', 'Purged']);
    });
    expect(host.confirm).toHaveBeenCalledOnce();
    expect(host.confirm.mock.calls[0]).toEqual(['cogs', {
      point: 'host/resource-item', offer: 'cogs/purge', ownerGeneration: expect.any(String), contributorGeneration: 'cogs-life', input: { name: 'Wheel', type: 'items' },
      target: { subject: 'owner', scopeKey: 'uid-first', connection: 'west', label: 'Wheel', resource: { plugin: 'owner', key: 'key-first' } },
    }]);
  });
});

describe('the host\'s points on the rows of a list', () => {
  it('asks the host of one row only when a person shows intent, and its items are told that row', async () => {
    const { notices } = await mount('list');
    await act(async () => undefined);
    expect(host.asks).toEqual([]);
    fireEvent.pointerOver(rowOf('row-7'));
    await waitFor(() => {
      expect(host.asks).toHaveLength(1);
    });
    expect(host.asks[0].slice(0, 3)).toEqual(['owner', 'west', 'key-row-7']);
    await act(async () => undefined);
    openRow('row-7');
    expect(menuNames()).toEqual(['Describe bolt', 'Show cog face', 'Purge cog', 'Describe cog']);
    await userEvent.click(screen.getByRole('menuitem', { name: 'Describe cog' }));
    await waitFor(() => {
      expect(told(notices())).toContainEqual(['cogs', 'About Held row-7 row-7']);
    });
  });

  it('takes the focus of a row for intent, as the keyboard gives it', async () => {
    await mount('list');
    act(() => {
      screen.getByRole('button', { name: 'row-3' }).focus();
    });
    await waitFor(() => {
      expect(host.asks.map((ask) => ask[2])).toEqual(['key-row-3']);
    });
    await act(async () => undefined);
    fireEvent.contextMenu(screen.getByRole('button', { name: 'row-3' }));
    expect(menuNames()).toContain('Describe cog');
  });

  it('leaves the items of the host\'s points out of a menu opened before the answer, and has them in the next', async () => {
    await mount('list');
    host.held.delete('key-row-2');
    fireEvent.pointerOver(rowOf('row-2'));
    await waitFor(() => {
      expect(host.asks).toHaveLength(1);
    });
    openRow('row-2');
    expect(screen.queryByRole('menuitem', { name: 'Describe cog' })).toBeNull();
    await userEvent.keyboard('{Escape}');
    hold('row-2');
    changed();
    await waitFor(() => {
      expect(host.asks).toHaveLength(2);
    });
    await act(async () => undefined);
    openRow('row-2');
    expect(menuNames()).toContain('Describe cog');
    // What the host holds no more takes the open menu with it.
    host.held.delete('key-row-2');
    changed();
    await waitFor(() => {
      expect(screen.queryByRole('menu')).toBeNull();
    });
  });

  it('opens a row\'s own page with the contributor\'s tab selected', async () => {
    const { tabs } = await mount('list');
    fireEvent.pointerOver(rowOf('row-5'));
    await waitFor(() => {
      expect(host.asks).toHaveLength(1);
    });
    await act(async () => undefined);
    openRow('row-5');
    await userEvent.click(screen.getByRole('menuitem', { name: 'Show cog face' }));
    expect(await screen.findByRole('tab', { name: 'Cog face', selected: true })).toBeTruthy();
    expect(tabs.getSnapshot().tabs.T.location.route).toMatchObject({ contribution: 'item', params: { name: 'row-5' } });
    expect(await screen.findByText(/"id":"row-5"/)).toBeTruthy();
  });
});
