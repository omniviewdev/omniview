import { describe, expect, it } from 'vitest';
import { describeSize, normalised, pasteRefusal, textSize } from './textSize';

describe('textSize', () => {
  it('counts the lines of a text, and a line break at its end does not open another', () => {
    expect(textSize('').lines).toBe(0);
    expect(textSize('a').lines).toBe(1);
    expect(textSize('a\n').lines).toBe(1);
    expect(textSize('a\nb').lines).toBe(2);
    expect(textSize('a\n\nb\n').lines).toBe(3);
    expect(textSize('\n').lines).toBe(1);
  });

  it('counts the bytes of the UTF-8 form, as an encoder writes them, in every width of a character', () => {
    const encoder = new TextEncoder();
    for (const text of [
      '',
      'abc\n',
      'é',
      '€',
      '日本語',
      '😀',
      'a😀b',
      '\ud800',
      'x\udc00y',
      '\ud83d',
    ]) {
      expect(textSize(text).bytes, JSON.stringify(text)).toBe(encoder.encode(text).length);
    }
  });
});

describe('describeSize', () => {
  it('says the lines and the bytes, in the singular for one', () => {
    expect(describeSize({ lines: 3, bytes: 1204 }, undefined)).toBe('3 lines, 1,204 bytes');
    expect(describeSize({ lines: 1, bytes: 1 }, undefined)).toBe('1 line, 1 byte');
    expect(describeSize({ lines: 0, bytes: 0 }, undefined)).toBe('0 lines, 0 bytes');
  });

  it('says the limit, and by how much it is passed', () => {
    expect(describeSize({ lines: 3, bytes: 1204 }, 65536)).toBe('3 lines, 1,204 of 65,536 bytes');
    expect(describeSize({ lines: 2, bytes: 24 }, 24)).toBe('2 lines, 24 of 24 bytes');
    expect(describeSize({ lines: 2, bytes: 25 }, 24)).toBe('2 lines, 25 of 24 bytes, 1 over');
  });
});

describe('pasteRefusal', () => {
  it('is nothing for a paste that fits, with no limit, or that leaves the text no bigger than the limit', () => {
    expect(pasteRefusal('abc', 3, 3, 'def', 6)).toBeUndefined();
    expect(pasteRefusal('abc', 3, 3, 'x'.repeat(1000), undefined)).toBeUndefined();
    expect(pasteRefusal('abcdefgh', 0, 8, 'abc', 6)).toBeUndefined();
  });

  it('says the size of the paste, what the text would be and by how much, when it would pass', () => {
    expect(pasteRefusal('abc', 3, 3, 'defgh', 6)).toBe(
      'Paste refused: 5 bytes would make 8 of 6 bytes, 2 over. Nothing was pasted.',
    );
    expect(pasteRefusal('', 0, 0, 'x', 0)).toBe(
      'Paste refused: 1 byte would make 1 of 0 bytes, 1 over. Nothing was pasted.',
    );
  });

  it('takes away what the paste replaces, and counts the bytes of the UTF-8 form', () => {
    expect(pasteRefusal('abcdef', 2, 5, '€', 6)).toBeUndefined();
    expect(pasteRefusal('abcdef', 2, 4, '€', 6)).toContain('3 bytes would make 7 of 6');
    expect(pasteRefusal('abcdef', 2, 4, '€€', 6)).toContain('6 bytes would make 10 of 6');
  });
});

describe('normalised', () => {
  it('turns every line ending into one line feed, as a textarea holds it, and touches nothing else', () => {
    expect(normalised('a\r\nb\rc\nd')).toBe('a\nb\nc\nd');
    expect(normalised('\u2028\t x')).toBe('\u2028\t x');
  });
});
