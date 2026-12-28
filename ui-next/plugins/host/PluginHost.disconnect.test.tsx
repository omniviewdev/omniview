import { act, cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createPanelStore } from '../../shell';
import { acme } from '../testing';
import type { ConnectionsApi, StateRecord } from './connections/api';
import { ConnectionQuestion } from './connections/ConnectionQuestion';
import { createQuestions } from './connections/questions';
import { unusedVerbs } from './home/homeTesting';
import { PluginHost } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';

// Disconnect is where a person looks for it: a row of the palette for each connected connection, and the last row of the header's connection picker. Both ask the question the plugin's own command asks.

afterEach(cleanup);

// jsdom has no modal dialog: a stand-in that opens the element, as the attribute does (the question is one).
const modal = HTMLDialogElement.prototype as unknown as { showModal?: () => void };
modal.showModal ??= function showModal(this: HTMLDialogElement) {
  this.setAttribute('open', '');
};

const entries: readonly PluginEntry[] = [
  { id: 'acme', name: 'Acme plugin', phase: 'ready', contribution: acme() },
];
const record = (id: string, readiness: StateRecord['readiness']): StateRecord => ({
  connection: { id, name: id },
  readiness,
});

async function mount(connection: string, records: readonly StateRecord[]) {
  const api: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => Promise.resolve({ acme: records }),
    start: async () => Promise.resolve({ status: 'CONNECTED' }),
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
  };
  const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };
  render(
    <PluginHost
      plugins={plugins}
      inventory="ready"
      link={{ plugin: 'acme', page: 'widgets', connection, params: {} }}
      onRetry={() => undefined}
      onRetryInventory={() => undefined}
      panel={createPanelStore()}
      connections={api}
    />,
  );
  await act(async () => Promise.resolve());
  return userEvent.setup();
}

const asked = async (name: string): Promise<void> => {
  const dialog = await screen.findByRole('dialog', { name: 'Disconnect' }, { timeout: 4000 });
  expect(dialog.textContent).toContain(`of ${name} will lose the connection.`);
};

describe('disconnect', () => {
  it('is the last row of the connection picker while the connection is connected, and asks', async () => {
    const user = await mount('north', [
      record('north', 'CONNECTED'),
      record('south', 'DISCONNECTED'),
    ]);
    await user.click(
      await screen.findByRole('button', { name: /^Connection: north/ }, { timeout: 4000 }),
    );
    // The row says which connection: under the last one of the list it would read as that one's.
    await user.click(screen.getByRole('option', { name: 'Disconnect north', hidden: true }));
    await asked('north');
  });

  it('marks how many of the tabs it reaches hold unsaved changes', async () => {
    const questions = createQuestions();
    render(<ConnectionQuestion questions={questions} />);
    act(() => {
      void questions.ask(
        {
          title: 'Disconnect',
          icon: 'unplug',
          tone: 'danger',
          subject: { name: 'north', kind: 'Connection' },
          message: '3 open tabs of north will lose the connection.',
          unsaved: 2,
          confirmLabel: 'Disconnect',
        },
        async () => ({ ok: true }),
      );
    });
    expect((await screen.findByRole('dialog', { name: 'Disconnect' })).textContent).toContain(
      '2 with unsaved changes',
    );
  });

  it('is not in the picker of a connection that is not connected', async () => {
    const user = await mount('south', [
      record('north', 'CONNECTED'),
      record('south', 'DISCONNECTED'),
    ]);
    await user.click(
      await screen.findByRole('button', { name: /^Connection: south/ }, { timeout: 4000 }),
    );
    expect(screen.getByRole('option', { name: /north/, hidden: true })).toBeTruthy();
    expect(screen.queryByRole('option', { name: /^Disconnect/, hidden: true })).toBeNull();
  });

  it('is a row of the palette for each connected connection, and asks', async () => {
    const user = await mount('north', [
      record('north', 'CONNECTED'),
      record('south', 'DISCONNECTED'),
    ]);
    await screen.findByRole('button', { name: /^Connection: north/ }, { timeout: 4000 });
    await user.keyboard('{Control>}k{/Control}');
    await user.type(await screen.findByRole('combobox'), 'disconnect');
    const rows = await screen.findByRole('listbox');
    await vi.waitFor(() => {
      expect(within(rows).getByRole('option', { name: /Disconnect north/ })).toBeTruthy();
    });
    expect(within(rows).queryByRole('option', { name: /Disconnect south/ })).toBeNull();
    await user.keyboard('{Enter}');
    await asked('north');
  });
});
