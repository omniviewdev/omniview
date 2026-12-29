import { Link } from '@omniviewdev/kit';
import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { installDialog } from '../../shell/palette/testing';
import { registerHostPage } from '../../shell/hostPages';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';

// A page of the host draws the kit's `Link`, which needs a `LinkProvider`: the window gives a host page the one a plugin's page has (`createLinkHandler`), for the plugin `host`. A link names a page of the host and its parameters, shows the address that
// opens it, and opens it through the tab model.

const none: readonly PluginEntry[] = Object.freeze([]);
const plugins = { getSnapshot: () => none, subscribe: () => () => undefined };
const noShells = Object.freeze([]);

function mount() {
  const props: PluginHostProps = {
    plugins,
    inventory: 'ready',
    link: { plugin: 'host', page: 'linking', connection: undefined, params: {} },
    onRetry: vi.fn(),
    onRetryInventory: vi.fn(),
    terminals: { shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } },
  };
  return { ...render(<PluginHost {...props} />), user: userEvent.setup() };
}

beforeEach(() => {
  installDialog();
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
  registerHostPage({
    id: 'linking',
    title: 'Linking',
    icon: 'network',
    singleton: false,
    Page: () => (
      <Link
        to={{
          page: 'target',
          params: { plugin: 'acme', connection: 'north', at: '1700000000000000' },
        }}
      >
        Open the target
      </Link>
    ),
  });
  registerHostPage({
    id: 'target',
    title: 'Target',
    icon: 'network',
    singleton: false,
    Page: ({ tabs, tabId }) => {
      const route = tabs.getSnapshot().tabs[tabId]?.location.route;
      return (
        <p data-testid="target-route">
          {JSON.stringify(route !== undefined && 'params' in route ? route.params : undefined)}
        </p>
      );
    },
  });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  window.location.hash = '';
});

describe('a link in a page of the host', () => {
  it('shows the address of the page it names, with the parameters it carries', async () => {
    mount();

    expect(
      (await screen.findByRole('link', { name: 'Open the target' })).getAttribute('href'),
    ).toBe('#/host/target?plugin=acme&connection=north&at=1700000000000000');
  });

  it('opens the page it names through the tab model, with its parameters', async () => {
    const { user } = mount();
    await user.click(await screen.findByRole('link', { name: 'Open the target' }));

    expect(JSON.parse((await screen.findByTestId('target-route')).textContent ?? '{}')).toEqual({
      plugin: 'acme',
      connection: 'north',
      at: '1700000000000000',
    });
  });
});
