import { describe, expect, it, vi } from 'vitest';
import type { NoticeHandle, NoticeInput } from '../../../shell/core/notices/types';
import { watchHostCatalogFailure } from './hostFailureNotice';

type State = 'unread' | 'ready' | 'failed';

function harness() {
  const listeners = new Set<() => void>();
  let state: State = 'unread';
  const readHost = vi.fn();
  const dismiss = vi.fn();
  const notify = vi.fn((_spec: NoticeInput) => ({ dismiss }) as unknown as NoticeHandle);
  const host = { subscribe: (listener: () => void) => {
    listeners.add(listener);
    return () => listeners.delete(listener);
  }, store: { hostState: () => state, readHost } };
  return {
    stop: watchHostCatalogFailure(host, { notify }), notify, dismiss, readHost, listeners,
    become(next: State) {
      state = next;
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
    expect(spec).toMatchObject({ title: 'Host actions could not be read.', detail: 'Delete is unavailable.', severity: 'warning' });
    const retry = spec.actions?.find(action => action.id === 'retry');
    expect(retry?.label).toBe('Retry');
    retry?.run?.({} as never);
    expect(readHost).toHaveBeenCalledTimes(1);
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
});
