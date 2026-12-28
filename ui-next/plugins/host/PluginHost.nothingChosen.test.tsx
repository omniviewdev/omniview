import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createPanelStore } from '../../shell';
import { openSession, SESSION_VERSION } from '../../shell/session';
import { acme } from '../testing';
import type { ConnectionsApi, StateRecord } from './connections/api';
import { unusedVerbs } from './home/homeTesting';
import { iconOfPage } from './context/contributions';
import { PluginHost } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import { NO_ROUTE } from './pages/route';

afterEach(cleanup);

const entries: readonly PluginEntry[] = [
  { id: 'acme', name: 'Acme plugin', phase: 'ready', contribution: acme() },
];
const connected = (id: string): StateRecord => ({
  connection: { id, name: id },
  readiness: 'CONNECTED',
});

/** A window that starts again with one tab that was saved at `page`, its route naming `connection` or none. */
async function reopen(
  records: readonly StateRecord[],
  page: string,
  params: Readonly<Record<string, string>>,
  reading: readonly string[] = [],
) {
  let heard = (): void => undefined;
  let listed = records;
  let atIt = reading;
  const api: ConnectionsApi = {
    ...unusedVerbs,
    reading: async () => Promise.resolve(atIt),
    states: async () => Promise.resolve({ acme: listed }),
    start: async () => Promise.resolve({ status: 'CONNECTED' }),
    onStatus: (listener) => {
      heard = listener;
      return () => undefined;
    },
    onSync: () => () => undefined,
  };
  const saved = JSON.stringify({
    version: SESSION_VERSION,
    tabs: {
      version: 2,
      active: 't',
      tabs: [
        {
          id: 't',
          route: { plugin: 'acme', contribution: page, params },
          key: `acme:${page}:t`,
          pinned: false,
          preview: false,
        },
      ],
    },
    rail: null,
    panel: { version: 1 },
  });
  const session = openSession(
    { read: async () => saved, write: async () => undefined, keep: async () => undefined },
    saved,
  );
  const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };
  render(
    <QueryClientProvider client={new QueryClient()}>
      <PluginHost
        plugins={plugins}
        inventory="ready"
        link={NO_ROUTE}
        session={session}
        onRetry={() => undefined}
        onRetryInventory={() => undefined}
        panel={createPanelStore()}
        connections={api}
      />
    </QueryClientProvider>,
  );
  await act(async () => Promise.resolve());
  return {
    list: async (next: readonly StateRecord[]) => {
      listed = next;
      atIt = [];
      await act(async () => {
        heard();
        await Promise.resolve();
      });
    },
  };
}

const state = async (): Promise<void> => {
  await vi.waitFor(() => {
    expect(screen.getByText('Choose a connection')).toBeTruthy();
  });
  expect(screen.queryByRole('alert')).toBeNull();
  expect(screen.getByRole('button', { name: 'Choose connection' })).toBeTruthy();
  expect(screen.getByRole('button', { name: /^Connection: Choose connection/ })).toBeTruthy();
  // The page's button opens the lane's own picker.
  await userEvent.click(screen.getByRole('button', { name: 'Choose connection' }));
  expect(
    screen
      .getByRole('button', { name: /^Connection: Choose connection/ })
      .getAttribute('aria-expanded'),
  ).toBe('true');
  // A popover is hidden to jsdom, open or not.
  expect(screen.getByRole('option', { name: /north/, hidden: true })).toBeTruthy();
};

describe('a page with no connection to be read in', () => {
  it('has the picker and the way to it when its route names a connection that is not listed', async () => {
    await reopen([connected('north')], 'omniview.schema', {
      connection: 'gone',
      type: 'demo/widgets',
    });
    await state();
    expect(screen.queryByText(/not loaded|Couldn't load/)).toBeNull();
  });

  it('says so calmly when its route names none and the plugin has several', async () => {
    const window = await reopen([connected('north')], 'widgets', {});
    await window.list([connected('north'), connected('south')]);
    await state();
  });

  it("offers no picker where no connection is left, and leads to the plugin's connections", async () => {
    await reopen([], 'omniview.schema', { connection: 'gone', type: 'demo/widgets' });
    await vi.waitFor(() => {
      expect(screen.getByText('No connections')).toBeTruthy();
    });
    expect(screen.queryByRole('button', { name: 'Choose connection' })).toBeNull();
    expect(screen.queryByRole('button', { name: /^Connection:/ })).toBeNull();
  });

  it('waits for a plugin that is still reading its connections, and does not say that there is none', async () => {
    const window = await reopen(
      [],
      'omniview.schema',
      { connection: 'north', type: 'demo/widgets' },
      ['acme'],
    );
    await vi.waitFor(() => {
      expect(screen.getByText('Reading connections…')).toBeTruthy();
    });
    expect(screen.queryByText(/No connections|not in the list|Couldn't load/)).toBeNull();
    await window.list([connected('north')]);
    await vi.waitFor(() => {
      expect(screen.queryByText('Reading connections…')).toBeNull();
    });
  });

  it('keeps the plugin page where there is nothing to choose between', async () => {
    await reopen([connected('north')], 'widgets', {});
    expect(screen.queryByText('Choose a connection')).toBeNull();
  });
});

describe("the glyph of a page the host draws in the place of the plugin's", () => {
  it('is that of the entry that opens the page, by what the entry opens and not its id', () => {
    const contribution = acme();
    const nodes = [
      { id: 'mine', label: 'Mine', icon: 'server', connection: 'north' },
      { id: 'recent', label: 'Recent', icon: 'clock', page: 'items' },
    ] as const;
    expect(
      iconOfPage({ ...contribution, sidebar: { ...contribution.sidebar, nodes } }, 'items'),
    ).toBe('clock');
    expect(
      iconOfPage({ ...contribution, sidebar: { ...contribution.sidebar, nodes } }, 'mine'),
    ).toBe('box');
  });
});
