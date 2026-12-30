import { describe, expect, it } from 'vitest';
import { bulletsOf, deletionRange, replaceRange } from './maskedText';

describe('bulletsOf', () => {
  it('is a bullet for each unit and the line breaks, so an offset of one is the same offset of the other', () => {
    expect(bulletsOf('')).toBe('');
    expect(bulletsOf('ab\ncd\n')).toBe('••\n••\n');
    expect(bulletsOf('😀')).toBe('••');
    expect(bulletsOf('a\n\nb')).toBe('•\n\n•');
  });

  it('says nothing of what the text is, only its shape', () => {
    expect(bulletsOf('sk-live-1234')).toBe(bulletsOf('xxxxxxxxxxxx'));
  });
});

describe('replaceRange', () => {
  it('puts the text in place of the range and says where the caret goes', () => {
    expect(replaceRange('hello world', 6, 11, 'there')).toEqual({
      secret: 'hello there',
      caret: 11,
    });
    expect(replaceRange('ab', 1, 1, 'XY')).toEqual({ secret: 'aXYb', caret: 3 });
    expect(replaceRange('ab', 5, 9, 'c')).toEqual({ secret: 'abc', caret: 3 });
  });

  it('never leaves half of a surrogate pair: a range that cuts one takes all of it', () => {
    expect(replaceRange('a😀b', 2, 2, '')).toEqual({ secret: 'a😀b'.slice(0, 1) + 'b', caret: 1 });
    expect(replaceRange('a😀b', 1, 2, '')).toEqual({ secret: 'ab', caret: 1 });
    expect(replaceRange('a😀b', 2, 3, '')).toEqual({ secret: 'ab', caret: 1 });
  });
});

describe('deletionRange', () => {
  it('is the selection when there is one, whatever the type', () => {
    expect(deletionRange('abcdef', 1, 4, 'deleteContentBackward')).toEqual([1, 4]);
    expect(deletionRange('abcdef', 1, 4, 'deleteWordForward')).toEqual([1, 4]);
  });

  it('is one unit on the side named, and nothing at the edge', () => {
    expect(deletionRange('abc', 2, 2, 'deleteContentBackward')).toEqual([1, 2]);
    expect(deletionRange('abc', 2, 2, 'deleteContentForward')).toEqual([2, 3]);
    expect(deletionRange('abc', 0, 0, 'deleteContentBackward')).toBeUndefined();
    expect(deletionRange('abc', 3, 3, 'deleteContentForward')).toBeUndefined();
  });

  it('is a word, with the space before it, and a line, to its break', () => {
    expect(deletionRange('one two  three', 14, 14, 'deleteWordBackward')).toEqual([9, 14]);
    expect(deletionRange('one two  three', 9, 9, 'deleteWordBackward')).toEqual([4, 9]);
    expect(deletionRange('one two  three', 3, 3, 'deleteWordForward')).toEqual([3, 7]);
    expect(deletionRange('ab\ncd\nef', 5, 5, 'deleteSoftLineBackward')).toEqual([3, 5]);
    expect(deletionRange('ab\ncd\nef', 3, 3, 'deleteSoftLineBackward')).toEqual([2, 3]);
    expect(deletionRange('ab\ncd\nef', 3, 3, 'deleteHardLineForward')).toEqual([3, 5]);
    expect(deletionRange('ab\n\ncd', 3, 3, 'deleteSoftLineForward')).toEqual([3, 4]);
  });

  it('is nothing for a type that does not delete here', () => {
    expect(deletionRange('abc', 1, 1, 'deleteByCut')).toBeUndefined();
    expect(deletionRange('abc', 1, 1, 'insertText')).toBeUndefined();
  });
});
