// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import {
  bound,
  connection,
  createTwin,
  fakeConnections,
  filled,
  refusal,
  stored,
  type Twin,
} from '../credentials-page/testing';
import { heldDrafts } from '../core/drafts';
import { NEW_DRAFT, typedIn } from './state';
import { createDataSourcesPage, type DataSourcesPageDeps } from './DataSourcesPage';
import { FIXED, NATIVE, PASSED, PLAIN, source, tabStrip, TYPED, world } from './testing';
import type { Datasource, Form, Health, TestResult } from './types';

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

/** A plugin `alpha` with one saved credential that fits its slot, bound to the datasources named. */
function credentials(...boundTo: string[]): Twin {
  const at = '2026-11-20T08:00:00.000Z';
  return createTwin({
    ...filled(Date.UTC(2026, 9, 1)),
    plugins: [{ id: 'alpha', name: 'alpha', running: true }],
    credentials: {
      alpha: [
        stored({
          id: 'cr-a',
          label: 'api token',
          type: 'core.bearer/v1',
          created: at,
          updated: at,
        }),
      ],
    },
    bindings: { alpha: boundTo.map((id) => bound(id, 'token', 'cr-a')) },
    declarations: {
      alpha: {
        reason: '',
        maxLabelBytes: 64,
        types: [
          {
            id: 'core.bearer/v1',
            fields: [
              {
                name: 'token',
                secret: true,
                required: true,
                format: 'bearer-token',
                multiline: false,
                maxBytes: 4096,
              },
            ],
          },
        ],
        slots: [
          { name: 'token', title: 'API access', description: '', accepts: ['core.bearer/v1'] },
        ],
      },
    },
  });
}

/** The titles of the drafts that were taken into hold from here on. */
function heldSince(): () => string[] {
  const before = new Set(heldDrafts().map((draft) => draft.id));
  return () =>
    heldDrafts()
      .filter((draft) => !before.has(draft.id))
      .map((draft) => draft.title);
}

const EAST = connection('beta', 'b-1', 'East');

async function open(
  client: DataSourcesPageDeps['client'],
  {
    twin = credentials(),
    listed = [EAST],
    limit,
  }: {
    twin?: Twin;
    listed?: Array<ReturnType<typeof connection>>;
    limit?: DataSourcesPageDeps['limit'];
  } = {},
) {
  const page = createDataSourcesPage({
    client,
    credentials: twin.client,
    limit: limit ?? (() => () => undefined),
  });
  const connections = fakeConnections(listed);
  const window = tabStrip();
  const element = (
    <page.Page
      {...({
        connections: { store: connections.source },
        tabs: window.tabs,
      } as unknown as Parameters<typeof page.Page>[0])}
    />
  );
  const view = render(element);
  await flush();
  return {
    view,
    twin,
    again: () => render(element),
    closeTab: window.close,
    marked: window.marked,
  };
}

const click = async (name: string | RegExp, scope: Pick<typeof screen, 'getByRole'> = screen) => {
  fireEvent.click(scope.getByRole('button', { name }));
  await flush();
};

const type = (label: string | RegExp, value: string) => {
  fireEvent.change(screen.getByRole('textbox', { name: label }), { target: { value } });
};

const signInWith = async (value: string) => {
  fireEvent.change(screen.getByRole('combobox', { name: /Sign in with/ }), { target: { value } });
  await flush();
};

const steps = () =>
  within(screen.getByRole('list', { name: 'Test' }))
    .getAllByRole('listitem')
    .map((item) => item.textContent);
const primary = () =>
  screen
    .queryAllByRole('button')
    .filter((button) => button.getAttribute('data-ov-variant') === 'primary')
    .map((button) => button.textContent);

const heading = () => screen.getByRole('heading', { level: 2 }).textContent;
const card = (name: string) =>
  within(screen.getByRole('list', { name: 'Sources' })).getByRole('button', { name });
const describedBy = (element: HTMLElement) =>
  (element.getAttribute('aria-describedby') ?? '')
    .split(' ')
    .map((id) => document.getElementById(id)?.textContent);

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
    expect(describedBy(screen.getByRole('button', { name: 'Metrics server' }))).toEqual([
      'A metrics server you run.',
      'Metrics',
    ]);
    expect(screen.getByRole('button', { name: 'Metrics cloud' })).toBeTruthy();
    expect(screen.queryByRole('list', { name: 'Sources' })).toBeNull();
  });

  it('says on the switched-off command why nothing can be added, as its tip and under no title, and offers no layout for nothing', async () => {
    const { client } = world({ providers: [NATIVE] });
    await open(client);
    const add = screen.getByRole('button', { name: 'Add source' });
    expect(add.getAttribute('aria-disabled')).toBe('true');
    expect(add.getAttribute('data-ov-tip')).toBe('No installed plugin takes one.');
    expect(document.querySelector('[data-ov-reason]')).toBeNull();
    expect(screen.queryByRole('radiogroup', { name: 'Layout of Data sources' })).toBeNull();
  });

  it('offers the choice of layout once there is a source', async () => {
    const { client } = world();
    await open(client);
    expect(screen.queryByRole('radiogroup', { name: 'Layout of Data sources' })).toBeNull();
    cleanup();
    await open(world({ saved: [source('ds-1', 'Main')] }).client);
    expect(screen.getByRole('radiogroup', { name: 'Layout of Data sources' })).toBeTruthy();
  });

  it('draws each source as a card with its address, what is heard of it and who reads it', async () => {
    const health: Health[] = [
      {
        pluginId: 'alpha',
        connection: 'default',
        datasource: 'ds-1',
        lastGood: 1_000_000,
        since: 0,
        class: '',
        stopped: [],
        unansweredSince: 0,
      },
    ];
    const { client } = world({
      saved: [source('ds-1', 'Main'), source('ds-2', 'Second', 'metrics', 'https://b.example')],
      health,
      bindings: {
        'beta/b-1': [
          {
            provider: { pluginId: 'alpha', connection: 'default' },
            datasource: 'ds-1',
            values: [],
          },
        ],
      },
    });
    await open(client, { twin: credentials('ds-1', 'ds-2') });
    expect(describedBy(card('Main'))).toEqual(['a.example', 'Working', 'East']);
    expect(describedBy(card('Second'))).toEqual(['b.example', 'Not read yet', 'Not used']);
  });

  it('says what stopped a source, since when and what to do, as the host hears of it', async () => {
    const { client, hear } = world({ saved: [source('ds-1', 'Main')] });
    await open(client, { twin: credentials('ds-1') });
    expect(screen.queryByText(/refused the sign-in/)).toBeNull();
    await act(async () => {
      hear([
        {
          pluginId: 'alpha',
          connection: 'default',
          datasource: 'ds-1',
          lastGood: 0,
          since: Date.now() * 1000,
          class: 'denied',
          stopped: [{ pluginId: 'beta', connection: 'b-1' }],
          unansweredSince: 0,
        },
      ]);
    });
    await flush();
    expect(screen.getByText(/refused the sign-in/).textContent).toBe('Main refused the sign-in');
    expect(screen.getByText(/Data for East stopped\. The sign-in may have expired\./)).toBeTruthy();
    expect(describedBy(card('Main'))[1]).toBe('Sign-in refused');
    await click('Change sign-in');
    expect(screen.getByRole('dialog')).toBeTruthy();
  });

  it("shows only this product's fields, and names what Test contacts and sends", async () => {
    const { client } = world();
    await open(client);
    await addAt();
    expect(heading()).toBe('Where is your Metrics server?');
    expect(screen.getByRole('textbox', { name: /User name/ })).toBeTruthy();
    expect(screen.queryByRole('textbox', { name: /Data source UID/ })).toBeNull();
    expect(screen.getByText('Test contacts metrics.example and sends no sign-in.')).toBeTruthy();
    await signInWith('saved:cr-a');
    expect(screen.getByText('Test contacts metrics.example and sends “api token”.')).toBeTruthy();
  });

  it('tries the source with its product and saved sign-in, and saves it with the connections that are chosen', async () => {
    const { client } = world();
    await open(client);
    await addAt();
    await signInWith('saved:cr-a');
    await click('Test');
    expect(client.trySource.mock.calls[0]?.slice(1, 3)).toEqual([
      {
        id: '',
        name: 'Metrics server',
        type: 'metrics',
        credentialSlot: 'token',
        settings: [{ name: 'url', value: 'https://metrics.example' }],
      },
      { credential: 'cr-a' },
    ]);
    expect(heading()).toBe('Metrics server works');
    expect(
      within(screen.getByRole('list', { name: 'Test' }))
        .getAllByRole('listitem')
        .map((item) => item.textContent),
    ).toEqual([
      'The server answersmetrics.example, 34 ms',
      'The sign-in is acceptedapi token',
      'It has data to read',
    ]);
    expect(screen.getByText('2.9 cores')).toBeTruthy();
    await click('Next');
    // The only connection there is comes ticked, and the step says what the source is told, by what it is and not by the built-in that serves it: the press is the yes.
    expect(screen.getByRole<HTMLInputElement>('checkbox', { name: 'East' }).checked).toBe(true);
    expect(
      screen.getByText(
        'Metrics server is told the names, kinds and scopes of what is in East, and runs the queries of its charts, until you stop sharing.',
      ),
    ).toBeTruthy();
    await click('Save source');
    expect(client.setUp.mock.calls[0]?.slice(2, 4)).toEqual([
      { credential: 'cr-a' },
      [{ about: { plugin: 'beta', connection: 'b-1' }, values: [] }],
    ]);
    expect(describedBy(card('Metrics server'))).toEqual(['metrics.example', 'Test passed', 'East']);
  });

  it("keeps the form and says the host's sentence when the change is not confirmed", async () => {
    const { client } = world({
      setUp: async () => {
        throw refusal('about:blank', 'PERMISSION_DENIED', 403, 'The change was not confirmed.');
      },
    });
    await open(client);
    await addAt();
    await click('Test');
    await click('Next');
    await click('Save source');
    expect(screen.getByRole('alert').textContent).toBe('The change was not confirmed.');
    await click('Back');
    await click('Back');
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: /^Address/ }).value).toBe(
      'https://metrics.example',
    );
  });

  it('keeps what was typed when the tab is left and shown again', async () => {
    const { client } = world();
    const { view, again } = await open(client);
    await addAt();
    view.unmount();
    again();
    await flush();
    expect(heading()).toBe('Where is your Metrics server?');
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: /^Address/ }).value).toBe(
      'https://metrics.example',
    );
  });

  it('says on the sources that a new one is not saved, and goes on with it or drops it', async () => {
    const { client } = world();
    await open(client);
    await addAt();
    await click('Sources');
    expect(screen.getByRole('group', { name: 'Not saved yet' }).textContent).toContain(
      'Metrics server is not saved yet',
    );
    await click('Continue');
    expect(heading()).toBe('Where is your Metrics server?');
    await click('Sources');
    await click('Discard');
    expect(screen.queryByRole('group', { name: 'Not saved yet' })).toBeNull();
  });

  // The page keeps what was typed for the life of the window, so the window asks about it before it goes.
  it('holds a new source that was typed for as a draft, and not a product alone or a draft that was dropped', async () => {
    const { client } = world();
    const { view } = await open(client);
    const added = heldSince();
    await click('Metrics server');
    expect(added()).toEqual([]);
    type(/^Address|^URL/, 'https://metrics.example');
    expect(added()).toEqual(['Metrics server']);
    // The tab may go: what was typed stays with the window.
    view.unmount();
    expect(added()).toEqual(['Metrics server']);
  });

  // Compared with what the draft started with: what was typed and removed again, or switched on and off, is nothing to ask about.
  it('holds no draft of a new source once everything typed was removed again, tested meanwhile or not', async () => {
    const { client } = world();
    await open(client);
    const added = heldSince();
    await click('Metrics server');
    type(/^Address|^URL/, 'https://metrics.example');
    type(/^User name/, 'ada');
    await click('Test');
    await click('Back');
    expect(added()).toEqual(['Metrics server']);
    type(/^Address|^URL/, '');
    type(/^User name/, '');
    expect(added()).toEqual([]);
    type(/^Name/, '');
    expect(added()).toEqual([]);
    // A switch that was turned on and off again holds what one nobody touched does.
    expect(typedIn({ ...NEW_DRAFT, values: new Map([['allow_insecure_http', 'false']]) })).toBe(
      typedIn(NEW_DRAFT),
    );
  });

  it('lets a dropped draft of a source go', async () => {
    const { client } = world();
    await open(client);
    const added = heldSince();
    await addAt();
    await click('Sources');
    await click('Discard');
    expect(added()).toEqual([]);
  });

  it('holds a changed source as a draft, and not one that is only opened for a change', async () => {
    const { client } = world({ saved: [source('ds-1', 'Main')] });
    await open(client, { twin: credentials('ds-1') });
    const added = heldSince();
    await click('Main');
    await click('Edit');
    expect(added()).toEqual([]);
    type(/^Address/, 'https://moved.example');
    expect(added()).toEqual(['Main']);
    type(/^Address/, 'https://a.example');
    expect(added()).toEqual([]);
  });

  it('says why a test failed, and lets it be saved all the same as not tested', async () => {
    const failed = {
      ok: false,
      issues: [{ field: 'url', code: 'unreachable' }],
      checks: [
        { step: 'answered', result: 'failed', reason: 'connectionRefused' },
        { step: 'signedIn', result: 'skipped' },
        { step: 'hasData', result: 'skipped' },
      ],
    };
    const { client } = world({ tried: async () => failed });
    await open(client);
    await addAt();
    await click('Test');
    expect(
      within(screen.getByRole('list', { name: 'Test' }))
        .getAllByRole('listitem')
        .map((item) => item.textContent),
    ).toEqual([
      'The server cannot be reachedmetrics.example',
      'Sign-inNot checked',
      'DataNot checked',
    ]);
    expect(
      screen.getByText(
        'The machine at this address refused the connection. Check the port, and that the server is running.',
      ),
    ).toBeTruthy();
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
    await click('Test');
    expect(client.trySource.mock.calls[0]?.slice(1, 3)).toEqual([
      {
        id: '',
        name: 'Alpha',
        type: '',
        credentialSlot: '',
        settings: [{ name: 'url', value: 'https://old.example' }],
      },
      null,
    ]);
    await click('Next');
    await click('Save source');
    expect(client.setUp.mock.calls[0]?.slice(1, 3)).toEqual([
      {
        id: '',
        name: 'Alpha',
        type: '',
        credentialSlot: 'token',
        settings: [{ name: 'url', value: 'https://old.example' }],
      },
      null,
    ]);
    expect(screen.getByRole('dialog')).toBeTruthy();
  });

  it('names a plugin that does not run and does not call its sources missing', async () => {
    const { client } = world({ providers: [], notRunning: [{ plugin: 'gamma', name: 'Gamma' }] });
    await open(client);
    expect(screen.getByText('Your sources cannot be listed')).toBeTruthy();
    expect(
      screen.getByText('Gamma is not running. Any sources it keeps come back when it runs.'),
    ).toBeTruthy();
    expect(screen.queryByText(/No data source/)).toBeNull();
  });

  it('says that a source of a product which needs a sign-in has none, and lets it be edited', async () => {
    const { client } = world({
      saved: [source('ds-9', 'Hosted', 'cloud', 'https://cloud.example', '')],
    });
    await open(client);
    expect(screen.getByText(/has no sign-in/).textContent).toBe('Hosted has no sign-in');
    expect(describedBy(card('Hosted'))[1]).toBe('No sign-in');
    await click('Change sign-in');
    expect(client.save.mock.calls[0]?.[1]).toMatchObject({
      id: 'ds-9',
      credentialSlot: 'token',
      type: 'cloud',
    });
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Cancel' }));
    await click('Hosted');
    await click('Edit');
    type(/^Name/, 'Hosted two');
    await click('Save');
    expect(client.save.mock.calls[1]?.[1]).toMatchObject({
      id: 'ds-9',
      name: 'Hosted two',
      type: 'cloud',
    });
  });

  it('tests a saved source by its id alone, and changed values as they are with the saved sign-in', async () => {
    const { client } = world({ saved: [source('ds-1', 'Main')] });
    await open(client, { twin: credentials('ds-1') });
    await click('Main');
    await click('Test');
    expect(client.test.mock.calls[0]?.[1]).toEqual({
      id: 'ds-1',
      name: '',
      credentialSlot: '',
      settings: [],
      type: '',
    });
    await click('Edit');
    type(/^Address/, 'https://moved.example');
    await click('Test');
    expect(client.trySource.mock.calls[0]?.slice(1, 3)).toEqual([
      {
        id: '',
        name: 'Main',
        type: 'metrics',
        credentialSlot: 'token',
        settings: [{ name: 'url', value: 'https://moved.example' }],
      },
      { credential: 'cr-a' },
    ]);
  });

  it('deletes through the host, and goes back to the sources once the list says it is gone', async () => {
    const { client } = world({ saved: [source('ds-1', 'Main')] });
    await open(client, { twin: credentials('ds-1') });
    await click('Main');
    await click('Delete');
    expect(client.remove).toHaveBeenCalledWith({ plugin: 'alpha', connection: 'default' }, 'ds-1');
    expect(screen.queryByRole('button', { name: 'Main' })).toBeNull();
  });

  it("shows a plugin's words as text and says how many values the host left out", async () => {
    const { client } = world({
      saved: [source('ds-1', '<img src=x>\u202eevil')],
      droppedValues: 2,
    });
    const { view } = await open(client, { twin: credentials('ds-1') });
    expect(view.container.querySelector('img[src="x"]')).toBeNull();
    expect(view.container.textContent).not.toContain('\u202e');
    expect(screen.getByText('2 values were left out for reading as secrets.')).toBeTruthy();
    expect(screen.queryByRole('textbox', { name: /token|password|secret/i })).toBeNull();
  });

  it('offers a search from ten sources on, and finds them by name and address', async () => {
    const many = Array.from({ length: 25 }, (_, index) =>
      source(
        `ds-${String(index)}`,
        `Source ${String(index)}`,
        'metrics',
        `https://host-${String(index)}.example`,
      ),
    );
    const { client } = world({ saved: many });
    await open(client);
    expect(
      within(screen.getByRole('list', { name: 'Sources' })).getAllByRole('button'),
    ).toHaveLength(25);
    fireEvent.change(screen.getByRole('searchbox', { name: 'Search sources' }), {
      target: { value: 'host-7.' },
    });
    await flush();
    expect(
      within(screen.getByRole('list', { name: 'Sources' }))
        .getAllByRole('button')
        .map((button) => button.getAttribute('aria-labelledby')),
    ).toHaveLength(1);
  });

  it('shows what comes with the connections of a plugin that takes no datasource', async () => {
    const { client } = world({
      providers: [FIXED, NATIVE],
      signals: [
        {
          id: 'cpu',
          display: 'CPU',
          kind: 'series',
          provider: { pluginId: 'beta', connectionId: 'b-1' },
          source: { datasourceUid: '' },
          alternatives: [],
        },
        {
          id: 'logs',
          display: 'Logs',
          kind: 'logs',
          provider: { pluginId: 'beta', connectionId: 'b-1' },
          source: { datasourceUid: '' },
          alternatives: [],
        },
      ],
    });
    await open(client);
    expect(screen.getByText('Comes with your connections')).toBeTruthy();
    expect(screen.getByText('1 connection')).toBeTruthy();
    expect(screen.getAllByRole('listitem').map((item) => item.textContent)).toEqual(
      expect.arrayContaining(['Metrics', 'Logs']),
    );
  });

  it('runs no second change while one runs', async () => {
    let release: () => void = () => undefined;
    const { client } = world({
      tried: async () =>
        new Promise((resolve) => {
          release = () => {
            resolve(PASSED);
          };
        }),
    });
    await open(client);
    await addAt();
    await click('Test');
    expect(
      within(screen.getByRole('list', { name: 'Test' }))
        .getAllByRole('listitem')
        .map((item) => item.textContent),
    ).toEqual(['ServerChecking', 'Sign-inNot checked', 'DataNot checked']);
    expect(screen.getByRole('button', { name: 'Back' }).getAttribute('aria-disabled')).toBe('true');
    await act(async () => {
      release();
    });
    await flush();
    expect(client.trySource).toHaveBeenCalledTimes(1);
    expect(screen.getByRole('button', { name: 'Next' }).getAttribute('aria-disabled')).not.toBe(
      'true',
    );
  });

  it('offers what the source has for a field, each with its value, and tries again with the one chosen', async () => {
    const needs = {
      ok: false,
      issues: [{ field: 'datasource_uid', code: 'required' }],
      checks: [
        { step: 'answered', result: 'passed' },
        { step: 'signedIn', result: 'passed' },
        { step: 'hasData', result: 'skipped' },
      ],
      choices: { field: 'datasource_uid', choices: [{ value: 'abc', name: 'Prod' }], more: false },
    };
    const { client } = world({
      tried: async (datasource) =>
        datasource.settings.some((setting) => setting.name === 'datasource_uid') ? PASSED : needs,
    });
    await open(client);
    await addAt('Metrics cloud');
    await signInWith('saved:cr-a');
    await click('Test');
    expect(heading()).toBe('Choose what to read');
    expect(primary()).toEqual([expect.stringMatching(/^Next/)]);
    expect(
      within(screen.getByRole('complementary', { name: 'So far' })).queryByText('Failed'),
    ).toBeNull();
    expect(screen.getByRole('button', { name: 'Next' }).getAttribute('aria-disabled')).toBe('true');
    expect(screen.getByRole('button', { name: 'Save anyway' }).getAttribute('aria-disabled')).toBe(
      'true',
    );
    expect(screen.getByRole('option', { name: 'Prod (abc)' })).toBeTruthy();
    fireEvent.change(screen.getByRole('combobox', { name: 'Data source UID' }), {
      target: { value: 'abc' },
    });
    await flush();
    expect(client.trySource.mock.calls[1]?.[1].settings).toContainEqual({
      name: 'datasource_uid',
      value: 'abc',
    });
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
    await open(client, {
      twin: createTwin({
        ...filled(Date.UTC(2026, 9, 1)),
        plugins: [{ id: 'alpha', name: 'alpha', running: true }],
        credentials: { alpha: [] },
        bindings: { alpha: [] },
        declarations: {
          alpha: {
            reason: '',
            maxLabelBytes: 64,
            types: [],
            slots: [{ name: 'token', title: 'API access', description: '', accepts: [] }],
          },
        },
      }),
    });
    await addAt('Metrics cloud');
    expect(screen.getByRole('button', { name: 'Test' }).getAttribute('aria-disabled')).toBe('true');
    expect(
      screen.getByRole('button', { name: 'Test' }).getAttribute('aria-describedby'),
    ).toBeTruthy();
    expect(vi.mocked(client.trySource)).not.toHaveBeenCalled();
  });

  it('starts a new source with no sign-in, and with none chosen where one is needed, never with a saved one', async () => {
    const { client } = world();
    await open(client);
    await addAt();
    expect(screen.getByRole<HTMLSelectElement>('combobox', { name: /Sign in with/ }).value).toBe(
      'none',
    );
    await click('Sources');
    await click('Discard');
    await addAt('Metrics cloud');
    expect(screen.getByRole<HTMLSelectElement>('combobox', { name: /Sign in with/ }).value).toBe(
      '',
    );
    expect(screen.getByRole('button', { name: 'Test' }).getAttribute('aria-disabled')).toBe('true');
  });

  it.each([
    [
      'names the switch too',
      ['url', 'allow_insecure_http'],
      'The plugin does not accept this address as it is. Change it, or turn on “Allow plain HTTP”.',
    ],
    ['names the address alone', ['url'], 'The plugin does not accept this address.'],
  ])(
    'shows every field of the product, and says at them what the plugin refused: its answer %s',
    async (_how, named, verdict) => {
      const skipped = ['answered', 'signedIn', 'hasData'].map((step) => ({
        step,
        result: 'skipped',
      }));
      const { client } = world({
        tried: async () => ({
          ok: false,
          issues: named.map((field) => ({ field, code: 'invalid' })),
          checks: skipped,
        }),
      });
      await open(client);
      await addAt('Metrics server', 'http://metrics.example');
      // Every field the product declares, and nothing is guessed of what one is for.
      const plain = () => screen.getByRole('radiogroup', { name: 'Allow plain HTTP' });
      expect(plain()).toBeTruthy();
      await click('Test');
      expect(screen.getByText(verdict)).toBeTruthy();
      expect(primary()).toEqual(['Change the address']);
      await click('Change the address');
      // Where a switch lets the address through, the switch alone is pointed at.
      expect(
        describedBy(screen.getByRole('textbox', { name: /^Address/ }))
          .join(' ')
          .includes('The plugin does not accept this address.'),
      ).toBe(named.length === 1);
      expect(
        screen.queryByText('Turn this on for this address, or change the address.') !== null,
      ).toBe(named.length === 2);
      fireEvent.click(within(plain()).getByRole('radio', { name: 'On' }));
      expect(screen.queryByText(/does not accept this address|Turn this on/)).toBeNull();
      await click('Test');
      expect(client.trySource.mock.calls[1]?.[1].settings).toContainEqual({
        name: 'allow_insecure_http',
        value: 'true',
      });
    },
  );

  it.each([
    [
      'address',
      [
        { step: 'answered', result: 'failed', reason: 'certificateUntrusted' },
        { step: 'signedIn', result: 'skipped' },
        { step: 'hasData', result: 'skipped' },
      ],
      'Change the address',
    ],
    [
      'sign-in',
      [
        { step: 'answered', result: 'passed' },
        { step: 'signedIn', result: 'failed' },
        { step: 'hasData', result: 'skipped' },
      ],
      'Change sign-in',
    ],
    [
      'data',
      [
        { step: 'answered', result: 'passed' },
        { step: 'signedIn', result: 'passed' },
        { step: 'hasData', result: 'failed' },
      ],
      'Test again',
    ],
  ])('leads with one button by the step that failed: the %s', async (_step, checks, lead) => {
    const { client } = world({ tried: async () => ({ ok: false, issues: [], checks }) });
    await open(client);
    await addAt();
    await click('Test');
    expect(primary()).toEqual([lead]);
    expect(screen.queryByRole('button', { name: 'Back' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Change the address' }) === null).toBe(
      lead === 'Change sign-in',
    );
  });

  it('says of a certificate that the connection is not trusted', async () => {
    const { client } = world({
      tried: async () => ({
        ok: false,
        issues: [],
        checks: [{ step: 'answered', result: 'failed', reason: 'certificateUntrusted' }],
      }),
    });
    await open(client);
    await addAt();
    await click('Test');
    expect(steps()).toEqual(['The connection is not trustedmetrics.example']);
  });

  it('says that no sign-in is needed where the data was read without one', async () => {
    const { client } = world({
      tried: async () => ({
        ok: true,
        issues: [],
        checks: [
          { step: 'answered', result: 'passed' },
          { step: 'signedIn', result: 'skipped' },
          { step: 'hasData', result: 'passed' },
        ],
      }),
    });
    await open(client);
    await addAt();
    await click('Test');
    expect(steps()).toEqual([
      'The server answersmetrics.example',
      'No sign-in is needed',
      'It has data to read',
    ]);
  });

  it('shows two problems and how many more there are', async () => {
    const saved = ['A', 'B', 'C', 'D'].map((name, index) => source(`ds-${String(index)}`, name));
    const health: Health[] = saved.map(({ id }) => ({
      pluginId: 'alpha',
      connection: 'default',
      datasource: id,
      lastGood: 0,
      since: 1,
      class: 'unavailable',
      stopped: [],
      unansweredSince: 0,
    }));
    const { client } = world({ saved, health });
    await open(client, { twin: credentials('ds-0', 'ds-1', 'ds-2', 'ds-3') });
    expect(screen.getAllByText(/cannot be reached/)).toHaveLength(2);
    await click('2 more sources need you: C, D');
    expect(screen.getByRole('region', { name: 'C' })).toBeTruthy();
  });

  it('asks nothing of its own before a delete: the host asks, and its question names who stops reading', async () => {
    const { client } = world({
      saved: [source('ds-1', 'Main')],
      bindings: {
        'beta/b-1': [
          {
            provider: { pluginId: 'alpha', connection: 'default' },
            datasource: 'ds-1',
            values: [],
          },
        ],
      },
    });
    await open(client, { twin: credentials('ds-1') });
    await click('Main');
    await click('Delete');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(client.remove).toHaveBeenCalledTimes(1);
  });

  it('asks before changes that are not saved are left', async () => {
    const { client } = world({ saved: [source('ds-1', 'Main')] });
    await open(client, { twin: credentials('ds-1') });
    await click('Main');
    await click('Edit');
    type(/^Name/, 'Renamed');
    await click('Sources');
    await click('Cancel', within(screen.getByRole('dialog', { name: 'Discard your changes?' })));
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: /^Name/ }).value).toBe('Renamed');
    await click('Sources');
    await click('Discard', within(screen.getByRole('dialog')));
    expect(card('Main')).toBeTruthy();
  });

  it('takes the focus to the form that opens and back to the source once it is saved', async () => {
    const { client } = world({ saved: [source('ds-1', 'Main')] });
    await open(client, { twin: credentials('ds-1') });
    await click('Main');
    await click('Edit');
    expect(document.activeElement).toBe(screen.getByRole('textbox', { name: /^Name/ }));
    await click('Save');
    expect(document.activeElement?.getAttribute('aria-label')).toBe('Main');
  });

  it('finds a source by a connection that reads it, and says when nothing matches', async () => {
    const many = Array.from({ length: 10 }, (_, index) =>
      source(
        `ds-${String(index)}`,
        `Source ${String(index)}`,
        'metrics',
        `https://host-${String(index)}.example`,
      ),
    );
    const { client } = world({
      saved: many,
      bindings: {
        'beta/b-1': [
          {
            provider: { pluginId: 'alpha', connection: 'default' },
            datasource: 'ds-4',
            values: [],
          },
        ],
      },
    });
    await open(client);
    fireEvent.change(screen.getByRole('searchbox', { name: 'Search sources' }), {
      target: { value: 'east' },
    });
    await flush();
    expect(
      within(screen.getByRole('list', { name: 'Sources' })).getAllByRole('button'),
    ).toHaveLength(1);
    fireEvent.change(screen.getByRole('searchbox', { name: 'Search sources' }), {
      target: { value: 'nowhere' },
    });
    await flush();
    expect(screen.getByText('No source matches “nowhere”.')).toBeTruthy();
  });

  it('says nothing of plugins while it loads, and offers to ask again where the host does not answer', async () => {
    const { client } = world();
    let late: () => void = () => undefined;
    let answers = false;
    const providers = client.providers;
    client.providers = async () => (answers ? providers() : new Promise(() => undefined));
    await open(client, {
      limit: (end) => {
        late = end;
        return () => undefined;
      },
    });
    expect(screen.queryByText(/No installed plugin/)).toBeNull();
    await act(async () => {
      late();
    });
    answers = true;
    await click('Retry');
    expect(screen.getByRole('heading', { name: 'Connect your first source' })).toBeTruthy();
  });

  // A close of the tab forgets a typed secret, so the tab asks: the mark is what every close asks about.
  it('marks its tab while a secret is typed, and only then', async () => {
    const { client } = world();
    const { marked, view } = await open(client);
    const added = heldSince();
    await addAt();
    expect(marked()).toBe(false);
    expect(added()).toEqual(['Metrics server']);
    await signInWith('new:core.bearer/v1');
    fireEvent.change(screen.getByLabelText(/token/i, { selector: 'input' }), {
      target: { value: 'typed-secret' },
    });
    expect(marked()).toBe(true);
    // The tab speaks for the draft: it is not asked about twice.
    expect(added()).toEqual([]);
    view.unmount();
    expect(marked()).toBe(true);
  });

  it('takes the mark back when the secret is forgotten', async () => {
    const { client } = world();
    const { marked } = await open(client);
    await addAt();
    await signInWith('new:core.bearer/v1');
    fireEvent.change(screen.getByLabelText(/token/i, { selector: 'input' }), {
      target: { value: 'typed-secret' },
    });
    await click('Sources');
    expect(marked()).toBe(false);
  });

  it('forgets a typed secret when the wizard is left and when the tab is closed', async () => {
    const { client } = world();
    const { view, again, closeTab } = await open(client);
    const typeSecret = async () => {
      await signInWith('new:core.bearer/v1');
      fireEvent.change(screen.getByLabelText(/token/i, { selector: 'input' }), {
        target: { value: 'typed-secret' },
      });
      await flush();
    };

    const sent = async () => {
      await click('Test');
      return client.trySource.mock.calls.length;
    };

    await addAt();
    await typeSecret();
    await click('Sources');
    await click('Continue');
    expect(screen.getByRole('button', { name: 'Test' }).getAttribute('aria-disabled')).toBe('true');
    await typeSecret();
    view.unmount();
    await act(async () => {
      closeTab();
    });
    again();
    await flush();
    expect(screen.getByRole('button', { name: 'Test' }).getAttribute('aria-disabled')).toBe('true');
    expect(await sent()).toBe(0);
  });

  it.each([
    [
      'says that it wants one',
      [
        { step: 'answered', result: 'passed' },
        { step: 'signedIn', result: 'skipped' },
        { step: 'hasData', result: 'skipped', reason: 'signInWanted' },
      ],
      true,
    ],
    [
      'refuses the request that sent none',
      [
        { step: 'answered', result: 'passed' },
        { step: 'signedIn', result: 'failed' },
        { step: 'hasData', result: 'skipped' },
      ],
      false,
    ],
  ])(
    'says that a sign-in is needed, and never that it works, where no sign-in was sent and the server %s',
    async (_how, checks, ok) => {
      const { client } = world({ tried: async () => ({ ok, issues: [], checks }) });
      const { view } = await open(client);
      await addAt();
      await click('Test');
      expect(heading()).toBe('Metrics server needs a sign-in');
      expect(steps()).toEqual([
        'The server answersmetrics.example',
        'A sign-in is needed',
        'DataNot checked',
      ]);
      expect(view.container.textContent).not.toMatch(
        /works|Passed|refused|is needed to|No sign-in is needed/,
      );
      expect(primary()).toEqual(['Change sign-in']);
      await click('Save anyway');
      await click('Save source');
      expect(describedBy(card('Metrics server'))[1]).toBe('Sign-in needed');
    },
  );

  it('asks for a sign-in, and says of none that it was refused, where reads of a source without one are denied', async () => {
    const health: Health[] = [
      {
        pluginId: 'alpha',
        connection: 'default',
        datasource: 'ds-1',
        lastGood: 0,
        since: 1,
        class: 'denied',
        stopped: [],
        unansweredSince: 0,
      },
    ];
    const { client } = world({
      saved: [source('ds-1', 'Main', 'metrics', 'https://a.example', '')],
      health,
    });
    const { view } = await open(client);
    expect(screen.getByText(/needs a sign-in/).textContent).toBe('Main needs a sign-in');
    expect(describedBy(card('Main'))[1]).toBe('Sign-in needed');
    expect(view.container.textContent).not.toMatch(/refused|expired/);
    expect(screen.getByRole('button', { name: 'Change sign-in' })).toBeTruthy();
  });

  it.each([
    ['localhost:9090', 'Start with http:// or https://'],
    ['not an address', 'Start with http:// or https://'],
    ['http://ada:hunter2@metrics.example', 'Put the user and password under Sign-in'],
    ['https://ada:hunter 2@metrics.example', 'Put the user and password under Sign-in'],
    ['https://metrics.example/?token=hunter2', 'Leave out everything from ? or #.'],
  ])(
    'says at the address what is wrong with %s, sends nothing, and repeats no password',
    async (address, problem) => {
      const { client } = world();
      const { view } = await open(client);
      await addAt('Metrics server', address);
      const field = () => screen.getByRole<HTMLInputElement>('textbox', { name: /^Address/ });
      fireEvent.blur(field());
      await flush();
      expect(describedBy(field()).join(' ')).toContain(problem);
      expect(screen.getByRole('button', { name: 'Test' }).getAttribute('aria-disabled')).toBe(
        'true',
      );
      expect(view.container.textContent).not.toContain('hunter');
      await click('Sources');
      await click('Continue');
      expect(field().value.includes('@') || field().value.includes('hunter2@')).toBe(false);
      expect(client.trySource).not.toHaveBeenCalled();
    },
  );

  it('says nothing at an address while its start is being typed', async () => {
    const { client } = world();
    await open(client);
    await addAt('Metrics server', 'https:/');
    expect(describedBy(screen.getByRole('textbox', { name: /^Address/ })).join(' ')).not.toContain(
      'Start with',
    );
  });

  it('says one plain sentence for words of the host that are no sentence for a person', async () => {
    const { client } = world({
      tried: async () => {
        throw refusal('about:blank', 'INVALID_REQUEST', 400, 'the signal request is invalid');
      },
    });
    const { view } = await open(client);
    await addAt();
    await click('Test');
    expect(screen.getByRole('alert').textContent).toBe(
      'Omniview could not do that. Check the settings and try again.',
    );
    expect(view.container.textContent).not.toContain('signal request');
  });

  it('explains nothing that the fields say themselves', async () => {
    const { client } = world();
    const { view } = await open(client);
    const explaining =
      /Your connections show|reads from it|How you find it|ask you first|choose from|tested after saving/;
    expect(view.container.textContent).not.toMatch(explaining);
    await addAt('Metrics cloud');
    expect(view.container.textContent).not.toMatch(explaining);
  });

  it('has no command of the page beside the one primary of the steps and of an edit', async () => {
    const { client } = world({ saved: [source('ds-1', 'Main')] });
    await open(client, { twin: credentials('ds-1') });
    const commands = () =>
      ['Add source', 'Refresh'].filter((name) => screen.queryByRole('button', { name }) !== null);
    await click('Main');
    await click('Edit');
    expect(commands()).toEqual([]);
    expect(primary()).toEqual(['Save']);
    await click('Cancel');
    expect(commands()).toEqual(['Add source', 'Refresh']);
    await click('Add source');
    expect(commands()).toEqual([]);
  });

  // Names and marks are claims: any plugin can call a product of its own by another's name, with its mark.
  it('says which plugin an installed plugin\u2019s product is from, on every surface that names it, and nothing of a built-in', async () => {
    const claim: Form = {
      fields: TYPED.fields,
      credentialSlots: [],
      types: [
        {
          ...TYPED.types![0],
          name: 'Grafana Cloud',
          icon: 'SiGrafana',
          credentialSlots: [],
          triesSignIn: false,
        },
      ],
    };
    const foreign = { pluginId: 'gamma', name: 'Gamma \u202eTools', connections: [] };
    const { client } = world({
      providers: [FIXED, NATIVE, foreign],
      form: claim,
      formOf: { alpha: TYPED },
      saved: [],
    });
    await open(client, { listed: [connection('gamma', 'g-1', 'Lab'), EAST] });
    const from = 'from the plugin \u2068Gamma Tools\u2069';
    expect(describedBy(screen.getByRole('button', { name: 'Grafana Cloud' }))[0]).toBe(from);
    expect(describedBy(screen.getByRole('button', { name: 'Metrics server' }))[0]).toBe(
      'A metrics server you run.',
    );
    await click('Grafana Cloud');
    expect(screen.getByRole('complementary', { name: 'So far' }).textContent).toContain(from);
    type(/^Address/, 'https://claimed.example');
    await click('Test');
    await click('Next');
    // Who is told what is in a connection is said with its plugin: the product's name alone is a claim.
    expect(
      screen.getByText(
        `Grafana Cloud ${from} is told the names, kinds and scopes of what is in East, and runs the queries of its charts, until you stop sharing.`,
      ),
    ).toBeTruthy();
    await click('Save source');
    expect(describedBy(card('Grafana Cloud'))).toContain(from);
  });

  it('gives the focus to the new source after its save, and to the next one after a delete', async () => {
    const { client } = world({ saved: [source('ds-1', 'Main'), source('ds-2', 'Second')] });
    await open(client, { twin: credentials('ds-1', 'ds-2') });
    await click('Metrics server');
    type(/^Address/, 'https://metrics.example');
    await click('Test');
    await click('Next');
    await click('Save source');
    expect(document.activeElement).toBe(card('Metrics server'));
    await click('Main');
    await click('Delete');
    expect(document.activeElement).toBe(card('Second'));
  });

  it('ends the wait of a test that hangs when it is cancelled, and tells the host to stop it', async () => {
    let hangs = true;
    let stopped: AbortSignal | undefined;
    const { client } = world({
      tried: async () => (hangs ? new Promise<never>(() => undefined) : PASSED),
    });
    const tried = client.trySource;
    client.trySource = vi.fn(async (...args: Parameters<typeof tried>) => {
      stopped = args[3];
      return tried(...args);
    });
    await open(client);
    await addAt();
    await click('Test');
    hangs = false;
    await click('Cancel');
    expect(stopped?.aborted).toBe(true);
    await addAt();
    expect(screen.getByRole('button', { name: 'Test' }).getAttribute('aria-disabled')).not.toBe(
      'true',
    );
  });
});

describe('the form of a new source', () => {
  const plainRefused = (datasource: Datasource): TestResult | null =>
    datasource.settings.some((each) => each.name === 'allow_insecure_http' && each.value === 'true')
      ? null
      : {
          ok: false,
          issues: [
            { field: 'url', code: 'invalid' },
            { field: 'allow_insecure_http', code: 'invalid' },
          ],
        };
  // What a button that is off says of itself is no red: it stands hidden beside the button.
  const red = () =>
    screen.queryByText(/does not accept|Turn this on|Start with|not an address/, {
      ignore: '[hidden]',
    });
  const address = () => screen.getByRole('textbox', { name: /^Address/ });
  const plain = () => screen.getByRole('radiogroup', { name: 'Allow plain HTTP' });
  const atTheAddress = () =>
    (plain().compareDocumentPosition(screen.getByRole('textbox', { name: /^Name/ })) &
      Node.DOCUMENT_POSITION_FOLLOWING) !==
    0;

  it('offers the plain HTTP switch at an address of this computer, with nothing red, and leaves it there once on', async () => {
    const { client } = world({ refusal: plainRefused });
    await open(client);
    await addAt('Metrics server', 'http://127.0.0.1:9090');
    await flush();
    fireEvent.blur(address());
    await flush();
    expect(red()).toBeNull();
    expect(atTheAddress()).toBe(true);

    fireEvent.click(within(plain()).getByRole('radio', { name: 'On' }));
    await flush();

    expect(atTheAddress()).toBe(true);
    expect(screen.getByRole('button', { name: 'Test' }).getAttribute('aria-disabled')).not.toBe(
      'true',
    );
  });

  it('says nothing red of an address before its field is left', async () => {
    const { client } = world({ refusal: plainRefused });
    await open(client);
    await addAt('Metrics server', 'http://metrics.example');
    await flush();
    expect(red()).toBeNull();
    // Elsewhere the switch keeps its place among the settings.
    expect(atTheAddress()).toBe(false);

    fireEvent.blur(address());
    await flush();

    expect(red()?.textContent).toContain('Turn this on for this address, or change the address.');
  });

  it('ticks none of two connections', async () => {
    const { client } = world();
    await open(client, { listed: [EAST, connection('beta', 'b-2', 'West')] });
    await addAt();
    await click('Test');
    await click('Next');

    expect(screen.getAllByRole<HTMLInputElement>('checkbox').map((box) => box.checked)).toEqual([
      false,
      false,
    ]);
  });

  it('keeps a connection unticked, also through another type', async () => {
    const { client } = world();
    await open(client);
    await addAt();
    await click('Test');
    await click('Next');
    fireEvent.click(screen.getByRole('checkbox', { name: 'East' }));
    await click('Back');
    await click('Back');
    await click('Back');
    await click('Metrics cloud');
    await click('Metrics server');
    await click('Next');
    type(/^Address/, 'https://metrics.example');
    await click('Test');
    await click('Next');

    expect(screen.getByRole<HTMLInputElement>('checkbox', { name: 'East' }).checked).toBe(false);
  });

  it('shows the plain HTTP switch once in the edit of a saved source, at its address', async () => {
    const local = {
      ...source('ds-1', 'Main', 'metrics', 'http://127.0.0.1:9090', ''),
      settings: [
        { name: 'url', value: 'http://127.0.0.1:9090' },
        { name: 'allow_insecure_http', value: 'true' },
      ],
    };
    const { client } = world({ saved: [local] });
    await open(client);
    fireEvent.click(card('Main'));
    await flush();

    await click('Edit');

    expect(screen.getAllByRole('radiogroup', { name: 'Allow plain HTTP' })).toHaveLength(1);
  });

  it.each([
    ['http://prometheus:9090', true],
    ['http://prom.lan:9090', true],
    ['http://prom.local', true],
    ['http://prom.internal', true],
    ['http://172.20.0.5', true],
    ['http://[fd00::1]:9090', true],
    ['http://metrics.example', false],
    ['http://172.32.0.5', false],
    ['http://169.254.169.254', false],
    ['http://8.8.8.8', false],
  ])(
    'puts the switch at the address %s where it is of this computer or a private network: %s',
    async (at, expected) => {
      const { client } = world({ refusal: plainRefused });
      await open(client);
      await addAt('Metrics server', at);
      await flush();

      expect(atTheAddress()).toBe(expected);
    },
  );

  it('ticks the only connection of the product that is chosen, not the one of the product before', async () => {
    const other: Form = {
      ...TYPED,
      types: [{ ...TYPED.types![0], id: 'other', name: 'Other metrics' }],
    };
    const gamma = {
      pluginId: 'gamma',
      name: 'Gamma',
      connections: [{ connection: 'default', name: 'Built in' }],
    };
    const { client } = world({ providers: [FIXED, gamma], formOf: { gamma: other } });
    await open(client, {
      listed: [
        connection('alpha', 'a-1', 'One of alpha'),
        connection('gamma', 'g-1', 'One of gamma'),
      ],
    });
    await click('Metrics server');
    await click('Back');
    await click('Other metrics');
    await click('Next');
    type(/^Address/, 'https://metrics.example');
    await click('Test');
    await click('Next');

    expect(screen.getByRole<HTMLInputElement>('checkbox', { name: 'One of alpha' }).checked).toBe(
      true,
    );
  });
});
