import { MenuHost } from '@omniviewdev/kit';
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

// The window with its new frame, which only a build with its constant has: a row of places over the tabs of the one on screen, and no rail.
vi.mock('../../shell/newFrame', () => ({ NEW_FRAME: true }));

const EU = 'eu-0123456789';
const US = 'us-0123456789';
const LAB = 'lab-0123456789';
const NAMES: Readonly<Record<string, string>> = { [EU]: 'prod-eu', [US]: 'prod-us', [LAB]: 'lab' };
const plugin: PluginEntry = {
  id: 'acme',
  name: 'Acme plugin',
  phase: 'ready',
  contribution: acme(),
};

const PLUGINS = [plugin];

async function mount(
  tabs: ReadonlyArray<readonly [id: string, page: string, key: string]>,
  /** The one that is not connected, and does not come up. */
  down?: string,
) {
  const api: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => ({
      acme: [EU, US, LAB].map((id) => ({
        connection: { id, name: NAMES[id] },
        readiness: id === down ? 'DISCONNECTED' : 'CONNECTED',
      })),
    }),
    start: async () =>
      down === undefined ? { status: 'CONNECTED' } : { status: 'FAILED', error: 'No route to it' },
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
  };
  const session = openSession(
    memoryStorage().storage,
    JSON.stringify({
      version: SESSION_VERSION,
      tabs: {
        version: 3,
        active: tabs[0][0],
        recent: tabs.map(([id]) => id),
        tabs: tabs.map(([id, page, connection]) => ({
          id,
          route: { plugin: 'acme', contribution: page, params: { connection } },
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
    <MenuHost>
      <PluginHost
        plugins={{ getSnapshot: () => PLUGINS, subscribe: () => () => undefined }}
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
      />
    </MenuHost>,
  );
  await act(async () => Promise.resolve());
  return { user: userEvent.setup(), order: () => store?.getSnapshot().order ?? [] };
}

const faces = () => screen.queryAllByRole('tab').map((tab) => tab.getAttribute('aria-label'));
const place = (name: string) =>
  within(screen.getByRole('navigation', { name: 'Places' })).getByRole('button', {
    name: new RegExp(`^${name}\\b`),
  });
const cell = () => document.querySelector('[data-shell-part="headerCell"]');

beforeEach(() => {
  vi.spyOn(navigator, 'platform', 'get').mockReturnValue('MacIntel');
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const TABS = [
  ['eu', 'widgets', EU],
  ['us', 'widgets', US],
  ['us2', 'gadgets', US],
] as const;

describe('the window with its new frame', () => {
  it('has the tabs of the place on screen, the sidebar of its app and no rail', async () => {
    await mount(TABS);
    expect(place('prod-eu')).toHaveAttribute('aria-current', 'true');
    expect(cell()).toHaveTextContent('prod-eu');
    expect(screen.getAllByRole('tab')).toHaveLength(1);
    expect(await screen.findByRole('navigation', { name: 'Acme navigation' })).toBeVisible();
    expect(document.querySelector('[data-shell-part="rail"]')).toBeNull();
  });

  it('goes to another place and back by its last tab, and opens none', async () => {
    const { user, order } = await mount(TABS);
    await user.click(place('prod-us'));
    expect(faces()).toHaveLength(2);
    expect(cell()).toHaveTextContent('prod-us');
    await user.click(screen.getAllByRole('tab')[1]);
    await user.click(place('prod-eu'));
    await user.click(place('prod-us'));
    expect(screen.getAllByRole('tab')[1]).toHaveAttribute('aria-selected', 'true');
    expect(order()).toHaveLength(3);
  });

  it('stays at the place whose last tab is closed, and touches no other', async () => {
    const { order } = await mount(TABS);
    fireEvent.keyDown(document, { code: 'KeyW', metaKey: true });
    expect(cell()).toHaveTextContent('prod-eu');
    expect(screen.queryAllByRole('tab')).toHaveLength(0);
    expect(order()).toEqual(['us', 'us2']);
  });

  it('gives the keyboard to the page of a tab that is pressed', async () => {
    const { user } = await mount(TABS);
    await user.click(place('prod-us'));
    await user.click(screen.getAllByRole('tab')[1]);
    await waitFor(() => {
      expect(document.activeElement?.closest('[data-page-layer="shown"]')).not.toBeNull();
    });
  });

  it('gives the keyboard to the page of a place that is pressed', async () => {
    const { user } = await mount(TABS);
    await user.click(place('prod-us'));
    await waitFor(() => {
      expect(document.activeElement?.closest('[data-page-layer="shown"]')).not.toBeNull();
    });
  });

  it('gives the keyboard to the page of the place that is on screen when it is pressed again', async () => {
    const { user } = await mount(TABS);
    const inPage = () => document.activeElement?.closest('[data-shell-region="island"]');
    await user.click(place('prod-eu'));
    expect(inPage()).not.toBeNull();
    await user.click(place('Home'));
    await user.click(place('Home'));
    expect(inPage()).not.toBeNull();
  });

  it('gives the keyboard to the page once the last tab of the window was closed in the list of all tabs', async () => {
    // jsdom does not apply the browser's `:popover-open` display rule, and what is not shown takes no focus.
    const shown = document.createElement('style');
    shown.textContent = '[popover][data-test-popover-open] { display: block !important; }';
    document.head.append(shown);
    const { user, order } = await mount([
      ['eu', 'widgets', EU],
      ['us', 'widgets', US],
    ]);
    await user.click(await screen.findByRole('button', { name: /^All tabs/ }));
    await waitFor(() => {
      expect(screen.getByLabelText('Search tabs', { selector: 'input' })).toHaveFocus();
    });
    await user.keyboard('{ArrowDown}{Delete}{Delete}');
    expect(order()).toEqual([]);
    await waitFor(() => {
      expect(document.activeElement?.closest('[data-shell-region="island"]')).not.toBeNull();
    });
    shown.remove();
  });

  it.each([{}, { metaKey: true }])(
    'says that a connection chosen in the list did not open, pressed with %o',
    async (keys) => {
      const { user } = await mount([['eu', 'widgets', EU]], LAB);
      await user.click(screen.getByRole('button', { name: /^Switch from/ }));
      fireEvent.click(await screen.findByRole('option', { name: /^lab,/, hidden: true }), keys);
      expect(await screen.findByText(/^Couldn't open lab/)).toBeInTheDocument();
    },
  );

  it('counts the tabs that are drawn', async () => {
    const { user } = await mount(TABS);
    await user.click(place('prod-us'));
    fireEvent.keyDown(document, { code: 'Digit1', metaKey: true });
    expect(screen.getAllByRole('tab')[0]).toHaveAttribute('aria-selected', 'true');
    expect(cell()).toHaveTextContent('prod-us');
  });

  it('opens a connection that has no tab from the header cell, and leads to the app from Home', async () => {
    const { user } = await mount(TABS);
    await user.click(cell() ?? document.body);
    await user.click(screen.getByRole('option', { name: /^lab,/, hidden: true }));
    await waitFor(() => {
      expect(cell()).toHaveTextContent('lab');
    });
    await user.click(place('Home'));
    expect(cell()).toHaveTextContent('Home');
    await user.click(screen.getByRole('button', { name: /^Apps and pages/ }));
    await user.click(screen.getByRole('menuitem', { name: /^Acme/, hidden: true }));
    await waitFor(() => {
      expect(cell()).toHaveTextContent('lab');
    });
  });
});
