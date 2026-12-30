import { describe, expect, it, vi } from 'vitest';
import { createNoticesStore } from '../../../shell/core/notices';
import { manualClock } from '../../../shell/core/notices/testing';
import type { NoticeHandle, NoticeInput } from '../../../shell/core/notices/types';
import { watchHostCatalogFailure } from './hostFailureNotice';
import { hostDeleteEntry } from './hostCatalogTesting';

type State = 'unread' | 'ready' | 'failed';

function harness() {
  const listeners = new Set<() => void>();
  let state: State = 'unread';
  let held = false;
  const readHost = vi.fn();
  const dismiss = vi.fn();
  const notify = vi.fn((_spec: NoticeInput) => ({ dismiss }) as unknown as NoticeHandle);
  const host = {
    subscribe: (listener: () => void) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    store: {
      hostState: () => state,
      readHost,
      hostEntry: () => (held ? hostDeleteEntry : undefined),
    },
  };
  return {
    stop: watchHostCatalogFailure(host, { notify }),
    notify,
    dismiss,
    readHost,
    listeners,
    host,
    listen: (listener: () => void) => host.subscribe(listener),
    become(next: State, entryHeld = held) {
      state = next;
      held = entryHeld;
      for (const listener of [...listeners]) {
        listener();
      }
    },
  };
}

describe('the notice of a host catalog that could not be read', () => {
  it('says that Delete is unavailable, once, with a Retry that reads the list again', () => {
    const { notify, readHost, become } = harness();
    expect(notify).not.toHaveBeenCalled();
    become('failed');
    become('failed');
    expect(notify).toHaveBeenCalledTimes(1);
    const [spec] = notify.mock.calls[0];
    expect(spec).toMatchObject({
      title: 'Host actions could not be read.',
      detail: 'Delete is unavailable.',
      severity: 'warning',
    });
    const retry = spec.actions?.find((action) => action.id === 'retry');
    expect(retry?.label).toBe('Retry');
    retry?.run?.({} as never);
    expect(readHost).toHaveBeenCalledTimes(1);
  });

  it('says nothing while a delete is still held: a failed refresh keeps the last list, so Delete is still there', () => {
    const { notify, dismiss, become } = harness();
    become('ready', true);
    become('failed', true);
    expect(notify).not.toHaveBeenCalled();
    become('ready', true);
    expect(dismiss).not.toHaveBeenCalled();
  });

  it('takes the notice away when the list is read, and shows it again for a later failure', () => {
    const { notify, dismiss, become } = harness();
    become('failed');
    become('ready');
    expect(dismiss).toHaveBeenCalledTimes(1);
    become('failed');
    expect(notify).toHaveBeenCalledTimes(2);
  });

  it('shows nothing for a list that was never read or is read, and stops listening', () => {
    const { notify, become, stop, listeners } = harness();
    become('ready');
    become('unread');
    expect(notify).not.toHaveBeenCalled();
    stop();
    expect(listeners.size).toBe(0);
  });

  it('shows a second failure after a recovery as a notice again, which a key that holds for ten minutes would not', async () => {
    const clock = manualClock();
    const notices = createNoticesStore({ scheduler: clock.scheduler });
    const listeners = new Set<() => void>();
    let state: State = 'unread';
    const host = {
      subscribe: (listener: () => void) => {
        listeners.add(listener);
        return () => listeners.delete(listener);
      },
      store: { hostState: () => state, readHost: vi.fn(), hostEntry: () => undefined },
    };
    watchHostCatalogFailure(host, notices);
    const become = async (next: State) => {
      state = next;
      for (const listener of [...listeners]) {
        listener();
      }

      await clock.advance(1000);
    };

    // The one thing this watcher posts: a repeat inside a minute folds into the one record with a count, and the toast is drawn again.
    const shown = () => notices.getSnapshot().toasts.items.length;
    await become('failed');
    expect(shown()).toBe(1);
    await become('ready');
    expect(shown()).toBe(0);
    await become('failed');
    expect(shown()).toBe(1);
  });
});
