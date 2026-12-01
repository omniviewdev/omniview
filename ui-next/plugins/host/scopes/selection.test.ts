import { describe, expect, it, vi } from 'vitest';
import type { ScopeSelectionV1 } from '../../contract/v1';
import { createScopeSelection, MAX_VALUE_LENGTH, MAX_VALUES } from './selection';
import { tiers, zones } from './testing';

// The choice of each connection (SC1): one entry for each dimension a plugin declares, every value until something is chosen, and the same object for the same choice.

const dimensions = [zones, tiers];
const any = (dimension: string): ScopeSelectionV1 => ({ dimension, match: 'any' });
const oneOf = (dimension: string, ...values: string[]): ScopeSelectionV1 => ({ dimension, match: 'oneOf', values });

describe('the choice of a connection', () => {
  it('is every value of every declared dimension, in their order, until something is chosen', () => {
    const store = createScopeSelection();

    expect(store.get('acme', 'k1', dimensions)).toEqual([any('zone'), any('tier')]);
    expect(store.get('acme', 'k1', [tiers])).toEqual([any('tier')]);
    expect(store.get('acme', 'k1', [])).toEqual([]);
  });

  it('keeps the choice of a connection apart from every other connection, plugin and dimension', () => {
    const store = createScopeSelection();
    store.set('acme', 'k1', zones, ['north']);

    expect(store.get('acme', 'k1', dimensions)).toEqual([oneOf('zone', 'north'), any('tier')]);
    expect(store.get('acme', 'k2', dimensions)).toEqual([any('zone'), any('tier')]);
    expect(store.get('other', 'k1', dimensions)).toEqual([any('zone'), any('tier')]);
  });

  it('is never an empty list of values: an empty choice is every value', () => {
    const store = createScopeSelection();
    store.set('acme', 'k1', zones, ['north']);
    store.set('acme', 'k1', zones, []);

    expect(store.get('acme', 'k1', [zones])).toEqual([any('zone')]);

    store.set('acme', 'k1', zones, ['', 'x'.repeat(MAX_VALUE_LENGTH + 1)]);
    expect(store.get('acme', 'k1', [zones])).toEqual([any('zone')]);
  });

  it('holds each value once, in one order, whatever order it was given in', () => {
    const store = createScopeSelection();
    store.set('acme', 'k1', zones, ['south', 'north', 'south']);

    expect(store.get('acme', 'k1', [zones])).toEqual([oneOf('zone', 'north', 'south')]);
  });

  it('keeps no more than the limits: values of at most 253 characters, at most 256 of them', () => {
    const store = createScopeSelection();
    const values = Array.from({ length: MAX_VALUES + 5 }, (_, index) => `z${String(index).padStart(4, '0')}`);
    store.set('acme', 'k1', zones, [...values, 'x'.repeat(MAX_VALUE_LENGTH + 1), 'y'.repeat(MAX_VALUE_LENGTH)]);

    const [entry] = store.get('acme', 'k1', [zones]);
    expect(entry?.match === 'oneOf' && entry.values).toHaveLength(MAX_VALUES);
    expect(entry?.match === 'oneOf' && entry.values.every((value) => value.length <= MAX_VALUE_LENGTH)).toBe(true);
  });

  it('keeps the last value only for a dimension that takes one', () => {
    const store = createScopeSelection();
    store.set('acme', 'k1', tiers, ['gold', 'silver', 'bronze']);

    expect(store.get('acme', 'k1', [tiers])).toEqual([oneOf('tier', 'bronze')]);
  });

  describe('snapshot identity', () => {
    it('answers the same array and the same entries while nothing changed, whichever array of dimensions asks', () => {
      const store = createScopeSelection();
      store.set('acme', 'k1', zones, ['north']);

      const first = store.get('acme', 'k1', dimensions);
      expect(store.get('acme', 'k1', dimensions)).toBe(first);
      expect(store.get('acme', 'k1', [{ ...zones }, { ...tiers }])).toBe(first);
      expect(store.get('acme', 'nothing', dimensions)).toBe(store.get('acme', 'nothing', dimensions));
    });

    it('answers the same array for an equal choice, however it is made again', () => {
      const store = createScopeSelection();
      store.set('acme', 'k1', zones, ['south', 'north']);
      const first = store.get('acme', 'k1', dimensions);
      const listener = vi.fn();
      store.subscribe(listener);

      store.set('acme', 'k1', zones, ['north', 'south', 'north']);

      expect(store.get('acme', 'k1', dimensions)).toBe(first);
      expect(listener).not.toHaveBeenCalled();
    });

    it('keeps the answer of a connection when another connection changes, and of a dimension when another changes', () => {
      const store = createScopeSelection();
      store.set('acme', 'k1', zones, ['north']);
      const first = store.get('acme', 'k1', dimensions);

      store.set('acme', 'k2', zones, ['south']);
      expect(store.get('acme', 'k1', dimensions)).toBe(first);

      store.set('acme', 'k1', tiers, ['gold']);
      const second = store.get('acme', 'k1', dimensions);
      expect(second).not.toBe(first);
      expect(second[0]).toBe(first[0]);
    });

    it('answers one entry for "every value", however often and for whichever connection it is asked', () => {
      const store = createScopeSelection();

      expect(store.get('acme', 'k1', [zones])[0]).toBe(store.get('acme', 'k2', [zones])[0]);
    });

    it('tells a listener once for each change, and for nothing that changed nothing', () => {
      const store = createScopeSelection();
      const listener = vi.fn();
      const stop = store.subscribe(listener);

      store.set('acme', 'k1', zones, []);
      expect(listener).not.toHaveBeenCalled();

      store.set('acme', 'k1', zones, ['north']);
      expect(listener).toHaveBeenCalledTimes(1);

      store.set('acme', 'k1', zones, []);
      expect(listener).toHaveBeenCalledTimes(2);

      stop();
      store.set('acme', 'k1', zones, ['north']);
      expect(listener).toHaveBeenCalledTimes(2);
    });
  });

  describe('what was saved', () => {
    it('comes back as it was chosen', () => {
      const store = createScopeSelection();
      store.set('acme', 'k1', zones, ['south', 'north']);
      store.set('acme', 'k2', tiers, ['gold']);

      const again = createScopeSelection(store.serialise().choices);

      expect(again.get('acme', 'k1', dimensions)).toEqual([oneOf('zone', 'north', 'south'), any('tier')]);
      expect(again.get('acme', 'k2', dimensions)).toEqual([any('zone'), oneOf('tier', 'gold')]);
    });

    it('saves nothing for a choice that is every value', () => {
      const store = createScopeSelection();
      store.set('acme', 'k1', zones, ['north']);
      store.set('acme', 'k1', zones, []);

      expect(store.serialise()).toEqual({ version: 1, choices: [] });
    });

    it('saves the same text for the same choices, whatever order they were made in', () => {
      const a = createScopeSelection();
      a.set('acme', 'k1', zones, ['north']);
      a.set('acme', 'k2', zones, ['south']);
      const b = createScopeSelection();
      b.set('acme', 'k2', zones, ['south']);
      b.set('acme', 'k1', zones, ['north']);

      expect(JSON.stringify(a.serialise())).toBe(JSON.stringify(b.serialise()));
    });

    it('narrows several saved values to one for a dimension that now takes one', () => {
      const store = createScopeSelection([{ plugin: 'acme', connection: 'k1', dimension: 'tier', values: ['bronze', 'gold'] }]);

      const [entry] = store.get('acme', 'k1', [tiers]);
      expect(entry).toEqual(oneOf('tier', 'gold'));
      expect(store.get('acme', 'k1', [tiers])[0]).toBe(entry);
    });
  });
});
