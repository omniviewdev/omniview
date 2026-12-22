import { describe, expect, it } from 'vitest';

import { capabilityWord } from './capabilityWords';

describe('the word for a declared capability', () => {
  it('says what an agent-guidance plugin declares', () => {
    expect(capabilityWord('agent')).toBe('Agent guidance');
  });

  it('says what a signals plugin declares in the words of what it serves', () => {
    expect(capabilityWord('signals')).toBe('Metrics, logs and events');
  });

  it('says a kind this version does not know as its own text, capitalised', () => {
    expect(capabilityWord('gadgets')).toBe('Gadgets');
  });
});
