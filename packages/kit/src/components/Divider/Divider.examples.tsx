import { Divider } from '@omniviewdev/kit';
import styles from './Divider.examples.module.css';

/** Stops at the content box: the default. */
export const Contained = () => (
  <div className={styles.pane}>
    <div className={styles.row}>Color theme</div>
    <Divider />
    <div className={styles.row}>Density</div>
  </div>
);

/** Runs to the end edge of the pane, past its padding: the divider between rows of a settings page. */
export const BleedEnd = () => (
  <div className={styles.pane}>
    <div className={styles.row}>Color theme</div>
    <Divider bleed="end" />
    <div className={styles.row}>Density</div>
  </div>
);

/** Runs from edge to edge of the pane: a divider under a page's toolbar. */
export const BleedBoth = () => (
  <div className={styles.pane}>
    <div className={styles.row}>Scheme</div>
    <Divider bleed="both" />
    <div className={styles.row}>Toolbar</div>
  </div>
);

/** Starts after one and two steps of the indentation scale and runs to the end edge: the divider between rows of nested groups. */
export const Inset = () => (
  <div className={styles.pane}>
    <div className={styles.row}>Depth 0</div>
    <Divider bleed="end" />
    <div className={styles.row}>Depth 1</div>
    <Divider bleed="end" inset={1} />
    <div className={styles.row}>Depth 2</div>
    <Divider bleed="end" inset={2} />
    <div className={styles.row}>Depth 2</div>
  </div>
);

/** A rule between items of one line. */
export const Vertical = () => (
  <div className={styles.line}>
    Expand all
    <Divider orientation="vertical" />
    Collapse all
  </div>
);
