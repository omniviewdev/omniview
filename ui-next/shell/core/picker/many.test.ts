import { describe, expect, it } from 'vitest';
import { offered, toggled } from './many';

describe('toggled', () => {
  it('adds an id that is not chosen, after the others', () => {
    expect(toggled(['north'], 'south')).toEqual(['north', 'south']);
    expect(toggled([], 'north')).toEqual(['north']);
  });

  it('takes away an id that is chosen, and the last one leaves [] (every value)', () => {
    expect(toggled(['north', 'south'], 'north')).toEqual(['south']);
    expect(toggled(['north'], 'north')).toEqual([]);
  });

  it('does not change the list it was given', () => {
    const chosen = ['north'];
    toggled(chosen, 'south');
    expect(chosen).toEqual(['north']);
  });
});

describe('offered', () => {
  const options = [{ label: 'north' }, { label: 'south' }];

  it('is the trimmed query when it is no option\'s label', () => {
    expect(offered('  west ', options, [])).toBe('west');
  });

  it('is nothing for an empty query, an exact label, or a value already chosen', () => {
    expect(offered('   ', options, [])).toBeUndefined();
    expect(offered('north', options, [])).toBeUndefined();
    expect(offered('west', options, ['west'])).toBeUndefined();
  });

  it('takes a label by its exact text only: a part of one, or another case, is a new value', () => {
    expect(offered('nor', options, [])).toBe('nor');
    expect(offered('North', options, [])).toBe('North');
  });
});
