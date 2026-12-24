import { Heatmap, type HeatmapCell, type HeatmapRow } from '@omniviewdev/kit';
import styles from './Heatmap.examples.module.css';

/** A smooth, repeatable value for the cell at `index`, so the example is the same every time it is drawn. */
const level = (index: number, period: number, top: number) => Math.round(((Math.sin((index / period) * Math.PI * 2) + 1) / 2) * top);

const STATES: ReadonlyArray<Pick<HeatmapCell, 'tone'> & { readonly word: string }> = [
  { tone: 'success', word: 'running' },
  { tone: 'warning', word: 'pending' },
  { tone: 'neutral', word: 'stopped' },
];

/** A waffle of members by state: each cell a member in its state's colour, its tip its name and state. The heading of the card says the counts. */
export const Members = () => (
  <div className={styles.frame}>
    <Heatmap
      label="Tasks by state: 21 running, 2 pending, 1 stopped"
      cells={Array.from({ length: 24 }, (_, index) => {
        const state = STATES[index < 21 ? 0 : index < 23 ? 1 : 2] ?? STATES[0];
        return { label: `task-${String(index + 1).padStart(2, '0')}: ${state?.word ?? ''}`, tone: state?.tone };
      })}
    />
  </div>
);

/** A history strip of tall cells, the oldest first: each run's outcome, and the runs that did not report as empty outlines. */
export const History = () => (
  <div className={styles.frame}>
    <Heatmap
      label="Health checks, last 48 runs: 44 passed, 2 failed, 2 not reported"
      size="tall"
      cells={Array.from({ length: 48 }, (_, index): HeatmapCell => {
        if (index === 17 || index === 18) {
          return { label: `Run ${String(index + 1)}: not reported` };
        }

        return index === 30 || index === 31 ? { label: `Run ${String(index + 1)}: failed`, tone: 'error' } : { label: `Run ${String(index + 1)}: passed`, tone: 'success' };
      })}
    />
  </div>
);

const HOURS: readonly HeatmapRow[] = ['api-targets', 'web-targets', 'admin-targets', 'batch-targets'].map((name, row) => ({
  label: name,
  cells: Array.from({ length: 24 }, (_, hour) => {
    const value = row === 3 && hour > 8 && hour < 12 ? null : level(hour + row * 3, 24, 130 - row * 25);
    return { label: `${name}, ${String(hour).padStart(2, '0')}:00: ${value === null ? 'no data' : `${String(value)} requests/s`}`, value };
  }),
}));

/** Labelled rows on shared columns, labels under the hours and the key of the ramp; an hour with no sample is an empty outline. */
export const ByHour = () => (
  <div className={styles.wide}>
    <Heatmap
      label="Requests by member and hour"
      hue="cyan"
      rows={HOURS}
      legend
      format={(value) => `${String(value)}/s`}
      ticks={[0, 6, 12, 18].map((hour) => ({ at: hour, label: `${String(hour).padStart(2, '0')}:00` }))}
    />
  </div>
);

/** Lines of a fixed number of cells: a map of blocks by use, in percent on a scale of 0 to 100; a free block is the empty cell. */
export const Blocks = () => (
  <Heatmap
    label="Addresses in use by block"
    hue="green"
    columns={16}
    max={100}
    legend
    format={(value) => `${String(value)}%`}
    cells={Array.from({ length: 64 }, (_, index) => {
      const value = index % 7 === 3 ? 0 : level(index, 19, 100);
      return { label: `Block ${String(index + 1)}: ${String(value)}% in use`, value };
    })}
  />
);

/** Micro cells, small enough for a table cell. */
export const Micro = () => <Heatmap label="Pushes, last 30 days" size="micro" hue="purple" cells={Array.from({ length: 30 }, (_, index) => ({ label: `Day ${String(index + 1)}: ${String(level(index, 9, 6))} pushes`, value: level(index, 9, 6) }))} />;
