import { Link, MenuHost } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import type { FilterListPageV1 } from '@omniviewdev/runtime/ui/pages/v1';
import type { HostRecord } from '@omniviewdev/runtime/ui/v2';
import { afterEach, beforeAll, beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest';
import type {
  UnionBinding,
  UnionMember,
  UnionPart,
  UnionSnapshot,
  UnionViewClient,
} from '../../../packages/omniviewdev-runtime/src/viewdata/unionView';
import { memoryStorage } from '../../shell/session/testing';
import { openSession, SESSION_VERSION } from '../../shell/session';
import { createPanelStore, type TabsStore } from '../../shell';
import { ColumnLayoutsContext, layoutScope } from '../../page/columnLayout';
import { hostWindow } from '../../page/columnLayout/testing';
import type { PluginEntry } from '../loader/pluginStore';
import { acme } from '../testing';
import type { ConnectionsApi } from './connections/api';
import { unusedVerbs } from './home/homeTesting';
import { PluginHost } from './PluginHost';
import { NO_ROUTE } from './pages/route';

// One list over several connections in the whole window, over a host that is played here: the way in, the place, its rows and what it says of who gives none.
const frame = vi.hoisted(() => ({ on: true }));
vi.mock('../../shell/newFrame', () => ({
  get NEW_FRAME() {
    return frame.on;
  },
}));
vi.mock('./together/proven', () => ({ PROVEN: new Set(['type:acme/shop:/gears']) }));

const EU = 'eu-0123456789';
const US = 'us-0123456789';
const LAB = 'lab-0123456789';
const NAMES: Record<string, string> = { [EU]: 'prod-eu', [US]: 'prod-us', [LAB]: 'lab' };

const recordOf = (key: string, name: string): HostRecord =>
  ({ key, addressKey: name, displayName: name }) as unknown as HostRecord;
const READY = { phase: 'ready' } as unknown as UnionSnapshot['state'];

type Item = { readonly key: string; readonly name: string };
const usePage = vi.fn(() => ({
  frame: { tab: { title: 'Gears', icon: 'box' as const }, path: ['Acme', 'Gears'] },
  source: {
    state: { kind: 'ready' as const },
    rows: [],
    complete: true,
    refreshing: false,
    refresh: async () => undefined,
    filtering: {
      contextKey: 'one',
      received: 'snapshot' as const,
      enumeration: 'exhausted' as const,
      access: 'readable' as const,
    },
  },
}));
const gears: FilterListPageV1<Item> & { readonly records: unknown } = {
  kind: 'filter-list',
  resourceType: 'type:acme/shop:/gears',
  definition: {
    title: 'Gears',
    nouns: { one: 'Gear', other: 'Gears' },
    columns: [
      {
        id: 'name',
        header: 'Name',
        fit: 'id',
        text: (row) => row.name,
        cell: (row) => <Link to={{ page: 'widget', params: { name: row.name } }}>{row.name}</Link>,
        sortKey: (row) => row.name,
      },
      { id: 'load', header: 'Load', fit: 'flex', cell: () => 'loading' },
    ],
    defaultSort: { column: 'name', direction: 'ascending' },
    lines: 1,
    getRowKey: (row) => row.key,
    searchText: (row) => row.name,
    rowLabel: (row) => row.name,
    filters: { fields: [] },
  },
  usePage,
  records: {
    reads: ['/name'],
    row: (record: HostRecord): Item => ({
      key: `uid of ${record.displayName ?? ''}`,
      name: record.displayName ?? '',
    }),
    columns: ['name'],
  },
};
const contribution = acme();
const plugin: PluginEntry = {
  id: 'acme',
  name: 'Acme plugin',
  phase: 'ready',
  contribution: {
    ...contribution,
    pages: { ...contribution.pages, gears },
    sidebar: {
      ...contribution.sidebar,
      useNodes: undefined,
      nodes: [...contribution.sidebar.nodes, { id: 'gears', label: 'Gears', icon: 'box' }],
    },
  },
};
const PLUGINS = [plugin];

/** The host's side of a list: it says what the test says. */
function unionHost() {
  const listeners = new Set<() => void>();
  let snapshot: UnionSnapshot = { parts: [], state: READY };
  let confirmed: Readonly<Record<string, number>> = {};
  let refused: Readonly<Record<string, UnionPart['refused']>> = {};
  const client: UnionViewClient = {
    subscribe: (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    getSnapshot: () => snapshot,
    change: vi.fn(async () => undefined),
    refresh: vi.fn(async () => true),
    visible: vi.fn(async () => undefined),
    close: vi.fn(async () => undefined),
  };
  const open = vi.fn(async (_binding: UnionBinding) => client);
  const say = (...members: ReadonlyArray<readonly [string, UnionMember['state'], ...string[]]>) => {
    act(() => {
      const parts = members.map(([connection, state, ...names]) => ({
        member: {
          connection,
          state,
          rows: names.length,
          complete: (state === 'ready' || state === 'stale') && !refused[connection],
        },
        records: new Map(
          names.map((name) => [
            name === 'twin' ? 'the same key' : `${connection}/${name}`,
            recordOf(name === 'twin' ? 'the same key' : `${connection}/${name}`, name),
          ]),
        ),
        arrived: state === 'ready' || state === 'stale',
        arriving: 0,
        confirmedAt: confirmed[connection],
        refused: refused[connection],
      }));
      snapshot = {
        parts,
        state: READY,
        answer: { members: parts.map(({ member }) => member), maxRows: 50_000 },
      };
      for (const listener of listeners) {
        listener();
      }
    });
  };

  /** The host ends the list, as often as it is opened. */
  const end = () => {
    act(() => {
      snapshot = { ...snapshot, state: { ...READY, phase: 'failed' } };
      for (const listener of [...listeners]) {
        listener();
      }
    });
  };

  /** When the source of each says that it confirmed its rows, from the next word on. */
  const confirm = (at: Readonly<Record<string, number>>) => {
    confirmed = at;
  };

  /** What each was refused, from the next word on: its rows are not all then. */
  const refuse = (what: typeof refused) => {
    refused = what;
  };

  return { client, open, say, end, confirm, refuse };
}

const readiness = new Map<string, string>();

async function mount(saved?: string) {
  const union = unionHost();
  const start = vi.fn(async (_plugin: string, _key: string) => ({ status: 'CONNECTED' }));
  const api: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => ({
      acme: [EU, US, LAB].map((id) => ({
        connection: { id, name: NAMES[id] },
        readiness: readiness.get(id) ?? 'CONNECTED',
      })),
    }),
    start,
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
    together: { open: union.open },
  };
  const { storage, slots } = memoryStorageOf();
  const session = openSession(
    storage,
    saved ??
      JSON.stringify({
        version: SESSION_VERSION,
        tabs: {
          version: 3,
          active: 'eu',
          recent: ['eu'],
          tabs: [
            {
              id: 'eu',
              route: { plugin: 'acme', contribution: 'gears', params: { connection: EU } },
              key: 'acme:eu',
              pinned: false,
            },
          ],
        },
        panel: { version: 1 },
      }),
  );
  const { layouts } = hostWindow();
  layouts.activate();
  const single = layouts.of('acme');
  const scope = layoutScope('type:acme/shop:/gears', 'gears');
  single.writer(scope)({ order: ['name', 'load'], hidden: ['load'] });
  let store: TabsStore | undefined;
  let stop: (() => void) | undefined;
  const view = render(
    <ColumnLayoutsContext.Provider value={layouts}>
      <MenuHost>
        <PluginHost
          plugins={{ getSnapshot: () => PLUGINS, subscribe: () => () => undefined }}
          inventory="ready"
          link={NO_ROUTE}
          session={{
            ...session,
            attach: (parts) => {
              store = parts.tabs as TabsStore;
              stop = session.attach(parts);
              return stop;
            },
          }}
          onRetry={vi.fn()}
          onRetryInventory={vi.fn()}
          panel={createPanelStore()}
          connections={api}
        />
      </MenuHost>
    </ColumnLayoutsContext.Provider>,
  );
  await act(async () => Promise.resolve());
  return {
    ...union,
    start,
    view,
    user: userEvent.setup(),
    tabs: () => store!,
    route: () => {
      const { active, tabs } = store!.getSnapshot();
      return active === null ? undefined : tabs[active].location.route;
    },
    saved: async () => {
      view.unmount();
      stop?.();
      await act(async () => Promise.resolve());
      return slots();
    },
  };
}

function memoryStorageOf() {
  let text: string | undefined;
  const { storage } = memoryStorage();
  return {
    storage: {
      ...storage,
      write: async (next: string) => {
        text = next;
      },
    },
    slots: () => text,
  };
}

const cell = () => document.querySelector<HTMLElement>('[data-shell-part="headerCell"]')!;
const names = () =>
  [...document.querySelectorAll('[data-together] tbody tr[data-ov-index]')].map(
    (row) => row.textContent,
  );
const footer = () =>
  document.querySelector('[data-together] [data-ov-cluster="lead"]')?.textContent;

// The page's code is asked for by the first list: here before the first test's clock runs.
beforeAll(async () => import('./together/TogetherPage'), 30_000);
beforeEach(() => {
  vi.spyOn(navigator, 'platform', 'get').mockReturnValue('MacIntel');
  const shown = document.createElement('style');
  shown.textContent = '[data-test-popover-open] { display: block !important; }';
  document.head.append(shown);
  usePage.mockClear();
  readiness.clear();
  frame.on = true;

  return () => {
    shown.remove();
  };
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

/** From the list of prod-eu: the key, `us`, a tick, the button. */
async function together(world: Awaited<ReturnType<typeof mount>>) {
  fireEvent.keyDown(document, { code: 'KeyA', key: 'å', metaKey: true, altKey: true });
  await world.user.keyboard('us{Enter}');
  await world.user.keyboard('{Meta>}{Enter}{/Meta}');
  await waitFor(() => {
    expect(world.open).toHaveBeenCalledTimes(1);
  });
}

describe('one list over several connections', () => {
  it('is reached from the last row of the switcher, with what was typed, and opens in a place of its own', async () => {
    const world = await mount();
    await world.user.click(cell());
    await world.user.keyboard('us');
    await world.user.click(screen.getByRole('option', { name: /^Show several clusters/ }));
    expect(screen.getByRole('combobox', { name: 'Find a cluster' })).toHaveValue('us');
    await world.user.click(screen.getByRole('option', { name: /^prod-us,.*not ticked/ }));
    expect(world.open).not.toHaveBeenCalled();
    await world.user.click(screen.getByRole('button', { name: 'Show 2 clusters' }));
    await waitFor(() => {
      expect(cell()).toHaveTextContent('prod-eu + prod-us');
    });
    expect(world.open.mock.calls[0][0]).toMatchObject({
      plugin: 'acme',
      type: 'shop:/gears',
      connections: [EU, US],
    });
    expect(screen.getByRole('tab', { name: 'Gears, prod-eu + prod-us' })).toBeInTheDocument();
    // The place that it came from stays, and the sidebar has the lists that can be such a one.
    expect(screen.getByRole('button', { name: /^prod-eu, Acme/ })).toBeInTheDocument();
    expect(world.start).not.toHaveBeenCalled();
  });

  it('draws the plugin’s own cells beside the connection of each row, and calls no hook of its page', async () => {
    const world = await mount();
    await together(world);
    usePage.mockClear();
    world.say([EU, 'ready', 'b', 'a'], [US, 'ready', 'a']);
    await waitFor(() => {
      expect(names()).toEqual(['aprod-eu', 'aprod-us', 'bprod-eu']);
    });
    expect(footer()).toBe('3 Gears from 2 clusters');
    expect(screen.queryByRole('columnheader', { name: 'Load' })).toBeNull();
    expect(screen.getByRole('columnheader', { name: /Cluster/ })).toBeInTheDocument();
    expect(usePage).not.toHaveBeenCalled();
  });

  it('says in Columns what it cannot have, and why', async () => {
    const world = await mount();
    await together(world);
    world.say([EU, 'ready', 'a'], [US, 'ready']);
    await waitFor(() => {
      expect(names()).toHaveLength(1);
    });
    await world.user.click(
      within(document.querySelector<HTMLElement>('[data-together]')!).getByRole('button', {
        name: 'Columns',
      }),
    );
    const section = screen.getByRole('dialog', { name: 'Columns' });
    expect(section).toHaveTextContent('Not over several clusters');
    expect(section).toHaveTextContent('Load');
    expect(section).toHaveTextContent('Read for one cluster at a time');
    // The choices of the single list came along without the column that is not here.
    expect(section).not.toHaveTextContent('Unavailable');
  });

  it('says who gives no rows at the count, and starts that one alone, on the press', async () => {
    readiness.set(US, 'DISCONNECTED');
    readiness.set(LAB, 'DISCONNECTED');
    const world = await mount();
    await together(world);
    // The button said that it connects prod-us.
    expect(world.start.mock.calls.map(([, key]) => key)).toEqual([US]);
    world.start.mockClear();
    world.say([EU, 'ready', 'a'], [US, 'notConnected']);
    await waitFor(() => {
      expect(footer()).toBe('1 Gear from prod-euprod-us gives no rows: not connected');
    });
    expect(world.start).not.toHaveBeenCalled();
    await world.user.click(screen.getByRole('button', { name: 'Connect' }));
    expect(world.start.mock.calls.map(([, key]) => key)).toEqual([US]);
  });

  it('has every reason behind Why, each read whole over its button, and one press for all that are not connected', async () => {
    readiness.set(US, 'DISCONNECTED');
    readiness.set(LAB, 'DISCONNECTED');
    const world = await mount();
    await together(world);
    fireEvent.keyDown(document, { code: 'KeyA', metaKey: true, altKey: true });
    await world.user.keyboard('lab{Enter}{Meta>}{Enter}{/Meta}');
    world.start.mockClear();
    world.say([EU, 'kindNotServed'], [US, 'notConnected'], [LAB, 'notConnected']);
    await world.user.click(await screen.findByRole('button', { name: 'Why' }));
    const menu = screen.getByRole('menu', { hidden: true });
    expect(menu).toHaveTextContent('Has no Gearsprod-eu');
    expect(menu).toHaveTextContent('Not connectedConnectprod-us');
    await world.user.click(
      within(menu).getByRole('menuitem', { name: /^Connect 2 clusters/, hidden: true }),
    );
    expect(world.start.mock.calls.map(([, key]) => key)).toEqual([US, LAB]);
  });

  it('has the button of the list itself behind Why too, and never leaves the name out beside another', async () => {
    const before = { ...NAMES };
    NAMES[US] = 'in';
    onTestFinished(() => {
      Object.assign(NAMES, before);
    });
    const world = await mount();
    fireEvent.keyDown(document, { code: 'KeyA', metaKey: true, altKey: true });
    await world.user.keyboard('in{Enter}{Meta>}{Enter}{/Meta}');
    await screen.findByRole('navigation', { name: 'Places' });
    world.say([EU, 'ready', 'a'], [US, 'needsSignIn']);
    world.end();
    await world.user.click(await screen.findByRole('button', { name: 'Why' }));
    const menu = screen.getByRole('menu', { hidden: true });
    expect(menu).toHaveTextContent('Needs sign-inSign inin');
    const opened = world.open.mock.calls.length;
    await world.user.click(
      within(menu).getByRole('menuitem', { name: /^Try again/, hidden: true }),
    );
    await waitFor(() => {
      expect(world.open.mock.calls.length).toBeGreaterThan(opened);
    });
  });

  it('gives the ticks of one page to no other that comes on screen meanwhile', async () => {
    const world = await mount();
    await together(world);
    fireEvent.keyDown(document, { code: 'KeyA', metaKey: true, altKey: true });
    await world.user.keyboard('lab{Enter}');
    expect(screen.getByRole('option', { name: /^lab,.* ticked/ })).toBeInTheDocument();
    // The list closes, as another window or a restored tab can bring another page.
    act(() => {
      world.tabs().close(world.tabs().getSnapshot().active ?? '');
    });
    expect(cell()).toHaveTextContent('prod-eu');
    expect(screen.queryByRole('option')).toBeNull();
    fireEvent.keyDown(document, { code: 'KeyA', metaKey: true, altKey: true });
    expect(screen.getByRole('option', { name: /^lab,.*not ticked/ })).toBeInTheDocument();
  });

  it('has both ways out for one that is too large: its own list, and to try it again', async () => {
    const world = await mount();
    await together(world);
    world.say([EU, 'ready', 'a'], [US, 'tooLarge']);
    await world.user.click(await screen.findByRole('button', { name: 'Why' }));
    const menu = screen.getByRole('menu', { hidden: true });
    expect(menu).toHaveTextContent('Too large for this list');
    expect(within(menu).getByRole('menuitem', { name: 'Open prod-us', hidden: true })).toBeTruthy();
    await world.user.click(
      within(menu).getByRole('menuitem', { name: /^Try again/, hidden: true }),
    );
    // Asked of the whole list: the host has no rows of this one to read again.
    expect(world.client.refresh).toHaveBeenCalledWith(undefined);
    expect(footer()).toContain('Trying prod-us again…');
  });

  it('says what came of a refresh for each: two answer, one refuses and one says nothing', async () => {
    const world = await mount();
    await together(world);
    const DEV = 'dev';
    fireEvent.keyDown(document, { code: 'KeyA', metaKey: true, altKey: true });
    await world.user.keyboard('lab{Enter}{Meta>}{Enter}{/Meta}');
    world.say([EU, 'ready', 'a'], [US, 'ready', 'b'], [LAB, 'ready', 'c'], [DEV, 'ready', 'd']);
    await waitFor(() => {
      expect(names()).toHaveLength(4);
    });
    await world.user.click(screen.getByRole('button', { name: /^Refresh/ }));
    expect(world.client.refresh).toHaveBeenCalledWith(undefined);
    world.say([EU, 'ready', 'a', 'a2'], [US, 'ready', 'b'], [LAB, 'denied'], [DEV, 'noAnswer']);
    await waitFor(() => {
      expect(names()).toHaveLength(3);
    });
    // The rows of the one that refused are gone, and the count is of the two that answered.
    expect(footer()).toMatch(/^3 Gears from 2 of 4 clusters/);
    expect(footer()).toContain('2 give no rows: lab, ');
    await world.user.click(screen.getByRole('button', { name: 'Why' }));
    const menu = screen.getByRole('menu', { hidden: true });
    expect(menu).toHaveTextContent('You may not list Gears there');
    expect(menu).toHaveTextContent('Did not answer');
    // Only the silent one can be tried again.
    expect(
      within(menu).getAllByRole('menuitem', { name: /^Try again/, hidden: true }),
    ).toHaveLength(1);
  });

  it.each([
    ['every connection confirmed its rows', 60_000, 'ready', 'Updated'],
    ['one did not confirm them', -60_000, 'ready', undefined],
    ['one stopped answering', 60_000, 'stale', undefined],
  ] as const)('says Updated of a refresh only where %s', async (_, later, state, word) => {
    const world = await mount();
    await together(world);
    world.say([EU, 'ready', 'a'], [US, 'ready', 'b']);
    await waitFor(() => {
      expect(names()).toHaveLength(2);
    });
    await world.user.click(screen.getByRole('button', { name: /^Refresh/ }));
    world.confirm({ [EU]: Date.now() + 60_000, [US]: Date.now() + later });
    world.say([EU, 'ready', 'a'], [US, state, 'b']);
    await act(async () => new Promise((resolve) => setTimeout(resolve, 900)));
    expect(screen.queryByText('Updated')?.textContent).toBe(word);
  });

  it('says once that not all rows are here, where one refused a part', async () => {
    const world = await mount();
    await together(world);
    world.refuse({ [US]: { dimension: 'zone', values: ['north'] } });
    world.say([EU, 'ready', 'a'], [US, 'ready', 'b']);
    await waitFor(() => {
      expect(footer()).toBe(
        '2 Gears from 2 clusters loadedprod-us: you may not list Gears in north',
      );
    });
  });

  it.each(['the call ends without its answer', 'it is tried again meanwhile'])(
    'says that a refresh did not finish where one connection stays silent: %s',
    async (how) => {
      const world = await mount();
      await together(world);
      world.confirm({ [EU]: Date.now() + 60_000 });
      const late = how === 'the call ends without its answer';
      world.say([EU, 'ready', 'a'], late ? [US, 'ready', 'b'] : [US, 'noAnswer']);
      vi.mocked(world.client.refresh).mockResolvedValueOnce(!late);
      await waitFor(() => {
        expect(names().length).toBeGreaterThan(0);
      });
      await world.user.click(screen.getByRole('button', { name: /^Refresh/ }));
      if (!late) {
        world.say([EU, 'ready', 'a'], [US, 'reading']);
        await act(async () => new Promise((resolve) => setTimeout(resolve, 900)));
        expect(screen.queryByText('Updated')).toBeNull();
        expect(screen.getByText('Refreshing…')).toBeInTheDocument();
        world.say([EU, 'ready', 'a'], [US, 'noAnswer']);
      }

      expect(await screen.findByText('Refresh did not finish')).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument();
      expect(screen.queryByText('Updated')).toBeNull();
    },
  );

  it('says that a refresh did not finish which one connection did not answer', async () => {
    const world = await mount();
    await together(world);
    world.say([EU, 'ready', 'a'], [US, 'ready', 'b']);
    vi.mocked(world.client.refresh).mockRejectedValueOnce(new Error('no answer'));
    await world.user.click(await screen.findByRole('button', { name: /^Refresh/ }));
    expect(await screen.findByText('Refresh did not finish')).toBeInTheDocument();
    expect(screen.queryByText('Updated')).toBeNull();
  });

  it('says each reason whole behind Why where two names are long and differ in their middle', async () => {
    const before = { ...NAMES };
    NAMES[EU] = 'payments-platform-production-central-1-with-a-very-long-name';
    NAMES[US] = 'payments-platform-production-central-2-with-a-very-long-name';
    onTestFinished(() => {
      Object.assign(NAMES, before);
    });
    const world = await mount();
    fireEvent.keyDown(document, { code: 'KeyA', metaKey: true, altKey: true });
    await world.user.keyboard('central-2{Enter}{Meta>}{Enter}{/Meta}');
    await screen.findByRole('navigation', { name: 'Places' });
    world.say([EU, 'notConnected'], [US, 'notConnected']);
    await world.user.click(await screen.findByRole('button', { name: 'Why' }));
    const menu = screen.getByRole('menu', { hidden: true });
    const said = within(menu)
      .getAllByRole('menuitem', { name: 'Connect', hidden: true })
      .map((item) => (item.textContent ?? '').replace('Connect', ''));
    expect(new Set(said).size).toBe(2);
    expect(said.every((name) => name.length > 4 && name.length <= 20)).toBe(true);
    expect(menu.textContent?.match(/Not connected/g)).toHaveLength(2);
  });

  it('keeps the rows of one that fell silent, and takes away those whose access ended', async () => {
    const world = await mount();
    await together(world);
    world.say([EU, 'ready', 'a'], [US, 'stale', 'b']);
    await waitFor(() => {
      expect(names()).toHaveLength(2);
    });
    expect(footer()).toContain('prod-us stopped answering, its 1 Gear is from then');
    // Its state was so then: no cell of it but the name keeps its color, and the row says of when it is.
    const old = document.querySelectorAll('[data-together] tbody tr')[1];
    expect(old.querySelectorAll('[data-stale="value"]')).toHaveLength(1);
    expect(old.querySelector('[data-ov-tip="b, prod-us, from before"]')).not.toBeNull();
    world.say([EU, 'ready', 'a'], [US, 'accessLost']);
    expect(names()).toEqual(['aprod-eu']);
    expect(footer()).toContain('your access to prod-us ended');
  });

  it('changes in place, and drops the ticks on Escape', async () => {
    const world = await mount();
    await together(world);
    const at = world.route();
    fireEvent.keyDown(document, { code: 'KeyA', metaKey: true, altKey: true });
    await world.user.keyboard('lab{Enter}{Escape}{Escape}');
    expect(world.client.change).not.toHaveBeenCalled();
    fireEvent.keyDown(document, { code: 'KeyA', metaKey: true, altKey: true });
    await world.user.keyboard('lab{Enter}');
    // A name is looked up in another app: the ticks are there on the way back.
    act(() => {
      window.dispatchEvent(new Event('blur'));
    });
    await world.user.keyboard('{Meta>}{Enter}{/Meta}');
    await waitFor(() => {
      expect(world.client.change).toHaveBeenCalledWith({ connections: [EU, US, LAB] });
    });
    expect(world.route()).toEqual(at);
    expect(cell()).toHaveTextContent('prod-eu + 2 more');
  });

  it('closes to the connection it came from, comes back, and is there after a restart without a start', async () => {
    const world = await mount();
    await together(world);
    fireEvent.keyDown(document, { code: 'KeyW', metaKey: true });
    expect(cell()).toHaveTextContent('prod-eu');
    expect(world.route()).toMatchObject({ params: { connection: EU } });
    fireEvent.keyDown(document, { code: 'KeyT', metaKey: true, shiftKey: true });
    expect(cell()).toHaveTextContent('prod-eu + prod-us');
    const text = await world.saved();
    readiness.set(US, 'DISCONNECTED');
    const again = await mount(text);
    await waitFor(() => {
      expect(cell()).toHaveTextContent('prod-eu + prod-us');
    });
    expect(again.open).toHaveBeenCalledTimes(1);
    expect(again.start).not.toHaveBeenCalled();
  });

  it('is kept by a window without the new frame, which says so in its tab, and is back when the frame is', async () => {
    const world = await mount();
    await together(world);
    const text = await world.saved();
    frame.on = false;
    const without = await mount(text);
    expect(without.open).not.toHaveBeenCalled();
    expect(screen.getByRole('main')).toHaveTextContent(
      'This list over several connections needs the new window layout. It is kept for it.',
    );
    // Something changes, so the window is saved.
    act(() => {
      without.tabs().pin(without.tabs().getSnapshot().active!, true);
    });
    const after = await without.saved();
    const [set] = JSON.parse(text ?? '{}').sets;
    expect(JSON.parse(after ?? '{}').sets).toEqual([
      expect.objectContaining({ id: set.id, connections: [EU, US], from: set.from }),
    ]);
    frame.on = true;
    const again = await mount(after);
    await waitFor(() => {
      expect(cell()).toHaveTextContent('prod-eu + prod-us');
    });
    expect(again.open).toHaveBeenCalledTimes(1);
  });

  it('has both rows of an object that two copied systems have with the same key: each with its tile, its choice, its menu and its target', async () => {
    const world = await mount();
    await together(world);
    world.say([EU, 'ready', 'twin'], [US, 'ready', 'twin']);
    await waitFor(() => {
      expect(names()).toEqual(['twinprod-eu', 'twinprod-us']);
    });
    const rows = [
      ...document.querySelectorAll<HTMLElement>('[data-together] tbody tr[data-ov-index]'),
    ];
    expect(
      rows.map((row) =>
        row
          .querySelector('[data-ov-part="avatar"]')
          ?.closest('[data-ov-tip]')
          ?.getAttribute('data-ov-tip'),
      ),
    ).toEqual(['twin, prod-eu', 'twin, prod-us']);
    for (const [at, name] of ['prod-eu', 'prod-us'].entries()) {
      await world.user.click(rows[at]);
      expect(rows.map((row) => row.ariaSelected ?? row.getAttribute('aria-selected'))).toEqual([
        String(at === 0),
        String(at === 1),
      ]);
      await world.user.click(screen.getByRole('button', { name: `Actions for twin, ${name}` }));
      expect(screen.getByRole('menu', { hidden: true })).toHaveTextContent(`In ${name}`);
      await world.user.keyboard('{Escape}');
    }
    for (const [at, connection] of [EU, US].entries()) {
      const place = cell().textContent;
      await world.user.click((await screen.findAllByRole('link', { name: 'twin' }))[at]);
      await waitFor(() => {
        expect(world.route()).toMatchObject({ params: { connection } });
      });
      expect(place).toContain('prod-eu + prod-us');
      // The list stays where it was, in its own place.
      await world.user.click(screen.getByRole('button', { name: /^prod-eu \+ prod-us/ }));
    }
  });

  it('has a row menu of its connection, and nothing in it that changes an object', async () => {
    const world = await mount();
    await together(world);
    world.say([EU, 'ready', 'a'], [US, 'ready']);
    await waitFor(() => {
      expect(names()).toHaveLength(1);
    });
    await world.user.click(screen.getByRole('button', { name: /^Actions for a/ }));
    const menu = screen.getByRole('menu', { hidden: true });
    expect(menu).toHaveTextContent('In prod-eu');
    expect(
      within(menu)
        .getAllByRole('menuitem', { hidden: true })
        .map((item) => item.textContent),
    ).toEqual(['Open in new tab', 'Copy name']);
  });
});
