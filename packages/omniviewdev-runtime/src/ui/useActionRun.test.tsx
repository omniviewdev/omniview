import { act, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { HostRecord } from '../resource/v2/host';
import type { ActionOutcome } from './runAction';
import { actionRunResultOf, resetActionRunsForTests, useActionRun } from './useActionRun';

const words = { doing: 'delete the queue', again: 'Read the queue again.' };
const nothing = { kind: 'null' } as const;
const thing = (id: string): HostRecord =>
  ({ route: { connection: 'c' }, record: { reference: { id } }, addressKey: id }) as never;
const ok: ActionOutcome = { status: 'ok', value: nothing };
const lost: ActionOutcome = { status: 'error', code: 'PARTIAL_RESULT', message: '' };

const mount = (
  runAction: () => Promise<ActionOutcome>,
  {
    id = 'q',
    ends = false,
    readAt,
  }: { id?: string; ends?: boolean; readAt?: number | 'live' } = {},
) =>
  renderHook(
    (props: { readonly readAt: number | 'live' | undefined }) =>
      useActionRun({
        runAction,
        pluginID: 'p',
        action: 'queue.delete.v1',
        record: thing(id),
        words,
        ends,
        ...props,
      }),
    { initialProps: { readAt } },
  );

beforeEach(() => {
  resetActionRunsForTests();
  vi.useFakeTimers({ now: 1000, toFake: ['Date'] });
});

afterEach(() => {
  vi.useRealTimers();
});

describe('actionRunResultOf', () => {
  it.each<[ActionOutcome, unknown]>([
    [ok, { state: 'succeeded', value: nothing }],
    [{ status: 'denied' }, { state: 'declined', message: 'Not approved. Nothing was changed.' }],
    [
      { status: 'error', code: 'RESOURCE_LIMIT', message: 'Slow down.' },
      { state: 'unknown', message: 'Slow down.' },
    ],
    [
      { status: 'error', code: 'CONNECTION_ERROR', message: 'Not connected.', unchanged: true },
      { state: 'refused', message: 'Not connected.', stale: true },
    ],
    [
      { status: 'error', code: 'ENDING', message: 'Ending.' },
      { state: 'refused', message: 'Ending.', stale: false },
    ],
    [
      { status: 'cancelled', unchanged: true },
      { state: 'refused', message: 'It was stopped. Nothing was changed.', stale: false },
    ],
    [
      { status: 'denied', code: 'FORBIDDEN' },
      {
        state: 'refused',
        message: 'You may not delete the queue. Nothing was changed.',
        stale: false,
      },
    ],
    [
      { status: 'denied', withdrawn: true },
      {
        state: 'refused',
        message: 'The page changed while this waited. Nothing was changed.',
        stale: false,
      },
    ],
    [
      { status: 'denied', code: 'PAUSED', retryAfterSeconds: 9 },
      {
        state: 'refused',
        message: 'Paused after several refusals. Try again in 9 s. Nothing was changed.',
        stale: false,
      },
    ],
    [
      { status: 'error', code: 'CONFLICT', message: 'It changed.', unchanged: true },
      { state: 'refused', message: 'It changed.', stale: true },
    ],
    [
      {
        status: 'error',
        code: 'INVALID_REQUEST',
        message: 'Bad.',
        fields: { '/a': 'Bad' },
        unchanged: true,
      },
      { state: 'refused', message: 'Bad.', stale: true, fields: { '/a': 'Bad' } },
    ],
    [
      lost,
      { state: 'unknown', message: 'Nobody knows whether it was done. Read the queue again.' },
    ],
    [
      { status: 'cancelled' },
      {
        state: 'unknown',
        message: 'It was stopped, and may have been done. Read the queue again.',
      },
    ],
  ])('reads %j', (outcome, result) => {
    expect(actionRunResultOf(outcome, words)).toEqual(result);
  });
});

describe('useActionRun', () => {
  it('sends one run at a time, also from a page that was opened again while it goes on', async () => {
    let answer: (outcome: ActionOutcome) => void = () => undefined;
    const send = vi.fn(
      async () =>
        new Promise<ActionOutcome>((done) => {
          answer = done;
        }),
    );
    const first = mount(send);
    let sent: Promise<unknown> = Promise.resolve();
    act(() => {
      sent = first.result.current.run(nothing);
    });
    first.unmount();
    const second = mount(send);
    expect(second.result.current).toMatchObject({ running: true, last: { state: 'running' } });
    await act(async () => {
      expect(await second.result.current.run(nothing)).toBeUndefined();
    });
    await act(async () => {
      answer(ok);
      await sent;
    });
    expect(send).toHaveBeenCalledTimes(1);
    expect(second.result.current).toMatchObject({
      running: false,
      held: undefined,
      last: undefined,
    });
  });

  it('holds after an end that nobody knows until the second later read, and does not hold again after it', async () => {
    const send = vi.fn(async () => lost);
    const first = mount(send, { readAt: 900 });
    const { run } = first.result.current;
    await act(async () => {
      await run(nothing);
    });
    // A callback that was kept from before sends nothing either.
    await act(async () => {
      expect(await run(nothing)).toBeUndefined();
    });
    expect(first.result.current.last).toEqual({
      state: 'unknown',
      message: 'Nobody knows whether it was done. Read the queue again.',
    });
    act(() => {
      first.result.current.putAway();
    });
    expect(first.result.current).toMatchObject({ last: undefined, held: 'unknown' });
    first.unmount();
    const again = mount(send, { readAt: 1000 });
    expect(again.result.current.held).toBe('unknown');
    expect(mount(send, { id: 'other' }).result.current.held).toBeUndefined();
    // This one may have begun before the run ended.
    again.rerender({ readAt: 1001 });
    expect(again.result.current.held).toBe('unknown');
    // Nor does another page's, which may be of another list.
    const beside = mount(send, { readAt: 1002 });
    expect(again.result.current.held).toBe('unknown');
    beside.unmount();
    again.rerender({ readAt: 1500 });
    expect(again.result.current.held).toBeUndefined();
    again.unmount();
    const later = mount(send);
    expect(later.result.current.held).toBeUndefined();
    await act(async () => {
      await later.result.current.run(nothing);
    });
    expect(send).toHaveBeenCalledTimes(2);
  });

  it('lets a person end the hold of a list that is kept current', async () => {
    const live = mount(async () => lost, { readAt: 'live' });
    await act(async () => {
      await live.result.current.run(nothing);
    });
    expect(live.result.current.held).toBe('unknown');
    act(() => {
      live.result.current.putAway();
    });
    expect(live.result.current.held).toBeUndefined();
    // Put away while the list is loaded again, it ends once the list is live.
    await act(async () => {
      await live.result.current.run(nothing);
    });
    live.rerender({ readAt: undefined });
    act(() => {
      live.result.current.putAway();
    });
    expect(live.result.current.held).toBe('unknown');
    live.rerender({ readAt: 'live' });
    expect(live.result.current.held).toBeUndefined();
  });

  it('says of a streaming action only that it started, and holds nothing of another thing with the name', async () => {
    const started = mount(async () => ({ ...ok, activityId: 'a1' }), { ends: true });
    await act(async () => {
      await started.result.current.run(nothing);
    });
    expect(started.result.current).toMatchObject({
      held: 'started',
      last: { state: 'succeeded', activityId: 'a1' },
    });
    const next = renderHook(() =>
      useActionRun({
        runAction: async () => ok,
        pluginID: 'p',
        action: 'queue.delete.v1',
        record: {
          ...thing('q'),
          record: { reference: { id: 'q', incarnation: 'second' } },
        } as never,
        words,
        ends: true,
        readAt: undefined,
      }),
    );
    expect(next.result.current).toMatchObject({ held: undefined, last: undefined });
  });

  it('says no old refusal once another page ran the action', async () => {
    const first = mount(async () => ({
      status: 'error',
      code: 'CONFLICT',
      message: 'It changed.',
      unchanged: true,
    }));
    await act(async () => {
      await first.result.current.run(nothing);
    });
    const second = mount(async () => ok);
    await act(async () => {
      await second.result.current.run(nothing);
    });
    expect(first.result.current.last).toBeUndefined();
  });

  it('holds after a success only where the action ends the thing, and says so though it was put away', async () => {
    const done = mount(async () => ok);
    await act(async () => {
      await done.result.current.run(nothing);
    });
    expect(done.result.current).toMatchObject({ held: undefined, last: { state: 'succeeded' } });
    const ended = mount(async () => ok, { id: 'gone', ends: true });
    await act(async () => {
      await ended.result.current.run(nothing);
    });
    act(() => {
      ended.result.current.putAway();
    });
    expect(ended.result.current).toMatchObject({ held: 'ended', last: undefined });
  });

  it('keeps a refusal with its page, and keeps no answer', async () => {
    const refuse = async (): Promise<ActionOutcome> => ({
      status: 'error',
      code: 'CONFLICT',
      message: 'It changed.',
      unchanged: true,
    });
    const refused = mount(refuse, { ends: true });
    await act(async () => {
      await refused.result.current.run(nothing);
    });
    expect(refused.result.current).toMatchObject({
      held: undefined,
      last: { state: 'refused', message: 'It changed.' },
    });
    refused.unmount();
    expect(mount(refuse).result.current.last).toBeUndefined();
    const made = mount(
      async () => ({ status: 'ok', value: { kind: 'string', value: 'new-password' } }),
      { id: 's' },
    );
    let answer: unknown;
    await act(async () => {
      answer = await made.result.current.run(nothing);
    });
    expect(answer).toMatchObject({ value: { value: 'new-password' } });
    expect(JSON.stringify(made.result.current)).not.toContain('new-password');
  });

  it('takes a run that rejects for one whose end nobody knows', async () => {
    const broken = mount(async () => Promise.reject(new Error('broken')));
    await act(async () => {
      await broken.result.current.run(nothing);
    });
    expect(broken.result.current).toMatchObject({ running: false, held: 'unknown' });
  });
});

describe('useActionRun on a type', () => {
  const create = (
    runAction: (options: unknown) => Promise<ActionOutcome>,
    {
      connection = 'c',
      type = 'Queue',
      readAt = 900,
    }: { connection?: string; type?: string; readAt?: number } = {},
  ) =>
    renderHook(
      (props: { readonly readAt: number }) =>
        useActionRun({
          runAction: runAction as never,
          pluginID: 'p',
          action: 'queue.create.v1',
          type: {
            route: { connection } as never,
            target: { provider: 'acme', authority: 'a', type, scope: {} as never },
          },
          words,
          ...props,
        }),
      { initialProps: { readAt } },
    );

  it('sends once, to the type in its connection, and holds an end that nobody knows until the second later read', async () => {
    const send = vi.fn(async (_options: unknown) => lost);
    const first = create(send);
    await act(async () => {
      const { run } = first.result.current;
      await Promise.all([run(nothing), run(nothing)]);
    });
    expect(send).toHaveBeenCalledExactlyOnceWith({
      pluginID: 'p',
      request: {
        route: { connection: 'c' },
        typeTarget: { provider: 'acme', authority: 'a', type: 'Queue', scope: {} },
        action: 'queue.create.v1',
        input: nothing,
      },
    });
    first.unmount();
    const again = create(send, { readAt: 1000 });
    expect(again.result.current.held).toBe('unknown');
    again.rerender({ readAt: 1001 });
    expect(again.result.current.held).toBe('unknown');
    again.rerender({ readAt: 1500 });
    expect(again.result.current.held).toBeUndefined();
  });

  it('holds nothing of another connection or another type', async () => {
    const first = create(async () => lost);
    await act(async () => {
      await first.result.current.run(nothing);
    });
    expect(create(async () => ok).result.current.held).toBe('unknown');
    expect(create(async () => ok, { connection: 'd' }).result.current.held).toBeUndefined();
    expect(create(async () => ok, { type: 'Topic' }).result.current.held).toBeUndefined();
  });

  it('sends nothing while the type is not known', async () => {
    const send = vi.fn(async () => ok);
    const none = renderHook(() =>
      useActionRun({
        runAction: send,
        pluginID: 'p',
        action: 'queue.create.v1',
        type: undefined,
        readAt: undefined,
        words,
      }),
    );
    await act(async () => {
      expect(await none.result.current.run(nothing)).toBeUndefined();
    });
    expect(send).not.toHaveBeenCalled();
  });
});
