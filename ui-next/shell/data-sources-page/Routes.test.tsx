// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { connection, createTwin, fakeConnections, filled, refusal } from '../credentials-page/testing';
import { createDataSourcesPage } from './DataSourcesPage';
import type { Binding, CatalogSignal, Datasource, DatasourcesClient, Preference } from './types';

const BOUND: Binding = { provider: { pluginId: 'alpha', connection: 'default' }, datasource: 'ds-1', values: [{ name: 'cluster', value: 'prod' }] };
const claim = (pluginId: string, connectionId: string, datasourceUid = '') => ({ provider: { pluginId, connectionId }, source: { pluginId, connectionId: '', datasourceUid } });
const CPU: CatalogSignal = { id: 'cpu.usage', display: 'CPU', ...claim('beta', 'b-1'), alternatives: [claim('alpha', 'default', 'ds-1')] };
const ds = (id: string, name: string): Datasource => ({ id, name, credentialSlot: '', settings: [] });

type Over = {
  bindings?: Binding[];
  preferences?: Preference[];
  signals?: () => Promise<readonly CatalogSignal[]>;
  add?: () => Promise<void>;
  list?: (plugin: string) => Promise<readonly Datasource[]>;
};

function world(over: Over = {}) {
  let bindings = over.bindings ?? [];
  let preferences = over.preferences ?? [];
  const lists: string[] = [];
  const stored: Record<string, Datasource[]> = { alpha: [ds('ds-1', 'Metrics'), ds('ds-2', 'Logs')], delta: [ds('ds-9', 'Traces')] };
  const client = {
    providers: async () => [
      { pluginId: 'alpha', name: 'Alpha', connections: [{ connection: 'default', name: 'Built in' }] },
      { pluginId: 'beta', name: 'Beta', connections: [] },
      { pluginId: 'delta', name: 'Delta', connections: [{ connection: 'default', name: 'Own' }] },
    ],
    settings: async () => ({ fields: [], credentialSlots: [] }),
    list: async (target: { readonly plugin: string }) => ({ datasources: await (over.list?.(target.plugin) ?? Promise.resolve(stored[target.plugin] ?? [])), droppedValues: 0 }),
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
    signals: over.signals ?? (async () => [CPU]),
  } satisfies DatasourcesClient;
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
    await choose(/^Connection/, new RegExp(`^${about}`));
  }
}

const section = () => screen.getByRole('region', { name: 'Sources of a connection' });
const routes = () => within(section());
const bound = () => routes().queryAllByRole('button', { name: /^Remove / });
const box = (name: RegExp) => routes().getByRole<HTMLSelectElement>('combobox', { name });
const offered = (name: RegExp) => within(box(name)).getAllByRole<HTMLOptionElement>('option').filter((each) => each.value !== '').map((each) => each.textContent);
const choose = async (name: RegExp, label: RegExp) => {
  const select = box(name);
  const option = within(select).getAllByRole<HTMLOptionElement>('option').find((each) => label.test(each.textContent ?? ''));
  fireEvent.change(select, { target: { value: option!.value } });
  await flush();
};

const press = async (name: string | RegExp, scope = routes()) => {
  fireEvent.click(scope.getByRole('button', { name }));
  await flush();
};

const bindTo = async (label: RegExp) => {
  await choose(/Bind to/, label);
  await press('Bind');
};

beforeAll(() => {
  const proto = HTMLDialogElement.prototype as unknown as { showModal?: () => void; close?: () => void };
  proto.showModal ??= function showModal(this: HTMLDialogElement) {
    this.setAttribute('open', '');
  };

  proto.close ??= function close(this: HTMLDialogElement) {
    this.removeAttribute('open');
  };
});
afterEach(cleanup);

describe('the sources of a connection', () => {
  it('calls for a binding only at a press, with the data source that is chosen, and shows none until the list says so', async () => {
    const { client } = world();
    await open(client);
    await choose(/Bind to/, /Built in/);
    await choose(/Data source/, /^Logs/);
    expect(client.addBinding).not.toHaveBeenCalled();
    await press('Bind');

    expect(client.addBinding).toHaveBeenCalledWith({ plugin: 'beta', connection: 'b-1' }, { plugin: 'alpha', connection: 'default' }, 'ds-2');
    expect(bound()).toHaveLength(0);
  });

  it('changes nothing when the host refuses the binding, says why, and says it no more once one is taken', async () => {
    let refuse = true;
    const { client } = world({ add: async () => (refuse ? Promise.reject(refusal('omniview:signals/refused', 'FORBIDDEN', 403, 'The change was not confirmed.')) : undefined) });
    await open(client);
    await bindTo(/Built in/);
    expect(bound()).toHaveLength(0);
    expect(routes().getByRole('alert')).toHaveTextContent('The change was not confirmed.');

    refuse = false;
    await press('Bind');
    expect(routes().queryByRole('alert')).toBeNull();
  });

  it('asks before it removes a binding, says what that does, and lists again', async () => {
    const { client, lists } = world({ bindings: [BOUND] });
    await open(client);
    await press('Remove Alpha · Built in, Metrics');
    expect(client.removeBinding).not.toHaveBeenCalled();
    expect(screen.getByRole('dialog')).toHaveTextContent('It stops at once and ends open watches that read through it. Values saved with it are discarded and cannot be entered again here.');
    lists.length = 0;
    await press('Remove', within(screen.getByRole('dialog')));

    expect(client.removeBinding).toHaveBeenCalledWith({ plugin: 'beta', connection: 'b-1' }, { plugin: 'alpha', connection: 'default' }, 'ds-1');
    expect(lists).toEqual(['remove', 'bindings']);
    expect(bound()).toHaveLength(0);
    expect(section().contains(document.activeElement)).toBe(true);
  });

  it('offers no binding for a connection whose plugin serves no signals, and says why', async () => {
    const { client } = world();
    await open(client, 'West');

    expect(routes().queryByRole('button', { name: 'Bind' })).toBeNull();
    expect(section()).toHaveTextContent('This connection\'s plugin serves no signals, so nothing can be bound to it.');
    expect(client.bindings).not.toHaveBeenCalled();
  });

  it('says when a binding is needed, what it tells which plugin, and when a choice applies', async () => {
    const { client } = world();
    await open(client);
    expect(section()).toHaveTextContent('You need this only when another plugin should answer for this connection.');
    expect(section()).toHaveTextContent('A binding tells the other plugin the names, kinds and scopes');
    await choose(/Bind to/, /Built in/);

    expect(section()).toHaveTextContent('A binding tells Alpha the names, kinds and scopes of this connection\'s resources.');
    expect(routes().getByRole('heading', { name: 'Read signals from' })).toBeVisible();
    expect(section()).toHaveTextContent('Automatic lets Omniview choose. A choice applies from the next read.');
    expect(offered(/Data source/)).toEqual(['Every data source, also ones added later', 'Metrics', 'Logs']);
  });

  it('sends the provider of the chosen claim and its data source, and no source for automatic', async () => {
    const { client } = world();
    await open(client);
    await choose(/CPU/, /Built in, Metrics/);
    expect(client.setPreference).toHaveBeenLastCalledWith({ plugin: 'beta', connection: 'b-1' }, 'cpu.usage', { plugin: 'alpha', connection: 'default' }, 'ds-1');
    await choose(/CPU/, /^Automatic/);
    expect(client.setPreference).toHaveBeenLastCalledWith({ plugin: 'beta', connection: 'b-1' }, 'cpu.usage', null, '');
  });

  it('shows every saved choice with a way back to Automatic, though the catalogue answers nothing', async () => {
    const { client } = world({
      preferences: [{ signal: 'memory.used', source: { pluginId: 'alpha', connection: 'default' }, datasource: 'ds-2' }],
      signals: async () => Promise.reject(refusal('omniview:signals/refused', 'UNAVAILABLE', 503, 'The signals were not read.')),
    });
    await open(client);
    expect(box(/memory.used/).selectedOptions[0]).toHaveTextContent('Alpha · Built in, Logs');
    await choose(/memory.used/, /^Automatic/);

    expect(client.setPreference).toHaveBeenCalledWith({ plugin: 'beta', connection: 'b-1' }, 'memory.used', null, '');
  });

  it('drops the data sources of a source that is no longer chosen, and binds nothing until those of the chosen one are read', async () => {
    let first!: (list: Datasource[]) => void;
    let second!: (list: Datasource[]) => void;
    const { client } = world();
    await open(client);
    client.list = async (target: { readonly plugin: string }) => ({
      datasources: await new Promise<Datasource[]>((resolve) => {
        if (target.plugin === 'alpha') {
          first = resolve;
        } else {
          second = resolve;
        }
      }),
      droppedValues: 0,
    });
    await choose(/Bind to/, /Built in/);
    await choose(/Bind to/, /Own/);
    await press('Bind');
    expect(client.addBinding).not.toHaveBeenCalled();
    await act(async () => {
      second([ds('ds-9', 'Traces')]);
    });
    await act(async () => {
      first([ds('ds-1', 'Metrics')]);
    });
    await flush();

    expect(offered(/Data source/)).toEqual(['Every data source, also ones added later', 'Traces']);
  });

  it('says that the data sources could not be read, binds nothing then, and tries again', async () => {
    let broken = true;
    const { client } = world({ list: async (plugin) => (broken && plugin === 'alpha' ? Promise.reject(refusal('omniview:signals/refused', 'UNAVAILABLE', 503, 'The list was not read.')) : [ds('ds-1', 'Metrics')]) });
    await open(client);
    await choose(/Bind to/, /Built in/);
    expect(routes().getByRole('alert')).toHaveTextContent('The list was not read.');
    await press('Bind');
    expect(client.addBinding).not.toHaveBeenCalled();
    broken = false;
    await press('Try again');

    expect(offered(/Data source/)).toEqual(['Every data source, also ones added later', 'Metrics']);
  });

  it('offers no route that is bound already, so that its saved values stay', async () => {
    const { client } = world({ bindings: [BOUND] });
    await open(client);
    await choose(/Bind to/, /Built in/);

    expect(offered(/Data source/)).toEqual(['Every data source, also ones added later', 'Logs']);
    expect(section()).toHaveTextContent('cluster=prod');
  });

  it('locks the choices while a call runs', async () => {
    const { client } = world({ add: async () => new Promise<void>(() => undefined) });
    await open(client);
    await bindTo(/Built in/);

    expect(box(/Bind to/)).toBeDisabled();
    expect(box(/CPU/)).toBeDisabled();
  });

  it('reads again after a Refresh that was pressed while a call ran', async () => {
    let finish!: () => void;
    const { client, lists } = world({ add: async () => new Promise<void>((resolve) => {
      finish = resolve;
    }) });
    await open(client);
    await bindTo(/Built in/);
    lists.length = 0;
    fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
    await flush();
    await act(async () => {
      finish();
    });
    await flush();

    expect(lists).toEqual(['bindings', 'bindings']);
  });
});
