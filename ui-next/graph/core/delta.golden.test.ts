import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { parseInstant } from '@omniviewdev/kit';
import type { GraphNeighbourhood } from '@omniviewdev/runtime/models';
import { describe, expect, it } from 'vitest';
import { readsAgain, type Changes } from './delta';

// The corpus of the hub (`backend/pkg/graphquery/delta_golden_test.go` writes the files from what the hub answers): a neighbourhood, the changes the hub tells of what happened next, and the neighbourhood it answers then. It is the reason the page applies no change itself: in
// several of the cases the changes do not say what the second answer is (a relationship beyond the walk that a modification opens, a resource that two sweeps reach at two distances, the marks the answer carries). So the expectation of every case is the same: the page reads again.

type Case = {
  readonly name: string;
  readonly since: string;
  readonly readAgain: boolean;
  readonly before: GraphNeighbourhood;
  readonly changes: Changes;
  readonly after: GraphNeighbourhood;
  readonly why: string;
};

const load = (name: string): readonly Case[] =>
  JSON.parse(
    readFileSync(resolve(__dirname, '../../../backend/pkg/graphquery/testdata', name), 'utf8'),
  ) as readonly Case[];
const files = {
  'a page of changes that was read': load('deltaCases.json'),
  'a delta of a watch that follows links': load('deltaCasesLinked.json'),
  'a delta of a watch, for a resource at the last step': load('deltaCasesDepth.json'),
  'a delta of a watch, for a resource that two sweeps reach': load('deltaCasesCycle.json'),
} as const;

describe.each(Object.entries(files))(
  'the page against what the hub answers: %s',
  (_name, cases) => {
    it.each(cases.map((held) => [held.name, held] as const))('%s', (_case, held) => {
      expect(held.readAgain, 'the corpus says that the page reads again for every case').toBe(true);
      expect(readsAgain([held.changes], parseInstant(held.since)), `reads again: ${held.why}`).toBe(
        true,
      );
      if (
        held.changes.settled !== undefined &&
        held.changes.settled !== '' &&
        (held.changes.keys ?? []).length === 0
      ) {
        expect(
          readsAgain([held.changes], parseInstant(held.changes.settled)),
          'and a read that is complete up to the instant of the page covers it',
        ).toBe(false);
      }
    });
  },
);

it('says what the hub tells of a resource at the last step, or reached by two sweeps, that gains a relationship beyond the walk: the modification alone, with no relationship and no cut, while a read gains the mark that the walk goes on', () => {
  for (const held of [
    ...files['a delta of a watch, for a resource at the last step'],
    ...files['a delta of a watch, for a resource that two sweeps reach'],
  ]) {
    expect(
      held.changes.nodes.map(({ kind }) => kind),
      held.name,
    ).toEqual(['modified']);
    expect(
      held.changes.edges,
      `${held.name}: the relationship is beyond the walk, and the page does not tell it`,
    ).toEqual([]);
    expect(held.changes.truncation.truncated, `${held.name}: and the page is not cut`).toBe(false);
    expect(held.before.truncation.truncated).toBe(false);
    expect(
      held.after.truncation,
      `${held.name}: a read says that the walk goes on past its last step`,
    ).toEqual({ truncated: true, causes: ['depth'] });
  }
});

it('holds a case where the graph is the same after the change, and the page reads again for it all the same', () => {
  const same = files['a delta of a watch that follows links'].filter(
    (held) =>
      JSON.stringify(held.before.nodes.map((entry) => [entry.resource.addressKey, entry.depth])) ===
        JSON.stringify(held.after.nodes.map((entry) => [entry.resource.addressKey, entry.depth])) &&
      held.before.edges.length === held.after.edges.length,
  );
  expect(same.length).toBeGreaterThanOrEqual(1);
  for (const held of same) {
    expect(readsAgain([held.changes], parseInstant(held.since)), held.name).toBe(true);
  }
});
