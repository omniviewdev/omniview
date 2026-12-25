import { act, cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it } from 'vitest';
import type { ConnectionsApi, StateRecord } from './api';
import { unusedVerbs } from '../homeTesting';
import { MovedConnection } from './MovedConnection';
import { createConnectionsStore } from './store';

const SENTENCE = 'This connection now points at another cluster.';

function host(first: StateRecord) {
  let record = first;
  const asked: string[] = [];
  const api: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => ({ acme: [record] }),
    start: async () => {
      asked.push('start');
      record = { ...record, readiness: 'CONNECTED' };
      return { status: 'CONNECTED' };
    },
    accept: async (_plugin: string, _key: string, move: string) => {
      asked.push(`accept ${move}`);
      record = { ...record, readiness: 'DISCONNECTED', moved: false, moveID: undefined };
    },
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
  };
  return {
    asked,
    store: createConnectionsStore(api),
    says: (next: StateRecord) => {
      record = next;
    },
  };
}

const connected: StateRecord = { connection: { id: 'north', name: 'North' }, readiness: 'CONNECTED' };
const moved: StateRecord = { ...connected, readiness: 'DISCONNECTED', moved: true, moveID: 'move-1' };

afterEach(cleanup);

describe('the page of a connection that now points elsewhere', () => {
  it('says so over the page, which keeps what was typed in it, and connects again only when asked', async () => {
    const h = host(connected);
    await h.store.refresh();
    render(<MovedConnection store={h.store} plugin="acme" connection="north"><input aria-label="Draft" /></MovedConnection>);
    const user = userEvent.setup();
    const draft = screen.getByRole('textbox', { name: 'Draft' });
    await user.type(draft, 'replicas: 3');
    expect(screen.queryByRole('status')).toBeNull();

    h.says(moved);
    await act(async () => h.store.changed());
    expect((await screen.findByRole('status')).textContent).toBe(`${SENTENCE} Port forwards on it are stopped.Reconnect`);
    expect(screen.getByRole('textbox', { name: 'Draft' })).toBe(draft);

    // Nothing of the window starts it on its own.
    await act(async () => {
      await expect(h.store.connect('acme', 'north')).resolves.toEqual({ status: 'failed', state: 'failed', reason: SENTENCE, moved: true });
    });
    expect(h.asked).toEqual([]);

    await user.click(screen.getByRole('button', { name: 'Reconnect' }));
    expect(h.asked).toEqual(['accept move-1', 'start']);
    expect(screen.queryByRole('status')).toBeNull();
    expect((draft as HTMLInputElement).value).toBe('replicas: 3');
  });
});
