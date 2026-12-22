import { describe, expect, it } from 'vitest';

import { capabilityWord } from './capabilityWords';

describe('the word for a declared capability', () => {
  it('says what an agent-guidance plugin declares', () => {
    expect(capabilityWord('agent')).toBe('Agent guidance');
  });

  it('says a kind this version does not know as its own text, capitalised', () => {
    expect(capabilityWord('gadgets')).toBe('Gadgets');
  });
});
