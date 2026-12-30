import { expect, it } from 'vitest';
import { projectPalette } from '../../../plugins/host/actions/project/palette';
import type { ActionItemV1 } from '../../../plugins/host/actions/types';
import { commands, makePalette, page } from './testing';
import type { Candidate } from './types';

// The measurements of the palette, made only where they are asked for (OMNIVIEW_ACTION_BASELINE=1). Nothing here decides by the clock in the unit suite: what a keystroke costs on screen is timed by the nightly probe
// (`ui-next/shell/probes/palette-perf.mjs`), and what the palette does while a provider has not answered is asserted as behaviour in `async.test.ts`.

const BOUND = 100;
const QUERIES: ReadonlyArray<readonly [number, string]> = [
  [1, 't'],
  [3, 'tog'],
  [8, 'toggle p'],
];

// The budget is the job's `Action benchmarks` (pr.yml), which requires this test to have passed: a runner that is busy must not turn the unit suite red.
it.runIf(process.env.OMNIVIEW_ACTION_BASELINE === '1')(
  'answers keystrokes within budget with 10,000 local candidates including 2,000 host actions',
  () => {
    const target = { pluginID: 'fixture', route: { connection: 'west' } };
    const items: ActionItemV1[] = Array.from({ length: 2_000 }, (_, index) => {
      const id = `inspect-${index}`;
      return {
        ref: { action: id, target },
        descriptor: {
          id,
          label: `Toggle panel sample ${index}`,
          description: '',
          icon: 'box',
          scope: 'connection',
          effect: 'read',
          streaming: false,
        },
      };
    });
    const receipts = new Map(items.map((item, index) => [item, index]));
    // One command in five carries a chord its owner suggests: a thousand of them ride along in the candidate set the keystroke ranks.
    const staticCommands = commands(5_000).map((candidate, index): Candidate =>
      index % 5 === 0
        ? { ...candidate, suggestion: { chord: 'Mod+Alt+R', accept: { id: 'host.action.accept' } } }
        : candidate,
    );
    const pages = Array.from({ length: 3_000 }, (_, index) =>
      page(`page-${index}`, `Workspace ${index}`),
    );
    const { palette } = makePalette();
    try {
      palette.registerProvider({
        id: 'host:commands',
        plugin: 'host',
        section: 'commands',
        match: (_query, scope) => [...staticCommands, ...projectPalette(items, scope, receipts)],
      });
      palette.registerProvider({
        id: 'host:pages',
        plugin: 'host',
        section: 'goto',
        match: () => pages,
      });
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
  },
);

// Report the whole local store query path, not activation or a remote search. No action catalog is projected into the palette here.
it.runIf(process.env.OMNIVIEW_ACTION_BASELINE === '1')(
  'action baseline: 10,000 mixed local palette candidates',
  () => {
    const catalogs = [
      { section: 'commands', candidates: commands(5_000) },
      {
        section: 'goto',
        candidates: Array.from({ length: 3_000 }, (_, index) =>
          page(
            `page-${index}`,
            index % 5 === 0 ? `Toggle panel workspace ${index}` : `Workspace ${index}`,
          ),
        ),
      },
      {
        section: 'settings',
        candidates: Array.from({ length: 2_000 }, (_, index): Candidate => ({
          id: `setting-${index}`,
          kind: 'setting',
          title: index % 5 === 0 ? `Toggle panel colour ${index}` : `Colour ${index}`,
          route: { plugin: 'host', contribution: 'settings' },
          reveal: { key: `appearance.option-${index}` },
        })),
      },
    ] as const;
    const { palette, errors } = makePalette();
    const matchCalls = { commands: 0, goto: 0, settings: 0 };
    let publications = 0;
    try {
      for (const { section, candidates } of catalogs) {
        expect(
          palette.registerProvider({
            id: `host:${section}`,
            plugin: 'host',
            section,
            match: () => {
              matchCalls[section] += 1;
              return candidates;
            },
          }).ok,
        ).toBe(true);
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
          expect(snapshot.rows.map((row) => row.kind)).toEqual(
            expect.arrayContaining(['command', 'page', 'setting']),
          );
        }
      }

      expect(errors).toEqual([]);
      console.log(
        `ACTION_BASELINE ${JSON.stringify({
          scenario: 'palette-local-store',
          candidates: Object.fromEntries(
            catalogs.map(({ section, candidates }) => [section, candidates.length]),
          ),
          warmupRounds,
          timedRounds,
          queries,
          matchCalls,
          publications,
        })}`,
      );
    } finally {
      palette.dispose();
    }
  },
  30_000,
);
