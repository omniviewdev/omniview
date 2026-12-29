import { describe, expect, it } from 'vitest';
import { makeNotices } from '../../../shell/core/notices/testing';
import { WEBVIEW_NOTICES, watchWebviewNotices, type WebviewNoticeSource } from './webviewNotice';

// The host tells the window when its webview is in trouble: a page that stopped answering offers a reload, a window that keeps crashing says so and offers nothing.

function source() {
  const handlers = new Set<(data: unknown) => void>();
  const subscribe: WebviewNoticeSource = (handler) => {
    handlers.add(handler);
    return () => {
      handlers.delete(handler);
    };
  };

  return {
    subscribe,
    send: (data: unknown) => {
      for (const handler of [...handlers]) {
        handler(data);
      }
    },
    listeners: () => handlers.size,
  };
}

describe('the webview notices', () => {
  it('offers Reload window for an unresponsive page, and the action reloads', () => {
    const notices = makeNotices();
    const events = source();
    let reloads = 0;
    watchWebviewNotices(events.subscribe, notices.store, () => {
      reloads += 1;
    });

    events.send({ kind: 'unresponsive' });

    const [record, ...others] = notices.store.getSnapshot().recent;
    expect(others).toEqual([]);
    expect(record).toMatchObject({
      title: WEBVIEW_NOTICES.unresponsive.title,
      severity: 'warning',
      initiator: 'system',
    });
    expect(record?.actions.map((action) => action.label)).toEqual(['Reload window']);
    expect(reloads).toBe(0);
    notices.store.run(record?.id ?? '', 'reload');
    expect(reloads).toBe(1);
  });

  it('says that the window keeps crashing, with no action', () => {
    const notices = makeNotices();
    const events = source();
    watchWebviewNotices(events.subscribe, notices.store, () => undefined);

    events.send({ kind: 'crash_loop' });

    const [record] = notices.store.getSnapshot().recent;
    expect(record).toMatchObject({ title: 'Omniview’s window keeps crashing', severity: 'error' });
    expect(record?.actions).toHaveLength(0);
  });

  it('keeps a repeat of the same notice quiet', () => {
    const notices = makeNotices();
    const events = source();
    watchWebviewNotices(events.subscribe, notices.store, () => undefined);

    events.send({ kind: 'unresponsive' });
    events.send({ kind: 'unresponsive' });

    expect(notices.store.getSnapshot().recent).toHaveLength(1);
  });

  it('ignores data that is no known notice, and stops listening when asked', () => {
    const notices = makeNotices();
    const events = source();
    const stop = watchWebviewNotices(events.subscribe, notices.store, () => undefined);

    for (const data of [undefined, null, 'unresponsive', {}, { kind: 'other' }, { kind: 3 }]) {
      events.send(data);
    }

    expect(notices.store.getSnapshot().recent).toEqual([]);

    stop();
    expect(events.listeners()).toBe(0);
    events.send({ kind: 'crash_loop' });
    expect(notices.store.getSnapshot().recent).toEqual([]);
  });
});
