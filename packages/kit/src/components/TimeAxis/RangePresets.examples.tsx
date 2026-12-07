import { RangePresets } from '@omniviewdev/kit';
import { useState } from 'react';
import styles from './TimeAxis.examples.module.css';

/** The presets of the sheet: a row of joined buttons that is one Tab stop; the arrows choose. */
export const Presets = () => {
  const [value, setValue] = useState('all');
  return (
    <div className={styles.row}>
      <RangePresets value={value} onValueChange={setValue} />
    </div>
  );
};

/** For a place too narrow for the row: the same choice as a select. */
export const AsSelect = () => {
  const [value, setValue] = useState('7d');
  return (
    <div className={styles.row}>
      <RangePresets value={value} onValueChange={setValue} select />
    </div>
  );
};

/** The presets are the caller's: any values and any words. */
export const YourOwn = () => {
  const [value, setValue] = useState('12h');
  return (
    <div className={styles.row}>
      <RangePresets
        label="Window shown"
        value={value}
        onValueChange={setValue}
        options={[
          { value: '1h', label: '1 h' },
          { value: '12h', label: '12 h' },
          { value: '30d', label: '30 d' },
        ]}
      />
    </div>
  );
};
