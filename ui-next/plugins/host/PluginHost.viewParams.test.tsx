import { MenuHost } from '@omniviewdev/kit';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import type * as RuntimeApi from '@omniviewdev/runtime/api';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { forgetTabs } from '../../shell/core/keptDrafts';
import {
  STATE_VERSION,
  type ExtensionViewRoute,
  type PersistedTab,
  type TabRoute,
  type TabsStore,
} from '../../shell/core/tabs';
import { installPopover, teardown } from '../../shell/notices/testing';
import { installDialog } from '../../shell/palette/testing';
import { openSession, SESSION_VERSION, type LoadedSession } from '../../shell/session';
import { memoryStorage } from '../../shell/session/testing';
import { acme } from '../testing';
import { ExtensionAuthority, type ExtensionSource } from './extensions/extensionAuthority';
import { ExtensionAuthorityContext } from './extensions/extensionAuthorityContext';
import type { StateRecord } from './connections/api';
import { pluginSource, unusedVerbs } from './home/homeTesting';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import { NO_ROUTE } from './pages/route';

// Only the native role read and the count of presses are replaced: jsdom makes no trusted event, so a click here is the person's press.
const readRole = vi.hoisted(() => vi.fn());
vi.mock('@omniviewdev/runtime/api', async (load) => {
  const api = await load<typeof RuntimeApi>();
  return { ...api, PluginManager: { ...api.PluginManager, ReadExtensionAsset: readRole } };
});
const press = vi.hoisted(() => ({ count: 0, active: true }));
vi.mock('./pages/presses', () => ({ countPresses: () => undefined, lastPress: () => press.count }));
vi.mock(
  '../../../packages/omniviewdev-runtime/src/hooks/connection/useConnectionReadiness',
  () => ({ useConnectionReadiness: () => ({ phase: 'connected' }) }),
);
vi.mock('../../../packages/omniviewdev-runtime/src/hooks/resource/useConnectionGeneration', () => ({
  useConnectionGeneration: () => 1,
}));

/** What the last view drawn was handed, as a promise of its own would keep it. */
type Held = {
  set: (next: unknown, options?: { history?: 'push' | 'replace' }) => void;
  open: (target: unknown, options?: { newTab?: boolean }) => void;
};
const held = () => (globalThis as unknown as { heldView: Held }).heldView;

const moduleText = `System.register(['react/jsx-runtime','@omniviewdev/kit','@omniviewdev/runtime/ui/v2'],function(ex){var jsx,jsxs,kit,runtime;return {setters:[function(m){jsx=m.jsx;jsxs=m.jsxs;},function(m){kit=m;},function(m){runtime=m;}],execute:function(){
  var parse=function(kept){return typeof kept.at==='string'&&kept.at!=='unfit'?kept.at:undefined;};
  var view=function(name){return function View(){
    var pair=runtime.useViewParams(parse),open=runtime.useOpenPage(),note=runtime.useDraft('Note',''),form=runtime.useDraft('Form','');
    runtime.useUnsaved('Reply',form[0]!=='');
    runtime.useViewTitle({words:'Spot '+name});
    globalThis.heldView={set:pair[1],open:open};
    return jsxs('div',{children:[
      jsx('p',{children:name+' at '+(pair[0]===undefined?'nothing':pair[0])}),
      jsx('input',{'aria-label':'Kept'}),
      jsx('input',{'aria-label':'Note',value:note[0],onChange:function(event){note[1](event.target.value);}}),
      jsx('input',{'aria-label':'Reply',value:form[0],onChange:function(event){form[1](event.target.value);}}),
      jsx('button',{onClick:function(){pair[1]({at:'one'});},children:'Choose one'}),
      jsx('button',{onClick:function(){pair[1]({at:'two'},{history:'push'});},children:'Step to two'}),
      jsx(kit.Link,{to:{page:'audit',params:{at:'web'}},children:'Show in audit'}),
      jsx(kit.Link,{to:{page:'gone'},children:'Show what is gone'})
    ]});
  };};
  ex('manager',view('Manager'));ex('audit',view('Audit'));
}};});`;

const owner = 'inventory';
const peer = 'peer-tools';
const point = 'sidebar-pages';
const protocol = { protocol: 'inventory/sidebar-view@1', kind: 'view', fields: {} };
const pointRow = {
  ...protocol,
  id: point,
  placement: 'sidebar',
  label: 'Extensions',
  contract: { package: '@unit/points', version: '1.0.0', export: 'sidebarPages' },
};
const offers = [
  { id: 'manager', label: 'Tool Manager' },
  { id: 'audit', label: 'Audit' },
];
const ownerSource: ExtensionSource = {
  id: owner,
  generation: 'owner-generation',
  ordinaryReady: true,
  manifest: JSON.stringify({
    schemaVersion: 2,
    id: owner,
    points: [pointRow],
    offers: [],
    bindings: [],
  }),
};
const peerSource: ExtensionSource = {
  id: peer,
  generation: 'peer-generation',
  ordinaryReady: false,
  manifest: JSON.stringify({
    schemaVersion: 2,
    id: peer,
    points: [],
    offers: offers.map((o) => ({ ...protocol, ...o, requests: [] })),
    bindings: offers.map((o) => ({ offer: o.id, target: `${owner}/${point}` })),
  }),
};

const view = (params?: Record<string, string>, id = 'manager'): ExtensionViewRoute => ({
  kind: 'extension-view',
  plugin: owner,
  point,
  offer: `${peer}/${id}`,
  connection: 'west',
  ...(params ? { params } : {}),
});
const nodes = [{ id: 'widgets', label: 'Widgets', icon: 'box' }] as const;
const entry: PluginEntry = {
  id: owner,
  name: 'Inventory',
  generation: ownerSource.generation,
  phase: 'ready',
  contribution: acme({
    plugin: { name: 'Inventory' },
    home: 'widgets',
    pages: { widgets: acme().pages.widgets },
    sidebar: {
      label: 'Inventory navigation',
      title: 'Resources',
      outlet: point,
      nodes,
      useNodes: () => nodes,
    },
  }),
};
/** A second plugin of the rail, which a person may go to while the view stays in its tab. */
const beside: PluginEntry = {
  id: 'beside',
  name: 'Beside',
  generation: 'beside-generation',
  phase: 'ready',
  contribution: acme({
    plugin: { name: 'Beside' },
    home: 'widgets',
    pages: { widgets: acme().pages.widgets },
    sidebar: { label: 'Beside navigation', title: 'Beside', nodes, useNodes: () => nodes },
  }),
};
const west = {
  connection: { id: 'west', name: 'West cluster', labels: { server: 'one' } },
  readiness: 'CONNECTED',
};
const east = {
  connection: { id: 'east', name: 'East cluster', labels: { server: 'two' } },
  readiness: 'CONNECTED',
};
const saved = (id: string, entries: TabRoute[]): PersistedTab => ({
  id,
  route: entries.at(-1)!,
  pinned: false,
  history: { entries, index: entries.length - 1 },
});
const navigation = (name: 'Back' | 'Forward') =>
  within(screen.getByRole('group', { name: 'Navigation' })).getByRole('button', { name });
const kept = () => screen.getByRole<HTMLInputElement>('textbox', { name: 'Kept' });
const count = () => {
  press.count++;
};

beforeAll(() => {
  installDialog();
  installPopover();
  window.addEventListener('click', count, true);
});
afterAll(() => {
  window.removeEventListener('click', count, true);
  teardown();
});
beforeEach(() => {
  press.active = true;
  readRole
    .mockReset()
    .mockReturnValue(Object.assign(Promise.resolve(moduleText), { cancel: async () => undefined }));
});
// What is typed is kept by the window for its tabs, and every test's tab is `T`.
afterEach(() => {
  cleanup();
  forgetTabs([]);
});

const shells: readonly never[] = [];

async function workspace(route: TabRoute = view(), entries: TabRoute[] = [route]) {
  const authority = new ExtensionAuthority();
  await authority.replaceSources([ownerSource, peerSource]);
  const text = JSON.stringify({
    version: SESSION_VERSION,
    tabs: {
      version: STATE_VERSION,
      active: 'T',
      tabs: [
        saved('T', entries),
        saved('other', [
          { plugin: owner, contribution: 'widgets', params: { connection: 'west' } },
        ]),
      ],
    },
  });
  const session = openSession(memoryStorage(text).storage, text);
  let tabs!: TabsStore;
  const capture: LoadedSession = {
    ...session,
    attach: (parts) => {
      tabs = parts.tabs as TabsStore;
      return session.attach(parts);
    },
  };
  let uninstall!: (id: string) => void;
  let record: StateRecord = west;
  const heard = new Set<() => void>();
  const plugins = {
    ...pluginSource([entry, beside]),
    onUninstalled: (listener: (id: string) => void) => {
      uninstall = listener;
      return () => undefined;
    },
  };
  const props: PluginHostProps = {
    plugins,
    session: capture,
    inventory: 'ready',
    link: NO_ROUTE,
    userActivation: () => press.active,
    onRetry: vi.fn(),
    onRetryInventory: vi.fn(),
    terminals: { shells: { getSnapshot: () => shells, subscribe: () => () => undefined } },
    connections: {
      ...unusedVerbs,
      states: async () => ({ [owner]: [record, east] }),
      start: async () => ({ status: 'CONNECTED' }),
      onSync: () => () => undefined,
      onStatus: (listener) => {
        heard.add(listener);
        return () => {
          heard.delete(listener);
        };
      },
    },
  };
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ExtensionAuthorityContext.Provider value={authority}>
        <PluginHost {...props} />
      </ExtensionAuthorityContext.Provider>
    </QueryClientProvider>,
    { wrapper: MenuHost },
  );
  await act(async () => Promise.resolve());
  const of = (id = 'T') => tabs.getSnapshot().tabs[id];
  /** The connection `west` turns out to be another target than the one the window knew. */
  const move = () => {
    act(() => {
      record = {
        connection: { ...west.connection, labels: { server: 'elsewhere' } },
        readiness: 'DISCONNECTED',
        moved: true,
        moveID: 'move-1',
      };
      for (const listener of heard) {
        listener();
      }
    });
  };

  return {
    authority,
    tabs,
    of,
    move,
    uninstall: (id: string) => {
      uninstall(id);
    },
  };
}

describe('the parameters of a contributed view of the sidebar', () => {
  it('replaces them in the tab’s address: no new entry, and the same view stays drawn', async () => {
    const { of } = await workspace();
    await screen.findByText('Manager at nothing');
    fireEvent.change(kept(), { target: { value: 'typed' } });
    fireEvent.click(screen.getByRole('button', { name: 'Choose one' }));
    await screen.findByText('Manager at one');
    expect(of().location.route).toEqual(view({ at: 'one' }));
    expect(of().history.entries).toHaveLength(1);
    expect(kept().value).toBe('typed');
    expect(readRole).toHaveBeenCalledTimes(1);
  });

  it('pushes an entry for a person’s press, and Back and Forward step through them with the view still drawn', async () => {
    const { of } = await workspace(view({ at: 'first' }));
    await screen.findByText('Manager at first');
    fireEvent.change(kept(), { target: { value: 'typed' } });
    fireEvent.click(screen.getByRole('button', { name: 'Step to two' }));
    await screen.findByText('Manager at two');
    expect(of().history.entries).toEqual([view({ at: 'first' }), view({ at: 'two' })]);
    // The view said its title once and says nothing again: it stands over the steps.
    await waitFor(() => {
      expect(of().face.title).toContain('Spot Manager');
    });
    fireEvent.click(navigation('Back'));
    await screen.findByText('Manager at first');
    expect(of().face.title).toContain('Spot Manager');
    fireEvent.click(navigation('Forward'));
    await screen.findByText('Manager at two');
    expect(of().face.title).toContain('Spot Manager');
    expect(kept().value).toBe('typed');
    expect(readRole).toHaveBeenCalledTimes(1);
  });

  it('replaces instead of pushing where no person pressed', async () => {
    const { of } = await workspace();
    await screen.findByText('Manager at nothing');
    press.active = false;
    act(() => {
      held().set({ at: 'late' }, { history: 'push' });
    });
    await screen.findByText('Manager at late');
    expect(of().history.entries).toHaveLength(1);
  });

  it('keeps what is typed, and asks nothing, over its own changes of parameters; a link opens beside it', async () => {
    const { of } = await workspace();
    await screen.findByText('Manager at nothing');
    fireEvent.change(screen.getByRole('textbox', { name: 'Note' }), { target: { value: 'draft' } });
    fireEvent.change(screen.getByRole('textbox', { name: 'Reply' }), {
      target: { value: 'unsent' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Step to two' }));
    await screen.findByText('Manager at two');
    fireEvent.click(navigation('Back'));
    await screen.findByText('Manager at nothing');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.getByRole('textbox', { name: 'Note' })).toHaveValue('draft');
    expect(screen.getByRole('textbox', { name: 'Reply' })).toHaveValue('unsent');
    fireEvent.click(screen.getByRole('link', { name: 'Show in audit' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(of().location.route).toEqual(view());
  });

  it('stays where it is scrolled when the view replaces its parameters', async () => {
    await workspace();
    await screen.findByText('Manager at nothing');
    const region = document.querySelector('[data-page-slot]')!.parentElement!;
    Object.defineProperty(region, 'scrollTop', { configurable: true, writable: true, value: 40 });
    fireEvent.click(screen.getByRole('button', { name: 'Choose one' }));
    await screen.findByText('Manager at one');
    expect(region.scrollTop).toBe(40);
  });

  it('gives nothing for parameters the view cannot read, and keeps the address', async () => {
    const { of } = await workspace(view({ at: 'unfit' }));
    await screen.findByText('Manager at nothing');
    expect(of().location.route).toEqual(view({ at: 'unfit' }));
  });

  it('ignores a call that holds what a parameter cannot be', async () => {
    const { of } = await workspace();
    await screen.findByText('Manager at nothing');
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    act(() => {
      held().set({ at: 'web', connection: 'east' });
    });
    expect(of().location.route).toEqual(view());
    expect(warn).toHaveBeenCalledTimes(1);
    warn.mockRestore();
  });

  it('changes nothing from a view whose tab is behind another', async () => {
    const { tabs, of } = await workspace();
    await screen.findByText('Manager at nothing');
    const left = held();
    act(() => {
      tabs.activate('other');
    });
    act(() => {
      left.set({ at: 'late' });
      left.open({ page: 'audit' });
      left.open({ page: 'audit' }, { newTab: true });
    });
    expect(of().location.route).toEqual(view());
    expect(tabs.getSnapshot().order).toEqual(['T', 'other']);
    expect(tabs.getSnapshot().active).toBe('other');
  });

  it('comes back from behind another tab as it was drawn, and its calls work again', async () => {
    const { tabs, of } = await workspace(view({ at: 'first' }));
    await screen.findByText('Manager at first');
    fireEvent.change(kept(), { target: { value: 'typed' } });
    act(() => {
      tabs.activate('other');
    });
    act(() => {
      tabs.activate('T');
    });
    await screen.findByRole('button', { name: 'Choose one' });
    expect(kept().value).toBe('typed');
    press.count++;
    fireEvent.click(screen.getByRole('button', { name: 'Choose one' }));
    await screen.findByText('Manager at one');
    expect(of().location.route).toEqual(view({ at: 'one' }));
  });

  it('changes nothing from a call that ends after the view was withdrawn', async () => {
    const { authority, of } = await workspace();
    await screen.findByText('Manager at nothing');
    const left = held();
    // Another build of the contributor: the visit that was lent these ends.
    await act(async () =>
      authority.replaceSources([ownerSource, { ...peerSource, generation: 'next' }]),
    );
    await screen.findByText('Manager at nothing');
    press.count++;
    act(() => {
      left.set({ at: 'late' }, { history: 'push' });
      left.open({ page: 'audit' });
    });
    expect(of().location.route).toEqual(view());
    expect(of().history.entries).toHaveLength(1);
  });

  it('drops what an uninstalled plugin wrote in the tab’s address, open and in its history', async () => {
    const { of, uninstall } = await workspace(view({ at: 'kept' }));
    await screen.findByText('Manager at kept');
    act(() => {
      uninstall(peer);
    });
    await waitFor(() => {
      expect(of().location.route).toEqual(view());
    });
    expect(of().history.entries).toEqual([view()]);
  });

  const step = (tabs: TabsStore, params?: Record<string, string>) =>
    tabs.navigate('T', { route: view(params) }, { byPage: true, history: 'push' });
  it.each<[string, (tabs: TabsStore) => void]>([
    [
      'before the place of its tab',
      (tabs) => {
        step(tabs, { at: 'kept' });
        step(tabs);
      },
    ],
    [
      'after it',
      (tabs) => {
        step(tabs, { at: 'kept' });
        tabs.back('T');
      },
    ],
    [
      'of a pinned tab behind another',
      (tabs) => {
        step(tabs, { at: 'kept' });
        tabs.pin('T');
        tabs.activate('other');
      },
    ],
    [
      'of a closed tab',
      (tabs) => {
        step(tabs, { at: 'kept' });
        tabs.close('T', { confirmed: true });
      },
    ],
  ])('drops what an uninstalled plugin wrote in an address %s', async (_where, hold) => {
    const { tabs, uninstall } = await workspace();
    await screen.findByText('Manager at nothing');
    act(() => {
      hold(tabs);
    });
    const written = () => {
      const { tabs: open, closed } = tabs.getSnapshot();
      return [...Object.values(open), ...closed]
        .flatMap(({ location, history }) => [location.route, ...history.entries])
        .filter((route) => route.kind === 'extension-view' && route.params !== undefined);
    };
    expect(written()).not.toEqual([]);
    act(() => {
      uninstall(peer);
    });
    await waitFor(() => {
      expect(written()).toEqual([]);
    });
  });

  it('links to another view of its own plugin with parameters, without telling the view the connection', async () => {
    const { of } = await workspace();
    const link = await screen.findByRole('link', { name: 'Show in audit' });
    expect(link).toHaveAttribute('href', '#');
    fireEvent.click(link);
    await screen.findByText('Audit at web');
    expect(of().location.route).toEqual(view({ at: 'web' }, 'audit'));
    fireEvent.click(navigation('Back'));
    await screen.findByText('Manager at nothing');
  });

  it('opens a new tab for a press that asks for a window where the app has none', async () => {
    const { tabs } = await workspace();
    fireEvent.click(await screen.findByRole('link', { name: 'Show in audit' }), { shiftKey: true });
    await screen.findByText('Audit at web');
    expect(tabs.getSnapshot().order).toHaveLength(3);
  });

  it('opens one new tab for one press, and none without one', async () => {
    const { tabs } = await workspace();
    await screen.findByText('Manager at nothing');
    press.count++;
    act(() => {
      held().open({ page: 'audit', params: { at: 'apart' } }, { newTab: true });
      held().open({ page: 'audit', params: { at: 'again' } }, { newTab: true });
    });
    expect(tabs.getSnapshot().order).toHaveLength(3);
    await screen.findByText('Audit at apart');
    press.active = false;
    press.count++;
    act(() => {
      held().open({ page: 'audit' }, { newTab: true });
    });
    expect(tabs.getSnapshot().order).toHaveLength(3);
  });

  it('says that a view it cannot open now is not available, and stays', async () => {
    const { of } = await workspace();
    fireEvent.click(await screen.findByRole('link', { name: 'Show what is gone' }));
    expect(
      await screen.findAllByText('That view is not available in this connection now.'),
    ).not.toHaveLength(0);
    expect(of().location.route).toEqual(view());
  });

  it('refuses a view whose entry is no longer at the sidebar when it is pressed', async () => {
    const { authority, of } = await workspace();
    await screen.findByRole('link', { name: 'Show in audit' });
    // The next build binds `audit` nowhere: the entry is gone from the sidebar.
    await act(async () =>
      authority.replaceSources([
        ownerSource,
        {
          ...peerSource,
          generation: 'next',
          manifest: JSON.stringify({
            ...(JSON.parse(peerSource.manifest) as Record<string, unknown>),
            bindings: [{ offer: 'manager', target: `${owner}/${point}` }],
          }),
        },
      ]),
    );
    fireEvent.click(await screen.findByRole('link', { name: 'Show in audit' }));
    expect(
      await screen.findAllByText('That view is not available in this connection now.'),
    ).not.toHaveLength(0);
    expect(of().location.route).toEqual(view());
  });

  it.each(['other-plugin/audit', 'inventory', `${peer}/audit`])(
    'refuses %s: a page is named by the offer alone',
    async (page) => {
      const { of } = await workspace();
      await screen.findByText('Manager at nothing');
      const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
      press.count++;
      act(() => {
        held().open({ page });
      });
      expect(of().location.route).toEqual(view());
      warn.mockRestore();
    },
  );

  it('moves neither tab after the person chose another plugin in the rail, and opens its plugin’s view when they are back', async () => {
    const { tabs, of } = await workspace();
    await screen.findByText('Manager at nothing');
    const left = held();
    fireEvent.click(screen.getByRole('button', { name: 'Beside' }));
    await screen.findByRole('navigation', { name: 'Beside navigation' });
    const { active, order } = tabs.getSnapshot();
    expect(active).not.toBe('T');
    press.count++;
    act(() => {
      left.open({ page: 'audit' });
    });
    expect(tabs.getSnapshot().order).toEqual(order);
    expect(of(active ?? '').location.route).toMatchObject({
      plugin: 'beside',
      contribution: 'widgets',
    });
    expect(of().location.route).toEqual(view());

    fireEvent.click(screen.getByRole('button', { name: 'Inventory' }));
    fireEvent.click(await screen.findByRole('link', { name: 'Show in audit' }));
    await screen.findByText('Audit at web');
    expect(tabs.getSnapshot().active).toBe('T');
    expect(of().location.route).toEqual(view({ at: 'web' }, 'audit'));
  });

  it('opens in another connection without its parameters, and the tab it was chosen on keeps its own', async () => {
    const sheet = document.createElement('style');
    sheet.textContent = '[popover] { display: block !important; }';
    document.head.append(sheet);
    try {
      const { of, tabs } = await workspace(view({ at: 'web' }), [
        view({ at: 'old' }),
        view({ at: 'web' }),
      ]);
      await screen.findByText('Manager at web');
      fireEvent.click(screen.getByRole('button', { name: 'Connection: West cluster' }));
      fireEvent.click(await screen.findByRole('option', { name: /East cluster/ }));
      await waitFor(() => {
        expect(of(tabs.getSnapshot().active ?? '').location.route).toEqual({
          ...view(),
          connection: 'east',
        });
      });
      expect(of().history.entries).toEqual([view({ at: 'old' }), view({ at: 'web' })]);
    } finally {
      sheet.remove();
    }
  });

  it('drops the parameters everywhere when their connection is now another target', async () => {
    const { of, move } = await workspace(view({ at: 'web' }), [
      view({ at: 'old' }),
      view({ at: 'web' }),
    ]);
    await screen.findByText('Manager at web');
    move();
    await waitFor(() => {
      expect(of().location.route).toEqual(view());
    });
    expect(of().history.entries).toEqual([view(), view()]);
  });

  it('offers no Copy link in the app’s own window, which nothing can open one in', async () => {
    await workspace(view({ at: 'saved' }));
    await screen.findByText('Manager at saved');
    Object.defineProperty(window, 'webkit', {
      configurable: true,
      value: { messageHandlers: { external: { postMessage: () => undefined } } },
    });
    try {
      fireEvent.contextMenu(screen.getAllByRole('tab')[0], { button: 2 });
      await screen.findByRole('menuitem', { name: 'Duplicate tab' });
      expect(screen.queryByRole('menuitem', { name: 'Copy link' })).toBeNull();
    } finally {
      Reflect.deleteProperty(window, 'webkit');
    }
  });

  it('tells the person, in a notice, of a link that could not be copied', async () => {
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText: vi.fn(async () => Promise.reject(new Error('denied'))) },
    });
    await workspace(view({ at: 'saved' }));
    await screen.findByText('Manager at saved');
    fireEvent.contextMenu(screen.getAllByRole('tab')[0], { button: 2 });
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Copy link' }));
    expect(
      await screen.findAllByText('Couldn’t copy. The clipboard isn’t available here.'),
    ).not.toHaveLength(0);
  });

  it('copies the tab’s real address from the tab menu', async () => {
    const write = vi.fn(async () => undefined);
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText: write },
    });
    await workspace(view({ at: 'saved' }));
    await screen.findByText('Manager at saved');
    fireEvent.contextMenu(screen.getAllByRole('tab')[0], { button: 2 });
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Copy link' }));
    await waitFor(() => {
      expect(write).toHaveBeenCalledWith(
        new URL(
          '#~view/1/inventory/sidebar-pages/peer-tools/manager?connection=west&at=saved',
          window.location.href,
        ).href,
      );
    });
  });
});
