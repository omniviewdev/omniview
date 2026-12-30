// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { connection, createTwin, fakeConnections, filled } from '../../credentials-page/testing';
import { createDataSourcesPage } from '../DataSourcesPage';
import { FIXED, source, tabStrip, world, type World } from '../testing';

beforeAll(() => {
  const dialog = HTMLDialogElement.prototype as unknown as {
    showModal?: () => void;
    close?: () => void;
  };
  dialog.showModal ??= function showModal(this: HTMLDialogElement) {
    this.setAttribute('open', '');
  };

  dialog.close ??= function close(this: HTMLDialogElement) {
    this.removeAttribute('open');
  };
});

afterEach(cleanup);

const flush = async () => {
  await act(async () => {
    for (let turn = 0; turn < 60; turn += 1) {
      await Promise.resolve();
    }
  });
};

const EAST = connection('beta', 'b-1', 'East');
const WEST = connection('beta', 'b-2', 'West');
const BOUND = {
  provider: { pluginId: 'alpha', connection: 'default' },
  datasource: 'ds-1',
  values: [],
};

async function open(over: World = {}, listed = [EAST, WEST]) {
  // The fake reads `over` at each call, so that a test can change what the host answers.
  const made = world(
    Object.assign(over, {
      saved: [source('ds-1', 'Main')],
      fills: ['series'],
      bindings: { 'beta/b-1': [BOUND] },
      ...over,
    }),
  );
  const page = createDataSourcesPage({
    client: made.client,
    credentials: createTwin(filled(Date.UTC(2026, 9, 1))).client,
    limit: () => () => undefined,
  });
  const connections = fakeConnections(listed);
  // The window can be asked to load one plugin's connections. A test answers it, and may say that the load failed.
  const loads: Array<{
    readonly plugin: string;
    readonly answer: (failed?: boolean) => Promise<void>;
  }> = [];
  const read = connections.source.getSnapshot;
  let broken: ReturnType<typeof read> | undefined;
  Object.assign(connections.source, {
    getSnapshot: () => broken ?? read(),
    reload: async (plugin: string) =>
      new Promise<void>((done) => {
        loads.push({
          plugin,
          answer: async (failed = false) => {
            broken = failed ? { ...read(), failed: true } : undefined;
            await act(async () => {
              done();
            });
            await flush();
          },
        });
      }),
  });
  render(
    <page.Page
      {...({
        connections: { store: connections.source },
        tabs: tabStrip().tabs,
      } as unknown as Parameters<typeof page.Page>[0])}
    />,
  );
  await flush();
  return { ...made, connections, loads };
}

const press = async (element: HTMLElement) => {
  element.focus();
  fireEvent.click(element);
  await flush();
};

const toCoverage = async () => press(screen.getByRole('tab', { name: 'Coverage' }));
const cell = (name: string | RegExp) => screen.getByRole('button', { name });
const said = () =>
  screen
    .getAllByRole('button', { name: /^Metrics for / })
    .map((each) => each.getAttribute('aria-label'));
const primaries = () =>
  screen
    .queryAllByRole('button')
    .filter((button) => button.getAttribute('data-ov-variant') === 'primary')
    .map((button) => button.textContent);

describe('the Coverage tab', () => {
  it("is the page's second tab, and the switch of the layout stands at the end of the tabs' row, on Sources alone", async () => {
    await open();
    expect(screen.getByRole('tab', { name: /^Sources/ }).textContent).toBe('Sources 1');
    const tabs = screen.getByRole('tablist', { name: 'Data sources' });
    const layout = screen.getByRole('radiogroup', { name: 'Layout of Data sources' });
    expect(tabs.closest('[data-ov-part="tabs-box"]')?.parentElement?.contains(layout)).toBe(true);
    await toCoverage();
    expect(screen.queryByRole('radiogroup', { name: 'Layout of Data sources' })).toBeNull();
    expect(said()).toEqual(['Metrics for East: Main', 'Metrics for West: Nothing yet']);
    expect(primaries()).toEqual(['Add source']);
  });

  it('says of a connection that is not connected that nothing is known, and keeps what is shared of it', async () => {
    await open({}, [
      connection('beta', 'b-1', 'East', 'disconnected'),
      connection('beta', 'b-2', 'West', 'disconnected'),
    ]);
    await toCoverage();
    expect(said()).toEqual(['Metrics for East: Main', 'Metrics for West: Not known']);
  });

  it('forgets what was read of a connection that was not connected, and says nothing is missing until it is read again', async () => {
    let answer: (() => void) | undefined;
    let held = false;
    const { connections } = await open(
      {
        catalogue: async () => {
          if (held) {
            await new Promise<void>((done) => {
              answer = done;
            });
          }

          return [];
        },
      },
      [connection('beta', 'b-2', 'West', 'disconnected')],
    );
    await toCoverage();
    expect(said()).toEqual(['Metrics for West: Not known']);
    held = true;
    await act(async () => {
      connections.set([connection('beta', 'b-2', 'West')]);
    });
    await flush();
    expect(screen.queryByRole('button', { name: 'Metrics for West: Nothing yet' })).toBeNull();
    held = false;
    await act(async () => {
      answer?.();
    });
    await flush();
    expect(said()).toEqual(['Metrics for West: Nothing yet']);
  });

  it('adds a source for the connection of the place, and comes back with it', async () => {
    const { client } = await open();
    await toCoverage();
    await press(cell('Metrics for West: Nothing yet'));
    const panel = screen.getByRole('region', { name: 'Metrics for West' });
    expect(document.activeElement).toBe(panel);
    await press(within(panel).getByRole('button', { name: 'Connect a new source' }));
    await press(screen.getByRole('button', { name: 'Metrics server' }));
    await press(screen.getByRole('button', { name: 'Next' }));
    fireEvent.change(screen.getByRole('textbox', { name: /^Address/ }), {
      target: { value: 'https://metrics.example' },
    });
    await press(screen.getByRole('button', { name: 'Test' }));
    await press(screen.getByRole('button', { name: 'Next' }));
    expect(screen.getByRole<HTMLInputElement>('checkbox', { name: 'West' }).checked).toBe(true);
    expect(screen.getByRole<HTMLInputElement>('checkbox', { name: 'East' }).checked).toBe(false);
    await press(screen.getByRole('button', { name: 'Save source' }));
    expect(client.setUp.mock.calls[0]?.[3]).toEqual([
      { about: { plugin: 'beta', connection: 'b-2' }, values: [] },
    ]);
    expect(screen.getByRole('tab', { name: 'Coverage' }).getAttribute('aria-selected')).toBe(
      'true',
    );
    expect(cell('Metrics for West: Metrics server')).toBeTruthy();
  });

  it('shares a saved source with the connection of the place, and opens the source from there', async () => {
    const { client } = await open();
    await toCoverage();
    await press(cell('Metrics for West: Nothing yet'));
    const use = within(screen.getByRole('region', { name: 'Metrics for West' })).getByRole(
      'button',
      { name: 'Use here' },
    );
    expect(document.getElementById(use.getAttribute('aria-describedby')!)?.textContent).toBe(
      'Main',
    );
    await press(use);
    expect(client.addBinding).toHaveBeenCalledWith(
      { plugin: 'beta', connection: 'b-2' },
      { plugin: 'alpha', connection: 'default' },
      'ds-1',
      undefined,
      true,
    );
    expect(cell('Metrics for West: Main')).toBeTruthy();
    await press(
      within(screen.getByRole('region', { name: 'Metrics for West' })).getByRole('button', {
        name: 'Open',
      }),
    );
    expect(screen.getByRole('tab', { name: /^Sources/ }).getAttribute('aria-selected')).toBe(
      'true',
    );
    expect(screen.getByRole('region', { name: 'Main' })).toBeTruthy();
  });

  it('offers no source of a connection whose plugin reads none', async () => {
    await open({ fills: [], bindings: {} });
    await toCoverage();
    expect(said()).toEqual(['Metrics for East: Not available', 'Metrics for West: Not available']);
    await press(cell('Metrics for West: Not available'));
    const panel = screen.getByRole('region', { name: 'Metrics for West' });
    expect(within(panel).queryByRole('button', { name: 'Connect a new source' })).toBeNull();
    expect(within(panel).queryByRole('button', { name: 'Use here' })).toBeNull();
  });

  it('is walked with the arrows as one stop, and Escape gives the place its focus back', async () => {
    await open();
    await toCoverage();
    const east = cell('Metrics for East: Main');
    const west = cell('Metrics for West: Nothing yet');
    expect([east.tabIndex, west.tabIndex]).toEqual([0, -1]);
    east.focus();
    fireEvent.keyDown(east, { key: 'ArrowDown' });
    expect(document.activeElement).toBe(west);
    expect([east.tabIndex, west.tabIndex]).toEqual([-1, 0]);
    await press(west);
    fireEvent.keyDown(screen.getByRole('region', { name: 'Metrics for West' }), { key: 'Escape' });
    await flush();
    expect(screen.queryByRole('region', { name: 'Metrics for West' })).toBeNull();
    expect(document.activeElement).toBe(cell('Metrics for West: Nothing yet'));
  });

  it('finds one of many connections by its name, and offers no search of few', async () => {
    const many = Array.from({ length: 200 }, (_, at) =>
      connection('beta', `b-${String(at + 1)}`, `Cluster ${String(at + 1)}`),
    );
    await open({ bindings: {} }, many);
    await toCoverage();
    fireEvent.change(screen.getByRole('searchbox', { name: 'Search connections' }), {
      target: { value: 'ter 19' },
    });
    expect(screen.getAllByRole('button', { name: /^Metrics for / })).toHaveLength(11);
    cleanup();
    await open();
    await toCoverage();
    expect(screen.queryByRole('searchbox', { name: 'Search connections' })).toBeNull();
  });

  it('says that a plugin that is switched off is not running, and not that there is no connection', async () => {
    await open({ providers: [FIXED], notRunning: [{ plugin: 'beta', name: 'Beta' }] }, []);
    await toCoverage();
    expect(screen.getByText('Beta is not running')).toBeTruthy();
    expect(screen.queryByText('No connections')).toBeNull();
  });

  it('puts the focus back on the place when using a source there took the pressed button with it', async () => {
    await open();
    await toCoverage();
    await press(cell('Metrics for West: Nothing yet'));
    await press(screen.getByRole('button', { name: 'Use here' }));
    expect(screen.queryByRole('button', { name: 'Use here' })).toBeNull();
    expect(document.activeElement).toBe(cell('Metrics for West: Main'));
  });

  it('says in the name of a place that its source fails', async () => {
    await open({
      health: [
        {
          pluginId: 'alpha',
          connection: 'default',
          datasource: 'ds-1',
          lastGood: 0,
          since: 1,
          class: 'denied',
          stopped: [],
          unansweredSince: 0,
        },
      ],
    });
    await toCoverage();
    expect(said()[0]).toBe('Metrics for East: Main, Sign-in refused');
  });

  it('follows a source that another window deleted, when this one is looked at again', async () => {
    const { client } = await open();
    await toCoverage();
    expect(said()[0]).toBe('Metrics for East: Main');
    await client.remove({ plugin: 'alpha', connection: 'default' }, 'ds-1');
    await act(async () => {
      window.dispatchEvent(new Event('focus'));
    });
    await flush();
    expect(said()[0]).toBe('Metrics for East: Nothing yet');
  });

  /** The host says that a plugin changed phase, its answers being `answer` by then. */
  const hostSays = async (made: Awaited<ReturnType<typeof open>>, over: World, answer: World) => {
    Object.assign(over, answer);
    await act(async () => {
      made.says();
    });
    await flush();
  };

  const listedAs = async (made: Awaited<ReturnType<typeof open>>, listed: Array<typeof EAST>) => {
    await act(async () => {
      made.connections.set(listed);
    });
    await flush();
  };

  const GONE: World = { providers: [FIXED], notRunning: [{ plugin: 'beta', name: 'Beta' }] };
  const BACK: World = { providers: undefined, notRunning: [] };

  it('follows a plugin that is switched off, though its connections are still listed', async () => {
    const over: World = {};
    const made = await open(over, [EAST]);
    await toCoverage();
    await hostSays(made, over, GONE);
    expect(said()).toEqual(['Metrics for East: Not known']);
  });

  it('keeps the rows when the window drops them before the host says the plugin stopped, and says then that it is not running', async () => {
    const over: World = {};
    const made = await open(over, [
      connection('beta', 'b-1', 'East', 'disconnected'),
      connection('beta', 'b-2', 'West', 'disconnected'),
    ]);
    await toCoverage();
    // Switched off, not stopped yet: the host still answers that it runs, and nothing else would ask it again.
    await listedAs(made, []);
    expect(screen.queryByText('No connections')).toBeNull();
    expect(said()).toHaveLength(2);
    await hostSays(made, over, GONE);
    expect(screen.getByText('Beta is not running')).toBeTruthy();
    expect(screen.queryByText('No connections')).toBeNull();
    expect(said()).toEqual(['Metrics for East: Not known', 'Metrics for West: Not known']);
    expect(screen.getAllByText('Not running')).toHaveLength(2);
  });

  it('keeps the table while a plugin goes and comes back, and never says there is no connection before the window lists them again', async () => {
    const over: World = {};
    const made = await open(over);
    await toCoverage();
    await listedAs(made, []);
    await hostSays(made, over, GONE);
    expect(said()).toEqual(['Metrics for East: Not known', 'Metrics for West: Not known']);
    expect(screen.getByText('Beta is not running')).toBeTruthy();
    // It runs again, and the window has not listed them yet.
    await hostSays(made, over, BACK);
    expect(screen.queryByText('No connections')).toBeNull();
    expect(said()).toEqual(['Metrics for East: Checking', 'Metrics for West: Checking']);
    await listedAs(made, [EAST]);
    // What was listed again is what there is.
    expect(said()).toEqual(['Metrics for East: Main']);
  });

  /** Beta goes, its connections with it, and runs again with none listed yet. */
  const returned = async () => {
    const over: World = {};
    const made = await open(over, [EAST]);
    await toCoverage();
    await hostSays(made, over, GONE);
    await listedAs(made, []);
    await hostSays(made, over, BACK);
    expect(said()).toEqual(['Metrics for East: Checking']);
    expect(made.loads.map(({ plugin }) => plugin)).toEqual(['beta']);
    return made;
  };

  it('asks a plugin that is back for its connections once, and drops the kept rows when it answers that it has none', async () => {
    const { loads } = await returned();
    await loads[0].answer();
    expect(screen.queryAllByRole('button', { name: /^Metrics for / })).toHaveLength(0);
    expect(screen.getByText('No connections')).toBeTruthy();
    expect(loads).toHaveLength(1);
  });

  it('says that the connections of a plugin that is back could not be read, and asks again when told to', async () => {
    const { loads } = await returned();
    await loads[0].answer(true);
    expect(screen.getByText('connections could not be read')).toBeTruthy();
    expect(said()).toEqual(['Metrics for East: Not known']);
    expect(screen.queryByText('No connections')).toBeNull();
    await press(screen.getByRole('button', { name: 'Try again' }));
    expect(loads).toHaveLength(2);
    expect(said()).toEqual(['Metrics for East: Checking']);
    await loads[1].answer();
    expect(screen.getByText('No connections')).toBeTruthy();
  });

  it('asks nothing again of a connection that is not connected, or that takes no source, when the window is looked at', async () => {
    const { client } = await open({}, [EAST, connection('beta', 'b-2', 'West', 'disconnected')]);
    const settings = vi.spyOn(client, 'settings');
    const catalogue = vi.spyOn(client, 'catalogue');
    await act(async () => {
      window.dispatchEvent(new Event('focus'));
    });
    await flush();
    const asked = [...settings.mock.calls, ...catalogue.mock.calls].map(
      ([target]) => target.connection,
    );
    expect(asked).not.toContain('b-2');
    expect(asked).not.toContain('b-1');
  });
});
