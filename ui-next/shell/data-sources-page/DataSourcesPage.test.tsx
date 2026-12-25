// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { bound, connection, createTwin, fakeConnections, filled, refusal, stored, type Twin } from '../credentials-page/testing';
import { createDataSourcesPage, type DataSourcesPageDeps } from './DataSourcesPage';
import { FIXED, NATIVE, PASSED, PLAIN, source, TYPED, world } from './testing';
import type { Health } from './types';

beforeAll(() => {
  const dialog = HTMLDialogElement.prototype as unknown as { showModal?: () => void; close?: () => void };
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

/** A plugin `alpha` with one saved credential that fits its slot, bound to the datasources named. */
function credentials(...boundTo: string[]): Twin {
  const at = '2026-11-20T08:00:00.000Z';
  return createTwin({
    ...filled(Date.UTC(2026, 9, 1)),
    plugins: [{ id: 'alpha', name: 'alpha', running: true }],
    credentials: { alpha: [stored({ id: 'cr-a', label: 'api token', type: 'core.bearer/v1', created: at, updated: at })] },
    bindings: { alpha: boundTo.map((id) => bound(id, 'token', 'cr-a')) },
    declarations: { alpha: { reason: '', maxLabelBytes: 64, types: [], slots: [{ name: 'token', title: 'API access', description: '', accepts: ['core.bearer/v1'] }] } },
  });
}

const EAST = connection('beta', 'b-1', 'East');

async function open(client: DataSourcesPageDeps['client'], { twin = credentials(), listed = [EAST] } = {}) {
  const page = createDataSourcesPage({ client, credentials: twin.client });
  const connections = fakeConnections(listed);
  const element = <page.Page {...({ connections: { store: connections.source } } as unknown as Parameters<typeof page.Page>[0])} />;
  const view = render(element);
  await flush();
  return { view, twin, again: () => render(element) };
}

const click = async (name: string | RegExp, scope: Pick<typeof screen, 'getByRole'> = screen) => {
  fireEvent.click(scope.getByRole('button', { name }));
  await flush();
};
const type = (label: string | RegExp, value: string) => {
  fireEvent.change(screen.getByRole('textbox', { name: label }), { target: { value } });
};
const heading = () => screen.getByRole('heading', { level: 2 }).textContent;
const card = (name: string) => within(screen.getByRole('list', { name: 'Sources' })).getByRole('button', { name });
const describedBy = (element: HTMLElement) => (element.getAttribute('aria-describedby') ?? '').split(' ').map((id) => document.getElementById(id)?.textContent);

/** The wizard at the second step of a product, with an address typed. */
async function addAt(product = 'Metrics server', url = 'https://metrics.example') {
  await click(product);
  type(/^Address|^URL/, url);
}

describe('the Data sources page', () => {
  it('offers the products of the installed plugins when nothing is saved, with whose each is', async () => {
    const { client } = world();
    await open(client);
    expect(screen.getByRole('heading', { name: 'Connect your first source' })).toBeTruthy();
    expect(describedBy(screen.getByRole('button', { name: 'Metrics server' }))).toEqual(['Alpha', 'A metrics server you run.', 'Metrics']);
    expect(screen.getByRole('button', { name: 'Metrics cloud' })).toBeTruthy();
    expect(screen.queryByRole('list', { name: 'Sources' })).toBeNull();
  });

  it('draws each source as a card with its address, what is heard of it and who reads it', async () => {
    const health: Health[] = [{ pluginId: 'alpha', connection: 'default', datasource: 'ds-1', lastGood: 1_000_000, since: 0, class: '', stopped: [], unansweredSince: 0 }];
    const { client } = world({ saved: [source('ds-1', 'Main'), source('ds-2', 'Second', 'metrics', 'https://b.example')], health, bindings: { 'beta/b-1': [{ provider: { pluginId: 'alpha', connection: 'default' }, datasource: 'ds-1', values: [] }] } });
    await open(client, { twin: credentials('ds-1', 'ds-2') });
    expect(describedBy(card('Main'))).toEqual(['a.example', 'Working', 'East']);
    expect(describedBy(card('Second'))).toEqual(['b.example', 'Not read yet', 'Not used']);
  });

  it('says what stopped a source, since when and what to do, as the host hears of it', async () => {
    const { client, hear } = world({ saved: [source('ds-1', 'Main')] });
    await open(client, { twin: credentials('ds-1') });
    expect(screen.queryByText(/refused the sign-in/)).toBeNull();
    await act(async () => {
      hear([{ pluginId: 'alpha', connection: 'default', datasource: 'ds-1', lastGood: 0, since: Date.now() * 1000, class: 'denied', stopped: [{ pluginId: 'beta', connection: 'b-1' }], unansweredSince: 0 }]);
    });
    await flush();
    expect(screen.getByText(/refused the sign-in/).textContent).toBe('Main refused the sign-in');
    expect(screen.getByText(/Data for East stopped\. The sign-in may have expired\./)).toBeTruthy();
    expect(describedBy(card('Main'))[1]).toBe('Sign-in refused');
    await click('Change sign-in');
    expect(screen.getByRole('dialog')).toBeTruthy();
  });

  it('shows only this product\'s fields, and names what Test contacts and sends', async () => {
    const { client } = world();
    await open(client);
    await addAt();
    expect(heading()).toBe('Where is your Metrics server?');
    expect(screen.getByRole('textbox', { name: /User name/ })).toBeTruthy();
    expect(screen.queryByRole('textbox', { name: /Data source UID/ })).toBeNull();
    expect(screen.getByText('Test contacts metrics.example and sends “api token”. Omniview asks you first.')).toBeTruthy();
  });

  it('tries the source with its product and saved sign-in, and saves it with the connections that are chosen', async () => {
    const { client } = world();
    await open(client);
    await addAt();
    await click('Test');
    expect(client.trySource.mock.calls[0]?.slice(1)).toEqual([{ id: '', name: 'Metrics server', type: 'metrics', credentialSlot: 'token', settings: [{ name: 'url', value: 'https://metrics.example' }] }, { credential: 'cr-a' }]);
    expect(heading()).toBe('Metrics server works');
    expect(within(screen.getByRole('list', { name: 'Test' })).getAllByRole('listitem').map((item) => item.textContent)).toEqual([
      'The server answersmetrics.example, 34 ms', 'The sign-in is acceptedapi token', 'It has data to read',
    ]);
    expect(screen.getByText('2.9 cores')).toBeTruthy();
    await click('Next');
    fireEvent.click(screen.getByRole('checkbox', { name: 'East' }));
    expect(screen.getByText('Metrics server will be told the names of the resources in East, to find their data.')).toBeTruthy();
    await click('Save source');
    expect(client.setUp.mock.calls[0]?.slice(2)).toEqual([{ credential: 'cr-a' }, [{ about: { plugin: 'beta', connection: 'b-1' }, values: [] }]]);
    expect(describedBy(card('Metrics server'))).toEqual(['metrics.example', 'Test passed', 'East']);
  });

  it('keeps the form and says the host\'s sentence when the change is not confirmed', async () => {
    const { client } = world({ setUp: async () => {
      throw refusal('about:blank', 'PERMISSION_DENIED', 403, 'The change was not confirmed.');
    } });
    await open(client);
    await addAt();
    await click('Test');
    await click('Next');
    await click('Save source');
    expect(screen.getByRole('alert').textContent).toBe('The change was not confirmed.');
    await click('Back');
    await click('Back');
    expect((screen.getByRole('textbox', { name: /^Address/ }) as HTMLInputElement).value).toBe('https://metrics.example');
  });

  it('keeps what was typed when the tab is left and shown again', async () => {
    const { client } = world();
    const { view, again } = await open(client);
    await addAt();
    view.unmount();
    again();
    await flush();
    expect(heading()).toBe('Where is your Metrics server?');
    expect((screen.getByRole('textbox', { name: /^Address/ }) as HTMLInputElement).value).toBe('https://metrics.example');
  });

  it('says on the sources that a new one is not saved, and goes on with it or drops it', async () => {
    const { client } = world();
    await open(client);
    await addAt();
    await click('Sources');
    expect(screen.getByRole('group', { name: 'Not saved yet' }).textContent).toContain('Metrics server is not saved yet');
    await click('Continue');
    expect(heading()).toBe('Where is your Metrics server?');
    await click('Sources');
    await click('Discard');
    expect(screen.queryByRole('group', { name: 'Not saved yet' })).toBeNull();
  });

  it('says why a test failed, and lets it be saved all the same as not tested', async () => {
    const failed = { ok: false, issues: [{ field: 'url', code: 'unreachable' }], checks: [{ step: 'answered', result: 'failed', reason: 'connectionRefused' }, { step: 'signedIn', result: 'skipped' }, { step: 'hasData', result: 'skipped' }] };
    const { client } = world({ tried: async () => failed });
    await open(client);
    await addAt();
    await click('Test');
    expect(within(screen.getByRole('list', { name: 'Test' })).getAllByRole('listitem').map((item) => item.textContent)).toEqual([
      'The server does not answermetrics.example', 'Sign-inNot checked', 'DataNot checked',
    ]);
    expect(screen.getByText('The machine at this address refused the connection. Check the port, and that the server is running.')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Change the address' })).toBeTruthy();
    await click('Save anyway');
    await click('Save source');
    expect(describedBy(card('Metrics server'))[1]).toBe('Not tested');
  });

  it('gives a plugin built before products its one form, tries it with no sign-in and binds one after saving', async () => {
    const { client } = world({ form: PLAIN });
    await open(client, { twin: credentials() });
    await addAt('Alpha', 'https://old.example');
    expect(screen.getByRole('radiogroup', { name: 'Allow plain HTTP' })).toBeTruthy();
    expect(screen.getByText('The sign-in is tested after saving.')).toBeTruthy();
    await click('Test');
    expect(client.trySource.mock.calls[0]?.slice(1)).toEqual([{ id: '', name: 'Alpha', type: '', credentialSlot: '', settings: [{ name: 'url', value: 'https://old.example' }] }, null]);
    await click('Next');
    await click('Save source');
    expect(client.setUp.mock.calls[0]?.slice(1, 3)).toEqual([{ id: '', name: 'Alpha', type: '', credentialSlot: 'token', settings: [{ name: 'url', value: 'https://old.example' }] }, null]);
    expect(screen.getByRole('dialog')).toBeTruthy();
  });

  it('names a plugin that does not run and does not call its sources missing', async () => {
    const { client } = world({ providers: [], notRunning: ['Gamma'] });
    await open(client);
    expect(screen.getByText('Your sources cannot be listed')).toBeTruthy();
    expect(screen.getByText('Gamma is not running. Its sources are kept, and they come back when it runs.')).toBeTruthy();
    expect(screen.queryByText(/No data source/)).toBeNull();
  });

  it('says that a source of a product which needs a sign-in has none, and lets it be edited', async () => {
    const { client } = world({ saved: [source('ds-9', 'Hosted', 'cloud', 'https://cloud.example', '')] });
    await open(client);
    expect(screen.getByText(/has no sign-in/).textContent).toBe('Hosted has no sign-in');
    expect(describedBy(card('Hosted'))[1]).toBe('No sign-in');
    await click('Change sign-in');
    expect(client.save.mock.calls[0]?.[1]).toMatchObject({ id: 'ds-9', credentialSlot: 'token', type: 'cloud' });
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Cancel' }));
    await click('Hosted');
    await click('Edit');
    type(/^Name/, 'Hosted two');
    await click('Save');
    expect(client.save.mock.calls[1]?.[1]).toMatchObject({ id: 'ds-9', name: 'Hosted two', type: 'cloud' });
  });

  it('tests a saved source by its id with its product, and changed values as they are with the saved sign-in', async () => {
    const { client } = world({ saved: [source('ds-1', 'Main')] });
    await open(client, { twin: credentials('ds-1') });
    await click('Main');
    await click('Test');
    expect(client.test.mock.calls[0]?.[1]).toEqual({ id: 'ds-1', name: '', credentialSlot: '', settings: [], type: 'metrics' });
    await click('Edit');
    type(/^Address/, 'https://moved.example');
    await click('Test');
    expect(client.trySource.mock.calls[0]?.slice(1)).toEqual([{ id: '', name: 'Main', type: 'metrics', credentialSlot: 'token', settings: [{ name: 'url', value: 'https://moved.example' }] }, { credential: 'cr-a' }]);
  });

  it('deletes through the host, and goes back to the sources once the list says it is gone', async () => {
    const { client } = world({ saved: [source('ds-1', 'Main')] });
    await open(client, { twin: credentials('ds-1') });
    await click('Main');
    await click('Delete');
    expect(client.remove).toHaveBeenCalledWith({ plugin: 'alpha', connection: 'default' }, 'ds-1');
    expect(screen.queryByRole('button', { name: 'Main' })).toBeNull();
  });

  it('shows a plugin\'s words as text and says how many values the host left out', async () => {
    const { client } = world({ saved: [source('ds-1', '<img src=x>\u202eevil')], droppedValues: 2 });
    const { view } = await open(client, { twin: credentials('ds-1') });
    expect(view.container.querySelector('img[src="x"]')).toBeNull();
    expect(view.container.textContent).not.toContain('\u202e');
    expect(screen.getByText('2 values were left out for reading as secrets.')).toBeTruthy();
    expect(screen.queryByRole('textbox', { name: /token|password|secret/i })).toBeNull();
  });

  it('offers a search from ten sources on, and finds them by name and address', async () => {
    const many = Array.from({ length: 25 }, (_, index) => source(`ds-${String(index)}`, `Source ${String(index)}`, 'metrics', `https://host-${String(index)}.example`));
    const { client } = world({ saved: many });
    await open(client);
    expect(within(screen.getByRole('list', { name: 'Sources' })).getAllByRole('button')).toHaveLength(25);
    fireEvent.change(screen.getByRole('searchbox', { name: 'Search sources' }), { target: { value: 'host-7.' } });
    await flush();
    expect(within(screen.getByRole('list', { name: 'Sources' })).getAllByRole('button').map((button) => button.getAttribute('aria-labelledby'))).toHaveLength(1);
  });

  it('shows what comes with the connections of a plugin that takes no datasource', async () => {
    const { client } = world({ providers: [FIXED, NATIVE], signals: [{ id: 'cpu', display: 'CPU', kind: 'series', provider: { pluginId: 'beta', connectionId: 'b-1' }, source: { datasourceUid: '' }, alternatives: [] }, { id: 'logs', display: 'Logs', kind: 'logs', provider: { pluginId: 'beta', connectionId: 'b-1' }, source: { datasourceUid: '' }, alternatives: [] }] });
    await open(client);
    expect(screen.getByText('Comes with your connections')).toBeTruthy();
    expect(screen.getByText('1 connection')).toBeTruthy();
    expect(screen.getAllByRole('listitem').map((item) => item.textContent)).toEqual(expect.arrayContaining(['Metrics', 'Logs']));
  });

  it('runs no second change while one runs', async () => {
    let release: () => void = () => undefined;
    const { client } = world({ tried: async () => new Promise((resolve) => {
      release = () => {
        resolve(PASSED);
      };
    }) });
    await open(client);
    await addAt();
    await click('Test');
    expect(within(screen.getByRole('list', { name: 'Test' })).getAllByRole('listitem').map((item) => item.textContent)).toEqual(['ServerChecking', 'Sign-inNot checked', 'DataNot checked']);
    expect(screen.getByRole('button', { name: 'Back' }).getAttribute('aria-disabled')).toBe('true');
    await act(async () => {
      release();
    });
    await flush();
    expect(client.trySource).toHaveBeenCalledTimes(1);
    expect(screen.getByRole('button', { name: 'Next' }).getAttribute('aria-disabled')).not.toBe('true');
  });

  it('offers what the source has for a field, each with its value, and tries again with the one chosen', async () => {
    const needs = { ok: false, issues: [{ field: 'datasource_uid', code: 'required' }], checks: [{ step: 'answered', result: 'passed' }, { step: 'signedIn', result: 'passed' }, { step: 'hasData', result: 'skipped' }], choices: { field: 'datasource_uid', choices: [{ value: 'abc', name: 'Prod' }], more: false } };
    const { client } = world({ tried: async (datasource) => (datasource.settings.some((setting) => setting.name === 'datasource_uid') ? PASSED : needs) });
    await open(client);
    await addAt('Metrics cloud');
    await click('Test');
    expect(screen.getByRole('option', { name: 'Prod (abc)' })).toBeTruthy();
    fireEvent.change(screen.getByRole('combobox', { name: 'Data source UID' }), { target: { value: 'abc' } });
    await flush();
    expect(client.trySource.mock.calls[1]?.[1].settings).toContainEqual({ name: 'datasource_uid', value: 'abc' });
    expect(heading()).toBe('Metrics cloud works');
  });

  it('gives the focus back to the card of the source that was open', async () => {
    const { client } = world({ saved: [source('ds-1', 'Main'), source('ds-2', 'Second')] });
    await open(client, { twin: credentials('ds-1', 'ds-2') });
    await click('Second');
    expect(document.activeElement?.getAttribute('aria-label')).toBe('Second');
    await click('Sources');
    expect(document.activeElement).toBe(card('Second'));
  });

  it('asks for a sign-in where the product needs one', async () => {
    const { client } = world({ form: TYPED });
    await open(client, { twin: createTwin({ ...filled(Date.UTC(2026, 9, 1)), plugins: [{ id: 'alpha', name: 'alpha', running: true }], credentials: { alpha: [] }, bindings: { alpha: [] }, declarations: { alpha: { reason: '', maxLabelBytes: 64, types: [], slots: [{ name: 'token', title: 'API access', description: '', accepts: [] }] } } }) });
    await addAt('Metrics cloud');
    expect(screen.getByRole('button', { name: 'Test' }).getAttribute('aria-disabled')).toBe('true');
    expect(vi.mocked(client.trySource)).not.toHaveBeenCalled();
  });
});
