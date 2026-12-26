// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeAll, describe, expect, it } from 'vitest';
import type { HostConnection } from '../../plugins/host/connections';
import { connection, createTwin, fakeConnections, filled } from '../credentials-page/testing';
import { createDataSourcesPage } from './DataSourcesPage';
import { source, tabStrip, world, type World } from './testing';
import type { FoundSource } from './types';

// What a connection holds that looks like a source: offered, never contacted, filled into the steps for that connection alone, and hidden when a person says so.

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

const flush = async (turns = 60) => {
  await act(async () => {
    for (let turn = 0; turn < turns; turn += 1) {
      await Promise.resolve();
    }
  });
};

const EAST = connection('beta', 'east', 'East');
const WEST = connection('beta', 'west', 'West');

const at = (where: string, address = '', type = 'metrics', inside = false): FoundSource => ({ type, name: 'prometheus', where, address, inside });
const HELD = { 'beta/east': [at('Ingress monitoring/metrics', 'https://metrics.east.example')], 'beta/west': [at('Service monitoring/metrics', '', 'metrics', true), at('Service other/metrics')] };

async function open(over: World = {}, listed: readonly HostConnection[] = [EAST, WEST]) {
  const made = world({ found: HELD, ...over });
  const page = createDataSourcesPage({ client: made.client, credentials: createTwin(filled(Date.UTC(2026, 9, 1))).client, limit: () => () => undefined });
  const connections = fakeConnections(listed);
  render(<page.Page {...({ connections: { store: connections.source }, tabs: tabStrip().tabs } as unknown as Parameters<typeof page.Page>[0])} />);
  await flush();
  return made;
}

const click = async (name: string | RegExp, scope: Pick<typeof screen, 'getByRole'> = screen, role: 'button' | 'radio' | 'checkbox' = 'button') => {
  const pressed = scope.getByRole(role, { name });
  pressed.focus();
  fireEvent.click(pressed);
  await flush();
};

const strip = () => screen.queryByRole('region', { name: 'Found in your connections' });
const found = () => within(strip()!).getAllByRole('listitem').map((row) => row.textContent);
const address = () => screen.getByRole<HTMLInputElement>('textbox', { name: /^Address/ }).value;

describe('what was found in the connections', () => {
  it('is offered beside the sources, each with where it is and its address or that none is known', async () => {
    const made = await open();

    expect(found()).toEqual([
      'Metrics server in EastIngress monitoring/metrics, metrics.east.exampleUse it',
      'Metrics server in WestService monitoring/metrics, only inside the clusterUse it',
      'Metrics server in WestService other/metrics, address not knownUse it',
    ]);
    expect(made.client.trySource).not.toHaveBeenCalled();
    expect(made.client.test).not.toHaveBeenCalled();
  });

  it('fills the steps for that connection alone, with no sign-in chosen and nothing contacted', async () => {
    const made = await open();

    await click('Use it', within(within(strip()!).getAllByRole('listitem')[0]));
    expect(address()).toBe('https://metrics.east.example');
    expect(made.client.trySource).not.toHaveBeenCalled();
    expect(made.client.test).not.toHaveBeenCalled();
    await click('Test');
    expect(made.client.trySource.mock.calls[0]?.[2]).toBeNull();
    await click('Next');
    expect(screen.getByRole<HTMLInputElement>('checkbox', { name: 'East' }).checked).toBe(true);
    expect(screen.getByRole<HTMLInputElement>('checkbox', { name: 'West' }).checked).toBe(false);
  });

  it('carries nothing of one connection into what another found', async () => {
    await open();

    await click('Use it', within(within(strip()!).getAllByRole('listitem')[0]));
    await click('Cancel');
    await click('Use it', within(within(strip()!).getAllByRole('listitem')[1]));

    expect(address()).toBe('');
  });

  it('asks only a connection that is connected, leaves out a type that no plugin can add and an address that is saved, and says nothing of what cannot be known', async () => {
    const made = await open({
      saved: [source('ds-1', 'Main', 'metrics', 'https://metrics.east.example/')],
      found: { 'beta/east': [at('Ingress monitoring/metrics', 'https://metrics.east.example'), at('Service x/logs', '', 'logs')] },
    }, [EAST, WEST, connection('beta', 'off', 'Off', 'disconnected')]);

    expect(strip()).toBeNull();
    expect(screen.queryByText(/none found|nothing found/i)).toBeNull();
    expect(made.client.found.mock.calls.map(([target]) => target.connection)).toEqual(['east', 'west']);
  });

  it('draws what a connection says as text', async () => {
    await open({ found: { 'beta/east': [at('Service <img src=x onerror=alert(1)>/metrics')] } }, [EAST]);

    expect(found()[0]).toContain('Service <img src=x onerror=alert(1)>/metrics');
    expect(document.querySelector('img[src="x"]')).toBeNull();
  });

  it('hides what a person hid, connection by connection', async () => {
    const made = await open();

    await click('Hide', within(strip()!));

    expect(strip()).toBeNull();
    expect(made.client.hideFound.mock.calls).toEqual([
      [{ plugin: 'beta', connection: 'east' }, [{ type: 'metrics', where: 'Ingress monitoring/metrics' }]],
      [{ plugin: 'beta', connection: 'west' }, [{ type: 'metrics', where: 'Service monitoring/metrics' }, { type: 'metrics', where: 'Service other/metrics' }]],
    ]);
  });

  it('is a group of the Workbench\'s list, and one of it is shown with what would be contacted', async () => {
    const made = await open({ saved: [source('ds-1', 'Main')] });
    await click('Workbench', screen, 'radio');
    const list = screen.getByRole('toolbar', { name: 'Sources' });
    expect(within(list).getByRole('heading', { name: /Found in your connections/ }).textContent).toBe('Found in your connections3');

    await click('Metrics server in EastNot contacted', within(list));

    const shown = screen.getByRole('region', { name: 'Metrics server in East' });
    expect(shown.textContent).toContain('WhereIngress monitoring/metrics');
    expect(shown.textContent).toContain('Would contacthttps://metrics.east.example');
    await click('Hide', within(shown));
    expect(made.client.hideFound).toHaveBeenCalledWith({ plugin: 'beta', connection: 'east' }, [{ type: 'metrics', where: 'Ingress monitoring/metrics' }]);
    expect(within(list).queryByRole('button', { name: /in East/ })).toBeNull();
  });
});
