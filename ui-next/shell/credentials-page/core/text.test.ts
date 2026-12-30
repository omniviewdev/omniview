import { timeText } from '@omniviewdev/kit';
import { describe, expect, it } from 'vitest';
import { BOUNDS, countOf, exactly, instantOf, keyOf, plain, stampOf } from './text';

// The one rule for text that is not the host's own: bounded and cleaned before it enters the store, drawn only as text.

describe("plain: a plugin's text as one line of plain text", () => {
  it('removes terminal escapes whole, control characters and the characters that disguise a text (bidirectional overrides, zero width)', () => {
    expect(plain('\u001b[31mred\u001b[0m', 40)).toBe('red');
    expect(plain('\u001b]0;title\u0007after', 40)).toBe('after');
    expect(plain('pay\u202Epal\u2066', 40)).toBe('paypal');
    expect(plain('a\u200Bb\u2060c', 40)).toBe('abc');
    expect(plain('line one\nline two\ttab', 40)).toBe('line one line two tab');
  });

  it('keeps markup and link text as the plain words they are: it is drawn as text, so it creates nothing', () => {
    expect(plain('<img src=x onerror=alert(1)>', 80)).toBe('<img src=x onerror=alert(1)>');
    expect(plain('javascript:alert(1)', 80)).toBe('javascript:alert(1)');
  });

  it('cuts a long text to its bound with an ellipsis, never in the middle of a character, and makes nothing of what is not text', () => {
    const cut = plain('x'.repeat(1_000_000), BOUNDS.label);
    expect(cut).toHaveLength(BOUNDS.label);
    expect(cut.endsWith('…')).toBe(true);
    expect(plain(`${'a'.repeat(9)}😀😀`, 11)).not.toMatch(/[\ud800-\udbff]$/);
    expect([plain(undefined, 9), plain(null, 9), plain({}, 9), plain(['a'], 9)]).toEqual([
      '',
      '',
      '',
      '',
    ]);
  });
});

describe('exactly: a value that is sent back to the plugin as the plugin wrote it', () => {
  it('keeps a printable value as it was written, spaces included, where cleaning would change what the plugin is sent', () => {
    expect(exactly('a  b', 40)).toBe('a  b');
    expect(exactly(' lead and trail ', 40)).toBe(' lead and trail ');
    expect(plain('a  b', 40)).toBe('a b');
  });

  it('cleans what cannot be kept as it is: control and format characters, a text over its bound, a text of white space, and what is not text', () => {
    expect(exactly('kv\u001b[31m', 40)).toBe('kv');
    expect(exactly('pay\u202Epal', 40)).toBe('paypal');
    expect(exactly('line one\nline two', 40)).toBe('line one line two');
    expect(exactly('x'.repeat(41), 40)).toBe(plain('x'.repeat(41), 40));
    expect(exactly('x'.repeat(41), 40)).toHaveLength(40);
    expect([
      exactly('   ', 40),
      exactly(undefined, 40),
      exactly(null, 40),
      exactly({}, 40),
    ]).toEqual(['', '', '', '']);
  });
});

describe('instantOf and stampOf', () => {
  it('reads an RFC 3339 time as epoch milliseconds, and the zero time the host sends where it knows none as no time', () => {
    expect(instantOf('2026-12-01T09:30:00.000Z')).toBe(Date.UTC(2026, 11, 1, 9, 30));
    expect(instantOf('0001-01-01T00:00:00.000Z')).toBeUndefined();
    expect(instantOf('not a time')).toBeUndefined();
    expect(instantOf('')).toBeUndefined();
    expect(instantOf(undefined)).toBeUndefined();
    expect(instantOf(null)).toBeUndefined();
  });

  it('writes an instant as the window writes every other one', () => {
    expect(stampOf(Date.UTC(2026, 11, 1, 9, 30, 59))).toBe(
      timeText(Date.UTC(2026, 11, 1, 9, 30, 59), 'datetime'),
    );
  });
});

describe('keys and counts', () => {
  it('keys a credential by its plugin and id as a tuple, so that ids which contain each other never run together', () => {
    expect(keyOf('a', 'b/c')).not.toBe(keyOf('a/b', 'c'));
    expect(keyOf('a', 'b')).toBe(keyOf('a', 'b'));
  });

  it('takes a whole count as it is, and anything else as the fallback', () => {
    expect(countOf(3)).toBe(3);
    expect(countOf(-1)).toBe(0);
    expect(countOf(1.5)).toBe(0);
    expect(countOf('4', 7)).toBe(7);
    expect(countOf(Number.NaN, 2)).toBe(2);
  });
});
