import { afterEach, describe, expect, it, vi } from 'vitest';
import type {
  Row,
  SearchAnswer,
} from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import type { ProblemsApi } from '../../../shell/panel/problems/hostProblems';
import { createProblemsList } from './list';
import { createHostProblems, publication } from './store';

// The window's view of the host's list, over a host that answers when the test says so.

const row = (id: string, over: Partial<Row> = {}): Row => ({
  id,
  source: 'checks',
  key: `f:${id}`,
  subject: { kind: 'connection', plugin: 'alpha', connection: 'c-1' },
  severity: 'error',
  label: `Label ${id}`,
  title: `The sentence of ${id}.`,
  targetName: 'north',
  firstSeen: '',
  lastSeen: '',
  count: 1,
  state: 'open',
  ...over,
});

const answer = (rows: Row[], over: Partial<SearchAnswer> = {}): SearchAnswer => ({
  rows,
  cursor: '',
  facets: { severity: [], category: [], connection: [], class: [], scope: [] },
  total: rows.length,
  unsure: 0,
  putAway: 0,
  open: rows.length,
  notes: 0,
  worst: rows[0]?.severity ?? '',
  leftOut: 0,
  revision: 1,
  reads: [],
  checking: false,
  ...over,
});

function host() {
  /** The reads of the badge, one row each, apart from the reads of the list. */
  const badges: Array<(found: SearchAnswer) => Promise<void>> = [];
  const asked: Array<{
    readonly query: string;
    readonly fold?: boolean;
    readonly group?: string;
    readonly causes?: boolean;
    readonly asOf?: number;
    done?: boolean;
    readonly reply: (found: SearchAnswer) => Promise<void>;
    readonly fail: (error: unknown) => Promise<void>;
  }> = [];
  const published: string[] = [];
  /** What the tab asked for while the list was not looked at. */
  const tabReads: Array<{ readonly query: string; readonly causes: boolean | undefined }> = [];
  const refusing = { publications: 0 };
  /** Publications that are out until the test ends them. */
  const out: Array<() => Promise<void>> = [];
  const holding = { publications: 0 };
  let changed = (): void => undefined;
  let reconnected = (): void => undefined;
  const api: ProblemsApi = {
    findings: async () => new Promise(() => undefined),
    resolved: async () => null,
    search: async (encoded) => {
      const { promise, resolve, reject } = Promise.withResolvers<SearchAnswer>();
      const after = async (): Promise<void> => {
        await Promise.resolve();
        await Promise.resolve();
        await Promise.resolve();
        await Promise.resolve();
      };

      const { query, limit, fold, group, causes, asOf } = JSON.parse(encoded) as {
        query: string;
        limit: number;
        fold?: boolean;
        group?: string;
        causes?: boolean;
        asOf?: number;
      };
      if (limit === 1) {
        tabReads.push({ query, causes });
        badges.push(async (found) => {
          resolve(found);
          await after();
        });
        return promise;
      }

      const read = {
        done: false,
        query,
        fold,
        group,
        causes,
        asOf,
        reply: async (found: SearchAnswer) => {
          read.done = true;
          resolve(found);
          await after();
        },
        fail: async (error: unknown) => {
          read.done = true;
          reject(error);
          await after();
        },
      };
      asked.push(read);
      return promise;
    },
    publish: async (encoded) => {
      if (refusing.publications > 0) {
        refusing.publications -= 1;
        throw new Error('refused');
      }

      published.push(encoded);
      if (holding.publications > 0) {
        holding.publications -= 1;
        const { promise, resolve } = Promise.withResolvers<void>();
        out.push(async () => {
          resolve();
          for (let turn = 0; turn < 4; turn += 1) {
            await Promise.resolve();
          }
        });
        await promise;
      }
    },
    onChange: (listener, again) => {
      changed = listener;
      reconnected = again;
      return () => {
        changed = () => undefined;
        reconnected = () => undefined;
      };
    },
  };
  return {
    api,
    asked,
    badges,
    tabReads,
    published,
    refusing,
    out,
    holding,
    change: () => {
      changed();
    },
    reconnect: () => {
      reconnected();
    },
  };
}

/** A window's problems with its tool on screen: what the window holds from its start, and the list its body reads. */
function problems(
  of: ReturnType<typeof host>,
  nameOfPlugin = (id: string) => (id === '' ? 'Omniview' : `The ${id}`),
  names: Record<string, string> = {},
) {
  const window = createHostProblems(of.api, nameOfPlugin, (_plugin, id) => names[id]);
  const list = createProblemsList(window);
  return {
    ...list,
    publish: window.publish,
    fixes: window.fixes,
    renamed: window.renamed,
    badge: () => window.getSnapshot().badge,
    attach: () => {
      const stop = window.attach();
      list.subscribe(() => undefined);
      return stop;
    },
  };
}

/** Every promise step that is due has run: a timer of no length is after them all. */
const settled = async (): Promise<void> =>
  new Promise((resolve) => {
    setTimeout(resolve, 0);
  });

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('the list the host keeps', () => {
  it('reads it when attached, without what was silenced, and names a row by its plugin', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    expect(of.asked.map((read) => read.query)).toEqual(['-is:snoozed -is:suppressed -is:note']);

    await of.asked[0].reply(answer([row('a'), row('u', { unknown: true })], { open: 1 }));

    const { rows, unsure, loaded } = store.getSnapshot();
    expect(rows.map((one) => [one.key, one.source.name, one.target])).toEqual([
      ['a', 'The alpha', 'north'],
    ]);
    expect(unsure.map((one) => one.key)).toEqual(['u']);
    expect(store.badge()).toEqual({
      kind: 'count',
      count: 1,
      tone: 'error',
      label: '1 problem, worst: error',
    });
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

  it('draws a row again when the only change is that it cannot be confirmed any more', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    await of.asked[0].reply(answer([row('a')]));
    const [before] = store.getSnapshot().rows;

    of.change();
    await of.asked[1].reply(answer([row('a', { stale: true })]));

    expect(store.getSnapshot().unsure[0]).not.toBe(before);
    expect(store.getSnapshot().unsure[0].state).toBe('not confirmed');
  });

  it('says a read failed, and never that the list is empty', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    await of.asked[0].fail(new Error('gone'));

    expect(store.getSnapshot()).toMatchObject({ failed: true, loaded: false, rows: [] });
  });

  it("sends the search as it is typed, shows no answer to an older one, and draws the host's refusal", async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    store.search('kind:x');
    await of.asked[0].reply(answer([row('stale')]));
    expect(store.getSnapshot().rows).toEqual([]);
    expect(of.asked[1].query).toBe('kind:x');

    await of.asked[1].fail(
      Object.assign(new Error('refused'), {
        cause: {
          type: 'omniview:validation',
          title: 'Invalid',
          status: 400,
          detail: 'Unknown key "kind".',
        },
      }),
    );

    expect(store.getSnapshot()).toMatchObject({
      query: 'kind:x',
      refusal: 'Unknown key "kind".',
      failed: false,
    });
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

describe('what the list says of itself', () => {
  it('asks for the number of a tab that is not looked at as the list asks for its rows, with what stands under its cause', () => {
    const of = host();
    createHostProblems(
      of.api,
      (id) => id,
      () => undefined,
    ).attach();
    expect(of.tabReads).toEqual([{ query: '-is:snoozed -is:suppressed -is:note', causes: true }]);
  });

  it('names the lost connections for the foot exactly while the tab has its quiet dot', async () => {
    vi.useFakeTimers({ now: new Date('2026-12-27T10:00:00Z') });
    const of = host();
    const store = createHostProblems(
      of.api,
      (id) => id,
      () => undefined,
    );
    store.attach();
    const both = () => [store.getSnapshot().badge?.kind, store.getSnapshot().lost];
    const lost = {
      open: 0,
      lost: '2026-12-27T10:00:00Z',
      lostConnections: [{ plugin: 'alpha', connection: 'b' }],
    };
    await of.badges[0](answer([], lost));
    await vi.advanceTimersByTimeAsync(3000);
    expect(both()).toEqual([undefined, undefined]);
    await vi.advanceTimersByTimeAsync(2000);
    expect(both()).toEqual(['dot', ['alpha\nb']]);
    of.change();
    await of.badges[1](answer([], { open: 0 }));
    expect(both()).toEqual([undefined, undefined]);
  });

  it('has no quiet dot of a loss that ended while the window was not attached', async () => {
    vi.useFakeTimers({ now: new Date('2026-12-27T10:00:00Z') });
    const of = host();
    const store = createHostProblems(
      of.api,
      (id) => id,
      () => undefined,
    );
    const detach = store.attach();
    await of.badges[0](
      answer([], {
        open: 0,
        lost: '2026-12-27T10:00:00Z',
        lostConnections: [{ plugin: 'alpha', connection: 'b' }],
      }),
    );
    await vi.advanceTimersByTimeAsync(5000);
    expect(store.getSnapshot().badge?.kind).toBe('dot');
    detach();
    store.attach();
    await of.badges[1](answer([], { open: 0 }));
    expect([store.getSnapshot().badge, store.getSnapshot().lost]).toEqual([undefined, undefined]);
  });

  it('waits 5 seconds once for a loss that lies ahead, as after a clock was set back', async () => {
    vi.useFakeTimers({ now: new Date('2026-12-27T10:00:00Z') });
    const of = host();
    const store = problems(of);
    store.attach();
    await of.asked[0].reply(answer([], { open: 0, lost: '2026-12-27T10:20:00Z' }));
    await vi.advanceTimersByTimeAsync(3000);
    of.change();
    await of.asked[1].reply(answer([], { open: 0, lost: '2026-12-27T10:20:00Z' }));
    await vi.advanceTimersByTimeAsync(2000);
    expect(store.badge()).toEqual({ kind: 'dot', tone: 'quiet', label: 'not everything read' });
  });

  it('says on the tab that not everything is read once a loss has lasted 5 seconds from its beginning, and no longer once all is read', async () => {
    vi.useFakeTimers({ now: new Date('2026-12-27T10:00:00Z') });
    const of = host();
    const store = problems(of);
    store.attach();
    // Lost 3 seconds before this window came: 2 are left.
    await of.asked[0].reply(answer([], { open: 0, lost: '2026-12-27T09:59:57Z' }));
    expect(store.badge()).toBeUndefined();
    await vi.advanceTimersByTimeAsync(1999);
    expect(store.badge()).toBeUndefined();
    await vi.advanceTimersByTimeAsync(1);
    expect(store.badge()).toEqual({ kind: 'dot', tone: 'quiet', label: 'not everything read' });
    of.change();
    await of.asked[1].reply(
      answer([row('a')], { open: 1, worst: 'error', lost: '2026-12-27T09:59:57Z' }),
    );
    expect(store.badge()).toEqual({
      kind: 'count',
      count: 1,
      tone: 'error',
      quiet: true,
      label: '1 problem, worst: error, not everything read',
    });
    of.change();
    await of.asked[2].reply(answer([row('a')], { open: 1, worst: 'error' }));
    expect(store.badge()).toEqual({
      kind: 'count',
      count: 1,
      tone: 'error',
      label: '1 problem, worst: error',
    });
  });

  it('counts the notes apart from the number of the tab', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    await of.asked[0].reply(answer([row('a')], { open: 1, notes: 30 }));
    expect([store.getSnapshot().open, store.getSnapshot().notes, store.badge()?.label]).toEqual([
      1,
      30,
      '1 problem, worst: error',
    ]);
  });

  it('counts what was not evaluated apart, says the same number on the tab, and says what was left out', async () => {
    const of = host();
    const store = problems(of);
    store.attach();

    await of.asked[0].reply(
      answer([row('a', { severity: 'warning' }), row('s', { stale: true })], {
        total: 7,
        unsure: 4,
        open: 3,
        leftOut: 2,
      }),
    );

    const { rows, unsure, total, unsureTotal, leftOut, answered } = store.getSnapshot();
    expect([
      rows.map((one) => one.key),
      unsure.map((one) => one.key),
      total,
      unsureTotal,
      leftOut,
      answered,
    ]).toEqual([['a'], ['s'], 7, 4, 2, '']);
    expect(store.badge()).toEqual({
      kind: 'count',
      count: 3,
      tone: 'warning',
      label: '3 problems, worst: warning',
    });
  });

  it('gives the tab and the list one number from one answer, whatever is searched for', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    await of.asked[0].reply(answer([row('a'), row('b')]));
    expect([store.badge()?.kind === 'count' && store.badge(), store.getSnapshot().open]).toEqual([
      { kind: 'count', count: 2, tone: 'error', label: '2 problems, worst: error' },
      2,
    ]);
    // What the tab asked for itself, before the list had answered, comes too late to say another number.
    await of.badges[0](answer([row('a')]));
    expect(store.badge()).toMatchObject({ count: 2 });

    of.change();
    expect(of.badges).toHaveLength(1);
    await of.asked[1].reply(answer([row('a'), row('b'), row('c')]));
    expect([store.badge(), store.getSnapshot().open]).toEqual([
      expect.objectContaining({ count: 3 }),
      3,
    ]);

    store.search('north');
    await of.asked[2].reply(answer([row('a')], { open: 3, worst: 'error', putAway: 1 }));
    expect(store.getSnapshot().putAway).toBe(1);
    expect([store.badge(), store.getSnapshot().open, store.getSnapshot().total]).toEqual([
      expect.objectContaining({ count: 3 }),
      3,
      1,
    ]);
  });

  it('counts for the tab without the list while the host refuses what is searched for', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    await of.badges[0](answer([row('a')]));
    await of.asked[0].reply(answer([row('a')]));
    store.search('is:what');
    await of.asked[1].fail(
      Object.assign(new Error('refused'), {
        cause: {
          type: 'omniview:validation',
          title: 'Invalid',
          status: 400,
          detail: 'Unknown word "what".',
        },
      }),
    );
    // The refused read was the list's word on what is open now: the tab asks for itself, and at each change after it.
    await of.badges[1](answer([row('a'), row('b')]));
    expect(store.badge()).toMatchObject({ count: 2 });
    of.change();
    await of.badges[2](answer([row('a'), row('b'), row('c')]));
    expect(store.badge()).toMatchObject({ count: 3 });
  });

  it('counts for the tab without the list when the list could not be read', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    await of.badges[0](answer([row('a')]));
    await of.asked[0].reply(answer([row('a')]));
    of.change();
    expect(of.badges).toHaveLength(1);
    await of.asked[1].fail(new Error('no host'));
    await of.badges[1](answer([row('a'), row('b')]));
    expect(store.badge()).toMatchObject({ count: 2 });
  });

  it('counts for the tab again when the list goes off the screen, whose last read may not have ended', async () => {
    const of = host();
    const window = createHostProblems(
      of.api,
      (id) => id,
      () => undefined,
    );
    const list = createProblemsList(window);
    window.attach();
    await of.badges[0](answer([row('a')]));
    const close = list.subscribe(() => undefined);
    await of.asked[0].reply(answer([row('a')]));
    of.change();
    close();
    await settled();
    await of.badges[1](answer([row('a'), row('b')]));
    expect(window.getSnapshot().badge).toMatchObject({ count: 2 });
    // The list's own answer comes last, and is the older.
    await of.asked[1].reply(answer([row('a')]));
    expect(window.getSnapshot().badge).toMatchObject({ count: 2 });
  });

  it('makes a row again when its state changes, and says the state', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    await of.asked[0].reply(answer([row('a')]));
    const [before] = store.getSnapshot().rows;

    of.change();
    await of.asked[1].reply(answer([row('a', { state: 'resolving' })]));

    expect(store.getSnapshot().rows[0]).not.toBe(before);
    expect(store.getSnapshot().rows[0].state).toBe('resolving');
  });

  it('names a plugin that the window does not list by what the row says of it', async () => {
    const of = host();
    const store = problems(of, (id) => id);
    store.attach();

    await of.asked[0].reply(answer([row('a', { sourceName: 'Alpha Cloud' }), row('b')]));

    expect(store.getSnapshot().rows.map((one) => one.source.name)).toEqual([
      'Alpha Cloud',
      'alpha',
    ]);
  });

  it('leads a resource row and a page row of the host to their pages', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    const address = { provider: 'p', type: 't', id: 'i-1', scope: [] };

    await of.asked[0].reply(
      answer([
        row('r', {
          subject: { kind: 'resource', plugin: 'alpha', connection: 'c-1', reference: { address } },
        }),
        row('h', { subject: { kind: 'page', page: 'dev-plugins' } }),
      ]),
    );

    expect(store.getSnapshot().rows.map((one) => one.subject)).toEqual([
      { kind: 'resource', plugin: 'alpha', connection: 'c-1', address },
      { kind: 'host', page: 'dev-plugins' },
    ]);
  });
});

describe('a read that fails', () => {
  it('ends with the next read that answers', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    await of.asked[0].fail(new Error('gone'));
    of.change();
    await of.asked[1].reply(answer([row('a')]));

    expect(store.getSnapshot()).toMatchObject({ failed: false, loaded: true });
  });

  it('is made again when asked to', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    await of.asked[0].fail(new Error('gone'));

    store.retry();

    expect(of.asked).toHaveLength(2);
  });

  it('is what a read that never answers becomes, so that a later change is read', async () => {
    vi.useFakeTimers();
    const of = host();
    const store = problems(of);
    store.attach();

    await vi.advanceTimersByTimeAsync(30_000);
    expect(store.getSnapshot().failed).toBe(true);

    of.change();
    expect(of.asked).toHaveLength(2);
  });
});

describe('what the window publishes, when it has to say it again', () => {
  const plugin = {
    key: 'plugin:a',
    severity: 'error',
    label: 'Stopped',
    title: 'Alpha stopped.',
    source: { id: 'a', name: 'Alpha' },
    target: 'Alpha',
    subject: { kind: 'plugin', plugin: 'a' },
  } as const;

  it('says it again after the host refused it', async () => {
    const of = host();
    const store = problems(of);
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    of.refusing.publications = 1;
    store.attach();
    store.publish('plugins', [plugin]);
    await settled();

    of.change();
    await settled();

    expect(of.published).toHaveLength(1);
  });

  it('says it again to a host that the window reconnected to, and not after a change of its list', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    store.publish('plugins', [plugin]);
    await settled();
    of.change();
    await settled();
    expect(of.published).toHaveLength(1);

    of.reconnect();
    await settled();

    expect(of.published).toEqual([of.published[0], of.published[0]]);
  });
});

describe('what the window publishes', () => {
  it('tells the host what a source says, once for what it says', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    const plugin = {
      key: 'plugin:a',
      severity: 'error',
      label: 'Stopped',
      title: 'Alpha stopped.',
      source: { id: 'a', name: 'Alpha' },
      target: 'Alpha',
      subject: { kind: 'plugin', plugin: 'a' },
    } as const;

    store.publish('activity', []);
    store.publish('plugins', [plugin]);
    store.publish('plugins', [plugin]);
    await settled();

    expect(of.published).toHaveLength(1);
    store.publish('plugins', []);
    await settled();
    expect(JSON.parse(of.published[1])).toEqual({ source: 'plugins', rows: [], gone: [] });
  });

  it('keeps each text within the bytes the host takes', () => {
    // Fewer units of UTF-16 than each bound, and more bytes of UTF-8.
    const long = '\u20ac'.repeat(100);
    const body = JSON.parse(
      publication('extensions', [
        {
          key: long,
          severity: 'warning',
          label: long,
          title: long.repeat(10),
          source: { id: 'a', name: long },
          target: long,
          subject: { kind: 'host', page: 'p' },
        },
      ]),
    ) as { rows: Array<Record<string, string>> };
    const size = (text: string): number => new TextEncoder().encode(text).length;

    expect(
      [
        size(body.rows[0].key),
        size(body.rows[0].label),
        size(body.rows[0].title),
        size(body.rows[0].sourceName),
        size(body.rows[0].targetName),
      ].every((bytes, index) => bytes <= [256, 256, 2048, 128, 128][index]),
    ).toBe(true);
    expect(body.rows[0].subject).toEqual({ kind: 'page', page: 'p' });
  });
});

describe('a publication that is out too long, or across a reconnect', () => {
  const plugin = {
    key: 'plugin:a',
    severity: 'error',
    label: 'Stopped',
    title: 'Alpha stopped.',
    source: { id: 'a', name: 'Alpha' },
    target: 'Alpha',
    subject: { kind: 'plugin', plugin: 'a' },
  } as const;

  it('is given up when the host never answers, so that a later one is made', async () => {
    vi.useFakeTimers();
    const failed = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const of = host();
    const store = problems(of);
    of.holding.publications = 1;
    store.attach();
    store.publish('plugins', [plugin]);

    await vi.advanceTimersByTimeAsync(30_000);
    store.publish('plugins', []);
    await vi.advanceTimersByTimeAsync(0);

    expect(of.published).toHaveLength(2);
    expect(failed.mock.calls).toEqual([
      ['[problems] could not publish what the window knows', new Error('The host did not answer.')],
    ]);
  });

  it('is not taken as told to the host that the window reconnected to', async () => {
    const of = host();
    const store = problems(of);
    of.holding.publications = 1;
    store.attach();
    store.publish('plugins', [plugin]);

    of.reconnect();
    await of.out[0]();

    expect(of.published).toEqual([of.published[0], of.published[0]]);
  });
});

describe('what bounds a read and a publication', () => {
  it('reads nothing more once nobody looks at the list', async () => {
    const of = host();
    const window = createHostProblems(
      of.api,
      (id) => id,
      () => undefined,
    );
    window.attach();
    const stop = createProblemsList(window).subscribe(() => undefined);
    of.change();

    stop();
    await of.asked[0].reply(answer([row('a')]));

    expect(of.asked).toHaveLength(1);
  });

  it('says nothing of the failure of a search that was replaced', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    store.search('kind:x');

    await of.asked[0].fail(new Error('gone'));

    expect(store.getSnapshot()).toMatchObject({ failed: false, refusal: undefined });
  });

  it('takes a refusal of the empty search for a list that was not read', async () => {
    const of = host();
    const store = problems(of);
    store.attach();

    await of.asked[0].fail(
      Object.assign(new Error('refused'), {
        cause: {
          type: 'omniview:validation',
          title: 'Invalid',
          status: 400,
          detail: 'Unknown key "kind".',
        },
      }),
    );

    expect(store.getSnapshot()).toMatchObject({ failed: true, refusal: undefined });
  });

  it('shows no answer that comes after its read was given up', async () => {
    vi.useFakeTimers();
    const of = host();
    const store = problems(of);
    store.attach();
    await vi.advanceTimersByTimeAsync(30_000);

    await of.asked[0].reply(answer([row('late')]));

    expect(store.getSnapshot()).toMatchObject({ failed: true, rows: [] });
  });

  it('publishes no more rows than the host takes', () => {
    const rows = Array.from(
      { length: 501 },
      (_, index) =>
        ({
          key: String(index),
          severity: 'info',
          label: 'l',
          title: 't',
          source: { id: 'a', name: 'A' },
          target: undefined,
          subject: undefined,
        }) as const,
    );

    const body = JSON.parse(publication('extensions', rows)) as { rows: unknown[] };

    expect(body.rows).toHaveLength(500);
  });
});

describe('the problems of one owner, which the host folds into one row', () => {
  const head = (id: string, members: number): Row =>
    row(id, {
      label: 'Cannot start',
      targetName: id,
      members,
      group: 'g1',
      typeName: 'Widget',
      labels: { owner: 'web', ownerKind: 'Set' },
    });

  it('is one row that says how many of what, under one key while the members come and go', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    expect(of.asked[0].fold).toBe(true);
    await of.asked[0].reply(answer([head('web-b', 2)], { total: 2 }));
    const [before] = store.getSnapshot().rows;
    expect([before.key, before.target, before.group]).toEqual([
      'group:g1',
      'web · 2 Widgets',
      { id: 'g1', count: 2, owner: 'web', things: 'Widgets', open: false },
    ]);

    of.change();
    // A member whose name sorts first joins: the host now lists the row under it.
    await of.asked[1].reply(answer([head('web-a', 3)], { total: 3 }));
    const [after] = store.getSnapshot().rows;
    expect([after.key, after.target]).toEqual(['group:g1', 'web · 3 Widgets']);
  });

  it('opens into its members, which follow it, and closes at once', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    await of.asked[0].reply(answer([head('web-a', 2), row('other')], { total: 3 }));

    store.toggle('g1');
    expect(store.getSnapshot().rows[0].group?.open).toBe(true);
    await of.asked[1].reply(answer([head('web-a', 2), row('other')], { total: 3 }));
    expect([of.asked[2].group, of.asked[2].query]).toEqual([
      'g1',
      '-is:snoozed -is:suppressed -is:note',
    ]);
    await of.asked[2].reply(answer([row('web-a'), row('web-b')]));
    expect(store.getSnapshot().rows.map((one) => [one.key, one.member === true])).toEqual([
      ['group:g1', false],
      ['web-a', true],
      ['web-b', true],
      ['other', false],
    ]);

    store.toggle('g1');
    expect(store.getSnapshot().rows.map((one) => one.key)).toEqual(['group:g1', 'other']);
  });
});

describe('which connection a problem is in', () => {
  const found = (id: string, connection: string, over: Partial<Row> = {}): Row =>
    row(id, {
      subject: { kind: 'resource', plugin: 'alpha', connection, reference: null },
      targetName: 'web-1',
      connectionName: connection,
      ...over,
    });
  const NAMES = { 'c-1': 'production', 'c-2': 'staging' };
  const read = (...connections: string[]) => ({
    reads: connections.map((connection) => ({ plugin: 'alpha', connection, answered: true })),
  });
  const listed = async (rows: Row[], over: Partial<SearchAnswer> = {}) => {
    const of = host();
    const store = problems(of, undefined, NAMES);
    store.attach();
    await of.asked[0].reply(answer(rows, over));
    return store;
  };

  const named = (store: ReturnType<typeof problems>) =>
    store.getSnapshot().rows.map((one) => [one.target, one.connection]);

  it('is named on every row while the checks read more than one connection, by the name a person knows it by and never by its id', async () => {
    const store = await listed(
      [found('a', 'c-1'), found('b', 'c-2'), found('c', 'c-9')],
      read('c-1', 'c-2'),
    );
    expect(named(store)).toEqual([
      ['web-1', 'production'],
      ['web-1', 'staging'],
      ['web-1', undefined],
    ]);
  });

  it('is not named while the rows and what the checks read are all of one connection', async () => {
    const store = await listed([found('a', 'c-1')], read('c-1'));
    expect(named(store)).toEqual([['web-1', undefined]]);
  });

  it('stays named when one of two fails: the rows, those that could not be evaluated too, are still of two', async () => {
    const store = await listed(
      [found('a', 'c-1'), found('b', 'c-2', { stale: true })],
      read('c-1'),
    );
    expect(
      [...store.getSnapshot().rows, ...store.getSnapshot().unsure].map((one) => one.connection),
    ).toEqual(['production', 'staging']);
  });

  it('is named where the only rows are of a connection that the checks no longer read, beside one that they do', async () => {
    const store = await listed([found('b', 'c-2', { stale: true })], read('c-1'));
    expect(store.getSnapshot().unsure.map((one) => one.connection)).toEqual(['staging']);
  });

  it('is named on a row that is about the connection itself, whether or not it has a target', async () => {
    const store = await listed([
      found('unread', 'c-1', {
        targetName: undefined,
        subject: { kind: 'connection', plugin: 'alpha', connection: 'c-1' },
      }),
      found('down', 'c-2', {
        targetName: 'staging',
        subject: { kind: 'connection', plugin: 'alpha', connection: 'c-2' },
      }),
    ]);
    expect(named(store)).toEqual([
      [undefined, 'production'],
      ['staging', 'staging'],
    ]);
  });

  it('is named on the row that stands for several', async () => {
    const store = await listed(
      [
        found('a', 'c-2', {
          members: 2,
          group: 'g1',
          typeName: 'Widget',
          labels: { owner: 'web' },
        }),
      ],
      read('c-1', 'c-2'),
    );
    expect(named(store)).toEqual([['web \u00b7 2 Widgets', 'staging']]);
    // It goes nowhere, and its tile is of that connection all the same.
    expect(store.getSnapshot().rows[0]).toMatchObject({
      subject: undefined,
      connectionOf: { plugin: 'alpha', key: 'c-2' },
    });
  });
});

describe('a list with no row while the checks have not first answered', () => {
  it('says so until the host says that they have', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    const waited = (connection: string) => ({ plugin: 'alpha', connection, answered: false });
    await of.asked[0].reply(answer([], { checking: true, reads: [waited('c-1'), waited('c-2')] }));
    expect(store.getSnapshot().checking).toBe('Checking 2 connections');
    of.change();
    await of.asked[1].reply(answer([]));
    expect(store.getSnapshot().checking).toBeUndefined();
  });
});

describe('a row whose check has a fix', () => {
  it('is said to have one, and is made again when that changes', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    await of.asked[0].reply(answer([row('a', { fixable: true }), row('b')]));
    const [before] = store.getSnapshot().rows;
    expect(store.getSnapshot().rows.map((one) => one.fixable)).toEqual([true, undefined]);

    of.change();
    await of.asked[1].reply(answer([row('a'), row('b')]));

    expect(store.getSnapshot().rows[0]).not.toBe(before);
    expect(store.getSnapshot().rows[0].fixable).toBeUndefined();
  });
});

describe('causes in the list', () => {
  const head = (over: Partial<Row> = {}): Row =>
    row('node', {
      targetName: 'node-7',
      under: 2,
      group: 'under:node',
      underWorst: 'fatal',
      ...over,
    });

  it('asks for causes, keeps a row’s place under its head by asking as of the first answer, and folds anew when the search changes, not when a head is pressed', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    expect(of.asked[0]).toMatchObject({ causes: true, asOf: undefined });
    await of.asked[0].reply(answer([row('a'), row('b')], { revision: 7 }));
    of.change();
    expect(of.asked[1]).toMatchObject({ causes: true, asOf: 7 });
    await of.asked[1].reply(
      answer([row('a', { cause: { name: 'node-7' } }), row('b'), head()], {
        revision: 9,
        underTotal: 2,
      }),
    );
    expect(store.getSnapshot().rows.map((one) => one.key)).toEqual(['a', 'b', 'node']);
    expect(store.getSnapshot().rows[0].cause).toMatchObject({ name: 'node-7' });
    expect(store.getSnapshot().under).toBe(2);

    // A head that is pressed folds nothing anew: no row moves from under the pointer.
    store.toggle('under:node');
    expect(of.asked[2]).toMatchObject({ causes: true, asOf: 7 });
    await of.asked[2].reply(answer([head()], { revision: 9 }));
    expect(of.asked[3]).toMatchObject({ group: 'under:node', fold: true, causes: true });
    await of.asked[3].reply(answer([row('c')]));
    const { rows } = store.getSnapshot();
    expect(rows.map((one) => [one.key, one.member ?? false])).toEqual([
      ['node', false],
      ['c', true],
    ]);
    expect(rows[0].group).toMatchObject({
      id: 'under:node',
      count: 2,
      under: true,
      open: true,
      worst: 'fatal',
    });
    expect(rows[0].severity).toBe('error');

    store.search('severity:error');
    await of.asked[3].reply(answer([row('c')]));
    expect(of.asked.at(-1)).toMatchObject({ query: 'severity:error', asOf: undefined });
  });

  it('lists under a head its unconfirmed members too, and none that is still a row of its own', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    store.toggle('under:node');
    await of.asked[0].reply(answer([head(), row('a')], { revision: 1 }));
    await of.asked[1].reply(answer([row('a'), row('u', { unknown: true })]));

    expect(store.getSnapshot().rows.map((one) => one.key)).toEqual(['node', 'u', 'a']);
  });

  it('says how many problems it is not known of whether they have a cause', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    await of.asked[0].reply(
      answer([row('a')], {
        revision: 3,
        causesNotRead: [{ reason: 'the type is denied', problems: 40 }],
      }),
    );

    expect(store.getSnapshot().notRead).toEqual([
      'Causes not read: 40 problems, the type is denied',
    ]);
  });
});

describe('a cause that is no problem', () => {
  it('says what is wrong with it, in its row and where it is the cause', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    await of.asked[0].reply(
      answer([
        row('thing', {
          label: 'Secret',
          targetName: 'db-password',
          under: 2,
          group: 'thing:s',
          thing: { typeName: 'Secret', state: 'missing' },
        }),
        row('a', { cause: { name: 'db-password', label: 'Secret', state: 'incomplete' } }),
      ]),
    );

    const [thing, one] = store.getSnapshot().rows;
    expect([thing.label, one.cause?.label]).toEqual(['Missing Secret', 'Incomplete Secret']);
  });
});

describe('a member at another depth', () => {
  it('stands at the depth it has now, not at the one it had in another list', async () => {
    const of = host();
    const store = problems(of);
    const head = row('node', { under: 1, group: 'under:node' });
    const fold = row('fold', { group: 'under:node|split', members: 3, typeName: 'Worker' });
    const depth = () => store.getSnapshot().rows.find((one) => one.key === 'p')?.deep ?? false;
    store.attach();
    store.toggle('under:node|split');
    store.toggle('under:node');
    /** Answers the reads until the list has what it asked for: the list, the members of the head, those of the folded row. */
    const listed = async (under: Row[]) => {
      for (let turn = 0; turn < 6 && of.asked.some((read) => !read.done); turn += 1) {
        const read = of.asked.find((one) => !one.done)!;
        await read.reply(
          answer(
            read.group === undefined ? [head] : read.group === 'under:node' ? under : [row('p')],
            { revision: 1 },
          ),
        );
      }
    };

    await listed([fold]);
    expect(depth()).toBe(true);
    of.change();
    await listed([row('p')]);
    expect(depth()).toBe(false);
    of.change();
    await listed([fold]);
    expect(depth()).toBe(true);
  });
});

describe('what is under a problem, asked for from its sheet', () => {
  it('folds the list anew and opens it, so that a late head shows what it counts', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    await of.asked[0].reply(answer([row('node')], { revision: 7 }));

    store.showUnder('under:node');

    expect(of.asked.at(-1)).toMatchObject({ causes: true, asOf: undefined });
    await of.asked
      .at(-1)!
      .reply(answer([row('node', { under: 2, group: 'under:node' })], { revision: 9 }));
    expect(of.asked.at(-1)).toMatchObject({ group: 'under:node' });
    await of.asked.at(-1)!.reply(answer([row('member')], { revision: 9 }));
    expect(store.getSnapshot().rows[0].group).toMatchObject({ open: true });
  });
});

describe('a head that came late, with all its problems still rows of their own', () => {
  it('says how many of the rows are under it', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    const thing = { name: 'prod', label: 'Needs sign-in' };
    const other = { id: 'node', name: 'node-7', label: 'Node is not ready' };
    await of.asked[0].reply(
      answer([
        row('a', { cause: thing }),
        row('under:prod', {
          label: 'Needs sign-in',
          targetName: 'prod',
          thing: { state: 'needs-sign-in' },
        }),
        row('b', { cause: thing, members: 3, group: 'fold' }),
        row('guess', { cause: { ...thing, probable: true } }),
        row('c', { cause: other }),
        row('node', { label: 'Node is not ready', targetName: 'node-7' }),
      ]),
    );

    expect(store.getSnapshot().rows.map((one) => one.inList)).toEqual([
      undefined,
      4,
      undefined,
      undefined,
      undefined,
      1,
    ]);
  });
});

describe('what is under a problem, asked for during a search that keeps it out', () => {
  it('takes the search away, so that there is something to open', async () => {
    const of = host();
    const store = problems(of);
    store.attach();
    await of.asked[0].reply(answer([row('node')]));
    store.search('node-7');
    await of.asked.at(-1)!.reply(answer([row('node')]));

    store.showUnder('under:node');

    expect(of.asked.at(-1)).toMatchObject({ query: of.asked[0].query, causes: true });
    expect(store.getSnapshot().query).toBe('');
  });
});
