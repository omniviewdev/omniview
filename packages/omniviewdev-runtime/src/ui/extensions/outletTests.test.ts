import { describe, expect, it } from 'vitest';
import { factSetFits, refusalOf } from './outletTests.js';

// What the window's rules refuse that the host never brings to its own: the shape of its decoder refuses it first, so no case of `hostBindings.cases.json` can hold it.
describe('the rules of a test of the outlet, past what the shape holds', () => {
  const selectors = (count: number) =>
    Array.from({ length: count }, (_, i) => ({
      provider: 'acme',
      type: `widgets:/cogs-${String(i)}`,
    }));

  it('takes 16 selectors of a test and no more', () => {
    expect(
      refusalOf({ serves: selectors(16) }, new Set(), 'host/status-bar', 'status-bar', 'item'),
    ).toBeUndefined();
    expect(
      refusalOf({ serves: selectors(17) }, new Set(), 'host/status-bar', 'status-bar', 'item'),
    ).toBe('an array of 1–16 entries');
  });

  it('takes a text for the value of a label and nothing that only has a length', () => {
    expect(
      refusalOf(
        { label: 'tier', equals: ['web'] },
        new Set(),
        'host/status-bar',
        'status-bar',
        'item',
      ),
    ).toBe('a label key, and its value for equals');
  });
});

// The set an offer was built with against the one its owner publishes under the same id.
describe('whether a published set of facts gives what an offer asks', () => {
  const of = (types: readonly string[], fields: Readonly<Record<string, string>>) => ({
    types: types.map((type) => ({ provider: 'acme', type })),
    fields,
  });
  const asked = of(['cogs', 'widgets:/gears'], { phase: 'string', turns: 'number' });

  it.each([
    ['the same', asked],
    [
      'more fields, also of a later kind',
      of(['cogs', 'widgets:/gears'], { phase: 'string', turns: 'number', worn: 'flag' }),
    ],
    ['more types', of(['cogs', 'widgets:/gears', 'hubs'], { phase: 'string', turns: 'number' })],
    ['types that cover them', of(['cogs', 'widgets:/*'], { phase: 'string', turns: 'number' })],
    ['every type', of(['*'], { phase: 'string', turns: 'number' })],
  ])('is so where it has %s', (_name, published) => {
    expect(factSetFits(asked, published)).toBe(true);
  });

  it.each([
    ['not a field', of(['*'], { phase: 'string' })],
    ['another kind of a field', of(['*'], { phase: 'string', turns: 'string' })],
    ['not a type', of(['cogs'], { phase: 'string', turns: 'number' })],
    [
      'the types of another provider',
      { types: [{ provider: 'other', type: '*' }], fields: asked.fields },
    ],
  ])('is not so where it has %s', (_name, published) => {
    expect(factSetFits(asked, published)).toBe(false);
  });
});
