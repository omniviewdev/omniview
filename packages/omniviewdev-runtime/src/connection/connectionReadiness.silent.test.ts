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
import { resetConnectionReadinessForTests } from './connectionReadiness';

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
