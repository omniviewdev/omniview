import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { AgentAccessClient, AgentAccessRow } from '../model/agentAccess';
import { agentRow } from '../model/testing';
import { AgentAccessSettings } from './AgentAccess';

// The Agent access page: every connection with what agents get on it, why a saved rule keeps them out, and Default, Allowed or Blocked, which the host asks about in its consent window. Invented names (Acme, east).

afterEach(cleanup);

/** The host's policy list in memory: what it holds, what was asked of it, and the listeners of its change events. */
function host(rows: readonly AgentAccessRow[]) {
  let held = rows;
  const listeners = new Set<() => void>();
  const client = {
    list: vi.fn(async () => held),
    setAccess: vi.fn<AgentAccessClient['setAccess']>(async () => undefined),
    remove: vi.fn<AgentAccessClient['remove']>(async () => undefined),
    onChanged: (listener: () => void) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
  return {
    client,
    change: async (next: readonly AgentAccessRow[]) => {
      held = next;
      await act(async () => {
        for (const listener of listeners) {
          listener();
        }
      });
    },
    listeners,
  };
}

async function page(rows: readonly AgentAccessRow[]) {
  const made = host(rows);
  const view = render(<AgentAccessSettings level="h3" client={made.client} />);
  await waitFor(() => {
    expect(screen.queryByText('Loading')).toBeNull();
  });
  return { ...made, view };
}

const rowOf = (name: string) => screen.getByRole('listitem', { name });
const notesOf = (name: string) => [...rowOf(name).querySelectorAll('[data-note]')].map((note) => note.textContent);
const chosen = (name: string) => within(rowOf(name)).getByRole('radio', { checked: true }).textContent;
const press = async (name: string, choice: string) => {
  await act(async () => {
    fireEvent.click(within(rowOf(name)).getByRole('radio', { name: choice }));
  });
};

const INHERITED = agentRow({ effectiveAccess: false, inheritedFrom: ['east-context'], inheritedReason: 'former', inheritedBlockedBy: ['east-context'] });

describe('Agent access', () => {
  it('shows each connection by plugin, what agents get on it and the choice saved for it', async () => {
    await page([
      agentRow(),
      agentRow({ connectionID: 'west', connectionName: 'West', access: 'blocked', effectiveAccess: false }),
      agentRow({ connectionID: 'north', connectionName: 'North', effectiveAccess: false }),
      agentRow({ pluginID: 'gadgets', pluginName: 'Gadgets', ownerID: 'acme', ownerName: 'Acme', effectiveAccess: false }),
    ]);

    expect(screen.getByRole('heading', { name: /^Acme/ })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: /Gadgets/ })).toBeInTheDocument();
    expect(within(rowOf('East')).getByText('Agents may use it.')).toBeInTheDocument();
    expect(chosen('East')).toBe('Default');
    expect(within(rowOf('Acme · West')).getByText('Agents are blocked.')).toBeInTheDocument();
    expect(chosen('Acme · West')).toBe('Blocked');
    expect(within(rowOf('North')).getByText('Agents are blocked by default.')).toBeInTheDocument();
    expect(chosen('North')).toBe('Default (blocked)');
    expect(chosen('East (lent by Acme)')).toBe('Not allowed yet');
  });

  it('puts the connections a saved choice blocks first, named with their plugin, and each of them once', async () => {
    await page([
      agentRow(),
      agentRow({ pluginID: 'gadgets', pluginName: 'Gadgets', connectionID: 'west', connectionName: 'West', access: 'blocked', effectiveAccess: false }),
    ]);

    const items = screen.getAllByRole('listitem').map((item) => item.getAttribute('aria-label'));
    expect(items).toEqual(['Gadgets · West', 'East']);
    expect(screen.getAllByRole('heading').map((heading) => heading.textContent)).toEqual(['Blocked Connections', 'Acme']);
  });

  it('keeps the focus on a connection that a choice moves among the blocked ones', async () => {
    const made = await page([agentRow(), agentRow({ connectionID: 'west', connectionName: 'West' })]);
    made.client.setAccess.mockImplementation(async () => {
      made.client.list.mockResolvedValue([agentRow(), agentRow({ connectionID: 'west', connectionName: 'West', access: 'blocked', effectiveAccess: false })]);
    });
    within(rowOf('West')).getByRole('radio', { name: 'Default' }).focus();

    await press('West', 'Blocked');

    await waitFor(() => {
      expect(document.activeElement).toBe(within(rowOf('Acme · West')).getByRole('radio', { name: 'Blocked' }));
    });
  });

  it('says no more than that a connection is blocked where it was not told why', async () => {
    await page([
      agentRow({ access: 'blocked', effectiveAccess: false, reasonsTold: false }),
      agentRow({ connectionID: 'west', connectionName: 'West', effectiveAccess: false, reasonsTold: false }),
    ]);

    expect(notesOf('Acme · East')).toEqual(['This connection is blocked.']);
    expect(within(rowOf('West')).getByText('Agents are blocked.')).toBeInTheDocument();
  });

  it('words an id the connection does not claim so that it holds either way', async () => {
    await page([agentRow({ access: 'blocked', effectiveAccess: false, blockedFrom: 'other', preset: 'none', effectivePreset: 'none', noneFrom: 'other' })]);

    expect(notesOf('Acme · East')).toEqual([
      'other was blocked, and it shares an earlier id with this connection, so it is still blocked. Choose Allowed to open it.',
      'other was set to None, and it shares an earlier id with this connection, so it is None too. This page does not change presets.',
    ]);
  });

  it('shows an inherited block with the id it is saved under, apart from the words around it', async () => {
    await page([INHERITED]);

    expect(notesOf('Acme · East')).toEqual([
      'Agents are blocked from this connection by a rule saved for east-context. Every connection that had this id is blocked by it, unless you allowed it.',
      'Choose Allowed to lift it; Default leaves it blocked.',
    ]);
    expect([...rowOf('Acme · East').querySelectorAll('[data-note] code')].map((name) => name.textContent)).toEqual(['east-context']);
    expect(rowOf('Acme · East').querySelector('[data-note]')?.closest('[aria-live="polite"]')).not.toBeNull();
  });

  it('names the person’s own earlier choice, and what the app wrote of it', async () => {
    await page([
      agentRow({ access: 'blocked', effectiveAccess: false, blockSavedFor: ['east-context'] }),
      agentRow({ connectionID: 'west', connectionName: 'West', access: 'blocked', effectiveAccess: false, blockedFrom: 'west-context', blockedFromClaimed: true }),
      agentRow({ connectionID: 'north', connectionName: 'North', preset: 'none', effectivePreset: 'none', noneFrom: 'north-context', noneFromClaimed: true }),
      agentRow({ connectionID: 'south', connectionName: 'South', blockAlsoBlocks: ['south-context'] }),
    ]);

    expect(notesOf('Acme · East')).toEqual(['You blocked this connection. The block is also saved for east-context, so Default leaves it blocked.']);
    expect(notesOf('Acme · West')).toEqual(['west-context was blocked, and this connection had that id before, so it is still blocked. Choose Allowed to open it.']);
    expect(within(rowOf('North')).getByText('Agents get no tools on it.')).toBeInTheDocument();
    expect(notesOf('North')).toEqual(['north-context was set to None, and this connection had that id before, so it is None too. This page does not change presets.']);
    expect(notesOf('South')).toEqual(['If you block this connection, its earlier id south-context is blocked too.']);
  });

  it('allows an inherited block with one call, and shows what the host then says', async () => {
    const made = await page([INHERITED]);
    made.client.setAccess.mockImplementation(async () => {
      made.client.list.mockResolvedValue([agentRow({ access: 'allowed' })]);
    });

    await press('Acme · East', 'Allowed');

    expect(made.client.setAccess).toHaveBeenCalledTimes(1);
    expect(made.client.setAccess).toHaveBeenCalledWith(INHERITED, 'allowed');
    await waitFor(() => {
      expect(chosen('East')).toBe('Allowed');
    });
    expect(notesOf('East')).toEqual([]);
  });

  it('keeps the old choice and says why when the host refuses', async () => {
    const made = await page([INHERITED]);
    made.client.setAccess.mockRejectedValue(new Error('a saved block that this connection inherits stays under Default: choose Allowed to lift it'));

    await press('Acme · East', 'Blocked');

    await waitFor(() => {
      expect(within(rowOf('Acme · East')).getByText('Couldn’t change access: a saved block that this connection inherits stays under Default: choose Allowed to lift it')).toBeInTheDocument();
    });
    expect(chosen('Acme · East')).toBe('Default (blocked)');
    expect(within(rowOf('Acme · East')).getByText('Agents are blocked.')).toBeInTheDocument();
  });

  it('asks once while the person has not answered, and keeps the focus on the choice', async () => {
    const made = await page([INHERITED]);
    const answer = Promise.withResolvers<void>();
    made.client.setAccess.mockReturnValue(answer.promise);
    const allowed = within(rowOf('Acme · East')).getByRole('radio', { name: 'Allowed' });
    allowed.focus();

    await press('Acme · East', 'Allowed');
    await press('Acme · East', 'Blocked');

    expect(made.client.setAccess).toHaveBeenCalledTimes(1);
    await act(async () => {
      answer.resolve();
    });
    expect(document.activeElement).not.toBe(document.body);
  });

  it('lets a connection that was blocked again after an allowance be allowed again', async () => {
    const later = agentRow({ access: 'allowed', effectiveAccess: false, inheritedFrom: ['east-context'], inheritedReason: 'former', inheritedBlockedBy: ['east-context'] });
    const made = await page([later]);

    expect(notesOf('Acme · East')).toEqual(['Agents are blocked from this connection by a rule saved for east-context, after you allowed it.']);
    await act(async () => {
      fireEvent.click(within(rowOf('Acme · East')).getByRole('button', { name: 'Allow again' }));
    });

    expect(made.client.setAccess).toHaveBeenCalledWith(later, 'allowed');
  });

  it('lists the rules of gone connections apart, and removes one on request', async () => {
    const gone = agentRow({ connectionID: 'old', connectionName: 'old', access: 'blocked', effectiveAccess: false, gone: true });
    const made = await page([agentRow(), gone]);
    made.client.remove.mockImplementation(async () => {
      made.client.list.mockResolvedValue([agentRow()]);
    });

    expect(screen.getByText('Saved rules of connections that are no longer listed.')).toBeInTheDocument();
    const remove = screen.getByRole('button', { name: 'Remove the rule of Acme · old' });
    expect(remove.closest('li')?.querySelector('code')?.textContent).toBe('old');
    remove.focus();
    await act(async () => {
      fireEvent.click(remove);
    });

    expect(made.client.remove).toHaveBeenCalledWith(gone);
    await waitFor(() => {
      expect(screen.queryByRole('button', { name: 'Remove the rule of Acme · old' })).toBeNull();
    });
    expect(document.activeElement).not.toBe(document.body);
  });

  it('says that rules of gone connections restrict others only where one does', async () => {
    await page([INHERITED, agentRow({ connectionID: 'east-context', connectionName: 'east-context', access: 'blocked', effectiveAccess: false, gone: true })]);

    expect(screen.getByText('Saved rules of connections that are no longer listed. They can still restrict other connections.')).toBeInTheDocument();
  });

  it('reads again when the host says its policy changed, and stops listening when it goes', async () => {
    const made = await page([agentRow()]);

    await made.change([INHERITED]);
    await waitFor(() => {
      expect(notesOf('Acme · East')).not.toEqual([]);
    });
    made.view.unmount();

    expect(made.listeners.size).toBe(0);
  });

  it('says that there is nothing to set where no connection is listed', async () => {
    await page([]);

    expect(screen.getByText('No connections yet.')).toBeInTheDocument();
  });

  it('says that the connections could not be read, and reads them again on request', async () => {
    const made = host([agentRow()]);
    made.client.list.mockRejectedValueOnce(new Error('offline'));
    render(<AgentAccessSettings level="h3" client={made.client} />);
    const retry = await screen.findByRole('button', { name: 'Retry' });

    await act(async () => {
      fireEvent.click(retry);
    });

    await waitFor(() => {
      expect(rowOf('East')).toBeInTheDocument();
    });
  });
});
