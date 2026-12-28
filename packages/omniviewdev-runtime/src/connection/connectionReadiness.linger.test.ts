import { act, cleanup, renderHook, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type * as WailsRuntime from '@wailsio/runtime';

const transport = vi.hoisted(() => ({
  check: vi.fn(),
  start: vi.fn(),
  stop: vi.fn(),
  listeners: new Map<string, Set<(event: { data: unknown }) => void>>(),
}));

vi.mock('@wailsio/runtime', async (importOriginal) => {
  const actual = await importOriginal<typeof WailsRuntime>();
  return {
    ...actual,
    Events: {
      ...actual.Events,
      On: (name: string, listener: (event: { data: unknown }) => void) => {
        const listeners = transport.listeners.get(name) ?? new Set();
        listeners.add(listener);
        transport.listeners.set(name, listeners);
        return () => listeners.delete(listener);
      },
    },
  };
});
vi.mock(
  '../bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper',
  () => ({
    CheckConnection: transport.check,
    StartConnection: transport.start,
    StopConnection: transport.stop,
  }),
);

import { useConnectionReadiness } from '../hooks/connection/useConnectionReadiness';
import {
  READINESS_FRESH_MS,
  READINESS_LINGER_MS,
  getConnectionReadinessGeneration,
  resetConnectionReadinessForTests,
} from './connectionReadiness';

const status = (value: string) => ({
  status: value,
  connection: { id: 'cluster', name: 'Cluster' },
  error: '',
  details: '',
});
const options = { pluginID: 'kubernetes', connectionID: 'cluster' };
const generation = () => getConnectionReadinessGeneration(options.pluginID, options.connectionID);
const listening = () => [...transport.listeners.values()].some((listeners) => listeners.size > 0);
function emit(name: string, data: unknown) {
  act(() => {
    for (const listener of transport.listeners.get(name) ?? []) listener({ data });
  });
}

/** A page of the connection, with every phase it rendered. */
function mountPage() {
  const phases: string[] = [];
  const hook = renderHook(() => {
    const readiness = useConnectionReadiness(options);
    phases.push(readiness.phase);
    return readiness;
  });
  return { ...hook, phases };
}

/** The connection was connected on a page that was then left: the page unmounted, and nothing else observes the connection. */
async function leftConnected() {
  const page = renderHook(() => useConnectionReadiness(options));
  await waitFor(() => expect(page.result.current.phase).toBe('connected'));
  page.unmount();
  return generation();
}

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  transport.check.mockReset().mockResolvedValue(status('CONNECTED'));
  transport.start.mockReset().mockResolvedValue(status('CONNECTED'));
  transport.stop.mockReset().mockResolvedValue({ id: 'cluster' });
});
afterEach(() => {
  cleanup();
  resetConnectionReadinessForTests();
  vi.useRealTimers();
});

describe('a connection that nobody observes for a moment', () => {
  it('follows the lifecycle events while it lingers: a return shows what they said, asks nothing while that is fresh, and never shows `checking`', async () => {
    const kept = await leftConnected();
    expect(listening()).toBe(true);
    emit('connection/status', { ...options, status: 'DISCONNECTED' });
    // A lifecycle event still moves the generation of a lingering connection.
    expect(generation()).not.toBe(kept);
    const fresh = mountPage();
    expect(fresh.phases[0]).toBe('disconnected');
    await act(async () => {});
    expect(transport.check).toHaveBeenCalledTimes(1);
    fresh.unmount();
    // Once what the event said is older than READINESS_FRESH_MS, a return checks it, showing what it showed until the answer.
    act(() => {
      vi.advanceTimersByTime(READINESS_FRESH_MS);
    });
    const check = Promise.withResolvers<unknown>();
    transport.check.mockReturnValue(check.promise);
    const { result, phases } = mountPage();
    expect(phases[0]).toBe('disconnected');
    await waitFor(() => expect(transport.check).toHaveBeenCalledTimes(2));
    expect(result.current.phase).toBe('disconnected');
    await act(async () => check.resolve(status('DISCONNECTED')));
    expect(result.current.phase).toBe('disconnected');
    expect([...fresh.phases, ...phases]).not.toContain('checking');
  });

  it.each([
    [
      'plugin/state_change',
      {
        to: 'Failed',
        reason:
          'force: shutdown resource: rpc error: code = Unavailable desc = resource transport failed',
      },
    ],
    [
      'plugin/crash',
      { error: 'rpc error: code = Unavailable desc = transport: error while dialing' },
    ],
    ['plugin/crash_recovery_failed', { error: 'fork/exec /tmp/plugin: no such file or directory' }],
  ])(
    'says why a plugin is gone in words of its own, never with what the host logged: %s',
    async (name, said) => {
      await leftConnected();
      emit(name, { pluginID: options.pluginID, ...said });
      const gone = mountPage();
      expect(gone.result.current.phase).toBe('error');
      expect(gone.result.current.message).not.toMatch(/rpc error|force:|fork\/exec/);
      expect(gone.result.current.message).toMatch(/plugin/i);
    },
  );

  it('hears a plugin crash and its recovery while it lingers', async () => {
    const kept = await leftConnected();
    emit('plugin/crash', { pluginID: options.pluginID, error: 'The plugin stopped.' });
    expect(generation()).not.toBe(kept);
    const crashed = mountPage();
    expect(crashed.result.current).toMatchObject({
      phase: 'error',
      message: 'The plugin stopped unexpectedly.',
    });
    // Nothing is asked of a plugin that is down.
    await act(async () => {});
    expect(transport.check).toHaveBeenCalledTimes(1);
    crashed.unmount();
    emit('plugin/recovered', { pluginID: options.pluginID });
    // A recovery checks only observed connections: this one is checked when a page returns to it.
    await act(async () => {});
    expect(transport.check).toHaveBeenCalledTimes(1);
    const returned = mountPage();
    expect(returned.phases[0]).toBe('checking');
    await waitFor(() => expect(returned.result.current.phase).toBe('connected'));
    expect(transport.check).toHaveBeenCalledTimes(2);
  });

  it('moves the generation when the check of a return finds the connection lost while nobody watched', async () => {
    const kept = await leftConnected();
    act(() => {
      vi.advanceTimersByTime(READINESS_FRESH_MS);
    });
    transport.check.mockResolvedValue(status('DISCONNECTED'));
    const { result, phases } = mountPage();
    expect(phases[0]).toBe('connected');
    await waitFor(() => expect(result.current.phase).toBe('disconnected'));
    expect(generation()).not.toBe(kept);
    expect(phases).not.toContain('checking');
  });

  it('lets a return join the check that its page left in flight', async () => {
    const inFlight = Promise.withResolvers<unknown>();
    transport.check.mockReturnValueOnce(inFlight.promise);
    const left = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => expect(transport.check).toHaveBeenCalledTimes(1));
    left.unmount();
    const { result } = mountPage();
    await act(async () => {});
    expect(transport.check).toHaveBeenCalledTimes(1);
    await act(async () => inFlight.resolve(status('CONNECTED')));
    expect(result.current.phase).toBe('connected');
  });
});

describe('resetConnectionReadinessForTests', () => {
  it('forgets every lingering connection and stops listening', async () => {
    const kept = await leftConnected();
    resetConnectionReadinessForTests();
    expect(listening()).toBe(false);
    expect(generation()).toBeUndefined();
    const check = Promise.withResolvers<unknown>();
    transport.check.mockReturnValue(check.promise);
    const { result } = mountPage();
    expect(result.current.phase).toBe('checking');
    expect(generation()).not.toBe(kept);
    await act(async () => check.resolve(status('CONNECTED')));
    expect(result.current.phase).toBe('connected');
  });

  it('leaves the counts whole when a page it forgot unmounts after it', async () => {
    const forgotten = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => expect(forgotten.result.current.phase).toBe('connected'));
    resetConnectionReadinessForTests();
    forgotten.unmount();
    const page = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => expect(page.result.current.phase).toBe('connected'));
    page.unmount();
    act(() => {
      vi.advanceTimersByTime(READINESS_LINGER_MS);
    });
    expect(listening()).toBe(false);
  });
});

describe('a connection that holds an error', () => {
  it('reads once more at the sync of its plugin, and shows what the host then says', async () => {
    transport.check.mockResolvedValueOnce(status('FAILED'));
    const { result, phases } = mountPage();
    await waitFor(() => expect(result.current.phase).toBe('error'));
    phases.length = 0;

    // A start that joined the connection's client tells no status: the list is all that is told.
    emit('kubernetes/connection/sync', []);
    await waitFor(() => expect(result.current.phase).toBe('connected'));
    expect(phases).not.toContain('checking');
    expect(transport.check).toHaveBeenCalledTimes(2);

    // A connection that holds no error reads nothing at a sync.
    emit('kubernetes/connection/sync', []);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(transport.check).toHaveBeenCalledTimes(2);
  });
});

describe('a held error and the words of a start that fails', () => {
  // A page connects when it is told "disconnected", and a start that fails tells the list again: any answer but CONNECTED
  // that the error took would go round for ever, with a login program each time.
  it('keeps the error and its reason when the check answers anything else, and checks at most once in 5 s', async () => {
    transport.check
      .mockResolvedValueOnce({ ...status('FAILED'), error: 'The login failed.' })
      .mockResolvedValue(status('DISCONNECTED'));
    const { result, phases } = mountPage();
    await waitFor(() => expect(result.current.phase).toBe('error'));
    phases.length = 0;
    const told = async () => {
      emit('kubernetes/connection/sync', []);
      await act(async () => {
        await vi.advanceTimersByTimeAsync(0);
      });
    };

    await told();
    expect(transport.check).toHaveBeenCalledTimes(2);
    expect(result.current).toMatchObject({ phase: 'error', message: 'The login failed.' });

    transport.check.mockRejectedValueOnce(new Error('no answer'));
    await told();
    await told();
    expect(transport.check).toHaveBeenCalledTimes(2);

    // What was told meanwhile is read once, at the end of the 5 s, and no more without a further word.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(5_000);
    });
    expect(transport.check).toHaveBeenCalledTimes(3);
    expect(result.current).toMatchObject({ phase: 'error', message: 'The login failed.' });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(30_000);
    });
    expect(transport.check).toHaveBeenCalledTimes(3);
    expect(phases.filter((phase) => phase !== 'error')).toEqual([]);
    expect(transport.start).not.toHaveBeenCalled();
  });
});
