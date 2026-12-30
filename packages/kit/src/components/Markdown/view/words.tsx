// The ways for a string of the document to reach the page that have a limit: endless code, the value of an attribute, and the name of an element.
// The words of a text are laid out as they are. `words.test.tsx` holds this for every field there is.
import { Fragment, type ReactNode } from 'react';
import { LONGEST_NAME, LONGEST_WHOLE } from '../engine/limits';
import type { DocumentNode } from '../engine/html';
import { textOf, walk } from '../engine/parse';
import { cutAt, piecesOf } from '../engine/text';
import styles from '../Markdown.module.css';

/** The characters of a name that is read out or shown beside something. */
const LONGEST_LABEL = 300;

/** Code of any length. */
export function Endless({ text }: { readonly text: string }): ReactNode {
  const pieces = piecesOf(text);
  return pieces.length === 1
    ? text
    : pieces.map((piece, at) => (
        <Fragment key={at}>
          <span className={styles.piece}>{piece.text}</span>
          {piece.endsLine ? '\n' : null}
        </Fragment>
      ));
}

/** The value of an attribute. */
export const labelOf = (text: string) => cutAt(text, LONGEST_LABEL);

/** The name of an element, which only leads to it when it is whole. */
export const nameOf = (name: string | undefined) =>
  name === undefined || name.length > LONGEST_NAME ? undefined : name;

const LONG_WORDS = new RegExp(`\\S{${LONGEST_WHOLE + 1},}`, 'g');
const LONG_WORD = new RegExp(LONG_WORDS, '');

/** Whether a cell has a word that breaks: `whole` in one piece, or in `pieces`, where a part of it is code or bold. */
export function longIn(nodes: readonly DocumentNode[]): 'whole' | 'pieces' | undefined {
  if (!LONG_WORD.test(textOf(nodes))) {
    return undefined;
  }

  return [...walk(nodes)].some((node) => 'value' in node && LONG_WORD.test(node.value))
    ? 'whole'
    : 'pieces';
}

/** The characters between two places where a long word is best broken, so that they are few however it is written. */
const APART = 8;
/** Behind a mark that divides a key or an address, and before a capital. */
const DIVIDES = /[./_:-](?=[^./_:-])|[a-z\d](?=[A-Z])/g;

function LongWord({ word }: { readonly word: string }): ReactNode {
  const pieces: string[] = [];
  let from = 0;
  for (const { index } of word.matchAll(DIVIDES)) {
    if (index + 1 - from >= APART) {
      pieces.push(word.slice(from, index + 1));
      from = index + 1;
    }
  }

  return (
    <span className={styles.longWord}>
      {pieces.map((piece, at) => (
        <Fragment key={at}>
          {piece}
          <wbr />
        </Fragment>
      ))}
      {word.slice(from)}
    </span>
  );
}

/** The words of a cell. A column is as wide as the longest of them, but for one that is longer than a key: that one breaks. */
export function CellWords({ text }: { readonly text: string }): ReactNode {
  const drawn: ReactNode[] = [];
  let from = 0;
  for (const { 0: word, index } of text.matchAll(LONG_WORDS)) {
    drawn.push(text.slice(from, index), <LongWord key={index} word={word} />);
    from = index + word.length;
  }

  return drawn.length === 0 ? text : [...drawn, text.slice(from)];
}
