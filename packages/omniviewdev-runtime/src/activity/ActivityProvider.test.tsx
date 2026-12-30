// @vitest-environment jsdom
import { act, cleanup, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ActivityProvider } from './ActivityProvider';
import { useActivities, useNotifications } from './context';
import type {
  ActivityChange,
  ActivityRecord,
  ActivitySnapshot,
  ActivitySubscription,
} from './types';

const native = vi.hoisted(() => ({
  heartbeat: vi.fn(),
  subscribe: vi.fn(),
  attach: vi.fn(),
  unsubscribe: vi.fn(),
  listen: vi.fn(),
  publishMessage: vi.fn(),
  snapshot: vi.fn(),
}));
vi.mock('./client', () => ({ activityClient: native }));
// The page's events socket: a listener is told each time one opens, as the runtime's signal tells it.
const reconnects = vi.hoisted(() => ({ listeners: new Set<() => void>() }));
vi.mock('../eventsReconnect', () => ({
  onEventsReconnect: (listener: () => void) => {
    reconnects.listeners.add(listener);
    return () => reconnects.listeners.delete(listener);
  },
}));

let records: ActivityRecord[];
let revision: number;
let listener: (change: ActivityChange) => void;
let activities: ReturnType<typeof useActivities>;
let notifications: ReturnType<typeof useNotifications>;

function record(id: string, task = false): ActivityRecord {
  return {
    id,
    revision: ++revision,
    source: {},
    kind: task ? 'task' : 'message',
    severity: 'error',
    createdAt: `2026-11-03T00:00:0${revision}Z`,
    updatedAt: '2026-11-03T00:00:00Z',
    presentation: { title: id },
    visibility: { collapsed: false, toastDismissed: false, read: false },
    ...(task ? { task: { state: 'running' as const, cancellation: 'available' as const } } : {}),
  };
}
const publish = (item: ActivityRecord) =>
  act(() => listener({ revision: item.revision, records: [item] }));
/** What the window holds: each record's title, and whether it offers to be cancelled. */
const shown = () => activities.records.map(({ id }) => id);
const cancellation = (id: string) =>
  activities.records.find((item) => item.id === id)?.task?.cancellation;

function Reader() {
  activities = useActivities();
  notifications = useNotifications();
  return <output aria-label="unavailable">{activities.unavailable}</output>;
}
const unavailable = () => screen.getByLabelText('unavailable').textContent;
const mount = () =>
  render(
    <ActivityProvider>
      <Reader />
    </ActivityProvider>,
  );

beforeEach(() => {
  vi.resetAllMocks();
  records = [];
  revision = 0;
  native.heartbeat.mockResolvedValue(undefined);
  native.unsubscribe.mockResolvedValue(undefined);
  native.subscribe.mockImplementation(async () => ({
    id: 'view',
    snapshot: { revision, records: [...records] },
  }));
  native.attach.mockImplementation(async () => ({ revision, records: [...records] }));
  native.listen.mockImplementation((_id, callback) => {
    listener = callback;
    return () => undefined;
  });
  native.snapshot.mockImplementation(async () => ({ revision, records: [...records] }));
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe('what the provider holds', () => {
  it('wakes a reader of only `notify` on no activity update', async () => {
    let renders = 0;
    function Notifier() {
      useNotifications();
      renders++;
      return null;
    }
    render(
      <ActivityProvider>
        <Notifier />
        <Reader />
      </ActivityProvider>,
    );
    await waitFor(() => expect(native.attach).toHaveBeenCalled());
    await act(async () => {});
    const settled = renders;
    publish(record('Work', true));
    expect(shown()).toEqual(['Work']);
    expect(renders).toBe(settled);
  });

  it('holds the record of a notice at once, and answers undefined when the host refused it', async () => {
    native.publishMessage.mockImplementationOnce(async (spec) => ({
      ...record(spec.presentation.title),
      presentation: spec.presentation,
    }));
    mount();
    await waitFor(() => expect(native.attach).toHaveBeenCalled());
    await act(async () => {
      await notifications.notify({
        title: 'Installation failed',
        severity: 'error',
        details: 'compiler error <unsafe>',
      });
    });
    expect(native.publishMessage).toHaveBeenCalledExactlyOnceWith({
      presentation: { title: 'Installation failed', details: 'compiler error <unsafe>' },
      severity: 'error',
    });
    expect(shown()).toEqual(['Installation failed']);

    native.publishMessage.mockRejectedValueOnce(new Error('refused'));
    await expect(
      notifications.notify({ title: 'Another', severity: 'error' }),
    ).resolves.toBeUndefined();
    expect(shown()).toEqual(['Installation failed']);
  });
});

// `unavailable` is the observation's own failure: a subscription or a heartbeat that failed, and nothing since has made it good. The clock is the test's (the provider's 10 s heartbeat is a fake interval), and every promise the provider
// waits on is the test's too, so the order of what happens is decided here, never by time.
describe('what the provider says of a failure, and when it stops', () => {
  const HEARTBEAT = 'The heartbeat was refused.';
  const SUBSCRIPTION = 'The subscription was refused.';
  /** The provider's wait between two heartbeats. */
  const INTERVAL = 10_000;

  beforeEach(() => {
    vi.useFakeTimers();
  });

  /** A failure as a call of the host rejects with it: the envelope the provider reads its sentence from. */
  function refused(detail: string) {
    return new Error(
      JSON.stringify({ type: 'urn:omniview:test:refused', title: 'Refused', status: 503, detail }),
    );
  }
  /** Lets every promise the provider waits on settle and React commit what they set. No timer moves. */
  async function settle() {
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
  }
  /** One interval of the provider's clock, and what comes of the heartbeat it sends. */
  async function beat() {
    await act(async () => {
      await vi.advanceTimersByTimeAsync(INTERVAL);
    });
    await settle();
  }
  async function mounted() {
    const view = mount();
    await settle();
    return view;
  }

  it('is unavailable from a heartbeat that failed while the subscription is made again, and is not once that succeeds', async () => {
    await mounted();
    expect(unavailable()).toBe('');
    const again = Promise.withResolvers<ActivitySubscription>();
    native.heartbeat.mockRejectedValueOnce(refused(HEARTBEAT));
    native.subscribe.mockImplementationOnce(async () => again.promise);
    await beat();
    expect(unavailable()).toBe(HEARTBEAT);
    again.resolve({ id: 'view-2', snapshot: { revision, records: [] } });
    await settle();
    expect(unavailable()).toBe('');
  });

  it('is available again when a heartbeat gets through and the subscription is made again', async () => {
    const held = Promise.withResolvers<void>();
    native.subscribe.mockRejectedValueOnce(refused(SUBSCRIPTION));
    native.heartbeat.mockImplementationOnce(async () => held.promise);
    await mounted();
    expect(unavailable()).toBe(SUBSCRIPTION);
    held.resolve();
    await settle();
    expect(unavailable()).toBe('');
    expect(native.subscribe).toHaveBeenCalledTimes(2);
  });

  it('is still unavailable while the subscription keeps failing, though every heartbeat gets through, and tries it again once with each', async () => {
    const held = Promise.withResolvers<void>();
    native.subscribe.mockRejectedValue(refused(SUBSCRIPTION));
    native.heartbeat.mockImplementationOnce(async () => held.promise);
    await mounted();
    expect(native.subscribe).toHaveBeenCalledTimes(1);
    held.resolve();
    await settle();
    expect(native.subscribe).toHaveBeenCalledTimes(2);
    for (const attempts of [3, 4, 5]) {
      await beat();
      expect(native.subscribe).toHaveBeenCalledTimes(attempts);
      expect(unavailable()).toBe(SUBSCRIPTION);
    }
  });

  it('does not subscribe again for a heartbeat that gets through while the subscription holds', async () => {
    await mounted();
    await beat();
    await beat();
    await beat();
    expect(native.heartbeat).toHaveBeenCalledTimes(4);
    expect(native.subscribe).toHaveBeenCalledTimes(1);
    expect(unavailable()).toBe('');
  });

  it('leaves nothing behind when it unmounts: the interval, the listeners and the subscription are released', async () => {
    const stopListening = vi.fn();
    native.listen.mockImplementation((_id, callback) => {
      listener = callback;
      return stopListening;
    });
    const timers = vi.getTimerCount();
    const view = await mounted();
    expect(vi.getTimerCount()).toBe(timers + 1);
    expect(stopListening).not.toHaveBeenCalled();
    expect(reconnects.listeners.size).toBe(1);
    view.unmount();
    expect(vi.getTimerCount()).toBe(timers);
    expect(stopListening).toHaveBeenCalledTimes(1);
    expect(reconnects.listeners.size).toBe(0);
    expect(native.unsubscribe).toHaveBeenCalledExactlyOnceWith('view');
    const heartbeats = native.heartbeat.mock.calls.length;
    await beat();
    await beat();
    expect(native.heartbeat).toHaveBeenCalledTimes(heartbeats);
    expect(native.subscribe).toHaveBeenCalledTimes(1);
  });

  /** The subscription is down and a heartbeat is in flight when the provider unmounts: the heartbeat, and the end it comes to, are the test's. */
  async function unmountedMidHeartbeat() {
    const view = await mounted();
    native.heartbeat.mockRejectedValueOnce(refused(HEARTBEAT));
    native.subscribe.mockRejectedValueOnce(refused(SUBSCRIPTION));
    await beat();
    expect(unavailable()).toBe(SUBSCRIPTION);
    const held = Promise.withResolvers<void>();
    native.heartbeat.mockImplementationOnce(async () => held.promise);
    await beat();
    expect(native.heartbeat).toHaveBeenCalledTimes(3);
    expect(native.subscribe).toHaveBeenCalledTimes(2);
    view.unmount();
    return held;
  }

  it('does not recover a heartbeat that gets through after it unmounted: the subscription is not made again', async () => {
    const held = await unmountedMidHeartbeat();
    held.resolve();
    await settle();
    expect(native.subscribe).toHaveBeenCalledTimes(2);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('does not recover a heartbeat that fails after it unmounted: the subscription is not made again', async () => {
    const held = await unmountedMidHeartbeat();
    held.reject(refused(HEARTBEAT));
    await settle();
    expect(native.subscribe).toHaveBeenCalledTimes(2);
    expect(vi.getTimerCount()).toBe(0);
  });
});

describe("when the page's events socket opens", () => {
  const open = () => act(() => [...reconnects.listeners].forEach((reconnect) => reconnect()));

  it('reads the records again, with no new session: what the host told while the socket was down is not replayed', async () => {
    mount();
    await waitFor(() => expect(native.attach).toHaveBeenCalled());
    expect(shown()).toEqual([]);
    // The host made the record while the socket was down: the event that told it never reached the page, and the host holds it.
    records = [record('Told while the socket was down')];
    open();
    await waitFor(() => expect(shown()).toEqual(['Told while the socket was down']));
    expect(native.snapshot).toHaveBeenCalledTimes(1);
    expect(native.subscribe).toHaveBeenCalledTimes(1);
  });

  it.each(['attempt', 'batch'] as const)(
    'removes scoped %s Cancel even if reconnect cannot read a snapshot',
    async (kind) => {
      const scoped: ActivityRecord = {
        ...record('Scoped work', true),
        ...(kind === 'batch'
          ? { batchSize: 2 }
          : {
              retryRootId: 'Scoped work',
              attempt: 1,
              action: {
                id: 'run',
                label: 'Run',
                streaming: true,
                effect: 'write',
                scope: 'type',
                digest: 'a'.repeat(64),
              },
            }),
        task: { state: 'running', cancellation: 'available', cancelEffect: 'stop' },
      };
      const ordinary = record('Ordinary work', true);
      records = [scoped, ordinary];
      mount();
      await waitFor(() => expect(cancellation('Scoped work')).toBe('available'));
      expect(cancellation('Ordinary work')).toBe('available');

      const refresh = Promise.withResolvers<ActivitySnapshot>();
      native.snapshot.mockReturnValueOnce(refresh.promise);
      open();
      expect(cancellation('Scoped work')).toBe('unsupported');
      const replayGrant = () => {
        publish({ ...scoped, revision: ++revision });
        expect(cancellation('Scoped work')).toBe('unsupported');
      };
      replayGrant();
      await act(async () => {
        refresh.reject(new Error('The host is not there.'));
      });
      replayGrant();
      expect(cancellation('Ordinary work')).toBe('available');

      const withdrawn: ActivityRecord = {
        ...scoped,
        revision,
        task: { state: 'running', cancellation: 'unsupported' },
      };
      const newOwner = {
        ...scoped,
        ...(kind === 'attempt' ? { retryRootId: 'New work' } : {}),
        id: 'New work',
        revision: ++revision,
        presentation: { title: 'New work' },
      };
      records = [withdrawn, ordinary, newOwner];
      open();
      await waitFor(() => expect(cancellation('New work')).toBe('available'));
      expect(cancellation('Scoped work')).toBe('unsupported');
    },
  );

  it('reads once more when Ready arrives above a slow reconnect snapshot', async () => {
    mount();
    await waitFor(() => expect(native.attach).toHaveBeenCalled());
    const initialRead = Promise.withResolvers<ActivitySnapshot>();
    const followUp = Promise.withResolvers<ActivitySnapshot>();
    native.snapshot.mockReturnValueOnce(initialRead.promise).mockReturnValueOnce(followUp.promise);

    const starting: ActivityRecord = {
      ...record('New stream', true),
      retryRootId: 'New stream',
      attempt: 1,
      action: {
        id: 'run',
        label: 'Run',
        streaming: true,
        effect: 'write',
        scope: 'type',
        digest: 'a'.repeat(64),
      },
      task: { state: 'starting', cancellation: 'unsupported' },
    };
    open();
    const ready: ActivityRecord = {
      ...starting,
      revision: ++revision,
      task: { state: 'running', cancellation: 'available', cancelEffect: 'stop' },
    };
    publish(ready);
    expect(cancellation('New stream')).toBe('unsupported');

    await act(async () => {
      initialRead.resolve({ revision: starting.revision, records: [starting] });
    });
    expect(cancellation('New stream')).toBe('unsupported');

    const next = record('Next stream', true);
    publish({ ...ready, ...next, retryRootId: next.id, task: ready.task });
    expect(cancellation('Next stream')).toBe('available');

    await act(async () => {
      followUp.resolve({ revision: ready.revision, records: [ready] });
    });
    expect(cancellation('New stream')).toBe('available');
    expect(cancellation('Next stream')).toBe('available');
    expect(native.snapshot).toHaveBeenCalledTimes(2);
    expect(native.subscribe).toHaveBeenCalledTimes(1);
  });

  it('keeps what it shows when the read is refused, and reads again at the next one', async () => {
    mount();
    await waitFor(() => expect(native.attach).toHaveBeenCalled());
    records = [record('Told while the socket was down')];
    native.snapshot.mockRejectedValueOnce(new Error('The host is not there.'));
    open();
    await waitFor(() => expect(native.snapshot).toHaveBeenCalledTimes(1));
    expect(shown()).toEqual([]);
    open();
    await waitFor(() => expect(shown()).toEqual(['Told while the socket was down']));
  });
});
