// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { bound, connection, createTwin, fakeConnections, filled, refusal, stored, type Twin } from '../credentials-page/testing';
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

function world(over: { saved?: Datasource[]; providers?: Provider[]; notRunning?: string[]; save?: () => Promise<void>; droppedValues?: number; name?: string } = {}) {
  let saved = over.saved ?? [];
  const calls: string[] = [];
  const client = {
    bindings: async () => [],
    addBinding: async () => undefined,
    removeBinding: async () => undefined,
    preferences: async () => [],
    setPreference: async () => undefined,
    signals: async () => [],
    providers: async () => over.providers ?? [over.name === undefined ? FIXED : { ...FIXED, name: over.name }],
    notRunning: async () => over.notRunning ?? [],
    settings: async (_target: { readonly plugin: string }) => FORM,
    list: async (_target: { readonly plugin: string }) => {
      calls.push('list');
      return { datasources: saved, droppedValues: over.droppedValues ?? 0 };
    },
    save: vi.fn(async (_target, datasource: Datasource) => {
      calls.push('save');
      await over.save?.();
      saved = datasource.id === '' ? [...saved, { ...datasource, id: 'ds-new' }] : saved.map((each) => (each.id === datasource.id ? datasource : each));
    }),
    remove: vi.fn(async () => {
      saved = [];
    }),
    test: vi.fn(async (_target: unknown, _datasource: Datasource) => ({ ok: false, issues: [{ field: 'url', code: 'unreachable' }] })),
  } satisfies DatasourcesClient;
  return { client, calls };
}

const flush = async () => {
  await act(async () => {
    for (let turn = 0; turn < 30; turn += 1) {
      await Promise.resolve();
    }
  });
};

async function open(client: DatasourcesClient, twin = createTwin(filled(Date.UTC(2026, 9, 1))), listed = [connection('beta', 'b-1', 'East')]) {
  const page = createDataSourcesPage({ client, credentials: twin.client });
  const connections = fakeConnections(listed);
  const view = render(<page.Page {...({ connections: { store: connections.source } } as unknown as Parameters<typeof page.Page>[0])} />);
  await flush();
  return { view, twin };
}

/** A plugin `alpha` with one credential and one slot, `token`; bound to `target` where one is named. */
function credentialWorld(plugin: string, target?: string, origins: string[] = []): Twin {
  const at = '2026-11-20T08:00:00.000Z';
  return createTwin({
    ...filled(Date.UTC(2026, 9, 1)),
    plugins: [{ id: plugin, name: plugin, running: true }],
    credentials: { [plugin]: [stored({ id: 'cr-a', label: 'api token', type: 'core.bearer/v1', created: at, updated: at })] },
    bindings: target === undefined ? {} : { [plugin]: [bound(target, 'token', 'cr-a')] },
    declarations: { [plugin]: { reason: '', maxLabelBytes: 64, types: [], slots: [{ name: 'token', title: `API access ${origins.join('')}`.trim(), description: '', accepts: ['core.bearer/v1'] }] } },
  });
}

const region = (name: RegExp) => within(screen.getByRole('region', { name }));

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
  // Off, failed, still starting: the page says only what holds of each.
  it('says that the plugin with data sources is not running, and where to look', async () => {
    // A start without plugins: no plugin serves, and none lists a connection.
    await open(world({ providers: [], notRunning: ['Grafana'] }).client, undefined, []);

    expect(screen.getByText('Grafana is not running')).toBeInTheDocument();
    expect(screen.getByText('Its data sources can be set up once it runs. See the Plugins page.')).toBeInTheDocument();
    expect(screen.queryByText('No data sources to set up')).not.toBeInTheDocument();
  });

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

  it('says which credential a data source has, and after a save that lost it, to bind it again', async () => {
    const twin = credentialWorld('alpha', 'ds-1');
    const { client } = world({ saved: [SAVED], save: async () => {
      // The plugin forgets the token with the change of address, and no event says so.
      twin.set({ bindings: {} });
    } });
    await open(client, twin);
    expect(region(/Built in/).getByText('Credential: api token')).toBeVisible();

    await press('Edit Main');
    fireEvent.change(sheet().getByRole('textbox', { name: 'URL' }), { target: { value: 'https://b.example' } });
    await press('Save', sheet());

    expect(region(/Built in/).getByText('No credential')).toBeVisible();
    expect(screen.getByRole('region', { name: /Built in/ })).toHaveTextContent('Bind the credential again.');
  });

  it('shows where the credential goes before it is bound, plain HTTP in words', async () => {
    const { client } = world({ saved: [{ ...SAVED, settings: [{ name: 'url', value: 'http://metrics.example:9090/api' }] }] });
    await open(client, credentialWorld('alpha'));
    await press('Credential for Main');

    expect(screen.getByRole('dialog')).toHaveTextContent('Sent to http://metrics.example:9090 over plain HTTP: it is not encrypted on the way.');
    // A built-in connection has nothing to restart.
    expect(screen.getByRole('dialog')).not.toHaveTextContent('next start');
  });

  it('names the connection that the credential is bound to, and that its other data sources get it too', async () => {
    const { client } = world({ saved: [SAVED], providers: [{ pluginId: 'beta', name: 'Beta', connections: [] }] });
    await open(client, credentialWorld('beta'));
    await press('Credential for Main');

    expect(screen.getByRole('dialog')).toHaveTextContent('East');
    expect(screen.getByRole('dialog')).toHaveTextContent('Every data source on East that uses this slot gets the credential.');
  });

  it('says of values that are not saved that the credential is still to be tested, and of nothing bound that none is', async () => {
    const { client } = world({ saved: [SAVED] });
    let answer = { ok: true, issues: [] as Array<{ field: string; code: string }> };
    client.test.mockImplementation(async () => answer);
    await open(client, credentialWorld('alpha'));
    await press('Add data source');
    await fill('Mine', 'https://a.example');
    await press('Test', sheet());
    expect(screen.getByRole('dialog')).toHaveTextContent('The address answered. The credential is tested after you save and bind it.');
    await press('Cancel', sheet());

    answer = { ok: false, issues: [{ field: '', code: 'unauthorized' }] };
    await press('Edit Main');
    await press('Test', sheet());
    expect(screen.getByRole('dialog')).toHaveTextContent('No credential is bound.');
    expect(screen.getByRole('dialog')).not.toHaveTextContent('refused');
  });

  it('says why a test failed by its steps, and says it once', async () => {
    const { client } = world({ saved: [SAVED] });
    client.test.mockImplementation(async () => ({
      ok: false,
      issues: [{ field: 'url', code: 'unreachable' }],
      checks: [{ step: 'answered', result: 'passed' }, { step: 'signedIn', result: 'skipped' }, { step: 'hasData', result: 'skipped' }],
    }));
    await open(client, credentialWorld('alpha'));
    await press('Edit Main');
    await press('Test', sheet());

    expect(screen.getByRole('dialog')).toHaveTextContent('The server answered with a certificate that no authority this computer trusts has signed.');
    expect(screen.getByRole('dialog')).not.toHaveTextContent('It could not be reached.');
  });

  it('locks the fields while a call runs', async () => {
    const { client } = world({ save: async () => new Promise<void>(() => undefined) });
    await open(client);
    await press('Add data source');
    await fill('Mine', 'https://a.example');
    await press('Save', sheet());

    expect(sheet().getByRole('textbox', { name: 'URL' })).toBeDisabled();
  });

  it('hides a connection that takes no data source, and offers to try again one that could not be asked', async () => {
    const { client } = world({ providers: [FIXED, { pluginId: 'beta', name: 'Beta', connections: [] }] });
    let broken = true;
    client.settings = async (target) => {
      if (target.plugin === 'beta') {
        throw refusal('omniview:signals/refused', 'UNSUPPORTED', 400, 'No.');
      }

      if (broken) {
        throw refusal('omniview:signals/refused', 'UNAVAILABLE', 503, 'The plugin is not running.');
      }

      return FORM;
    };

    await open(client);

    expect(screen.queryByRole('region', { name: /East/ })).toBeNull();
    expect(screen.getByRole('region', { name: /Built in/ })).toHaveTextContent('The plugin is not running.');
    broken = false;
    await press('Try again', region(/Built in/));
    expect(region(/Built in/).getByRole('button', { name: 'Add data source' })).toBeVisible();
  });

  it('tries the list again', async () => {
    const { client } = world({ saved: [SAVED] });
    const list = client.list;
    let broken = true;
    client.list = async (target) => {
      if (broken) {
        throw refusal('omniview:signals/refused', 'UNAVAILABLE', 503, 'The list was not read.');
      }

      return list(target);
    };

    await open(client);
    broken = false;
    await press('Try again');

    expect(screen.getByRole('button', { name: 'Edit Main' })).toBeVisible();
  });

  it('goes on as an edit of the data source that a save of unknown outcome made', async () => {
    const world_ = world({ save: async () => Promise.reject(refusal('omniview:signals/refused', 'UNAVAILABLE', 503, 'The plugin did not say whether it was saved.')) });
    const saved: Datasource[] = [];
    world_.client.list = async () => ({ datasources: saved, droppedValues: 0 });
    const save = vi.fn(async (_target: unknown, datasource: Datasource) => {
      if (saved.length === 0) {
        saved.push({ ...datasource, id: 'ds-made' });
        throw refusal('omniview:signals/refused', 'UNAVAILABLE', 503, 'The plugin did not say whether it was saved.');
      }
    });
    world_.client.save = save;
    await open(world_.client);
    await press('Add data source');
    await fill('Mine', 'https://a.example');
    await press('Save', sheet());
    await press('Save', sheet());

    expect(save.mock.calls.map(([, datasource]) => datasource.id)).toEqual(['', 'ds-made']);
  });

  it('tests a changed form as values, not by its id, and drops the result of before an edit', async () => {
    const { client } = world({ saved: [SAVED] });
    await open(client);
    await press('Edit Main');
    await press('Test', sheet());
    expect(screen.getByRole('dialog')).toHaveTextContent('It could not be reached.');
    fireEvent.change(sheet().getByRole('textbox', { name: 'URL' }), { target: { value: 'https://b.example' } });
    expect(screen.getByRole('dialog')).not.toHaveTextContent('It could not be reached.');
    await press('Test', sheet());

    expect(client.test.mock.calls.map(([, asked]) => asked.id)).toEqual(['ds-1', '']);
  });

  it('keeps an open form and its text when the settings are not read again', async () => {
    const { client } = world({ saved: [SAVED] });
    let broken = false;
    client.settings = async () => {
      if (broken) {
        throw refusal('omniview:signals/refused', 'UNAVAILABLE', 503, 'The plugin is not running.');
      }

      return FORM;
    };

    await open(client);
    await press('Edit Main');
    fireEvent.change(sheet().getByRole('textbox', { name: 'URL' }), { target: { value: 'https://typed.example' } });
    broken = true;
    fireEvent.click(screen.getByRole('button', { name: 'Refresh', hidden: true }));
    await flush();

    expect(sheet().getByRole('textbox', { name: 'URL' })).toHaveValue('https://typed.example');
    expect(screen.getByRole('region', { name: /Built in/, hidden: true })).toHaveTextContent('The plugin is not running.');
  });

  it('says of unsaved values that were refused that the credential is tested after the save', async () => {
    const { client } = world();
    client.test.mockImplementation(async () => ({ ok: false, issues: [{ field: '', code: 'unauthorized' }] }));
    await open(client);
    await press('Add data source');
    await fill('Mine', 'https://a.example');
    await press('Test', sheet());

    expect(screen.getByRole('dialog')).toHaveTextContent('The credential is tested after you save.');
  });

  it('says nothing of a credential while the bindings could not be read', async () => {
    const twin = credentialWorld('alpha', 'ds-1');
    twin.fail('bindings', 'alpha', refusal('omniview:plugin/failed', 'UNAVAILABLE', 503, 'No.'));
    twin.fail('allBindings', undefined, refusal('omniview:plugin/failed', 'UNAVAILABLE', 503, 'No.'));
    const { client } = world({ saved: [SAVED] });
    await open(client, twin);

    expect(region(/Built in/).queryByText('No credential')).toBeNull();
  });

  it('says when no address can be read from the settings', async () => {
    const { client } = world({ saved: [{ ...SAVED, settings: [{ name: 'url', value: 'not an address' }] }] });
    await open(client, credentialWorld('alpha'));
    await press('Credential for Main');

    expect(screen.getByRole('dialog')).toHaveTextContent('Where it is sent cannot be read from these settings.');
  });

  it('runs no other call while one runs, reads the cards again on Refresh, and keeps the focus on the card after a delete', async () => {
    const { client, calls } = world({ saved: [SAVED] });
    await open(client);
    calls.length = 0;
    fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
    await flush();
    expect(calls).toEqual(['list']);

    // Two presses before the page is drawn again: the second finds the first running.
    const button = screen.getByRole('button', { name: 'Delete Main' });
    act(() => {
      button.click();
      button.click();
    });
    await flush();
    expect(client.remove).toHaveBeenCalledTimes(1);
    expect(screen.getByRole('region', { name: /Built in/ }).contains(document.activeElement)).toBe(true);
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
