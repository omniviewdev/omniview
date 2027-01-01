import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, onTestFinished, vi } from 'vitest';
import { ColumnLayoutsContext } from '../../page/columnLayout/useColumnLayout';
import { hostWindow } from '../../page/columnLayout/testing';
import { ExtensionAuthority } from '../../plugins/host/extensions/extensionAuthority';
import { ExtensionAuthorityContext } from '../../plugins/host/extensions/extensionAuthorityContext';
import { PluginHost, type PluginHostProps } from '../../plugins/host/PluginHost';
import type { PluginEntry } from '../../plugins/loader/pluginStore';
import { incompatibleFailure } from '../../plugins/loader/failure';
import { NO_ROUTE } from '../../plugins/host/pages/route';
import { acme, startedOn } from '../../plugins/testing';
import { ChromeItemsProvider } from '../chrome/hostItems';
import type { TabsStore } from '../index';
import { installDialog } from '../palette/testing';
import { available, fakeHost, gadgetUpdate, wireStatus, type FakeHost } from './testing';

// The window's wiring of updates, through the real window: the host's request opens the dialog, and a plugin's review closes it and opens the Plugins page on that plugin.

installDialog();
afterEach(cleanup);

const entries: readonly PluginEntry[] = [
  { id: 'acme', name: 'Acme plugin', phase: 'ready', contribution: acme() },
];
const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };

describe('the updates of the window', () => {
  it('closes the dialog and opens the Plugins page on the plugin to review', async () => {
    const host = fakeHost();
    host.held.plugins = { available: [gadgetUpdate], applied: [], failed: [] };
    const session = startedOn(entries)!;
    const routes: unknown[] = [];
    const props: PluginHostProps = {
      plugins,
      inventory: 'ready',
      link: NO_ROUTE,
      onRetry: vi.fn(),
      onRetryInventory: vi.fn(),
      updates: host.client,
      session: {
        ...session,
        attach: (parts) => {
          const tabs = parts.tabs as TabsStore;
          tabs.subscribe(() => {
            const { active } = tabs.getSnapshot();
            routes.push(
              active === null
                ? undefined
                : tabs.selectors.location(tabs.getSnapshot(), active)?.route,
            );
          });
          return session.attach(parts);
        },
      },
    };
    render(<PluginHost {...props} />);
    const user = userEvent.setup();

    await act(async () => {
      host.emit('update/open', { check: true });
    });
    const dialog = await screen.findByRole('dialog', { name: 'Software update' });
    await user.click(await within(dialog).findByRole('button', { name: /Review update/ }));

    await waitFor(() => {
      expect(routes).toContainEqual(
        expect.objectContaining({
          plugin: 'host',
          contribution: 'plugins',
          params: { plugin: 'gadget', version: '1.2.0', channel: 'stable' },
        }),
      );
    });
    expect(screen.queryByRole('dialog', { name: 'Software update' })).toBeNull();
  });

  it('offers the app update in the status bar, whose press opens the dialog and says nothing of itself', async () => {
    const host = fakeHost();
    const authority = new ExtensionAuthority();
    onTestFinished(() => {
      authority.dispose();
    });
    const { layouts } = hostWindow();
    render(
      <ColumnLayoutsContext value={layouts}>
        <ExtensionAuthorityContext value={authority}>
          <ChromeItemsProvider>
            <PluginHost
              plugins={plugins}
              inventory="ready"
              link={NO_ROUTE}
              onRetry={vi.fn()}
              onRetryInventory={vi.fn()}
              updates={host.client}
            />
          </ChromeItemsProvider>
        </ExtensionAuthorityContext>
      </ColumnLayoutsContext>,
    );
    const user = userEvent.setup();
    const bar = await screen.findByRole('contentinfo', { name: 'Status bar' });
    await act(async () => {
      host.changed(available());
    });

    await user.click(await within(bar).findByRole('button', { name: /Update available/ }));

    expect(await screen.findByRole('dialog', { name: 'Software update' })).toBeInTheDocument();
    expect(screen.queryByText(/Software update finished/)).toBeNull();

    await act(async () => {
      host.changed(wireStatus());
    });
    await waitFor(() => {
      expect(within(bar).queryByRole('button', { name: /Update available/ })).toBeNull();
    });
  });
});

// The page of a plugin that was built for another Omniview, as a person meets it on the first start after an upgrade: it says what to do and leads to the update itself.
describe('the page of an outdated plugin', () => {
  const outdated: readonly PluginEntry[] = [
    {
      id: 'acme',
      name: 'Acme plugin',
      phase: 'failed',
      failure: incompatibleFailure({ pluginProtocol: 1, accepted: { oldest: 2, newest: 2 } }),
    },
  ];

  function open(host: FakeHost, entries: readonly PluginEntry[] = outdated): void {
    const source = { getSnapshot: () => entries, subscribe: () => () => undefined };
    render(
      <PluginHost
        plugins={source}
        inventory="ready"
        link={{ plugin: 'acme', page: undefined, connection: undefined, params: {} }}
        onRetry={vi.fn()}
        onRetryInventory={vi.fn()}
        updates={host.client}
      />,
    );
  }

  it('offers no plugin update for one that needs a newer Omniview: the page says what to do', async () => {
    open(fakeHost(), [
      {
        id: 'acme',
        name: 'Acme plugin',
        phase: 'failed',
        failure: incompatibleFailure({
          pluginProtocol: 1,
          accepted: { oldest: 1, newest: 1 },
          minOmniview: { major: 0, minor: 37, patch: 0 },
        }),
      },
    ]);

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Needs Omniview 0.37 or newer. Update Omniview, or install an earlier version of this plugin.',
    );
    // The outdated page is a chunk of its own: were it asked for, it would have drawn its way to an update by now.
    await act(async () => {
      await import('../../plugins/host/pages/FirstStart');
    });
    expect(screen.queryByRole('button', { name: 'Check for updates' })).not.toBeInTheDocument();
  });

  it('reaches a working update in two presses where one is known', async () => {
    const host = fakeHost();
    host.held.plugins = { available: [{ ...gadgetUpdate, pluginID: 'acme', name: 'Acme plugin' }] };
    open(host);
    const user = userEvent.setup();
    await screen.findByRole('button', { name: 'Check for updates' });
    // The window reads the plugins' updates when the host says the plugins have loaded.
    await act(async () => {
      host.emit('plugin/init_complete');
    });

    const page = screen.getByRole('alert');
    const view = await within(page).findByRole('button', { name: 'View updates' });
    expect(page).toHaveTextContent('Update the plugin to use it.');
    await user.click(view);
    const dialog = await screen.findByRole('dialog', { name: 'Software update' });
    await user.click(await within(dialog).findByRole('button', { name: 'Update 1 plugin' }));

    await waitFor(() => {
      expect(host.client.install).toHaveBeenCalledOnce();
    });
  });

  it('says that there is no update for it, once the updates are read and hold none', async () => {
    const host = fakeHost();
    open(host);
    await screen.findByRole('button', { name: 'Check for updates' });
    await act(async () => {
      host.emit('plugin/init_complete');
    });

    await waitFor(() => {
      expect(screen.getByRole('alert')).toHaveTextContent('No update for it is available yet.');
    });
    expect(screen.getByRole('button', { name: 'Check for updates' })).toBeInTheDocument();
  });

  it.each([
    ['its own', 'acme', undefined],
    ['that of the plugin it waits for', 'cog', 'cog'],
  ])(
    'says that no update could be checked for, and never that there is none, where the lookup of %s failed',
    async (_name, failed, waitsFor) => {
      const host = fakeHost();
      host.held.plugins = {
        failed: [{ pluginID: failed, name: failed, message: 'The registry did not answer.' }],
      };
      open(host, [
        {
          id: 'acme',
          name: 'Acme plugin',
          phase: 'failed',
          failure: incompatibleFailure({
            pluginProtocol: 1,
            accepted: { oldest: 2, newest: 2 },
            waitsFor,
          }),
        },
      ]);
      await screen.findByRole('button', { name: 'Check for updates' });
      await act(async () => {
        host.emit('plugin/init_complete');
      });

      await waitFor(() => {
        expect(screen.getByRole('alert')).toHaveTextContent(
          'Omniview could not check for an update.',
        );
      });
      expect(screen.getByRole('alert')).not.toHaveTextContent('No update');
    },
  );

  it('offers to look for one where none is known', async () => {
    const host = fakeHost();
    open(host);
    const user = userEvent.setup();

    expect(await screen.findByRole('alert')).toHaveTextContent('Check for updates to use it.');
    await user.click(screen.getByRole('button', { name: 'Check for updates' }));

    await screen.findByRole('dialog', { name: 'Software update' });
    await waitFor(() => {
      expect(host.client.check).toHaveBeenCalledOnce();
    });
  });
});
