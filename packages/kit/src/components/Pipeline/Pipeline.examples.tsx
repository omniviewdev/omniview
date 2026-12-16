import { Pipeline, type PipelineProps } from '@omniviewdev/kit';
import { useState } from 'react';
import styles from './Pipeline.examples.module.css';

const checks: PipelineProps['columns'] = [
  [{ id: 'source', label: 'Checkout', status: 'Complete', role: 'healthy', elapsed: '0:03' }],
  [{ id: 'build', label: 'Build', status: 'Complete', role: 'healthy', elapsed: '0:29' }],
  [
    { id: 'unit', label: 'Unit tests', status: 'Passed', role: 'healthy', elapsed: '0:13' },
    { id: 'integration', label: 'Integration tests', status: 'Running', role: 'progress', elapsed: '0:17' },
  ],
  [{ id: 'publish', label: 'Publish', status: 'Queued', role: 'progress', queued: true }],
];

/** Two checks share an input and join before publication. Only the unfinished check is in motion. */
export const Default = () => {
  const [selected, setSelected] = useState('integration');
  return (
    <div className={styles.frame}>
      <Pipeline label="Build stages" columns={checks} selectedId={selected} onSelect={setSelected} live />
    </div>
  );
};

const snapshot: PipelineProps['columns'] = [
  [
    { id: 'collect', label: 'Read inputs', status: 'Complete', role: 'healthy', elapsed: '0:03' },
    { id: 'filter', label: 'Filter records', status: 'Partial', role: 'attention', elapsed: '0:35' },
  ],
  [
    { id: 'index', label: 'Index', status: 'In progress', role: 'progress', from: ['collect'], elapsed: '0:44' },
    { id: 'convert', label: 'Convert', status: 'Failed', role: 'error', from: ['filter'], elapsed: '0:18' },
    { id: 'audit', label: 'Audit stream', status: 'Connected', role: 'running', from: [] },
  ],
  [
    { id: 'write', label: 'Save results', status: 'Skipped', role: 'stopped', from: ['index', 'convert'] },
    { id: 'notice', label: 'Activity report', status: 'Update available', role: 'info', from: ['audit'] },
  ],
];

/** A still snapshot with separate paths. The audit stream starts independently in the second column. */
export const Snapshot = () => {
  const [selected, setSelected] = useState<string>();
  return (
    <div className={styles.frame}>
      <Pipeline label="Processing stages" columns={snapshot} selectedId={selected} onSelect={setSelected} />
    </div>
  );
};
