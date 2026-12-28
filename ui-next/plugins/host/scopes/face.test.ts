import { describe, expect, it } from 'vitest';
import { faceText } from './face';
import { zones } from './testing';

// The words the scope lane's face says of what is chosen: every value, the one or two values when they fit, or how many.

describe('the text of a scope face', () => {
  it('says every value when nothing is chosen', () => {
    expect(faceText(zones, { dimension: 'zone', match: 'any' })).toBe('All zones');
  });

  it('says one value by its name', () => {
    expect(faceText(zones, { dimension: 'zone', match: 'oneOf', values: ['north'] })).toBe('north');
  });

  it('says two values joined by a comma when both fit in 24 characters', () => {
    expect(faceText(zones, { dimension: 'zone', match: 'oneOf', values: ['north', 'south'] })).toBe(
      'north, south',
    );
    expect(
      faceText(zones, { dimension: 'zone', match: 'oneOf', values: ['north', 'south-east-00000'] }),
    ).toBe('north, south-east-00000');
    const edge = faceText(zones, {
      dimension: 'zone',
      match: 'oneOf',
      values: ['north', 'south-east-000000'],
    });
    expect(edge).toBe('north, south-east-000000');
    expect(edge).toHaveLength(24);
  });

  it('says how many when two values do not fit in 24 characters', () => {
    expect(
      faceText(zones, {
        dimension: 'zone',
        match: 'oneOf',
        values: ['north', 'south-east-0000000'],
      }),
    ).toBe('2 zones');
  });

  it('says how many for three values, however short', () => {
    expect(faceText(zones, { dimension: 'zone', match: 'oneOf', values: ['a', 'b', 'c'] })).toBe(
      '3 zones',
    );
  });

  it('cuts one value that is longer than 24 characters, so the count is never a "1" of several', () => {
    const text = faceText(zones, {
      dimension: 'zone',
      match: 'oneOf',
      values: ['a-very-long-zone-name-indeed'],
    });
    expect(text).toHaveLength(24);
    expect(text.endsWith('…')).toBe(true);
    expect(text.startsWith('a-very-long-zone-name')).toBe(true);
  });
});
