import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { parseInstant } from '@omniviewdev/kit';
import type { GraphNeighbourhood } from '@omniviewdev/runtime/models';
import { describe, expect, it } from 'vitest';
import { applyChanges, type Changes } from './delta';

// The cases of the hub (`backend/pkg/graphquery/delta_golden_test.go` writes the file from what the hub answers): a neighbourhood, the changes the hub tells of what happened next, and the neighbourhood it answers then. The applier either makes the second answer from the
// first and the changes, exactly, or says that the graph is to be read again; and for the cases that say `readAgain` it must say so, whatever it could have made of them.

type Case = {
  readonly name: string;
  readonly steps: number;
  readonly maxNodes: number;
  readonly links: boolean;
  readonly since: string;
  readonly readAgain: boolean;
  readonly before: GraphNeighbourhood;
  readonly changes: Changes;
  readonly after: GraphNeighbourhood;
  readonly why: string;
};

const cases = JSON.parse(readFileSync(resolve(__dirname, '../../../backend/pkg/graphquery/testdata/deltaCases.json'), 'utf8')) as readonly Case[];
const MOST = 250;

/** All that a window draws of a neighbourhood: each resource with how it stands, and each relationship by its ends and what it says. The instants a relationship began and ended are the history's. */
function stateOf(read: GraphNeighbourhood): { readonly nodes: readonly string[]; readonly edges: readonly string[]; readonly truncation: unknown } {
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
  };
}

describe('the applier against what the hub answers', () => {
  it('holds every kind of case: the file is not empty, and has some of each', () => {
    expect(cases.length).toBeGreaterThanOrEqual(10);
    expect(cases.some((held) => held.readAgain)).toBe(true);
    expect(cases.some((held) => !held.readAgain)).toBe(true);
  });

  it.each(cases.map((held) => [held.name, held] as const))('%s', (_name, held) => {
    const done = applyChanges(held.before, [held.changes], { after: parseInstant(held.since), steps: held.steps, most: held.maxNodes === 0 ? MOST : held.maxNodes, links: held.links });

    if (held.readAgain) {
      expect(done.kind, `must read again: ${held.why}`).toBe('again');
      return;
    }

    expect(done.kind, `is made from the changes: ${held.why}`).toBe('applied');
    if (done.kind === 'applied') {
      expect(stateOf(done.read)).toEqual(stateOf(held.after));
    }
  });
});
