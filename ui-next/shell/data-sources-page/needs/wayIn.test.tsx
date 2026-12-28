// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { connection, createTwin, fakeConnections, filled } from '../../credentials-page/testing';
import { createDataSourcesPage } from '../DataSourcesPage';
import { askDataSources, takeAsk } from './ask';
import { source, tabStrip, world, type World } from '../testing';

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

afterEach(() => {
  cleanup();
  takeAsk();
});

const flush = async () => {
  await act(async () => {
    for (let turn = 0; turn < 40; turn += 1) {
      await Promise.resolve();
    }
  });
};

const click = async (name: string | RegExp) => {
  fireEvent.click(screen.getByRole('button', { name }));
  await flush();
};

const ABOUT = { plugin: 'beta', connection: 'b-1' };

async function open(over: World = {}) {
  const made = world(over);
  const page = createDataSourcesPage({
    client: made.client,
    credentials: createTwin(filled(Date.UTC(2026, 9, 1))).client,
    limit: () => () => undefined,
  });
  const window = tabStrip();
  render(
    <page.Page
      {...({
        connections: { store: fakeConnections([connection('beta', 'b-1', 'East')]).source },
        tabs: window.tabs,
      } as unknown as Parameters<typeof page.Page>[0])}
    />,
  );
  await flush();
  return made;
}

const choose = async () => {
  fireEvent.click(screen.getByRole('button', { name: 'Metrics server' }));
  await flush();
  await click('Next');
};

describe('the way in from a chart, on the page', () => {
  it('starts the wizard with the connection chosen, and goes back after the save', async () => {
    const back = vi.fn();
    askDataSources({ kind: 'add', about: ABOUT, back });
    const { client } = await open();

    expect(screen.getByRole('heading', { name: 'What do you want to connect?' })).toBeTruthy();
    await choose();
    fireEvent.change(screen.getByRole('textbox', { name: /^Address/ }), {
      target: { value: 'https://metrics.example' },
    });
    await click('Test');
    await click('Next');
    expect(screen.getByRole('checkbox', { name: 'East' })).toBeChecked();
    expect(back).not.toHaveBeenCalled();
    await click('Save source');

    expect(client.setUp.mock.calls[0]?.[3]).toEqual([{ about: ABOUT, values: [] }]);
    expect(back).toHaveBeenCalledOnce();
  });

  it('goes back when the person cancels, and takes an ask of a page that is already drawn', async () => {
    await open();
    const back = vi.fn();
    await act(async () => {
      askDataSources({ kind: 'add', about: ABOUT, back });
    });
    await flush();
    await click('Cancel');

    expect(back).toHaveBeenCalledOnce();
  });

  it('forgets the way back when what was asked for is discarded', async () => {
    const back = vi.fn();
    askDataSources({ kind: 'add', about: ABOUT, back });
    await open({ saved: [source('ds-1', 'Prod metrics')] });
    await choose();
    await click('Sources');
    await click('Discard');
    await click('Add source');
    await click('Cancel');

    expect(back).not.toHaveBeenCalled();
  });

  it('opens the source that it is asked to', async () => {
    askDataSources({
      kind: 'open',
      target: { plugin: 'alpha', connection: 'default' },
      id: 'ds-1',
    });
    await open({ saved: [source('ds-1', 'Prod metrics')] });

    expect(screen.getByRole('region', { name: 'Prod metrics' })).toBeTruthy();
  });
});
