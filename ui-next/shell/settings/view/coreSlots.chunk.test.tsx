import { cleanup, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { SettingsWindowShown } from '../context';
import type { AgentAccessClient } from '../model/agentAccess';
import { createHostSlots } from './coreSlots';

// The pages with code of their own read it on demand; here none of it can be read.
vi.mock('./AgentServer', () => {
  throw new Error('chunk not found');
});
vi.mock('../../../plugins/host/actions/KeyboardSettings', () => {
  throw new Error('chunk not found');
});
vi.mock('../../checks-settings/page', () => {
  throw new Error('chunk not found');
});

afterEach(cleanup);

describe('the Agent access page where the code for the server cannot be read', () => {
  it('draws the connections, says so in a line and offers to try again', async () => {
    const agents: AgentAccessClient = {
      list: vi.fn(async () => []),
      setReach: async () => undefined,
      setPluginEnabled: async () => undefined,
      remove: async () => undefined,
      onChanged: () => () => undefined,
    };
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const slot = createHostSlots(undefined, agents).pageSlots(['host:agent-access'])[0];

    render(
      <SettingsWindowShown value>{slot?.render({ level: 'h3' } as never)}</SettingsWindowShown>,
    );

    expect(
      await screen.findByText('Couldn’t load the agent server’s settings.'),
    ).toBeInTheDocument();
    await screen.findByRole('button', { name: 'Retry' });
    await screen.findByText('No connection yet');
    await waitFor(() => {
      expect(screen.queryByText('Loading')).not.toBeInTheDocument();
    });
  });
});

describe('a page of Settings whose code cannot be read', () => {
  it.each([
    ['host:keymap', 'Couldn’t load the keyboard shortcuts.'],
    ['checks.background', 'Couldn’t load the list of checks.'],
  ])('%s says so in its own place, before and after another try', async (id, problem) => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const user = userEvent.setup();
    const slot = createHostSlots().pageSlots([id])[0];
    render(
      <>
        <nav>Pages</nav>
        {slot?.render({ level: 'h3' } as never)}
      </>,
    );
    expect(await screen.findByText(problem)).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await screen.findByText(problem)).toBeInTheDocument();
    expect(screen.getByText('Pages')).toBeInTheDocument();
  });
});
