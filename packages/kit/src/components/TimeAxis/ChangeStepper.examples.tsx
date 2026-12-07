import { ChangeStepper } from '@omniviewdev/kit';
import { useState } from 'react';
import styles from './TimeAxis.examples.module.css';

/** Step to the change before and the change after the chosen time. */
export const Stepper = () => {
  const [at, setAt] = useState(3);
  return (
    <div className={styles.row}>
      <ChangeStepper
        onPrevious={() => {
          setAt(at - 1);
        }}
        onNext={() => {
          setAt(at + 1);
        }}
        previousDisabledReason={at <= 1 ? 'There is no earlier change.' : undefined}
        nextDisabledReason={at >= 5 ? 'There is no later change.' : undefined}
      />
      <span>{`Change ${at} of 5`}</span>
    </div>
  );
};

/** A button with nowhere to go stays in place, focusable, and says why. */
export const NowhereToGo = () => (
  <div className={styles.row}>
    <ChangeStepper onPrevious={() => undefined} onNext={() => undefined} previousDisabledReason="There is no earlier change." nextDisabledReason="Following now: there is nothing later." />
  </div>
);
