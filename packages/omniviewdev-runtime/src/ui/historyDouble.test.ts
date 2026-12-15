import { describe, expect, it } from 'vitest';
import { isCancelledError } from '../errors/parseAppError';
import type { GraphHistoryVersions } from '../resource/v2/graph-history';
import type { ResourceReference } from '../resource/v2/domain';
import { createHistoryDouble } from './historyDouble';

const reference: ResourceReference = { address: { provider: 'acme', authority: 'a', type: 'widgets', scope: [], id: 'w1' } };
const versions: GraphHistoryVersions = {
  versions: [],
  next: '',
  coverage: { partial: false, unobserved: [], unobservedTotal: 0, historyStart: '1', beforeHistoryStart: false, skipped: [] },
  truncation: { truncated: false, causes: [] },
};

describe('the history double', () => {
  it('holds every read until the test answers it, in the order the test chooses, and shows what each asked', async () => {
    const double = createHistoryDouble();
    const first = double.host.versions({ reference, limit: 1 });
    const second = double.host.versions({ reference, limit: 2 });
    void double.host.info();
    expect(double.reads().map((read) => read.operation)).toEqual(['versions', 'versions', 'info']);
    expect(double.readsOf('versions').map((read) => read.request.limit)).toEqual([1, 2]);

    // Answered in the other order, each read still gets its own answer.
    const [one, two] = double.readsOf('versions');
    two?.answer({ ...versions, next: 'second' });
    one?.answer({ ...versions, next: 'first' });
    expect((await first).next).toBe('first');
    expect((await second).next).toBe('second');
  });

  it('fails a read with what the test says, as the host would reject it', async () => {
    const double = createHistoryDouble();
    const read = double.host.neighbourhood({ reference });
    const refusal = { code: 'UNAVAILABLE', title: 'Unavailable', message: 'Graph history is not available.' };
    double.readsOf('neighbourhood')[0]?.fail(refusal);
    await expect(read).rejects.toBe(refusal);
  });

  it('ends a read whose signal is aborted as a cancellation, and ignores the answer that comes later', async () => {
    const double = createHistoryDouble();
    const controller = new AbortController();
    const read = double.host.versions({ reference }, { signal: controller.signal });
    const [held] = double.readsOf('versions');
    expect(held?.aborted()).toBe(false);

    controller.abort();
    await expect(read).rejects.toSatisfy(isCancelledError);
    expect(held?.aborted()).toBe(true);
    held?.answer(versions);
    await expect(read).rejects.toSatisfy(isCancelledError);
  });

  it('ends a read at once when its signal was aborted before it was made', async () => {
    const double = createHistoryDouble();
    const controller = new AbortController();
    controller.abort();
    const read = double.host.coverage({}, { signal: controller.signal });
    await expect(read).rejects.toSatisfy(isCancelledError);
    expect(double.readsOf('coverage')[0]?.aborted()).toBe(true);
  });

  it('records what `show` was asked and answers as the test says', () => {
    const double = createHistoryDouble(() => ({ ok: false, reason: 'A new window opens in the desktop app.' }));
    expect(double.host.show({ reference, at: '5' })).toEqual({ ok: false, reason: 'A new window opens in the desktop app.' });
    expect(double.shown()).toEqual([{ reference, at: '5' }]);
    expect(createHistoryDouble().host.show({ reference })).toEqual({ ok: true });
  });
  it('tells the pages that listen what the test says changed, says whether they are live, and counts them', () => {
    const double = createHistoryDouble();
    const changes: unknown[] = [];
    const lives: boolean[] = [];
    const stopChanges = double.host.onChange((change) => changes.push(change));
    const stopLive = double.host.onLive((live) => lives.push(live));
    expect(double.listening()).toEqual({ changes: 1, live: 1 });

    double.change({ data: true });
    double.change();
    double.live(false);
    expect(changes).toEqual([{ data: true, recording: false, record: false }, { data: false, recording: false, record: false }]);
    expect(lives, 'live until the test says otherwise').toEqual([true, false]);

    stopChanges();
    stopLive();
    expect(double.listening()).toEqual({ changes: 0, live: 0 });
  });
});
