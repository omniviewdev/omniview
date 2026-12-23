import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { SettingsWindowShown } from '../context';
import type { AgentServerClient, AgentServerState } from '../model/agentServer';
import type { AgentAccessClient } from '../model/agentAccess';
import { createHostSlots } from './coreSlots';

// jsdom has no `showModal` or `close`, which the confirmation uses: stand-ins that set and remove the attribute.
const dialog = HTMLDialogElement.prototype as unknown as { showModal?: () => void; close?: () => void };
dialog.showModal ??= function showModal(this: HTMLDialogElement) {
  this.setAttribute('open', '');
};

dialog.close ??= function close(this: HTMLDialogElement) {
  this.removeAttribute('open');
};

afterEach(cleanup);

const OFF: AgentServerState = {
  enabled: false, running: false, endpoint: 'http://127.0.0.1:9590/mcp', error: '', port: 9590, blockByDefault: false, globalPreset: 'read-only', graphReads: false,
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
  const slot = createHostSlots(undefined, agents, made.client).pageSlots(['host:agent-access'])[0];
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

  it('replaces the token only once the person says so', async () => {
    const made = await page();

    await press('Rotate token');
    expect(made.client.rotateToken).not.toHaveBeenCalled();
    await press('Rotate');

    expect(made.client.rotateToken).toHaveBeenCalledOnce();
  });

  it('says where the rules per tool stand', async () => {
    await page({ ...OFF, graphReads: true });

    expect(screen.getByText(/Agents get the tools of the preset “read-only”/)).toHaveTextContent(
      'Agents get the tools of the preset “read-only”, and choices saved for single tools stay in force. This version cannot change either. Agents may also read the graph.',
    );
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
