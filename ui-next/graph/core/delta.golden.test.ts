import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { parseInstant } from '@omniviewdev/kit';
import type { GraphNeighbourhood } from '@omniviewdev/runtime/models';
import { describe, expect, it } from 'vitest';
import { applyChanges, type Changes } from './delta';

// The cases of the hub (`backend/pkg/graphquery/delta_golden_test.go` writes the files from what the hub answers): a neighbourhood, the changes the hub tells of what happened next, and the neighbourhood it answers then. The applier either keeps the graph, which must then be exactly the
// hub's second answer, or says that the graph is to be read again; and for the cases that say `readAgain` it must say so, whatever it could have made of them. Two files: the cases of a page of changes that was read, and the cases of a watch that follows links, as the page asks for them,
// whose deltas tell the changes of keys.

type Case = {
  readonly name: string;
  readonly steps: number;
  readonly since: string;
  readonly readAgain: boolean;
  readonly before: GraphNeighbourhood;
  readonly changes: Changes;
  readonly after: GraphNeighbourhood;
  readonly why: string;
};

const load = (name: string): readonly Case[] => JSON.parse(readFileSync(resolve(__dirname, '../../../backend/pkg/graphquery/testdata', name), 'utf8')) as readonly Case[];
const files = {
  'a page of changes that was read': load('deltaCases.json'),
  'a delta of a watch that follows links': load('deltaCasesLinked.json'),
  'a delta of a watch, for a resource at the last step': load('deltaCasesDepth.json'),
} as const;

/** All that a window draws of a neighbourhood: each resource with how it stands, and each relationship by its ends and what it says. The instants a relationship began and ended are the history's. */
function stateOf(read: GraphNeighbourhood): { readonly nodes: readonly string[]; readonly edges: readonly string[]; readonly truncation: unknown; readonly coverage: unknown } {
  const key = (index: number): string => {
    const held = read.nodes[index];
    return held === undefined ? '?' : held.stub === undefined || held.stub === null ? held.resource.addressKey : `stub ${String(index)}`;
  };

  return {
    nodes: read.nodes.map((held) => `${held.stub === undefined || held.stub === null ? held.resource.addressKey : 'stub'} depth ${String(held.depth)} ${held.state} unresolved ${String(held.unresolved)} incarnation ${held.resource.reference.incarnation ?? ''}`).sort(),
    edges: read.edges
      .map((held) => `${key(held.source)} > ${key(held.target)} ${held.type} ${held.label} ${held.sense ?? ''} ${held.origin ?? ''} ${JSON.stringify(held.via ?? null)} ${String(held.conflict ?? false)} ${JSON.stringify(held.attributes ?? null)}`)
      .sort(),
    truncation: read.truncation,
    coverage: read.coverage,
  };
}

describe.each(Object.entries(files))('the applier against what the hub answers: %s', (_name, cases) => {
  it('holds cases that keep the graph and cases that read again', () => {
    expect(cases.some((held) => held.readAgain)).toBe(true);
    expect(cases.length).toBeGreaterThan(1);
  });

  it.each(cases.map((held) => [held.name, held] as const))('%s', (_case, held) => {
    const done = applyChanges(held.before, [held.changes], { after: parseInstant(held.since), steps: held.steps });

    if (held.readAgain) {
      expect(done.kind, `must read again: ${held.why}`).toBe('again');
      return;
    }

    expect(done.kind, `keeps the graph: ${held.why}`).toBe('applied');
    if (done.kind === 'applied') {
      expect(stateOf(done.read)).toEqual(stateOf(held.after));
    }
  });
});

it('says what the hub tells of a resource at the last step that gains a relationship beyond it: the modification alone, with no relationship and no cut, while a read gains the mark that the walk goes on', () => {
  for (const held of files['a delta of a watch, for a resource at the last step']) {
    expect(held.changes.nodes.map(({ kind }) => kind), held.name).toEqual(['modified']);
    expect(held.changes.edges, `${held.name}: the relationship is beyond the walk, and the page does not tell it`).toEqual([]);
    expect(held.changes.truncation.truncated, `${held.name}: and the page is not cut`).toBe(false);
    expect(held.before.truncation.truncated).toBe(false);
    expect(held.after.truncation, `${held.name}: a read says that the walk goes on past its last step`).toEqual({ truncated: true, causes: ['depth'] });
  }
});

it('keeps the graph for a modification of a held resource that the watch tells, and for nothing that the hub changes the graph by', () => {
  const kept = Object.values(files).flat().filter((held) => !held.readAgain);
  expect(kept.length).toBeGreaterThanOrEqual(1);
  for (const held of kept) {
    expect(stateOf(held.before), `${held.name}: what is kept is what the hub answers`).toEqual(stateOf(held.after));
  }
});
