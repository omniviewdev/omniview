import { act, cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { openSession, SESSION_VERSION } from '../../shell/session';
import { memoryStorage } from '../../shell/session/testing';
import { acme } from '../testing';
import type { ConnectionsApi } from './connections/api';
import { saidOf, unusedVerbs } from './home/homeTesting';
import { cardCalls } from './organization/cardTesting';
import type { OrganizationApi } from '../../shell/organization/contracts';
import { PluginHost } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import { NO_ROUTE } from './pages/route';

// What counts as opening a connection, and what a plugin opened with none falls back to: the host keeps both, and the window tells it of what the person did and of nothing else.

const entries: readonly PluginEntry[] = [
  { id: 'acme', name: 'Acme plugin', phase: 'ready', contribution: acme() },
];

function host(last?: string) {
  const opened = vi.fn<OrganizationApi['opened']>(async () => Promise.resolve());
  const names = ['north', 'south'];
  const said = saidOf(
    names.map((key) => ({ plugin: 'acme', key, name: key, state: 'connected', reason: undefined })),
    last === undefined ? {} : { recents: [['acme', last]] },
  );
  const api: ConnectionsApi = {
    ...unusedVerbs,
    states: async () =>
      Promise.resolve({
        acme: names.map((id) => ({ connection: { id, name: id }, readiness: 'CONNECTED' })),
      }),
    start: async () => Promise.resolve({ status: 'CONNECTED' }),
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
    organization: {
      follow: (_page, told) => {
        told({ ...said, version: { revision: 1, epoch: 1 }, pages: 1 });
        return () => undefined;
      },
      opened,
      confirm: async () => Promise.resolve(),
      putAway: async () => Promise.resolve(),
      setLook: async () => Promise.resolve(),
      ...cardCalls(),
    },
  };
  return { api, opened };
}

const tab = (id: string, connection: string) => {
  const route = { plugin: 'acme', contribution: 'widgets', params: { connection } };
  return {
    id,
    route,
    key: `acme:widgets:${connection}`,
    pinned: false,
    history: { entries: [route], index: 0 },
    face: {
      title: connection,
      icon: 'box',
      path: ['Acme plugin', connection],
      facets: [],
      pluginName: 'Acme plugin',
      singleton: false,
      identity: 'key',
    },
  };
};

const SAVED = JSON.stringify({
  version: SESSION_VERSION,
  tabs: { version: 2, active: 'n', tabs: [tab('n', 'north'), tab('s', 'south')] },
  panel: { version: 1 },
});
const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };

async function mount(api: ConnectionsApi, saved?: string, supplied?: boolean) {
  const session = openSession(memoryStorage(saved).storage, saved, {
    log: vi.fn(),
    now: () => 1_700_000_000_000,
  });
  render(
    <PluginHost
      plugins={plugins}
      inventory="ready"
      link={NO_ROUTE}
      onRetry={vi.fn()}
      onRetryInventory={vi.fn()}
      connections={api}
      session={session}
      supplied={supplied}
    />,
  );
  await act(async () => Promise.resolve());
  return userEvent.setup();
}

afterEach(cleanup);

describe('opening a connection', () => {
  it('is not what the session brought back, and is a tab that the person goes to, and goes back to', async () => {
    const { api, opened } = host();
    const user = await mount(api, SAVED);
    expect(screen.getAllByRole('tab')).toHaveLength(2);
    expect(opened).not.toHaveBeenCalled();

    const [north, south] = screen.getAllByRole('tab');
    await user.click(south);
    expect(opened.mock.calls).toEqual([['acme', 'south']]);
    await user.click(north);
    expect(opened).toHaveBeenLastCalledWith('acme', 'north');
  });

  it('is the tab that a new window was opened with', async () => {
    const { api, opened } = host();
    await mount(api, SAVED, true);

    expect(opened.mock.calls).toEqual([['acme', 'north']]);
  });

  it('is a press on Home', async () => {
    const { api, opened } = host('south');
    const user = await mount(api);
    await user.click(
      within(screen.getByRole('region', { name: 'Connections' })).getByText('south'),
    );

    expect(opened.mock.calls).toEqual([['acme', 'south']]);
  });
});

describe('a plugin that is opened with no connection', () => {
  it('opens in the connection that the host says was opened last', async () => {
    const { api, opened } = host('south');
    const user = await mount(api);
    await user.click(
      within(screen.getByRole('group', { name: 'Plugins' })).getAllByRole('button')[0],
    );

    expect(opened.mock.calls).toEqual([['acme', 'south']]);
  });
});
