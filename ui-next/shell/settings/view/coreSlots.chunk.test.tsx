import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { SettingsWindowShown } from '../context';
import type { AgentAccessClient } from '../model/agentAccess';
import { createHostSlots } from './coreSlots';

// The server's part of the page is read on demand; here its code cannot be read.
vi.mock('./AgentServer', () => {
  throw new Error('chunk not found');
});

afterEach(cleanup);

describe('the Agent access page where the code for the server cannot be read', () => {
  it('draws the connections', async () => {
    const agents: AgentAccessClient = {
      list: vi.fn(async () => []),
      setAccess: async () => undefined,
      remove: async () => undefined,
      usePreset: async () => undefined,
      liftNone: async () => undefined,
      onChanged: () => () => undefined,
    };
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const slot = createHostSlots(undefined, agents).pageSlots(['host:agent-access'])[0];

    render(<SettingsWindowShown value>{slot?.render({ level: 'h3' } as never)}</SettingsWindowShown>);

    await vi.waitFor(() => {
      expect(agents.list).toHaveBeenCalled();
    });
    expect(screen.queryByText('Loading')).not.toBeInTheDocument();
  });
});
