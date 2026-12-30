import { Sheet } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { useState, type ReactElement } from 'react';
import { afterEach, expect, it } from 'vitest';
import { acme, answering, widgetPage } from '../testing';
import type { PluginEntry } from '../loader/pluginStore';
import type { OrganizationApi } from '../../shell/organization/contracts';
import type { ConnectionsApi } from './connections/api';
import { unusedVerbs } from './home/homeTesting';
import { cardHost } from './organization/cardTesting';
import { PluginHost } from './PluginHost';

// A plugin draws dialogs of its own over its page: the host says in each of them that the connection of the page is production.

afterEach(cleanup);

const quiet = (): undefined => undefined;
const modal = HTMLDialogElement.prototype as unknown as { showModal?: () => void };
modal.showModal ??= function showModal(this: HTMLDialogElement) {
  this.setAttribute('open', '');
};

async function pageWithADialog(
  connection: string | undefined,
  params: Readonly<Record<string, string>> = {},
  dialog: ReactElement = (
    <Sheet title="Uninstall web" onClose={quiet}>
      body
    </Sheet>
  ),
  state: Readonly<Record<string, unknown>> = { readiness: 'CONNECTED' },
) {
  const page = widgetPage('Widgets', (context) => ({
    ...answering([], 'Widgets')(context),
    layer: dialog,
  }));
  const entries: readonly PluginEntry[] = [
    {
      id: 'acme',
      name: 'Acme',
      phase: 'ready',
      contribution: acme({
        pages: {
          ...acme().pages,
          widgets: page,
          about: {
            kind: 'custom',
            scope: 'plugin',
            subject: 'key',
            title: 'Settings',
            icon: 'settings-2',
            Body: () => dialog,
          },
        },
      }),
    },
  ];
  const card = await cardHost().card('acme', 'q-1');
  const organization = {
    follow: () => quiet,
    opened: async () => undefined,
    followCard: (_plugin: string, key: string, told: (card: unknown) => void) => {
      // The host answers a moment after it is asked.
      void Promise.resolve().then(() => {
        told({
          ...card,
          kept: true,
          says: key === 'q-1' ? { word: 'Production', production: true } : {},
        });
      });
      return quiet;
    },
  };
  const api: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => ({
      acme: ['q-1', 'q-2'].map((id) => ({ connection: { id, name: id }, ...state })) as never,
    }),
    start: async () => ({ status: 'CONNECTED' }),
    onStatus: () => quiet,
    onSync: () => quiet,
    organization: organization as unknown as OrganizationApi,
  };
  render(
    <PluginHost
      plugins={{ getSnapshot: () => entries, subscribe: () => quiet }}
      inventory="ready"
      link={{
        plugin: 'acme',
        page: connection === undefined ? 'about' : 'widgets',
        connection,
        params,
      }}
      onRetry={quiet}
      onRetryInventory={quiet}
      connections={api}
    />,
  );
  await act(async () => {
    for (let turn = 0; turn < 60; turn += 1) {
      await Promise.resolve();
    }
  });
}

const drawn = async () => screen.findByRole('dialog', { name: 'Uninstall web' });

it('says that the connection of the page is production in a dialog that a plugin draws', async () => {
  await pageWithADialog('q-1');
  expect(await drawn()).toHaveAccessibleDescription('Production');
});

it('says nothing of a connection that nobody marked', async () => {
  await pageWithADialog('q-2');
  const dialog = await drawn();
  expect(dialog.querySelector('[data-shell-part="plate"]')).toBeNull();
});

it('says it of the connection that a page is about, as its settings are', async () => {
  await pageWithADialog(undefined, { key: 'q-1' });
  expect(await drawn()).toHaveAccessibleDescription('Production');
});

/** A command of a page that opens a dialog. */
function Command() {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button
        type="button"
        onClick={() => {
          setOpen(true);
        }}
      >
        Uninstall
      </button>
      {open ? (
        <Sheet title="Uninstall web" onClose={quiet}>
          body
        </Sheet>
      ) : null}
    </>
  );
}

it('knows the connection on screen before a question is asked, so that its first picture is right', async () => {
  await pageWithADialog('q-1', {}, <Command />);
  fireEvent.click(screen.getByRole('button', { name: 'Uninstall' }));
  // Nothing is waited for.
  expect(screen.getByRole('dialog', { name: 'Uninstall web' })).toHaveAccessibleDescription(
    'Production',
  );
});

it('says it in the question of the picker before a connection that failed and still runs is disconnected', async () => {
  await pageWithADialog('q-1', {}, <span />, {
    readiness: 'FAILED',
    readinessSince: '2026-12-07T14:32:00Z',
    readinessError: { type: 'x', title: 'Lost', status: 503, detail: 'Lost.', code: 'UNAVAILABLE' },
  });
  fireEvent.click(await screen.findByRole('button', { name: /^Connection: q-1/ }));
  fireEvent.click(screen.getByRole('option', { name: 'Disconnect q-1', hidden: true }));
  const dialog = await screen.findByRole('dialog', { name: 'Disconnect' });
  expect(dialog.querySelector('[data-shell-part="plate"]')).toHaveTextContent('Production');
});
