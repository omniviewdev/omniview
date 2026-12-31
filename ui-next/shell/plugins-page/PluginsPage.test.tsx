import { timeText } from '@omniviewdev/kit';
import type { ReactNode } from 'react';
import { MenuHost } from '@omniviewdev/kit';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent, { type UserEvent } from '@testing-library/user-event';
import { Activity, Profiler, type ProfilerOnRenderCallback } from 'react';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi, type Mock } from 'vitest';
import { createTabsStore, type TabId, type TabsStore } from '../../shell';
import { createContributions } from '../../plugins/host/context/contributions';
import { registerHostPage } from '../hostPages';
import type { PluginEntry } from '../../plugins/loader/pluginStore';
import { incompatibleFailure, readIncompatibility } from '../../plugins/loader/failure';
import { Published } from '../../plugins/host/context/published';
import { acme } from '../../plugins/testing';
import { makeNotices, manualClock, type Fixture } from '../core/notices/testing';
import { NoticesProvider } from '../notices/context';
import { createNoticesAnnouncer } from '../notices/host';
import { SettingsProvider } from '../settings/context';
import { createSettingsControl } from '../settings/host';
import { fakeHost as fakeSettingsHost } from '../settings/model/testing';
import { Settings } from '../settings/Settings';
// The sheet's chunk, loaded with the file and not inside the test that opens the sheet: on a loaded runner that load takes seconds of the test's timeout.
import * as settingsSurface from '../settings/surface';
import { loadMarkdown } from '../../testing/markdown';
import {
  catalogEntry,
  harness,
  inventoryEntry,
  registryFixture,
  publishedRelease,
  settle,
  type Harness,
} from './core/testing';
import type { RegistryClient, ReleaseHistory } from './core/catalog';
import type { InventoryEntry } from './core/types';
import type * as Hooks from './hooks';
import { catalogKey, watchRegistryCache } from './registry';
// A chunk of its own: loaded here, its first load is not part of the first test that draws it.
import './OutdatedLane';
import {
  createPluginsPage,
  openThemeRegistry,
  PLUGINS_ROUTE,
  type PluginsPageDeps,
} from './PluginsPage';
import { ExtensionFactsContext } from './extensionFacts';

/** The page without the plugin host: it says it has no extension authority. */
function Hostless({ children }: { readonly children: ReactNode }) {
  return (
    <ExtensionFactsContext.Provider value={null}>
      <MenuHost>{children}</MenuHost>
    </ExtensionFactsContext.Provider>
  );
}

// The Plugins page as the window draws it: over the page's real model, the real tab model it is a tab of, the host's real notices store, and the invented inventory and window of `core/testing.ts`. What is under test is
// what the page does with them: that it draws the inventory, keeps the choice in the tab's memory, runs the host's calls and shows them under way, tells a failure through the notices in the host's words, asks before it
// uninstalls, takes the plugin out on the host's event, and listens only while it is on screen. jsdom has no layout, no top layer and no Escape key for a modal: the geometry and the paint are the probe's.

// The two hooks the panes read the model through are wrapped to count calls (a call is a render of the component that makes it) and delegate to the real ones, as the tab model's render-count test does.
const reads = vi.hoisted(() => ({ list: 0, rows: new Map<string, number>() }));

vi.mock('./hooks', async (importOriginal) => {
  const actual = await importOriginal<typeof Hooks>();
  return {
    ...actual,
    useList: (...args: Parameters<typeof actual.useList>) => {
      reads.list += 1;
      return actual.useList(...args);
    },
    useRow: (...args: Parameters<typeof actual.useRow>) => {
      reads.rows.set(args[1], (reads.rows.get(args[1]) ?? 0) + 1);
      return actual.useRow(...args);
    },
  };
});

/** A string no sentence of the page says: it stands for the text of a host error, which holds paths and what the plugin printed and is never drawn. */
const CANARY = 'exec /opt/zeta/bin/zeta: token=canary-9f3b7c1d exited with status 3';

/** What Wails gives the page: an error whose message is the host's envelope as JSON and whose cause is the envelope. */
const wails = (type: string, detail: string): Error => {
  const body = { type, title: 'Failed to do it', status: 500, detail };
  return Object.assign(new Error(JSON.stringify(body)), { cause: body });
};

const manifestTitle = 'The plugin’s manifest is not valid for this version of Omniview';
const manifestError = JSON.stringify({
  type: 'omniview:validation',
  code: 'INVALID_PLUGIN_MANIFEST',
  title: 'Incompatible plugin manifest',
  status: 422,
  detail: `invalid plugin.yaml: plugin.yaml: line 6: ${CANARY} (at requires.connections[0].type)`,
});

/** The entry of a plugin the host refused: for its own wire, or because it waits for `waitsFor`. */
function waitingEntry(id: string, waitsFor: string | undefined): PluginEntry {
  const facts = readIncompatibility({
    pluginProtocol: 1,
    accepted: { oldest: 1, newest: 1 },
    ...(waitsFor === undefined ? { wire: true } : { waitsFor }),
  });
  if (facts === undefined) {
    throw new Error("the host's facts were not read");
  }

  return { id, name: id, phase: 'failed', failure: incompatibleFailure(facts) };
}

const ALPHA_ENTRY: PluginEntry = {
  id: 'alpha',
  name: 'Alpha plugin',
  phase: 'ready',
  contribution: acme(),
};
const GAMMA_ENTRY: PluginEntry = {
  id: 'gamma',
  name: 'Gamma plugin',
  phase: 'failed',
  failure: { kind: 'missing', message: "The plugin's interface could not be read." },
};

/** Alpha runs, beta is turned off, delta is stopped and gamma failed: the list sorts them by name. */
const four = [
  inventoryEntry('delta', { phase: 'Stopped' }),
  inventoryEntry('alpha'),
  inventoryEntry('gamma', { phase: 'Failed' }),
  inventoryEntry('beta', { enabled: false }),
];

type Options = {
  /** The entries of the window's plugin store. */
  readonly entries?: readonly PluginEntry[];
  /** The window has already read the inventory: the page's first frame has the list. */
  readonly seeded?: boolean;
  /** Routes of the plugin `alpha` that are open in the window besides the page's own tab. */
  readonly open?: readonly string[];
  /** Hears every commit of the page. */
  readonly onRender?: ProfilerOnRenderCallback;
  readonly registry?: RegistryClient;
  readonly cachedCatalog?: Awaited<ReturnType<RegistryClient['catalog']>>;
  readonly windowCache?: boolean;
  readonly openAppearance?: boolean;
  readonly local?: PluginsPageDeps['local'];
  readonly readInstalledReadme?: PluginsPageDeps['readInstalledReadme'];
  readonly elsewhere?: PluginsPageDeps['elsewhere'];
  readonly ends?: PluginsPageDeps['ends'];
  readonly development?: PluginsPageDeps['development'];
  readonly kept?: PluginsPageDeps['kept'];
  readonly registries?: PluginsPageDeps['registries'];
};

type Mounted = {
  readonly h: Harness;
  readonly tabs: TabsStore;
  readonly tabId: TabId;
  readonly notices: Fixture;
  readonly user: UserEvent;
  readonly unmount: () => void;
  /** Draws the page of the same tab anew, with a model of its own, as the window does when the tab's page is drawn again. */
  readonly remount: () => Promise<void>;
  /** Draws the page again with the window's Retry and whether the tab is on screen. */
  readonly show: (onRetry: (id: string) => void, visible?: boolean) => void;
  readonly onRetry: Mock<(id: string) => void>;
  /** How many listeners the page holds on the window's plugins: the tab model listens to them too. */
  readonly listening: () => number;
};

/** The page in a tab of a real tab model, over `plugins` as the host's inventory. Reads once, so that the first answers are in the DOM. */
async function mount(plugins: readonly InventoryEntry[], options: Options = {}): Promise<Mounted> {
  const h = harness(plugins);
  h.entries.set(options.entries ?? [ALPHA_ENTRY]);
  const deps: PluginsPageDeps = {
    read: h.read,
    actions: h.actions,
    registry: options.registry ?? registryFixture(),
    local: options.local,
    readInstalledReadme: options.readInstalledReadme,
    development: options.development,
    kept: options.kept,
    elsewhere: options.elsewhere,
    ends: options.ends,
    registries: options.registries,
    events: h.events.source,
    seed: options.seeded === true ? () => plugins : undefined,
  };
  const definition = createPluginsPage(deps);
  registerHostPage(definition);
  const contributions = createContributions({ plugins: h.entries, frames: new Published() });
  let counter = 0;
  const tabs = createTabsStore({
    contributions,
    newId: () => {
      counter += 1;
      return `t${String(counter)}`;
    },
  });
  for (const contribution of options.open ?? []) {
    tabs.open({ route: { plugin: 'alpha', contribution } }, { how: 'new' });
  }

  const opened = tabs.open({ route: PLUGINS_ROUTE }, { how: 'new' });
  if (opened.status !== 'done') {
    throw new Error(`the page's tab did not open: ${JSON.stringify(opened)}`);
  }

  const windowListeners = h.entries.listeners();
  const notices = makeNotices({}, manualClock());
  const bindings = { store: notices.store, announcer: createNoticesAnnouncer() };
  const client = new QueryClient();
  if (options.cachedCatalog !== undefined) {
    client.setQueryData(catalogKey, options.cachedCatalog);
  }

  if (options.windowCache === true) {
    watchRegistryCache(client, h.events.source);
  }

  const settings =
    options.openAppearance === true
      ? createSettingsControl({
          load: async () => settingsSurface,
          client: fakeSettingsHost().client,
          openPage: () => openThemeRegistry(tabs).status === 'done',
        })
      : undefined;
  const onRetry = vi.fn<(id: string) => void>();
  const draw = (retry: (id: string) => void, visible: boolean) => {
    const page = (
      <definition.Page
        tabs={tabs}
        tabId={opened.id}
        plugins={h.entries}
        onRetry={retry}
        openPlugin={() => undefined}
      />
    );
    return (
      <QueryClientProvider client={client}>
        <NoticesProvider notices={bindings}>
          <Activity mode={visible ? 'visible' : 'hidden'}>
            {options.onRender === undefined ? (
              page
            ) : (
              <Profiler id="page" onRender={options.onRender}>
                {page}
              </Profiler>
            )}
          </Activity>
          {settings === undefined ? null : (
            <SettingsProvider settings={settings}>
              <Settings />
            </SettingsProvider>
          )}
        </NoticesProvider>
      </QueryClientProvider>
    );
  };

  let view = render(draw(onRetry, true), { wrapper: Hostless });
  await act(async () => {
    settings?.open('/settings?category=appearance');
    await settle();
  });

  return {
    h,
    tabs,
    tabId: opened.id,
    notices,
    user: userEvent.setup(),
    unmount: () => {
      view.unmount();
    },
    remount: async () => {
      view.unmount();
      view = render(draw(onRetry, true), { wrapper: Hostless });
      await act(async () => {
        await settle();
      });
    },
    onRetry,
    listening: () => h.entries.listeners() - windowListeners,
    show: (retry, visible = true) => {
      view.rerender(draw(retry, visible));
    },
  };
}

let popoverRule: HTMLStyleElement;

beforeAll(loadMarkdown);
// The page loads these when it first needs them: a slow load would take the time that a test waits for what they draw.
beforeAll(async () => {
  await import('./installFromFile');
  await import('./OutdatedLane');
  await import('./UninstallConfirm');
});

beforeAll(() => {
  // jsdom has no `showModal` or `close`: stand-ins that set and remove the attribute, as the markup would. Local to this file, never in the shared setup.
  const proto = HTMLDialogElement.prototype as unknown as {
    showModal?: () => void;
    close?: () => void;
  };
  proto.showModal ??= function showModal(this: HTMLDialogElement) {
    this.setAttribute('open', '');
  };

  proto.close ??= function close(this: HTMLDialogElement) {
    this.removeAttribute('open');
  };
});

beforeEach(() => {
  // jsdom's default stylesheet hides every popover that is not `:popover-open`, a state it cannot match, so the menu's items could not be found by role: the same rule a browser applies once the popover is shown.
  popoverRule = document.createElement('style');
  popoverRule.textContent = '[popover] { display: block; }';
  document.head.append(popoverRule);
  reads.list = 0;
  reads.rows.clear();
  // A failed action is logged with the host's own error, which is what the page never draws.
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});

afterEach(() => {
  cleanup();
  popoverRule.remove();
  vi.restoreAllMocks();
});

const rows = (): HTMLElement[] =>
  screen.queryAllByRole('button').filter((button) => button.getAttribute('data-pl-part') === 'row');
const names = (): string[] =>
  rows().map((row) => row.querySelector('[data-pl-part="row-name"]')?.textContent ?? '');
const rowOf = (name: string): HTMLElement => {
  const found = rows().find(
    (row) => row.querySelector('[data-pl-part="row-name"]')?.textContent === name,
  );
  if (found === undefined) {
    throw new Error(`no row ${name}: ${names().join(', ')}`);
  }

  return found;
};

const detail = (): HTMLElement => {
  const found = document.querySelector<HTMLElement>('[data-pl-part="detail"]');
  if (found === null) {
    throw new Error('the page draws no detail');
  }

  return found;
};

/** Lets the model's reads and calls answer, inside `act`. */
const flush = async (): Promise<void> => {
  await act(async () => {
    await settle();
  });
};

/** Chooses `label` in the More menu of the plugin on screen. */
async function choose(label: string): Promise<void> {
  fireEvent.click(within(detail()).getByRole('button', { name: /^More actions for/ }));
  fireEvent.click(await screen.findByRole('menuitem', { name: label, hidden: true }));
  // The confirm is read when it is first asked for.
  await act(async () => vi.dynamicImportSettled());
  await flush();
}

const progress = (): HTMLElement | null => within(detail()).queryByRole('group', { name: /ing / });

/** The toasts the host's notices show now, as records. */
function toastsOf(notices: Fixture) {
  return notices.store.getSnapshot().toasts.items;
}

describe('the page', () => {
  it("draws the host's inventory as the Installed list and the detail of the first plugin, in the order the model gives", async () => {
    await mount(four);

    expect(screen.getByRole('region', { name: 'Installed plugins' })).toBeInTheDocument();
    expect(names()).toEqual(['Alpha', 'Beta', 'Delta', 'Gamma']);
    expect(rowOf('Alpha')).toHaveAttribute('aria-current', 'true');
    expect(detail()).toHaveAccessibleName('Alpha');
    expect(within(detail()).getByRole('heading', { level: 2, name: 'Alpha' })).toBeInTheDocument();
  });

  it("is a tab with the mock's puzzle glyph", async () => {
    const { tabs, tabId } = await mount(four);

    expect(tabs.selectors.face(tabs.getSnapshot(), tabId)?.icon).toBe('puzzle');
  });

  it('shows the plugin whose row is chosen in the detail, and keeps the choice in the memory of its tab', async () => {
    const { tabs, tabId, user } = await mount(four);

    await user.click(rowOf('Delta'));

    expect(rowOf('Delta')).toHaveAttribute('aria-current', 'true');
    expect(detail()).toHaveAccessibleName('Delta');
    expect(tabs.selectors.tab(tabs.getSnapshot(), tabId)?.pageState).toEqual({ selected: 'delta' });
  });

  it.each([
    ['the window already holds the inventory', { seeded: true }],
    ['the window holds a plugin of the inventory before the inventory is read', {}],
  ] as const)(
    "opens on the plugin its tab remembers when the tab's page is drawn again and %s",
    async (_name, options) => {
      const { user, remount } = await mount(four, options);
      await user.click(rowOf('Gamma'));

      await remount();

      expect(rowOf('Gamma')).toHaveAttribute('aria-current', 'true');
      expect(detail()).toHaveAccessibleName('Gamma');
    },
  );
});

describe('a route that names a plugin', () => {
  it('selects it in Installed on its Overview, again for another while the tab is open, and ignores an unknown id', async () => {
    const { tabs, tabId, user } = await mount(four, { seeded: true });
    const open = async (plugin: string) => {
      await act(async () => {
        tabs.replace(tabId, { ...PLUGINS_ROUTE, params: { plugin } });
        await settle();
      });
    };

    await open('delta');
    expect(detail()).toHaveAccessibleName('Delta');
    await user.click(screen.getByRole('tab', { name: 'Status' }));
    await open('delta');
    expect(screen.getByRole('tab', { name: 'Overview' })).toHaveAttribute('aria-selected', 'true');
    await open('beta');
    expect(detail()).toHaveAccessibleName('Beta');
    await open('nothing');
    expect(detail()).toHaveAccessibleName('Beta');
    expect(tabs.selectors.location(tabs.getSnapshot(), tabId)?.route).toMatchObject(PLUGINS_ROUTE);
    expect(tabs.selectors.location(tabs.getSnapshot(), tabId)?.route).not.toHaveProperty(
      'params.plugin',
    );
  });
});

describe('a route that asks for the registry', () => {
  it('shows Registry on a page that is open already, and uses the request up', async () => {
    const { tabs, tabId } = await mount(four, { seeded: true });
    expect(screen.getByRole('radio', { name: /^Installed/ })).toHaveAttribute(
      'aria-checked',
      'true',
    );

    await act(async () => {
      tabs.replace(tabId, { ...PLUGINS_ROUTE, params: { source: 'registry' } });
      await settle();
    });

    expect(screen.getByRole('radio', { name: /^Registry/ })).toHaveAttribute(
      'aria-checked',
      'true',
    );
    expect(tabs.selectors.location(tabs.getSnapshot(), tabId)?.route).not.toHaveProperty(
      'params.source',
    );
  });
});

describe('registry', () => {
  it('keeps the word of a newer release in its place while the plugin is switched off, and still says each state', async () => {
    const archive = { revision: 'managed-archive' };
    const { h } = await mount([inventoryEntry('berry', archive)], {
      entries: [],
      seeded: true,
      registry: registryFixture({
        catalog: async () => [catalogEntry('berry', { latest_version: '2.0.0' })],
        releases: async () => ({
          versions: [publishedRelease('2.0.0')],
          effectiveChannel: 'stable',
          more: false,
        }),
      }),
    });
    const lane = () => detail().querySelector('[data-pl-part="lane"]');
    const enter = async (enabled: boolean, phase: string) => {
      h.list.current = [inventoryEntry('berry', { ...archive, enabled, phase })];
      await act(async () => {
        h.events.emit('plugin/inventory_changed', { pluginID: 'berry' });
        await settle();
      });
    };
    await waitFor(() => {
      expect(lane()).toHaveTextContent('Berry is running Registry release available: 2.0.0');
    });

    await enter(true, 'Stopping');
    expect(lane()).toHaveTextContent('Stopping Berry… Registry release available: 2.0.0');
    await enter(false, 'Installed');
    expect(lane()).toHaveTextContent('Berry is disabled Registry release available: 2.0.0');
    expect(lane()).not.toHaveAttribute('data-pl-silent');
  });

  it('offers the release a review names when the recommendation window does not lead to it, and confirms it as any other', async () => {
    const reviewed = publishedRelease('2.0.0');
    const newer = publishedRelease('3.0.0', { compatible: false });
    const install = vi.fn<RegistryClient['install']>(async () => undefined);
    const releases = vi.fn<RegistryClient['releases']>(async (_id, _channel, page) => ({
      versions: page === 2 ? [reviewed] : [newer],
      effectiveChannel: 'stable',
      more: page !== 2,
    }));
    const { tabs, tabId, user } = await mount(
      [inventoryEntry('berry', { revision: 'managed-archive' })],
      {
        entries: [],
        seeded: true,
        registry: registryFixture({
          catalog: async () => [catalogEntry('berry')],
          releases,
          install,
        }),
      },
    );
    const review = async (version: string) => {
      await act(async () => {
        tabs.replace(tabId, {
          ...PLUGINS_ROUTE,
          params: { plugin: 'berry', version, channel: 'stable' },
        });
        await settle();
      });
    };

    await review('9.9.9');
    expect(screen.queryByRole('button', { name: /^Update to/ })).not.toBeInTheDocument();
    await review('2.0.0');
    await user.click(await screen.findByRole('button', { name: 'Update to 2.0.0 from Registry' }));
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Update' }));
    expect(install).toHaveBeenCalledExactlyOnceWith('berry', reviewed, false, {
      version: '1.0.0',
      channel: '',
      revision: 'managed-archive',
    });
  });

  it('opens theme discovery from Appearance using only declared capabilities, and can return to the whole catalog', async () => {
    const groups = [
      catalogEntry('basic', { tags: ['themes'], capabilities: ['exec'] }),
      catalogEntry('legacy', { tags: ['themes'] }),
      catalogEntry('night', { capabilities: ['visuals', 'themes'] }),
    ];
    const catalog = vi.fn<RegistryClient['catalog']>(async () => groups);
    const releases = vi.fn<RegistryClient['releases']>(async () => ({
      versions: [],
      effectiveChannel: 'stable',
    }));
    const { user } = await mount([], {
      entries: [],
      openAppearance: true,
      registry: registryFixture({ catalog, releases }),
    });

    await user.click(await screen.findByRole('button', { name: 'Find more themes' }));

    expect(screen.queryByRole('dialog', { name: 'Settings' })).not.toBeInTheDocument();
    expect(await screen.findByRole('radio', { name: 'Registry 1' })).toBeChecked();
    expect(names()).toEqual(['Night']);
    expect(detail()).toHaveAccessibleName('Night');
    expect(releases.mock.calls.map(([id]) => id)).toEqual(['night']);

    await user.click(screen.getByRole('button', { name: 'Filter: Themes' }));
    fireEvent.click(
      await screen.findByRole('menuitem', { name: 'Clear all filters', hidden: true }),
    );
    expect(names()).toEqual(['Basic', 'Legacy', 'Night']);
    expect(catalog).toHaveBeenCalledTimes(1);
  });

  it('offers a way back to the catalog when no published declaration matches Themes', async () => {
    const catalog = async () => [catalogEntry('legacy', { tags: ['themes'] })];
    const { tabs, user } = await mount([], { entries: [], registry: registryFixture({ catalog }) });

    act(() => {
      openThemeRegistry(tabs);
    });

    expect(await screen.findByText('No matching plugins')).toBeInTheDocument();
    expect(names()).toEqual([]);
    await user.click(screen.getByRole('button', { name: 'Clear search and filters' }));
    expect(names()).toEqual(['Legacy']);
  });

  it('sorts and filters the catalog without refetching it', async () => {
    const groups = [
      catalogEntry('apple', { category: 'Development', download_count: 3 }),
      catalogEntry('berry', { category: 'Operations', download_count: 20 }),
    ];
    const catalog = vi.fn<RegistryClient['catalog']>(async () => groups);
    const { user } = await mount([], { entries: [], registry: registryFixture({ catalog }) });
    await user.click(await screen.findByRole('radio', { name: 'Registry 2' }));
    expect(names()).toEqual(['Apple', 'Berry']);
    fireEvent.click(screen.getByRole('button', { name: 'Sort' }));
    fireEvent.click(
      await screen.findByRole('menuitemradio', { name: 'Most downloaded', hidden: true }),
    );
    expect(names()).toEqual(['Berry', 'Apple']);
    fireEvent.click(screen.getByRole('button', { name: 'Filter' }));
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Category', hidden: true }));
    fireEvent.click(
      await screen.findByRole('menuitemcheckbox', { name: 'Development', hidden: true }),
    );
    expect(names()).toEqual(['Apple']);
    expect(catalog).toHaveBeenCalledTimes(1);
  });

  it('says what the host says of a private registry that could not be read, in place of calling it unreachable', async () => {
    const sentence = 'The keyring was not unlocked: its password prompt was dismissed.';
    const catalog = vi.fn<RegistryClient['catalog']>().mockRejectedValue(new Error(sentence));
    const registry = {
      id: 'team',
      name: 'Team',
      url: 'https://team.example',
      publicKey: '',
      hasToken: true,
      builtin: false,
      source: 'team-source',
    };
    const { user } = await mount([], {
      entries: [],
      registry: registryFixture({ catalog, registry }),
    });
    await user.click(await screen.findByRole('radio', { name: 'Registry' }));

    expect(await screen.findByRole('alert')).toHaveTextContent(sentence);
    expect(screen.getByRole('alert')).not.toHaveTextContent('Couldn’t reach the registry');
  });

  it('keeps the last registry catalog visible after an offline refresh', async () => {
    const catalog = vi
      .fn<RegistryClient['catalog']>()
      .mockResolvedValueOnce([catalogEntry('berry')])
      .mockRejectedValueOnce(new Error(CANARY));
    const { user } = await mount([], { entries: [], registry: registryFixture({ catalog }) });
    await user.click(await screen.findByRole('radio', { name: 'Registry 1' }));
    await user.click(screen.getByRole('button', { name: 'Refresh the registry' }));
    expect(
      await screen.findByText(/^Can’t reach the registry\. Showing catalog from/),
    ).toBeInTheDocument();
    expect(names()).toEqual(['Berry']);
    expect(screen.getByLabelText('Registry plugins')).not.toHaveTextContent(CANARY);
  });

  it('lends a listing to no package opened from a file, whatever ID it names', async () => {
    const official = catalogEntry('berry', {
      official: true,
      download_count: 48200,
      average_rating: 4.7,
      review_count: 210,
    });
    const registry = registryFixture({ catalog: async () => [official] });
    await mount([inventoryEntry('berry', { archiveProvenance: { kind: 'local' } })], {
      entries: [],
      registry,
    });
    // The registry has answered: the list counts its listings.
    expect(await screen.findByRole('radio', { name: 'Registry 1' })).toBeInTheDocument();
    expect(detail()).not.toHaveTextContent('Official listing');
    expect(
      within(detail()).queryByRole('img', { name: /downloads|out of 5 stars/ }),
    ).not.toBeInTheDocument();
    expect(detail()).not.toHaveTextContent('downloads');
    expect(
      within(detail())
        .getAllByRole('tab')
        .map((tab) => tab.textContent),
    ).toContain('Reviews');
  });

  it('says of a package the registry signed that its listing is official', async () => {
    const official = catalogEntry('berry', { official: true });
    const registry = registryFixture({ catalog: async () => [official] });
    await mount(
      [inventoryEntry('berry', { archiveProvenance: { kind: 'registry', registryID: '' } })],
      { entries: [], registry },
    );
    await waitFor(() => expect(detail()).toHaveTextContent('Official listing'));
  });

  it.each([
    ['opened from a file', { kind: 'local' }, 'Installed from a file, not from this registry.'],
    ['of no recorded origin', undefined, 'Installed. Where it came from is not recorded.'],
  ])(
    'does not show a package %s as the installed copy of the listing of its ID',
    async (_case, archiveProvenance, sentence) => {
      const registry = registryFixture({
        catalog: async () => [
          catalogEntry('berry', {
            official: true,
            latest_version: '2.0.0',
            review_count: 210,
            average_rating: 4.7,
          }),
        ],
        releases: async () => ({
          versions: [publishedRelease('2.0.0'), publishedRelease('1.0.0')],
          effectiveChannel: 'stable',
          more: false,
        }),
      });
      const installed = inventoryEntry('berry', {
        ...(archiveProvenance && { archiveProvenance }),
        metadata: { version: '1.0.0' },
      });
      const { user } = await mount([installed], { entries: [], registry });
      await screen.findByRole('radio', { name: 'Registry 1' });
      await user.click(screen.getByRole('tab', { name: 'Reviews' }));
      expect(
        screen.getByText('Reviews of the published plugin are in Registry.'),
      ).toBeInTheDocument();

      await user.click(screen.getByRole('radio', { name: 'Registry 1' }));
      const row = rowOf('Berry');
      // One word in the row, which has no room for a sentence, and the sentence in its tooltip.
      expect(row).not.toHaveTextContent(sentence);
      // On the row, which the keyboard reaches.
      expect(row).toHaveAttribute('data-ov-tip', sentence);
      // The version that is installed, not the newest listed.
      expect(row).toHaveTextContent('1.0.0');
      expect(row).not.toHaveTextContent('2.0.0');
      await waitFor(() =>
        expect(detail().querySelector('[data-pl-part="lane"]')).toHaveTextContent(sentence),
      );
      expect(detail()).not.toHaveTextContent('Running');
      await user.click(screen.getByRole('tab', { name: 'Versions' }));
      expect(await within(screen.getByRole('tabpanel')).findByText('1.0.0')).toBeInTheDocument();
      expect(screen.getByRole('tabpanel')).not.toHaveTextContent('Installed');
    },
  );

  it('renders the README and six sections, and installs only the confirmed release', async () => {
    const plugin = catalogEntry('berry', {
      review_count: 210,
      average_rating: 4.7,
      download_count: 48200,
      repository: 'https://example.test/berry',
    });
    const release = publishedRelease('2.0.0', {
      capabilities: ['exec'],
      changelog: '## Changes in this release',
      artifact_size: 12 * 1024 * 1024,
      min_ide_version: '0.36.0',
      published_at: '2026-11-10T12:00:00Z',
    });
    const install = vi.fn<RegistryClient['install']>(async () => undefined);
    const client = registryFixture({
      catalog: async () => [plugin],
      releases: async () => ({ versions: [release], effectiveChannel: 'stable' }),
      readme: async () =>
        '# Package guide\n\n## Requirements\n\n- A configured profile\n\n```yaml\nprofile: local\n```',
      reviews: async () => [
        {
          id: 'r1',
          rating: 5,
          title: 'Useful plugin',
          body: 'A real review body.',
          created_at: '2026-11-02T00:00:00Z',
        },
      ],
      install,
    });
    const { user } = await mount([], { entries: [], registry: client });
    await user.click(await screen.findByRole('radio', { name: 'Registry 1' }));
    expect(await screen.findByRole('heading', { name: 'Package guide' })).toBeInTheDocument();
    const about = within(screen.getByRole('region', { name: 'README' }));
    expect(about.getByRole('heading', { name: 'Requirements' })).toBeInTheDocument();
    expect(about.getByRole('listitem')).toHaveTextContent('A configured profile');
    expect(about.getByRole('button', { name: 'Copy code' })).toBeInTheDocument();
    const details = screen.getByRole('region', { name: /^Details$/ });
    expect(details).toHaveTextContent('12 MiB');
    expect(details).toHaveTextContent('Omniview 0.36.0 or newer');
    expect(details).toHaveTextContent('Nov 10, 2026');
    expect(screen.getByRole('img', { name: '4.7 out of 5 stars, 210 ratings' })).toHaveTextContent(
      '4.7(210)',
    );
    expect(screen.getByRole('img', { name: '48,200 downloads' })).toHaveTextContent('48.2k');
    expect(screen.getByRole('link', { name: 'Repository' })).toBeInTheDocument();
    expect(screen.getAllByRole('tab').map((tab) => tab.textContent)).toEqual([
      'Overview',
      'Versions',
      'Changelog',
      'Permissions',
      'Reviews 210',
      'Status',
    ]);

    await user.click(screen.getByRole('tab', { name: 'Permissions' }));
    expect(screen.getByRole('tabpanel')).toHaveTextContent('Capabilities declared by 2.0.0');
    expect(screen.getByRole('tabpanel')).not.toHaveTextContent(/\bGranted\b/);
    await user.click(screen.getByRole('tab', { name: /^Reviews/ }));
    expect(await screen.findByText('A real review body.')).toBeInTheDocument();
    const review = screen.getByRole('article');
    expect(within(review).getByRole('img', { name: '5 out of 5 stars' })).toBeInTheDocument();
    expect(within(review).getByText(timeText(Date.UTC(2026, 10, 2), 'date'))).toHaveAttribute(
      'datetime',
      '2026-11-02T00:00:00Z',
    );
    expect(screen.getByText('Showing 1 review')).toBeInTheDocument();
    await user.click(screen.getByRole('tab', { name: 'Changelog' }));
    expect(
      await screen.findByRole('heading', { name: 'Changes in this release' }),
    ).toBeInTheDocument();
    await user.click(screen.getByRole('tab', { name: 'Status' }));
    expect(screen.getByRole('tabpanel')).toHaveTextContent('Not installed');

    await choose('Other versions…');
    const chooser = screen.getByRole('dialog', { name: 'Choose a version of Berry' });
    expect(await within(chooser).findByRole('radio', { name: /2\.0\.0/ })).toBeChecked();
    await user.click(within(chooser).getByRole('button', { name: 'Install 2.0.0' }));
    expect(install).not.toHaveBeenCalled();
    const confirmation = screen.getByRole('dialog', { name: 'Install Berry 2.0.0?' });
    await user.click(within(confirmation).getByRole('button', { name: 'Install' }));
    expect(install).toHaveBeenCalledExactlyOnceWith(plugin.id, release, false, undefined);
  });

  it('keeps an unrated Install aligned and restores keyboard focus while its inventory is still loading', async () => {
    const settleInstall = Promise.withResolvers<unknown>();
    const inventory = Promise.withResolvers<readonly InventoryEntry[]>();
    const { h, user } = await mount([], {
      entries: [],
      registry: registryFixture({
        catalog: async () => [
          catalogEntry('berry', { review_count: 0, average_rating: 4.7, download_count: 100 }),
        ],
        releases: async () => ({
          versions: [publishedRelease('2.0.0')],
          effectiveChannel: 'stable',
          more: false,
        }),
        install: async () => settleInstall.promise,
      }),
    });
    await user.click(await screen.findByRole('radio', { name: 'Registry 1' }));
    const install = await screen.findByRole('button', { name: 'Install 2.0.0' });
    const detail = screen.getByRole('region', { name: 'Berry' });
    const actions = install.closest('[data-pl-part="head-actions"]');
    expect(
      Array.from(actions?.children ?? [], (child) => child.getAttribute('data-pl-part')),
    ).toEqual(['slot-primary']);
    expect(
      screen.queryByRole('button', { name: 'More actions for Berry' }),
    ).not.toBeInTheDocument();
    expect(screen.queryByLabelText(/out of 5 stars/)).not.toBeInTheDocument();
    expect(screen.getByRole('img', { name: '100 downloads' })).toHaveTextContent('100');
    expect(within(detail).getByText('100 downloads')).toBeInTheDocument();
    install.focus();
    await user.keyboard('{Enter}');
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Install' }));
    const progress = await screen.findByRole('group', { name: 'Installing Berry' });
    expect(progress).toHaveFocus();
    h.read.mockImplementation(async () => inventory.promise);
    await act(async () => {
      settleInstall.resolve(undefined);
    });
    expect(await screen.findByRole('button', { name: 'Install 2.0.0' })).not.toHaveFocus();
    expect(detail).toHaveFocus();
    await act(async () => {
      inventory.resolve([
        inventoryEntry('berry', { revision: 'committed', metadata: { version: '2.0.0' } }),
      ]);
    });
    await waitFor(() =>
      expect(screen.queryByRole('button', { name: 'Install 2.0.0' })).not.toBeInTheDocument(),
    );
    expect(detail).toHaveFocus();
  });

  it('keeps both sources of a same-ID fork inspectable, without letting the registry replace the link', async () => {
    const linked = inventoryEntry('berry', {
      devMode: true,
      revision: 'fork',
      metadata: { name: 'Berry source fork' },
    });
    const readme = vi.fn(async () => '# Registry documentation');
    const reviews = vi.fn<RegistryClient['reviews']>(async () => [
      {
        id: 'official-review',
        title: 'Published review',
        body: 'This review is for the registry release.',
        rating: 5,
        created_at: '',
      },
    ]);
    const install = vi.fn<RegistryClient['install']>(async () => undefined);
    const readLocal = vi.fn<NonNullable<PluginsPageDeps['readInstalledReadme']>>(
      async (_id, revision) =>
        revision === 'fork' ? '# The linked fork\n\n- Owned by this folder' : '',
    );
    const { h, user } = await mount([linked], {
      entries: [],
      readInstalledReadme: readLocal,
      registry: registryFixture({
        catalog: async () => [
          catalogEntry('berry', { name: 'Published Berry', review_count: 1, average_rating: 5 }),
        ],
        releases: async () => ({
          versions: [publishedRelease('2.0.0')],
          effectiveChannel: 'stable',
          more: false,
        }),
        readme,
        reviews,
        install,
      }),
    });
    expect(await screen.findByRole('heading', { name: 'The linked fork' })).toBeInTheDocument();
    expect(readLocal).toHaveBeenCalledExactlyOnceWith('berry', 'fork');
    expect(readme).not.toHaveBeenCalled();
    await user.click(screen.getByRole('tab', { name: 'Reviews' }));
    expect(screen.getByText('No registry reviews')).toBeInTheDocument();
    expect(reviews).not.toHaveBeenCalled();

    await user.click(await screen.findByRole('radio', { name: 'Registry 1' }));
    expect(
      await screen.findByRole('heading', { name: 'Registry documentation' }),
    ).toBeInTheDocument();
    expect(screen.getByRole('region', { name: 'Published Berry' })).toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: 'The linked fork' })).not.toBeInTheDocument();
    expect(readLocal).toHaveBeenCalledTimes(1);
    const registryReviews = screen.getByRole('tab', { name: /^Reviews/ });
    expect(registryReviews).toHaveTextContent(/Reviews\s*1/);
    await user.click(registryReviews);
    expect(await screen.findByText('This review is for the registry release.')).toBeInTheDocument();
    await user.click(screen.getByRole('tab', { name: 'Versions' }));
    const blocked = await screen.findByRole('button', { name: 'Install' });
    expect(blocked).toHaveAttribute('aria-disabled', 'true');
    await user.click(blocked);
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(install).not.toHaveBeenCalled();

    await user.click(screen.getByRole('radio', { name: 'Installed 1' }));
    h.list.current = [{ ...linked, revision: 'replacement', devMode: false }];
    await act(async () => {
      h.events.emit('plugin/inventory_changed', { pluginID: 'berry' });
      await settle();
    });
    expect(
      await screen.findByText('No README was included with this installation.'),
    ).toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: 'The linked fork' })).not.toBeInTheDocument();
    expect(readLocal).toHaveBeenLastCalledWith('berry', 'replacement');
    expect(readme).toHaveBeenCalledTimes(1);
  });

  it('never borrows same-ID release notes or channels for a linked source, even after viewing them in the registry', async () => {
    const published = publishedRelease('2.0.0', { changelog: '## Published release notes' });
    const releases = vi.fn<RegistryClient['releases']>(async () => ({
      versions: [published],
      effectiveChannel: 'stable',
      more: true,
      showFeatureChannels: true,
    }));
    const channels = vi.fn<RegistryClient['channels']>(async () => ['feature-next-ui']);
    const { user } = await mount([inventoryEntry('berry', { devMode: true })], {
      entries: [],
      registry: registryFixture({
        catalog: async () => [catalogEntry('berry')],
        releases,
        channels,
      }),
    });
    await user.click(screen.getByRole('tab', { name: 'Versions' }));
    expect(screen.getByText('No published versions')).toBeInTheDocument();
    await user.click(screen.getByRole('tab', { name: 'Changelog' }));
    expect(screen.getByText('No published changelog')).toBeInTheDocument();
    expect(releases).not.toHaveBeenCalled();
    expect(channels).not.toHaveBeenCalled();

    await user.click(await screen.findByRole('radio', { name: 'Registry 1' }));
    await user.click(screen.getByRole('tab', { name: 'Changelog' }));
    expect(
      await screen.findByRole('heading', { name: 'Published release notes' }),
    ).toBeInTheDocument();
    const requests = releases.mock.calls.length;
    await user.click(screen.getByRole('radio', { name: 'Installed 1' }));
    await user.click(screen.getByRole('tab', { name: 'Versions' }));
    expect(screen.getByText('No published versions')).toBeInTheDocument();
    expect(screen.queryByRole('table', { name: 'Published versions' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Load older releases' })).not.toBeInTheDocument();
    await user.click(screen.getByRole('tab', { name: 'Changelog' }));
    expect(screen.getByText('No published changelog')).toBeInTheDocument();
    expect(
      screen.queryByRole('heading', { name: 'Published release notes' }),
    ).not.toBeInTheDocument();
    expect(releases).toHaveBeenCalledTimes(requests);
    expect(channels).not.toHaveBeenCalled();

    await user.click(screen.getByRole('radio', { name: 'Registry 1' }));
    await user.click(screen.getByRole('tab', { name: 'Versions' }));
    expect(await screen.findByRole('row', { name: /2\.0\.0/ })).toBeInTheDocument();
    expect(
      await screen.findByRole('button', { name: 'Release channel: Current' }),
    ).toBeInTheDocument();
    expect(channels).toHaveBeenCalledExactlyOnceWith('berry');
  });

  it.each([
    [
      'says nothing where the person kept what a rebuild would have ended',
      '{"type":"omniview:action/declined","title":"Declined","status":403,"detail":"The request was not approved.","code":"DECLINED"}',
      false,
    ],
    ['says that a rebuild failed', 'go build failed', true],
  ])('%s', async (_, message, told) => {
    const development = {
      state: vi.fn(async () => ({
        managed: true,
        rebuildable: true,
        path: '/projects/berry',
        build: 'ready',
        lastBuild: '',
      })),
      output: vi.fn(async () => []),
      rebuild: vi.fn(async () => Promise.reject(new Error(message))),
    };
    const { user } = await mount([inventoryEntry('berry', { devMode: true })], {
      entries: [],
      development,
    });
    await user.click(screen.getByRole('tab', { name: 'Status' }));

    const button = await screen.findByRole('button', { name: 'Rebuild' });
    await user.click(button);
    await flush();

    await waitFor(() => {
      expect(button).toBeEnabled();
    });
    expect(development.rebuild).toHaveBeenCalledOnce();
    expect(
      screen.queryByText('The host couldn’t rebuild this plugin. Check the build output.') !== null,
    ).toBe(told);
  });

  it('keeps a fork’s version and lifecycle controls out of the public listing', async () => {
    const linked = inventoryEntry('berry', {
      devMode: true,
      phase: 'BuildFailed',
      metadata: { name: 'Berry source fork', version: '9.0.0' },
    });
    const development = {
      state: vi.fn(async () => ({
        managed: true,
        rebuildable: true,
        path: '/projects/berry',
        build: 'error',
        lastBuild: '',
      })),
      output: vi.fn(async () => []),
      rebuild: vi.fn(async () => undefined),
    };
    const { user } = await mount([linked], {
      entries: [],
      development,
      registry: registryFixture({
        catalog: async () => [catalogEntry('berry', { name: 'Published Berry' })],
        releases: async () => ({
          versions: [publishedRelease('2.0.0')],
          effectiveChannel: 'stable',
          more: false,
        }),
      }),
    });
    await user.click(await screen.findByRole('radio', { name: 'Registry 1' }));
    const card = within(screen.getByRole('region', { name: 'Registry plugins' })).getByRole(
      'button',
      { name: /Published Berry/ },
    );
    expect(card).toHaveTextContent('2.0.0');
    expect(card).not.toHaveTextContent(/9\.0\.0|Build failed/);
    const listing = within(screen.getByRole('region', { name: 'Published Berry' }));
    expect(listing.getByRole('status')).toHaveTextContent('Registry package not installed');
    await user.click(listing.getByRole('tab', { name: 'Status' }));
    expect(listing.getByRole('tabpanel')).toHaveTextContent('A development link uses this ID.');
    expect(listing.queryByRole('heading', { name: 'Health' })).not.toBeInTheDocument();
    expect(listing.queryByRole('button', { name: 'Rebuild' })).not.toBeInTheDocument();
    expect(development.state).not.toHaveBeenCalled();
    expect(development.rebuild).not.toHaveBeenCalled();

    await user.click(screen.getByRole('radio', { name: 'Installed 1' }));
    const installed = within(screen.getByRole('region', { name: 'Berry source fork' }));
    await user.click(installed.getByRole('tab', { name: 'Status' }));
    expect(installed.getByRole('tabpanel')).toHaveTextContent('9.0.0');
    await user.click(await installed.findByRole('button', { name: 'Rebuild' }));
    expect(development.rebuild).toHaveBeenCalledExactlyOnceWith('berry');
  });

  it('keeps the installed package visible to the matching registry listing and confirms its update', async () => {
    const release = publishedRelease('2.0.0');
    const install = vi.fn<RegistryClient['install']>(async () => undefined);
    const { user } = await mount(
      [
        inventoryEntry('berry', {
          phase: 'Running',
          revision: 'managed-archive',
          archiveProvenance: { kind: 'registry', registryID: '' },
        }),
      ],
      {
        entries: [],
        registry: registryFixture({
          catalog: async () => [catalogEntry('berry')],
          releases: async () => ({ versions: [release], effectiveChannel: 'stable', more: false }),
          install,
        }),
      },
    );
    await user.click(await screen.findByRole('radio', { name: 'Registry 1' }));
    await user.click(screen.getByRole('tab', { name: 'Status' }));
    expect(screen.getByRole('tabpanel')).toHaveTextContent('1.0.0');
    await user.click(await screen.findByRole('button', { name: 'Update to 2.0.0 from Registry' }));
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Update' }));
    expect(install).toHaveBeenCalledExactlyOnceWith('berry', release, false, {
      version: '1.0.0',
      channel: '',
      revision: 'managed-archive',
    });
  });

  it('hides previously loaded linked Markdown on a same-revision refusal and lets the user retry', async () => {
    const read = vi
      .fn<NonNullable<PluginsPageDeps['readInstalledReadme']>>()
      .mockResolvedValueOnce('# Original source documentation')
      .mockRejectedValueOnce(new Error('the installed README could not be read'))
      .mockResolvedValueOnce('# Corrected source documentation');
    const { user } = await mount(
      [inventoryEntry('berry', { devMode: true, revision: 'same-source' })],
      { entries: [], readInstalledReadme: read },
    );
    expect(
      await screen.findByRole('heading', { name: 'Original source documentation' }),
    ).toBeInTheDocument();
    await user.click(screen.getByRole('tab', { name: 'Status' }));
    await user.click(screen.getByRole('tab', { name: 'Overview' }));
    expect(await screen.findByText('Couldn’t load the README')).toBeInTheDocument();
    expect(screen.getByText(/at most 256 KiB/)).toBeInTheDocument();
    expect(
      screen.queryByRole('heading', { name: 'Original source documentation' }),
    ).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Retry' }));
    expect(
      await screen.findByRole('heading', { name: 'Corrected source documentation' }),
    ).toBeInTheDocument();
    expect(read.mock.calls).toEqual(Array.from({ length: 3 }, () => ['berry', 'same-source']));
  });

  it('waits for the host revision of an installed interface before requesting its README', async () => {
    const read = vi.fn<NonNullable<PluginsPageDeps['readInstalledReadme']>>(
      async () => '# Actually installed documentation',
    );
    const { h } = await mount([], { readInstalledReadme: read });
    expect(
      await screen.findByText('README is unavailable until the host reports this installation.'),
    ).toBeInTheDocument();
    expect(
      within(screen.getByRole('tabpanel')).queryByRole('button', { name: 'Retry' }),
    ).not.toBeInTheDocument();
    expect(read).not.toHaveBeenCalled();
    h.list.current = [inventoryEntry('alpha', { revision: 'host-revision' })];
    await act(async () => {
      h.events.emit('plugin/inventory_changed', { pluginID: 'alpha' });
      await settle();
    });
    expect(
      await screen.findByRole('heading', { name: 'Actually installed documentation' }),
    ).toBeInTheDocument();
    expect(read).toHaveBeenCalledExactlyOnceWith('alpha', 'host-revision');
  });

  it('says one sentence for a plugin that needs an update and offers the update, with no Retry', async () => {
    const facts = readIncompatibility({
      pluginProtocol: 1,
      accepted: { oldest: 1, newest: 1 },
      wire: true,
    });
    if (facts === undefined) {
      throw new Error("the host's facts were not read");
    }

    await mount([inventoryEntry('berry', { phase: 'Failed' })], {
      entries: [
        { id: 'berry', name: 'Berry', phase: 'failed', failure: incompatibleFailure(facts) },
      ],
      registry: registryFixture({
        catalog: async () => [catalogEntry('berry')],
        releases: async () => ({
          versions: [publishedRelease('2.0.0')],
          effectiveChannel: 'stable',
          more: false,
        }),
      }),
    });

    expect(
      await screen.findByRole('button', { name: 'Update to 2.0.0 from Registry' }),
    ).toBeEnabled();
    const lane = document.querySelector('[data-pl-part="lane"]');
    expect(lane?.textContent).toContain(
      'This plugin was built for a different version of Omniview.',
    );
    expect(lane?.textContent).not.toContain('protocol');
    expect(screen.queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument();
  });

  /** `berry` waits for `cedar`, which needs an update; both are installed. */
  const borrowing = async (
    registry: Partial<RegistryClient> = {},
    cedar: Parameters<typeof inventoryEntry>[1] = {},
  ) =>
    mount(
      [
        inventoryEntry('berry', { phase: 'Failed' }),
        inventoryEntry('cedar', { phase: 'Failed', ...cedar }),
      ],
      {
        entries: [waitingEntry('berry', 'cedar')],
        registry: registryFixture({
          catalog: async () => [
            catalogEntry('berry', { publisher_name: 'Berry Works' }),
            catalogEntry('cedar', { publisher_name: 'Cedar Works' }),
          ],
          releases: async (id) => ({
            versions: id === 'cedar' ? [publishedRelease('2.0.0')] : [],
            effectiveChannel: 'stable',
            more: false,
          }),
          ...registry,
        }),
      },
    );
  const laneText = (): string =>
    Array.from(
      detail().querySelectorAll('[data-pl-part="lane"]'),
      (lane) => lane.textContent ?? '',
    ).join(' ');

  it("says what a borrower waits for and offers that plugin's update", async () => {
    const install = vi.fn<RegistryClient['install']>(async () => undefined);
    const { user } = await borrowing({ install });

    const update = await screen.findByRole('button', { name: 'Update Cedar' });
    expect(laneText()).toContain('Berry waits for Cedar');
    expect(laneText()).toContain('Waits for Cedar, which needs an update.');
    const sentence = rowOf('Berry').querySelector('[data-pl-part="row-sentence"]');
    expect(sentence).toHaveTextContent('Waits for Cedar, which needs an update.');
    expect(sentence).toHaveAttribute('title', 'Waits for Cedar, which needs an update.');

    await user.click(update);
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Update' }));
    expect(install).toHaveBeenCalledExactlyOnceWith('cedar', publishedRelease('2.0.0'), false, {
      version: '1.0.0',
      channel: '',
      revision: 'fixture-cedar',
    });
  });

  it.each([
    ['the registry lists it', ['berry', 'cedar'], 'Registry package: Cedar · Cedar Works'],
    ['the registry does not list it', ['berry'], 'Registry package: cedar'],
  ])(
    "asks about the package of the plugin it updates, not of the page's: %s",
    async (_, listed, words) => {
      const { user } = await borrowing({
        catalog: async () =>
          listed.map((id) =>
            catalogEntry(id, { publisher_name: id === 'cedar' ? 'Cedar Works' : 'Berry Works' }),
          ),
      });

      await user.click(await screen.findByRole('button', { name: 'Update Cedar' }));

      expect(within(screen.getByRole('dialog')).getByText(words)).toBeInTheDocument();
    },
  );

  it("shows the progress and the failure of the owner's update on the borrower's page", async () => {
    let refuse: (reason: Error) => void = () => undefined;
    const install = vi.fn<RegistryClient['install']>(
      async () =>
        new Promise((_, reject) => {
          refuse = reject;
        }),
    );
    const { user } = await borrowing({ install });

    await user.click(await screen.findByRole('button', { name: 'Update Cedar' }));
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Update' }));
    expect(within(detail()).getByRole('button', { name: 'Cedar: Updating…' })).toHaveAttribute(
      'aria-busy',
      'true',
    );

    await act(async () => {
      refuse(wails('omniview:plugin/load-failed', CANARY));
      await settle();
    });

    expect(within(detail()).getByText('Update failed')).toBeInTheDocument();
    expect(laneText()).toContain('Cedar: The host couldn’t complete the release change.');
    expect(detail()).not.toHaveTextContent(CANARY);
    await user.click(within(detail()).getByRole('button', { name: 'Retry' }));
    expect(screen.getByRole('dialog')).toHaveTextContent('Registry package: Cedar · Cedar Works');
  });

  it("says nothing of the registry while the owner's new version is being started", async () => {
    const { h, user } = await borrowing({
      install: async () => new Promise<void>(() => undefined),
    });
    await user.click(await screen.findByRole('button', { name: 'Update Cedar' }));
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Update' }));

    h.list.current = [
      inventoryEntry('berry', { phase: 'Failed' }),
      inventoryEntry('cedar', { metadata: { version: '2.0.0' } }),
    ];
    await act(async () => {
      h.events.emit('plugin/inventory_changed', { pluginID: 'cedar' });
      await settle();
    });

    expect(rowOf('Cedar')).toHaveTextContent('2.0.0');
    expect(laneText()).toContain('Waits for Cedar, which needs an update.');
    expect(laneText()).not.toContain('no newer release');
  });

  it("says on the borrower's page that the owner changed under the confirmation, and installs nothing", async () => {
    const install = vi.fn<RegistryClient['install']>(async () => undefined);
    const { h, user } = await borrowing({ install });
    await user.click(await screen.findByRole('button', { name: 'Update Cedar' }));

    h.list.current = [
      inventoryEntry('berry', { phase: 'Failed' }),
      inventoryEntry('cedar', { phase: 'Failed', revision: 'another-package' }),
    ];
    await act(async () => {
      h.events.emit('plugin/inventory_changed', { pluginID: 'cedar' });
      await settle();
    });
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Update' }));

    expect(within(detail()).getByText('The plugin changed')).toBeInTheDocument();
    expect(install).not.toHaveBeenCalled();
  });

  it('does not change the release of an owner that is turned off', async () => {
    await borrowing({}, { enabled: false });

    expect(await screen.findByRole('button', { name: 'Update Cedar' })).toHaveAccessibleDescription(
      'Enable the plugin before changing its release.',
    );
  });

  it.each([
    [
      'its own',
      waitingEntry('berry', undefined),
      'This plugin was built for a different version of Omniview. Look for a newer release in Versions.',
    ],
    [
      "its owner's",
      waitingEntry('berry', 'cedar'),
      'Waits for Cedar, which needs an update. Look for a newer release in the versions of Cedar.',
    ],
  ])(
    'points to Versions where the first page of releases cannot say that there is none newer: %s',
    async (_, entry, sentence) => {
      await mount(
        [
          inventoryEntry('berry', { phase: 'Failed' }),
          inventoryEntry('cedar', { phase: 'Failed' }),
        ],
        {
          entries: [entry],
          registry: registryFixture({
            catalog: async () => [catalogEntry('berry'), catalogEntry('cedar')],
            // A feature channel with more behind the first page: no stable release is recommended from what is here.
            releases: async () => ({
              versions: [publishedRelease('2.0.0')],
              effectiveChannel: 'beta',
              more: true,
            }),
          }),
        },
      );

      await waitFor(() => {
        expect(laneText()).toContain(sentence);
      });
      expect(laneText()).not.toContain('no newer release');
    },
  );

  it('says of a plugin beside the shown one that a newer release is out, as soon as its copy comes from that registry', async () => {
    const configured = (id: string, builtin: boolean) => ({
      id,
      name: id,
      url: `https://${id}.example`,
      publicKey: '',
      hasToken: false,
      builtin,
      source: id,
    });
    const installed = (plugin: string, id: string) =>
      inventoryEntry(plugin, {
        metadata: { version: '1.0.0' },
        archiveProvenance: {
          kind: 'registry',
          registryID: id,
          registryURL: `https://${id}.example`,
        },
      });
    const newer = 'Newer release published';
    const client = registryFixture({
      catalog: async () => [catalogEntry('alpha'), catalogEntry('berry')],
    });
    // Alpha comes first in the list, so it is the one that is shown.
    const { h } = await mount([installed('alpha', 'one'), installed('berry', 'two')], {
      entries: [ALPHA_ENTRY, { ...ALPHA_ENTRY, id: 'berry' }],
      registry: client,
      registries: {
        list: async () => ({
          registries: [configured('one', true), configured('two', false)],
          canStoreTokens: true,
          shared: { registry: null, username: '', signIn: null, unavailable: '', message: '' },
        }),
        client: (registry) => ({ ...client, registry }),
      },
    });
    await waitFor(() => {
      expect(rowOf('Alpha')).toHaveTextContent(newer);
    });
    expect(rowOf('Berry')).not.toHaveTextContent(newer);

    for (const [id, said] of [
      ['one', true],
      ['two', false],
    ] as const) {
      h.list.current = [installed('alpha', 'one'), installed('berry', id)];
      await act(async () => {
        h.events.emit('plugin/inventory_changed', { pluginID: 'berry' });
        await settle();
      });
      expect(rowOf('Berry').textContent.includes(newer)).toBe(said);
    }
  });

  it('says that the registry a plugin came from is not set up here', async () => {
    const archiveProvenance = {
      kind: 'registry' as const,
      registryID: 'gone',
      registryURL: 'https://gone.example',
      registryName: 'Gone',
    };
    await mount([inventoryEntry('berry', { phase: 'Failed', archiveProvenance })], {
      entries: [waitingEntry('berry', undefined)],
      registries: {
        list: async () => ({
          registries: [
            {
              id: 'registry',
              name: 'Omniview',
              url: 'https://registry.example',
              publicKey: '',
              hasToken: false,
              builtin: true,
              source: 'one',
            },
          ],
          canStoreTokens: true,
          shared: { registry: null, username: '', signIn: null, unavailable: '', message: '' },
        }),
        client: () => registryFixture(),
      },
    });

    await waitFor(() => {
      expect(laneText()).toContain(
        'This plugin was built for a different version of Omniview. The registry this plugin came from is not set up here.',
      );
    });
  });

  it('does not say of a plugin it cannot find that it needs an update', async () => {
    const { h, user } = await borrowing();
    expect(rowOf('Berry')).toHaveTextContent('Waits for Cedar, which needs an update.');

    h.list.current = [inventoryEntry('berry', { phase: 'Failed' })];
    await act(async () => {
      h.events.emit('plugin/inventory_changed', { pluginID: 'cedar' });
      await settle();
    });

    const sentence = 'Waits for cedar, which is not available.';
    expect(rowOf('Berry').querySelector('[data-pl-part="row-sentence"]')).toHaveTextContent(
      sentence,
    );
    expect(laneText()).toContain(sentence);
    expect(detail()).not.toHaveTextContent('needs an update');
    await user.click(within(detail()).getByRole('tab', { name: 'Status' }));
    expect(within(screen.getByRole('tabpanel')).getByText(sentence)).toBeInTheDocument();
  });

  it.each([
    [
      'its own',
      waitingEntry('berry', undefined),
      'This plugin was built for a different version of Omniview. The registry has no newer release of it yet.',
    ],
    [
      "its owner's",
      waitingEntry('berry', 'cedar'),
      'Waits for Cedar, which needs an update. The registry has no newer release of Cedar yet.',
    ],
  ])(
    'says that the registry has no newer release, and offers none: %s',
    async (_, entry, sentence) => {
      await mount(
        [
          inventoryEntry('berry', { phase: 'Failed' }),
          inventoryEntry('cedar', { phase: 'Failed' }),
        ],
        {
          entries: [entry],
          registry: registryFixture({
            catalog: async () => [catalogEntry('berry'), catalogEntry('cedar')],
            releases: async () => ({ versions: [], effectiveChannel: 'stable', more: false }),
          }),
        },
      );

      await waitFor(() => {
        expect(laneText()).toContain(sentence);
      });
      expect(screen.queryByRole('button', { name: /^Update/ })).not.toBeInTheDocument();
    },
  );

  it.each([
    [
      'its own',
      waitingEntry('berry', undefined),
      true,
      'This plugin was built for a different version of Omniview. This plugin is not managed as a registry package.',
    ],
    [
      "its owner's",
      waitingEntry('berry', 'cedar'),
      false,
      'Waits for Cedar, which needs an update. This plugin is not managed as a registry package.',
    ],
  ])(
    'says why the registry cannot change a plugin that is not a package from it: %s',
    async (_, entry, own, sentence) => {
      await mount(
        [
          inventoryEntry('berry', { phase: 'Failed', devMode: own }),
          inventoryEntry('cedar', { phase: 'Failed', devMode: true }),
        ],
        {
          entries: [entry],
          registry: registryFixture({
            catalog: async () => [catalogEntry('berry'), catalogEntry('cedar')],
            releases: async () => ({ versions: [], effectiveChannel: 'stable', more: false }),
          }),
        },
      );

      await waitFor(() => {
        expect(laneText()).toContain(sentence);
      });
      expect(laneText()).not.toContain('no newer release');
    },
  );

  it.each([
    [
      'its own',
      waitingEntry('berry', undefined),
      ['cedar'],
      'This plugin was built for a different version of Omniview. The registry does not list this plugin.',
    ],
    [
      "its owner's",
      waitingEntry('berry', 'cedar'),
      ['berry'],
      'Waits for Cedar, which needs an update. The registry does not list Cedar.',
    ],
  ])('says that the registry does not list the plugin: %s', async (_, entry, listed, sentence) => {
    await mount(
      [inventoryEntry('berry', { phase: 'Failed' }), inventoryEntry('cedar', { phase: 'Failed' })],
      {
        entries: [entry],
        registry: registryFixture({
          catalog: async () => listed.map((id) => catalogEntry(id)),
          releases: async () => ({ versions: [], effectiveChannel: 'stable', more: false }),
        }),
      },
    );

    await waitFor(() => {
      expect(laneText()).toContain(sentence);
    });
  });

  it('says that the registry could not be read, and reads it again on request', async () => {
    const catalog = vi
      .fn<RegistryClient['catalog']>()
      .mockRejectedValueOnce(new Error(CANARY))
      .mockResolvedValue([catalogEntry('berry')]);
    const { user } = await mount([inventoryEntry('berry', { phase: 'Failed' })], {
      entries: [waitingEntry('berry', undefined)],
      registry: registryFixture({
        catalog,
        releases: async () => ({
          versions: [publishedRelease('2.0.0')],
          effectiveChannel: 'stable',
          more: false,
        }),
      }),
    });

    await waitFor(() => {
      expect(laneText()).toContain('The registry could not be read.');
    });
    await user.click(within(detail()).getByRole('button', { name: 'Check the registry again' }));

    expect(
      await screen.findByRole('button', { name: 'Update to 2.0.0 from Registry' }),
    ).toBeEnabled();
    expect(detail()).not.toHaveTextContent(CANARY);
  });

  it('blocks an incompatible release and keeps a failed update on the installed version', async () => {
    const plugin = catalogEntry('alpha', { latest_version: '2.0.0' });
    const release = publishedRelease('2.0.0');
    const blocked = publishedRelease('3.0.0', {
      compatible: false,
      compatibility_reason: 'Update Omniview first.',
    });
    const install = vi.fn<RegistryClient['install']>(async () => {
      throw new Error(
        JSON.stringify({
          type: 'omniview:plugin/load-failed',
          status: 409,
          title: CANARY,
          detail: CANARY,
        }),
      );
    });
    const { user } = await mount(four, {
      registry: registryFixture({
        catalog: async () => [plugin],
        releases: async () => ({ versions: [blocked, release], effectiveChannel: 'stable' }),
        install,
      }),
    });
    await user.click(await screen.findByRole('button', { name: 'Update to 2.0.0 from Registry' }));
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Update' }));
    expect(await screen.findByText('Update failed')).toBeInTheDocument();
    expect(detail().querySelector('[data-pl-part="head-version"]')).toHaveTextContent('1.0.0');
    expect(detail()).not.toHaveTextContent(CANARY);
    expect(within(detail()).getByRole('button', { name: 'Retry' })).toBeInTheDocument();

    await user.click(screen.getByRole('tab', { name: 'Versions' }));
    const incompatible = await screen.findByRole('row', { name: /3\.0\.0/ });
    expect(within(incompatible).getByRole('button', { name: 'Update' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    await user.click(within(incompatible).getByRole('button', { name: 'Update' }));
    expect(install).toHaveBeenCalledTimes(1);
  });

  it('says the host’s words for an update that needs another plugin’s first, with no Retry', async () => {
    const install = vi.fn<RegistryClient['install']>(async () => {
      throw wails(
        'omniview:plugin/owner-update-needed',
        'This plugin needs the “Cedar” update first.',
      );
    });
    const { user } = await mount(four, {
      registry: registryFixture({
        catalog: async () => [catalogEntry('alpha', { latest_version: '2.0.0' })],
        releases: async () => ({
          versions: [publishedRelease('2.0.0')],
          effectiveChannel: 'stable',
        }),
        install,
      }),
    });
    await user.click(await screen.findByRole('button', { name: 'Update to 2.0.0 from Registry' }));
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Update' }));

    expect(
      await within(detail()).findByText('This plugin needs the “Cedar” update first.'),
    ).toBeInTheDocument();
    expect(detail()).not.toHaveTextContent('Update failed');
    expect(within(detail()).queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument();
  });

  it('says which Omniview a release needs, in the host’s words, with no Retry', async () => {
    const install = vi.fn<RegistryClient['install']>(async () => {
      throw wails(
        'omniview:plugin/needs-newer-omniview',
        'Update Omniview, then install it again, or install an earlier version of Alpha.',
      );
    });
    const { user } = await mount(four, {
      registry: registryFixture({
        catalog: async () => [catalogEntry('alpha', { latest_version: '2.0.0' })],
        releases: async () => ({
          versions: [publishedRelease('2.0.0')],
          effectiveChannel: 'stable',
        }),
        install,
      }),
    });
    await user.click(await screen.findByRole('button', { name: 'Update to 2.0.0 from Registry' }));
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Update' }));

    expect(
      await within(detail()).findByText(
        'Update Omniview, then install it again, or install an earlier version of Alpha.',
      ),
    ).toBeInTheDocument();
    expect(detail()).not.toHaveTextContent('Update failed');
    expect(within(detail()).queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument();
  });

  it('offers a release it cannot vouch for without calling it compatible, and says the host’s words when it is refused', async () => {
    const install = vi.fn<RegistryClient['install']>(async () => {
      throw wails(
        'omniview:plugin/incompatible',
        'This plugin was built for a different version of Omniview. The installed version was kept.',
      );
    });
    const { user } = await mount(four, {
      registry: registryFixture({
        catalog: async () => [catalogEntry('alpha', { latest_version: '2.0.0' })],
        releases: async () => ({
          versions: [
            publishedRelease('2.0.0', {
              compatibility_reason: 'Built for an older Omniview. It may not run here.',
            }),
          ],
          effectiveChannel: 'stable',
        }),
        install,
      }),
    });
    await user.click(screen.getByRole('tab', { name: 'Versions' }));
    const row = await screen.findByRole('row', { name: /2\.0\.0/ });
    expect(row).toHaveTextContent('Built for an older Omniview. It may not run here.');
    expect(row).not.toHaveTextContent('Compatible');
    await user.click(within(row).getByRole('button', { name: 'Update' }));
    expect(screen.getByRole('dialog')).toHaveTextContent(
      'Built for an older Omniview. It may not run here.',
    );
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Update' }));

    expect(
      await within(detail()).findByText(
        'This plugin was built for a different version of Omniview. The installed version was kept.',
      ),
    ).toBeInTheDocument();
    expect(detail()).not.toHaveTextContent('Update failed');
  });

  it('does not start a disabled plugin through a package change', async () => {
    const plugin = catalogEntry('alpha', { latest_version: '2.0.0' });
    const install = vi.fn<RegistryClient['install']>().mockResolvedValue(undefined);
    const { user } = await mount([inventoryEntry('alpha', { enabled: false })], {
      registry: registryFixture({
        catalog: async () => [plugin],
        releases: async () => ({
          versions: [publishedRelease('2.0.0')],
          effectiveChannel: 'stable',
        }),
        install,
      }),
    });
    await user.click(screen.getByRole('tab', { name: 'Versions' }));
    const update = await screen.findByRole('button', { name: 'Update' });
    expect(update).toHaveAccessibleDescription(/Enable the plugin before changing its release/);
    await user.click(update);
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(install).not.toHaveBeenCalled();
  });

  it('records the selected alternate release and its own declarations before installing', async () => {
    const beta = publishedRelease('3.0.0-beta.1', { capabilities: ['networker'] });
    const stable = publishedRelease('2.0.0', { capabilities: ['exec'] });
    const install = vi.fn<RegistryClient['install']>().mockResolvedValue(undefined);
    const { user } = await mount([], {
      entries: [],
      registry: registryFixture({
        catalog: async () => [catalogEntry('berry')],
        releases: async () => ({ versions: [beta, stable], effectiveChannel: 'stable' }),
        install,
      }),
    });
    await user.click(await screen.findByRole('radio', { name: 'Registry 1' }));
    await screen.findByRole('button', { name: 'Install 2.0.0' });
    await choose('Other versions…');
    const chooser = screen.getByRole('dialog');
    await user.click(await within(chooser).findByRole('radio', { name: /3\.0\.0-beta\.1/ }));
    await user.click(within(chooser).getByRole('button', { name: 'Install 3.0.0-beta.1' }));
    const dialog = screen.getByRole('dialog');
    expect(dialog).toHaveTextContent('Declared capabilities: Port forwarding');
    expect(dialog).toHaveTextContent('This plugin may run code');
    expect(dialog).not.toHaveTextContent('Shell access');
    await user.click(within(dialog).getByRole('button', { name: 'Install' }));
    expect(install).toHaveBeenCalledExactlyOnceWith('berry', beta, false, undefined);
  });

  it('refreshes the selected release history along with the catalog', async () => {
    const { user } = await mount([], {
      entries: [],
      registry: registryFixture({
        catalog: async () => [catalogEntry('berry')],
        releases: vi
          .fn<RegistryClient['releases']>()
          .mockResolvedValueOnce({
            versions: [publishedRelease('1.0.0')],
            effectiveChannel: 'stable',
          })
          .mockResolvedValue({ versions: [publishedRelease('2.0.0')], effectiveChannel: 'stable' }),
      }),
    });
    await user.click(await screen.findByRole('radio', { name: 'Registry 1' }));
    await screen.findByRole('button', { name: 'Install 1.0.0' });
    await user.click(screen.getByRole('button', { name: 'Refresh the registry' }));
    expect(await screen.findByRole('button', { name: 'Install 2.0.0' })).toBeInTheDocument();
  });

  it('discards registry A catalog data when host settings change with Plugins off-screen', async () => {
    let id = 'apple';
    const { user, h, show, onRetry } = await mount([], {
      entries: [],
      windowCache: true,
      registry: registryFixture({ catalog: async () => [catalogEntry(id)] }),
    });
    await user.click(await screen.findByRole('radio', { name: 'Registry 1' }));
    expect(names()).toEqual(['Apple']);
    show(onRetry, false);
    id = 'berry';
    await act(async () => {
      h.events.emit('settings/changed', { kind: 'host', categories: ['developer'] });
      await settle();
    });
    show(onRetry);
    // The list is the condition: a role query by name also matches the detail's "More actions for Berry", and `getByRole` fails on two matches for as long as the detail stays.
    await waitFor(() => {
      expect(names()).toEqual(['Berry']);
    });
  });

  it('keeps the catalog it has, and asks the registry for nothing, when a commit of another category is told (a column choice), and discards it for the developer settings', async () => {
    let id = 'apple';
    const catalog = vi.fn<RegistryClient['catalog']>(async () =>
      Promise.resolve([catalogEntry(id)]),
    );
    const { user, h } = await mount([], {
      entries: [],
      windowCache: true,
      registry: registryFixture({ catalog }),
    });
    await user.click(await screen.findByRole('radio', { name: 'Registry 1' }));
    expect(names()).toEqual(['Apple']);
    id = 'berry';
    await act(async () => {
      h.events.emit('settings/changed', { kind: 'host', categories: ['layout'] });
      h.events.emit('settings/changed', { kind: 'host', categories: ['terminal', 'appearance'] });
      h.events.emit('settings/changed', { kind: 'host' });
      h.events.emit('settings/changed', { kind: 'plugin', pluginId: 'alpha' });
      await settle();
    });
    expect(names()).toEqual(['Apple']);
    expect(catalog).toHaveBeenCalledTimes(1);
    await act(async () => {
      h.events.emit('settings/changed', { kind: 'host', categories: ['layout', 'developer'] });
      await settle();
    });
    await waitFor(() => {
      expect(names()).toEqual(['Berry']);
    });
    expect(catalog).toHaveBeenCalledTimes(2);
  });

  it('keeps an open confirmation through a commit of another category, and closes it for the developer settings its release came from', async () => {
    const { user, h } = await mount(four, {
      registry: registryFixture({
        catalog: async () => [catalogEntry('alpha')],
        releases: async () => ({
          versions: [publishedRelease('2.0.0')],
          effectiveChannel: 'stable',
        }),
      }),
    });
    await user.click(await screen.findByRole('button', { name: 'Update to 2.0.0 from Registry' }));
    expect(screen.getByRole('dialog')).toBeInTheDocument();
    await act(async () => {
      h.events.emit('settings/changed', { kind: 'host', categories: ['layout'] });
      h.events.emit('settings/changed', { kind: 'host' });
      await settle();
    });
    expect(screen.getByRole('dialog')).toBeInTheDocument();
    await act(async () => {
      h.events.emit('settings/changed', { kind: 'host', categories: ['developer'] });
      await settle();
    });
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('loads releases for an installed feature plugin missing from the stable catalog', async () => {
    const channel = 'feature-next-ui';
    const next = publishedRelease('2.0.0-feature-next-ui.2.0', { channel });
    await mount(
      [
        inventoryEntry('alpha', {
          releaseChannel: channel,
          metadata: { version: '2.0.0-feature-next-ui.1.0' },
        }),
      ],
      {
        registry: registryFixture({
          releases: async () => ({ versions: [next], effectiveChannel: channel }),
        }),
      },
    );
    expect(
      await screen.findByRole('button', { name: `Update to ${next.version} from Registry` }),
    ).toBeInTheDocument();
  });

  it('keeps current history usable while channel discovery fails and allows choosing a recovered channel', async () => {
    const feature = 'feature-next-ui';
    const channelRelease = publishedRelease('3.0.0-feature-next-ui.1.0', { channel: feature });
    const { user } = await mount([], {
      entries: [],
      registry: registryFixture({
        catalog: async () => [catalogEntry('berry')],
        releases: async (_id, channel) => ({
          versions: [channel === feature ? channelRelease : publishedRelease('2.0.0')],
          effectiveChannel: 'stable',
          showFeatureChannels: true,
        }),
        channels: vi
          .fn<RegistryClient['channels']>()
          .mockRejectedValueOnce(new Error(CANARY))
          .mockResolvedValue([feature]),
      }),
    });
    await user.click(await screen.findByRole('radio', { name: 'Registry 1' }));
    await user.click(screen.getByRole('tab', { name: 'Versions' }));
    expect(await screen.findByRole('row', { name: /2\.0\.0/ })).toBeInTheDocument();
    await user.click(await screen.findByRole('button', { name: 'Retry loading other channels' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Release channel: Current' }));
    fireEvent.click(await screen.findByRole('menuitemradio', { name: feature, hidden: true }));
    expect(await screen.findByRole('row', { name: /3\.0\.0-feature-next-ui/ })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Install 2.0.0' })).toBeInTheDocument();
  });

  it.each([
    ['committed-cleanup-pending', 'Release applied; cleanup pending'],
    ['commit-uncertain', 'Release change needs recovery'],
    ['selection-changed', 'The registry or plugin changed'],
    ['verification-failed', 'Package verification failed'],
    ['theme-consent-mismatch', 'Package is not a data-only theme'],
  ])('keeps a pending release across remount and does not retry %s', async (errorType, heading) => {
    const pending = Promise.withResolvers<unknown>();
    const install = vi.fn<RegistryClient['install']>(async () => pending.promise);
    const { user, remount } = await mount(four, {
      registry: registryFixture({
        catalog: async () => [catalogEntry('alpha')],
        releases: async () => ({
          versions: [publishedRelease('2.0.0')],
          effectiveChannel: 'stable',
        }),
        install,
      }),
    });
    await user.click(await screen.findByRole('button', { name: 'Update to 2.0.0 from Registry' }));
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Update' }));
    expect(install).toHaveBeenCalledTimes(1);
    await remount();
    expect(await screen.findByRole('group', { name: 'Updating Alpha' })).toBeInTheDocument();
    await act(async () => {
      pending.reject(
        new Error(
          JSON.stringify({
            type: `omniview:plugin/${errorType}`,
            title: CANARY,
            status: 409,
            detail: CANARY,
          }),
        ),
      );
      await settle();
    });
    expect(await screen.findByText(heading)).toBeInTheDocument();
    expect(within(detail()).queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument();
    expect(detail()).not.toHaveTextContent(CANARY);
  });

  it('offers a plugin that has only channel builds as a release candidate, and pins the channel that was chosen', async () => {
    const builds = ['feature-rc', 'feature-next'].map((channel) => ({
      channel,
      version: `0.1.0-${channel}.1.1`,
      published_at: '2026-12-20T00:00:00Z',
    }));
    const install = vi.fn<RegistryClient['install']>(async () => undefined);
    const releases = vi.fn<RegistryClient['releases']>(async (_id, channel) => ({
      versions: builds
        .filter((build) => build.channel === channel)
        .map((build) => publishedRelease(build.version, { channel })),
      effectiveChannel: 'stable',
      showFeatureChannels: true,
      more: false,
    }));
    const { user } = await mount([], {
      entries: [],
      registry: registryFixture({
        catalog: async () => [
          catalogEntry('harbor', {
            latest_version: '',
            latest_release_at: '',
            channel_builds: builds,
          }),
        ],
        releases,
        install,
      }),
    });
    await user.click(await screen.findByRole('radio', { name: 'Registry 1' }));
    const row = document.querySelector('[data-pl-part="row"]');
    expect(row).toHaveTextContent('Release candidate · feature-rc, feature-next');
    expect(
      await screen.findByRole('button', { name: 'Install 0.1.0-feature-rc.1.1' }),
    ).toBeEnabled();
    const head = detail().querySelector('[data-pl-part="head-meta"]');
    expect(head).toHaveTextContent('Release candidate');
    expect(head).toHaveTextContent('feature-rc');

    await user.selectOptions(screen.getByRole('combobox', { name: 'Channel' }), 'feature-next');
    expect(head).toHaveTextContent('feature-next');
    await user.click(await screen.findByRole('button', { name: 'Install 0.1.0-feature-next.1.1' }));
    const dialog = screen.getByRole('dialog');
    expect(dialog).toHaveTextContent(
      'This is a release candidate: a test build from the feature-next channel, not a finished release.',
    );
    await user.click(within(dialog).getByRole('button', { name: 'Install' }));
    expect(install).toHaveBeenCalledExactlyOnceWith(
      'harbor',
      expect.objectContaining({ version: '0.1.0-feature-next.1.1', channel: 'feature-next' }),
      true,
      undefined,
    );

    await user.click(screen.getByRole('tab', { name: 'Versions' }));
    expect(await screen.findByRole('row', { name: /0\.1\.0-feature-next/ })).toBeInTheDocument();
    expect(releases.mock.calls.every(([, channel]) => channel !== '')).toBe(true);
  });

  it('offers stable to a plugin on a channel as an ordinary update that stays on the channel', async () => {
    const channel = 'feature-rc';
    const stable = publishedRelease('1.0.0');
    const install = vi.fn<RegistryClient['install']>(async () => undefined);
    const version = '1.0.0-feature-rc.3.1';
    const { user } = await mount(
      [
        inventoryEntry('berry', {
          revision: 'managed-archive',
          releaseChannel: channel,
          metadata: { version },
        }),
      ],
      {
        entries: [],
        seeded: true,
        registry: registryFixture({
          catalog: async () => [catalogEntry('berry', { latest_version: '1.0.0' })],
          releases: async () => ({
            versions: [publishedRelease(version, { channel }), stable],
            effectiveChannel: channel,
            more: false,
          }),
          install,
        }),
      },
    );
    await user.click(await screen.findByRole('button', { name: 'Update to 1.0.0 from Registry' }));
    const dialog = screen.getByRole('dialog');
    expect(dialog).toHaveTextContent(
      '1.0.0 is a finished version; this plugin stays on feature-rc.',
    );
    await user.click(within(dialog).getByRole('button', { name: 'Update' }));
    expect(install).toHaveBeenCalledExactlyOnceWith('berry', stable, false, {
      version,
      channel,
      revision: 'managed-archive',
    });
  });

  const PINNED = '1.0.0-feature-rc.3.1';
  const LEAVES =
    'Berry leaves feature-rc for stable 1.0.0. Later builds of feature-rc will not be offered.';
  it.each([
    {
      does: 'keeps an active channel with an update',
      active: true,
      title: 'Update Berry 1.0.0?',
      words: '1.0.0 is a finished version; later candidates still come to you.',
    },
    {
      does: 'keeps an archived channel with an update',
      title: 'Update Berry 1.0.0?',
      words: '1.0.0 is a finished version; this plugin stays on feature-rc.',
    },
    {
      does: 'keeps following the channel of the host with an update',
      pin: '',
      title: 'Update Berry 1.0.0?',
      words: 'newer compatible releases from feature-rc',
    },
    {
      does: 'leaves the channel by a choice of its own',
      press: 'Leave feature-rc',
      title: 'Leave feature-rc?',
      confirm: 'Leave and update',
      words: LEAVES,
    },
    {
      does: 'leaves the channel of the host by a choice of its own',
      pin: '',
      press: 'Leave feature-rc',
      title: 'Leave feature-rc?',
      confirm: 'Leave and update',
      words: LEAVES,
    },
    {
      does: 'leaves the channel for an older version',
      version: '1.1.0-feature-rc.1.1',
      press: 'Downgrade',
      title: 'Leave feature-rc?',
      confirm: 'Leave and downgrade',
      words: LEAVES,
    },
    {
      does: 'leaves the channel with the version that is installed',
      version: '1.0.0',
      press: 'Reinstall',
      title: 'Leave feature-rc?',
      confirm: 'Leave feature-rc',
      words: LEAVES,
    },
  ])(
    'stable in Versions $does',
    async ({
      version = PINNED,
      pin = 'feature-rc',
      press = 'Update',
      active = false,
      title,
      confirm = 'Update',
      words,
    }) => {
      const channel = 'feature-rc';
      const install = vi.fn<RegistryClient['install']>(async () => undefined);
      const { user } = await mount(
        [
          inventoryEntry('berry', {
            revision: 'managed-archive',
            releaseChannel: pin,
            metadata: { version },
          }),
        ],
        {
          entries: [],
          seeded: true,
          registry: registryFixture({
            catalog: async () => [catalogEntry('berry', { latest_version: '1.0.0' })],
            releases: async () => ({
              versions: [publishedRelease('1.0.0')],
              effectiveChannel: channel,
              more: false,
            }),
            channels: async () => (active ? [channel] : []),
            install,
          }),
        },
      );
      await user.click(screen.getByRole('tab', { name: 'Versions' }));
      const row = await screen.findByRole('row', { name: /1\.0\.0/ });
      await user.click(within(row).getByRole('button', { name: press }));
      const dialog = screen.getByRole('dialog', { name: title });
      await waitFor(() => {
        expect(dialog).toHaveTextContent(words);
      });
      await user.click(within(dialog).getByRole('button', { name: confirm }));
      expect(install.mock.calls[0]?.[2]).toBe(words === LEAVES);
    },
  );

  it('promises later candidates only of a channel that is still active when it asks', async () => {
    const channel = 'feature-rc';
    const again = Promise.withResolvers<readonly string[]>();
    const channels = vi
      .fn<RegistryClient['channels']>()
      .mockResolvedValueOnce([channel])
      .mockReturnValue(again.promise);
    const { user } = await mount(
      [
        inventoryEntry('berry', {
          revision: 'managed-archive',
          releaseChannel: channel,
          metadata: { version: PINNED },
        }),
      ],
      {
        entries: [],
        seeded: true,
        registry: registryFixture({
          catalog: async () => [catalogEntry('berry', { latest_version: '1.0.0' })],
          releases: async () => ({
            versions: [publishedRelease('1.0.0')],
            effectiveChannel: channel,
            showFeatureChannels: true,
            more: false,
          }),
          channels,
        }),
      },
    );
    await user.click(screen.getByRole('tab', { name: 'Versions' }));
    await screen.findByRole('button', { name: 'Release channel: Current' });
    await user.click(screen.getByRole('button', { name: 'Update to 1.0.0 from Registry' }));
    const dialog = screen.getByRole('dialog');
    expect(dialog).toHaveTextContent('this plugin stays on feature-rc.');
    await act(async () => {
      again.resolve([]);
      await settle();
    });
    expect(channels).toHaveBeenCalledTimes(2);
    expect(dialog).toHaveTextContent('this plugin stays on feature-rc.');
  });

  it('shows and hides release candidates as soon as the setting is saved', async () => {
    let shown = true;
    const { h, user } = await mount([], {
      entries: [],
      windowCache: true,
      registry: registryFixture({
        catalog: async () => [
          catalogEntry('berry'),
          ...(shown
            ? [
                catalogEntry('harbor', {
                  latest_version: '',
                  channel_builds: [{ channel: 'feature-rc', version: '0.1.0-feature-rc.1.1' }],
                }),
              ]
            : []),
        ],
      }),
    });
    await user.click(await screen.findByRole('radio', { name: 'Registry 2' }));
    shown = false;
    await act(async () => {
      h.events.emit('settings/changed', { kind: 'host', categories: ['developer'] });
      await settle();
    });
    expect(await screen.findByRole('radio', { name: 'Registry 1' })).toBeInTheDocument();
    expect(screen.queryByText('Harbor')).not.toBeInTheDocument();
  });

  it('sorts releases by publication date and leaves unreported dates last', async () => {
    const { user } = await mount([], {
      entries: [],
      registry: registryFixture({
        catalog: async () => [
          catalogEntry('apple', { latest_release_at: null }),
          catalogEntry('berry', { latest_release_at: '2026-11-10T00:00:00Z' }),
          catalogEntry('plum', { latest_release_at: '2026-11-12T00:00:00Z' }),
        ],
      }),
    });
    await user.click(await screen.findByRole('radio', { name: 'Registry 3' }));
    fireEvent.click(screen.getByRole('button', { name: 'Sort' }));
    fireEvent.click(
      await screen.findByRole('menuitemradio', { name: 'Recently updated', hidden: true }),
    );
    expect(names()).toEqual(['Plum', 'Berry', 'Apple']);
  });

  it('keeps the installed release and shows only the manifest location, without Retry', async () => {
    const { user } = await mount(four, {
      registry: registryFixture({
        catalog: async () => [catalogEntry('alpha')],
        releases: async () => ({
          versions: [publishedRelease('2.0.0')],
          effectiveChannel: 'stable',
        }),
        install: vi.fn<RegistryClient['install']>().mockRejectedValue(new Error(manifestError)),
      }),
    });
    await user.click(await screen.findByRole('button', { name: 'Update to 2.0.0 from Registry' }));
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Update' }));
    expect(await screen.findByText(manifestTitle)).toBeInTheDocument();
    expect(detail()).toHaveTextContent(
      'plugin.yaml: line 6 (at requires.connections[0].type). The installed version was kept.',
    );
    expect(detail()).not.toHaveTextContent(CANARY);
    expect(within(detail()).queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument();
  });

  it('reports a refused automatic update for the installed plugin', async () => {
    const { notices, h } = await mount(four);
    act(() => {
      h.events.emit('plugin/update_error', { pluginID: 'alpha', error: manifestError });
    });
    expect(toastsOf(notices)[0]?.record).toMatchObject({
      title: manifestTitle,
      text: 'Alpha: plugin.yaml: line 6 (at requires.connections[0].type). The installed version was kept.',
    });
  });

  it('reports an automatic update held back because the release adds plugin code', async () => {
    const { notices, h } = await mount(four);
    const held = JSON.stringify({
      type: 'omniview:plugin/theme-consent-mismatch',
      title: CANARY,
      status: 422,
      detail: CANARY,
    });
    act(() => {
      h.events.emit('plugin/update_error', { pluginID: 'alpha', error: held });
    });
    expect(toastsOf(notices)[0]?.record).toMatchObject({
      title: 'Automatic update held back',
      text: 'Alpha: Update held back: the new release adds plugin code. Choose it to review.',
    });
    expect(JSON.stringify(toastsOf(notices))).not.toContain(CANARY);
  });

  type Local = NonNullable<PluginsPageDeps['local']>;
  const hostAlone = (over: Partial<Local> = {}): Local => ({
    installFile: vi
      .fn<Local['installFile']>()
      .mockResolvedValue({ id: 'local-example', name: 'Local Example', version: '1.2.3' }),
    pickFolder: vi.fn<Local['pickFolder']>().mockResolvedValue(null),
    linkFolder: vi.fn<Local['linkFolder']>().mockResolvedValue(undefined),
    ...over,
  });
  const fromFile = async (): Promise<void> => {
    fireEvent.click(await screen.findByRole('button', { name: 'Add a plugin' }));
    fireEvent.click(
      await screen.findByRole('menuitem', { name: 'Install from file…', hidden: true }),
    );
  };

  it('leaves the choice of a package file and the question to the host, and says what was installed', async () => {
    const local = hostAlone();
    const { notices } = await mount([], { entries: [], local });
    await fromFile();
    await waitFor(() => {
      expect(toastsOf(notices)[0]?.record).toMatchObject({
        title: 'Local Example 1.2.3 is installed',
        severity: 'success',
      });
    });
    expect(local.installFile).toHaveBeenCalledExactlyOnceWith();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(local.pickFolder).not.toHaveBeenCalled();
  });

  it('says nothing where the person kept what an install from a file would have ended', async () => {
    const problem = {
      type: 'omniview:action/declined',
      title: 'Declined',
      status: 499,
      detail: 'The request was not approved.',
      code: 'DECLINED',
    };
    const installFile = vi
      .fn<Local['installFile']>()
      .mockRejectedValue(new Error(JSON.stringify(problem)));
    const { notices } = await mount([], { entries: [], local: hostAlone({ installFile }) });

    await fromFile();
    await flush();

    expect(installFile).toHaveBeenCalledOnce();
    expect(notices.store.getSnapshot().recent).toEqual([]);
  });

  it.each([
    [
      'a dialog the person cancelled',
      {
        type: 'omniview:cancelled',
        title: 'Cancelled',
        status: 499,
        detail: 'The operation was cancelled by the user.',
      },
      { severity: 'info', title: 'Nothing was added' },
    ],
    [
      'a file the host refuses',
      {
        type: 'omniview:validation',
        title: 'Not a plugin package',
        status: 422,
        detail: 'notes.txt is not a .tar.gz plugin package.',
      },
      {
        severity: 'error',
        title: 'Not a plugin package',
        text: 'notes.txt is not a .tar.gz plugin package.',
      },
    ],
    [
      'a file changed while the person was asked',
      {
        type: 'omniview:plugin/selection-changed',
        title: 'Local plugin selection changed',
        status: 409,
        detail: 'Review it again.',
      },
      {
        severity: 'error',
        title: 'Nothing was added',
        text: 'What you chose, or the installed plugin, changed while you were asked. Choose it again.',
      },
    ],
    [
      'a manifest the host cannot read',
      JSON.parse(manifestError) as Record<string, unknown>,
      {
        severity: 'error',
        title: manifestTitle,
        text: 'plugin.yaml: line 6 (at requires.connections[0].type). Nothing was installed.',
      },
    ],
    [
      'a package of an older plugin format',
      {
        type: 'omniview:validation',
        code: 'PLUGIN_BUILT_FOR_OLDER_OMNIVIEW',
        title: 'No version for Omniview 0.37 yet',
        status: 422,
        detail: 'invalid plugin.yaml: plugin.yaml: line 38: (at theme)',
      },
      {
        severity: 'error',
        title: 'No version for Omniview 0.37 yet',
        text: 'Nothing was installed.',
      },
    ],
  ])('words %s', async (_name, problem, record) => {
    const { notices } = await mount([], {
      entries: [],
      local: hostAlone({
        installFile: vi
          .fn<Local['installFile']>()
          .mockRejectedValue(new Error(JSON.stringify(problem))),
      }),
    });
    await fromFile();
    await waitFor(() => {
      expect(toastsOf(notices)[0]?.record).toMatchObject(record);
    });
  });

  it('says that it installs once the host has begun, then reads the list again and shows the new plugin', async () => {
    const answer = Promise.withResolvers<{
      readonly id: string;
      readonly name: string;
      readonly version: string;
    }>();
    const local = hostAlone({
      installFile: vi.fn<Local['installFile']>().mockReturnValue(answer.promise),
    });
    const { h } = await mount(four, { local });
    await fromFile();
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Add a plugin' })).toHaveAttribute(
        'aria-disabled',
        'true',
      );
    });
    // Until the person has answered the host there is nothing to say.
    expect(screen.queryByText(/^Installing /)).toBeNull();

    await act(async () => {
      h.events.emit('plugin/install_started', {
        id: 'local-example',
        name: 'Local Example',
        version: '1.2.3',
      });
      await settle();
    });
    expect(screen.getByText('Installing Local Example 1.2.3…')).toHaveRole('status');

    const reads = h.read.mock.calls.length;
    h.list.current = [
      ...four,
      inventoryEntry('local-example', { metadata: { name: 'Local Example' } }),
    ];
    await act(async () => {
      answer.resolve({ id: 'local-example', name: 'Local Example', version: '1.2.3' });
      await settle();
    });
    await waitFor(() => {
      expect(detail()).toHaveAccessibleName('Local Example');
    });
    expect(h.read.mock.calls.length).toBeGreaterThan(reads);
    expect(screen.queryByText(/^Installing /)).toBeNull();
  });

  it('keeps the Add button, unavailable, while the host has the question', async () => {
    const answer = Promise.withResolvers<{
      readonly id: string;
      readonly name: string;
      readonly version: string;
    }>();
    const local = hostAlone({
      installFile: vi.fn<Local['installFile']>().mockReturnValue(answer.promise),
    });
    await mount([], { entries: [], local });
    await fromFile();
    const add = screen.getByRole('button', { name: 'Add a plugin' });
    await waitFor(() => {
      expect(add).toHaveAttribute('aria-disabled', 'true');
    });
    fireEvent.click(add);
    expect(screen.queryByRole('menuitem', { name: 'Install from file…', hidden: true })).toBeNull();
    await act(async () => {
      answer.resolve({ id: 'local-example', name: 'Local Example', version: '1.2.3' });
      await settle();
    });
    await waitFor(() => {
      expect(add).not.toHaveAttribute('aria-disabled', 'true');
    });
  });

  it('shows a picked development folder before linking its one-use receipt', async () => {
    const local = hostAlone({
      pickFolder: vi
        .fn<Local['pickFolder']>()
        .mockResolvedValue({
          id: 'local-example',
          name: 'Local Example',
          version: '1.2.3',
          path: '/projects/folder',
          description: 'Source manifest description',
          token: 'receipt-folder',
        }),
    });
    const { user } = await mount([], { entries: [], local });
    fireEvent.click(await screen.findByRole('button', { name: 'Add a plugin' }));
    fireEvent.click(
      await screen.findByRole('menuitem', { name: 'Link a development folder…', hidden: true }),
    );
    const dialog = await screen.findByRole('dialog');
    expect(dialog).toHaveTextContent(/you trust/i);
    expect(dialog).toHaveTextContent('Unsigned (local)');
    expect(dialog).toHaveTextContent('local-example · 1.2.3');
    expect(dialog).toHaveTextContent('/projects/folder');
    expect(local.linkFolder).not.toHaveBeenCalled();
    await user.click(within(dialog).getByRole('button', { name: 'Link folder' }));
    expect(local.linkFolder).toHaveBeenCalledExactlyOnceWith('receipt-folder');
  });

  it('shows the linked plugin’s requested output after a rebuild', async () => {
    const rebuild = vi.fn<(id: string) => Promise<void>>().mockResolvedValue(undefined);
    const output = vi
      .fn<() => Promise<readonly string[]>>()
      .mockResolvedValue(['Compiling plugin']);
    const { h, user } = await mount([inventoryEntry('alpha', { devMode: true })], {
      development: {
        state: async () => ({
          managed: true,
          rebuildable: true,
          path: '/projects/alpha',
          build: 'ready',
          lastBuild: '',
        }),
        rebuild,
        output,
      },
    });
    await user.click(screen.getByRole('tab', { name: 'Status' }));
    await user.click(await screen.findByRole('button', { name: 'Rebuild' }));
    expect(rebuild).toHaveBeenCalledExactlyOnceWith('alpha');
    expect(output).not.toHaveBeenCalled();
    await user.click(screen.getByRole('button', { name: 'Show build output' }));
    expect(await screen.findByText('Compiling plugin')).toBeInTheDocument();
    output.mockResolvedValue(['External source change']);
    await act(async () => {
      h.events.emit('plugin/devserver/log', [{ pluginID: 'beta' }]);
      await settle();
    });
    expect(screen.queryByText('External source change')).not.toBeInTheDocument();
    const earlier = Promise.withResolvers<readonly string[]>();
    output.mockReturnValueOnce(earlier.promise);
    await act(async () => {
      h.events.emit('plugin/devserver/log', [{ pluginID: 'alpha' }]);
      await settle();
    });
    await waitFor(() => {
      expect(output).toHaveBeenCalledTimes(2);
    });
    await act(async () => {
      h.events.emit('plugin/devserver/log', [{ pluginID: 'alpha' }]);
      await settle();
    });
    expect(await screen.findByText('External source change')).toBeInTheDocument();
    await act(async () => {
      earlier.resolve(['Superseded build output']);
      await settle();
    });
    expect(screen.queryByText('Superseded build output')).not.toBeInTheDocument();
  });

  it('does not recommend or install an unknown platform package, and retries a later history page', async () => {
    const unknown = publishedRelease('3.0.0', { platform_available: null });
    const compatible = publishedRelease('1.0.0');
    const pages: number[] = [];
    const install = vi.fn<RegistryClient['install']>().mockResolvedValue(undefined);
    const { user } = await mount([], {
      entries: [],
      registry: registryFixture({
        catalog: async () => [catalogEntry('berry')],
        releases: async (_id, _channel, page) => {
          pages.push(page);
          if (page === 2 && pages.filter((seen) => seen === 2).length === 1) {
            throw new Error(CANARY);
          }

          return {
            versions: [page === 2 ? compatible : unknown],
            effectiveChannel: 'stable',
            more: page === 1,
          };
        },
        install,
      }),
    });
    await user.click(await screen.findByRole('radio', { name: 'Registry 1' }));
    expect(await screen.findByRole('button', { name: 'Install' })).toHaveAccessibleDescription(
      'The registry did not report a reviewable package for this platform.',
    );
    expect(pages).toEqual([0]);
    await user.click(screen.getByRole('tab', { name: 'Versions' }));
    const first = await screen.findByRole('row', { name: /3\.0\.0/ });
    await user.click(within(first).getByRole('button', { name: 'Install' }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Load older releases' }));
    await user.click(await screen.findByRole('button', { name: 'Retry loading older releases' }));
    const older = await screen.findByRole('row', { name: /1\.0\.0/ });
    expect(
      screen.queryByRole('button', { name: /(?:load|loading) older releases/i }),
    ).not.toBeInTheDocument();
    await user.click(within(older).getByRole('button', { name: 'Install' }));
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Install' }));
    expect(install).toHaveBeenCalledExactlyOnceWith('berry', compatible, false, undefined);
    expect(pages).toEqual([0, 1, 2, 2]);
  });

  it('stops requesting older history when the registry repeats a page', async () => {
    const pages: number[] = [];
    const published = Array.from({ length: 20 }, (_, index) =>
      publishedRelease(`1.0.${20 - index}`),
    );
    const { user } = await mount([], {
      entries: [],
      registry: registryFixture({
        catalog: async () => [catalogEntry('berry')],
        releases: async (_id, _channel, page) => {
          pages.push(page);
          return {
            versions: page === 0 ? published.slice(0, 8) : published,
            effectiveChannel: 'stable',
            more: true,
          };
        },
      }),
    });
    await user.click(await screen.findByRole('radio', { name: 'Registry 1' }));
    await user.click(screen.getByRole('tab', { name: 'Versions' }));
    await user.click(await screen.findByRole('button', { name: 'Load older releases' }));
    await waitFor(() => {
      expect(screen.queryByRole('button', { name: 'Load older releases' })).not.toBeInTheDocument();
    });
    expect(
      within(screen.getByRole('table', { name: 'Published versions' })).getAllByRole('row'),
    ).toHaveLength(21);
    expect(pages).toEqual([0, 1, 2]);
  });

  it.each(['Versions', 'chooser'] as const)(
    'offers release 21 in %s without an eager history read',
    async (view) => {
      const pages: number[] = [];
      const releases = Array.from({ length: 21 }, (_, index) =>
        publishedRelease(`1.0.${21 - index}`),
      );
      const { user } = await mount([], {
        entries: [],
        registry: registryFixture({
          catalog: async () => [catalogEntry('berry')],
          releases: async (_id, _channel, page) => {
            pages.push(page);
            const versions =
              page === 0 ? releases.slice(0, 8) : releases.slice((page - 1) * 20, page * 20);
            return { versions, effectiveChannel: 'stable', more: page < 2 };
          },
        }),
      });
      await user.click(await screen.findByRole('radio', { name: 'Registry 1' }));
      await screen.findByRole('button', { name: 'Install 1.0.21' });
      expect(pages).toEqual([0]);
      if (view === 'Versions') {
        await user.click(screen.getByRole('tab', { name: 'Versions' }));
      } else {
        await choose('Other versions…');
      }

      const scope = within(screen.getByRole(view === 'Versions' ? 'tabpanel' : 'dialog'));
      await user.click(await scope.findByRole('button', { name: 'Load older releases' }));
      expect(
        await scope.findByRole(view === 'Versions' ? 'row' : 'radio', { name: /^1\.0\.1(?:\s|$)/ }),
      ).toBeInTheDocument();
      expect(scope.queryByRole('button', { name: 'Load older releases' })).not.toBeInTheDocument();
      expect(pages).toEqual([0, 1, 2]);
    },
  );

  it('does not recommend stable when an eligible feature release could be on an older page', async () => {
    const feature = 'feature-onward';
    const stable = publishedRelease('3.0.0');
    const older = publishedRelease('2.0.0-feature-onward.1.0', { channel: feature });
    const pages: number[] = [];
    const { user } = await mount([], {
      entries: [],
      registry: registryFixture({
        catalog: async () => [catalogEntry('berry')],
        releases: async (_id, _channel, page) => {
          pages.push(page);
          return {
            versions: [page === 2 ? older : stable],
            effectiveChannel: feature,
            more: page < 2,
          };
        },
      }),
    });
    await user.click(await screen.findByRole('radio', { name: 'Registry 1' }));
    expect(await screen.findByRole('button', { name: 'Choose version' })).toBeInTheDocument();
    expect(pages).toEqual([0]);
    await user.click(screen.getByRole('tab', { name: 'Versions' }));
    await user.click(await screen.findByRole('button', { name: 'Load older releases' }));
    expect(
      within(await screen.findByRole('row', { name: /2\.0\.0-feature-onward/ })).getByRole(
        'button',
        { name: 'Install' },
      ),
    ).not.toHaveAttribute('aria-disabled', 'true');
    expect(pages).toEqual([0, 1, 2]);
  });

  it('says once, on the page, which version a plugin with none for this Omniview needs', async () => {
    const reason = 'Update Omniview to 9.0.0 or newer.';
    await mount([], {
      entries: [],
      registry: registryFixture({
        catalog: async () => [catalogEntry('berry')],
        releases: async () => ({
          versions: [
            publishedRelease('2.0.0', { compatible: false, compatibility_reason: reason }),
          ],
          effectiveChannel: 'stable',
          more: false,
        }),
      }),
    });
    const user = userEvent.setup();
    await user.click(await screen.findByRole('radio', { name: 'Registry 1' }));

    const install = await screen.findByRole('button', { name: 'Install' });
    const page = screen.getByRole('region', { name: 'Berry' });
    expect(within(page).getByRole('status')).toHaveTextContent(new RegExp(`^${reason}$`));
    expect(install).toHaveAccessibleDescription(reason);
  });

  it('offers nothing to press for a plugin whose releases are all of an older format, however many there are', async () => {
    const reason = 'No version for Omniview 0.37 yet';
    const why = 'Built for an older Omniview (minimum 0.36.0)';
    await mount([], {
      entries: [],
      registry: registryFixture({
        catalog: async () => [catalogEntry('berry')],
        releases: async () => ({
          versions: [
            publishedRelease('2.0.0', {
              compatible: false,
              compatibility_reason: why,
              no_version_yet: reason,
            }),
          ],
          effectiveChannel: 'stable',
          more: true,
        }),
      }),
    });
    const user = userEvent.setup();
    await user.click(await screen.findByRole('radio', { name: 'Registry 1' }));

    const page = await screen.findByRole('region', { name: 'Berry' });
    await within(page).findByText(reason);
    expect(within(page).queryByRole('button', { name: /Install|Choose version/ })).toBeNull();
    // The headline says what the host has; each version says why.
    expect(within(page).getByRole('status')).toHaveTextContent(new RegExp(`^${reason}$`));
    await user.click(screen.getByRole('tab', { name: 'Versions' }));
    expect((await within(screen.getByRole('tabpanel')).findAllByText(why)).length).toBeGreaterThan(
      0,
    );
  });

  it('offers no list of versions where every release of the whole history is grey', async () => {
    const reason = 'Update Omniview to 9.0.0 or newer.';
    const needs = (version: string) =>
      publishedRelease(version, { compatible: false, compatibility_reason: reason });
    await mount([], {
      entries: [],
      registry: registryFixture({
        catalog: async () => [catalogEntry('berry')],
        releases: async () => ({
          versions: [needs('2.0.0'), needs('1.0.0')],
          effectiveChannel: 'stable',
          more: false,
        }),
      }),
    });
    const user = userEvent.setup();
    await user.click(await screen.findByRole('radio', { name: 'Registry 1' }));

    const install = await screen.findByRole('button', { name: 'Install' });
    expect(install).toHaveAccessibleDescription(reason);
    expect(screen.queryByRole('button', { name: 'Choose version' })).toBeNull();
  });

  it('offers a late host-channel release on refresh but only follows it after installation is confirmed', async () => {
    const channel = 'feature-onward';
    const next = publishedRelease('2.0.1-feature-onward.4.1', { channel });
    const stable = publishedRelease('2.0.0');
    const install = vi.fn<RegistryClient['install']>().mockResolvedValue(undefined);
    const { user } = await mount([], {
      entries: [],
      registry: registryFixture({
        catalog: async () => [catalogEntry('berry')],
        releases: vi
          .fn<RegistryClient['releases']>()
          .mockResolvedValueOnce({ versions: [stable], effectiveChannel: channel, more: true })
          .mockResolvedValue({ versions: [stable, next], effectiveChannel: channel, more: true }),
        install,
      }),
    });
    await user.click(await screen.findByRole('radio', { name: 'Registry 1' }));
    await screen.findByRole('button', { name: 'Choose version' });
    await user.click(screen.getByRole('button', { name: 'Refresh the registry' }));
    const offer = await screen.findByRole('button', { name: `Install ${next.version}` });
    await user.click(offer);
    const review = screen.getByRole('dialog', { name: `Install Berry ${next.version}?` });
    expect(review).toHaveTextContent(`Release channel: ${channel}`);
    expect(review).toHaveTextContent(
      /automatically install newer compatible releases from feature-onward/i,
    );
    await user.click(within(review).getByRole('button', { name: 'Cancel' }));
    expect(install).not.toHaveBeenCalled();
    await user.click(offer);
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Install' }));
    expect(install).toHaveBeenCalledExactlyOnceWith('berry', next, false, undefined);
  });

  it('uses a stable fallback only after feature coverage is exhausted and preserves host channel follow', async () => {
    const stable = publishedRelease('3.0.0');
    const install = vi.fn<RegistryClient['install']>().mockResolvedValue(undefined);
    const { user } = await mount([], {
      entries: [],
      registry: registryFixture({
        catalog: async () => [catalogEntry('berry')],
        releases: async () => ({
          versions: [stable],
          effectiveChannel: 'feature-onward',
          more: false,
        }),
        install,
      }),
    });
    await user.click(await screen.findByRole('radio', { name: 'Registry 1' }));
    await user.click(await screen.findByRole('button', { name: 'Install 3.0.0' }));
    expect(screen.getByRole('dialog')).toHaveTextContent(
      /automatically install newer compatible releases from feature-onward/i,
    );
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Install' }));
    expect(install).toHaveBeenCalledExactlyOnceWith('berry', stable, false, undefined);
  });

  it('distinguishes choosing a stable pin in Versions from following the host by recommendation', async () => {
    const stable = publishedRelease('3.0.0');
    const install = vi.fn<RegistryClient['install']>().mockResolvedValue(undefined);
    const { user } = await mount([], {
      entries: [],
      registry: registryFixture({
        catalog: async () => [catalogEntry('berry')],
        releases: async () => ({
          versions: [stable],
          effectiveChannel: 'feature-onward',
          more: false,
        }),
        install,
      }),
    });
    await user.click(await screen.findByRole('radio', { name: 'Registry 1' }));
    await user.click(screen.getByRole('tab', { name: 'Versions' }));
    const choice = await screen.findByRole('row', { name: /3\.0\.0/ });
    await user.click(within(choice).getByRole('button', { name: 'Install' }));
    const dialog = screen.getByRole('dialog');
    expect(dialog).toHaveTextContent(/pinned to stable/i);
    expect(dialog).not.toHaveTextContent(/automatically install/i);
    expect(install).not.toHaveBeenCalled();
    await user.click(within(dialog).getByRole('button', { name: 'Install' }));
    expect(install).toHaveBeenCalledExactlyOnceWith('berry', stable, true, undefined);
  });

  it('keeps an explicit feature pin during a recommended stable fallback', async () => {
    const pin = 'feature-onward';
    const stable = publishedRelease('3.0.0');
    const install = vi.fn<RegistryClient['install']>().mockResolvedValue(undefined);
    const { user } = await mount([inventoryEntry('alpha', { releaseChannel: pin })], {
      registry: registryFixture({
        catalog: async () => [catalogEntry('alpha')],
        releases: async () => ({ versions: [stable], effectiveChannel: pin, more: false }),
        install,
      }),
    });
    await user.click(await screen.findByRole('button', { name: 'Update to 3.0.0 from Registry' }));
    expect(screen.getByRole('dialog')).not.toHaveTextContent(/automatically install/i);
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Update' }));
    expect(install).toHaveBeenCalledExactlyOnceWith('alpha', stable, false, {
      version: '1.0.0',
      channel: pin,
      revision: 'fixture-alpha',
    });
  });

  it('aborts the old header on selection and ignores its late response', async () => {
    const apple = Promise.withResolvers<ReleaseHistory>();
    const aborted = vi.fn();
    const { user } = await mount([], {
      entries: [],
      registry: registryFixture({
        catalog: async () => [catalogEntry('apple'), catalogEntry('berry')],
        releases: async (id, _channel, _page, signal) => {
          if (id === 'apple') {
            signal.addEventListener('abort', aborted, { once: true });
            return apple.promise;
          }

          return { versions: [publishedRelease('2.0.0')], effectiveChannel: 'stable' };
        },
      }),
    });
    await user.click(await screen.findByRole('radio', { name: 'Registry 2' }));
    await user.click(screen.getByRole('button', { name: /^Berry/ }));
    expect(await screen.findByRole('button', { name: 'Install 2.0.0' })).toBeInTheDocument();
    expect(aborted).toHaveBeenCalledTimes(1);
    await act(async () => {
      apple.resolve({ versions: [publishedRelease('99.0.0')], effectiveChannel: 'stable' });
      await settle();
    });
    expect(screen.queryByRole('button', { name: 'Install 99.0.0' })).not.toBeInTheDocument();
  });
});

describe('the actions', () => {
  it('reloads the plugin on screen through the host, and shows the work under way until the host answers', async () => {
    const { h, user } = await mount(four);
    const held = Promise.withResolvers<undefined>();
    h.actions.reload.mockReturnValueOnce(held.promise);

    await user.click(within(detail()).getByRole('button', { name: 'Reload' }));

    expect(h.actions.reload).toHaveBeenCalledTimes(1);
    expect(h.actions.reload).toHaveBeenCalledWith('alpha');
    expect(progress()).toHaveAccessibleName('Reloading Alpha');
    expect(within(detail()).queryByRole('button', { name: 'Reload' })).toBeNull();

    held.resolve(undefined);
    await flush();

    expect(progress()).toBeNull();
    expect(within(detail()).getByRole('button', { name: 'Reload' })).toBeInTheDocument();
  });

  it('disables the plugin on screen through the host, and shows the work under way until the host answers', async () => {
    const { h } = await mount(four);
    const held = Promise.withResolvers<undefined>();
    h.actions.setEnabled.mockReturnValueOnce(held.promise);

    await choose('Disable');

    expect(h.actions.setEnabled).toHaveBeenCalledTimes(1);
    expect(h.actions.setEnabled).toHaveBeenCalledWith('alpha', false);
    expect(progress()).toHaveAccessibleName('Disabling Alpha');

    held.resolve(undefined);
    await flush();

    expect(progress()).toBeNull();
  });

  it('enables a plugin that is turned off in two host calls: it is turned on, and then started', async () => {
    const { h, user } = await mount(four);
    await user.click(rowOf('Beta'));
    const turnedOn = Promise.withResolvers<undefined>();
    h.actions.setEnabled.mockReturnValueOnce(turnedOn.promise);

    await user.click(within(detail()).getByRole('button', { name: 'Enable' }));

    expect(h.actions.setEnabled).toHaveBeenCalledWith('beta', true);
    expect(progress()).toHaveAccessibleName('Enabling Beta');
    expect(h.actions.reload).not.toHaveBeenCalled();

    turnedOn.resolve(undefined);
    await flush();

    expect(h.actions.reload).toHaveBeenCalledTimes(1);
    expect(h.actions.reload).toHaveBeenCalledWith('beta');
  });
});

describe('a failed action', () => {
  it.each([
    [
      "an error that is not the host's envelope",
      new Error(CANARY),
      "The host couldn't finish it. Try again.",
    ],
    [
      "an error of the host's class load-failed",
      wails('omniview:plugin/load-failed', CANARY),
      "The host couldn't stop it or start it.",
    ],
  ])(
    'is a sticky error notice of the host with a Retry, in words chosen by the class of the error and nothing of its text: %s',
    async (_name, error, sentence) => {
      const { h, notices, user } = await mount(four);
      h.actions.reload.mockRejectedValueOnce(error);

      await user.click(within(detail()).getByRole('button', { name: 'Reload' }));
      await flush();

      const [toast] = toastsOf(notices);
      expect(toastsOf(notices)).toHaveLength(1);
      expect(toast?.sticky).toBe(true);
      expect(toast?.record).toMatchObject({
        severity: 'error',
        title: "Couldn't reload Alpha",
        text: sentence,
        source: 'host',
        initiator: 'user',
      });
      expect(toast?.record?.actions.map((action) => action.label)).toEqual(['Retry']);
      expect(JSON.stringify(notices.store.getSnapshot())).not.toContain('canary');
      expect(document.body.textContent).not.toContain('canary');
      expect(document.body.textContent).not.toContain('/opt/zeta');
      // The work is over: the page is not left saying it is reloading.
      expect(progress()).toBeNull();
    },
  );

  it("asks the host again when the notice's Retry is pressed", async () => {
    const { h, notices, user } = await mount(four);
    h.actions.reload.mockRejectedValueOnce(new Error(CANARY));
    await user.click(within(detail()).getByRole('button', { name: 'Reload' }));
    await flush();
    const id = toastsOf(notices)[0]?.record?.id ?? '';
    expect(h.actions.reload).toHaveBeenCalledTimes(1);

    act(() => {
      notices.store.run(id, 'again');
    });
    await flush();

    expect(h.actions.reload).toHaveBeenCalledTimes(2);
    expect(h.actions.reload).toHaveBeenLastCalledWith('alpha');
  });

  it('is told for a failed Disable too, and its Retry disables again', async () => {
    const { h, notices } = await mount(four);
    h.actions.setEnabled.mockRejectedValueOnce(new Error(CANARY));

    await choose('Disable');

    expect(toastsOf(notices)[0]?.record).toMatchObject({
      severity: 'error',
      title: "Couldn't disable Alpha",
    });
    act(() => {
      notices.store.run(toastsOf(notices)[0]?.record?.id ?? '', 'again');
    });
    await flush();

    expect(h.actions.setEnabled).toHaveBeenCalledTimes(2);
    expect(h.actions.setEnabled).toHaveBeenLastCalledWith('alpha', false);
    expect(document.body.textContent).not.toContain('canary');
  });

  it('is told for a cancelled call as nothing: the person asked for it', async () => {
    const { h, notices, user } = await mount(four);
    h.actions.reload.mockRejectedValueOnce(wails('omniview:cancelled', CANARY));

    await user.click(within(detail()).getByRole('button', { name: 'Reload' }));
    await flush();

    expect(toastsOf(notices)).toEqual([]);
  });
});

describe('Uninstall', () => {
  const dialog = (): HTMLElement => screen.getByRole('dialog', { hidden: true });

  it("opens a confirm that is a native dialog, with the focus on Cancel and the host's call not made", async () => {
    const { h } = await mount(four);

    await choose('Uninstall…');

    expect(dialog().tagName).toBe('DIALOG');
    expect(dialog()).toHaveAttribute('open');
    expect(dialog()).toHaveAccessibleName('Uninstall Alpha?');
    expect(within(dialog()).getByRole('button', { name: 'Cancel', hidden: true })).toHaveFocus();
    expect(h.actions.uninstall).not.toHaveBeenCalled();
  });

  it("closes on Escape (the dialog's cancel event) and gives the focus back to the control that opened it, and calls nothing", async () => {
    const { h } = await mount(four);
    const more = within(detail()).getByRole('button', { name: /^More actions for/ });
    more.focus();

    await choose('Uninstall…');
    const event = new Event('cancel', { cancelable: true });
    act(() => {
      dialog().dispatchEvent(event);
    });
    await flush();

    expect(event.defaultPrevented).toBe(true);
    expect(screen.queryByRole('dialog', { hidden: true })).toBeNull();
    expect(document.activeElement).toBe(more);
    expect(h.actions.uninstall).not.toHaveBeenCalled();
  });

  it('does nothing when Cancel is pressed: the dialog goes and the plugin stays', async () => {
    const { h, user } = await mount(four);
    await choose('Uninstall…');

    await user.click(within(dialog()).getByRole('button', { name: 'Cancel', hidden: true }));

    expect(screen.queryByRole('dialog', { hidden: true })).toBeNull();
    expect(h.actions.uninstall).not.toHaveBeenCalled();
    expect(names()).toContain('Alpha');
  });

  it('calls the host once when it is confirmed, shows the work under way, and keeps the row until the host says the plugin is unloaded', async () => {
    const { h, user } = await mount(four);
    const held = Promise.withResolvers<undefined>();
    h.actions.uninstall.mockReturnValueOnce(held.promise);
    await choose('Uninstall…');

    await user.click(within(dialog()).getByRole('button', { name: 'Uninstall', hidden: true }));

    expect(screen.queryByRole('dialog', { hidden: true })).toBeNull();
    expect(h.actions.uninstall).toHaveBeenCalledTimes(1);
    expect(h.actions.uninstall).toHaveBeenCalledWith('alpha');
    expect(progress()).toHaveAccessibleName('Uninstalling Alpha');

    // The call came back with success, and the inventory still lists the plugin: what takes it out of the list is the host's event, not the call.
    held.resolve(undefined);
    await flush();
    expect(h.actions.uninstall).toHaveBeenCalledTimes(1);
    expect(names()).toContain('Alpha');

    act(() => {
      h.events.emit('plugin/unloaded', { pluginID: 'alpha', cause: 'uninstalled' });
    });
    await flush();

    expect(names()).toEqual(['Beta', 'Delta', 'Gamma']);
    expect(detail()).toHaveAccessibleName('Beta');
  });

  it('leaves the row in the list when the plugin was unloaded for another cause', async () => {
    const { h } = await mount(four);

    act(() => {
      h.events.emit('plugin/unloaded', { pluginID: 'alpha', cause: 'crashed' });
    });
    await flush();

    expect(names()).toEqual(['Alpha', 'Beta', 'Delta', 'Gamma']);
  });

  it('names a plugin that is linked from a source folder Unlink, in the menu, the title and the button', async () => {
    const { h, user } = await mount(
      [inventoryEntry('zeta', { devMode: true }), inventoryEntry('beta')],
      { entries: [] },
    );
    expect(detail()).toHaveAccessibleName('Beta');
    await user.click(rowOf('Zeta'));

    await choose('Unlink…');

    expect(dialog()).toHaveAccessibleName('Unlink Zeta?');
    const confirm = within(dialog()).getByRole('button', { name: 'Unlink', hidden: true });
    expect(within(dialog()).queryByRole('button', { name: 'Uninstall', hidden: true })).toBeNull();
    await user.click(confirm);
    expect(h.actions.uninstall).toHaveBeenCalledWith('zeta');
  });

  it.each([
    [[], 'No tabs of Alpha are open.'],
    [['widgets', 'gadgets'], '2 open tabs of Alpha will stay open and say it is not installed.'],
  ])('says how many tabs of the plugin are open in the window: %j', async (open, sentence) => {
    await mount(four, { open });

    await choose('Uninstall…');

    const section = within(dialog()).getByRole('heading', {
      name: 'Open tabs',
      hidden: true,
    }).parentElement;
    expect(section).toHaveTextContent(sentence);
  });

  it('counts the tabs of the other windows too', async () => {
    const elsewhere = async () =>
      Promise.resolve([
        { plugin: 'alpha', contribution: 'items', params: {} },
        { plugin: 'beta', contribution: 'items', params: {} },
      ]);
    await mount(four, { open: ['widgets', 'gadgets'], elsewhere });

    await choose('Uninstall…');

    await waitFor(() => {
      expect(
        within(dialog()).getByRole('heading', { name: 'Open tabs', hidden: true }).parentElement,
      ).toHaveTextContent('3 open tabs of Alpha will stay open and say it is not installed.');
    });
  });

  it.each([
    [
      'names what runs in the plugin and ends with it',
      async () => Promise.resolve('1 terminal'),
      'This ends 1 terminal.',
    ],
    [
      'says that something may end where the host does not answer',
      async () => Promise.reject(new Error('gone')),
      'Omniview has not been able to say what runs in it.',
    ],
  ])('%s', async (_, answer, sentence) => {
    const ends = vi.fn<NonNullable<PluginsPageDeps['ends']>>(answer);
    await mount(four, { ends });

    await choose('Uninstall…');

    await waitFor(() => {
      expect(
        within(dialog()).getByRole('heading', { name: 'Running now', hidden: true }).parentElement,
      ).toHaveTextContent(sentence);
    });
    expect(ends).toHaveBeenCalledExactlyOnceWith('alpha');
  });
});

describe('a plugin held back on an installation that was cut off', () => {
  /** The page over `plugins`, with what it reads on first use read. */
  const opened = async (plugins: readonly InventoryEntry[], options?: Options) => {
    const mounted = await mount(plugins, options);
    await act(async () => vi.dynamicImportSettled());

    return mounted;
  };

  const held = [inventoryEntry('alpha', { phase: 'Failed', interrupted: 'restore' })];

  it('offers to put the old version back, and asks the host for it', async () => {
    const { h, user } = await opened(held);

    const putBack = await within(detail()).findByRole('button', { name: 'Put back' });
    expect(within(detail()).queryByRole('button', { name: 'Retry' })).toBeNull();
    await user.click(putBack);
    await flush();

    expect(h.actions.resolve).toHaveBeenCalledExactlyOnceWith('alpha', true);
  });

  it('removes it after a confirm that says its files are kept', async () => {
    const { h, user } = await opened(held);

    await user.click(await within(detail()).findByRole('button', { name: 'Remove…' }));
    const dialog = screen.getByRole('dialog', { hidden: true });
    expect(dialog).toHaveAccessibleName('Remove Alpha?');
    expect(dialog).toHaveTextContent('Its files and data are not deleted');
    await user.click(within(dialog).getByRole('button', { name: 'Remove', hidden: true }));
    await flush();

    expect(h.actions.resolve).toHaveBeenCalledExactlyOnceWith('alpha', false);
    expect(h.actions.uninstall).not.toHaveBeenCalled();
  });

  it('offers only removal where the old version is not there', async () => {
    await opened([inventoryEntry('alpha', { phase: 'Failed', interrupted: 'remove' })]);

    expect(await within(detail()).findByRole('button', { name: 'Remove…' })).toBeVisible();
    expect(within(detail()).queryByRole('button', { name: 'Put back' })).toBeNull();
  });

  it('says that nothing was moved where a process of it may still run', async () => {
    await opened([
      inventoryEntry('alpha', {
        phase: 'Failed',
        interrupted: 'restore',
        interruptedProcess: { pid: 4242, path: '/profile/plugins/alpha/bin/plugin' },
      }),
    ]);

    expect(detail()).toHaveTextContent(
      'Process 4242 (/profile/plugins/alpha/bin/plugin) from before may still be running, so nothing was moved. Quit that process or restart the computer; Omniview finishes this when it starts after that.',
    );
  });

  it('says so without naming a process where the host could not read which', async () => {
    await opened([
      inventoryEntry('alpha', { phase: 'Failed', interrupted: 'restore', interruptedProcess: {} }),
    ]);

    expect(detail()).toHaveTextContent(
      'A process of it from before may still be running, so nothing was moved.',
    );
  });

  it('says before removing it that its credentials are erased', async () => {
    const { user } = await opened(held);

    await user.click(await within(detail()).findByRole('button', { name: 'Remove…' }));

    const dialog = screen.getByRole('dialog', { hidden: true });
    expect(dialog).toHaveTextContent(
      "The credentials it saved are erased and can't come back. Its connection profiles stay in the kept folder until you delete it.",
    );
    expect(dialog).not.toHaveTextContent(
      'connection profiles and the credentials it saved are erased',
    );
  });

  it("keeps the focus in the plugin's header once the old version is put back", async () => {
    const { h, user } = await opened(held);
    const resolved = Promise.withResolvers<undefined>();
    h.actions.resolve.mockReturnValueOnce(resolved.promise);
    const read = Promise.withResolvers<readonly InventoryEntry[]>();

    await user.click(await within(detail()).findByRole('button', { name: 'Put back' }));
    h.read.mockReturnValueOnce(read.promise);
    resolved.resolve(undefined);
    await flush();
    read.resolve([inventoryEntry('alpha')]);
    await flush();

    expect(within(detail()).queryByRole('button', { name: 'Put back' })).toBeNull();
    expect(document.activeElement?.closest('[data-pl-part="head"]')).not.toBeNull();
  });

  it('keeps the focus at the actions when the removal fails and there is nothing left to put back', async () => {
    const { h, user } = await opened(held);
    const resolved = Promise.withResolvers<undefined>();
    h.actions.resolve.mockReturnValueOnce(resolved.promise);
    const read = Promise.withResolvers<readonly InventoryEntry[]>();

    await user.click(await within(detail()).findByRole('button', { name: 'Remove…' }));
    await user.click(
      within(screen.getByRole('dialog', { hidden: true })).getByRole('button', {
        name: 'Remove',
        hidden: true,
      }),
    );
    await flush();
    h.read.mockReturnValueOnce(read.promise);
    resolved.reject(new Error('the files could not be moved'));
    await flush();
    // The host's removal is under way and no longer offers the version before.
    read.resolve([inventoryEntry('alpha', { phase: 'Failed', interrupted: 'remove' })]);
    await flush();

    expect(within(detail()).queryByRole('button', { name: 'Put back' })).toBeNull();
    expect(document.activeElement?.closest('[data-pl-part="held-actions"]')).not.toBeNull();
  });
});

describe('the files a recovery kept', () => {
  const opened = async (options: Options) => {
    const mounted = await mount(four, options);
    await flush();
    await act(async () => vi.dynamicImportSettled());

    return mounted;
  };

  const files = [
    { pluginID: 'alpha', folders: ['/profile/plugins/.kept-alpha-AAAA'] },
    { pluginID: 'gone', name: 'Gone Plugin', folders: ['/profile/plugins/.kept-gone-BBBB'] },
  ];
  const keptFiles = () => ({
    read: vi.fn<NonNullable<PluginsPageDeps['kept']>['read']>().mockResolvedValue(files),
    remove: vi.fn<NonNullable<PluginsPageDeps['kept']>['remove']>().mockResolvedValue(undefined),
  });

  it('says where they are, and deletes them once the person says so', async () => {
    const kept = keptFiles();
    const { user } = await opened({ kept });

    expect(await screen.findByText('/profile/plugins/.kept-gone-BBBB')).toBeVisible();
    await user.click(
      screen.getByRole('button', { name: 'Delete the files kept for Gone Plugin…' }),
    );
    expect(kept.remove).not.toHaveBeenCalled();
    kept.read.mockResolvedValue(files.slice(0, 1));
    await user.click(
      within(screen.getByRole('dialog', { hidden: true })).getByRole('button', {
        name: 'Delete',
        hidden: true,
      }),
    );
    await flush();

    expect(kept.remove).toHaveBeenCalledExactlyOnceWith('gone');
    await waitFor(() => {
      expect(screen.queryByText('/profile/plugins/.kept-gone-BBBB')).toBeNull();
    });
    expect(screen.getByText('/profile/plugins/.kept-alpha-AAAA')).toBeVisible();
    expect(document.activeElement?.closest('[data-pl-part="row"]')).not.toBeNull();
  });

  it('are named by the uninstall of their plugin, which deletes them', async () => {
    await opened({ kept: keptFiles() });
    await screen.findByText('/profile/plugins/.kept-alpha-AAAA');

    await choose('Uninstall…');

    expect(screen.getByRole('dialog', { hidden: true })).toHaveTextContent(
      'The files kept for it after an interrupted install are deleted too: /profile/plugins/.kept-alpha-AAAA',
    );
    expect(screen.getByRole('dialog', { hidden: true })).not.toHaveTextContent('.kept-gone');
  });

  it('are not said to be deleted where the uninstall under way leaves them', async () => {
    const kept = keptFiles();
    kept.read.mockResolvedValue([
      {
        pluginID: 'alpha',
        folders: ['/profile/plugins/.kept-alpha-AAAA', '/profile/plugins/.kept-alpha-STAY'],
        stays: ['/profile/plugins/.kept-alpha-STAY'],
      },
    ]);
    await opened({ kept });
    await screen.findByText('/profile/plugins/.kept-alpha-STAY');

    await choose('Uninstall…');

    expect(screen.getByRole('dialog', { hidden: true })).toHaveTextContent(
      'are deleted too: /profile/plugins/.kept-alpha-AAAA',
    );
    expect(screen.getByRole('dialog', { hidden: true })).not.toHaveTextContent('.kept-alpha-STAY');
  });

  it.each([
    ['has not answered', async () => Promise.race<never>([])],
    ['failed to answer', async () => Promise.reject(new Error('unreadable'))],
  ])('may be there, the uninstall says, while the host %s what was kept', async (_, read) => {
    const kept = keptFiles();
    kept.read.mockImplementation(read);
    await opened({ kept });

    await choose('Uninstall…');

    expect(screen.getByRole('dialog', { hidden: true })).toHaveTextContent(
      'Any that are kept for it are deleted too.',
    );
  });

  it('may be there, the uninstall says, once a later read fails, whatever was read before', async () => {
    const kept = keptFiles();
    kept.read.mockResolvedValueOnce([]).mockRejectedValue(new Error('unreadable'));
    await opened({ kept });

    await choose('Uninstall…');

    await waitFor(() => {
      expect(screen.getByRole('dialog', { hidden: true })).toHaveTextContent(
        'Any that are kept for it are deleted too.',
      );
    });
  });
});

describe("the window's Retry", () => {
  it('is the one current when a retry runs, not the one the page was drawn with', async () => {
    const { h, show, onRetry, user } = await mount(four, { entries: [ALPHA_ENTRY, GAMMA_ENTRY] });
    await user.click(rowOf('Gamma'));
    const newer = vi.fn<(id: string) => void>();

    show(newer);
    await user.click(within(detail()).getByRole('button', { name: 'Retry' }));

    expect(newer).toHaveBeenCalledTimes(1);
    expect(newer).toHaveBeenCalledWith('gamma');
    expect(onRetry).not.toHaveBeenCalled();
    // The window's Retry is the whole retry: the page asks the host for nothing itself.
    expect(h.actions.reload).not.toHaveBeenCalled();
  });
});

describe('what the page listens to', () => {
  it("attaches its listeners to the host and to the window's plugins when it is mounted, and releases every one when it is unmounted", async () => {
    const { h, unmount, listening } = await mount(four);

    expect(h.events.held()).toBeGreaterThan(0);
    expect(h.events.names()).toEqual(
      expect.arrayContaining([
        'plugin/state_change',
        'plugin/unloaded',
        'plugin/enablement_changed',
      ]),
    );
    expect(listening()).toBe(1);

    unmount();

    expect(h.events.held()).toBe(0);
    expect(listening()).toBe(0);
  });

  it('releases them while the page is hidden, and reads the inventory again when it is shown, for what was said while nobody listened', async () => {
    const { h, show, onRetry, listening } = await mount(four);
    const reads = h.read.mock.calls.length;
    const attached = h.events.held();

    show(onRetry, false);
    await flush();
    expect(h.events.held()).toBe(0);
    expect(listening()).toBe(0);

    // The host installs a plugin while the page is hidden: it said so to nobody.
    h.list.current = [...four, inventoryEntry('epsilon')];
    h.events.emit('plugin/inventory_changed');
    await flush();
    expect(h.read).toHaveBeenCalledTimes(reads);
    expect(names()).toEqual([]);

    show(onRetry, true);
    await flush();

    expect(h.read).toHaveBeenCalledTimes(reads + 1);
    expect(h.events.held()).toBe(attached);
    expect(listening()).toBe(1);
    expect(names()).toEqual(['Alpha', 'Beta', 'Delta', 'Epsilon', 'Gamma']);
  });
});

describe('what a change costs', () => {
  const many = Array.from({ length: 200 }, (_, index) =>
    inventoryEntry(`p${String(index).padStart(3, '0')}`),
  );

  it('draws 200 plugins, the list and the detail, in one commit with settled inventory and catalog', async () => {
    const onRender = vi.fn();

    await mount(many, { entries: [], seeded: true, cachedCatalog: [], onRender });

    expect(rows()).toHaveLength(200);
    expect(detail()).toHaveAccessibleName('P000');
    expect(onRender).toHaveBeenCalledTimes(1);
    expect(onRender.mock.calls[0]?.[1]).toBe('mount');
  });

  it('draws the settled inventory while a cold catalog is pending, and only the catalog controls change on its answer', async () => {
    const onRender = vi.fn<ProfilerOnRenderCallback>();
    const { promise, resolve } =
      Promise.withResolvers<Awaited<ReturnType<RegistryClient['catalog']>>>();
    const catalog = vi.fn<RegistryClient['catalog']>(async () => promise);
    const { h } = await mount(many, {
      entries: [],
      seeded: true,
      onRender,
      registry: registryFixture({ catalog }),
    });

    expect(catalog).toHaveBeenCalledTimes(1);
    expect(rows()).toHaveLength(200);
    expect(detail()).toHaveAccessibleName('P000');
    expect(screen.getByRole('radio', { name: 'Registry' })).toBeInTheDocument();
    expect(onRender.mock.calls.map(([, phase]) => phase)).toEqual(['mount']);
    const inventoryReads = h.read.mock.calls.length;

    resolve([catalogEntry('external')]);
    expect(await screen.findByRole('radio', { name: 'Registry 1' })).toBeInTheDocument();
    expect(onRender.mock.calls.map(([, phase]) => phase)).toEqual(['mount', 'update']);
    expect(h.read).toHaveBeenCalledTimes(inventoryReads);
    expect(rows()).toHaveLength(200);
    expect(detail()).toHaveAccessibleName('P000');
  });

  it('renders the row of the plugin one state change is about, and neither the list nor another row', async () => {
    const { h } = await mount(many, { entries: [], seeded: true, cachedCatalog: [] });
    reads.list = 0;
    reads.rows.clear();

    act(() => {
      h.events.emit('plugin/state_change', { pluginID: 'p042', from: 'Running', to: 'Degraded' });
    });

    expect(rowOf('P042')).toHaveAttribute('data-pl-state', 'degraded');
    expect([...reads.rows.keys()]).toEqual(['p042']);
    expect(reads.rows.get('p042')).toBe(1);
    expect(reads.list).toBe(0);
  });
});
