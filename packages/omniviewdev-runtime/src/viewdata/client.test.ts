import { CancelError, CancellablePromise } from '@wailsio/runtime';
import type * as WailsRuntime from '@wailsio/runtime';
import { describe, expect, it, vi } from 'vitest';
import { Open } from './client';

const host = vi.hoisted(() => ({ call: vi.fn() }));
vi.mock('@wailsio/runtime', async (importOriginal) => ({
  ...(await importOriginal<typeof WailsRuntime>()),
  Call: { ByName: host.call },
}));

describe('opening a view', () => {
  function pendingCall() {
    const cancelled = vi.fn();
    const call = CancellablePromise.withResolvers<unknown>();
    call.oncancelled = cancelled;
    host.call.mockReturnValue(call.promise);
    return { cancelled, answer: call.resolve };
  }

  it('cancels the call at the host when nobody wants the view any more', async () => {
    const { cancelled } = pendingCall();
    const stop = new AbortController();
    const opening = Open({ binding: '{}' }, stop.signal);
    expect(cancelled).not.toHaveBeenCalled();
    stop.abort();
    await expect(opening).rejects.toBeInstanceOf(CancelError);
    expect(cancelled).toHaveBeenCalledOnce();
  });

  it('leaves a call that was answered alone', async () => {
    const { cancelled, answer } = pendingCall();
    const stop = new AbortController();
    const opening = Open({ binding: '{}' }, stop.signal);
    answer({ viewId: 'view' });
    await expect(opening).resolves.toEqual({ viewId: 'view' });
    stop.abort();
    expect(cancelled).not.toHaveBeenCalled();
  });
});
