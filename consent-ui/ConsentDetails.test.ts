import { describe, expect, it } from 'vitest';
import { dependentsRollup } from './ConsentDetails';
import type { DependentCounts } from './NativeArguments';

const links = (n: number): DependentCounts => ({ total: { n } });
const none: DependentCounts = { total: { n: 0 } };
const noneButPartial: DependentCounts = { total: { n: 0 }, partial: true };
const linksButPartial = (n: number): DependentCounts => ({ total: { n }, partial: true });
const linksButBounded = (n: number): DependentCounts => ({ total: { n, atLeast: true } });
const notCounted: DependentCounts = { reason: 'notCounted' };

// A target is in one of three tallies. Confirmed with links: the graph counted at least one link to it, whatever else it did not read. Confirmed none: the graph counted none, read all of what it
// could, and was not stopped by a bound. Incomplete: the graph gave no count, or counted in part or to a bound. A target with links that were counted in part is in the first and in the third.
describe('what the counts of several targets say together', () => {
  it.each([
    { name: 'every target uncounted', all: [notCounted, notCounted, notCounted], text: 'No targets could be assessed.' },
    { name: 'every target missing its count', all: [undefined, undefined], text: undefined },
    { name: 'every target an exact none', all: [none, none, none], text: '0 of 3 targets have dependency links.' },
    { name: 'every target exact with links', all: [links(2), links(1)], text: '2 of 2 targets have dependency links.' },
    { name: 'exact links and exact none', all: [links(2), none, none], text: '1 of 3 targets have dependency links.' },
    { name: 'exact links and an uncounted target', all: [links(2), notCounted], text: 'At least 1 of 2 targets have dependency links; 1 not counted in full.' },
    { name: 'an uncounted target and an exact none', all: [none, notCounted], text: 'No target is confirmed to have dependency links; 1 not counted in full.' },
    { name: 'a none that was read in part', all: [noneButPartial, none], text: 'No target is confirmed to have dependency links; 1 not counted in full.' },
    { name: 'links that were counted in part are both with links and not in full', all: [linksButPartial(3), none], text: 'At least 1 of 2 targets have dependency links; 1 not counted in full.' },
    { name: 'links that were counted to a bound are both', all: [linksButBounded(50000), links(1), none], text: 'At least 2 of 3 targets have dependency links; 1 not counted in full.' },
    {
      name: 'every combination',
      all: [links(1), linksButPartial(2), linksButBounded(3), none, noneButPartial, notCounted],
      text: 'At least 3 of 6 targets have dependency links; 4 not counted in full.',
    },
    { name: 'one target, one count missing', all: [undefined, links(1)], text: 'At least 1 of 2 targets have dependency links; 1 not counted in full.' },
  ])('says $text for $name', ({ all, text }) => {
    expect(dependentsRollup(all)).toBe(text);
  });
});
