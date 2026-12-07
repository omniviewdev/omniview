import { HandleLabel } from '@omniviewdev/kit';
import styles from './TimeAxis.examples.module.css';

/** The time under a handle, in a pill. */
export const Plain = () => (
  <div className={styles.row}>
    <HandleLabel>Dec 2, 14:20:07</HandleLabel>
  </div>
);

/** The two handles of a comparison, each with its letter and its colour. */
export const Pair = () => (
  <div className={styles.row}>
    <HandleLabel marker="A" tone="a">
      Dec 2, 14:20:07
    </HandleLabel>
    <HandleLabel marker="B" tone="b">
      Now
    </HandleLabel>
  </div>
);

/** While a handle is moved, a note says how to read what it shows. */
export const WithNote = () => (
  <div className={styles.row}>
    <HandleLabel note="release to read">Dec 3, 16:05:30</HandleLabel>
  </div>
);
