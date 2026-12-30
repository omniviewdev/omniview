import { SectionCard, Treemap, type TreemapGroup } from '@omniviewdev/kit';
import { useState } from 'react';
import styles from './Treemap.examples.module.css';

const MEMORY: readonly TreemapGroup[] = [
  {
    label: 'Production',
    area: 0.6,
    tiles: [
      {
        id: 'store',
        label: 'Store',
        area: 0.75,
        value: '9 GiB',
        share: '45%',
        hue: 'purple',
        state: 'Near limit',
      },
      {
        id: 'gateway',
        label: 'Gateway',
        area: 0.25,
        value: '3 GiB',
        share: '15%',
        hue: 'cyan',
        state: 'Stable',
      },
    ],
  },
  {
    label: 'Workers',
    area: 0.25,
    tiles: [
      {
        id: 'batch',
        label: 'Batch',
        area: 0.6,
        value: '3 GiB',
        share: '15%',
        hue: 'blue',
        state: 'Growing',
      },
      {
        id: 'cache',
        label: 'Cache',
        area: 0.4,
        value: '2 GiB',
        share: '10%',
        hue: 'green',
        state: 'Stable',
      },
    ],
  },
  {
    label: 'Test',
    area: 0.15,
    tiles: [
      {
        id: 'build',
        label: 'Build',
        area: 1,
        value: '3 GiB',
        share: '15%',
        hue: 'amber',
        state: 'At limit',
      },
    ],
  },
];

/** Overview memory by workload. Choose a rectangle or its row to keep the same entry highlighted in both places. */
export function Overview() {
  const [selected, setSelected] = useState<string | null>(null);
  return (
    <div className={styles.frame}>
      <SectionCard title="Memory by workload" meta="20 GiB in use" pad>
        <Treemap
          label="Memory by workload"
          groups={MEMORY}
          selectedId={selected}
          onSelect={setSelected}
        />
      </SectionCard>
    </div>
  );
}

/** A read-only cost split. The service names the members of Other; the reader never has to infer them from a remainder. */
export const CloudCost = () => (
  <div className={styles.frame}>
    <SectionCard title="Cloud cost" meta="$400 month to date" pad>
      <Treemap
        label="Cost by service"
        groups={[
          {
            label: 'Compute',
            area: 0.7,
            tiles: [
              {
                id: 'vm',
                label: 'Instances',
                area: 1,
                value: '$280',
                share: '70%',
                state: 'Over budget',
              },
            ],
          },
          {
            label: 'Services',
            area: 0.3,
            tiles: [
              {
                id: 'rest',
                label: 'Other',
                area: 1,
                value: '$120',
                share: '30%',
                hue: 'green',
                state: 'On budget',
                members: ['Storage', 'Transfer'],
              },
            ],
          },
        ]}
      />
    </SectionCard>
  </div>
);

const FILES: readonly TreemapGroup[] = [
  {
    label: '/data',
    area: 1,
    tiles: [
      {
        id: 'logs',
        label: 'Logs',
        area: 0.001,
        value: '1 MB',
        share: '<1%',
        hue: 'cyan',
        state: 'Growing',
      },
      {
        id: 'cache',
        label: 'Cache',
        area: 0.999,
        value: '999 MB',
        share: '>99%',
        hue: 'green',
        state: 'Stable',
      },
      {
        id: 'restricted',
        label: 'Private',
        area: 0,
        value: 'Unknown',
        share: '—',
        hue: 'gray',
        state: 'Access denied',
        disabled: true,
      },
    ],
  },
];

/** A tiny directory remains selectable from the list. A restricted directory has neither a measurable rectangle nor an action. */
export function Filesystem() {
  const [selected, setSelected] = useState<string | null>(null);
  return (
    <div className={styles.frame}>
      <SectionCard title="Filesystem" meta="1 GB visible" pad>
        <Treemap
          label="Visible files"
          groups={FILES}
          selectedId={selected}
          onSelect={setSelected}
        />
      </SectionCard>
    </div>
  );
}
