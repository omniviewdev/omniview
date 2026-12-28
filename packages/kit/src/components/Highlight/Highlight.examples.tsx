import { Highlight, createMatcher, type Matcher } from '@omniviewdev/kit';

const matcherOf = (
  query: string,
  mode?: Parameters<typeof createMatcher>[1],
): Matcher | undefined => {
  const made = createMatcher(query, mode);
  return 'error' in made ? undefined : made;
};

/** A literal query: every occurrence is marked, whatever its case. */
export const Substring = () => (
  <Highlight text="Open Keyboard Shortcuts" matcher={matcherOf('o')} />
);

/** Match case: only the capital O is marked. */
export const MatchCase = () => (
  <Highlight text="Open Keyboard Shortcuts" matcher={matcherOf('O', { caseSensitive: true })} />
);

/** Whole words: `key` inside "Keyboard" is not a word, `key` alone is. */
export const WholeWord = () => (
  <Highlight text="Keyboard key map" matcher={matcherOf('key', { wholeWord: true })} />
);

/** A regular expression: the matches of `s\w+` are marked. */
export const Regex = () => (
  <Highlight
    text="Open Keyboard Shortcuts"
    matcher={matcherOf(String.raw`s\w+`, { regex: true })}
  />
);

/** An empty query or no match draws the plain text: no element at all. */
export const NothingToMark = () => <Highlight text="Appearance" matcher={matcherOf('')} />;
