import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { memoryStorage } from '../../shell/session/testing';
import { openSession, SESSION_VERSION } from '../../shell/session';
import { createPanelStore, type TabsStore } from '../../shell';
import type { PluginEntry } from '../loader/pluginStore';
import { acme } from '../testing';
import type { ConnectionsApi } from './connections/api';
import { unusedVerbs } from './home/homeTesting';
import { PluginHost } from './PluginHost';
import { NO_ROUTE } from './pages/route';

// What the window shows once the last page of a connection is closed: it is still in that connection, with its sidebar, and no tab of another one comes to the front.

const EU = 'eu-0123456789';
const US = 'us-0123456789';
const NAMES: Readonly<Record<string, string>> = { [EU]: 'prod-eu', [US]: 'prod-us' };
const plugin: PluginEntry = {
  id: 'acme',
  name: 'Acme plugin',
  phase: 'ready',
  contribution: acme(),
};

type Saved = readonly [id: string, page: string, connection: string];
const routeOf = (page: string, connection: string) => ({
  plugin: 'acme',
  contribution: page,
  params: { connection },
});

async function mount(
  tabs: readonly Saved[],
  over: { readonly active?: string | null; readonly left?: unknown } = {},
) {
  let entries: readonly PluginEntry[] = [plugin];
  let keys: readonly string[] = [EU, US];
  const heard = new Set<() => void>();
  let synced: () => void = () => undefined;
  const api: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => ({
      acme: keys.map((id) => ({ connection: { id, name: NAMES[id] }, readiness: 'CONNECTED' })),
    }),
    start: async () => ({ status: 'CONNECTED' }),
    onStatus: () => () => undefined,
    onSync: (_plugin, listener) => {
      synced = listener;
      return () => undefined;
    },
  };
  const session = openSession(
    memoryStorage().storage,
    JSON.stringify({
      version: SESSION_VERSION,
      tabs: {
        version: 3,
        active: over.active === undefined ? (tabs[0]?.[0] ?? null) : over.active,
        recent: tabs.map(([id]) => id),
        ...(over.left === undefined ? {} : { left: over.left }),
        tabs: tabs.map(([id, page, connection]) => ({
          id,
          route: routeOf(page, connection),
          key: `acme:${id}`,
          pinned: false,
        })),
      },
      rail: null,
      panel: { version: 1 },
    }),
  );
  let store: TabsStore | undefined;
  render(
    <PluginHost
      plugins={{
        getSnapshot: () => entries,
        subscribe: (listener) => {
          heard.add(listener);
          return () => heard.delete(listener);
        },
      }}
      inventory="ready"
      link={NO_ROUTE}
      session={{
        ...session,
        attach: (parts) => {
          store = parts.tabs as TabsStore;
          return session.attach(parts);
        },
      }}
      onRetry={vi.fn()}
      onRetryInventory={vi.fn()}
      panel={createPanelStore()}
      connections={api}
    />,
  );
  await act(async () => Promise.resolve());
  return {
    user: userEvent.setup(),
    store: () => store!,
    install: (next: readonly PluginEntry[]) => {
      act(() => {
        entries = next;
        for (const listener of [...heard]) {
          listener();
        }
      });
    },
    list: async (next: readonly string[]) => {
      keys = next;
      await act(async () => {
        synced();
        await Promise.resolve();
      });
    },
  };
}

const closeChord = (repeat = false) =>
  fireEvent.keyDown(document, { code: 'KeyW', metaKey: true, repeat });
const empty = () => screen.queryByRole('heading', { name: 'No pages open in prod-eu' });
const faces = () => screen.queryAllByRole('tab').map((tab) => tab.getAttribute('aria-label'));

const modal = HTMLDialogElement.prototype as unknown as { showModal?: () => void };
modal.showModal ??= function showModal(this: HTMLDialogElement) {
  this.open = true;
};
beforeEach(() => {
  vi.spyOn(navigator, 'platform', 'get').mockReturnValue('MacIntel');
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('the last page of a connection, closed', () => {
  it('leaves the window in the connection, with its sidebar and no entry marked, and a further press of the chord does nothing', async () => {
    await mount([
      ['eu', 'widgets', EU],
      ['us', 'widgets', US],
    ]);
    closeChord();
    expect(empty()).toBeVisible();
    expect(faces()).toEqual(['Widgets, prod-us']);
    expect(screen.queryByRole('tab', { selected: true })).toBeNull();
    const tree = within(await screen.findByRole('navigation', { name: 'Acme navigation' }));
    expect(tree.getByRole('treeitem', { name: 'Widgets' })).toBeVisible();
    expect(tree.queryByRole('treeitem', { selected: true })).toBeNull();

    closeChord();
    closeChord(true);
    expect(empty()).toBeVisible();
    expect(faces()).toHaveLength(1);
  });

  it('opens one tab in that connection for an entry of its sidebar', async () => {
    const { user } = await mount([
      ['eu', 'widgets', EU],
      ['us', 'widgets', US],
    ]);
    closeChord();
    const tree = within(await screen.findByRole('navigation', { name: 'Acme navigation' }));
    await user.click(tree.getByRole('treeitem', { name: 'Widgets' }));
    await waitFor(() => {
      expect(faces()).toEqual(['Widgets, prod-us', 'Widgets, prod-eu']);
    });
    expect(screen.getByRole('tab', { selected: true })).toHaveAccessibleName('Widgets, prod-eu');
    expect(empty()).toBeNull();
  });

  it('opens the first page of the plugin there, and brings back the page that was closed there and no other', async () => {
    const { user, store } = await mount([
      ['eu', 'widgets', EU],
      ['us', 'widgets', US],
      ['us2', 'gadgets', US],
    ]);
    closeChord();
    act(() => {
      store().close('us2');
    });
    await user.click(screen.getByRole('button', { name: 'Reopen closed tab' }));
    expect(store().getSnapshot().active).toBe('eu');

    closeChord();
    const pages = within(screen.getByRole('list', { name: 'Pages of prod-eu' }));
    await user.click(pages.getByRole('button', { name: 'Widgets' }));
    expect(screen.getByRole('tab', { selected: true })).toHaveAccessibleName('Widgets, prod-eu');
    expect(screen.queryByRole('button', { name: 'Reopen closed tab' })).toBeNull();
  });

  it('is there after a restart, with no tab of another connection on screen, and with nothing to reopen', async () => {
    await mount([['us', 'widgets', US]], { active: null, left: routeOf('widgets', EU) });
    expect(await screen.findByRole('heading', { name: 'No pages open in prod-eu' })).toBeVisible();
    expect(screen.queryByRole('tab', { selected: true })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Reopen closed tab' })).toBeNull();
  });
});

describe('a connection that goes while its empty page is shown', () => {
  const emptied = async () => {
    const world = await mount([
      ['eu', 'widgets', EU],
      ['us', 'widgets', US],
    ]);
    closeChord();
    expect(empty()).toBeVisible();
    return world;
  };

  it('leaves the empty window once its connection is not in the list any more', async () => {
    const { list } = await emptied();
    await list([US]);
    await waitFor(() => {
      expect(empty()).toBeNull();
    });
    expect(screen.getByRole('heading', { level: 1, name: 'Home' })).toBeInTheDocument();
    // The tab of the other connection is there.
    expect(screen.queryByText('No tabs are open.')).toBeNull();
    expect(screen.queryByRole('navigation', { name: 'Acme navigation' })).toBeNull();
  });

  it('leaves the empty window once its plugin is off, and fails in nothing', async () => {
    const error = vi.spyOn(console, 'error');
    const { install } = await emptied();
    install([]);
    expect(empty()).toBeNull();
    install([{ id: 'acme', name: 'Acme plugin', phase: 'loading' }]);
    install([plugin]);
    expect(await screen.findByRole('heading', { name: 'No pages open in prod-eu' })).toBeVisible();
    expect(error.mock.calls.filter(([line]) => !String(line).includes('[terminal]'))).toEqual([]);
  });
});

describe('an empty tab', () => {
  const plus = () => screen.getByRole('button', { name: 'New tab' });
  const field = () => screen.getByRole('searchbox', { name: 'Go to a page or object of prod-eu' });
  const shown = () => screen.getByRole('tab', { selected: true });

  it('stands in the connection it was asked for in, once, and the next page takes its place', async () => {
    const { user, store } = await mount([
      ['eu', 'widgets', EU],
      ['us', 'widgets', US],
    ]);
    await user.click(plus());
    expect(shown()).toHaveAccessibleName(/^New tab/);
    const { active } = store().getSnapshot();
    expect(store().areaOf(active ?? '')).toBe(store().areaOf('eu'));
    expect(field()).toHaveFocus();
    await user.click(plus());
    expect(store().getSnapshot().order).toHaveLength(3);

    await user.click(screen.getByRole('button', { name: 'Gadgets' }));
    expect(shown()).toHaveAccessibleName('Gadgets, prod-eu');
    expect(store().getSnapshot().order).toHaveLength(3);
    expect(store().canBack()).toBe(false);
  });

  it('opens the first page that the field finds on Enter, and goes on in the search with what it does not', async () => {
    const { user, store } = await mount([['eu', 'widgets', EU]]);
    await user.click(plus());
    await user.type(field(), 'gad{Enter}');
    expect(shown()).toHaveAccessibleName('Gadgets, prod-eu');

    await user.click(plus());
    await user.type(field(), 'checkout{Enter}');
    expect(await screen.findByRole('combobox')).toHaveValue('checkout');
    // The search is narrowed to the connection the tab stands in.
    expect(screen.getByRole('dialog')).toHaveTextContent('prod-eu');
    expect(store().getSnapshot().order).toHaveLength(3);
  });

  it('comes back after a restart, and leaves nothing to reopen when it is closed', async () => {
    const { store } = await mount([['eu', 'widgets', EU]]);
    fireEvent.click(plus());
    expect(store().serialise().tabs).toHaveLength(2);
    closeChord();
    expect(store().canReopen().ok).toBe(false);
  });
});
