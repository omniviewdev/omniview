import { describe, expect, it } from 'vitest';
import type { ResourceAddress } from '../resource/v2/domain';
import type { GraphHistoryPopulation } from '../resource/v2/graph-history';
import { coverageUnitsOf, populationOf, resourceKeyOf, scopeKeyOf, sortedScope, unobservedSet } from './historyScope';

const address = (type: string, id: string, scope: ReadonlyArray<readonly [string, string]> = []): ResourceAddress => ({
  provider: 'plugin',
  authority: 'north-authority',
  type,
  scope: scope.map(([dimension, value]) => ({ dimension, value })),
  id,
});

describe('the scope key', () => {
  it('is the entries in order of dimension, each as `dimension=value`, joined by &', () => {
    expect(scopeKeyOf([])).toBe('');
    expect(scopeKeyOf([{ dimension: 'region', value: 'checkout' }])).toBe('region=checkout');
    expect(scopeKeyOf([{ dimension: 'zone', value: 'a' }, { dimension: 'region', value: 'b' }])).toBe('region=b&zone=a');
  });

  // The cases Go's url.Values.Encode writes: letters, digits and `-_.~` stay, a space is `+`, everything else is percent-encoded in upper case, byte by byte.
  it('is escaped as the host writes it, so that it equals the key a read names a population by', () => {
    expect(scopeKeyOf([{ dimension: 'a b', value: 'x y' }])).toBe('a+b=x+y');
    expect(scopeKeyOf([{ dimension: 'k', value: 'a~b-c_d.e' }])).toBe('k=a~b-c_d.e');
    expect(scopeKeyOf([{ dimension: 'k', value: 'a*b&c=d/é' }])).toBe('k=a%2Ab%26c%3Dd%2F%C3%A9');
  });

  it('does not reorder what it is given', () => {
    const scope = [{ dimension: 'b', value: '1' }, { dimension: 'a', value: '2' }];
    expect(sortedScope(scope).map((entry) => entry.dimension)).toEqual(['a', 'b']);
    expect(scope[0]?.dimension).toBe('b');
  });
});

describe('a resource’s keys', () => {
  it('are the same for the same address whatever order its scope was written in, and differ in any part', () => {
    const one = address('widgets', 'w', [['b', '1'], ['a', '2']]);
    const other = address('widgets', 'w', [['a', '2'], ['b', '1']]);
    expect(resourceKeyOf(one)).toBe(resourceKeyOf(other));
    expect(resourceKeyOf(one)).not.toBe(resourceKeyOf({ ...one, id: 'x' }));
    expect(resourceKeyOf(one)).not.toBe(resourceKeyOf({ ...one, authority: 'south' }));
    expect(populationOf(one)).toBe(populationOf(other));
    expect(populationOf(one)).not.toBe(populationOf(address('sprockets', 'w', [['b', '1'], ['a', '2']])));
  });
});

describe('the populations a read did not observe', () => {
  const population = (type: string, scope: string): GraphHistoryPopulation => ({ environment: 'env', type, scope });

  it('hold a resource of their type in their scope, and an empty scope holds every scope of the type', () => {
    const missing = unobservedSet([population('widgets', 'region=checkout'), population('sprockets', '')]);
    expect(missing.size).toBe(2);
    expect(missing.holds(address('widgets', 'w', [['region', 'checkout']]))).toBe(true);
    expect(missing.holds(address('widgets', 'w', [['region', 'other']]))).toBe(false);
    expect(missing.holds(address('sprockets', 's', [['region', 'any']]))).toBe(true);
    expect(missing.holds(address('gadgets', 'g'))).toBe(false);
  });

  it('hold nothing when the read observed everything', () => {
    expect(unobservedSet([]).holds(address('widgets', 'w'))).toBe(false);
  });
});

describe('the populations in view', () => {
  it('are each type and scope once, with the scope in order of dimension', () => {
    const { units, cut } = coverageUnitsOf([
      address('widgets', 'a', [['region', 'x']]),
      address('widgets', 'b', [['region', 'x']]),
      address('widgets', 'c', [['region', 'y']]),
      address('sprockets', 'd'),
    ]);
    expect(cut).toBe(false);
    expect(units).toEqual([
      { type: 'widgets', scope: [{ dimension: 'region', value: 'x' }] },
      { type: 'widgets', scope: [{ dimension: 'region', value: 'y' }] },
      { type: 'sprockets', scope: [] },
    ]);
  });

  it('say when more than a read can name were left out', () => {
    const many = Array.from({ length: 5 }, (_, index) => address('widgets', 'w', [['region', String(index)]]));
    expect(coverageUnitsOf(many, 3).cut).toBe(true);
    expect(coverageUnitsOf(many, 3).units).toHaveLength(3);
  });
});
