import { describe, expect, it } from 'vitest';
import { searchWords as wordsOf } from '@omniviewdev/kit';
import { projectPalette } from '../../../plugins/host/actions/project/palette';
import type { ActionItemV1 } from '../../../plugins/host/actions/types';
import { rank } from './rank';
import { commands, makePalette, page, resource } from './testing';
import type { Candidate, Provider } from './types';

// Performance: ranking is local only for what is small and static, and it must not be felt. Ten thousand commands ranked for a 1-, 3- and 8-character query (the pure ranking, and the
// whole path of a keystroke through the store), a provider that returns five thousand rows, and a provider that takes 300 ms of REAL time while the user keeps typing. The bounds are
// generous (a laptop measures a tenth of them): a shared runner is several times slower, and the fastest of three runs is compared with the bound, as the tab model's `perf.test.ts` does.

const BOUND = 100;
const QUERIES: ReadonlyArray<readonly [number, string]> = [
  [1, 't'],
  [3, 'tog'],
  [8, 'toggle p'],
];

const fastest = (run: () => void, tries = 3): number => {
  let best = Number.POSITIVE_INFINITY;
  for (let attempt = 0; attempt < tries; attempt += 1) {
    const start = performance.now();
    run();
    best = Math.min(best, performance.now() - start);
  }

  return best;
};

describe('ten thousand static commands', () => {
  const all = commands(10_000);

  for (const [length, query] of QUERIES) {
    it(`rank a ${String(length)}-character query (${JSON.stringify(query)}) in under ${String(BOUND)} ms`, () => {
      const words = wordsOf(query);
      const found = rank([{ owner: 'host:commands', candidates: all }], words, 6);
      expect(found.total).toBeGreaterThan(0);
      expect(found.hits).toHaveLength(6);
      expect(fastest(() => rank([{ owner: 'host:commands', candidates: all }], words, 6))).toBeLessThan(BOUND);
    });

    it(`answer a keystroke of ${String(length)} characters through the store in under ${String(BOUND)} ms, with the rows ready`, () => {
      const provider: Provider = { id: 'host:commands', plugin: 'host', section: 'commands', match: () => all };
      const times: number[] = [];
      for (let attempt = 0; attempt < 3; attempt += 1) {
        const f = makePalette();
        f.palette.registerProvider(provider);
        f.palette.open();
        const start = performance.now();
        f.palette.setQuery(query);
        times.push(performance.now() - start);
        expect(f.palette.getSnapshot().rows.length).toBeGreaterThan(0);
      }

      expect(Math.min(...times)).toBeLessThan(BOUND);
    });
  }

  it('rank fifty keystrokes in a row, each of them a new query, without a keystroke over the bound', () => {
    const f = makePalette();
    f.palette.registerProvider({ id: 'host:commands', plugin: 'host', section: 'commands', match: () => all });
    f.palette.open();
    const typed = 'toggle panel sidebar terminal log session view editor task';
    const slowest = Math.max(
      ...Array.from({ length: 50 }, (_, index) => {
        const start = performance.now();
        f.palette.setQuery(typed.slice(0, index + 1));
        return performance.now() - start;
      }),
    );
    expect(slowest).toBeLessThan(BOUND * 2);
  });
});

it('answers keystrokes within budget with 10,000 local candidates including 2,000 host actions', () => {
  const target = { pluginID: 'fixture', route: { connection: 'west' } };
  const items: ActionItemV1[] = Array.from({ length: 2_000 }, (_, index) => {
    const id = `inspect-${index}`;
    return {
      ref: { action: id, target },
      descriptor: {
        id, label: `Toggle panel sample ${index}`, description: '', icon: 'box',
        scope: 'connection', effect: 'read', streaming: false,
      },
    };
  });
  const receipts = new Map(items.map((item, index) => [item, index]));
  // One command in five carries a chord its owner suggests: a thousand of them ride along in the candidate set the keystroke ranks.
  const staticCommands = commands(5_000).map((candidate, index): Candidate => (index % 5 === 0 ? { ...candidate, suggestion: { chord: 'Mod+Alt+R', accept: { id: 'host.action.accept' } } } : candidate));
  const pages = Array.from({ length: 3_000 }, (_, index) => page(`page-${index}`, `Workspace ${index}`));
  const { palette } = makePalette();
  try {
    palette.registerProvider({
      id: 'host:commands', plugin: 'host', section: 'commands',
      match: (_query, scope) => [...staticCommands, ...projectPalette(items, scope, receipts)],
    });
    palette.registerProvider({ id: 'host:pages', plugin: 'host', section: 'goto', match: () => pages });
    palette.open();
    for (const [, query] of QUERIES) {
      const times = Array.from({ length: 3 }, () => {
        palette.setQuery('');
        const start = performance.now();
        palette.setQuery(query);
        return performance.now() - start;
      });
      expect(Math.min(...times)).toBeLessThan(BOUND);
    }

    palette.setQuery('toggle panel sample 1999');
    expect(palette.getSnapshot().rows[0]?.title.text).toBe('Toggle panel sample 1999');
  } finally {
    palette.dispose();
  }
});

// Report the whole local store query path, not activation or a remote search. No action catalog is projected into the palette here.
it.runIf(process.env.OMNIVIEW_ACTION_BASELINE === '1')('action baseline: 10,000 mixed local palette candidates', () => {
  const catalogs = [
    { section: 'commands', candidates: commands(5_000) },
    { section: 'goto', candidates: Array.from({ length: 3_000 }, (_, index) =>
      page(`page-${index}`, index % 5 === 0 ? `Toggle panel workspace ${index}` : `Workspace ${index}`),
    ) },
    { section: 'settings', candidates: Array.from({ length: 2_000 }, (_, index): Candidate => ({
      id: `setting-${index}`, kind: 'setting',
      title: index % 5 === 0 ? `Toggle panel colour ${index}` : `Colour ${index}`,
      route: { plugin: 'host', contribution: 'settings' }, reveal: { key: `appearance.option-${index}` },
    })) },
  ] as const;
  const { palette, errors } = makePalette();
  const matchCalls = { commands: 0, goto: 0, settings: 0 };
  let publications = 0;
  try {
    for (const { section, candidates } of catalogs) {
      expect(palette.registerProvider({
        id: `host:${section}`, plugin: 'host', section,
        match: () => {
          matchCalls[section] += 1;
          return candidates;
        },
      }).ok).toBe(true);
    }

    palette.subscribe(() => {
      publications += 1;
    });
    palette.open();
    const warmupRounds = 5;
    const timedRounds = 30;
    const queries = QUERIES.map(([, query]) => ({ query, samplesMs: [] as number[] }));
    // Rotate all three queries so no sample measures setting the same query twice.
    for (let round = 0; round < warmupRounds; round += 1) {
      for (const { query } of queries) {
        palette.setQuery(query);
      }
    }

    matchCalls.commands = matchCalls.goto = matchCalls.settings = publications = 0;
    for (let round = 0; round < timedRounds; round += 1) {
      for (const { query, samplesMs } of queries) {
        const start = performance.now();
        palette.setQuery(query);
        const snapshot = palette.getSnapshot();
        samplesMs.push(performance.now() - start);
        expect(snapshot.query).toBe(query);
        expect(snapshot.rows.map(row => row.kind)).toEqual(expect.arrayContaining(['command', 'page', 'setting']));
      }
    }

    expect(errors).toEqual([]);
    console.log(`ACTION_BASELINE ${JSON.stringify({
      scenario: 'palette-local-store',
      candidates: Object.fromEntries(catalogs.map(({ section, candidates }) => [section, candidates.length])),
      warmupRounds, timedRounds, queries, matchCalls, publications,
    })}`);
  } finally {
    palette.dispose();
  }
}, 30_000);

describe('a provider that returns five thousand rows', () => {
  it('is cut to twenty and checked for those twenty alone: the answer costs next to nothing', async () => {
    const f = makePalette();
    const big: Candidate[] = Array.from({ length: 5000 }, (_, index) => resource(`r${String(index)}`, `cart-${String(index)}`));
    f.palette.registerProvider({ id: 'stack:big', plugin: 'stack', section: { id: 'big', title: 'Big' }, search: async () => Promise.resolve(big) });
    f.palette.open({ kind: 'goto' });
    f.palette.setQuery('cart');
    const start = performance.now();
    await f.clock.advance(300);
    expect(performance.now() - start).toBeLessThan(BOUND);
    const snapshot = f.palette.getSnapshot();
    expect(snapshot.rows).toHaveLength(20);
    expect(snapshot.sources[0]).toMatchObject({ rows: 20, limited: 5000, state: 'limited' });
  });
});

describe('a provider that takes 300 ms of real time', () => {
  it('never blocks a keystroke: every keystroke returns at once and the rows come when the provider answers', async () => {
    const f = makePalette({ scheduler: undefined });
    let calls = 0;
    f.palette.registerProvider({ id: 'host:commands', plugin: 'host', section: 'commands', match: () => commands(10_000) });
    f.palette.registerProvider({
      id: 'stack:slow',
      plugin: 'stack',
      section: { id: 'slow', title: 'Slow' },
      search: async (query, _scope, signal) =>
        new Promise<Candidate[]>((resolve, reject) => {
          calls += 1;
          const timer = setTimeout(() => {
            resolve([resource(`${query}-api`, `${query}-api`)]);
          }, 300);
          signal.addEventListener(
            'abort',
            () => {
              clearTimeout(timer);
              reject(Object.assign(new Error('Aborted'), { name: 'AbortError' }));
            },
            { once: true },
          );
        }),
    });
    f.palette.open();
    const slowest: number[] = [];
    let typed = '';
    for (const character of 'toggle panel') {
      typed += character;
      const start = performance.now();
      f.palette.setQuery(typed);
      slowest.push(performance.now() - start);
      await new Promise<void>((resolve) => {
        setTimeout(resolve, 10);
      });
    }

    expect(Math.max(...slowest)).toBeLessThan(BOUND);
    // Typed quickly (10 ms apart, under the 150 ms debounce): one request, for the last query, and none of the rows are its yet.
    expect(f.palette.getSnapshot().sections.some((section) => section.id === 'stack:slow' && section.rows.some((row) => !row.inert))).toBe(false);
    await new Promise<void>((resolve) => {
      setTimeout(resolve, 600);
    });
    expect(calls).toBe(1);
    expect(f.palette.getSnapshot().rows.some((row) => row.title.text === 'toggle panel-api')).toBe(true);
    f.palette.dispose();
  });
});

// Aliases (C1e) are one more field to read for a candidate that has any: ten thousand candidates that each carry three, ranked for the same queries and through the store, in the same bound as the commands above.
describe('ten thousand static candidates that carry aliases', () => {
  const aliased = commands(10_000).map((candidate, index): Candidate => ({ ...candidate, aliases: `a${String(index)} ${candidate.title.split(' ')[0]?.slice(0, 2).toLowerCase() ?? 'x'}${String(index % 100)} tog${String(index % 10)}` }));

  for (const [length, query] of QUERIES) {
    it(`rank a ${String(length)}-character query (${JSON.stringify(query)}) in under ${String(BOUND)} ms`, () => {
      const words = wordsOf(query);
      const found = rank([{ owner: 'host:commands', candidates: aliased }], words, 6);
      expect(found.total).toBeGreaterThan(0);
      expect(found.hits).toHaveLength(6);
      expect(fastest(() => rank([{ owner: 'host:commands', candidates: aliased }], words, 6))).toBeLessThan(BOUND);
    });
  }

  it('puts the candidate an alias names first, among ten thousand', () => {
    const found = rank([{ owner: 'host:commands', candidates: aliased }], wordsOf('a4242'), 6);
    expect(found.hits[0]?.candidate.id).toBe('cmd.4242');
    expect(found.hits[0]?.score).toBe(600);
  });

  it('answers a keystroke through the store in under the bound, with the rows ready', () => {
    const times: number[] = [];
    for (let attempt = 0; attempt < 3; attempt += 1) {
      const f = makePalette();
      f.palette.registerProvider({ id: 'host:commands', plugin: 'host', section: 'commands', match: () => aliased });
      f.palette.open();
      const start = performance.now();
      f.palette.setQuery('tog');
      times.push(performance.now() - start);
      expect(f.palette.getSnapshot().rows.length).toBeGreaterThan(0);
    }

    expect(Math.min(...times)).toBeLessThan(BOUND);
  });
});
