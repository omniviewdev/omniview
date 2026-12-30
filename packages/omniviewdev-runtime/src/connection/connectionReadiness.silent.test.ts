import { act, cleanup, renderHook, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { useEffect } from 'react';
import type * as WailsRuntime from '@wailsio/runtime';

const transport = vi.hoisted(() => ({
  check: vi.fn(),
  start: vi.fn(),
  connect: vi.fn(),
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
    ConnectConnection: transport.connect,
    StopConnection: transport.stop,
  }),
);
import { useConnectionReadiness } from '../hooks/connection/useConnectionReadiness';
import {
  READINESS_FRESH_MS,
  getConnectionReadinessGeneration,
  requireConnectionReady,
  withConnectionReady,
  resetConnectionReadinessForTests,
} from './connectionReadiness';

const options = { pluginID: 'kubernetes', connectionID: 'cluster' };
const answer = (value: string) => ({
  status: value,
  connection: { id: 'cluster', name: 'dead-east' },
  error: '',
  details: '',
});
const unavailable = {
  type: 'omniview:resource/unavailable',
  title: 'Source unavailable',
  status: 503,
  detail: 'The source is unavailable.',
  code: 'UNAVAILABLE',
};
const timedOut = {
  type: 'omniview:resource/timeout',
  title: 'Timed out',
  status: 408,
  detail: 'TLS handshake timed out.',
  code: 'TIMEOUT',
};
const connectionRefused = { ...unavailable, detail: 'Connection refused.', recovery: 'reconnect' };
const unknownHost = { ...unavailable, detail: 'Host lookup failed.', recovery: 'reconnect' };
const certificate = {
  type: 'omniview:connection/failed',
  title: 'Certificate error',
  status: 502,
  detail: "The server's certificate is not trusted.",
  code: 'CERTIFICATE_ERROR',
};
const lost = (since: Date) => ({
  pluginID: 'kubernetes',
  connectionID: 'cluster',
  status: 'FAILED',
  error: unavailable,
  since: since.toISOString(),
});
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
  // `performance` too: how long a check took is read from it.
  vi.useFakeTimers({
    shouldAdvanceTime: true,
    toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date', 'performance'],
  });
  vi.setSystemTime(new Date(2026, 11, 7, 15, 0));
  transport.check.mockReset().mockResolvedValue(answer('CONNECTED'));
});
afterEach(() => {
  cleanup();
  resetConnectionReadinessForTests();
  vi.useRealTimers();
});

describe('a connection whose server stops answering', () => {
  it.each([
    ['a refused port', connectionRefused],
    ['an unknown host', unknownHost],
  ])('keeps the words of a start that failed for a known reason: %s', async (_name, error) => {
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

  it('keeps what a timeout says beside that nobody answered', async () => {
    const { result } = await connectedPage();
    const said = (detail: string) => {
      emit({
        pluginID: 'kubernetes',
        connectionID: 'cluster',
        status: 'FAILED',
        error: { ...timedOut, detail },
      });
      return result.current.message;
    };

    expect(said('The proxy took too long to answer. Check the proxy settings.')).toBe(
      'dead-east does not answer. The proxy took too long to answer. Check the proxy settings.',
    );
    expect(said('The server took too long to answer.')).toBe('dead-east does not answer.');
    expect(said('The server did not answer in time.')).toBe('dead-east does not answer.');
    expect(said('east.example.com does not answer.')).toBe('dead-east does not answer.');
  });

  it('says which one and since when once it went silent, and goes on saying it when a check of this page fails too', async () => {
    const { result } = await connectedPage();

    emit(lost(new Date(2026, 11, 7, 14, 5)));
    expect(result.current.message).toBe('dead-east does not answer since 2:05 PM.');

    transport.check.mockRejectedValue(connectionRefused);
    await act(() => result.current.retry());
    expect(result.current.message).toBe(
      'dead-east does not answer since 2:05 PM. Connection refused.',
    );

    transport.check.mockResolvedValue({
      ...answer('TIMEOUT'),
      error: 'dead-east does not answer.',
    });
    await act(() => result.current.retry());
    expect(result.current.message).toBe('dead-east does not answer since 2:05 PM.');
  });

  it('ends nothing of a page that was connected: the same connection goes on, with its sentence, and goes on again when the server answers', async () => {
    const { result } = await connectedPage();
    const generation = getConnectionReadinessGeneration(options.pluginID, options.connectionID);

    emit(lost(new Date(2026, 11, 7, 14, 5)));
    expect(result.current).toMatchObject({
      phase: 'connected',
      message: 'dead-east does not answer since 2:05 PM.',
    });
    transport.check.mockRejectedValue(connectionRefused);
    await act(() => result.current.retry());
    expect(result.current.phase).toBe('connected');
    expect(getConnectionReadinessGeneration(options.pluginID, options.connectionID)).toBe(
      generation,
    );

    emit({ pluginID: 'kubernetes', connectionID: 'cluster', status: 'CONNECTED' });
    expect(result.current).toMatchObject({ phase: 'connected', message: undefined });
    expect(getConnectionReadinessGeneration(options.pluginID, options.connectionID)).toBe(
      generation,
    );
  });

  it('sends nothing to a server that does not answer', async () => {
    await connectedPage();
    emit(lost(new Date(2026, 11, 7, 14, 5)));
    transport.check.mockRejectedValue(connectionRefused);

    await expect(requireConnectionReady(options.pluginID, options.connectionID)).rejects.toThrow(
      'dead-east does not answer since 2:05 PM.',
    );
  });

  // The window asks on focus, on wake and before an action, and may hear of an outage before the host has found it out.
  it.each([
    [
      'the check is refused',
      () => {
        transport.check.mockRejectedValue(connectionRefused);
      },
    ],
    [
      'the check times out',
      () => {
        transport.check.mockResolvedValue({ ...answer('TIMEOUT'), error: 'No answer.' });
      },
    ],
    [
      'the check finds no route',
      () => {
        transport.check.mockResolvedValue({ ...answer('CONNECTION_ERROR'), error: 'No route.' });
      },
    ],
  ])(
    'ends nothing of a connected page when its own check is the first to find no server: %s',
    async (_name, fails) => {
      const { result } = await connectedPage();
      const generation = getConnectionReadinessGeneration(options.pluginID, options.connectionID);

      fails();
      const asked = transport.check.mock.calls.length;
      await act(async () => {
        window.dispatchEvent(new Event('focus'));
      });
      expect(transport.check.mock.calls.length).toBeGreaterThan(asked);
      // The host may say so later, or never.
      expect(result.current.phase).toBe('connected');
      await expect(
        requireConnectionReady(options.pluginID, options.connectionID),
      ).rejects.toThrow();
      emit(lost(new Date(2026, 11, 7, 14, 5)));
      expect(result.current.phase).toBe('connected');
      expect(getConnectionReadinessGeneration(options.pluginID, options.connectionID)).toBe(
        generation,
      );

      transport.check.mockResolvedValue(answer('CONNECTED'));
      await act(async () => {
        window.dispatchEvent(new Event('focus'));
      });
      expect(result.current).toMatchObject({ phase: 'connected', message: undefined });
      await expect(
        requireConnectionReady(options.pluginID, options.connectionID),
      ).resolves.toBeUndefined();
    },
  );

  it('does not tell what it sent before the silence to be sent again: the answer it got is the answer', async () => {
    await connectedPage();

    await expect(
      withConnectionReady(options.pluginID, options.connectionID, async () => {
        emit(lost(new Date(2026, 11, 7, 14, 5)));
        return 'deleted';
      }),
    ).resolves.toBe('deleted');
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
    expect(getConnectionReadinessGeneration(options.pluginID, options.connectionID)).not.toBe(
      generation,
    );
  });

  it('gives the date of a time that is not today', async () => {
    const { result } = await connectedPage();

    emit(lost(new Date(2026, 11, 6, 23, 50)));

    expect(result.current.message).toBe('dead-east does not answer since Sun 11:50 PM.');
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

    transport.check.mockResolvedValue({
      ...answer('ERROR'),
      error: 'The server answered with status 500.',
    });
    await act(() => result.current.retry());
    expect(result.current.message).toBe('The server answered with status 500.');

    const failing = {
      type: 'omniview:resource/provider',
      title: 'Provider operation failed',
      status: 502,
      detail: 'The provider could not complete the operation.',
      code: 'PROVIDER_ERROR',
    };
    emit({ ...lost(new Date(2026, 11, 7, 14, 5)), error: failing });
    expect(result.current.message).toBe('No reason was given.');
    transport.check.mockRejectedValue(failing);
    await act(() => result.current.retry());
    expect(result.current.message).toBe('No reason was given.');
  });

  it('leaves the words of a refused certificate alone', async () => {
    const { result } = await connectedPage();
    emit(lost(new Date(2026, 11, 7, 14, 5)));

    transport.check.mockRejectedValue(certificate);
    await act(() => result.current.retry());

    expect(result.current.message).toBe("The server's certificate is not trusted.");
  });
});

describe('a start that the host tells', () => {
  const told = (status: string) => ({ pluginID: 'kubernetes', connectionID: 'cluster', status });
  const list = () =>
    act(async () => {
      for (const listener of transport.listeners.get('kubernetes/connection/sync') ?? [])
        listener({ data: [] });
    });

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
    transport.start.mockReturnValue(
      new Promise((_, reject) => {
        fail = reject;
      }),
    );
    let started!: Promise<unknown>;
    act(() => {
      started = result.current.connect().catch(() => undefined);
    });
    await waitFor(() => expect(transport.start).toHaveBeenCalled());

    emit(told('PENDING'));
    await act(async () => {
      fail(certificate);
      await started;
    });
    expect(result.current.phase).toBe('error');
    expect(result.current.message).toBe(certificate.detail);
  });

  it('ends what a silent connection still showed, and leaves the start of this window its answer', async () => {
    const { result } = await connectedPage();
    emit(lost(new Date()));
    expect(result.current.phase).toBe('connected');
    let answered!: (value: unknown) => void;
    transport.start.mockReturnValue(
      new Promise((resolve) => {
        answered = resolve;
      }),
    );
    let started!: Promise<unknown>;
    act(() => {
      started = result.current.connect();
    });
    await waitFor(() => expect(transport.start).toHaveBeenCalled());

    emit(told('PENDING'));
    expect(result.current.phase).toBe('connecting');
    await act(async () => {
      answered(answer('CONNECTED'));
      await started;
    });
    expect(result.current.phase).toBe('connected');
  });
});

it('starts the connection at a press of Retry, where asking again only checks it', async () => {
  transport.check.mockResolvedValue(answer('DISCONNECTED'));
  transport.start.mockReset();
  transport.connect.mockReset().mockResolvedValue(answer('CONNECTED'));
  const { result } = renderHook(() => useConnectionReadiness(options));
  await waitFor(() => expect(result.current.phase).toBe('disconnected'));
  await act(() => result.current.retry());
  expect(transport.start).not.toHaveBeenCalled();
  await act(() => result.current.retryByPress!());
  expect(transport.start).not.toHaveBeenCalled();
  expect(transport.connect).toHaveBeenCalledTimes(1);
  expect(result.current.phase).toBe('connected');
});

describe('a connection that is asked again while its server does not answer', () => {
  const advance = (ms: number) =>
    act(async () => {
      await vi.advanceTimersByTimeAsync(ms);
    });
  const host = (status: string, more: Record<string, unknown> = {}) =>
    emit({ pluginID: 'kubernetes', connectionID: 'cluster', status, ...more });
  const silenced = async () => {
    const page = await connectedPage();
    transport.check.mockReset().mockResolvedValue(answer('UNAVAILABLE'));
    emit(lost(new Date()));
    return page;
  };
  const shown = (state: 'visible' | 'hidden') => {
    Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => state });
  };
  // No random part, so that each wait ends when its number says.
  beforeEach(() => {
    vi.spyOn(Math, 'random').mockReturnValue(0);
  });
  afterEach(() => {
    vi.mocked(Math.random).mockRestore();
    shown('visible');
  });

  // Each window asks for itself: two windows that show a connection are twice the checks, and the host counts both.
  it('is asked every 5 s for the first 2 minutes of the silence, then every 15 s, and no more once it answers', async () => {
    const { result } = await silenced();
    await advance(4900);
    expect(transport.check).not.toHaveBeenCalled();
    await advance(200);
    expect(transport.check).toHaveBeenCalledTimes(1);
    await advance(115_000);
    const soon = transport.check.mock.calls.length;
    expect(soon).toBeGreaterThanOrEqual(23);
    expect(soon).toBeLessThanOrEqual(24);
    await advance(60_000);
    expect(transport.check.mock.calls.length - soon).toBeLessThanOrEqual(5);
    expect(transport.check.mock.calls.length - soon).toBeGreaterThanOrEqual(3);

    transport.check.mockResolvedValue(answer('CONNECTED'));
    await advance(15_100);
    expect(result.current.phase).toBe('connected');
    expect(result.current.message).toBeUndefined();
    const answered = transport.check.mock.calls.length;
    await advance(120_000);
    expect(transport.check).toHaveBeenCalledTimes(answered);
  });

  it.each([
    ['the sign-in is refused', () => host('UNAUTHORIZED')],
    [
      'the program that signs in failed',
      () =>
        host('FAILED', {
          error: {
            ...unavailable,
            code: 'CREDENTIAL_UNUSABLE',
            title: 'Credential',
            detail: 'The helper failed.',
          },
        }),
    ],
    ['nothing is allowed', () => host('FORBIDDEN')],
  ])(
    'is not asked again by itself once %s, also when a later check gets no answer',
    async (_name, fail) => {
      const page = await silenced();
      fail();
      await advance(600_000);
      expect(transport.check).not.toHaveBeenCalled();
      // A check that runs out of time now may be the program that waits for a person.
      emit(lost(new Date()));
      await advance(600_000);
      expect(transport.check).not.toHaveBeenCalled();
      page.unmount();
    },
  );

  it('is not asked again by itself once a check waits for a login', async () => {
    await silenced();
    transport.check.mockResolvedValue(answer('PENDING'));
    await advance(5100);
    expect(transport.check).toHaveBeenCalledTimes(1);
    await advance(600_000);
    expect(transport.check).toHaveBeenCalledTimes(1);
  });

  it('is not asked while the window is hidden, and at once when the network is back or a page shows it again', async () => {
    const page = await silenced();
    shown('hidden');
    await advance(600_000);
    expect(transport.check).not.toHaveBeenCalled();
    shown('visible');

    await act(async () => {
      window.dispatchEvent(new Event('online'));
      await vi.advanceTimersByTimeAsync(20);
    });
    expect(transport.check).toHaveBeenCalledTimes(1);

    page.unmount();
    await advance(60_000);
    expect(transport.check).toHaveBeenCalledTimes(1);
    renderHook(() => useConnectionReadiness(options));
    await advance(20);
    expect(transport.check).toHaveBeenCalledTimes(2);
  });

  it('holds no connection back for the long wait of another, and asks one shown again at once', async () => {
    const show = (connectionID: string) =>
      renderHook(() => useConnectionReadiness({ pluginID: 'kubernetes', connectionID }));
    show('old');
    const page = show('new');
    await advance(20);
    transport.check.mockReset().mockResolvedValue(answer('UNAVAILABLE'));
    emit({ ...lost(new Date(Date.now() - 600_000)), connectionID: 'old' });
    emit({ ...lost(new Date()), connectionID: 'new' });
    await advance(5100);
    expect(transport.check.mock.calls).toEqual([['kubernetes', 'new']]);

    page.unmount();
    await advance(1000);
    transport.check.mockClear();
    show('new');
    await advance(600);
    expect(transport.check.mock.calls).toEqual([['kubernetes', 'new']]);
  });

  const online = () =>
    act(async () => {
      window.dispatchEvent(new Event('online'));
      await vi.advanceTimersByTimeAsync(20);
    });

  it('is asked at once when the network is back during a wait', async () => {
    await silenced();
    await advance(1000);
    expect(transport.check).not.toHaveBeenCalled();
    await online();
    expect(transport.check).toHaveBeenCalledTimes(1);
  });

  it('asks the first of many at once when the network is back, and the rest half a second apart', async () => {
    const ids = Array.from({ length: 100 }, (_, at) => `c${at}`);
    renderHook(() =>
      ids.map((connectionID) => useConnectionReadiness({ pluginID: 'kubernetes', connectionID })),
    );
    await advance(20);
    transport.check.mockReset().mockResolvedValue(answer('UNAVAILABLE'));
    for (const connectionID of ids) emit({ ...lost(new Date()), connectionID });
    await advance(1000);
    await online();
    expect(transport.check).toHaveBeenCalledTimes(1);
    await advance(1000);
    expect(transport.check).toHaveBeenCalledTimes(3);
  });

  it('waits 15 s after a check that took 5 s or more: it may have run a program that waits for a person', async () => {
    await silenced();
    transport.check.mockImplementation(
      () =>
        new Promise((resolve) => {
          setTimeout(() => {
            resolve(answer('UNAVAILABLE'));
          }, 6000);
        }),
    );
    await advance(11_100);
    expect(transport.check).toHaveBeenCalledTimes(1);
    await advance(14_800);
    expect(transport.check).toHaveBeenCalledTimes(1);
    await advance(300);
    expect(transport.check).toHaveBeenCalledTimes(2);
  });

  it('asks many silent connections one after another, half a second apart', async () => {
    const ids = Array.from({ length: 100 }, (_, at) => `c${at}`);
    renderHook(() =>
      ids.map((connectionID) => useConnectionReadiness({ pluginID: 'kubernetes', connectionID })),
    );
    await advance(20);
    transport.check.mockReset().mockResolvedValue(answer('UNAVAILABLE'));
    for (const connectionID of ids) emit({ ...lost(new Date()), connectionID });
    await advance(5100);
    expect(transport.check).toHaveBeenCalledTimes(1);
    await advance(10_000);
    expect(transport.check).toHaveBeenCalledTimes(21);
  });
});

describe('a failure that is shown while the connection is tried again', () => {
  const failed = {
    pluginID: 'kubernetes',
    connectionID: 'cluster',
    status: 'FAILED',
    error: unavailable,
  };
  /** A page of the plugin starts a connection that it finds stopped. */
  function page() {
    const phases: string[] = [];
    const view = renderHook(() => {
      const readiness = useConnectionReadiness(options);
      const { phase, connect } = readiness;
      if (phases.at(-1) !== phase) phases.push(phase);
      useEffect(() => {
        if (phase === 'disconnected') void connect();
      }, [phase, connect]);
      return readiness;
    });
    return { ...view, phases };
  }
  async function failedPage() {
    transport.check.mockResolvedValue(answer('DISCONNECTED'));
    transport.start.mockReset().mockRejectedValue(unavailable);
    const shown = page();
    await waitFor(() => expect(shown.result.current.phase).toBe('error'));
    shown.phases.splice(0, shown.phases.length, 'error');
    transport.start.mockClear();
    return shown;
  }
  const focus = () =>
    act(async () => {
      window.dispatchEvent(new Event('focus'));
    });

  it('stays when the window gets the focus, and the connection is tried all the same', async () => {
    const { result, phases } = await failedPage();
    // The host decides whether it is time for a try, and answers with the failure that stands where it is not.
    for (let asked = 1; asked <= 3; asked += 1) {
      await focus();
      await waitFor(() => expect(transport.start).toHaveBeenCalledTimes(asked));
      if (asked === 2) emit(failed);
    }
    expect(result.current.phase).toBe('error');
    expect(phases).toEqual(['error']);
    transport.start.mockResolvedValue(answer('CONNECTED'));
    await focus();
    await waitFor(() => expect(result.current.phase).toBe('connected'));
    expect(phases).toEqual(['error', 'connected']);
  });

  it('stays when a page of it is opened again', async () => {
    const shown = await failedPage();
    shown.unmount();
    act(() => {
      vi.advanceTimersByTime(READINESS_FRESH_MS);
    });
    const again = page();
    await waitFor(() => expect(transport.start).toHaveBeenCalledTimes(1));
    await act(async () => {});
    expect(again.phases).toEqual(['error']);
  });

  it('gives way to a press at once, also beside a try', async () => {
    const { result, phases } = await failedPage();
    transport.start.mockReturnValue(new Promise(() => {}));
    await focus();
    await waitFor(() => expect(transport.start).toHaveBeenCalledTimes(1));
    let answered!: (value: unknown) => void;
    transport.connect.mockReturnValue(
      new Promise((resolve) => {
        answered = resolve;
      }),
    );
    act(() => {
      void result.current.retryByPress!();
    });
    expect(result.current.phase).toBe('connecting');
    await waitFor(() => expect(transport.connect).toHaveBeenCalledTimes(1));
    await act(async () => {
      answered(answer('CONNECTED'));
    });
    expect(phases).toEqual(['error', 'connecting', 'connected']);
  });

  it('leaves nothing behind: a server that goes silent after the try is asked again by itself', async () => {
    const { result } = await failedPage();
    transport.start.mockResolvedValue(answer('CONNECTED'));
    await focus();
    await waitFor(() => expect(result.current.phase).toBe('connected'));
    transport.check.mockReset().mockResolvedValue(answer('UNAVAILABLE'));
    emit({ ...failed, since: new Date().toISOString() });
    expect(result.current.phase).toBe('connected');
    await act(async () => {
      await vi.advanceTimersByTimeAsync(60_000);
    });
    expect(transport.check.mock.calls.length).toBeGreaterThan(1);
  });

  it('is not tried again for a window that only reads the connection', async () => {
    transport.check.mockResolvedValue(answer('DISCONNECTED'));
    transport.start.mockReset().mockRejectedValue(unavailable);
    const { result } = renderHook(() => useConnectionReadiness(options));
    await waitFor(() => expect(result.current.phase).toBe('disconnected'));
    emit(failed);
    await focus();
    expect(result.current.phase).toBe('error');
    expect(transport.start).not.toHaveBeenCalled();
  });

  it('stays where the login is refused, and nothing is started', async () => {
    const { result, phases } = await failedPage();
    transport.check.mockResolvedValue(answer('UNAUTHORIZED'));
    await focus();
    await waitFor(() => expect(result.current.phase).toBe('unauthorized'));
    await focus();
    await act(async () => {});
    expect(phases).toEqual(['error', 'unauthorized']);
    expect(transport.start).not.toHaveBeenCalled();
  });
});
