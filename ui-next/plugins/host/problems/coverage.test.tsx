import { MenuHost } from '@omniviewdev/kit';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { HostConnections } from '../../../shell/connections/contracts';
import type { ConnectionState, HostConnection } from '../../../shell/connections/types';
import type { ConnectionsState } from '../../../shell/connections/types';
import ProblemsTool from './ProblemsTool';
import { createHostProblems } from './store';
import { fakeProblemsService } from './testing';

// What the empty list claims: only what was looked at.

Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: () => 600,
});

afterEach(cleanup);

function draw(
  states: ReadonlyArray<readonly [string, ConnectionState]>,
  over: Partial<ConnectionsState> = {},
  waiting: readonly string[] = [],
  pending: readonly string[] = [],
) {
  const service = fakeProblemsService();
  const host = createHostProblems(
    service.api,
    (plugin) => plugin,
    () => undefined,
  );
  host.attach();
  const state: ConnectionsState = {
    loaded: true,
    read: new Set(['alpha']),
    failed: false,
    connections: states.map(([name, at]): HostConnection => ({
      plugin: 'alpha',
      key: name,
      name,
      state: at,
      reason: undefined,
      ...(waiting.includes(name) ? { loggingIn: true } : {}),
      ...(pending.includes(name) ? { face: { role: 'progress', word: 'Connecting' } } : {}),
    })),
    ...over,
  };
  const connect = vi.fn(async () => ({ status: 'connected' as const }));
  const startOver = vi.fn(async () => ({ status: 'connected' as const }));
  const connections = {
    store: { subscribe: () => () => undefined, getSnapshot: () => state, connect, startOver },
  } as unknown as HostConnections;
  render(
    <MenuHost>
      <ProblemsTool problems={host} open={vi.fn()} connections={connections} />
    </MenuHost>,
  );
  return { connect, startOver, service };
}

describe('the empty list of problems', () => {
  it.each([
    ['with no connection at all', []],
    [
      'with every connection read',
      [
        ['a', 'connected'],
        ['b', 'connected'],
      ],
    ],
  ] as const)('says that none was found %s', async (_name, states) => {
    draw(states);
    expect(await screen.findByText('No problems found')).toBeDefined();
    expect(screen.queryByText(/connections read/)).toBeNull();
  });

  it('claims nothing while no connection is read', async () => {
    draw([
      ['a', 'disconnected'],
      ['b', 'unauthorized'],
    ]);
    expect(await screen.findByText('Nothing is read')).toBeDefined();
    expect(screen.queryByText('No problems found')).toBeNull();
  });

  it('claims nothing where the connections could not be read', async () => {
    draw([], { failed: true });
    expect(await screen.findByText('Nothing is read')).toBeDefined();
  });

  it('says how many are read, and offers each of the others what the host can do', async () => {
    const user = userEvent.setup();
    const { connect, startOver } = draw([
      ['a', 'connected'],
      ['b', 'connected'],
      ['cold', 'disconnected'],
      ['locked', 'unauthorized'],
      ['coming', 'connecting'],
    ]);
    expect(await screen.findByText('No problems found')).toBeDefined();
    await user.click(screen.getByRole('button', { name: '2 of 5 connections read' }));
    expect(connect).not.toHaveBeenCalled();
    expect(await screen.findAllByRole('menuitem', { hidden: true })).toHaveLength(3);
    expect(
      screen.getByRole('menuitem', { name: /coming/, hidden: true }).getAttribute('aria-disabled'),
    ).toBe('true');
    await user.click(screen.getByRole('menuitem', { name: /Sign in to locked/, hidden: true }));
    expect(startOver).toHaveBeenCalledWith('alpha', 'locked');
    await user.click(screen.getByRole('button', { name: '2 of 5 connections read' }));
    await user.click(screen.getByRole('menuitem', { name: /Connect cold/, hidden: true }));
    expect(connect).toHaveBeenCalledWith('alpha', 'cold');
  });

  it('claims nothing before the connections were listed', async () => {
    draw([], { loaded: false });
    await screen.findByRole('searchbox');
    await new Promise((done) => {
      setTimeout(done, 20);
    });
    expect(screen.queryByText('No problems found')).toBeNull();
    expect(screen.queryByText('Nothing is read')).toBeNull();
  });

  it('counts a connection whose checks are off as not read, and says so of it', async () => {
    const user = userEvent.setup();
    const { service } = draw([
      ['a', 'connected'],
      ['b', 'connected'],
    ]);
    service.checksOff([{ plugin: 'alpha', connection: 'b' }]);
    await user.click(await screen.findByRole('button', { name: '1 of 2 connections read' }));
    expect(
      (await screen.findByRole('menuitem', { name: 'b', hidden: true })).getAttribute(
        'aria-description',
      ),
    ).toContain('Checks off');
  });

  it('counts a connection that waits for its login as not read, and offers to start over', async () => {
    const user = userEvent.setup();
    const { startOver } = draw(
      [
        ['a', 'connected'],
        ['waits', 'connected'],
      ],
      {},
      ['waits'],
    );
    await user.click(await screen.findByRole('button', { name: '1 of 2 connections read' }));
    await user.click(
      await screen.findByRole('menuitem', { name: /Start over waits/, hidden: true }),
    );
    expect(startOver).toHaveBeenCalledWith('alpha', 'waits');
  });

  it('claims nothing where the list of connections failed, also with some held as connected', async () => {
    draw([['a', 'connected']], { failed: true });
    expect(await screen.findByText('Nothing is read')).toBeDefined();
  });

  it('says of a search with no match how many connections were read', async () => {
    const user = userEvent.setup();
    draw([
      ['a', 'connected'],
      ['b', 'disconnected'],
    ]);
    await user.type(await screen.findByRole('searchbox'), 'zz');
    expect(await screen.findByText('No problem matches')).toBeDefined();
    expect(screen.getByRole('button', { name: '1 of 2 connections read' })).toBeDefined();
  });

  it('counts a connection with anything pending as not read, with nothing to press', async () => {
    const user = userEvent.setup();
    draw(
      [
        ['a', 'connected'],
        ['slow', 'connected'],
      ],
      {},
      [],
      ['slow'],
    );
    await user.click(await screen.findByRole('button', { name: '1 of 2 connections read' }));
    const item = await screen.findByRole('menuitem', { name: /slow/, hidden: true });
    expect(item.getAttribute('aria-disabled')).toBe('true');
    expect(item.getAttribute('aria-description')).toContain('Connecting');
  });

  it('counts a connection the host has not seen since a time as not read, whatever the window says of it', async () => {
    const { service } = draw([
      ['a', 'connected'],
      ['b', 'connected'],
    ]);
    service.resolves({
      rows: [],
      total: 0,
      gaps: [
        {
          plugin: 'alpha',
          connection: 'b',
          gaps: [{ from: new Date().toISOString(), why: 'not readable' }],
        },
      ],
    });
    expect(await screen.findByRole('button', { name: '1 of 2 connections read' })).toBeDefined();
  });

  it('says that it could not read where the gaps cannot be read, and reads them at a Retry', async () => {
    const user = userEvent.setup();
    const { service } = draw([
      ['a', 'connected'],
      ['b', 'connected'],
    ]);
    const answer = service.api.resolved!;
    const silent = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    Object.assign(service.api, { resolved: async () => Promise.reject(new Error('gone')) });
    service.resolves({
      rows: [],
      total: 0,
      gaps: [
        {
          plugin: 'alpha',
          connection: 'b',
          gaps: [{ from: new Date().toISOString(), why: 'not readable' }],
        },
      ],
    });
    expect(await screen.findByText("Couldn't read the list of problems")).toBeDefined();
    expect(screen.queryByText('No problems found')).toBeNull();
    Object.assign(service.api, { resolved: answer });
    await user.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await screen.findByRole('button', { name: '1 of 2 connections read' })).toBeDefined();
    silent.mockRestore();
  });

  it('counts a connection with a lasting gap that the list no longer holds as not read, with nothing to press', async () => {
    const user = userEvent.setup();
    const { service } = draw([['a', 'connected']]);
    service.resolves({
      rows: [],
      total: 0,
      gaps: [
        {
          plugin: 'alpha',
          connection: 'b',
          gaps: [{ from: new Date().toISOString(), why: 'not readable' }],
        },
      ],
    });
    await user.click(await screen.findByRole('button', { name: '1 of 2 connections read' }));
    const item = await screen.findByRole('menuitem', { name: 'b', hidden: true });
    expect(item.getAttribute('aria-disabled')).toBe('true');
    expect(item.getAttribute('aria-description')).toContain('Not seen');
  });

  it('says under a row only the connections that the host says are lost', async () => {
    const user = userEvent.setup();
    const { service } = draw([
      ['a', 'connected'],
      ['b', 'connected'],
      ['off', 'disconnected'],
    ]);
    service.loses([{ plugin: 'alpha', connection: 'b' }]);
    service.holds([
      {
        id: 'r',
        source: 'checks',
        key: 'f:1',
        subject: {},
        severity: 'error',
        title: 'It failed.',
        state: 'open',
        firstSeen: '',
        lastSeen: '',
        count: 1,
      },
    ]);
    await user.click(await screen.findByRole('button', { name: '1 connection not read' }));
    expect(
      (await screen.findAllByRole('menuitem', { hidden: true })).map((one) => one.textContent),
    ).toEqual([expect.stringContaining('b')]);
  });

  it('claims nothing where the list is empty and a gap lasts', async () => {
    const { service } = draw([]);
    service.resolves({
      rows: [],
      total: 0,
      gaps: [
        {
          plugin: 'alpha',
          connection: 'b',
          gaps: [{ from: new Date().toISOString(), why: 'not readable' }],
        },
      ],
    });
    expect(await screen.findByText('Nothing is read')).toBeDefined();
  });

  it('claims nothing after a read that failed, also where an earlier one was good, and focus does not undo that', async () => {
    const user = userEvent.setup();
    const { service } = draw([['a', 'connected']]);
    const answer = service.api.resolved!;
    const silent = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const gap = (to?: string) => ({
      rows: [],
      total: 0,
      gaps: [
        {
          plugin: 'alpha',
          connection: 'b',
          gaps: [{ from: new Date(Date.now() - 3_600_000).toISOString(), to, why: 'not readable' }],
        },
      ],
    });
    service.resolves(gap(new Date().toISOString()));
    expect(await screen.findByText('No problems found')).toBeDefined();
    await screen.findByText('b');
    Object.assign(service.api, { resolved: async () => Promise.reject(new Error('gone')) });
    service.resolves(gap());
    expect(await screen.findByRole('button', { name: 'Retry' })).toBeDefined();
    fireEvent.focus(window);
    expect(screen.queryByText('No problems found')).toBeNull();
    expect(screen.getByRole('button', { name: 'Retry' })).toBeDefined();
    Object.assign(service.api, { resolved: answer });
    await user.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await screen.findByRole('button', { name: '1 of 2 connections read' })).toBeDefined();
    silent.mockRestore();
  });
});
