import { KeyValue, SectionCard, SectionGrid, type SectionGridSection } from '@omniviewdev/kit';
import styles from './SectionGrid.examples.module.css';

const Facts = ({
  title,
  count,
  rows,
}: {
  readonly title: string;
  readonly count?: number;
  readonly rows: ReadonlyArray<readonly [string, string]>;
}) => (
  <SectionCard title={title} level={3} count={count} pad>
    <KeyValue rows={rows.map(([label, value]) => ({ label, value }))} />
  </SectionCard>
);

const WideTable = () => (
  <SectionCard title="Schedule" level={3} count={3}>
    <table className={styles.table}>
      <thead>
        <tr>
          <th scope="col">Step</th>
          <th scope="col">Starts</th>
          <th scope="col">Ends</th>
          <th scope="col">Result</th>
        </tr>
      </thead>
      <tbody>
        <tr>
          <td>Prepare</td>
          <td>09:00</td>
          <td>09:04</td>
          <td>Done</td>
        </tr>
        <tr>
          <td>Run</td>
          <td>09:04</td>
          <td>09:40</td>
          <td>Done</td>
        </tr>
        <tr>
          <td>Clean up</td>
          <td>09:40</td>
          <td>09:41</td>
          <td>Done</td>
        </tr>
      </tbody>
    </table>
  </SectionCard>
);

const SECTIONS: readonly SectionGridSection[] = [
  {
    id: 'usage',
    content: (
      <Facts
        title="Usage"
        rows={[
          ['Compute', '250 of 1000 units'],
          ['Memory', '512 of 1024 MiB'],
          ['Storage', '8 of 64 GiB'],
        ]}
      />
    ),
  },
  {
    id: 'limits',
    content: (
      <Facts
        title="Limits"
        rows={[
          ['Compute', '1000 units'],
          ['Memory', '1024 MiB'],
          ['Storage', '64 GiB'],
        ]}
      />
    ),
  },
  { id: 'schedule', span: 'full', content: <WideTable /> },
  {
    id: 'placement',
    content: (
      <Facts
        title="Placement"
        rows={[
          ['Zone', 'north-1'],
          ['Node', 'worker-7'],
          ['Rack', 'b-12'],
        ]}
      />
    ),
  },
  {
    id: 'security',
    content: (
      <Facts
        title="Security"
        rows={[
          ['Runs as', 'non-root'],
          ['Filesystem', 'read-only'],
          ['Privileges', 'none'],
        ]}
      />
    ),
  },
  {
    id: 'labels',
    content: (
      <Facts
        title="Labels"
        count={3}
        rows={[
          ['app', 'orders-api'],
          ['tier', 'backend'],
          ['owner', 'north-yard'],
        ]}
      />
    ),
  },
];

/** The sections that take one column stand two to a row, the last of an odd number takes a row alone, and the one that takes the whole row stands between them. */
export const Default = () => (
  <div className={styles.wide}>
    <SectionGrid sections={SECTIONS} />
  </div>
);

/** The same sections in a narrower place: two columns still. The panels of a row end on one line, whatever they hold. */
export const Medium = () => (
  <div className={styles.medium}>
    <SectionGrid sections={SECTIONS} />
  </div>
);

/** In a place narrower than two columns of 30 rem the sections stack, in the order they are given. */
export const Narrow = () => (
  <div className={styles.narrow}>
    <SectionGrid sections={SECTIONS} />
  </div>
);

/** A section that has nothing to draw leaves no cell and no gap: the sections around it close up. */
export const WithAbsentSection = () => (
  <div className={styles.medium}>
    <SectionGrid
      sections={[
        ...SECTIONS.slice(0, 2),
        { id: 'nothing', content: null },
        ...SECTIONS.slice(3, 5),
      ]}
    />
  </div>
);
