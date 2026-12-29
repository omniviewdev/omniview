import type { ReactNode } from 'react';
import { MenuHost } from '@omniviewdev/kit';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { createTabsStore } from '../../shell';
import { createContributions } from '../../plugins/host/context/contributions';
import { registerHostPage } from '../hostPages';
import { Published } from '../../plugins/host/context/published';
import { makeNotices, manualClock } from '../core/notices/testing';
import { NoticesProvider } from '../notices/context';
import { createNoticesAnnouncer } from '../notices/host';
import { harness, inventoryEntry, registryFixture, settle } from './core/testing';
import type { InventoryEntry } from './core/types';
import { createPluginsPage, PLUGINS_ROUTE } from './PluginsPage';
import { ExtensionFactsContext } from './extensionFacts';

/** The page without the plugin host: it says it has no extension authority. */
function Hostless({ children }: { readonly children: ReactNode }) {
  return (
    <ExtensionFactsContext.Provider value={null}>
      <MenuHost>{children}</MenuHost>
    </ExtensionFactsContext.Provider>
  );
}

// What the page says when the confirm, and with it the actions of a plugin that is held back, is a chunk that never arrives.

vi.mock('./ConfirmUninstall', () => {
  throw new Error('the chunk could not be loaded');
});

async function mount(plugins: readonly InventoryEntry[]) {
  const h = harness(plugins);
  const definition = createPluginsPage({
    read: h.read,
    actions: h.actions,
    registry: registryFixture(),
    events: h.events.source,
  });
  registerHostPage(definition);
  const tabs = createTabsStore({
    contributions: createContributions({ plugins: h.entries, frames: new Published() }),
    newId: () => 't1',
  });
  const opened = tabs.open({ route: PLUGINS_ROUTE }, { how: 'new' });
  if (opened.status !== 'done') {
    throw new Error("the page's tab did not open");
  }

  const notices = makeNotices({}, manualClock());
  render(
    <QueryClientProvider client={new QueryClient()}>
      <NoticesProvider notices={{ store: notices.store, announcer: createNoticesAnnouncer() }}>
        <definition.Page
          tabs={tabs}
          tabId={opened.id}
          plugins={h.entries}
          onRetry={() => undefined}
          openPlugin={() => undefined}
        />
      </NoticesProvider>
    </QueryClientProvider>,
    { wrapper: Hostless },
  );
  await act(async () => {
    await settle();
  });
  return {
    h,
    titles: () => notices.store.getSnapshot().toasts.items.map((toast) => toast.record?.title),
  };
}

const NOT_LOADED = 'Part of the Plugins page didn’t load';

describe('a part of the page that does not load', () => {
  it('is said where the confirm of an uninstall was asked for', async () => {
    const { h, titles } = await mount([inventoryEntry('alpha')]);

    fireEvent.click(screen.getByRole('button', { name: /^More actions for/ }));
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Uninstall…', hidden: true }));

    await waitFor(() => {
      expect(titles()).toContain(NOT_LOADED);
    });
    expect(h.actions.uninstall).not.toHaveBeenCalled();
  });

  it('is said where the actions of a plugin that is held back would be', async () => {
    const { titles } = await mount([
      inventoryEntry('alpha', { phase: 'Failed', interrupted: 'restore' }),
    ]);

    await waitFor(() => {
      expect(titles()).toContain(NOT_LOADED);
    });
  });
});
