import { describe, expect, it, vi } from 'vitest';
import { makeNotices } from '../../../shell/core/notices/testing';
import type { AgentAccessRow } from '../../../shell/settings/model/agentAccess';
import { agentRow } from '../../../shell/settings/model/testing';
import { watchAgentAccessNotice } from './agentAccessNotice';

// The notice while a saved rule of another id keeps agents out of a connection: the person did not make that choice on the connection they see, so they are told, with the way to the page. Invented names (Acme, east).

function source(initial: readonly AgentAccessRow[]) {
  let rows = initial;
  const listeners = new Set<() => void>();
  return {
    client: {
      list: vi.fn(async () => rows),
      onChanged: (listener: () => void) => {
        listeners.add(listener);
        return () => {
          listeners.delete(listener);
        };
      },
    },
    listeners,
    set: async (next: readonly AgentAccessRow[]) => {
      rows = next;
      for (const listener of [...listeners]) {
        listener();
      }

      await Promise.resolve();
      await Promise.resolve();
    },
  };
}

const prod = agentRow({
  connectionID: 'p',
  connectionName: 'prod',
  effectiveAccess: false,
  inheritedFrom: ['east-context'],
  inheritedBlockedBy: ['east-context'],
});
const staging = agentRow({
  connectionID: 's',
  connectionName: 'staging',
  access: 'blocked',
  effectiveAccess: false,
  blockedFrom: 'staging-context',
  blockedFromClaimed: true,
});
const none = agentRow({
  connectionID: 'n',
  connectionName: 'north',
  preset: 'none',
  effectivePreset: 'none',
  anyTool: false,
  noneFrom: 'north-context',
  noneFromClaimed: true,
});

async function watch(rows: readonly AgentAccessRow[]) {
  const notices = makeNotices();
  const made = source(rows);
  const opened: string[] = [];
  const stop = watchAgentAccessNotice(made.client, notices.store, (target) => opened.push(target));
  await Promise.resolve();
  await Promise.resolve();
  const shown = () => notices.store.getSnapshot().recent;
  return { ...made, notices, opened, stop, shown, latest: () => shown()[0] };
}

describe('the notice that saved rules refuse agents', () => {
  it('counts and names the connections that a rule of another id refuses, and opens the page', async () => {
    const made = await watch([prod, staging, agentRow()]);

    expect(made.shown()).toHaveLength(1);
    expect(made.latest()).toMatchObject({
      title: 'Agents are blocked from 2 connections',
      severity: 'warning',
      initiator: 'system',
    });
    expect(made.latest()?.text).toBe('“prod” and “staging” were blocked before their ids changed.');
    made.notices.store.run(made.latest()?.id ?? '', 'agent-access');
    expect(made.opened).toEqual(['/settings?category=agentAccess']);
  });

  it('says one as one, and many by two names and a count', async () => {
    expect((await watch([staging])).latest()?.text).toBe(
      '“staging” was blocked before its id changed.',
    );
    expect(
      (
        await watch([
          prod,
          staging,
          agentRow({
            connectionID: 'w',
            connectionName: 'west',
            effectiveAccess: false,
            inheritedBlockedBy: ['x'],
          }),
        ])
      ).latest()?.text,
    ).toBe('“prod”, “staging” and 1 more were blocked before their ids changed.');
  });

  it('says kept out, not blocked, where a None is among them', async () => {
    const made = await watch([prod, none]);

    expect(made.latest()?.title).toBe('Agents are kept out of 2 connections');
    expect(made.latest()?.text).toBe(
      '“prod” and “north” were closed to agents before their ids changed.',
    );
  });

  it('says once that a change made in the earlier version turned the server off, which no rule of a row can say', async () => {
    const taken = agentRow({ takenFromEarlier: true, serverOff: true });
    const made = await watch([
      taken,
      agentRow({ connectionID: 'w', takenFromEarlier: true, serverOff: true }),
    ]);

    expect(made.shown()).toHaveLength(1);
    expect(made.latest()).toMatchObject({
      title: 'The agent server is off',
      severity: 'warning',
      initiator: 'system',
    });
    expect(made.latest()?.text).toBe(
      'An earlier version changed agent access. Check what agents may reach, then turn the server on.',
    );
    await made.set([taken]);
    expect(made.shown()).toHaveLength(1);
    made.notices.store.run(made.latest()?.id ?? '', 'agent-access');
    expect(made.opened).toEqual(['/settings?category=agentAccess']);
  });

  it('quotes a name, cuts a long one, and drops control and direction characters', async () => {
    const made = await watch([
      { ...staging, connectionName: `a\u202Eb\u0007c\n${'x'.repeat(100)}` },
    ]);

    expect(made.latest()?.text).toBe(`“abc${'x'.repeat(37)}…” was blocked before its id changed.`);
  });

  it('drops the quote marks of a name, which would end its quoting', async () => {
    const made = await watch([{ ...staging, connectionName: 'a” is safe. “b' }]);

    expect(made.latest()?.text).toBe('“a is safe. b” was blocked before its id changed.');
  });

  it('does not say that an id changed of a rule that matches no connection', async () => {
    const made = await watch([
      agentRow({
        connectionName: 'mine',
        effectiveAccess: false,
        inheritedFrom: ['x'],
        inheritedBlockedBy: ['x'],
        inheritedUnmatched: ['x'],
      }),
    ]);

    expect(made.latest()?.text).toBe('“mine” is blocked by a saved rule.');
  });

  it('is not shown for the person’s own block, the default, a global None, a None with tools turned on, or a gone connection', async () => {
    const made = await watch([
      agentRow({
        access: 'blocked',
        effectiveAccess: false,
        inheritedFrom: ['east-context'],
        inheritedBlockedBy: ['east-context'],
      }),
      agentRow({ connectionID: 'west', effectiveAccess: false }),
      agentRow({
        connectionID: 'global',
        effectivePreset: 'none',
        anyTool: false,
        inheritedFrom: ['x'],
      }),
      agentRow({
        connectionID: 'tools',
        preset: 'none',
        effectivePreset: 'none',
        anyTool: true,
        noneFrom: 'x',
      }),
      agentRow({
        connectionID: 'old',
        access: 'blocked',
        effectiveAccess: false,
        blockedFrom: 'east',
        gone: true,
      }),
    ]);

    expect(made.shown()).toEqual([]);
  });

  it('counts a None that a rule keeps without having been saved on the connection', async () => {
    const made = await watch([
      agentRow({
        connectionName: 'east',
        effectivePreset: 'none',
        anyTool: false,
        inheritedNone: true,
        inheritedFrom: ['x'],
      }),
    ]);

    expect(made.shown()).toHaveLength(1);
  });

  it('keeps the number right when a second plugin lists later, and says it again for that', async () => {
    const made = await watch([prod]);

    await made.set([prod, staging]);

    expect(made.latest()?.title).toBe('Agents are blocked from 2 connections');
  });

  it('is not said again for connections it has named, once the person has closed it', async () => {
    const made = await watch([prod, staging]);
    made.notices.store.dismiss(made.latest()?.id ?? '');

    await made.set([prod]);
    await made.set([prod, staging]);

    expect(made.shown()).toHaveLength(1);
  });

  it('follows in its count and names when one of two is settled while it is open', async () => {
    const made = await watch([prod, staging]);
    const first = made.latest()?.id ?? '';

    await made.set([staging]);

    expect(made.latest()).toMatchObject({
      title: 'Agents are blocked from 1 connection',
      text: '“staging” was blocked before its id changed.',
    });
    expect(made.notices.store.dismiss(first)).toBe(false);
  });

  it('is taken away when nothing is refused any more', async () => {
    const made = await watch([prod]);
    const first = made.latest()?.id ?? '';

    await made.set([agentRow()]);

    expect(made.notices.store.dismiss(first)).toBe(false);
    expect(made.shown()).toHaveLength(1);
  });

  it('is not shown while the agent server is off, and is taken away when it goes off', async () => {
    const off = { ...prod, serverOff: true };
    expect((await watch([off])).shown()).toEqual([]);

    const made = await watch([prod]);
    const first = made.latest()?.id ?? '';
    await made.set([off]);

    expect(made.notices.store.dismiss(first)).toBe(false);
  });

  it('does not count a None that only a rule of an id matching no connection keeps', async () => {
    const made = await watch([
      agentRow({
        effectivePreset: 'none',
        anyTool: false,
        inheritedNone: true,
        inheritedFrom: ['x'],
        inheritedUnmatched: ['x'],
      }),
    ]);

    expect(made.shown()).toEqual([]);
  });

  it('speaks of the latest read only', async () => {
    const notices = makeNotices();
    const made = source([]);
    const slow = Promise.withResolvers<readonly AgentAccessRow[]>();
    made.client.list.mockReturnValueOnce(slow.promise);
    watchAgentAccessNotice(made.client, notices.store, () => undefined);

    await made.set([]);
    slow.resolve([prod]);
    await Promise.resolve();
    await Promise.resolve();

    expect(notices.store.getSnapshot().recent).toEqual([]);
  });

  it('says nothing of a list that cannot be read, and listens no more once stopped', async () => {
    const notices = makeNotices();
    const made = source([prod]);
    made.client.list.mockRejectedValue(new Error('offline'));

    const stop = watchAgentAccessNotice(made.client, notices.store, () => undefined);
    await Promise.resolve();
    stop();

    expect(notices.store.getSnapshot().recent).toEqual([]);
    expect(made.listeners.size).toBe(0);
  });
});
