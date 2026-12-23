import { describe, expect, it, vi } from 'vitest';
import { makeNotices } from '../../shell/core/notices/testing';
import type { AgentAccessRow } from '../../shell/settings/model/agentAccess';
import { agentRow } from '../../shell/settings/model/testing';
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

const prod = agentRow({ connectionID: 'p', connectionName: 'prod', effectiveAccess: false, inheritedFrom: ['east-context'], inheritedBlockedBy: ['east-context'] });
const staging = agentRow({ connectionID: 's', connectionName: 'staging', access: 'blocked', effectiveAccess: false, blockedFrom: 'staging-context', blockedFromClaimed: true });
const none = agentRow({ connectionID: 'n', connectionName: 'north', preset: 'none', effectivePreset: 'none', anyTool: false, noneFrom: 'north-context', noneFromClaimed: true });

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
    expect(made.latest()).toMatchObject({ title: 'Agents are blocked from 2 connections', severity: 'warning', initiator: 'system' });
    expect(made.latest()?.text).toBe('prod and staging were blocked before their ids changed.');
    made.notices.store.run(made.latest()?.id ?? '', 'agent-access');
    expect(made.opened).toEqual(['/settings?category=agentAccess']);
  });

  it('says one as one, and many by two names and a count', async () => {
    expect((await watch([staging])).latest()?.text).toBe('staging was blocked before its id changed.');
    expect((await watch([prod, staging, none])).latest()?.text).toBe('prod, staging and 1 more were blocked before their ids changed.');
  });

  it('does not say that an id changed of a rule that matches no connection', async () => {
    const made = await watch([agentRow({ connectionName: 'mine', effectiveAccess: false, inheritedFrom: ['x'], inheritedBlockedBy: ['x'], inheritedUnmatched: ['x'] })]);

    expect(made.latest()?.text).toBe('mine is blocked by a saved rule.');
  });

  it('is not shown for the person’s own block, the default, a global None, a None with tools turned on, or a gone connection', async () => {
    const made = await watch([
      agentRow({ access: 'blocked', effectiveAccess: false, inheritedFrom: ['east-context'], inheritedBlockedBy: ['east-context'] }),
      agentRow({ connectionID: 'west', effectiveAccess: false }),
      agentRow({ connectionID: 'global', effectivePreset: 'none', anyTool: false, inheritedFrom: ['x'] }),
      agentRow({ connectionID: 'tools', preset: 'none', effectivePreset: 'none', anyTool: true, noneFrom: 'x' }),
      agentRow({ connectionID: 'old', access: 'blocked', effectiveAccess: false, blockedFrom: 'east', gone: true }),
    ]);

    expect(made.shown()).toEqual([]);
  });

  it('counts a None that a rule keeps without having been saved on the connection', async () => {
    const made = await watch([agentRow({ connectionName: 'east', effectivePreset: 'none', anyTool: false, inheritedNone: true, inheritedFrom: ['x'] })]);

    expect(made.shown()).toHaveLength(1);
  });

  it('keeps the number right when a second plugin lists later, and says it again for that', async () => {
    const made = await watch([prod]);

    await made.set([prod, staging]);

    expect(made.latest()?.title).toBe('Agents are blocked from 2 connections');
  });

  it('is not said again for connections it has named', async () => {
    const made = await watch([prod, staging]);

    await made.set([prod]);
    await made.set([prod, staging]);

    expect(made.shown()).toHaveLength(1);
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
