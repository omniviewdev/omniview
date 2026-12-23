// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { connection, createTwin, fakeConnections, filled, refusal, stored } from '../credentials-page/testing';
import { createDataSourcesPage } from './DataSourcesPage';
import type { Datasource, DatasourcesClient, Form, Provider } from './types';

const FORM: Form = {
  fields: [
    { name: 'url', display: 'URL', help: 'Where it answers.', type: 'url', required: true, choices: [] },
    { name: 'kind', display: 'Kind', help: '', type: 'choice', required: false, choices: ['one', 'two'] },
    { name: 'plain', display: 'Allow plain HTTP', help: '', type: 'boolean', required: false, choices: [] },
  ],
  credentialSlots: [{ name: 'token', origins: [] }],
};
const SAVED: Datasource = { id: 'ds-1', name: 'Main', credentialSlot: 'token', settings: [{ name: 'url', value: 'https://a.example' }] };
const FIXED: Provider = { pluginId: 'alpha', name: 'Alpha', connections: [{ connection: 'default', name: 'Built in' }] };

function world(over: { saved?: Datasource[]; providers?: Provider[]; save?: () => Promise<void>; droppedValues?: number; name?: string } = {}) {
  let saved = over.saved ?? [];
  const calls: string[] = [];
  const client: DatasourcesClient = {
    providers: async () => over.providers ?? [over.name === undefined ? FIXED : { ...FIXED, name: over.name }],
    settings: async () => FORM,
    list: async () => {
      calls.push('list');
      return { datasources: saved, droppedValues: over.droppedValues ?? 0 };
    },
    save: vi.fn(async (_target, datasource: Datasource) => {
      calls.push('save');
      await over.save?.();
      saved = [...saved, { ...datasource, id: 'ds-new' }];
    }),
    remove: vi.fn(async () => {
      saved = [];
    }),
    test: vi.fn(async () => ({ ok: false, issues: [{ field: 'url', code: 'unreachable' }] })),
  };
  return { client, calls };
}

const flush = async () => {
  await act(async () => {
    for (let turn = 0; turn < 30; turn += 1) {
      await Promise.resolve();
    }
  });
};

async function open(client: DatasourcesClient, twin = createTwin(filled(Date.UTC(2026, 9, 1)))) {
  const page = createDataSourcesPage({ client, credentials: twin.client });
  const connections = fakeConnections([connection('beta', 'b-1', 'East')]);
  const view = render(<page.Page {...({ connections: { store: connections.source } } as unknown as Parameters<typeof page.Page>[0])} />);
  await flush();
  return { view, twin };
}

const press = async (name: string | RegExp, within_ = screen as ReturnType<typeof within>) => {
  fireEvent.click(within_.getByRole('button', { name }));
  await flush();
};

const sheet = () => within(screen.getByRole('dialog'));
const fill = async (name: string, url: string) => {
  fireEvent.change(sheet().getByRole('textbox', { name: 'Name' }), { target: { value: name } });
  fireEvent.change(sheet().getByRole('textbox', { name: 'URL' }), { target: { value: url } });
  await flush();
};

beforeAll(() => {
  // jsdom has no `showModal` or `close`, which a sheet uses: stand-ins that set and remove the attribute, as the markup would.
  const proto = HTMLDialogElement.prototype as unknown as { showModal?: () => void; close?: () => void };
  proto.showModal ??= function showModal(this: HTMLDialogElement) {
    this.setAttribute('open', '');
  };

  proto.close ??= function close(this: HTMLDialogElement) {
    this.removeAttribute('open');
  };
});
afterEach(cleanup);

describe('the Data sources page', () => {
  it('keeps the form as typed when the person does not confirm, and says the host\'s sentence', async () => {
    const { client } = world({ save: async () => Promise.reject(refusal('omniview:signals/refused', 'FORBIDDEN', 403, 'The change was not confirmed.')) });
    await open(client);
    await press('Add data source');
    await fill('Mine', 'https://a.example');
    await press('Save', sheet());

    expect(sheet().getByRole('textbox', { name: 'Name' })).toHaveValue('Mine');
    expect(sheet().getByRole('textbox', { name: 'URL' })).toHaveValue('https://a.example');
    expect(screen.getByRole('dialog')).toHaveTextContent('The change was not confirmed.');
  });

  it('runs no second call on a connection while one runs', async () => {
    let finish!: () => void;
    const { client } = world({ save: async () => new Promise<void>((resolve) => {
      finish = resolve;
    }) });
    await open(client);
    await press('Add data source');
    await fill('Mine', 'https://a.example');
    await press('Save', sheet());
    await press('Save', sheet());
    await press('Test', sheet());

    expect(client.save).toHaveBeenCalledTimes(1);
    expect(client.test).not.toHaveBeenCalled();
    await act(async () => {
      finish();
    });
    await flush();
  });

  it('lists again after a save whose outcome is not known', async () => {
    const { client, calls } = world({ save: async () => Promise.reject(refusal('omniview:signals/refused', 'UNAVAILABLE', 503, 'The plugin did not say whether it was saved.')) });
    await open(client);
    calls.length = 0;
    await press('Add data source');
    await fill('Mine', 'https://a.example');
    await press('Save', sheet());

    expect(calls).toEqual(['save', 'list']);
  });

  it.each([
    ['the datasource, where the host fixes the connection', 'alpha', /Built in/, 'ds-new'],
    ['the connection, otherwise', 'beta', /East/, 'b-1'],
  ])('offers a credential only for a saved datasource, and binds it to %s', async (_, plugin, region, target) => {
    const { client } = world({ providers: [plugin === 'alpha' ? FIXED : { pluginId: 'beta', name: 'Beta', connections: [] }] });
    const now = Date.UTC(2026, 9, 1);
    const twin = createTwin({
      ...filled(now),
      plugins: [{ id: plugin, name: plugin, running: true }],
      credentials: { [plugin]: [stored({ id: 'cr-a', label: 'api token', type: 'core.bearer/v1', created: '2026-11-20T08:00:00.000Z', updated: '2026-11-20T08:00:00.000Z' })] },
      bindings: {},
      declarations: { [plugin]: { reason: '', maxLabelBytes: 64, types: [], slots: [{ name: 'token', title: 'Token', description: '', accepts: ['core.bearer/v1'] }] } },
    });
    await open(client, twin);
    expect(screen.queryByRole('button', { name: /^Credential for/ })).toBeNull();

    await press('Add data source', within(screen.getByRole('region', { name: region })));
    await fill('Mine', 'https://a.example');
    fireEvent.change(sheet().getByRole('combobox', { name: /Credential slot/ }), { target: { value: 'token' } });
    await flush();
    await press('Save', sheet());
    await press('Credential for Mine');
    // Nothing is bound until the person confirms in the sheet.
    expect(twin.calls.filter((call) => call.name === 'bind')).toHaveLength(0);
    fireEvent.change(sheet().getByRole('combobox', { name: /Credential/ }), { target: { value: 'cr-a' } });
    await flush();
    await press('Bind', sheet());

    expect(twin.calls.filter((call) => call.name === 'bind')).toMatchObject([{ plugin, connection: target, slot: 'token', credential: 'cr-a' }]);
  });

  it('shows a plugin\'s words as text', async () => {
    const { client } = world({ name: '<img src=x onerror=alert(1)>', saved: [{ ...SAVED, name: '<b>bold</b>' }] });
    const { view } = await open(client);

    expect(view.container.querySelector('img, b')).toBeNull();
    expect(view.container).toHaveTextContent('<img src=x onerror=alert(1)>');
    expect(view.container).toHaveTextContent('<b>bold</b>');
  });

  it('has no field for a secret and says how many values the host left out', async () => {
    const { client } = world({ saved: [SAVED], droppedValues: 2 });
    const { view } = await open(client);
    await press('Edit Main');

    expect(view.baseElement.querySelector('input[type="password"]')).toBeNull();
    expect(view.baseElement).toHaveTextContent('2 values were left out for reading as secrets.');
    expect(sheet().getByRole('textbox', { name: 'URL' })).toHaveValue('https://a.example');
  });

  it('says what a test found at its field, and deletes only through the host', async () => {
    const { client } = world({ saved: [SAVED] });
    await open(client);
    await press('Edit Main');
    await press('Test', sheet());
    expect(screen.getByRole('dialog')).toHaveTextContent('It could not be reached.');
    await press('Cancel', sheet());

    await press('Delete Main');
    expect(client.remove).toHaveBeenCalledWith({ plugin: 'alpha', connection: 'default' }, 'ds-1');
    expect(screen.queryByText('Main')).toBeNull();
  });
});
