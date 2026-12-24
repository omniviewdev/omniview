import { describe, expect, it } from 'vitest';
import { refusalOf } from './outletTests.js';

// What the window's rules refuse that the host never brings to its own: the shape of its decoder refuses it first, so no case of `hostBindings.cases.json` can hold it.
describe('the rules of a test of the outlet, past what the shape holds', () => {
  const selectors = (count: number) => Array.from({ length: count }, (_, i) => ({ provider: 'acme', type: `widgets:/cogs-${String(i)}` }));

  it('takes 16 selectors of a test and no more', () => {
    expect(refusalOf({ serves: selectors(16) }, new Set(), 'host/status-bar', 'status-bar', 'item')).toBeUndefined();
    expect(refusalOf({ serves: selectors(17) }, new Set(), 'host/status-bar', 'status-bar', 'item')).toBe('an array of 1–16 entries');
  });

  it('takes a text for the value of a label and nothing that only has a length', () => {
    expect(refusalOf({ label: 'tier', equals: ['web'] }, new Set(), 'host/status-bar', 'status-bar', 'item')).toBe('a label key, and its value for equals');
  });
});
