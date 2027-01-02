import { describe, expect, it } from 'vitest';
import { relationWords } from './relations';

describe('the words of a relation that nobody has words for', () => {
  it('are its name, without the plugin that declares it', () => {
    expect(relationWords('acme.names')).toBe('names');
    expect(relationWords('acme.routed_through')).toBe('routed through');
    expect(relationWords('runs_on')).toBe('runs on');
    expect(relationWords('acme.')).toBe('acme.');
  });
});
