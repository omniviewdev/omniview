import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { AgentAccessClient, AgentAccessRow } from '../model/agentAccess';
import { agentRow } from '../model/testing';
import { SettingsWindowShown } from '../context';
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
    usePreset: vi.fn<AgentAccessClient['usePreset']>(async () => undefined),
    liftNone: vi.fn<AgentAccessClient['liftNone']>(async () => undefined),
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
    expect(screen.getAllByRole('heading').map((heading) => heading.textContent)).toEqual(['Closed to Agents', 'Acme']);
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
      'other was set to None, and it shares an earlier id with this connection, so it is None too.',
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
      agentRow({ connectionID: 'north', connectionName: 'North', preset: 'none', effectivePreset: 'none', noneFrom: 'north-context', noneFromClaimed: true, anyTool: false }),
      agentRow({ connectionID: 'south', connectionName: 'South', blockAlsoBlocks: ['south-context'] }),
    ]);

    expect(notesOf('Acme · East')).toEqual(['You blocked this connection. The block is also saved for east-context, so Default leaves it blocked.']);
    expect(notesOf('Acme · West')).toEqual(['west-context was blocked, and this connection had that id before, so it is still blocked. Choose Allowed to open it.']);
    expect(within(rowOf('Acme · North')).getByText('Agents get no tools on it.')).toBeInTheDocument();
    expect(notesOf('Acme · North')).toEqual(['north-context was set to None, and this connection had that id before, so it is None too. Allowing it does not give agents its tools.']);
    // Said when Blocked is chosen, as the block that was saved, and not of a connection that is open.
    expect(notesOf('South')).toEqual([]);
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

  it('says that only the tools turned on are left where the preset None has some', async () => {
    await page([agentRow({ effectivePreset: 'none', preset: 'none', anyTool: true })]);

    expect(within(rowOf('East')).getByText('Preset None: agents get only the tools you turned on.')).toBeInTheDocument();
  });

  it('asks the host to lift a None that the app saved, and writes no preset name itself', async () => {
    const none = agentRow({ preset: 'none', effectivePreset: 'none', anyTool: false, noneFrom: 'east-context', noneFromClaimed: true, inheritedNone: true });
    const made = await page([none]);

    await act(async () => {
      fireEvent.click(within(rowOf('Acme · East')).getByRole('button', { name: 'Use the default again' }));
    });

    expect(made.client.liftNone).toHaveBeenCalledWith(none);
    expect(made.client.usePreset).not.toHaveBeenCalled();
  });

  it('says that agents get no tools only to a window that is told the reasons', async () => {
    await page([agentRow({ preset: 'none', effectivePreset: 'none', anyTool: false, reasonsTold: false })]);

    expect(screen.queryByText('Agents get no tools on it.')).toBeNull();
    expect(within(rowOf('East')).getByText('Preset: None.')).toBeInTheDocument();
  });

  it('gives the reason of a question that was not answered by the person’s no', async () => {
    const made = await page([INHERITED]);
    made.client.setAccess.mockRejectedValue(new Error('mcp relay settings approval timeout'));

    await press('Acme · East', 'Allowed');

    await waitFor(() => {
      expect(within(rowOf('Acme · East')).getByText('Couldn’t change access: mcp relay settings approval timeout')).toBeInTheDocument();
    });
  });

  it('offers no preset control where the None is the person’s own', async () => {
    await page([agentRow({ preset: 'none', effectivePreset: 'none', anyTool: false })]);

    expect(screen.queryByRole('button', { name: 'Use the default again' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Keep no tools' })).toBeNull();
  });

  it('keeps what the app saved as the person’s own choice on request', async () => {
    const blocked = agentRow({ access: 'blocked', effectiveAccess: false, blockedFrom: 'east-context', blockedFromClaimed: true });
    const none = agentRow({ connectionID: 'west', connectionName: 'West', preset: 'none', effectivePreset: 'none', anyTool: false, noneFrom: 'west-context' });
    const made = await page([blocked, none]);

    await act(async () => {
      fireEvent.click(within(rowOf('Acme · East')).getByRole('button', { name: 'Keep blocked' }));
    });
    await act(async () => {
      fireEvent.click(within(rowOf('Acme · West')).getByRole('button', { name: 'Keep no tools' }));
    });

    expect(made.client.setAccess).toHaveBeenCalledWith(blocked, 'blocked');
    expect(made.client.usePreset).toHaveBeenCalledWith(none, 'none');
  });

  it('says only that nothing changed after the person’s own no', async () => {
    const made = await page([INHERITED]);
    made.client.setAccess.mockRejectedValue(new Error('mcp relay settings approval denied'));

    await press('Acme · East', 'Allowed');

    await waitFor(() => {
      expect(within(rowOf('Acme · East')).getByText('Not changed.')).toBeInTheDocument();
    });
  });

  it('says that a removal failed, and asks it once while its question is open', async () => {
    const gone = agentRow({ connectionID: 'old', connectionName: 'old', access: 'blocked', effectiveAccess: false, gone: true });
    const made = await page([agentRow(), gone]);
    const answer = Promise.withResolvers<void>();
    made.client.remove.mockReturnValue(answer.promise);
    const press2 = async () => {
      await act(async () => {
        fireEvent.click(screen.getByRole('button', { name: 'Remove the rule of Acme · old' }));
      });
    };

    await press2();
    await press2();
    expect(made.client.remove).toHaveBeenCalledTimes(1);
    await act(async () => {
      answer.reject(new Error('the rule could not be saved'));
    });

    expect(screen.getByText('Couldn’t remove the rule: the rule could not be saved')).toBeInTheDocument();
  });

  it('holds every connection whose question is open, not only the last', async () => {
    const west = agentRow({ connectionID: 'west', connectionName: 'West' });
    const made = await page([agentRow(), west]);
    made.client.setAccess.mockReturnValue(Promise.withResolvers<void>().promise);

    await press('East', 'Allowed');
    await press('West', 'Allowed');
    await press('East', 'Blocked');

    expect(made.client.setAccess).toHaveBeenCalledTimes(2);
  });

  it('keeps the list and says that it may be out of date where it cannot be read again', async () => {
    const made = await page([agentRow()]);
    made.client.list.mockRejectedValue(new Error('offline'));

    await made.change([agentRow()]);

    expect(rowOf('East')).toBeInTheDocument();
    expect(screen.getByText('Couldn’t read the connections again. This list may be out of date.')).toBeInTheDocument();
  });

  it('shows what the latest read answered, whenever an earlier one ends', async () => {
    const made = await page([agentRow()]);
    const slow = Promise.withResolvers<readonly AgentAccessRow[]>();
    made.client.list.mockReturnValueOnce(slow.promise);

    await made.change([]);
    await made.change([agentRow({ connectionID: 'west', connectionName: 'West' })]);
    await act(async () => {
      slow.resolve([agentRow({ connectionName: 'Stale' })]);
    });

    expect(screen.getAllByRole('listitem').map((item) => item.getAttribute('aria-label'))).toEqual(['West']);
  });

  it('reads nothing while its window is hidden', () => {
    const made = host([agentRow()]);
    const { container } = render(
      <SettingsWindowShown value={false}>
        <AgentAccessSettings level="h3" client={made.client} />
      </SettingsWindowShown>,
    );

    expect(container).toBeEmptyDOMElement();
    expect(made.client.list).not.toHaveBeenCalled();
    expect(made.listeners.size).toBe(0);
  });

  it('tells two connections of one name apart by their ids, also where they differ by a space', async () => {
    await page([agentRow({ connectionID: 'a1', connectionName: 'prod' }), agentRow({ connectionID: 'b2', connectionName: 'prod ' })]);

    expect(screen.getAllByRole('listitem').map((item) => item.querySelector('code')?.textContent)).toEqual(['a1', 'b2']);
  });

  it('says at the top that no agent gets in while the server or a plugin is off for agents', async () => {
    await page([agentRow({ serverOff: true, pluginOff: true })]);

    expect(screen.getByText('The agent server is off: no agent reaches any connection until it is on.')).toBeInTheDocument();
    expect(screen.getByText('Agents are switched off for Acme.')).toBeInTheDocument();
    expect(screen.getByText('Connections of plugins that are not running are not shown.')).toBeInTheDocument();
  });

  it('offers a filter from twenty connections up', async () => {
    const many = Array.from({ length: 20 }, (_, at) => agentRow({ connectionID: `c${at}`, connectionName: `cluster-${at}` }));
    await page(many);

    fireEvent.change(screen.getByRole('searchbox', { name: 'Filter connections' }), { target: { value: 'cluster-19' } });

    expect(screen.getAllByRole('listitem')).toHaveLength(1);
  });

  it('says where the filter matches no connection', async () => {
    await page(Array.from({ length: 20 }, (_, at) => agentRow({ connectionID: `c${at}`, connectionName: `cluster-${at}` })));

    fireEvent.change(screen.getByRole('searchbox', { name: 'Filter connections' }), { target: { value: 'nothing' } });

    expect(screen.getByText('No connection matches.')).toBeInTheDocument();
  });

  it('names the id in the control of each of two connections of one name', async () => {
    await page([agentRow({ connectionID: 'a1', connectionName: 'prod' }), agentRow({ connectionID: 'b2', connectionName: 'prod' })]);

    expect(screen.getByRole('radiogroup', { name: 'prod (a1)' })).toBeInTheDocument();
    expect(screen.getByRole('radiogroup', { name: 'prod (b2)' })).toBeInTheDocument();
  });

  it('leaves a None with some tool on among the other connections', async () => {
    await page([agentRow({ preset: 'none', effectivePreset: 'none', anyTool: true, noneFrom: 'east-context' })]);

    expect(screen.queryByRole('heading', { name: /Closed to Agents/ })).toBeNull();
    expect(rowOf('East')).toBeInTheDocument();
  });

  it('keeps the focus on the rule whose removal was refused, also where a click does not focus its button', async () => {
    const gone = agentRow({ connectionID: 'old', connectionName: 'old', access: 'blocked', effectiveAccess: false, gone: true });
    const made = await page([agentRow(), gone]);
    made.client.remove.mockRejectedValue(new Error('mcp relay settings approval denied'));

    // As WebKit does: the click leaves the focus on the page's body.
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Remove the rule of Acme · old' }));
    });

    expect(screen.getByRole('button', { name: 'Remove the rule of Acme · old' })).toHaveFocus();
  });

  it('forgets the focus it kept once the answer is on the page, so that a later read pulls none', async () => {
    const made = await page([agentRow()]);
    await press('East', 'Allowed');
    (document.activeElement as HTMLElement | null)?.blur();

    await made.change([agentRow()]);

    expect(document.activeElement).toBe(document.body);
  });

  it('offers no filter below twenty', async () => {
    await page([agentRow()]);

    expect(screen.queryByRole('searchbox')).toBeNull();
  });

  it('says that there is nothing to set where no connection is listed', async () => {
    await page([]);

    expect(screen.getByText('There are no connections yet.')).toBeInTheDocument();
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
