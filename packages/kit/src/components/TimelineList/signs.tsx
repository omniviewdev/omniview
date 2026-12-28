import styles from './TimelineList.module.css';

/** The signs the rail draws in its rings: what happened to the thing, as a shape. */
export type SignName = 'plus' | 'minus' | 'not-equal' | 'both-ways';

/**
 * The shapes of the signs, on a 12 by 12 artboard, as strokes. Each is drawn about the centre of the artboard (6, 6), horizontally and vertically, so that placing the artboard at the centre of a ring
 * places the sign there: a font's `+`, `−`, `≠` and `↔` sit at the height and between the side bearings the font gives them, which is not the middle of a ring and differs from one face to another. The geometry is
 * pinned by a test (`signs.test.ts`) and measured in a browser by the kit probe.
 */
export const SIGN_PATHS: Readonly<Record<SignName, string>> = {
  plus: 'M6 3v6M3 6h6',
  minus: 'M3 6h6',
  'not-equal': 'M3.5 4.5h5M3.5 7.5h5M5 9.5l2-7',
  'both-ways': 'M2.5 6h7M4.5 4 2.5 6l2 2M7.5 4l2 2-2 2',
};

/** A sign of the rail. Decoration: the word of the kind is the tip and the name of the row. */
export function Sign({ name }: { readonly name: SignName }) {
  return (
    <svg
      className={styles.sign}
      viewBox="0 0 12 12"
      width="12"
      height="12"
      aria-hidden="true"
      focusable="false"
      data-ov-sign={name}
    >
      <path d={SIGN_PATHS[name]} />
    </svg>
  );
}
