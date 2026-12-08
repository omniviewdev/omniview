import type { GraphHistoryPopulation } from '@omniviewdev/runtime/models';
import { describe, expect, it } from 'vitest';
import { address } from '../testing';
import { populationOf, resourceKeyOf, scopeKeyOf, sortedScope, unobservedSet } from './scope';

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
    sortedScope(scope);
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
