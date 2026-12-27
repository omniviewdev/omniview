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
vi.mock('../bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper', () => ({
  CheckConnection: transport.check,
  StartConnection: transport.start,
  StopConnection: transport.stop,
}));
import { useConnectionReadiness } from '../hooks/connection/useConnectionReadiness';
import { getConnectionReadinessGeneration, requireConnectionReady, withConnectionReady, resetConnectionReadinessForTests } from './connectionReadiness';

const options = { pluginID: 'kubernetes', connectionID: 'cluster' };
const answer = (value: string) => ({ status: value, connection: { id: 'cluster', name: 'dead-east' }, error: '', details: '' });
const unavailable = { type: 'omniview:resource/unavailable', title: 'Source unavailable', status: 503, detail: 'The source is unavailable.', code: 'UNAVAILABLE' };
const timedOut = { type: 'omniview:resource/timeout', title: 'Timed out', status: 408, detail: 'TLS handshake timed out.', code: 'TIMEOUT' };
const connectionRefused = { ...unavailable, detail: 'Connection refused.', recovery: 'reconnect' };
const unknownHost = { ...unavailable, detail: 'Host lookup failed.', recovery: 'reconnect' };
const certificate = { type: 'omniview:connection/failed', title: 'Certificate error', status: 502, detail: 'The server\'s certificate is not trusted.', code: 'CERTIFICATE_ERROR' };
const lost = (since: Date) => ({ pluginID: 'kubernetes', connectionID: 'cluster', status: 'FAILED', error: unavailable, since: since.toISOString() });
function emit(data: unknown) {
  act(() => {
    for (const listener of transport.listeners.get('connection/status') ?? []) listener({ data });
  });
}

async function connectedPage() {
  const page = renderHook(() => useConnectionReadiness(options));
  await waitFor(() => expect(page.result.current.phase).toBe('connected'));
  return page;
}

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  vi.setSystemTime(new Date(2026, 11, 7, 15, 0));
  transport.check.mockReset().mockResolvedValue(answer('CONNECTED'));
});
afterEach(() => {
  cleanup();
  resetConnectionReadinessForTests();
  vi.useRealTimers();
});

describe('a connection whose server stops answering', () => {
  it.each([['a refused port', connectionRefused], ['an unknown host', unknownHost]])('keeps the words of a start that failed for a known reason: %s', async (_name, error) => {
    const { result } = await connectedPage();

    emit({ pluginID: 'kubernetes', connectionID: 'cluster', status: 'FAILED', error });
    expect(result.current.message).toBe(error.detail);

    transport.check.mockRejectedValue(error);
    await act(() => result.current.retry());
    expect(result.current.message).toBe(error.detail);
  });

  it('says of a start that got no answer which connection does not answer, and what was seen of it', async () => {
    const { result } = await connectedPage();

    emit({ pluginID: 'kubernetes', connectionID: 'cluster', status: 'FAILED', error: timedOut });

    expect(result.current.message).toBe('dead-east does not answer. TLS handshake timed out.');
  });

  it('says which one and since when once it went silent, and goes on saying it when a check of this page fails too', async () => {
    const { result } = await connectedPage();

    emit(lost(new Date(2026, 11, 7, 14, 5)));
    expect(result.current.message).toBe('dead-east does not answer since 14:05.');

    transport.check.mockRejectedValue(connectionRefused);
    await act(() => result.current.retry());
    expect(result.current.message).toBe('dead-east does not answer since 14:05. Connection refused.');

    transport.check.mockResolvedValue({ ...answer('TIMEOUT'), error: 'dead-east does not answer.' });
    await act(() => result.current.retry());
    expect(result.current.message).toBe('dead-east does not answer since 14:05.');
  });

  it('ends nothing of a page that was connected: the same connection goes on, with its sentence, and goes on again when the server answers', async () => {
    const { result } = await connectedPage();
    const generation = getConnectionReadinessGeneration(options.pluginID, options.connectionID);

    emit(lost(new Date(2026, 11, 7, 14, 5)));
    expect(result.current).toMatchObject({ phase: 'connected', message: 'dead-east does not answer since 14:05.' });
    transport.check.mockRejectedValue(connectionRefused);
    await act(() => result.current.retry());
    expect(result.current.phase).toBe('connected');
    expect(getConnectionReadinessGeneration(options.pluginID, options.connectionID)).toBe(generation);

    emit({ pluginID: 'kubernetes', connectionID: 'cluster', status: 'CONNECTED' });
    expect(result.current).toMatchObject({ phase: 'connected', message: undefined });
    expect(getConnectionReadinessGeneration(options.pluginID, options.connectionID)).toBe(generation);
  });

  it('sends nothing to a server that does not answer', async () => {
    await connectedPage();
    emit(lost(new Date(2026, 11, 7, 14, 5)));
    transport.check.mockRejectedValue(connectionRefused);

    await expect(requireConnectionReady(options.pluginID, options.connectionID)).rejects.toThrow('dead-east does not answer since 14:05.');
  });

  // The window asks on focus, on wake and before an action, and may hear of an outage before the host has found it out.
  it.each([
    ['the check is refused', () => { transport.check.mockRejectedValue(connectionRefused); }],
    ['the check times out', () => { transport.check.mockResolvedValue({ ...answer('TIMEOUT'), error: 'No answer.' }); }],
    ['the check finds no route', () => { transport.check.mockResolvedValue({ ...answer('CONNECTION_ERROR'), error: 'No route.' }); }],
  ])('ends nothing of a connected page when its own check is the first to find no server: %s', async (_name, fails) => {
    const { result } = await connectedPage();
    const generation = getConnectionReadinessGeneration(options.pluginID, options.connectionID);

    fails();
    const asked = transport.check.mock.calls.length;
    await act(async () => { window.dispatchEvent(new Event('focus')); });
    expect(transport.check.mock.calls.length).toBeGreaterThan(asked);
    // The host may say so later, or never.
    expect(result.current.phase).toBe('connected');
    await expect(requireConnectionReady(options.pluginID, options.connectionID)).rejects.toThrow();
    emit(lost(new Date(2026, 11, 7, 14, 5)));
    expect(result.current.phase).toBe('connected');
    expect(getConnectionReadinessGeneration(options.pluginID, options.connectionID)).toBe(generation);

    transport.check.mockResolvedValue(answer('CONNECTED'));
    await act(async () => { window.dispatchEvent(new Event('focus')); });
    expect(result.current).toMatchObject({ phase: 'connected', message: undefined });
    await expect(requireConnectionReady(options.pluginID, options.connectionID)).resolves.toBeUndefined();
  });

  it('does not tell what it sent before the silence to be sent again: the answer it got is the answer', async () => {
    await connectedPage();

    await expect(withConnectionReady(options.pluginID, options.connectionID, async () => {
      emit(lost(new Date(2026, 11, 7, 14, 5)));
      return 'deleted';
    })).resolves.toBe('deleted');
  });

  it('has nothing to hold for a page that never read, and holds nothing once the server answered that the person may not', async () => {
    transport.check.mockResolvedValue(answer('DISCONNECTED'));
    const { result } = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => expect(result.current.phase).toBe('disconnected'));
    emit(lost(new Date(2026, 11, 7, 14, 5)));
    expect(result.current.phase).toBe('error');

    emit({ pluginID: 'kubernetes', connectionID: 'cluster', status: 'CONNECTED' });
    const generation = getConnectionReadinessGeneration(options.pluginID, options.connectionID);
    emit({ pluginID: 'kubernetes', connectionID: 'cluster', status: 'FORBIDDEN' });
    expect(result.current.phase).toBe('forbidden');
    expect(getConnectionReadinessGeneration(options.pluginID, options.connectionID)).not.toBe(generation);
  });

  it('gives the date of a time that is not today', async () => {
    const { result } = await connectedPage();

    emit(lost(new Date(2026, 11, 6, 23, 50)));

    expect(result.current.message).toBe('dead-east does not answer since Dec 6, 23:50.');
  });

  it('forgets the time once the server answered', async () => {
    const { result } = await connectedPage();
    emit(lost(new Date(2026, 11, 7, 14, 5)));
    emit({ pluginID: 'kubernetes', connectionID: 'cluster', status: 'CONNECTED' });

    transport.check.mockRejectedValue(timedOut);
    await act(() => result.current.retry());

    expect(result.current.message).toBe('dead-east does not answer. TLS handshake timed out.');
  });

  it('says nothing of silence where the server answered: an error of its own, at a check of this page or as what the host found', async () => {
    const { result } = await connectedPage();
    emit(lost(new Date(2026, 11, 7, 14, 5)));

    transport.check.mockResolvedValue({ ...answer('ERROR'), error: 'The server answered with status 500.' });
    await act(() => result.current.retry());
    expect(result.current.message).toBe('The server answered with status 500.');

    const failing = { type: 'omniview:resource/provider', title: 'Provider operation failed', status: 502, detail: 'The provider could not complete the operation.', code: 'PROVIDER_ERROR' };
    emit({ ...lost(new Date(2026, 11, 7, 14, 5)), error: failing });
    expect(result.current.message).toBe(failing.detail);
    transport.check.mockRejectedValue(failing);
    await act(() => result.current.retry());
    expect(result.current.message).toBe(failing.detail);
  });

  it('leaves the words of a refused certificate alone', async () => {
    const { result } = await connectedPage();
    emit(lost(new Date(2026, 11, 7, 14, 5)));

    transport.check.mockRejectedValue(certificate);
    await act(() => result.current.retry());

    expect(result.current.message).toBe('The server\'s certificate is not trusted.');
  });
});

describe('a start that the host tells', () => {
  const told = (status: string) => ({ pluginID: 'kubernetes', connectionID: 'cluster', status });
  const list = () => act(async () => { for (const listener of transport.listeners.get('kubernetes/connection/sync') ?? []) listener({ data: [] }); });

  it('is shown by a page of a connection that was disconnected, until the host says how it ended', async () => {
    const { result } = await connectedPage();
    emit(told('DISCONNECTED'));
    expect(result.current.phase).toBe('disconnected');

    emit(told('PENDING'));
    expect(result.current.phase).toBe('connecting');

    // It was taken back, which no status tells.
    transport.check.mockResolvedValue(answer('DISCONNECTED'));
    await list();
    await waitFor(() => expect(result.current.phase).toBe('disconnected'));
  });

  it('leaves the start of this window to its own answer', async () => {
    const { result } = await connectedPage();
    emit(told('DISCONNECTED'));
    let fail!: (reason: unknown) => void;
    transport.start.mockReturnValue(new Promise((_, reject) => { fail = reject; }));
    let started!: Promise<unknown>;
    act(() => { started = result.current.connect().catch(() => undefined); });
    await waitFor(() => expect(transport.start).toHaveBeenCalled());

    emit(told('PENDING'));
    await act(async () => { fail(certificate); await started; });
    expect(result.current.phase).toBe('error');
    expect(result.current.message).toBe(certificate.detail);
  });

  it('ends what a silent connection still showed, and leaves the start of this window its answer', async () => {
    const { result } = await connectedPage();
    emit(lost(new Date()));
    expect(result.current.phase).toBe('connected');
    let answered!: (value: unknown) => void;
    transport.start.mockReturnValue(new Promise((resolve) => { answered = resolve; }));
    let started!: Promise<unknown>;
    act(() => { started = result.current.connect(); });
    await waitFor(() => expect(transport.start).toHaveBeenCalled());

    emit(told('PENDING'));
    expect(result.current.phase).toBe('connecting');
    await act(async () => { answered(answer('CONNECTED')); await started; });
    expect(result.current.phase).toBe('connected');
  });
});

it('starts the connection at a press of Retry, where asking again only checks it', async () => {
  transport.check.mockResolvedValue(answer('DISCONNECTED'));
  transport.start.mockReset().mockResolvedValue(answer('CONNECTED'));
  const { result } = renderHook(() => useConnectionReadiness(options));
  await waitFor(() => expect(result.current.phase).toBe('disconnected'));
  await act(() => result.current.retry());
  expect(transport.start).not.toHaveBeenCalled();
  await act(() => result.current.retryByPress!());
  expect(transport.start).toHaveBeenCalledTimes(1);
  expect(result.current.phase).toBe('connected');
});
