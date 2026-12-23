import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { PluginHost, type PluginHostProps } from '../../plugins/host/PluginHost';
import type { PluginEntry } from '../../plugins/host/pluginStore';
import { NO_ROUTE } from '../../plugins/host/route';
import { acme, startedOn } from '../../plugins/testing';
import type { TabsStore } from '../index';
import { installDialog } from '../palette/testing';
import { fakeHost, gadgetUpdate } from './testing';

// The window's wiring of updates, through the real window: the host's request opens the dialog, and a plugin's review closes it and opens the Plugins page on that plugin.

installDialog();
afterEach(cleanup);

const entries: readonly PluginEntry[] = [{ id: 'acme', name: 'Acme plugin', phase: 'ready', contribution: acme() }];
const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };

describe('the updates of the window', () => {
  it('closes the dialog and opens the Plugins page on the plugin to review', async () => {
    const host = fakeHost();
    host.held.plugins = { available: [gadgetUpdate], applied: [], failed: [] };
    const session = startedOn(entries)!;
    const routes: unknown[] = [];
    const props: PluginHostProps = {
      plugins, inventory: 'ready', link: NO_ROUTE, onRetry: vi.fn(), onRetryInventory: vi.fn(), updates: host.client,
      session: { ...session, attach: (parts) => {
        const tabs = parts.tabs as TabsStore;
        tabs.subscribe(() => {
          const { active } = tabs.getSnapshot();
          routes.push(active === null ? undefined : tabs.selectors.location(tabs.getSnapshot(), active)?.route);
        });
        return session.attach(parts);
      } },
    };
    render(<PluginHost {...props} />);
    const user = userEvent.setup();

    await act(async () => {
      host.emit('update/open', { check: true });
    });
    const dialog = await screen.findByRole('dialog', { name: 'Software update' });
    await user.click(await within(dialog).findByRole('button', { name: /Review update/ }));

    await waitFor(() => {
      expect(routes).toContainEqual(expect.objectContaining({ plugin: 'host', contribution: 'plugins', params: { plugin: 'gadget', version: '1.2.0', channel: 'stable' } }));
    });
    expect(screen.queryByRole('dialog', { name: 'Software update' })).toBeNull();
  });
});
