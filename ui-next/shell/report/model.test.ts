import { describe, expect, it } from 'vitest';
import { categoryOf, formatBytes, missing, pieces, withLiteral } from './model';

describe('model', () => {
  it('writes sizes in the units a person reads', () => {
    expect([0, 1023, 1024, 1536, 1048576, 5 * 1048576 + 524288].map(formatBytes)).toEqual([
      '0 B',
      '1023 B',
      '1.0 KiB',
      '1.5 KiB',
      '1.0 MiB',
      '5.5 MiB',
    ]);
  });

  it('splits a text at the replacement markers and leaves other angle brackets alone', () => {
    expect(pieces('open <home>/x for <user> in <redacted> with <Foo> and a < b')).toEqual([
      { text: 'open ', marker: false },
      { text: '<home>', marker: true },
      { text: '/x for ', marker: false },
      { text: '<user>', marker: true },
      { text: ' in ', marker: false },
      { text: '<redacted>', marker: true },
      { text: ' with <Foo> and a < b', marker: false },
    ]);
    expect(pieces('')).toEqual([]);
  });

  it('needs a description, hides a text once whatever its case, and knows the four categories', () => {
    expect(missing({ description: '  \n' })).toBeDefined();
    expect(missing({ description: 'it broke' })).toBeUndefined();
    expect(withLiteral(['Acme'], ' acme ')).toEqual(['Acme']);
    expect(withLiteral(['Acme'], 'corp')).toEqual(['Acme', 'corp']);
    expect(withLiteral(['Acme'], '  ')).toEqual(['Acme']);
    expect(['bug', 'slow', 'crash', 'plugin', 'weird'].map(categoryOf)).toEqual([
      'bug',
      'slow',
      'crash',
      'plugin',
      'bug',
    ]);
  });
});
