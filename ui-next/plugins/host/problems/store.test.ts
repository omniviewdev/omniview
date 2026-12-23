import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Row, SearchAnswer } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import type { ProblemsApi } from './api';
import { createHostProblems, publication } from './store';

// The window's view of the host's list, over a host that answers when the test says so.

const row = (id: string, over: Partial<Row> = {}): Row => ({
  id, source: 'checks', key: `f:${id}`, subject: { kind: 'connection', plugin: 'alpha', connection: 'c-1' }, severity: 'error', label: `Label ${id}`, title: `The sentence of ${id}.`,
  targetName: 'north', firstSeen: '', lastSeen: '', count: 1, state: 'open', ...over,
}) as Row;

const answer = (rows: Row[], over: Partial<SearchAnswer> = {}): SearchAnswer => ({
  rows, cursor: '', facets: { severity: [], category: [], connection: [], class: [], scope: [] }, total: rows.length, badge: 0, warnings: 0, leftOut: 0, revision: 1, ...over,
}) as SearchAnswer;

function host() {
  const asked: Array<{ readonly query: string; readonly reply: (found: SearchAnswer) => Promise<void>; readonly fail: (error: unknown) => Promise<void> }> = [];
  const published: string[] = [];
  let changed = (): void => undefined;
  const api: ProblemsApi = {
    search: (encoded) => {
      const { promise, resolve, reject } = Promise.withResolvers<SearchAnswer>();
      const after = async (): Promise<void> => {
        await Promise.resolve();
        await Promise.resolve();
      };

      asked.push({
        query: (JSON.parse(encoded) as { query: string }).query,
        reply: async (found) => {
          resolve(found);
          await after();
        },
        fail: async (error) => {
          reject(error);
          await after();
        },
      });
      return promise;
    },
    publish: async (encoded) => {
      published.push(encoded);
    },
    onChange: (listener) => {
      changed = listener;
      return () => {
        changed = () => undefined;
      };
    },
  };
  return { api, asked, published, change: () => {
    changed(); 
  } };
}

const problems = (of: ReturnType<typeof host>) => createHostProblems(of.api, (id) => (id === '' ? 'Omniview' : `The ${id}`));

afterEach(() => {
  vi.restoreAllMocks();
});

describe('the list the host keeps', () => {
  it('reads it when attached, without what was silenced, and names a row by its plugin', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    expect(of.asked.map((read) => read.query)).toEqual(['-is:snoozed -is:suppressed']);

    await of.asked[0].reply(answer([row('a'), row('u', { unknown: true })], { badge: 1 }));

    const { rows, unsure, badge, loaded } = store.getSnapshot();
    expect(rows.map((one) => [one.key, one.source.name, one.target])).toEqual([['a', 'The alpha', 'north']]);
    expect(unsure.map((one) => one.key)).toEqual(['u']);
    expect(badge).toEqual({ kind: 'count', count: 1, label: '1 error' });
    expect(loaded).toBe(true);
  });

  it('has one read out however often the host says it changed, and reads once more after it', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    for (let change = 0; change < 20; change += 1) {
      of.change();
    }

    expect(of.asked).toHaveLength(1);
    await of.asked[0].reply(answer([row('a')]));
    expect(of.asked).toHaveLength(2);
    await of.asked[1].reply(answer([row('a')]));
    expect(of.asked).toHaveLength(2);
  });

  it('keeps each row that says what it said, and tells nobody of a read that says the same', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    await of.asked[0].reply(answer([row('a'), row('b')]));
    const before = store.getSnapshot();
    const told = vi.fn();
    store.subscribe(told);

    of.change();
    await of.asked[1].reply(answer([row('a'), row('b')], { revision: 2 }));
    expect(store.getSnapshot()).toBe(before);
    expect(told).not.toHaveBeenCalled();

    of.change();
    await of.asked[2].reply(answer([row('a'), row('b', { title: 'Another sentence.' })]));
    expect(store.getSnapshot().rows[0]).toBe(before.rows[0]);
    expect(store.getSnapshot().rows[1]).not.toBe(before.rows[1]);
  });

  it('says a read failed, and never that the list is empty', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    await of.asked[0].fail(new Error('gone'));

    expect(store.getSnapshot()).toMatchObject({ failed: true, loaded: false, rows: [] });
  });

  it('sends the search as it is typed, shows no answer to an older one, and draws the host\'s refusal', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    store.search('kind:x');
    await of.asked[0].reply(answer([row('stale')]));
    expect(store.getSnapshot().rows).toEqual([]);
    expect(of.asked[1].query).toBe('kind:x');

    await of.asked[1].fail(Object.assign(new Error('refused'), { cause: { type: 'omniview:validation', title: 'Invalid', status: 400, detail: 'Unknown key "kind".' } }));

    expect(store.getSnapshot()).toMatchObject({ query: 'kind:x', refusal: 'Unknown key "kind".', failed: false });
  });

  it('gives a firing alert the fixes offered for its record', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    await of.asked[0].reply(answer([row('a', { source: 'alerts', key: 'alert:r-1' }), row('b')]));
    const fixes = [{ label: 'Restart', run: vi.fn() }];

    store.fixes(new Map([['r-1', fixes]]));

    expect(store.getSnapshot().rows.map((one) => one.fixes)).toEqual([fixes, undefined]);
  });
});

describe('what the window publishes', () => {
  it('tells the host what a source says, once for what it says', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    const plugin = { key: 'plugin:a', severity: 'error', label: 'Stopped', title: 'Alpha stopped.', source: { id: 'a', name: 'Alpha' }, target: 'Alpha', subject: { kind: 'plugin', plugin: 'a' } } as const;

    store.publish('activity', []);
    store.publish('plugins', [plugin]);
    store.publish('plugins', [plugin]);
    await Promise.resolve();

    expect(of.published).toHaveLength(1);
    store.publish('plugins', []);
    await Promise.resolve();
    expect(JSON.parse(of.published[1])).toEqual({ source: 'plugins', rows: [], gone: [] });
  });

  it('keeps each text within the bytes the host takes', () => {
    // Fewer units of UTF-16 than each bound, and more bytes of UTF-8.
    const long = '\u20ac'.repeat(100);
    const body = JSON.parse(publication('extensions', [{ key: long, severity: 'warning', label: long, title: long.repeat(10), source: { id: 'a', name: long }, target: long, subject: { kind: 'host', page: 'p' } }])) as { rows: Array<Record<string, string>> };
    const size = (text: string): number => new TextEncoder().encode(text).length;

    expect([size(body.rows[0].key), size(body.rows[0].label), size(body.rows[0].title), size(body.rows[0].sourceName), size(body.rows[0].targetName)].every((bytes, index) => bytes <= [256, 256, 2048, 128, 128][index])).toBe(true);
    expect(body.rows[0].subject).toEqual({ kind: 'page', page: 'p' });
  });
});
