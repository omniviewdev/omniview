import { BarList, LinkProvider, type BarListRow, type PageLinkTarget } from '@omniviewdev/kit';
import styles from './BarList.examples.module.css';

// A link that goes nowhere: the example is about how a row holds it.
const handler = {
  hrefOf: (target: PageLinkTarget) => `#/${target.page}/${target.params?.id ?? ''}`,
  onOpen: () => undefined,
};

const findings = (label: string, errors: number, warnings: number): BarListRow => ({
  label,
  valueText: `${String(errors)} · ${String(warnings)}`,
  parts: [
    { label: 'Errors', value: errors, tone: 'error' },
    { label: 'Warnings', value: warnings, tone: 'warning' },
  ],
});

/** A row in parts: errors, then warnings, per member, on the scale of the largest total; the bar is named by each part's words and figure. */
export const Parts = () => (
  <BarList
    label="Findings per member"
    mono
    rows={[
      findings('prod-main', 2, 3),
      findings('data-main', 2, 1),
      findings('edge-eu', 1, 0),
      findings('payments', 0, 1),
    ]}
  />
);

const used = (label: string, percent: number): BarListRow => ({
  label,
  value: percent,
  valueText: `${String(percent)}%`,
  tone: percent >= 80 ? 'error' : percent >= 65 ? 'warning' : 'success',
});

const PRESSURE: readonly BarListRow[] = [
  used('app-private-1b', 84),
  used('app-private-1a', 70),
  used('edge-private-1a', 66),
  used('edge-private-1b', 62),
  used('data-private-1a', 57),
  used('data-private-1b', 54),
  used('stage-private-1a', 42),
];

/** Shares of one scale (percent of addresses in use, `max` 100), the fullest first: a state tone says the level, the figure says the number. The labels are identifiers, in the code face. */
export const Default = () => (
  <div className={styles.frame}>
    <BarList label="Address pressure" rows={PRESSURE} max={100} mono />
  </div>
);

const DESTINATIONS: readonly BarListRow[] = [
  { label: 'storage.example.com', value: 61, valueText: '6.1 TB', tone: 'cyan' },
  { label: 'registry.example.com', value: 24, valueText: '2.4 TB', tone: 'cyan' },
  { label: 'queue.example.com', value: 12, valueText: '1.2 TB', tone: 'cyan' },
  { label: 'tables.example.com', value: 7, valueText: '0.7 TB', tone: 'cyan' },
];

/** A top list with no scale of its own: the largest value fills the track, and the figure is in the caller's unit. */
export const TopList = () => (
  <div className={styles.frame}>
    <BarList label="Top destinations through the gateway" rows={DESTINATIONS} mono />
  </div>
);

/** A label longer than its column is cut at its end, with the whole label as its tip; the column is 40 % of the list at most, so the tracks keep their room. */
export const LongLabels = () => (
  <div className={styles.narrow}>
    <BarList
      label="Requests by rule"
      rows={[
        { label: 'host is api.example.com and path is /v2/orders/*', value: 1840, tone: 'blue' },
        { label: 'path is /health', value: 620, tone: 'blue' },
        { label: 'default', value: 94, tone: 'gray' },
      ]}
    />
  </div>
);

/** Each row opens what it measures: the label, the bar and the figure are one link and one Tab stop. */
export const Links = () => (
  <LinkProvider handler={handler}>
    <div className={styles.frame}>
      <BarList
        label="Address pressure"
        rows={PRESSURE.slice(0, 3).map((row) => ({
          ...row,
          to: { page: 'segment', params: { id: row.label } },
        }))}
        max={100}
        mono
      />
    </div>
  </LinkProvider>
);
