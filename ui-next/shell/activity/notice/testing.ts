import { vi } from 'vitest';
import { createActivityFeed, type ActivityFeed, type ActivityRecordLike } from '../../panel/activity';
import { createOperations } from '../../panel/operations';
import { names, task } from '../../panel/operations/testing';
import type { OpenSubject } from '../../panel/subject';
import { segmentsOf, tally } from '../model';
import { lineOf } from './model';
import { createRunNotices } from './store';

// What the tests of the notice drive: the real store over runs that a test begins and ends, on fake timers.

export const START = Date.UTC(2026, 11, 25, 12);
const iso = (at: number): string => new Date(at).toISOString();

export type Take = NonNullable<ActivityFeed['takeNotices']>;
export const all: Take = async (ids) => ({ mine: ids, later: [] });

export function follow({ take = vi.fn(all), sight = new Set<string>() }: { readonly take?: ReturnType<typeof vi.fn<Take>>; readonly sight?: Set<string> } = {}) {
  let records: readonly ActivityRecordLike[] = [];
  const nothing = async () => undefined;
  const markRead = vi.fn(async (ids: readonly string[]) => {
    ids.forEach((id) => {
      put({ id, visibility: { read: true } });
    });
  });
  const control = createActivityFeed({ cancel: nothing, markRead, clear: nothing, restore: nothing });
  const operations = createOperations({ feed: control.feed, resolve: names().resolve });
  operations.attach();
  const open = vi.fn<OpenSubject>();
  const sources = new Set<string>();
  const heard = new Set<() => void>();
  const muted = { has: (source: string) => sources.has(source), subscribe: (listener: () => void) => {
    heard.add(listener);
    return () => {
      heard.delete(listener);
    };
  } };
  const runs = createRunNotices({ operations, take, muted, inSight: ({ id }) => sight.has(id), open });
  const said: string[] = [];
  runs.subscribe(() => {
    const now = runs.getSnapshot();
    const line = now === undefined ? '' : lineOf(now);
    if (line !== (said.at(-1) ?? '')) {
      said.push(line);
    }
  });
  function put(change: Partial<ActivityRecordLike> & { readonly id: string }): void {
    records = records.map((record) => (record.id === change.id ? { ...record, ...change } : record));
    control.push(records);
  }

  return {
    runs, said, take, open, markRead, put,
    /** Mutes the plugin of every run, or lets it be heard again. */
    mute: (on: boolean) => {
      if (on) {
        sources.add('alpha');
      } else {
        sources.clear();
      }

      heard.forEach((listener) => {
        listener();
      });
    },
    begin: (id: string, more: Partial<ActivityRecordLike> = {}) => {
      records = [...records, { ...task(id, { title: id, createdAt: iso(Date.now()) }), actor: { kind: 'you' }, ...more }];
      control.push(records);
    },
    end: (id: string, state: 'failed' | 'succeeded' | 'unknown' = 'failed') => {
      put({ id, finishedAt: iso(Date.now()), task: { state, cancellation: 'unsupported' } });
    },
    line: () => {
      const now = runs.getSnapshot();
      return now === undefined ? undefined : lineOf(now);
    },
    bar: () => segmentsOf(tally(operations.getSnapshot(), { count: 0, running: [], recent: [] }), runs.told()).map(({ text }) => text),
  };
}

export const wait = async (ms: number) => vi.advanceTimersByTimeAsync(ms);

/** The window goes out of sight, or comes back. */
export function show(isVisible: boolean): void {
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue(isVisible ? 'visible' : 'hidden');
  document.dispatchEvent(new Event('visibilitychange'));
}
