import { timeText } from '@omniviewdev/kit';
import type { ReactNode } from 'react';
import { MenuHost, timeText } from '@omniviewdev/kit';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent, { type UserEvent } from '@testing-library/user-event';
import { beforeAll, describe, expect, it, vi } from 'vitest';
import { createTabsStore } from '../../shell';
import { createContributions } from '../../plugins/host/context/contributions';
import { registerHostPage } from '../hostPages';
import { openExternal } from '../openExternal';
import { Published } from '../../plugins/host/context/published';
import { makeNotices, manualClock } from '../core/notices/testing';
import { NoticesProvider } from '../notices/context';
import { createNoticesAnnouncer } from '../notices/host';
import {
  REGISTRIES_CHANGED,
  type ConfiguredRegistry,
  type RegistryDirectory,
  type SharedRegistry,
} from '../registryDirectory';
import { loadMarkdown } from '../../testing/markdown';
import type { CatalogPlugin, Release } from './core/catalog';
import {
  catalogEntry,
  harness,
  inventoryEntry,
  publishedRelease,
  registryFixture,
  settle,
} from './core/testing';
import type { InventoryEntry } from './core/types';
import { createPluginsPage, PLUGINS_ROUTE } from './PluginsPage';
import { watchRegistryCache } from './registry';
import { ExtensionFactsContext } from './extensionFacts';

/** The page without the plugin host: it says it has no extension authority. */
function Hostless({ children }: { readonly children: ReactNode }) {
  return (
    <ExtensionFactsContext.Provider value={null}>
      <MenuHost>{children}</MenuHost>
    </ExtensionFactsContext.Provider>
  );
}

vi.mock('../openExternal', () => ({ openExternal: vi.fn(async () => undefined) }));

const PUBLIC: ConfiguredRegistry = {
  id: 'registry',
  name: 'Omniview',
  url: 'https://mkt.example',
  publicKey: '',
  hasToken: false,
  builtin: true,
  source: 'public',
};
const SHARED: ConfiguredRegistry = {
  id: 'shared',
  name: 'Shared with you',
  url: 'https://mkt.example/v1/shared',
  publicKey: '',
  hasToken: true,
  builtin: false,
  source: 'shared-1',
};
const SIGNED_OUT: SharedRegistry = {
  registry: null,
  username: '',
  signIn: null,
  unavailable: '',
  message: '',
};
const SIGNED_IN: SharedRegistry = { ...SIGNED_OUT, registry: SHARED, username: 'priya-n' };
const CODE = {
  code: 'WDJB-MJHT',
  url: 'https://mkt.example/device?code=WDJB-MJHT',
  expiresAt: '2099-01-01T00:00:00Z',
};

const aws = (patch: Partial<CatalogPlugin> = {}): CatalogPlugin =>
  catalogEntry('aws', {
    name: 'AWS',
    publisher_name: 'Omniview',
    latest_version: '0.4.0-beta.8',
    shared: true,
    group_names: ['Design partners'],
    offered_until: '2027-03-12T00:00:00Z',
    ...patch,
  });

type World = {
  state: SharedRegistry;
  plugins: readonly CatalogPlugin[];
  signInRequired: boolean;
  failure: Error | undefined;
  releases: readonly Release[];
};

const installedAws = (version = '0.4.0-beta.7'): InventoryEntry =>
  inventoryEntry('aws', {
    archiveProvenance: {
      kind: 'registry',
      registryID: 'shared',
      registryName: SHARED.name,
      registryURL: SHARED.url,
    },
    metadata: { name: 'AWS', version },
  });

async function mount(patch: Partial<World> = {}, installed: readonly InventoryEntry[] = []) {
  const world: World = {
    state: SIGNED_IN,
    plugins: [aws()],
    signInRequired: false,
    failure: undefined,
    releases: [
      publishedRelease('0.4.0-beta.8', { test_notes: 'Sign in with SSO.\nTry two regions.' }),
      publishedRelease('0.4.0-beta.7'),
    ],
    ...patch,
  };
  const h = harness(installed);
  const install = vi.fn(async () => undefined);
  const source = {
    start: vi.fn(async () => {
      world.state = { ...world.state, signIn: CODE, message: '' };
      h.events.emit(REGISTRIES_CHANGED, null);
      return CODE;
    }),
    cancel: vi.fn(async () => {
      world.state = { ...world.state, signIn: null };
      h.events.emit(REGISTRIES_CHANGED, null);
    }),
    signOut: vi.fn(async () => {
      world.state = SIGNED_OUT;
      h.events.emit(REGISTRIES_CHANGED, null);
    }),
  };
  const everyone = registryFixture({ install, catalog: async () => [catalogEntry('flux')] });
  const definition = createPluginsPage({
    read: h.read,
    actions: h.actions,
    registry: everyone,
    events: h.events.source,
    registries: {
      list: async (): Promise<RegistryDirectory> => ({
        registries: [PUBLIC],
        canStoreTokens: true,
        shared: world.state,
      }),
      client: (registry) => ({ ...everyone, registry }),
    },
    shared: { ...source, client: (registry) => registryFixtureOf(registry, world) },
  });
  registerHostPage(definition);
  let counter = 0;
  const tabs = createTabsStore({
    contributions: createContributions({ plugins: h.entries, frames: new Published() }),
    newId: () => `t${String((counter += 1))}`,
  });
  const opened = tabs.open(
    {
      route:
        installed.length === 0
          ? { ...PLUGINS_ROUTE, params: { source: 'registry' } }
          : PLUGINS_ROUTE,
    },
    { how: 'new' },
  );
  if (opened.status !== 'done') {
    throw new Error('the page did not open');
  }

  const client = new QueryClient();
  watchRegistryCache(client, h.events.source);
  render(
    <QueryClientProvider client={client}>
      <NoticesProvider
        notices={{
          store: makeNotices({}, manualClock()).store,
          announcer: createNoticesAnnouncer(),
        }}
      >
        <definition.Page
          tabs={tabs}
          tabId={opened.id}
          plugins={h.entries}
          onRetry={() => undefined}
          openPlugin={() => undefined}
        />
      </NoticesProvider>
    </QueryClientProvider>,
    { wrapper: Hostless },
  );
  await act(settle);
  if (installed.length === 0) {
    await waitFor(account);
  }

  const change = async (next: Partial<World>) => {
    Object.assign(world, next);
    await act(async () => {
      h.events.emit(REGISTRIES_CHANGED, null);
      await settle();
    });
  };

  return { world, source, install, change, client, user: userEvent.setup() };
}

function registryFixtureOf(registry: ConfiguredRegistry, world: World) {
  return {
    ...registryFixture({
      registry,
      releases: async () => ({
        versions: world.releases,
        effectiveChannel: 'stable',
        more: false,
        prereleases: true,
      }),
    }),
    listing: async () => {
      if (world.failure !== undefined) {
        throw world.failure;
      }

      return { plugins: world.plugins, signInRequired: world.signInRequired };
    },
  };
}

const account = (): HTMLElement => {
  const lane = document.querySelector<HTMLElement>('[data-pl-part="shared-account"]');
  if (lane === null) {
    throw new Error('the account is not drawn');
  }

  return lane;
};

const chooseAws = async (user: UserEvent) => {
  await user.click(
    within(await screen.findByRole('group', { name: 'Shared with you' })).getByRole('button', {
      name: /AWS/u,
    }),
  );
};

const notice = () => document.querySelector('[data-pl-part="shared-notice"]');

beforeAll(loadMarkdown);
beforeAll(() => {
  // jsdom has no `showModal` or `close`: stand-ins that set and remove the attribute, as the markup would.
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

describe('plugins shared with the person', () => {
  it("are listed above everyone's, found by the one search, and offer their prerelease", async () => {
    const { user } = await mount();
    const own = await screen.findByRole('group', { name: 'Shared with you' });
    expect(within(own).getByRole('button', { name: /AWS/u })).toHaveTextContent(
      'Private, from Omniview',
    );
    expect(
      within(screen.getByRole('group', { name: 'Everyone' })).getByRole('button', {
        name: /Flux/u,
      }),
    ).toBeVisible();
    expect(own).not.toHaveTextContent('downloads');
    await chooseAws(user);
    expect(await screen.findByRole('button', { name: 'Install 0.4.0-beta.8' })).toBeEnabled();
    expect(notice()).toHaveTextContent('Shared with you through Design partners');
    expect(screen.queryByText('Not installed')).toBeNull();
    expect(notice()).toHaveTextContent(
      `This build is offered until ${timeText(Date.UTC(2027, 2, 12), 'date')}. A copy you install keeps working after that.`,
    );
    expect(screen.getByRole('region', { name: 'What to test' })).toHaveTextContent(
      'Try two regions.',
    );
    expect(screen.queryByRole('tab', { name: /Reviews/u })).toBeNull();

    await user.type(screen.getByRole('searchbox'), 'flux');
    await waitFor(() => {
      expect(screen.queryByRole('group', { name: 'Shared with you' })).toBeNull();
    });
    expect(screen.getByRole('group', { name: 'Everyone' })).toBeVisible();
  });

  it('install through the usual confirmation, from the registry that shares them', async () => {
    const { user, install } = await mount();
    await chooseAws(user);
    await user.click(await screen.findByRole('button', { name: 'Install 0.4.0-beta.8' }));
    const dialog = await screen.findByRole('dialog');
    expect(dialog).toHaveTextContent('Registry: Shared with you');
    expect(dialog).not.toHaveTextContent('Release channel');
    await user.click(within(dialog).getByRole('button', { name: 'Install' }));
    expect(install).toHaveBeenCalledWith(
      'aws',
      expect.objectContaining({ version: '0.4.0-beta.8' }),
      false,
      undefined,
    );
  });

  it.each([
    ['no_build', 'No current build is offered', 'Ask Omniview for a new one.'],
    ['omniview_too_old', 'Update Omniview first', 'The newest build needs a newer Omniview.'],
    ['incompatible', 'No build works here', 'No shared build works with this version of Omniview.'],
  ])('stay listed where no build can be used: %s', async (unavailable, title, detail) => {
    const { user } = await mount({
      plugins: [aws({ unavailable, latest_version: '' })],
      releases: [],
    });
    await chooseAws(user);
    await waitFor(() => {
      expect(notice()).toHaveTextContent(title);
    });
    expect(notice()).toHaveTextContent(detail);
  });

  it("say why a download was refused, in the host's words, and can be tried again", async () => {
    const { user, install } = await mount();
    const body = {
      type: 'omniview:plugin/install-failed',
      title: 'Package download unavailable',
      status: 502,
      detail: 'This plugin is not shared with you. Nothing was installed.',
    };
    install.mockRejectedValueOnce(Object.assign(new Error(JSON.stringify(body)), { cause: body }));
    await chooseAws(user);
    await user.click(await screen.findByRole('button', { name: 'Install 0.4.0-beta.8' }));
    await user.click(
      within(await screen.findByRole('dialog')).getByRole('button', { name: 'Install' }),
    );
    expect(
      await screen.findByText('This plugin is not shared with you. Nothing was installed.'),
    ).toBeVisible();
    expect(screen.getByRole('button', { name: 'Retry' })).toBeEnabled();
  });
});

describe('the choice in Registry', () => {
  it('outlives a look at Installed', async () => {
    const { user } = await mount();
    await chooseAws(user);
    expect(await screen.findByRole('heading', { level: 2, name: 'AWS' })).toBeVisible();
    await user.click(screen.getByRole('radio', { name: /Installed/u }));
    await user.click(screen.getByRole('radio', { name: /Registry/u }));
    expect(await screen.findByRole('heading', { level: 2, name: 'AWS' })).toBeVisible();
  });
});

describe('the sign-in', () => {
  it('shows the code, opens the browser and ends with the list', async () => {
    const { user, change } = await mount({ state: SIGNED_OUT });
    expect(account()).toHaveTextContent('Invited to a private plugin?');
    await user.click(within(account()).getByRole('button', { name: 'Sign in' }));
    const dialog = await screen.findByRole('dialog');
    expect(dialog).toHaveTextContent('WDJB-MJHT');
    await user.click(within(dialog).getByRole('button', { name: 'Open the browser' }));
    expect(openExternal).toHaveBeenCalledWith(CODE.url);
    expect(screen.getByRole('dialog')).toBeInTheDocument();

    await change({ state: SIGNED_IN });
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).toBeNull();
    });
    expect(account()).toHaveTextContent('priya-n');
    expect(await screen.findByRole('group', { name: 'Shared with you' })).toBeVisible();
  });

  it('is given up with Cancel', async () => {
    const { user, source } = await mount({ state: SIGNED_OUT });
    await user.click(within(account()).getByRole('button', { name: 'Sign in' }));
    await user.click(
      within(await screen.findByRole('dialog')).getByRole('button', { name: 'Cancel' }),
    );
    expect(source.cancel).toHaveBeenCalledOnce();
    await waitFor(() => {
      expect(within(account()).getByRole('button', { name: 'Sign in' })).toBeEnabled();
    });
  });

  it('that another window started can be looked at here', async () => {
    const { user } = await mount({ state: { ...SIGNED_OUT, signIn: CODE } });
    expect(screen.queryByRole('dialog')).toBeNull();
    await user.click(within(account()).getByRole('button', { name: 'Show code' }));
    expect(await screen.findByRole('dialog')).toHaveTextContent('WDJB-MJHT');
  });

  it('that ended and was started again in another window does not open its code here', async () => {
    const { user, change } = await mount({ state: SIGNED_OUT });
    await user.click(within(account()).getByRole('button', { name: 'Sign in' }));
    await screen.findByRole('dialog');
    await change({ state: SIGNED_IN });
    await change({ state: { ...SIGNED_OUT, signIn: { ...CODE, code: 'ABCD-EFGH' } } });
    await waitFor(() => {
      expect(within(account()).getByRole('button', { name: 'Show code' })).toBeEnabled();
    });
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('that succeeds in another window ends what failed here, and keeps the plugin that is shown', async () => {
    const { user, source, change } = await mount({ state: SIGNED_OUT });
    source.start.mockRejectedValueOnce(new Error('Could not reach the marketplace.'));
    await user.click(within(account()).getByRole('button', { name: 'Sign in' }));
    await waitFor(() => {
      expect(account()).toHaveTextContent('Could not reach the marketplace.');
    });
    expect(screen.getByRole('heading', { level: 2, name: 'Flux' })).toBeVisible();
    await change({ state: SIGNED_IN });
    await screen.findByRole('group', { name: 'Shared with you' });
    expect(account()).not.toHaveTextContent('Could not reach');
    expect(screen.getByRole('heading', { level: 2, name: 'Flux' })).toBeVisible();
    await change({ state: { ...SIGNED_OUT, message: 'The host says this.' } });
    await waitFor(() => {
      expect(account()).toHaveTextContent('The host says this.');
    });
    expect(screen.getByRole('heading', { level: 2, name: 'Flux' })).toBeVisible();
  });

  it('says why it could not start, and why it ended', async () => {
    const { user, source, change } = await mount({ state: SIGNED_OUT });
    source.start.mockRejectedValueOnce(
      new Error('Signing in is not available now. Try again later.'),
    );
    await user.click(within(account()).getByRole('button', { name: 'Sign in' }));
    await waitFor(() => {
      expect(account()).toHaveTextContent('Signing in is not available now. Try again later.');
    });
    await user.click(within(account()).getByRole('button', { name: 'Sign in' }));
    await screen.findByRole('dialog');
    await change({ state: { ...SIGNED_OUT, message: 'The sign-in was declined in the browser.' } });
    await waitFor(() => {
      expect(account()).toHaveTextContent('The sign-in was declined in the browser.');
    });
  });

  it('is not offered where the host cannot keep it', async () => {
    await mount({ state: { ...SIGNED_OUT, unavailable: 'Sign in from the desktop app.' } });
    expect(account()).toHaveTextContent('Sign in from the desktop app.');
    expect(within(account()).queryByRole('button')).toBeNull();
  });

  it('that ends takes what it could read out of the window', async () => {
    const { user, client } = await mount();
    await screen.findByRole('group', { name: 'Shared with you' });
    await user.click(within(account()).getByRole('button', { name: 'Sign out' }));
    await waitFor(() => {
      expect(screen.queryByRole('button', { name: /AWS/u })).toBeNull();
    });
    expect(
      JSON.stringify(
        client
          .getQueryCache()
          .getAll()
          .map(({ state }) => state.data),
      ),
    ).not.toContain('Design partners');
  });

  it('asks a member of a publisher to sign in again without hiding what is shared', async () => {
    const { user, source } = await mount({ signInRequired: true });
    await user.click(await screen.findByRole('button', { name: 'Sign in again' }));
    expect(source.start).toHaveBeenCalledOnce();
    await user.click(
      within(await screen.findByRole('dialog')).getByRole('button', { name: 'Cancel' }),
    );
    source.start.mockRejectedValueOnce(new Error('Could not reach the marketplace.'));
    await user.click(await screen.findByRole('button', { name: 'Sign in again' }));
    await waitFor(() => {
      expect(account()).toHaveTextContent('Could not reach the marketplace.');
    });
    expect(
      within(screen.getByRole('group', { name: 'Shared with you' })).getByRole('button', {
        name: /AWS/u,
      }),
    ).toBeVisible();
  });
});

describe('an installed plugin that was shared', () => {
  it.each<[string, Partial<World>, string, string]>([
    [
      'access removed',
      { plugins: [] },
      'AWS is no longer shared with you',
      'It stays installed, but gets no updates, security fixes included.',
    ],
    [
      'signed out',
      { state: SIGNED_OUT },
      'Sign in to get updates for AWS',
      'The installed version stays.',
    ],
    [
      'membership to confirm',
      { plugins: [], signInRequired: true },
      'Sign in again to get updates for AWS',
      'The installed version stays.',
    ],
    [
      'marketplace unreachable',
      { failure: new Error('Could not reach the marketplace. Try again.') },
      'Couldn’t check for updates',
      'Could not reach the marketplace. Try again.',
    ],
    [
      'all builds expired',
      { plugins: [aws({ unavailable: 'no_build' })], releases: [] },
      'No current build is offered',
      'Ask Omniview for a new one.',
    ],
    [
      'only an older build',
      { releases: [publishedRelease('0.4.0-beta.6')] },
      'This build is no longer offered',
      'The installed version stays.',
    ],
  ])('says it, and offers no downgrade: %s', async (_, world, title, detail) => {
    await mount(world, [installedAws()]);
    await waitFor(() => {
      expect(notice()).toHaveTextContent(title);
    });
    expect(notice()).toHaveTextContent(detail);
    expect(screen.queryByRole('button', { name: /Downgrade|Update to|Install/u })).toBeNull();
  });

  it('says that a refresh failed, over what an older answer said', async () => {
    const { user, change } = await mount({ plugins: [] }, [installedAws()]);
    await waitFor(() => {
      expect(notice()).toHaveTextContent('AWS is no longer shared with you');
    });
    await change({ failure: new Error('Could not reach the marketplace. Try again.') });
    await user.click(screen.getByRole('button', { name: 'Refresh the registry' }));
    await waitFor(() => {
      expect(notice()).toHaveTextContent('Couldn’t check for updates');
    });
    expect(notice()).not.toHaveTextContent('no longer shared');
  });

  it('is offered the newer build', async () => {
    await mount({}, [installedAws()]);
    expect(await screen.findByRole('button', { name: 'Update to 0.4.0-beta.8' })).toBeEnabled();
    expect(notice()).toBeNull();
  });
});
