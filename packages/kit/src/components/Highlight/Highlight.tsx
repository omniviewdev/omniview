import { Fragment, type ReactNode } from 'react';
import type { Matcher } from './matcher';
import styles from './Highlight.module.css';

export type HighlightProps = {
  /** The text to draw. */
  readonly text: string;
  /** The matcher whose matches are marked. Without one, or with an empty query or no match, the text is drawn as it is. */
  readonly matcher: Matcher | undefined;
};

/**
 * Text with the matches of a search marked: each match is a `<mark>` and the rest stays plain text. With nothing to mark it returns the string itself, so a list of rows that mostly
 * do not match draws no element and allocates no array.
 * @category Text
 * @icon highlighter
 */
export function Highlight({ text, matcher }: HighlightProps): ReactNode {
  const ranges = matcher?.ranges(text);
  if (ranges === undefined || ranges.length === 0) {
    return text;
  }

  const parts: ReactNode[] = [];
  let at = 0;
  for (const [start, end] of ranges) {
    if (start > at) {
      parts.push(text.slice(at, start));
    }

    parts.push(
      <mark key={start} className={styles.mark} data-ov-match="">
        {text.slice(start, end)}
      </mark>,
    );
    at = end;
  }

  if (at < text.length) {
    parts.push(text.slice(at));
  }

  return <Fragment>{parts}</Fragment>;
}
