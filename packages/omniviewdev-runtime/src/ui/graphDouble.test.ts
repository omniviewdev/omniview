import { describe, expect, it } from 'vitest';
import { isCancelledError } from '../errors/parseAppError';
import type { GraphHistoryResult, GraphTarget } from '../resource/v2/graph-history';
import { createGraphDouble } from './graphDouble';

const target: GraphTarget = {
  pluginID: 'acme',
  route: { connection: 'north' },
  reference: {
    address: { provider: 'acme', authority: 'a', type: 'widgets', scope: [], id: 'w1' },
  },
};
const versions: GraphHistoryResult = {
  versions: [],
  next: '',
  coverage: {
    partial: false,
    unobserved: [],
    unobservedTotal: 0,
    historyStart: '1',
    beforeHistoryStart: false,
    skipped: [],
  },
  truncation: { truncated: false, causes: [] },
};

describe('the graph double', () => {
  it('holds every read until the test answers it, in the order the test chooses, and shows what each asked', async () => {
    const double = createGraphDouble();
    const first = double.host.history({ target, limit: 1 });
    const second = double.host.history({ target, limit: 2 });
    void double.host.info({ pluginID: 'acme' });
    expect(double.reads().map((read) => read.operation)).toEqual(['history', 'history', 'info']);
    expect(double.readsOf('history').map((read) => read.request.limit)).toEqual([1, 2]);

    // Answered in the other order, each read still gets its own answer.
    const [one, two] = double.readsOf('history');
    two?.answer({ ...versions, next: 'second' });
    one?.answer({ ...versions, next: 'first' });
    expect((await first).next).toBe('first');
    expect((await second).next).toBe('second');
  });

  it('fails a read with what the test says, as the host would reject it', async () => {
    const double = createGraphDouble();
    const read = double.host.neighbourhood({ target });
    const refusal = {
      code: 'UNAVAILABLE',
      title: 'Unavailable',
      message: 'Graph history is not available.',
    };
    double.readsOf('neighbourhood')[0]?.fail(refusal);
    await expect(read).rejects.toBe(refusal);
  });

  it('ends a read whose signal is aborted as a cancellation, before it was made or after, and ignores a later answer', async () => {
    const double = createGraphDouble();
    const controller = new AbortController();
    const read = double.host.history({ target }, { signal: controller.signal });
    const [held] = double.readsOf('history');
    expect(held?.aborted()).toBe(false);

    controller.abort();
    await expect(read).rejects.toSatisfy(isCancelledError);
    expect(held?.aborted()).toBe(true);
    held?.answer(versions);
    await expect(read).rejects.toSatisfy(isCancelledError);
    await expect(double.host.coverage({ target }, { signal: controller.signal })).rejects.toSatisfy(
      isCancelledError,
    );
  });

  it('does not count a read whose signal was aborted before it was made, and an abort after the answer changes nothing', async () => {
    const double = createGraphDouble();
    const gone = new AbortController();
    gone.abort();
    await expect(double.host.history({ target }, { signal: gone.signal })).rejects.toSatisfy(
      isCancelledError,
    );
    expect(double.reads()).toHaveLength(0);

    const later = new AbortController();
    const read = double.host.history({ target }, { signal: later.signal });
    double.readsOf('history')[0]?.answer(versions);
    await expect(read).resolves.toBe(versions);
    later.abort();
    expect(double.readsOf('history')[0]?.aborted()).toBe(false);
  });

  it('types the changes and the runs a page asks as those of one resource', () => {
    const host = createGraphDouble().host;
    const connection = { pluginID: target.pluginID, route: target.route };
    const changes = (): unknown =>
      host.changes({
        // @ts-expect-error -- a page asks about one resource, never about populations
        target: connection,
        connections: [{ pluginID: target.pluginID, connection: 'north' }],
      });
    const runs = (): unknown =>
      // @ts-expect-error -- and so of runs
      host.actionRuns({ target: connection, units: [{ type: 'pods', scope: [] }] });
    expect([changes, runs]).toHaveLength(2);
  });

  it('records what `show` was asked and answers as the test says', () => {
    const double = createGraphDouble(() => ({
      ok: false,
      reason: 'A new window opens in the desktop app.',
    }));
    expect(double.host.show({ target, at: '5' })).toEqual({
      ok: false,
      reason: 'A new window opens in the desktop app.',
    });
    expect(double.shown()).toEqual([{ target, at: '5' }]);
    expect(createGraphDouble().host.show({ target })).toEqual({ ok: true });
  });
});
