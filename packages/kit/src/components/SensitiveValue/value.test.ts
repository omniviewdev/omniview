import { describe, expect, it } from 'vitest';
import { readValue } from './value';

const base64 = (bytes: readonly number[]) => btoa(String.fromCharCode(...bytes));

describe('readValue as text', () => {
  it('takes the value as it is, to show and to copy', () => {
    expect(readValue('s3cr3t\nline two', 'text')).toEqual({
      text: 's3cr3t\nline two',
      copy: 's3cr3t\nline two',
      bytes: undefined,
    });
  });

  it('keeps an empty value empty', () => {
    expect(readValue('', 'text')).toEqual({ text: '', copy: '', bytes: undefined });
  });
});

describe('readValue as base64', () => {
  it('decodes a value that is UTF-8 text, to show and to copy', () => {
    expect(readValue(btoa('hunter2'), 'base64')).toEqual({
      text: 'hunter2',
      copy: 'hunter2',
      bytes: 7,
    });
  });

  it('decodes multi-byte text and keeps the lines of a document', () => {
    const text = 'café ✓ 日本\n-----BEGIN-----\n';
    const bytes = [...new TextEncoder().encode(text)];
    expect(readValue(base64(bytes), 'base64')).toEqual({ text, copy: text, bytes: bytes.length });
  });

  it('keeps a byte order mark, so that what is copied is the stored bytes', () => {
    const bytes = [0xef, 0xbb, 0xbf, 0x61];
    expect(readValue(base64(bytes), 'base64').text).toBe('\uFEFFa');
  });

  it('does not show what is not text: bytes that are not UTF-8, copied as the base64 text it came as', () => {
    const encoded = base64([0xff, 0x00, 0xfe, 0x80]);
    expect(readValue(encoded, 'base64')).toEqual({ text: undefined, copy: encoded, bytes: 4 });
  });

  it('does not show control characters either: a value of them is bytes, though they are UTF-8', () => {
    const encoded = base64([0x61, 0x00, 0x62, 0x07]);
    expect(readValue(encoded, 'base64')).toEqual({ text: undefined, copy: encoded, bytes: 4 });
  });

  it('shows the whitespace of text: tab, line feed and carriage return are text', () => {
    expect(readValue(btoa('a\tb\r\nc'), 'base64').text).toBe('a\tb\r\nc');
  });

  it('treats a string that is not base64 as bytes it cannot count, and copies it as it came', () => {
    expect(readValue('not base64 !!!', 'base64')).toEqual({
      text: undefined,
      copy: 'not base64 !!!',
      bytes: undefined,
    });
  });

  it('reads an empty value as empty text', () => {
    expect(readValue('', 'base64')).toEqual({ text: '', copy: '', bytes: 0 });
  });
});

describe('what a person can read', () => {
  const shown = (bytes: readonly number[]) => readValue(base64(bytes), 'base64').text;

  it('does not show C1 control characters, which are UTF-8 and are no text: the first and the last of them are bytes', () => {
    expect(shown([0xc2, 0x80])).toBeUndefined();
    expect(shown([0x61, 0xc2, 0x85, 0x62])).toBeUndefined();
    expect(shown([0xc2, 0x9f])).toBeUndefined();
    expect(readValue(base64([0xc2, 0x85]), 'base64')).toEqual({
      text: undefined,
      copy: base64([0xc2, 0x85]),
      bytes: 2,
    });
  });

  it('shows the character after the last C1 control, the no-break space', () => {
    expect(shown([0xc2, 0xa0])).toBe('\u00a0');
  });

  it('does not show a bidirectional control, which makes the screen say something other than what Copy writes: embeddings, overrides and isolates', () => {
    expect(shown([0xe2, 0x80, 0xaa])).toBeUndefined();
    expect(shown([0xe2, 0x80, 0xae])).toBeUndefined();
    expect(shown([0x61, 0xe2, 0x81, 0xa6, 0x62])).toBeUndefined();
    expect(shown([0xe2, 0x81, 0xa9])).toBeUndefined();
  });

  it('shows the characters beside those ranges', () => {
    expect(shown([0xe2, 0x80, 0xa9])).toBe('\u2029');
    expect(shown([0xe2, 0x80, 0xaf])).toBe('\u202f');
    expect(shown([0xe2, 0x81, 0xa5])).toBe('\u2065');
    expect(shown([0xe2, 0x81, 0xaa])).toBe('\u206a');
  });
});
