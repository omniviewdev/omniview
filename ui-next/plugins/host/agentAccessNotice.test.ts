import { describe, expect, it, vi } from 'vitest';
import { makeNotices } from '../../shell/core/notices/testing';
import type { AgentAccessRow } from '../../shell/settings/model/agentAccess';
import { agentRow } from '../../shell/settings/model/testing';
import { watchAgentAccessNotice } from './agentAccessNotice';

// One notice at start while a saved rule of another id keeps agents out of a connection: the person did not make that choice on the connection they see, so they are told once, with the way to the page. Invented names (Acme, east).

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
    },
  };
}

const inherited = agentRow({ effectiveAccess: false, inheritedFrom: ['east-context'], inheritedBlockedBy: ['east-context'] });
const written = agentRow({ connectionID: 'west', access: 'blocked', effectiveAccess: false, blockedFrom: 'west-context' });
const none = agentRow({ connectionID: 'north', preset: 'none', effectivePreset: 'none', noneFrom: 'north-context' });

async function watch(rows: readonly AgentAccessRow[]) {
  const notices = makeNotices();
  const made = source(rows);
  const opened: string[] = [];
  const stop = watchAgentAccessNotice(made.client, notices.store, (target) => opened.push(target));
  await vi.waitFor(() => {
    expect(made.client.list).toHaveBeenCalled();
  });
  await Promise.resolve();
  return { ...made, notices, opened, stop, shown: () => notices.store.getSnapshot().recent };
}

describe('the notice that saved rules refuse agents', () => {
  it('counts the connections that a rule of another id refuses, and opens the page', async () => {
    const made = await watch([inherited, written, none, agentRow({ connectionID: 'south' })]);

    const [record, ...others] = made.shown();
    expect(others).toEqual([]);
    expect(record).toMatchObject({ title: 'Saved rules refuse agents', severity: 'warning', initiator: 'system' });
    expect(record?.text).toBe('3 connections are refused by rules saved under other ids.');
    made.notices.store.run(record?.id ?? '', 'agent-access');
    expect(made.opened).toEqual(['/settings?category=agentAccess']);
  });

  it('says one connection as one', async () => {
    const made = await watch([inherited]);

    expect(made.shown()[0]?.text).toBe('1 connection is refused by a rule saved under another id.');
  });

  it('is not shown where no rule of another id refuses anything: not for the person’s own block, the default, or a gone connection', async () => {
    const made = await watch([
      agentRow({ access: 'blocked', effectiveAccess: false, blockSavedFor: ['east-context'] }),
      agentRow({ connectionID: 'west', effectiveAccess: false }),
      agentRow({ connectionID: 'old', access: 'blocked', effectiveAccess: false, blockedFrom: 'east', gone: true }),
      agentRow({ connectionID: 'north', access: 'allowed', inheritedFrom: ['x'] }),
    ]);

    expect(made.shown()).toEqual([]);
  });

  it('waits for the connections to be read, is shown once, and then listens no more', async () => {
    const made = await watch([]);
    expect(made.shown()).toEqual([]);

    await made.set([inherited]);
    await vi.waitFor(() => {
      expect(made.shown()).toHaveLength(1);
    });

    expect(made.listeners.size).toBe(0);
  });

  it('says nothing of a list that cannot be read', async () => {
    const notices = makeNotices();
    const made = source([inherited]);
    made.client.list.mockRejectedValue(new Error('offline'));

    const stop = watchAgentAccessNotice(made.client, notices.store, () => undefined);
    await Promise.resolve();
    stop();

    expect(notices.store.getSnapshot().recent).toEqual([]);
    expect(made.listeners.size).toBe(0);
  });
});
