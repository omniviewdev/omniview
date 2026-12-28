// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeAll, describe, expect, it } from 'vitest';
import { connection, createTwin, fakeConnections, filled } from '../credentials-page/testing';
import { createDataSourcesPage } from './DataSourcesPage';
import { source, tabStrip, world, type World } from './testing';
import type { Binding, CatalogSignal } from './types';

// Who reads a source, and where each connection reads a signal from.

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

afterEach(cleanup);

const flush = async () => {
  await act(async () => {
    for (let turn = 0; turn < 40; turn += 1) {
      await Promise.resolve();
    }
  });
};

const BOUND: Binding = {
  provider: { pluginId: 'alpha', connection: 'default' },
  datasource: 'ds-1',
  values: [],
};
const CLAIM = {
  provider: { pluginId: 'alpha', connectionId: 'default' },
  source: { datasourceUid: 'ds-1' },
  kind: 'series',
  inputs: ['cluster'],
};
const OWN = {
  provider: { pluginId: 'beta', connectionId: 'b-1' },
  source: { datasourceUid: '' },
  kind: 'series',
};
const SIGNAL: CatalogSignal = { id: 'cpu', display: 'CPU', ...CLAIM, alternatives: [OWN] };

async function openSource(over: World) {
  const made = world({ saved: [source('ds-1', 'Main')], ...over });
  const page = createDataSourcesPage({
    client: made.client,
    credentials: createTwin(filled(Date.UTC(2026, 9, 1))).client,
  });
  const connections = fakeConnections([
    connection('beta', 'b-1', 'East'),
    connection('alpha', 'a-1', 'Own'),
    connection('gamma', 'g-1', 'Deaf'),
  ]);
  render(
    <page.Page
      {...({
        connections: { store: connections.source },
        tabs: tabStrip().tabs,
      } as unknown as Parameters<typeof page.Page>[0])}
    />,
  );
  await flush();
  fireEvent.click(screen.getByRole('button', { name: 'Main' }));
  await flush();
  const east = () => within(screen.getByRole('group', { name: 'East' }));
  return { ...made, east };
}

const providers = [
  { pluginId: 'alpha', name: 'Alpha', connections: [{ connection: 'default', name: 'Built in' }] },
  { pluginId: 'beta', name: 'Beta', connections: [] },
];

describe('who reads a source', () => {
  it('names what the source is where it says what a ticked connection tells it, and not the built-in that serves it', async () => {
    await openSource({ providers });
    expect(
      screen.getByText(
        'Metrics server is told the names, kinds and scopes of what is in a ticked connection, and runs the queries of its charts.',
      ),
    ).toBeTruthy();
  });

  it("offers the connections of plugins that serve signals, and not the source's own plugin or one that serves none", async () => {
    await openSource({ providers });
    expect(screen.getByRole('group', { name: 'East' })).toBeTruthy();
    expect(screen.queryByRole('group', { name: 'Own' })).toBeNull();
    expect(screen.queryByRole('group', { name: 'Deaf' })).toBeNull();
  });

  it('binds at a press and shows it once the list says so, and asks before it removes a binding', async () => {
    const { client, east } = await openSource({ providers });
    expect(client.addBinding).not.toHaveBeenCalled();
    fireEvent.click(east().getByRole('checkbox', { name: 'East' }));
    await flush();
    expect(client.addBinding).toHaveBeenCalledWith(
      { plugin: 'beta', connection: 'b-1' },
      { plugin: 'alpha', connection: 'default' },
      'ds-1',
      undefined,
      true,
    );
    expect(east().getByRole<HTMLInputElement>('checkbox', { name: 'East' }).checked).toBe(true);
    fireEvent.click(east().getByRole('checkbox', { name: 'East' }));
    expect(client.removeBinding).not.toHaveBeenCalled();
    expect(screen.getByRole('dialog', { name: 'Remove this binding?' }).textContent).toContain(
      'cannot be entered again',
    );
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Remove' }));
    await flush();
    expect(client.removeBinding).toHaveBeenCalledWith(
      { plugin: 'beta', connection: 'b-1' },
      { plugin: 'alpha', connection: 'default' },
      'ds-1',
    );
  });

  it("asks the values that a bound connection's recipes read the source with", async () => {
    const { client, east } = await openSource({
      providers,
      bindings: { 'beta/b-1': [BOUND] },
      signals: [SIGNAL],
    });
    fireEvent.change(
      east().getByRole('textbox', { name: 'Name of this cluster in the source, for East' }),
      { target: { value: 'east-1' } },
    );
    fireEvent.click(east().getByRole('button', { name: 'Save values' }));
    await flush();
    expect(client.addBinding).toHaveBeenCalledWith(
      { plugin: 'beta', connection: 'b-1' },
      { plugin: 'alpha', connection: 'default' },
      'ds-1',
      [{ name: 'cluster', value: 'east-1' }],
      true,
    );
  });

  it('chooses one source that a connection reads from, for every signal it can, with single signals behind More', async () => {
    const memory: CatalogSignal = { ...SIGNAL, id: 'memory', display: 'Memory' };
    const { client, east } = await openSource({
      providers,
      bindings: { 'beta/b-1': [BOUND] },
      signals: [SIGNAL, memory],
    });
    expect(east().queryByRole('combobox', { name: 'CPU of East from' })).toBeNull();
    expect(east().getAllByRole('combobox')).toHaveLength(1);
    fireEvent.change(east().getByRole('combobox', { name: 'East reads from' }), {
      target: { value: JSON.stringify(['alpha', 'default', 'ds-1']) },
    });
    await flush();
    expect(client.setPreference.mock.calls).toEqual(
      ['cpu', 'memory'].map((signal) => [
        { plugin: 'beta', connection: 'b-1' },
        signal,
        { plugin: 'alpha', connection: 'default' },
        'ds-1',
      ]),
    );
    fireEvent.click(east().getByRole('button', { name: 'More' }));
    expect(east().getByRole('combobox', { name: 'CPU of East from' }).textContent).toContain(
      'Automatic',
    );
  });

  it('says whose definition a signal of another plugin is', async () => {
    const lent: CatalogSignal = { ...SIGNAL, id: 'gamma.cpu', by: 'gamma' };
    const { east } = await openSource({
      providers,
      bindings: { 'beta/b-1': [BOUND] },
      signals: [SIGNAL, lent],
    });
    fireEvent.click(east().getByRole('button', { name: 'More' }));
    expect(east().getByRole('combobox', { name: 'CPU from gamma of East from' })).toBeTruthy();
    expect(east().getByRole('combobox', { name: 'CPU of East from' })).toBeTruthy();
  });

  it('keeps a saved choice with its way back, though the catalogue answers nothing', async () => {
    const { client, east } = await openSource({
      providers,
      preferences: {
        'beta/b-1': [
          {
            signal: 'cpu',
            source: { pluginId: 'alpha', connection: 'default' },
            datasource: 'ds-1',
          },
        ],
      },
      signals: [{ ...SIGNAL, alternatives: [] }],
    });
    const from = east().getByRole('combobox', { name: 'East reads from' });
    expect(from.textContent).toContain('Main');
    fireEvent.change(from, { target: { value: 'automatic' } });
    await flush();
    expect(client.setPreference).toHaveBeenCalledWith(
      { plugin: 'beta', connection: 'b-1' },
      'cpu',
      null,
      '',
    );
  });
});
