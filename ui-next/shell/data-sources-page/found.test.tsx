// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import type { HostConnection } from '../connections/types';
import { connection, createTwin, fakeConnections, filled } from '../credentials-page/testing';
import { createDataSourcesPage } from './DataSourcesPage';
import { source, tabStrip, world, type World } from './testing';
import type { FoundSource } from './types';

// What a connection holds that looks like a source: offered, never contacted, filled into the steps for that connection alone, and hidden when a person says so.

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
  window.localStorage.clear();
});

const flush = async (turns = 60) => {
  await act(async () => {
    for (let turn = 0; turn < turns; turn += 1) {
      await Promise.resolve();
    }
  });
};

const EAST = connection('beta', 'east', 'East');
const WEST = connection('beta', 'west', 'West');

const at = (where: string, address = '', type = 'metrics', inside = false): FoundSource => ({
  type,
  name: 'prometheus',
  where,
  address,
  inside,
});
const HELD = {
  'beta/east': [at('Ingress monitoring/metrics', 'https://metrics.east.example')],
  'beta/west': [at('Service monitoring/metrics', '', 'metrics', true), at('Service other/metrics')],
};

async function open(over: World = {}, listed: readonly HostConnection[] = [EAST, WEST]) {
  const made = world({ found: HELD, ...over });
  const page = createDataSourcesPage({
    client: made.client,
    credentials: createTwin(filled(Date.UTC(2026, 9, 1))).client,
    limit: () => () => undefined,
  });
  const connections = fakeConnections(listed);
  render(
    <page.Page
      {...({
        connections: { store: connections.source },
        tabs: tabStrip().tabs,
      } as unknown as Parameters<typeof page.Page>[0])}
    />,
  );
  await flush();
  return made;
}

const click = async (
  name: string | RegExp,
  scope: Pick<typeof screen, 'getByRole'> = screen,
  role: 'button' | 'radio' | 'checkbox' = 'button',
) => {
  const pressed = scope.getByRole(role, { name });
  pressed.focus();
  fireEvent.click(pressed);
  await flush();
};

const strip = () => screen.queryByRole('region', { name: 'Found in your connections' });
const found = () =>
  within(strip()!)
    .getAllByRole('listitem')
    .map((row) => row.textContent);
const address = () => screen.getByRole<HTMLInputElement>('textbox', { name: /^Address/ }).value;

describe('what was found in the connections', () => {
  it('is offered beside the sources, each with where it is and its address or that none is known', async () => {
    const made = await open();

    expect(found()).toEqual([
      'Metrics server in EastIngress monitoring/metrics, metrics.east.exampleHideUse it',
      'Metrics server in WestService monitoring/metrics, only inside the clusterHideUse it',
      'Metrics server in WestService other/metrics, address not knownHideUse it',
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

  it('offers no more what a source was made of, though its address had to be typed, also after a restart, and offers it again once the source is deleted', async () => {
    const made = world({ found: HELD });
    const start = async () => {
      cleanup();
      const page = createDataSourcesPage({
        client: made.client,
        credentials: createTwin(filled(Date.UTC(2026, 9, 1))).client,
        limit: () => () => undefined,
      });
      render(
        <page.Page
          {...({
            connections: { store: fakeConnections([EAST, WEST]).source },
            tabs: tabStrip().tabs,
          } as unknown as Parameters<typeof page.Page>[0])}
        />,
      );
      await flush();
    };

    const places = () =>
      found().map((row) => /(Service|Ingress) \S+?\/metrics/.exec(row ?? '')?.[0]);
    await start();
    await click('Use it', within(within(strip()!).getAllByRole('listitem')[1]));
    fireEvent.change(screen.getByRole('textbox', { name: /^Address/ }), {
      target: { value: 'http://localhost:9090' },
    });
    fireEvent.change(screen.getByRole('textbox', { name: /^Name/ }), { target: { value: 'Mine' } });
    await flush();
    await click('Test');
    await click('Next');
    await click('Save source');
    expect(places()).toEqual(['Ingress monitoring/metrics', 'Service other/metrics']);

    await start();
    expect(places()).toEqual(['Ingress monitoring/metrics', 'Service other/metrics']);

    await click('Mine');
    await click('Delete');
    expect(places()).toEqual([
      'Ingress monitoring/metrics',
      'Service monitoring/metrics',
      'Service other/metrics',
    ]);
  });

  /** Makes a source of the `at`-th that was found, with an address that is typed. */
  const useAt = async (index: number, typed: string) => {
    await click('Use it', within(within(strip()!).getAllByRole('listitem')[index]));
    fireEvent.change(screen.getByRole('textbox', { name: /^Address/ }), {
      target: { value: typed },
    });
    await flush();
    await click('Test');
    await click('Next');
    await click('Save source');
  };

  it('does not offer what a source was made of again when the source has another address, and keeps no address of it', async () => {
    const made = await open();
    await useAt(1, 'http://localhost:9090');
    expect(JSON.stringify({ ...window.localStorage })).not.toContain('9090');

    await made.client.save(
      { plugin: 'alpha', connection: 'default' },
      source('ds-new', 'Metrics server', 'metrics', 'http://localhost:9091', ''),
    );
    fireEvent(window, new Event('focus'));
    await flush();
    expect(found()).toHaveLength(2);
  });

  it('does not offer what has an address of its own again when the source that was made with that address has another', async () => {
    const made = await open();
    await useAt(0, 'https://metrics.east.example/');
    expect(found()).toHaveLength(2);

    await made.client.save(
      { plugin: 'alpha', connection: 'default' },
      source('ds-new', 'Metrics server', 'metrics', 'https://metrics.east.example/prometheus', ''),
    );
    fireEvent(window, new Event('focus'));
    await flush();
    expect(found()).toHaveLength(2);
  });

  it('forgets what a deleted source was made of', async () => {
    await open({ saved: [] }, [WEST]);
    await useAt(0, 'http://localhost:9090');
    expect(window.localStorage).toHaveLength(1);
    fireEvent.click(screen.getAllByRole('button', { name: 'Metrics server' })[0]);
    await flush();
    await click('Delete');
    expect(window.localStorage).toHaveLength(0);
  });

  it('holds what a source was made of for as long as the window lives where nothing can be kept', async () => {
    const refused = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('full');
    });
    const made = world({ found: HELD });
    const page = createDataSourcesPage({
      client: made.client,
      credentials: createTwin(filled(Date.UTC(2026, 9, 1))).client,
      limit: () => () => undefined,
    });
    const shown = (
      <page.Page
        {...({
          connections: { store: fakeConnections([EAST, WEST]).source },
          tabs: tabStrip().tabs,
        } as unknown as Parameters<typeof page.Page>[0])}
      />
    );
    render(shown);
    await flush();
    await useAt(1, 'http://localhost:9090');
    cleanup();
    render(shown);
    await flush();
    expect(found()).toHaveLength(2);
    refused.mockRestore();
  });

  it('offers what a source was made of through no other connection that says it by the same ID, and through both again once the source is deleted', async () => {
    const one = { ...at('Service monitoring/metrics'), id: 'uid-1' };
    await open({
      saved: [],
      found: {
        'beta/east': [one],
        'beta/west': [one, { ...one, id: 'uid-2', where: 'Service other/metrics' }],
      },
    });
    expect(found()).toHaveLength(3);

    await useAt(0, 'http://localhost:9090');
    expect(found()).toEqual([
      'Metrics server in WestService other/metrics, address not knownHideUse it',
    ]);

    fireEvent.click(screen.getAllByRole('button', { name: 'Metrics server' })[0]);
    await flush();
    await click('Delete');
    expect(found()).toHaveLength(3);
    expect(window.localStorage).toHaveLength(0);
  });

  it('offers what 0.37.0 made a source of, which it kept by its place alone, through no other connection either', async () => {
    const one = { ...at('Service monitoring/metrics'), id: 'uid-1' };
    const own = source('ds-1', 'Mine', 'metrics', 'http://localhost:9090', '');
    window.localStorage.setItem(
      'ov.sources.used:beta\neast\nmetrics\nService monitoring/metrics',
      'alpha\ndefault\nds-1',
    );
    await open({
      saved: [own],
      found: {
        'beta/east': [one],
        'beta/west': [one, { ...one, id: 'uid-2', where: 'Service other/metrics' }],
      },
    });

    expect(found()).toEqual([
      'Metrics server in WestService other/metrics, address not knownHideUse it',
    ]);
  });

  it('offers through another connection what took the place of what a source was made of', async () => {
    const one = { ...at('Service monitoring/metrics'), id: 'uid-1' };
    const other = { ...one, id: 'uid-2' };
    const own = source('ds-1', 'Mine', 'metrics', 'http://localhost:9090', '');
    window.localStorage.setItem(
      'ov.sources.used:beta\neast\nmetrics\nService monitoring/metrics',
      'alpha\ndefault\nds-1',
    );
    window.localStorage.setItem('ov.sources.used:beta\n\nmetrics\nuid-1', 'alpha\ndefault\nds-1');
    await open({
      saved: [own],
      found: {
        'beta/east': [other],
        'beta/west': [other, { ...one, where: 'Service old/metrics' }],
      },
    });

    expect(found()).toEqual([
      'Metrics server in WestService monitoring/metrics, address not knownHideUse it',
    ]);
  });

  it('goes on offering what has an address of its own when another address was typed for it', async () => {
    await open();
    await useAt(0, 'https://elsewhere.example');
    expect(found()).toHaveLength(3);
  });

  it('carries nothing of one connection into what another found', async () => {
    await open();

    await click('Use it', within(within(strip()!).getAllByRole('listitem')[0]));
    await click('Cancel');
    await click('Use it', within(within(strip()!).getAllByRole('listitem')[1]));

    expect(address()).toBe('');
  });

  it('asks only a connection that is connected, leaves out a type that no plugin can add and an address that is saved, and says nothing of what cannot be known', async () => {
    const made = await open(
      {
        saved: [source('ds-1', 'Main', 'metrics', 'https://metrics.east.example/')],
        found: {
          'beta/east': [
            at('Ingress monitoring/metrics', 'https://metrics.east.example'),
            at('Service x/logs', '', 'logs'),
          ],
        },
      },
      [EAST, WEST, connection('beta', 'off', 'Off', 'disconnected')],
    );

    expect(strip()).toBeNull();
    expect(screen.queryByText(/none found|nothing found/i)).toBeNull();
    expect(made.client.found.mock.calls.map(([target]) => target.connection)).toEqual([
      'east',
      'west',
    ]);
  });

  it('draws what a connection says as text', async () => {
    await open({ found: { 'beta/east': [at('Service <img src=x onerror=alert(1)>/metrics')] } }, [
      EAST,
    ]);

    expect(found()[0]).toContain('Service <img src=x onerror=alert(1)>/metrics');
    expect(document.querySelector('img[src="x"]')).toBeNull();
  });

  it('hides one at a time, and brings back what was hidden of every connection', async () => {
    const made = await open();

    await click('Hide', within(within(strip()!).getAllByRole('listitem')[0]));
    expect(made.client.hideFound.mock.calls).toEqual([
      [
        { plugin: 'beta', connection: 'east' },
        [{ type: 'metrics', where: 'Ingress monitoring/metrics' }],
      ],
    ]);
    expect(found()).toHaveLength(2);
    await click('Hide', within(within(strip()!).getAllByRole('listitem')[0]));
    await click('Hidden 2', within(strip()!));

    expect(made.client.showFound.mock.calls.map(([target]) => target.connection)).toEqual([
      'east',
      'west',
    ]);
    expect(found()).toHaveLength(3);
  });

  it('says where a connection holds more than it said', async () => {
    await open({ found: HELD, more: ['beta/west'] });

    expect(within(strip()!).getByText('More were found.')).toBeTruthy();
  });

  it('shows the whole of a long address and place, to their ends', async () => {
    const host = `${'a'.repeat(60)}.${'b'.repeat(60)}.${'c'.repeat(60)}.${'d'.repeat(40)}.owner.example`;
    await open(
      {
        found: {
          'beta/east': [at(`Ingress ${'n'.repeat(63)}/${'i'.repeat(150)}-end`, `https://${host}`)],
        },
      },
      [EAST],
    );

    expect(found()[0]).toContain(`-end, ${host}`);
    await click('Use it', within(strip()!));
    expect(
      screen.getByText(
        (_, element) => element?.textContent === `Test contacts ${host} and sends no sign-in.`,
      ),
    ).toBeTruthy();
  });

  it('keeps nothing that a connection said once it is no longer connected, or has moved', async () => {
    const made = world({ found: HELD });
    const page = createDataSourcesPage({
      client: made.client,
      credentials: createTwin(filled(Date.UTC(2026, 9, 1))).client,
      limit: () => () => undefined,
    });
    const connections = fakeConnections([EAST, WEST]);
    render(
      <page.Page
        {...({
          connections: { store: connections.source },
          tabs: tabStrip().tabs,
        } as unknown as Parameters<typeof page.Page>[0])}
      />,
    );
    await flush();
    expect(found()).toHaveLength(3);

    // East moved to another system, which cannot say yet; West left.
    made.client.found.mockImplementation(async () => {
      throw new Error('not known');
    });
    await act(async () => {
      connections.set([
        { ...EAST, latest: 'move-2' },
        { ...WEST, state: 'disconnected' },
      ]);
    });
    await flush();
    expect(within(strip()!).queryAllByRole('listitem')).toEqual([]);
    expect(within(strip()!).getByText('Not looked at: East')).toBeTruthy();

    await act(async () => {
      connections.set([{ ...EAST, latest: 'move-2' }, WEST]);
    });
    await flush();
    expect(within(strip()!).queryAllByRole('listitem')).toEqual([]);
    expect(within(strip()!).getByText('Not looked at: East, West')).toBeTruthy();
  });

  it("is a group of the Workbench's list, and one of it is shown with what would be contacted", async () => {
    const made = await open({ saved: [source('ds-1', 'Main')] });
    await click('Workbench', screen, 'radio');
    const list = screen.getByRole('toolbar', { name: 'Sources' });
    expect(
      within(list).getByRole('heading', { name: /Found in your connections/ }).textContent,
    ).toBe('Found in your connections3');

    // The place says whose it is by its end: its line is never cut.
    expect(
      within(list)
        .getByText('Ingress monitoring/metrics, metrics.east.example')
        .hasAttribute('data-ov-clip'),
    ).toBe(false);
    await click(
      'Metrics server in EastIngress monitoring/metrics, metrics.east.example',
      within(list),
    );

    const shown = screen.getByRole('region', { name: 'Metrics server in East' });
    expect(shown.textContent).toContain('WhereIngress monitoring/metrics');
    expect(shown.textContent).toContain('Would contacthttps://metrics.east.example');
    await click('Hide', within(shown));
    expect(made.client.hideFound).toHaveBeenCalledWith({ plugin: 'beta', connection: 'east' }, [
      { type: 'metrics', where: 'Ingress monitoring/metrics' },
    ]);
    expect(within(list).queryByRole('button', { name: /in East/ })).toBeNull();
  });

  it('asks before it replaces a draft that is not saved, and keeps it on a no', async () => {
    await open();
    await click(/^Metrics server/, within(screen.getByRole('list', { name: 'Add a source' })));
    fireEvent.change(screen.getByRole('textbox', { name: /^Address/ }), {
      target: { value: 'https://typed.example' },
    });
    await click('Sources');

    await click('Use it', within(within(strip()!).getAllByRole('listitem')[0]));
    const asked = () => screen.getByRole('dialog', { name: 'Discard your changes?' });
    await click('Cancel', within(asked()));
    await click('Continue');
    expect(address()).toBe('https://typed.example');
    await click('Sources');

    await click('Use it', within(within(strip()!).getAllByRole('listitem')[0]));
    await click('Discard', within(asked()));
    expect(address()).toBe('https://metrics.east.example');
  });

  it('stands below the sources and the cards, so that nothing above it moves when it comes', async () => {
    await open({ saved: [source('ds-1', 'Main')] });
    const after = (node: HTMLElement) =>
      node.compareDocumentPosition(strip()!) & Node.DOCUMENT_POSITION_FOLLOWING;

    expect(after(screen.getByRole('list', { name: 'Sources' }))).toBeTruthy();
    expect(after(screen.getByRole('list', { name: 'Add a source' }))).toBeTruthy();
    await click('Workbench', screen, 'radio');
    const headings = within(screen.getByRole('toolbar', { name: 'Sources' }))
      .getAllByRole('heading')
      .map((heading) => heading.textContent);
    expect(headings.at(-1)).toBe('Found in your connections3');
  });

  it('says which connections were not looked at, and nothing of one that cannot be', async () => {
    await open({ found: { 'beta/east': HELD['beta/east'] }, unread: ['beta/west'] }, [
      EAST,
      WEST,
      connection('beta', 'other', 'Other'),
    ]);

    expect(within(strip()!).getByText('Not looked at: West')).toBeTruthy();
  });

  it('asks again where a connection does not know yet, and says it was not looked at where it goes on so', async () => {
    vi.useFakeTimers();
    try {
      await open({ unknown: { 'beta/east': 2, 'beta/west': 99 } });
      await act(async () => vi.advanceTimersByTimeAsync(3000));

      expect(found()).toEqual([
        'Metrics server in EastIngress monitoring/metrics, metrics.east.exampleHideUse it',
      ]);
      expect(within(strip()!).getByText('Not looked at: West')).toBeTruthy();
    } finally {
      vi.useRealTimers();
    }
  });

  it('keeps what a connection said while the page is away, when it cannot say again', async () => {
    const made = world({ found: HELD });
    const page = createDataSourcesPage({
      client: made.client,
      credentials: createTwin(filled(Date.UTC(2026, 9, 1))).client,
      limit: () => () => undefined,
    });
    const props = {
      connections: { store: fakeConnections([EAST, WEST]).source },
      tabs: tabStrip().tabs,
    } as unknown as Parameters<typeof page.Page>[0];
    const shown = render(<page.Page {...props} />);
    await flush();
    shown.unmount();
    made.client.found.mockImplementation(async () => {
      throw new Error('not read');
    });

    render(<page.Page {...props} />);
    await flush();

    expect(found()).toHaveLength(3);
    expect(screen.queryByText(/Not looked at/)).toBeNull();
  });

  it('goes on saying what it was told of a kind that was not read again', async () => {
    const ingress = {
      ...at('Ingress monitoring/metrics', 'https://metrics.east.example'),
      id: 'i-1',
      objectKind: 'Ingress',
    };
    const service = { ...at('Service other/metrics'), id: 's-1', objectKind: 'Service' };
    const made = world({ found: HELD });
    made.client.found.mockImplementation(async (target) => ({
      sources: target.connection === 'east' ? [ingress, service] : [],
      more: false,
      hidden: 0,
      readKinds: ['Service', 'Ingress'],
    }));
    const page = createDataSourcesPage({
      client: made.client,
      credentials: createTwin(filled(Date.UTC(2026, 9, 1))).client,
      limit: () => () => undefined,
    });
    const props = {
      connections: { store: fakeConnections([EAST]).source },
      tabs: tabStrip().tabs,
    } as unknown as Parameters<typeof page.Page>[0];
    const shown = render(<page.Page {...props} />);
    await flush();
    shown.unmount();
    // Only the services are read now, and there is none left.
    made.client.found.mockImplementation(async () => ({
      sources: [],
      more: false,
      hidden: 0,
      readKinds: ['Service'],
    }));

    render(<page.Page {...props} />);
    await flush();

    expect(found()).toHaveLength(1);
    expect(found()[0]).toContain('Ingress monitoring/metrics');
    await click('Hide', within(within(strip()!).getByRole('listitem')));
    expect(made.client.hideFound).toHaveBeenCalledWith({ plugin: 'beta', connection: 'east' }, [
      { type: 'metrics', where: 'Ingress monitoring/metrics', id: 'i-1' },
    ]);
  });

  it('tells two connections of one name apart by their detail', async () => {
    await open(undefined, [
      { ...EAST, name: 'lab', detail: 'eu-west' },
      { ...WEST, name: 'lab', detail: 'us-east' },
    ]);

    expect(found()[0]).toContain('Metrics server in lab (eu-west)');
    expect(found()[1]).toContain('Metrics server in lab (us-east)');
  });

  it('names what the form was filled from', async () => {
    await open();

    await click('Use it', within(within(strip()!).getAllByRole('listitem')[1]));

    expect(screen.getByText('From Service monitoring/metrics in West')).toBeTruthy();
  });

  it('shows five of a long list, and all of it when asked', async () => {
    await open(
      {
        found: {
          'beta/east': Array.from({ length: 8 }, (_, at_) => at(`Service a/s${String(at_)}`)),
        },
      },
      [EAST],
    );

    expect(found()).toHaveLength(5);
    await click('Show all 8', within(strip()!));
    expect(found()).toHaveLength(8);
  });

  it('cannot be used while a save runs', async () => {
    const made = await open({ setUp: async () => new Promise<void>(() => undefined) });
    await click(/^Metrics server/, within(screen.getByRole('list', { name: 'Add a source' })));
    fireEvent.change(screen.getByRole('textbox', { name: /^Address/ }), {
      target: { value: 'https://typed.example' },
    });
    await click('Test');
    await click('Next');
    await click('Save source');
    expect(made.client.setUp).toHaveBeenCalled();
    await click('Sources');

    for (const use of within(strip()!).getAllByRole('button', { name: 'Use it' })) {
      expect(use.getAttribute('aria-disabled')).toBe('true');
    }
  });

  it('replaces a form that was filled from a finding and never touched with no question', async () => {
    await open();
    await click('Use it', within(within(strip()!).getAllByRole('listitem')[0]));
    await click('Sources');

    await click('Use it', within(within(strip()!).getAllByRole('listitem')[1]));

    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.getByText('From Service monitoring/metrics in West')).toBeTruthy();
    fireEvent.change(screen.getByRole('textbox', { name: /^Address/ }), {
      target: { value: 'https://typed.example' },
    });
    await click('Sources');
    await click('Use it', within(within(strip()!).getAllByRole('listitem')[0]));
    expect(screen.getByRole('dialog', { name: 'Discard your changes?' })).toBeTruthy();
  });

  it('brings back what was hidden at once, where it was, also when the connection cannot say again', async () => {
    const made = await open();
    const before = found();
    await click('Hide', within(within(strip()!).getAllByRole('listitem')[0]));
    made.client.found.mockImplementation(async () => {
      throw new Error('not read');
    });

    await click('Hidden 1', within(strip()!));

    expect(made.client.showFound).toHaveBeenCalledWith({ plugin: 'beta', connection: 'east' });
    expect(found()).toEqual(before);
    expect(within(strip()!).queryByRole('button', { name: /^Hidden/ })).toBeNull();
  });

  it('asks before replacing a form that was tested, also when what was typed since is taken back', async () => {
    await open();
    await click('Use it', within(within(strip()!).getAllByRole('listitem')[0]));
    await click('Test');
    await click('Back');
    const name = screen.getByRole<HTMLInputElement>('textbox', { name: /^Name/ });
    const was = name.value;
    fireEvent.change(name, { target: { value: `${was} 2` } });
    fireEvent.change(name, { target: { value: was } });
    await click('Sources');

    await click('Use it', within(within(strip()!).getAllByRole('listitem')[1]));

    expect(screen.getByRole('dialog', { name: 'Discard your changes?' })).toBeTruthy();
  });

  it('keeps that something was hidden, and that there is more, of a kind that was not read again', async () => {
    const ingress = { ...at('Ingress monitoring/metrics'), id: 'i-1', objectKind: 'Ingress' };
    const service = { ...at('Service other/metrics'), id: 's-1', objectKind: 'Service' };
    const made = world({ found: HELD });
    made.client.found.mockImplementation(async () => ({
      sources: [ingress, service],
      more: true,
      hidden: 0,
      readKinds: ['Service', 'Ingress'],
    }));
    const page = createDataSourcesPage({
      client: made.client,
      credentials: createTwin(filled(Date.UTC(2026, 9, 1))).client,
      limit: () => () => undefined,
    });
    const props = {
      connections: { store: fakeConnections([EAST]).source },
      tabs: tabStrip().tabs,
    } as unknown as Parameters<typeof page.Page>[0];
    const shown = render(<page.Page {...props} />);
    await flush();
    made.client.found.mockImplementation(async () => ({
      sources: [service],
      more: false,
      hidden: 0,
      readKinds: ['Service'],
    }));
    await click('Hide', within(within(strip()!).getAllByRole('listitem')[0]));
    shown.unmount();

    render(<page.Page {...props} />);
    await flush();
    // And once more, when what was said of the kind is only what was carried.
    cleanup();
    render(<page.Page {...props} />);
    await flush();

    expect(within(strip()!).getByRole('button', { name: 'Hidden 1' })).toBeTruthy();
    expect(within(strip()!).getByText('More were found.')).toBeTruthy();
  });

  it('carries forward no more rows and no more kinds than one answer may hold', async () => {
    const row = (kind: string, each: number, type = 'metrics') => ({
      ...at(`${kind} a/${String(each)}`, '', type),
      objectKind: kind,
    });
    const kinds = (of: string) => Array.from({ length: 16 }, (_, each) => `${of}${String(each)}`);
    const made = world({ found: HELD });
    const page = createDataSourcesPage({
      client: made.client,
      credentials: createTwin(filled(Date.UTC(2026, 9, 1))).client,
      limit: () => () => undefined,
    });
    const props = {
      connections: { store: fakeConnections([EAST]).source },
      tabs: tabStrip().tabs,
    } as unknown as Parameters<typeof page.Page>[0];
    const read = async (sources: FoundSource[], hidden: number, readKinds: string[]) => {
      made.client.found.mockImplementation(async () => ({
        sources,
        more: false,
        hidden,
        readKinds,
      }));
      cleanup();
      render(<page.Page {...props} />);
      await flush();
    };

    await read(
      Array.from({ length: 10 }, (_, each) => row('Old0', each)),
      1,
      kinds('Old'),
    );
    await read(
      Array.from({ length: 250 }, (_, each) => row('New0', each, 'logs')),
      0,
      kinds('New'),
    );
    expect(found()).toHaveLength(5);
    expect(screen.getByRole('button', { name: 'Show all 6' })).toBeTruthy();
    expect(within(strip()!).getByRole('button', { name: 'Hidden 1' })).toBeTruthy();

    // The old kinds are past the cap and forgotten, so what was counted of them is too.
    await read([], 0, kinds('New'));
    expect(within(strip()!).queryByRole('button', { name: /^Hidden/ })).toBeNull();
  });

  it('keeps what it was told of kinds when an answer names no kind as read', async () => {
    const ingress = { ...at('Ingress monitoring/metrics'), id: 'i-1', objectKind: 'Ingress' };
    const service = { ...at('Service other/metrics'), id: 's-1', objectKind: 'Service' };
    const made = world({ found: HELD });
    made.client.found.mockImplementation(async () => ({
      sources: [ingress, service],
      more: true,
      hidden: 1,
      readKinds: ['Service', 'Ingress'],
    }));
    const page = createDataSourcesPage({
      client: made.client,
      credentials: createTwin(filled(Date.UTC(2026, 9, 1))).client,
      limit: () => () => undefined,
    });
    const props = {
      connections: { store: fakeConnections([EAST]).source },
      tabs: tabStrip().tabs,
    } as unknown as Parameters<typeof page.Page>[0];
    render(<page.Page {...props} />);
    await flush();
    // Only part of each kind is read now, so no kind is named and no source says one.
    made.client.found.mockImplementation(async () => ({
      sources: [{ ...at('Service other/metrics'), id: 's-1' }],
      more: false,
      hidden: 0,
      readKinds: [],
    }));
    cleanup();
    render(<page.Page {...props} />);
    await flush();

    expect(found().map((row) => /(Service|Ingress) \S+?\/metrics/.exec(row ?? '')?.[0])).toEqual([
      'Service other/metrics',
      'Ingress monitoring/metrics',
    ]);
    expect(within(strip()!).getByRole('button', { name: 'Hidden 1' })).toBeTruthy();
    expect(within(strip()!).getByText('More were found.')).toBeTruthy();
  });

  it('asks again after a hide where there is more than was said', async () => {
    const first = at('Service one/metrics');
    const next = at('Service two/metrics');
    const made = world({ found: HELD });
    let hidden = 0;
    made.client.found.mockImplementation(async () =>
      hidden === 0
        ? { sources: [first], more: true, hidden, readKinds: [] }
        : { sources: [next], more: false, hidden, readKinds: [] },
    );
    made.client.hideFound.mockImplementation(async () => {
      hidden += 1;
    });
    const page = createDataSourcesPage({
      client: made.client,
      credentials: createTwin(filled(Date.UTC(2026, 9, 1))).client,
      limit: () => () => undefined,
    });
    render(
      <page.Page
        {...({
          connections: { store: fakeConnections([EAST]).source },
          tabs: tabStrip().tabs,
        } as unknown as Parameters<typeof page.Page>[0])}
      />,
    );
    await flush();

    await click('Hide', within(within(strip()!).getByRole('listitem')));

    expect(found()).toHaveLength(1);
    expect(found()[0]).toContain('Service two/metrics');
    expect(screen.queryByText('More were found.')).toBeNull();
  });

  it('cuts to what it shows of a connection after it leaves out what cannot be offered', async () => {
    const unofferable = Array.from({ length: 70 }, (_, index) =>
      at(`Service logs/${String(index)}`, '', 'logs'),
    );
    const offerable = Array.from({ length: 65 }, (_, index) =>
      at(`Service metrics/${String(index)}`),
    );
    await open({ found: { 'beta/east': [...unofferable, ...offerable] } }, [EAST]);

    await click(/^Show all/, within(strip()!));

    expect(found()).toHaveLength(64);
    expect(found()[63]).toContain('Service metrics/63');
    expect(within(strip()!).getByText('More were found.')).toBeTruthy();
  });

  it('says nothing red of a form that it filled before anything is done', async () => {
    await open(
      {
        found: { 'beta/east': [at('Ingress monitoring/metrics', 'http://metrics.east.example')] },
        refusal: () => ({ ok: false, issues: [{ field: 'url', code: 'invalid' }] }),
      },
      [EAST],
    );
    const red = () =>
      screen.queryByText(/does not accept|Turn this on|Start with|not an address/, {
        ignore: '[hidden]',
      });

    await click('Use it', within(within(strip()!).getByRole('listitem')));
    expect(red()).toBeNull();

    fireEvent.blur(screen.getByRole('textbox', { name: /^Address/ }));
    await flush();
    expect(red()).not.toBeNull();
  });

  it('gives each connection its turn in what it shows first', async () => {
    await open({
      found: {
        'beta/east': [1, 2, 3, 4, 5, 6].map((each) => at(`Service east/${String(each)}`)),
        'beta/west': [at('Service west/1'), at('Service west/2')],
      },
    });

    expect(found().map((row) => /Service (\w+\/\d)/.exec(row ?? '')?.[1])).toEqual([
      'east/1',
      'west/1',
      'east/2',
      'west/2',
      'east/3',
    ]);
  });

  it('keeps "Hidden" for what the host could not bring back, and tries all of that again', async () => {
    const made = await open();
    const before = found();
    await click('Hide', within(within(strip()!).getAllByRole('listitem')[0]));
    await click('Hide', within(within(strip()!).getAllByRole('listitem')[0]));
    made.client.showFound.mockRejectedValueOnce(new Error('not now'));

    await click('Hidden 2', within(strip()!));

    expect(found()).toEqual(before);
    await click('Hidden 2', within(strip()!));
    expect(made.client.showFound.mock.calls.slice(1).map(([target]) => target.connection)).toEqual([
      'east',
      'west',
    ]);
    expect(found()).toEqual(before);
    expect(within(strip()!).queryByRole('button', { name: /^Hidden/ })).toBeNull();
  });
});
