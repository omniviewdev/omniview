import { Legend } from '@omniviewdev/kit';
import styles from './Legend.examples.module.css';

/** The key of a chart: a square swatch in each series' hue and its words, on lines that wrap. */
export const Default = () => (
  <Legend
    items={[
      { label: 'Ingress', tone: 'blue' },
      { label: 'Egress', tone: 'green' },
      { label: 'Dropped', tone: 'red' },
    ]}
  />
);

/** A figure after each label, in the plain text colour and the figures of a table. */
export const WithFigures = () => (
  <div className={styles.frame}>
    <Legend
      items={[
        { label: 'Via private routes', tone: 'cyan', value: '6.8 TB' },
        { label: 'Through the gateway', tone: 'amber', value: '3.1 TB' },
        { label: 'Internet', tone: 'blue', value: '9.7 TB' },
      ]}
    />
  </div>
);

/** One item a row, each figure at the end of its row: the key beside a chart. */
export const Column = () => (
  <div className={styles.narrow}>
    <Legend
      label="Instances by health"
      layout="column"
      items={[
        { label: 'Healthy', tone: 'success', value: 18 },
        { label: 'Unknown', tone: 'neutral', value: 3 },
        { label: 'Unhealthy', tone: 'error', value: 1 },
      ]}
    />
  </div>
);

/** The shape of a mark says what kind of thing it keys: a square for a part, a dot for a point, a line for a series, dashes for a forecast or a limit, a ring for a threshold. */
export const Marks = () => (
  <div className={styles.frame}>
    <Legend
      items={[
        { label: 'Part', tone: 'blue', mark: 'square' },
        { label: 'Point', tone: 'purple', mark: 'circle' },
        { label: 'Actual', tone: 'green', mark: 'line' },
        { label: 'Forecast', tone: 'green', mark: 'dashed' },
        { label: 'Objective', tone: 'warning', mark: 'ring' },
      ]}
    />
  </div>
);
