// The only two ways for a string of the document to reach the page: as words that are laid out, and as the value of an attribute. Whatever draws a
// field of a node sends it through one of them, however short it should be. `words.test.tsx` holds that for every field there is.
import { Fragment, type ReactNode } from 'react';
import { LONGEST, LONGEST_NAME } from '../engine/limits';
import { cutAt, piecesOf, turnsTooOften } from '../engine/tangle';
import styles from '../Markdown.module.css';

/** The characters of a name that is read out or shown beside something. */
const LONGEST_LABEL = 300;

/** Words of any length. */
export function Words({ text }: { readonly text: string }): ReactNode {
  const pieces = piecesOf(text);
  return pieces.length === 1
    ? text
    : pieces.map((piece, at) => (
        <Fragment key={at}>
          <span
            className={styles.piece}
            data-ov-unbroken={turnsTooOften(piece.text) ? '' : undefined}
          >
            {piece.text}
          </span>
          {piece.endsLine ? '\n' : null}
        </Fragment>
      ));
}

/** Words that stand among others. As a block with more of them is drawn as it is written, only what no limit has seen is drawn in pieces. */
export const drawWords = (text: string, key?: number): ReactNode =>
  text.length <= LONGEST ? text : <Words key={key} text={text} />;

/** The value of an attribute. */
export const labelOf = (text: string) => cutAt(text, LONGEST_LABEL);

/** The name of an element, which only leads to it when it is whole. */
export const nameOf = (name: string | undefined) =>
  name === undefined || name.length > LONGEST_NAME ? undefined : name;
