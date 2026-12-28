import { describe, expect, it, vi } from 'vitest';
import type { ScopeSelectionV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { restoreScopes } from './persist';
import { createScopeSelection, MAX_CHOICES, MAX_VALUE_LENGTH, MAX_VALUES } from './selection';
import { tiers, zones } from './testing';

// The choice of each connection (SC1): one entry for each dimension a plugin declares, every value until something is chosen, and the same object for the same choice.

const dimensions = [zones, tiers];
const any = (dimension: string): ScopeSelectionV1 => ({ dimension, match: 'any' });
const oneOf = (dimension: string, ...values: string[]): ScopeSelectionV1 => ({
  dimension,
  match: 'oneOf',
  values,
});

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

  // The store tells nobody of a refusal (its listeners are for what changed), so it answers the one who asked: the window says it to the person.
  it('answers whether the choice stands as it was asked: it does for one made, for the one held and for one taken away, and does not for one that is refused', () => {
    const store = createScopeSelection();
    const tooMany = Array.from(
      { length: MAX_VALUES + 1 },
      (_, index) => `z${String(index).padStart(4, '0')}`,
    );

    expect(store.set('acme', 'k1', zones, ['north'])).toBe(true);
    expect(store.set('acme', 'k1', zones, ['north'])).toBe(true);
    expect(store.set('acme', 'k1', zones, tooMany)).toBe(false);
    expect(store.get('acme', 'k1', [zones])).toEqual([oneOf('zone', 'north')]);
    expect(store.set('acme', 'k1', zones, [])).toBe(true);
    expect(store.set('acme', 'k1', zones, [])).toBe(true);
  });

  it('holds a choice of 256 values, and refuses one of more, leaving the choice it holds and telling nobody', () => {
    const store = createScopeSelection();
    const values = Array.from(
      { length: MAX_VALUES },
      (_, index) => `z${String(index).padStart(4, '0')}`,
    );
    store.set('acme', 'k1', zones, values);
    const held = store.get('acme', 'k1', [zones]);
    const listener = vi.fn();
    store.subscribe(listener);

    // The one that does not fit sorts first: a choice that was trimmed would lose the last value instead.
    store.set('acme', 'k1', zones, ['a-one-too-many', ...values]);

    expect(store.get('acme', 'k1', [zones])).toBe(held);
    expect(listener).not.toHaveBeenCalled();
    const [entry] = held;
    expect(entry?.match === 'oneOf' && entry.values).toHaveLength(MAX_VALUES);
  });

  // What is saved is what is read back: a window reads at most `MAX_CHOICES` choices (`restoreScopes`) and takes the first of them in the order they are saved in, so a choice that is held and saved beyond that would be lost, and it need not be the one that was
  // made last. A choice for another dimension of another connection is refused at the cap, as a choice of too many values is: the ones held stay, and nobody is told.
  it('holds 512 choices, and refuses a new one beyond, so that every choice held is read back: one it holds can still be changed and taken away', () => {
    const store = createScopeSelection();
    const connection = (index: number): string => `k${String(index).padStart(4, '0')}`;
    for (let index = 0; index < MAX_CHOICES; index += 1) {
      store.set('acme', connection(index), zones, ['north']);
    }

    const listener = vi.fn();
    store.subscribe(listener);
    // It sorts before every other, so a save that kept the first 512 would lose one that was held.
    expect(store.set('acme', 'a-one-too-many', zones, ['north'])).toBe(false);

    expect(store.get('acme', 'a-one-too-many', [zones])).toEqual([any('zone')]);
    expect(listener).not.toHaveBeenCalled();
    const saved = store.serialise();
    expect(saved.choices).toHaveLength(MAX_CHOICES);
    const read = restoreScopes(JSON.stringify(saved));
    expect(read.problems).toEqual([]);
    expect(read.choices.map(({ connection: name }) => name)).toEqual(
      saved.choices.map(({ connection: name }) => name),
    );

    expect(store.set('acme', connection(0), zones, ['south'])).toBe(true);
    expect(store.get('acme', connection(0), [zones])).toEqual([oneOf('zone', 'south')]);
    expect(store.set('acme', connection(1), zones, [])).toBe(true);
    expect(store.get('acme', connection(1), [zones])).toEqual([any('zone')]);
    expect(store.set('acme', 'a-one-too-many', zones, ['north'])).toBe(true);
    expect(store.get('acme', 'a-one-too-many', [zones])).toEqual([oneOf('zone', 'north')]);
    expect(store.serialise().choices).toHaveLength(MAX_CHOICES);
  });

  it('drops a value of more than 253 characters and keeps the rest', () => {
    const store = createScopeSelection();
    store.set('acme', 'k1', zones, [
      'north',
      'x'.repeat(MAX_VALUE_LENGTH + 1),
      'y'.repeat(MAX_VALUE_LENGTH),
    ]);

    expect(store.get('acme', 'k1', [zones])).toEqual([
      oneOf('zone', 'north', 'y'.repeat(MAX_VALUE_LENGTH)),
    ]);
  });

  it('hands out values that nobody can change', () => {
    const store = createScopeSelection();
    store.set('acme', 'k1', zones, ['north']);

    const [entry] = store.get('acme', 'k1', [zones]);
    expect(entry?.match === 'oneOf' && Object.isFrozen(entry.values)).toBe(true);
  });

  it('forgets nothing of the choice when the window forgets a connection, and keeps the answers of the others', () => {
    const store = createScopeSelection();
    store.set('acme', 'k1', zones, ['north']);
    store.set('acme', 'k2', zones, ['south']);
    const other = store.get('acme', 'k2', dimensions);

    store.forget('acme', 'k1');

    expect(store.get('acme', 'k1', dimensions)).toEqual([oneOf('zone', 'north'), any('tier')]);
    expect(store.get('acme', 'k2', dimensions)).toBe(other);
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
      expect(store.get('acme', 'nothing', dimensions)).toBe(
        store.get('acme', 'nothing', dimensions),
      );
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

      expect(again.get('acme', 'k1', dimensions)).toEqual([
        oneOf('zone', 'north', 'south'),
        any('tier'),
      ]);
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
      const store = createScopeSelection([
        { plugin: 'acme', connection: 'k1', dimension: 'tier', values: ['bronze', 'gold'] },
      ]);

      const [entry] = store.get('acme', 'k1', [tiers]);
      expect(entry).toEqual(oneOf('tier', 'gold'));
      expect(store.get('acme', 'k1', [tiers])[0]).toBe(entry);
    });
  });
});
