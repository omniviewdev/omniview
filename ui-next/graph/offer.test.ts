import type { GraphHistoryInfo } from '@omniviewdev/runtime/models';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { info, off } from './testing';
import { createHistoryOffer, OFFER_WITHIN_MS } from './offer';
import { NOT_IN_THIS_BUILD } from './words';

// graph-history: remove at publication
const notInBuild = (): GraphHistoryInfo => ({ ...off(), reason: 'notInBuild' });

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

describe('the offer of the Graph page', () => {
  it('asks the history as a whole, once, however often the window waits for it', async () => {
    const read = vi.fn().mockResolvedValue(info());
    const offer = createHistoryOffer(read);

    await Promise.all([offer.settle(), offer.settle()]);
    await offer.settle();

    expect(read).toHaveBeenCalledTimes(1);
    expect(read).toHaveBeenCalledWith({ pluginID: '' });
  });

  it('offers the page until the host has said otherwise, and when it has said it has a history', async () => {
    const offer = createHistoryOffer(vi.fn().mockResolvedValue(info()));
    expect(offer.unavailable()).toBeUndefined();

    await offer.settle();
    expect(offer.unavailable()).toBeUndefined();
  });

  it('does not offer the page for a build that has no graph history, and says why', async () => {
    const offer = createHistoryOffer(vi.fn().mockResolvedValue(notInBuild()));
    await offer.settle();

    expect(offer.unavailable()).toBe(NOT_IN_THIS_BUILD);
  });

  it('still offers the page when the history is there and cannot be used: the page says what it finds', async () => {
    for (const reason of ['off', 'file'] as const) {
      const offer = createHistoryOffer(vi.fn().mockResolvedValue({ ...off(), reason }));
      await offer.settle();
      expect(offer.unavailable(), reason).toBeUndefined();
    }
  });

  it('offers the page when the host fails to answer, and never rejects: the window starts all the same', async () => {
    const rejected = createHistoryOffer(vi.fn().mockRejectedValue(new Error('no host')));
    await expect(rejected.settle()).resolves.toBeUndefined();
    expect(rejected.unavailable()).toBeUndefined();

    const thrown = createHistoryOffer(() => {
      throw new Error('the binding is missing');
    });
    await expect(thrown.settle()).resolves.toBeUndefined();
    expect(thrown.unavailable()).toBeUndefined();
  });

  it('waits no longer than the deadline for a host that does not answer, offers the page, and takes it away when a late answer says to', async () => {
    let answer: (value: GraphHistoryInfo) => void = () => undefined;
    const offer = createHistoryOffer(
      async () =>
        new Promise<GraphHistoryInfo>((done) => {
          answer = done;
        }),
    );

    let settled = false;
    void offer.settle().then(() => {
      settled = true;
    });
    await vi.advanceTimersByTimeAsync(OFFER_WITHIN_MS - 1);
    expect(settled).toBe(false);

    await vi.advanceTimersByTimeAsync(1);
    expect(settled).toBe(true);
    expect(offer.unavailable()).toBeUndefined();

    answer(notInBuild());
    await vi.advanceTimersByTimeAsync(0);
    expect(offer.unavailable()).toBe(NOT_IN_THIS_BUILD);
  });

  it('leaves no timer behind once the host has answered', async () => {
    const offer = createHistoryOffer(vi.fn().mockResolvedValue(info()));
    await offer.settle();

    expect(vi.getTimerCount()).toBe(0);
  });
});
