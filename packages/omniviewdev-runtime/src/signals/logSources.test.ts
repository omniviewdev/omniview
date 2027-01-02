import { CancellablePromise } from '@wailsio/runtime';
import { describe, expect, it, vi } from 'vitest';
import { createGuard, createVisuals, retryingOf, stalledOf } from './logSources';
import type { LogSessionSourceState, LogSessionSummary } from './logTypes';

const info = (
  state: LogSessionSourceState,
  more: { selected?: boolean; code?: string; message?: string } = {},
) => ({ selected: true, code: undefined, message: undefined, ...more, state });
const summary = (over: Partial<LogSessionSummary> = {}): LogSessionSummary => ({
  streaming: 0,
  failureClass: '',
  limit: 0,
  ceiling: 0,
  revision: 1,
  catalogStopped: false,
  ...over,
});

describe('why nothing streams', () => {
  it.each([
    [
      'one source failed and the others ended',
      [info('failed', { code: 'FORBIDDEN', message: 'forbidden' }), info('ended')],
      undefined,
      { failureClass: 'FORBIDDEN', failed: 1, message: 'forbidden' },
    ],
    [
      'several failed: the words and the class are the first one’s',
      [
        info('failed', { code: 'X', message: 'first' }),
        info('failed', { code: 'Y', message: 'second' }),
      ],
      undefined,
      { failureClass: 'X', failed: 2, message: 'first' },
    ],
    [
      'the plugin gives the class that holds promotions back',
      [info('failed', { code: 'NOT_FOUND', message: 'gone' })],
      summary({ failed: 1, failureClass: 'FORBIDDEN' }),
      { failureClass: 'FORBIDDEN', failed: 1, message: 'gone' },
    ],
    [
      'a source has no words of its own',
      [info('failed')],
      undefined,
      { failureClass: undefined, failed: 1, message: 'The log source failed.' },
    ],
    [
      'several have none',
      [info('failed'), info('failed')],
      undefined,
      { failureClass: undefined, failed: 2, message: 'The log sources failed.' },
    ],
    [
      'the catalog is larger than what it lists',
      [info('failed', { message: 'forbidden' })],
      summary({ failed: 20, failureClass: 'FORBIDDEN' }),
      { failureClass: 'FORBIDDEN', failed: 20, message: 'forbidden' },
    ],
  ])('is said when %s', (_when, sources, counts, expected) => {
    expect(stalledOf(sources, counts, undefined)).toEqual(expected);
  });

  it.each([
    ['a source waits for a slot', [info('failed'), info('waiting')], undefined],
    ['a source is not openable yet', [info('failed'), info('pending')], undefined],
    ['a source opens', [info('failed'), info('connecting')], undefined],
    ['a source streams', [info('failed'), info('streaming')], undefined],
    ['a source reconnects', [info('failed'), info('reconnecting')], undefined],
    ['the plugin counts one that waits', [info('failed')], summary({ failed: 1, waiting: 20 })],
    ['the plugin counts one that is pending', [info('failed')], summary({ failed: 1, pending: 1 })],
    ['the plugin counts one that streams', [info('failed')], summary({ failed: 1, streaming: 2 })],
    ['none failed', [info('ended'), info('available', { selected: false })], undefined],
    ['the one that failed is not selected', [info('failed', { selected: false })], undefined],
  ])('is not said when %s', (_when, sources, counts) => {
    expect(stalledOf(sources, counts, undefined)).toBeUndefined();
  });

  it('is the same object while it is the same', () => {
    const failed = [info('failed', { code: 'FORBIDDEN', message: 'forbidden' })];
    const first = stalledOf(failed, undefined, undefined);
    expect(stalledOf(failed, undefined, first)).toBe(first);
    expect(
      stalledOf([info('failed', { code: 'FORBIDDEN', message: 'again' })], undefined, first),
    ).toMatchObject({ message: 'again' });
  });

  it('is said while every source is opened again after a failure, through a retry, until one streams', () => {
    const counts = summary({ streaming: 2, failureClass: 'unavailable' });
    const first = retryingOf([info('reconnecting'), info('reconnecting')], counts, undefined);
    expect(first).toEqual({
      failureClass: 'unavailable',
      message: 'The source could not be reached',
    });
    // The counts name no class while a source connects again.
    const retry = [info('connecting'), info('reconnecting')];
    expect(retryingOf(retry, summary({ streaming: 2 }), first)).toBe(first);
    expect(retryingOf([info('streaming'), info('reconnecting')], counts, first)).toBeUndefined();
    expect(retryingOf([info('ended')], counts, first)).toBeUndefined();
  });
});

describe('the visual keys of a source', () => {
  it('are asked for once for a source and its labels, and anew for one that is not listed', () => {
    const asked = vi.fn((source: { readonly labels: Readonly<Record<string, string>> }) => ({
      visual: `res:${source.labels.pod ?? ''}`,
    }));
    const visuals = createVisuals(asked);
    const first = visuals.of({ id: 'a', label: 'a', labels: { pod: 'a' } });
    expect(first).toEqual({ visual: 'res:a' });
    expect(visuals.of({ id: 'a', label: 'a', labels: { pod: 'a' } })).toBe(first);
    expect(asked).toHaveBeenCalledOnce();
    expect(visuals.of({ id: 'a', label: 'a', labels: { pod: 'b' } })).toEqual({ visual: 'res:b' });
    visuals.forget('a');
    visuals.of({ id: 'a', label: 'a', labels: { pod: 'b' } });
    visuals.describe({ id: 'a', label: 'a', labels: { pod: 'b' } });
    expect(asked).toHaveBeenCalledTimes(4);
  });
});

describe('a call of the catalog with a signal', () => {
  const guardOf = (ready: Promise<void> = Promise.resolve()) => {
    const calls = new Set<CancellablePromise<unknown>>();
    return { calls, guarded: createGuard(ready, () => false, calls) };
  };
  const settle = async () => {
    for (let turn = 0; turn < 10; turn += 1) {
      await Promise.resolve();
    }
  };

  it('is cancelled when the signal aborts, rejects with its reason, and leaves no listener', async () => {
    const { guarded, calls } = guardOf();
    const pending = CancellablePromise.withResolvers<unknown>();
    const cancelled = vi.fn();
    pending.oncancelled = cancelled;
    const controller = new AbortController();
    const removed = vi.spyOn(controller.signal, 'removeEventListener');
    const asked = guarded(
      controller.signal,
      () => pending.promise,
      () => 'read',
    );
    await settle();
    expect(calls.size).toBe(1);
    const reason = new Error('superseded');
    controller.abort(reason);
    await expect(asked).rejects.toBe(reason);
    await settle();
    expect(cancelled).toHaveBeenCalledOnce();
    expect(removed).toHaveBeenCalledOnce();
    expect(calls.size).toBe(0);
  });

  it('is not made when the signal aborts first, before the session is open or before the call', async () => {
    const opened = Promise.withResolvers<void>();
    const { guarded } = guardOf(opened.promise);
    const call = vi.fn(() => CancellablePromise.resolve(1));
    const controller = new AbortController();
    const waiting = guarded(controller.signal, call, String);
    controller.abort();
    await expect(waiting).rejects.toMatchObject({ name: 'AbortError' });
    await expect(guarded(controller.signal, call, String)).rejects.toMatchObject({
      name: 'AbortError',
    });
    opened.resolve();
    await settle();
    expect(call).not.toHaveBeenCalled();
  });

  it('leaves no listener when the host answers or refuses', async () => {
    const { guarded } = guardOf();
    const controller = new AbortController();
    const added = vi.spyOn(controller.signal, 'addEventListener');
    const removed = vi.spyOn(controller.signal, 'removeEventListener');
    await expect(
      guarded(controller.signal, () => CancellablePromise.resolve(1), String),
    ).resolves.toBe('1');
    await expect(
      guarded(controller.signal, () => CancellablePromise.reject(new Error('refused')), String),
    ).rejects.toThrow('refused');
    expect(added).toHaveBeenCalledTimes(2);
    expect(removed).toHaveBeenCalledTimes(2);
  });
});
