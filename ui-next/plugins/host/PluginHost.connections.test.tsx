import { act, cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createPanelStore } from '../../shell';
import { acme } from '../testing';
import type { ConnectionsApi, StateRecord } from './connections/api';
import { unusedVerbs } from './home/homeTesting';
import { PluginHost } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import { NO_ROUTE, type HostRoute } from './pages/route';

// A plugin is never opened on a connection nobody chose (HM2, rule R4; CodeRabbit on #676): a link that names no connection, and a press on a plugin in the empty window, wait for the window to know the plugin's connections,
// and what they come to is what the rule says (the only connection, the one last used, else Home). A first read that failed leaves the window as it is, and a read that works later completes the link. The host is the real
// window over an invented plugin (Acme); the host's connection API is a table of promises the test settles, so the order in which the host answers is the test's.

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

afterEach(cleanup);

type Answer = Readonly<Record<string, readonly StateRecord[]>>;

const running: PluginEntry = {
  id: 'acme',
  name: 'Acme plugin',
  phase: 'ready',
  contribution: acme(),
};
const other: PluginEntry = {
  id: 'beta',
  name: 'Beta plugin',
  phase: 'ready',
  contribution: acme({
    plugin: { name: 'Beta', accent: 'green' },
    sidebar: { ...acme().sidebar, label: 'Beta navigation', title: 'Beta' },
  }),
};
const entries: readonly PluginEntry[] = [running];
const link = (plugin: string, page?: string, connection?: string): HostRoute => ({
  plugin,
  page,
  connection,
  params: {},
});
const connected = (id: string): StateRecord => ({
  connection: { id, name: id },
  readiness: 'CONNECTED',
});

/** The host's connection API: every read of the list is a promise the test settles; `say` is the host telling the window that a connection changed. */
function fakeHost() {
  const reads: Array<PromiseWithResolvers<Answer>> = [];
  const heard = new Set<() => void>();
  const api: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => {
      const read = Promise.withResolvers<Answer>();
      reads.push(read);
      return read.promise;
    },
    start: async () => Promise.resolve({ status: 'CONNECTED' }),
    onStatus: (listener) => {
      heard.add(listener);
      return () => {
        heard.delete(listener);
      };
    },
    onSync: () => () => undefined,
  };
  return {
    api,
    reads,
    say: () => {
      for (const listener of [...heard]) {
        listener();
      }
    },
  };
}

async function mount(api: ConnectionsApi, at: HostRoute, loaded: readonly PluginEntry[] = entries) {
  const plugins = { getSnapshot: () => loaded, subscribe: () => () => undefined };
  const host = (to: HostRoute) => (
    <PluginHost
      plugins={plugins}
      inventory="ready"
      link={to}
      onRetry={() => undefined}
      onRetryInventory={() => undefined}
      panel={createPanelStore()}
      connections={api}
    />
  );
  const { rerender } = render(host(at));
  await act(async () => Promise.resolve());
  return async (to: HostRoute) => {
    rerender(host(to));
    await act(async () => Promise.resolve());
  };
}

const tabNames = (): string[] =>
  screen
    .queryAllByRole('tab')
    .map((tab) => tab.getAttribute('aria-label') ?? tab.textContent ?? '');

describe('a link that names no connection', () => {
  it('waits for the list, and then opens the plugin where there is nothing to choose between: its only connection', async () => {
    const host = fakeHost();
    await mount(host.api, link('acme', 'widgets'));

    expect(host.reads).toHaveLength(1);
    expect(tabNames()).toEqual([]);

    await act(async () => {
      host.reads[0]?.resolve({ acme: [connected('north')] });
      await Promise.resolve();
    });

    await vi.waitFor(() => {
      expect(tabNames()).toHaveLength(1);
    });
    expect(tabNames()[0]).toContain('Widgets');
  });

  it("waits while the host is still reading the plugin's connections, though it has answered with the others", async () => {
    const host = fakeHost();
    let atIt: readonly string[] = ['acme'];
    await mount({ ...host.api, reading: async () => atIt }, link('acme', 'widgets'));

    await act(async () => {
      host.reads[0]?.resolve({});
      await Promise.resolve();
    });
    expect(tabNames()).toEqual([]);

    atIt = [];
    await act(async () => {
      host.say();
      await Promise.resolve();
    });
    await vi.waitFor(() => {
      expect(host.reads).toHaveLength(2);
    });
    await act(async () => {
      host.reads[1]?.resolve({ acme: [connected('north')] });
      await Promise.resolve();
    });

    await vi.waitFor(() => {
      expect(tabNames()).toHaveLength(1);
    });
    expect(tabNames()[0]).toContain('Widgets');
  });

  it('opens Home, not the plugin, when the plugin has two connections and none was used: the plugin would take its first', async () => {
    const host = fakeHost();
    await mount(host.api, link('acme', 'widgets'));

    await act(async () => {
      host.reads[0]?.resolve({ acme: [connected('north'), connected('south')] });
      await Promise.resolve();
    });

    await vi.waitFor(() => {
      expect(tabNames()).toHaveLength(1);
    });
    expect(tabNames()[0]).toContain('Home');
    expect(tabNames()[0]).not.toContain('Widgets');
  });

  it('opens at the connection it names, without waiting for the list', async () => {
    const host = fakeHost();
    await mount(host.api, link('acme', 'widgets', 'south'));

    await vi.waitFor(() => {
      expect(tabNames()).toHaveLength(1);
    });
    expect(tabNames()[0]).toContain('Widgets');
    expect(host.reads[0]).toBeDefined();
  });

  it('opens nothing while the first read has failed, and completes when a read that works says which connection it is read in', async () => {
    const host = fakeHost();
    await mount(host.api, link('acme', 'widgets'));

    await act(async () => {
      host.reads[0]?.reject(new Error('the host did not answer'));
      await Promise.resolve();
    });
    expect(tabNames()).toEqual([]);

    // The host says a connection changed: the window reads again, and this read works.
    act(() => {
      host.say();
    });
    await vi.waitFor(() => {
      expect(host.reads).toHaveLength(2);
    });
    await act(async () => {
      host.reads[1]?.resolve({ acme: [connected('north')] });
      await Promise.resolve();
    });

    await vi.waitFor(() => {
      expect(tabNames()).toHaveLength(1);
    });
    expect(tabNames()[0]).toContain('Widgets');
  });
});

describe('a press on a plugin in the empty window', () => {
  it('is answered when the list is known, not before: the plugin opens in its only connection', async () => {
    const host = fakeHost();
    await mount(host.api, NO_ROUTE);

    await userEvent
      .setup()
      .click(
        within(screen.getByRole('region', { name: 'Plugins you can open' })).getByRole('button', {
          name: /^Acme/,
        }),
      );
    expect(tabNames()).toEqual([]);

    await act(async () => {
      host.reads[0]?.resolve({ acme: [connected('north')] });
      await Promise.resolve();
    });

    await vi.waitFor(() => {
      expect(tabNames()).toHaveLength(1);
    });
    expect(tabNames()[0]).toContain('Widgets');
  });

  it("is answered when the plugin's connections are read, not while the host is still reading them", async () => {
    const host = fakeHost();
    let atIt: readonly string[] = ['acme'];
    await mount({ ...host.api, reading: async () => atIt }, NO_ROUTE);
    await act(async () => {
      host.reads[0]?.resolve({});
      await Promise.resolve();
    });

    await userEvent
      .setup()
      .click(
        within(screen.getByRole('region', { name: 'Plugins you can open' })).getByRole('button', {
          name: /^Acme/,
        }),
      );
    expect(tabNames()).toEqual([]);

    atIt = [];
    await act(async () => {
      host.say();
      await Promise.resolve();
    });
    await vi.waitFor(() => {
      expect(host.reads).toHaveLength(2);
    });
    await act(async () => {
      host.reads[1]?.resolve({ acme: [connected('north')] });
      await Promise.resolve();
    });

    await vi.waitFor(() => {
      expect(tabNames()).toHaveLength(1);
    });
    expect(tabNames()[0]).toContain('Widgets');
  });
});

describe('a press that waits for a list', () => {
  const pick = async (user: ReturnType<typeof userEvent.setup>, name: RegExp) =>
    user.click(
      within(screen.getByRole('region', { name: 'Plugins you can open' })).getByRole('button', {
        name,
      }),
    );

  /** A window over two plugins, of which the host is still reading those of `atIt`; `arrive` brings their lists. */
  async function reading(atIt: readonly string[]) {
    const host = fakeHost();
    let pending = atIt;
    await mount({ ...host.api, reading: async () => pending }, NO_ROUTE, [running, other]);
    await act(async () => {
      host.reads[0]?.resolve(pending.includes('beta') ? {} : { beta: [connected('south')] });
      await Promise.resolve();
    });
    const arrive = async () => {
      pending = [];
      await act(async () => {
        host.say();
        await Promise.resolve();
      });
      await vi.waitFor(() => {
        expect(host.reads).toHaveLength(2);
      });
      await act(async () => {
        host.reads[1]?.resolve({ acme: [connected('north')], beta: [connected('south')] });
        await Promise.resolve();
      });
    };
    return { arrive };
  }

  it('does not take a person away from where they have gone meanwhile', async () => {
    const { arrive } = await reading(['acme']);
    const user = userEvent.setup();
    await pick(user, /^Acme/);
    await user.click(screen.getByRole('button', { name: 'Home' }));
    const where = tabNames();

    await arrive();

    expect(tabNames()).toEqual(where);
    expect(screen.queryByRole('tree', { name: 'Acme navigation' })).toBeNull();
  });

  it('gives way to the press that came after it', async () => {
    const { arrive } = await reading(['acme', 'beta']);
    const user = userEvent.setup();
    await pick(user, /^Acme/);
    await pick(user, /^Beta/);

    await arrive();

    await vi.waitFor(() => {
      expect(tabNames()).toHaveLength(1);
    });
    expect(screen.getByRole('tree', { name: 'Beta navigation' })).toBeInTheDocument();
    expect(screen.queryByRole('tree', { name: 'Acme navigation' })).toBeNull();
  });
});

describe('a link to a plugin that the host is still reading', () => {
  /** A window with a link to `acme`, of which the host is still reading it; `arrive` brings its list. */
  async function linked() {
    const host = fakeHost();
    let pending: readonly string[] = ['acme'];
    const follow = await mount(
      { ...host.api, reading: async () => pending },
      link('acme', 'widgets'),
      [running, other],
    );
    await act(async () => {
      host.reads[0]?.resolve({ beta: [connected('south')] });
      await Promise.resolve();
    });
    const arrive = async () => {
      pending = [];
      await act(async () => {
        host.say();
        await Promise.resolve();
      });
      await vi.waitFor(() => {
        expect(host.reads).toHaveLength(2);
      });
      await act(async () => {
        host.reads[1]?.resolve({ acme: [connected('north')], beta: [connected('south')] });
        await Promise.resolve();
      });
    };
    return { arrive, follow };
  }

  it('does not hold the window, and opens when the list comes', async () => {
    const { arrive } = await linked();
    await vi.waitFor(() => {
      expect(screen.getByRole('region', { name: 'Plugins you can open' })).toBeInTheDocument();
    });
    expect(tabNames()).toEqual([]);

    await arrive();

    await vi.waitFor(() => {
      expect(tabNames()).toHaveLength(1);
    });
    expect(tabNames()[0]).toContain('Widgets');
  });

  it('is dropped when the person has gone elsewhere meanwhile', async () => {
    const { arrive } = await linked();
    await userEvent.setup().click(await screen.findByRole('button', { name: 'Home' }));
    const where = tabNames();

    await arrive();

    expect(tabNames()).toEqual(where);
  });

  it('forgets where it waited from when the link to a view takes its place', async () => {
    const { arrive, follow } = await linked();
    await follow({
      kind: 'extension-view',
      plugin: 'beta',
      point: 'sidebar',
      offer: 'peer/manager',
      connection: 'south',
    });
    await userEvent.setup().click(await screen.findByRole('button', { name: 'Home' }));
    await follow(link('acme', 'widgets'));

    await arrive();

    await vi.waitFor(() => {
      expect(screen.getByRole('tree', { name: 'Acme navigation' })).toBeInTheDocument();
    });
  });
});

describe('a link that is asked for again', () => {
  it('opens again, though it waited for its list the first time', async () => {
    const host = fakeHost();
    const follow = await mount(host.api, link('acme', 'widgets'), [running, other]);
    await act(async () => {
      host.reads[0]?.resolve({ acme: [connected('north')], beta: [connected('south')] });
      await Promise.resolve();
    });
    await vi.waitFor(() => {
      expect(screen.getByRole('tree', { name: 'Acme navigation' })).toBeInTheDocument();
    });

    await follow(link('beta', 'widgets'));
    await vi.waitFor(() => {
      expect(screen.getByRole('tree', { name: 'Beta navigation' })).toBeInTheDocument();
    });
    await follow(link('acme', 'widgets'));

    await vi.waitFor(() => {
      expect(screen.getByRole('tree', { name: 'Acme navigation' })).toBeInTheDocument();
    });
  });
});
