import { vi } from 'vitest';
import { createNoticesStore } from '../../core/notices';
import {
  createActivityFeed,
  type ActivityFeed,
  type ActivityFeedControl,
  type ActivityRecordLike,
} from '../../panel/activity';
import { createOperations } from '../../panel/operations';
import { names, task } from '../../panel/operations/testing';
import { segmentsOf, tally } from '../model';
import { createRunTeller } from './source';

// What the tests of the toasts of runs drive: the real stores over runs that a test begins and ends, on fake timers. Two windows are two of these over one host.

export const START = Date.UTC(2026, 11, 25, 12);
const iso = (at: number): string => new Date(at).toISOString();

export type Take = NonNullable<ActivityFeed['takeNotices']>;
export const all: Take = async (ids) => ({ mine: ids, later: [] });

/** The activity service, as every window sees it. */
export function host() {
  let records: readonly ActivityRecordLike[] = [];
  const windows = new Set<ActivityFeedControl>();
  const push = (next: readonly ActivityRecordLike[]): void => {
    records = next;
    windows.forEach((control) => {
      control.push(records);
    });
  };

  const put = (change: Partial<ActivityRecordLike> & { readonly id: string }): void => {
    push(records.map((record) => (record.id === change.id ? { ...record, ...change } : record)));
  };

  return {
    put,
    join: (control: ActivityFeedControl) => {
      windows.add(control);
      control.push(records);
    },
    markRead: vi.fn(async (ids: readonly string[]) => {
      ids.forEach((id) => {
        put({ id, visibility: { read: true } });
      });
    }),
    clear: vi.fn(async (id: string) => {
      put({ id, visibility: { read: false, toastDismissed: true } });
    }),
    restore: vi.fn(async (id: string) => {
      put({ id, visibility: { read: false, toastDismissed: false } });
    }),
    begin: (id: string, more: Partial<ActivityRecordLike> = {}) => {
      push([
        ...records,
        { ...task(id, { title: id, createdAt: iso(Date.now()) }), actor: { kind: 'you' }, ...more },
      ]);
    },
    end: (id: string, state: 'failed' | 'succeeded' | 'unknown' = 'failed') => {
      put({ id, finishedAt: iso(Date.now()), task: { state, cancellation: 'unsupported' } });
    },
    remove: (id: string) => {
      push(records.filter((record) => record.id !== id));
    },
  };
}

export function follow({
  take = vi.fn(all),
  sight = new Set<string>(),
  on = host(),
}: {
  readonly take?: ReturnType<typeof vi.fn<Take>>;
  readonly sight?: Set<string>;
  readonly on?: ReturnType<typeof host>;
} = {}) {
  const nothing = async () => undefined;
  const showQuestion = vi.fn(async () => ({ shown: true, another: false }));
  const control = createActivityFeed({
    cancel: nothing,
    markRead: on.markRead,
    clear: on.clear,
    restore: on.restore,
    showQuestion,
  });
  const operations = createOperations({ feed: control.feed, resolve: names().resolve });
  operations.attach();
  const store = createNoticesStore();
  const refused = vi.fn<(count: number, what: 'clear' | 'undo') => void>();
  const runs = createRunTeller({
    operations,
    notices: store,
    take,
    refused,
    inSight: ({ id }) => sight.has(id),
  });
  const detach = runs.attach();
  on.join(control);
  return {
    ...on,
    runs,
    store,
    take,
    detach,
    showQuestion,
    refused,
    toasts: () =>
      store
        .getSnapshot()
        .toasts.items.map(
          ({ record, summary }) => record?.title ?? `${String(summary?.count)} more`,
        ),
    /** Each row of the list: its title, and whether it is unread. */
    rows: () => store.getSnapshot().recent.map(({ title, unread }) => [title, unread]),
    bar: () =>
      segmentsOf(
        tally(operations.getSnapshot(), { count: 0, running: [], recent: [] }),
        runs.told(),
      ).map(({ text }) => text),
  };
}

export const wait = async (ms: number) => vi.advanceTimersByTimeAsync(ms);

/** The window goes out of sight, or comes back. */
export function show(isVisible: boolean): void {
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue(isVisible ? 'visible' : 'hidden');
  document.dispatchEvent(new Event('visibilitychange'));
}
