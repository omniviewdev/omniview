import { TooltipHost } from '@omniviewdev/kit';
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  within,
  type RenderResult,
} from '@testing-library/react';
import { Activity } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { HostPageProps } from '../../plugins/host/hostPages';
import { createDevPluginsPage } from './DevPluginsPage';
import { createDevPluginsStore, type DevPluginsStore } from './store';
import { createMemoryHost, devPlugin, stoppedPlugin, type MemoryHost } from './testing';

// The Dev plugins page over the in-memory host: what it draws for each state of the host's service and of a plugin, and what a person can do on it. The page decides nothing: its cards say what the host's descriptor says, in the host's order and with the host's reasons.
// jsdom lays nothing out, so what is asserted is what is drawn, what is read and listened to and when, and the calls made of the host.

const NOW = Date.parse('2026-12-08T10:32:00Z');

beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(NOW);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

const props = {
  tabs: {},
  tabId: 't1',
  plugins: { getSnapshot: () => [], subscribe: () => () => undefined },
  onRetry: vi.fn(),
  openPlugin: vi.fn(),
} as unknown as HostPageProps;

/** The host's promises have all run, inside React's `act`: time moves by nothing. */
async function settle(): Promise<void> {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(0);
  });
}

type Drawn = {
  readonly host: MemoryHost;
  readonly store: DevPluginsStore;
  readonly view: RenderResult;
};

async function drawn(
  plugins = [devPlugin({ id: 'orders', name: 'Orders', version: '1.2.0' })],
  ready = true,
): Promise<Drawn> {
  const host = createMemoryHost(plugins);
  const store = createDevPluginsStore({ client: host.client });
  const page = createDevPluginsPage(store);
  const view = render(
    <>
      <TooltipHost />
      <page.Page {...props} />
    </>,
  );
  if (ready) {
    await settle();
  }

  return { host, store, view };
}

const card = (id: string): HTMLElement => {
  const found = document.querySelector<HTMLElement>(`[data-dp-card="${id}"]`);
  if (found === null) {
    throw new Error(`No card for ${id}`);
  }

  return found;
};

describe('the page', () => {
  it("is registered as the host's Dev plugins page, a singleton in a frame, with the wrench the kit has for a tool", () => {
    const page = createDevPluginsPage(createDevPluginsStore({ client: createMemoryHost().client }));
    expect(page).toMatchObject({
      id: 'dev-plugins',
      title: 'Dev plugins',
      icon: 'wrench',
      layout: 'frame',
    });
    expect(page.singleton).toBeUndefined();
  });

  it('says it is loading until the first read ends, in a status named for what loads', async () => {
    const { view } = await drawn(undefined, false);
    expect(view.getByRole('status', { name: 'Loading dev plugins' })).toBeTruthy();
    await settle();
    expect(view.queryByRole('status', { name: 'Loading dev plugins' })).toBeNull();
  });

  it("has the page's one heading, which says its name alone, and a scroll region named for its content", async () => {
    const { view } = await drawn();
    expect(view.getByRole('heading', { level: 1, name: 'Dev plugins' })).toBeTruthy();
    expect(view.getByRole('region', { name: 'Dev plugins content' })).toBeTruthy();
  });

  it("says what to do when no plugin is linked, in the mock's words", async () => {
    const { view } = await drawn([]);
    expect(view.getByText('No plugin is linked for development')).toBeTruthy();
    expect(view.getByText(/Link a plugin from its folder with omniview dev/)).toBeTruthy();
    expect(document.querySelector('[data-dp-card]')).toBeNull();
  });

  it('says the first read failed, with the one command that leads out, and reads again when it is pressed', async () => {
    const host = createMemoryHost([devPlugin({ id: 'orders', name: 'Orders' })]);
    host.fail('list', new Error('unavailable'));
    const store = createDevPluginsStore({ client: host.client });
    const page = createDevPluginsPage(store);
    const view = render(<page.Page {...props} />);
    await settle();
    expect(view.getByText('Couldn\u2019t read the dev plugins')).toBeTruthy();
    fireEvent.click(view.getByRole('button', { name: 'Retry' }));
    await settle();
    expect(card('orders')).toBeTruthy();
  });

  it('says the worst state of the plugins in its header, as the chip of a card does, with no count', async () => {
    const { view } = await drawn([
      devPlugin({ id: 'a', name: 'Alpha' }),
      devPlugin({ id: 'b', name: 'Beta', phase: 'failed', error: 'The build failed.' }),
    ]);
    const header = view.getByRole('heading', { level: 1 }).closest('header') ?? view.container;
    expect(within(header).getByText('Failed')).toBeTruthy();
    expect(within(header).queryByText(/\d/)).toBeNull();
  });
});

describe('a card', () => {
  it("says the plugin's name and version, where it stands, and the facts its source has: where it is linked from, its dev server, its last build", async () => {
    await drawn();
    const orders = within(card('orders'));
    expect(orders.getByRole('heading', { level: 2, name: 'Orders' })).toBeTruthy();
    expect(orders.getByText('1.2.0')).toBeTruthy();
    expect(orders.getAllByText('Ready').length).toBeGreaterThan(0);
    expect(orders.getByText('Source').nextElementSibling?.textContent).toBe('/work/orders');
    expect(orders.getByText('Dev server').nextElementSibling?.textContent).toBe('127.0.0.1:5173');
    expect(orders.getByText('Last build').nextElementSibling?.textContent).toBe(
      '2m ago \u00b7 3.1 s',
    );
  });

  it("lists the host's stages in the page's words, in the host's order", async () => {
    await drawn([
      devPlugin({
        id: 'orders',
        name: 'Orders',
        stages: [
          { name: 'build', state: 'ready' },
          { name: 'ui', state: 'building' },
          { name: 'backend', state: 'pending' },
          { name: 'controllers', state: 'error' },
        ],
      }),
    ]);
    const stages = within(card('orders')).getByRole('list', { name: 'Stages' });
    expect(
      within(stages)
        .getAllByRole('listitem')
        .map((item) => item.textContent),
    ).toEqual(['BuildReady', 'InterfaceBuilding', 'BackendPending', 'ControllersFailed']);
  });

  it('leaves out the facts a source does not have: no dev server for a plugin with no interface, no build for one with no backend, no stages for one that is stopped', async () => {
    await drawn([
      devPlugin({ id: 'orders', name: 'Orders', ui: false, devServer: undefined }),
      stoppedPlugin({ id: 'billing', name: 'Billing', backend: false }),
    ]);
    expect(within(card('orders')).queryByText('Dev server')).toBeNull();
    expect(within(card('billing')).queryByText('Last build')).toBeNull();
    expect(within(card('billing')).queryByText('Stages')).toBeNull();
    expect(within(card('billing')).getByText('Source')).toBeTruthy();
  });

  it('says no build yet for a plugin with a backend that was never built', async () => {
    await drawn([stoppedPlugin({ id: 'billing', name: 'Billing' })]);
    expect(within(card('billing')).getByText('Last build').nextElementSibling?.textContent).toBe(
      'No build yet',
    );
  });

  it("offers the actions the host offers, in the host's order, each with its verb", async () => {
    await drawn();
    const names = within(card('orders'))
      .getAllByRole('button')
      .filter((button) => button.hasAttribute('data-dp-action'))
      .map((button) => button.textContent);
    expect(names).toEqual(['Restart', 'Rebuild', 'Reload', 'Stop']);
  });

  it('offers only Start to a plugin that is stopped, as the host does', async () => {
    await drawn([stoppedPlugin({ id: 'billing', name: 'Billing' })]);
    const names = within(card('billing'))
      .getAllByRole('button')
      .filter((button) => button.hasAttribute('data-dp-action'))
      .map((button) => button.textContent);
    expect(names).toEqual(['Start']);
  });

  it("keeps an action the host says cannot run now where it is, focusable, with the host's reason as its description, and does nothing when it is pressed", async () => {
    const { host } = await drawn([
      devPlugin({
        id: 'orders',
        name: 'Orders',
        phase: 'building',
        busy: 'rebuild',
        actions: [{ action: 'restart', disabled: 'A build is running.' }, { action: 'stop' }],
      }),
    ]);
    const restart = within(card('orders')).getByRole('button', { name: 'Restart' });
    expect(restart.getAttribute('aria-disabled')).toBe('true');
    expect(
      document.getElementById(restart.getAttribute('aria-describedby') ?? '')?.textContent,
    ).toBe('A build is running.');
    fireEvent.click(restart);
    await settle();
    expect(host.calls.filter((call) => call.startsWith('run:'))).toEqual([]);
  });

  it('asks the host to run an action when it is pressed, and reads the list after, and marks the action busy while the host runs it', async () => {
    const { host } = await drawn();
    const hold = host.hold('run');
    fireEvent.click(within(card('orders')).getByRole('button', { name: 'Rebuild' }));
    await settle();
    expect(host.calls).toContain('run:rebuild:orders');
    expect(
      within(card('orders')).getByRole('button', { name: 'Rebuild' }).getAttribute('aria-busy'),
    ).toBe('true');
    hold.release();
    await settle();
    expect(
      within(card('orders')).getByRole('button', { name: 'Rebuild' }).hasAttribute('aria-busy'),
    ).toBe(false);
    expect(host.calls.at(-1)).toBe('list');
  });

  it("says the host is running an action, whoever asked for it: the host's own `busy` marks the action", async () => {
    await drawn([
      devPlugin({
        id: 'orders',
        name: 'Orders',
        phase: 'building',
        busy: 'rebuild',
        actions: [{ action: 'rebuild' }, { action: 'stop' }],
      }),
    ]);
    expect(
      within(card('orders')).getByRole('button', { name: 'Rebuild' }).getAttribute('aria-busy'),
    ).toBe('true');
    expect(
      within(card('orders')).getByRole('button', { name: 'Stop' }).hasAttribute('aria-busy'),
    ).toBe(false);
  });

  it("says why a plugin failed, in the host's words, in an error of its own", async () => {
    await drawn([
      devPlugin({
        id: 'orders',
        name: 'Orders',
        phase: 'failed',
        error: 'Build failed: src/main.go:42:9: undefined: renderPage',
      }),
    ]);
    expect(
      within(card('orders')).getByText('Build failed: src/main.go:42:9: undefined: renderPage'),
    ).toBeTruthy();
    expect(card('orders').getAttribute('data-dp-phase')).toBe('failed');
  });

  it('says why an action failed, in a notice that says it as an alert and goes when it is dismissed', async () => {
    const { host } = await drawn();
    host.fail('run', {
      type: 'omniview:internal',
      title: 'Could not run',
      status: 409,
      detail: 'A build is running.',
    });
    fireEvent.click(within(card('orders')).getByRole('button', { name: 'Restart' }));
    await settle();
    const notice = within(card('orders')).getByRole('alert');
    expect(notice.textContent).toContain('Couldn\u2019t restart Orders. A build is running.');
    fireEvent.click(within(notice).getByRole('button', { name: 'Dismiss' }));
    expect(within(card('orders')).queryByRole('alert')).toBeNull();
  });
});

describe('the problems of a card', () => {
  const problems = [
    {
      source: 'go-build',
      severity: 'error',
      file: '/work/orders/src/main.go',
      location: 'src/main.go:42:9',
      line: 42,
      column: 9,
      message: 'undefined: renderPage',
    },
    {
      source: 'vite',
      severity: 'warning',
      file: '',
      location: '',
      line: 0,
      column: 0,
      message: 'A dependency is out of date.',
    },
  ];

  it('has no section when the plugin left none', async () => {
    await drawn();
    expect(within(card('orders')).queryByRole('button', { name: /Problems/ })).toBeNull();
  });

  it("lists them in the kit's list, the tool in its words and the place as the host said it, in a section that is open for a plugin that has errors and says what they come to", async () => {
    await drawn([
      devPlugin({
        id: 'orders',
        name: 'Orders',
        phase: 'failed',
        error: 'x',
        errors: 1,
        warnings: 1,
        problems,
      }),
    ]);
    const section = within(card('orders')).getByRole('button', { name: /Problems/ });
    expect(section.getAttribute('aria-expanded')).toBe('true');
    expect(section.textContent).toContain('1 error, 1 warning');
    const list = within(card('orders')).getByRole('list', { name: 'Problems of Orders' });
    const rows = within(list).getAllByRole('listitem');
    expect(rows.map((row) => row.textContent)).toEqual([
      'Error: undefined: renderPagesrc/main.go:42:9Go build',
      'Warning: A dependency is out of date.Vite',
    ]);
  });

  it('leaves the section closed for a plugin that has only warnings, which a person may open', async () => {
    await drawn([
      devPlugin({ id: 'orders', name: 'Orders', warnings: 1, problems: [problems[1] ?? {}] }),
    ]);
    const section = within(card('orders')).getByRole('button', { name: /Problems/ });
    expect(section.getAttribute('aria-expanded')).toBe('false');
    fireEvent.click(section);
    expect(within(card('orders')).getByRole('list', { name: 'Problems of Orders' })).toBeTruthy();
  });

  it('says how many the host holds that the page does not show', async () => {
    await drawn([
      devPlugin({ id: 'orders', name: 'Orders', errors: 1204, problems: [problems[0] ?? {}] }),
    ]);
    expect(within(card('orders')).getByText('and 1,203 more not shown')).toBeTruthy();
  });
});

describe('the output of a card', () => {
  it("reads nothing of the plugin's output while its section is closed, and listens to nothing of it", async () => {
    const { host } = await drawn();
    const section = within(card('orders')).getByRole('button', { name: 'Output' });
    expect(section.getAttribute('aria-expanded')).toBe('false');
    expect(host.listening().log).toBe(0);
    expect(host.calls).toEqual(['list']);
  });

  it("reads the last lines and listens to the host's output event once its section is open, with a log view named for the plugin, and lets go of both when it is closed", async () => {
    const { host } = await drawn();
    host.write('orders', ['compiling', 'done'], { quiet: true });
    const section = within(card('orders')).getByRole('button', { name: 'Output' });
    fireEvent.click(section);
    await settle();
    expect(within(card('orders')).getByRole('group', { name: 'Log, Orders output' })).toBeTruthy();
    expect(host.calls).toContain('tail:orders:1000');
    expect(host.listening().log).toBe(1);
    fireEvent.click(section);
    expect(host.listening().log).toBe(0);
  });

  it('reads the output again from the last lines when it is opened again: what came while it was closed is there', async () => {
    const { host } = await drawn();
    const section = within(card('orders')).getByRole('button', { name: 'Output' });
    fireEvent.click(section);
    await settle();
    fireEvent.click(section);
    host.write('orders', ['while it was closed'], { quiet: true });
    fireEvent.click(section);
    await settle();
    expect(host.calls.filter((call) => call.startsWith('tail:'))).toHaveLength(2);
  });
});

describe('what the page costs', () => {
  it('listens to the host while it is on screen, and lets go when it is hidden: React releases the effects of what it hides', async () => {
    const host = createMemoryHost([devPlugin({ id: 'orders', name: 'Orders' })]);
    const store = createDevPluginsStore({ client: host.client });
    const page = createDevPluginsPage(store);
    const view = render(
      <Activity mode="visible">
        <page.Page {...props} />
      </Activity>,
    );
    await settle();
    expect(host.listening().changed).toBe(1);
    view.rerender(
      <Activity mode="hidden">
        <page.Page {...props} />
      </Activity>,
    );
    expect(host.listening().changed).toBe(0);
    view.rerender(
      <Activity mode="visible">
        <page.Page {...props} />
      </Activity>,
    );
    expect(host.listening().changed).toBe(1);
  });

  it('draws the card of the plugin that changed and no other: the cards of the others are not touched', async () => {
    const { host, view } = await drawn([
      devPlugin({ id: 'a', name: 'Alpha' }),
      devPlugin({ id: 'b', name: 'Beta' }),
    ]);
    const alpha = card('a');
    const touched: string[] = [];
    const observer = new MutationObserver((records) => {
      for (const record of records) {
        const target =
          record.target instanceof Element ? record.target : record.target.parentElement;
        const owner = target?.closest('[data-dp-card]')?.getAttribute('data-dp-card');
        if (owner !== null && owner !== undefined) {
          touched.push(owner);
        }
      }
    });
    observer.observe(view.container, {
      subtree: true,
      childList: true,
      attributes: true,
      characterData: true,
    });
    act(() => {
      host.set([
        devPlugin({ id: 'a', name: 'Alpha' }),
        devPlugin({
          id: 'b',
          name: 'Beta',
          phase: 'building',
          busy: 'rebuild',
          actions: [{ action: 'stop' }],
        }),
      ]);
    });
    await settle();
    observer.takeRecords();
    observer.disconnect();
    expect(new Set(touched)).toEqual(new Set(['b']));
    expect(card('a')).toBe(alpha);
  });
});
