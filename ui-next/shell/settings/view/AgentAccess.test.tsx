import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { AgentAccessClient, AgentAccessRow } from '../model/agentAccess';
import { agentRow } from '../model/testing';
import { SettingsWindowShown } from '../context';
import { AgentAccessSettings } from './AgentAccess';

// The Agent access page: every connection with what agents may do on it, Never, Read or Change, which the host asks about in its consent window, and each tool with the same. Invented names (Acme, east).

afterEach(cleanup);

/** The host's policy list in memory: what it holds, what was asked of it, and the listeners of its change events. */
function host(rows: readonly AgentAccessRow[]) {
  let held = rows;
  const listeners = new Set<() => void>();
  const client = {
    list: vi.fn(async () => held),
    setReach: vi.fn<AgentAccessClient['setReach']>(async () => undefined),
    remove: vi.fn<AgentAccessClient['remove']>(async () => undefined),
    setPluginEnabled: vi.fn<AgentAccessClient['setPluginEnabled']>(async () => undefined),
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
const rulesOn = (name: string) =>
  [...rowOf(name).querySelectorAll('[data-rule]')].map((rule) => rule.textContent);
const chosen = (name: string) =>
  within(rowOf(name)).getByRole('radio', { checked: true }).getAttribute('aria-label');
// The words that are on the page, not the reason a control holds for its pointer's tip.
const SHOWN = { ignore: '[hidden], script, style' };
const press = async (name: string, choice: string) => {
  await act(async () => {
    fireEvent.click(within(rowOf(name)).getByRole('radio', { name: choice }));
  });
};

const INHERITED = agentRow({
  effectiveAccess: false,
  reach: 'never',
  inheritedFrom: ['east-context'],
  inheritedReason: 'former',
  inheritedBlockedBy: ['east-context'],
});

const TOOLS: AgentAccessRow['tools'] = [
  { name: 'look', title: 'Look', reach: 'read', asks: false },
  { name: 'fix', title: 'Fix', reach: 'change', asks: true },
  { name: 'drop', title: 'Drop', reach: 'never', asks: true },
];

describe('Agent access', () => {
  it('shows by plugin what agents may do on each connection, as the host has it', async () => {
    await page([
      agentRow(),
      agentRow({
        connectionID: 'west',
        connectionName: 'West',
        access: 'blocked',
        effectiveAccess: false,
        reach: 'never',
      }),
      agentRow({
        connectionID: 'north',
        connectionName: 'North',
        preset: 'all',
        effectivePreset: 'all',
        reach: 'change',
      }),
      agentRow({
        pluginID: 'gadgets',
        pluginName: 'Gadgets',
        ownerID: 'acme',
        ownerName: 'Acme',
        effectiveAccess: false,
        reach: 'never',
        pluginOff: true,
      }),
    ]);

    expect(['East', 'West', 'North', 'East (lent by Acme)'].map(chosen)).toEqual([
      'Read',
      'Never',
      'Change',
      'Never',
    ]);
    expect(screen.getAllByRole('heading').map((heading) => heading.textContent)).toEqual([
      'Acme',
      'Gadgets',
    ]);
    expect(screen.getAllByText('Off for agents', SHOWN)).toHaveLength(1);
  });

  it('shows that a tool may change something where the connection reads, and what may be done with each', async () => {
    await page([
      agentRow({ changingTools: 1, tools: TOOLS }),
      agentRow({ connectionID: 'west', connectionName: 'West' }),
    ]);
    expect(chosen('East')).toBe('Read');
    expect(within(rowOf('East')).getByText('1 tool changes')).toBeInTheDocument();
    expect(within(rowOf('West')).queryByText(/tool/)).toBeNull();

    const tools = within(rowOf('East')).getByRole('button', { name: '2 of 3 tools' });
    expect(tools).toHaveAttribute('aria-expanded', 'false');
    await act(async () => {
      fireEvent.click(tools);
    });
    expect(tools).toHaveAttribute('aria-expanded', 'true');
    expect(
      [...rowOf('East').querySelectorAll('[data-reach]')].map((tool) => tool.textContent),
    ).toEqual(['LookRead', 'FixChange · Asks', 'DropNever']);
  });

  it('takes back only the person’s own choice', async () => {
    const own = agentRow({ preset: 'all', effectivePreset: 'all', reach: 'change' });
    const made = await page([
      own,
      agentRow({ connectionID: 'west', connectionName: 'West' }),
      agentRow({
        connectionID: 'north',
        connectionName: 'North',
        access: 'blocked',
        effectiveAccess: false,
        reach: 'never',
        blockedFrom: 'north-context',
      }),
    ]);
    expect(screen.getAllByRole('button', { name: 'Use default for East' })).toHaveLength(1);

    await act(async () => {
      fireEvent.click(within(rowOf('East')).getByRole('button', { name: 'Use default for East' }));
    });

    expect(made.client.setReach).toHaveBeenCalledWith(own, 'default');
  });

  it('names the saved rules of other ids that hold a connection back', async () => {
    await page([
      agentRow({
        reach: 'never',
        access: 'blocked',
        effectiveAccess: false,
        blockedFrom: 'east-context',
        inheritedFrom: ['east-context', 'older'],
      }),
      agentRow({
        connectionID: 'west',
        connectionName: 'West',
        reach: 'never',
        preset: 'none',
        effectivePreset: 'none',
        anyTool: false,
        noneFrom: 'west-context',
      }),
    ]);

    expect(rulesOn('East')).toEqual([
      'Earlier id east-context: Never',
      'Earlier id older: Limited',
    ]);
    expect(rulesOn('West')).toEqual(['Earlier id west-context: Never']);
  });

  it('moves with the arrows, chooses with a press, and goes back to what is in force after a no', async () => {
    const made = await page([
      agentRow({ reach: 'never', access: 'blocked', effectiveAccess: false }),
    ]);
    const option = (name: string) => within(rowOf('East')).getByRole('radio', { name });
    option('Never').focus();
    fireEvent.keyDown(option('Never'), { key: 'ArrowRight' });
    expect(option('Read')).toHaveFocus();
    fireEvent.keyDown(option('Read'), { key: 'End' });
    expect(option('Change')).toHaveFocus();
    fireEvent.keyDown(option('Change'), { key: 'ArrowRight' });
    fireEvent.keyDown(option('Never'), { key: 'ArrowLeft' });
    expect(option('Change')).toHaveFocus();
    expect(made.client.setReach).not.toHaveBeenCalled();

    made.client.setReach.mockRejectedValue(new Error('mcp relay settings approval denied'));
    await press('East', 'Change');
    expect(made.client.setReach).toHaveBeenCalledTimes(1);
    await waitFor(() => {
      expect(option('Never')).toHaveFocus();
    });
  });

  it('has a row for the tools of a plugin that run on no connection', async () => {
    const wide = agentRow({
      connectionID: '',
      connectionName: '',
      reach: 'never',
      effectiveAccess: false,
    });
    const made = await page([agentRow(), wide]);
    expect(chosen('No connection')).toBe('Never');

    await press('No connection', 'Change');

    expect(made.client.setReach).toHaveBeenCalledWith(wide, 'change');
  });

  it('says of a removed connection what its rule leaves open', async () => {
    await page([
      agentRow({
        connectionID: 'old',
        connectionName: 'old',
        preset: 'read-only',
        gone: true,
        changingTools: 1,
      }),
    ]);

    expect(screen.getByText('1 tool changes')).toBeInTheDocument();
  });

  // The default may open later, and a saved rule may go: the person can keep agents out for good.
  it('lets the person keep agents out where only the default or a saved rule does', async () => {
    const byDefault = agentRow({ effectiveAccess: false, reach: 'never' });
    const made = await page([
      byDefault,
      agentRow({
        connectionID: 'west',
        connectionName: 'West',
        access: 'blocked',
        effectiveAccess: false,
        reach: 'never',
      }),
      agentRow({ connectionID: 'north', connectionName: 'North' }),
    ]);
    expect(screen.getAllByRole('button', { name: 'Keep' })).toHaveLength(1);

    await act(async () => {
      fireEvent.click(within(rowOf('East')).getByRole('button', { name: 'Keep' }));
    });

    expect(made.client.setReach).toHaveBeenCalledWith(byDefault, 'never');
  });

  it('allows an inherited block with one call, and shows what the host then says', async () => {
    const made = await page([INHERITED]);
    made.client.setReach.mockImplementation(async () => {
      made.client.list.mockResolvedValue([agentRow({ access: 'allowed', preset: 'read-only' })]);
    });

    await press('East', 'Read');

    expect(made.client.setReach).toHaveBeenCalledTimes(1);
    expect(made.client.setReach).toHaveBeenCalledWith(INHERITED, 'read');
    await waitFor(() => {
      expect(chosen('East')).toBe('Read');
    });
    expect(rulesOn('East')).toEqual([]);
  });

  it('keeps the old choice and says why when the host refuses', async () => {
    const made = await page([INHERITED]);
    made.client.setReach.mockRejectedValue(new Error('a saved rule keeps it closed: choose Read'));

    await press('East', 'Change');

    await waitFor(() => {
      expect(
        within(rowOf('East')).getByText(
          'Couldn’t change access: a saved rule keeps it closed: choose Read',
        ),
      ).toBeInTheDocument();
    });
    expect(chosen('East')).toBe('Never');
  });

  it('asks once while the person has not answered, and keeps the focus on the choice', async () => {
    const made = await page([INHERITED]);
    const answer = Promise.withResolvers<void>();
    made.client.setReach.mockReturnValue(answer.promise);
    const allowed = within(rowOf('East')).getByRole('radio', { name: 'Read' });
    allowed.focus();

    await press('East', 'Read');
    await press('East', 'Change');

    expect(made.client.setReach).toHaveBeenCalledTimes(1);
    await act(async () => {
      answer.resolve();
    });
    expect(document.activeElement).not.toBe(document.body);
  });

  it('lets a connection that was blocked again after an allowance be opened again', async () => {
    const later = agentRow({
      access: 'allowed',
      effectiveAccess: false,
      reach: 'never',
      inheritedFrom: ['east-context'],
      inheritedReason: 'former',
      inheritedBlockedBy: ['east-context'],
    });
    const made = await page([later]);
    expect(rulesOn('East')).toEqual(['Earlier id east-context: Never']);

    await press('East', 'Read');

    expect(made.client.setReach).toHaveBeenCalledWith(later, 'read');
  });

  it('lists the rules of gone connections apart, and removes one on request', async () => {
    const gone = agentRow({
      connectionID: 'old',
      connectionName: 'old',
      access: 'blocked',
      effectiveAccess: false,
      gone: true,
    });
    const made = await page([agentRow(), gone]);
    made.client.remove.mockImplementation(async () => {
      made.client.list.mockResolvedValue([agentRow()]);
    });

    expect(screen.getByRole('heading', { name: 'Removed connections' })).toBeInTheDocument();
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

  it('switches a plugin off for agents and on again, and says that it is off', async () => {
    const made = await page([agentRow()]);
    const toggle = screen.getByRole('switch', { name: 'Acme for agents' });
    expect(toggle).toBeChecked();

    await act(async () => {
      fireEvent.click(toggle);
    });

    expect(made.client.setPluginEnabled).toHaveBeenCalledWith('acme', false);
    await made.change([agentRow({ pluginOff: true, effectiveAccess: false, reach: 'never' })]);
    expect(screen.getByRole('switch', { name: 'Acme for agents' })).not.toBeChecked();
    // A choice would not show while the plugin is off, so none is offered.
    for (const choice of screen.getAllByRole('radio', { name: 'Change' })) {
      expect(choice).toHaveAttribute('aria-disabled', 'true');
    }

    expect(screen.queryByRole('button', { name: /^Keep/u })).toBeNull();

    // On the group's own line, so that no row moves.
    expect(
      screen.getByText('Off for agents', SHOWN).closest('[data-ov-part="aside"]'),
    ).toContainElement(screen.getByRole('switch', { name: 'Acme for agents' }));

    await act(async () => {
      fireEvent.click(screen.getByRole('switch', { name: 'Acme for agents' }));
    });
    expect(made.client.setPluginEnabled).toHaveBeenLastCalledWith('acme', true);
  });

  it('says why a plugin could not be switched', async () => {
    const made = await page([agentRow()]);
    made.client.setPluginEnabled.mockRejectedValue(new Error('the question could not be shown'));

    await act(async () => {
      fireEvent.click(screen.getByRole('switch', { name: 'Acme for agents' }));
    });

    expect(screen.getByRole('alert').textContent).toBe(
      'Couldn’t change access: the question could not be shown.',
    );
  });

  it('says on a lent connection that the plugin that lends it is off for agents', async () => {
    await page([
      agentRow({
        ownerID: 'widgets',
        ownerName: 'Widgets',
        ownerOff: true,
        effectiveAccess: false,
        reach: 'never',
      }),
    ]);

    // The reason and Keep are one piece: they wrap together, and only where there is no room.
    const reason = within(rowOf('East (lent by Widgets)')).getByText('Widgets is off for agents');
    expect(reason.closest('[data-held]')).toContainElement(
      screen.getByRole('button', { name: 'Keep' }),
    );
  });

  it('names the rule of a plugin that is gone for the tools that run on no connection', async () => {
    const gone = agentRow({
      pluginID: 'widgets',
      pluginName: 'widgets',
      connectionID: '',
      connectionName: '',
      access: 'blocked',
      effectiveAccess: false,
      reach: 'never',
      gone: true,
    });
    const read = agentRow({
      pluginID: 'gadgets',
      pluginName: 'gadgets',
      connectionID: '',
      connectionName: '',
      access: 'allowed',
      reach: 'read',
      gone: true,
    });
    const made = await page([agentRow(), gone, read]);

    expect(
      screen
        .getByRole('button', { name: 'Remove the rule of widgets · No connection' })
        .closest('li')?.textContent,
    ).toBe('widgets · No connection: Never');
    expect(
      screen
        .getByRole('button', { name: 'Remove the rule of gadgets · No connection' })
        .closest('li')?.textContent,
    ).toBe('gadgets · No connection: Read');
    fireEvent.click(
      screen.getByRole('button', { name: 'Remove the rule of widgets · No connection' }),
    );
    await waitFor(() => {
      expect(made.client.remove).toHaveBeenCalledWith(gone);
    });
  });

  it('reads again when the host says its policy changed, and stops listening when it goes', async () => {
    const made = await page([agentRow()]);

    await made.change([INHERITED]);
    await waitFor(() => {
      expect(rulesOn('East')).not.toEqual([]);
    });
    made.view.unmount();

    expect(made.listeners.size).toBe(0);
  });

  it('gives the reason of a question that was not answered by the person’s no', async () => {
    const made = await page([INHERITED]);
    made.client.setReach.mockRejectedValue(new Error('mcp relay settings approval timeout'));

    await press('East', 'Read');

    await waitFor(() => {
      expect(
        within(rowOf('East')).getByText(
          'Couldn’t change access: mcp relay settings approval timeout',
        ),
      ).toBeInTheDocument();
    });
  });

  it('says only that nothing changed after the person’s own no', async () => {
    const made = await page([INHERITED]);
    made.client.setReach.mockRejectedValue(new Error('mcp relay settings approval denied'));

    await press('East', 'Read');

    await waitFor(() => {
      expect(within(rowOf('East')).getByText('Not changed.')).toBeInTheDocument();
    });
  });

  it('says that a removal failed, and asks it once while its question is open', async () => {
    const gone = agentRow({
      connectionID: 'old',
      connectionName: 'old',
      access: 'blocked',
      effectiveAccess: false,
      gone: true,
    });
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

    expect(
      screen.getByText('Couldn’t remove the rule: the rule could not be saved'),
    ).toBeInTheDocument();
  });

  it('holds every connection whose question is open, not only the last', async () => {
    const west = agentRow({ connectionID: 'west', connectionName: 'West' });
    const made = await page([agentRow(), west]);
    made.client.setReach.mockReturnValue(Promise.withResolvers<void>().promise);

    await press('East', 'Change');
    await press('West', 'Change');
    await press('East', 'Never');

    expect(made.client.setReach).toHaveBeenCalledTimes(2);
  });

  it('keeps the list and says that it may be out of date where it cannot be read again', async () => {
    const made = await page([agentRow()]);
    made.client.list.mockRejectedValue(new Error('offline'));

    await made.change([agentRow()]);

    expect(rowOf('East')).toBeInTheDocument();
    expect(screen.getByText('May be out of date')).toBeInTheDocument();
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

    expect(screen.getAllByRole('listitem').map((item) => item.getAttribute('aria-label'))).toEqual([
      'West',
    ]);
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
    await page([
      agentRow({ connectionID: 'a1', connectionName: 'prod' }),
      agentRow({ connectionID: 'b2', connectionName: 'prod ' }),
    ]);

    expect(screen.getAllByRole('listitem').map((item) => item.getAttribute('aria-label'))).toEqual([
      'prod (a1)',
      'prod  (b2)',
    ]);
  });

  it('offers a filter from twenty connections up', async () => {
    const many = Array.from({ length: 20 }, (_, at) =>
      agentRow({ connectionID: `c${at}`, connectionName: `cluster-${at}` }),
    );
    await page(many);

    fireEvent.change(screen.getByRole('searchbox', { name: 'Filter connections' }), {
      target: { value: 'cluster-19' },
    });

    expect(screen.getAllByRole('listitem')).toHaveLength(1);
  });

  it('says where the filter matches no connection', async () => {
    await page(
      Array.from({ length: 20 }, (_, at) =>
        agentRow({ connectionID: `c${at}`, connectionName: `cluster-${at}` }),
      ),
    );

    fireEvent.change(screen.getByRole('searchbox', { name: 'Filter connections' }), {
      target: { value: 'nothing' },
    });

    expect(screen.getByText('No match')).toBeInTheDocument();
  });

  it('names the id in the control of each of two connections of one name', async () => {
    await page([
      agentRow({ connectionID: 'a1', connectionName: 'prod' }),
      agentRow({ connectionID: 'b2', connectionName: 'prod' }),
    ]);

    expect(screen.getByRole('group', { name: 'prod (a1), agent access' })).toBeInTheDocument();
    expect(screen.getByRole('group', { name: 'prod (b2), agent access' })).toBeInTheDocument();
  });

  it('keeps the focus on the rule whose removal was refused, also where a click does not focus its button', async () => {
    const gone = agentRow({
      connectionID: 'old',
      connectionName: 'old',
      access: 'blocked',
      effectiveAccess: false,
      gone: true,
    });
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
    await press('East', 'Change');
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

    expect(screen.getByText('No connection yet')).toBeInTheDocument();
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
