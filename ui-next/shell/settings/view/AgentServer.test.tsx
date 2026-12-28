import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { SettingsWindowShown } from '../context';
import type { AgentServerClient, AgentServerState } from '../model/agentServer';
import type { AgentAccessClient } from '../model/agentAccess';
import { heldDrafts } from '../../core/drafts';
import { createHostSlots } from './coreSlots';

afterEach(cleanup);

const OFF: AgentServerState = {
  enabled: false,
  running: false,
  endpoint: 'http://127.0.0.1:9590/mcp',
  error: '',
  port: 9590,
  defaultReach: 'read',
  defaultChangingTools: 0,
  graphReads: false,
  widerConnections: 0,
  looserToolChoices: 0,
  resetChangesPreset: false,
  contextSharing: 'page',
  contextUnanswered: false,
};

const agents: AgentAccessClient = {
  list: async () => [],
  setReach: async () => undefined,
  setPluginEnabled: async () => undefined,
  remove: async () => undefined,
  onChanged: () => () => undefined,
};

function host(initial: AgentServerState = OFF) {
  let held = initial;
  const listeners = new Set<() => void>();
  const client = {
    read: vi.fn(async () => held),
    setEnabled: vi.fn<AgentServerClient['setEnabled']>(async () => undefined),
    setPort: vi.fn<AgentServerClient['setPort']>(async () => undefined),
    setDefaultReach: vi.fn<AgentServerClient['setDefaultReach']>(async () => undefined),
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
  const slot = createHostSlots(undefined, agents, undefined, made.client).pageSlots([
    'host:agent-access',
  ])[0];
  const drawn = render(
    <SettingsWindowShown value={shown}>
      {slot?.render({ level: 'h3' } as never)}
    </SettingsWindowShown>,
  );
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
  it('lets a read end before it reads again, once, whatever changed in between', async () => {
    const made = await page();
    const answers: Array<(state: AgentServerState) => void> = [];
    made.client.read.mockClear();
    made.client.read.mockImplementation(
      async () =>
        new Promise<AgentServerState>((resolve) => {
          answers.push(resolve);
        }),
    );

    for (let change = 0; change < 3; change += 1) {
      await made.change(OFF);
    }

    expect(made.client.read).toHaveBeenCalledTimes(1);
    await act(async () => {
      answers[0]?.({ ...OFF, enabled: true, running: true });
    });
    expect(screen.getByRole('switch', { name: 'Agent server' })).toBeChecked();
    expect(made.client.read).toHaveBeenCalledTimes(2);
    await act(async () => {
      answers[1]?.(OFF);
    });
    expect(screen.getByRole('switch', { name: 'Agent server' })).not.toBeChecked();
    expect(made.client.read).toHaveBeenCalledTimes(2);
  });

  it('is turned on and off by a switch that asks the host', async () => {
    const made = await page();
    expect(screen.getByRole('switch', { name: 'Agent server' })).not.toBeChecked();

    await press('Agent server', 'switch');
    expect(made.client.setEnabled).toHaveBeenCalledWith(true);

    await made.change({ ...OFF, enabled: true, running: true });
    expect(screen.getByRole('switch', { name: 'Agent server' })).toBeChecked();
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
    const made = await page({
      ...OFF,
      enabled: true,
      running: true,
      contextSharing: 'off',
      contextUnanswered: true,
    });
    const level = screen.getByRole('combobox', { name: 'Shared with agents' });
    expect(level).toHaveDisplayValue('Not chosen');

    await act(async () => {
      fireEvent.change(level, { target: { value: 'off' } });
    });
    expect(made.client.setContextSharing.mock.calls).toEqual([['off']]);
    await made.change({ ...OFF, enabled: true, running: true, contextSharing: 'off' });
    expect(level).toHaveDisplayValue('Nothing');
  });

  it('says why a server that is on does not listen', async () => {
    await page({ ...OFF, enabled: true, error: 'the port is in use' });

    expect(screen.getByText('Couldn’t start: the port is in use')).toBeInTheDocument();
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

    for (const [text, sent] of [
      ['80', false],
      ['9600', true],
    ] as const) {
      fireEvent.change(port, { target: { value: text } });
      await act(async () => {
        fireEvent.keyDown(port, { key: 'Enter' });
      });
      expect(made.client.setPort.mock.calls.some(([value]) => value === Number(text))).toBe(sent);
    }
  });

  it('holds a port that is typed and not applied as a draft, also while its window is hidden', async () => {
    const made = host(OFF);
    const slot = createHostSlots(undefined, agents, undefined, made.client).pageSlots([
      'host:agent-access',
    ])[0];
    const page = (shown: boolean) => (
      <SettingsWindowShown value={shown}>
        {slot?.render({ level: 'h3' } as never)}
      </SettingsWindowShown>
    );
    const view = render(page(true));
    const held = () => heldDrafts().map((draft) => draft.title);
    const port = await screen.findByRole('spinbutton', { name: 'Port' });
    expect(held()).toEqual([]);
    fireEvent.change(port, { target: { value: '96' } });
    expect(held()).toEqual(['Agent server port']);
    for (const nothing of ['', String(OFF.port)]) {
      fireEvent.change(port, { target: { value: nothing } });
      expect(held()).toEqual([]);
      fireEvent.change(port, { target: { value: '96' } });
    }

    view.rerender(page(false));
    expect(held()).toEqual(['Agent server port']);
    view.rerender(page(true));
    expect(await screen.findByRole('spinbutton', { name: 'Port' })).toHaveValue('96');
    view.unmount();
    expect(held()).toEqual([]);
  });

  it('sets what agents may do by default, and offers changing only where it is set already', async () => {
    const made = await page();
    const group = screen.getByRole('radiogroup', { name: 'Default' });
    expect(
      within(group)
        .getAllByRole('radio')
        .map((option) => option.textContent),
    ).toEqual(['Never', 'Read']);
    await press('Never', 'radio');
    expect(made.client.setDefaultReach.mock.calls).toEqual([['never']]);

    await made.change({ ...OFF, defaultReach: 'change' });
    expect(within(group).getByRole('radio', { checked: true })).toHaveTextContent('Change');
    await press('Read', 'radio');
    expect(made.client.setDefaultReach).toHaveBeenLastCalledWith('read');

    await made.change({ ...OFF, defaultChangingTools: 2 });
    expect(screen.getByText('2 tools change')).toBeInTheDocument();
  });

  it('has the host copy a client’s setup, and shows it with a placeholder for the token', async () => {
    const made = await page();
    expect(
      screen.getByText(
        'claude mcp add --transport http omniview http://127.0.0.1:9590/mcp --header "Authorization: Bearer <token>"',
      ),
    ).toBeInTheDocument();

    await press('Copy command');
    await press('Copy JSON');
    await press('Copy token');

    expect(made.client.copy.mock.calls).toEqual([['claude'], ['json'], ['token']]);
    expect(screen.getByText('Copied')).toBeInTheDocument();
  });

  it('asks the host, and no dialog of its own, to replace the token, and says the latest of what became of it', async () => {
    const made = await page();
    await press('Copy command');

    await press('Rotate token');

    expect(made.client.rotateToken).toHaveBeenCalledOnce();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(screen.getByText('Set up clients again')).toBeInTheDocument();
    expect(screen.queryByText('Copied')).not.toBeInTheDocument();

    made.client.rotateToken.mockRejectedValue(new Error('mcp relay settings approval denied'));
    await press('Rotate token');
    expect(screen.getByText('Not changed.')).toBeInTheDocument();
  });

  it('says that nothing was copied after the person’s no', async () => {
    const made = await page();
    made.client.copy.mockRejectedValue(new Error('mcp relay settings approval denied'));

    await press('Copy token');

    expect(screen.getByText('Not copied')).toBeInTheDocument();
  });

  it.each([
    [
      'mcp relay settings changed while awaiting approval; try again',
      'Settings changed, try again',
    ],
    [
      'the change is in force, but it could not be saved: a restart would undo it: disk full',
      'In force, but not saved: a restart would undo it.',
    ],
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

  it('says what is left to do after a new port, and sends the port it has only to try it again', async () => {
    const made = await page();
    const port = screen.getByRole('spinbutton', { name: 'Port' });
    const enter = async (text: string) => {
      fireEvent.change(port, { target: { value: text } });
      await act(async () => {
        fireEvent.keyDown(port, { key: 'Enter' });
      });
    };

    await enter('9590');
    expect(made.client.setPort).not.toHaveBeenCalled();
    await enter('80');
    expect(screen.getByText('1024 to 65535')).toBeInTheDocument();
    const reads = made.client.read.mock.calls.length;
    await enter('9600');
    expect(screen.getByText('Rotate token next')).toBeInTheDocument();
    expect(made.client.read.mock.calls.length).toBeGreaterThan(reads);

    await made.change({ ...OFF, enabled: true, error: 'Another program uses port 9590.' });
    await enter('9590');
    expect(made.client.setPort).toHaveBeenLastCalledWith(9590);
  });

  it('has the host reset the tools', async () => {
    const made = await page({ ...OFF, looserToolChoices: 1 });
    made.client.resetTools.mockImplementation(async () => {
      await made.change(OFF);
    });

    await press('Reset tools to Read');

    expect(made.client.resetTools).toHaveBeenCalledOnce();
    // What only restricts stays, and leaves nothing to reset; the button that had the focus is gone.
    expect(screen.queryByRole('button', { name: 'Reset tools to Read' })).not.toBeInTheDocument();
    expect(screen.getByText('Reset')).toHaveFocus();
  });

  it.each([
    ['draws no reset where it would change nothing', {}, false],
    ['offers the reset where it would give another preset', { resetChangesPreset: true }, true],
    [
      'offers the reset for a connection whose own preset gives more',
      { widerConnections: 1 },
      true,
    ],
  ])('%s', async (_, more, offered) => {
    await page({ ...OFF, ...more });

    expect(screen.queryByRole('button', { name: 'Reset tools to Read' }) !== null).toBe(offered);
  });

  it('says why the tools were not reset', async () => {
    const made = await page({ ...OFF, widerConnections: 1 });
    made.client.resetTools.mockRejectedValue(new Error('disk full'));

    await press('Reset tools to Read');

    expect(screen.getByText('Couldn’t reset the tools: disk full')).toBeInTheDocument();
  });

  it('forgets that something was copied once the port changes', async () => {
    const made = await page();
    await press('Copy command');

    await made.change({ ...OFF, port: 9600, endpoint: 'http://127.0.0.1:9600/mcp' });

    expect(screen.queryByText('Copied')).not.toBeInTheDocument();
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

    expect(screen.getByText('Starting')).toBeInTheDocument();
  });

  it('offers to read again where the first reading fails', async () => {
    const made = host();
    made.client.read.mockRejectedValueOnce(new Error('offline'));
    const slot = createHostSlots(undefined, agents, undefined, made.client).pageSlots([
      'host:agent-access',
    ])[0];
    render(
      <SettingsWindowShown value>{slot?.render({ level: 'h3' } as never)}</SettingsWindowShown>,
    );
    await screen.findByText('Agent server unreadable');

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
      expect(screen.getByText('May be out of date')).toBeInTheDocument();
    });
    expect(screen.getByRole('switch', { name: 'Agent server' })).toBeInTheDocument();
  });
});
