// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { connection, createTwin, fakeConnections, filled, refusal } from '../credentials-page/testing';
import { createDataSourcesPage } from './DataSourcesPage';
import type { Binding, CatalogSignal, DatasourcesClient, Preference } from './types';

const BOUND: Binding = { provider: { pluginId: 'alpha', connection: 'default' }, datasource: '', values: [] };
const source = (connectionId: string, datasourceUid = '') => ({ pluginId: connectionId === 'b-1' ? 'beta' : 'alpha', connectionId, datasourceUid });
const CPU: CatalogSignal = { id: 'cpu.usage', display: 'CPU', source: source('b-1'), alternatives: [{ source: source('default') }] };

function world(over: { bindings?: Binding[]; preferences?: Preference[]; add?: () => Promise<void> } = {}) {
  let bindings = over.bindings ?? [];
  let preferences = over.preferences ?? [];
  const lists: string[] = [];
  const client: DatasourcesClient = {
    providers: async () => [
      { pluginId: 'alpha', name: 'Alpha', connections: [{ connection: 'default', name: 'Built in' }] },
      { pluginId: 'beta', name: 'Beta', connections: [] },
    ],
    settings: async () => ({ fields: [], credentialSlots: [] }),
    list: async () => ({ datasources: [], droppedValues: 0 }),
    save: async () => undefined,
    remove: async () => undefined,
    test: async () => ({ ok: true, issues: [] }),
    bindings: vi.fn(async () => {
      lists.push('bindings');
      return bindings;
    }),
    addBinding: vi.fn(async () => over.add?.()),
    removeBinding: vi.fn(async () => {
      lists.push('remove');
      bindings = [];
    }),
    preferences: async () => preferences,
    setPreference: vi.fn(async () => {
      preferences = [];
    }),
    signals: async () => [CPU],
  };
  return { client, lists };
}

const flush = async () => {
  await act(async () => {
    for (let turn = 0; turn < 30; turn += 1) {
      await Promise.resolve();
    }
  });
};

async function open(client: DatasourcesClient, about: string | undefined = 'East') {
  const page = createDataSourcesPage({ client, credentials: createTwin(filled(Date.UTC(2026, 9, 1))).client });
  const connections = fakeConnections([connection('beta', 'b-1', 'East'), connection('gamma', 'g-1', 'West')]);
  render(<page.Page {...({ connections: { store: connections.source } } as unknown as Parameters<typeof page.Page>[0])} />);
  await flush();
  if (about !== undefined) {
    const box = routes().getByRole<HTMLSelectElement>('combobox', { name: /Connection/ });
    const option = within(box).getAllByRole<HTMLOptionElement>('option').find((each) => each.textContent?.startsWith(about));
    fireEvent.change(box, { target: { value: option!.value } });
    await flush();
  }
}

const routes = () => within(screen.getByRole('region', { name: 'Sources of a connection' }));
const bound = () => routes().queryAllByRole('button', { name: /^Remove / });
const choose = async (name: RegExp, label: RegExp) => {
  const box = routes().getByRole<HTMLSelectElement>('combobox', { name });
  const option = within(box).getAllByRole<HTMLOptionElement>('option').find((each) => label.test(each.textContent ?? ''));
  fireEvent.change(box, { target: { value: option!.value } });
  await flush();
};

const bind = async () => {
  await choose(/Bind to/, /Built in/);
  fireEvent.click(routes().getByRole('button', { name: 'Bind' }));
  await flush();
};

afterEach(cleanup);

describe('the sources of a connection', () => {
  it('calls for a binding only at a press, and shows none until the list says so', async () => {
    const { client } = world();
    await open(client);
    await choose(/Bind to/, /Built in/);
    expect(client.addBinding).not.toHaveBeenCalled();

    fireEvent.click(routes().getByRole('button', { name: 'Bind' }));
    await flush();

    expect(client.addBinding).toHaveBeenCalledWith({ plugin: 'beta', connection: 'b-1' }, { plugin: 'alpha', connection: 'default' }, '');
    expect(bound()).toHaveLength(0);
  });

  it('changes nothing when the host refuses the binding, and says why', async () => {
    const { client } = world({ add: async () => Promise.reject(refusal('omniview:signals/refused', 'FORBIDDEN', 403, 'The change was not confirmed.')) });
    await open(client);
    await bind();

    expect(bound()).toHaveLength(0);
    expect(routes().getByRole('alert')).toHaveTextContent('The change was not confirmed.');
  });

  it('lists again when the last binding is removed', async () => {
    const { client, lists } = world({ bindings: [BOUND] });
    await open(client);
    expect(bound()).toHaveLength(1);
    lists.length = 0;
    fireEvent.click(routes().getByRole('button', { name: /^Remove / }));
    await flush();

    expect(lists).toEqual(['remove', 'bindings']);
    expect(bound()).toHaveLength(0);
  });

  it('offers no binding for a connection whose plugin serves no signals, and says why', async () => {
    const { client } = world();
    await open(client, 'West');

    expect(routes().queryByRole('button', { name: 'Bind' })).toBeNull();
    expect(screen.getByRole('region', { name: 'Sources of a connection' })).toHaveTextContent('This connection\'s plugin serves no signals, so nothing can be bound to it.');
    expect(client.bindings).not.toHaveBeenCalled();
  });

  it('says what a binding tells the other plugin', async () => {
    const { client } = world();
    await open(client);

    expect(screen.getByRole('region', { name: 'Sources of a connection' })).toHaveTextContent('the names, kinds and scopes of this connection\'s resources');
  });

  it('sends no source when the choice is automatic', async () => {
    const { client } = world({ preferences: [{ signal: 'cpu.usage', source: { pluginId: 'alpha', connection: 'default' }, datasource: '' }] });
    await open(client);
    await choose(/CPU/, /^Automatic/);

    expect(client.setPreference).toHaveBeenCalledWith({ plugin: 'beta', connection: 'b-1' }, 'cpu.usage', null, '');
  });
});
