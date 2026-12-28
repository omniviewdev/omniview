import { act, cleanup, renderHook } from '@testing-library/react';
import { useEffect } from 'react';
import { waitFor } from '../../../tests/waitFor';
import { connectionSentence } from '../../connection/connectionSentence';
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
vi.mock('../../bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper', () => ({
  CheckConnection: transport.check,
  StartConnection: transport.start,
  StopConnection: transport.stop,
}));
vi.mock('../useResolvedPluginId', () => ({
  useResolvedPluginId: (explicit?: string) => explicit ?? 'context-plugin',
}));

import { useConnectionReadiness } from './useConnectionReadiness';
import {
  READINESS_FRESH_MS,
  READINESS_LINGER_MS,
  requireConnectionReady,
  resetConnectionReadinessForTests,
  startConnectionWithReadiness,
  stopConnectionWithReadiness,
  withConnectionReady,
  getConnectionReadinessGeneration,
  isConnectionReadinessCurrent,
} from '../../connection/connectionReadiness';

function deferred<T = unknown>() {
  let resolve!: (value: T) => void;
  let reject!: (reason: unknown) => void;
  // Runtime targets ES2020, which does not provide Promise.withResolvers.
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
}

const status = (value: string, extra = {}) => ({ status: value, connection: { id: 'cluster', name: 'Cluster' }, error: '', details: '', ...extra });
const options = { pluginID: 'kubernetes', connectionID: 'cluster' };
function emit(name: string, data: unknown) {
  act(() => {
    for (const listener of transport.listeners.get(name) ?? []) listener({ data });
  });
}

beforeEach(() => {
  transport.check.mockReset().mockResolvedValue(status('DISCONNECTED'));
  transport.start.mockReset().mockResolvedValue(status('CONNECTED'));
  transport.stop.mockReset().mockResolvedValue({ id: 'cluster' });
});
afterEach(() => {
  cleanup();
  resetConnectionReadinessForTests();
  vi.useRealTimers();
});

describe('useConnectionReadiness', () => {
  it('shares checks and explicit starts across consumers without auto-connecting', async () => {
    const check = deferred();
    const start = deferred();
    transport.check.mockReturnValue(check.promise);
    transport.start.mockReturnValue(start.promise);
    const first = renderHook(() => useConnectionReadiness(options));
    const second = renderHook(() => useConnectionReadiness(options));
    expect(first.result.current.phase).toBe('checking');
    await waitFor(() => expect(transport.check).toHaveBeenCalledTimes(1));
    expect(transport.start).not.toHaveBeenCalled();
    await act(async () => check.resolve(status('DISCONNECTED')));
    let attempts!: Promise<void>[];
    act(() => { attempts = [first.result.current.connect(), second.result.current.connect()]; });
    expect(first.result.current.phase).toBe('connecting');
    await waitFor(() => expect(transport.start).toHaveBeenCalledTimes(1));
    await act(async () => {
      start.resolve(status('CONNECTED'));
      await Promise.all(attempts);
    });
    expect(first.result.current.phase).toBe('connected');
    expect(second.result.current.phase).toBe('connected');
  });

  it.each([
    ['DISCONNECTED', 'disconnected'], ['PENDING', 'connecting'], ['UNAUTHORIZED', 'unauthorized'],
    ['FORBIDDEN', 'forbidden'], ['NOT_FOUND', 'not-found'], ['FAILED', 'error'],
    ['ERROR', 'error'], ['UNKNOWN', 'error'], ['TIMEOUT', 'error'],
  ])('blocks returned %s status', async (backendStatus, phase) => {
    transport.check.mockResolvedValue(status(backendStatus, { details: 'Backend explanation' }));
    const { result } = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => expect(result.current.phase).toBe(phase));
    expect(result.current.message).toBe('Backend explanation');
    expect(transport.start).not.toHaveBeenCalled();
  });

  it('classifies rejected checks and resolves failed connect/retry actions', async () => {
    const error = { type: 'resource/unauthorized', title: 'Authentication required', status: 401, detail: 'Credentials expired.' };
    transport.check.mockRejectedValue(error);
    const { result } = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => expect(result.current.phase).toBe('unauthorized'));
    expect(result.current.message).toBe('Credentials expired.');
    transport.start.mockRejectedValue(new Error('Transport failed'));
    await act(async () => { await expect(result.current.connect()).resolves.toBeUndefined(); });
    expect(result.current.phase).toBe('error');
    await act(async () => { await expect(result.current.retry()).resolves.toBeUndefined(); });
    expect(result.current.phase).toBe('unauthorized');
  });

  it('does not treat a successful start RPC with non-connected status as connected', async () => {
    const { result } = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => expect(result.current.phase).toBe('disconnected'));
    transport.start.mockResolvedValue(status('FORBIDDEN', { error: 'Access denied' }));
    await act(async () => result.current.connect());
    expect(result.current.phase).toBe('forbidden');
    expect(result.current.message).toBe('Access denied');
  });

  it.each(['check', 'start'] as const)('ignores late %s response after disconnect', async (operation) => {
    const pending = deferred();
    if (operation === 'check') transport.check.mockReturnValue(pending.promise);
    const { result } = renderHook(() => useConnectionReadiness(options));
    let action: Promise<void> | undefined;
    if (operation === 'start') {
      await waitFor(() => expect(result.current.phase).toBe('disconnected'));
      transport.start.mockReturnValue(pending.promise);
      act(() => { action = result.current.connect(); });
    }
    await waitFor(() => expect(transport[operation]).toHaveBeenCalled());
    emit('connection/status', { ...options, status: 'DISCONNECTED' });
    if (operation === 'start') {
      emit('connection/status', { ...options, status: 'CONNECTED' });
      expect(result.current.phase).toBe('disconnected');
    }
    await act(async () => {
      pending.resolve(status('CONNECTED'));
      await action;
    });
    expect(result.current.phase).toBe('disconnected');
  });

  it('isolates full slash-containing connection and plugin IDs', async () => {
    transport.check.mockImplementation((pluginID: string, connectionID: string) =>
      Promise.resolve(status(pluginID === 'a' && connectionID === 'b/c' ? 'CONNECTED' : 'DISCONNECTED')));
    const first = renderHook(() => useConnectionReadiness({ pluginID: 'a', connectionID: 'b/c' }));
    const second = renderHook(() => useConnectionReadiness({ pluginID: 'a/b', connectionID: 'c' }));
    await waitFor(() => expect(first.result.current.phase).toBe('connected'));
    await waitFor(() => expect(second.result.current.phase).toBe('disconnected'));
    emit('connection/status', { pluginID: 'a/b', connectionID: 'c', status: 'FORBIDDEN' });
    expect(first.result.current.phase).toBe('connected');
    expect(second.result.current.phase).toBe('forbidden');
    expect(transport.check).toHaveBeenCalledWith('a', 'b/c');
  });

  it('checks new IDs before allowing access rather than retaining previous route state', async () => {
    transport.check.mockResolvedValueOnce(status('CONNECTED'));
    const { result, rerender } = renderHook(({ connectionID }) => useConnectionReadiness({ ...options, connectionID }), {
      initialProps: { connectionID: 'first' },
    });
    await waitFor(() => expect(result.current.phase).toBe('connected'));
    const next = deferred();
    transport.check.mockReturnValue(next.promise);
    rerender({ connectionID: 'second/opaque/id' });
    expect(result.current.phase).toBe('checking');
    await act(async () => next.resolve(status('DISCONNECTED')));
    expect(result.current.phase).toBe('disconnected');
  });

  it('asks nothing for a remount within READINESS_FRESH_MS of the last answer, and keeps connected and the generation', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    transport.check.mockResolvedValueOnce(status('CONNECTED'));
    const first = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => expect(first.result.current.phase).toBe('connected'));
    const generation = getConnectionReadinessGeneration(options.pluginID, options.connectionID);
    first.unmount();
    act(() => { vi.advanceTimersByTime(READINESS_FRESH_MS - 1_000); });
    const second = renderHook(() => useConnectionReadiness(options));
    expect(second.result.current.phase).toBe('connected');
    await act(async () => {});
    expect(transport.check).toHaveBeenCalledTimes(1);
    expect(second.result.current.phase).toBe('connected');
    expect(getConnectionReadinessGeneration(options.pluginID, options.connectionID)).toBe(generation);
  });

  it('keeps connected and the generation for a remount later in the linger, and checks once in the background without showing `checking`', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    transport.check.mockResolvedValueOnce(status('CONNECTED'));
    const first = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => expect(first.result.current.phase).toBe('connected'));
    const generation = getConnectionReadinessGeneration(options.pluginID, options.connectionID);
    first.unmount();
    act(() => { vi.advanceTimersByTime(READINESS_LINGER_MS - 1_000); });
    const pending = deferred();
    transport.check.mockReturnValue(pending.promise);
    const phases: string[] = [];
    const second = renderHook(() => {
      const readiness = useConnectionReadiness(options);
      phases.push(readiness.phase);
      return readiness;
    });
    await waitFor(() => expect(transport.check).toHaveBeenCalledTimes(2));
    await act(async () => pending.resolve(status('CONNECTED')));
    expect(second.result.current.phase).toBe('connected');
    // Every render of the remount, the first one included, showed the connection connected: no `checking` in between.
    expect(new Set(phases)).toEqual(new Set(['connected']));
    expect(getConnectionReadinessGeneration(options.pluginID, options.connectionID)).toBe(generation);
  });

  it('releases listeners once the linger ends, and checks again on remount without trusting stale readiness', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    transport.check.mockResolvedValueOnce(status('CONNECTED'));
    const first = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => expect(first.result.current.phase).toBe('connected'));
    first.unmount();
    act(() => { vi.advanceTimersByTime(READINESS_LINGER_MS); });
    expect([...transport.listeners.values()].every((listeners) => listeners.size === 0)).toBe(true);
    const pending = deferred();
    transport.check.mockReturnValue(pending.promise);
    const second = renderHook(() => useConnectionReadiness(options));
    expect(second.result.current.phase).toBe('checking');
    await waitFor(() => expect(transport.check).toHaveBeenCalledTimes(2));
    await act(async () => pending.resolve(status('DISCONNECTED')));
    expect(second.result.current.phase).toBe('disconnected');
  });

  it('keeps remaining consumers subscribed when one unmounts', async () => {
    const first = renderHook(() => useConnectionReadiness(options));
    const second = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => expect(second.result.current.phase).toBe('disconnected'));
    first.unmount();
    emit('connection/status', { ...options, status: 'CONNECTED' });
    expect(second.result.current.phase).toBe('connected');
    expect(transport.check).toHaveBeenCalledTimes(1);
  });

  it('ignores an abandoned mount check once the linger ended and a fresh mount checks the same ID', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const abandoned = deferred();
    const fresh = deferred();
    transport.check.mockReturnValueOnce(abandoned.promise).mockReturnValueOnce(fresh.promise);
    const first = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => expect(transport.check).toHaveBeenCalledTimes(1));
    first.unmount();
    act(() => { vi.advanceTimersByTime(READINESS_LINGER_MS); });
    const second = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => expect(transport.check).toHaveBeenCalledTimes(2));
    await act(async () => abandoned.resolve(status('CONNECTED')));
    expect(second.result.current.phase).toBe('checking');
    await act(async () => fresh.resolve(status('DISCONNECTED')));
    expect(second.result.current.phase).toBe('disconnected');
  });

  it('keeps invalidated starts blocked through plugin recovery', async () => {
    const start = deferred();
    transport.start.mockReturnValue(start.promise);
    const { result } = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => expect(result.current.phase).toBe('disconnected'));
    let action!: Promise<void>;
    act(() => { action = result.current.connect(); });
    await waitFor(() => expect(transport.start).toHaveBeenCalledTimes(1));
    emit('plugin/crash', { pluginID: options.pluginID });
    emit('plugin/state_change', { pluginID: options.pluginID, to: 'Running' });
    await waitFor(() => expect(result.current.phase).toBe('disconnected'));
    emit('connection/status', { ...options, status: 'CONNECTED' });
    await act(async () => {
      start.resolve(status('CONNECTED'));
      await action;
    });
    expect(result.current.phase).toBe('disconnected');
  });

  it.each(['{\"error\":\"private backend payload\"}', 'Error: private diagnostic\\n    at backend (server.go:42:1)'])('does not expose structured payloads or stack traces', async (error) => {
    transport.check.mockResolvedValue(status('ERROR', { error }));
    const { result } = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => expect(result.current.phase).toBe('error'));
    expect(result.current.message).toBe('The connection operation could not be completed.');
  });

  it.each(['plugin/crash', 'plugin/crash_recovery_failed', 'plugin/state_change'])('invalidates late checks after %s and checks after recovery', async (event) => {
    const pending = deferred();
    transport.check.mockReturnValueOnce(pending.promise);
    const { result } = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => expect(transport.check).toHaveBeenCalledTimes(1));
    emit(event, { pluginID: options.pluginID, error: 'Plugin unavailable', to: 'Stopped', reason: 'Plugin unavailable' });
    await act(async () => pending.resolve(status('CONNECTED')));
    expect(result.current.phase).toBe('error');
    emit('connection/status', { ...options, status: 'CONNECTED' });
    expect(result.current.phase).toBe('error');
    transport.check.mockResolvedValue(status('CONNECTED'));
    emit('plugin/recovered', { pluginID: options.pluginID });
    expect(result.current.phase).toBe('checking');
    await waitFor(() => expect(result.current.phase).toBe('connected'));
    expect(transport.start).not.toHaveBeenCalled();
  });

  it('checks active connections on focus, but not one that nobody observes', async () => {
    const { result, unmount } = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => expect(result.current.phase).toBe('disconnected'));
    transport.check.mockResolvedValue(status('CONNECTED'));
    act(() => window.dispatchEvent(new Event('focus')));
    await waitFor(() => expect(result.current.phase).toBe('connected'));
    expect(transport.check).toHaveBeenCalledTimes(2);
    unmount();
    act(() => window.dispatchEvent(new Event('focus')));
    expect(transport.check).toHaveBeenCalledTimes(2);
  });

  it('does not check disabled consumers and resolves plugin ID from context', async () => {
    const { result, rerender } = renderHook(({ enabled }) => useConnectionReadiness({ connectionID: 'opaque/id', enabled }), {
      initialProps: { enabled: false },
    });
    expect(result.current.phase).toBe('checking');
    expect(transport.check).not.toHaveBeenCalled();
    rerender({ enabled: true });
    await waitFor(() => expect(result.current.phase).toBe('disconnected'));
    expect(transport.check).toHaveBeenCalledWith('context-plugin', 'opaque/id');
  });
});

describe('imperative connection readiness', () => {
  it('checks fresh without auto-starting or unmounting connected consumers', async () => {
    transport.check.mockResolvedValueOnce(status('CONNECTED'));
    const { result } = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => expect(result.current.phase).toBe('connected'));
    const pending = deferred();
    transport.check.mockReturnValue(pending.promise);
    let requirement!: Promise<void>;
    act(() => { requirement = requireConnectionReady(options.pluginID, options.connectionID); });
    expect(result.current.phase).toBe('connected');
    await waitFor(() => expect(transport.check).toHaveBeenCalledTimes(2));
    await act(async () => {
      pending.resolve(status('DISCONNECTED'));
      await expect(requirement).rejects.toThrow('disconnected');
    });
    expect(result.current.phase).toBe('disconnected');
    expect(transport.start).not.toHaveBeenCalled();
  });

  it('deduplicates concurrent loader checks and rejects non-connected outcomes', async () => {
    const pending = deferred();
    transport.check.mockReturnValue(pending.promise);
    const first = requireConnectionReady('plugin', 'opaque/id');
    const second = requireConnectionReady('plugin', 'opaque/id');
    const outcomes = Promise.allSettled([first, second]);
    await waitFor(() => expect(transport.check).toHaveBeenCalledTimes(1));
    pending.resolve(status('FORBIDDEN', { error: 'Access denied' }));
    expect(await outcomes).toEqual([
      { status: 'rejected', reason: new Error('Access denied') },
      { status: 'rejected', reason: new Error('Access denied') },
    ]);
    expect(transport.start).not.toHaveBeenCalled();
  });

  it('withdraws one blocked readiness waiter without cancelling the shared probe', async () => {
    const checked = deferred();
    transport.check.mockReturnValueOnce(checked.promise);
    const origin = new AbortController();
    const withdrawn = new Error('The caller left before dispatch.');
    const operation = vi.fn().mockResolvedValue('remaining work');
    const leaving = withConnectionReady('plugin', 'opaque/id', operation, { signal: origin.signal });
    const staying = withConnectionReady('plugin', 'opaque/id', operation);
    origin.abort(withdrawn);

    await expect(leaving).rejects.toBe(withdrawn);
    expect(operation).not.toHaveBeenCalled();
    checked.resolve(status('CONNECTED'));
    await expect(staying).resolves.toBe('remaining work');
    expect(operation).toHaveBeenCalledOnce();
    expect(transport.check).toHaveBeenCalledOnce();
  });

  it.each(['connection/status', 'plugin/crash'])('rejects detached I/O invalidated by %s while retaining event listeners', async (event) => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    transport.check.mockResolvedValue(status('CONNECTED'));
    const pending = deferred<string>();
    const operation = vi.fn(() => pending.promise);
    const task = withConnectionReady('plugin', 'opaque/id', operation);
    const outcome = expect(task).rejects.toThrow('changed while the operation was in progress');
    await waitFor(() => expect(operation).toHaveBeenCalledTimes(1));
    expect(transport.listeners.get(event)?.size).toBe(1);
    emit(event, { pluginID: 'plugin', connectionID: 'opaque/id', status: 'DISCONNECTED' });
    pending.resolve('stale data');
    await outcome;
    expect(transport.check).toHaveBeenCalledTimes(1);
    // The connection lingers after its last operation, and with it the listeners, until the linger ends.
    act(() => { vi.advanceTimersByTime(READINESS_LINGER_MS); });
    expect([...transport.listeners.values()].every((listeners) => listeners.size === 0)).toBe(true);
  });

  it('does not invalidate retained I/O when another fresh check remains connected', async () => {
    transport.check.mockResolvedValue(status('CONNECTED'));
    const pending = deferred<string>();
    const operation = vi.fn(() => pending.promise);
    const task = withConnectionReady('plugin', 'opaque/id', operation);
    await waitFor(() => expect(operation).toHaveBeenCalledTimes(1));
    const generation = getConnectionReadinessGeneration('plugin', 'opaque/id');
    await requireConnectionReady('plugin', 'opaque/id');
    expect(transport.check).toHaveBeenCalledTimes(2);
    expect(isConnectionReadinessCurrent('plugin', 'opaque/id', generation)).toBe(true);
    pending.resolve('fresh data');
    await expect(task).resolves.toBe('fresh data');
  });

  it('rejects without running I/O when the fresh check is not connected', async () => {
    const operation = vi.fn().mockResolvedValue('unused');
    await expect(withConnectionReady('plugin', 'opaque/id', operation)).rejects.toThrow('disconnected');
    expect(operation).not.toHaveBeenCalled();
    expect(transport.start).not.toHaveBeenCalled();
  });

  it('does not turn resource-level authorization errors into connection failures', async () => {
    transport.check.mockResolvedValue(status('CONNECTED'));
    const { result } = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => expect(result.current.phase).toBe('connected'));
    const denied = new Error('This resource is forbidden');
    await act(async () => {
      await expect(withConnectionReady(options.pluginID, options.connectionID, () => Promise.reject(denied))).rejects.toBe(denied);
    });
    expect(result.current.phase).toBe('connected');
  });

  it('shares external starts and stops with mounted readiness consumers', async () => {
    const { result } = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => expect(result.current.phase).toBe('disconnected'));
    await act(async () => startConnectionWithReadiness(options.pluginID, options.connectionID));
    expect(result.current.phase).toBe('connected');
    await act(async () => stopConnectionWithReadiness(options.pluginID, options.connectionID));
    expect(result.current.phase).toBe('disconnected');
  });

  it('keeps checks, starts, and I/O blocked until a pending stop settles', async () => {
    transport.check.mockResolvedValue(status('CONNECTED'));
    const pending = deferred<{ id: string }>();
    transport.stop.mockReturnValue(pending.promise);
    const { result } = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => expect(result.current.phase).toBe('connected'));
    let stopped!: Promise<{ id: string }>;
    act(() => {
      stopped = stopConnectionWithReadiness(options.pluginID, options.connectionID);
    });
    expect(result.current.phase).toBe('disconnected');
    const checks = transport.check.mock.calls.length;
    const operation = vi.fn().mockResolvedValue('forbidden during shutdown');
    await act(async () => {
      window.dispatchEvent(new Event('focus'));
      await result.current.retry();
      await result.current.connect();
      await expect(requireConnectionReady(options.pluginID, options.connectionID)).rejects.toThrow(/Disconnecting/);
      await expect(withConnectionReady(options.pluginID, options.connectionID, operation)).rejects.toThrow(/Disconnecting/);
    });
    emit('connection/status', { ...options, status: 'CONNECTED' });
    expect(result.current.phase).toBe('disconnected');
    expect(transport.check).toHaveBeenCalledTimes(checks);
    expect(transport.start).not.toHaveBeenCalled();
    expect(operation).not.toHaveBeenCalled();
    expect(transport.stop).toHaveBeenCalledOnce();
    const sameStop = stopConnectionWithReadiness(options.pluginID, options.connectionID);
    expect(sameStop).toBe(stopped);
    await act(async () => {
      pending.resolve({ id: 'cluster' });
      await stopped;
    });
    expect(result.current.phase).toBe('disconnected');
    await act(async () => requireConnectionReady(options.pluginID, options.connectionID));
    expect(result.current.phase).toBe('connected');
  });

  it('releases a failed stop without allowing a late connected event during shutdown', async () => {
    transport.check.mockResolvedValue(status('CONNECTED'));
    const pending = deferred<{ id: string }>();
    transport.stop.mockReturnValue(pending.promise);
    const { result } = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => expect(result.current.phase).toBe('connected'));
    let stopped!: Promise<{ id: string }>;
    act(() => {
      stopped = stopConnectionWithReadiness(options.pluginID, options.connectionID);
    });
    const failure = expect(stopped).rejects.toThrow('Stop failed');
    emit('connection/status', { ...options, status: 'CONNECTED' });
    expect(result.current.phase).toBe('disconnected');
    await act(async () => {
      pending.reject(new Error('Stop failed'));
      await failure;
    });
    expect(result.current.phase).toBe('error');
    await act(async () => result.current.retry());
    expect(result.current.phase).toBe('connected');
  });
});

// A start that fails with an error is told twice: by its own rejection and by the host's FAILED `connection/status` event, which carries the
// same public error. Whichever is heard first, the phase and the message are what the rejection alone gives: the class of the failure and its sentence.
describe('a start that fails with an error', () => {
  const failures = [
    { code: 'UNAUTHORIZED', status: 401, type: 'omniview:resource/unauthorized', title: 'Authentication required', detail: 'The provider requires authentication.', phase: 'unauthorized' },
    { code: 'FORBIDDEN', status: 403, type: 'omniview:resource/forbidden', title: 'Access denied', detail: 'The operation is not permitted.', phase: 'forbidden' },
    { code: 'NOT_FOUND', status: 404, type: 'omniview:resource/not-found', title: 'Not found', detail: 'The requested resource was not found.', phase: 'not-found' },
  ] as const;
  type Failure = (typeof failures)[number];
  // The error as the host builds it (`apperror.ForResource`). The event carries it as a field. The rejection carries the same error twice, as the host's answer to a failed call does
  // (HTTP 422, read on the real host: `{ message: <the JSON of the error>, cause: <the error>, kind: 'RuntimeError' }`).
  const envelope = (failure: Failure) => ({ type: failure.type, title: failure.title, status: failure.status, detail: failure.detail, code: failure.code, requestId: 'request-1', recovery: 'none' });
  const rejection = (failure: Failure) => Object.assign(new Error(JSON.stringify(envelope(failure))), { cause: envelope(failure), kind: 'RuntimeError' });
  const failedEvent = (error: unknown) => ({ ...options, status: 'FAILED', name: 'Cluster', error });
  const shown = (result: { current: { phase: string; message?: string | undefined } }) => ({ phase: result.current.phase, message: result.current.message });

  /** A window whose connection is starting: `reject` is the host answering that start with an error. */
  async function starting() {
    const start = deferred();
    transport.start.mockReturnValue(start.promise);
    const hook = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => expect(hook.result.current.phase).toBe('disconnected'));
    let action!: Promise<void>;
    act(() => { action = hook.result.current.connect(); });
    await waitFor(() => expect(transport.start).toHaveBeenCalledTimes(1));
    return {
      result: hook.result,
      reject: (error: unknown) => act(async () => {
        start.reject(error);
        await action;
      }),
    };
  }

  describe.each(failures)('of the class $code', (failure) => {
    const expected = { phase: failure.phase, message: connectionSentence(failure.detail) };

    it('is its class and its sentence when only the rejection is heard', async () => {
      const { result, reject } = await starting();
      await reject(rejection(failure));
      expect(shown(result)).toEqual(expected);
    });

    it('is its class and its sentence when the event is heard before the rejection', async () => {
      const { result, reject } = await starting();
      emit('connection/status', failedEvent(envelope(failure)));
      await reject(rejection(failure));
      expect(shown(result)).toEqual(expected);
    });

    it('is its class and its sentence when the event is heard after the rejection', async () => {
      const { result, reject } = await starting();
      await reject(rejection(failure));
      emit('connection/status', failedEvent(envelope(failure)));
      expect(shown(result)).toEqual(expected);
    });

    it('is its class and its sentence for a window that was only checking when the host started it', async () => {
      const check = deferred();
      transport.check.mockReturnValue(check.promise);
      const { result } = renderHook(() => useConnectionReadiness(options));
      await waitFor(() => expect(transport.check).toHaveBeenCalledTimes(1));
      emit('connection/status', failedEvent(envelope(failure)));
      await act(async () => check.resolve(status('DISCONNECTED')));
      expect(shown(result)).toEqual(expected);
    });
  });

  it.each([
    ['a stack trace', 'Error: private diagnostic\n    at backend (server.go:42:1)'],
    ['a payload', '{"error":"private backend payload"}'],
    ['a number', 42],
    ['an object that is not the host\'s error', { message: 'private diagnostic', path: '/Users/someone/.kube/config' }],
  ])('shows nothing of an event error that is %s', async (_name, error) => {
    const { result, reject } = await starting();
    emit('connection/status', failedEvent(error));
    await reject(rejection(failures[0]));
    expect(shown(result)).toEqual({ phase: 'error', message: 'No reason was given.' });
  });
});

describe('recovery of a page that saw the server fail', () => {
  const refused = status('ERROR', { error: 'Connection Refused', details: 'The connection was refused.' });

  it.each([
    ['the window was focused', async () => { act(() => { window.dispatchEvent(new Event('focus')); }); }],
    ['Retry was pressed', async (result: { current: { retry: () => Promise<void> } }) => { await act(async () => { await result.current.retry(); }); }],
  ])('shows the connection connected again when the host says it answers, whichever way %s and saw the failure first', async (_name, saw) => {
    transport.check.mockResolvedValue(status('CONNECTED'));
    const { result } = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => expect(result.current.phase).toBe('connected'));

    transport.check.mockResolvedValue(refused);
    await saw(result);
    await waitFor(() => expect(result.current.phase).toBe('error'));

    emit('connection/status', { pluginID: 'kubernetes', connectionID: 'cluster', status: 'CONNECTED' });
    expect(result.current.phase).toBe('connected');
    expect(result.current.message).toBeUndefined();
  });

  it('shows what the host found when it says the connection stopped answering, with its line', async () => {
    transport.check.mockResolvedValue(status('CONNECTED'));
    const { result } = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => expect(result.current.phase).toBe('connected'));

    emit('connection/status', {
      pluginID: 'kubernetes', connectionID: 'cluster', status: 'FAILED',
      error: { type: 'omniview:connection/failed', title: 'Source unavailable', status: 503, detail: 'The source is unavailable.', code: 'UNAVAILABLE', recovery: 'reconnect' },
    });
    expect(result.current).toMatchObject({ phase: 'error', message: 'The server did not answer.' });
  });
});

describe('a page that connects what it finds stopped, when its connection is dropped and returns', () => {
  it('tries nothing while the connection is gone, and connects once per return', async () => {
    const told = async (value: string) => {
      emit('connection/status', { pluginID: 'kubernetes', connectionID: 'cluster', status: value });
      await act(async () => Promise.resolve());
    };
    const phases: string[] = [];
    transport.check.mockResolvedValue(status('CONNECTED'));
    renderHook(() => {
      const { phase, connect } = useConnectionReadiness(options);
      if (phases[phases.length - 1] !== phase) phases.push(phase);
      useEffect(() => { if (phase === 'disconnected') void connect(); }, [phase, connect]);
    });
    await waitFor(() => { expect(phases).toContain('connected'); });
    phases.splice(0, phases.length - 1);

    await told('NOT_FOUND');
    await told('NOT_FOUND');
    expect(transport.start).not.toHaveBeenCalled();
    expect(phases).toEqual(['connected', 'not-found']);

    await told('DISCONNECTED');
    await waitFor(() => { expect(phases[phases.length - 1]).toBe('connected'); });
    expect(transport.start).toHaveBeenCalledTimes(1);
    expect(phases).toEqual(['connected', 'not-found', 'disconnected', 'connecting', 'connected']);

    // A return whose start fails is not asked for again.
    transport.start.mockReset().mockRejectedValue(new Error('refused'));
    await told('NOT_FOUND');
    await told('DISCONNECTED');
    await waitFor(() => { expect(phases[phases.length - 1]).toBe('error'); });
    expect(transport.start).toHaveBeenCalledTimes(1);
  });
});

// Two windows of one connection whose login waits in a browser: one shows its pages, the other was opened meanwhile. The host tells only its list.
describe('a login that is not done', () => {
  const told = (name: string, data: unknown) => {
    act(() => {
      for (const listener of transport.listeners.get(name) ?? []) listener({ data });
    });
  };
  const focus = async () => {
    await act(async () => {
      window.dispatchEvent(new Event('focus'));
    });
  };

  it('leaves a window that shows its pages as it is, also when it gets the focus', async () => {
    transport.check.mockResolvedValue(status('CONNECTED'));
    const { result } = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => { expect(result.current.phase).toBe('connected'); });
    const shown = getConnectionReadinessGeneration('kubernetes', 'cluster');
    const before = transport.check.mock.calls.length;
    transport.check.mockResolvedValue(status('PENDING'));
    await focus();
    await waitFor(() => { expect(transport.check.mock.calls.length).toBeGreaterThan(before); });
    transport.check.mockResolvedValue(status('CONNECTED'));
    told('kubernetes/connection/sync', [[]]);
    expect(result.current.phase).toBe('connected');
    expect(getConnectionReadinessGeneration('kubernetes', 'cluster')).toBe(shown);
  });

  it.each([['done', 'CONNECTED', 'connected'], ['refused', 'UNAUTHORIZED', 'unauthorized'], ['given up', 'DISCONNECTED', 'disconnected']])('tells a window that has nothing to show when it is %s', async (_, end, phase) => {
    transport.check.mockResolvedValue(status('PENDING'));
    const { result } = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => { expect(result.current.phase).toBe('connecting'); });
    await focus();
    await waitFor(() => { expect(result.current.phase).toBe('connecting'); });
    transport.check.mockResolvedValue(status(end));
    told('kubernetes/connection/sync', [[]]);
    await waitFor(() => { expect(result.current.phase).toBe(phase); });
    const asked = transport.check.mock.calls.length;
    told('kubernetes/connection/sync', [[]]);
    expect(transport.check.mock.calls.length).toBe(asked);
  });
});

it('says that its start was cancelled, also where another window cancelled it', async () => {
  transport.check.mockResolvedValue(status('UNAUTHORIZED'));
  const { result } = renderHook(() => useConnectionReadiness(options));
  await waitFor(() => { expect(result.current.phase).toBe('unauthorized'); });
  const start = deferred();
  transport.start.mockReturnValue(start.promise);
  act(() => { void result.current.connect(); });
  await waitFor(() => { expect(result.current.phase).toBe('connecting'); });
  await act(async () => { start.reject({ type: 'omniview:cancelled', title: 'Cancelled', status: 499, detail: 'The operation was cancelled.', code: 'CANCELLED' }); });
  expect(result.current).toMatchObject({ phase: 'error', message: 'Connecting was cancelled.' });
});

// A person starts over: the host ends the start that this page waits for, and begins another. Its word of that one can come before the page's own start is rejected, after it, or while the page asks how the connection stands.
describe('a start that was ended for another one', () => {
  const cancelled = { type: 'omniview:cancelled', title: 'Cancelled', status: 499, detail: 'The operation was cancelled.', code: 'CANCELLED' };
  const begins = () => { emit('connection/status', { pluginID: 'kubernetes', connectionID: 'cluster', status: 'PENDING', name: 'Cluster' }); };

  it.each(['before', 'during the question', 'after'] as const)('is told as a connection that connects, where the host says so %s', async (when) => {
    const seen = new Set<string | undefined>();
    const { result } = renderHook(() => {
      const readiness = useConnectionReadiness(options);
      seen.add(readiness.message);
      return readiness;
    });
    await waitFor(() => { expect(result.current.phase).toBe('disconnected'); });
    const start = deferred();
    transport.start.mockReturnValue(start.promise);
    act(() => { void result.current.connect(); });
    await waitFor(() => { expect(transport.start).toHaveBeenCalledOnce(); });
    const asked = deferred();
    transport.check.mockReset().mockReturnValue(asked.promise);
    if (when === 'before') begins();
    await act(async () => { start.reject(cancelled); });
    if (when === 'during the question') begins();
    // The new start is not there yet where its word comes later.
    await act(async () => { asked.resolve(status(when === 'before' ? 'PENDING' : 'DISCONNECTED')); });
    if (when === 'after') begins();
    expect(result.current.phase).toBe('connecting');
    if (when !== 'after') expect(seen).not.toContain('Connecting was cancelled.');
    expect(transport.start).toHaveBeenCalledOnce();
    transport.check.mockReset().mockResolvedValue(status('CONNECTED'));
    emit('connection/status', { pluginID: 'kubernetes', connectionID: 'cluster', status: 'CONNECTED', name: 'Cluster' });
    await waitFor(() => { expect(result.current.phase).toBe('connected'); });
  });

  it.each([['is stopped', async () => Promise.resolve(status('DISCONNECTED'))], ['does not answer', async () => Promise.reject(new Error('x'))]])('says that it was cancelled where no other runs and the connection %s', async (_, answer) => {
    const { result } = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => { expect(result.current.phase).toBe('disconnected'); });
    transport.start.mockRejectedValue(cancelled);
    transport.check.mockReset().mockImplementation(answer);
    await act(async () => result.current.connect());
    expect(result.current).toMatchObject({ phase: 'error', message: 'Connecting was cancelled.' });
    expect(transport.check).toHaveBeenCalledOnce();
  });
});
