import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { SettingsWindowShown } from '../context';
import type { AgentServerClient, AgentServerState } from '../model/agentServer';
import type { AgentAccessClient } from '../model/agentAccess';
import { createHostSlots } from './coreSlots';

afterEach(cleanup);

const OFF: AgentServerState = {
  enabled: false, running: false, endpoint: 'http://127.0.0.1:9590/mcp', error: '', port: 9590, blockByDefault: false, globalPreset: 'read-only', graphReads: false,
  savedToolChoices: 0, widerConnections: 0, looserToolChoices: 0, resetChangesPreset: false, contextSharing: 'page', contextUnanswered: false,
};

const agents: AgentAccessClient = {
  list: async () => [],
  setAccess: async () => undefined,
  remove: async () => undefined,
  usePreset: async () => undefined,
  liftNone: async () => undefined,
  onChanged: () => () => undefined,
};

function host(initial: AgentServerState = OFF) {
  let held = initial;
  const listeners = new Set<() => void>();
  const client = {
    read: vi.fn(async () => held),
    setEnabled: vi.fn<AgentServerClient['setEnabled']>(async () => undefined),
    setPort: vi.fn<AgentServerClient['setPort']>(async () => undefined),
    setBlockByDefault: vi.fn<AgentServerClient['setBlockByDefault']>(async () => undefined),
    copy: vi.fn<AgentServerClient['copy']>(async () => undefined),
    rotateToken: vi.fn<AgentServerClient['rotateToken']>(async () => undefined),
    resetTools: vi.fn<AgentServerClient['resetTools']>(async () => undefined),
    setGraphReadsOff: vi.fn<AgentServerClient['setGraphReadsOff']>(async () => undefined),
    setContextSharing: vi.fn<AgentServerClient['setContextSharing']>(async () => undefined),
    onChanged: (listener: () => void) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
  return {
    client,
    listeners,
    change: async (next: AgentServerState) => {
      held = next;
      await act(async () => {
        for (const listener of listeners) {
          listener();
        }
      });
    },
  };
}

/** The Agent access page as the Settings window draws it. */
async function page(initial?: AgentServerState, shown = true) {
  const made = host(initial);
  const slot = createHostSlots(undefined, agents, undefined, made.client).pageSlots(['host:agent-access'])[0];
  const drawn = render(<SettingsWindowShown value={shown}>{slot?.render({ level: 'h3' } as never)}</SettingsWindowShown>);
  if (shown) {
    await screen.findByRole('switch', { name: 'Agent server' });
  } else {
    // The section's code is read on demand (a dynamic import on purpose: the lazy boundary is what is waited for): once it is, what it would draw has been drawn.
    await act(async () => {
      await import('./AgentServer');
    });
  }

  return { ...made, ...drawn };
}

const press = async (name: string, role = 'button') => {
  await act(async () => {
    fireEvent.click(screen.getByRole(role, { name }));
  });
};

describe('the agent server on the Agent access page', () => {
  it('is turned on and off by a switch that asks the host', async () => {
    const made = await page();
    expect(screen.getByRole('switch', { name: 'Agent server' })).not.toBeChecked();
    expect(screen.getByText('The agent server is off: no agent reaches any connection until it is on.')).toBeInTheDocument();

    await press('Agent server', 'switch');
    expect(made.client.setEnabled).toHaveBeenCalledWith(true);

    await made.change({ ...OFF, enabled: true, running: true });
    expect(screen.getByText('Running at http://127.0.0.1:9590/mcp.')).toBeInTheDocument();
    await press('Agent server', 'switch');
    expect(made.client.setEnabled).toHaveBeenLastCalledWith(false);
  });

  it('says what agents may be told of what is open, and asks the host for another level', async () => {
    const made = await page({ ...OFF, enabled: true, running: true, contextSharing: 'off' });
    const level = screen.getByRole('combobox', { name: 'Shared with agents' });
    expect(level).toHaveValue('off');

    await act(async () => {
      fireEvent.change(level, { target: { value: 'selection' } });
    });
    expect(made.client.setContextSharing.mock.calls).toEqual([['selection']]);
    // Nothing is shown as changed until the host says so.
    expect(level).toHaveValue('off');
    await made.change({ ...OFF, enabled: true, running: true, contextSharing: 'selection' });
    expect(level).toHaveValue('selection');
  });

  // While the answer is open the host shares nothing, and choosing "Nothing" has to be a choice.
  it('says that an answer is waited for, and takes "Nothing" as one', async () => {
    const made = await page({ ...OFF, enabled: true, running: true, contextSharing: 'off', contextUnanswered: true });
    const level = screen.getByRole('combobox', { name: 'Shared with agents' });
    expect(level).toHaveDisplayValue('Waiting for your answer');
    expect(screen.getByText('A choice is waiting: nothing is shared until you make it.')).toBeInTheDocument();

    await act(async () => {
      fireEvent.change(level, { target: { value: 'off' } });
    });
    expect(made.client.setContextSharing.mock.calls).toEqual([['off']]);
    await made.change({ ...OFF, enabled: true, running: true, contextSharing: 'off' });
    expect(level).toHaveDisplayValue('Nothing');
  });

  it('says why a server that is on does not listen', async () => {
    await page({ ...OFF, enabled: true, error: 'the port is in use' });

    expect(screen.getByText('Could not start: the port is in use')).toBeInTheDocument();
  });

  it('shows the switch as the host has it, says only that nothing changed after the person’s no, and holds it while the question is open', async () => {
    const made = await page();
    const answer = Promise.withResolvers<void>();
    made.client.setEnabled.mockReturnValue(answer.promise);

    await press('Agent server', 'switch');
    await press('Agent server', 'switch');
    expect(made.client.setEnabled).toHaveBeenCalledTimes(1);
    expect(screen.getByRole('switch', { name: 'Agent server' })).not.toBeChecked();
    await act(async () => {
      answer.reject(new Error('mcp relay settings approval denied'));
    });

    expect(screen.getByText('Not changed.')).toBeInTheDocument();
  });

  it('changes the port it is given, and only one the host can take', async () => {
    const made = await page();
    const port = screen.getByRole('spinbutton', { name: 'Port' });

    for (const [text, sent] of [['80', false], ['9600', true]] as const) {
      fireEvent.change(port, { target: { value: text } });
      await act(async () => {
        fireEvent.keyDown(port, { key: 'Enter' });
      });
      expect(made.client.setPort.mock.calls.some(([value]) => value === Number(text))).toBe(sent);
    }
  });

  it('blocks connections by default by a switch', async () => {
    const made = await page();

    await press('Block connections by default', 'switch');

    expect(made.client.setBlockByDefault).toHaveBeenCalledWith(true);
  });

  it('has the host copy a client’s setup, and shows it with a placeholder for the token', async () => {
    const made = await page();
    expect(screen.getByText('claude mcp add --transport http omniview http://127.0.0.1:9590/mcp --header "Authorization: Bearer <token>"')).toBeInTheDocument();

    await press('Copy command');
    await press('Copy JSON');
    await press('Copy token');

    expect(made.client.copy.mock.calls).toEqual([['claude'], ['json'], ['token']]);
    expect(screen.getByText('Copied.')).toBeInTheDocument();
  });

  it('asks the host, and no dialog of its own, to replace the token, and says the latest of what became of it', async () => {
    const made = await page();
    await press('Copy command');

    await press('Rotate token');

    expect(made.client.rotateToken).toHaveBeenCalledOnce();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(screen.getByText('Token replaced. Set up every client again.')).toBeInTheDocument();
    expect(screen.queryByText('Copied.')).not.toBeInTheDocument();

    made.client.rotateToken.mockRejectedValue(new Error('mcp relay settings approval denied'));
    await press('Rotate token');
    expect(screen.getByText('Not changed.')).toBeInTheDocument();
  });

  it('says that nothing was copied after the person’s no', async () => {
    const made = await page();
    made.client.copy.mockRejectedValue(new Error('mcp relay settings approval denied'));

    await press('Copy token');

    expect(screen.getByText('Not copied.')).toBeInTheDocument();
  });

  it.each([
    ['mcp relay settings changed while awaiting approval; try again', 'Not changed: the settings changed while you were asked. Try again.'],
    ['the change is in force, but it could not be saved: a restart would undo it: disk full', 'In force, but not saved: a restart would undo it.'],
  ])('says %s in words for a person', async (message, shown) => {
    const made = await page({ ...OFF, enabled: true, running: true });
    made.client.setEnabled.mockRejectedValue(new Error(message));

    await press('Agent server', 'switch');

    expect(screen.getByText(shown)).toBeInTheDocument();
  });

  it('applies a port that is stepped, or left with Tab, and puts back the applied one on Escape', async () => {
    const made = await page();
    const port = screen.getByRole('spinbutton', { name: 'Port' });

    await press('Increase Port');
    expect(made.client.setPort.mock.calls).toEqual([[9591]]);

    fireEvent.change(port, { target: { value: '9700' } });
    await act(async () => {
      fireEvent.keyDown(port, { key: 'Escape' });
    });
    expect(port).toHaveValue('9590');

    fireEvent.change(port, { target: { value: '9701' } });
    await act(async () => {
      fireEvent.blur(port);
    });
    expect(made.client.setPort.mock.calls).toEqual([[9591], [9701]]);
  });

  it('says what a new port does, before and after, and sends the port it has only to try it again', async () => {
    const made = await page();
    const port = screen.getByRole('spinbutton', { name: 'Port' });
    const enter = async (text: string) => {
      fireEvent.change(port, { target: { value: text } });
      await act(async () => {
        fireEvent.keyDown(port, { key: 'Enter' });
      });
    };

    expect(screen.getByText('A new port cuts off every client.')).toBeInTheDocument();
    await enter('9590');
    expect(made.client.setPort).not.toHaveBeenCalled();
    await enter('80');
    expect(screen.getByText('A port is a number from 1024 to 65535.')).toBeInTheDocument();
    const reads = made.client.read.mock.calls.length;
    await enter('9600');
    expect(screen.getByText('Port changed. Rotate the token, then set up every client again.')).toBeInTheDocument();
    expect(made.client.read.mock.calls.length).toBeGreaterThan(reads);

    await made.change({ ...OFF, enabled: true, error: 'Another program uses port 9590.' });
    await enter('9590');
    expect(made.client.setPort).toHaveBeenLastCalledWith(9590);
  });

  it('explains the block only while it is on', async () => {
    const made = await page();
    expect(screen.queryByText('Agents use only the connections you allow.')).not.toBeInTheDocument();

    await made.change({ ...OFF, blockByDefault: true });

    expect(screen.getByText('Agents use only the connections you allow.')).toBeInTheDocument();
  });

  it('counts the tool choices saved earlier and has the host reset the tools', async () => {
    const made = await page({ ...OFF, savedToolChoices: 2, looserToolChoices: 1 });
    expect(screen.getByText(/Agents get the tools of the preset/)).toHaveTextContent(
      'Agents get the tools of the preset “read-only”. 2 saved tool choices from earlier stay in force.',
    );
    made.client.resetTools.mockImplementation(async () => {
      await made.change({ ...OFF, savedToolChoices: 1 });
    });

    await press('Reset agent tools to read-only');

    expect(made.client.resetTools).toHaveBeenCalledOnce();
    // What only restricts stays, and leaves nothing to reset; the button that had the focus is gone.
    expect(screen.queryByRole('button', { name: 'Reset agent tools to read-only' })).not.toBeInTheDocument();
    expect(screen.getByText('Agent tools are read-only.')).toHaveFocus();
  });

  it.each([
    ['draws no reset where it would change nothing, also under the preset none', false],
    ['offers the reset where it would give another preset', true],
  ])('%s', async (_, resetChangesPreset) => {
    await page({ ...OFF, globalPreset: 'none', savedToolChoices: 2, resetChangesPreset });

    expect(screen.getByText(/Agents get the tools of the preset/)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Reset agent tools to read-only' }) !== null).toBe(resetChangesPreset);
  });

  it('offers the reset for a connection whose own preset gives more, and says that there is one', async () => {
    await page({ ...OFF, widerConnections: 1 });

    expect(screen.getByText(/Agents get the tools of the preset/)).toHaveTextContent('1 connection has a preset of its own that gives more.');
    expect(screen.getByRole('button', { name: 'Reset agent tools to read-only' })).toBeInTheDocument();
  });

  it('says why the tools were not reset', async () => {
    const made = await page({ ...OFF, widerConnections: 1 });
    made.client.resetTools.mockRejectedValue(new Error('disk full'));

    await press('Reset agent tools to read-only');

    expect(screen.getByText('Couldn’t reset the tools: disk full')).toBeInTheDocument();
  });

  it('says how to replace a client’s old entry', async () => {
    await page();

    expect(screen.getByText(/remove it first: claude mcp remove omniview/)).toBeInTheDocument();
  });

  it('forgets that something was copied once the port changes', async () => {
    const made = await page();
    await press('Copy command');

    await made.change({ ...OFF, port: 9600, endpoint: 'http://127.0.0.1:9600/mcp' });

    expect(screen.queryByText('Copied.')).not.toBeInTheDocument();
  });

  it('does not apply a typed port because the window lost the focus, and steps from a typed one', async () => {
    const made = await page();
    const port = screen.getByRole('spinbutton', { name: 'Port' });
    port.focus();
    fireEvent.change(port, { target: { value: '9700' } });

    // Another application takes the focus: the field is still the document's focused element.
    await act(async () => {
      fireEvent.blur(port);
    });
    expect(made.client.setPort).not.toHaveBeenCalled();

    await press('Increase Port');
    expect(made.client.setPort.mock.calls).toEqual([[9701]]);
  });

  it('offers to turn graph reads off, and only off', async () => {
    const made = await page({ ...OFF, graphReads: true });

    await press('Graph reads', 'switch');
    expect(made.client.setGraphReadsOff).toHaveBeenCalledOnce();

    await made.change(OFF);
    expect(screen.queryByRole('switch', { name: 'Graph reads' })).not.toBeInTheDocument();
  });

  it('says a server that is on and not listening yet is starting', async () => {
    await page({ ...OFF, enabled: true });

    expect(screen.getByText('Starting.')).toBeInTheDocument();
  });

  it('offers to read again where the first reading fails', async () => {
    const made = host();
    made.client.read.mockRejectedValueOnce(new Error('offline'));
    const slot = createHostSlots(undefined, agents, undefined, made.client).pageSlots(['host:agent-access'])[0];
    render(<SettingsWindowShown value>{slot?.render({ level: 'h3' } as never)}</SettingsWindowShown>);
    await screen.findByText('Couldn’t read the agent server.');

    await press('Retry');

    expect(await screen.findByRole('switch', { name: 'Agent server' })).toBeInTheDocument();
  });

  it('reads nothing while its window is hidden', async () => {
    const made = await page(OFF, false);

    expect(made.client.read).not.toHaveBeenCalled();
    expect(made.listeners.size).toBe(0);
  });

  it('keeps what it showed and says so where the host cannot be read again', async () => {
    const made = await page();
    made.client.read.mockRejectedValue(new Error('offline'));

    await made.change(OFF);

    await waitFor(() => {
      expect(screen.getByText('Couldn’t read the agent server again. This may be out of date.')).toBeInTheDocument();
    });
    expect(screen.getByRole('switch', { name: 'Agent server' })).toBeInTheDocument();
  });
});
