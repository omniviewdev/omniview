import { describe, expect, it } from 'vitest';
import { makeNotices } from './testing';
import { LIMITS, TIMING } from './types';

// Performance: the cost of a frame is bounded by what changed in it, not by what exists. Ten thousand notices in one tick cost one snapshot per flush (TIMING.frame, 16 ms), one view per
// record that changed, and no timer for what nobody sees. The time bounds are generous (a
// laptop measures a tenth of them): a shared runner is several times slower, and the fastest of three runs is compared with the bound, as the tab model's `perf.test.ts` does. The counts are
// not timing: they are exact, and they are the proof.

const BOUND = 250;
const frame = TIMING.frame;

const fastest = (run: () => void, tries = 3): number => {
  let best = Number.POSITIVE_INFINITY;
  for (let attempt = 0; attempt < tries; attempt += 1) {
    const start = performance.now();
    run();
    best = Math.min(best, performance.now() - start);
  }

  return best;
};

describe('ten thousand notices in one tick', () => {
  it('from one plugin: five records and a row, one leading snapshot and one trailing, a handful of views', async () => {
    const { store, clock } = makeNotices();
    let told = 0;
    store.subscribe(() => {
      told += 1;
    });
    const producer = store.forSource('cloud');
    const started = performance.now();
    for (let index = 0; index < 10_000; index += 1) {
      producer.notify({
        title: `Notice ${String(index)}`,
        severity: index % 3 === 0 ? 'error' : 'info',
      });
    }

    const took = performance.now() - started;
    await clock.advance(frame);
    expect(took).toBeLessThan(BOUND);
    expect(told).toBeLessThanOrEqual(2);
    const stats = store.stats();
    // The first snapshot is the one `subscribe` reads, then the leading one and the trailing one.
    expect(stats.snapshots).toBeLessThanOrEqual(3);
    expect(stats.views).toBeLessThanOrEqual(LIMITS.perSecond + 5);
    expect(stats.limited).toBe(10_000 - LIMITS.perSecond);
    expect(store.getSnapshot().recent).toHaveLength(LIMITS.perSecond + 1);
    expect(store.getSnapshot().toasts.items.length).toBeLessThanOrEqual(LIMITS.toasts);
  });

  it('from a hundred plugins: the history stays at its bound, and so does the number of timers it holds', async () => {
    const { store, clock } = makeNotices();
    const producers = Array.from({ length: 100 }, (_, index) =>
      store.forSource(`p${String(index)}`),
    );
    const started = performance.now();
    for (let index = 0; index < 10_000; index += 1) {
      producers[index % 100]?.notify({ title: `Notice ${String(index)}` });
    }

    const took = performance.now() - started;
    expect(took).toBeLessThan(BOUND * 2);
    const state = store.getSnapshot();
    expect(state.recent).toHaveLength(LIMITS.history);
    expect(state.toasts.items.length).toBeLessThanOrEqual(LIMITS.toasts);
    // A toast of a record that left the history is gone with it: its timer is not kept.
    expect(clock.pending()).toBeLessThanOrEqual(LIMITS.history + 5);
    await clock.advance(TIMING.toast + frame);
    expect(clock.pending()).toBeLessThanOrEqual(3);
  });

  it('of one key: one notice with a count, each repeat costing a count', () => {
    const { store } = makeNotices();
    const producer = store.forSource('cloud');
    const took = fastest(() => {
      for (let index = 0; index < 10_000; index += 1) {
        producer.notify({ title: 'Lost the connection', key: 'conn' });
      }
    });
    expect(took).toBeLessThan(BOUND);
    expect(store.getSnapshot().recent).toHaveLength(1);
    expect(store.getSnapshot().recent[0]?.count).toBe(30_000);
  });
});

describe('a flood does not grow what the model keeps', () => {
  it('a hundred thousand notices from forty plugins leave the history, the toasts and the timers where they were', async () => {
    const { store, clock } = makeNotices();
    const producers = Array.from({ length: 40 }, (_, index) =>
      store.forSource(`p${String(index)}`),
    );
    for (let round = 0; round < 25; round += 1) {
      for (let index = 0; index < 4000; index += 1) {
        producers[index % 40]?.notify({ title: `Notice ${String(index)}` });
      }

      await clock.advance(61_000);
    }

    const state = store.getSnapshot();
    expect(state.recent.length).toBeLessThanOrEqual(LIMITS.history);
    expect(state.toasts.items.length).toBeLessThanOrEqual(LIMITS.toasts);
    expect(clock.pending()).toBeLessThanOrEqual(LIMITS.history + 5);
    expect(store.serialise().records.length).toBeLessThanOrEqual(LIMITS.history);
  }, 60_000);
});
