// The ways for a string of the document to reach the page that have a limit: endless code, the value of an attribute, and the name of an element.
// The words of a text are laid out as they are. `words.test.tsx` holds this for every field there is.
import { Fragment, type ReactNode } from 'react';
import { LONGEST_NAME } from '../engine/limits';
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
