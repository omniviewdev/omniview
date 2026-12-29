import { describe, expect, it } from 'vitest';
import { makeNotices } from '../../../shell/core/notices/testing';
import {
  CRASH_NOTICES,
  crashNoticeOf,
  watchCrashNotices,
  type CrashNoticeHost,
  type CrashSendResult,
} from './crashNotice';

// What the host tells the window about the crash reports of earlier launches, per consent level (plans/05 section 2.5). The host decides the kind; the window words it and runs the answers.

const NONE: CrashSendResult = { sent: 0, coalesced: 0, deferred: 0, failed: 0 };

function rig(over: Partial<{ pending: unknown; send: CrashSendResult; sendError: Error }> = {}) {
  const handlers = new Set<(data: unknown) => void>();
  const calls: string[] = [];
  const host: CrashNoticeHost = {
    pending: async () => over.pending,
    subscribe: (handler) => {
      handlers.add(handler);
      return () => {
        handlers.delete(handler);
      };
    },
    send: async (ids) => {
      calls.push(`send ${ids.join(',')}`);
      if (over.sendError !== undefined) {
        throw over.sendError;
      }

      return over.send ?? { ...NONE, sent: ids.length };
    },
    dismiss: async (ids) => {
      calls.push(`dismiss ${ids.join(',')}`);
    },
    acknowledge: async () => {
      calls.push('acknowledge');
    },
    startWithoutPlugins: async () => {
      calls.push('safe start');
    },
    openReport: async (id) => {
      calls.push(`report ${id}`);
    },
  };
  const notices = makeNotices();
  return {
    host,
    notices,
    calls,
    send: (data: unknown) => {
      for (const handler of [...handlers]) {
        handler(data);
      }
    },
    listeners: () => handlers.size,
    shown: () => notices.store.getSnapshot().recent,
  };
}

const flush = async (): Promise<void> => {
  await Promise.resolve();
  await Promise.resolve();
  await Promise.resolve();
};

function actionLabels(
  record: { readonly actions: ReadonlyArray<{ readonly label: string }> } | undefined,
): string[] {
  return record?.actions.map((action) => action.label) ?? [];
}

describe('the crash notice, per level', () => {
  it('off and local: says it quit last time, and offers Report a problem… and Dismiss', () => {
    const t = rig();
    watchCrashNotices(t.host, t.notices.store);
    t.send({ kind: 'quit', count: 1, ids: ['a'] });

    const [record, ...others] = t.shown();
    expect(others).toEqual([]);
    expect(record).toMatchObject({
      title: 'Omniview quit unexpectedly last time.',
      initiator: 'system',
    });
    expect(actionLabels(record)).toEqual(['Report a problem…', 'Dismiss']);
  });

  it('off and local: Report a problem… opens the report on the newest crash and keeps the reports; Dismiss removes them', async () => {
    const t = rig();
    watchCrashNotices(t.host, t.notices.store);
    t.send({ kind: 'quit', count: 2, ids: ['new', 'old'] });
    const id = t.shown()[0]?.id ?? '';

    t.notices.store.run(id, 'report');
    await flush();
    expect(t.calls).toEqual(['report new']);

    const other = rig();
    watchCrashNotices(other.host, other.notices.store);
    other.send({ kind: 'quit', count: 2, ids: ['new', 'old'] });
    other.notices.store.run(other.shown()[0]?.id ?? '', 'dismiss');
    await flush();
    expect(other.calls).toEqual(['dismiss new,old']);
  });

  it('crash and above, auto-send off: asks to send, with Review…, Send and Don’t send', () => {
    const t = rig();
    watchCrashNotices(t.host, t.notices.store);
    t.send({ kind: 'ask', count: 1, ids: ['a'] });

    const [record] = t.shown();
    expect(record).toMatchObject({ title: 'Omniview quit unexpectedly. Send a crash report?' });
    expect(actionLabels(record)).toEqual(['Review…', 'Send', 'Don’t send']);
  });

  it('crash and above, auto-send off: several reports are one notice with the count', () => {
    const t = rig();
    watchCrashNotices(t.host, t.notices.store);
    t.send({ kind: 'ask', count: 3, ids: ['c', 'b', 'a'] });

    expect(t.shown()).toHaveLength(1);
    expect(t.shown()[0]?.title).toBe('Omniview quit unexpectedly. Send 3 crash reports?');
  });

  it('Review… opens the report on the newest crash; Send sends every id and thanks; Don’t send removes them', async () => {
    const review = rig();
    watchCrashNotices(review.host, review.notices.store);
    review.send({ kind: 'ask', count: 2, ids: ['new', 'old'] });
    review.notices.store.run(review.shown()[0]?.id ?? '', 'review');
    await flush();
    expect(review.calls).toEqual(['report new']);

    const send = rig();
    watchCrashNotices(send.host, send.notices.store);
    send.send({ kind: 'ask', count: 2, ids: ['new', 'old'] });
    send.notices.store.run(send.shown()[0]?.id ?? '', 'send');
    await flush();
    expect(send.calls).toEqual(['send new,old']);
    expect(send.shown().map((record) => record.title)).toContain(CRASH_NOTICES.sent.title);

    const skip = rig();
    watchCrashNotices(skip.host, skip.notices.store);
    skip.send({ kind: 'ask', count: 1, ids: ['a'] });
    skip.notices.store.run(skip.shown()[0]?.id ?? '', 'skip');
    await flush();
    expect(skip.calls).toEqual(['dismiss a']);
  });

  it('Send that the limits held back says the report is kept, and a Send that failed says so', async () => {
    const held = rig({ send: { ...NONE, deferred: 1 } });
    watchCrashNotices(held.host, held.notices.store);
    held.send({ kind: 'ask', count: 1, ids: ['a'] });
    held.notices.store.run(held.shown()[0]?.id ?? '', 'send');
    await flush();
    expect(held.shown().map((record) => record.title)).toContain(CRASH_NOTICES.kept.title);

    const broken = rig({ sendError: new Error('down') });
    watchCrashNotices(broken.host, broken.notices.store);
    broken.send({ kind: 'ask', count: 1, ids: ['a'] });
    broken.notices.store.run(broken.shown()[0]?.id ?? '', 'send');
    await flush();
    expect(broken.shown().map((record) => record.title)).toContain(CRASH_NOTICES.failed.title);
  });

  it('a kept or failed crash send offers Report… on the newest report', async () => {
    const held = rig({ send: { ...NONE, deferred: 1 } });
    watchCrashNotices(held.host, held.notices.store);
    held.send({ kind: 'ask', count: 1, ids: ['a'] });
    held.notices.store.run(held.shown()[0]?.id ?? '', 'send');
    await flush();
    const kept = held.shown().find((record) => record.title === CRASH_NOTICES.kept.title);
    held.notices.store.run(kept?.id ?? '', 'report');
    await flush();
    expect(held.calls).toContain('report a');
  });

  it('crash and above, auto-send on: the host sends no notice, and the window shows none', async () => {
    const t = rig({ pending: { kind: '', count: 0, ids: [] } });
    watchCrashNotices(t.host, t.notices.store);
    await flush();

    expect(t.shown()).toEqual([]);
  });

  it('a crash loop, at any level: offers Start without plugins, Report a problem… and Dismiss', async () => {
    const t = rig();
    watchCrashNotices(t.host, t.notices.store);
    t.send({ kind: 'loop', count: 3, ids: ['c', 'b', 'a'] });

    const [record] = t.shown();
    expect(record).toMatchObject({
      title: 'Omniview keeps quitting unexpectedly',
      severity: 'error',
    });
    expect(actionLabels(record)).toEqual(['Start without plugins', 'Report a problem…', 'Dismiss']);

    t.notices.store.run(record?.id ?? '', 'safe');
    await flush();
    expect(t.calls).toEqual(['safe start']);
    expect(t.shown().map((r) => r.title)).toContain(CRASH_NOTICES.safeNext.title);

    t.notices.store.run(record?.id ?? '', 'dismiss');
    await flush();
    expect(t.calls).toEqual(['safe start', 'acknowledge']);
  });

  it('a loop whose reports were all sent still opens the report with no crash preselected', async () => {
    const t = rig();
    watchCrashNotices(t.host, t.notices.store);
    t.send({ kind: 'loop', count: 1, ids: [] });
    t.notices.store.run(t.shown()[0]?.id ?? '', 'report');
    await flush();

    expect(t.calls).toEqual(['report ']);
  });
});

describe('how the window hears the host', () => {
  it('shows the notice that was waiting when the page loaded, and shows an event and the same waiting notice once', async () => {
    const t = rig({ pending: { kind: 'ask', count: 1, ids: ['a'] } });
    watchCrashNotices(t.host, t.notices.store);
    await flush();
    t.send({ kind: 'ask', count: 1, ids: ['a'] });

    expect(t.shown()).toHaveLength(1);
  });

  it('ignores data that is no known notice, and stops listening when asked', () => {
    const t = rig();
    const stop = watchCrashNotices(t.host, t.notices.store);
    for (const data of [
      undefined,
      null,
      'quit',
      {},
      { kind: 'other' },
      { kind: 3 },
      { kind: '' },
    ]) {
      t.send(data);
    }

    expect(t.shown()).toEqual([]);
    stop();
    expect(t.listeners()).toBe(0);
    t.send({ kind: 'loop', count: 3, ids: [] });
    expect(t.shown()).toEqual([]);
  });

  it('reads a notice leniently: a bad count or ids fall back to what the ids say', () => {
    expect(crashNoticeOf({ kind: 'ask', count: 0, ids: ['a', 3, '', 'b'] })).toEqual({
      kind: 'ask',
      count: 2,
      ids: ['a', 'b'],
    });
    expect(crashNoticeOf({ kind: 'quit' })).toEqual({ kind: 'quit', count: 1, ids: [] });
  });
});
