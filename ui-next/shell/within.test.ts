import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { atMost, Late, readWithin, within } from './within';

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

// A call that answers or fails only when the case says so.
const held = () => Promise.withResolvers<string | undefined>();

describe('a call that is late', () => {
  it('is nothing to atMost, and a failure that comes after it is not thrown', async () => {
    const call = held();
    const answer = atMost(call.promise, 100);
    await vi.advanceTimersByTimeAsync(100);
    call.reject(new Error('late'));
    await expect(answer).resolves.toBeUndefined();
  });

  it('fails within as late, whatever it answers afterwards', async () => {
    const call = held();
    const answer = within(call.promise, 'No answer.', 100);
    const failed = expect(answer).rejects.toEqual(new Late('No answer.'));
    await vi.advanceTimersByTimeAsync(100);
    call.resolve('late');
    await failed;
  });

  it('is said by readWithin, and leaves no timer behind where it answers in time', async () => {
    const late = readWithin({ read: async () => held().promise }, 100);
    await vi.advanceTimersByTimeAsync(100);
    await expect(late).resolves.toEqual({ ok: false, why: 'it did not answer in 100 ms' });

    await expect(readWithin({ read: async () => 'text' }, 100)).resolves.toEqual({
      ok: true,
      text: 'text',
    });
    expect(vi.getTimerCount()).toBe(0);
  });
});
