// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeAll, expect, it, vi } from 'vitest';
import sent from '../../../backend/pkg/signals/desktop/testdata/page_requests.json';
import {
  bound,
  connection,
  createTwin,
  fakeConnections,
  filled,
  stored,
} from '../credentials-page/testing';
import { createDataSourcesPage } from './DataSourcesPage';
import { datasourcesClient } from './service';
import { source, tabStrip, world } from './testing';
import type { DatasourcesClient } from './types';

// What the page sends to the host's signals service, held to the file that the service is tested with (backend/pkg/signals/desktop/page_test.go):
// a change of a request changes both, or one of the two tests fails.

const host = vi.hoisted(() => ({ asked: [] as Array<{ call: string; request: unknown }> }));
vi.mock(
  '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/signals/desktop/service',
  () =>
    Object.fromEntries(
      [
        'TestDatasource',
        'TrySource',
        'SetUpSource',
        'SaveDatasource',
        'DeleteDatasource',
        'AddBinding',
        'SetPreference',
      ].map((call) => [
        call,
        async (request: string) => {
          host.asked.push({ call, request: JSON.parse(request) as unknown });
          return null;
        },
      ]),
    ),
);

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

const press = async (
  role: 'button' | 'checkbox' | 'radio',
  name: string,
  scope: Pick<typeof screen, 'getByRole'> = screen,
) => {
  fireEvent.click(scope.getByRole(role, { name }));
  await flush();
};

const enter = async (name: RegExp, value: string, role: 'textbox' | 'combobox' = 'textbox') => {
  fireEvent.change(screen.getByRole(role, { name }), { target: { value } });
  await flush();
};

it('is what the service is tested with', async () => {
  const signal = {
    id: 'cpu',
    display: 'CPU',
    provider: { pluginId: 'alpha', connectionId: 'default' },
    source: { datasourceUid: 'ds-1' },
    alternatives: [
      { provider: { pluginId: 'beta', connectionId: 'b-1' }, source: { datasourceUid: '' } },
    ],
  };
  const made = world({ saved: [source('ds-1', 'Main')], signals: [signal] });
  // The service takes each call first, and the world in memory then answers it.
  const through = <
    K extends 'test' | 'trySource' | 'setUp' | 'save' | 'remove' | 'addBinding' | 'setPreference',
  >(
    call: K,
  ): DatasourcesClient[K] =>
    (async (...args: never[]) => {
      await (datasourcesClient[call] as (...sending: never[]) => Promise<unknown>)(...args);
      return (made.client[call] as (...sending: never[]) => Promise<unknown>)(...args);
    }) as DatasourcesClient[K];
  const client: DatasourcesClient = {
    ...made.client,
    test: through('test'),
    trySource: through('trySource'),
    setUp: through('setUp'),
    save: through('save'),
    remove: through('remove'),
    addBinding: through('addBinding'),
    setPreference: through('setPreference'),
  };
  const at = '2026-11-20T08:00:00.000Z';
  const twin = createTwin({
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
    bindings: { alpha: [bound('ds-1', 'token', 'cr-a')] },
    declarations: {
      alpha: {
        reason: '',
        maxLabelBytes: 64,
        types: [],
        slots: [
          { name: 'token', title: 'API access', description: '', accepts: ['core.bearer/v1'] },
        ],
      },
    },
  });
  const page = createDataSourcesPage({ client, credentials: twin.client });
  const connections = fakeConnections([connection('beta', 'b-1', 'East')]);
  render(
    <page.Page
      {...({
        connections: { store: connections.source },
        tabs: tabStrip().tabs,
      } as unknown as Parameters<typeof page.Page>[0])}
    />,
  );
  await flush();

  await press('button', 'Main');
  await press('button', 'Test');
  await press('button', 'Edit');
  await press('button', 'Save');
  await press('checkbox', 'East');
  await enter(/East reads from/, JSON.stringify(['alpha', 'default', 'ds-1']), 'combobox');
  await press('button', 'Delete');

  await press('button', 'Metrics server');
  await enter(/^Address/, 'https://metrics.example');
  await enter(/Sign in with/, 'saved:cr-a', 'combobox');
  await press('button', 'Test');
  await press('button', 'Next');
  await press('button', 'Save source');

  expect(host.asked).toEqual(sent);
});
