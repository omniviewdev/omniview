import { describe, expect, it, vi } from 'vitest';

const events = vi.hoisted(() => {
  const listeners = new Map<string, () => void>();
  return {
    listeners,
    On: (name: string, listener: () => void) => {
      listeners.set(name, listener);
      return () => {
        listeners.delete(name);
      };
    },
  };
});

vi.mock('@omniviewdev/runtime/runtime', () => ({ Events: { On: events.On } }));

const { hostAgentServer } = await import('./agentServerService');

describe('the agent server of the Settings page', () => {
  // The count of the tools that the default lets change something is over the tools that the plugins list now.
  it('is read again when the tools that agents are given change', () => {
    const changed = vi.fn();
    const stop = hostAgentServer.onChanged(changed);

    events.listeners.get('mcp/tools_changed')?.();

    expect(changed).toHaveBeenCalledOnce();
    stop();
    expect(events.listeners.size).toBe(0);
  });
});
