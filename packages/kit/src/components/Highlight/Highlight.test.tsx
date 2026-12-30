import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { Highlight, createMatcher, type Matcher } from './index';

const matcher = (query: string, mode?: Parameters<typeof createMatcher>[1]): Matcher => {
  const made = createMatcher(query, mode);
  if ('error' in made) {
    throw new Error(made.error);
  }

  return made;
};

describe('createMatcher', () => {
  it('matches a substring without regard to case by default', () => {
    const m = matcher('shortcut');
    expect(m.test('Keyboard Shortcuts')).toBe(true);
    expect(m.test('Appearance')).toBe(false);
    expect(m.ranges('Keyboard Shortcuts, shortcut')).toEqual([
      [9, 17],
      [20, 28],
    ]);
  });

  it('honours match case', () => {
    const m = matcher('Key', { caseSensitive: true });
    expect(m.test('Keymap')).toBe(true);
    expect(m.test('keymap')).toBe(false);
    expect(m.ranges('Key key Key')).toEqual([
      [0, 3],
      [8, 11],
    ]);
  });

  it('honours whole words: a word is a run of letters, digits and underscores', () => {
    const m = matcher('map', { wholeWord: true });
    expect(m.test('Key map')).toBe(true);
    expect(m.test('Keymap')).toBe(false);
    expect(m.test('map_data')).toBe(false);
    expect(m.test('map-data')).toBe(true);
    expect(m.ranges('map mapped (map)')).toEqual([
      [0, 3],
      [12, 15],
    ]);
  });

  it('reads the query as a regular expression only when asked', () => {
    expect(matcher('a.c').test('abc')).toBe(false);
    expect(matcher('a.c').test('a.c')).toBe(true);
    expect(matcher('(').test('f(x)')).toBe(true);
    const m = matcher('^edit|tab$', { regex: true });
    expect(m.test('Edit menu')).toBe(true);
    expect(m.test('Go to tab')).toBe(true);
    expect(m.test('Go to tabs')).toBe(false);
  });

  it('combines regex with whole words and case', () => {
    const m = matcher('t.b', { regex: true, wholeWord: true, caseSensitive: true });
    expect(m.test('the tab')).toBe(true);
    expect(m.test('stab')).toBe(false);
    expect(m.test('TAB')).toBe(false);
  });

  it('returns an error for an invalid regular expression and never throws', () => {
    const made = createMatcher('(', { regex: true });
    expect(made).toEqual({ error: expect.any(String) });
    expect('error' in made && made.error.length).toBeGreaterThan(0);
  });

  it('skips empty matches of a regular expression and keeps scanning', () => {
    const m = matcher('x*', { regex: true });
    expect(m.ranges('axxb')).toEqual([[1, 3]]);
    expect(matcher('x*', { regex: true }).ranges('abc')).toEqual([]);
  });

  it('keeps ranges in UTF-16 offsets of the text as given', () => {
    expect(matcher('é').ranges('café é')).toEqual([
      [3, 4],
      [5, 6],
    ]);
    expect(matcher('i').ranges('İi')).toEqual([[1, 2]]);
  });

  it('keeps no state between calls: the same text gives the same answer twice', () => {
    const m = matcher('a');
    expect([m.test('a'), m.test('a'), m.test('a')]).toEqual([true, true, true]);
    expect(m.ranges('aa')).toEqual(m.ranges('aa'));
  });

  it('an empty query matches everything and returns the same empty ranges array every time', () => {
    const m = matcher('');
    expect(m.test('anything')).toBe(true);
    expect(m.test('')).toBe(true);
    expect(m.ranges('anything')).toBe(m.ranges('other'));
    expect(m.ranges('anything')).toEqual([]);
    expect(matcher('')).toBe(matcher('', { caseSensitive: true }));
  });

  it('returns the same empty array for a text with no match', () => {
    const m = matcher('zzz');
    expect(m.ranges('abc')).toBe(m.ranges('def'));
  });
});

describe('Highlight', () => {
  it('wraps each match in a mark and keeps the rest as text', () => {
    const { container } = render(<Highlight text="Keyboard Shortcuts" matcher={matcher('o')} />);
    expect([...container.querySelectorAll('mark')].map((mark) => mark.textContent)).toEqual([
      'o',
      'o',
    ]);
    expect(container.textContent).toBe('Keyboard Shortcuts');
  });

  it('renders the bare text, with no element, when there is no matcher, an empty query or no match', () => {
    for (const m of [undefined, matcher(''), matcher('zzz')]) {
      const { container, unmount } = render(<Highlight text="Appearance" matcher={m} />);
      expect(container.childNodes).toHaveLength(1);
      expect(container.firstChild?.nodeType).toBe(Node.TEXT_NODE);
      expect(container.querySelector('mark')).toBeNull();
      unmount();
    }
  });

  it('marks across the whole text, including a match at each end', () => {
    const { container } = render(<Highlight text="abcab" matcher={matcher('ab')} />);
    expect([...container.childNodes].map((node) => node.textContent)).toEqual(['ab', 'c', 'ab']);
  });
});
