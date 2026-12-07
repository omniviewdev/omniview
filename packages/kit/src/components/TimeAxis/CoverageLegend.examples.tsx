import { CoverageLegend } from '@omniviewdev/kit';
import { useState } from 'react';
import styles from './TimeAxis.examples.module.css';

/** The key of the sheet: a swatch and a name for each pattern the strip uses, drawn with the strip's own fills and hatches. */
export const Key = () => (
  <div className={styles.row}>
    <CoverageLegend />
  </div>
);

/** The key with the button that shows the same facts as a list, for a person who cannot use the strip. */
export const WithList = () => {
  const [shown, setShown] = useState(false);
  return (
    <div className={styles.row}>
      <CoverageLegend
        onToggleList={() => {
          setShown(!shown);
        }}
        listShown={shown}
      />
    </div>
  );
};

/** Name only what the strip shows: this key adds the hatch for time that was observed in part. */
export const WithPartlyObserved = () => (
  <div className={styles.row}>
    <CoverageLegend entries={['observed', 'partial', 'not-observed', 'before-start', 'changes', 'undated-changes']} />
  </div>
);
